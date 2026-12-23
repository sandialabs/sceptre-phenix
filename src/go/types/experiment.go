package types

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"github.com/activeshadow/structs"
	"github.com/mitchellh/mapstructure"

	"phenix/store"
	ifaces "phenix/types/interfaces"
	"phenix/types/version"
	"phenix/util/common"
	"phenix/util/mm"
)

type Experiment struct {
	Metadata store.ConfigMetadata    `json:"metadata" yaml:"metadata"` // experiment configuration metadata
	Spec     ifaces.ExperimentSpec   `json:"spec"     yaml:"spec"`     // reference to latest versioned experiment spec
	Status   ifaces.ExperimentStatus `json:"status"   yaml:"status"`   // reference to latest versioned experiment status

	// used for user apps
	Hosts mm.Hosts `json:"hosts,omitempty" yaml:"hosts,omitempty"` // cluster host details
	VMs   mm.VMs   `json:"vms,omitempty"   yaml:"vms,omitempty"`   // VM runtime details
}

func NewExperiment(md store.ConfigMetadata) *Experiment {
	ver := version.StoredVersion["Experiment"]

	spec, _ := version.GetVersionedSpecForKind("Experiment", ver)
	status, _ := version.GetVersionedStatusForKind("Experiment", ver)

	specSpec, _ := spec.(ifaces.ExperimentSpec)
	_ = specSpec.Init()
	statusStatus, _ := status.(ifaces.ExperimentStatus)
	_ = statusStatus.Init()

	return &Experiment{ //nolint:exhaustruct // partial initialization
		Metadata: md,
		Spec:     specSpec,
		Status:   statusStatus,
	}
}

func (e *Experiment) Reload() error {
	c, err := store.NewConfig("experiment/" + e.Metadata.Name)
	if err != nil {
		return fmt.Errorf("getting experiment: %w", err)
	}

	if err := store.Get(c); err != nil {
		return fmt.Errorf("getting experiment %s from store: %w", e.Metadata.Name, err)
	}

	exp, err := DecodeExperimentFromConfig(*c)
	if err != nil {
		return fmt.Errorf("decoding experiment %s: %w", e.Metadata.Name, err)
	}

	e.Metadata = exp.Metadata
	e.Spec = exp.Spec
	e.Status = exp.Status

	return nil
}

// statusMu serializes the experiment writes of this process, so that the read,
// change and write of UpdateStatus and SaveChanges cannot interleave with
// another write.
var statusMu sync.Mutex //nolint:gochecknoglobals // process-wide store guard

func (e Experiment) WriteToStore(statusOnly bool) error {
	statusMu.Lock()
	defer statusMu.Unlock()

	name := e.Metadata.Name

	c, _ := store.NewConfig("experiment/" + name)

	err := store.Get(c)
	if err != nil {
		return fmt.Errorf("getting experiment %s from store: %w", name, err)
	}

	// limit metadata updates to annotations so name doesn't accidentally get changed
	c.Metadata.Annotations = e.Metadata.Annotations

	if !statusOnly {
		c.Spec = structs.MapDefaultCase(e.Spec, structs.CASESNAKE)
	}

	c.Status = structs.MapDefaultCase(e.Status, structs.CASESNAKE)

	err = store.Update(c)
	if err != nil {
		return fmt.Errorf("saving experiment config: %w", err)
	}

	return nil
}

// maxStatusAttempts is how many times UpdateStatus and SaveChanges read the
// experiment when it changes before the write.
const maxStatusAttempts = 10

// UpdateStatus applies fn to the status that the store holds and writes the
// result back, so it keeps what other writers stored since e was read. When
// the write succeeds, the status of e becomes the written status. WriteToStore
// writes the whole status of e instead.
//
// When another writer changes the experiment before the write, UpdateStatus
// reads the status again and applies fn to it. So fn can run more than one
// time, each time on a new status, and must give the correct result on each
// run. The error wraps store.ErrConflict when the experiment changes on every
// attempt.
func (e *Experiment) UpdateStatus(fn func(status ifaces.ExperimentStatus)) error {
	statusMu.Lock()
	defer statusMu.Unlock()

	for attempt := 1; ; attempt++ {
		status, err := updateStoredStatus(e.Metadata.Name, fn)

		switch {
		case errors.Is(err, store.ErrConflict) && attempt < maxStatusAttempts:
			continue
		case err != nil:
			return err
		}

		e.Status = status

		return nil
	}
}

// updateStoredStatus applies fn one time to the stored status of experiment
// name and returns the written status. The error wraps store.ErrConflict when
// the experiment changes between the read and the write.
func updateStoredStatus(name string, fn func(status ifaces.ExperimentStatus)) (ifaces.ExperimentStatus, error) {
	c, err := store.NewConfig("experiment/" + name)
	if err != nil {
		return nil, fmt.Errorf("getting experiment: %w", err)
	}

	if err := store.Get(c); err != nil {
		return nil, fmt.Errorf("getting experiment %s from store: %w", name, err)
	}

	stored, err := DecodeExperimentFromConfig(*c)
	if err != nil {
		return nil, fmt.Errorf("decoding experiment %s: %w", name, err)
	}

	fn(stored.Status)

	c.Status = structs.MapDefaultCase(stored.Status, structs.CASESNAKE)
	c.IfRevision = c.Metadata.Revision

	if err := store.Update(c); err != nil {
		return nil, fmt.Errorf("saving experiment config: %w", err)
	}

	return stored.Status, nil
}

// UpdateAppStatus is UpdateStatus for the status of app only. fn gets the
// stored status of app, empty when there is none, and changes it in place. As
// for UpdateStatus, fn can run more than one time.
func (e *Experiment) UpdateAppStatus(app string, fn func(status map[string]any)) error {
	return e.UpdateStatus(func(s ifaces.ExperimentStatus) {
		status := make(map[string]any)
		_ = s.ParseAppStatus(app, &status) // a missing status stays empty

		fn(status)

		s.SetAppStatus(app, status)
	})
}

// ExperimentSnapshot is a copy of the spec, the status and the annotations of
// an experiment, in a form that compares as equal when they did not change.
type ExperimentSnapshot struct {
	spec        []byte // JSON, the form in which an external app returns the spec
	status      map[string]any
	annotations store.Annotations
}

// Snapshot returns a copy of what e holds now, for a later SaveChanges.
func (e Experiment) Snapshot() (ExperimentSnapshot, error) {
	spec, err := json.Marshal(e.Spec)
	if err != nil {
		return ExperimentSnapshot{}, fmt.Errorf("copying the spec of experiment %s: %w", e.Metadata.Name, err)
	}

	body, err := json.Marshal(structs.MapDefaultCase(e.Status, structs.CASESNAKE))
	if err != nil {
		return ExperimentSnapshot{}, fmt.Errorf("copying the status of experiment %s: %w", e.Metadata.Name, err)
	}

	var status map[string]any
	if err := json.Unmarshal(body, &status); err != nil {
		return ExperimentSnapshot{}, fmt.Errorf("copying the status of experiment %s: %w", e.Metadata.Name, err)
	}

	return ExperimentSnapshot{spec: spec, status: status, annotations: maps.Clone(e.Metadata.Annotations)}, nil
}

// SaveChanges stores what an app stage changed in e since base, the snapshot
// of e before the stage, and keeps what other writers stored during the stage.
// It merges the status by key, and one level deeper for a key that holds an
// object, such as the status of each app. It merges the annotations by key.
//
// It does not merge the spec. When the stage and another writer both changed
// it, SaveChanges keeps the stored spec, stores the rest, and returns an error
// that wraps store.ErrConflict.
//
// When another writer changes the experiment before the write, SaveChanges
// reads it and merges again. When that occurs on every attempt, it stores
// nothing, and the error also wraps store.ErrConflict.
func (e Experiment) SaveChanges(base ExperimentSnapshot) error {
	mine, err := e.Snapshot()
	if err != nil {
		return err
	}

	statusMu.Lock()
	defer statusMu.Unlock()

	for attempt := 1; ; attempt++ {
		specLost, err := e.mergeIntoStore(base, mine)

		switch {
		case errors.Is(err, store.ErrConflict) && attempt < maxStatusAttempts:
			continue
		case err != nil:
			return err
		case specLost:
			return fmt.Errorf(
				"the spec changes of the stage are not stored, because the experiment changed during the stage: %w",
				store.ErrConflict,
			)
		}

		return nil
	}
}

// mergeIntoStore makes one attempt of SaveChanges to store the changes from
// base to mine, the snapshot of e. It tells if it left out the spec of e
// because another writer changed the stored one.
func (e Experiment) mergeIntoStore(base, mine ExperimentSnapshot) (bool, error) {
	name := e.Metadata.Name

	c, err := store.NewConfig("experiment/" + name)
	if err != nil {
		return false, fmt.Errorf("getting experiment: %w", err)
	}

	if err := store.Get(c); err != nil {
		return false, fmt.Errorf("getting experiment %s from store: %w", name, err)
	}

	stored, err := DecodeExperimentFromConfig(*c)
	if err != nil {
		return false, fmt.Errorf("decoding experiment %s: %w", name, err)
	}

	theirs, err := stored.Snapshot()
	if err != nil {
		return false, err
	}

	specLost := false

	if !bytes.Equal(mine.spec, base.spec) && !bytes.Equal(mine.spec, theirs.spec) {
		if specLost = !bytes.Equal(theirs.spec, base.spec); !specLost {
			c.Spec = structs.MapDefaultCase(e.Spec, structs.CASESNAKE)
		}
	}

	c.Status = mergeStatus(base.status, mine.status, theirs.status)
	c.Metadata.Annotations = mergeKeys(base.annotations, mine.annotations, theirs.annotations)
	c.IfRevision = c.Metadata.Revision

	if err := store.Update(c); err != nil {
		return false, fmt.Errorf("saving experiment config: %w", err)
	}

	return specLost, nil
}

// mergeStatus returns theirs with the changes from base to mine. It merges a
// changed key that holds an object by sub-key.
func mergeStatus(base, mine, theirs map[string]any) map[string]any {
	merged := mergeKeys(base, mine, theirs)

	for key, value := range mine {
		before, wasObject := statusObject(base[key])
		after, isObject := statusObject(value)

		if wasObject && isObject && !reflect.DeepEqual(before, after) {
			current, _ := statusObject(theirs[key])
			merged[key] = mergeKeys(before, after, current)
		}
	}

	return merged
}

// statusObject returns the object that value, a part of a status, holds, and
// whether it is one. A nil value is an object without keys: the status stores
// a map that no writer has set as null.
func statusObject(value any) (map[string]any, bool) {
	object, ok := value.(map[string]any)

	return object, ok || value == nil
}

// mergeKeys returns a copy of theirs in which each key whose value differs
// between base and mine is as in mine.
func mergeKeys[M ~map[string]V, V any](base, mine, theirs M) M {
	merged := make(M, len(theirs))
	maps.Copy(merged, theirs)

	for key, value := range mine {
		if before, ok := base[key]; !ok || !reflect.DeepEqual(before, value) {
			merged[key] = value
		}
	}

	for key := range base {
		if _, ok := mine[key]; !ok {
			delete(merged, key)
		}
	}

	return merged
}

func (e *Experiment) SetSpec(spec ifaces.ExperimentSpec) {
	e.Spec = spec
}

func (e Experiment) Apps() []ifaces.ScenarioApp {
	if e.Spec.Scenario() != nil {
		return e.Spec.Scenario().Apps()
	}

	return nil
}

func (e Experiment) App(name string) ifaces.ScenarioApp {
	if e.Spec.Scenario() == nil {
		return nil
	}

	for _, app := range e.Spec.Scenario().Apps() {
		if app.Name() == name {
			return app
		}
	}

	return nil
}

func (e Experiment) Running() bool {
	if e.Status == nil {
		return false
	}

	if e.Status.StartTime() == "" {
		return false
	}

	return true
}

func (e Experiment) DryRun() bool {
	if e.Status == nil {
		return false
	}

	if e.Status.StartTime() == "" {
		return false
	}

	return strings.Contains(e.Status.StartTime(), "DRYRUN")
}

func (e Experiment) FilesDir() string {
	return filepath.Join(common.PhenixBase, "images", e.Metadata.Name, "files")
}

// ExperimentDecodeError is the error for a stored experiment config that
// does not decode.
type ExperimentDecodeError struct {
	Name string // the name of the config
	Err  error
}

func (e *ExperimentDecodeError) Error() string {
	return fmt.Sprintf("decoding experiment %s from config: %v", e.Name, e.Err)
}

func (e *ExperimentDecodeError) Unwrap() error {
	return e.Err
}

// Experiments returns the stored experiments, or only the running ones when
// running is true. It returns an error when one stored config does not
// decode. Use DecodableExperiments to skip such configs.
func Experiments(running bool) ([]*Experiment, error) {
	experiments, failed, err := DecodableExperiments(running)
	if err != nil {
		return nil, err
	}

	if len(failed) > 0 {
		return nil, failed[0]
	}

	return experiments, nil
}

// DecodableExperiments returns the stored experiments that decode, or only
// the running ones when running is true. It also returns an error for each
// stored config that does not decode, in store order. The last error is set
// only when the store cannot list the configs.
func DecodableExperiments(running bool) ([]*Experiment, []*ExperimentDecodeError, error) {
	configs, err := store.List("Experiment")
	if err != nil {
		return nil, nil, fmt.Errorf("getting list of experiment configs from store: %w", err)
	}

	var (
		experiments []*Experiment
		failed      []*ExperimentDecodeError
	)

	for _, c := range configs {
		exp, err := DecodeExperimentFromConfig(c)
		if err != nil {
			failed = append(failed, &ExperimentDecodeError{Name: c.Metadata.Name, Err: err})

			continue
		}

		if running && !exp.Running() {
			continue
		}

		experiments = append(experiments, exp)
	}

	return experiments, failed, nil
}

func DecodeExperimentFromConfig(c store.Config) (*Experiment, error) {
	iface, err := version.GetVersionedSpecForKind(c.Kind, c.APIVersion())
	if err != nil {
		return nil, fmt.Errorf("getting versioned spec for config: %w", err)
	}

	if err := mapstructure.Decode(c.Spec, &iface); err != nil {
		return nil, fmt.Errorf("decoding versioned spec for experiment %s: %w", c.Metadata.Name, err)
	}

	spec, ok := iface.(ifaces.ExperimentSpec)
	if !ok {
		return nil, errors.New("invalid spec in config")
	}

	iface, err = version.GetVersionedStatusForKind(c.Kind, c.APIVersion())
	if err != nil {
		return nil, fmt.Errorf("getting versioned status for config: %w", err)
	}

	if err := mapstructure.Decode(c.Status, &iface); err != nil {
		return nil, fmt.Errorf("decoding versioned status: %w", err)
	}

	status, ok := iface.(ifaces.ExperimentStatus)
	if !ok {
		return nil, errors.New("invalid status in config")
	}

	exp := &Experiment{ //nolint:exhaustruct // partial initialization
		Metadata: c.Metadata,
		Spec:     spec,
		Status:   status,
	}

	return exp, nil
}
