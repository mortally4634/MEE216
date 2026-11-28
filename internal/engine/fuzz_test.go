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
