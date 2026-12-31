package soh

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/activeshadow/structs"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/mitchellh/mapstructure"
	"pgregory.net/rapid"

	"phenix/app"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	v1 "phenix/types/version/v1"
	v2 "phenix/types/version/v2"
)

func summaryNode(name string, dnb bool, delay string, external bool) *v1.Node {
	node := &v1.Node{
		TypeF:     "VirtualMachine",
		GeneralF:  &v1.General{HostnameF: name, DoNotBootF: &dnb},
		HardwareF: &v1.Hardware{},
		NetworkF:  &v1.Network{},
	}

	if delay != "" {
		node.DelayF = &v1.Delay{TimerF: delay}
	}

	if external {
		ext := true
		node.ExternalF = &ext
	}

	return node
}

// summaryExperiment is a running experiment with the soh app, whose status
// holds the given app status for soh.
func summaryExperiment(sohStatus map[string]any) *types.Experiment {
	return &types.Experiment{
		Metadata: store.ConfigMetadata{
			Name:        "exp",
			Annotations: map[string]string{"scenario": "soh-full"},
		},
		Spec: &v1.ExperimentSpec{
			ExperimentNameF: "exp",
			TopologyF: &v1.TopologySpec{
				NodesF: []*v1.Node{
					summaryNode("hmi", false, "", false),
					summaryNode("plc", false, "", false),
					summaryNode("historian", false, "", false),
					summaryNode("flushed", false, "", false),
					summaryNode("spare", true, "", false),
					summaryNode("late", false, "5m", false),
					summaryNode("rtu", false, "", true),
				},
			},
			ScenarioF: &v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{{NameF: "soh"}}},
		},
		Status: &v1.ExperimentStatus{
			StartTimeF: "2026-09-28T14:00:00Z",
			AppsF:      map[string]any{"soh": sohStatus},
		},
	}
}

// storedHosts returns results as the soh app stores them, after a round trip
// through the store.
func storedHosts(t *testing.T, hosts ...HostState) []any {
	t.Helper()

	stored, _ := asStored(t, hosts).([]any)

	return stored
}

// The summary of a running experiment counts its VMs, hosts and checks, and
// lists its down VMs, its run history and its newest failing checks.
func TestSummarizeRunningExperiment(t *testing.T) {
	t.Parallel()

	status := map[string]any{
		"initialized": true,
		"hosts": storedHosts(t,
			HostState{
				Hostname:   "hmi",
				Networking: []State{{Timestamp: "2026-09-28T14:03:00Z", Success: "ok"}},
				Reachability: []State{
					{
						Timestamp: "2026-09-28T14:03:22Z",
						Error:     "no ICMP reply",
						Metadata:  map[string]any{"host": "hmi", "target": "plc", "ip": "10.20.1.12"},
					},
					{Timestamp: "2026-09-28T14:03:21Z", Success: "reachable", Metadata: map[string]any{"target": "historian"}},
				},
			},
			HostState{
				Hostname:   "plc",
				Networking: []State{{Timestamp: "2026-09-28T14:02:50Z", Success: "ok"}},
				Processes: []State{
					{Timestamp: "2026-09-28T14:03:05Z", Error: "process not found", Metadata: map[string]any{"proc": "modbusd"}},
				},
				Listeners: []State{
					{Timestamp: "2026-09-28T14:02:58Z", Error: "nothing listening", Metadata: map[string]any{"port": "tcp/502"}},
				},
			},
			HostState{
				Hostname:   "historian",
				Networking: []State{{Timestamp: "2026-09-28T14:02:40Z", Success: "ok"}},
			},
		),
		"lastRun":         "2026-09-28T14:03:40Z",
		"lastRunDuration": 12.5,
		"history": []any{
			map[string]any{
				"time":         "2026-09-28T13:48:00Z",
				"duration":     11.0,
				"total":        7.0,
				"failing":      1.0,
				"hostsFailing": 1.0,
				"hostsDown":    0.0,
			},
		},
		"packetCapture": map[string]any{"hosts": []any{}},
	}

	vmStates := map[string]string{
		"hmi":       "RUNNING",
		"plc":       "RUNNING",
		"historian": "PAUSED",
		"late":      "BUILDING",
	}

	sum, err := Summarize(summaryExperiment(status), vmStates, 2)
	if err != nil {
		t.Fatalf("Summarize(running exp, %v, 2) error = %v", vmStates, err)
	}

	want := Summary{
		Name: "exp", Scenario: "soh-full", Running: true,
		Configured: true, ExpStarted: true, SOHInitialized: true,
		VMs: VMCounts{
			Known: true, Total: 7, Running: 2, Failing: 2, NotRunning: 1, NotBoot: 1,
			NotDeploy: 1, External: 1, Delayed: 1,
		},
		DownVMs:         []string{"historian", "flushed"},
		Hosts:           3,
		HostsWithErrors: 2,
		Checks:          Tally{Total: 7, Passing: 4, Failing: 3},
		Reachability:    Tally{Total: 2, Passing: 1, Failing: 1},
		LastRun:         "2026-09-28T14:03:40Z",
		LastRunDuration: 12.5,
		History:         []RunSummary{{Time: "2026-09-28T13:48:00Z", Duration: 11, Total: 7, Failing: 1, HostsFailing: 1}},
		// capped at 2, newest first
		FailingChecks: []FailingCheck{
			{Host: "hmi", Check: "reachability", Target: "plc (10.20.1.12)", Error: "no ICMP reply", Time: "2026-09-28T14:03:22Z"},
			{Host: "plc", Check: "process", Target: "modbusd", Error: "process not found", Time: "2026-09-28T14:03:05Z"},
		},
	}
	if diff := cmp.Diff(want, sum); diff != "" {
		t.Errorf("Summarize(running exp, %v, 2) mismatch (-want +got):\n%s", vmStates, diff)
	}
}

// Without a recorded run time, the last run is the time of the newest check.
func TestSummarizeWithoutRunTimeUsesNewestCheck(t *testing.T) {
	t.Parallel()

	status := map[string]any{
		"hosts": storedHosts(t, HostState{
			Hostname:   "hmi",
			Networking: []State{{Timestamp: "2026-09-28T14:01:00Z"}, {Timestamp: "2026-09-28T14:02:00Z"}},
		}),
	}

	sum, err := Summarize(summaryExperiment(status), nil, 10)
	if err != nil {
		t.Fatalf("Summarize(exp without lastRun, nil, 10) error = %v", err)
	}

	if want := "2026-09-28T14:02:00Z"; sum.LastRun != want {
		t.Errorf("Summarize(exp without lastRun, nil, 10).LastRun = %q, want %q", sum.LastRun, want)
	}

	if sum.LastRunDuration != 0 {
		t.Errorf("Summarize(exp without lastRun, nil, 10).LastRunDuration = %v, want 0", sum.LastRunDuration)
	}

	if len(sum.History) != 0 {
		t.Errorf("Summarize(exp without lastRun, nil, 10).History = %+v, want empty", sum.History)
	}

	// minimega not asked: only the topology's total is known
	if diff := cmp.Diff(VMCounts{Total: 7}, sum.VMs); diff != "" {
		t.Errorf("Summarize(exp without lastRun, nil, 10).VMs mismatch (-want +got):\n%s", diff)
	}

	if len(sum.DownVMs) != 0 {
		t.Errorf("Summarize(exp without lastRun, nil, 10).DownVMs = %q, want empty", sum.DownVMs)
	}

	if sum.SOHInitialized {
		t.Error("Summarize(exp without initialized, nil, 10).SOHInitialized = true, want false")
	}
}

// A delayed VM that no longer waits for its start (not BUILDING) and is not
// running counts as down, not as delayed.
func TestSummarizeCountsDelayedVMAsDownOnceStarted(t *testing.T) {
	t.Parallel()

	vmStates := map[string]string{
		"hmi": "RUNNING", "plc": "RUNNING", "historian": "RUNNING", "flushed": "RUNNING", "late": "PAUSED",
	}

	sum, err := Summarize(summaryExperiment(map[string]any{}), vmStates, 10)
	if err != nil {
		t.Fatalf("Summarize(exp, %v, 10) error = %v", vmStates, err)
	}

	// the delayed VM counts as not running, not as delayed
	wantVMs := VMCounts{Known: true, Total: 7, Running: 4, NotRunning: 1, NotBoot: 1, External: 1}
	if diff := cmp.Diff(wantVMs, sum.VMs); diff != "" {
		t.Errorf("Summarize(exp, %v, 10).VMs mismatch (-want +got):\n%s", vmStates, diff)
	}

	if diff := cmp.Diff([]string{"late"}, sum.DownVMs); diff != "" {
		t.Errorf("Summarize(exp, %v, 10).DownVMs mismatch (-want +got):\n%s", vmStates, diff)
	}
}

// A stopped experiment reports no soh results, and an experiment without a
// scenario is not configured.
func TestSummarizeStoppedAndUnconfigured(t *testing.T) {
	t.Parallel()

	exp := summaryExperiment(map[string]any{
		"initialized": true,
		"hosts":       storedHosts(t, HostState{Hostname: "hmi", Networking: []State{{Error: "old"}}}),
	})
	exp.Status = &v1.ExperimentStatus{AppsF: exp.Status.AppStatus()}

	vmStates := map[string]string{"hmi": "RUNNING"}

	sum, err := Summarize(exp, vmStates, 10)
	if err != nil {
		t.Fatalf("Summarize(stopped exp, %v, 10) error = %v", vmStates, err)
	}

	// a stopped experiment's leftover results are not reported, and its lists are empty, not null
	want := Summary{
		Name: "exp", Scenario: "soh-full", Configured: true, VMs: VMCounts{Total: 7},
		DownVMs: []string{}, History: []RunSummary{}, FailingChecks: []FailingCheck{},
	}
	if diff := cmp.Diff(want, sum); diff != "" {
		t.Errorf("Summarize(stopped exp, %v, 10) mismatch (-want +got):\n%s", vmStates, diff)
	}

	exp.Spec.(*v1.ExperimentSpec).ScenarioF = nil

	sum, err = Summarize(exp, nil, 10)
	if err != nil {
		t.Fatalf("Summarize(stopped exp without a scenario, nil, 10) error = %v", err)
	}

	want.Configured = false
	if diff := cmp.Diff(want, sum); diff != "" {
		t.Errorf("Summarize(stopped exp without a scenario, nil, 10) mismatch (-want +got):\n%s", diff)
	}
}

// The summary reports a soh app that the scenario disables, for a stopped
// experiment too, and a disabled app that never ran is not initialized.
func TestSummarizeReportsDisabledApp(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		apps    []*v2.ScenarioApp
		running bool
		want    bool
	}{
		"disabled, running":     {apps: []*v2.ScenarioApp{{NameF: "soh", DisabledF: true}}, running: true, want: true},
		"disabled, stopped":     {apps: []*v2.ScenarioApp{{NameF: "soh", DisabledF: true}}, want: true},
		"enabled":               {apps: []*v2.ScenarioApp{{NameF: "soh"}}, running: true},
		"another app disabled":  {apps: []*v2.ScenarioApp{{NameF: "other", DisabledF: true}, {NameF: "soh"}}, running: true},
		"no soh app":            {apps: []*v2.ScenarioApp{{NameF: "other", DisabledF: true}}, running: true},
		"soh after another app": {apps: []*v2.ScenarioApp{{NameF: "other"}, {NameF: "soh", DisabledF: true}}, want: true},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			exp := summaryExperiment(nil)
			delete(exp.Status.(*v1.ExperimentStatus).AppsF, "soh")
			exp.Spec.(*v1.ExperimentSpec).ScenarioF = &v2.ScenarioSpec{AppsF: tc.apps}

			if !tc.running {
				exp.Status.(*v1.ExperimentStatus).StartTimeF = ""
			}

			sum, err := Summarize(exp, nil, 10)
			if err != nil {
				t.Fatalf("Summarize(exp, nil, 10) error = %v", err)
			}

			if sum.SOHDisabled != tc.want || sum.SOHInitialized || sum.SOHRunning {
				t.Errorf("Summarize(exp, nil, 10) soh_disabled, soh_initialized, soh_running = %t, %t, %t; want %t, false, false",
					sum.SOHDisabled, sum.SOHInitialized, sum.SOHRunning, tc.want)
			}

			if got := Disabled(exp); got != tc.want {
				t.Errorf("Disabled(exp) = %t, want %t", got, tc.want)
			}
		})
	}
}

// Summarize fails for a soh status that it cannot decode.
func TestSummarizeReportsUndecodableResults(t *testing.T) {
	t.Parallel()

	tests := map[string]any{
		"hosts":       map[string]any{"hosts": "nope"},
		"history":     map[string]any{"hosts": []any{}, "history": "nope"},
		"soh status":  "nope",
		"nil status":  nil,
		"list status": []any{map[string]any{"hosts": []any{}}},
	}

	for name, status := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			exp := summaryExperiment(nil)
			exp.Status.(*v1.ExperimentStatus).AppsF["soh"] = status

			if _, err := Summarize(exp, nil, 10); err == nil {
				t.Errorf("Summarize(exp with soh status %v, nil, 10) error = nil, want an error", status)
			}
		})
	}
}

// A running experiment whose soh app has not written a status yet has no results, and is not initialized.
func TestSummarizeWithoutSOHStatus(t *testing.T) {
	t.Parallel()

	exp := summaryExperiment(nil)
	delete(exp.Status.(*v1.ExperimentStatus).AppsF, "soh")

	sum, err := Summarize(exp, nil, 10)
	if err != nil {
		t.Fatalf("Summarize(exp without soh status, nil, 10) error = %v", err)
	}

	want := Summary{
		Name: "exp", Scenario: "soh-full", Running: true, Configured: true, ExpStarted: true,
		VMs: VMCounts{Total: 7}, DownVMs: []string{}, History: []RunSummary{}, FailingChecks: []FailingCheck{},
	}
	if diff := cmp.Diff(want, sum); diff != "" {
		t.Errorf("Summarize(exp without soh status, nil, 10) mismatch (-want +got):\n%s", diff)
	}
}

// A run duration the app status holds as a whole number, as a status written in this process does, is read as is;
// a duration of any other type is left out.
func TestSummarizeReadsRunDuration(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		duration any
		want     float64
	}{
		"float":  {duration: 2.5, want: 2.5},
		"int":    {duration: 3, want: 3},
		"string": {duration: "4", want: 0},
		"nil":    {duration: nil, want: 0},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			status := map[string]any{"lastRun": "2026-09-28T14:03:40Z", "lastRunDuration": tc.duration}

			sum, err := Summarize(summaryExperiment(status), nil, 10)
			if err != nil {
				t.Fatalf("Summarize(exp with lastRunDuration %v, nil, 10) error = %v", tc.duration, err)
			}

			if sum.LastRunDuration != tc.want || sum.LastRun != "2026-09-28T14:03:40Z" {
				t.Errorf("Summarize(exp with lastRunDuration %v, nil, 10) LastRun, LastRunDuration = %q, %v; want %q, %v",
					tc.duration, sum.LastRun, sum.LastRunDuration, "2026-09-28T14:03:40Z", tc.want)
			}
		})
	}
}

// summaryNoTopology is an experiment spec without any topology, not even an empty one.
type summaryNoTopology struct {
	*v1.ExperimentSpec
}

func (summaryNoTopology) Topology() ifaces.TopologySpec {
	return nil
}

// An experiment with an empty topology or none counts no VMs, even while minimega reports some.
func TestSummarizeWithoutTopology(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		spec func(*v1.ExperimentSpec) ifaces.ExperimentSpec
		want VMCounts
	}{
		"empty topology": {
			spec: func(s *v1.ExperimentSpec) ifaces.ExperimentSpec { s.TopologyF = nil; return s },
			want: VMCounts{Known: true},
		},
		"no topology": {
			spec: func(s *v1.ExperimentSpec) ifaces.ExperimentSpec { return summaryNoTopology{s} },
			want: VMCounts{},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			exp := summaryExperiment(map[string]any{})
			exp.Spec = tc.spec(exp.Spec.(*v1.ExperimentSpec))

			sum, err := Summarize(exp, map[string]string{"hmi": "RUNNING"}, 10)
			if err != nil {
				t.Fatalf("Summarize(exp, {hmi: RUNNING}, 10) error = %v", err)
			}

			if diff := cmp.Diff(tc.want, sum.VMs); diff != "" {
				t.Errorf("Summarize(exp, {hmi: RUNNING}, 10).VMs mismatch (-want +got):\n%s", diff)
			}

			if len(sum.DownVMs) != 0 {
				t.Errorf("Summarize(exp, {hmi: RUNNING}, 10).DownVMs = %q, want empty", sum.DownVMs)
			}
		})
	}
}

// Each failing check names the target, file, service or test that it checked.
func TestSummarizeDescribesWhatFailingChecksLookedAt(t *testing.T) {
	t.Parallel()

	failed := func(md map[string]any) []State {
		return []State{{Timestamp: "2026-09-28T14:03:00Z", Error: "failed", Metadata: md}}
	}

	tests := []struct {
		name  string
		host  HostState
		check string
		want  string
	}{
		{
			name:  "reachability of a named target",
			host:  HostState{Reachability: failed(map[string]any{"target": "rtu", "ip": "10.0.0.3"})},
			check: "reachability", want: "rtu (10.0.0.3)",
		},
		{
			name:  "reachability of a target named by its address",
			host:  HostState{Reachability: failed(map[string]any{"target": "10.0.0.3", "ip": "10.0.0.3"})},
			check: "reachability", want: "10.0.0.3",
		},
		{
			name:  "reachability of a port",
			host:  HostState{Reachability: failed(map[string]any{"ip": "10.0.0.3", "port": 502, "proto": "tcp"})},
			check: "reachability", want: "10.0.0.3 tcp/502",
		},
		{name: "file", host: HostState{Files: failed(map[string]any{"host": "a", "path": "/etc/x"})}, check: "file", want: "/etc/x"},
		{
			name:  "service",
			host:  HostState{Services: failed(map[string]any{"service": "PIArchiveSS"})},
			check: "service", want: "PIArchiveSS",
		},
		{
			name:  "custom test",
			host:  HostState{CustomTests: failed(map[string]any{"test": "ladder-logic-hash"})},
			check: "custom test", want: "ladder-logic-hash",
		},
		{name: "network", host: HostState{Networking: failed(nil)}, check: "network", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tc.host.Hostname = "hmi"

			sum, err := Summarize(summaryExperiment(map[string]any{"hosts": storedHosts(t, tc.host)}), nil, 10)
			if err != nil {
				t.Fatalf("Summarize(exp with a failing %s check, nil, 10) error = %v", tc.check, err)
			}

			want := []FailingCheck{{Host: "hmi", Check: tc.check, Target: tc.want, Error: "failed", Time: "2026-09-28T14:03:00Z"}}
			if diff := cmp.Diff(want, sum.FailingChecks); diff != "" {
				t.Errorf("Summarize(exp with a failing %s check, nil, 10).FailingChecks mismatch (-want +got):\n%s", tc.check, diff)
			}
		})
	}
}

// useStoredExperiment points the store at a new BoltDB file holding exp.
func useStoredExperiment(t *testing.T, exp *types.Experiment) {
	t.Helper()

	storetest.Use(t)

	err := store.Create(&store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Experiment",
		Metadata: exp.Metadata,
		Spec:     structs.MapDefaultCase(exp.Spec, structs.CASESNAKE),
		Status:   structs.MapDefaultCase(exp.Status, structs.CASESNAKE),
	})
	if err != nil {
		t.Fatalf("storing experiment %s: %v", exp.Metadata.Name, err)
	}
}

// asStored returns v as it reads back from the store, which keeps JSON. It takes a test or a rapid check.
func asStored(t rapid.TB, v any) any {
	t.Helper()

	body, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal(%v) error = %v", v, err)
	}

	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(%s) error = %v", body, err)
	}

	return decoded
}

// writeResults and writeRunFinished store only the status of the soh app, so a
// stop that another writer stored during the checks stays, and they leave the
// rest of the status in memory as it was.
func TestResultsKeepAStop(t *testing.T) { //nolint:paralleltest // replaces the default store
	const started = "2026-09-28T14:03:00Z"

	for name, write := range map[string]func(*SOH, *types.Experiment){
		"writeResults":     func(s *SOH, exp *types.Experiment) { s.writeResults(exp) },
		"writeRunFinished": func(s *SOH, exp *types.Experiment) { s.writeRunFinished(t.Context(), exp, time.Now()) },
	} {
		t.Run(name, func(t *testing.T) {
			exp := summaryExperiment(map[string]any{"custom": "kept"})
			exp.Status.SetStartTime(started)
			useStoredExperiment(t, exp)

			err := storedExperiment(t).UpdateStatus(func(s ifaces.ExperimentStatus) {
				s.SetStartTime("")
				s.SetAppStatus("other", "new")
			})
			if err != nil {
				t.Fatalf("UpdateStatus() error = %v", err)
			}

			s := newSOH()
			s.status["hmi"] = HostState{Hostname: "hmi", CPULoad: "0.5"}

			write(s, exp)

			stored := storedExperiment(t).Status
			if stored.StartTime() != "" || stored.AppStatus()["other"] != "new" {
				t.Errorf("%s() stored start time %q and other app status %v, want the stop and new kept",
					name, stored.StartTime(), stored.AppStatus()["other"])
			}

			want := asStored(t, exp.Status.AppStatus()["soh"])
			if diff := cmp.Diff(want, stored.AppStatus()["soh"]); diff != "" {
				t.Errorf("%s() stored soh status differs from the one in memory (-want +got):\n%s", name, diff)
			}

			if got := exp.Status.StartTime(); got != started {
				t.Errorf("%s() changed the start time in memory to %q, want %q", name, got, started)
			}
		})
	}
}

// writeRunFinished keeps the soh status, marks the app initialized, and adds the
// run to a history of at most MaxRunHistory runs that the summary reads.
func TestWriteRunFinishedRecordsTheRunForTheSummary(t *testing.T) { //nolint:paralleltest // replaces the default store
	full := make([]any, 0, MaxRunHistory)

	for i := range MaxRunHistory {
		full = append(full, map[string]any{"time": strconv.Itoa(i), "extra": i})
	}

	tests := map[string]struct {
		history any   // as the app status holds it
		kept    []any // the entries kept before the new one
	}{
		"the first run": {history: nil, kept: nil},
		"after earlier runs, keeping fields this version does not know": {
			history: []any{map[string]any{"time": "earlier", "extra": "kept"}},
			kept:    []any{map[string]any{"time": "earlier", "extra": "kept"}},
		},
		"after a run earlier in the same process": {
			history: []map[string]any{{"time": "earlier"}},
			kept:    []any{map[string]any{"time": "earlier"}},
		},
		"a full history, dropping the oldest": {history: full, kept: full[1:]},
		"an unreadable history, replaced":     {history: "nope", kept: nil},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			status := map[string]any{
				"hosts":         []any{},
				"packetCapture": map[string]any{"hosts": []any{"10.0.0.1"}},
				"custom":        "kept",
			}

			if tc.history != nil {
				status["history"] = tc.history
			}

			exp := summaryExperiment(status)
			useStoredExperiment(t, exp)

			s := newSOH()
			s.status = map[string]HostState{
				"a": {Hostname: "a", Networking: []State{{Error: "no C2"}}, Processes: []State{{Error: "missing"}}},
				"b": {Hostname: "b", Networking: []State{{Success: "ok"}}, Files: []State{{Error: "missing"}, {Success: "ok"}}},
				"c": {Hostname: "c", Networking: []State{{Success: "ok"}}},
			}

			s.writeRunFinished(context.Background(), exp, time.Now().Add(-2*time.Second))

			c, err := store.NewConfig("experiment/exp")
			if err != nil {
				t.Fatalf("store.NewConfig(experiment/exp) error = %v", err)
			}

			if err := store.Get(c); err != nil {
				t.Fatalf("store.Get(experiment/exp) error = %v", err)
			}

			stored, err := types.DecodeExperimentFromConfig(*c)
			if err != nil {
				t.Fatalf("types.DecodeExperimentFromConfig(experiment/exp) error = %v", err)
			}

			written, _ := stored.Status.AppStatus()["soh"].(map[string]any)

			// the existing status is kept, and the app marked initialized
			gotKept := map[string]any{
				"initialized":   written["initialized"],
				"custom":        written["custom"],
				"packetCapture": written["packetCapture"],
			}
			wantKept := map[string]any{
				"initialized":   true,
				"custom":        "kept",
				"packetCapture": map[string]any{"hosts": []any{"10.0.0.1"}},
			}
			if diff := cmp.Diff(wantKept, gotKept); diff != "" {
				t.Errorf("writeRunFinished() soh status mismatch (-want +got):\n%s", diff)
			}

			history, _ := written["history"].([]any)
			if len(history) != len(tc.kept)+1 {
				t.Fatalf("writeRunFinished() history length = %d, want %d", len(history), len(tc.kept)+1)
			}

			var wantHistory []any
			if tc.kept != nil {
				wantHistory, _ = asStored(t, tc.kept).([]any)
			}

			if diff := cmp.Diff(wantHistory, history[:len(tc.kept)], cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("writeRunFinished() history before the new run mismatch (-want +got):\n%s", diff)
			}

			sum, err := Summarize(stored, nil, 10)
			if err != nil {
				t.Fatalf("Summarize(stored exp, nil, 10) error = %v", err)
			}

			if _, err := time.Parse(time.RFC3339, sum.LastRun); err != nil {
				t.Errorf("Summarize(stored exp, nil, 10).LastRun = %q, want an RFC 3339 time: %v", sum.LastRun, err)
			}

			// the duration is kept to the millisecond
			if ms := sum.LastRunDuration * 1000; ms < 2000 || math.Abs(ms-math.Round(ms)) > 1e-6 {
				t.Errorf("Summarize(stored exp, nil, 10).LastRunDuration = %vs, want at least 2s to the millisecond", sum.LastRunDuration)
			}

			if len(sum.History) == 0 {
				t.Fatal("Summarize(stored exp, nil, 10).History is empty, want the new run")
			}

			want := RunSummary{
				Time: sum.LastRun, Duration: sum.LastRunDuration,
				Total: 6, Failing: 3, HostsFailing: 2, HostsDown: 1,
			}
			if diff := cmp.Diff(want, sum.History[len(sum.History)-1]); diff != "" {
				t.Errorf("Summarize(stored exp, nil, 10) newest run mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// genSummaryRun draws the summary of a finished run.
func genSummaryRun() *rapid.Generator[RunSummary] {
	return rapid.Custom(func(t *rapid.T) RunSummary {
		return RunSummary{
			Time:         time.Unix(rapid.Int64Range(0, 1<<32).Draw(t, "time"), 0).UTC().Format(time.RFC3339),
			Duration:     float64(rapid.IntRange(0, 1e6).Draw(t, "ms")) / 1000,
			Total:        rapid.IntRange(0, 1000).Draw(t, "total"),
			Failing:      rapid.IntRange(0, 1000).Draw(t, "failing"),
			HostsFailing: rapid.IntRange(0, 100).Draw(t, "hosts failing"),
			HostsDown:    rapid.IntRange(0, 100).Draw(t, "hosts down"),
		}
	})
}

// The summary reads back the newest MaxRunHistory runs appended, oldest first,
// as they were recorded.
func TestRunHistoryProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		runs := rapid.SliceOfN(genSummaryRun(), 0, MaxRunHistory+5).Draw(t, "runs")

		var history any

		for _, run := range runs {
			appended, err := appendRunHistory(history, run)
			if err != nil {
				t.Fatalf("appendRunHistory(%v, %+v) error = %v", history, run, err)
			}

			history = asStored(t, appended)
		}

		sum, err := Summarize(summaryExperiment(map[string]any{"history": history}), nil, 0)
		if err != nil {
			t.Fatalf("Summarize(exp with %d runs) error = %v", len(runs), err)
		}

		want := runs[max(0, len(runs)-MaxRunHistory):]
		if diff := cmp.Diff(want, sum.History, cmpopts.EquateEmpty()); diff != "" {
			t.Fatalf("Summarize(exp with %d runs).History mismatch (-want +got):\n%s", len(runs), diff)
		}
	})
}

// genSummaryHosts draws the latest results of distinct hosts, with a few
// check times so failing checks share them.
func genSummaryHosts() *rapid.Generator[[]HostState] {
	state := rapid.Custom(func(t *rapid.T) State {
		st := State{Timestamp: rapid.SampledFrom([]string{
			"2026-09-28T14:00:00Z", "2026-09-28T14:01:00Z", "2026-09-28T14:02:00Z",
		}).Draw(t, "time")}

		if rapid.Bool().Draw(t, "fails") {
			st.Error = "failed"
		} else {
			st.Success = "ok"
		}

		return st
	})
	states := rapid.SliceOfN(state, 0, 2)

	host := rapid.Custom(func(t *rapid.T) HostState {
		return HostState{
			Hostname:     rapid.SampledFrom([]string{"hmi", "plc", "historian", "flushed", "spare"}).Draw(t, "host"),
			Networking:   states.Draw(t, "networking"),
			Reachability: states.Draw(t, "reachability"),
			Files:        states.Draw(t, "files"),
			Services:     states.Draw(t, "services"),
			Processes:    states.Draw(t, "processes"),
			Listeners:    states.Draw(t, "listeners"),
			CustomTests:  states.Draw(t, "custom tests"),
		}
	})

	return rapid.SliceOfNDistinct(host, 0, 5, func(h HostState) string { return h.Hostname })
}

// Summarize counts the checks of a run as the run's own summary does, lists
// the failing ones newest first, and caps the lists it gives without changing
// what they begin with.
func TestSummarizeProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		hosts := genSummaryHosts().Draw(t, "hosts")
		vmStates := rapid.MapOf(
			rapid.SampledFrom([]string{"hmi", "plc", "historian", "flushed", "late"}),
			rapid.SampledFrom([]string{"RUNNING", "PAUSED", "BUILDING"}),
		).Draw(t, "vm states")
		maxFailing := rapid.IntRange(0, 6).Draw(t, "max failing")

		exp := summaryExperiment(map[string]any{"hosts": asStored(t, hosts)})

		capped, err := Summarize(exp, vmStates, maxFailing)
		if err != nil {
			t.Fatalf("Summarize(exp, %v, %d) error = %v", vmStates, maxFailing, err)
		}

		all, err := Summarize(exp, vmStates, math.MaxInt)
		if err != nil {
			t.Fatalf("Summarize(exp, %v, all) error = %v", vmStates, err)
		}

		byName := make(map[string]HostState, len(hosts))
		for _, h := range hosts {
			byName[h.Hostname] = h
		}

		run := summarizeRun(byName, time.Now(), 0)
		if got, want := [3]int{all.Checks.Total, all.Checks.Failing, all.HostsWithErrors},
			[3]int{run.Total, run.Failing, run.HostsFailing}; got != want {
			t.Fatalf("Summarize(exp) total, failing, hosts failing = %v, want those of summarizeRun(%v) = %+v", got, hosts, run)
		}

		if all.Checks.Passing+all.Checks.Failing != all.Checks.Total || len(all.FailingChecks) != all.Checks.Failing {
			t.Fatalf("Summarize(exp) checks = %+v listing %d failing, want them to add up", all.Checks, len(all.FailingChecks))
		}

		for i := 1; i < len(all.FailingChecks); i++ {
			if a, b := all.FailingChecks[i-1], all.FailingChecks[i]; a.Time < b.Time || (a.Time == b.Time && a.Host > b.Host) {
				t.Fatalf("Summarize(exp).FailingChecks = %+v, %+v before %+v", all.FailingChecks, a, b)
			}
		}

		if len(capped.FailingChecks) != min(maxFailing, len(all.FailingChecks)) ||
			len(capped.DownVMs) != min(maxFailing, len(all.DownVMs)) {
			t.Fatalf("Summarize(exp, %v, %d) lists %d failing checks and %d down VMs, want at most %d of %d and %d",
				vmStates, maxFailing, len(capped.FailingChecks), len(capped.DownVMs), maxFailing, len(all.FailingChecks), len(all.DownVMs))
		}

		capped.FailingChecks = append(capped.FailingChecks, all.FailingChecks[len(capped.FailingChecks):]...)
		capped.DownVMs = append(capped.DownVMs, all.DownVMs[len(capped.DownVMs):]...)

		if diff := cmp.Diff(all, capped); diff != "" {
			t.Fatalf("Summarize(exp, %v, %d) uncapped mismatch (-all +capped):\n%s", vmStates, maxFailing, diff)
		}
	})
}

// The history keeps the newest MaxRunHistory runs of every host and the newest
// MaxScopedRunHistory runs of some hosts, in the order they were added, and
// the summary lists only the runs of every host.
func TestRunHistoryKeepsScopedRunsApartProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		runs := rapid.SliceOfN(genSummaryRun(), 0, MaxRunHistory+MaxScopedRunHistory+10).Draw(t, "runs")

		var history any

		for i := range runs {
			// a total of its own tells the run from the others
			runs[i].Total = i

			if rapid.Bool().Draw(t, "scoped") {
				runs[i].Scope = []string{"web"}
			}

			appended, err := appendRunHistory(history, runs[i])
			if err != nil {
				t.Fatalf("appendRunHistory(%v, %+v) error = %v", history, runs[i], err)
			}

			history = asStored(t, appended)
		}

		var full, scoped []RunSummary

		for _, run := range runs {
			if len(run.Scope) > 0 {
				scoped = append(scoped, run)
			} else {
				full = append(full, run)
			}
		}

		full, scoped = full[max(0, len(full)-MaxRunHistory):], scoped[max(0, len(scoped)-MaxScopedRunHistory):]

		var kept []RunSummary

		for _, run := range runs {
			if slices.ContainsFunc(full, func(r RunSummary) bool { return cmp.Equal(r, run) }) ||
				slices.ContainsFunc(scoped, func(r RunSummary) bool { return cmp.Equal(r, run) }) {
				kept = append(kept, run)
			}
		}

		var stored []RunSummary
		if err := mapstructure.Decode(history, &stored); err != nil {
			t.Fatalf("decoding the history %v: %v", history, err)
		}

		if len(stored) != len(full)+len(scoped) {
			t.Fatalf("history of %d runs keeps %d entries, want %d full and %d scoped", len(runs), len(stored), len(full), len(scoped))
		}

		if diff := cmp.Diff(kept, stored, cmpopts.EquateEmpty()); diff != "" {
			t.Fatalf("history of %d runs mismatch (-want +got):\n%s", len(runs), diff)
		}

		sum, err := Summarize(summaryExperiment(map[string]any{"history": history}), nil, 0)
		if err != nil {
			t.Fatalf("Summarize(exp with %d runs) error = %v", len(runs), err)
		}

		if diff := cmp.Diff(full, sum.History, cmpopts.EquateEmpty()); diff != "" {
			t.Fatalf("Summarize(exp with %d runs).History mismatch (-want +got):\n%s", len(runs), diff)
		}
	})
}

// The summary gives the stored progress of a run of the checks only while
// the run is in progress.
func TestSummarizeGivesTheProgressOfARun(t *testing.T) {
	t.Parallel()

	stored := map[string]any{"operation": "soh", "percent": 0.25, "phase": "reachability", "done": 0, "total": 3, "step": ""}

	for name, tc := range map[string]struct {
		running bool
		want    *app.RunProgress
	}{
		"a run in progress": {running: true, want: &app.RunProgress{Operation: "soh", Percent: 0.25, Phase: "reachability", Total: 3}},
		"no run":            {running: false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			exp := summaryExperiment(map[string]any{"progress": stored})
			exp.Status.SetAppRunning("soh", tc.running)

			sum, err := Summarize(exp, nil, 10)
			if err != nil {
				t.Fatalf("Summarize(%s) error = %v", name, err)
			}

			if diff := cmp.Diff(tc.want, sum.SOHProgress); diff != "" {
				t.Errorf("Summarize(%s).SOHProgress mismatch (-want +got):\n%s", name, diff)
			}
		})
	}
}
