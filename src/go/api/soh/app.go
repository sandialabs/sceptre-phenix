package soh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/activeshadow/structs"
	"github.com/olivere/elastic/v7"

	"phenix/app"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util"
	"phenix/util/mm"
)

func init() { //nolint:gochecknoinits // app registration
	_ = app.RegisterUserApp("soh", func() app.App { return newSOH() })
}

// skipReachabilityMsg is the warning for reachability checks asked for without
// the network-config check, which they need.
const skipReachabilityMsg = "skipping reachability checks, which need the network-config check"

// running holds the name of each experiment whose checks run in this process.
// The running flag in the status cannot serve, because each trigger writes it
// from its own copy of the experiment.
var running sync.Map //nolint:gochecknoglobals // per-experiment run guard

type SOH struct {
	// App configuration metadata (from scenario config)
	md sohMetadata

	// Track Hostname -> Node mapping
	nodes map[string]ifaces.NodeSpec
	// Track hosts with active C2
	c2Hosts map[string]struct{}
	// Track hosts whose C2 was found inactive during this run
	noC2 map[string]struct{}
	// Track hosts that should be tested for reachability
	// (ie. hosts that have at least one interface in an experiment VLAN)
	reachabilityHosts map[string]struct{}
	// Track IP -> Hostname mapping
	addrHosts map[string]string
	// Track VLAN -> IPs mapping
	vlans map[string][]string
	// Track hosts that failed network config test
	failedNetwork map[string]struct{}
	// Track host per-interface IPs (can't use node spec for this due to possible use of DHCP)
	hostIPs map[string]map[string]string
	// Track hosts out of scope with a DHCP interface that minimega gave no address for
	noAddress map[string]struct{}
	// Count the custom reachability tests skipped for want of an address, by reachabilityKey
	skippedReach map[string]int

	// Track app status for Experiment Config status
	status map[string]HostState

	// Experiment apps to examine hosts for SoH profile data
	apps []ifaces.ScenarioApp

	// Track packet capture flows if deployed
	packetCapture map[string]any

	options app.Options

	// How long to wait before each retry of a C2 command
	retryDelay time.Duration

	// Bounds the C2 probes of a run that run at the same time
	limiter *mm.C2Limiter

	// The clock of the retry deadlines
	now func() time.Time

	// The hosts that a run checks; nil checks every host
	scope map[string]struct{}
	// The results stored before a run of scope, by host
	previous map[string]HostState
	// Reports how far the run is; nil reports nothing
	progress *progressReporter
	// The least time between two progress reports of one phase
	progressGap time.Duration
}

// option configures the soh app that newSOH returns.
type option func(*SOH)

// withRetryDelay waits d before each retry of a C2 command, in place of c2RetryDelay.
func withRetryDelay(d time.Duration) option {
	return func(s *SOH) { s.retryDelay = d }
}

// withClock reads the time of the retry deadlines from now, in place of [time.Now].
func withClock(now func() time.Time) option {
	return func(s *SOH) { s.now = now }
}

// withProgressGap sends the progress reports of one phase at most every d, in place of progressMinGap.
func withProgressGap(d time.Duration) option {
	return func(s *SOH) { s.progressGap = d }
}

func newSOH(opts ...option) *SOH {
	s := &SOH{ //nolint:exhaustruct // partial initialization
		nodes:             make(map[string]ifaces.NodeSpec),
		c2Hosts:           make(map[string]struct{}),
		noC2:              make(map[string]struct{}),
		reachabilityHosts: make(map[string]struct{}),
		addrHosts:         make(map[string]string),
		vlans:             make(map[string][]string),
		failedNetwork:     make(map[string]struct{}),
		hostIPs:           make(map[string]map[string]string),
		noAddress:         make(map[string]struct{}),
		skippedReach:      make(map[string]int),
		status:            make(map[string]HostState),
		packetCapture:     make(map[string]any),
		retryDelay:        c2RetryDelay,
		now:               time.Now,
		progressGap:       progressMinGap,
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

func (s *SOH) Init(opts ...app.Option) error {
	s.options = app.NewOptions(opts...)

	return nil
}

func (SOH) Name() string {
	return appName
}

func (s *SOH) Configure(ctx context.Context, exp *types.Experiment) error {
	err := s.decodeMetadata(exp)
	if err != nil {
		return err
	}

	if len(s.md.PacketCapture.CaptureHosts) == 0 {
		for _, server := range exp.Spec.Topology().FindNodesWithLabels("soh-elastic-server") {
			exp.Spec.Topology().RemoveNode(server.General().Hostname())
		}
	} else {
		if servers := exp.Spec.Topology().
			FindNodesWithLabels("soh-elastic-server"); len(
			servers,
		) == 0 {
			ip, mask, _ := net.ParseCIDR(s.md.PacketCapture.ElasticServer.IPAddress)
			cidr, _ := mask.Mask.Size()

			if _, err = s.buildElasticServerNode(exp, ip.String(), cidr); err != nil {
				return fmt.Errorf("building Elastic server node: %w", err)
			}

			_ = exp.Spec.Topology().Init(exp.Spec.DefaultBridge())
		}
	}

	if s.md.InjectICMPAllow {
		err = injectICMPAllowRules(exp.Spec.Topology().Nodes())
		if err != nil {
			return fmt.Errorf("injecting ICMP allow rules into topology: %w", err)
		}
	} else {
		removeICMPAllowRules(exp.Spec.Topology().Nodes())
	}

	return nil
}

func (s *SOH) PreStart(ctx context.Context, exp *types.Experiment) error {
	return nil
}

func (*SOH) PostLaunch(context.Context, *types.Experiment) error {
	return nil
}

func (s *SOH) PostStart(ctx context.Context, exp *types.Experiment) error {
	logger := sohLogger(ctx, exp.Metadata.Name)

	err := s.decodeMetadata(exp)
	if err != nil {
		return err
	}

	s.apps = exp.Spec.Scenario().Apps()

	err = s.deployCapture(ctx, exp, s.options.DryRun)
	if err != nil {
		if s.md.ExitOnError {
			return err
		}

		logger.Error("Error deploying packet capture", "err", err)
	}

	if s.options.DryRun {
		logger.Info("skipping SoH checks since this is a dry run")

		return nil
	}

	if s.md.startupDelay > 0 {
		logger.Info("Waiting before running SoH checks", "delay", s.md.startupDelay)

		if err := util.SleepContext(ctx, s.md.startupDelay); err != nil {
			return fmt.Errorf("waiting before SoH checks: %w", err)
		}
	}

	err = s.runChecks(ctx, exp)
	if err != nil {
		if s.md.ExitOnError {
			return fmt.Errorf("running initial SoH checks: %w", err)
		}

		logger.Error("Error running initial SoH checks", "err", err)
	}

	return nil
}

func (s *SOH) Running(ctx context.Context, exp *types.Experiment) error {
	// a dry run launches no VMs, so there is nothing to check
	if s.options.DryRun {
		return nil
	}

	err := s.decodeMetadata(exp)
	if err != nil {
		return err
	}

	s.apps = exp.Spec.Scenario().Apps()

	return s.runChecks(ctx, exp)
}

func (s *SOH) Cleanup(ctx context.Context, exp *types.Experiment) error {
	if s.options.DryRun {
		return nil
	}

	err := mm.ClearC2Responses(mm.C2NS(exp.Spec.ExperimentName()))
	if err != nil {
		return fmt.Errorf("deleting minimega C2 responses: %w", err)
	}

	return nil
}

//nolint:cyclop,funlen,gocyclo,maintidx // complex logic
func (s *SOH) runChecks(ctx context.Context, exp *types.Experiment) error {
	logger := sohLogger(ctx, exp.Metadata.Name)

	if _, loaded := running.LoadOrStore(exp.Metadata.Name, struct{}{}); loaded {
		return fmt.Errorf("state of health checks of %s: %w", exp.Metadata.Name, app.ErrAlreadyRunning)
	}

	defer running.Delete(exp.Metadata.Name)

	logger.Info("starting SOH checks")

	started := time.Now()

	// *** WAIT FOR NODES TO HAVE NETWORKING CONFIGURED *** //

	md := app.GetContextMetadata(ctx)
	ns := exp.Spec.ExperimentName()
	wg := new(mm.StateGroup)

	if timeout, ok := metadataDuration(md["c2Timeout"]); ok {
		s.md.c2Timeout = timeout
	}

	if grace, ok := metadataDuration(md["c2AppearGrace"]); ok {
		s.md.c2AppearGrace = &grace
	}

	if grace, ok := metadataDuration(md["c2ClientGrace"]); ok {
		s.md.c2ClientGrace = &grace
	}

	if n, err := strconv.Atoi(metadataString(md["c2Concurrency"])); err == nil {
		s.md.c2Concurrency = n
	}

	hosts := ScopeHosts(md["hosts"])
	if len(hosts) > 0 {
		if err := ValidateScope(exp, hosts); err != nil {
			return fmt.Errorf("checking the VMs of the run: %w", err)
		}

		s.scope = make(map[string]struct{}, len(hosts))
		for _, host := range hosts {
			s.scope[host] = struct{}{}
		}

		s.previous = make(map[string]HostState)

		states, err := hostStates(exp)
		if err != nil {
			logger.Warn("replacing unreadable SoH results of the VMs that the run does not check", "err", err)
		}

		for _, state := range states {
			s.previous[state.Hostname] = *state
		}
	}

	s.limiter = mm.NewC2Limiter(s.md.c2Concurrency)

	var checks map[string]bool

	if names := metadataStrings(md["checks"]); len(names) > 0 {
		checks = make(map[string]bool)

		for _, check := range names {
			checks[check] = true
		}
	}

	if checks == nil { // default to all checks
		checks = map[string]bool{
			phaseNetworkConfig:    true,
			phaseReachability:     true,
			"custom-reachability": true,
			phaseFiles:            true,
			phaseFilesAbsent:      true,
			phaseServices:         true,
			phaseProcesses:        true,
			phasePorts:            true,
			phaseDocker:           true,
			phaseCustom:           true,
			phaseCPULoad:          true,
			phaseFlows:            true,
		}
	}

	// the flows are of the whole experiment
	if s.scope != nil {
		checks[phaseFlows] = false
	}

	steps := s.checkSteps(ctx, exp, checks)

	var phases []string

	if checks[phaseNetworkConfig] && !s.md.SkipNetworkConfig {
		phases = append(phases, phaseNetworkConfig)
	}

	for _, step := range steps {
		if step.enabled {
			phases = append(phases, step.phase)
		}
	}

	s.progress = newProgressReporter(
		app.ContextProgress(ctx), func(p app.RunProgress) { writeProgress(exp, p) }, phases, hosts,
	)
	s.progress.minGap = s.progressGap

	writeProgress(exp, s.progress.snapshot())

	defer func() {
		if !s.progress.isFinished() {
			clearProgress(exp)
		}
	}()

	if checks[phaseNetworkConfig] && !s.md.SkipNetworkConfig {
		s.progress.begin(phaseNetworkConfig, 0)
	}

	if !checks["network-config"] && (checks["reachability"] || checks["custom-reachability"]) {
		logger.Warn(skipReachabilityMsg)
	}

	var (
		// Guards the IP maps (addrHosts, vlans, hostIPs), which the DHCP waits
		// below fill in while this loop is still gathering static addresses.
		ipsMu sync.Mutex
		// the nodes that the run does not check, but whose addresses it can test
		others []ifaces.NodeSpec
	)

	for _, node := range exp.Spec.Topology().Nodes() {
		if node.External() {
			// track IP addresses so custom reachability tests still work; skipHosts
			// removes the node from the ICMP reachability targets
			ipsMu.Lock()
			s.gatherNodeIPs(node, !skip(node, s.md.SkipHosts))
			ipsMu.Unlock()

			continue
		}

		if *node.General().DoNotBoot() {
			continue
		}

		host := node.General().Hostname()

		s.nodes[host] = node

		if skip(node, s.md.SkipHosts) {
			logger.Debug("skipping host per config", hostKey, host)

			continue
		}

		if !s.inScope(host) {
			others = append(others, node)

			continue
		}

		// Assume C2 is working in this host. The host will get removed from this
		// mapping the first time C2 is proven to not be working.
		s.c2Hosts[host] = struct{}{}

		if s.md.SkipNetworkConfig || !checks["network-config"] {
			continue
		}

		static, dhcp := checkedInterfaces(node)

		if len(static)+len(dhcp) > 0 {
			s.reachabilityHosts[host] = struct{}{}
		}

		for _, iface := range static {
			cidr := fmt.Sprintf("%s/%d", iface.Address(), iface.Mask())
			logger.Debug("waiting for IP on host to be set", hostKey, host, "ip", cidr)

			s.isNetworkingConfigured(ctx, wg, ns, node, iface)
		}

		// once per node, so each address is listed once in its VLAN
		if len(static) > 0 {
			ipsMu.Lock()
			s.gatherNodeIPs(node, true)
			ipsMu.Unlock()
		}

		if len(dhcp) > 0 {
			wg.Add(1)

			go func() {
				defer wg.Done()

				s.waitForDHCP(ctx, wg, &ipsMu, ns, host, dhcp, dhcpPollInterval)
			}()
		}
	}

	if s.md.SkipNetworkConfig || !checks["network-config"] {
		logger.Info("skipping initial network configuration tests per config")
	}

	cancel := periodicallyNotify(
		ctx,
		logger,
		"waiting for initial network configurations to be validated...",
		notifyInterval,
	)

	// Wait for IP address / gateway configuration to be set for each VM, as well
	// as wait for each gateway to be reachable.
	wg.Wait()
	cancel()

	if s.testsReachability(checks) {
		s.gatherOtherIPs(ctx, ns, others)
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}

	for _, state := range wg.States {
		host, _ := state.Meta[hostKey].(string)

		st := State{ //nolint:exhaustruct // partial initialization
			Metadata:  state.Meta,
			Timestamp: time.Now().Format(time.RFC3339),
		}

		err := state.Err
		if err != nil {
			logger.Error("[✗] failed to confirm networking", hostKey, host, "err", err)

			if errors.Is(err, mm.ErrC2ClientNotActive) {
				s.markNoC2(host)
			} else {
				s.failedNetwork[host] = struct{}{}
			}

			st.Error = err.Error()
		} else {
			st.Success = state.Msg
		}

		hostState, ok := s.status[host]
		if !ok {
			hostState = HostState{Hostname: host} //nolint:exhaustruct // partial initialization
		}

		hostState.Networking = append(hostState.Networking, st)
		s.status[host] = hostState
	}

	s.writeResults(exp)

	// *** RUN ACTUAL STATE OF HEALTH CHECKS *** //

	var errs bool

	for _, step := range steps {
		if !step.enabled {
			continue
		}

		s.progress.begin(step.phase, step.total())

		if step.run() {
			errs = true
		}

		s.writeResults(exp)

		if ctx.Err() != nil {
			return ctx.Err()
		}
	}

	s.writeRunFinished(ctx, exp, started)

	if errs || wg.ErrCount > 0 {
		return app.ErrChecksFailed
	}

	return nil
}

// checkStep is one step of the checks of a run, after the network-config
// check.
type checkStep struct {
	phase   string
	enabled bool
	// total is the count of units of work of the step, 0 when its commands
	// count themselves
	total func() int
	run   func() bool
}

// checkSteps returns the steps of the checks of a run of exp, in run order,
// enabled by checks.
func (s *SOH) checkSteps(ctx context.Context, exp *types.Experiment, checks map[string]bool) []checkStep {
	ns := exp.Spec.ExperimentName()
	none := func() int { return 0 }

	return []checkStep{
		{
			phaseReachability,
			checks[phaseNetworkConfig] && (checks[phaseReachability] || checks["custom-reachability"]),
			none,
			func() bool { return s.waitForReachabilityTest(ctx, ns, checks) },
		},
		{phaseFiles, checks[phaseFiles], none, func() bool { return s.waitForFileTest(ctx, ns) }},
		{phaseFilesAbsent, checks[phaseFilesAbsent], none, func() bool { return s.waitForFileAbsentTest(ctx, ns) }},
		{phaseServices, checks[phaseServices], none, func() bool { return s.waitForServiceTest(ctx, ns) }},
		{phaseProcesses, checks[phaseProcesses], none, func() bool { return s.waitForProcTest(ctx, ns) }},
		{phasePorts, checks[phasePorts], none, func() bool { return s.waitForPortTest(ctx, ns) }},
		{phaseDocker, checks[phaseDocker], none, func() bool { return s.waitForContainerTest(ctx, ns) }},
		{phaseCustom, checks[phaseCustom], none, func() bool { return s.waitForCustomTest(ctx, ns) }},
		{
			phaseCPULoad, checks[phaseCPULoad],
			func() int { return len(s.c2Hosts) },
			func() bool { return s.waitForCPULoad(ctx, ns) },
		},
		{
			phaseFlows, checks[phaseFlows],
			func() int { return 1 },
			func() bool {
				s.getFlows(ctx, exp)
				s.progress.add(1)

				return false
			},
		},
	}
}

func (s *SOH) getFlows(ctx context.Context, exp *types.Experiment) { //nolint:funlen // complex logic
	logger := sohLogger(ctx, exp.Metadata.Name)

	node := exp.Spec.Topology().FindNodesWithLabels("soh-elastic-server")

	if len(node) == 0 {
		return
	}

	hostname := node[0].General().Hostname()

	var id string

	for {
		var err error

		opts := []mm.C2Option{
			mm.C2NS(exp.Metadata.Name),
			mm.C2Context(ctx),
			mm.C2VM(hostname),
			mm.C2Command("query-flows.sh"),
		}

		if s.md.useUUIDForC2Active(hostname) {
			opts = append(opts, mm.C2IDClientsByUUID())
		}

		id, err = mm.ExecC2Command(opts...)
		if err == nil && id != "" {
			break
		}

		if err != nil && !errors.Is(err, mm.ErrC2ClientNotActive) {
			logger.Error("error executing command 'query-flows.sh'", "err", err)

			return
		}

		if util.SleepContext(ctx, s.retryDelay) != nil {
			return
		}
	}

	resp, err := mm.WaitForC2Response(append(s.c2Options(exp.Metadata.Name, hostname), mm.C2CommandID(id), mm.C2Context(ctx))...)
	if err != nil {
		logger.Error("error getting response for command 'query-flows.sh'", "err", err)

		return
	}

	var result elastic.SearchResult

	if err = json.Unmarshal([]byte(resp), &result); err != nil {
		logger.Error("error parsing Elasticsearch results", "err", err)

		return
	}

	if result.Hits == nil {
		logger.Info("no flow data found")

		return
	}

	if len(result.Hits.Hits) == 0 {
		logger.Info("no flow data found")

		return
	}

	raw := make(map[string]map[string]int)

	for _, hit := range result.Hits.Hits {
		var fields flowsStruct

		err = json.Unmarshal(hit.Source, &fields)
		if err != nil {
			logger.Error("unable to parse hit source", "err", err)

			return
		}

		var (
			src      = fields.Source.IP
			srcBytes = fields.Source.Bytes
			dst      = fields.Destination.IP
			dstBytes = fields.Destination.Bytes
		)

		v, ok := raw[src]
		if !ok {
			v = make(map[string]int)
		}

		v[dst] += srcBytes
		raw[src] = v

		v, ok = raw[dst]
		if !ok {
			v = make(map[string]int)
		}

		v[src] += dstBytes
		raw[dst] = v
	}

	var hosts []string

	for k := range raw {
		hosts = append(hosts, k)
	}

	flows := make([][]int, len(hosts))

	for i, s := range hosts {
		flows[i] = make([]int, len(hosts))

		for j, d := range hosts {
			flows[i][j] = raw[s][d]
		}
	}

	s.packetCapture["hosts"] = hosts
	s.packetCapture["flows"] = flows
}

// dhcpPollInterval is how often minimega is asked for a VM's DHCP addresses.
const dhcpPollInterval = 1 * time.Second

// dhcpInterface is an interface configured using DHCP, and its index among
// the node's interfaces (and so in minimega's list of the VM's IPs).
type dhcpInterface struct {
	idx   int
	iface ifaces.NodeNetworkInterface
}

// checkedInterfaces returns the interfaces of node that the network-config check
// covers, those with a static address and those that use DHCP: not one on the
// MGMT VLAN, and not a serial one.
func checkedInterfaces(node ifaces.NodeSpec) ([]ifaces.NodeNetworkInterface, []dhcpInterface) {
	var (
		static []ifaces.NodeNetworkInterface
		dhcp   []dhcpInterface
	)

	for idx, iface := range node.Network().Interfaces() {
		switch {
		case strings.EqualFold(iface.VLAN(), "MGMT") || iface.Type() == "serial":
		case iface.Proto() == "dhcp":
			dhcp = append(dhcp, dhcpInterface{idx: idx, iface: iface})
		default:
			static = append(static, iface)
		}
	}

	return static, dhcp
}

// waitForDHCP waits for minimega to report an address for each of a host's
// DHCP interfaces, recording each address (under ipsMu) and its outcome in wg.
// One `vm info` each poll serves all the host's DHCP interfaces.
func (s *SOH) waitForDHCP(
	ctx context.Context,
	wg *mm.StateGroup,
	ipsMu *sync.Mutex,
	ns, host string,
	pending []dhcpInterface,
	poll time.Duration,
) {
	logger := sohLogger(ctx, ns)

	for range pending {
		logger.Debug("waiting for DHCP address", hostKey, host)
		s.progress.started()
	}

	// each address still pending ends with the wait
	defer func() { s.progress.add(len(pending)) }()

	timer := time.After(s.md.c2Timeout)

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer:
			for range pending {
				wg.AddError(
					errors.New("time expired waiting for DHCP details from minimega"),
					map[string]any{hostKey: host},
				)
			}

			return
		default:
		}

		addrs, err := mm.GetVMIPv4(mm.NS(ns), mm.VMName(host))
		if err != nil {
			for range pending {
				wg.AddError(
					errors.New("unable to get DHCP details from minimega"),
					map[string]any{hostKey: host},
				)
			}

			return
		}

		var waiting []dhcpInterface

		for _, d := range pending {
			// minimega may not list an address for every interface yet
			if d.idx >= len(addrs) || addrs[d.idx] == "" {
				waiting = append(waiting, d)

				continue
			}

			addr := addrs[d.idx]

			s.progress.add(1)
			ipsMu.Lock()
			s.addDHCPAddress(host, d.iface, addr)
			ipsMu.Unlock()

			wg.AddSuccess(
				fmt.Sprintf("IP %s configured via DHCP", addr),
				map[string]any{hostKey: host},
			)
		}

		pending = waiting

		if len(pending) == 0 {
			return
		}

		time.Sleep(poll)
	}
}

// addDHCPAddress records the address that iface of host got from DHCP, for its
// host, its interface and its VLAN.
func (s *SOH) addDHCPAddress(host string, iface ifaces.NodeNetworkInterface, addr string) {
	s.addrHosts[addr] = host
	s.vlans[iface.VLAN()] = append(s.vlans[iface.VLAN()], addr)

	ips, ok := s.hostIPs[host]
	if !ok {
		ips = make(map[string]string)
	}

	ips[iface.Name()] = addr
	s.hostIPs[host] = ips
}

// gatherOtherIPs records the addresses of nodes, which a run of some hosts
// does not check, for the reachability tests: the addresses that a run of
// every host records. One minimega listing gives the DHCP addresses. A host
// that it gives no address for goes in noAddress, also when the listing fails.
func (s *SOH) gatherOtherIPs(ctx context.Context, ns string, nodes []ifaces.NodeSpec) {
	dhcp := make(map[string][]dhcpInterface)

	for _, node := range nodes {
		static, pending := checkedInterfaces(node)

		if len(static) > 0 {
			s.gatherNodeIPs(node, true)
		}

		if len(pending) > 0 {
			dhcp[node.General().Hostname()] = pending
		}
	}

	if len(dhcp) == 0 {
		return
	}

	vms, obs := mm.GetVMInfoObserved(mm.NS(ns), mm.Context(ctx))
	if obs.Err != nil {
		sohLogger(ctx, ns).Warn("unable to get DHCP addresses of the VMs that the run does not check", "err", obs.Err)
	}

	addrs := make(map[string][]string, len(vms))
	for _, vm := range vms {
		addrs[vm.Name] = vm.IPv4
	}

	for host, pending := range dhcp {
		for _, d := range pending {
			if d.idx >= len(addrs[host]) || addrs[host][d.idx] == "" {
				s.noAddress[host] = struct{}{}

				continue
			}

			s.addDHCPAddress(host, d.iface, addrs[host][d.idx])
		}
	}
}

// gatherNodeIPs records each address of node for its host and its interface. With target, it also records each
// address for its VLAN, which makes the address a target of the ICMP reachability test.
func (s *SOH) gatherNodeIPs(node ifaces.NodeSpec, target bool) {
	host := node.General().Hostname()

	for _, iface := range node.Network().Interfaces() {
		if iface.Address() == "" {
			continue
		}

		s.addrHosts[iface.Address()] = host

		if target && iface.VLAN() != "" {
			s.vlans[iface.VLAN()] = append(s.vlans[iface.VLAN()], iface.Address())
		}

		ips, ok := s.hostIPs[host]
		if !ok {
			ips = make(map[string]string)
		}

		ips[iface.Name()] = iface.Address()
		s.hostIPs[host] = ips
	}
}

// metadataString returns a run metadata value given as a string (scorch, CLI)
// or as the first value of a URL query parameter (UI).
func metadataString(val any) string {
	switch v := val.(type) {
	case string:
		return v
	case []string:
		if len(v) > 0 {
			return v[0]
		}
	}

	return ""
}

// metadataDuration parses a run metadata duration. It tells false when the
// value is missing or is not a duration.
func metadataDuration(val any) (time.Duration, bool) {
	d, err := time.ParseDuration(metadataString(val))

	return d, err == nil
}

// metadataStrings returns the items of a run metadata list given as a string
// or a slice of strings, each of which can hold items separated by commas.
// It removes white space around each item and empty items.
func metadataStrings(val any) []string {
	var raw []string

	switch v := val.(type) {
	case string:
		raw = []string{v}
	case []string:
		raw = v
	}

	var items []string

	for _, r := range raw {
		for item := range strings.SplitSeq(r, ",") {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
	}

	return items
}

// storeStatus makes status the status of the soh app in exp and in the store.
// The stored write keeps the rest of the stored status, which is newer than
// the one of exp when the experiment stops during the checks.
func storeStatus(exp *types.Experiment, status map[string]any) {
	exp.Status.SetAppStatus(appName, status)

	stored := *exp // UpdateStatus replaces the status of stored, not of exp
	_ = stored.UpdateStatus(func(s ifaces.ExperimentStatus) { s.SetAppStatus(appName, status) })
}

func (s SOH) writeResults(exp *types.Experiment) {
	// we do this to make sure we don't overwrite the `initialized` status
	status := make(map[string]any)
	_ = exp.Status.ParseAppStatus("soh", &status)

	results := s.results()

	if len(results) > 0 || s.scope != nil {
		states := make([]map[string]any, 0, len(results))

		for _, state := range results {
			states = append(states, structs.Map(state))
		}

		status["hosts"] = states
	}

	if len(s.packetCapture) > 0 {
		status["packetCapture"] = s.packetCapture
	}

	if s.progress != nil && !s.progress.isFinished() {
		status[statusProgress] = structs.Map(s.progress.snapshot())
	}

	storeStatus(exp, status)
}

// results are the results of each host to store: those of the run, merged
// with those stored before it for a run of some hosts.
func (s SOH) results() map[string]HostState {
	if s.scope == nil {
		return s.status
	}

	return mergeScoped(s.previous, s.status, s.scope, s.noAddress, s.skippedReach)
}

// writeProgress stores p as the progress of the soh run of exp.
func writeProgress(exp *types.Experiment, p app.RunProgress) {
	status := make(map[string]any)
	_ = exp.Status.ParseAppStatus("soh", &status)

	status[statusProgress] = structs.Map(p)

	storeStatus(exp, status)
}

// clearProgress removes the stored progress of the soh run of exp.
func clearProgress(exp *types.Experiment) {
	status := make(map[string]any)
	_ = exp.Status.ParseAppStatus("soh", &status)

	if _, ok := status[statusProgress]; !ok {
		return
	}

	delete(status, statusProgress)

	storeStatus(exp, status)
}

// writeRunFinished marks the app initialized and records the finished run:
// its time and duration, and its summary in the run history. A run of some
// hosts only adds its summary, over those hosts, to the history.
func (s SOH) writeRunFinished(ctx context.Context, exp *types.Experiment, started time.Time) {
	s.progress.finish()

	// we do this to make sure we don't overwrite the existing app status
	status := make(map[string]any)
	_ = exp.Status.ParseAppStatus("soh", &status)

	delete(status, statusProgress)

	finished := time.Now()

	var run RunSummary

	if s.scope == nil {
		run = summarizeRun(s.status, finished, finished.Sub(started))

		status["initialized"] = true
		status[statusLastRun] = run.Time
		status[statusLastRunDuration] = run.Duration
	} else {
		scoped := make(map[string]HostState, len(s.scope))

		for host, state := range s.results() {
			if s.inScope(host) {
				scoped[host] = state
			}
		}

		run = summarizeRun(scoped, finished, finished.Sub(started))
		run.Scope = slices.Sorted(maps.Keys(s.scope))
	}

	history, err := appendRunHistory(status[statusHistory], run)
	if err != nil {
		// the run's own results matter more than its predecessors' summaries
		sohLogger(ctx, exp.Metadata.Name).Warn("replacing unreadable SoH run history", "err", err)

		history, _ = appendRunHistory(nil, run)
	}

	status[statusHistory] = history

	storeStatus(exp, status)
}
