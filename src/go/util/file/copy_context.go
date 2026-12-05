package file

import (
	"context"
	"fmt"
	"strings"
	"time"

	"phenix/util/mm"
	"phenix/util/mm/mmcli"
)

// CopyFileContext starts a transfer after any previous transfer of the same
// file finishes. Cancellation stops polling, not minimega's asynchronous
// transfer. Callers must serialize access and wait before modifying the file.
func (c MMClusterFiles) CopyFileContext(ctx context.Context, full, dest string) error {
	if err := c.WaitForCopyContext(ctx, full, dest); err != nil {
		return err
	}

	cmd := mmcli.NewCommand()
	if mm.IsHeadnode(dest) {
		cmd.Command = "file get " + full
	} else {
		cmd.Command = fmt.Sprintf("mesh send %s file get %s", dest, full)
	}

	if err := mmcli.ErrorResponse(mmcli.RunMutationContext(ctx, cmd)); err != nil {
		return fmt.Errorf("copying file to destination: %w", err)
	}

	return c.WaitForCopyContext(ctx, full, dest)
}

// WaitForCopyContext waits for a transfer at dest, or at every node when
// dest is empty. A failed status query is never treated as a completed copy.
func (c MMClusterFiles) WaitForCopyContext(ctx context.Context, full, dest string) error {
	interval, stall := c.PollInterval, c.StallTimeout
	if interval <= 0 {
		interval = copyStatusInterval
	}
	if stall <= 0 {
		stall = copyStallTimeout
	}

	last := ""
	progress := time.Now()

	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("waiting for %s: %w", full, err)
		}

		current, found, err := copyProgressContext(ctx, full, dest)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("waiting for %s: %w", full, err)
		}
		if !found {
			return nil
		}

		if current != last {
			last, progress = current, time.Now()
		} else if time.Since(progress) >= stall {
			return fmt.Errorf("%w: %s to %s", ErrCopyStalled, full, dest)
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()

			return fmt.Errorf("waiting for %s: %w", full, ctx.Err())
		case <-timer.C:
		}
	}
}

func copyProgressContext(ctx context.Context, full, dest string) (string, bool, error) {
	type query struct {
		command string
		line    mmcli.ReadLine
	}
	var queries []query
	if dest == "" || mm.IsHeadnode(dest) {
		queries = append(queries, query{"file status", mmcli.HeadRead})
	}
	if dest == "" {
		queries = append(queries, query{"mesh send all file status", mmcli.MeshRead})
	} else if !mm.IsHeadnode(dest) {
		queries = append(queries, query{"mesh send " + dest + " file status", mmcli.MeshRead})
	}

	var parts []string
	for _, q := range queries {
		cmd := mmcli.NewCommand()
		cmd.Command = q.command
		rows, err := mmcli.RunTabularReadOnlyChecked(ctx, q.line, cmd, nil)
		if err != nil {
			return "", false, fmt.Errorf("checking transfer of %s: %w", full, err)
		}
		for _, row := range rows {
			if strings.TrimPrefix(row["filename"], "/") == strings.TrimPrefix(full, "/") {
				parts = append(parts, row["completed"])
			}
		}
	}

	return strings.Join(parts, ","), len(parts) > 0, nil
}
