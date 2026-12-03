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
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"mee216/internal/engine"
)

// Inside the encryption, a locked file holds a small description followed by a
// tar archive. See docs/FORMAT.md.

const (
	kindFile   = "file"
	kindFolder = "folder"
	kindText   = "text"

	maxMeta  = 64 << 10
	maxDepth = 1000 // folders nested inside each other
)

type meta struct {
	V    int    `json:"v"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// validName reports whether name is a single, ordinary path element.
func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

func writeMeta(w io.Writer, m meta) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > maxMeta {
		return errors.New("the name is too long")
	}
	if err := binary.Write(w, binary.BigEndian, uint32(len(b))); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// payload is an opened locked stream, positioned at the archive.
type payload struct {
	meta meta
	raw  io.Reader
	tar  *tar.Reader
}

func readPayload(r io.Reader) (*payload, error) {
	var n uint32
	if err := binary.Read(r, binary.BigEndian, &n); err != nil {
		return nil, damaged(err)
	}
	if n > maxMeta {
		return nil, engine.ErrCorrupted
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, damaged(err)
	}
	p := &payload{raw: r, tar: tar.NewReader(r)}
	if err := json.Unmarshal(b, &p.meta); err != nil || p.meta.V != 1 || !validName(p.meta.Name) {
		return nil, engine.ErrCorrupted
	}
	switch p.meta.Kind {
	case kindFile, kindFolder, kindText:
		return p, nil
	}
	return nil, engine.ErrCorrupted
}

func damaged(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return engine.ErrCorrupted
	}
	return err
}

// entry is one checked item of the archive.
type entry struct {
	parts []string // path below the destination; parts[0] is meta.Name
	hdr   *tar.Header
}

// each calls f for every item, enforcing that the archive contains only what its
// description promises. It returns nil only after the whole stream has been
// authenticated.
func (p *payload) each(f func(entry, io.Reader) error) error {
	files := 0
	for {
		hdr, err := p.tar.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.Is(err, tar.ErrHeader) {
				return engine.ErrCorrupted
			}
			return damaged(err)
		}
		isDir := hdr.Typeflag == tar.TypeDir
		if !isDir && hdr.Typeflag != tar.TypeReg {
			return engine.ErrCorrupted
		}
		// Sparse entries expand into far more data than they contain. This
		// program never writes them.
		for key := range hdr.PAXRecords {
			if strings.HasPrefix(key, "GNU.sparse.") {
				return engine.ErrCorrupted
			}
		}
		parts := strings.Split(strings.TrimSuffix(hdr.Name, "/"), "/")
		if len(parts) > maxDepth {
			return engine.ErrCorrupted
		}
		for _, part := range parts {
			if !validName(part) {
				return engine.ErrCorrupted
			}
		}
		if parts[0] != p.meta.Name {
			return engine.ErrCorrupted
		}
		if p.meta.Kind == kindFolder {
			if len(parts) == 1 && !isDir {
				return engine.ErrCorrupted
			}
		} else if len(parts) != 1 || isDir || files > 0 {
			return engine.ErrCorrupted
		}
		if !isDir {
			files++
		}
		if err := f(entry{parts, hdr}, p.tar); err != nil {
			return err
		}
	}
	if p.meta.Kind != kindFolder && files != 1 {
		return engine.ErrCorrupted
	}
	// The archive may end before the stream does. Reading to the end is what
	// proves nothing was cut off.
	_, err := io.Copy(io.Discard, p.raw)
	return err
}
