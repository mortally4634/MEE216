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
