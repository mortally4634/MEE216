package engine

import (
	"context"
	"testing"
)

func TestSelfTestPasses(t *testing.T) {
	if err := SelfTest(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestSelfTestNoticesCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := SelfTest(ctx); err == nil {
		t.Fatal("expected an error")
	}
}
