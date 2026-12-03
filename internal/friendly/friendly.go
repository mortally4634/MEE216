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

// Package friendly words errors for people rather than programmers.
package friendly

import (
	"context"
	"errors"
	"io/fs"
	"runtime"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

func diskFull(err error) bool {
	var n syscall.Errno
	if !errors.As(err, &n) {
		return false
	}
	if runtime.GOOS == "windows" {
		return n == 112 || n == 39 // ERROR_DISK_FULL, ERROR_HANDLE_DISK_FULL
	}
	return n == syscall.ENOSPC
}

// Message turns an error into a sentence for people.
func Message(err error) string {
	if err == nil {
		return ""
	}
	var path string
	var pe *fs.PathError
	if errors.As(err, &pe) {
		path = ": " + pe.Path
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "Cancelled."
	case diskFull(err):
		return "There is not enough free disk space."
	case errors.Is(err, fs.ErrNotExist):
		return "A file or folder could not be found" + path + "."
	case errors.Is(err, fs.ErrPermission):
		return "You are not allowed to access this" + path + "."
	case errors.Is(err, fs.ErrExist):
		return "Something with that name already exists" + path + "."
	}
	s := strings.TrimSuffix(err.Error(), ".")
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[size:] + "."
}
