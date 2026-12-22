package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	"phenix/util/mm"
	"phenix/util/shell"
)

type runtimeMM struct {
	mm.MM

	hosts mm.Hosts
	vms   mm.VMs
}

func (m runtimeMM) GetClusterHosts(bool, bool) (mm.Hosts, error) {
	return m.hosts, nil
}

func (m runtimeMM) GetVMInfo(...mm.Option) mm.VMs {
	return m.vms
}

func TestPopulateRuntimeIncludesVMTapsInExperimentJSON(t *testing.T) {
	originalMM := mm.DefaultMM
	t.Cleanup(func() { mm.DefaultMM = originalMM }) //nolint:reassign // restore test double

	hosts := mm.Hosts{{Name: "compute-0"}}
	vms := mm.VMs{{
		Name: "router",
		Host: "compute-0",
		Taps: []string{"mega_tap101", "mega_tap102"},
	}}
	mm.DefaultMM = runtimeMM{hosts: hosts, vms: vms} //nolint:reassign // install test double

	exp := types.NewExperiment(store.ConfigMetadata{Name: "tap-test"})
	exp.Spec.SetExperimentName("tap-test")

	if err := PopulateRuntime(t.Context(), exp); err != nil {
		t.Fatalf("populating experiment runtime details: %v", err)
	}

	if len(exp.Hosts) != 1 || exp.Hosts[0].Name != hosts[0].Name {
		t.Fatalf("unexpected runtime hosts: %#v", exp.Hosts)
	}

	if len(exp.VMs) != 1 || exp.VMs[0].Name != vms[0].Name {
		t.Fatalf("unexpected runtime VMs: %#v", exp.VMs)
	}

	data, err := json.Marshal(exp)
	if err != nil {
		t.Fatalf("marshaling experiment: %v", err)
	}

	var payload struct {
		VMs []struct {
			Taps []string `json:"taps"`
		} `json:"vms"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshaling experiment JSON: %v", err)
	}

	if len(payload.VMs) != 1 || len(payload.VMs[0].Taps) != 2 {
		t.Fatalf("VM taps missing from experiment JSON: %s", data)
	}
}

// answerShell runs every command as one that answers out. Only the commands exist, or every one when there are none.
type answerShell struct {
	shell.Shell

	commands []string
	out      string
}

func (s answerShell) CommandExists(name string) bool {
	return s.commands == nil || slices.Contains(s.commands, name)
}

func (s answerShell) ExecCommand(context.Context, ...shell.Option) ([]byte, []byte, error) {
	return []byte(s.out), nil, nil
}

// useAnswerShell makes s the shell, and runtimeMM the minimega client, until the test ends.
func useAnswerShell(t *testing.T, s answerShell) {
	t.Helper()

	originalMM, originalShell := mm.DefaultMM, shell.DefaultShell

	t.Cleanup(func() { mm.DefaultMM, shell.DefaultShell = originalMM, originalShell }) //nolint:reassign // restore test doubles

	mm.DefaultMM, shell.DefaultShell = runtimeMM{}, s //nolint:reassign // install test doubles
}

// A user app may change the schedules of the experiment, but not to a host
// that minimega would not take: the experiment then keeps its spec. An entry
// that the app leaves as it was stored passes. The cleanup stage takes the
// status of the app also when it refuses the spec.
func TestUserAppSchedules(t *testing.T) { //nolint:paralleltest // replaces mm.DefaultMM and shell.DefaultShell
	const stale = "compute1 x"

	stored := map[string]string{"vm1": "compute1", "old": stale}

	for name, tc := range map[string]struct {
		vm1, old string
		wantErr  error
		want     map[string]string
	}{
		"a host name":            {vm1: "compute2", old: stale, want: map[string]string{"vm1": "compute2", "old": stale}},
		"a line break":           {vm1: `compute2\nvm start all`, old: stale, wantErr: mm.ErrUnsafeArg, want: stored},
		"another unsafe old one": {vm1: "compute2", old: "compute2 x", wantErr: mm.ErrUnsafeArg, want: stored},
	} {
		for _, stage := range []Action{ActionConfigure, ActionPreStart, ActionCleanup} {
			t.Run(name+" at "+string(stage), func(t *testing.T) {
				useAnswerShell(t, answerShell{
					out: `{"spec":{"experimentName":"exp","schedules":{"vm1":"` + tc.vm1 + `","old":"` + tc.old + `"}},` +
						`"status":{"apps":{"custom":"done"}}}`,
				})

				exp := types.NewExperiment(store.ConfigMetadata{Name: "exp"})
				exp.Spec.SetSchedule(stored)

				user := new(UserApp)
				_ = user.Init(Name("custom"))

				if err := user.shellOut(t.Context(), stage, exp); !errors.Is(err, tc.wantErr) {
					t.Errorf("shellOut(%s) error = %v, want %v", stage, err, tc.wantErr)
				}

				if diff := cmp.Diff(tc.want, exp.Spec.Schedules()); diff != "" {
					t.Errorf("shellOut(%s) schedules mismatch (-want +got):\n%s", stage, diff)
				}

				if got := exp.Status.AppStatus()["custom"] == "done"; got != (stage == ActionCleanup) {
					t.Errorf("shellOut(%s) took the status of the app: %t, want %t", stage, got, stage == ActionCleanup)
				}
			})
		}
	}
}

// cleanedApp counts its cleanups and fails each with err.
type cleanedApp struct {
	App

	err      error
	cleanups *int
}

func (cleanedApp) Init(...Option) error { return nil }

func (cleanedApp) Name() string { return "cleaned" }

func (a cleanedApp) Cleanup(context.Context, *types.Experiment) error {
	*a.cleanups++

	return a.err
}

// A spec that phenix refuses at the configure or pre-start stage stops the stage: the next app does not run, and the
// cleanup of the refused app stays queued.
func TestStageStopsAtARefusedSpec(t *testing.T) { //nolint:paralleltest // replaces package globals
	for _, stage := range []Action{ActionConfigure, ActionPreStart} {
		t.Run(string(stage), func(t *testing.T) {
			storetest.Use(t)
			useAnswerShell(t, answerShell{out: `{"spec":{"experimentName":"exp","schedules":{"vm1":"compute1 x"}}}`})

			exp, err := types.DecodeExperimentFromConfig(store.Config{
				Version:  "phenix.sandia.gov/v1",
				Kind:     "Experiment",
				Metadata: store.ConfigMetadata{Name: "exp"},
				Spec: map[string]any{
					"experimentName": "exp",
					"scenario":       map[string]any{"apps": []any{map[string]any{"name": "custom"}, map[string]any{"name": "next"}}},
				},
			})
			if err != nil {
				t.Fatalf("DecodeExperimentFromConfig() error = %v", err)
			}

			exp.Status.SetAppCleanup("custom", true)

			var ran []string

			err = ApplyApps(t.Context(), exp, Stage(stage), FilterApp("custom", "next"),
				OnApp(func(_ int, name string) { ran = append(ran, name) }))
			if !errors.Is(err, mm.ErrUnsafeArg) {
				t.Errorf("ApplyApps(%s) error = %v, want %v", stage, err, mm.ErrUnsafeArg)
			}

			if diff := cmp.Diff([]string{"custom"}, ran); diff != "" {
				t.Errorf("apps that ApplyApps(%s) ran mismatch (-want +got):\n%s", stage, diff)
			}

			if !exp.Status.AppCleanup()["custom"] {
				t.Errorf("ApplyApps(%s) cleared the queued cleanup of custom, want it queued", stage)
			}
		})
	}
}

// A spec that phenix refuses at the cleanup stage is an error of the stage, and the next apps still clean up.
func TestCleanupGoesOnAfterARefusedSpec(t *testing.T) { //nolint:paralleltest // replaces package globals
	failed := errors.New("cleanup failed")

	for name, tc := range map[string]struct {
		app string // the user app that answers the schedule
		err error  // the error of the next app
	}{
		"scenario app":                    {app: "custom"},
		"user app in place of a default":  {app: appNameNTP},
		"the next app fails the clean up": {app: "custom", err: failed},
	} {
		t.Run(name, func(t *testing.T) {
			storetest.Use(t)
			useAnswerShell(t, answerShell{
				commands: []string{UserAppPrefix + tc.app},
				out:      `{"spec":{"experimentName":"exp","schedules":{"vm1":"compute1 x"}}}`,
			})

			cleanups := 0

			if err := RegisterUserApp("cleaned", func() App { return cleanedApp{err: tc.err, cleanups: &cleanups} }); err != nil {
				t.Fatalf("RegisterUserApp(cleaned) error = %v", err)
			}

			t.Cleanup(func() { UnregisterUserApp("cleaned") })

			exp, err := types.DecodeExperimentFromConfig(store.Config{
				Version:  "phenix.sandia.gov/v1",
				Kind:     "Experiment",
				Metadata: store.ConfigMetadata{Name: "exp"},
				Spec: map[string]any{
					"experimentName": "exp",
					"scenario":       map[string]any{"apps": []any{map[string]any{"name": tc.app}, map[string]any{"name": "cleaned"}}},
				},
			})
			if err != nil {
				t.Fatalf("DecodeExperimentFromConfig() error = %v", err)
			}

			exp.Status.SetAppCleanup(tc.app, true)

			err = ApplyApps(t.Context(), exp, Stage(ActionCleanup), FilterApp(tc.app, "cleaned"))
			if !errors.Is(err, mm.ErrUnsafeArg) || (tc.err != nil && !errors.Is(err, tc.err)) {
				t.Errorf("ApplyApps(cleanup) error = %v, want %v and %v", err, mm.ErrUnsafeArg, tc.err)
			}

			if cleanups != 1 {
				t.Errorf("ApplyApps(cleanup) ran the cleanup of the next app %d times, want 1", cleanups)
			}

			if exp.Status.AppCleanup()[tc.app] {
				t.Errorf("ApplyApps(cleanup) left the cleanup of %s queued, want it done", tc.app)
			}

			if got := exp.Spec.Schedules(); len(got) != 0 {
				t.Errorf("ApplyApps(cleanup) schedules = %q, want none", got)
			}
		})
	}
}
