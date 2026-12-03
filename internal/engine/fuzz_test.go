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

package engine

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
)

// Damaged or invented files must fail cleanly and never crash.
func FuzzOpen(f *testing.F) {
	sample, err := os.ReadFile("testdata/v1.mee216")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(sample)
	f.Add(sample[:200])
	f.Add([]byte(magic))
	f.Fuzz(func(t *testing.T, data []byte) {
		info, err := Inspect(bytes.NewReader(data))
		if err != nil || info.Params.MemoryKiB > 256 || info.Params.Time > 2 {
			return // expensive settings are covered by ordinary tests
		}
		r, err := NewReader(context.Background(), bytes.NewReader(data), Credentials{Password: "golden password"})
		if err != nil {
			return
		}
		got, err := io.ReadAll(r)
		if err == nil && !bytes.Equal(data, sample) && string(got) != "MEE216 format version 1 must stay readable.\n" {
			t.Fatalf("accepted altered data: %q", got)
		}
	})
}
