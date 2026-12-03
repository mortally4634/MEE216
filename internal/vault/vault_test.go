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
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mee216/internal/engine"
)

var ctx = context.Background()

var cheap = engine.KDFParams{Time: 1, MemoryKiB: 64, Threads: 1}

func lockOpts(pw string) LockOptions  { return LockOptions{Password: pw, Params: cheap} }
func openOpts(pw string) OpenOptions  { return OpenOptions{Password: pw} }
func into(pw, dir string) OpenOptions { return OpenOptions{Password: pw, DestDir: dir} }

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func TestLockAndUnlockFile(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	file := filepath.Join(src, "notes ünï.txt")
	write(t, file, "secret notes")
	when := time.Date(2020, 3, 4, 5, 6, 7, 0, time.UTC)
	if err := os.Chtimes(file, when, when); err != nil {
		t.Fatal(err)
	}

	res, err := Lock(ctx, file, lockOpts("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != file+Ext {
		t.Fatalf("output %q", res.Output)
	}
	if !exists(file) || res.OriginalDeleted {
		t.Fatal("original must be kept unless asked")
	}
	got, err := Unlock(ctx, res.Output, into("pw", out))
	if err != nil {
		t.Fatal(err)
	}
	if got.Output != filepath.Join(out, "notes ünï.txt") || read(t, got.Output) != "secret notes" {
		t.Fatalf("%+v", got)
	}
	st, _ := os.Stat(got.Output)
	if !st.ModTime().Equal(when) {
		t.Fatalf("modified time %v", st.ModTime())
	}
	if n := names(t, out); len(n) != 1 {
		t.Fatalf("leftovers: %v", n)
	}
	if n := names(t, src); len(n) != 2 {
		t.Fatalf("leftovers: %v", n)
	}
}

func TestLockAndUnlockFolder(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "photos")
	write(t, filepath.Join(dir, "a.txt"), "A")
	write(t, filepath.Join(dir, "deep", "er", "b.bin"), strings.Repeat("B", 300_000))
	write(t, filepath.Join(dir, "empty.txt"), "")
	if err := os.MkdirAll(filepath.Join(dir, "emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Lock(ctx, dir, lockOpts("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != dir+Ext {
		t.Fatalf("output %q", res.Output)
	}
	out := t.TempDir()
	got, err := Unlock(ctx, res.Output, into("pw", out))
	if err != nil {
		t.Fatal(err)
	}
	g := got.Output
	if g != filepath.Join(out, "photos") || read(t, filepath.Join(g, "a.txt")) != "A" ||
		len(read(t, filepath.Join(g, "deep", "er", "b.bin"))) != 300_000 ||
		read(t, filepath.Join(g, "empty.txt")) != "" || !exists(filepath.Join(g, "emptydir")) {
		t.Fatalf("folder not restored: %+v", got)
	}
	sum, err := Verify(ctx, res.Output, openOpts("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if sum.Name != "photos" || !sum.IsFolder || sum.Files != 3 || sum.Bytes != 300_001 {
		t.Fatalf("%+v", sum)
	}
}

func TestNothingIsEverOverwritten(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "a.txt")
	write(t, file, "new")
	write(t, file+Ext, "precious")
	res, err := Lock(ctx, file, lockOpts("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if read(t, file+Ext) != "precious" || res.Output != filepath.Join(src, "a.txt (1)"+Ext) {
		t.Fatalf("overwrote or misnamed: %q", res.Output)
	}
	write(t, file, "changed since")
	got, err := Unlock(ctx, res.Output, openOpts("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if read(t, file) != "changed since" || got.Output != filepath.Join(src, "a (1).txt") || read(t, got.Output) != "new" {
		t.Fatalf("%+v", got)
	}
}

func TestExistingFolderIsNotMergedInto(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	write(t, filepath.Join(dir, "f"), "1")
	res, err := Lock(ctx, dir, lockOpts("pw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Unlock(ctx, res.Output, openOpts("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Output != filepath.Join(root, "d (1)") {
		t.Fatalf("%q", got.Output)
	}
}

func TestFailedUnlockLeavesNothingBehind(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	file := filepath.Join(src, "big")
	write(t, file, strings.Repeat("x", 2_000_000))
	res, err := Lock(ctx, file, lockOpts("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Unlock(ctx, res.Output, into("nope", out)); !errors.Is(err, engine.ErrWrongCredentials) {
		t.Fatalf("%v", err)
	}
	b := []byte(read(t, res.Output))
	write(t, res.Output, string(b[:len(b)-100])) // truncate: fails late
	if _, err := Unlock(ctx, res.Output, into("pw", out)); !errors.Is(err, engine.ErrCorrupted) {
		t.Fatalf("%v", err)
	}
	if n := names(t, out); len(n) != 0 {
		t.Fatalf("unverified output left behind: %v", n)
	}
}

func TestCancelledLockLeavesNothingBehind(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "big")
	write(t, file, strings.Repeat("x", 8_000_000))
	c, cancel := context.WithCancel(ctx)
	o := lockOpts("pw")
	o.DeleteOriginal = true
	o.Progress = func(done, total int64, _ string) {
		if done > 0 {
			cancel()
		}
	}
	if _, err := Lock(c, file, o); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
	if n := names(t, src); len(n) != 1 || n[0] != "big" {
		t.Fatalf("%v", n)
	}
}

func TestProgressReachesTotal(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "f")
	write(t, file, strings.Repeat("x", 1_000_000))
	var done, total int64
	o := lockOpts("pw")
	o.Progress = func(d, tot int64, _ string) { done, total = d, tot }
	res, err := Lock(ctx, file, o)
	if err != nil {
		t.Fatal(err)
	}
	if done != 1_000_000 || total != 1_000_000 {
		t.Fatalf("lock %d/%d", done, total)
	}
	oo := into("pw", t.TempDir())
	oo.Progress = func(d, tot int64, _ string) { done, total = d, tot }
	if _, err := Unlock(ctx, res.Output, oo); err != nil {
		t.Fatal(err)
	}
	if done != total || total == 0 {
		t.Fatalf("unlock %d/%d", done, total)
	}
}

func TestHideName(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "salaries.xlsx")
	write(t, file, "x")
	o := lockOpts("pw")
	o.HideName = true
	res, err := Lock(ctx, file, o)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(filepath.Base(res.Output), "salaries") || !strings.HasSuffix(res.Output, Ext) {
		t.Fatalf("%q", res.Output)
	}
	if strings.Contains(read(t, res.Output), "salaries") {
		t.Fatal("name visible inside the locked file")
	}
	got, err := Unlock(ctx, res.Output, into("pw", t.TempDir()))
	if err != nil || filepath.Base(got.Output) != "salaries.xlsx" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestDeleteOriginalFile(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "f")
	write(t, file, "x")
	o := lockOpts("pw")
	o.DeleteOriginal = true
	res, err := Lock(ctx, file, o)
	if err != nil {
		t.Fatal(err)
	}
	if exists(file) || !res.OriginalDeleted || !exists(res.Output) {
		t.Fatalf("%+v", res)
	}
}

func TestDeleteOriginalFolder(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	write(t, filepath.Join(dir, "a"), "1")
	write(t, filepath.Join(dir, "sub", "b"), "2")
	o := lockOpts("pw")
	o.DeleteOriginal = true
	res, err := Lock(ctx, dir, o)
	if err != nil {
		t.Fatal(err)
	}
	if exists(dir) || !res.OriginalDeleted {
		t.Fatalf("%+v", res)
	}
}

func TestDeleteKeepsFilesThatChangedOrAppeared(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	write(t, filepath.Join(dir, "a"), "original")
	write(t, filepath.Join(dir, "b"), "stays same")
	o := lockOpts("pw")
	o.DeleteOriginal = true
	o.beforeDelete = func() {
		write(t, filepath.Join(dir, "a"), "edited!!")
		write(t, filepath.Join(dir, "new"), "arrived late")
	}
	res, err := Lock(ctx, dir, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.OriginalDeleted || res.Warning == "" {
		t.Fatalf("%+v", res)
	}
	if read(t, filepath.Join(dir, "a")) != "edited!!" || !exists(filepath.Join(dir, "new")) {
		t.Fatal("deleted work that is not in the locked file")
	}
	if exists(filepath.Join(dir, "b")) {
		t.Fatal("verified unchanged file should be removed")
	}
}

func TestOriginalKeptIfLockedCopyFailsVerification(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "f")
	write(t, file, strings.Repeat("x", 100_000))
	o := lockOpts("pw")
	o.DeleteOriginal = true
	o.beforeVerify = func(path string) {
		b := []byte(read(t, path))
		b[len(b)-5] ^= 1
		write(t, path, string(b))
	}
	if _, err := Lock(ctx, file, o); err == nil {
		t.Fatal("damaged copy accepted")
	}
	if !exists(file) || len(names(t, src)) != 1 {
		t.Fatalf("%v", names(t, src))
	}
}

func TestKeyfile(t *testing.T) {
	src := t.TempDir()
	keys := t.TempDir()
	kf := filepath.Join(keys, "my.key")
	if err := NewKeyfile(kf); err != nil {
		t.Fatal(err)
	}
	if len(read(t, kf)) != 64 {
		t.Fatal("keyfile size")
	}
	if err := NewKeyfile(kf); err == nil {
		t.Fatal("overwrote an existing keyfile")
	}
	file := filepath.Join(src, "f")
	write(t, file, "x")
	o := lockOpts("pw")
	o.Keyfile = kf
	res, err := Lock(ctx, file, o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(ctx, res.Output, openOpts("pw")); !errors.Is(err, engine.ErrKeyfileRequired) {
		t.Fatalf("%v", err)
	}
	oo := openOpts("pw")
	oo.Keyfile = kf
	if _, err := Verify(ctx, res.Output, oo); err != nil {
		t.Fatal(err)
	}
}

func TestKeyfileInsideLockedItemIsRefused(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	write(t, filepath.Join(dir, "k.key"), "key material")
	for _, source := range []string{dir, filepath.Join(dir, "k.key")} {
		o := lockOpts("pw")
		o.Keyfile = filepath.Join(dir, "k.key")
		o.DeleteOriginal = true
		if _, err := Lock(ctx, source, o); err == nil {
			t.Fatalf("locking %s would trap its own keyfile", source)
		}
	}
	if !exists(filepath.Join(dir, "k.key")) {
		t.Fatal("keyfile gone")
	}
}

func TestDestinationInsideSourceIsRefused(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	write(t, filepath.Join(dir, "sub", "f"), "x")
	for _, dest := range []string{dir, filepath.Join(dir, "sub")} {
		o := lockOpts("pw")
		o.DestDir = dest
		if _, err := Lock(ctx, dir, o); err == nil {
			t.Fatalf("saved into %s", dest)
		}
	}
}

func TestSymlinksAreSkippedAndReported(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	write(t, filepath.Join(dir, "f"), "x")
	write(t, filepath.Join(root, "outside"), "do not include or delete")
	if err := os.Symlink(filepath.Join(root, "outside"), filepath.Join(dir, "link")); err != nil {
		t.Skip("symlinks not permitted on this system")
	}
	o := lockOpts("pw")
	o.DeleteOriginal = true
	res, err := Lock(ctx, dir, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || res.OriginalDeleted || !exists(filepath.Join(root, "outside")) {
		t.Fatalf("%+v", res)
	}
}

func TestStreams(t *testing.T) {
	dir := t.TempDir()
	o := lockOpts("pw")
	o.DestDir = dir
	res, err := LockStream(ctx, "dropped.txt", 5, strings.NewReader("hello"), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != filepath.Join(dir, "dropped.txt"+Ext) {
		t.Fatalf("%q", res.Output)
	}
	sealed := read(t, res.Output)
	out := t.TempDir()
	got, err := UnlockStream(ctx, strings.NewReader(sealed), int64(len(sealed)), into("pw", out))
	if err != nil || read(t, got.Output) != "hello" {
		t.Fatalf("%+v %v", got, err)
	}
	sum, err := VerifyStream(ctx, strings.NewReader(sealed), int64(len(sealed)), openOpts("pw"))
	if err != nil || sum.Name != "dropped.txt" {
		t.Fatalf("%+v %v", sum, err)
	}
}

func TestShortUploadIsAnError(t *testing.T) {
	dir := t.TempDir()
	o := lockOpts("pw")
	o.DestDir = dir
	if _, err := LockStream(ctx, "f", 10, strings.NewReader("abc"), o); err == nil {
		t.Fatal("accepted a partial upload")
	}
	if len(names(t, dir)) != 0 {
		t.Fatal("partial output left")
	}
}

func TestStreamNameCannotEscape(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dest")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../evil", `..\evil`, "..", "", "/abs/evil"} {
		o := lockOpts("pw")
		o.DestDir = dir
		res, err := LockStream(ctx, name, 1, strings.NewReader("x"), o)
		if err == nil && filepath.Dir(res.Output) != dir {
			t.Fatalf("%q escaped to %q", name, res.Output)
		}
	}
}

// hostile builds a genuine locked file containing attacker-chosen archive entries.
func hostile(t *testing.T, kind, name string, entries ...tar.Header) string {
	t.Helper()
	var buf bytes.Buffer
	w, err := engine.NewWriter(ctx, &buf, engine.Options{Params: cheap, Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	meta := []byte(`{"v":1,"kind":"` + kind + `","name":"` + name + `"}`)
	binary.Write(w, binary.BigEndian, uint32(len(meta)))
	w.Write(meta)
	tw := tar.NewWriter(w)
	for _, h := range entries {
		h.Mode = 0o644
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			tw.Write(make([]byte, h.Size))
		}
	}
	tw.Close()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "h"+Ext)
	write(t, p, buf.String())
	return p
}

func TestHostileArchivesCannotEscape(t *testing.T) {
	reg := func(n string) tar.Header { return tar.Header{Name: n, Typeflag: tar.TypeReg, Size: 3} }
	cases := map[string]string{
		"dotdot":         hostile(t, "folder", "d", reg("d/../../evil")),
		"absolute":       hostile(t, "folder", "d", reg("/etc/evil")),
		"outside root":   hostile(t, "folder", "d", reg("other/evil")),
		"bad root":       hostile(t, "folder", "..", reg("../evil")),
		"root with path": hostile(t, "folder", "a/b", reg("a/b/c")),
		"symlink": hostile(t, "folder", "d",
			tar.Header{Name: "d/l", Typeflag: tar.TypeSymlink, Linkname: "../.."}),
		"hardlink": hostile(t, "folder", "d",
			tar.Header{Name: "d/l", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"}),
		"two files": hostile(t, "file", "f", reg("f"), reg("g")),
		"no file":   hostile(t, "file", "f"),
		"unknown":   hostile(t, "wat", "f", reg("f")),
	}
	for label, path := range cases {
		parent := t.TempDir()
		dest := filepath.Join(parent, "dest")
		if err := os.Mkdir(dest, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Unlock(ctx, path, into("pw", dest)); err == nil {
			t.Errorf("%s: accepted", label)
		}
		if n := names(t, parent); len(n) != 1 {
			t.Errorf("%s: escaped: %v", label, n)
		}
		if n := names(t, dest); len(n) != 0 {
			t.Errorf("%s: left %v", label, n)
		}
	}
}

func TestSafeNameForWindows(t *testing.T) {
	cases := map[string]string{
		"plain.txt": "plain.txt", "a:b": "a_b", `q?*<>|"x`: "q______x", "trail. ": "trail__",
		"CON": "_CON", "nul.txt": "_nul.txt", "com1": "_com1", "console": "console",
		`back\slash`: "back_slash", "tab\there": "tab_here",
	}
	for in, want := range cases {
		if got := safeName(in, "windows"); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	if got := safeName("a:b?", "linux"); got != "a:b?" {
		t.Errorf("linux changed %q", got)
	}
}

func TestChangePassword(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "f")
	write(t, file, "data")
	res, err := Lock(ctx, file, lockOpts("old"))
	if err != nil {
		t.Fatal(err)
	}
	before := read(t, res.Output)
	if err := ChangePassword(ctx, res.Output, openOpts("wrong"), lockOpts("new")); err == nil {
		t.Fatal("changed with wrong password")
	}
	if read(t, res.Output) != before {
		t.Fatal("file touched after failure")
	}
	if err := ChangePassword(ctx, res.Output, openOpts("old"), lockOpts("new")); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(ctx, res.Output, openOpts("old")); !errors.Is(err, engine.ErrWrongCredentials) {
		t.Fatalf("old password still works: %v", err)
	}
	got, err := Unlock(ctx, res.Output, into("new", t.TempDir()))
	if err != nil || read(t, got.Output) != "data" {
		t.Fatal(err)
	}
	if n := names(t, src); len(n) != 2 {
		t.Fatalf("leftovers %v", n)
	}
}

func TestInspect(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "f")
	write(t, file, "x")
	o := lockOpts("pw")
	o.RecoveryKey, _ = engine.NewRecoveryKey()
	res, err := Lock(ctx, file, o)
	if err != nil {
		t.Fatal(err)
	}
	info, err := Inspect(res.Output)
	if err != nil || !info.HasRecovery || info.NeedsKeyfile {
		t.Fatalf("%+v %v", info, err)
	}
	if _, err := Inspect(file); !errors.Is(err, engine.ErrNotMEE216) {
		t.Fatalf("%v", err)
	}
}

func TestTextMessages(t *testing.T) {
	msg := "meet at noon 🌞\nbring the map"
	armored, err := LockText(ctx, msg, lockOpts("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(armored, "-----BEGIN MEE216 MESSAGE-----\n") || strings.Contains(armored, "noon") {
		t.Fatalf("%q", armored)
	}
	// Survives being pasted through email: extra text, indentation, CRLF.
	pasted := "hi,\r\n\r\n  " + strings.ReplaceAll(armored, "\n", "\r\n  ") + "\r\nbye"
	got, err := UnlockText(ctx, pasted, openOpts("pw"))
	if err != nil || got != msg {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := UnlockText(ctx, "nothing here", openOpts("pw")); !errors.Is(err, engine.ErrNotMEE216) {
		t.Fatalf("%v", err)
	}
	if _, err := UnlockText(ctx, armored[:len(armored)/2], openOpts("pw")); err == nil {
		t.Fatal("half a message accepted")
	}
	// A message saved to a file opens like any locked file.
	p := filepath.Join(t.TempDir(), "msg.txt")
	write(t, p, armored)
	res, err := Unlock(ctx, p, into("pw", t.TempDir()))
	if err != nil || read(t, res.Output) != msg {
		t.Fatal(err)
	}
}

func TestChangePasswordCannotUseTheFileItselfAsKeyfile(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "f")
	write(t, file, "data")
	res, err := Lock(ctx, file, lockOpts("old"))
	if err != nil {
		t.Fatal(err)
	}
	o := lockOpts("new")
	o.Keyfile = res.Output // replacing the file would destroy this "keyfile"
	if err := ChangePassword(ctx, res.Output, openOpts("old"), o); err == nil {
		t.Fatal("accepted")
	}
	if _, err := Verify(ctx, res.Output, openOpts("old")); err != nil {
		t.Fatalf("file no longer opens: %v", err)
	}
}
