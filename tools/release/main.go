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

// Command release builds the downloadable packages for Windows, macOS and Linux
// into dist/. Run it from the repository root:
//
//	go run ./tools/release
//
// The same source, version and Go toolchain always give identical files, so
// anyone can check a download by building it themselves.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed files
var packageFiles embed.FS

// released is stamped on every packaged file, to keep builds repeatable.
var released = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func main() {
	out := flag.String("out", "dist", "folder to write the releases into")
	version := flag.String("version", "1.1.0", "version number")
	flag.Parse()
	if err := build(".", *out, *version); err != nil {
		fmt.Fprintln(os.Stderr, "release failed:", err)
		os.Exit(1)
	}
}

type file struct {
	name string
	data []byte
	mode fs.FileMode
}

type builder struct {
	root, out, version, work string
	sums                     strings.Builder
}

func build(root, out, version string) (err error) {
	root, err = filepath.Abs(root)
	if err != nil {
		return err
	}
	if out, err = filepath.Abs(out); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "mee216-release-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	b := &builder{root: root, out: out, version: version, work: work}

	// Nothing in the output folder is ever deleted: it may hold older releases or
	// an unpacked copy that someone is using. Only the files built here are
	// written, replacing earlier builds of the same version.
	for _, step := range []func() error{b.windows, b.macos, b.linux} {
		if err := step(); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(out, "SHA256SUMS.txt"), []byte(b.sums.String()), 0o644)
}

// compile cross-builds the program and returns it.
//
// Two things are left out to keep the program small: HTTP/2, which the local
// window never speaks, and the newer of Go's two JSON implementations (a later
// Go release may remove that choice, and the setting would then be dropped).
func (b *builder) compile(goos, goarch string) ([]byte, error) {
	target := filepath.Join(b.work, "program")
	ldflags := "-s -w -buildid= -X main.version=" + b.version
	c := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-tags", "nethttpomithttp2",
		"-ldflags", ldflags, "-o", target, "./cmd/mee216")
	c.Dir = b.root
	c.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0",
		"GOFLAGS=-mod=readonly", "GOAMD64=v1", "GOARM64=v8.0", "GOEXPERIMENT=nojsonv2")
	if output, err := c.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("building %s/%s: %w\n%s", goos, goarch, err, output)
	}
	return os.ReadFile(target)
}

// text loads one of the packaged text files, filling in the version.
func (b *builder) text(path string, windowsLines bool) ([]byte, error) {
	var raw []byte
	var err error
	if strings.HasPrefix(path, "files/") {
		raw, err = packageFiles.ReadFile(path)
	} else {
		raw, err = os.ReadFile(filepath.Join(b.root, path))
	}
	if err != nil {
		return nil, err
	}
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	s = strings.ReplaceAll(s, "{{VERSION}}", b.version)
	if windowsLines {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	return []byte(s), nil
}

// documents are the files every package carries.
func (b *builder) documents(prefix, readme string, windowsLines bool) ([]file, error) {
	var out []file
	for _, d := range [][2]string{{"README.txt", "files/" + readme}, {"LICENSE.txt", "LICENSE"}, {"NOTICE.txt", "NOTICE.md"}} {
		data, err := b.text(d[1], windowsLines)
		if err != nil {
			return nil, err
		}
		out = append(out, file{prefix + d[0], data, 0o644})
	}
	// The licence requires this image, byte for byte, in every copy.
	image, err := os.ReadFile(filepath.Join(b.root, "HWABAG.png"))
	if err != nil {
		return nil, err
	}
	out = append(out, file{prefix + "HWABAG.png", image, 0o644})
	return out, nil
}

func (b *builder) save(folder, name string, data []byte) error {
	dir := filepath.Join(b.out, folder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	fmt.Fprintf(&b.sums, "%s  %s/%s\n", hex.EncodeToString(sum[:]), folder, name)
	fmt.Printf("%s/%s  (%.1f MB)\n", folder, name, float64(len(data))/1e6)
	return os.WriteFile(filepath.Join(dir, name), data, 0o644)
}

func zipFiles(files []file) ([]byte, error) {
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.BestCompression)
	})
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: released}
		h.SetMode(f.mode)
		w, err := z.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	err := z.Close()
	return out.Bytes(), err
}

func tarFiles(files []file) ([]byte, error) {
	var out bytes.Buffer
	g, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	t := tar.NewWriter(g)
	for _, f := range files {
		err := t.WriteHeader(&tar.Header{
			Typeflag: tar.TypeReg, Name: f.name, Mode: int64(f.mode), Size: int64(len(f.data)),
			ModTime: released, Format: tar.FormatPAX,
		})
		if err != nil {
			return nil, err
		}
		if _, err := t.Write(f.data); err != nil {
			return nil, err
		}
	}
	err = errors.Join(t.Close(), g.Close())
	return out.Bytes(), err
}

var archNames = map[string]string{"amd64": "x64", "arm64": "arm64"}

func (b *builder) windows() error {
	for _, arch := range []string{"amd64", "arm64"} {
		if err := b.windowsArch(arch); err != nil {
			return err
		}
	}
	return nil
}

func (b *builder) windowsArch(arch string) (err error) {
	object, err := syso(arch)
	if err != nil {
		return err
	}
	// The linker only picks up the icon from inside the package folder.
	temp := filepath.Join(b.root, "cmd", "mee216", "rsrc_windows_"+arch+".syso")
	if err := os.WriteFile(temp, object, 0o644); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(temp)) }()

	program, err := b.compile("windows", arch)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("MEE216-%s-windows-%s", b.version, archNames[arch])
	docs, err := b.documents(name+"/", "README-windows.txt", true)
	if err != nil {
		return err
	}
	archive, err := zipFiles(append([]file{
		{name + "/MEE216.exe", program, 0o755},
	}, docs...))
	if err != nil {
		return err
	}
	return b.save("windows", name+".zip", archive)
}

// universal joins an Intel and an Apple silicon program into one macOS file.
func universal(intel, apple []byte) []byte {
	const align = 14 // 16 KiB, the larger of the two page sizes
	parts := []struct {
		cpu, sub uint32
		data     []byte
	}{{0x01000007, 3, intel}, {0x0100000c, 0, apple}}

	be := binary.BigEndian
	header := be.AppendUint32(be.AppendUint32(nil, 0xcafebabe), uint32(len(parts)))
	offset := 1 << align
	var offsets []int
	for _, p := range parts {
		offsets = append(offsets, offset)
		for _, v := range []uint32{p.cpu, p.sub, uint32(offset), uint32(len(p.data)), align} {
			header = be.AppendUint32(header, v)
		}
		offset = (offset + len(p.data) + 1<<align - 1) &^ (1<<align - 1)
	}
	out := header
	for i, p := range parts {
		out = append(out, make([]byte, offsets[i]-len(out))...)
		out = append(out, p.data...)
	}
	return out
}

func (b *builder) macos() error {
	intel, err := b.compile("darwin", "amd64")
	if err != nil {
		return err
	}
	apple, err := b.compile("darwin", "arm64")
	if err != nil {
		return err
	}
	icon, err := icns()
	if err != nil {
		return err
	}
	plist, err := b.text("files/Info.plist", false)
	if err != nil {
		return err
	}
	docs, err := b.documents("", "README-macos.txt", false)
	if err != nil {
		return err
	}
	const app = "MEE216.app/Contents/"
	archive, err := zipFiles(append([]file{
		{app + "Info.plist", plist, 0o644},
		{app + "MacOS/MEE216", universal(intel, apple), 0o755},
		{app + "Resources/MEE216.icns", icon, 0o644},
	}, docs...))
	if err != nil {
		return err
	}
	return b.save("macos", fmt.Sprintf("MEE216-%s-macos-universal.zip", b.version), archive)
}

func (b *builder) linux() error {
	icon, err := iconPNG(256)
	if err != nil {
		return err
	}
	for _, arch := range []string{"amd64", "arm64"} {
		program, err := b.compile("linux", arch)
		if err != nil {
			return err
		}
		name := fmt.Sprintf("MEE216-%s-linux-%s", b.version, archNames[arch])
		install, err := b.text("files/install.sh", false)
		if err != nil {
			return err
		}
		docs, err := b.documents(name+"/", "README-linux.txt", false)
		if err != nil {
			return err
		}
		archive, err := tarFiles(append([]file{
			{name + "/mee216", program, 0o755},
			{name + "/install.sh", install, 0o755},
			{name + "/mee216.png", icon, 0o644},
		}, docs...))
		if err != nil {
			return err
		}
		if err := b.save("linux", name+".tar.gz", archive); err != nil {
			return err
		}
	}
	return nil
}
