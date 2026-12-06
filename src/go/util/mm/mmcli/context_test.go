package mmcli

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/util/mm/mmtest"
)

// holdShared holds the shared connection with a "hold" command, once minimega has it, until the
// returned unhold is called or the test ends; received lists the commands minimega has received.
func holdShared(t *testing.T) (func(), func() []mmtest.Command) {
	t.Helper()

	release := make(chan struct{})
	unhold := sync.OnceFunc(func() { close(release) })

	received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == "hold" {
			<-release
		}

		return reply("ok")
	})

	held := make(chan error, 1)

	go func() {
		cmd := NewCommand()
		cmd.Command = "hold"

		held <- ErrorResponse(Run(cmd))
	}()

	// LIFO: the hold is let go before it is waited for
	t.Cleanup(func() { <-held })
	t.Cleanup(unhold)

	mmtest.Await(t, "hold")

	return unhold, received
}

func command(name string) *Command {
	cmd := NewCommand()
	cmd.Command = name

	return cmd
}

// A command waiting behind another for the shared connection gives up, never
// sent, once its context is done.
func TestRunContextGivesUpWaiting(t *testing.T) {
	unhold, received := holdShared(t)
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)

	go func() { done <- ErrorResponse(RunContext(ctx, command("waiting"))) }()

	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrNotSent) {
			t.Errorf("RunContext(canceled ctx, waiting) = %v, want %v and %v", err, context.Canceled, ErrNotSent)
		}
	case <-time.After(maxWait):
		t.Fatal("RunContext(canceled ctx, waiting) kept waiting after its context was canceled")
	}

	unhold()

	if err := ErrorResponse(Run(command("after"))); err != nil {
		t.Errorf("Run(after) error = %v", err)
	}

	if n := mmtest.Count(received(), "waiting"); n != 0 {
		t.Errorf("RunContext(canceled ctx, waiting) sent the command %d times, want 0", n)
	}
}

// The tabular context variants give up as RunContext does, with no rows; the checked one returns
// an error wrapping the context's and RunTabularContext logs it.
func TestRunTabularContextGivesUpWaiting(t *testing.T) {
	_, received := holdShared(t)

	t.Run("checked", func(t *testing.T) {
		rows := giveUp(t, func(ctx context.Context) []map[string]string {
			rows, err := RunTabularCheckedContext(ctx, command("checked"), nil)
			if !errors.Is(err, context.Canceled) {
				t.Errorf("RunTabularCheckedContext(canceled ctx, checked) error = %v, want %v", err, context.Canceled)
			}

			return rows
		})

		if len(rows) != 0 {
			t.Errorf("RunTabularCheckedContext(canceled ctx, checked) = %v, want no rows", rows)
		}
	})

	t.Run("logged", func(t *testing.T) {
		if rows := giveUp(t, func(ctx context.Context) []map[string]string {
			return RunTabularContext(ctx, command("logged"))
		}); len(rows) != 0 {
			t.Errorf("RunTabularContext(canceled ctx, logged) = %v, want no rows", rows)
		}
	})

	for _, name := range []string{"checked", "logged"} {
		if n := mmtest.Count(received(), name); n != 0 {
			t.Errorf("the %s command that gave up was sent %d times, want 0", name, n)
		}
	}
}

// giveUp runs run with a context canceled while it waits, and returns what
// run returned, failing the test if it keeps waiting.
func giveUp[T any](t *testing.T, run func(ctx context.Context) T) T {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan T, 1)

	go func() { done <- run(ctx) }()

	cancel()

	select {
	case got := <-done:
		return got
	case <-time.After(maxWait):
		t.Fatal("the command kept waiting after its context was canceled")

		panic("unreachable")
	}
}

// A command whose context is already done is never sent, even when the
// shared connection is free.
func TestRunContextDoneSendsNothing(t *testing.T) {
	received := useFakeMinimega(t, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	for range 20 {
		if err := ErrorResponse(RunContext(ctx, command("late"))); !errors.Is(err, context.Canceled) {
			t.Errorf("RunContext(canceled ctx, late) = %v, want %v", err, context.Canceled)

			break
		}
	}

	if n := mmtest.Count(received(), "late"); n != 0 {
		t.Errorf("RunContext(canceled ctx, late) sent the command %d times, want 0", n)
	}
}

// A context's deadline ends the wait with an error that is both ErrTimeout,
// as Run's default gives, and the context's own error.
func TestRunContextDeadlineIsATimeout(t *testing.T) {
	holdShared(t)

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	t.Cleanup(cancel)

	err := ErrorResponse(RunContext(ctx, command("waiting")))
	if !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrNotSent) {
		t.Errorf("RunContext(%v deadline, waiting) = %v, want %v, %v and %v",
			testTimeout, err, ErrTimeout, context.DeadlineExceeded, ErrNotSent)
	}

	_, err = RunTabularCheckedContext(ctx, command("tabular"), nil)
	if !errors.Is(err, ctx.Err()) {
		t.Errorf("RunTabularCheckedContext(expired ctx, tabular) error = %v, want %v", err, ctx.Err())
	}
}

// A context's deadline that ends a sent command is both ErrTimeout and the
// context's own error, and the command is not ErrNotSent.
func TestRunContextDeadlineEndsASentCommand(t *testing.T) {
	release := make(chan struct{})
	unhang := sync.OnceFunc(func() { close(release) })

	t.Cleanup(unhang)

	useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == "hang" {
			<-release
		}

		return reply("ok")
	})

	// long enough that the command is sent before the deadline
	deadline := 10 * testTimeout

	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	t.Cleanup(cancel)

	err := ErrorResponse(RunContext(ctx, command("hang")))
	if !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrNotSent) {
		t.Errorf("RunContext(%v deadline, hang) = %v, want %v and %v, not %v",
			deadline, err, ErrTimeout, context.DeadlineExceeded, ErrNotSent)
	}
}

// A context that is never done still waits no longer than DefaultWaitTimeout.
//
//nolint:paralleltest // shortens the default deadlines
func TestRunContextGivesUpWaitingAfterTheDefault(t *testing.T) {
	saved := DefaultWaitTimeout
	DefaultWaitTimeout = testTimeout

	t.Cleanup(func() { DefaultWaitTimeout = saved })

	holdShared(t)

	err := ErrorResponse(RunContext(context.Background(), command("waiting")))
	if !errors.Is(err, ErrTimeout) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("RunContext(background ctx, waiting) past DefaultWaitTimeout = %v, want %v alone", err, ErrTimeout)
	}
}

// A command holding the shared connection past DefaultCommandTimeout is abandoned with ErrTimeout,
// and the commands behind it run on a new connection while minimega still works on it.
//
//nolint:paralleltest // shortens the default deadlines
func TestRunAbandonsAHungCommand(t *testing.T) {
	saved := DefaultCommandTimeout
	DefaultCommandTimeout = testTimeout

	t.Cleanup(func() { DefaultCommandTimeout = saved })

	release := make(chan struct{})
	unhang := sync.OnceFunc(func() { close(release) })

	t.Cleanup(unhang)

	useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == "hang" {
			<-release
		}

		return reply("ok")
	})

	// sent, so not ErrNotSent
	if err := ErrorResponse(Run(command("hang"))); !errors.Is(err, ErrTimeout) || errors.Is(err, ErrNotSent) {
		t.Errorf("Run(hang) past DefaultCommandTimeout = %v, want %v alone", err, ErrTimeout)
	}

	done := make(chan string, 1)

	go func() {
		got, _ := SingleResponse(Run(command("next")))
		done <- got
	}()

	select {
	case got := <-done:
		if got != "ok" {
			t.Errorf("SingleResponse(Run(next)) after a hung command = %q, want %q", got, "ok")
		}
	case <-time.After(maxWait):
		t.Fatal("Run(next) waited behind the hung command")
	}
}

// A mutation waiting for the shared connection must not be sent after cancellation.
func TestRunMutationContextGivesUpWaiting(t *testing.T) {
	_, received := holdShared(t)

	err := giveUp(t, func(ctx context.Context) error {
		return ErrorResponse(RunMutationContext(ctx, command("mutation")))
	})
	if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrNotSent) {
		t.Fatalf("RunMutationContext() = %v, want canceled and not sent", err)
	}

	if n := mmtest.Count(received(), "mutation"); n != 0 {
		t.Errorf("canceled mutation sent %d times", n)
	}
}
