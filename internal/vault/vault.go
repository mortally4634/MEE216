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

// Package vault locks and unlocks files, folders and text messages. Its rules:
// never overwrite, never release unverified output, and never delete an
// original that is not safely inside a checked locked copy.
package vault

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"mee216/internal/engine"
)

// Ext is the file name ending of locked files.
const Ext = ".mee216"

const (
	partialPrefix = ".mee216-partial-"
	keyfileSize   = 64
)

// Progress reports how far an operation is, in bytes, and what it is reading.
type Progress func(done, total int64, current string)

// LockOptions say how to lock something.
type LockOptions struct {
	Password       string
	Keyfile        string // path, optional
	RecoveryKey    string // from engine.NewRecoveryKey, optional
	DestDir        string // default: next to the original
	Params         engine.KDFParams
	HideName       bool // give the locked file a random name
	DeleteOriginal bool // remove originals after the locked copy is checked
	Progress       Progress

	// Set only by tests, to simulate events during the operation.
	beforeVerify func(path string)
	beforeDelete func()
}

// OpenOptions say how to open something.
type OpenOptions struct {
	Password    string
	Keyfile     string
	RecoveryKey string
	DestDir     string // default: next to the locked file
	Progress    Progress
}

// Result describes what Lock or Unlock produced.
type Result struct {
	Output          string
	Skipped         []string // items left out of a locked folder (links and the like)
	OriginalDeleted bool
	Warning         string
}

// Summary describes the contents of a locked file.
type Summary struct {
	Name     string `json:"name"`
	IsFolder bool   `json:"isFolder"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
}

func (o LockOptions) engineOptions() (engine.Options, error) {
	e := engine.Options{Params: o.Params, Password: o.Password, RecoveryKey: o.RecoveryKey}
	if e.Params == (engine.KDFParams{}) {
		e.Params = engine.LevelStandard.Params()
	}
	if o.Password == "" {
		return e, engine.ErrPasswordRequired
	}
	var err error
	e.KeyfileDigest, err = digestKeyfile(o.Keyfile)
	return e, err
}

func (o OpenOptions) credentials() (engine.Credentials, error) {
	c := engine.Credentials{Password: o.Password, RecoveryKey: o.RecoveryKey}
	var err error
	c.KeyfileDigest, err = digestKeyfile(o.Keyfile)
	return c, err
}

func digestKeyfile(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read the keyfile: %w", err)
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("the keyfile must be an ordinary file")
	}
	d, err := engine.KeyfileDigest(f)
	if err != nil {
		return nil, fmt.Errorf("cannot use the keyfile: %w", err)
	}
	return d, nil
}

// NewKeyfile writes a new random keyfile. It refuses to replace any file.
func NewKeyfile(path string) error {
	b := make([]byte, keyfileSize)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		os.Remove(path)
	}
	return err
}

// Inspect reads what a locked file says about itself without any secret.
func Inspect(path string) (engine.Info, error) {
	src, _, closer, err := openLocked(path)
	if err != nil {
		return engine.Info{}, err
	}
	defer closer.Close()
	return engine.Inspect(src)
}

// numbered returns name for n == 0, and "stem (n).ext" otherwise.
func numbered(name string, n int, isDir bool) string {
	if n == 0 {
		return name
	}
	ext := ""
	if !isDir {
		ext = filepath.Ext(name)
		if ext == name { // a dot file such as ".env" has no extension
			ext = ""
		}
	}
	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext)
}

const maxNumbered = 10_000

// moveWithoutOverwrite renames the finished temporary item to dir/name, adding a
// number if that name is taken, and returns the path used.
func moveWithoutOverwrite(temp, dir, name string, isDir bool) (string, error) {
	for n := range maxNumbered {
		dest := filepath.Join(dir, numbered(name, n, isDir))
		if isDir {
			if _, err := os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return dest, rename(temp, dest)
		}
		// Claim the name first so that nothing can appear there in between.
		claim, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			if _, statErr := os.Lstat(dest); statErr == nil {
				continue // a folder has this name
			}
			return "", err
		}
		claim.Close()
		if err := rename(temp, dest); err != nil {
			os.Remove(dest)
			return "", err
		}
		return dest, nil
	}
	return "", fmt.Errorf("too many files are already named like %q", name)
}

// rename is os.Rename, retried briefly on Windows, where virus scanners and
// search indexers often hold a freshly written item for a moment.
func rename(from, to string) error {
	err := os.Rename(from, to)
	for wait := 20 * time.Millisecond; runtime.GOOS == "windows" &&
		errors.Is(err, fs.ErrPermission) && wait < 2*time.Second; wait *= 2 {
		time.Sleep(wait)
		err = os.Rename(from, to)
	}
	return err
}

// syncDir asks the system to record a folder's contents on disk. Windows offers
// no way to do this for folders.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// ctxReader stops a copy as soon as the operation is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// meter counts bytes read and reports progress.
type meter struct {
	r       io.Reader
	done    *int64
	total   int64
	current string
	report  Progress
}

func (m meter) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	*m.done += int64(n)
	if n > 0 && m.report != nil {
		m.report(*m.done, m.total, m.current)
	}
	return n, err
}
