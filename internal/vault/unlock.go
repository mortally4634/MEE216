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
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"mee216/internal/engine"
)

// open authenticates the header and description of a locked stream.
func open(ctx context.Context, src io.Reader, o OpenOptions) (*payload, error) {
	cr, err := o.credentials()
	if err != nil {
		return nil, err
	}
	r, err := engine.NewReader(ctx, src, cr)
	if err != nil {
		return nil, err
	}
	return readPayload(r)
}

// Unlock restores the contents of a locked file.
func Unlock(ctx context.Context, locked string, o OpenOptions) (Result, error) {
	src, size, closer, err := openLocked(locked)
	if err != nil {
		return Result{}, err
	}
	defer closer.Close()
	if o.DestDir == "" {
		o.DestDir = filepath.Dir(locked)
	}
	return UnlockStream(ctx, src, size, o)
}

// UnlockStream restores locked data arriving as a stream into o.DestDir.
// Everything is built in a temporary folder and moved into place only after the
// whole stream has proven genuine.
func UnlockStream(ctx context.Context, src io.Reader, size int64, o OpenOptions) (res Result, err error) {
	if o.DestDir == "" {
		return res, errors.New("a destination folder is required")
	}
	var done int64
	m := &meter{src, &done, size, "", o.Progress}
	p, err := open(ctx, m, o)
	if err != nil {
		return res, err
	}
	temp, err := os.MkdirTemp(o.DestDir, partialPrefix+"*")
	if err != nil {
		return res, err
	}
	defer func() {
		if rmErr := os.RemoveAll(temp); rmErr != nil && err != nil {
			err = errors.Join(err, rmErr)
		}
	}()
	root, err := os.OpenRoot(temp) // confines every write to the temporary folder
	if err != nil {
		return res, err
	}
	defer root.Close()

	x := extractor{root: root, dirs: map[string]string{}}
	if err := p.each(x.add); err != nil {
		return res, err
	}
	top := x.top
	if p.meta.Kind == kindFolder {
		if top, err = x.dir([]string{p.meta.Name}); err != nil {
			return res, err
		}
	}
	x.restoreFolderTimes()
	if err := root.Close(); err != nil {
		return res, err
	}
	if o.Progress != nil {
		o.Progress(size, size, "")
	}
	res.Output, err = moveWithoutOverwrite(filepath.Join(temp, top), o.DestDir, top, p.meta.Kind == kindFolder)
	return res, err
}

type extractor struct {
	root  *os.Root
	dirs  map[string]string // archive folder path -> folder created on disk
	times []folderTime
	top   string // name of the single file, for file and text contents
}

type folderTime struct {
	path string
	at   time.Time
}

// dir creates (once) and returns the folder for an archive path.
func (x *extractor) dir(parts []string) (string, error) {
	key := strings.Join(parts, "/")
	if d, ok := x.dirs[key]; ok {
		return d, nil
	}
	parent := "."
	if len(parts) > 1 {
		var err error
		if parent, err = x.dir(parts[:len(parts)-1]); err != nil {
			return "", err
		}
	}
	name := safeName(parts[len(parts)-1], runtime.GOOS)
	for n := range maxNumbered {
		p := filepath.Join(parent, numbered(name, n, true))
		err := x.root.Mkdir(p, 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue // two names that this file system treats as one
		}
		if err != nil {
			return "", err
		}
		x.dirs[key] = p
		return p, nil
	}
	return "", engine.ErrCorrupted
}

func (x *extractor) add(e entry, r io.Reader) error {
	if e.hdr.Typeflag == tar.TypeDir {
		p, err := x.dir(e.parts)
		if err != nil {
			return err
		}
		x.times = append(x.times, folderTime{p, e.hdr.ModTime})
		// Owner access is always kept; special permission bits are dropped.
		return x.root.Chmod(p, fs.FileMode(e.hdr.Mode).Perm()|0o700)
	}
	parent := "."
	if len(e.parts) > 1 {
		var err error
		if parent, err = x.dir(e.parts[:len(e.parts)-1]); err != nil {
			return err
		}
	}
	name := safeName(e.parts[len(e.parts)-1], runtime.GOOS)
	perm := fs.FileMode(e.hdr.Mode).Perm() | 0o600
	for n := range maxNumbered {
		p := filepath.Join(parent, numbered(name, n, false))
		f, err := x.root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
			return damaged(err)
		}
		x.top = p
		// A file system that cannot store times is no reason to fail.
		_ = x.root.Chtimes(p, time.Time{}, e.hdr.ModTime)
		return nil
	}
	return engine.ErrCorrupted
}

// restoreFolderTimes runs last, because writing into a folder updates its time.
func (x *extractor) restoreFolderTimes() {
	for _, t := range slices.Backward(x.times) {
		_ = x.root.Chtimes(t.path, time.Time{}, t.at)
	}
}

var windowsDevices = []string{"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
	"COM0", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
	"COM¹", "COM²", "COM³", "LPT0", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6",
	"LPT7", "LPT8", "LPT9", "LPT¹", "LPT²", "LPT³"}

// safeName adapts a file name from another system to what goos can store.
func safeName(name, goos string) string {
	if goos != "windows" {
		return name
	}
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"|?*\/`, r) {
			return '_'
		}
		return r
	}, name)
	// Windows silently drops trailing dots and spaces.
	trimmed := strings.TrimRight(name, ". ")
	name = trimmed + strings.Repeat("_", len(name)-len(trimmed))
	stem, _, _ := strings.Cut(name, ".")
	if slices.Contains(windowsDevices, strings.ToUpper(strings.TrimRight(stem, " "))) {
		name = "_" + name
	}
	return name
}

// Verify checks that every byte of a locked file is intact and the secrets work,
// without writing anything.
func Verify(ctx context.Context, locked string, o OpenOptions) (Summary, error) {
	src, size, closer, err := openLocked(locked)
	if err != nil {
		return Summary{}, err
	}
	defer closer.Close()
	return VerifyStream(ctx, src, size, o)
}

// VerifyStream is Verify for data arriving as a stream.
func VerifyStream(ctx context.Context, src io.Reader, size int64, o OpenOptions) (Summary, error) {
	var done int64
	p, err := open(ctx, meter{src, &done, size, "", o.Progress}, o)
	if err != nil {
		return Summary{}, err
	}
	s := Summary{Name: p.meta.Name, IsFolder: p.meta.Kind == kindFolder}
	err = p.each(func(e entry, r io.Reader) error {
		if e.hdr.Typeflag == tar.TypeDir {
			return nil
		}
		n, err := io.Copy(io.Discard, r)
		s.Files++
		s.Bytes += n
		return damaged(err)
	})
	if err != nil {
		return Summary{}, err
	}
	return s, nil
}
