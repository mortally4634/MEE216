package engine

import (
	"os"
	"testing"
)

// testdata/v1.mee216 was written by the first release of format version 1.
// If this fails, files people already locked can no longer be opened: fix the
// code, never the test file.
func TestVersion1FilesStayReadable(t *testing.T) {
	sealed, err := os.ReadFile("testdata/v1.mee216")
	if err != nil {
		t.Fatal(err)
	}
	got, err := open(sealed, with("golden password"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "MEE216 format version 1 must stay readable.\n" {
		t.Fatalf("got %q", got)
	}
}
