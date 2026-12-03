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
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mee216/internal/engine"
)

// sealRaw locks hand-made contents, as a hostile sender could.
func sealRaw(t *testing.T, name string, archive []byte) string {
	t.Helper()
	var buf bytes.Buffer
	w, err := engine.NewWriter(ctx, &buf, engine.Options{Params: cheap, Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	meta := []byte(`{"v":1,"kind":"file","name":"` + name + `"}`)
	binary.Write(w, binary.BigEndian, uint32(len(meta)))
	w.Write(meta)
	w.Write(archive)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "h"+Ext)
	write(t, p, buf.String())
	return p
}

// A "sparse" entry can claim gigabytes while storing nothing.
func TestSparseEntriesCannotFillTheDisk(t *testing.T) {
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	err := tw.WriteHeader(&tar.Header{Name: "f", Typeflag: tar.TypeReg, Format: tar.FormatPAX,
		PAXRecords: map[string]string{
			"GNU.sparsX.numblocks": "1", "GNU.sparsX.map": "0,0", "GNU.sparsX.size": "50000000",
		}})
	if err != nil {
		t.Fatal(err)
	}
	tw.Close()
	// The writer refuses these keys, so they are renamed afterwards.
	raw := bytes.ReplaceAll(archive.Bytes(), []byte("GNU.sparsX."), []byte("GNU.sparse."))
	hdr, err := tar.NewReader(bytes.NewReader(raw)).Next()
	if err != nil || hdr.Size != 50_000_000 {
		t.Fatalf("test archive is not sparse: %+v %v", hdr, err)
	}
	path := sealRaw(t, "f", raw)
	dest := t.TempDir()
	if _, err := Unlock(ctx, path, into("pw", dest)); err == nil {
		t.Fatal("accepted")
	}
	if _, err := Verify(ctx, path, openOpts("pw")); err == nil {
		t.Fatal("verified")
	}
	if es, _ := os.ReadDir(dest); len(es) != 0 {
		t.Fatalf("left %v", es)
	}
}

func TestAbsurdlyDeepPathsAreRefused(t *testing.T) {
	deep := "d" + strings.Repeat("/x", 5000)
	path := hostile(t, "folder", "d", tar.Header{Name: deep, Typeflag: tar.TypeDir})
	dest := t.TempDir()
	if _, err := Unlock(ctx, path, into("pw", dest)); err != engine.ErrCorrupted {
		t.Fatalf("got %v", err)
	}
}

// The contents of a locked file may come from anyone who shares its password.
func FuzzContents(f *testing.F) {
	for _, kind := range []string{"file", "folder", "text"} {
		var archive bytes.Buffer
		tw := tar.NewWriter(&archive)
		if kind == "folder" {
			tw.WriteHeader(&tar.Header{Name: "n/", Typeflag: tar.TypeDir})
			tw.WriteHeader(&tar.Header{Name: "n/a", Typeflag: tar.TypeReg, Size: 1})
		} else {
			tw.WriteHeader(&tar.Header{Name: "n", Typeflag: tar.TypeReg, Size: 1})
		}
		tw.Write([]byte("x"))
		tw.Close()
		meta := []byte(`{"v":1,"kind":"` + kind + `","name":"n"}`)
		seed := binary.BigEndian.AppendUint32(nil, uint32(len(meta)))
		f.Add(append(append(seed, meta...), archive.Bytes()...))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := readPayload(bytes.NewReader(data))
		if err != nil {
			return
		}
		parent := t.TempDir()
		dest := filepath.Join(parent, "dest")
		if err := os.Mkdir(dest, 0o700); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(dest)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		x := extractor{root: root, dirs: map[string]string{}}
		var written int64
		_ = p.each(func(e entry, r io.Reader) error {
			if written += e.hdr.Size; written > 1<<20 {
				t.Fatalf("%d bytes claimed by %d bytes of input", written, len(data))
			}
			return x.add(e, r)
		})
		if es, _ := os.ReadDir(parent); len(es) != 1 {
			t.Fatalf("escaped: %v", es)
		}
	})
}
