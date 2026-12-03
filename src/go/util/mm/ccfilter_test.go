package mm

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/util/mm/mmtest"
	"phenix/util/polltest"
)

func TestUsageHasCCWithFilter(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		help string
		want bool
	}{
		"minimega with cc with-filter":    {help: ccHelp(true), want: true},
		"minimega without cc with-filter": {help: ccHelp(false), want: false},
		"no help":                         {help: "", want: false},
		"only mentioned in the long text": {help: "Usage:\n\tcc exec <command>...\n\ncc with-filter is new.\n", want: false},
		"another command's usage":         {help: "Usage:\n\tvm with-filter <filter>\n", want: false},
		"usage after other usage lines":   {help: "Usage:\n\tcc\n\tcc with-filter <filter> recv <file>...\n", want: true},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := usageHasCommand(tc.help, "cc", "with-filter"); got != tc.want {
				t.Errorf("usageHasCommand(%q, cc with-filter) = %t, want %t", tc.help, got, tc.want)
			}
		})
	}
}

func TestCCCommandWithFilter(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cmd, filter string
		want        string
		wantOK      bool
	}{
		"exec": {
			cmd: "cc exec hostname", filter: "uuid=abc",
			want: "cc with-filter uuid=abc exec hostname", wantOK: true,
		},
		"send": {
			cmd: "cc send a.sh", filter: "name=vm1",
			want: "cc with-filter name=vm1 send a.sh", wantOK: true,
		},
		"keeps the command's own cc words": {
			cmd: "cc exec cc exec hostname", filter: "uuid=abc",
			want: "cc with-filter uuid=abc exec cc exec hostname", wantOK: true,
		},
		"keeps .preprocess false first": {
			cmd: ".preprocess false cc test-conn udp 10.0.0.1 53 wait 5s $HOME", filter: "uuid=abc",
			want: ".preprocess false cc with-filter uuid=abc test-conn udp 10.0.0.1 53 wait 5s $HOME", wantOK: true,
		},
		// minimega reads these differently in `cc with-filter` and in `cc
		// filter`, so the filter is set around the command instead.
		"a filter with a space":            {cmd: "cc exec hostname", filter: "name=my vm", want: "", wantOK: false},
		"a filter with a tab":              {cmd: "cc exec hostname", filter: "name=my\tvm", want: "", wantOK: false},
		"a filter with a double quote":     {cmd: "cc exec hostname", filter: `name=my"vm`, want: "", wantOK: false},
		"a filter with a single quote":     {cmd: "cc exec hostname", filter: "name=my'vm", want: "", wantOK: false},
		"a filter with a comment sign":     {cmd: "cc exec hostname", filter: "name=vm#1", want: "", wantOK: false},
		"a filter with a backslash":        {cmd: "cc exec hostname", filter: `name=vm\1`, want: "", wantOK: false},
		"a filter with a variable":         {cmd: "cc exec hostname", filter: "name=$HOME", want: "", wantOK: false},
		"no filter":                        {cmd: "cc exec hostname", filter: "", want: "", wantOK: false},
		"not a cc command":                 {cmd: "vm info", filter: "uuid=abc", want: "", wantOK: false},
		"clear cc":                         {cmd: "clear cc mount vm1", filter: "uuid=abc", want: "", wantOK: false},
		"a command that names its filter":  {cmd: "cc with-filter all exec hostname", filter: "uuid=abc", want: "", wantOK: false},
		"cc alone":                         {cmd: "cc", filter: "uuid=abc", want: "", wantOK: false},
		"a command that starts like cc":    {cmd: "ccc exec hostname", filter: "uuid=abc", want: "", wantOK: false},
		"another prefix before cc command": {cmd: ".record false cc exec hostname", filter: "uuid=abc", want: "", wantOK: false},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, ok := ccCommandWithFilter(tc.cmd, tc.filter)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("ccCommandWithFilter(%q, %q) = %q, %t, want %q, %t", tc.cmd, tc.filter, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// The answer is asked for once and kept until phenix forgets the cluster. A
// failure is not kept.
func TestCCWithFilterSupported(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	var (
		mu   sync.Mutex
		fail = true
	)

	cluster := &c2Cluster{withFilter: true}

	received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
		mu.Lock()
		defer mu.Unlock()

		if cmd.Base == helpCCCmd && fail {
			fail = false

			return []*minicli.Response{mmtest.Error("head", "boom")}
		}

		return cluster.reply(cmd)
	})

	if got, err := ccWithFilterSupported(context.Background()); err == nil || got {
		t.Errorf("ccWithFilterSupported() with a failing help = %t, %v, want false and an error", got, err)
	}

	for range 3 {
		got, err := ccWithFilterSupported(context.Background())
		if err != nil || !got {
			t.Fatalf("ccWithFilterSupported() = %t, %v, want true", got, err)
		}
	}

	if got := mmtest.Count(received(), helpCCCmd); got != 2 {
		t.Errorf("ccWithFilterSupported() asked minimega %d times, want 2 (one failure, one answer)", got)
	}

	// Another minimega may answer after phenix forgets the cluster.
	cluster.withFilter = false

	ForgetCluster()

	if got, err := ccWithFilterSupported(context.Background()); err != nil || got {
		t.Errorf("ccWithFilterSupported() of a minimega without it = %t, %v, want false", got, err)
	}
}

// With a minimega that has `cc with-filter`, each cc command names the VM's
// filter itself: no `cc filter` is set or cleared.
func TestExecC2CommandNamesFilter(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	for name, tc := range map[string]struct {
		opts   []C2Option
		wantID string
		want   []string
	}{
		"runs a command and deletes it once waited on": {
			opts:   []C2Option{C2VM("vm1"), C2IDClientsByUUID(), C2Command("hostname"), C2Wait()},
			wantID: "1",
			want:   []string{"cc with-filter uuid=uuid-vm1 exec hostname", "cc delete command 1"},
		},
		"leaves a command not waited on": {
			opts:   []C2Option{C2VM("vm1"), C2Command("hostname")},
			wantID: "1",
			want:   []string{"cc with-filter uuid=uuid-vm1 exec hostname"},
		},
		"filters by name without a UUID": {
			opts:   []C2Option{C2VM("vm1"), C2SkipActiveClientCheck(true), C2Command("hostname")},
			wantID: "1",
			want:   []string{"cc with-filter name=vm1 exec hostname"},
		},
		"sends a file and waits for it before running a command": {
			opts:   []C2Option{C2VM("vm1"), C2SendFile("script.sh"), C2Command("bash script.sh")},
			wantID: "2",
			want: []string{
				"cc with-filter uuid=uuid-vm1 send script.sh", "cc delete command 1",
				"cc with-filter uuid=uuid-vm1 exec bash script.sh",
			},
		},
		"tests a connection": {
			opts:   []C2Option{C2VM("vm1"), C2TestConn("tcp 10.0.0.1 22"), C2Wait()},
			wantID: "1",
			want:   []string{"cc with-filter uuid=uuid-vm1 test-conn tcp 10.0.0.1 22", "cc delete command 1"},
		},
		// minimega does not expand the packet: the fake fails a command it would expand
		"tests a connection with a $ in its packet": {
			opts:   []C2Option{C2VM("vm1"), C2TestConn("udp 10.0.0.1 53 wait 5s $HOME")},
			wantID: "1",
			want:   []string{"cc with-filter uuid=uuid-vm1 test-conn udp 10.0.0.1 53 wait 5s $HOME"},
		},
		"unmounts without a filter": {
			opts:   []C2Option{C2VM("vm1"), C2Unmount(), C2SkipActiveClientCheck(true)},
			wantID: "",
			want:   []string{"clear cc mount vm1"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			cluster := &c2Cluster{withFilter: true}
			received := useFakeMinimega(t, cluster.reply)
			useFastPolling(t, time.Millisecond)

			id, err := ExecC2Command(append([]C2Option{C2NS("exp")}, tc.opts...)...)
			if err != nil {
				t.Fatalf("ExecC2Command() error = %v", err)
			}

			if id != tc.wantID {
				t.Errorf("ExecC2Command() = %q, want %q", id, tc.wantID)
			}

			if diff := cmp.Diff(tc.want, ccSequence(received())); diff != "" {
				t.Errorf("ExecC2Command() sent cc commands mismatch (-want +got):\n%s", diff)
			}

			if got := ccLocks.refs("exp"); got != 0 {
				t.Errorf("ccLocks.refs(exp) after ExecC2Command = %d, want 0", got)
			}
		})
	}
}

// Commands that name their filter do not wait for each other: every caller's
// command is posted while the first is still unanswered, each with the filter
// of its own VM.
func TestExecC2CommandNamedFiltersRunTogether(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	const callers = 6

	cluster := &c2Cluster{hold: make(chan struct{}), withFilter: true}
	received := useFakeMinimega(t, cluster.reply)

	var wg sync.WaitGroup

	unhold := sync.OnceFunc(func() { close(cluster.hold) })

	t.Cleanup(func() {
		unhold()
		wg.Wait()
	})

	type posted struct{ vm, id string }

	results := make(chan posted, callers)

	for i := range callers {
		wg.Add(1)

		go func() {
			defer wg.Done()

			vm := []string{"vm1", "vm2"}[i%2]

			id, err := ExecC2Command(C2NS("exp"), C2VM(vm), C2IDClientsByUUID(), C2Command("hostname"))
			if err != nil {
				t.Errorf("ExecC2Command(%s) error = %v", vm, err)
			}

			results <- posted{vm: vm, id: id}
		}()
	}

	polltest.Until(t, "every caller's command is sent while none is answered", func() bool {
		return mmtest.Count(received(), ccWithFilterPrefix) == callers
	})

	if got := ccLocks.refs("exp"); got != 0 {
		t.Errorf("ccLocks.refs(exp) with %d commands unanswered = %d, want 0: no caller needs the cc lock", callers, got)
	}

	unhold()
	wg.Wait()
	close(results)

	for _, base := range ccSequence(received()) {
		if !strings.HasPrefix(base, "cc with-filter uuid=uuid-vm") || !strings.HasSuffix(base, " exec hostname") {
			t.Errorf("ExecC2Command() sent %q, want only cc with-filter commands", base)
		}
	}

	cluster.mu.Lock()
	defer cluster.mu.Unlock()

	// Each command has the filter of the VM it was posted for.
	for p := range results {
		id, err := strconv.Atoi(p.id)
		if err != nil || id < 1 || id > len(cluster.filters) {
			t.Errorf("ExecC2Command(%s) = %q, want the ID of a posted command", p.vm, p.id)

			continue
		}

		if got, want := cluster.filters[id-1], "uuid=uuid-"+p.vm; got != want {
			t.Errorf("command %s for %s has filter %q, want %q", p.id, p.vm, got, want)
		}
	}
}

// An unanswered command that names its filter leaves nothing behind: there
// is no filter to keep set.
func TestExecC2CommandNamedFilterTimeout(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	cluster := &c2Cluster{hold: make(chan struct{}), withFilter: true}
	received := useFakeMinimega(t, cluster.reply)

	t.Cleanup(func() { close(cluster.hold) })

	_, err := ExecC2Command(C2NS("exp"), C2VM("vm1"), C2Command("hostname"), C2Timeout(50*time.Millisecond))
	if err == nil || !strings.Contains(err.Error(), "timeout running 'cc exec hostname'") {
		t.Errorf("ExecC2Command(hostname, 50ms timeout) error = %v, want a timeout", err)
	}

	want := []string{"cc with-filter uuid=uuid-vm1 exec hostname"}
	if diff := cmp.Diff(want, ccSequence(received())); diff != "" {
		t.Errorf("ExecC2Command(hostname, 50ms timeout) sent cc commands mismatch (-want +got):\n%s", diff)
	}
}

// ExecC2Command reports minimega's error for a command that names its filter.
func TestExecC2CommandNamedFilterReportsErrors(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	cluster := &c2Cluster{withFilter: true}

	received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
		if strings.HasPrefix(cmd.Base, ccWithFilterPrefix) {
			return []*minicli.Response{mmtest.Error("head", "boom")}
		}

		return cluster.reply(cmd)
	})

	_, err := ExecC2Command(C2NS("exp"), C2VM("vm1"), C2Command("hostname"))
	if err == nil || !strings.Contains(err.Error(), "running 'cc exec hostname' in vm vm1") ||
		!strings.Contains(err.Error(), "boom") {
		t.Errorf("ExecC2Command() error = %v, want one naming the command, the VM and minimega's error", err)
	}

	want := []string{"cc with-filter uuid=uuid-vm1 exec hostname"}
	if diff := cmp.Diff(want, ccSequence(received())); diff != "" {
		t.Errorf("ExecC2Command() sent cc commands mismatch (-want +got):\n%s", diff)
	}
}

// When minimega does not say whether it has `cc with-filter`, the filter is
// set around the command, which every minimega can do.
func TestExecC2CommandSetsFilterWhenHelpFails(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	cluster := &c2Cluster{withFilter: true}

	received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == helpCCCmd {
			return []*minicli.Response{mmtest.Error("head", "boom")}
		}

		return cluster.reply(cmd)
	})

	id, err := ExecC2Command(C2NS("exp"), C2VM("vm1"), C2Command("hostname"))
	if err != nil || id != "1" {
		t.Fatalf("ExecC2Command() = %q, %v, want 1", id, err)
	}

	want := []string{"cc filter uuid=uuid-vm1", "cc exec hostname", clearCCFilterCmd}
	if diff := cmp.Diff(want, ccSequence(received())); diff != "" {
		t.Errorf("ExecC2Command() sent cc commands mismatch (-want +got):\n%s", diff)
	}
}

// A context that ends before the command is sent posts nothing.
func TestExecC2CommandNamedFilterContextEnded(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	cluster := &c2Cluster{withFilter: true}
	received := useFakeMinimega(t, cluster.reply)

	// Learn that minimega has cc with-filter first, so the call below does
	// not ask.
	if got, err := ccWithFilterSupported(context.Background()); err != nil || !got {
		t.Fatalf("ccWithFilterSupported() = %t, %v, want true", got, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := ExecC2Command(
		C2NS("exp"), C2VM("vm1"), C2SkipActiveClientCheck(true), C2Command("hostname"), C2Context(ctx),
	)
	if err == nil {
		t.Error("ExecC2Command(canceled ctx) error = nil, want an error")
	}

	if got := ccSequence(received()); len(got) != 0 {
		t.Errorf("ExecC2Command(canceled ctx) sent cc commands %q, want none", got)
	}
}

// A compute node can run an older minimega than the head node, which answers
// for `help cc` alone. Once a host rejects `cc with-filter`, the command is
// posted with the filter set around it, and so are the commands after it.
func TestExecC2CommandSetsFilterOnceAHostRejects(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	cluster := &c2Cluster{withFilter: false}

	received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
		if cmd.Base == helpCCCmd {
			return []*minicli.Response{mmtest.Text("head", ccHelp(true))}
		}

		return cluster.reply(cmd)
	})

	id, err := ExecC2Command(C2NS("exp"), C2VM("vm1"), C2Command("hostname"))
	if err != nil || id != "1" {
		t.Fatalf("ExecC2Command() = %q, %v, want 1", id, err)
	}

	id, err = ExecC2Command(C2NS("exp"), C2VM("vm1"), C2Command("uptime"))
	if err != nil || id != "2" {
		t.Fatalf("second ExecC2Command() = %q, %v, want 2", id, err)
	}

	want := []string{
		"cc with-filter uuid=uuid-vm1 exec hostname",
		"cc filter uuid=uuid-vm1", "cc exec hostname", clearCCFilterCmd,
		"cc filter uuid=uuid-vm1", "cc exec uptime", clearCCFilterCmd,
	}
	if diff := cmp.Diff(want, ccSequence(received())); diff != "" {
		t.Errorf("ExecC2Command() sent cc commands mismatch (-want +got):\n%s", diff)
	}

	if got := mmtest.Count(received(), helpCCCmd); got != 1 {
		t.Errorf("ExecC2Command() asked for the cc help %d times, want 1", got)
	}

	// until phenix forgets the cluster
	ForgetCluster()

	if got, err := ccWithFilterSupported(context.Background()); err != nil || !got {
		t.Errorf("ccWithFilterSupported() after ForgetCluster = %t, %v, want true", got, err)
	}
}
