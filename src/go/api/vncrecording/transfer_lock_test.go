package vncrecording

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAcquireTransfer(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	first, err := acquireTransfer(ctx, "host", "recording.kb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(first)

	wait, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()

	_, err = acquireTransfer(wait, "host", "recording.kb")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("same transfer: got %v, want deadline exceeded", err)
	}

	other, err := acquireTransfer(ctx, "other-host", "recording.kb")
	if err != nil {
		t.Fatal(err)
	}
	other()

	other, err = acquireTransfer(ctx, "host", "different.kb")
	if err != nil {
		t.Fatal(err)
	}
	other()
}
