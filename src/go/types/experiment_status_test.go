package types

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/activeshadow/structs"
	"github.com/golang/mock/gomock"
	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"phenix/store"
	"phenix/store/storetest"
	ifaces "phenix/types/interfaces"
)

// experimentAppStatus returns the status of app that exp holds, nil when it
// holds none.
func experimentAppStatus(exp *Experiment, app string) map[string]any {
	var status map[string]any

	_ = exp.Status.ParseAppStatus(app, &status)

	return status
}

// experimentStored returns experiment exp as the store holds it.
func experimentStored(t *testing.T) *Experiment {
	t.Helper()

	exp := NewExperiment(store.ConfigMetadata{Name: "exp"})
	if err := exp.Reload(); err != nil {
		t.Fatalf("Reload() of exp error = %v", err)
	}

	return exp
}

// UpdateAppStatus changes the stored status of one app and keeps the status
// that other writers stored after the caller read its copy.
func TestExperimentUpdateAppStatusKeepsStoredStatus(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)
	experimentCreate(t, experimentStoredConfig("exp", "2024-01-01T00:00:00Z"))

	stale := experimentStored(t)

	other := experimentStored(t)
	other.Status.SetAppStatus("soh", map[string]any{"initialized": true})

	if err := other.WriteToStore(true); err != nil {
		t.Fatalf("WriteToStore(true) error = %v", err)
	}

	err := stale.UpdateAppStatus("scorch", func(status map[string]any) {
		status["runID"] = 3
	})
	if err != nil {
		t.Fatalf("UpdateAppStatus(scorch) error = %v", err)
	}

	stored := experimentStored(t)

	for _, exp := range []struct {
		name string
		exp  *Experiment
	}{{"stored", stored}, {"in memory", stale}} {
		if diff := cmp.Diff(map[string]any{"initialized": true}, experimentAppStatus(exp.exp, "soh")); diff != "" {
			t.Errorf("%s soh status after UpdateAppStatus(scorch) mismatch (-want +got):\n%s", exp.name, diff)
		}

		if got := fmt.Sprint(experimentAppStatus(exp.exp, "scorch")["runID"]); got != "3" {
			t.Errorf("%s scorch runID after UpdateAppStatus(scorch) = %s, want 3", exp.name, got)
		}

		if got := exp.exp.Status.StartTime(); got != "2024-01-01T00:00:00Z" {
			t.Errorf("%s start time after UpdateAppStatus(scorch) = %q, want the stored one", exp.name, got)
		}
	}
}

// UpdateStatus changes nothing, in memory or in the store, when it cannot read,
// decode or write the stored experiment.
func TestExperimentUpdateStatusErrors(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	errUpdate := errors.New("update failed")

	for _, test := range []struct {
		name      string
		exp       string
		getErr    error
		version   string
		updateErr error
		wantErr   error
		want      string
	}{
		{name: "invalid name", exp: "a/b", want: "getting experiment:"},
		{name: "not stored", exp: "exp", getErr: store.ErrNotExist, wantErr: store.ErrNotExist, want: "getting experiment exp from store"},
		{name: "unknown version", exp: "exp", version: "phenix.sandia.gov/v9", want: "decoding experiment exp"},
		{name: "update fails", exp: "exp", updateErr: errUpdate, wantErr: errUpdate, want: "saving experiment config"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			st := store.NewMockStore(ctrl)
			storetest.Use(t, st)

			st.EXPECT().Get(gomock.Any()).DoAndReturn(func(c *store.Config) error {
				*c = *experimentStoredConfig("exp", "")
				if test.version != "" {
					c.Version = test.version
				}

				return test.getErr
			}).MaxTimes(1)

			st.EXPECT().Update(gomock.Any()).Return(test.updateErr).MaxTimes(1)

			exp := NewExperiment(store.ConfigMetadata{Name: test.exp})
			exp.Status.SetStartTime("in memory")
			status := exp.Status

			var applied bool

			err := exp.UpdateStatus(func(s ifaces.ExperimentStatus) {
				applied = true

				s.SetStartTime("updated")
			})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("UpdateStatus() error = %v, want one containing %q", err, test.want)
			}

			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Errorf("UpdateStatus() error = %v, want it to wrap %v", err, test.wantErr)
			}

			if exp.Status != status || exp.Status.StartTime() != "in memory" {
				t.Errorf("UpdateStatus() that failed changed the status in memory to start time %q", exp.Status.StartTime())
			}

			if wantApplied := test.updateErr != nil; applied != wantApplied {
				t.Errorf("UpdateStatus() applied its change = %t, want %t", applied, wantApplied)
			}
		})
	}
}

// startMarkerStore stores a start marker of a new process just before each of the first starts updates reaches the
// store, as phenix experiment start in another process does. It writes to the store below, without statusMu.
type startMarkerStore struct {
	store.Store

	starts, pid int
}

func (s *startMarkerStore) Update(c *store.Config) error {
	if s.pid == s.starts {
		return s.Store.Update(c) //nolint:wrapcheck // test double
	}

	s.pid++

	other, _ := store.NewConfig(c.FullName())
	if err := s.Get(other); err != nil {
		return err //nolint:wrapcheck // test double
	}

	exp, err := DecodeExperimentFromConfig(*other)
	if err != nil {
		return err
	}

	exp.Status.SetStarting(ifaces.StartMarker{Since: "2024-01-01T00:00:00Z", PID: s.pid, Host: "other"})
	other.Status = structs.MapDefaultCase(exp.Status, structs.CASESNAKE)

	return errors.Join(s.Store.Update(other), s.Store.Update(c))
}

// UpdateStatus keeps a start marker that another process stores between its read and its write: it applies the change
// again to the status with the marker. It gives up, and stores nothing, when each attempt meets another change.
func TestExperimentUpdateStatusRacesAStart(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	tests := []struct {
		name     string
		starts   int
		wantErr  error
		wantRuns int
	}{
		{name: "one start", starts: 1, wantRuns: 2},
		{name: "a start before each write but the last", starts: maxStatusAttempts - 1, wantRuns: maxStatusAttempts},
		{name: "a start before each write", starts: maxStatusAttempts, wantErr: store.ErrConflict, wantRuns: maxStatusAttempts},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			storetest.Use(t, &startMarkerStore{Store: storetest.NewBolt(t), starts: test.starts})
			experimentCreate(t, experimentStoredConfig("exp", ""))

			var (
				exp    = experimentStored(t)
				before = exp.Status
				runs   int
			)

			err := exp.UpdateStatus(func(s ifaces.ExperimentStatus) {
				runs++

				s.SetAppRunning("soh", true)
			})
			if !errors.Is(err, test.wantErr) {
				t.Errorf("UpdateStatus() error = %v, want %v", err, test.wantErr)
			}

			if runs != test.wantRuns {
				t.Errorf("UpdateStatus() applied the change %d times, want %d", runs, test.wantRuns)
			}

			stored := experimentStored(t).Status

			if got := stored.Starting().PID; got != test.starts {
				t.Errorf("process of the stored start marker after UpdateStatus() = %d, want %d", got, test.starts)
			}

			if got, want := stored.AppRunning()["soh"], test.wantErr == nil; got != want {
				t.Errorf("stored running flag of soh after UpdateStatus() = %t, want %t", got, want)
			}

			if kept := exp.Status == before; kept != (test.wantErr != nil) {
				t.Errorf("UpdateStatus() with error %v kept the status in memory = %t, want %t", err, kept, test.wantErr != nil)
			}
		})
	}
}

// experimentSnapshot returns the snapshot of exp.
func experimentSnapshot(t *testing.T, exp *Experiment) ExperimentSnapshot {
	t.Helper()

	snapshot, err := exp.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() of exp error = %v", err)
	}

	return snapshot
}

// SaveChanges keeps a start marker that another process stores between its read and its write: it reads and merges
// again. It gives up, and stores nothing, when each attempt meets another change.
func TestExperimentSaveChangesRacesAStart(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	tests := []struct {
		name    string
		starts  int
		wantErr error
	}{
		{name: "one start", starts: 1},
		{name: "a start before each write but the last", starts: maxStatusAttempts - 1},
		{name: "a start before each write", starts: maxStatusAttempts, wantErr: store.ErrConflict},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			storetest.Use(t, &startMarkerStore{Store: storetest.NewBolt(t), starts: test.starts})
			experimentCreate(t, experimentStoredConfig("exp", ""))

			exp := experimentStored(t)
			base := experimentSnapshot(t, exp)

			exp.Spec.SetBaseDir("/changed/exp")
			exp.Status.SetAppRunning("soh", true)
			exp.Metadata.Annotations = store.Annotations{"changed": "yes"}

			if err := exp.SaveChanges(base); !errors.Is(err, test.wantErr) {
				t.Errorf("SaveChanges() error = %v, want %v", err, test.wantErr)
			}

			stored := experimentStored(t)

			if got := stored.Status.Starting().PID; got != test.starts {
				t.Errorf("process of the stored start marker after SaveChanges() = %d, want %d", got, test.starts)
			}

			wantDir, wantAnnotations := "/changed/exp", store.Annotations{"changed": "yes"}
			if test.wantErr != nil {
				wantDir, wantAnnotations = "/stored/exp", store.Annotations{"stored": "yes"}
			}

			if got := stored.Spec.BaseDir(); got != wantDir {
				t.Errorf("stored base directory after SaveChanges() = %q, want %q", got, wantDir)
			}

			if got, want := stored.Status.AppRunning()["soh"], test.wantErr == nil; got != want {
				t.Errorf("stored running flag of soh after SaveChanges() = %t, want %t", got, want)
			}

			if diff := cmp.Diff(wantAnnotations, stored.Metadata.Annotations); diff != "" {
				t.Errorf("stored annotations after SaveChanges() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// SaveChanges stores an annotation that the stage adds to the map that the experiment already has.
func TestExperimentSaveChangesStoresAnAnnotationAddedInPlace(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)
	experimentCreate(t, experimentStoredConfig("exp", ""))

	exp := experimentStored(t)
	base := experimentSnapshot(t, exp)

	exp.Metadata.Annotations["changed"] = "yes"

	if err := exp.SaveChanges(base); err != nil {
		t.Fatalf("SaveChanges() error = %v", err)
	}

	want := store.Annotations{"stored": "yes", "changed": "yes"}
	if diff := cmp.Diff(want, experimentStored(t).Metadata.Annotations); diff != "" {
		t.Errorf("stored annotations after SaveChanges() mismatch (-want +got):\n%s", diff)
	}
}

func TestMergeStatus(t *testing.T) {
	t.Parallel()

	type object = map[string]any

	tests := []struct {
		name                     string
		base, mine, theirs, want object
	}{
		{
			name:   "keys that only the other writer changed",
			base:   object{"changed": 1, "removed": 1, "object": object{"a": 1}},
			mine:   object{"changed": 1, "removed": 1, "object": object{"a": 1}},
			theirs: object{"changed": 2, "added": 1, "object": object{"b": 1}},
			want:   object{"changed": 2, "added": 1, "object": object{"b": 1}},
		},
		{
			name:   "keys that the stage changed",
			base:   object{"changed": 1, "removed": 1},
			mine:   object{"changed": 2, "added": 1},
			theirs: object{"changed": 3, "removed": 3, "added": 3, "other": 3},
			want:   object{"changed": 2, "added": 1, "other": 3},
		},
		{
			name:   "sub-keys of an object",
			base:   object{"apps": object{"changed": 1, "removed": 1, "kept": 1}},
			mine:   object{"apps": object{"changed": 2, "added": 1, "kept": 1}},
			theirs: object{"apps": object{"changed": 3, "removed": 3, "kept": 3, "other": 3}},
			want:   object{"apps": object{"changed": 2, "added": 1, "kept": 3, "other": 3}},
		},
		{
			name:   "the first sub-key of both writers",
			base:   object{"flags": nil},
			mine:   object{"flags": object{"a": true}},
			theirs: object{"flags": object{"b": true}},
			want:   object{"flags": object{"a": true, "b": true}},
		},
		{
			name:   "a reset object",
			base:   object{"flags": object{"a": true}},
			mine:   object{"flags": nil},
			theirs: object{"flags": object{"a": true, "b": true}},
			want:   object{"flags": object{"b": true}},
		},
		{
			name:   "a removed object",
			base:   object{"starting": object{"pid": 1}},
			mine:   object{},
			theirs: object{"starting": object{"pid": 1}},
			want:   object{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if diff := cmp.Diff(test.want, mergeStatus(test.base, test.mine, test.theirs)); diff != "" {
				t.Errorf("mergeStatus() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// When only one side changed the status, the merge is the status of that side.
func TestMergeStatusProperties(t *testing.T) {
	t.Parallel()

	keys := rapid.SampledFrom([]string{"a", "b", "c"})
	number := rapid.Map(rapid.IntRange(0, 2), func(n int) any { return n })
	object := rapid.Map(rapid.MapOfN(keys, number, 0, 3), func(m map[string]any) any { return m })
	status := rapid.MapOfN(keys, rapid.OneOf(number, object), 0, 3)

	rapid.Check(t, func(t *rapid.T) {
		base, changed := status.Draw(t, "base"), status.Draw(t, "changed")

		if diff := cmp.Diff(changed, mergeStatus(base, changed, base)); diff != "" {
			t.Errorf("mergeStatus(base, changed, base) mismatch (-want +got):\n%s", diff)
		}

		if diff := cmp.Diff(changed, mergeStatus(base, base, changed)); diff != "" {
			t.Errorf("mergeStatus(base, base, changed) mismatch (-want +got):\n%s", diff)
		}
	})
}

// lockCheckStore is a store that records each call made without statusMu held.
type lockCheckStore struct {
	store.Store

	mu       sync.Mutex
	unlocked []string
}

func (s *lockCheckStore) check(call string) {
	if statusMu.TryLock() {
		statusMu.Unlock()

		s.mu.Lock()
		s.unlocked = append(s.unlocked, call)
		s.mu.Unlock()
	}
}

func (s *lockCheckStore) Get(c *store.Config) error {
	s.check("Get")

	return s.Store.Get(c) //nolint:wrapcheck // test double
}

func (s *lockCheckStore) Update(c *store.Config) error {
	s.check("Update")

	return s.Store.Update(c) //nolint:wrapcheck // test double
}

// WriteToStore, UpdateStatus and SaveChanges read and write the store with
// statusMu held, so one cannot write between the read and the write of another.
func TestExperimentStatusWritesHoldTheLock(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	st := &lockCheckStore{Store: storetest.NewBolt(t)}
	storetest.Use(t, st)
	experimentCreate(t, experimentStoredConfig("exp", ""))

	exp := NewExperiment(store.ConfigMetadata{Name: "exp"})

	if err := exp.WriteToStore(true); err != nil {
		t.Fatalf("WriteToStore(true) error = %v", err)
	}

	if err := exp.UpdateStatus(func(ifaces.ExperimentStatus) {}); err != nil {
		t.Fatalf("UpdateStatus() error = %v", err)
	}

	if err := exp.SaveChanges(experimentSnapshot(t, exp)); err != nil {
		t.Fatalf("SaveChanges() error = %v", err)
	}

	if len(st.unlocked) > 0 {
		t.Errorf("store calls without statusMu held = %q, want none", st.unlocked)
	}
}

// Writers that each change their own app's status from their own stale copy,
// at the same time, keep the changes of all the others.
func TestExperimentUpdateAppStatusConcurrentWriters(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)
	experimentCreate(t, experimentStoredConfig("exp", ""))

	const writers = 8

	var wg sync.WaitGroup

	errs := make([]error, writers)

	for i := range writers {
		stale := experimentStored(t)

		wg.Add(1)

		go func() {
			defer wg.Done()

			errs[i] = stale.UpdateAppStatus(fmt.Sprintf("app%d", i), func(status map[string]any) {
				status["writer"] = i
			})
		}()
	}

	wg.Wait()

	stored := experimentStored(t)

	for i := range writers {
		app := fmt.Sprintf("app%d", i)

		if errs[i] != nil {
			t.Errorf("UpdateAppStatus(%s) error = %v", app, errs[i])
		}

		if got := fmt.Sprint(experimentAppStatus(stored, app)["writer"]); got != strconv.Itoa(i) {
			t.Errorf("stored %s writer = %s, want %d", app, got, i)
		}
	}
}

// Any order of app status updates, each from a copy read before all of them,
// stores the last value given for each key of each app, and leaves the other
// keys of each app as stored.
func TestExperimentUpdateAppStatusProperties(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	var n int

	rapid.Check(t, func(t *rapid.T) {
		n++
		name := fmt.Sprintf("exp%d", n)

		c := experimentStoredConfig(name, "")
		c.Status = map[string]any{"apps": map[string]any{"a": map[string]any{"kept": "yes"}}}

		if err := store.Create(c); err != nil {
			t.Fatalf("store.Create(%s) error = %v", name, err)
		}

		type update struct {
			App, Key string
			Value    int
		}

		updates := rapid.SliceOfN(rapid.Custom(func(t *rapid.T) update {
			return update{
				App:   rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "app"),
				Key:   rapid.SampledFrom([]string{"x", "y"}).Draw(t, "key"),
				Value: rapid.IntRange(0, 9).Draw(t, "value"),
			}
		}), 1, 8).Draw(t, "updates")

		copies := make([]*Experiment, len(updates))

		for i := range updates {
			copies[i] = NewExperiment(store.ConfigMetadata{Name: name})
			if err := copies[i].Reload(); err != nil {
				t.Fatalf("Reload() of %s error = %v", name, err)
			}
		}

		want := map[string]map[string]string{"a": {"kept": "yes"}}

		for i, u := range updates {
			err := copies[i].UpdateAppStatus(u.App, func(status map[string]any) { status[u.Key] = u.Value })
			if err != nil {
				t.Fatalf("UpdateAppStatus(%s) error = %v", u.App, err)
			}

			if want[u.App] == nil {
				want[u.App] = map[string]string{}
			}

			want[u.App][u.Key] = strconv.Itoa(u.Value)
		}

		stored := NewExperiment(store.ConfigMetadata{Name: name})
		if err := stored.Reload(); err != nil {
			t.Fatalf("Reload() of %s error = %v", name, err)
		}

		got := map[string]map[string]string{}

		for app := range want {
			got[app] = map[string]string{}
			for k, v := range experimentAppStatus(stored, app) {
				got[app][k] = fmt.Sprint(v)
			}
		}

		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("stored app status after %v mismatch (-want +got):\n%s", updates, diff)
		}
	})
}
