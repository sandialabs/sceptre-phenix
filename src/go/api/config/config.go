package config

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashicorp/go-multierror"
	"gopkg.in/yaml.v3"

	"phenix/store"
	"phenix/types"
	"phenix/util"
	"phenix/util/common"
	"phenix/util/editor"
	"phenix/util/envsubst"
)

//go:embed default
var defaultFS embed.FS

const kindExperiment = "Experiment"

var AllKinds = []string{"Topology", "Scenario", kindExperiment, "Image", "User", "Role"} //nolint:gochecknoglobals // global constant

var NameRegex = regexp.MustCompile(`^[a-zA-Z0-9_@.-]*$`)

var (
	// ErrUnknownKind is the error of List for a kind it does not know.
	ErrUnknownKind = errors.New("unknown config kind provided")

	// ErrStoreFailed matches an error of the config store itself, not of the config given to it.
	ErrStoreFailed = errors.New("config store failed")
)

// storeError is an error of the config store. It keeps the message of Err and matches ErrStoreFailed.
type storeError struct {
	Err error
}

func (e *storeError) Error() string { return e.Err.Error() }

func (e *storeError) Unwrap() []error { return []error{e.Err, ErrStoreFailed} }

// storeFailed returns err as a *storeError, unless the store refused the config for its state: it exists, does not
// exist, has another revision or has an invalid format.
func storeFailed(err error) error {
	for _, refused := range []error{store.ErrExist, store.ErrNotExist, store.ErrConflict, store.ErrInvalidFormat} {
		if errors.Is(err, refused) {
			return err
		}
	}

	return &storeError{Err: err}
}

// ConfigHook is called at the "startup", "create", "replace", "update", "delete"
// and "rename" stages of a config, and at the [StageValidate] stage of [Check].
// It may change the config, or return an error to halt the stage. "replace"
// gets the stored config that an update is about to replace or rename, before
// "update" gets the new config, so an error refuses the update. "rename" gets
// the config under its old name after the store holds only the new name. No
// "delete" runs for the old name. At "create" and [StageValidate], ctx is the
// context of [CreateWithContext], and at "delete" the context of
// [DeleteWithContext]. The other stages get [context.Background].
type ConfigHook func(ctx context.Context, stage string, c *store.Config) error

var hooks = make(map[string][]ConfigHook) //nolint:gochecknoglobals // global hooks

// RegisterConfigHook registers a ConfigHook for the given config kind.
func RegisterConfigHook(kind string, hook ConfigHook) {
	hooks[kind] = append(hooks[kind], hook)
}

func init() { //nolint:gochecknoinits // config hook
	for _, kind := range AllKinds {
		RegisterConfigHook(kind, func(_ context.Context, stage string, c *store.Config) error {
			if stage == "create" || stage == "update" || stage == StageValidate {
				if !NameRegex.MatchString(c.Metadata.Name) {
					return errors.New("config name is not a valid format")
				}
			}

			return nil
		})
	}
}

// walkDefaults calls fn with the path and the content of every built-in,
// default config, and the config it holds.
func walkDefaults(fn func(path string, content []byte, c store.Config) error) error {
	return fs.WalkDir(defaultFS, "default", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".yaml" && ext != ".yml" && ext != ".json" {
			return nil
		}

		content, err := defaultFS.ReadFile(path)
		if err != nil {
			return err
		}

		var c store.Config
		err = yaml.Unmarshal(content, &c)
		if err != nil {
			return fmt.Errorf("unmarshaling default config %s: %w", path, err)
		}

		return fn(path, content, c)
	})
}

// CreateDefault stores the built-in, default config of the given kind and
// name, as [Init] does for a new store, and returns it. It is for a default
// config added after a store was initialized, because phenix runs [Init] only
// for a store that was never initialized. A kind and name that no default
// config has is an error.
func CreateDefault(kind, name string) (*store.Config, error) {
	var found []byte

	err := walkDefaults(func(_ string, content []byte, c store.Config) error {
		if found == nil && strings.EqualFold(c.Kind, kind) && c.Metadata.Name == name {
			found = content
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading default configs: %w", err)
	}

	if found == nil {
		return nil, fmt.Errorf("there is no default config %s/%s", kind, name)
	}

	c, err := Create(CreateFromYAML(found))
	if err != nil {
		return nil, fmt.Errorf("storing default config %s/%s: %w", kind, name, err)
	}

	return c, nil
}

//nolint:funlen // complex init logic
func Init() error {
	// Ensure all built-in, default configs are present in the store.
	err := walkDefaults(func(path string, content []byte, c store.Config) error {
		name := strings.ToLower(c.Kind) + "/" + c.Metadata.Name

		// Don't attempt to create this default config again if it already exists in
		// the store.
		if _, err := Get(name); err == nil {
			return nil // continue to next file
		}

		opts := []CreateOption{CreateFromYAML(content)}

		if _, err := Create(opts...); err != nil {
			return fmt.Errorf("storing default config %s: %w", path, err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	// Recursively traverse default configs directory (e.g. /phenix/configs) and
	// ensure any valid phenix configs are present in the store.
	base := common.PhenixBase + "/configs"

	step := func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			var pathErr *fs.PathError
			if errors.As(walkErr, &pathErr) {
				if strings.Contains(walkErr.Error(), base+": no such file or directory") {
					// Means the base path doesn't exist (which is OK)
					return nil
				}
			}

			return fmt.Errorf("path error: %w", walkErr)
		}

		if d.IsDir() {
			return nil
		}

		var (
			c    store.Config
			body []byte
		)

		switch filepath.Ext(path) {
		case ".yaml", ".yml":
			var err error

			body, err = os.ReadFile(path) //nolint:gosec // G122 the server's own configs folder
			if err != nil {
				return fmt.Errorf("reading %s: %w", path, err)
			}

			if err := yaml.Unmarshal(body, &c); err != nil {
				return fmt.Errorf("parsing %s: %w", path, err)
			}
		case ".json":
			var err error

			body, err = os.ReadFile(path) //nolint:gosec // G122 the server's own configs folder
			if err != nil {
				return fmt.Errorf("reading %s: %w", path, err)
			}

			if err := json.Unmarshal(body, &c); err != nil {
				return fmt.Errorf("parsing %s: %w", path, err)
			}
		default:
			return nil
		}

		name := strings.ToLower(c.Kind) + "/" + c.Metadata.Name

		// `name` will be `/` if the YAML/JSON file parsed was not a valid phenix
		// config (which is OK).
		if name == "/" {
			return nil
		}

		// Don't attempt to create this default config again if it already exists in
		// the store.
		if _, err := Get(name); err == nil {
			return nil
		}

		// BRANCH_NAME is the name of the folder that holds the config file,
		// e.g. /phenix/configs/foo/topology.yaml -> foo.
		branch := filepath.Base(filepath.Dir(filepath.Clean(path)))

		lookup := func(name string) (string, bool) {
			if name == store.BranchNameVar {
				return branch, true
			}

			return os.LookupEnv(name)
		}

		// Not checking error here since if there is one it's likely due to the
		// current path not being a valid phenix config (which is OK).
		if cfg, err := store.DecodeConfigFile(path, envsubst.Expand(body, lookup)); err == nil {
			_, _ = Create(CreateFromConfig(cfg))
		}

		return nil
	}

	if err = filepath.WalkDir(base, step); err != nil {
		return fmt.Errorf("parsing config files in %s: %w", base, err)
	}

	// Call any hooks registered for the `startup` stage.
	configs, errList := store.List(AllKinds...)
	if errList != nil {
		return fmt.Errorf("getting list of configs from store: %w", errList)
	}

	for _, config := range configs {
		var updated bool

		for _, hook := range hooks[config.Kind] {
			errHook := hook(context.Background(), "startup", &config)
			if errHook != nil {
				return fmt.Errorf("calling startup config hook: %w", errHook)
			}

			updated = true
		}

		if updated {
			errUpdate := store.Update(&config)
			if errUpdate != nil {
				return fmt.Errorf("updating config in store: %w", errUpdate)
			}
		}
	}

	// Mark configs as initialized in the store.
	if err = store.InitializeComponent(store.ComponentConfigs); err != nil {
		return fmt.Errorf("marking configs as initialized: %w", err)
	}

	return nil
}

// List collects configs of the given type (topology, scenario, experiment). If
// no config type is specified, or `all` is specified, then all the known
// configs will be collected. It returns a slice of configs and any errors
// encountered while getting the configs from the store.
func List(which string) (store.Configs, error) {
	var (
		configs store.Configs
		err     error
	)

	switch strings.ToLower(which) {
	case "", "all":
		configs, err = store.List(AllKinds...)
	case "topology":
		configs, err = store.List("Topology")
	case "scenario":
		configs, err = store.List("Scenario")
	case "experiment":
		configs, err = store.List(kindExperiment)
	case "image":
		configs, err = store.List("Image")
	case "user":
		configs, err = store.List("User")
	case "role":
		configs, err = store.List("Role")
	default:
		return nil, util.HumanizeError(fmt.Errorf("%w: %s", ErrUnknownKind, which), "")
	}

	if err != nil {
		return nil, fmt.Errorf("getting list of configs from store: %w", storeFailed(err))
	}

	return configs, nil
}

// Get retrieves the config with the given name. The given name should be of the
// form `type/name`, where `type` is one of `topology, scenario, or experiment`.
// It returns a pointer to the config and any errors encountered while getting
// the config from the store. Note that the returned config will **not** have
// its `spec` and `status` fields casted to the given type, but instead will be
// generic `map[string]interface{}` fields. It's up to the caller to convert
// these fields into the appropriate types.
func Get(name string) (*store.Config, error) {
	if name == "" {
		return nil, util.HumanizeError(errors.New("no config name provided"), "")
	}

	c, err := store.NewConfig(name)
	if err != nil {
		return nil, err
	}

	if err = store.Get(c); err != nil {
		return nil, fmt.Errorf("getting config from store: %w", err)
	}

	return c, nil
}

// Validate checks c against the config schemas as [Create] and [Update] do,
// without touching the store or running a hook. The error wraps
// [types.ErrValidationFailed] with the text Create and Update return.
func Validate(c *store.Config) error {
	if err := types.ValidateConfigSpec(*c); err != nil {
		return fmt.Errorf("validating config: %w", err)
	}

	return nil
}

// Create takes a config, or the YAML text of one, validates it, and persists it
// to the store. Validation of configs is done against OpenAPIv3 schema
// definitions. In the event the config file being read defines an experiment,
// additional validations are done to ensure the annotated topology (required)
// and scenario (optional) exist. It returns a pointer to the resulting config
// struct and eny errors encountered while creating the config.
func Create(opts ...CreateOption) (*store.Config, error) {
	o := newCreateOptions(opts...)

	var c *store.Config

	switch {
	case o.config != nil:
		c = o.config
	case o.data != nil:
		var err error

		c, err = store.NewConfigFromYAML(o.data)
		if err != nil {
			return nil, fmt.Errorf("creating new config from YAML: %w", err)
		}
	default:
		return nil, errors.New("no config or data provided")
	}

	if o.check != nil {
		if err := o.check(c); err != nil {
			return nil, err
		}
	}

	if o.validate {
		if err := Validate(c); err != nil {
			return nil, err
		}
	}

	for _, hook := range hooks[c.Kind] {
		hookErr := hook(o.ctx, "create", c)
		if hookErr != nil {
			return nil, fmt.Errorf("calling config hook: %w", hookErr)
		}

		if o.validate {
			// Validate again since config hooks can modify the config.
			validateErr := types.ValidateConfigSpec(*c)
			if validateErr != nil {
				return nil, fmt.Errorf("validating config after config hooks: %w", validateErr)
			}
		}
	}

	err := store.Create(c)
	if err != nil {
		return nil, fmt.Errorf("storing config: %w", storeFailed(err))
	}

	return c, nil
}

// Edit retrieves the config with the given name for editing. The given name
// should be of the form `type/name`, where `type` is one of `topology,
// scenario, or experiment`. A YAML representation of the config is written to a
// temporary file, and that file is opened for editing using the default editor
// (as defined by the user's `EDITOR` env variable). If no default editor is
// found, `vim` is used. If no changes were made to the file, an error of type
// `editor.ErrNoChange` is returned. This can be checked using the
// `IsConfigNotModified` function. It returns the updated config and any errors
// encountered while editing the config.
func Edit(name string, force bool) (*store.Config, error) {
	if name == "" {
		return nil, errors.New("no config name provided")
	}

	c, err := store.NewConfig(name)
	if err != nil {
		return nil, err
	}

	if err = store.Get(c); err != nil {
		return nil, fmt.Errorf("getting config from store: %w", err)
	}

	var expName string

	if c.Kind == kindExperiment {
		var exp *types.Experiment
		exp, err = types.DecodeExperimentFromConfig(*c)
		if err != nil {
			return nil, fmt.Errorf("decoding experiment from config: %w", err)
		}

		if !force && exp.Running() {
			return nil, errors.New("cannot edit running experiment")
		}

		expName = exp.Spec.ExperimentName()

		// Don't allow users to edit the experiment name field.
		delete(c.Spec, "experimentName")
	}

	// the update is refused if the config changes while it is being edited
	revision := c.Metadata.Revision

	var body []byte
	body, err = yaml.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("marshaling config to YAML: %w", err)
	}

	body, err = editor.EditData(body)
	if err != nil {
		return nil, fmt.Errorf("editing config: %w", err)
	}

	if err = yaml.Unmarshal(body, c); err != nil {
		return nil, fmt.Errorf("unmarshaling config as YAML: %w", err)
	}

	// the store sets the revision; an edited one means nothing
	c.Metadata.Revision = 0
	c.IfRevision = revision
	c.Force = force

	if c.Kind == kindExperiment {
		c.Spec["experimentName"] = expName
	}

	if err = Update(name, c); err != nil {
		return nil, fmt.Errorf("updating edited config: %w", err)
	}

	return c, nil
}

// Update updates the store with the given config. If the name of the config was
// changed as part of the update, a new config will be created and the old
// config deleted. A new name that another config has is refused with an error
// wrapping store.ErrExist. The hooks of an experiment keep its stored status,
// and refuse the update while it runs (unless c.Force is set) or starts.
func Update(name string, c *store.Config) error {
	old, err := store.NewConfig(name)
	if err != nil {
		return fmt.Errorf("getting config to update: %w", err)
	}

	if err = store.Get(old); err != nil {
		return fmt.Errorf("getting config to update: %w", storeFailed(err))
	}

	// Checked before the hooks run, and before a rename, whose create and
	// delete the store cannot make atomic. The store checks again as it writes.
	if c.IfRevision != 0 && old.Metadata.Revision != c.IfRevision {
		return fmt.Errorf(
			"updating config %s: %w: at revision %d, not %d",
			name, store.ErrConflict, old.Metadata.Revision, c.IfRevision,
		)
	}

	c.Metadata.Created = old.Metadata.Created

	if err = Validate(c); err != nil {
		return err
	}

	if err = checkNewName(c, old); err != nil {
		return err
	}

	if err = replaceHooks(c, old); err != nil {
		return err
	}

	if err = updateHooks(c, old); err != nil {
		return err
	}

	if c.FullName() != old.FullName() {
		return rename(name, c, old)
	}

	if err = store.Update(c); err != nil {
		return fmt.Errorf("updating config in store: %w", storeFailed(err))
	}

	return nil
}

// checkNewName refuses an update of old to c that gives c the kind and name of
// another stored config. The store checks again as it writes.
func checkNewName(c, old *store.Config) error {
	if c.FullName() == old.FullName() {
		return nil
	}

	taken := &store.Config{Kind: c.Kind, Metadata: store.ConfigMetadata{Name: c.Metadata.Name}} //nolint:exhaustruct // a key

	err := store.Get(taken)

	switch {
	case err == nil:
		return renameError(c, old, store.ErrExist)
	case errors.Is(err, store.ErrNotExist):
		return nil
	default:
		return renameError(c, old, storeFailed(err))
	}
}

func renameError(c, old *store.Config, err error) error {
	return fmt.Errorf("renaming config %s to %s: %w", old.FullName(), c.FullName(), err)
}

// rename stores c, the update of old, under its new name, deletes old and runs
// the "rename" hooks. name is the name of old as the caller gave it.
func rename(name string, c, old *store.Config) error {
	if err := store.Create(c); err != nil {
		return renameError(c, old, storeFailed(err))
	}

	// not a config that changed since the hooks checked it
	old.IfRevision = old.Metadata.Revision

	if err := store.Delete(old); err != nil {
		// Don't offer a path to creation via updates. Remove the copy
		// just created, unless something changed it meanwhile.
		c.IfRevision = c.Metadata.Revision
		_ = store.Delete(c)

		return renameError(c, old, storeFailed(err))
	}

	return renamed(name, old)
}

// replaceHooks runs the "replace" stage of the config hooks for old, the stored
// config that c is about to replace or rename. A rename is never forced.
func replaceHooks(c, old *store.Config) error {
	old.Force = c.Force && c.FullName() == old.FullName()

	for _, hook := range hooks[old.Kind] {
		if err := hook(context.Background(), "replace", old); err != nil {
			return fmt.Errorf("calling config hook: %w", err)
		}
	}

	return nil
}

// updateHooks runs the "update" stage of the config hooks for c, with
// c.Stored set to old, the config as the store holds it, while they run.
func updateHooks(c, old *store.Config) error {
	c.Stored = old
	defer func() { c.Stored = nil }()

	for _, hook := range hooks[c.Kind] {
		if err := hook(context.Background(), "update", c); err != nil {
			return fmt.Errorf("calling config hook: %w", err)
		}

		// Validate again since config hooks can modify the config.
		if err := types.ValidateConfigSpec(*c); err != nil {
			return fmt.Errorf("validating config after config hooks: %w", err)
		}
	}

	return nil
}

// renamed runs the "rename" stage of the config hooks for old: the config an
// update just stored under a new name, as it was under its old name. Like the
// "delete" stage, it runs after the store changed, so an error it returns does
// not undo the rename.
func renamed(name string, old *store.Config) error {
	var errs error

	for _, hook := range hooks[old.Kind] {
		hookErr := hook(context.Background(), "rename", old)
		if hookErr != nil {
			errs = multierror.Append(
				errs,
				fmt.Errorf("executing rename hook for config %s: %w", name, hookErr),
			)
		}
	}

	return errs
}

// Delete removes the config with the given name from the store. The given name
// should be of the form `type/name`, where `type` is one of `topology,
// scenario, or experiment`. If `all` is specified, then all the known configs
// are removed. It returns any errors encountered while removing the config from
// the store.
func Delete(name string) error {
	return DeleteAtRevision(name, 0)
}

// DeleteAtRevision deletes the named config as Delete does. When revision is
// not zero, it returns an error wrapping store.ErrConflict, and deletes
// nothing, unless the config is at that revision. A revision is ignored when
// name is "all".
func DeleteAtRevision(name string, revision uint64, opts ...DeleteOption) error {
	o := newDeleteOptions(opts...)

	if name == "" {
		return errors.New("no config name provided")
	}

	var errs error

	if name == "all" {
		configs, _ := List("all")

		for _, c := range configs {
			c.FilesRoot = o.filesRoot

			deleteErr := store.Delete(&c)
			if deleteErr != nil {
				errs = multierror.Append(
					errs,
					fmt.Errorf("deleting config %s/%s: %w", c.Kind, c.Metadata.Name, deleteErr),
				)

				continue
			}

			for _, hook := range hooks[c.Kind] {
				hookErr := hook(o.ctx, "delete", &c)
				if hookErr != nil {
					errs = multierror.Append(
						errs,
						fmt.Errorf(
							"executing delete experiment hook for config %s/%s: %w",
							c.Kind,
							c.Metadata.Name,
							hookErr,
						),
					)
				}
			}
		}

		return errs
	}

	c, err := Get(name)
	if err != nil {
		return fmt.Errorf("getting config %s: %w", name, err)
	}

	c.IfRevision = revision
	c.FilesRoot = o.filesRoot

	if err = store.Delete(c); err != nil {
		return fmt.Errorf("deleting config %s: %w", name, err)
	}

	for _, hook := range hooks[c.Kind] {
		hookErr := hook(o.ctx, "delete", c)
		if hookErr != nil {
			errs = multierror.Append(
				errs,
				fmt.Errorf("executing delete experiment hook for config %s: %w", name, hookErr),
			)
		}
	}

	return errs
}

// IsConfigNotModified returns a boolean indicating whether the error is known
// to report that a config was not modified during editing. It is satisfied by
// editor.ErrNoChange.
func IsConfigNotModified(err error) bool {
	return errors.Is(err, editor.ErrNoChange)
}
