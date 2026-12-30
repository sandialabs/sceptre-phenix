package soh

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"phenix/app"
	"phenix/store"
	"phenix/types"
	v1 "phenix/types/version/v1"
	v2 "phenix/types/version/v2"
	"phenix/util/mm"
)

// The configured checks of a VM name each target in the text that the result
// of its check gives, so the two cannot drift apart: a run records one result
// for each configured target, from the settings and the apps' SoH profiles.
// The configured checks never hold a test script or a validator.
func TestHostChecksMatchTheResultsOfARun(t *testing.T) { //nolint:paralleltest // replaces package globals
	useSOHFilesDir(t)

	exp := sohExperiment(t, map[string]any{
		"c2Timeout":        "50ms",
		"hostFiles":        map[string]any{"web": []any{"/etc/motd", "/etc/hosts"}, "db": []any{"/etc/db"}},
		"hostFilesAbsent":  map[string]any{"web": []any{"/tmp/gone"}},
		"hostServices":     map[string]any{"web": []any{"sshd"}},
		"hostProcesses":    map[string]any{"web": []any{"python3 server.py"}},
		"hostListeners":    map[string]any{"web": []any{":22"}},
		"dockerContainers": map[string]any{"web": []any{"nginx"}},
		"hostCustomTests": map[string]any{"web": []any{
			map[string]any{"name": "up", "testScript": "echo SECRET-SCRIPT", "validateStdout": "VALIDATOR-TEXT"},
			map[string]any{"name": "no script"},
		}},
	}, []*v1.Node{
		sohNode("web", "linux", sohIface("eth0", "A", "static", "10.0.0.1", "")),
		sohNode("db", "linux", sohIface("eth0", "A", "static", "10.0.0.2", "")),
	}, &v2.ScenarioApp{NameF: "other", HostsF: []*v2.ScenarioAppHost{{
		HostnameF: "web",
		MetadataF: map[string]any{"sohProfile": map[string]any{
			"processes":   []any{"nginx"},
			"listeners":   []any{"10.0.0.1:443"},
			"customTests": []any{map[string]any{"name": "profile test", "executor": "sh"}},
		}},
	}}})

	useSOHMM(t, func(c2Call) (string, error) { return "", nil })

	s := newSOH(withRetryDelay(time.Millisecond))
	if err := s.decodeMetadata(exp); err != nil {
		t.Fatalf("decodeMetadata(exp) error = %v", err)
	}

	s.apps = exp.Spec.Scenario().Apps()

	checks := []string{"files", "files-absent", "services", "processes", "ports", "docker", "custom"}
	ctx := app.SetContextMetadata(t.Context(), map[string]any{"checks": checks})

	_ = s.runChecks(ctx, exp)

	web := s.status["web"]

	targets := func(states []State, kind string) []string {
		texts := make([]string, 0, len(states))
		for _, st := range states {
			texts = append(texts, checkTarget(kind, st.Metadata))
		}

		slices.Sort(texts)

		return texts
	}

	ran := map[string][]string{
		"files":        targets(web.Files, "file"),
		"files absent": targets(web.FilesAbsent, "file absent"),
		"services":     targets(web.Services, "service"),
		"processes":    targets(web.Processes, "process"),
		"ports":        targets(web.Listeners, "listener"),
		"containers":   targets(web.Containers, "container"),
		"custom tests": targets(web.CustomTests, "custom test"),
	}

	config := HostChecks(storedExperiment(t), "web")

	tests := make([]string, 0, len(config.CustomTests))
	for _, test := range config.CustomTests {
		tests = append(tests, test.Name)
	}

	got := map[string][]string{
		"files": config.Files, "files absent": config.FilesAbsent, "services": config.Services,
		"processes": config.Processes, "ports": config.Ports, "containers": config.Containers, "custom tests": tests,
	}

	for kind := range got {
		got[kind] = slices.Sorted(slices.Values(got[kind]))
	}

	if diff := cmp.Diff(ran, got); diff != "" {
		t.Errorf("HostChecks(web) targets differ from the results of a run (-run +configured):\n%s", diff)
	}

	wantTests := []CustomTestConfig{
		{Name: "up", Executor: "bash"},
		{Name: "no script", Executor: "bash"},
		{Name: "profile test", Executor: "sh"},
	}
	if diff := cmp.Diff(wantTests, config.CustomTests); diff != "" {
		t.Errorf("HostChecks(web).CustomTests mismatch (-want +got):\n%s", diff)
	}

	body, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("json.Marshal(HostChecks(web)) error = %v", err)
	}

	for _, secret := range []string{"SECRET-SCRIPT", "VALIDATOR-TEXT"} {
		if strings.Contains(string(body), secret) {
			t.Errorf("HostChecks(web) = %s, want no %q", body, secret)
		}
	}
}

// vmsExperiment is experiment exp with the soh app configured by md (none when
// md is nil), the VMs web and db, the external node ext, the node spare that
// does not boot, the VM old in skipHosts, the delayed VM late, and the VM gone
// that minimega does not run. A running experiment has soh results of web
// and db.
func vmsExperiment(md map[string]any, running bool) *types.Experiment {
	dnb, ext := true, true

	spare := sohNode("spare", "linux")
	spare.GeneralF.DoNotBootF = &dnb

	external := sohNode("ext", "linux")
	external.ExternalF = &ext

	late := sohNode("late", "linux")
	late.DelayF = &v1.Delay{TimerF: "5m"}

	router := sohNode("web", "linux", sohIface("eth0", "A", "static", "10.0.0.1", ""), sohIface("eth1", "MGMT", "dhcp", "", ""))
	router.TypeF = vmTypeRouter

	scenario := &v2.ScenarioSpec{}
	if md != nil {
		scenario.AppsF = []*v2.ScenarioApp{{NameF: "soh", MetadataF: md}}
	}

	exp := &types.Experiment{
		Metadata: store.ConfigMetadata{Name: "exp"},
		Spec: &v1.ExperimentSpec{
			ExperimentNameF: "exp",
			TopologyF: &v1.TopologySpec{NodesF: []*v1.Node{
				router, sohNode("db", "linux"), external, spare, sohNode("old", "linux"), late, sohNode("gone", "linux"),
			}},
			ScenarioF: scenario,
		},
		Status: &v1.ExperimentStatus{},
	}

	if running {
		exp.Status = &v1.ExperimentStatus{
			StartTimeF: "2026-11-30T10:00:00Z",
			AppsF: map[string]any{"soh": map[string]any{
				"initialized": true,
				"lastRun":     "2026-11-30T10:05:00Z",
				"hosts": []any{
					map[string]any{
						"hostname": "web", "cpuLoad": "0.25",
						"services": []any{
							map[string]any{
								"metadata": map[string]any{
									"host":    "web",
									"service": "sshd",
								},
								"timestamp": "2026-11-30T10:04:00Z",
								"error":     "inactive",
							},
						},
						"files": []any{
							map[string]any{
								"metadata": map[string]any{
									"host": "web",
									"path": "/etc/motd",
								},
								"timestamp": "2026-11-30T10:05:00Z",
								"success":   "found",
							},
						},
					},
					map[string]any{
						"hostname": "db",
						"files": []any{
							map[string]any{
								"metadata": map[string]any{
									"host": "db",
									"path": "/etc/db",
								},
								"timestamp": "2026-11-30T10:03:00Z",
								"success":   "found",
							},
						},
					},
				},
			}},
		}
	}

	return exp
}

// stoppedVMsExperiment is the experiment of vmsExperiment, stopped after it
// ran, with the soh results of its last run still stored.
func stoppedVMsExperiment(md map[string]any) *types.Experiment {
	exp := vmsExperiment(md, true)
	exp.Status.SetStartTime("")

	return exp
}

// VMRows gives one row of each node of the topology, in topology order, with
// its state, whether the soh app checks it, and the tally of its latest
// results.
func TestVMRows(t *testing.T) {
	t.Parallel()

	md := map[string]any{"skipHosts": []any{"old"}}
	states := map[string]string{"web": "RUNNING", "db": "PAUSED", "late": "BUILDING", "old": "RUNNING"}

	row := func(name, state string, checked bool) VMRow {
		return VMRow{Name: name, State: state, Checked: checked, FailingKinds: []string{}}
	}

	web := row("web", "running", true)
	web.Checks, web.FailingKinds, web.LastChecked = Tally{Total: 2, Passing: 1, Failing: 1}, []string{"service"}, "2026-11-30T10:05:00Z"

	db := row("db", "notrunning", true)
	db.Checks, db.LastChecked = Tally{Total: 1, Passing: 1}, "2026-11-30T10:03:00Z"

	tests := []struct {
		name     string
		md       map[string]any
		running  bool
		ran      bool // the experiment stopped after it ran
		vmStates map[string]string
		want     []VMRow
	}{
		{
			name: "a running experiment", md: md, running: true, vmStates: states,
			want: []VMRow{
				web, db, row("ext", "external", false), row("spare", "notboot", false), row("old", "running", false),
				row("late", "delayed", true), row("gone", "notdeploy", true),
			},
		},
		{
			name: "minimega not asked", md: md, running: true,
			want: []VMRow{
				func() VMRow { r := web; r.State = "unknown"; return r }(), func() VMRow { r := db; r.State = "unknown"; return r }(),
				row("ext", "external", false), row("spare", "unknown", false), row("old", "unknown", false),
				row("late", "unknown", true), row("gone", "unknown", true),
			},
		},
		{
			name: "a stopped experiment", md: md,
			want: []VMRow{
				row("web", "stopped", true), row("db", "stopped", true), row("ext", "stopped", false), row("spare", "stopped", false),
				row("old", "stopped", false), row("late", "stopped", true), row("gone", "stopped", true),
			},
		},
		{
			name: "an experiment stopped after a soh run", md: md, ran: true,
			want: []VMRow{
				row("web", "stopped", true), row("db", "stopped", true), row("ext", "stopped", false), row("spare", "stopped", false),
				row("old", "stopped", false), row("late", "stopped", true), row("gone", "stopped", true),
			},
		},
		{
			name: "soh metadata that cannot be read", md: map[string]any{"c2Timeout": "soon"},
			want: []VMRow{
				row("web", "stopped", false), row("db", "stopped", false), row("ext", "stopped", false), row("spare", "stopped", false),
				row("old", "stopped", false), row("late", "stopped", false), row("gone", "stopped", false),
			},
		},
		{
			name: "no soh app",
			want: []VMRow{
				row("web", "stopped", false), row("db", "stopped", false), row("ext", "stopped", false), row("spare", "stopped", false),
				row("old", "stopped", false), row("late", "stopped", false), row("gone", "stopped", false),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			exp := vmsExperiment(tc.md, tc.running)
			if tc.ran {
				exp = stoppedVMsExperiment(tc.md)
			}

			got, err := VMRows(exp, tc.vmStates)
			if err != nil {
				t.Fatalf("VMRows(%s) error = %v", tc.name, err)
			}

			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("VMRows(%s) mismatch (-want +got):\n%s", tc.name, diff)
			}
		})
	}
}

// VMRows fails for soh results it cannot decode.
func TestVMRowsUndecodableResults(t *testing.T) {
	t.Parallel()

	exp := vmsExperiment(map[string]any{}, true)
	exp.Status.SetAppStatus("soh", map[string]any{"hosts": 5})

	if rows, err := VMRows(exp, nil); err == nil {
		t.Errorf("VMRows(undecodable results) = %+v, nil; want an error", rows)
	}
}

// vmDetailMetadata is the soh metadata of the VMDetailFor tests: web has a
// service and a custom reachability check, old is skipped, and db has a custom
// reachability check of its own.
func vmDetailMetadata() map[string]any {
	return map[string]any{
		"testReachability": "sample",
		"hostServices":     map[string]any{"web": []any{"sshd"}},
		"skipHosts":        []any{"old"},
		"testCustomReachability": []any{
			map[string]any{"src": "web", "dst": "db|eth0", "proto": "tcp", "port": 5432},
			map[string]any{"src": "db", "dst": "web|eth0", "proto": "udp", "port": 53},
		},
	}
}

// webHostConfig is what the soh app of vmDetailMetadata checks on web.
func webHostConfig() HostConfig {
	c := emptyHostConfig()
	c.Checked, c.CPULoad, c.NetworkConfig, c.Reachability = true, true, true, "sample"
	c.Interfaces = []InterfaceConfig{{Name: "eth0", VLAN: "A", Address: "10.0.0.1", Proto: "static"}}
	c.CustomReachability = []ReachabilityConfig{{Dst: "db|eth0", Proto: "tcp", Port: 5432}}
	c.Services = []string{"sshd"}

	return c
}

// vmDetailCase is a case of the VMDetailFor tests.
type vmDetailCase struct {
	name    string
	exp     *types.Experiment
	vm      string
	vms     []mm.VM // minimega runs
	readErr error   // of each minimega read
	want    *VMDetail
	wantErr bool
}

// checkVMDetail runs VMDetailFor for tc, with minimega running tc.vms, and
// checks that it asks minimega nothing about a stopped experiment, which would
// make the namespace of the experiment again.
func checkVMDetail(t *testing.T, tc vmDetailCase) {
	t.Helper()

	var reads atomic.Int32

	useGetForMMOf(t, getForMM{vms: tc.vms, readErr: tc.readErr, reads: &reads})

	got, err := VMDetailFor(t.Context(), tc.exp, tc.vm)

	var notFound *mm.VMNotFoundError
	if tc.wantErr != errors.As(err, &notFound) || (!tc.wantErr && err != nil) {
		t.Fatalf("VMDetailFor(%s) error = %v, want a *mm.VMNotFoundError %t", tc.vm, err, tc.wantErr)
	}

	if diff := cmp.Diff(tc.want, got); diff != "" {
		t.Errorf("VMDetailFor(%s) mismatch (-want +got):\n%s", tc.vm, diff)
	}

	if n := reads.Load(); n != 0 && !tc.exp.Running() {
		t.Errorf("VMDetailFor(%s) of a stopped experiment asked minimega %d times, want 0", tc.vm, n)
	}
}

// VMDetailFor gives a VM of a running experiment with its state, the progress
// of a soh run in progress and its latest results. The state is unknown when
// minimega does not answer, and the error of a VM that is not in the topology
// is a *mm.VMNotFoundError.
func TestVMDetailFor(t *testing.T) { //nolint:paralleltest // replaces package globals
	running := mm.VM{
		Name: "web", Host: "node1", State: "RUNNING", Running: true, Type: vmTypeRouter,
		Networks: []string{"A (101)", "MGMT (100)", "B (102)"}, IPv4: []string{"10.0.0.1", "", "n/a"},
		Tags: map[string]string{"note": "edge"},
	}

	md := vmDetailMetadata()

	webResults := &HostState{
		Hostname: "web", CPULoad: "0.25", Errors: true,
		Files: []State{{
			Metadata: map[string]any{"host": "web", "path": "/etc/motd"}, Timestamp: "2026-11-30T10:05:00Z", Success: "found",
		}},
		Services: []State{{
			Metadata: map[string]any{"host": "web", "service": "sshd"}, Timestamp: "2026-11-30T10:04:00Z", Error: "inactive",
		}},
	}

	runningWeb := VMDetail{
		Name: "web", State: "running", Kind: "router", OSType: "linux", Host: "node1", IPs: []string{"10.0.0.1"},
		Networks: []string{"A", "MGMT", "B"}, Tags: map[string]string{"note": "edge"},
		ExpStarted: true, SOHInitialized: true, LastRun: "2026-11-30T10:05:00Z",
		Configured: webHostConfig(), Results: webResults,
	}

	progress := app.RunProgress{Operation: "soh", Percent: 0.5, Phase: "files", Done: 1, Total: 2, Hosts: []string{"web"}}

	// withProgress is a running experiment whose soh app status holds progress, and whose soh run is in progress
	// when sohRunning is set.
	withProgress := func(sohRunning bool) *types.Experiment {
		exp := vmsExperiment(md, true)
		exp.Status.(*v1.ExperimentStatus).AppsF["soh"].(map[string]any)[statusProgress] = map[string]any{
			"operation": "soh", "percent": 0.5, "phase": "files", "done": 1, "total": 2, "step": "", "hosts": []any{"web"},
		}

		if sohRunning {
			exp.Status.(*v1.ExperimentStatus).RunningF = map[string]bool{"soh": true}
		}

		return exp
	}

	// disabled is a running experiment whose soh app the scenario disables.
	disabled := func() *types.Experiment {
		exp := vmsExperiment(md, true)
		exp.Spec.Scenario().(*v2.ScenarioSpec).AppsF[0].DisabledF = true

		return exp
	}

	tests := []vmDetailCase{
		{name: "a VM of a running experiment", exp: vmsExperiment(md, true), vm: "web", vms: []mm.VM{running}, want: &runningWeb},
		{
			name: "a VM while minimega does not answer", exp: vmsExperiment(md, true), vm: "web",
			readErr: errors.New("minimega is busy"),
			want: &VMDetail{
				Name: "web", State: "unknown", Kind: "router", OSType: "linux", IPs: []string{"10.0.0.1"},
				Networks: []string{"A", "MGMT"}, Tags: map[string]string{},
				ExpStarted: true, SOHInitialized: true, LastRun: "2026-11-30T10:05:00Z",
				Configured: webHostConfig(), Results: webResults,
			},
		},
		{
			name: "a VM while a soh run is in progress", exp: withProgress(true), vm: "web", vms: []mm.VM{running},
			want: func() *VMDetail { d := runningWeb; d.SOHRunning, d.SOHProgress = true, &progress; return &d }(),
		},
		{
			name: "the progress of a soh run that ended", exp: withProgress(false), vm: "web", vms: []mm.VM{running},
			want: &runningWeb,
		},
		{
			name: "a VM of an experiment whose soh app is disabled", exp: disabled(), vm: "web", vms: []mm.VM{running},
			want: func() *VMDetail { d := runningWeb; d.SOHDisabled = true; return &d }(),
		},
		{
			name: "a VM that minimega does not run", exp: vmsExperiment(md, true), vm: "gone",
			want: &VMDetail{
				Name:           "gone",
				State:          "notdeploy",
				Kind:           "vm",
				OSType:         "linux",
				IPs:            []string{},
				Networks:       []string{},
				Tags:           map[string]string{},
				ExpStarted:     true,
				SOHInitialized: true,
				LastRun:        "2026-11-30T10:05:00Z",
				Configured: func() HostConfig {
					c := emptyHostConfig()
					c.Checked, c.CPULoad, c.Reachability = true, true, "sample"
					return c
				}(),
			},
		},
		{name: "a VM not in the topology", exp: vmsExperiment(md, true), vm: "nope", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { checkVMDetail(t, tc) })
	}
}

// VMDetailFor gives the checks that the soh app configures for a VM, or why it
// does not check the VM.
func TestVMDetailForConfiguredChecks(t *testing.T) { //nolint:paralleltest // replaces package globals
	md := vmDetailMetadata()

	// skipped is the configuration of a VM that the soh app skips for reason.
	skipped := func(reason string) HostConfig {
		c := emptyHostConfig()
		c.SkipReason, c.Reachability = reason, "off"

		return c
	}

	// stopped is VM name of a stopped experiment with no interfaces, and configured.
	stopped := func(name string, configured HostConfig) *VMDetail {
		return &VMDetail{
			Name: name, State: "stopped", Kind: "vm", OSType: "linux", IPs: []string{}, Networks: []string{},
			Tags: map[string]string{}, Configured: configured,
		}
	}

	// noNetworkConfig is a stopped experiment that skips the network-config check (and so reachability), whose VM
	// web also has a serial interface.
	noNetworkConfig := func() *types.Experiment {
		noConfig := maps.Clone(md)
		noConfig["skipInitialNetworkConfigTests"] = true

		exp := vmsExperiment(noConfig, false)
		web := exp.Spec.Topology().Nodes()[0].(*v1.Node)
		web.NetworkF.InterfacesF = append(web.NetworkF.InterfacesF, &v1.Interface{NameF: "ttyS0", TypeF: "serial"})

		return exp
	}

	// firewall is a stopped experiment without the soh app, whose node db is a firewall.
	firewall := func() *types.Experiment {
		exp := vmsExperiment(nil, false)
		exp.Spec.Topology().Nodes()[1].(*v1.Node).TypeF = "Firewall"

		return exp
	}

	stoppedWeb := &VMDetail{
		Name: "web", State: "stopped", Kind: "router", OSType: "linux", IPs: []string{"10.0.0.1"},
		Networks: []string{"A", "MGMT"}, Tags: map[string]string{}, Configured: webHostConfig(),
	}

	tests := []vmDetailCase{
		{name: "a stopped experiment", exp: vmsExperiment(md, false), vm: "web", want: stoppedWeb},
		{name: "an experiment stopped after a soh run", exp: stoppedVMsExperiment(md), vm: "web", want: stoppedWeb},
		{name: "a firewall", exp: firewall(), vm: "db", want: func() *VMDetail {
			d := stopped("db", emptyHostConfig())
			d.Kind, d.Configured.SkipReason = "firewall", "soh app not in scenario"

			return d
		}()},
		{name: "no soh app", exp: vmsExperiment(nil, false), vm: "db", want: stopped("db", func() HostConfig {
			c := emptyHostConfig()
			c.SkipReason = "soh app not in scenario"

			return c
		}())},
		{name: "a node the soh app skips", exp: vmsExperiment(md, false), vm: "ext", want: stopped("ext", skipped("external node"))},
		{name: "a node that does not boot", exp: vmsExperiment(md, false), vm: "spare", want: stopped("spare", skipped("do not boot"))},
		{name: "a VM listed in skipHosts", exp: vmsExperiment(md, false), vm: "old", want: stopped("old", skipped("listed in skipHosts"))},
		{
			name: "no network-config check and a serial interface", exp: noNetworkConfig(), vm: "web",
			want: &VMDetail{
				Name: "web", State: "stopped", Kind: "router", OSType: "linux", IPs: []string{"10.0.0.1"},
				Networks: []string{"A", "MGMT"}, Tags: map[string]string{},
				Configured: func() HostConfig { c := webHostConfig(); c.NetworkConfig, c.Reachability = false, "off"; return c }(),
			},
		},
		{
			name: "soh metadata that cannot be read", exp: vmsExperiment(map[string]any{"c2Timeout": "soon"}, false), vm: "db",
			want: stopped("db", func() HostConfig {
				c := emptyHostConfig()
				c.Error = `initializing app metadata: parsing C2 timeout setting 'soon': time: invalid duration "soon"`

				return c
			}()),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { checkVMDetail(t, tc) })
	}
}
