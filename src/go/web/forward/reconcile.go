package forward

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"phenix/api/experiment"
	"phenix/app"
	"phenix/store"
	"phenix/types"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
	"phenix/util/plog"
	"phenix/util/pubsub"
	ft "phenix/web/forward/forwardtypes"
)

const (
	// the delay before the second try to open a forward's tunnel, doubled after each failure up to retryMaxDelay.
	retryFirstDelay = 5 * time.Second
	retryMaxDelay   = 2 * time.Minute
	// consecutive failures of a forward that log an error.
	failuresBeforeError = 5

	vncPort      = 5900
	defaultHost  = "127.0.0.1"
	vmRunning    = "RUNNING"
	vmPaused     = "PAUSED"
	statusStarts = "startTime"
	statusStops  = "stopping"
)

// errNoClient is the failure of a forward whose running VM has no miniccc client after c2Grace.
var errNoClient = errors.New("the miniccc client of the VM is not active")

//nolint:gochecknoglobals // tests shorten or replace them
var (
	// how long a forward waits for the miniccc client of its running VM before each check counts as a failure.
	c2Grace = mm.DefaultC2Timeout
	// the clock of the retries.
	now = time.Now
)

//nolint:gochecknoglobals // process-wide reconciler state
var (
	startOnce sync.Once
	// a pass of the reconciler is due; holds at most one.
	nudges = make(chan struct{}, 1)
)

// restore is how opening one forward's tunnel again goes. forwardsMu guards it.
type restore struct {
	// consecutive failed tries, since the forward was last active
	failures int
	// no try before
	next time.Time
	// when the forward began to wait for the miniccc client of its running VM
	clientSince time.Time
}

// work is a running experiment's part of the reconciler. forwardsMu guards it.
type work struct {
	// done once the experiment stops: minimega commands for its forwards give up
	ctx    context.Context //nolint:containedctx // the experiment's lifetime
	cancel context.CancelFunc
	// the start time of the run the forwards belong to, "" until the reconciler sees the experiment running
	start string
	// VMs a lifecycle change asks to check at once
	refresh map[string]bool
	// a read of the experiment's VM states failed, and was logged
	statesFailing bool
	// VMs whose tunnel listing failed, and was logged
	listFailing map[string]bool
	// VMs whose VNC endpoint could not be read, and that was logged
	vncFailing map[string]bool
}

// workLocked returns the work of experiment exp, which it creates when there is none. forwardsMu must be held.
func workLocked(exp string) *work {
	if w, ok := works[exp]; ok {
		return w
	}

	ctx, cancel := context.WithCancel(context.Background())

	w := &work{
		ctx:           ctx,
		cancel:        cancel,
		start:         "",
		refresh:       map[string]bool{},
		statesFailing: false,
		listFailing:   map[string]bool{},
		vncFailing:    map[string]bool{},
	}
	works[exp] = w

	return w
}

// dropLocked forgets experiment exp's forwards and its work, and returns the forwards. forwardsMu must be held.
func dropLocked(exp string) []ft.Listener {
	var gone []ft.Listener

	for _, l := range forwards {
		if l.Exp == exp {
			removeLocked(l)

			gone = append(gone, l)
		}
	}

	for key, owner := range pending {
		if owner == exp {
			delete(pending, key)
		}
	}

	if w, ok := works[exp]; ok {
		w.cancel()
		delete(works, exp)
	}

	return gone
}

// nudge asks for a pass of the reconciler, without waiting.
func nudge() {
	select {
	case nudges <- struct{}{}:
	default:
	}
}

// vmChanged asks the reconciler to check the forwards of the VM at once, after a change to its power or launch.
func vmChanged(_, exp, vm string) {
	forwardsMu.Lock()

	if w, ok := works[exp]; ok {
		w.refresh[vm] = true
	}

	forwardsMu.Unlock()

	nudge()
}

// Start keeps the port forwards of the running experiments open until ctx is done. It takes the forwards that apps
// ask for on the "create-tunnel" topic, and the phenix/startup-autotunnel forwards of each running experiment, and
// checks every forward each forwardTickerInterval and after a VM lifecycle change, opening again each tunnel that is
// gone. Only phenix ui calls it: another process must not open the same tunnels. A second call does nothing.
func Start(ctx context.Context) {
	startOnce.Do(func() {
		requests := pubsub.Subscribe("create-tunnel")

		go takeRequests(ctx, requests)
		go reconcileUntil(ctx)
	})
}

// takeRequests adds the forwards asked for on requests, a "create-tunnel" subscription, until ctx is done.
func takeRequests(ctx context.Context, requests chan any) {
	defer pubsub.Unsubscribe("create-tunnel", requests)

	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-requests:
			tunnel, ok := msg.(app.CreateTunnel)
			if !ok {
				plog.Warn(plog.TypeSystem, "ignoring a create-tunnel message that is not a tunnel", "type", fmt.Sprintf("%T", msg))

				continue
			}

			want([]app.CreateTunnel{tunnel})
		}
	}
}

// reconcileUntil runs a pass of the reconciler now, at each tick, nudge and due retry, until ctx is done.
func reconcileUntil(ctx context.Context) {
	ticker := time.NewTicker(forwardTickerInterval)
	defer ticker.Stop()

	retry := time.NewTimer(forwardTickerInterval)
	defer retry.Stop()

	for {
		if due := reconcile(ctx); !due.IsZero() {
			retry.Reset(max(due.Sub(now()), 0))
		} else {
			retry.Stop()
		}

		select {
		case <-ctx.Done():
			forwardsMu.Lock()
			for _, w := range works {
				w.cancel()
			}
			forwardsMu.Unlock()

			plog.Info(plog.TypeSystem, "stopped keeping port forwards open")

			return
		case <-ticker.C:
		case <-nudges:
		case <-retry.C:
		}
	}
}

// want adds the forwards asked for that phenix does not have yet, as waiting for the reconciler, and announces them.
// It logs each request it cannot use.
func want(tunnels []app.CreateTunnel) {
	var (
		added   []ft.Listener
		refused []func()
	)

	forwardsMu.Lock()

	for _, tunnel := range tunnels {
		l, err := wanted(tunnel)
		key := l.ToKey()

		held, exists := forwards[key]
		_, creating := pending[key]

		if err == nil && exists && held.SrcPort != l.SrcPort {
			err = fmt.Errorf("the user has a port forward to this destination from source port %d", held.SrcPort)
		}

		if err != nil {
			refused = append(refused, func() {
				plog.Warn(plog.TypeSystem, "ignoring a port forward request", "exp", tunnel.Experiment, "vm", tunnel.VM,
					"sport", tunnel.Sport, "dhost", tunnel.Dhost, "dport", tunnel.Dport, "user", tunnel.User, "err", err)
			})

			continue
		}

		if exists || creating {
			continue
		}

		forwards[key] = l
		workLocked(l.Exp)

		added = append(added, l)
	}

	forwardsMu.Unlock()

	for _, log := range refused {
		log()
	}

	announce("create", added)

	if len(added) > 0 {
		nudge()
	}
}

// wanted is the forward a request asks for, waiting for its tunnel.
func wanted(tunnel app.CreateTunnel) (ft.Listener, error) {
	l := ft.Listener{ //nolint:exhaustruct // the tunnel is not open yet
		Exp: tunnel.Experiment, VM: tunnel.VM, DstHost: tunnel.Dhost, Owner: tunnel.User,
		Status: ft.StatusWaiting, Auto: tunnel.Auto,
	}

	if l.Exp == "" || l.VM == "" || l.Owner == "" {
		return l, errors.New("the experiment, the VM and the user are required")
	}

	if l.DstHost == "" {
		l.DstHost = defaultHost
	}

	if err := ft.CheckHost(l.DstHost); err != nil {
		return l, fmt.Errorf("destination host: %w", err)
	}

	var err error

	if l.SrcPort, err = strconv.Atoi(tunnel.Sport); err != nil {
		return l, fmt.Errorf("source port %q is not a number", tunnel.Sport)
	}

	if strings.EqualFold(tunnel.Dport, "VNC") {
		l.DstPort, l.QEMU = vncPort, true

		return l, nil
	}

	if l.DstPort, err = strconv.Atoi(tunnel.Dport); err != nil || l.DstPort <= 0 {
		return l, fmt.Errorf("destination port %q is not a port number or VNC", tunnel.Dport)
	}

	return l, nil
}

// run is an experiment run as the store records it.
type run struct {
	start  string
	config store.Config
	// a live process stops the experiment: a minimega command would create its cleared namespace again
	stopping bool
}

// runningExperiments returns the experiments that run, by name, and every stored experiment, by name. A dry run has no
// VMs, so it is left out of the running ones.
func runningExperiments() (map[string]run, map[string]store.Config, error) {
	configs, err := store.List("Experiment")
	if err != nil {
		return nil, nil, fmt.Errorf("listing experiments: %w", err)
	}

	var (
		runs   = make(map[string]run)
		stored = make(map[string]store.Config, len(configs))
	)

	for _, c := range configs {
		stored[c.Metadata.Name] = c

		start, _ := c.Status[statusStarts].(string)
		if start == "" || strings.HasSuffix(start, "DRYRUN") {
			continue
		}

		runs[c.Metadata.Name] = run{start: start, config: c, stopping: isStopping(c)}
	}

	return runs, stored, nil
}

// stillRuns reports whether the experiment exp still runs as r, and no process stops it, by a new read of the store: a
// pass can take long after it listed the experiments.
func stillRuns(exp string, r run) bool {
	c := &store.Config{Kind: "Experiment", Metadata: store.ConfigMetadata{Name: exp}} //nolint:exhaustruct // a key
	if err := store.Get(c); err != nil {
		return false
	}

	return c.Status[statusStarts] == r.start && !isStopping(*c)
}

// isStopping reports whether a live process stops the running experiment in c.
func isStopping(c store.Config) bool {
	if c.Status[statusStops] == nil {
		return false
	}

	exp, err := types.DecodeExperimentFromConfig(c)
	if err != nil {
		plog.Warn(plog.TypeSystem, "reading whether an experiment stops", "exp", c.Metadata.Name, "err", err)

		return false
	}

	return experiment.StoppingElsewhere(exp.Status)
}

// reconcile runs one pass: it follows the experiments that start and stop, then checks the forwards of each running
// experiment and opens again the tunnels that are gone. The forwards of an experiment that a process stops stay as they
// are, as the stop can fail. It returns when the next retry is due, zero for none.
func reconcile(ctx context.Context) time.Time {
	started := now()

	runs, stored, err := runningExperiments()
	if err != nil {
		plog.Warn(plog.TypeSystem, "port forwards not checked", "err", err)

		return time.Time{}
	}

	gone, derive := followRuns(runs, stored, startingExperiments(runs, stored))
	announce("delete", gone)

	for _, name := range derive {
		deriveAutotunnels(runs[name].config)
	}

	for _, name := range slices.Sorted(maps.Keys(runs)) {
		if ctx.Err() != nil {
			break
		}

		if runs[name].stopping || !stillRuns(name, runs[name]) {
			continue
		}

		reconcileExperiment(name, runs[name])
	}

	return nextRetry(started)
}

// startingExperiments returns, for each stored experiment with forwards that does not run yet, whether a live process
// starts it.
func startingExperiments(runs map[string]run, stored map[string]store.Config) map[string]bool {
	forwardsMu.Lock()

	var names []string

	for name, w := range works {
		if _, running := runs[name]; !running && w.start == "" {
			names = append(names, name)
		}
	}

	forwardsMu.Unlock()

	starting := make(map[string]bool, len(names))

	for _, name := range names {
		c, ok := stored[name]
		if !ok {
			continue
		}

		exp, err := types.DecodeExperimentFromConfig(c)
		if err != nil {
			plog.Warn(plog.TypeSystem, "reading whether an experiment starts", "exp", name, "err", err)

			// keep the forwards until the experiment can be read
			starting[name] = true

			continue
		}

		starting[name] = experiment.StartMarkerLive(exp.Status.Starting())
	}

	return starting
}

// followRuns drops the forwards of the experiments that stopped or started again since the last pass, or whose start
// ended without a run, and returns them and the running experiments whose phenix/startup-autotunnel forwards are to be
// read. starting tells, for the stored experiments that do not run yet, whether a live process starts them; an
// experiment that it leaves out, such as one whose forwards came after it was made, waits for the next pass. So does
// one first seen running while a process stops it.
func followRuns(runs map[string]run, stored map[string]store.Config, starting map[string]bool) ([]ft.Listener, []string) {
	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	var (
		gone   []ft.Listener
		derive []string
	)

	for name, w := range works {
		r, running := runs[name]

		switch {
		case running && w.start == r.start:
		case running && w.start == "" && r.stopping:
		case running && w.start == "":
			// asked for before the experiment was seen running: its start sends the annotation's forwards too
			w.start = r.start

			derive = append(derive, name)
		case running:
			plog.Info(plog.TypeSystem, "experiment started again: dropping the port forwards of its last run", "exp", name)

			gone = append(gone, dropLocked(name)...)
		case w.start != "" || !isStored(stored, name):
			plog.Info(plog.TypeSystem, "experiment stopped: dropping its port forwards", "exp", name)

			gone = append(gone, dropLocked(name)...)
		case isStopped(starting, name):
			// such as a start that failed after its apps asked for forwards, or a dry run
			plog.Info(plog.TypeSystem, "experiment did not start: dropping its port forwards", "exp", name)

			gone = append(gone, dropLocked(name)...)
		}
	}

	for name, r := range runs {
		if _, ok := works[name]; !ok && !r.stopping {
			workLocked(name).start = r.start

			derive = append(derive, name)
		}
	}

	slices.Sort(derive)

	return gone, derive
}

// isStopped reports whether starting tells that no live process starts experiment name.
func isStopped(starting map[string]bool, name string) bool {
	live, ok := starting[name]

	return ok && !live
}

// isStored reports whether experiment name is in stored.
func isStored(stored map[string]store.Config, name string) bool {
	_, ok := stored[name]

	return ok
}

// deriveAutotunnels adds the forwards of the phenix/startup-autotunnel annotations of the experiment in c.
func deriveAutotunnels(c store.Config) {
	exp, err := types.DecodeExperimentFromConfig(c)
	if err != nil {
		plog.Warn(plog.TypeSystem, "reading the phenix/startup-autotunnel forwards", "exp", c.Metadata.Name, "err", err)

		return
	}

	tunnels, problems := app.Autotunnels(exp)

	// the startup app logs them at experiment start
	for _, problem := range problems {
		plog.Debug(plog.TypeSystem, "skipping a phenix/startup-autotunnel entry", "exp", problem.Experiment,
			"vm", problem.VM, "value", problem.Value, "reason", problem.Reason)
	}

	want(tunnels)
}

// nextRetry returns when the earliest retry of a forward is due after the last pass started, zero for none. A retry that
// was due before is one that pass could not try, such as for a paused VM: the ticker covers it, so the loop does not
// spin.
func nextRetry(started time.Time) time.Time {
	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	var next time.Time

	for _, r := range restores {
		if r.next.After(started) && (next.IsZero() || r.next.Before(next)) {
			next = r.next
		}
	}

	return next
}

// outcome is what a pass found out about one forward.
type outcome struct {
	before ft.Listener
	after  ft.Listener
	// why the try to open the tunnel failed; nil when there was no failed try
	err error
	// the forward's tunnel was open and is gone
	closed string
	// a tunnel was opened, so it is closed again if the forward was removed meanwhile
	opened bool
	// how the forward became active
	how string
	// when the forward began to wait for the miniccc client; zero when it does not wait for it
	clientSince time.Time
	// a later try may start at once: the VM does not run, or changed
	retryNow bool
}

// reconcileExperiment checks the forwards of the experiment exp, which runs as r, and opens again the tunnels that are
// gone.
func reconcileExperiment(exp string, r run) {
	forwardsMu.Lock()

	w, ok := works[exp]
	if !ok {
		forwardsMu.Unlock()

		return
	}

	var ls []ft.Listener

	for _, l := range forwards {
		if l.Exp == exp {
			ls = append(ls, l)
		}
	}

	refresh := w.refresh
	w.refresh = map[string]bool{}

	rs := make(map[string]restore, len(ls))

	for _, l := range ls {
		if r, ok := restores[l.ToKey()]; ok {
			rs[l.ToKey()] = *r
		}
	}

	forwardsMu.Unlock()

	if len(ls) == 0 {
		return
	}

	states, err := mm.GetVMStates(mm.NS(exp), mm.Context(w.ctx))
	// reading the states can take long, and a stop can begin meanwhile
	if !w.noteStates(exp, err) || !stillRuns(exp, r) {
		// the next pass that checks the VMs does what the lifecycle changes ask for
		forwardsMu.Lock()
		maps.Copy(w.refresh, refresh)
		forwardsMu.Unlock()

		return
	}

	byVM := make(map[string][]ft.Listener)
	for _, l := range ls {
		byVM[l.VM] = append(byVM[l.VM], l)
	}

	var (
		vms     = slices.Sorted(maps.Keys(byVM))
		results = make([][]outcome, len(vms))
		group   errgroup.Group
	)

	group.SetLimit(mmcli.ReadOnlyLimit())

	for i, vm := range vms {
		group.Go(func() error {
			results[i] = w.checkVM(exp, vm, states[vm], byVM[vm], rs, refresh[vm])

			return nil
		})
	}

	_ = group.Wait() // the checks return no error

	apply(w, slices.Concat(results...))
}

// noteStates logs the first failure of a run of failed VM state reads of the experiment, and reports whether err is
// nil.
func (w *work) noteStates(exp string, err error) bool {
	if w.ctx.Err() != nil {
		return false
	}

	forwardsMu.Lock()
	first := err != nil && !w.statesFailing
	w.statesFailing = err != nil
	forwardsMu.Unlock()

	if first {
		plog.Warn(plog.TypeSystem, "port forwards not checked: reading the VM states failed", "exp", exp, "err", err)
	}

	return err == nil
}

// noteListing logs the first failure of a run of failed tunnel listings of the VM.
func (w *work) noteListing(exp, vm string, err error) {
	noteRead(w.listFailing, "port forwards kept as they are: listing the VM's tunnels failed", exp, vm, err)
}

// noteVNC logs the first failure of a run of failed reads of the VM's VNC endpoint.
func (w *work) noteVNC(exp, vm string, err error) {
	noteRead(w.vncFailing, "VNC port forwards kept as they are: reading the VM's VNC endpoint failed", exp, vm, err)
}

// noteRead logs msg for the first failure of a run of failed reads of the VM, which failing holds.
func noteRead(failing map[string]bool, msg, exp, vm string, err error) {
	forwardsMu.Lock()
	first := err != nil && !failing[vm]

	if err != nil {
		failing[vm] = true
	} else {
		delete(failing, vm)
	}

	forwardsMu.Unlock()

	if first {
		plog.Warn(plog.TypeSystem, msg, "exp", exp, "vm", vm, "err", err)
	}
}

// due reports whether a try to open the forward's tunnel may start at t.
func due(r restore, t time.Time) bool {
	return !t.Before(r.next)
}

// checkVM checks the forwards ls of the VM, in state: it finds out which tunnels are gone, and opens them again when
// a try is due. refresh is a lifecycle change of the VM: each try is due.
func (w *work) checkVM(exp, vm, state string, ls []ft.Listener, rs map[string]restore, refresh bool) []outcome {
	t := now()

	switch state {
	case vmPaused:
		// a paused VM keeps its tunnels; wait without a word
		return nil
	case vmRunning:
	default:
		out := make([]outcome, 0, len(ls))

		for _, l := range ls {
			out = append(out, waitForVM(l, state))
		}

		return out
	}

	var vncs, tunnels []ft.Listener

	for _, l := range ls {
		switch {
		case !l.QEMU:
			tunnels = append(tunnels, l)
		case due(rs[l.ToKey()], t) || refresh: // an active forward has no failures, so it is always due
			vncs = append(vncs, l)
		}
	}

	out := w.checkVNC(exp, vm, vncs, refresh)

	if len(tunnels) == 0 {
		return out
	}

	rows, err := mm.ListTunnels(mm.NS(exp), mm.VMName(vm), mm.Context(w.ctx))
	if err != nil {
		if w.ctx.Err() != nil {
			return out
		}

		// by UUID, as minimega finds the tunnels: the guest's hostname can differ from the VM's name
		ref := mm.C2ClientRef{VM: vm, ByUUID: true}
		if mm.ActiveC2Clients(exp, []mm.C2ClientRef{ref})[ref] {
			// the client is there, so the listing itself failed: change nothing
			w.noteListing(exp, vm, err)

			return out
		}

		w.noteListing(exp, vm, nil)

		for _, l := range tunnels {
			out = append(out, waitForClient(l, rs[l.ToKey()], t, refresh))
		}

		return out
	}

	w.noteListing(exp, vm, nil)

	return append(out, w.checkTunnels(exp, vm, tunnels, rows, rs, t, refresh)...)
}

// checkTunnels checks the tunnel forwards of a running VM against rows, the VM's tunnel listing, and opens the gone
// tunnels again when a try is due at t.
func (w *work) checkTunnels(
	exp, vm string, tunnels []ft.Listener, rows []map[string]string, rs map[string]restore, t time.Time, refresh bool,
) []outcome {
	var out []outcome

	claimed := make(map[int]bool)

	for _, l := range tunnels {
		if l.ClusterPort != 0 {
			claimed[l.ClusterPort] = true
		}
	}

	for _, l := range tunnels {
		o := outcome{before: l, after: l} //nolint:exhaustruct // set below as found

		switch {
		case l.ClusterPort != 0 && forwardExists(l, rows):
			if l.Status == ft.StatusActive {
				continue
			}

			o.how = "found its tunnel open"
		case l.ClusterPort == 0 && adopt(&o.after, rows, claimed):
			o.how = "took over an open tunnel"
		default:
			if l.Status == ft.StatusActive {
				o.closed = "its tunnel is not listed"
			}

			// an active forward has no failures, so its try is due
			if !due(rs[l.ToKey()], t) && !refresh {
				continue
			}

			o.after.ClusterHost, o.after.ClusterPort, o.err = w.openTunnel(exp, vm, l)
			if o.err != nil {
				out = append(out, o)

				continue
			}

			o.opened, o.how = true, "opened its tunnel"
		}

		o.after.Status, o.after.Error = ft.StatusActive, ""
		out = append(out, o)
	}

	return out
}

// waitForVM is the outcome of a forward whose VM does not run, in state ("" when minimega does not have it).
func waitForVM(l ft.Listener, state string) outcome {
	o := outcome{before: l, after: l, retryNow: true} //nolint:exhaustruct // nothing was tried

	o.after.Status, o.after.Error = ft.StatusWaiting, ""

	if l.Status == ft.StatusActive {
		if state == "" {
			state = "not found"
		}

		o.closed = "the VM state is " + state
	}

	return o
}

// waitForClient is the outcome of a forward of a running VM that has no miniccc client: it waits for the client
// for c2Grace, after which each due check is a failure.
func waitForClient(l ft.Listener, r restore, t time.Time, refresh bool) outcome {
	o := outcome{before: l, after: l, clientSince: r.clientSince} //nolint:exhaustruct // set below

	if o.clientSince.IsZero() || refresh {
		o.clientSince = t
	}

	if l.Status == ft.StatusActive {
		o.closed = "the VM's miniccc client is not active"
	}

	switch {
	case t.Sub(o.clientSince) < c2Grace:
		o.after.Status, o.after.Error = ft.StatusWaiting, ""
	case due(r, t):
		o.err = errNoClient
	default:
		o.after.Status = ft.StatusRetrying
	}

	return o
}

// adopt takes over, for l, a listed tunnel to its destination that no other forward of the VM has, as after a
// restart of phenix ui, and reports whether it found one.
func adopt(l *ft.Listener, rows []map[string]string, claimed map[int]bool) bool {
	for _, row := range rows {
		port, err := strconv.Atoi(row["src port"])
		if err != nil || claimed[port] {
			continue
		}

		if strings.EqualFold(row["dst"], l.DstHost) && row["dst port"] == strconv.Itoa(l.DstPort) {
			claimed[port] = true
			l.ClusterHost, l.ClusterPort = row["host"], port

			return true
		}
	}

	return false
}

// openTunnel opens the forward's tunnel again, from the cluster port it had, or from a free one when it had none or
// something else uses it now, and returns the VM's cluster host and the port.
func (w *work) openTunnel(exp, vm string, l ft.Listener) (string, int, error) {
	host, err := mm.GetVMHost(mm.NS(exp), mm.VMName(vm), mm.Context(w.ctx))
	if err != nil {
		return l.ClusterHost, l.ClusterPort, fmt.Errorf("finding the host of the VM: %w", err)
	}

	if l.ClusterPort != 0 {
		err := mm.CreateTunnel(
			mm.NS(exp),
			mm.VMName(vm),
			mm.TunnelSourcePort(l.ClusterPort),
			mm.TunnelDestinationPort(l.DstPort),
			mm.TunnelDestinationHost(l.DstHost),
			mm.Context(w.ctx),
		)
		if err == nil {
			return host, l.ClusterPort, nil
		}

		if !strings.Contains(err.Error(), portInUse) {
			return host, l.ClusterPort, fmt.Errorf("creating tunnel: %w", err)
		}
	}

	port, err := createTunnel(w.ctx, exp, vm, l.DstHost, l.DstPort)
	if err != nil {
		return host, l.ClusterPort, err
	}

	return host, port, nil
}

// checkVNC reads the VNC endpoint of a running VM, once for all its VNC forwards ls, as each launch of the VM gives it
// a new one. When the read fails, an active forward stays as it is, unless the VM changed (refresh).
func (w *work) checkVNC(exp, vm string, ls []ft.Listener, refresh bool) []outcome {
	if len(ls) == 0 {
		return nil
	}

	info, err := mm.GetVNCInfo(mm.NS(exp), mm.VMName(vm), mm.Context(w.ctx))
	if w.ctx.Err() != nil {
		return nil
	}

	var (
		out = make([]outcome, 0, len(ls))
		// why an active forward stays as it is
		kept error
	)

	for _, l := range ls {
		o := outcome{before: l, after: l, how: "read the VNC endpoint"} //nolint:exhaustruct // set below

		switch {
		case err == nil:
			o.after.ClusterHost, o.after.ClusterPort = info.Host, info.Port
			o.after.Status, o.after.Error = ft.StatusActive, ""
		case l.Status == ft.StatusActive && !refresh:
			kept = err

			continue
		default:
			o.err = fmt.Errorf("getting the VNC endpoint: %w", err)
		}

		out = append(out, o)
	}

	w.noteVNC(exp, vm, kept)

	return out
}

// backoff is the delay after the failures-th consecutive failure.
func backoff(failures int) time.Duration {
	delay := retryFirstDelay

	for i := 1; i < failures && delay < retryMaxDelay; i++ {
		delay *= 2
	}

	return min(delay, retryMaxDelay)
}

// apply records the outcomes of a pass over w's experiment, unless a forward changed or w ended meanwhile, then logs
// and announces the changes, and closes the tunnels opened for forwards removed meanwhile.
func apply(w *work, outcomes []outcome) {
	var (
		logs    []func()
		changed []ft.Listener
		orphans []ft.Listener
		t       = now()
	)

	forwardsMu.Lock()

	for _, o := range outcomes {
		key := o.before.ToKey()

		current, ok := forwards[key]
		if !ok || current != o.before || works[o.before.Exp] != w || w.ctx.Err() != nil {
			if o.opened && w.ctx.Err() == nil {
				orphans = append(orphans, o.after)
			}

			continue
		}

		r := restores[key]
		if r == nil {
			r = &restore{} //nolint:exhaustruct // nothing tried yet
			restores[key] = r
		}

		after := o.after

		if o.closed != "" {
			logs = append(logs, closedLog(o.before, o.closed))
		}

		switch {
		case o.err != nil:
			r.failures++

			delay := backoff(r.failures)
			r.next = t.Add(delay)
			after.Status, after.Error = ft.StatusRetrying, o.err.Error()

			logs = append(logs, failureLog(after, r.failures, delay, o.err))
		case after.Status == ft.StatusActive:
			if o.before.Status != ft.StatusActive || o.closed != "" {
				logs = append(logs, activeLog(after, r.failures+1, o.how))
			}

			delete(restores, key)
		default:
			if o.retryNow {
				r.next = time.Time{}
			}
		}

		r.clientSince = o.clientSince

		if r, ok := restores[key]; ok && *r == (restore{}) { //nolint:exhaustruct // the zero restore
			delete(restores, key)
		}

		if after != current {
			forwards[key] = after
			changed = append(changed, after)
		}
	}

	forwardsMu.Unlock()

	for _, log := range logs {
		log()
	}

	announce("update", changed)

	for _, l := range orphans {
		closeOrphan(w.ctx, l)
	}
}

// forwardFields are the log fields of a forward.
func forwardFields(l ft.Listener) []any {
	return []any{
		"exp", l.Exp, "vm", l.VM, "sport", l.SrcPort, "dhost", l.DstHost, "dport", l.DstPort, "cport", l.ClusterPort,
		"owner", l.Owner, "auto", l.Auto,
	}
}

// failureLog logs the attempt-th consecutive failure to open a forward's tunnel: a warning for the first, an error
// for the failuresBeforeError-th, and a debug record for the others.
func failureLog(l ft.Listener, attempt int, delay time.Duration, err error) func() {
	fields := append(forwardFields(l), "attempt", attempt, "next", delay.String(), "err", err)

	return func() {
		switch attempt {
		case 1:
			plog.Warn(plog.TypeSystem, "opening the tunnel of a port forward failed; retrying", fields...)
		case failuresBeforeError:
			plog.Error(plog.TypeSystem, "opening the tunnel of a port forward keeps failing; still retrying", fields...)
		default:
			plog.Debug(plog.TypeSystem, "opening the tunnel of a port forward failed; retrying", fields...)
		}
	}
}

// activeLog logs a forward that became active at the attempt-th try.
func activeLog(l ft.Listener, attempt int, how string) func() {
	fields := append(forwardFields(l), "attempt", attempt, "how", how)

	return func() { plog.Info(plog.TypeSystem, "port forward active", fields...) }
}

// closedLog logs a forward whose open tunnel is gone, for the reason.
func closedLog(l ft.Listener, reason string) func() {
	fields := append(forwardFields(l), "reason", reason)

	return func() { plog.Info(plog.TypeSystem, "port forward tunnel closed; phenix opens it again", fields...) }
}

// closeOrphan closes the tunnel opened for forward l, which was removed while it was opened.
func closeOrphan(ctx context.Context, l ft.Listener) {
	if l.QEMU || l.ClusterPort == 0 {
		return
	}

	err := mm.CloseTunnel(
		mm.NS(l.Exp),
		mm.VMName(l.VM),
		mm.TunnelSourcePort(l.ClusterPort),
		mm.TunnelDestinationPort(l.DstPort),
		mm.TunnelDestinationHost(l.DstHost),
		mm.Context(ctx),
	)
	if err != nil && ctx.Err() == nil {
		plog.Warn(plog.TypeSystem, "closing the tunnel of a removed port forward", append(forwardFields(l), "err", err)...)
	}
}
