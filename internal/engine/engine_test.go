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
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
)

// cheap keeps tests fast. Real levels are checked separately.
var cheap = KDFParams{Time: 1, MemoryKiB: 64, Threads: 1}

func randomBytes(t testing.TB, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func seal(t testing.TB, plain []byte, o Options) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := NewWriter(context.Background(), &out, o)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	if _, err := w.Write(plain); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return out.Bytes()
}

func open(sealed []byte, c Credentials) ([]byte, error) {
	r, err := NewReader(context.Background(), bytes.NewReader(sealed), c)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func pw(s string) Options       { return Options{Params: cheap, Password: s} }
func with(s string) Credentials { return Credentials{Password: s} }

func TestRoundTripAtChunkBoundaries(t *testing.T) {
	workers := batchSize()
	sizes := []int{0, 1, 100, segmentSize - 1, segmentSize, segmentSize + 1,
		chunkSize - 9, chunkSize - 8, chunkSize, chunkSize + 1, 3 * chunkSize,
		workers*chunkSize - 8, workers * chunkSize, (2*workers+1)*chunkSize + 17}
	for _, n := range sizes {
		plain := randomBytes(t, n)
		got, err := open(seal(t, plain, pw("correct horse")), with("correct horse"))
		if err != nil {
			t.Fatalf("size %d: %v", n, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("size %d: plaintext differs", n)
		}
	}
}

func TestManySmallWrites(t *testing.T) {
	var out bytes.Buffer
	var want bytes.Buffer
	w, err := NewWriter(context.Background(), &out, pw("p"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5000; i++ {
		b := randomBytes(t, i%97)
		want.Write(b)
		if _, err := w.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := open(out.Bytes(), with("p"))
	if err != nil || !bytes.Equal(got, want.Bytes()) {
		t.Fatalf("mismatch, err=%v", err)
	}
}

func TestPlaintextIsNotVisibleAndOutputIsRandomised(t *testing.T) {
	plain := bytes.Repeat([]byte("TOPSECRET"), 1000)
	a := seal(t, plain, pw("p"))
	b := seal(t, plain, pw("p"))
	if bytes.Contains(a, []byte("TOPSECRET")) {
		t.Fatal("plaintext visible")
	}
	if bytes.Equal(a, b) {
		t.Fatal("two locks of the same data are identical")
	}
}

func TestWrongPassword(t *testing.T) {
	_, err := open(seal(t, []byte("x"), pw("right")), with("wrong"))
	if !errors.Is(err, ErrWrongCredentials) {
		t.Fatalf("got %v", err)
	}
}

func TestEmptyPasswordRejected(t *testing.T) {
	var out bytes.Buffer
	if _, err := NewWriter(context.Background(), &out, pw("")); !errors.Is(err, ErrPasswordRequired) {
		t.Fatalf("got %v", err)
	}
	if out.Len() != 0 {
		t.Fatal("wrote output despite error")
	}
}

func TestUnicodePasswordFormsAreEquivalent(t *testing.T) {
	// "é" as one code point (typical on Windows) and as e + accent (typical on macOS).
	got, err := open(seal(t, []byte("x"), pw("caf"+string(rune(0xE9)))), with("cafe"+string(rune(0x301))))
	if err != nil || string(got) != "x" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestKeyfile(t *testing.T) {
	d1, err := KeyfileDigest(strings.NewReader("key one"))
	if err != nil {
		t.Fatal(err)
	}
	d2, _ := KeyfileDigest(strings.NewReader("key two"))
	sealed := seal(t, []byte("x"), Options{Params: cheap, Password: "p", KeyfileDigest: d1})

	if _, err := open(sealed, with("p")); !errors.Is(err, ErrKeyfileRequired) {
		t.Fatalf("without keyfile: %v", err)
	}
	if _, err := open(sealed, Credentials{Password: "p", KeyfileDigest: d2}); !errors.Is(err, ErrWrongCredentials) {
		t.Fatalf("wrong keyfile: %v", err)
	}
	if _, err := open(sealed, Credentials{Password: "q", KeyfileDigest: d1}); !errors.Is(err, ErrWrongCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	if got, err := open(sealed, Credentials{Password: "p", KeyfileDigest: d1}); err != nil || string(got) != "x" {
		t.Fatalf("right keyfile: %q %v", got, err)
	}
}

func TestExtraKeyfileIsIgnoredWhenNotNeeded(t *testing.T) {
	d, _ := KeyfileDigest(strings.NewReader("k"))
	got, err := open(seal(t, []byte("x"), pw("p")), Credentials{Password: "p", KeyfileDigest: d})
	if err != nil || string(got) != "x" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestEmptyKeyfileRejected(t *testing.T) {
	if _, err := KeyfileDigest(strings.NewReader("")); err == nil {
		t.Fatal("empty keyfile accepted")
	}
}

func TestRecoveryKeyOpensWithoutPassword(t *testing.T) {
	key, err := NewRecoveryKey()
	if err != nil {
		t.Fatal(err)
	}
	d, _ := KeyfileDigest(strings.NewReader("k"))
	sealed := seal(t, []byte("x"), Options{Params: cheap, Password: "p", KeyfileDigest: d, RecoveryKey: key})

	typed := "  " + strings.ToLower(strings.ReplaceAll(key, "-", " ")) + " "
	got, err := open(sealed, Credentials{RecoveryKey: typed})
	if err != nil || string(got) != "x" {
		t.Fatalf("%q %v", got, err)
	}
	other, _ := NewRecoveryKey()
	if _, err := open(sealed, Credentials{RecoveryKey: other}); !errors.Is(err, ErrWrongCredentials) {
		t.Fatalf("other key: %v", err)
	}
}

func TestRecoveryKeyTypoIsReported(t *testing.T) {
	key, _ := NewRecoveryKey()
	b := []byte(key)
	i := len(b) - 3
	if b[i] == '7' {
		b[i] = '8'
	} else {
		b[i] = '7'
	}
	sealed := seal(t, []byte("x"), Options{Params: cheap, Password: "p", RecoveryKey: key})
	if _, err := open(sealed, Credentials{RecoveryKey: string(b)}); !errors.Is(err, ErrBadRecoveryKey) {
		t.Fatalf("got %v", err)
	}
}

func TestRecoveryKeyShape(t *testing.T) {
	a, _ := NewRecoveryKey()
	b, _ := NewRecoveryKey()
	if a == b {
		t.Fatal("keys repeat")
	}
	parts := strings.Split(a, "-")
	if len(parts) != 9 || parts[0] != "MEE216" {
		t.Fatalf("unexpected shape %q", a)
	}
}

func TestRecoveryOnFileWithoutOne(t *testing.T) {
	key, _ := NewRecoveryKey()
	if _, err := open(seal(t, []byte("x"), pw("p")), Credentials{RecoveryKey: key}); !errors.Is(err, ErrNoRecovery) {
		t.Fatalf("got %v", err)
	}
}

func TestEveryByteIsProtected(t *testing.T) {
	key, _ := NewRecoveryKey()
	sealed := seal(t, []byte("hello"), Options{Params: cheap, Password: "p", RecoveryKey: key})
	headerLen := headerSize(true)
	positions := []int{}
	// Every header byte, then a sample of the body including its last byte.
	for i := 0; i < headerLen; i++ {
		positions = append(positions, i)
	}
	for i := headerLen; i < len(sealed); i += 101 {
		positions = append(positions, i)
	}
	positions = append(positions, len(sealed)-1)
	for _, i := range positions {
		bad := bytes.Clone(sealed)
		bad[i] ^= 0x01
		if got, err := open(bad, with("p")); err == nil {
			t.Fatalf("flipping byte %d went unnoticed, got %q", i, got)
		}
	}
}

func TestTruncationAndExtensionDetected(t *testing.T) {
	plain := randomBytes(t, 3*chunkSize)
	sealed := seal(t, plain, pw("p"))
	h := headerSize(false)
	cuts := []int{0, 5, h - 1, h, h + 1, h + sealedChunkSize, h + 2*sealedChunkSize,
		len(sealed) - 1}
	for _, n := range cuts {
		if _, err := open(sealed[:n], with("p")); err == nil {
			t.Fatalf("cut to %d bytes went unnoticed", n)
		}
	}
	for _, extra := range [][]byte{{0}, sealed[h : h+sealedChunkSize]} {
		if _, err := open(append(bytes.Clone(sealed), extra...), with("p")); !errors.Is(err, ErrCorrupted) {
			t.Fatalf("appended %d bytes: %v", len(extra), err)
		}
	}
}

func TestChunkSwapDetected(t *testing.T) {
	sealed := seal(t, randomBytes(t, 3*chunkSize), pw("p"))
	h := headerSize(false)
	bad := bytes.Clone(sealed)
	copy(bad[h:], sealed[h+sealedChunkSize:h+2*sealedChunkSize])
	copy(bad[h+sealedChunkSize:], sealed[h:h+sealedChunkSize])
	if _, err := open(bad, with("p")); !errors.Is(err, ErrCorrupted) {
		t.Fatalf("got %v", err)
	}
}

func TestSizeIsPadded(t *testing.T) {
	// Close sizes land in the same bucket, so the exact length is hidden.
	a := seal(t, make([]byte, 1_000_000), pw("p"))
	b := seal(t, make([]byte, 1_000_900), pw("p"))
	if len(a) != len(b) {
		t.Fatalf("lengths differ: %d vs %d", len(a), len(b))
	}
	small1 := seal(t, []byte("a"), pw("p"))
	small2 := seal(t, make([]byte, 900), pw("p"))
	if len(small1) != len(small2) {
		t.Fatalf("small lengths differ: %d vs %d", len(small1), len(small2))
	}
}

func TestPadme(t *testing.T) {
	for _, n := range []uint64{1, 1023, 1024, 1025, 65536, 1 << 20, 123456789, 1 << 40} {
		p := paddedLength(n)
		if p < n || p < 1024 {
			t.Fatalf("paddedLength(%d)=%d", n, p)
		}
		if n >= 1024 && float64(p) > float64(n)*1.12 {
			t.Fatalf("paddedLength(%d)=%d wastes too much", n, p)
		}
	}
}

func TestSixteenDistinctLayers(t *testing.T) {
	c, err := newCascade(randomBytes(t, 64), randomBytes(t, 32), "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.layers) != 16 || Layers != 16 {
		t.Fatalf("%d layers", len(c.layers))
	}
	if len(LayerNames()) != 16 {
		t.Fatal("layer names")
	}
	kinds := map[string]int{}
	for _, n := range LayerNames() {
		kinds[n]++
	}
	if len(kinds) != 4 {
		t.Fatalf("expected 4 cipher families, got %v", kinds)
	}
	seen := map[string]bool{}
	for _, k := range deriveLayerKeys(make([]byte, 64), make([]byte, 32), "test") {
		if seen[string(k)] {
			t.Fatal("two layers share a key")
		}
		seen[string(k)] = true
	}
	plain := []byte("hi")
	sealed := c.seal(nil, plain, 0, true, nil)
	if len(sealed) != len(plain)+16*16 {
		t.Fatalf("overhead %d: not every layer authenticates", len(sealed)-len(plain))
	}
}

func TestInspect(t *testing.T) {
	key, _ := NewRecoveryKey()
	d, _ := KeyfileDigest(strings.NewReader("k"))
	sealed := seal(t, []byte("x"), Options{Params: cheap, Password: "p", KeyfileDigest: d, RecoveryKey: key})
	info, err := Inspect(bytes.NewReader(sealed))
	if err != nil {
		t.Fatal(err)
	}
	if !info.NeedsKeyfile || !info.HasRecovery || info.Params != cheap || info.Version != 1 {
		t.Fatalf("%+v", info)
	}
}

func TestForeignAndFutureFiles(t *testing.T) {
	if _, err := open([]byte(strings.Repeat("not ours ", 200)), with("p")); !errors.Is(err, ErrNotMEE216) {
		t.Fatalf("got %v", err)
	}
	sealed := seal(t, []byte("x"), pw("p"))
	sealed[8] = 2
	if _, err := open(sealed, with("p")); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("got %v", err)
	}
}

func TestHostileKDFSettingsAreRefused(t *testing.T) {
	sealed := seal(t, []byte("x"), pw("p"))
	for name, mutate := range map[string]func([]byte){
		"huge memory":  func(b []byte) { b[14], b[15], b[16], b[17] = 0xff, 0xff, 0xff, 0xff },
		"huge time":    func(b []byte) { b[10], b[11], b[12], b[13] = 0xff, 0xff, 0xff, 0xff },
		"zero time":    func(b []byte) { b[10], b[11], b[12], b[13] = 0, 0, 0, 0 },
		"zero threads": func(b []byte) { b[18] = 0 },
		"many threads": func(b []byte) { b[18] = 200 },
		"unknown flag": func(b []byte) { b[9] |= 0x80 },
	} {
		bad := bytes.Clone(sealed)
		mutate(bad)
		if _, err := open(bad, with("p")); !errors.Is(err, ErrCorrupted) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestLevelsAreStrong(t *testing.T) {
	var last uint32
	for _, l := range []Level{LevelStandard, LevelHigh, LevelMaximum} {
		p := l.Params()
		if p.MemoryKiB < 256*1024 || p.Time < 3 || p.MemoryKiB <= last {
			t.Fatalf("level %d too weak: %+v", l, p)
		}
		if err := p.validate(); err != nil {
			t.Fatalf("level %d rejected by reader: %v", l, err)
		}
		last = p.MemoryKiB
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w, err := NewWriter(ctx, io.Discard, pw("p"))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	_, err = w.Write(make([]byte, 4*batchSize()*chunkSize))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("writer: %v", err)
	}
	sealed := seal(t, make([]byte, 4*batchSize()*chunkSize), pw("p"))
	ctx2, cancel2 := context.WithCancel(context.Background())
	r, err := NewReader(ctx2, bytes.NewReader(sealed), with("p"))
	if err != nil {
		t.Fatal(err)
	}
	cancel2()
	if _, err = io.ReadAll(r); !errors.Is(err, context.Canceled) {
		t.Fatalf("reader: %v", err)
	}
}

type failingWriter struct{ left int }

func (f *failingWriter) Write(p []byte) (int, error) {
	if len(p) > f.left {
		return 0, errors.New("disk full")
	}
	f.left -= len(p)
	return len(p), nil
}

func TestDiskFullSurfaces(t *testing.T) {
	w, err := NewWriter(context.Background(), &failingWriter{left: 2000}, pw("p"))
	if err != nil {
		t.Fatal(err)
	}
	_, werr := w.Write(make([]byte, 5*chunkSize))
	cerr := w.Close()
	if werr == nil && cerr == nil {
		t.Fatal("write error was swallowed")
	}
	if cerr == nil {
		t.Fatal("Close succeeded after a failed write")
	}
}

func BenchmarkSeal(b *testing.B) {
	plain := make([]byte, 32<<20)
	b.SetBytes(int64(len(plain)))
	for b.Loop() {
		w, _ := NewWriter(context.Background(), io.Discard, pw("p"))
		w.Write(plain)
		w.Close()
	}
}

func TestCheckRecoveryKey(t *testing.T) {
	key, _ := NewRecoveryKey()
	if err := CheckRecoveryKey(key); err != nil {
		t.Fatal(err)
	}
	if err := CheckRecoveryKey("MEE216-nonsense"); !errors.Is(err, ErrBadRecoveryKey) {
		t.Fatalf("got %v", err)
	}
}

// Key derivation needs a lot of memory for a moment. It must not be held while
// a file is processed, or afterwards.
func TestKeyDerivationMemoryIsReleased(t *testing.T) {
	big := KDFParams{Time: 1, MemoryKiB: 128 << 10, Threads: 4}
	held := func() uint64 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return (m.HeapSys - m.HeapReleased) >> 20
	}
	var out bytes.Buffer
	w, err := NewWriter(context.Background(), &out, Options{Params: big, Password: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if got := held(); got > 48 {
		t.Fatalf("%d MiB held after starting to lock", got)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := NewReader(context.Background(), bytes.NewReader(out.Bytes()), with("p")); err != nil {
		t.Fatal(err)
	}
	if got := held(); got > 48 {
		t.Fatalf("%d MiB held after starting to unlock", got)
	}
}
