// This file is part of "MEE216"
//
// Copyright (C) 2026 mortally4634
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version, with the HWABAG License Modifier applied.
//
// The HWABAG License Modifier requires the inclusion of an additional image (HWABAG.png)
// in the top level this software's directory tree. This content is clearly
// separable from functional elements and does not restrict user freedoms.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.
//
// Modifier text is available in LICENSE file provided with this software

package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math/bits"
	"runtime"
	"sync"
)

const (
	segmentSize     = 32 << 10 // largest run of user data between length marks
	chunkSize       = 64 << 10 // plaintext bytes per independently sealed chunk
	sealedChunkSize = chunkSize + Layers*tagSize
	minPadded       = 1 << 10
)

// Options say how to lock new data.
type Options struct {
	Params        KDFParams
	Password      string
	KeyfileDigest []byte // optional, from KeyfileDigest
	RecoveryKey   string // optional, from NewRecoveryKey
}

// Credentials open locked data. A recovery key, if given, is used by itself.
type Credentials struct {
	Password      string
	KeyfileDigest []byte
	RecoveryKey   string
}

// batchSize is how many chunks are processed in parallel.
func batchSize() int { return min(max(runtime.GOMAXPROCS(0), 1), 16) }

// parallel runs f(0..n-1) concurrently and waits.
func parallel(n int, f func(int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { f(i) })
	}
	wg.Wait()
}

// paddedLength rounds n up with the Padmé scheme, which leaks very little about
// the true length while adding at most about 12%.
func paddedLength(n uint64) uint64 {
	if n <= minPadded {
		return minPadded
	}
	e := bits.Len64(n) - 1
	s := bits.Len64(uint64(e))
	mask := uint64(1)<<(e-s) - 1
	return (n + mask) &^ mask
}

type writer struct {
	ctx     context.Context
	dst     io.Writer
	c       *cascade
	ad      []byte
	seg     []byte // user data not yet framed
	pending []byte // framed plaintext not yet sealed
	framed  uint64
	counter uint64
	err     error
	closed  bool
}

// NewWriter writes a locked stream to dst. The result is only complete once
// Close has returned nil.
func NewWriter(ctx context.Context, dst io.Writer, o Options) (io.WriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, prefix, c, err := newHeader(o)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := dst.Write(raw); err != nil {
		return nil, err
	}
	return &writer{ctx: ctx, dst: dst, c: c, ad: payloadAD(prefix),
		seg: make([]byte, 0, segmentSize)}, nil
}

func (w *writer) Write(p []byte) (int, error) {
	if w.closed {
		return 0, errors.New("write after close")
	}
	n := 0
	for len(p) > 0 && w.err == nil {
		k := min(len(p), segmentSize-len(w.seg))
		w.seg = append(w.seg, p[:k]...)
		p, n = p[k:], n+k
		if len(w.seg) == segmentSize {
			w.frameSegment()
		}
	}
	return n, w.err
}

func (w *writer) frameSegment() {
	var mark [4]byte
	binary.BigEndian.PutUint32(mark[:], uint32(len(w.seg)))
	w.queue(mark[:])
	w.queue(w.seg)
	w.seg = w.seg[:0]
}

// queue adds framed plaintext and seals full batches. At least one byte is
// always held back, because the last chunk is sealed differently.
func (w *writer) queue(p []byte) {
	if w.err != nil {
		return
	}
	w.framed += uint64(len(p))
	w.pending = append(w.pending, p...)
	for batch := batchSize(); w.err == nil && len(w.pending) > batch*chunkSize; {
		w.flush(batch, false)
	}
}

// flush seals the next n chunks in parallel and writes them in order. With
// final set, the last of them takes whatever remains.
func (w *writer) flush(n int, final bool) {
	if w.err = w.ctx.Err(); w.err != nil {
		return
	}
	out := make([][]byte, n)
	used := min(n*chunkSize, len(w.pending))
	parallel(n, func(i int) {
		part := w.pending[i*chunkSize : min((i+1)*chunkSize, used)]
		out[i] = w.c.seal(nil, part, w.counter+uint64(i), final && i == n-1, w.ad)
	})
	w.counter += uint64(n)
	w.pending = w.pending[:copy(w.pending, w.pending[used:])]
	for _, b := range out {
		if _, w.err = w.dst.Write(b); w.err != nil {
			return
		}
	}
}

// Close frames the remaining data, pads it, and seals the final chunk.
func (w *writer) Close() error {
	if w.closed {
		return w.err
	}
	w.closed = true
	if w.err != nil {
		return w.err
	}
	if len(w.seg) > 0 {
		w.frameSegment()
	}
	w.queue(make([]byte, 4)) // a zero length marks the end of the data
	zeros := make([]byte, chunkSize)
	for pad := paddedLength(w.framed) - w.framed; pad > 0 && w.err == nil; {
		k := min(pad, uint64(len(zeros)))
		w.queue(zeros[:k])
		pad -= k
	}
	if w.err == nil {
		w.flush((len(w.pending)+chunkSize-1)/chunkSize, true)
	}
	clear(w.pending[:cap(w.pending)])
	clear(w.seg[:cap(w.seg)])
	return w.err
}

type reader struct {
	ctx       context.Context
	src       *bufio.Reader
	c         *cascade
	ad        []byte
	chunks    [][]byte // opened, unread plaintext
	counter   uint64
	sawFinal  bool
	remaining int // unread bytes of the current segment
	err       error
}

// NewReader opens locked data. Every byte it returns has been authenticated,
// but only a clean io.EOF proves the data is complete: discard what was read if
// Read ever returns another error.
func NewReader(ctx context.Context, src io.Reader, cr Credentials) (io.Reader, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(src, sealedChunkSize)
	h, err := readHeader(br)
	if err != nil {
		return nil, err
	}
	c, err := h.unlock(cr)
	if err != nil {
		return nil, err
	}
	return &reader{ctx: ctx, src: br, c: c, ad: payloadAD(h.prefix)}, nil
}

// fill reads and opens the next batch of chunks.
func (r *reader) fill() error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.sawFinal {
		return ErrCorrupted // the data ended before its own end mark
	}
	var sealed [][]byte
	for len(sealed) < batchSize() && !r.sawFinal {
		buf := make([]byte, sealedChunkSize)
		n, err := io.ReadFull(r.src, buf)
		switch {
		case errors.Is(err, io.EOF):
			return ErrCorrupted // truncated: no final chunk
		case errors.Is(err, io.ErrUnexpectedEOF):
			r.sawFinal = true
		case err != nil:
			return err
		default:
			if _, err := r.src.Peek(1); errors.Is(err, io.EOF) {
				r.sawFinal = true
			} else if err != nil {
				return err
			}
		}
		sealed = append(sealed, buf[:n])
	}
	plain := make([][]byte, len(sealed))
	errs := make([]error, len(sealed))
	parallel(len(sealed), func(i int) {
		final := r.sawFinal && i == len(sealed)-1
		plain[i], errs[i] = r.c.open(sealed[i], r.counter+uint64(i), final, r.ad)
	})
	if errors.Join(errs...) != nil {
		return ErrCorrupted
	}
	r.counter += uint64(len(sealed))
	r.chunks = plain
	return nil
}

// take copies up to len(p) bytes of opened plaintext.
func (r *reader) take(p []byte) (int, error) {
	for len(r.chunks) == 0 || len(r.chunks[0]) == 0 {
		if len(r.chunks) > 0 {
			r.chunks = r.chunks[1:]
			continue
		}
		if err := r.fill(); err != nil {
			return 0, err
		}
	}
	n := copy(p, r.chunks[0])
	r.chunks[0] = r.chunks[0][n:]
	return n, nil
}

// finish checks that only padding remains and that the final chunk is genuine.
func (r *reader) finish() error {
	zeros := make([]byte, chunkSize)
	for {
		for _, c := range r.chunks {
			if !bytes.Equal(c, zeros[:len(c)]) {
				return ErrCorrupted
			}
		}
		r.chunks = nil
		if r.sawFinal {
			return io.EOF
		}
		if err := r.fill(); err != nil {
			return err
		}
	}
}

// nextSegment reads the length mark of the next segment.
func (r *reader) nextSegment() error {
	var mark [4]byte
	for got := 0; got < len(mark); {
		n, err := r.take(mark[got:])
		if err != nil {
			return err
		}
		got += n
	}
	size := binary.BigEndian.Uint32(mark[:])
	switch {
	case size > segmentSize:
		return ErrCorrupted
	case size == 0:
		return r.finish()
	}
	r.remaining = int(size)
	return nil
}

func (r *reader) Read(p []byte) (int, error) {
	if r.err != nil || len(p) == 0 {
		return 0, r.err
	}
	if r.remaining == 0 {
		if r.err = r.nextSegment(); r.err != nil {
			return 0, r.err
		}
	}
	n, err := r.take(p[:min(len(p), r.remaining)])
	if err != nil {
		r.err = err
		return 0, err
	}
	r.remaining -= n
	return n, nil
}
