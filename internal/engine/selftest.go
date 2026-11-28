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
