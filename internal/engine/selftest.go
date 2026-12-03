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
	_ "embed"
	"errors"
	"io"
)

// knownAnswer is a locked sample written by the first format version 1 release.
//
//go:embed testdata/v1.mee216
var knownAnswer []byte

const (
	knownPassword = "golden password"
	knownPlain    = "MEE216 format version 1 must stay readable.\n"
)

// SelfTest checks that this copy of the program encrypts, decrypts and detects
// tampering correctly on this computer.
func SelfTest(ctx context.Context) error {
	read := func(sealed []byte, password string) ([]byte, error) {
		r, err := NewReader(ctx, bytes.NewReader(sealed), Credentials{Password: password})
		if err != nil {
			return nil, err
		}
		return io.ReadAll(r)
	}
	got, err := read(knownAnswer, knownPassword)
	if err != nil {
		return err
	}
	if string(got) != knownPlain {
		return errors.New("self-test: a known file decrypted wrongly")
	}

	plain := bytes.Repeat([]byte("MEE216 self-test "), 10_000)
	var sealed bytes.Buffer
	w, err := NewWriter(ctx, &sealed, Options{
		Params:   KDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
		Password: knownPassword,
	})
	if err != nil {
		return err
	}
	if _, err := w.Write(plain); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if got, err = read(sealed.Bytes(), knownPassword); err != nil || !bytes.Equal(got, plain) {
		return errors.Join(errors.New("self-test: a fresh file did not decrypt"), err)
	}
	damagedCopy := bytes.Clone(sealed.Bytes())
	damagedCopy[len(damagedCopy)/2] ^= 1
	if _, err := read(damagedCopy, knownPassword); !errors.Is(err, ErrCorrupted) {
		return errors.New("self-test: tampering was not detected")
	}
	return ctx.Err()
}
