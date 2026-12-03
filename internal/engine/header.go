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
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"io"
)

// The header layout is specified in docs/FORMAT.md.
const (
	magic         = "MEE216\x1a\x00"
	formatVersion = 1

	flagKeyfile  = 1 << 0
	flagRecovery = 1 << 1

	saltSize    = 32
	fileKeySize = 64
	prefixSize  = len(magic) + 1 + 1 + 4 + 4 + 1 + 3*saltSize
	slotSize    = fileKeySize + Layers*tagSize
	macSize     = sha512.Size

	passwordContext = "password-slot"
	recoveryContext = "recovery-slot"
	payloadContext  = "payload"
)

func headerSize(recovery bool) int {
	n := prefixSize + slotSize + macSize
	if recovery {
		n += slotSize
	}
	return n
}

// Info is what can be learned about a locked file without any secret.
type Info struct {
	Version      int
	Params       KDFParams
	NeedsKeyfile bool
	HasRecovery  bool
}

type header struct {
	info                            Info
	kdfSalt, fileSalt, recoverySalt []byte
	prefix, passwordSlot            []byte
	recoverySlot, mac, authed       []byte
}

func readHeader(r io.Reader) (*header, error) {
	prefix := make([]byte, prefixSize)
	n, err := io.ReadFull(r, prefix)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	if n < len(magic) || string(prefix[:len(magic)]) != magic {
		return nil, ErrNotMEE216
	}
	if n < prefixSize {
		return nil, ErrCorrupted
	}
	b := bytes.NewBuffer(prefix[len(magic):])
	version, _ := b.ReadByte()
	if version != formatVersion {
		return nil, ErrUnsupportedVersion
	}
	flags, _ := b.ReadByte()
	if flags&^(flagKeyfile|flagRecovery) != 0 {
		return nil, ErrCorrupted
	}
	h := &header{prefix: prefix, info: Info{
		Version:      int(version),
		NeedsKeyfile: flags&flagKeyfile != 0,
		HasRecovery:  flags&flagRecovery != 0,
	}}
	h.info.Params.Time = binary.BigEndian.Uint32(b.Next(4))
	h.info.Params.MemoryKiB = binary.BigEndian.Uint32(b.Next(4))
	h.info.Params.Threads, _ = b.ReadByte()
	if err := h.info.Params.validate(); err != nil {
		return nil, err
	}
	h.kdfSalt, h.fileSalt, h.recoverySalt = b.Next(saltSize), b.Next(saltSize), b.Next(saltSize)

	rest := make([]byte, headerSize(h.info.HasRecovery)-prefixSize)
	if _, err := io.ReadFull(r, rest); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, ErrCorrupted
		}
		return nil, err
	}
	h.authed = append(bytes.Clone(prefix), rest[:len(rest)-macSize]...)
	h.mac = rest[len(rest)-macSize:]
	h.passwordSlot = rest[:slotSize]
	if h.info.HasRecovery {
		h.recoverySlot = rest[slotSize : 2*slotSize]
	}
	return h, nil
}

// Inspect reads the public part of a locked file's header.
func Inspect(r io.Reader) (Info, error) {
	h, err := readHeader(r)
	if err != nil {
		return Info{}, err
	}
	return h.info, nil
}

func headerMAC(fileKey, fileSalt, authed []byte) ([]byte, error) {
	k, err := hkdf.Key(sha512.New, fileKey, fileSalt, "MEE216/v1/header-mac", macSize)
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha512.New, k)
	m.Write(authed)
	return m.Sum(nil), nil
}

// payloadAD ties every payload chunk to this file's header settings.
func payloadAD(prefix []byte) []byte {
	sum := sha512.Sum512(prefix)
	return sum[:]
}

// sealSlot encrypts the file key under secret, through all 16 layers.
func sealSlot(secret, salt, prefix, fileKey []byte, context string) ([]byte, error) {
	c, err := newCascade(secret, salt, context)
	if err != nil {
		return nil, err
	}
	return c.seal(nil, fileKey, 0, true, prefix), nil
}

func openSlot(secret, salt, prefix, slot []byte, context string) ([]byte, error) {
	c, err := newCascade(secret, salt, context)
	if err != nil {
		return nil, err
	}
	k, err := c.open(slot, 0, true, prefix)
	if err != nil {
		return nil, ErrWrongCredentials
	}
	return k, nil
}

// newHeader creates a fresh file key and the header that protects it. It returns
// the header bytes, its prefix and the cascade for the payload.
func newHeader(o Options) (raw, prefix []byte, c *cascade, err error) {
	if o.Password == "" {
		return nil, nil, nil, ErrPasswordRequired
	}
	if err := o.Params.validate(); err != nil {
		return nil, nil, nil, errors.New("invalid protection settings")
	}
	var recovery []byte
	if o.RecoveryKey != "" {
		if recovery, err = parseRecoveryKey(o.RecoveryKey); err != nil {
			return nil, nil, nil, err
		}
	}
	random := make([]byte, 3*saltSize+fileKeySize)
	if _, err := rand.Read(random); err != nil {
		return nil, nil, nil, err
	}
	salts, fileKey := random[:3*saltSize], random[3*saltSize:]
	defer clear(fileKey)
	kdfSalt, fileSalt, recoverySalt := salts[:saltSize], salts[saltSize:2*saltSize], salts[2*saltSize:]

	var flags byte
	if len(o.KeyfileDigest) > 0 {
		flags |= flagKeyfile
	}
	if recovery != nil {
		flags |= flagRecovery
	}
	prefix = append([]byte(magic), formatVersion, flags)
	prefix = binary.BigEndian.AppendUint32(prefix, o.Params.Time)
	prefix = binary.BigEndian.AppendUint32(prefix, o.Params.MemoryKiB)
	prefix = append(prefix, o.Params.Threads)
	prefix = append(prefix, salts...)

	kek := passwordKey(o.Password, o.KeyfileDigest, kdfSalt, o.Params)
	defer clear(kek)
	slot, err := sealSlot(kek, kdfSalt, prefix, fileKey, passwordContext)
	if err != nil {
		return nil, nil, nil, err
	}
	raw = append(bytes.Clone(prefix), slot...)
	if recovery != nil {
		slot, err := sealSlot(recovery, recoverySalt, prefix, fileKey, recoveryContext)
		if err != nil {
			return nil, nil, nil, err
		}
		raw = append(raw, slot...)
	}
	mac, err := headerMAC(fileKey, fileSalt, raw)
	if err != nil {
		return nil, nil, nil, err
	}
	raw = append(raw, mac...)
	c, err = newCascade(fileKey, fileSalt, payloadContext)
	return raw, prefix, c, err
}

// unlock recovers the payload cascade from a parsed header.
func (h *header) unlock(cr Credentials) (*cascade, error) {
	var fileKey []byte
	if cr.RecoveryKey != "" {
		if !h.info.HasRecovery {
			return nil, ErrNoRecovery
		}
		secret, err := parseRecoveryKey(cr.RecoveryKey)
		if err != nil {
			return nil, err
		}
		if fileKey, err = openSlot(secret, h.recoverySalt, h.prefix, h.recoverySlot, recoveryContext); err != nil {
			return nil, err
		}
	} else {
		if cr.Password == "" {
			return nil, ErrPasswordRequired
		}
		var digest []byte
		if h.info.NeedsKeyfile {
			if len(cr.KeyfileDigest) == 0 {
				return nil, ErrKeyfileRequired
			}
			digest = cr.KeyfileDigest
		}
		kek := passwordKey(cr.Password, digest, h.kdfSalt, h.info.Params)
		defer clear(kek)
		var err error
		if fileKey, err = openSlot(kek, h.kdfSalt, h.prefix, h.passwordSlot, passwordContext); err != nil {
			return nil, err
		}
	}
	defer clear(fileKey)
	want, err := headerMAC(fileKey, h.fileSalt, h.authed)
	if err != nil {
		return nil, err
	}
	if !hmac.Equal(want, h.mac) {
		return nil, ErrCorrupted
	}
	return newCascade(fileKey, h.fileSalt, payloadContext)
}
