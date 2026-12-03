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

package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/hex"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type packed struct {
	data []byte
	mode fs.FileMode
}

func unzip(t *testing.T, p string) map[string]packed {
	t.Helper()
	z, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	out := map[string]packed{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = packed{b, f.Mode()}
	}
	return out
}

func untar(t *testing.T, p string) map[string]packed {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	r := tar.NewReader(g)
	out := map[string]packed{}
	for {
		h, err := r.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out[h.Name] = packed{b, h.FileInfo().Mode()}
	}
}

func need(t *testing.T, files map[string]packed, names ...string) {
	t.Helper()
	for _, n := range names {
		if len(files[n].data) == 0 {
			t.Fatalf("missing %s", n)
		}
	}
}

func TestRelease(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every release")
	}
	out := t.TempDir()
	// Anything already in the output folder belongs to someone: an unpacked
	// download, an older release, notes.
	var theirs []string
	for _, name := range []string{"notes.txt", "windows/mine.txt", "windows/unpacked/MEE216.exe",
		"macos/MEE216-0.9.0-macos-universal.zip", "linux/deep/er/file"} {
		p := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("keep me"), 0o644); err != nil {
			t.Fatal(err)
		}
		theirs = append(theirs, p)
	}
	if err := build("../..", out, "9.8.7"); err != nil {
		t.Fatal(err)
	}
	for _, p := range theirs {
		if b, err := os.ReadFile(p); err != nil || string(b) != "keep me" {
			t.Errorf("the release build removed or changed %s: %v", p, err)
		}
	}

	t.Run("windows", func(t *testing.T) {
		for arch, machine := range map[string]uint16{"x64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64} {
			dir := "MEE216-9.8.7-windows-" + arch + "/"
			files := unzip(t, filepath.Join(out, "windows", "MEE216-9.8.7-windows-"+arch+".zip"))
			need(t, files, dir+"MEE216.exe", dir+"README.txt", dir+"LICENSE.txt", dir+"NOTICE.txt", dir+"HWABAG.png")
			if len(files) != 5 {
				t.Fatalf("%d files; one program is enough", len(files))
			}
			if !bytes.Contains(files[dir+"MEE216.exe"].data, []byte("consoleAllocationPolicy")) {
				t.Fatal("double-clicking would open a console window")
			}
			// A console program, so that the command line works.
			for name, subsystem := range map[string]uint16{"MEE216.exe": 3} {
				f, err := pe.NewFile(bytes.NewReader(files[dir+name].data))
				if err != nil {
					t.Fatal(err)
				}
				h, ok := f.OptionalHeader.(*pe.OptionalHeader64)
				if !ok || f.Machine != machine || h.Subsystem != subsystem {
					t.Fatalf("%s %s: machine %x subsystem %v", arch, name, f.Machine, h.Subsystem)
				}
				if h.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_RESOURCE].Size == 0 {
					t.Fatalf("%s %s: no icon resources", arch, name)
				}
			}
			if !bytes.Contains(files[dir+"README.txt"].data, []byte("\r\n")) {
				t.Fatal("README should use Windows line endings")
			}
		}
	})

	t.Run("macos", func(t *testing.T) {
		files := unzip(t, filepath.Join(out, "macos", "MEE216-9.8.7-macos-universal.zip"))
		const app = "MEE216.app/Contents/"
		need(t, files, app+"MacOS/MEE216", app+"Info.plist", app+"Resources/MEE216.icns", "README.txt", "LICENSE.txt", "NOTICE.txt", "HWABAG.png")
		if files[app+"MacOS/MEE216"].mode&0o111 == 0 {
			t.Fatal("program is not executable")
		}
		if !strings.Contains(string(files[app+"Info.plist"].data), "9.8.7") {
			t.Fatal("version missing from Info.plist")
		}
		fat, err := macho.NewFatFile(bytes.NewReader(files[app+"MacOS/MEE216"].data))
		if err != nil {
			t.Fatal(err)
		}
		found := map[macho.Cpu]bool{}
		for _, a := range fat.Arches {
			found[a.Cpu] = true
			if a.Cpu == macho.CpuArm64 {
				signed := false
				for _, l := range a.Loads {
					raw := l.Raw()
					if len(raw) >= 4 && a.ByteOrder.Uint32(raw) == 0x1d { // LC_CODE_SIGNATURE
						signed = true
					}
				}
				if !signed {
					t.Fatal("Apple silicon refuses to run unsigned code")
				}
			}
		}
		if !found[macho.CpuAmd64] || !found[macho.CpuArm64] {
			t.Fatalf("%v", found)
		}
	})

	t.Run("linux", func(t *testing.T) {
		for arch, machine := range map[string]elf.Machine{"x64": elf.EM_X86_64, "arm64": elf.EM_AARCH64} {
			dir := "MEE216-9.8.7-linux-" + arch + "/"
			files := untar(t, filepath.Join(out, "linux", "MEE216-9.8.7-linux-"+arch+".tar.gz"))
			need(t, files, dir+"mee216", dir+"install.sh", dir+"mee216.png", dir+"README.txt", dir+"LICENSE.txt", dir+"NOTICE.txt", dir+"HWABAG.png")
			for _, n := range []string{"mee216", "install.sh"} {
				if files[dir+n].mode&0o111 == 0 {
					t.Fatalf("%s is not executable", n)
				}
			}
			if bytes.Contains(files[dir+"install.sh"].data, []byte("\r")) {
				t.Fatal("shell script has Windows line endings")
			}
			f, err := elf.NewFile(bytes.NewReader(files[dir+"mee216"].data))
			if err != nil || f.Machine != machine {
				t.Fatal(f.Machine, err)
			}
			for _, p := range f.Progs {
				if p.Type == elf.PT_INTERP {
					t.Fatal("not statically linked")
				}
			}
			if _, err := png.Decode(bytes.NewReader(files[dir+"mee216.png"].data)); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("lightweight", func(t *testing.T) {
		for name, limit := range map[string]int64{
			"windows/MEE216-9.8.7-windows-x64.zip":   3_100_000,
			"windows/MEE216-9.8.7-windows-arm64.zip": 2_800_000,
			"macos/MEE216-9.8.7-macos-universal.zip": 5_900_000,
			"linux/MEE216-9.8.7-linux-x64.tar.gz":    3_000_000,
			"linux/MEE216-9.8.7-linux-arm64.tar.gz":  2_700_000,
		} {
			st, err := os.Stat(filepath.Join(out, filepath.FromSlash(name)))
			if err != nil || st.Size() > limit {
				t.Errorf("%s: %v bytes, limit %d (%v)", name, st.Size(), limit, err)
			}
		}
		files := untar(t, filepath.Join(out, "linux", "MEE216-9.8.7-linux-x64.tar.gz"))
		info, err := buildinfo.Read(bytes.NewReader(files["MEE216-9.8.7-linux-x64/mee216"].data))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, s := range info.Settings {
			got[s.Key] = s.Value
		}
		if got["-tags"] != "nethttpomithttp2" || got["GOEXPERIMENT"] != "nojsonv2" {
			t.Errorf("built with %v", got)
		}
	})

	t.Run("checksums", func(t *testing.T) {
		f, err := os.Open(filepath.Join(out, "SHA256SUMS.txt"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		lines := 0
		for s := bufio.NewScanner(f); s.Scan(); lines++ {
			sum, name, ok := strings.Cut(s.Text(), "  ")
			b, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(name)))
			got := sha256.Sum256(b)
			if !ok || err != nil || hex.EncodeToString(got[:]) != sum {
				t.Fatalf("bad line %q: %v", s.Text(), err)
			}
		}
		if lines != 5 {
			t.Fatalf("%d releases listed", lines)
		}
	})

	t.Run("reproducible", func(t *testing.T) {
		again := t.TempDir()
		if err := build("../..", again, "9.8.7"); err != nil {
			t.Fatal(err)
		}
		a, _ := os.ReadFile(filepath.Join(out, "SHA256SUMS.txt"))
		b, _ := os.ReadFile(filepath.Join(again, "SHA256SUMS.txt"))
		if len(a) == 0 || !bytes.Equal(a, b) {
			t.Fatalf("builds differ:\n%s\n%s", a, b)
		}
	})

	if leftovers, _ := filepath.Glob("../../cmd/mee216/*.syso"); len(leftovers) != 0 {
		t.Fatalf("temporary files left in the source tree: %v", leftovers)
	}
}

func TestIcon(t *testing.T) {
	img := drawIcon(64)
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Fatal("corners should be transparent")
	}
	if r, g, b, a := img.At(32, 50).RGBA(); a != 0xffff || r != 0xffff || g != 0xffff || b != 0xffff {
		t.Fatalf("lock body should be white: %x %x %x %x", r, g, b, a)
	}
}
