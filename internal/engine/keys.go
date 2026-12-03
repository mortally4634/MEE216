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
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"io"
	"runtime/debug"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"
)

// KDFParams are the Argon2id settings that turn a password into a key.
type KDFParams struct {
	Time      uint32 // passes over memory
	MemoryKiB uint32
	Threads   uint8
}

// Limits applied to settings read from a file, so that a hostile file cannot
// make MEE216 use unbounded memory or time.
const (
	maxTime      = 20
	maxMemoryKiB = 2 << 20 // 2 GiB
	maxThreads   = 16
)

func (p KDFParams) validate() error {
	if p.Time < 1 || p.Time > maxTime || p.Threads < 1 || p.Threads > maxThreads ||
		p.MemoryKiB < 8*uint32(p.Threads) || p.MemoryKiB > maxMemoryKiB {
		return ErrCorrupted
	}
	return nil
}

// Level is a named protection level: how costly each password guess is.
type Level int

const (
	LevelStandard Level = iota + 1 // 256 MiB per guess
	LevelHigh                      // 512 MiB per guess
	LevelMaximum                   // 1 GiB per guess
)

// Params returns the settings for l. Unknown values get the standard level.
func (l Level) Params() KDFParams {
	switch l {
	case LevelHigh:
		return KDFParams{Time: 4, MemoryKiB: 512 << 10, Threads: 4}
	case LevelMaximum:
		return KDFParams{Time: 4, MemoryKiB: 1 << 20, Threads: 4}
	default:
		return KDFParams{Time: 3, MemoryKiB: 256 << 10, Threads: 4}
	}
}

// passwordKey derives the key that protects the password slot.
func passwordKey(password string, keyfileDigest, salt []byte, p KDFParams) []byte {
	// The same text typed on different systems must give the same bytes.
	pw := norm.NFC.Bytes([]byte(password))
	var in bytes.Buffer
	in.WriteString("MEE216/v1/password")
	binary.Write(&in, binary.BigEndian, uint64(len(pw)))
	in.Write(pw)
	in.Write(keyfileDigest)
	defer clear(in.Bytes())
	defer clear(pw)
	key := argon2.IDKey(in.Bytes(), salt, p.Time, p.MemoryKiB, p.Threads, 64)
	// Hand the working memory back now. Left alone it would stay occupied while
	// the file is processed, and the next derivation would take as much again.
	if p.MemoryKiB >= 64<<10 {
		debug.FreeOSMemory()
	}
	return key
}

// KeyfileDigest reads a keyfile. Any non-empty file can serve as one.
func KeyfileDigest(r io.Reader) ([]byte, error) {
	h := sha512.New()
	n, err := io.Copy(h, r)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errors.New("the keyfile is empty")
	}
	return h.Sum(nil), nil
}

const (
	recoveryBytes    = 32
	recoveryChecksum = 3
	recoveryChars    = 56
	recoveryPrefix   = "MEE216"
)

// Crockford's base32 alphabet leaves out the easily confused I, L, O and U.
var recoveryEncoding = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

func recoveryCheck(key []byte) []byte {
	sum := sha256.Sum256(append([]byte("MEE216/v1/recovery-check"), key...))
	return sum[:recoveryChecksum]
}

// NewRecoveryKey returns a fresh random 256-bit key in a form people can copy.
func NewRecoveryKey() (string, error) {
	raw := make([]byte, recoveryBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	s := recoveryEncoding.EncodeToString(append(raw, recoveryCheck(raw)...))
	parts := []string{recoveryPrefix}
	for i := 0; i < len(s); i += 7 {
		parts = append(parts, s[i:i+7])
	}
	return strings.Join(parts, "-"), nil
}

// parseRecoveryKey accepts any spacing and letter case, and forgives O/0 and
// I/L/1 mix-ups. The checksum catches other typing mistakes.
func parseRecoveryKey(s string) ([]byte, error) {
	s = strings.ToUpper(strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return r == '-' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	}), ""))
	if len(s) == len(recoveryPrefix)+recoveryChars {
		s = strings.TrimPrefix(s, recoveryPrefix)
	}
	s = strings.NewReplacer("O", "0", "I", "1", "L", "1").Replace(s)
	if len(s) != recoveryChars {
		return nil, ErrBadRecoveryKey
	}
	b, err := recoveryEncoding.DecodeString(s)
	if err != nil || len(b) != recoveryBytes+recoveryChecksum ||
		!bytes.Equal(b[recoveryBytes:], recoveryCheck(b[:recoveryBytes])) {
		return nil, ErrBadRecoveryKey
	}
	return b[:recoveryBytes], nil
}

// CheckRecoveryKey reports whether s is a complete, correctly typed recovery key.
func CheckRecoveryKey(s string) error {
	_, err := parseRecoveryKey(s)
	return err
}
