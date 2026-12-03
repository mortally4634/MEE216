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

package friendly

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"mee216/internal/engine"
)

func TestMessages(t *testing.T) {
	_, notFound := os.Open("no-such-file-here")
	full := syscall.ENOSPC
	if runtime.GOOS == "windows" {
		full = syscall.Errno(112)
	}
	cases := map[string]struct {
		err  error
		want []string
	}{
		"missing":    {notFound, []string{"could not be found", "no-such-file-here"}},
		"permission": {&fs.PathError{Op: "open", Path: "/x/y", Err: fs.ErrPermission}, []string{"not allowed", "/x/y"}},
		"disk full":  {fmt.Errorf("write: %w", full), []string{"not enough free disk space"}},
		"cancelled":  {context.Canceled, []string{"Cancelled"}},
		"engine":     {engine.ErrWrongCredentials, []string{"Wrong password"}},
		"other":      {errors.New("something odd"), []string{"Something odd."}},
	}
	for label, c := range cases {
		got := Message(c.err)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", label, got, w)
			}
		}
		if !strings.HasSuffix(got, ".") {
			t.Errorf("%s: %q is not a sentence", label, got)
		}
	}
	if Message(nil) != "" {
		t.Error("nil")
	}
}
