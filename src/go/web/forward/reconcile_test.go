package forward

import (
	"context"
	"errors"
	"maps"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/experiment"
	"phenix/api/vm"
	"phenix/app"
	"phenix/store"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	"phenix/util/plog/plogtest"
	"phenix/util/polltest"
	"phenix/util/pubsub"
	ft "phenix/web/forward/forwardtypes"
)

// openTunnel is a tunnel the fake minimega of a cluster keeps.
type openTunnel struct {
	id, src int
	dst     string
	dport   int
}

// cluster is minimega for the reconciler, on one node, node1: the VM states, the VMs without a miniccc client and the
// VNC endpoint are given, and the fake minimega opens, lists and closes the tunnels.
type cluster struct {
	mm.Minimega

	mu       sync.Mutex
	states   map[string]string
	noClient map[string]bool
	// VMs whose guest hostname is not the VM name
	renamed map[string]bool
	open    map[string][]openTunnel
	nextID  int
	// what the VM's node answers to a tunnel listing or to opening a tunnel, "" for success
	listErr, openErr string
	// the failure of a read of the VM states, nil for success
	statesErr error
	// runs at each read of the VM states when set
	onStates func()
	vnc      mm.VNCInfo
	// the failure of a read of the VNC endpoint, nil for success
	vncErr error
	// the failure of a read of the VM's node, nil for success
	hostErr error
	// the tunnels asked for, as "<vm> <src port> <dst> <dst port>"
	asked []string
	// reads of the VM states, of a VM's tunnels and of the VNC endpoint
	stateReads, listings, vncReads int
}

func (*cluster) IsHeadnode(string) bool { return true }

func (c *cluster) GetVMHost(...mm.Option) (string, error) { return "node1", c.hostErr }

func (c *cluster) GetVNCInfo(...mm.Option) (mm.VNCInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.vncReads++

	return c.vnc, c.vncErr
}

func (c *cluster) GetVMStates(...mm.Option) (map[string]string, error) {
	if c.onStates != nil {
		c.onStates()
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.stateReads++

	if c.statesErr != nil {
		return nil, c.statesErr
	}

	return maps.Clone(c.states), nil
}

func (c *cluster) ActiveC2Clients(_ string, refs []mm.C2ClientRef) map[mm.C2ClientRef]bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	active := make(map[mm.C2ClientRef]bool, len(refs))
	for _, ref := range refs {
		active[ref] = !c.noClient[ref.VM] && (ref.ByUUID || !c.renamed[ref.VM])
	}

	return active
}

// set changes the cluster while it serves.
func (c *cluster) set(change func(c *cluster)) {
	c.mu.Lock()
	defer c.mu.Unlock()

	change(c)
}

// handle answers the tunnel commands of the fake minimega.
func (c *cluster) handle(cmd mmtest.Command) []*minicli.Response {
	c.mu.Lock()
	defer c.mu.Unlock()

	fields := strings.Fields(cmd.Base)
	if len(fields) < 4 || fields[0] != "cc" || fields[1] != "tunnel" {
		return nil
	}

	switch {
	case fields[2] == "list":
		c.listings++

		vm := fields[3]

		switch {
		case c.listErr != "":
			return []*minicli.Response{mmtest.Error("node1", c.listErr)}
		case c.noClient[vm]:
			return []*minicli.Response{mmtest.Error("node1", "no such client: "+vm)}
		}

		rows := [][]string{}
		for _, t := range c.open[vm] {
			rows = append(rows, []string{vm, strconv.Itoa(t.id), strconv.Itoa(t.src), t.dst, strconv.Itoa(t.dport)})
		}

		return []*minicli.Response{mmtest.Tabular("node1", []string{"vm", "id", "src port", "dst", "dst port"}, rows...)}
	case fields[2] == "close" && len(fields) == 5:
		id, _ := strconv.Atoi(fields[4])
		c.open[fields[3]] = slices.DeleteFunc(c.open[fields[3]], func(t openTunnel) bool { return t.id == id })
	case len(fields) == 6:
		vm := fields[2]
		src, _ := strconv.Atoi(fields[3])
		dport, _ := strconv.Atoi(fields[5])

		c.asked = append(c.asked, strings.Join(fields[2:], " "))

		if c.openErr != "" {
			return []*minicli.Response{mmtest.Error("node1", c.openErr)}
		}

		for _, tunnels := range c.open {
			for _, t := range tunnels {
				if t.src == src {
					return []*minicli.Response{mmtest.Error("node1", "listen tcp :"+fields[3]+": bind: address already in use")}
				}
			}
		}

		c.nextID++
		c.open[vm] = append(c.open[vm], openTunnel{id: c.nextID, src: src, dst: fields[4], dport: dport})
	}

	return nil
}

// tunnelsAsked returns the tunnels asked for so far, and forgets them.
func (c *cluster) tunnelsAsked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	asked := c.asked
	c.asked = nil

	return asked
}

// useCluster installs c as minimega for forwards, with the store, the running experiments and the forwards of
// useForwards; every VM of c runs unless c gives its state.
func useCluster(t *testing.T, c *cluster, running []string, forwarded ...ft.Listener) *cluster {
	t.Helper()

	useForwards(t, running, nil, forwarded...)

	if c.open == nil {
		c.open = make(map[string][]openTunnel)
	}

	mm.DefaultMM = c //nolint:reassign // install test double; useForwards restores minimega

	mmtest.Use(t, c.handle)

	return c
}

// fakeClock is the clock of the retries, which a test moves.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.t = c.t.Add(d)
}

// useClock makes a fake clock the clock of the retries until the test ends.
func useClock(t *testing.T) *fakeClock {
	t.Helper()

	clock := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}

	original := now
	now = clock.Now

	t.Cleanup(func() { now = original })

	return clock
}

// storeExperiment stores experiment exp as started at start ("" for stopped), with one VM for each of the
// phenix/startup-autotunnel annotations, by VM name.
func storeExperiment(t *testing.T, start string, autotunnels map[string][]any) {
	t.Helper()

	const name = "exp"

	nodes := make([]any, 0, len(autotunnels))

	for _, vm := range slices.Sorted(maps.Keys(autotunnels)) {
		nodes = append(nodes, map[string]any{
			"type":        "VirtualMachine",
			"general":     map[string]any{"hostname": vm},
			"annotations": map[string]any{"phenix/startup-autotunnel": autotunnels[vm]},
		})
	}

	c, _ := store.NewConfig("experiment/" + name)
	c.Spec = map[string]any{"experimentName": name, "topology": map[string]any{"nodes": nodes}}
	c.Status = map[string]any{"startTime": start}

	if err := store.Get(
		&store.Config{Version: c.Version, Kind: c.Kind, Metadata: c.Metadata},
	); err == nil {
		if err := store.Update(c); err != nil {
			t.Fatalf("store.Update(experiment/%s) = %v", name, err)
		}

		return
	}

	if err := store.Create(c); err != nil {
		t.Fatalf("store.Create(experiment/%s) = %v", name, err)
	}
}

// forwardOf returns the forward held under the key of l, the zero forward when there is none.
func forwardOf(l ft.Listener) ft.Listener {
	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	return forwards[l.ToKey()]
}

// logFields returns the named fields of the records logged with msg since the last take, and forgets every record.
func logFields(t *testing.T, logs *plogtest.Logs, msg string, names ...string) []map[string]any {
	t.Helper()

	records := logs.Records(t, plogtest.Message(msg))
	got := make([]map[string]any, 0, len(records))

	for _, record := range records {
		fields := make(map[string]any, len(names))
		for _, name := range names {
			fields[name] = record[name]
		}

		got = append(got, fields)
	}

	return got
}

// A forward whose open tunnel is gone, as after a VM restart, opens again from the same cluster port, and its close
// and its recovery are logged. The next pass finds the tunnel open and asks for nothing.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards and the logger
func TestReconcileReopensAClosedTunnelOnItsPort(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", SrcPort: 2222, DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusActive,
	}

	c := useCluster(t, &cluster{states: map[string]string{"vm": "RUNNING"}}, []string{"exp"}, forward)
	logs := plogtest.Capture(t)
	before := reaperQueued()

	reconcile(t.Context())

	if diff := cmp.Diff([]string{"vm 50001 127.0.0.1 22"}, c.tunnelsAsked()); diff != "" {
		t.Errorf("reconcile() tunnels asked for mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]ft.Listener{forward}, heldForwards()); diff != "" {
		t.Errorf("reconcile() forwards mismatch (-want +got):\n%s", diff)
	}

	if got := reaperQueued() - before; got != 0 {
		t.Errorf("reconcile() announced %d changes of a forward that is active again, want 0", got)
	}

	closed := logFields(t, logs, "port forward tunnel closed; phenix opens it again", "exp", "vm", "cport", "reason")
	if diff := cmp.Diff(
		[]map[string]any{{"exp": "exp", "vm": "vm", "cport": 50001.0, "reason": "its tunnel is not listed"}},
		closed,
	); diff != "" {
		t.Errorf("reconcile() closed logs mismatch (-want +got):\n%s", diff)
	}

	active := logFields(t, logs, "port forward active", "exp", "vm", "sport", "dport", "cport", "how")
	if diff := cmp.Diff(
		[]map[string]any{{"exp": "exp", "vm": "vm", "sport": 2222.0, "dport": 22.0, "cport": 50001.0, "how": "opened its tunnel"}},
		active,
	); diff != "" {
		t.Errorf("reconcile() active logs mismatch (-want +got):\n%s", diff)
	}

	reconcile(t.Context())

	if got := c.tunnelsAsked(); len(got) != 0 {
		t.Errorf("reconcile() with the tunnel open asked for %v, want nothing", got)
	}
}

// A tunnel that fails to open is tried again after 5 s, then after twice the last delay up to 2 min. The first
// failure logs a warning, the fifth an error, and the recovery an info record; a success starts the delays again.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards, the logger and the clock
func TestReconcileBacksOffAndLogs(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", SrcPort: 2222, DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusActive,
	}

	clock := useClock(t)
	c := useCluster(
		t,
		&cluster{states: map[string]string{"vm": "RUNNING"}, openErr: "vm busy"},
		[]string{"exp"},
		forward,
	)
	logs := plogtest.Capture(t)

	steps := []struct {
		advance time.Duration
		tries   int
		next    time.Duration
		fix     bool
		status  string
	}{
		{advance: 0, tries: 1, next: 5 * time.Second, status: ft.StatusRetrying},
		{advance: 4 * time.Second, tries: 0, next: time.Second, status: ft.StatusRetrying},
		{advance: time.Second, tries: 1, next: 10 * time.Second, status: ft.StatusRetrying},
		{advance: 10 * time.Second, tries: 1, next: 20 * time.Second, status: ft.StatusRetrying},
		{advance: 20 * time.Second, tries: 1, next: 40 * time.Second, status: ft.StatusRetrying},
		{advance: 40 * time.Second, tries: 1, next: 80 * time.Second, status: ft.StatusRetrying},
		{advance: 80 * time.Second, tries: 1, next: 2 * time.Minute, status: ft.StatusRetrying},
		{advance: 2 * time.Minute, tries: 1, next: 2 * time.Minute, status: ft.StatusRetrying},
		{advance: 2 * time.Minute, tries: 1, fix: true, status: ft.StatusActive},
	}

	for i, step := range steps {
		clock.Advance(step.advance)

		if step.fix {
			c.set(func(c *cluster) { c.openErr = "" })
		}

		due := reconcile(t.Context())

		if got := len(c.tunnelsAsked()); got != step.tries {
			t.Errorf("step %d: reconcile() tried %d times, want %d", i, got, step.tries)
		}

		var wantDue time.Time
		if step.next != 0 {
			wantDue = clock.Now().Add(step.next)
		}

		if !due.Equal(wantDue) {
			t.Errorf("step %d: reconcile() next retry = %v, want %v", i, due, wantDue)
		}

		if held := forwardOf(forward); held.Status != step.status || (held.Error != "") != (step.status == ft.StatusRetrying) {
			t.Errorf("step %d: forward status = %q, error %q; want %q with an error when retrying", i, held.Status, held.Error, step.status)
		}
	}

	// the tunnel closes again, and the next failure is a first one
	c.set(func(c *cluster) { c.open, c.openErr = map[string][]openTunnel{}, "vm busy" })

	if due := reconcile(t.Context()); !due.Equal(clock.Now().Add(retryFirstDelay)) {
		t.Errorf("reconcile() after a success and a new failure: next retry = %v, want in %v", due, retryFirstDelay)
	}

	fields := []string{"exp", "vm", "sport", "dhost", "dport", "cport", "attempt", "next"}
	failure := map[string]any{"exp": "exp", "vm": "vm", "sport": 2222.0, "dhost": "127.0.0.1", "dport": 22.0, "cport": 50001.0}

	with := func(attempt int, next string) map[string]any {
		m := maps.Clone(failure)
		m["attempt"], m["next"] = float64(attempt), next

		return m
	}

	if diff := cmp.Diff([]map[string]any{with(1, "5s"), with(1, "5s")},
		logFields(t, logs, "opening the tunnel of a port forward failed; retrying", fields...),
		cmpopts.IgnoreSliceElements(func(m map[string]any) bool { return m["attempt"] != 1.0 })); diff != "" {
		t.Errorf("warnings mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]map[string]any{with(5, "1m20s")},
		logFields(t, logs, "opening the tunnel of a port forward keeps failing; still retrying", fields...)); diff != "" {
		t.Errorf("errors mismatch (-want +got):\n%s", diff)
	}

	levels := map[string]int{}
	for _, record := range logs.Records(t, nil) {
		if strings.HasPrefix(record["msg"].(string), "opening the tunnel") || record["msg"] == "port forward active" {
			levels[record["level"].(string)]++
		}
	}

	if diff := cmp.Diff(map[string]int{"WARN": 2, "ERROR": 1, "INFO": 1, "DEBUG": 5}, levels); diff != "" {
		t.Errorf("log levels of the tries mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]map[string]any{{"attempt": 8.0, "how": "opened its tunnel"}},
		logFields(t, logs, "port forward active", "attempt", "how")); diff != "" {
		t.Errorf("recovery logs mismatch (-want +got):\n%s", diff)
	}
}

// A failed tunnel listing keeps the forwards as they are and warns once, while the VM's miniccc client is active, also
// when the guest's hostname is not the VM name. Without a client, the listing fails as the tunnels are gone: the
// forward waits, without a warning.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards and the logger
func TestReconcileKeepsForwardsWhenListingFails(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusActive,
	}

	c := useCluster(
		t,
		&cluster{states: map[string]string{"vm": "RUNNING"}, renamed: map[string]bool{"vm": true}, listErr: "minimega busy"},
		[]string{"exp"},
		forward,
	)
	logs := plogtest.Capture(t)

	reconcile(t.Context())
	reconcile(t.Context())

	if got := c.tunnelsAsked(); len(got) != 0 {
		t.Errorf("reconcile() with a failed listing asked for %v, want nothing", got)
	}

	if diff := cmp.Diff([]ft.Listener{forward}, heldForwards()); diff != "" {
		t.Errorf("reconcile() with a failed listing forwards mismatch (-want +got):\n%s", diff)
	}

	const failed = "port forwards kept as they are: listing the VM's tunnels failed"

	if diff := cmp.Diff([]map[string]any{{"exp": "exp", "vm": "vm"}}, logFields(t, logs, failed, "exp", "vm")); diff != "" {
		t.Errorf("two passes with a failed listing logged mismatch (-want +got):\n%s", diff)
	}

	c.set(func(c *cluster) { c.listErr, c.noClient = "", map[string]bool{"vm": true} })

	reconcile(t.Context())

	want := forward
	want.Status = ft.StatusWaiting

	if diff := cmp.Diff([]ft.Listener{want}, heldForwards()); diff != "" {
		t.Errorf("reconcile() without a miniccc client forwards mismatch (-want +got):\n%s", diff)
	}

	if n := len(logs.Records(t, plogtest.Message(failed))); n != 1 {
		t.Errorf("reconcile() without a miniccc client logged %d listing failures in all, want the first 1", n)
	}
}

// A forward waits without a word while its VM is paused, and waits while it does not run or has no miniccc client.
// Once the client is late by c2Grace, each check fails; once the client is back, the tunnel opens on the port it had.
// A lifecycle change of the VM gives the client that time again, and a VM that stopped ends the delay of the next try.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards, the logger and the clock
func TestReconcileWaitsForTheVMAndItsClient(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", SrcPort: 2222, DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusActive,
	}

	clock := useClock(t)
	c := useCluster(t, &cluster{states: map[string]string{"vm": "PAUSED"}}, []string{"exp"}, forward)
	logs := plogtest.Capture(t)

	steps := []struct {
		name    string
		advance time.Duration
		change  func(c *cluster)
		// a lifecycle change of the VM
		changed bool
		status  string
		err     string
		asked   []string
	}{
		{name: "paused", status: ft.StatusActive},
		{name: "killed", change: func(c *cluster) { c.states = map[string]string{} }, status: ft.StatusWaiting},
		{name: "quit", change: func(c *cluster) { c.states["vm"] = "QUIT" }, status: ft.StatusWaiting},
		{
			name:   "started, no client",
			change: func(c *cluster) { c.states["vm"], c.noClient = "RUNNING", map[string]bool{"vm": true} },
			status: ft.StatusWaiting,
		},
		{name: "client late", advance: c2Grace, status: ft.StatusRetrying, err: errNoClient.Error()},
		{
			name:    "client back",
			advance: retryFirstDelay,
			change:  func(c *cluster) { c.noClient = nil },
			status:  ft.StatusActive,
			asked:   []string{"vm 50001 127.0.0.1 22"},
		},
		{name: "client gone", change: func(c *cluster) { c.noClient = map[string]bool{"vm": true} }, status: ft.StatusWaiting},
		{name: "client late again", advance: c2Grace, status: ft.StatusRetrying, err: errNoClient.Error()},
		{name: "reset", changed: true, status: ft.StatusWaiting},
		{name: "client late after the reset", advance: c2Grace, status: ft.StatusRetrying, err: errNoClient.Error()},
		{
			name:   "quit before the next try",
			change: func(c *cluster) { c.states["vm"], c.open = "QUIT", map[string][]openTunnel{} },
			status: ft.StatusWaiting,
		},
		{
			name:   "started, with its client",
			change: func(c *cluster) { c.states["vm"], c.noClient = "RUNNING", nil },
			status: ft.StatusActive,
			asked:  []string{"vm 50001 127.0.0.1 22"},
		},
	}

	for _, step := range steps {
		clock.Advance(step.advance)

		if step.change != nil {
			c.set(step.change)
		}

		if step.changed {
			vmChanged("reset", "exp", "vm")
		}

		reconcile(t.Context())

		held := forwardOf(forward)
		if held.Status != step.status || held.Error != step.err {
			t.Errorf("%s: forward status = %q, error %q; want %q, error %q", step.name, held.Status, held.Error, step.status, step.err)
		}

		if diff := cmp.Diff(step.asked, c.tunnelsAsked(), cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("%s: tunnels asked for mismatch (-want +got):\n%s", step.name, diff)
		}

		if step.name == "paused" {
			if n := len(logs.Records(t, nil)); n != 0 || c.listings != 0 {
				t.Errorf("paused: logged %d records and listed tunnels %d times, want none", n, c.listings)
			}
		}
	}

	if held := forwardOf(forward); held.ClusterPort != 50001 {
		t.Errorf("restored forward cluster port = %d, want 50001", held.ClusterPort)
	}
}

// After a restart of phenix ui, the reconciler reads the phenix/startup-autotunnel forwards of each running
// experiment again: it takes over the tunnels that are still open, so it opens no second one, and opens the others.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards
func TestReconcileRecoversAfterARestart(t *testing.T) {
	c := useCluster(t, &cluster{
		states: map[string]string{"vm": "RUNNING"},
		open:   map[string][]openTunnel{"vm": {{id: 1, src: 50007, dst: "127.0.0.1", dport: 22}}},
		vnc:    mm.VNCInfo{Host: "node1", Port: 5901},
	}, nil)

	storeExperiment(t, "2026-01-01T00:00:00Z", map[string][]any{"vm": {"22", "8080:80", "5901:VNC"}})

	reconcile(t.Context())

	auto := func(src, dst, cport int, qemu bool) ft.Listener {
		return ft.Listener{
			Exp: "exp", VM: "vm", SrcPort: src, DstHost: "127.0.0.1", DstPort: dst, Owner: "bot",
			Status: ft.StatusActive, Auto: true, ClusterHost: "node1", ClusterPort: cport, QEMU: qemu,
		}
	}

	held := heldForwards()

	var opened int

	for _, l := range held {
		if l.DstPort == 80 {
			opened = l.ClusterPort
		}
	}

	want := []ft.Listener{auto(22, 22, 50007, false), auto(5901, 5900, 5901, true), auto(8080, 80, opened, false)}
	if diff := cmp.Diff(want, held); diff != "" {
		t.Errorf("reconcile() after a restart forwards mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string{"vm " + strconv.Itoa(opened) + " 127.0.0.1 80"}, c.tunnelsAsked()); diff != "" {
		t.Errorf("reconcile() after a restart tunnels asked for mismatch (-want +got):\n%s", diff)
	}
}

// A manual forward of a VM that was killed and launched again opens again on its port, as an annotation one does.
// The forwards of an experiment that stopped or started again elsewhere, such as by the phenix command line, are
// dropped and announced; a start reads the annotation's forwards again.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards, and counts the broker's queue
func TestReconcileFollowsRuns(t *testing.T) {
	manual := ft.Listener{
		Exp: "exp", VM: "vm", SrcPort: 8080, DstHost: "10.0.0.5", DstPort: 80, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50002, Status: ft.StatusActive,
	}

	c := useCluster(t, &cluster{states: map[string]string{"vm": "RUNNING"}}, nil, manual)

	storeExperiment(t, "2026-01-01T00:00:00Z", map[string][]any{"vm": {"22"}})

	reconcile(t.Context())

	if got := c.tunnelsAsked(); len(got) != 2 || !slices.Contains(got, "vm 50002 10.0.0.5 80") {
		t.Errorf("reconcile() tunnels asked for = %v, want the manual one on port 50002 and the annotation one", got)
	}

	if n := len(heldForwards()); n != 2 {
		t.Fatalf("reconcile() held %d forwards, want 2", n)
	}

	before := reaperQueued()

	storeExperiment(t, "2026-01-01T01:00:00Z", map[string][]any{"vm": {"22"}})
	reconcile(t.Context())

	// the deletes of both forwards, the create of the annotation's forward, and its update once open
	if got := reaperQueued() - before; got != 4 {
		t.Errorf("reconcile() of an experiment started again announced %d forwards, want 4", got)
	}

	held := heldForwards()
	if len(held) != 1 || held[0].Owner != "bot" || held[0].DstPort != 22 {
		t.Errorf("reconcile() of an experiment started again held %+v, want only its annotation forward", held)
	}

	storeExperiment(t, "", map[string][]any{"vm": {"22"}})
	reconcile(t.Context())

	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	if len(forwards) != 0 || len(works) != 0 || len(restores) != 0 {
		t.Errorf("reconcile() of a stopped experiment left forwards %v, works %v, restores %v; want none", forwards, works, restores)
	}
}

// stopMM lists no tunnels, and holds the opening of a tunnel until released.
type stopMM struct {
	tunnelsMM

	entered chan struct{}
	gate    chan struct{}
	closes  atomic.Int32
}

func (*stopMM) GetVMHost(...mm.Option) (string, error) { return "node1", nil }

func (m *stopMM) CreateTunnel(...mm.Option) error {
	m.entered <- struct{}{}
	<-m.gate

	return nil
}

func (m *stopMM) CloseTunnel(...mm.Option) error {
	m.closes.Add(1)

	return nil
}

// A stop during a pass ends the experiment's work: the pass keeps nothing of it, and closes no tunnel, as a close
// would recreate the namespace.
//
//nolint:paralleltest // replaces the store, minimega and the forwards, and counts the broker's queue
func TestStopDuringReconcileDropsEverything(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u", ClusterPort: 50001, Status: ft.StatusActive,
	}

	useForwards(t, []string{"exp"}, nil, forward)

	fake := &stopMM{entered: make(chan struct{}, 1), gate: make(chan struct{})}
	mm.DefaultMM = fake //nolint:reassign // install test double; useForwards restores minimega

	done := make(chan struct{})

	go func() {
		defer close(done)

		reconcile(t.Context())
	}()

	polltest.Within(t, "the reconciler opening the tunnel", func() { <-fake.entered })

	forwardsMu.Lock()
	ctx := works["exp"].ctx
	forwardsMu.Unlock()

	dropExperimentForwards("exp")

	if ctx.Err() == nil {
		t.Error("dropExperimentForwards(exp) left the experiment's work running")
	}

	before := reaperQueued()

	close(fake.gate)
	polltest.Within(t, "the pass ending", func() { <-done })

	if held := heldForwards(); len(held) != 0 {
		t.Errorf("a pass during a stop kept %+v, want nothing", held)
	}

	if n := fake.closes.Load(); n != 0 {
		t.Errorf("a pass during a stop closed %d tunnels, want 0", n)
	}

	if got := reaperQueued() - before; got != 0 {
		t.Errorf("a pass during a stop announced %d changes, want 0", got)
	}
}

// A VM lifecycle change asks for a pass, and makes the next one that can read the VM states try at once, whatever the
// delay of a forward.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards and the clock
func TestVMChangeTriesAtOnce(t *testing.T) {
	var (
		retrying = ft.Listener{
			Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
			ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusRetrying, Error: "vm busy",
		}
		vnc = ft.Listener{
			Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 5900, Owner: "u",
			ClusterHost: "node1", ClusterPort: 5901, Status: ft.StatusRetrying, Error: "vm busy", QEMU: true,
		}
	)

	clock := useClock(t)
	c := useCluster(
		t,
		&cluster{states: map[string]string{"vm": "RUNNING"}, vnc: mm.VNCInfo{Host: "node2", Port: 5902}},
		[]string{"exp"},
		retrying,
		vnc,
	)

	forwardsMu.Lock()
	restores[retrying.ToKey()] = &restore{failures: 3, next: clock.Now().Add(time.Minute)}
	restores[vnc.ToKey()] = &restore{failures: 3, next: clock.Now().Add(time.Minute)}
	forwardsMu.Unlock()

	reconcile(t.Context())

	if got := c.tunnelsAsked(); len(got) != 0 || c.vncReads != 0 {
		t.Errorf("reconcile() before the retries are due asked for %v and read %d VNC endpoints, want nothing", got, c.vncReads)
	}

	select {
	case <-nudges:
	default:
	}

	// the cluster still has the VM as running, as after a relaunch
	if err := vm.Kill(t.Context(), "exp", "vm"); err != nil {
		t.Fatalf("vm.Kill(exp, vm) = %v", err)
	}

	select {
	case <-nudges:
	default:
		t.Error("vm.Kill(exp, vm) did not ask for a pass")
	}

	c.set(func(c *cluster) { c.statesErr = errors.New("minimega busy") })
	reconcile(t.Context())

	if got := c.tunnelsAsked(); len(got) != 0 {
		t.Errorf("reconcile() without the VM states asked for %v, want nothing", got)
	}

	c.set(func(c *cluster) { c.statesErr = nil })
	reconcile(t.Context())

	if diff := cmp.Diff([]string{"vm 50001 127.0.0.1 22"}, c.tunnelsAsked()); diff != "" {
		t.Errorf("reconcile() after a VM change tunnels asked for mismatch (-want +got):\n%s", diff)
	}

	if held := forwardOf(vnc); held.ClusterHost != "node2" || held.ClusterPort != 5902 {
		t.Errorf("reconcile() after a VM change VNC endpoint = %s, want node2:5902", held.ClusterEndpoint())
	}
}

// The reconciler's loop passes at once, and ends with its context, ending the work of every experiment.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards
func TestReconcileUntilEndsWithItsContext(t *testing.T) {
	useCluster(t, &cluster{states: map[string]string{"vm": "RUNNING"}}, nil)
	storeExperiment(t, "2026-01-01T00:00:00Z", map[string][]any{"vm": {"22"}})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		reconcileUntil(ctx)
	}()

	polltest.Until(t, "the first pass opening the annotation's forward", func() bool {
		held := heldForwards()

		return len(held) == 1 && held[0].Status == ft.StatusActive
	})

	forwardsMu.Lock()
	work := works["exp"]
	forwardsMu.Unlock()

	cancel()
	polltest.Within(t, "the loop ending", func() { <-done })

	if work.ctx.Err() == nil {
		t.Error("reconcileUntil left the work of exp running after its context ended")
	}
}

// A failed read of the VM states keeps the forwards as they are and warns once for each run of failures: a success
// ends the run, so the next failure warns again.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards and the logger
func TestReconcileKeepsForwardsWhenStatesFail(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusActive,
	}

	c := useCluster(t, &cluster{
		states:    map[string]string{"vm": "RUNNING"},
		open:      map[string][]openTunnel{"vm": {{id: 1, src: 50001, dst: "127.0.0.1", dport: 22}}},
		statesErr: errors.New("minimega busy"),
	}, []string{"exp"}, forward)
	logs := plogtest.Capture(t)

	const failed = "port forwards not checked: reading the VM states failed"

	for _, step := range []struct {
		name     string
		statesOK bool
		warnings int
	}{
		{name: "first failure", warnings: 1},
		{name: "second failure", warnings: 1},
		{name: "success", statesOK: true, warnings: 1},
		{name: "new failure", warnings: 2},
	} {
		c.set(func(c *cluster) {
			c.statesErr = nil
			if !step.statesOK {
				c.statesErr = errors.New("minimega busy")
			}
		})

		reconcile(t.Context())

		if diff := cmp.Diff([]ft.Listener{forward}, heldForwards()); diff != "" {
			t.Errorf("%s: reconcile() forwards mismatch (-want +got):\n%s", step.name, diff)
		}

		if got := c.tunnelsAsked(); len(got) != 0 {
			t.Errorf("%s: reconcile() asked for %v, want nothing", step.name, got)
		}

		records := logs.Records(t, plogtest.Message(failed))
		if len(records) != step.warnings {
			t.Errorf("%s: reconcile() logged %d state read failures in all, want %d", step.name, len(records), step.warnings)
		}

		for _, record := range records {
			if record["level"] != "WARN" || record["exp"] != "exp" {
				t.Errorf("%s: state read failure logged %v, want a warning for exp", step.name, record)
			}
		}
	}
}

// A retry that came due while the pass could not try it, as for a paused VM or a failed read of minimega, is left to
// the ticker: the pass reports no due retry, so the loop does not pass again at once.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards and the clock
func TestReconcileLeavesAMissedRetryToTheTicker(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusRetrying, Error: "vm busy",
	}

	for name, change := range map[string]func(c *cluster){
		"paused VM":             func(c *cluster) { c.states["vm"] = "PAUSED" },
		"failed state read":     func(c *cluster) { c.statesErr = errors.New("minimega busy") },
		"failed tunnel listing": func(c *cluster) { c.listErr = "minimega busy" },
	} {
		t.Run(name, func(t *testing.T) {
			clock := useClock(t)
			c := useCluster(
				t,
				&cluster{states: map[string]string{"vm": "RUNNING"}},
				[]string{"exp"},
				forward,
			)

			forwardsMu.Lock()
			restores[forward.ToKey()] = &restore{failures: 1, next: clock.Now().Add(retryFirstDelay)}
			forwardsMu.Unlock()

			c.set(change)
			clock.Advance(retryFirstDelay + time.Second)

			if due := reconcile(t.Context()); !due.IsZero() {
				t.Errorf("reconcile() with a %s next retry = %v, want none (now is %v)", name, due, clock.Now())
			}

			if got := c.tunnelsAsked(); len(got) != 0 {
				t.Errorf("reconcile() with a %s asked for %v, want nothing", name, got)
			}
		})
	}
}

// markOperation records in the stored status of experiment name that this process starts it (key "starting") or stops
// it (key "stopping").
func markOperation(t *testing.T, name, key string) {
	t.Helper()

	host, _ := os.Hostname()

	c, _ := store.NewConfig("experiment/" + name)
	if err := store.Get(c); err != nil {
		t.Fatalf("store.Get(experiment/%s) = %v", name, err)
	}

	c.Status[key] = map[string]any{"since": "2026-01-01T00:00:00Z", "pid": os.Getpid(), "host": host}

	if err := store.Update(c); err != nil {
		t.Fatalf("store.Update(experiment/%s) = %v", name, err)
	}
}

// The forwards that apps ask for while an experiment starts wait for its run. When the start ends without a run, such
// as when a later app fails or for a dry run, they are dropped and announced.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards and the logger
func TestReconcileDropsTheForwardsOfAStartWithoutARun(t *testing.T) {
	for name, start := range map[string]string{"failed start": "", "dry run": "2026-01-01T00:00:00Z-DRYRUN"} {
		t.Run(name, func(t *testing.T) {
			useCluster(t, &cluster{states: map[string]string{"vm": "RUNNING"}}, nil)
			logs := plogtest.Capture(t)

			storeExperiment(t, "", map[string][]any{"vm": {"22"}})
			markOperation(t, "exp", "starting")

			want([]app.CreateTunnel{{Experiment: "exp", VM: "vm", Sport: "22", Dhost: "127.0.0.1", Dport: "22", User: "bot", Auto: true}})

			reconcile(t.Context())

			if held := heldForwards(); len(held) != 1 || held[0].Status != ft.StatusWaiting {
				t.Fatalf("reconcile() while exp starts held %+v, want its forward, waiting", held)
			}

			storeExperiment(t, start, map[string][]any{"vm": {"22"}})

			before := reaperQueued()

			reconcile(t.Context())

			forwardsMu.Lock()
			left := len(forwards) + len(works) + len(restores)
			forwardsMu.Unlock()

			if left != 0 {
				t.Errorf("reconcile() after a %s left %d forwards, works and restores, want none", name, left)
			}

			if got := reaperQueued() - before; got != 1 {
				t.Errorf("reconcile() after a %s announced %d changes, want the delete of the forward", name, got)
			}

			if diff := cmp.Diff([]map[string]any{{"exp": "exp"}},
				logFields(t, logs, "experiment did not start: dropping its port forwards", "exp")); diff != "" {
				t.Errorf("reconcile() after a %s logs mismatch (-want +got):\n%s", name, diff)
			}
		})
	}
}

// reconcilerRuns reports whether a goroutine of the reconciler runs.
func reconcilerRuns() bool {
	buf := make([]byte, 1<<20)
	stacks := string(buf[:runtime.Stack(buf, true)])

	return strings.Contains(stacks, "phenix/web/forward.takeRequests") ||
		strings.Contains(stacks, "phenix/web/forward.reconcileUntil")
}

// Start takes the forwards that apps ask for on the create-tunnel topic and opens their tunnels, until its context
// ends, which ends its goroutines.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards, and starts the reconciler
func TestStartOpensTheForwardsAppsAskFor(t *testing.T) {
	c := useCluster(t, &cluster{states: map[string]string{"vm": "RUNNING"}}, []string{"exp"})

	startOnce = sync.Once{}
	t.Cleanup(func() { startOnce = sync.Once{} })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	Start(ctx)

	polltest.Within(t, "the reconciler taking the request", func() {
		pubsub.Publish("create-tunnel", app.CreateTunnel{
			Experiment: "exp", VM: "vm", Sport: "2222", Dhost: "127.0.0.1", Dport: "22", User: "bot", Auto: true,
		})
	})

	polltest.Until(t, "the forward opening", func() bool {
		held := heldForwards()

		return len(held) == 1 && held[0].Status == ft.StatusActive && held[0].SrcPort == 2222
	})

	if got := c.tunnelsAsked(); len(got) != 1 || !strings.HasSuffix(got[0], " 127.0.0.1 22") {
		t.Errorf("Start() tunnels asked for = %v, want one to 127.0.0.1 port 22", got)
	}

	cancel()

	polltest.Until(t, "the reconciler's goroutines ending", func() bool { return !reconcilerRuns() })
}

// A pass drops the forwards of an experiment that does not run only once it read that no process starts it: forwards
// asked for after the read wait for the next pass.
//
//nolint:paralleltest // replaces the store, minimega and the forwards
func TestFollowRunsKeepsTheForwardsItDidNotCheck(t *testing.T) {
	forward := ft.Listener{Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "bot", Status: ft.StatusWaiting}

	useForwards(t, nil, nil, forward)

	forwardsMu.Lock()
	workLocked("exp")
	forwardsMu.Unlock()

	stored := map[string]store.Config{"exp": {}}

	for _, step := range []struct {
		starting map[string]bool
		gone     int
	}{
		{starting: map[string]bool{}, gone: 0},
		{starting: map[string]bool{"exp": true}, gone: 0},
		{starting: map[string]bool{"exp": false}, gone: 1},
	} {
		if gone, _ := followRuns(nil, stored, step.starting); len(gone) != step.gone {
			t.Errorf("followRuns(starting %v) dropped %d forwards, want %d", step.starting, len(gone), step.gone)
		}
	}
}

// A pass reads the VNC endpoint of a running VM again, as a relaunch that phenix ui does not hear of, such as one by the
// phenix command line, moves it. A failed read keeps an active forward as it is, and warns once; a forward that is not
// active then waits for its next try.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards, the logger and the clock
func TestReconcileFollowsTheVNCEndpoint(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 5900, Owner: "u",
		ClusterHost: "node1", ClusterPort: 5901, Status: ft.StatusActive, QEMU: true,
	}

	clock := useClock(t)
	c := useCluster(t, &cluster{states: map[string]string{"vm": "RUNNING"}}, []string{"exp"}, forward)
	logs := plogtest.Capture(t)

	for _, step := range []struct {
		name     string
		advance  time.Duration
		change   func(c *cluster)
		reads    int
		status   string
		endpoint string
		warnings int
	}{
		{
			name: "relaunched on another node", change: func(c *cluster) { c.vnc = mm.VNCInfo{Host: "node2", Port: 5902} },
			reads: 1, status: ft.StatusActive, endpoint: "node2:5902",
		},
		{
			name: "failed read", change: func(c *cluster) { c.vncErr = errors.New("minimega busy") },
			reads: 1, status: ft.StatusActive, endpoint: "node2:5902", warnings: 1,
		},
		{name: "failed read again", reads: 1, status: ft.StatusActive, endpoint: "node2:5902", warnings: 1},
		{
			name: "quit", change: func(c *cluster) { c.states["vm"] = "QUIT" },
			status: ft.StatusWaiting, endpoint: "node2:5902", warnings: 1,
		},
		{
			name: "started, failed read", change: func(c *cluster) { c.states["vm"] = "RUNNING" },
			reads: 1, status: ft.StatusRetrying, endpoint: "node2:5902", warnings: 1,
		},
		{
			name: "before the next try", advance: retryFirstDelay - time.Second,
			change: func(c *cluster) { c.vnc, c.vncErr = mm.VNCInfo{Host: "node1", Port: 5903}, nil },
			status: ft.StatusRetrying, endpoint: "node2:5902", warnings: 1,
		},
		{name: "next try", advance: time.Second, reads: 1, status: ft.StatusActive, endpoint: "node1:5903", warnings: 1},
	} {
		clock.Advance(step.advance)

		if step.change != nil {
			c.set(step.change)
		}

		before := c.vncReads

		reconcile(t.Context())

		if got := c.vncReads - before; got != step.reads {
			t.Errorf("%s: reconcile() read the VNC endpoint %d times, want %d", step.name, got, step.reads)
		}

		if held := forwardOf(forward); held.Status != step.status || held.ClusterEndpoint() != step.endpoint {
			t.Errorf("%s: forward = %s at %s, want %s at %s",
				step.name, held.Status, held.ClusterEndpoint(), step.status, step.endpoint)
		}

		kept := logs.Records(t, plogtest.Message("VNC port forwards kept as they are: reading the VM's VNC endpoint failed"))
		if len(kept) != step.warnings {
			t.Errorf("%s: logged %d failed reads in all, want %d", step.name, len(kept), step.warnings)
		}
	}
}

// A closed tunnel whose cluster port something else took meanwhile opens again from another port.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards
func TestReconcileReopensFromAnotherPortWhenItsPortIsTaken(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusActive,
	}

	c := useCluster(t, &cluster{
		states: map[string]string{"vm": "RUNNING"},
		open:   map[string][]openTunnel{"other": {{id: 1, src: 50001, dst: "127.0.0.1", dport: 80}}},
	}, []string{"exp"}, forward)

	reconcile(t.Context())

	held := forwardOf(forward)
	if held.Status != ft.StatusActive || held.ClusterPort == 50001 || held.ClusterPort < forwardPortBase {
		t.Errorf("reconcile() with port 50001 taken: forward = %s from port %d (error %q), want active from another port",
			held.Status, held.ClusterPort, held.Error)
	}

	asked, opened := c.tunnelsAsked(), "vm "+strconv.Itoa(held.ClusterPort)+" 127.0.0.1 22"
	if len(asked) < 2 || asked[0] != "vm 50001 127.0.0.1 22" || asked[len(asked)-1] != opened {
		t.Errorf("reconcile() with port 50001 taken asked for %v, want port 50001 first and %q last", asked, opened)
	}
}

// A forward keeps its cluster port when the host of its VM cannot be read, so that the next try opens the same port.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards
func TestReconcileKeepsTheClusterPortWithoutAHost(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusActive,
	}

	useCluster(t, &cluster{
		states:  map[string]string{"vm": "RUNNING"},
		hostErr: errors.New("no host"),
	}, []string{"exp"}, forward)

	reconcile(t.Context())

	held := forwardOf(forward)
	if held.Status != ft.StatusRetrying || held.ClusterHost != "node1" || held.ClusterPort != 50001 {
		t.Errorf("reconcile() without the host of the VM: forward = %s on %s:%d, want retrying on node1:50001",
			held.Status, held.ClusterHost, held.ClusterPort)
	}
}

// A forward without a cluster port takes over only an open tunnel to its own destination that no other forward has.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards
func TestReconcileTakesOverOnlyItsOwnTunnel(t *testing.T) {
	const listed = 50007

	waiting := func(owner string) ft.Listener {
		return ft.Listener{Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: owner, Status: ft.StatusWaiting}
	}

	holder := waiting("bot")
	holder.ClusterHost, holder.ClusterPort, holder.Status = "node1", listed, ft.StatusActive

	for name, tc := range map[string]struct {
		dst      string
		forwards []ft.Listener
		// the forwards that have the listed tunnel after the pass
		want int
	}{
		"two forwards for one tunnel":   {dst: "127.0.0.1", forwards: []ft.Listener{waiting("u"), waiting("bot")}, want: 1},
		"the tunnel of another forward": {dst: "127.0.0.1", forwards: []ft.Listener{waiting("u"), holder}, want: 1},
		"a tunnel to another host":      {dst: "10.0.0.5", forwards: []ft.Listener{waiting("u")}, want: 0},
	} {
		t.Run(name, func(t *testing.T) {
			useCluster(t, &cluster{
				states: map[string]string{"vm": "RUNNING"},
				open:   map[string][]openTunnel{"vm": {{id: 1, src: listed, dst: tc.dst, dport: 22}}},
			}, []string{"exp"}, tc.forwards...)

			reconcile(t.Context())

			ports := make(map[int]int)

			for _, l := range heldForwards() {
				ports[l.ClusterPort]++

				if l.Status != ft.StatusActive {
					t.Errorf("reconcile() with %s: forward of %s = %s, want active", name, l.Owner, l.Status)
				}
			}

			if ports[listed] != tc.want || len(ports) != len(tc.forwards) {
				t.Errorf("reconcile() with %s: forwards by cluster port = %v, want %d on %d and each on its own",
					name, ports, tc.want, listed)
			}
		})
	}
}

// A request for a forward that phenix has changes nothing. One for the same destination from another source port, which
// phenix cannot keep too, is logged.
//
//nolint:paralleltest // replaces the store, minimega, the forwards and the logger, and counts the broker's queue
func TestWantKeepsTheForwardItHas(t *testing.T) {
	held := ft.Listener{
		Exp: "exp", VM: "vm", SrcPort: 8080, DstHost: "127.0.0.1", DstPort: 80, Owner: "bot", Auto: true,
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusActive,
	}

	useForwards(t, []string{"exp"}, nil, held)

	logs := plogtest.Capture(t)
	before := reaperQueued()

	for _, sport := range []string{"8080", "9090"} {
		want([]app.CreateTunnel{
			{Experiment: "exp", VM: "vm", Sport: sport, Dhost: "127.0.0.1", Dport: "80", User: "bot", Auto: true},
		})
	}

	if diff := cmp.Diff([]ft.Listener{held}, heldForwards()); diff != "" {
		t.Errorf("want() for a forward phenix has: forwards mismatch (-want +got):\n%s", diff)
	}

	if got := reaperQueued() - before; got != 0 {
		t.Errorf("want() for a forward phenix has announced %d changes, want 0", got)
	}

	if diff := cmp.Diff([]map[string]any{{"level": "WARN", "exp": "exp", "vm": "vm", "sport": "9090", "dport": "80"}},
		logFields(t, logs, "ignoring a port forward request", "level", "exp", "vm", "sport", "dport")); diff != "" {
		t.Errorf("want() for a forward phenix has: logs mismatch (-want +got):\n%s", diff)
	}
}

// A pass sends minimega nothing about an experiment that a live process stops, as a command would create its cleared
// namespace again, and keeps its forwards. When the stop fails, the next pass checks them again.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards
func TestReconcileLeavesAStoppingExperiment(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"

	manual := ft.Listener{
		Exp: "exp", VM: "vm", SrcPort: 8080, DstHost: "10.0.0.5", DstPort: 80, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50002, Status: ft.StatusActive,
	}
	annotated := map[string][]any{"vm": {"22"}}

	for name, prepare := range map[string]func(){
		"seen running before":       func() { reconcile(t.Context()) },
		"first seen while it stops": func() {},
		"asked for before it was seen running": func() {
			forwardsMu.Lock()
			defer forwardsMu.Unlock()

			workLocked("exp")
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := useCluster(t, &cluster{states: map[string]string{"vm": "RUNNING"}}, nil, manual)

			storeExperiment(t, start, annotated)
			prepare()
			markOperation(t, "exp", "stopping")
			c.set(func(c *cluster) {
				c.open, c.asked = map[string][]openTunnel{}, nil
				c.stateReads, c.listings = 0, 0
			})

			before := heldForwards()

			reconcile(t.Context())

			if got := c.tunnelsAsked(); c.stateReads != 0 || c.listings != 0 || len(got) != 0 {
				t.Errorf("reconcile() during a stop read the VM states %d times, listed tunnels %d times and asked for %v, want nothing",
					c.stateReads, c.listings, got)
			}

			if diff := cmp.Diff(before, heldForwards()); diff != "" {
				t.Errorf("reconcile() during a stop forwards mismatch (-want +got):\n%s", diff)
			}

			storeExperiment(t, start, annotated)
			reconcile(t.Context())

			held := heldForwards()
			if len(held) != 2 || held[0].Status != ft.StatusActive || held[1].Status != ft.StatusActive {
				t.Errorf("reconcile() after a failed stop held %+v, want the manual and the annotation forward, active", held)
			}

			if got := c.tunnelsAsked(); len(got) != 2 {
				t.Errorf("reconcile() after a failed stop asked for %v, want both tunnels", got)
			}
		})
	}
}

// A pass sends minimega nothing about an experiment whose stop begins while the pass checks another one.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards
func TestReconcileLeavesAnExperimentThatStopsDuringThePass(t *testing.T) {
	forward := func(exp string) ft.Listener {
		return ft.Listener{Exp: exp, VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u", Status: ft.StatusWaiting}
	}

	c := useCluster(t, &cluster{
		states:   map[string]string{"vm": "RUNNING"},
		onStates: func() { markOperation(t, "b", "stopping") },
	}, []string{"a", "b"}, forward("a"), forward("b"))

	reconcile(t.Context())

	if c.stateReads != 1 {
		t.Errorf("reconcile() with a stop of b during the check of a read the VM states %d times, want 1", c.stateReads)
	}

	if held := heldForwards(); len(held) != 2 {
		t.Errorf("reconcile() with a stop of b during the check of a held %+v, want both forwards", held)
	}
}

// A pass asks minimega for no tunnels of an experiment whose stop begins while the pass reads its VM states, and keeps
// its forwards. When the stop fails, the next pass opens them.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards
func TestReconcileLeavesAnExperimentThatStopsWhileItReadsTheVMs(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"

	c := useCluster(t, &cluster{
		states:   map[string]string{"vm": "RUNNING"},
		onStates: func() { markOperation(t, "exp", "stopping") },
	}, nil, ft.Listener{Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u", Status: ft.StatusWaiting})

	storeExperiment(t, start, nil)

	before := heldForwards()

	reconcile(t.Context())

	if got := c.tunnelsAsked(); c.stateReads != 1 || c.listings != 0 || len(got) != 0 {
		t.Errorf("reconcile() with a stop during the read of the VM states read them %d times, listed tunnels %d times and "+
			"asked for %v, want one read and nothing else", c.stateReads, c.listings, got)
	}

	if diff := cmp.Diff(before, heldForwards()); diff != "" {
		t.Errorf("reconcile() with a stop during the read of the VM states forwards mismatch (-want +got):\n%s", diff)
	}

	c.onStates = nil

	storeExperiment(t, start, nil)
	reconcile(t.Context())

	if held := heldForwards(); len(held) != 1 || held[0].Status != ft.StatusActive {
		t.Errorf("reconcile() after a failed stop held %+v, want the forward, active", held)
	}
}

// The forwards asked for before the run of an experiment go with the experiment: at once when this process deletes it,
// and at the next pass when another one did.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega and the forwards
func TestDeletedExperimentDropsItsForwards(t *testing.T) {
	for name, remove := range map[string]func(c *store.Config) error{
		"by this process": func(*store.Config) error { return experiment.Delete("exp") },
		"by another process": func(c *store.Config) error {
			err := store.Delete(c)

			reconcile(t.Context())

			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			useCluster(t, &cluster{}, nil)

			c, _ := store.NewConfig("experiment/exp")
			c.Spec = map[string]any{"experimentName": "exp", "baseDir": t.TempDir() + "/exp"}
			c.Status = map[string]any{"startTime": ""}

			if err := store.Create(c); err != nil {
				t.Fatalf("store.Create(experiment/exp) = %v", err)
			}

			want([]app.CreateTunnel{{Experiment: "exp", VM: "vm", Sport: "22", Dport: "22", User: "bot"}})

			if n := len(heldForwards()); n != 1 {
				t.Fatalf("want() held %d forwards, want 1", n)
			}

			if err := remove(c); err != nil {
				t.Fatalf("deleting experiment exp %s: %v", name, err)
			}

			if held := heldForwards(); len(held) != 0 {
				t.Errorf("a delete %s left the forwards %+v, want none", name, held)
			}
		})
	}
}

// The forwards of an experiment that phenix cannot decode wait until it can read whether the experiment starts.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards and the logger
func TestReconcileKeepsTheForwardsOfAnUnreadableExperiment(t *testing.T) {
	useCluster(t, &cluster{}, nil)
	logs := plogtest.Capture(t)

	c, _ := store.NewConfig("experiment/exp")
	c.Spec = map[string]any{"experimentName": "exp"}
	c.Status = map[string]any{"startTime": "", "starting": "not a marker"}

	if err := store.Create(c); err != nil {
		t.Fatalf("store.Create(experiment/exp) = %v", err)
	}

	want([]app.CreateTunnel{{Experiment: "exp", VM: "vm", Sport: "22", Dport: "22", User: "bot"}})
	reconcile(t.Context())

	if held := heldForwards(); len(held) != 1 || held[0].Status != ft.StatusWaiting {
		t.Errorf("reconcile() of an experiment that does not decode held %+v, want its forward, waiting", held)
	}

	if diff := cmp.Diff([]map[string]any{{"exp": "exp"}},
		logFields(t, logs, "reading whether an experiment starts", "exp")); diff != "" {
		t.Errorf("reconcile() of an experiment that does not decode logs mismatch (-want +got):\n%s", diff)
	}
}

// A retry that comes due while a pass runs starts the next pass at once. One that was due before the pass waits for the
// ticker.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards and the clock
func TestNextRetryDuringAPass(t *testing.T) {
	clock := useClock(t)
	forward := ft.Listener{
		Exp: "a", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusRetrying, Error: "vm busy",
	}
	later := forward
	later.Exp, later.ClusterPort = "b", 50002

	c := useCluster(t, &cluster{states: map[string]string{"vm": "PAUSED"}}, []string{"a", "b"}, forward, later)

	due := clock.Now().Add(time.Second)

	forwardsMu.Lock()
	restores[forward.ToKey()] = &restore{failures: 1, next: due}
	forwardsMu.Unlock()

	// the pass checks experiment a, then the retry of its forward comes due while it checks b
	reads := 0
	c.onStates = func() {
		if reads++; reads == 2 {
			clock.Advance(2 * time.Second)
		}
	}

	if got := reconcile(t.Context()); !got.Equal(due) {
		t.Errorf("reconcile() with a retry that came due during the pass = %v, want %v", got, due)
	}

	if got := reconcile(t.Context()); !got.IsZero() {
		t.Errorf("reconcile() with a retry due before the pass that it could not try = %v, want none", got)
	}
}

// The reconciler's loop passes again before its next tick when a forward is asked for and when a retry comes due.
//
//nolint:paralleltest // replaces the store, minimega, the fake minimega, the forwards and the clock
func TestReconcileUntilWakesBeforeItsTicker(t *testing.T) {
	forward := ft.Listener{
		Exp: "exp", VM: "vm", DstHost: "127.0.0.1", DstPort: 22, Owner: "u",
		ClusterHost: "node1", ClusterPort: 50001, Status: ft.StatusRetrying, Error: "vm busy",
	}

	const delay = 20 * time.Millisecond

	for name, tc := range map[string]struct {
		next time.Duration // until the retry of forward
		wake func(clock *fakeClock)
		want string // the tunnel's destination port
	}{
		"request": {
			next: time.Hour,
			wake: func(*fakeClock) {
				want([]app.CreateTunnel{{Experiment: "exp", VM: "vm", Sport: "80", Dport: "80", User: "bot"}})
			},
			want: " 80",
		},
		"due retry": {next: delay, wake: func(clock *fakeClock) { clock.Advance(delay) }, want: " 22"},
	} {
		t.Run(name, func(t *testing.T) {
			clock := useClock(t)
			c := useCluster(t, &cluster{states: map[string]string{"vm": "RUNNING"}}, []string{"exp"}, forward)

			forwardsMu.Lock()
			restores[forward.ToKey()] = &restore{failures: 1, next: clock.Now().Add(tc.next)}
			forwardsMu.Unlock()

			select {
			case <-nudges:
			default:
			}

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})

			go func() {
				defer close(done)

				reconcileUntil(ctx)
			}()

			defer func() {
				cancel()
				<-done
			}()

			polltest.Until(t, "the first pass listing the tunnels", func() bool {
				c.mu.Lock()
				defer c.mu.Unlock()

				return c.listings > 0
			})

			tc.wake(clock)

			polltest.UntilWithin(t, "the tunnel opening", forwardTickerInterval/2, func() bool {
				asked := c.tunnelsAsked()

				return len(asked) == 1 && strings.HasSuffix(asked[0], tc.want)
			})
		})
	}
}
