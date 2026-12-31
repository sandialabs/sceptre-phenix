package config

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"phenix/store"
	"phenix/types"
	"phenix/util/notes"
)

// StageValidate is the stage of the config hooks that [Check] runs. A hook
// does at this stage the checks of its "create" stage that change nothing
// outside the config it gets: no store write, no file, no app and no message.
const StageValidate = "validate"

// CheckAction is what storing a config that [Check] accepted would do. A create
// of a config that is stored already fails: only an update replaces it.
type CheckAction string

// The actions of [Check].
const (
	CheckCreate CheckAction = "create"
	CheckUpdate CheckAction = "update"
)

// CheckResult is what [Check] found for a config that passed every check.
type CheckResult struct {
	// Kind and Name are the kind and name of the config as it was given.
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Action is CheckUpdate when the store holds a config of the same kind and
	// name, else CheckCreate.
	Action CheckAction `json:"action"`
	// Notes and Warnings do not refuse the config. A note names the stored
	// config that an update would replace, and a warning names a problem in the
	// config, such as a scenario app host that is not in the topology.
	Notes    []string `json:"notes"`
	Warnings []string `json:"warnings"`
}

// Check runs the checks of [Create] on a config, without its side effects: it
// stores nothing, and runs the [StageValidate] stage of the config hooks in
// place of "create", on a deep copy of the config. Thus it does not run the
// configure stage of the apps of an experiment. It always validates the config
// against its schema, and runs the check of [CreateWithCheck] first. A config
// that the store holds already is not an error: the result then has the
// action CheckUpdate and a note. The store is read for that, and for checks
// such as the default bridge of other experiments. The context of
// [CreateWithContext] goes to the hooks.
func Check(opts ...CreateOption) (*CheckResult, error) {
	o := newCreateOptions(opts...)

	c := o.config
	if c == nil {
		return nil, errors.New("no config provided")
	}

	if o.check != nil {
		if err := o.check(c); err != nil {
			return nil, err
		}
	}

	if err := Validate(c); err != nil {
		return nil, err
	}

	ctx := notes.Context(o.ctx, false)
	defer notes.Release(ctx)

	checked := copyConfig(c)

	for _, hook := range hooks[checked.Kind] {
		if err := hook(ctx, StageValidate, checked); err != nil {
			return nil, fmt.Errorf("calling config hook: %w", err)
		}

		if err := types.ValidateConfigSpec(*checked); err != nil {
			return nil, fmt.Errorf("validating config after config hooks: %w", err)
		}
	}

	result := &CheckResult{
		Kind:     c.Kind,
		Name:     c.Metadata.Name,
		Action:   CheckCreate,
		Notes:    []string{},
		Warnings: []string{},
	}

	for _, w := range notes.Warnings(ctx, true) {
		result.Warnings = append(result.Warnings, w.Error())
	}

	exists, err := storedAlready(c)
	if err != nil {
		return nil, err
	}

	if exists {
		result.Action = CheckUpdate
		result.Notes = append(result.Notes,
			fmt.Sprintf("would update %s/%s", strings.ToLower(c.Kind), c.Metadata.Name))
	}

	return result, nil
}

// storedAlready reports whether the store holds a config of the kind and name
// of c.
func storedAlready(c *store.Config) (bool, error) {
	ref, err := store.NewConfig(c.Kind + "/" + c.Metadata.Name)
	if err != nil {
		return false, err //nolint:wrapcheck // the error names the config
	}

	if err := store.Get(ref); err != nil {
		if errors.Is(err, store.ErrNotExist) {
			return false, nil
		}

		return false, fmt.Errorf("getting config %s: %w", ref.FullName(), storeFailed(err))
	}

	return true, nil
}

// copyConfig returns a copy of c that shares no map or slice with it, so that
// a config hook can change the copy and leave c as it is. Only the maps and
// lists that JSON and YAML decode to are copied; other values are shared.
func copyConfig(c *store.Config) *store.Config {
	cp := *c

	cp.Metadata.Annotations = maps.Clone(c.Metadata.Annotations)
	cp.Spec, _ = copyValue(c.Spec).(map[string]any)
	cp.Status, _ = copyValue(c.Status).(map[string]any)
	cp.Stored = nil

	return &cp
}

// copyValue returns a deep copy of v, a value that JSON or YAML decoded.
func copyValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		if value == nil {
			return value
		}

		out := make(map[string]any, len(value))
		for k, item := range value {
			out[k] = copyValue(item)
		}

		return out
	case map[any]any:
		if value == nil {
			return value
		}

		out := make(map[any]any, len(value))
		for k, item := range value {
			out[k] = copyValue(item)
		}

		return out
	case []any:
		if value == nil {
			return value
		}

		out := make([]any, len(value))
		for i, item := range value {
			out[i] = copyValue(item)
		}

		return out
	default:
		return v
	}
}
