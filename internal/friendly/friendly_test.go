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
