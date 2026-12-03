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

package vault

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"mee216/internal/engine"
)

const (
	armorBegin = "-----BEGIN MEE216 MESSAGE-----"
	armorEnd   = "-----END MEE216 MESSAGE-----"
	armorWidth = 64

	maxText    = 4 << 20 // longest message that can be locked
	maxArmored = 8 << 20
	textName   = "message.txt"
)

// LockText locks a message and returns it as text that can be pasted anywhere.
func LockText(ctx context.Context, text string, o LockOptions) (string, error) {
	if len(text) > maxText {
		return "", errors.New("that message is too long; save it as a file and lock the file")
	}
	eo, err := o.engineOptions()
	if err != nil {
		return "", err
	}
	var sealed bytes.Buffer
	err = sealInto(ctx, &sealed, eo, meta{V: 1, Kind: kindText, Name: textName}, func(tw *tar.Writer) error {
		return addStream(tw, textName, int64(len(text)), 0o600, time.Now(), strings.NewReader(text))
	})
	if err != nil {
		return "", err
	}
	b64 := base64.StdEncoding.EncodeToString(sealed.Bytes())
	var out strings.Builder
	out.WriteString(armorBegin + "\n")
	for len(b64) > 0 {
		n := min(armorWidth, len(b64))
		out.WriteString(b64[:n] + "\n")
		b64 = b64[n:]
	}
	out.WriteString(armorEnd + "\n")
	return out.String(), nil
}

// unarmor finds a message inside pasted text, ignoring spacing and quote marks.
func unarmor(s string) ([]byte, error) {
	_, rest, ok := strings.Cut(s, armorBegin)
	if !ok {
		return nil, engine.ErrNotMEE216
	}
	body, _, ok := strings.Cut(rest, armorEnd)
	if !ok {
		return nil, engine.ErrCorrupted
	}
	body = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '>' || r == 0x200B { // 0x200B is a zero-width space
			return -1
		}
		return r
	}, body)
	b, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return nil, engine.ErrCorrupted
	}
	return b, nil
}

// UnlockText opens a locked message.
func UnlockText(ctx context.Context, armored string, o OpenOptions) (string, error) {
	if len(armored) > maxArmored {
		return "", errors.New("that text is too long to be a locked message")
	}
	sealed, err := unarmor(armored)
	if err != nil {
		return "", err
	}
	p, err := open(ctx, bytes.NewReader(sealed), o)
	if err != nil {
		return "", err
	}
	if p.meta.Kind != kindText {
		return "", errors.New("this holds a file rather than a message; save it and unlock it as a file")
	}
	var text strings.Builder
	err = p.each(func(e entry, r io.Reader) error {
		if e.hdr.Size > maxText {
			return errors.New("that message is too long to show; save it as a file and unlock the file")
		}
		_, err := io.Copy(&text, r)
		return damaged(err)
	})
	if err != nil {
		return "", err
	}
	return text.String(), nil
}

// openLocked opens a locked file, which may also be a saved text message.
func openLocked(path string) (src io.Reader, size int64, closer io.Closer, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, 0, nil, errors.Join(engine.ErrNotMEE216, err)
	}
	if st.Size() <= maxArmored {
		start := make([]byte, 512)
		n, _ := f.ReadAt(start, 0)
		// Some editors put a byte order mark at the start of a text file.
		head := strings.TrimPrefix(string(start[:n]), string(rune(0xFEFF)))
		if strings.HasPrefix(strings.TrimSpace(head), armorBegin) {
			all, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				return nil, 0, nil, err
			}
			sealed, err := unarmor(string(all))
			if err != nil {
				return nil, 0, nil, err
			}
			return bytes.NewReader(sealed), int64(len(sealed)), io.NopCloser(nil), nil
		}
	}
	return f, st.Size(), f, nil
}
