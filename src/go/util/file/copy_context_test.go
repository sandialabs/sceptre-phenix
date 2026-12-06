package file

import (
	"context"
	"errors"
	"testing"
	"time"
)

//nolint:paralleltest // replaces minimega
func TestWaitForCopyContextCanceled(t *testing.T) {
	copyStatusReplies(t, "1/4", "1/4", "1/4")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	files := MMClusterFiles{PollInterval: time.Hour}
	err := files.WaitForCopyContext(ctx, "/exp/files/a.pcap", "compute1")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitForCopyContext() = %v, want deadline exceeded", err)
	}
}

//nolint:paralleltest // replaces minimega
func TestWaitForCopyContextResumesPreviousTransfer(t *testing.T) {
	copyStatusReplies(t, "1/4", "4/4")

	files := MMClusterFiles{PollInterval: time.Millisecond}
	if err := files.WaitForCopyContext(context.Background(), "exp/files/a.pcap", "compute1"); err != nil {
		t.Fatal(err)
	}
}
