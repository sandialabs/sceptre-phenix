package soh

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"strings"

	"github.com/mitchellh/mapstructure"

	"phenix/api/vm"
	"phenix/app"
	"phenix/types"
	"phenix/util/mm"
)

// VMRow is the State of Health of one VM in the list of the VMs of an
// experiment.
type VMRow struct {
	Name  string `json:"name"`
	State string `json:"state"`
	// Checked is false for a VM that the soh app does not check.
	Checked bool  `json:"checked"`
	Checks  Tally `json:"checks"`
	// FailingKinds names each kind of check of the VM that failed, in
	// checkKinds order.
	FailingKinds []string `json:"failing_kinds"`
	// LastChecked is the time of the newest result of the VM (RFC 3339).
	LastChecked string `json:"last_checked,omitempty"`
}

// VMList is the State of Health of each VM of an experiment.
type VMList struct {
	Vms []VMRow `json:"vms"`
	// VMsError says why minimega could not tell the VM states.
	VMsError string `json:"vms_error,omitempty"`
	// VMsObservedAt is when minimega was read for the VM states (RFC 3339),
	// and VMsStale is set when they are earlier states served while minimega
	// was busy.
	VMsObservedAt string `json:"vms_observed_at,omitempty"`
	VMsStale      bool   `json:"vms_stale,omitempty"`
}

// InterfaceConfig is an interface that the network-config check waits on.
type InterfaceConfig struct {
	Name    string `json:"name"`
	VLAN    string `json:"vlan"`
	Address string `json:"address"`
	Proto   string `json:"proto"`
}

// ReachabilityConfig is a custom reachability check from a VM, as configured.
type ReachabilityConfig struct {
	Dst   string `json:"dst"`
	Proto string `json:"proto"`
	Port  int    `json:"port"`
}

// CustomTestConfig is a custom test of a VM: its name and the command that
// runs its script.
type CustomTestConfig struct {
	Name     string `json:"name"`
	Executor string `json:"executor"`
}

// HostConfig is what the soh app checks on a VM. Each target is the text
// that the result of its check gives (see checkTarget).
type HostConfig struct {
	Checked bool `json:"checked"`
	// SkipReason says why the soh app does not check the VM.
	SkipReason string `json:"skip_reason"`
	// Error says why the soh metadata cannot be read.
	Error string `json:"error,omitempty"`

	Interfaces         []InterfaceConfig    `json:"interfaces"`
	NetworkConfig      bool                 `json:"network_config"`
	Reachability       string               `json:"reachability"`
	CustomReachability []ReachabilityConfig `json:"custom_reachability"`
	Files              []string             `json:"files"`
	FilesAbsent        []string             `json:"files_absent"`
	Services           []string             `json:"services"`
	Processes          []string             `json:"processes"`
	Ports              []string             `json:"ports"`
	Containers         []string             `json:"containers"`
	CustomTests        []CustomTestConfig   `json:"custom_tests"`
	CPULoad            bool                 `json:"cpu_load"`
}

// VMDetail is the State of Health of one VM: what it is, what the soh app
// checks on it, and its latest results.
type VMDetail struct {
	Name     string            `json:"name"`
	State    string            `json:"state"`
	Kind     string            `json:"kind"`
	OSType   string            `json:"os_type"`
	Host     string            `json:"host"`
	IPs      []string          `json:"ips"`
	Networks []string          `json:"networks"`
	Tags     map[string]string `json:"tags"`

	ExpStarted     bool             `json:"started"`
	SOHDisabled    bool             `json:"soh_disabled"`
	SOHInitialized bool             `json:"soh_initialized"`
	SOHRunning     bool             `json:"soh_running"`
	SOHProgress    *app.RunProgress `json:"soh_progress,omitempty"`
	LastRun        string           `json:"last_run,omitempty"`

	Configured HostConfig `json:"configured"`
	// Results are the latest results of the VM, nil when it has none or the
	// experiment does not run.
	Results *HostState `json:"results"`
}

// storedProgress is the progress of the soh run that the app status of exp
// holds, or nil.
func storedProgress(exp *types.Experiment) *app.RunProgress {
	status, _ := exp.Status.AppStatus()["soh"].(map[string]any)

	raw, ok := status[statusProgress]
	if !ok || raw == nil {
		return nil
	}

	var p app.RunProgress

	if err := mapstructure.Decode(raw, &p); err != nil {
		return nil
	}

	return &p
}

// storedHostStates are the latest results of each host of a running exp,
// with Errors set, by hostname.
func storedHostStates(exp *types.Experiment) (map[string]*HostState, error) {
	states := make(map[string]*HostState)

	if !exp.Running() {
		return states, nil
	}

	list, err := hostStates(exp)
	if err != nil {
		return nil, err
	}

	for _, state := range list {
		for _, st := range state.AllStates() {
			if st.Error != "" {
				state.Errors = true

				break
			}
		}

		states[state.Hostname] = state
	}

	return states, nil
}

// VMRows returns the State of Health of each node of the topology of exp, in
// topology order. vmStates is the state minimega reports for each VM of a
// running experiment, or nil when minimega was not asked.
func VMRows(exp *types.Experiment, vmStates map[string]string) ([]VMRow, error) {
	rows := []VMRow{}

	if exp.Spec.Topology() == nil {
		return rows, nil
	}

	states, err := storedHostStates(exp)
	if err != nil {
		return nil, err
	}

	var (
		s       = newSOH()
		checked = Configured(exp) && s.decodeMetadata(exp) == nil // a run that cannot read its metadata checks nothing
	)

	for _, node := range exp.Spec.Topology().Nodes() {
		name := node.General().Hostname()

		row := VMRow{ //nolint:exhaustruct // counted below
			Name:         name,
			State:        vmState(node, exp.Running(), vmStates),
			Checked:      checked && skipReason(node, s.md) == "",
			FailingKinds: []string{},
		}

		if state, ok := states[name]; ok {
			for _, kind := range checkKinds(*state) {
				var failing bool

				for _, st := range kind.states {
					row.Checks.Total++

					if st.Error != "" {
						row.Checks.Failing++
						failing = true
					}
				}

				if failing {
					row.FailingKinds = append(row.FailingKinds, kind.kind)
				}
			}

			row.Checks.Passing = row.Checks.Total - row.Checks.Failing
			row.LastChecked = newestCheckTime([]*HostState{state})
		}

		rows = append(rows, row)
	}

	return rows, nil
}

// emptyHostConfig is the configuration of a VM that the soh app does not
// check: every list empty and no check enabled.
func emptyHostConfig() HostConfig {
	return HostConfig{ //nolint:exhaustruct // nothing is checked
		Interfaces:         []InterfaceConfig{},
		CustomReachability: []ReachabilityConfig{},
		Files:              []string{},
		FilesAbsent:        []string{},
		Services:           []string{},
		Processes:          []string{},
		Ports:              []string{},
		Containers:         []string{},
		CustomTests:        []CustomTestConfig{},
	}
}

// HostChecks returns what the soh app of exp checks on the VM host. Its
// targets come from the same settings and SoH profiles that a run probes, in
// the text of their results. It never gives a test script or a validator.
func HostChecks(exp *types.Experiment, host string) HostConfig {
	config := emptyHostConfig()

	node, ok := topologyNodes(exp)[host]
	if !ok {
		return config
	}

	if !Configured(exp) {
		config.SkipReason = skipNotInScene

		return config
	}

	s := newSOH()
	if err := s.decodeMetadata(exp); err != nil {
		config.Error = err.Error()

		return config
	}

	if config.SkipReason = skipReason(node, s.md); config.SkipReason != "" {
		config.Reachability = reachabilityOff

		return config
	}

	s.apps = exp.Spec.Scenario().Apps()
	logger := sohLogger(context.Background(), exp.Metadata.Name)

	config.Checked, config.CPULoad = true, true
	config.Reachability = s.md.Reachability

	for _, iface := range node.Network().Interfaces() {
		if strings.EqualFold(iface.VLAN(), "MGMT") || iface.Type() == "serial" {
			continue
		}

		config.Interfaces = append(config.Interfaces, InterfaceConfig{
			Name: iface.Name(), VLAN: iface.VLAN(), Address: iface.Address(), Proto: iface.Proto(),
		})
	}

	config.NetworkConfig = !s.md.SkipNetworkConfig && len(config.Interfaces) > 0

	for _, reach := range s.md.CustomReachability {
		if reach.Src == host {
			config.CustomReachability = append(config.CustomReachability,
				ReachabilityConfig{Dst: reach.Dst, Proto: reach.Proto, Port: reach.Port})
		}
	}

	config.Files = configuredTargets(logger, s, s.fileCheck(), host)
	config.FilesAbsent = configuredTargets(logger, s, s.fileAbsentCheck(), host)
	config.Services = configuredTargets(logger, s, s.serviceCheck(), host)
	config.Processes = configuredTargets(logger, s, s.procCheck(), host)
	config.Ports = configuredTargets(logger, s, s.portCheck(), host)
	config.Containers = configuredTargets(logger, s, s.containerCheck(), host)

	custom := s.customCheck()

	for _, test := range hostTargets(logger, s, custom, host) {
		config.CustomTests = append(config.CustomTests,
			CustomTestConfig{Name: targetText(custom, test), Executor: customExecutor(node, test)})
	}

	return config
}

// configuredTargets is the text of the result of each target of c on host.
func configuredTargets[T any](logger *slog.Logger, s *SOH, c hostCheck[T], host string) []string {
	targets := hostTargets(logger, s, c, host)
	texts := make([]string, 0, len(targets))

	for _, t := range targets {
		texts = append(texts, targetText(c, t))
	}

	return texts
}

// vmKind is the kind of a VM of the topology node type typ: router,
// firewall or vm.
func vmKind(typ string) string {
	switch strings.ToLower(typ) {
	case "router":
		return "router"
	case "firewall":
		return "firewall"
	default:
		return "vm"
	}
}

// VMDetailFor returns the State of Health of the VM name of exp, which the
// caller already read from the store. For a running experiment it asks
// minimega for the VM, and the state is unknown when minimega does not
// answer. The error of a VM that is not in the topology is a
// *mm.VMNotFoundError.
func VMDetailFor(ctx context.Context, exp *types.Experiment, name string) (*VMDetail, error) {
	details, err := vm.GetFor(ctx, exp, name)
	if err != nil {
		return nil, fmt.Errorf("getting VM %s of experiment %s: %w", name, exp.Metadata.Name, err)
	}

	node := topologyNodes(exp)[name]
	running := exp.Running()

	var vmStates map[string]string // nil: minimega did not answer, so the state is unknown

	switch {
	case !running || node.External():
	case details.State != "":
		vmStates = map[string]string{name: details.State}
	default:
		// vm.GetFor does not tell a VM that minimega does not run from a failed read
		vms, obs := mm.GetVMInfoObserved(mm.NS(exp.Metadata.Name), mm.VMName(name), mm.Context(ctx))
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("getting the state of VM %s: %w", name, err)
		}

		if obs.Known {
			vmStates = map[string]string{}

			for _, v := range vms {
				if v.Name == name && v.State != "" {
					vmStates[name] = v.State
				}
			}
		}
	}

	detail := &VMDetail{ //nolint:exhaustruct // set below
		Name:        name,
		State:       vmState(node, running, vmStates),
		Kind:        vmKind(details.Type),
		OSType:      details.OSType,
		Host:        details.Host,
		IPs:         vmIPs(*details),
		Networks:    []string{},
		Tags:        map[string]string{},
		ExpStarted:  running,
		SOHDisabled: Disabled(exp),
		Configured:  HostChecks(exp, name),
	}

	for _, network := range details.Networks {
		detail.Networks = append(detail.Networks, vlanAlias(network))
	}

	maps.Copy(detail.Tags, details.Tags)

	if !running {
		return detail, nil
	}

	detail.SOHInitialized = Initialized(exp)
	detail.SOHRunning = Running(exp)

	if detail.SOHRunning {
		detail.SOHProgress = storedProgress(exp)
	}

	status, _ := exp.Status.AppStatus()["soh"].(map[string]any)
	detail.LastRun, _ = status[statusLastRun].(string)

	states, err := storedHostStates(exp)
	if err != nil {
		return nil, err
	}

	detail.Results = states[name]

	return detail, nil
}
