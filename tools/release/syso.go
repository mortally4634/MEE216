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
	"encoding/binary"
	"slices"
)

// This file writes the small object file that gives the Windows programs their
// icon and manifest. The Go linker includes any .syso file in the package.

const manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security><requestedPrivileges>
      <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
    </requestedPrivileges></security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application><supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/></application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <consoleAllocationPolicy xmlns="http://schemas.microsoft.com/SMI/2024/WindowsSettings">detached</consoleAllocationPolicy>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
      <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
    </windowsSettings>
  </application>
</assembly>
`

const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtManifest  = 24
	language    = 0x0409
)

type resource struct {
	kind, id uint32
	data     []byte
}

func iconResources() ([]resource, error) {
	sizes := []int{16, 24, 32, 48, 64, 256}
	le := binary.LittleEndian
	group := le.AppendUint16(le.AppendUint16(le.AppendUint16(nil, 0), 1), uint16(len(sizes)))
	var out []resource
	for i, n := range sizes {
		p, err := iconPNG(n)
		if err != nil {
			return nil, err
		}
		id := uint32(i + 1)
		out = append(out, resource{rtIcon, id, p})
		side := byte(n) // 256 is written as 0
		group = append(group, side, side, 0, 0)
		group = le.AppendUint16(group, 1)  // planes
		group = le.AppendUint16(group, 32) // bits per pixel
		group = le.AppendUint32(group, uint32(len(p)))
		group = le.AppendUint16(group, uint16(id))
	}
	return append(out, resource{rtGroupIcon, 1, group}, resource{rtManifest, 1, []byte(manifest)}), nil
}

// resourceSection lays out the three-level resource tree (type, id, language).
// It returns the section and the offsets of the fields needing relocation.
// res must be sorted by type and id.
func resourceSection(res []resource) (section []byte, relocs []uint32) {
	const dirSize, entrySize, dataEntrySize = 16, 8, 16
	var kinds []uint32
	for _, r := range res {
		if !slices.Contains(kinds, r.kind) {
			kinds = append(kinds, r.kind)
		}
	}
	rootSize := dirSize + len(kinds)*entrySize
	idDirs := len(kinds)*dirSize + len(res)*entrySize
	langDirs := len(res) * (dirSize + entrySize)
	dataEntries := rootSize + idDirs + langDirs
	dataStart := dataEntries + len(res)*dataEntrySize

	le := binary.LittleEndian
	directory := func(b []byte, entries int) []byte {
		b = append(b, make([]byte, 14)...)
		return le.AppendUint16(b, uint16(entries))
	}
	const subdirectory = 1 << 31

	b := directory(nil, len(kinds))
	offset := rootSize
	for _, k := range kinds {
		n := 0
		for _, r := range res {
			if r.kind == k {
				n++
			}
		}
		b = le.AppendUint32(le.AppendUint32(b, k), uint32(offset)|subdirectory)
		offset += dirSize + n*entrySize
	}
	langOffset := rootSize + idDirs
	for _, k := range kinds {
		var ids []uint32
		for _, r := range res {
			if r.kind == k {
				ids = append(ids, r.id)
			}
		}
		b = directory(b, len(ids))
		for _, id := range ids {
			b = le.AppendUint32(le.AppendUint32(b, id), uint32(langOffset)|subdirectory)
			langOffset += dirSize + entrySize
		}
	}
	for i := range res {
		b = directory(b, 1)
		b = le.AppendUint32(le.AppendUint32(b, language), uint32(dataEntries+i*dataEntrySize))
	}
	offset = dataStart
	for _, r := range res {
		relocs = append(relocs, uint32(len(b)))
		b = le.AppendUint32(b, uint32(offset))
		b = le.AppendUint32(b, uint32(len(r.data)))
		b = append(b, make([]byte, 8)...) // code page and reserved
		offset += (len(r.data) + 7) &^ 7
	}
	for _, r := range res {
		b = append(b, r.data...)
		b = append(b, make([]byte, (8-len(r.data)%8)%8)...)
	}
	return b, relocs
}

// syso builds a COFF object for the given Go architecture.
func syso(arch string) ([]byte, error) {
	machine, relocType := uint16(0x8664), uint16(3) // IMAGE_REL_AMD64_ADDR32NB
	if arch == "arm64" {
		machine, relocType = 0xaa64, 2 // IMAGE_REL_ARM64_ADDR32NB
	}
	res, err := iconResources()
	if err != nil {
		return nil, err
	}
	section, relocs := resourceSection(res)

	const headers = 20 + 40
	le := binary.LittleEndian
	relocAt := headers + len(section)
	symbolsAt := relocAt + 10*len(relocs)

	b := le.AppendUint16(le.AppendUint16(nil, machine), 1) // one section
	b = le.AppendUint32(b, 0)                              // no time stamp
	b = le.AppendUint32(le.AppendUint32(b, uint32(symbolsAt)), 1)
	b = le.AppendUint32(b, 0) // no optional header, no flags

	b = append(b, ".rsrc\x00\x00\x00"...)
	b = le.AppendUint32(le.AppendUint32(b, 0), 0)
	b = le.AppendUint32(le.AppendUint32(b, uint32(len(section))), headers)
	b = le.AppendUint32(le.AppendUint32(b, uint32(relocAt)), 0)
	b = le.AppendUint16(le.AppendUint16(b, uint16(len(relocs))), 0)
	b = le.AppendUint32(b, 0x40000040) // initialised data, readable

	b = append(b, section...)
	for _, at := range relocs {
		b = le.AppendUint16(le.AppendUint32(le.AppendUint32(b, at), 0), relocType)
	}
	b = append(b, ".rsrc\x00\x00\x00"...)
	b = le.AppendUint16(le.AppendUint16(le.AppendUint32(b, 0), 1), 0) // value, section 1, type
	b = append(b, 3, 0)                                               // static symbol
	return le.AppendUint32(b, 4), nil                                 // empty string table
}
