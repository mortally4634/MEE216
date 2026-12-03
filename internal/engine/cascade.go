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
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha512"
	"encoding/binary"
	"fmt"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/nacl/secretbox"
	"golang.org/x/crypto/twofish"
)

// Layers is the number of independent encryption layers on all protected data.
const Layers = 16

const (
	tagSize      = 16 // every layer adds one authentication tag
	layerKeySize = 32
)

type suite struct {
	name string
	make func(key []byte) (cipher.AEAD, error)
}

// The four established ciphers. Layer i (counting from 0, innermost) uses
// suites[i%4], so each is applied four times with unrelated keys.
var suites = [4]suite{
	{"AES-256-GCM", func(k []byte) (cipher.AEAD, error) {
		b, err := aes.NewCipher(k)
		if err != nil {
			return nil, err
		}
		return cipher.NewGCM(b)
	}},
	{"XChaCha20-Poly1305", chacha20poly1305.NewX},
	{"Twofish-256-GCM", func(k []byte) (cipher.AEAD, error) {
		b, err := twofish.NewCipher(k)
		if err != nil {
			return nil, err
		}
		return cipher.NewGCM(b)
	}},
	{"XSalsa20-Poly1305", newSecretbox},
}

// secretboxAEAD adapts NaCl secretbox. It has no associated-data input; the
// other twelve layers bind that data.
type secretboxAEAD struct{ key [32]byte }

func newSecretbox(k []byte) (cipher.AEAD, error) {
	if len(k) != 32 {
		return nil, fmt.Errorf("secretbox key must be 32 bytes")
	}
	s := &secretboxAEAD{}
	copy(s.key[:], k)
	return s, nil
}

func (*secretboxAEAD) NonceSize() int { return 24 }
func (*secretboxAEAD) Overhead() int  { return secretbox.Overhead }

func (s *secretboxAEAD) Seal(dst, nonce, plain, _ []byte) []byte {
	return secretbox.Seal(dst, plain, (*[24]byte)(nonce), &s.key)
}

func (s *secretboxAEAD) Open(dst, nonce, sealed, _ []byte) ([]byte, error) {
	out, ok := secretbox.Open(dst, sealed, (*[24]byte)(nonce), &s.key)
	if !ok {
		return nil, ErrCorrupted
	}
	return out, nil
}

// LayerNames lists the cipher of each layer, innermost first.
func LayerNames() []string {
	names := make([]string, Layers)
	for i := range names {
		names[i] = suites[i%len(suites)].name
	}
	return names
}

// deriveLayerKeys derives one unrelated key per layer with HKDF-SHA-512.
func deriveLayerKeys(secret, salt []byte, context string) [][]byte {
	keys := make([][]byte, Layers)
	for i, name := range LayerNames() {
		info := fmt.Sprintf("MEE216/v1/%s/layer/%02d/%s", context, i+1, name)
		k, err := hkdf.Key(sha512.New, secret, salt, info, layerKeySize)
		if err != nil {
			panic(err) // only possible for an absurd output length
		}
		keys[i] = k
	}
	return keys
}

type cascade struct{ layers []cipher.AEAD }

func newCascade(secret, salt []byte, context string) (*cascade, error) {
	c := &cascade{layers: make([]cipher.AEAD, Layers)}
	for i, k := range deriveLayerKeys(secret, salt, context) {
		a, err := suites[i%len(suites)].make(k)
		clear(k)
		if err != nil {
			return nil, err
		}
		c.layers[i] = a
	}
	return c, nil
}

// nonce encodes the position of a message. Keys are unique to one file and one
// purpose, so a counter never repeats under the same key.
func nonce(size int, counter uint64, final bool) []byte {
	n := make([]byte, size)
	binary.BigEndian.PutUint64(n, counter)
	if final {
		n[8] = 1
	}
	return n
}

// seal appends the 16-layer encryption of plain to dst.
func (c *cascade) seal(dst, plain []byte, counter uint64, final bool, ad []byte) []byte {
	size := len(plain) + Layers*tagSize
	a, b := make([]byte, 0, size), make([]byte, 0, size)
	cur := plain
	for _, l := range c.layers {
		cur = l.Seal(a[:0], nonce(l.NonceSize(), counter, final), cur, ad)
		a, b = b, a
	}
	return append(dst, cur...)
}

// open removes all 16 layers, outermost first, failing if any check fails.
func (c *cascade) open(sealed []byte, counter uint64, final bool, ad []byte) ([]byte, error) {
	if len(sealed) < Layers*tagSize {
		return nil, ErrCorrupted
	}
	a, b := make([]byte, 0, len(sealed)), make([]byte, 0, len(sealed))
	cur := sealed
	for i := len(c.layers) - 1; i >= 0; i-- {
		l := c.layers[i]
		out, err := l.Open(a[:0], nonce(l.NonceSize(), counter, final), cur, ad)
		if err != nil {
			return nil, ErrCorrupted
		}
		cur = out
		a, b = b, a
	}
	return cur, nil
}
