package experiment

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"phenix/api/config"
	"phenix/app"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	ifaces "phenix/types/interfaces"
)

// updateTestConfig is the config of experiment name with the given status. Its spec holds nodes, a list of hostnames.
func updateTestConfig(name string, status map[string]any, nodes ...string) *store.Config {
	list := make([]any, 0, len(nodes))
	for _, node := range nodes {
		list = append(list, launchNode(node, "a.qc2", nil))
	}

	return hookConfig(name, map[string]any{
		"experimentName": name, "baseDir": "/phenix/experiments/" + name, "deployMode": "all",
		"topology": map[string]any{"nodes": list},
	}, status)
}

// updateTestState is what the store holds of an experiment: its status, and whether an update changed it.
type updateTestState struct {
	Status  map[string]any
	Changed bool
}

// storedUpdateState returns the state of the stored config name, or the zero state when there is none.
func storedUpdateState(t *testing.T, name string) updateTestState {
	t.Helper()

	c, err := config.Get(name)
	if errors.Is(err, store.ErrNotExist) {
		return updateTestState{}
	}

	if err != nil {
		t.Fatalf("config.Get(%s) error = %v", name, err)
	}

	return updateTestState{Status: c.Status, Changed: c.Metadata.Annotations["changed"] == "yes"}
}

// A config update of an experiment that runs, starts or stops is refused, whatever status the new config has, and
// leaves the stored experiment as it was. An update of a stopped experiment keeps the stored status.
func TestConfigUpdateUsesTheStoredStatus(t *testing.T) { //nolint:paralleltest // replaces package globals
	host := thisHost(t)
	now := time.Now().UTC().Format(time.RFC3339)
	marker := func(pid int) map[string]any { return map[string]any{"since": now, "pid": float64(pid), "host": host} }

	var (
		running  = map[string]any{"startTime": stopTestStart}
		stopping = map[string]any{"startTime": stopTestStart, "stopping": marker(os.Getpid())}
		starting = map[string]any{"startTime": "", "starting": marker(os.Getpid())}
		died     = map[string]any{"startTime": "", "starting": marker(4243)}
		stopped  = map[string]any{"startTime": "", "schedules": map[string]any{"vm1": "node1"}}
	)

	tests := []struct {
		name         string
		stored, body map[string]any
		force        bool
		want         error
	}{
		{name: "running, no status", stored: running, want: ErrUpdateRunning},
		{name: "running, empty start time", stored: running, body: map[string]any{"startTime": ""}, want: ErrUpdateRunning},
		{name: "running, same status", stored: running, body: running, want: ErrUpdateRunning},
		{name: "running, forced", stored: running, body: running, force: true},
		{name: "running, forced, no status", stored: running, force: true},
		{name: "stopping", stored: stopping, want: ErrUpdateRunning},
		{name: "stopping, forced", stored: stopping, force: true, want: ErrUpdateRunning},
		{name: "starting", stored: starting, want: ErrExperimentStarting},
		{name: "starting, forced", stored: starting, force: true, want: ErrExperimentStarting},
		{name: "a start that died", stored: died},
		{name: "stopped, no status", stored: stopped},
		{name: "stopped, same status", stored: stopped, body: stopped},
		{name: "stopped, running status", stored: stopped, body: running},
		{name: "stopped, starting status", stored: stopped, body: starting},
		{name: "stopped, a status that does not decode", stored: stopped, body: map[string]any{"startTime": 7}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storetest.Use(t)
			useMarkerShell(t)

			if err := store.Create(updateTestConfig("exp", tt.stored, "vm1")); err != nil {
				t.Fatalf("store.Create(experiment exp) error = %v", err)
			}

			c := updateTestConfig("exp", maps.Clone(tt.body), "vm1", "vm2")
			c.Metadata.Annotations = store.Annotations{"changed": "yes"}
			c.Force = tt.force

			if err := config.Update("experiment/exp", c); !errors.Is(err, tt.want) {
				t.Errorf("config.Update(experiment/exp) error = %v, want %v", err, tt.want)
			}

			want := updateTestState{Status: tt.stored, Changed: tt.want == nil}
			if diff := cmp.Diff(want, storedUpdateState(t, "experiment/exp")); diff != "" {
				t.Errorf("experiment exp after the update mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// An update cannot rename a running experiment, make it another kind, or replace it with a config that gets its name.
func TestConfigUpdateDoesNotReplaceARunningExperiment(t *testing.T) { //nolint:paralleltest // replaces the package store
	running := map[string]any{"startTime": stopTestStart}
	stopped := map[string]any{"startTime": ""}

	topology := &store.Config{
		Version: "phenix.sandia.gov/v1", Kind: "Topology", Metadata: store.ConfigMetadata{Name: "exp"},
		Spec: map[string]any{"nodes": []any{}},
	}

	tests := []struct {
		name, update string
		body         *store.Config
		force        bool
		want         error
	}{
		{name: "a rename", update: "experiment/exp", body: updateTestConfig("new", nil), want: ErrUpdateRunning},
		{name: "a forced rename", update: "experiment/exp", body: updateTestConfig("new", nil), force: true, want: ErrUpdateRunning},
		{name: "another kind", update: "experiment/exp", body: topology, want: ErrUpdateRunning},
		{name: "a rename onto it", update: "experiment/other", body: updateTestConfig("exp", nil), want: store.ErrExist},
		{
			name:   "a forced rename onto it",
			update: "experiment/other",
			body:   updateTestConfig("exp", nil),
			force:  true,
			want:   store.ErrExist,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storetest.Use(t)

			for name, status := range map[string]map[string]any{"exp": running, "other": stopped} {
				if err := store.Create(updateTestConfig(name, status)); err != nil {
					t.Fatalf("store.Create(experiment %s) error = %v", name, err)
				}
			}

			tt.body.Metadata.Annotations = store.Annotations{"changed": "yes"}
			tt.body.Force = tt.force

			if err := config.Update(tt.update, tt.body); !errors.Is(err, tt.want) {
				t.Errorf("config.Update(%s) error = %v, want %v", tt.update, err, tt.want)
			}

			got := map[string]updateTestState{}
			for _, name := range []string{"experiment/exp", "experiment/other", "experiment/new", "topology/exp"} {
				got[name] = storedUpdateState(t, name)
			}

			want := map[string]updateTestState{
				"experiment/exp": {Status: running}, "experiment/other": {Status: stopped}, "experiment/new": {}, "topology/exp": {},
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("configs after the update mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A rename of a stopped experiment keeps its status.
func TestRenameKeepsTheStoredStatus(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t)

	status := map[string]any{"startTime": "", "schedules": map[string]any{"vm1": "node1"}}
	if err := store.Create(updateTestConfig("exp", status)); err != nil {
		t.Fatalf("store.Create(experiment exp) error = %v", err)
	}

	if err := config.Update("experiment/exp", updateTestConfig("new", map[string]any{"startTime": stopTestStart})); err != nil {
		t.Fatalf("config.Update(experiment/exp renamed new) error = %v", err)
	}

	if diff := cmp.Diff(updateTestState{Status: status}, storedUpdateState(t, "experiment/new")); diff != "" {
		t.Errorf("experiment new after the rename mismatch (-want +got):\n%s", diff)
	}
}

// startRaceStore starts experiment exp, or calls change when it is set, just before the first update of exp, its rename
// to new or its change to a topology reaches the store.
type startRaceStore struct {
	store.Store

	change  func() error
	claimed bool
}

func (s *startRaceStore) start() error {
	if s.claimed {
		return nil
	}

	s.claimed = true

	if s.change != nil {
		return s.change()
	}

	return startExp()
}

// startExp stores a start marker of this process in experiment exp.
func startExp() error {
	if _, _, _, err := claimStart("exp"); err != nil {
		return err
	}

	return nil
}

// setExpStarted stores a start time in experiment exp.
func setExpStarted() error {
	return updateStatus("exp", func(s ifaces.ExperimentStatus) bool {
		s.SetStartTime(stopTestStart)

		return true
	})
}

// annotateExp stores a change of experiment exp that is not a start.
func annotateExp() error {
	c, _ := store.NewConfig("experiment/exp")
	if err := store.Get(c); err != nil {
		return err //nolint:wrapcheck // test helper
	}

	c.Metadata.Annotations = store.Annotations{"changed": "yes"}

	return store.Update(c) //nolint:wrapcheck // test helper
}

func (s *startRaceStore) Update(c *store.Config) error {
	if err := s.start(); err != nil {
		return err
	}

	return s.Store.Update(c) //nolint:wrapcheck // test double
}

func (s *startRaceStore) Create(c *store.Config) error {
	if c.Metadata.Name == "new" || c.Kind == "Topology" {
		if err := s.start(); err != nil {
			return err
		}
	}

	return s.Store.Create(c) //nolint:wrapcheck // test double
}

// An update, a rename and a change of kind fail when the experiment starts after the hooks checked it, and leave no
// other config.
func TestConfigUpdateRacesAStart(t *testing.T) { //nolint:paralleltest // replaces the package store
	topology := &store.Config{
		Version: "phenix.sandia.gov/v1", Kind: "Topology", Metadata: store.ConfigMetadata{Name: "exp"},
		Spec: map[string]any{"nodes": []any{}},
	}

	for _, body := range []*store.Config{updateTestConfig("exp", nil), updateTestConfig("new", nil), topology} {
		name := body.FullName()

		t.Run("to "+name, func(t *testing.T) {
			storetest.Use(t, &startRaceStore{Store: storetest.NewBolt(t)})

			if err := store.Create(updateTestConfig("exp", map[string]any{"startTime": ""})); err != nil {
				t.Fatalf("store.Create(experiment exp) error = %v", err)
			}

			if err := config.Update("experiment/exp", body); !errors.Is(err, store.ErrConflict) {
				t.Errorf("config.Update(experiment/exp to %s) error = %v, want %v", name, err, store.ErrConflict)
			}

			if name != "Experiment/exp" {
				if _, err := config.Get(name); !errors.Is(err, store.ErrNotExist) {
					t.Errorf("config.Get(%s) after the refused update error = %v, want %v", name, err, store.ErrNotExist)
				}
			}

			exp, err := Get("exp")
			if err != nil {
				t.Fatalf("Get(exp) error = %v", err)
			}

			if m := exp.Status.Starting(); m.IsZero() {
				t.Error("experiment exp lost its start marker")
			}
		})
	}
}

// SaveStopped stores nothing when the experiment starts between its read and its write.
func TestSaveStoppedRacesAStart(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t, &startRaceStore{Store: storetest.NewBolt(t)})
	storeValidExperiment(t, "exp", map[string]any{"startTime": ""}, nil)

	exp := experimentNamed(t, "exp")
	base := exp.Spec.BaseDir()
	exp.Spec.SetBaseDir("/data/exp")

	if err := SaveStopped(exp); !errors.Is(err, store.ErrConflict) {
		t.Errorf("SaveStopped(exp) error = %v, want %v", err, store.ErrConflict)
	}

	stored := experimentNamed(t, "exp")
	if m := stored.Status.Starting(); m.IsZero() {
		t.Error("experiment exp lost its start marker")
	}

	if got := stored.Spec.BaseDir(); got != base {
		t.Errorf("stored base directory after SaveStopped(exp) = %q, want %q", got, base)
	}
}

// An update repairs a stored experiment whose spec or status does not decode, but not while it runs. The status of the
// new config is ignored.
func TestConfigUpdateRepairsAnExperiment(t *testing.T) { //nolint:paralleltest // replaces the package store
	tests := []struct {
		name         string
		spec, status map[string]any
		want         error
		wantStatus   map[string]any
	}{
		{
			name:       "the spec",
			spec:       map[string]any{"experimentName": 7},
			status:     map[string]any{"startTime": ""},
			wantStatus: map[string]any{"startTime": ""},
		},
		{
			name: "the spec of a running experiment",
			spec: map[string]any{"experimentName": 7},
			status: map[string]any{
				"startTime": stopTestStart,
			},
			want:       ErrUpdateRunning,
			wantStatus: map[string]any{"startTime": stopTestStart},
		},
		{name: "the status", spec: map[string]any{"experimentName": "exp"}, status: map[string]any{"startTime": 7}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storetest.Use(t)

			if err := store.Create(hookConfig("exp", tt.spec, tt.status)); err != nil {
				t.Fatalf("store.Create(experiment exp) error = %v", err)
			}

			c := updateTestConfig("exp", map[string]any{"startTime": "2024-02-02T00:00:00Z"})
			if err := config.Update("experiment/exp", c); !errors.Is(err, tt.want) {
				t.Errorf("config.Update(experiment/exp) error = %v, want %v", err, tt.want)
			}

			if diff := cmp.Diff(updateTestState{Status: tt.wantStatus}, storedUpdateState(t, "experiment/exp")); diff != "" {
				t.Errorf("experiment exp after the update mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A config of another kind that becomes an experiment gives it no status.
func TestConfigUpdateToAnExperimentHasNoStatus(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t)

	running := map[string]any{"startTime": stopTestStart}

	if err := store.Create(&store.Config{
		Version: "phenix.sandia.gov/v1", Kind: "Topology", Metadata: store.ConfigMetadata{Name: "exp"},
		Spec: map[string]any{"nodes": []any{}}, Status: running,
	}); err != nil {
		t.Fatalf("store.Create(topology exp) error = %v", err)
	}

	if err := config.Update("topology/exp", updateTestConfig("exp", running)); err != nil {
		t.Fatalf("config.Update(topology/exp to an experiment) error = %v", err)
	}

	if diff := cmp.Diff(updateTestState{}, storedUpdateState(t, "experiment/exp")); diff != "" {
		t.Errorf("experiment exp after the update mismatch (-want +got):\n%s", diff)
	}
}

// config edit saves the config of a running experiment only when it is forced, and keeps its status.
func TestEditForcesTheUpdateOfARunningExperiment(t *testing.T) { //nolint:paralleltest // replaces the package store
	storetest.Use(t)

	status := map[string]any{"startTime": stopTestStart}
	if err := store.Create(updateTestConfig("exp", status)); err != nil {
		t.Fatalf("store.Create(experiment exp) error = %v", err)
	}

	editor := filepath.Join(t.TempDir(), "editor")
	script := "#!/bin/sh\nsed 's/^metadata:$/metadata:\\\n    annotations: {changed: \"yes\"}/' \"$1\" > \"$1.new\" && mv \"$1.new\" \"$1\"\n"

	if err := os.WriteFile(editor, []byte(script), 0o700); err != nil {
		t.Fatalf("writing the test editor: %v", err)
	}

	t.Setenv("EDITOR", editor)

	if _, err := config.Edit("experiment/exp", true); err != nil {
		t.Errorf("config.Edit(experiment/exp, true) error = %v", err)
	}

	if diff := cmp.Diff(updateTestState{Status: status, Changed: true}, storedUpdateState(t, "experiment/exp")); diff != "" {
		t.Errorf("experiment exp after the forced edit mismatch (-want +got):\n%s", diff)
	}
}

// configureApp is a user app whose configure stage calls configure.
type configureApp struct {
	app.App

	name      string
	configure func() error
}

func (a *configureApp) Init(...app.Option) error                           { return nil }
func (a *configureApp) Name() string                                       { return a.name }
func (a *configureApp) Configure(context.Context, *types.Experiment) error { return a.configure() }

// Reconfigure refuses an experiment that another process starts while the apps are configured, and keeps that start.
func TestReconfigureKeepsAStartDuringTheStage(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name  string
		start func() error
		want  error
		kept  func(ifaces.ExperimentStatus) bool
	}{
		{
			name:  "a start marker",
			start: startExp,
			want:  ErrExperimentStarting,
			kept:  func(s ifaces.ExperimentStatus) bool { return StartMarkerLive(s.Starting()) },
		},
		{
			name:  "a start time",
			start: setExpStarted,
			want:  ErrUpdateRunning,
			kept:  func(s ifaces.ExperimentStatus) bool { return s.StartTime() == stopTestStart },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storetest.Use(t)
			useMarkerShell(t)

			// the registry keeps each name, so each run (-count) registers a new one
			name := "test-configure-start-" + strings.ToLower(rand.Text())
			if err := app.RegisterUserApp(name, func() app.App { return &configureApp{name: name, configure: tt.start} }); err != nil {
				t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
			}

			storeValidExperiment(t, "exp", map[string]any{"startTime": ""}, map[string]any{
				"scenario": map[string]any{"apps": []any{map[string]any{"name": name}}},
			})

			if err := Reconfigure(t.Context(), "exp"); !errors.Is(err, tt.want) {
				t.Errorf("Reconfigure(exp) error = %v, want %v", err, tt.want)
			}

			status := experimentNamed(t, "exp").Status
			if !tt.kept(status) {
				t.Errorf("stored status after Reconfigure(exp) = %+v, want it to keep the start", status)
			}

			if status.AppRunning()[name] {
				t.Errorf("stored running flag of %s after Reconfigure(exp) = true, want false", name)
			}
		})
	}
}

// Reconfigure refuses an experiment that already starts before it runs an app.
func TestReconfigureRefusesAStartingExperiment(t *testing.T) { //nolint:paralleltest // replaces package globals
	storetest.Use(t)
	useMarkerShell(t)

	ran := false

	name := "test-configure-starting-" + strings.ToLower(rand.Text())
	if err := app.RegisterUserApp(name, func() app.App {
		return &configureApp{name: name, configure: func() error {
			ran = true

			return nil
		}}
	}); err != nil {
		t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
	}

	storeValidExperiment(t, "exp", map[string]any{"startTime": ""}, map[string]any{
		"scenario": map[string]any{"apps": []any{map[string]any{"name": name}}},
	})

	if _, _, _, err := claimStart("exp"); err != nil {
		t.Fatalf("claimStart(exp) error = %v", err)
	}

	if err := Reconfigure(t.Context(), "exp"); !errors.Is(err, ErrExperimentStarting) {
		t.Errorf("Reconfigure(exp) error = %v, want %v", err, ErrExperimentStarting)
	}

	if ran {
		t.Errorf("Reconfigure(exp) ran the configure stage of %s, want it refused first", name)
	}
}

// Reconfigure gives the busy error for a start between the read and the write of its last update, and store.ErrConflict
// for another change. It keeps both.
func TestReconfigureRacesAChange(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name    string
		change  func() error
		want    error
		wantNot error
	}{
		{name: "a start marker", change: startExp, want: ErrExperimentStarting, wantNot: store.ErrConflict},
		{name: "a start time", change: setExpStarted, want: ErrUpdateRunning, wantNot: store.ErrConflict},
		{name: "another change", change: annotateExp, want: store.ErrConflict, wantNot: ErrUpdateRunning},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			race := &startRaceStore{Store: storetest.NewBolt(t), change: tt.change}
			storetest.Use(t, race)
			useMarkerShell(t)
			storeValidExperiment(t, "exp", map[string]any{"startTime": ""}, nil)

			err := Reconfigure(t.Context(), "exp")
			if !errors.Is(err, tt.want) || errors.Is(err, tt.wantNot) {
				t.Errorf("Reconfigure(exp) error = %v, want %v and not %v", err, tt.want, tt.wantNot)
			}

			exp := experimentNamed(t, "exp")
			started := exp.Status.StartTime() != "" || !exp.Status.Starting().IsZero()

			if !race.claimed || !started && exp.Metadata.Annotations["changed"] != "yes" {
				t.Errorf("experiment exp after Reconfigure(exp) = %+v, want the change of the other process kept", exp.Status)
			}
		})
	}
}

// A create of the name of a stored experiment is refused before the configure stage: no app runs, and the stored
// experiment stays as it was.
func TestCreateOfATakenNameRunsNoApp(t *testing.T) { //nolint:paralleltest // replaces package globals
	storetest.Use(t)

	ran := false

	name := "test-configure-taken-" + strings.ToLower(rand.Text())
	if err := app.RegisterUserApp(name, func() app.App {
		return &configureApp{name: name, configure: func() error {
			ran = true

			return nil
		}}
	}); err != nil {
		t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
	}

	scenario := map[string]any{"scenario": map[string]any{"apps": []any{map[string]any{"name": name}}}}
	storeValidExperiment(t, "exp", map[string]any{
		"startTime": stopTestStart, "running": map[string]any{name: true},
	}, scenario)

	want, err := config.Get("experiment/exp")
	if err != nil {
		t.Fatalf("config.Get(experiment/exp) error = %v", err)
	}

	c := updateTestConfig("exp", nil, "vm1")
	maps.Copy(c.Spec, scenario)

	_, err = config.Create(config.CreateFromConfig(c))
	if !errors.Is(err, store.ErrExist) || errors.Is(err, config.ErrStoreFailed) {
		t.Errorf("config.Create(experiment exp) error = %v, want %v", err, store.ErrExist)
	}

	if ran {
		t.Errorf("config.Create(experiment exp) ran the configure stage of %s, want it refused first", name)
	}

	got, err := config.Get("experiment/exp")
	if err != nil {
		t.Fatalf("config.Get(experiment/exp) after the create error = %v", err)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("experiment exp after the refused create mismatch (-want +got):\n%s", diff)
	}
}

// A create with no validation refuses a map key that is not text before the configure stage, so no app gets the
// experiment. A key in a place of the spec that the experiment does not keep is dropped, and the create works.
func TestCreateRefusesMapKeysBeforeTheApps(t *testing.T) { //nolint:paralleltest // replaces package globals
	tests := []struct {
		name    string
		node    map[string]any // more keys of the node
		rooms   any            // a value in the metadata of the app
		status  map[string]any
		want    error
		wantRan bool
	}{
		{name: "text keys", node: nil, rooms: map[string]any{"420": "x"}, want: nil, wantRan: true},
		{
			name: "text keys in the status", rooms: "x",
			status: map[string]any{"apps": map[string]any{"other": map[string]any{"rooms": map[string]any{"420": "x"}}}},
			want:   nil, wantRan: true,
		},
		{
			name: "key in the status", rooms: "x",
			status: map[string]any{"apps": map[string]any{"other": map[string]any{"rooms": map[any]any{420: "x"}}}},
			want:   store.ErrMapKey, wantRan: false,
		},
		{name: "key in the metadata of an app", node: nil, rooms: map[any]any{420: "x"}, want: store.ErrMapKey, wantRan: false},
		{
			name: "key in a list of maps that Go code made", node: nil,
			rooms: []map[string]any{{"a": map[any]any{420: "x"}}}, want: store.ErrMapKey, wantRan: false,
		},
		{
			name: "text keys in a list of maps that Go code made", node: nil,
			rooms: []map[string]any{{"a": map[any]any{"420": "x"}}}, want: nil, wantRan: true,
		},
		{
			name: "key in an annotation of a node", node: map[string]any{"annotations": map[string]any{"site": map[any]any{true: "x"}}},
			rooms: "x", want: store.ErrMapKey, wantRan: false,
		},
		{
			name: "key in a place that the experiment does not keep", node: map[string]any{"extra": map[any]any{420: "x"}},
			rooms: "x", want: nil, wantRan: true,
		},
	}

	for _, tt := range tests { //nolint:paralleltest // replaces package globals
		t.Run(tt.name, func(t *testing.T) {
			storetest.Use(t)

			ran := false

			name := "test-configure-keys-" + strings.ToLower(rand.Text())
			if err := app.RegisterUserApp(name, func() app.App {
				return &configureApp{name: name, configure: func() error {
					ran = true

					return nil
				}}
			}); err != nil {
				t.Fatalf("app.RegisterUserApp(%s) error = %v", name, err)
			}

			c := updateTestConfig("exp", tt.status, "vm1")
			c.Spec["scenario"] = map[string]any{"apps": []any{
				map[string]any{"name": name, "metadata": map[string]any{"rooms": tt.rooms}},
			}}

			node, _ := c.Spec["topology"].(map[string]any)["nodes"].([]any)[0].(map[string]any)
			maps.Copy(node, tt.node)

			_, err := config.Create(config.CreateFromConfig(c))
			if !errors.Is(err, tt.want) {
				t.Errorf("config.Create(experiment exp) error = %v, want %v", err, tt.want)
			}

			if ran != tt.wantRan {
				t.Errorf("config.Create(experiment exp) ran the configure stage = %t, want %t", ran, tt.wantRan)
			}
		})
	}
}

// failingNameStore fails each read of a config.
type failingNameStore struct {
	store.Store

	err error
}

func (s failingNameStore) Get(*store.Config) error { return s.err }

// A create whose name the store cannot check fails as a failure of the store, not as a refused config.
func TestCreateFailsWhenTheStoreCannotCheckTheName(t *testing.T) { //nolint:paralleltest // replaces the package store
	offline := errors.New("store offline")
	storetest.Use(t, failingNameStore{Store: storetest.NewBolt(t), err: offline})

	_, err := config.Create(config.CreateFromConfig(updateTestConfig("exp", nil, "vm1")))
	if !errors.Is(err, offline) || !errors.Is(err, config.ErrStoreFailed) {
		t.Errorf("config.Create(experiment exp) error = %v, want %v and %v", err, offline, config.ErrStoreFailed)
	}
}
