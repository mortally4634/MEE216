package vault

import (
	"archive/tar"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFileGrowingWhileBeingLockedIsAnError(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "log")
	write(t, file, strings.Repeat("x", 2_000_000))
	o := lockOpts("pw")
	grown := false
	o.Progress = func(done, _ int64, _ string) {
		if !grown && done > 0 {
			grown = true
			f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			f.WriteString("more")
			f.Close()
		}
	}
	if _, err := Lock(ctx, file, o); err == nil {
		t.Fatal("silently locked an incomplete copy")
	}
	if n := names(t, src); len(n) != 1 {
		t.Fatalf("%v", n)
	}
}

// link makes dir reachable through a second path, using whatever this system
// allows without special rights.
func link(t *testing.T, target, at string) {
	t.Helper()
	if os.Symlink(target, at) == nil {
		return
	}
	if runtime.GOOS == "windows" &&
		exec.Command("cmd", "/c", "mklink", "/J", at, target).Run() == nil {
		return
	}
	t.Skip("cannot create links here")
}

func TestLinkedFolderIsNeverSilentlyEmpty(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	write(t, filepath.Join(real, "f"), "important")
	alias := filepath.Join(root, "alias")
	link(t, real, alias)
	out := t.TempDir()
	o := lockOpts("pw")
	o.DestDir = out
	res, err := Lock(ctx, alias, o)
	if err != nil {
		return // refusing is fine
	}
	sum, err := Verify(ctx, res.Output, openOpts("pw"))
	if err != nil || sum.Files != 1 {
		t.Fatalf("locked copy lacks the contents: %+v %v (skipped %v)", sum, err, res.Skipped)
	}
}

func TestOriginalsAreNotDeletedThroughALink(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	write(t, filepath.Join(real, "f"), "important")
	alias := filepath.Join(root, "alias")
	link(t, real, alias)
	o := lockOpts("pw")
	o.DestDir = t.TempDir()
	o.DeleteOriginal = true
	if _, err := Lock(ctx, alias, o); err == nil {
		t.Fatal("accepted")
	}
	if read(t, filepath.Join(real, "f")) != "important" {
		t.Fatal("deleted through a link")
	}
}

func TestSavedMessagePasswordCannotBeChangedInPlace(t *testing.T) {
	armored, err := LockText(ctx, "hello", lockOpts("old"))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "note.txt")
	write(t, p, armored)
	if err := ChangePassword(ctx, p, openOpts("old"), lockOpts("new")); err == nil {
		t.Fatal("accepted")
	}
	if read(t, p) != armored {
		t.Fatal("saved message was rewritten")
	}
}

func TestOversizedMessageIsRefusedNotCut(t *testing.T) {
	path := hostile(t, "text", "message.txt",
		tar.Header{Name: "message.txt", Typeflag: tar.TypeReg, Size: maxText + 1})
	armored := armorBegin + "\n" + base64.StdEncoding.EncodeToString([]byte(read(t, path))) + "\n" + armorEnd
	if got, err := UnlockText(ctx, armored, openOpts("pw")); err == nil {
		t.Fatalf("returned %d bytes", len(got))
	}
}
