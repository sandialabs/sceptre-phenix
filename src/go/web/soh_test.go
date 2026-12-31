package web

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/api/soh"
	"phenix/store"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util/freshness"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	"phenix/util/polltest"
	"phenix/web/cache"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// sohRole may get the experiments with names and list VMs, as the state of
// health of an experiment needs.
func sohRole(names ...string) rbac.Role {
	return combinedRole(testRole("experiments", "get", names...), testRole("vms", "list", "*", "*/*"))
}

func TestGetExperimentSoHNeedsExperimentGetAndVMsList(t *testing.T) {
	useTestStore(t) // holds no experiments

	tests := map[string]struct {
		role     rbac.Role
		wantCode int
	}{
		// allowed through to the lookup, which fails
		"experiment get and vms list": {
			role:     sohRole("test-experiment"),
			wantCode: http.StatusNotFound,
		},
		"other experiment": {
			role:     sohRole("other-experiment"),
			wantCode: http.StatusForbidden,
		},
		"experiment get only": {
			role:     testRole("experiments", "get", "test-experiment"),
			wantCode: http.StatusForbidden,
		},
		"vms list only": {
			role:     testRole("vms", "list", "*"),
			wantCode: http.StatusForbidden,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			server := serveAs(t, "alice", tc.role).URL

			resp := do(t, http.MethodGet, server+"/api/v1/experiments/test-experiment/soh", "")
			if resp.StatusCode != tc.wantCode {
				t.Errorf("GET /api/v1/experiments/test-experiment/soh = %d, want %d: %s", resp.StatusCode, tc.wantCode, readBody(t, resp))
			}
		})
	}
}

func sohSummaryExperiment(name string, running bool, apps ...string) store.Config {
	scenarioApps := make([]map[string]any, 0, len(apps))
	for _, a := range apps {
		scenarioApps = append(scenarioApps, map[string]any{"name": a})
	}

	status := map[string]any{}
	if running {
		status["startTime"] = "2026-09-28T14:00:00Z"
		status["apps"] = map[string]any{
			"soh": map[string]any{
				"initialized": true,
				"lastRun":     "2026-09-28T14:03:40Z",
				"hosts": []any{
					map[string]any{
						"hostname": "vm-a",
						"networking": []any{
							map[string]any{"timestamp": "2026-09-28T14:03:00Z", "error": "C2 not active"},
						},
					},
				},
			},
		}
	}

	return store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Experiment",
		Metadata: store.ConfigMetadata{Name: name, Annotations: map[string]string{"scenario": "scn"}},
		Spec: map[string]any{
			"experimentName": name,
			"topology": map[string]any{
				"nodes": []map[string]any{
					{
						"type":     "VirtualMachine",
						"general":  map[string]any{"hostname": "vm-a"},
						"hardware": map[string]any{"os_type": "linux"},
					},
					{
						"type":     "VirtualMachine",
						"general":  map[string]any{"hostname": "vm-b"},
						"hardware": map[string]any{"os_type": "linux"},
					},
				},
			},
			"scenario": map[string]any{"apps": scenarioApps},
		},
		Status: status,
	}
}

func getSohSummary(t *testing.T, role rbac.Role) (int, []soh.Summary) {
	t.Helper()

	resp := do(t, http.MethodGet, serveAs(t, "alice", role).URL+"/api/v1/soh", "")
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}

	var body struct {
		Experiments []soh.Summary `json:"experiments"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decoding GET /api/v1/soh: %v", err)
	}

	return resp.StatusCode, body.Experiments
}

func sohSummaryRole(getNames ...string) rbac.Role {
	return combinedRole(
		testRole("experiments", "list", "*"), testRole("experiments", "get", getNames...), testRole("vms", "list", "*"),
	)
}

// The summaries name down VMs, so a role that may not list VMs gets none.
func TestGetSoHSummaryNeedsVMsList(t *testing.T) {
	useTestStore(t, sohSummaryExperiment("zeta", true, "soh"))
	useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})

	role := combinedRole(testRole("experiments", "list", "*"), testRole("experiments", "get", "*"))
	if code, sums := getSohSummary(t, role); code != http.StatusForbidden || len(sums) != 0 {
		t.Errorf("GET /api/v1/soh without vms list = %d with %d summaries, want %d with none",
			code, len(sums), http.StatusForbidden)
	}
}

func TestGetSoHSummaryFiltersByExperimentGet(t *testing.T) {
	useTestStore(t,
		sohSummaryExperiment("zeta", true, "soh"),
		sohSummaryExperiment("alpha", false),
		sohSummaryExperiment("hidden", true, "soh"),
	)

	fake := useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})

	code, sums := getSohSummary(t, sohSummaryRole("zeta", "alpha"))
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/soh = %d, want %d", code, http.StatusOK)
	}

	// only the running experiment the caller may get is asked about
	if n := fake.stateReads.Load(); n != 1 {
		t.Errorf("GET /api/v1/soh read minimega VM states %d times, want 1", n)
	}

	want := []soh.Summary{
		{Name: "alpha", Scenario: "scn", Status: "stopped", VMs: soh.VMCounts{Total: 2}},
		{
			Name: "zeta", Scenario: "scn", Status: "started", Running: true,
			Configured: true, ExpStarted: true, SOHInitialized: true,
			VMs:     soh.VMCounts{Known: true, Total: 2, Running: 1, Failing: 1, NotDeploy: 1},
			DownVMs: []string{"vm-b"},
			Hosts:   1, HostsWithErrors: 1, Checks: soh.Tally{Total: 1, Failing: 1},
			LastRun: "2026-09-28T14:03:40Z",
			FailingChecks: []soh.FailingCheck{
				{Host: "vm-a", Check: "network", Error: "C2 not active", Time: "2026-09-28T14:03:00Z"},
			},
		},
	}

	opts := cmp.Options{cmpopts.EquateEmpty(), cmpopts.IgnoreFields(soh.Summary{}, "VMsObservedAt")}
	if diff := cmp.Diff(want, sums, opts); diff != "" {
		t.Errorf("GET /api/v1/soh mismatch (-want +got):\n%s", diff)
	}
}

func TestGetSoHSummaryReportsMinimegaErrors(t *testing.T) {
	useTestStore(t, sohSummaryExperiment("zeta", true, "soh"))
	useTestMM(t, &testMM{err: errors.New("minimega unreachable")})

	lastVMStates.forget("zeta")

	_, sums := getSohSummary(t, sohSummaryRole("*"))
	if len(sums) != 1 {
		t.Fatalf("GET /api/v1/soh with minimega failing = %+v, want one summary", sums)
	}

	if sums[0].VMs.Known {
		t.Errorf("GET /api/v1/soh with minimega failing VM counts = %+v, want unknown", sums[0].VMs)
	}

	if sums[0].VMsError == "" {
		t.Error("GET /api/v1/soh with minimega failing has no vms_error, want minimega's error")
	}
}

// A truncated reply or one host's error leaves a running experiment's VM counts
// unknown with the error, rather than counting only the VMs listed.
func TestGetSoHSummaryPartialMinimegaReplies(t *testing.T) {
	header := []string{"name", "state"}

	tests := map[string]struct {
		reply   []*minicli.Response
		wantErr string
	}{
		"truncated": {
			reply:   mmtest.Truncated(mmtest.Tabular("head", header, []string{"vm-a", "RUNNING"})),
			wantErr: "server disconnected",
		},
		"host error": {
			reply: []*minicli.Response{
				mmtest.Tabular("head", header, []string{"vm-a", "RUNNING"}),
				mmtest.Error("compute1", "namespace zeta not found"),
			},
			wantErr: "namespace zeta not found",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, sohSummaryExperiment("zeta", true, "soh"))
			useMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == "vm info summary" {
					return tc.reply
				}

				return nil
			})

			lastVMStates.forget("zeta")
			t.Cleanup(func() { lastVMStates.forget("zeta") })

			_, sums := getSohSummary(t, sohSummaryRole("*"))
			if len(sums) != 1 {
				t.Fatalf("GET /api/v1/soh = %+v, want one summary", sums)
			}

			if sums[0].VMs.Known {
				t.Errorf("GET /api/v1/soh VM counts = %+v, want unknown", sums[0].VMs)
			}

			if !strings.Contains(sums[0].VMsError, tc.wantErr) {
				t.Errorf("GET /api/v1/soh vms_error = %q, want one containing %q", sums[0].VMsError, tc.wantErr)
			}
		})
	}
}

// useLiveReadWait shortens how long the lists wait for minimega until the test
// ends, and waits for the reads still running then.
func useLiveReadWait(t *testing.T, wait time.Duration) {
	t.Helper()

	set := func(d time.Duration) {
		for _, l := range []interface{ setWait(time.Duration) }{sohStateReads, experimentVMReads} {
			l.setWait(d)
		}
	}

	set(wait)

	t.Cleanup(func() {
		set(liveReadWait)

		polltest.Until(t, "the reads of minimega end", func() bool {
			return sohStateReads.running() == 0 && experimentVMReads.running() == 0
		})
	})
}

// While minimega has not answered an experiment's VM states within the wait,
// the summary gives the states last read, marked stale, with when they were
// read; the read goes on, later summaries wait for it rather than ask again,
// and once it ends the next summary gives its fresh states.
func TestGetSoHSummaryGivesEarlierStatesWhileMinimegaIsSlow(t *testing.T) {
	useTestStore(t, sohSummaryExperiment("zeta", true, "soh"))

	// LIFO: the reads end before the fake goes
	fake := useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING", "vm-b": "RUNNING"}})
	useLiveReadWait(t, 50*time.Millisecond)

	lastVMStates.forget("zeta")
	t.Cleanup(func() { lastVMStates.forget("zeta") })

	// read once while minimega answers
	_, first := getSohSummary(t, sohSummaryRole("*"))
	if len(first) != 1 || first[0].VMsStale || !first[0].VMs.Known {
		t.Fatalf("GET /api/v1/soh with minimega answering = %+v, want fresh known VM counts", first)
	}

	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })

	t.Cleanup(release)

	fake.stateGate.Store(&gate)
	fake.stateReads.Store(0)

	for range 3 {
		start := time.Now()

		_, sums := getSohSummary(t, sohSummaryRole("*"))

		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("GET /api/v1/soh with minimega slow took %v, want about the wait", took)
		}

		if len(sums) != 1 {
			t.Fatalf("GET /api/v1/soh with minimega slow = %+v, want one summary", sums)
		}

		wantVMs := soh.VMCounts{Known: true, Total: 2, Running: 2, Failing: 1}
		if diff := cmp.Diff(wantVMs, sums[0].VMs); diff != "" {
			t.Errorf("GET /api/v1/soh with minimega slow VM counts mismatch (-want +got):\n%s", diff)
		}

		if !sums[0].VMsStale || sums[0].VMsObservedAt != first[0].VMsObservedAt {
			t.Errorf("GET /api/v1/soh with minimega slow = stale %t at %q, want stale at the first read's %q",
				sums[0].VMsStale, sums[0].VMsObservedAt, first[0].VMsObservedAt)
		}
	}

	resp := do(t, http.MethodGet, serveAs(t, "alice", sohSummaryRole("*")).URL+"/api/v1/soh", "")
	if got := resp.Header.Get("X-Phenix-Stale"); got != flagTrue {
		t.Errorf("GET /api/v1/soh with minimega slow X-Phenix-Stale = %q, want true", got)
	}

	if n := fake.stateReads.Load(); n != 1 {
		t.Errorf("4 GET /api/v1/soh with minimega slow read VM states %d times, want 1 read they all wait for", n)
	}

	release()

	polltest.Until(t, "the slow read ends", func() bool { return sohStateReads.running() == 0 })

	_, fresh := getSohSummary(t, sohSummaryRole("*"))
	if len(fresh) != 1 || fresh[0].VMsStale || fresh[0].VMsObservedAt == first[0].VMsObservedAt {
		t.Errorf("GET /api/v1/soh after the slow read = %+v, want fresh VM counts read after the first", fresh)
	}
}

// While minimega has not answered and nothing was read yet, a running
// experiment's VM counts are unknown, not zero.
func TestGetSoHSummaryUnknownWhileMinimegaIsSlowWithoutStates(t *testing.T) {
	useTestStore(t, sohSummaryExperiment("zeta", true, "soh"))

	// LIFO: the reads end before the fake goes
	fake := useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})
	useLiveReadWait(t, 50*time.Millisecond)

	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })

	t.Cleanup(release)

	fake.stateGate.Store(&gate)

	lastVMStates.forget("zeta")
	t.Cleanup(func() { lastVMStates.forget("zeta") })

	_, sums := getSohSummary(t, sohSummaryRole("*"))
	if len(sums) != 1 {
		t.Fatalf("GET /api/v1/soh with minimega slow = %+v, want one summary", sums)
	}

	if sums[0].VMs.Known {
		t.Errorf("GET /api/v1/soh with minimega slow and no states read VM counts = %+v, want unknown", sums[0].VMs)
	}

	if got := sums[0].VMsObservedAt; got != "" {
		t.Errorf("GET /api/v1/soh with minimega slow and no states read vms_observed_at = %q, want none", got)
	}
}

// A read of VM states that started before the experiment stopped does not keep
// its states once the stop forgot them.
func TestSohVMStatesDropsAReadFromBeforeAStop(t *testing.T) {
	fake := useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})
	useLiveReadWait(t, 10*time.Millisecond)

	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })

	t.Cleanup(release)

	fake.stateGate.Store(&gate)

	lastVMStates.forget("zeta")
	t.Cleanup(func() { lastVMStates.forget("zeta") })

	decode := func(running bool) types.Experiment {
		exp, err := types.DecodeExperimentFromConfig(sohSummaryExperiment("zeta", running, "soh"))
		if err != nil {
			t.Fatalf("types.DecodeExperimentFromConfig(zeta) error = %v", err)
		}

		return *exp
	}

	// the read waits for minimega, then the experiment stops
	if _, obs, err := sohVMStates(t.Context(), decode(true)); obs.Known || err != nil {
		t.Fatalf("sohVMStates(zeta) with minimega slow = %+v, %v; want unknown states", obs, err)
	}

	if _, _, err := sohVMStates(t.Context(), decode(false)); err != nil {
		t.Fatalf("sohVMStates(stopped zeta) error = %v", err)
	}

	release()
	polltest.Until(t, "the slow read ends", func() bool { return sohStateReads.running() == 0 })

	if read, ok := lastVMStates.load("zeta"); ok {
		t.Errorf("the VM states kept after the stop = %v, want none", read.states)
	}
}

// sohBrokenApp is the running experiment name whose soh app status is not an object, as no soh app writes it.
func sohBrokenApp(name string) store.Config {
	exp := sohSummaryExperiment(name, true, "soh")
	exp.Status["apps"] = map[string]any{"soh": "broken"}

	return exp
}

// sohUnencodable is the running experiment name whose soh result for vm-a holds a number JSON cannot.
func sohUnencodable(name string) store.Config {
	exp := sohSummaryExperiment(name, true, "soh")
	exp.Status["apps"] = map[string]any{"soh": map[string]any{"hosts": []any{map[string]any{
		"hostname":   "vm-a",
		"networking": []any{map[string]any{"metadata": map[string]any{"rtt": math.NaN()}}},
	}}}}

	return exp
}

// Both soh responses report a soh app that the scenario disables and that never ran.
func TestSoHReportsDisabledApp(t *testing.T) {
	exp := sohSummaryExperiment("exp", true, "soh")
	exp.Spec["scenario"] = map[string]any{"apps": []map[string]any{{"name": "soh", "disabled": true}}}
	exp.Status["apps"] = map[string]any{}

	useTestStore(t, exp)
	useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})

	resp := do(t, http.MethodGet, serveAs(t, "alice", sohRole("exp")).URL+"/api/v1/experiments/exp/soh", "")
	body := readBody(t, resp)

	var network soh.Network
	if err := json.Unmarshal([]byte(body), &network); err != nil {
		t.Fatalf("GET /api/v1/experiments/exp/soh = %d %s, not a network: %v", resp.StatusCode, body, err)
	}

	if !network.SOHDisabled || network.SOHInitialized || network.SOHRunning {
		t.Errorf("GET /api/v1/experiments/exp/soh soh_disabled, soh_initialized, soh_running = %t, %t, %t; want true, false, false",
			network.SOHDisabled, network.SOHInitialized, network.SOHRunning)
	}

	_, sums := getSohSummary(t, sohSummaryRole("*"))
	if len(sums) != 1 || !sums[0].SOHDisabled || sums[0].SOHInitialized {
		t.Errorf("GET /api/v1/soh = %+v, want one summary with soh_disabled and not soh_initialized", sums)
	}
}

// GET /experiments/{name}/soh answers the experiment's network, or a 500 for a status it cannot read.
func TestGetExperimentSoH(t *testing.T) {
	tests := map[string]struct {
		exp         store.Config
		wantCode    int
		wantStarted bool
		wantInit    bool
		wantNodes   []string // each node's label and status
		wantMessage string
	}{
		"running": {
			exp: sohSummaryExperiment("exp", true, "soh"), wantCode: http.StatusOK, wantStarted: true, wantInit: true,
			wantNodes: []string{"vm-a running"}, // minimega lacks vm-b, so it was not deployed
		},
		"stopped": {
			exp: sohSummaryExperiment("exp", false, "soh"), wantCode: http.StatusOK,
			wantNodes: []string{"vm-a notdeploy", "vm-b notdeploy"},
		},
		"an undecodable soh status": {
			exp: sohBrokenApp("exp"), wantCode: http.StatusInternalServerError,
			wantMessage: "unable to decode state of health details",
		},
		"a result JSON cannot hold": {
			exp: sohUnencodable("exp"), wantCode: http.StatusInternalServerError, wantMessage: "unsupported value: NaN",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			useTestStore(t, tc.exp)
			useTestMM(t, &testMM{
				vms:    mm.VMs{{Name: "vm-a", State: "RUNNING", Running: true}},
				states: map[string]string{"vm-a": "RUNNING"},
			})

			resp := do(t, http.MethodGet, serveAs(t, "alice", sohRole("exp")).URL+"/api/v1/experiments/exp/soh", "")
			body := readBody(t, resp)

			if resp.StatusCode != tc.wantCode {
				t.Fatalf("GET /api/v1/experiments/exp/soh = %d, want %d: %s", resp.StatusCode, tc.wantCode, body)
			}

			if tc.wantCode != http.StatusOK {
				if got := errorMessage(t, resp.StatusCode, body); !strings.Contains(got, tc.wantMessage) {
					t.Errorf("GET /api/v1/experiments/exp/soh message = %q, want it to contain %q", got, tc.wantMessage)
				}

				return
			}

			if got := resp.Header.Get("Content-Type"); got != mimeJSON {
				t.Errorf("GET /api/v1/experiments/exp/soh Content-Type = %q, want %q", got, mimeJSON)
			}

			var network soh.Network
			if err := json.Unmarshal([]byte(body), &network); err != nil {
				t.Fatalf("GET /api/v1/experiments/exp/soh = %s, not a network: %v", body, err)
			}

			if network.ExpStarted != tc.wantStarted || network.SOHInitialized != tc.wantInit {
				t.Errorf("GET /api/v1/experiments/exp/soh started, soh_initialized = %t, %t; want %t, %t",
					network.ExpStarted, network.SOHInitialized, tc.wantStarted, tc.wantInit)
			}

			var nodes []string
			for _, n := range network.Nodes {
				nodes = append(nodes, n.Label+" "+n.Status)
			}

			if diff := cmp.Diff(tc.wantNodes, nodes); diff != "" {
				t.Errorf("GET /api/v1/experiments/exp/soh nodes mismatch (-want +got):\n%s", diff)
			}

			if network.Nodes == nil || network.Edges == nil || network.Hosts == nil || network.HostFlows == nil {
				t.Errorf("GET /api/v1/experiments/exp/soh = %s, want lists, not null", body)
			}
		})
	}
}

// The summary of an experiment whose soh status cannot be read carries the error beside the others' summaries.
func TestGetSoHSummaryReportsSummaryErrors(t *testing.T) {
	useTestStore(t, sohBrokenApp("broken"), sohSummaryExperiment("fine", false))
	useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})

	t.Cleanup(func() { lastVMStates.forget("broken") })

	code, sums := getSohSummary(t, sohSummaryRole("*"))
	if code != http.StatusOK || len(sums) != 2 {
		t.Fatalf("GET /api/v1/soh = %d %+v, want %d and two summaries", code, sums, http.StatusOK)
	}

	if got := sums[0]; got.Name != "broken" || !strings.Contains(got.Error, "unexpected type string") {
		t.Errorf("GET /api/v1/soh first summary = %s with error %q, want broken with the soh status's", got.Name, got.Error)
	}

	if got := sums[1]; got.Name != "fine" || got.Error != "" {
		t.Errorf("GET /api/v1/soh second summary = %s with error %q, want fine with none", got.Name, got.Error)
	}
}

// A store that holds an undecodable experiment still gives the summaries of the others, and logs the error.
func TestGetSoHSummaryServesWhatTheStoreDecodes(t *testing.T) {
	useTestStore(t, sohSummaryExperiment("fine", false))

	server := serveAs(t, "alice", sohSummaryRole("*")).URL

	s, _ := store.DefaultStore.(*testStore)
	store.DefaultStore = undecodableStore{testStore: s} //nolint:reassign // useTestStore restores it

	records := captureRecords(t)

	resp := do(t, http.MethodGet, server+"/api/v1/soh", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/soh with an undecodable experiment = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body struct {
		Experiments []soh.Summary `json:"experiments"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decoding GET /api/v1/soh: %v", err)
	}

	sums := body.Experiments

	names := make([]string, 0, len(sums))
	for _, sum := range sums {
		names = append(names, sum.Name)
	}

	if diff := cmp.Diff([]string{"fine"}, names); diff != "" {
		t.Errorf("GET /api/v1/soh with an undecodable experiment summaries mismatch (-want +got):\n%s", diff)
	}

	if !slices.ContainsFunc(records(), func(r string) bool { return strings.Contains(r, `"msg":"getting experiments"`) }) {
		t.Error("GET /api/v1/soh with an undecodable experiment logged no error getting experiments")
	}
}

// A summary whose client leaves while its minimega read waits for the shared connection gives the read up and
// writes nothing.
func TestGetSoHSummaryGivesUpWhenTheClientLeaves(t *testing.T) {
	useTestStore(t, sohSummaryExperiment("exp", true, "soh"))

	received := holdMinimega(t)

	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), middleware.ContextKeyRole, sohSummaryRole("*")))

	var (
		rec  = httptest.NewRecorder()
		done = make(chan struct{})
	)

	go func() {
		defer close(done)

		weberror.ErrorHandler(GetSoHSummary).ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/soh", nil))
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("GET /soh kept waiting for minimega after its client left")
	}

	if rec.Body.Len() != 0 {
		t.Errorf("GET /soh wrote %q (status %d) to a client that left, want nothing", rec.Body.String(), rec.Code)
	}

	if got := besidesHolds(mmtest.Bases(received())); len(got) != 0 {
		t.Errorf("GET /soh sent minimega %q besides the holds, want nothing", got)
	}
}

// sohVMStates asks minimega nothing about an experiment that is stopped or a dry run, and forgets its last states.
func TestSohVMStatesOfExperimentsNotRunning(t *testing.T) {
	tests := map[string]string{"stopped": "", "dry run": "2026-09-28T14:00:00Z-DRYRUN"}

	for name, started := range tests {
		t.Run(name, func(t *testing.T) {
			config := sohSummaryExperiment("soh-not-running", started != "")
			if started != "" {
				config.Status["startTime"] = started
			}

			exp, err := types.DecodeExperimentFromConfig(config)
			if err != nil {
				t.Fatalf("types.DecodeExperimentFromConfig(%s) error = %v", name, err)
			}

			fake := useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})

			lastVMStates.store("soh-not-running", lastVMStates.generation("soh-not-running"),
				vmStatesRead{states: map[string]string{"vm-a": "RUNNING"}, at: time.Now()})
			t.Cleanup(func() { lastVMStates.forget("soh-not-running") })

			states, obs, err := sohVMStates(t.Context(), *exp)
			if states != nil || obs != freshness.Unobserved() || err != nil {
				t.Errorf("sohVMStates(%s) = %v, %+v, %v; want nil, unobserved, nil", name, states, obs, err)
			}

			if _, ok := lastVMStates.load("soh-not-running"); ok {
				t.Errorf("sohVMStates(%s) kept the experiment's last VM states, want them forgotten", name)
			}

			if n := fake.stateReads.Load(); n != 0 {
				t.Errorf("sohVMStates(%s) read minimega VM states %d times, want none", name, n)
			}
		})
	}
}

// A summary JSON cannot hold, as of a start whose progress is not a number, answers 500 and is logged.
func TestGetSoHSummaryCannotEncode(t *testing.T) {
	useTestStore(t, sohSummaryExperiment("starting", false, "soh"))
	useTestMM(t, &testMM{})

	if err := cache.LockExperimentForStarting("starting"); err != nil {
		t.Fatalf("cache.LockExperimentForStarting(starting) error = %v", err)
	}

	useLiveProgress(t, "starting", ifaces.OperationProgress{Operation: "start", Percent: math.NaN(), Phase: "prepare"})

	t.Cleanup(func() { cache.UnlockExperiment("starting") })

	records := captureRecords(t)

	code, _ := getSohSummary(t, sohSummaryRole("*"))
	if code != http.StatusInternalServerError {
		t.Errorf("GET /api/v1/soh with a start at NaN%% = %d, want %d", code, http.StatusInternalServerError)
	}

	if !slices.ContainsFunc(records(), func(r string) bool {
		return strings.Contains(r, `"msg":"marshaling state of health summary"`)
	}) {
		t.Error("GET /api/v1/soh with a summary JSON cannot hold logged no marshaling error")
	}
}

// The VM list and the VM detail of an experiment's state of health need experiments get on the experiment. The list
// also needs vms list, and the detail vms get on the VM.
func TestGetExperimentSoHVMsPermissions(t *testing.T) {
	useTestStore(t) // holds no experiments

	const exp, vm = "test-experiment", "test-experiment/vm-a"

	expGet := testRole("experiments", "get", exp)

	tests := map[string]struct {
		role             rbac.Role
		wantList, wantVM int
	}{
		// allowed through to the lookup, which fails
		"experiment get and vms list": {sohRole(exp), http.StatusNotFound, http.StatusForbidden},
		"experiment get and vms get on the VM": {
			combinedRole(expGet, testRole("vms", "get", vm)), http.StatusForbidden, http.StatusNotFound,
		},
		"experiment get and vms get on another VM": {
			combinedRole(expGet, testRole("vms", "get", exp+"/vm-b")), http.StatusForbidden, http.StatusForbidden,
		},
		"other experiment":    {sohRole("other-experiment"), http.StatusForbidden, http.StatusForbidden},
		"experiment get only": {expGet, http.StatusForbidden, http.StatusForbidden},
		"vms list only":       {testRole("vms", "list", "*"), http.StatusForbidden, http.StatusForbidden},
		"vms get only":        {testRole("vms", "get", vm), http.StatusForbidden, http.StatusForbidden},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			server := serveAs(t, "alice", tc.role).URL

			for path, want := range map[string]int{"/soh/vms": tc.wantList, "/soh/vms/vm-a": tc.wantVM} {
				url := server + "/api/v1/experiments/" + exp + path

				if resp := do(t, http.MethodGet, url, ""); resp.StatusCode != want {
					t.Errorf("GET %s = %d, want %d: %s", url, resp.StatusCode, want, readBody(t, resp))
				}
			}
		})
	}
}

// GET /experiments/{name}/soh/vms leaves out the VMs that the role may not list.
func TestGetExperimentSoHVMsListsAllowedVMs(t *testing.T) {
	useTestStore(t, sohVMsExperiment("eta"))
	useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})

	lastVMStates.forget("eta")

	role := combinedRole(testRole("experiments", "get", "eta"), testRole("vms", "list", "eta/vm-b", "other/vm-a"))
	resp := do(t, http.MethodGet, serveAs(t, "alice", role).URL+"/api/v1/experiments/eta/soh/vms", "")

	var got soh.VMList
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/experiments/eta/soh/vms = %d (%v), want 200 with the VMs", resp.StatusCode, err)
	}

	if len(got.Vms) != 1 || got.Vms[0].Name != "vm-b" {
		t.Errorf("GET /api/v1/experiments/eta/soh/vms of a role that may list only vm-b = %+v, want vm-b", got.Vms)
	}
}

// sohVMsExperiment is the running experiment name of sohSummaryExperiment, whose soh app has metadata, which the soh
// app needs to check a VM.
func sohVMsExperiment(name string) store.Config {
	c := sohSummaryExperiment(name, true)
	c.Spec["scenario"] = map[string]any{"apps": []map[string]any{{"name": "soh", "metadata": map[string]any{}}}}

	return c
}

// GET /experiments/{name}/soh/vms lists each VM of the experiment with its state, whether the soh app checks it, and
// the tally of its latest results, and when minimega was read.
func TestGetExperimentSoHVMs(t *testing.T) {
	useTestStore(t, sohVMsExperiment("zeta"))
	useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})

	lastVMStates.forget("zeta")

	resp := do(t, http.MethodGet, serveAs(t, "alice", sohRole("zeta")).URL+"/api/v1/experiments/zeta/soh/vms", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/experiments/zeta/soh/vms = %d, want 200: %s", resp.StatusCode, readBody(t, resp))
	}

	if resp.Header.Get(freshness.HeaderObservedAt) == "" {
		t.Errorf("GET /api/v1/experiments/zeta/soh/vms has no %s header, want when minimega was read", freshness.HeaderObservedAt)
	}

	var got soh.VMList
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decoding GET /api/v1/experiments/zeta/soh/vms: %v", err)
	}

	if _, err := time.Parse(time.RFC3339, got.VMsObservedAt); err != nil {
		t.Errorf("GET /api/v1/experiments/zeta/soh/vms vms_observed_at = %q, want an RFC 3339 time", got.VMsObservedAt)
	}

	got.VMsObservedAt = ""

	want := soh.VMList{Vms: []soh.VMRow{
		{
			Name: "vm-a", State: "running", Checked: true, Checks: soh.Tally{Total: 1, Failing: 1},
			FailingKinds: []string{"network"}, LastChecked: "2026-09-28T14:03:00Z",
		},
		{Name: "vm-b", State: "notdeploy", Checked: true, FailingKinds: []string{}},
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("GET /api/v1/experiments/zeta/soh/vms mismatch (-want +got):\n%s", diff)
	}
}

// While minimega fails or is slow, GET /experiments/{name}/soh/vms says so beside the VM states: its error with states
// that are unknown, or the states last read, marked stale.
func TestGetExperimentSoHVMsMinimegaProblems(t *testing.T) {
	useTestStore(t, sohVMsExperiment("zeta"))
	useTestMM(t, &testMM{states: map[string]string{"vm-a": "RUNNING"}})

	lastVMStates.forget("zeta")
	t.Cleanup(func() { lastVMStates.forget("zeta") })

	get := func() soh.VMList {
		t.Helper()

		resp := do(t, http.MethodGet, serveAs(t, "alice", sohRole("zeta")).URL+"/api/v1/experiments/zeta/soh/vms", "")

		var list soh.VMList
		if err := json.NewDecoder(resp.Body).Decode(&list); err != nil || len(list.Vms) == 0 {
			t.Fatalf("GET /api/v1/experiments/zeta/soh/vms = %d %+v (%v), want the VMs", resp.StatusCode, list, err)
		}

		return list
	}

	first := get()

	useTestMM(t, &testMM{err: errors.New("minimega unreachable")})

	if got := get(); !strings.Contains(got.VMsError, "minimega unreachable") || got.Vms[0].State != "unknown" {
		t.Errorf("GET /api/v1/experiments/zeta/soh/vms with minimega failing = %+v, want its error and unknown states", got)
	}

	// LIFO: the reads end before the fake goes
	fake := useTestMM(t, &testMM{states: map[string]string{"vm-a": "PAUSED"}})
	useLiveReadWait(t, 50*time.Millisecond)

	gate := make(chan struct{})
	fake.stateGate.Store(&gate)

	t.Cleanup(func() { close(gate) })

	if got := get(); !got.VMsStale || got.VMsObservedAt != first.VMsObservedAt || got.Vms[0].State != "running" {
		t.Errorf("GET /api/v1/experiments/zeta/soh/vms with minimega slow = %+v, want the states of %s, stale",
			got, first.VMsObservedAt)
	}
}

// GET /experiments/{name}/soh/vms/{vm} gives the VM, the checks the soh app configures for it and its latest results,
// and 404 for a VM that is not in the experiment.
func TestGetExperimentSoHVM(t *testing.T) {
	useTestStore(t, sohVMsExperiment("zeta"))
	useTestMM(t, &testMM{vms: mm.VMs{{Name: "vm-a", Host: "node1", State: "RUNNING", Running: true}}})

	role := combinedRole(testRole("experiments", "get", "zeta"), testRole("vms", "get", "zeta/*"))
	server := serveAs(t, "alice", role).URL

	resp := do(t, http.MethodGet, server+"/api/v1/experiments/zeta/soh/vms/vm-a", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/experiments/zeta/soh/vms/vm-a = %d, want 200: %s", resp.StatusCode, readBody(t, resp))
	}

	var got soh.VMDetail
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decoding GET /api/v1/experiments/zeta/soh/vms/vm-a: %v", err)
	}

	if got.Name != "vm-a" || got.State != "running" || got.Host != "node1" || !got.Configured.Checked ||
		got.Results == nil || !got.Results.Errors || got.LastRun != "2026-09-28T14:03:40Z" {
		t.Errorf("GET /api/v1/experiments/zeta/soh/vms/vm-a = %+v, want running vm-a on node1, checked, with its failing results", got)
	}

	resp = do(t, http.MethodGet, server+"/api/v1/experiments/zeta/soh/vms/none", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /api/v1/experiments/zeta/soh/vms/none = %d, want 404: %s", resp.StatusCode, readBody(t, resp))
	}
}
