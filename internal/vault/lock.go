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
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"mee216/internal/engine"
)

type item struct {
	path    string // on disk
	name    string // in the archive
	info    fs.FileInfo
	content []byte // SHA-256 of what was archived, files only
}

// scan lists what locking source would include.
func scan(source, rootName string) (items []*item, skipped []string, total int64, err error) {
	st, err := os.Stat(source)
	if err != nil {
		return nil, nil, 0, err
	}
	if st.Mode().IsRegular() {
		return []*item{{path: source, name: rootName, info: st}}, nil, st.Size(), nil
	}
	if !st.IsDir() {
		return nil, nil, 0, fmt.Errorf("%s is not a file or folder", source)
	}
	// Resolve a linked top folder so that its contents are walked.
	walkRoot, err := filepath.EvalSymlinks(source)
	if err != nil {
		return nil, nil, 0, err
	}
	// Some kinds of folder link cannot be followed this way. Refuse them rather
	// than produce an empty copy.
	if top, err := os.Lstat(walkRoot); err != nil || !top.IsDir() {
		return nil, nil, 0, errors.Join(fmt.Errorf("%s is a link to a folder; choose the real folder instead", source), err)
	}
	err = filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(walkRoot, p)
		if err != nil {
			return err
		}
		if strings.Count(rel, string(filepath.Separator)) >= maxDepth-1 {
			return errors.New("the folders are nested too deeply to lock")
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			skipped = append(skipped, filepath.Join(source, rel))
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		items = append(items, &item{path: p, name: path.Join(rootName, filepath.ToSlash(rel)), info: info})
		if !d.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return items, skipped, total, err
}

func sameFile(a, b string) bool {
	as, errA := os.Stat(a)
	bs, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(as, bs)
}

// within reports whether p is dir or lies inside it.
func within(p, dir string) bool {
	ds, err := os.Stat(dir)
	if err != nil {
		return false
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	// Compare identities, which also copes with case-insensitive file systems.
	for {
		if st, err := os.Stat(p); err == nil && os.SameFile(st, ds) {
			return true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}

// Lock writes a locked copy of a file or folder.
func Lock(ctx context.Context, source string, o LockOptions) (Result, error) {
	var res Result
	source, err := filepath.Abs(source)
	if err != nil {
		return res, err
	}
	name := filepath.Base(source)
	if !validName(name) || source == filepath.Dir(source) {
		return res, errors.New("a whole drive cannot be locked; choose a folder inside it")
	}
	if o.Keyfile != "" && within(o.Keyfile, source) {
		return res, errors.New("the keyfile is inside what you are locking, so the result could never be opened; move the keyfile elsewhere")
	}
	dest := o.DestDir
	if dest == "" {
		dest = filepath.Dir(source)
	}
	st, err := os.Stat(source)
	if err != nil {
		return res, err
	}
	if st.IsDir() && within(dest, source) {
		return res, errors.New("the locked file cannot be saved inside the folder being locked")
	}
	if o.DeleteOriginal {
		lst, err := os.Lstat(source)
		if err != nil {
			return res, err
		}
		if !lst.Mode().IsRegular() && !lst.IsDir() {
			return res, errors.New("originals are never deleted through a link; choose the real file or folder")
		}
	}
	items, skipped, total, err := scan(source, name)
	if err != nil {
		return res, err
	}
	res.Skipped = skipped
	kind := kindFile
	if st.IsDir() {
		kind = kindFolder
	}

	temp, err := writeLocked(ctx, dest, meta{V: 1, Kind: kind, Name: name}, o, func(tw *tar.Writer) error {
		var done int64
		for _, it := range items {
			if err := addItem(ctx, tw, it, &done, total, o.Progress); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	defer os.Remove(temp) // no effect once the file has been moved into place

	if o.DeleteOriginal {
		if o.beforeVerify != nil {
			o.beforeVerify(temp)
		}
		if err := checkCopy(ctx, temp, o, items); err != nil {
			return res, fmt.Errorf("the locked copy failed its check, so nothing was deleted: %w", err)
		}
	}
	if res.Output, err = finishLocked(temp, dest, name, o.HideName); err != nil {
		return res, err
	}
	if o.DeleteOriginal {
		if o.beforeDelete != nil {
			o.beforeDelete()
		}
		// Make sure the new file's name is on disk before anything is removed.
		if err := syncDir(dest); err != nil {
			res.Warning = "the originals were kept, because the new file could not be confirmed as saved"
			return res, nil
		}
		res.OriginalDeleted, res.Warning = removeOriginals(source, items)
	}
	return res, nil
}

// LockStream locks data that arrives as a stream, such as a file dropped onto
// the app. o.DestDir must be set.
func LockStream(ctx context.Context, name string, size int64, src io.Reader, o LockOptions) (Result, error) {
	var res Result
	// Only the last element of the supplied name is used, whichever slash it has.
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	if !validName(name) {
		return res, errors.New("that file name cannot be used")
	}
	if o.DestDir == "" || size < 0 {
		return res, errors.New("a destination folder and size are required")
	}
	temp, err := writeLocked(ctx, o.DestDir, meta{V: 1, Kind: kindFile, Name: name}, o, func(tw *tar.Writer) error {
		var done int64
		return addStream(tw, name, size, 0o644, time.Now(),
			meter{ctxReader{ctx, src}, &done, size, name, o.Progress})
	})
	if err != nil {
		return res, err
	}
	defer os.Remove(temp)
	res.Output, err = finishLocked(temp, o.DestDir, name, o.HideName)
	return res, err
}

func addStream(tw *tar.Writer, name string, size int64, mode fs.FileMode, modified time.Time, r io.Reader) error {
	err := tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg, Name: name, Size: size, Mode: int64(mode.Perm()),
		ModTime: modified, Format: tar.FormatPAX,
	})
	if err != nil {
		return err
	}
	if _, err := io.CopyN(tw, r, size); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%s ended early (it may have changed while being locked)", name)
		}
		return err
	}
	return nil
}

func addItem(ctx context.Context, tw *tar.Writer, it *item, done *int64, total int64, report Progress) error {
	if it.info.IsDir() {
		return tw.WriteHeader(&tar.Header{
			Typeflag: tar.TypeDir, Name: it.name + "/", Mode: int64(it.info.Mode().Perm()),
			ModTime: it.info.ModTime(), Format: tar.FormatPAX,
		})
	}
	f, err := os.Open(it.path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	src := meter{io.TeeReader(ctxReader{ctx, f}, h), done, total, it.name, report}
	if err := addStream(tw, it.name, it.info.Size(), it.info.Mode(), it.info.ModTime(), src); err != nil {
		return err
	}
	var more [1]byte
	if n, _ := f.Read(more[:]); n > 0 {
		return fmt.Errorf("%s changed while it was being locked; close other programs using it and try again", it.path)
	}
	it.content = h.Sum(nil)
	return nil
}

// writeLocked creates a complete locked file under a temporary name.
func writeLocked(ctx context.Context, dir string, m meta, o LockOptions, body func(*tar.Writer) error) (temp string, err error) {
	eo, err := o.engineOptions()
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, partialPrefix+"*")
	if err != nil {
		return "", fmt.Errorf("cannot save into %s: %w", dir, err)
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err != nil {
			os.Remove(f.Name())
			temp = ""
		}
	}()
	if err := sealInto(ctx, f, eo, m, body); err != nil {
		return "", err
	}
	return f.Name(), f.Sync()
}

func sealInto(ctx context.Context, dst io.Writer, eo engine.Options, m meta, body func(*tar.Writer) error) error {
	w, err := engine.NewWriter(ctx, dst, eo)
	if err != nil {
		return err
	}
	if err := writeMeta(w, m); err != nil {
		return err
	}
	tw := tar.NewWriter(w)
	if err := body(tw); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return w.Close()
}

func finishLocked(temp, dir, name string, hide bool) (string, error) {
	if hide {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		name = hex.EncodeToString(b)
	}
	// Keep within the 255-byte file name limit common to file systems.
	for len(name) > 200 {
		r := []rune(name)
		name = string(r[:len(r)-1])
	}
	return moveWithoutOverwrite(temp, dir, name+Ext, false)
}

// checkCopy reads the new locked file back from disk and compares every file in
// it with what was read from the original.
func checkCopy(ctx context.Context, locked string, o LockOptions, items []*item) error {
	f, err := os.Open(locked)
	if err != nil {
		return err
	}
	defer f.Close()
	p, err := open(ctx, f, OpenOptions{Password: o.Password, Keyfile: o.Keyfile})
	if err != nil {
		return err
	}
	want := map[string][]byte{}
	for _, it := range items {
		if !it.info.IsDir() {
			want[it.name] = it.content
		}
	}
	err = p.each(func(e entry, r io.Reader) error {
		if e.hdr.Typeflag == tar.TypeDir {
			return nil
		}
		h := sha256.New()
		if _, err := io.Copy(h, r); err != nil {
			return err
		}
		if !bytes.Equal(h.Sum(nil), want[e.hdr.Name]) {
			return engine.ErrCorrupted
		}
		delete(want, e.hdr.Name)
		return nil
	})
	if err == nil && len(want) != 0 {
		err = engine.ErrCorrupted
	}
	return err
}

// removeOriginals deletes exactly the files that are in the checked copy and are
// still unchanged, then any folders left empty.
func removeOriginals(source string, items []*item) (all bool, warning string) {
	kept := 0
	for _, it := range items {
		if it.info.IsDir() {
			continue
		}
		if !unchanged(it) || os.Remove(it.path) != nil {
			kept++
		}
	}
	// Children come after parents, so walk backwards. Remove fails on a folder
	// that still holds something, which is what we want.
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].info.IsDir() {
			os.Remove(items[i].path)
		}
	}
	// A linked top folder is left as a link; only its contents were handled.
	if _, err := os.Lstat(source); errors.Is(err, fs.ErrNotExist) {
		return true, ""
	}
	if kept > 0 {
		return false, fmt.Sprintf("%d file(s) changed or could not be removed, so they were kept", kept)
	}
	return false, "some items that are not in the locked file were kept"
}

func unchanged(it *item) bool {
	st, err := os.Lstat(it.path)
	if err != nil {
		return false
	}
	if !st.Mode().IsRegular() {
		// A top-level link: leave both the link and its target alone.
		return false
	}
	f, err := os.Open(it.path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return bytes.Equal(h.Sum(nil), it.content)
}

// ChangePassword locks an existing locked file again with new settings and then
// replaces it. The contents are never written to disk unencrypted.
func ChangePassword(ctx context.Context, locked string, old OpenOptions, o LockOptions) error {
	eo, err := o.engineOptions()
	if err != nil {
		return err
	}
	if o.Keyfile != "" && sameFile(o.Keyfile, locked) {
		return errors.New("a file cannot be its own keyfile; choose a different keyfile")
	}
	// Replace the file itself, not a link that points to it.
	if locked, err = filepath.EvalSymlinks(locked); err != nil {
		return err
	}
	src, size, closer, err := openLocked(locked)
	if err != nil {
		return err
	}
	defer closer.Close()
	var done int64
	p, err := open(ctx, meter{src, &done, size, filepath.Base(locked), old.Progress}, old)
	if err != nil {
		return err
	}
	if p.meta.Kind == kindText {
		return errors.New("this is a saved message; unlock it and lock it again with the new password")
	}
	f, err := os.CreateTemp(filepath.Dir(locked), partialPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = func() error {
		w, err := engine.NewWriter(ctx, f, eo)
		if err != nil {
			return err
		}
		if err := writeMeta(w, p.meta); err != nil {
			return err
		}
		if _, err := io.Copy(w, p.raw); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		return f.Sync()
	}()
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	// Prove the replacement opens before giving up the original.
	if _, err := Verify(ctx, f.Name(), OpenOptions{Password: o.Password, Keyfile: o.Keyfile}); err != nil {
		return fmt.Errorf("the new copy failed its check, so the file was left unchanged: %w", err)
	}
	closer.Close() // Windows cannot replace a file that is still open
	return rename(f.Name(), locked)
}
