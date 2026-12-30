package soh

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"phenix/app"
	"phenix/store"
	"phenix/types"
	v1 "phenix/types/version/v1"
)

// progressRecorder is a reporter of the phases, with a clock that only moves
// when the test moves it, and the reports it sent and stored.
type progressRecorder struct {
	r      *progressReporter
	clock  time.Time
	sent   []app.RunProgress
	stored []app.RunProgress
}

func newProgressRecorder(phases ...string) *progressRecorder {
	rec := &progressRecorder{clock: time.Unix(0, 0)}

	rec.r = newProgressReporter(
		func(p app.RunProgress) { rec.sent = append(rec.sent, p) },
		func(p app.RunProgress) { rec.stored = append(rec.stored, p) },
		phases, []string{"web"},
	)
	rec.r.now = func() time.Time { return rec.clock }

	return rec
}

// The percent of a report counts the phases before it and the share of the
// work of its phase done; a phase change and the end are always sent, and the
// other reports of a phase at most every minGap.
func TestProgressReporter(t *testing.T) {
	t.Parallel()

	report := func(percent float64, phase string, done, total int) app.RunProgress {
		return app.RunProgress{Operation: operationSOH, Percent: percent, Phase: phase, Done: done, Total: total, Hosts: []string{"web"}}
	}

	tests := []struct {
		name       string
		steps      func(rec *progressRecorder)
		wantSent   []app.RunProgress
		wantStored []app.RunProgress
	}{
		{
			name: "phases and the end",
			steps: func(rec *progressRecorder) {
				rec.r.begin(phaseFiles, 0)
				rec.r.begin(phaseCPULoad, 4)
				rec.r.finish()
			},
			wantSent: []app.RunProgress{
				report(0, phaseFiles, 0, 0), report(0.5, phaseCPULoad, 0, 4), report(1, phaseDone, 0, 0),
			},
			wantStored: []app.RunProgress{report(0, phaseFiles, 0, 0), report(0.5, phaseCPULoad, 0, 4)},
		},
		{
			name: "throttled in a phase",
			steps: func(rec *progressRecorder) {
				rec.r.begin(phaseFiles, 0)
				rec.r.started()
				rec.r.started()
				rec.clock = rec.clock.Add(progressMinGap)
				rec.r.add(1)
				rec.r.add(1)
			},
			wantSent:   []app.RunProgress{report(0, phaseFiles, 0, 0), report(0.25, phaseFiles, 1, 2)},
			wantStored: []app.RunProgress{report(0, phaseFiles, 0, 0)},
		},
		{
			name: "a total that grows keeps the percent",
			steps: func(rec *progressRecorder) {
				rec.r.begin(phaseFiles, 0)
				rec.r.started()
				rec.clock = rec.clock.Add(progressMinGap)
				rec.r.add(1)
				rec.clock = rec.clock.Add(progressMinGap)
				rec.r.started()
				rec.clock = rec.clock.Add(progressMinGap)
				rec.r.started()
			},
			wantSent: []app.RunProgress{
				report(0, phaseFiles, 0, 0), report(0.5, phaseFiles, 1, 1), report(0.5, phaseFiles, 1, 2),
				report(0.5, phaseFiles, 1, 3),
			},
			wantStored: []app.RunProgress{report(0, phaseFiles, 0, 0)},
		},
		{
			name: "done stops at the total",
			steps: func(rec *progressRecorder) {
				rec.r.begin(phaseCPULoad, 1)
				rec.clock = rec.clock.Add(progressMinGap)
				rec.r.add(3)
			},
			wantSent:   []app.RunProgress{report(0.5, phaseCPULoad, 0, 1), report(1, phaseCPULoad, 1, 1)},
			wantStored: []app.RunProgress{report(0.5, phaseCPULoad, 0, 1)},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := newProgressRecorder(phaseFiles, phaseCPULoad)
			tc.steps(rec)

			if diff := cmp.Diff(tc.wantSent, rec.sent); diff != "" {
				t.Errorf("reports sent mismatch (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(tc.wantStored, rec.stored); diff != "" {
				t.Errorf("reports stored mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A nil reporter does nothing and reports no run.
func TestProgressReporterNil(t *testing.T) {
	t.Parallel()

	var r *progressReporter

	r.begin(phaseFiles, 1)
	r.started()
	r.add(1)
	r.finish()

	if r.isFinished() {
		t.Error("nil reporter isFinished() = true, want false")
	}

	if diff := cmp.Diff(app.RunProgress{}, r.snapshot()); diff != "" {
		t.Errorf("nil reporter snapshot() mismatch (-want +got):\n%s", diff)
	}
}

// Over any sequence of calls, each report sent has a percent in [0,1] that is
// not below the percent of the report before it, and done never passes total.
func TestProgressReporterProperties(t *testing.T) {
	t.Parallel()

	phases := []string{phaseNetworkConfig, phaseReachability, phaseFiles, phaseCPULoad, phaseFlows}

	rapid.Check(t, func(t *rapid.T) {
		rec := newProgressRecorder(rapid.SliceOfNDistinct(rapid.SampledFrom(phases), 0, len(phases), rapid.ID[string]).
			Draw(t, "phases")...)

		for range rapid.IntRange(0, 50).Draw(t, "calls") {
			switch rapid.IntRange(0, 4).Draw(t, "call") {
			case 0:
				rec.r.begin(rapid.SampledFrom(phases).Draw(t, "phase"), rapid.IntRange(0, 5).Draw(t, "total"))
			case 1:
				rec.r.started()
			case 2:
				rec.r.add(rapid.IntRange(0, 3).Draw(t, "n"))
			case 3:
				rec.clock = rec.clock.Add(time.Duration(rapid.IntRange(0, 500).Draw(t, "ms")) * time.Millisecond)
			case 4:
				rec.r.finish()
			}
		}

		last := 0.0

		for i, p := range rec.sent {
			if p.Percent < last || p.Percent < 0 || p.Percent > 1 {
				t.Fatalf("report %d percent = %v after %v, want in [%v,1]", i, p.Percent, last, last)
			}

			if p.Done > p.Total {
				t.Fatalf("report %d done, total = %d, %d; want done <= total", i, p.Done, p.Total)
			}

			last = p.Percent
		}
	})
}

// storedProgressPhase is the phase of the progress that the store holds for
// experiment exp, or "" for none. It reads the store without failing the test,
// for a fake minimega to call while a run waits for it.
func storedProgressPhase() (string, bool) {
	c, err := store.NewConfig("experiment/exp")
	if err != nil || store.Get(c) != nil {
		return "", false
	}

	exp, err := types.DecodeExperimentFromConfig(*c)
	if err != nil {
		return "", false
	}

	status, _ := exp.Status.AppStatus()["soh"].(map[string]any)
	p, ok := status[statusProgress].(map[string]any)

	if !ok {
		return "", false
	}

	phase, _ := p["phase"].(string)

	return phase, true
}

// counts are the done and total of a progress report.
type counts struct{ Done, Total int }

// progressRun runs the checks of exp with ctx and returns every progress
// report of the run, unthrottled, and its error.
func progressRun(ctx context.Context, exp *types.Experiment) ([]app.RunProgress, error) {
	var (
		mu      sync.Mutex
		reports []app.RunProgress
	)

	ctx = app.SetContextProgress(ctx, func(p app.RunProgress) {
		mu.Lock()
		defer mu.Unlock()

		reports = append(reports, p)
	})

	err := newSOH(withRetryDelay(time.Millisecond), withProgressGap(0)).Running(ctx, exp)

	mu.Lock()
	defer mu.Unlock()

	return reports, err
}

// progressExperiment is experiment exp with the VM web, whose files and
// services the soh app checks.
func progressExperiment(t *testing.T) *types.Experiment {
	t.Helper()

	return sohExperiment(t, map[string]any{
		"hostFiles":    map[string]any{"web": []any{"/etc/motd"}},
		"hostServices": map[string]any{"web": []any{"sshd", "cron"}},
	}, []*v1.Node{sohNode("web", "linux", sohIface("eth0", "A", "static", "10.0.0.1", "10.0.0.254"))})
}

// A run reports each enabled phase in order, then done, with done never past
// total and a percent that never falls. It stores the report of the phase that
// runs, and removes it at the end.
func TestRunChecksReportsProgress(t *testing.T) { //nolint:paralleltest // replaces package globals
	exp := progressExperiment(t)

	var (
		mu          sync.Mutex
		storedPhase string
	)

	answer := answerFrom(map[string]string{
		"exp/web: ip addr":                      "inet 10.0.0.1/24",
		"exp/web: ip route":                     "default via 10.0.0.254",
		"exp/web: ping -c 1 10.0.0.254":         "1 received",
		"exp/web: systemctl is-active -- sshd":  "active",
		"exp/web: systemctl is-active -- cron":  "active",
		"exp/web: cat /proc/loadavg":            "0.25 0.30 0.35 1/200 4242",
		"exp/web: stat -c present -- /etc/motd": "present",
	})

	useSOHMM(t, func(c c2Call) (string, error) {
		if c.Command == "stat -c present -- /etc/motd" {
			mu.Lock()
			storedPhase, _ = storedProgressPhase()
			mu.Unlock()
		}

		return answer(c)
	})

	reports, err := progressRun(t.Context(), exp)
	if err != nil {
		t.Fatalf("Running(exp) error = %v", err)
	}

	var phases []string

	last := 0.0
	starts := make(map[string]float64) // the percent of the first report of each phase
	ends := make(map[string]counts)    // the last report of each phase

	for i, p := range reports {
		if p.Operation != operationSOH || p.Done > p.Total || p.Percent < last || p.Percent > 1 {
			t.Errorf("report %d = %+v after percent %v, want operation soh, done <= total, percent in [%v,1]", i, p, last, last)
		}

		last = p.Percent
		ends[p.Phase] = counts{Done: p.Done, Total: p.Total}

		if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
			phases = append(phases, p.Phase)
			starts[p.Phase] = p.Percent
		}
	}

	want := []string{
		phaseNetworkConfig, phaseReachability, phaseFiles, phaseFilesAbsent, phaseServices, phaseProcesses,
		phasePorts, phaseDocker, phaseCustom, phaseCPULoad, phaseFlows, phaseDone,
	}
	if diff := cmp.Diff(want, phases); diff != "" {
		t.Errorf("Running(exp) reported phases mismatch (-want +got):\n%s", diff)
	}

	// each phase before done has the same share of the bar
	for i, phase := range want {
		if share := float64(i) / float64(len(want)-1); starts[phase] != share {
			t.Errorf("Running(exp) first %s report percent = %v, want %v", phase, starts[phase], share)
		}
	}

	// the ip addr and ip route of web, then its gateway ping; one stat; two systemctl; one loadavg; one flow step
	wantEnds := map[string]counts{
		phaseNetworkConfig: {3, 3}, phaseFiles: {1, 1}, phaseServices: {2, 2}, phaseCPULoad: {1, 1}, phaseFlows: {1, 1},
	}
	for phase, want := range wantEnds {
		if got := ends[phase]; got != want {
			t.Errorf("Running(exp) last %s report done, total = %d, %d; want %d, %d", phase, got.Done, got.Total, want.Done, want.Total)
		}
	}

	if end := reports[len(reports)-1]; end.Percent != 1 {
		t.Errorf("Running(exp) last report = %+v, want percent 1", end)
	}

	mu.Lock()
	defer mu.Unlock()

	if storedPhase != phaseFiles {
		t.Errorf("stored progress phase during the file check = %q, want %q", storedPhase, phaseFiles)
	}

	if phase, ok := storedProgressPhase(); ok {
		t.Errorf("stored progress after the run = phase %q, want none", phase)
	}
}

// The network-config phase counts each DHCP address that it waits for, done
// when minimega gives the address or when the wait ends without it.
func TestRunChecksCountsTheDHCPWait(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name    string
		readErr error // of each minimega read of the addresses
	}{
		{name: "an address that DHCP gives"},
		{name: "an address that minimega cannot read", readErr: errors.New("minimega is busy")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			exp := sohExperiment(t, map[string]any{"c2Timeout": "50ms"}, []*v1.Node{
				sohNode("win", "windows", sohIface("eth0", "A", "dhcp", "", "")),
			})

			useSOHMM(t, answerFrom(nil), []string{"10.0.0.2"}).err = tc.readErr

			ctx := app.SetContextMetadata(t.Context(), map[string]any{"checks": []string{phaseNetworkConfig}})

			reports, _ := progressRun(ctx, exp)

			var got counts

			for _, p := range reports {
				if p.Phase == phaseNetworkConfig {
					got = counts{Done: p.Done, Total: p.Total}
				}
			}

			if want := (counts{Done: 1, Total: 1}); got != want {
				t.Errorf("Running(exp) last network-config report done, total = %d, %d; want %d, %d",
					got.Done, got.Total, want.Done, want.Total)
			}
		})
	}
}

// A run whose context ends reports no done and removes its stored progress.
func TestRunChecksClearsProgressWhenTheContextEnds(t *testing.T) { //nolint:paralleltest // replaces package globals
	exp := progressExperiment(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	answer := answerFrom(map[string]string{
		"exp/web: ip addr":              "inet 10.0.0.1/24",
		"exp/web: ip route":             "default via 10.0.0.254",
		"exp/web: ping -c 1 10.0.0.254": "1 received",
	})

	useSOHMM(t, func(c c2Call) (string, error) {
		if c.Command == "stat -c present -- /etc/motd" {
			cancel()

			return "present", nil
		}

		return answer(c)
	})

	reports, err := progressRun(ctx, exp)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Running(exp) with its context ended error = %v, want %v", err, context.Canceled)
	}

	for _, p := range reports {
		if p.Phase == phaseDone {
			t.Errorf("Running(exp) with its context ended reported %+v, want no done", p)
		}
	}

	if phase, ok := storedProgressPhase(); ok {
		t.Errorf("stored progress after the canceled run = phase %q, want none", phase)
	}
}
