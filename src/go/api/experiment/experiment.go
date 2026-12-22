package experiment

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/activeshadow/structs"
	"github.com/hashicorp/go-multierror"

	"phenix/api/config"
	"phenix/app"
	"phenix/scheduler"
	"phenix/store"
	"phenix/tmpl"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/types/version"
	v1 "phenix/types/version/v1"
	"phenix/util/common"
	"phenix/util/file"
	"phenix/util/freshness"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
	"phenix/util/notes"
	"phenix/util/plog"
	"phenix/util/pubsub"
)

const (
	// MaxBridgeNameLength is the longest default bridge name, in bytes: the
	// Linux interface name limit. With the auto bridge mode it bounds the
	// experiment name too.
	MaxBridgeNameLength = 15

	// ReservedName is the experiment name [Create] refuses in any letter case.
	ReservedName = "all"
)

// c2CheckInterval is how often the C2 clients C2-delayed VMs wait on are
// checked.
const c2CheckInterval = 5 * time.Second

var (
	ErrExperimentNotFound   = errors.New("experiment not found")
	ErrExperimentNotRunning = errors.New("experiment not running")
	ErrExperimentRunning    = errors.New("experiment already running")

	// ErrInvalidVLANRange is wrapped by the error of Start for a VLAN range that is not lowest first once the
	// range of the start replaces an end of the experiment's own range.
	ErrInvalidVLANRange = errors.New("invalid VLAN range")
)

func init() { //nolint:gochecknoinits // config hook
	config.RegisterConfigHook("Experiment", experimentConfigHook)
	config.RegisterServerAnnotation(VMDefaultsAnnotation)
}

func experimentConfigHook(ctx context.Context, stage string, c *store.Config) error {
	if stage == "replace" { // the spec of c may not decode; an update can repair it
		return hookReplace(c)
	}

	if stage == "update" { // only phenix sets the status; see keepStoredStatus
		c.Status = nil
	}

	exp, err := types.DecodeExperimentFromConfig(*c)
	if err != nil {
		return fmt.Errorf("decoding experiment from config: %w", err)
	}

	switch stage {
	case "startup":
		return hookStartup(exp, c)
	case "create":
		return hookCreate(ctx, exp, c)
	case "update":
		return hookUpdate(exp, c)
	case "delete":
		return hookDelete(ctx, exp, c.FilesRoot)
	case "rename":
		hookRename(exp)
	}

	return nil
}

func hookStartup(exp *types.Experiment, c *store.Config) error {
	// Experiments created before the default bridge option was added need to
	// be updated to have a default `phenix` bridge.
	if exp.Spec.DefaultBridge() == "" {
		exp.Spec.SetDefaultBridge(defaultBridgeName)

		err := exp.Spec.Init()

		// a stored experiment with a value minimega would change must not stop phenix
		// from starting; creating or updating it reports the value
		if errors.Is(err, mm.ErrUnsafeArg) {
			plog.Warn(plog.TypeSystem, "stored experiment has a value minimega would change",
				"exp", c.Metadata.Name, "err", err)
		} else if err != nil {
			return fmt.Errorf("re-initializing experiment with default bridge: %w", err)
		}

		c.Spec = structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)
	}
	return nil
}

// bridgeCheckExperiments returns the stored experiments the default bridge
// check uses. It skips each stored config that does not decode, with a
// warning, so that one bad config does not stop the check.
func bridgeCheckExperiments() ([]*types.Experiment, error) {
	existing, failed, err := types.DecodableExperiments(false)
	if err != nil {
		return nil, fmt.Errorf("checking the default bridge of other experiments: %w", err)
	}

	for _, f := range failed {
		plog.Warn(
			plog.TypeSystem, "default bridge check skips an experiment config that does not decode",
			"exp", f.Name, "err", f.Err,
		)
	}

	return existing, nil
}

// hookCreate checks and initializes a new experiment, and runs the configure
// stage of its apps, which stops when ctx is done.
func hookCreate(ctx context.Context, exp *types.Experiment, c *store.Config) error {
	if err := CheckReservedName(c.Metadata.Name); err != nil {
		return err
	}

	if err := checkSpecBaseDir(exp.Spec.BaseDir(), c.FilesRoot, ""); err != nil {
		return err
	}

	exp.Spec.SetExperimentName(c.Metadata.Name)

	err := exp.Spec.Init()
	if err != nil {
		return fmt.Errorf("initializing experiment: %w", err)
	}

	if err := checkSpecBaseDir(exp.Spec.BaseDir(), c.FilesRoot, ""); err != nil {
		return err
	}

	if common.BridgeMode == common.BridgeModeAuto {
		if len(c.Metadata.Name) > MaxBridgeNameLength {
			return fmt.Errorf(
				"experiment name must be %d characters or less when using auto bridge mode",
				MaxBridgeNameLength,
			)
		}

		exp.Spec.SetDefaultBridge(c.Metadata.Name)
	}

	if len(exp.Spec.DefaultBridge()) > MaxBridgeNameLength {
		return fmt.Errorf("default bridge name must be %d characters or less", MaxBridgeNameLength)
	}

	exp.Spec.SetUseGREMesh(exp.Spec.UseGREMesh() || common.UseGREMesh)

	existing, err := bridgeCheckExperiments()
	if err != nil {
		return err
	}

	for _, other := range existing {
		if other.Metadata.Name == exp.Metadata.Name {
			continue
		}

		if exp.Spec.DefaultBridge() == defaultBridgeName {
			continue
		}

		if other.Spec.DefaultBridge() == exp.Spec.DefaultBridge() {
			return fmt.Errorf(
				"experiment %s already using default bridge %s",
				other.Metadata.Name,
				other.Spec.DefaultBridge(),
			)
		}
	}

	err = exp.Spec.VerifyScenario(ctx)
	if err != nil {
		return fmt.Errorf("verifying experiment scenario: %w", err)
	}

	if err := checkNameFree(c); err != nil {
		return err
	}

	err = app.ApplyApps(ctx, exp, app.Stage(app.ActionConfigure))
	if err != nil {
		return fmt.Errorf("applying apps to experiment: %w", err)
	}

	recordVMDefaults(c, exp.Spec)

	c.Spec = structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)
	return nil
}

// checkNameFree refuses the new experiment c, with an error that wraps
// store.ErrExist, when a stored experiment has its name. The store refuses it
// too, but only after the configure stage changed the status of the stored one.
func checkNameFree(c *store.Config) error {
	name := c.Metadata.Name
	taken := &store.Config{Kind: c.Kind, Metadata: store.ConfigMetadata{Name: name}} //nolint:exhaustruct // a key

	err := store.Get(taken)

	switch {
	case err == nil:
		return fmt.Errorf("creating experiment %s: %w", name, store.ErrExist)
	case errors.Is(err, store.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("getting experiment %s from store: %w: %w", name, config.ErrStoreFailed, err)
	}
}

// hookReplace refuses an update that replaces the stored experiment c while it
// runs, unless c.Force is set, or while a live process starts or stops it. As
// Running does, it takes an experiment whose status does not decode as stopped.
func hookReplace(c *store.Config) error {
	status, err := configStatus(c)
	if err != nil {
		return nil //nolint:nilerr // phenix cannot run it
	}

	if status.StartTime() != "" && (!c.Force || StoppingElsewhere(status)) {
		return ErrUpdateRunning
	}

	if m := status.Starting(); StartMarkerLive(m) {
		return &StartingError{Name: c.Metadata.Name, Marker: m}
	}

	return nil
}

// configStatus is the status of the experiment config c, whether or not its
// spec decodes.
func configStatus(c *store.Config) (ifaces.ExperimentStatus, error) {
	statusOnly := *c
	statusOnly.Spec = nil

	exp, err := types.DecodeExperimentFromConfig(statusOnly)
	if err != nil {
		return nil, fmt.Errorf("decoding the status of experiment %s: %w", c.Metadata.Name, err)
	}

	return exp.Status, nil
}

// keepStoredStatus gives c, a config about to replace c.Stored, the status of
// c.Stored, unless it is not the status of an experiment. An update in place
// then fails when the stored experiment changes before the write, such as when
// it starts.
func keepStoredStatus(c *store.Config) {
	if c.Stored == nil {
		return
	}

	if _, err := configStatus(c.Stored); err == nil {
		c.Status = c.Stored.Status
	}

	if c.IfRevision == 0 {
		c.IfRevision = c.Stored.Metadata.Revision
	}
}

func hookUpdate(exp *types.Experiment, c *store.Config) error {
	stored := storedBaseDir(c)

	if err := checkSpecBaseDir(exp.Spec.BaseDir(), c.FilesRoot, stored); err != nil {
		return err
	}

	err := exp.Spec.Init()
	if err != nil {
		return fmt.Errorf("re-initializing experiment (after update): %w", err)
	}

	// Just in case the updated experiment reset the default bridge.
	if common.BridgeMode == common.BridgeModeAuto {
		if len(c.Metadata.Name) > MaxBridgeNameLength {
			return fmt.Errorf(
				"experiment name must be %d characters or less when using auto bridge mode",
				MaxBridgeNameLength,
			)
		}

		exp.Spec.SetDefaultBridge(c.Metadata.Name)
	}

	if len(exp.Spec.DefaultBridge()) > MaxBridgeNameLength {
		return fmt.Errorf("default bridge name must be %d characters or less", MaxBridgeNameLength)
	}

	exp.Spec.SetUseGREMesh(exp.Spec.UseGREMesh() || common.UseGREMesh)

	existing, err := bridgeCheckExperiments()
	if err != nil {
		return err
	}

	for _, other := range existing {
		// a renamed experiment is still stored under its old name
		if other.Metadata.Name == exp.Metadata.Name || other.Metadata.Name == exp.Spec.ExperimentName() {
			continue
		}

		if exp.Spec.DefaultBridge() == defaultBridgeName {
			continue
		}

		if other.Spec.DefaultBridge() == exp.Spec.DefaultBridge() {
			return fmt.Errorf(
				"experiment %s already using default bridge %s",
				other.Metadata.Name,
				other.Spec.DefaultBridge(),
			)
		}
	}

	keepStoredStatus(c)
	keepStoredVMDefaults(c)

	if exp.Spec.ExperimentName() != c.Metadata.Name {
		exp.Spec.SetBaseDir(renamedBaseDir(exp.Spec.BaseDir(), exp.Spec.ExperimentName(), c.Metadata.Name))
		exp.Spec.SetExperimentName(c.Metadata.Name)
	}

	if err := checkSpecBaseDir(exp.Spec.BaseDir(), c.FilesRoot, stored); err != nil {
		return err
	}

	c.Spec = structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)
	return nil
}

// hookRename removes the staged injections of exp, an experiment as it was before a rename. The rename can change the
// path of the base directory but moves no files, so they are in the base directory that exp had. A failure is only a
// warning, because the rename is done.
func hookRename(exp *types.Experiment) {
	if err := removeStagedInjects(exp.Metadata.Name, exp.Spec.BaseDir()); err != nil {
		plog.Warn(
			plog.TypeSystem, "deleting staged injections of the renamed experiment failed",
			"exp", exp.Metadata.Name, "dir", exp.Spec.BaseDir(), "err", err,
		)
	}
}

// checkSpecBaseDir checks the base directory dir of an experiment spec when
// root, the config's FilesRoot, is not empty: dir must then be empty (the
// default), the base directory stored keeps (see sameBaseDir), or a folder
// inside root (see checkBaseDir).
func checkSpecBaseDir(dir, root, stored string) error {
	if root == "" || dir == "" || sameBaseDir(dir, stored) {
		return nil
	}

	return checkBaseDir(dir, root)
}

// storedBaseDir is the base directory of c.Stored, the experiment as the
// store holds it while the update hooks run, or "" when there is none.
func storedBaseDir(c *store.Config) string {
	if c.Stored == nil {
		return ""
	}

	exp, err := types.DecodeExperimentFromConfig(*c.Stored)
	if err != nil {
		return ""
	}

	return exp.Spec.BaseDir()
}

// renamedBaseDir is base directory dir of an experiment renamed from old to name: each part of the path that is old
// becomes name. Other parts stay as they are, also those that only contain old.
func renamedBaseDir(dir, old, name string) string {
	if old == "" {
		return dir
	}

	parts := strings.Split(dir, "/")
	for i, part := range parts {
		if part == old {
			parts[i] = name
		}
	}

	return strings.Join(parts, "/")
}

// hookDelete deletes the files of experiment exp. It removes the base
// directory only as removeBaseDir allows, with root, the config's FilesRoot.
// It records how long each step took in the deleteTimes that ctx carries.
func hookDelete(ctx context.Context, exp *types.Experiment, root string) error {
	var errors error

	begun := time.Now()

	// Delete any snapshot files created by this headnode for this experiment
	// after deleting the experiment.
	err := deleteC2AndSnapshots(exp)
	if err != nil {
		errors = multierror.Append(
			errors,
			fmt.Errorf("deleting experiment snapshots and CC responses: %w", err),
		)
	}

	// The startup app stages these at pre-start, before a start deletes the
	// snapshots, so only a delete removes them.
	err = file.DeleteExistingFiles(app.StartupC2ScriptFiles(exp))
	if err != nil {
		errors = multierror.Append(errors, fmt.Errorf("deleting staged startup scripts: %w", err))
	}

	filesDone := time.Now()

	err = removeStagedInjects(exp.Metadata.Name, exp.Spec.BaseDir())
	if err != nil {
		errors = multierror.Append(errors, fmt.Errorf("deleting staged injections: %w", err))
	}

	err = removeBaseDir(exp.Metadata.Name, exp.Spec.BaseDir(), root)
	if err != nil {
		errors = multierror.Append(
			errors,
			fmt.Errorf("deleting experiment base directory: %w", err),
		)
	}

	if times := deleteTimesFrom(ctx); times != nil {
		times.files, times.baseDir = filesDone.Sub(begun), time.Since(filesDone)
	}

	return errors //nolint:wrapcheck // returning multierror
}

// Hook is a function to be called during the different lifecycle stages of an
// experiment. The first argument is the experiment stage (create, start,
// pre-stop, stop, delete), and the second argument is the experiment, name.
// pre-stop hooks run while a stopping experiment's VMs and minimega namespace
// still exist, so they can undo what they set up there; stop hooks run once
// the experiment is stopped, and must not send minimega commands to its
// namespace, which would create it again.
type Hook func(string, string)

var hooks = make(map[string][]Hook) //nolint:gochecknoglobals // package level registry

// RegisterHook registers a Hook for the given experiment stage.
func RegisterHook(stage string, hook Hook) {
	hooks[stage] = append(hooks[stage], hook)
}

// List collects experiments, each in a struct that references the latest
// versioned experiment spec and status. It returns a slice of experiments and
// any errors encountered while gathering and decoding them.
func List() ([]types.Experiment, error) {
	configs, err := store.List("Experiment")
	if err != nil {
		return nil, fmt.Errorf("getting list of experiment configs from store: %w", err)
	}

	var (
		experiments []types.Experiment
		errs        error
	)

	for _, c := range configs {
		exp, err2 := types.DecodeExperimentFromConfig(c)
		if err2 != nil {
			errs = multierror.Append(
				errs,
				fmt.Errorf("decoding experiment %s from config: %w", c.Metadata.Name, err2),
			)

			continue
		}

		experiments = append(experiments, *exp)
	}

	return experiments, errs //nolint:wrapcheck // returning multierror
}

// Get retrieves the experiment with the given name. It returns a pointer to a
// struct that references the latest versioned experiment spec and status for
// the given experiment, and any errors encountered while retrieving the
// experiment.
func Get(name string) (*types.Experiment, error) {
	if name == "" {
		return nil, errors.New("no experiment name provided")
	}

	c, err := store.NewConfig("experiment/" + name)
	if err != nil {
		return nil, fmt.Errorf("getting experiment: %w", err)
	}

	err = store.Get(c)
	if err != nil {
		return nil, fmt.Errorf("getting experiment %s from store: %w", name, err)
	}

	exp, err2 := types.DecodeExperimentFromConfig(*c)
	if err2 != nil {
		return nil, fmt.Errorf("decoding experiment from config: %w", err2)
	}

	return exp, nil
}

// reservedNames are the experiment names phenix or minimega reserve, in lower
// case, with the reason. An experiment runs in the minimega namespace of the
// same name, and its default base directory is a folder of the same name.
var reservedNames = map[string]string{ //nolint:gochecknoglobals // constant table
	ReservedName: "start and trigger take this name for every experiment",
	// stopping the experiment would clear minimega's default namespace
	"minimega": "it is a minimega namespace",
	// older phenix versions use this namespace to reach every cluster host
	"__phenix__": "it is a minimega namespace",
	".":          "it is a relative folder name",
	"..":         "it is a relative folder name",
}

// CheckReservedName returns an error that wraps ErrReservedName when phenix or
// minimega reserve the experiment name, in any letter case.
func CheckReservedName(name string) error {
	if reason, ok := reservedNames[strings.ToLower(name)]; ok {
		return fmt.Errorf("cannot use '%s' for experiment name: %w: %s", name, ErrReservedName, reason)
	}

	return nil
}

// validateName rejects experiment names phenix or minimega reserve.
func validateName(name string) error {
	if name == "" {
		return errors.New("no experiment name provided")
	}

	return CheckReservedName(name)
}

// createTopology reads the topology name for a new experiment, with read for the variables of an included topology
// file. A store that cannot read it gives an error that matches config.ErrStoreFailed.
func createTopology(name string, read types.IncludeReader) (ifaces.TopologySpec, error) {
	topoC, _ := store.NewConfig("topology/" + name)

	err := store.Get(topoC)
	if errors.Is(err, store.ErrNotExist) {
		return nil, errors.New("topology doesn't exist")
	}

	if err != nil {
		return nil, fmt.Errorf("getting topology %s: %w: %w", name, config.ErrStoreFailed, err)
	}

	topo, err := types.DecodeTopologyFromConfigWith(*topoC, read)
	if err != nil {
		return nil, fmt.Errorf("decoding topology from config: %w", err)
	}

	return topo, nil
}

// Create uses the provided arguments to create a new experiment. The
// `scenarioName` argument can be an empty string, in which case no scenario is
// used for the experiment. The `baseDir` argument can be an empty string, in
// which case the default value of `/phenix/experiments/{name}` is used for the
// experiment base directory. The configure stage of the apps stops when ctx is
// done, and then the error wraps the error of ctx. It returns any errors
// encountered while creating the experiment.
func Create(ctx context.Context, opts ...CreateOption) error {
	o := newCreateOptions(opts...)

	if err := validateName(o.name); err != nil {
		return err
	}

	if o.topology == "" {
		return errors.New("no topology name provided")
	}

	if len(o.defaultBridge) > MaxBridgeNameLength {
		return fmt.Errorf("default bridge name must be %d characters or less", MaxBridgeNameLength)
	}

	if err := checkCreateVLANRange(o.vlanMin, o.vlanMax); err != nil {
		return err
	}

	if err := validateCreateAnnotations(o.annotations, o.nodeAnnotations); err != nil {
		return err
	}

	var (
		kind       = "Experiment"
		apiVersion = version.StoredVersion[kind]
	)

	topo, err := createTopology(o.topology, o.includes)
	if err != nil {
		return err
	}

	// topo is the experiment's own copy; the topology config is not saved
	applyNodeAnnotations(topo, o.nodeAnnotations)

	meta := store.ConfigMetadata{ //nolint:exhaustruct // partial initialization
		Name: o.name,
		Annotations: map[string]string{
			"topology": o.topology,
		},
	}

	specMap := map[string]any{
		"experimentName": o.name,
		"baseDir":        o.baseDir,
		"deployMode":     o.deployMode,
		"defaultBridge":  o.defaultBridge,
		"topology":       topo,
	}

	if len(o.disabledApps) > 0 {
		plog.Info(plog.TypePhenixApp, fmt.Sprintf("Got disabled applications: %v", o.disabledApps))
	}

	if err = processCreateScenario(o.scenario, o.topology, o.disabledApps, &meta, specMap); err != nil {
		return err
	}

	for k, v := range o.annotations {
		if _, ok := meta.Annotations[k]; !ok {
			meta.Annotations[k] = v
		}
	}

	c := &store.Config{ //nolint:exhaustruct // partial initialization
		Version:   store.APIGroup + "/" + apiVersion,
		Kind:      kind,
		Metadata:  meta,
		Spec:      specMap,
		FilesRoot: o.baseDirRoot,
	}

	exp, err2 := types.DecodeExperimentFromConfig(*c)
	if err2 != nil {
		return fmt.Errorf("decoding experiment from config: %w", err2)
	}

	err = exp.Spec.SetVLANRange(o.vlanMin, o.vlanMax, false)
	if err != nil {
		return fmt.Errorf("setting vlan range: %w", err)
	}

	exp.Spec.VLANs().SetAliases(o.vlanAliases)
	exp.Spec.SetSchedule(o.schedules)
	exp.Spec.SetUseGREMesh(o.useGREMesh)

	c.Spec = structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)

	_, err = config.Create(
		config.CreateFromConfig(c),
		config.CreateWithValidation(),
		config.CreateWithContext(ctx),
	)
	if err != nil {
		return fmt.Errorf("creating experiment config: %w", err)
	}

	for _, hook := range hooks["create"] {
		hook("create", o.name)
	}

	return nil
}

func processCreateScenario(
	scenarioName, topologyName string,
	disabledApps []string,
	meta *store.ConfigMetadata,
	specMap map[string]any,
) error {
	if scenarioName == "" {
		return nil
	}

	scenarioC, _ := store.NewConfig("scenario/" + scenarioName)

	err := store.Get(scenarioC)
	if err != nil {
		return errors.New("scenario doesn't exist")
	}

	topo, ok := scenarioC.Metadata.Annotations["topology"]
	if !ok {
		return errors.New("topology annotation missing from scenario")
	}

	if !types.ScenarioHasTopology(topo, topologyName) {
		return fmt.Errorf("experiment/scenario topology mismatch for scenario %s", scenarioName)
	}

	plog.Info(plog.TypeSystem, "Creating custom scenario")

	scenario, err2 := types.MakeCustomScenarioFromConfig(*scenarioC, disabledApps)
	if err2 != nil {
		return fmt.Errorf("decoding scenario from config: %w", err2)
	}

	err = types.MergeScenariosForTopology(scenario, topologyName)
	if err != nil {
		return fmt.Errorf("merging scenarios: %w", err)
	}

	meta.Annotations["scenario"] = scenarioName
	specMap["scenario"] = scenario

	return nil
}

// Schedule applies the given scheduling algorithm to the stopped experiment
// with the given name, stores the schedule and returns the experiment with the
// scheduler's warnings about the schedule. The scheduler gives up once ctx is
// done or its limit (scheduler.BuiltinTimeout or scheduler.UserTimeout) has
// passed. It refuses an experiment that runs or that a live process starts,
// and an experiment that changed while it was scheduled (store.ErrConflict),
// so it never overwrites a change or a start made in the meantime.
func Schedule(ctx context.Context, opts ...ScheduleOption) (*types.Experiment, []string, error) {
	o := newScheduleOptions(opts...)

	c, _ := store.NewConfig("experiment/" + o.name)

	if err := store.Get(c); err != nil {
		return nil, nil, fmt.Errorf("getting experiment %s from store: %w", o.name, err)
	}

	exp, err := types.DecodeExperimentFromConfig(*c)
	if err != nil {
		return nil, nil, fmt.Errorf("decoding experiment from config: %w", err)
	}

	if exp.Running() {
		return nil, nil, fmt.Errorf("%w (started at: %s)", ErrExperimentRunning, exp.Status.StartTime())
	}

	if m := exp.Status.Starting(); StartMarkerLive(m) {
		return nil, nil, &StartingError{Name: o.name, Marker: m}
	}

	warnings, err := scheduler.Schedule(ctx, o.algorithm, exp.Spec)
	if err != nil {
		return nil, nil, fmt.Errorf("running scheduler algorithm: %w", err)
	}

	c.Spec = structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)
	c.IfRevision = c.Metadata.Revision

	err = store.Update(c)
	c.IfRevision = 0

	switch {
	case errors.Is(err, store.ErrConflict):
		return nil, nil, fmt.Errorf("experiment %s changed while it was scheduled, schedule it again: %w", o.name, err)
	case err != nil:
		return nil, nil, fmt.Errorf("updating experiment config: %w", err)
	}

	exp.Metadata = c.Metadata

	return exp, warnings, nil
}

// Start starts the experiment with the given name. It returns any errors
// encountered while starting the experiment.
//
//nolint:cyclop,funlen,gocyclo,maintidx // complex logic
func Start(ctx context.Context, opts ...StartOption) (err error) {
	o := newStartOptions(opts...)

	timer := newStartTimer(o.name, time.Now)
	defer timer.done()

	timer.begin("claim")

	c, exp, marker, err := claimStart(o.name)
	if err != nil {
		return err
	}

	// the store write that records the start clears the marker; every other return clears it here
	recorded := false

	defer func() {
		if recorded {
			return
		}

		if err := dropStartMarker(o.name, marker); err != nil {
			plog.Warn(plog.TypeSystem, "clearing experiment start marker", "exp", o.name, "err", err)
		}
	}()

	if o.vlanMin != 0 {
		exp.Spec.VLANs().SetMin(o.vlanMin)
	}

	if o.vlanMax != 0 {
		exp.Spec.VLANs().SetMax(o.vlanMax)
	}

	if vlans := exp.Spec.VLANs(); (o.vlanMin != 0 || o.vlanMax != 0) && vlans.Min() != 0 && vlans.Max() != 0 &&
		vlans.Min() > vlans.Max() {
		return fmt.Errorf(
			"%w: the start gives the VLAN range %d–%d, which is not lowest first", ErrInvalidVLANRange, vlans.Min(), vlans.Max(),
		)
	}

	// the startup app marks a VM do not boot when its first disk image is missing; the disk check still reports it
	booting := bootingVMs(exp.Spec)

	// the post-start work runs after Start returns, in finishStart
	background := o.errChan != nil && (!o.dryrun || !o.keepStopped)

	plan := newProgressPlan(OperationStart, startPhases(), startWork(exp, o.dryrun, background))
	rep := newProgressReporter(plan, o.progress, markStart(exp, marker))

	// a start that fails from here undoes the apps, such as the host taps of a pre-start tap app, and once minimega
	// has the experiment, clears its namespace
	launched := false

	defer func() {
		if err != nil {
			err = abortStart(exp, o.dryrun, launched, err)
		}
	}()

	timer.begin("pre-start-apps")

	preStart := app.PlannedApps(exp, app.Stage(app.ActionPreStart), app.DryRun(o.dryrun))
	rep.begin(PhasePreStartApps, len(preStart), firstApp(preStart))

	err = app.ApplyApps(
		ctx,
		exp,
		app.Stage(app.ActionPreStart),
		app.DryRun(o.dryrun),
		rep.appSteps(0),
	)
	if err != nil {
		return fmt.Errorf("applying apps to experiment: %w", err)
	}

	// a schedule stored by an older phenix or set by an app; the script writes each host as a bare argument
	if err := checkScriptSchedules(exp.Spec); err != nil {
		return err
	}

	// pre-start apps may change the drives, so the check comes after them and before minimega is told anything
	timer.begin("disk-check")

	prepare := prepareSteps
	if o.dryrun {
		prepare = prepareDryRunSteps
	}

	rep.begin(PhasePrepare, prepare, "disk-check")

	warnings, err := CheckDisks(ctx, exp.Spec, CheckAsWarnings(o.dryrun || o.mmErrAsWarn), checkBooting(booting))
	reportWarnings(ctx, exp.Metadata.Name, warnings)

	if err != nil {
		return err
	}

	timer.begin("scripts")
	rep.step(prepareScripts, "scripts", false)

	var (
		mmScript = fmt.Sprintf("%s/mm_files/%s.mm", exp.Spec.BaseDir(), exp.Spec.ExperimentName())
		ccScript = fmt.Sprintf(
			"%s/mm_files/%s-cc.mm",
			exp.Spec.BaseDir(),
			exp.Spec.ExperimentName(),
		)
	)

	// Init checks the stored values, but not those of phenix vm set or of a pre-start app
	if err := checkScriptValues(exp.Spec); err != nil {
		return err
	}

	if err := exp.Spec.StageInjections(ctx); err != nil {
		return fmt.Errorf("staging injections: %w", err)
	}

	err = tmpl.CreateFileFromTemplate("minimega_script.tmpl", scriptSpec(ctx, exp.Spec), mmScript)
	if err != nil {
		return fmt.Errorf("generating minimega script: %w", err)
	}

	if o.result != nil {
		o.result.MMScript = mmScript
	}

	if exp.Spec.Topology().HasCommands() {
		err = tmpl.CreateFileFromTemplate(
			"minimega_cc_script.tmpl",
			exp.Spec.Topology().Nodes(),
			ccScript,
		)
		if err != nil {
			return fmt.Errorf("generating minimega cc script: %w", err)
		}
	}

	var (
		delays = make(map[string]time.Duration)
		c2s    = make(map[string]map[string]bool)
	)

	if o.dryrun {
		exp.Status.SetVLANs(exp.Spec.VLANs().Aliases())
	} else {
		// Delete any snapshot files created by this headnode for this experiment
		// previously before starting the experiment. This way, cluster nodes that VMs
		// get scheduled on will pull the most up-to-date snapshot files.
		timer.begin("snapshot-cleanup")
		rep.step(prepareSnapshotCleanup, "snapshot-cleanup", false)

		err = deleteC2AndSnapshots(exp)
		if err != nil {
			return fmt.Errorf("deleting experiment snapshots and CC responses: %w", err)
		}

		timer.begin("minimega-script")
		rep.step(prepareMinimegaScript, "minimega-script", false)

		launched = true

		err = mm.ReadScriptFromFile(exp.Spec.ExperimentName(), mmScript)
		err = explainVLANInUse(ctx, exp.Spec.ExperimentName(), exp.Spec.VLANs().Aliases(), err)
		if err = mmStepFailed(ctx, o.mmErrAsWarn, "reading minimega script", err); err != nil {
			return err
		}

		launch := planLaunch(exp.Spec)
		delays, c2s = launch.delays, launch.c2s

		noteDelayed(ctx, "to be started by user", launch.userDelayed)
		noteDelayed(ctx, "will be started when C2 is active on other VMs", launch.c2Delayed)
		noteDelayed(ctx, "will be started after a set time", launch.timerDelayed)

		timer.begin("launch")
		rep.begin(PhaseLaunchVMs, len(launch.vms), "launch")

		stopPolling := pollLaunch(ctx, exp.Spec.ExperimentName(), launch.vms, rep, launchPollInterval)
		launchErr := mm.LaunchVMs(exp.Spec.ExperimentName())

		stopPolling()

		if err = mmStepFailed(ctx, o.mmErrAsWarn, "launching experiment VMs", launchErr); err != nil {
			return err
		}

		timer.begin("vm-start")
		rep.begin(PhaseStartVMs, startVMSteps(exp), "vm-start")

		// A failed launch, also as a warning, sends no vm start.
		if launchErr == nil {
			err = mm.StartLaunchedVMs(exp.Spec.ExperimentName(), launch.start...)
			if err = mmStepFailed(ctx, o.mmErrAsWarn, "launching experiment VMs", err); err != nil {
				return err
			}
		}

		// Creating experiment bridge after launching VMs to ensure the bridge
		// already exists in minimega (and OVS) before creating GRE tunnels between
		// them. This cannot be done as part of the minimega script template since
		// the VM taps (and thus bridges) do not get created until the overall
		// minimega namespace is launched.
		next := 1

		if exp.Spec.UseGREMesh() {
			timer.begin("bridge")
			rep.step(next, "bridge", false)

			next++

			err = mm.CreateBridge(mm.NS(exp.Metadata.Name), mm.Bridge(exp.Spec.DefaultBridge()))
			if err = mmStepFailed(ctx, o.mmErrAsWarn, "creating experiment bridge", err); err != nil {
				return err
			}
		}

		timer.begin("vm-hosts-and-vlans")
		rep.step(next, "vm-hosts-and-vlans", false)

		exp.Status.SetSchedule(mm.GetVMHosts(mm.NS(exp.Spec.ExperimentName())))

		var vlans map[string]int
		vlans, err = mm.GetVLANs(mm.NS(exp.Spec.ExperimentName()))
		if err != nil {
			return fmt.Errorf("processing experiment VLANs: %w", err)
		}

		exp.Status.SetVLANs(vlans)
	}

	// Like the GRE bridge, the post-launch apps run once minimega has made the
	// experiment bridge, placed the VMs on hosts and given the VLANs their IDs,
	// and before the wait for the delayed VMs, which can depend on their work.
	timer.begin("post-launch-apps")

	launchSteps, postLaunch := postLaunchSteps(exp, o.dryrun, background)
	rep.begin(PhasePostLaunchApps, launchSteps, firstApp(postLaunch))

	err = app.ApplyApps(ctx, exp, app.Stage(app.ActionPostLaunch), app.DryRun(o.dryrun), rep.appSteps(0))
	if err != nil {
		return fmt.Errorf("applying apps to experiment: %w", err)
	}

	now := time.Now()
	start := now.Format(time.RFC3339)

	if o.dryrun {
		start += "-DRYRUN"
	}

	steps := pendingSteps{ccScript: ccScript, delays: delays, c2s: c2s, postStart: true, persist: false}

	exp.Status.SetInterrupted("")
	exp.Status.SetDelayedStarts(nil, nil, false)

	if !background {
		if _, err := afterLaunch(ctx, exp, o.dryrun, steps, timer, rep, ownedWhileStarting); err != nil {
			return err
		}

		if o.dryrun && o.keepStopped {
			rep.finish()

			return nil
		}
	} else if !o.dryrun && steps.delayed() {
		// the experiment is stored as started before its delayed VMs start, so
		// they are recorded for a restarted phenix to resume (see ResumeStart)
		steps.persist = true
		exp.Status.SetDelayedStarts(dueTimes(now, delays), c2s, true)
	}

	exp.Status.SetStartTime(start)

	var none ifaces.StartMarker

	exp.Status.SetStarting(none)

	timer.begin("record")

	if background && !o.dryrun {
		rep.step(len(postLaunch), "record", false)
	}

	c.Spec = structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)
	c.Status = structs.MapDefaultCase(exp.Status, structs.CASESNAKE)

	err = store.Update(c)
	if err != nil {
		return fmt.Errorf("updating experiment config: %w", err)
	}

	recorded = true

	// the store no longer holds the start marker
	rep.stopMarking()

	if background {
		go finishStart(ctx, exp, o.dryrun, steps, o.errChan, rep)
	}

	for _, hook := range hooks["start"] {
		hook("start", o.name)
	}

	if !background {
		rep.finish()
	}

	return nil
}

// scriptSchedules returns the schedules of spec that the minimega script can hold: those of the topology's nodes, but
// for the external ones.
func scriptSchedules(spec ifaces.ExperimentSpec) map[string]string {
	stored, schedules := spec.Schedules(), make(map[string]string)

	for _, node := range spec.Topology().Nodes() {
		if node.External() {
			continue
		}

		if host, ok := stored[node.General().Hostname()]; ok {
			schedules[node.General().Hostname()] = host
		}
	}

	return schedules
}

// unknownHostMessage is logged for each scheduled host whose name in minimega scriptSpec cannot tell.
const unknownHostMessage = "VMs are scheduled on a host that is not one host of the cluster, or that did not answer"

// scriptSpec returns spec as the minimega script needs it. A schedule can hold a host name without the hostname
// suffixes, as phenix lists the hosts, but minimega takes only its own name for the host. spec stays as it is.
func scriptSpec(ctx context.Context, spec ifaces.ExperimentSpec) ifaces.ExperimentSpec {
	stored, ok := spec.(*v1.ExperimentSpec)
	if !ok || common.HostnameSuffixes == "" {
		return spec
	}

	schedules := scriptSchedules(spec)
	maps.DeleteFunc(schedules, func(_, host string) bool { return host == "" })

	if len(schedules) == 0 {
		return spec
	}

	hosts, _, err := mm.GetClusterHostsObserved(ctx, false, false)
	if err != nil {
		plog.Warn(plog.TypeSystem, "reading minimega's host names for the VM schedules",
			"exp", stored.ExperimentName(), "err", err)

		return spec
	}

	unknown := make(map[string][]string)

	for _, vm := range slices.Sorted(maps.Keys(schedules)) {
		name := hosts.OwnName(schedules[vm])
		schedules[vm] = name

		// minimega takes localhost as its own node
		if name != "localhost" && !slices.ContainsFunc(hosts, func(h mm.Host) bool { return h.OwnName == name }) {
			unknown[name] = append(unknown[name], vm)
		}
	}

	for _, host := range slices.Sorted(maps.Keys(unknown)) {
		plog.Warn(plog.TypeSystem, unknownHostMessage, "exp", stored.ExperimentName(), "host", host, "vms", unknown[host])
	}

	script := *stored
	script.SetSchedule(schedules)

	return &script
}

// mmStepFailed handles err from a minimega step of Start: it returns err wrapped with step, or with asWarn
// records err as warnings on ctx and returns nil.
func mmStepFailed(ctx context.Context, asWarn bool, step string, err error) error {
	if err == nil {
		return nil
	}

	if !asWarn {
		return fmt.Errorf("%s: %w", step, err)
	}

	merr := &multierror.Error{} //nolint:exhaustruct // library struct
	if errors.As(err, &merr) {
		notes.AddWarnings(ctx, false, merr.Errors...)
	} else {
		notes.AddWarnings(ctx, false, err)
	}

	return nil
}

// noteDelayed adds one info note, which is also logged, that counts and lists the VMs of one type of delayed start;
// it adds nothing when vms is empty.
func noteDelayed(ctx context.Context, how string, vms []string) {
	if len(vms) == 0 {
		return
	}

	noun := "VMs"
	if len(vms) == 1 {
		noun = "VM"
	}

	notes.AddInfo(ctx, true, fmt.Sprintf("%d %s delayed - %s: %s", len(vms), noun, how, strings.Join(vms, ", ")))
}

// startStep is a step of Start that runs after the VMs launch.
type startStep int

const (
	stepC2Script startStep = iota + 1
	stepDelayedVMs
	stepPostStartApps
)

// ownedWhileStarting is the ownership check of a start that has not returned: its start marker keeps other starts
// and stops out, so it always owns the experiment.
func ownedWhileStarting() bool { return true }

// afterLaunch runs Start's steps after the VMs launch and returns the step that failed and its error; with
// steps.persist it updates the status's pending starts as delayed VMs start and post-start apps finish. timer and
// rep, which can be nil, record the time of each step and report the post-start-apps phase. owns reports whether
// the start still owns the experiment; the delayed VMs and the post-start apps start only while it does.
func afterLaunch(
	ctx context.Context, exp *types.Experiment, dryrun bool, steps pendingSteps, timer *startTimer,
	rep *progressReporter, owns func() bool,
) (startStep, error) {
	c2, apps := postStartSteps(exp, dryrun, steps.ccScript != "", steps.postStart)

	first := firstApp(apps)
	if c2 > 0 {
		first = "c2-script"
	}

	rep.begin(PhasePostStartApps, c2+len(apps), first)

	if !dryrun {
		timer.begin("c2-script")

		if steps.ccScript != "" && exp.Spec.Topology().HasCommands() {
			if err := mm.ReadC2ScriptFromFile(exp.Spec.ExperimentName(), steps.ccScript); err != nil {
				return stepC2Script, fmt.Errorf("reading minimega cc script: %w", err)
			}
		}

		var started func(host string)

		if steps.persist {
			name, start := exp.Metadata.Name, exp.Status.StartTime()
			started = func(host string) { delayedVMStarted(name, start, host) }
		}

		timer.begin("delayed-vms")

		if steps.delayed() {
			rep.step(c2, "delayed-vms", false)
		}

		err := handleDelayedVMs(ctx, exp.Spec.ExperimentName(), steps.delays, steps.c2s, c2CheckInterval, started, owns)
		if err != nil {
			return stepDelayedVMs, fmt.Errorf("handling delayed VMs: %w", err)
		}

		if steps.persist {
			setPending(exp, nil, nil, steps.postStart)
		}
	}

	if steps.postStart {
		timer.begin("post-start-apps")

		if !owns() {
			return stepPostStartApps, errStartSuperseded
		}

		if err := app.ApplyApps(ctx, exp, app.Stage(app.ActionPostStart), app.DryRun(dryrun), rep.appSteps(c2)); err != nil {
			return stepPostStartApps, fmt.Errorf("applying apps to experiment: %w", err)
		}
	}

	if steps.persist {
		setPending(exp, nil, nil, false)
	}

	return 0, nil
}

// abortStart undoes a Start that failed with err after the pre-start apps began: it runs the apps'
// cleanup, then clears the namespace when minimega has the experiment. It returns err, with any error
// of the undo added.
func abortStart(exp *types.Experiment, dryrun, launched bool, err error) error {
	var errs []error

	if err := app.ApplyApps(context.Background(), exp, app.Stage(app.ActionCleanup), app.DryRun(dryrun)); err != nil {
		errs = append(errs, fmt.Errorf("cleaning up app experiments: %w", err))
	}

	if launched {
		if err := mm.ClearNamespace(exp.Spec.ExperimentName()); err != nil {
			errs = append(errs, fmt.Errorf("killing experiment VMs: %w", err))
		}
	}

	if len(errs) == 0 {
		return err
	}

	return multierror.Append(err, errs...)
}

// Stop stops the named experiment, deleting injection snapshots by default and its own bridge in the auto bridge mode
// (see deleteOwnBridge). When minimega cannot kill its VMs it stays running and the error wraps ErrTeardownFailed, or
// StopWithForce marks it stopped with a warning on ctx (see notes) that wraps ErrTeardownFailed. The stored status
// holds its stop marker and progress. When ctx is done during the cleanup apps, Stop stops them, leaves the VMs and
// returns an error that wraps the error of ctx; when all the cleanup apps finished, Stop does the full stop.
//
//nolint:funlen // one step after the other
func Stop(ctx context.Context, name string, opts ...StopOption) error {
	o := newStopOptions(opts...)

	var err error
	c, _ := store.NewConfig("experiment/" + name)

	err = store.Get(c)
	if err != nil {
		return fmt.Errorf("getting experiment %s from store: %w", name, notFound(err))
	}

	exp, err2 := types.DecodeExperimentFromConfig(*c)
	if err2 != nil {
		return fmt.Errorf("decoding experiment from config: %w", err2)
	}

	if !exp.Running() {
		// the start time is stored only when the start ends, so a start in progress reads as stopped
		if m := exp.Status.Starting(); StartMarkerLive(m) {
			return &StartingError{Name: name, Marker: m}
		}

		return ErrStopNotRunning
	}

	dryrun := exp.DryRun()

	marker := newStartMarker(time.Now())
	plan := newProgressPlan(OperationStop, stopPhases(), stopWork(exp, dryrun, o.keepInjectionSnapshots))
	rep := newProgressReporter(plan, o.progress, markStop(exp, marker))

	// the store write that records the stop clears the marker; it stays when that write fails
	recorded := false

	defer func() {
		if recorded {
			return
		}

		if err := dropStopMarker(name, marker); err != nil {
			plog.Warn(plog.TypeSystem, "clearing experiment stop marker", "exp", name, "err", err)
		}
	}()

	var errs error

	cleanup := app.PlannedApps(exp, app.Stage(app.ActionCleanup), app.DryRun(dryrun))
	rep.begin(PhaseCleanupApps, len(cleanup), firstApp(cleanup))

	err = app.ApplyApps(
		ctx,
		exp,
		app.Stage(app.ActionCleanup),
		app.DryRun(dryrun),
		rep.appSteps(0),
	)
	if err != nil {
		errs = multierror.Append(errs, fmt.Errorf("cleaning up app experiments: %w", err))
	}

	if ctxErr := ctx.Err(); err != nil && ctxErr != nil {
		if !errors.Is(errs, ctxErr) {
			errs = multierror.Append(errs, ctxErr)
		}

		return fmt.Errorf("stop of experiment %s canceled, so its VMs still run: %w", name, errs)
	}

	stopped := true

	if !dryrun {
		for _, hook := range hooks["pre-stop"] {
			hook("pre-stop", name)
		}

		killed, err := stopVMsAndDeleteSnapshots(exp, o.keepInjectionSnapshots, rep)

		// the cleanup phase deletes the snapshots, unless it keeps them, then the bridge, then records the stop
		bridge := 1
		if o.keepInjectionSnapshots {
			bridge = 0
		}

		switch {
		case killed:
			if err != nil {
				errs = multierror.Append(errs, err)
			}

			rep.step(bridge, "bridge", false)

			if err := deleteOwnBridge(exp); err != nil {
				errs = multierror.Append(errs, err)
			}
		case o.force:
			reportWarnings(ctx, name, []error{fmt.Errorf(
				"phenix marked experiment %s stopped, but minimega could not kill its VMs: "+
					"clear the VMs of namespace %s in minimega by hand: %w",
				name, exp.Spec.ExperimentName(), err,
			)})
		default:
			stopped = false
			errs = multierror.Append(errs, err)
		}

		rep.step(bridge+1, "record", false)
	} else {
		rep.begin(PhaseCleanup, stopCleanupSteps(true, o.keepInjectionSnapshots), "record")
	}

	if stopped {
		exp.Status.SetStartTime("")
		exp.Status.SetDelayedStarts(nil, nil, false)
		exp.Status.SetInterrupted("")
	}

	var none ifaces.StopMarker

	exp.Status.SetStopping(none)

	c.Spec = structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)
	c.Status = structs.MapDefaultCase(exp.Status, structs.CASESNAKE)

	unlock := lockStatus(name)
	err = store.Update(c)

	unlock()

	if err != nil {
		errs = multierror.Append(errs, fmt.Errorf("updating experiment config: %w", err))
	} else {
		recorded = true
	}

	if stopped {
		for _, hook := range hooks["stop"] {
			hook("stop", name)
		}
	}

	return errs
}

// stopVMsAndDeleteSnapshots kills the experiment's VMs in the stop-vms phase of rep, then deletes their injection
// snapshots, unless keepSnapshots, in the cleanup phase; it returns false and an error wrapping ErrTeardownFailed when
// the VMs could not be killed.
func stopVMsAndDeleteSnapshots(exp *types.Experiment, keepSnapshots bool, rep *progressReporter) (bool, error) {
	// one step: minimega gives no count, and a read of the namespace while it is cleared can create it again
	rep.begin(PhaseStopVMs, 1, "clear-namespace")

	err := mm.ClearNamespace(exp.Spec.ExperimentName())

	steps := stopCleanupSteps(false, keepSnapshots)

	if err != nil {
		rep.begin(PhaseCleanup, steps, "")

		return false, fmt.Errorf("%w: %w", ErrTeardownFailed, err)
	}

	if keepSnapshots {
		rep.begin(PhaseCleanup, steps, "bridge")

		return true, nil
	}

	rep.begin(PhaseCleanup, steps, "snapshots")

	err = deleteSnapshots(exp)
	if err != nil {
		return true, fmt.Errorf("deleting experiment snapshots: %w", err)
	}

	return true, nil
}

// Running reports whether the experiment is running. Check it before asking
// minimega about an experiment that may be stopped: any command sent to a
// namespace creates it if it doesn't exist, and a namespace keeps the cluster
// hosts it was created with, which the experiment's next start would reuse.
func Running(name string) bool {
	var err error
	c, _ := store.NewConfig("experiment/" + name)

	err = store.Get(c)
	if err != nil {
		return false
	}

	exp, err2 := types.DecodeExperimentFromConfig(*c)
	if err2 != nil {
		return false
	}

	return exp.Running()
}

func Save(opts ...SaveOption) error {
	o := newSaveOptions(opts...)

	if o.name == "" {
		return errors.New("experiment name required")
	}

	c, _ := store.NewConfig("experiment/" + o.name)

	err := store.Get(c)
	if err != nil {
		return fmt.Errorf("getting experiment %s from store: %w", o.name, err)
	}

	if o.spec != nil {
		c.Spec = structs.MapDefaultCase(o.spec, structs.CASESNAKE)
	}

	err = store.Update(c)
	if err != nil {
		return fmt.Errorf("saving experiment config: %w", err)
	}

	return nil
}

// SaveStopped stores the spec and the annotations of exp, and keeps the stored
// status. The error wraps ErrUpdateRunning or ErrExperimentStarting when the
// stored experiment runs, starts or stops, and store.ErrConflict when it
// changes before the write. Then it stores nothing.
func SaveStopped(exp *types.Experiment) error {
	name := exp.Metadata.Name
	c, _ := store.NewConfig("experiment/" + name)

	if err := store.Get(c); err != nil {
		return fmt.Errorf("getting experiment %s from store: %w", name, err)
	}

	if err := hookReplace(c); err != nil {
		return err
	}

	c.Metadata.Annotations = exp.Metadata.Annotations
	c.Spec = structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)
	c.IfRevision = c.Metadata.Revision

	if err := store.Update(c); err != nil {
		return fmt.Errorf("saving experiment config: %w", err)
	}

	return nil
}

// Reconfigure executes the 'configure' stage for all apps the given experiment
// is configured to use. It returns any errors encountered while reconfiguring
// the experiment.
//
// Reconfigure is intended to be called after an experiment's stored topology,
// scenario, or deployment settings have changed (e.g. via the config or
// workflow APIs), not as a general on-demand debugging tool. Unlike
// Trigger(ctx, name, app.ActionConfigure), it: refuses to run against an
// experiment that runs, starts or stops, also when that begins during the
// stage (ErrUpdateRunning or ErrExperimentStarting), and fails with
// store.ErrConflict when it changes in another way as it is stored; persists
// the experiment via config.Update so config validation and any registered config hooks run;
// and always applies to every app, without support for filtering to specific apps. Use Trigger for manually re-running a single
// app's (or apps') configure hook on demand, e.g. for debugging. The configure
// stage stops when ctx is done, and then the error wraps the error of ctx.
func Reconfigure(ctx context.Context, name string) error {
	var err error
	c, _ := store.NewConfig("experiment/" + name)

	err = store.Get(c)
	if err != nil {
		return fmt.Errorf("getting experiment %s from store: %w", name, err)
	}

	exp, err2 := types.DecodeExperimentFromConfig(*c)
	if err2 != nil {
		return fmt.Errorf("decoding experiment from config: %w", err2)
	}

	if err := hookReplace(c); err != nil {
		return err
	}

	err = app.ApplyApps(ctx, exp, app.Stage(app.ActionConfigure))
	if err != nil {
		return fmt.Errorf("configuring apps for experiment: %w", err)
	}

	c.Spec = structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)

	err = config.Update(c.FullName(), c)
	if errors.Is(err, store.ErrConflict) {
		if busy := storedBusy(name); busy != nil {
			return busy
		}
	}

	if err != nil {
		return fmt.Errorf("updating experiment config: %w", err)
	}

	return nil
}

// storedBusy is the error of hookReplace for the stored experiment name, or nil
// when it is not busy or cannot be read.
func storedBusy(name string) error {
	c, _ := store.NewConfig("experiment/" + name)

	if err := store.Get(c); err != nil {
		return nil //nolint:nilerr // the caller has an error of its own
	}

	return hookReplace(c)
}

// Trigger executes the given lifecycle stage for the selected apps in an
// experiment. If no apps are passed, the stage is triggered for all apps.
//
// Trigger is intended for manually invoking a lifecycle stage for a specific
// app (or apps) on demand, e.g. for debugging. For the 'configure' stage in
// particular, it is not a replacement for Reconfigure: Trigger doesn't
// validate the experiment config, run config hooks, or refuse to run against
// a running experiment. Use Reconfigure
// after an experiment's stored topology, scenario, or deployment settings
// have changed.
//
// After a stage other than running, Trigger stores only what the stage changed
// (see types.Experiment.SaveChanges), so it keeps a start, a stop or a config
// update that another process stored during the stage, where Reconfigure stores
// nothing and fails. It has these limits:
//   - A start or a stop that is still in progress writes the whole experiment
//     when it ends. It can replace what Trigger stored.
//   - Where the stage and another process changed the same app status or
//     annotation, Trigger stores the value of the stage. With several apps, this
//     includes a change stored after the stage of an app ended, because the save
//     after the last app writes again each status that an earlier app changed.
//   - A scenario app that ends its post-start stage writes its whole own status,
//     or removes it, also when the stage did not change it.
//
// When the stage and another process changed the spec in different ways,
// Trigger keeps the stored spec, stores the other changes of the stage, and
// returns an error that wraps store.ErrConflict. When the experiment changes on
// each attempt to save, SaveChanges stores nothing, and the error also wraps
// store.ErrConflict.
//
// When an app fails at the cleanup stage, Trigger still stores what the stage
// changed, as Stop does, so the apps that cleaned up keep their changes and
// leave the cleanup queue.
//
// When another stage fails, or ctx is done, Trigger stores no spec or annotation
// change. The store keeps the running flag and the cleanup flag of each scenario
// app that ran. Except for configure, it also keeps the status that each of them
// changed. It keeps no other change of an app, such as one of the VLANs or of
// the status of another app, also when that app succeeded and a later app failed.
func Trigger(ctx context.Context, name string, stage app.Action, apps ...string) error {
	if !stage.Valid() {
		return fmt.Errorf("invalid app lifecycle stage %q", stage)
	}

	c, err := store.NewConfig("experiment/" + name)
	if err != nil {
		return fmt.Errorf("creating experiment config for %s: %w", name, err)
	}

	err = store.Get(c)
	if err != nil {
		return fmt.Errorf("getting experiment %s from store: %w", name, err)
	}

	exp, err2 := types.DecodeExperimentFromConfig(*c)
	if err2 != nil {
		return fmt.Errorf("decoding experiment from config: %w", err2)
	}

	if stage == app.ActionRunning && !exp.Running() {
		return errors.New("experiment is not running")
	}

	if err := validateTriggerApps(exp, stage, apps); err != nil {
		return err
	}

	base, err := exp.Snapshot()
	if err != nil {
		return fmt.Errorf("reading experiment before triggering %s stage: %w", stage, err)
	}

	err = app.ApplyApps(
		ctx,
		exp,
		app.Stage(stage),
		app.FilterApp(apps...),
		app.Trigger(),
		app.DryRun(exp.DryRun()),
	)
	if err != nil {
		err = fmt.Errorf("triggering %s stage for experiment apps: %w", stage, err)

		if stage == app.ActionCleanup && ctx.Err() == nil {
			if saveErr := exp.SaveChanges(base); saveErr != nil {
				err = errors.Join(err, fmt.Errorf("saving experiment after triggering %s stage: %w", stage, saveErr))
			}
		}

		return err
	}

	// Running-stage apps persist their status as they execute and reload the
	// experiment between apps.
	if stage == app.ActionRunning {
		return nil
	}

	if err := exp.SaveChanges(base); err != nil {
		return fmt.Errorf("saving experiment after triggering %s stage: %w", stage, err)
	}

	return nil
}

// validateTriggerApps ensures the given apps are part of the experiment and
// that the requested lifecycle stage is applicable to each of them. If no
// apps are given (meaning "all apps"), it instead ensures at least one app in
// the experiment supports the requested stage.
func validateTriggerApps(exp *types.Experiment, stage app.Action, apps []string) error {
	if len(apps) == 0 {
		for _, name := range app.ExperimentApps(exp) {
			if app.StageApplicable(stage, name) {
				return nil
			}
		}

		return fmt.Errorf(
			"the %s stage is not applicable for any app in experiment %s",
			stage,
			exp.Metadata.Name,
		)
	}

	known := make(map[string]struct{})
	for _, name := range app.ExperimentApps(exp) {
		known[name] = struct{}{}
	}

	for _, name := range apps {
		if _, ok := known[name]; !ok {
			return fmt.Errorf(
				"app %s is not part of experiment %s",
				name,
				exp.Metadata.Name,
			)
		}

		if !app.StageApplicable(stage, name) {
			return fmt.Errorf(
				"the %s stage is not applicable for app %s",
				stage,
				name,
			)
		}
	}

	return nil
}

// Delete deletes the stopped experiment name: it clears the experiment's
// minimega namespace, so VMs a failed or racing stop left behind do not outlive
// it, then deletes its config, then its files. While it deletes, it holds the
// start marker of this process in the experiment's status, so a start in this
// or another phenix process cannot race it, and it refuses an experiment that
// another live process starts (an error wrapping ErrExperimentStarting). When
// minimega cannot clear the namespace, or ctx (see DeleteWithContext) is done
// before the clear is sent, the experiment stays. A delete through the web API
// passes DeleteWithBaseDirInside. Once the config is gone, it logs the time of
// each step and the total at info level.
func Delete(name string, opts ...DeleteOption) error {
	o := newDeleteOptions(opts...)
	begun := time.Now()

	if Running(name) {
		return ErrDeleteRunning
	}

	_, err := config.Get("experiment/" + name)
	if err != nil {
		return fmt.Errorf("getting experiment %s: %w", name, notFound(err))
	}

	// Running is false during a start until the start time is saved, so the start marker tells of a start in
	// progress; storing ours keeps a new start out until the delete is done.
	c, _, marker, err := claimStart(name)

	switch {
	case errors.Is(err, ErrExperimentRunning):
		return ErrDeleteRunning
	case err != nil:
		return fmt.Errorf("deleting experiment %s: %w", name, err)
	}

	// the experiment stays, so it must not stay marked as starting
	release := func() {
		if dropErr := dropStartMarker(name, marker); dropErr != nil {
			plog.Warn(plog.TypeSystem, "clearing experiment start marker", "exp", name, "err", dropErr)
		}
	}

	err = clearDeletedNamespace(o.ctx, name)
	if err != nil {
		release()

		return fmt.Errorf("clearing minimega namespace of experiment %s: %w", name, err)
	}

	// The delete config hook (see hookDelete) deletes the experiment's files
	// after the store deletes the config, so its error comes once the config is gone.
	var times deleteTimes

	// at the revision of the marker, so nothing that changed the experiment since is lost
	err = config.DeleteAtRevision(
		"experiment/"+name, c.Metadata.Revision,
		config.DeleteWithFilesRoot(o.baseDirRoot),
		config.DeleteWithContext(withDeleteTimes(context.Background(), &times)),
	)
	if err != nil {
		if _, getErr := config.Get("experiment/" + name); !errors.Is(getErr, store.ErrNotExist) {
			release()

			return fmt.Errorf("deleting experiment %s: %w", name, err)
		}
	}

	stored := time.Now()

	for _, hook := range hooks["delete"] {
		hook("delete", name)
	}

	logDeleted(name, begun, stored, times)

	if err != nil {
		return fmt.Errorf("deleting experiment %s: %w: %w", name, ErrDeleteCleanup, err)
	}

	return nil
}

// clearDeletedNamespace clears the minimega namespace of the experiment name
// that Delete deletes. It clears nothing for a name phenix or minimega reserve
// (see CheckReservedName), which an experiment can still have through a config
// update: `clear namespace all` would clear every experiment's namespace. A
// namespace minimega does not know, the normal case for a stopped experiment,
// and a minimega that is not running, so has no namespace to clear, are no error.
func clearDeletedNamespace(ctx context.Context, name string) error {
	if reservedErr := CheckReservedName(name); reservedErr != nil {
		plog.Warn(plog.TypeSystem, "not clearing the minimega namespace of the deleted experiment",
			"exp", name, "reason", reservedErr)

		return nil
	}

	err := mm.ClearNamespaceContext(ctx, name)

	switch {
	case err == nil:
		return nil
	case strings.Contains(err.Error(), "unknown namespace"):
		return nil
	case minimegaNotRunning(err):
		plog.Debug(plog.TypeSystem, "minimega is not running, so the deleted experiment has no namespace to clear",
			"exp", name, "err", err)

		return nil
	}

	return err //nolint:wrapcheck // Delete wraps it
}

// minimegaNotRunning reports whether err, of a minimega command, tells that
// phenix could not dial minimega because no minimega listens on its socket: the
// socket is missing, or is a stale one minimega left when it stopped.
func minimegaNotRunning(err error) bool {
	text := err.Error()

	return strings.Contains(text, "unable to dial") &&
		(strings.Contains(text, syscall.ENOENT.Error()) || strings.Contains(text, syscall.ECONNREFUSED.Error()))
}

// FilesObserved lists the experiment's files matching filter, also reporting
// when the listing was read from minimega, with the capture format of each
// headnode file, read once for each listing. The listing may be a few seconds old (see
// file.InvalidateExperimentFiles). It fails, rather than give a partial
// listing, as file.GetExperimentFilesObserved does.
func FilesObserved(ctx context.Context, name, filter string) (file.Files, freshness.Observation, error) {
	return file.GetExperimentFilesObserved(ctx, name, filter) //nolint:wrapcheck // passthrough
}

// InvalidateFiles makes the next FilesObserved call list the experiment's files anew,
// for after phenix changes them.
func InvalidateFiles(name string) {
	file.InvalidateExperimentFiles(name)
}

// LocalFile returns the headnode path of one of the experiment's files, by its
// path relative to the experiment's files directory as listed (see
// FilesObserved), copying it to the headnode first if only a mesh node has it.
// It refuses a capture file a running capture still writes (a
// *CaptureWritingError, which wraps mm.ErrCaptureExists). ctx bounds its
// minimega calls.
func LocalFile(ctx context.Context, name, filePath string) (string, error) {
	clean, err := cleanFilePath(filePath)
	if err != nil {
		return "", err
	}

	err = captureChecker(ctx, name)(clean)
	if err != nil {
		return "", err
	}

	return fetchFile(name, clean)
}

func deleteC2AndSnapshots(exp *types.Experiment) error {
	expName := exp.Metadata.Name
	c2Path := expName + "/miniccc_responses"

	err := file.DeleteFile(c2Path)
	if err != nil {
		return fmt.Errorf("deleting CC responses for experiment %s: %w", expName, err)
	}

	return deleteSnapshots(exp)
}

func deleteSnapshots(exp *types.Experiment) error {
	// Snapshot naming convention is as follows:
	//   {hostname}_{experiment_name}_{vm_name}_snapshot
	// Now, we *could* use {hostname}_{experiment_name}_*_snapshot as the deletion
	// filter to delete all the VMs for a given experiment on a given headnode,
	// but... if another experiment has a similar name but with an underscore in
	// it, we may accidentally end up deleting those snapshots as well. For
	// example, lets say we have two experiments in phenix, one named "foo" and
	// the other named "foo_bar". Using the deletion filter above, if we went to
	// delete snapshots for experiment "foo" we would also delete the snapshots
	// for experiment "foo_bar". As such, the safest bet is to loop through all
	// the VMs in an experiment and delete the snapshots one by one. Note that by
	// including the hostname we ensure that only snapshots created for
	// experiments by this headnode get deleted. This is important when multiple
	// headnodes exist for a single minimega cluster.
	//
	// The snapshots are deleted together, by their exact names (see
	// file.DeleteExistingFiles).
	var (
		expName   = exp.Metadata.Name
		headnode  = mm.Headnode()
		snapshots []string
	)

	for _, node := range exp.Spec.Topology().Nodes() {
		if node.External() {
			continue
		}

		hostname := node.General().Hostname()
		snapshots = append(snapshots, fmt.Sprintf("%s_%s_%s_snapshot", headnode, expName, hostname))
	}

	err := file.DeleteExistingFiles(snapshots)
	if err != nil {
		return fmt.Errorf("deleting snapshot files for experiment %s: %w", expName, err)
	}

	return nil
}

// handleDelayedVMs starts the delayed VMs of namespace ns as their delays end, checking the C2 clients every
// c2Check, and calls started, when it is not nil, with each VM it started. It starts a VM, or clears the namespace
// after an error, only while owns reports that the start owns the experiment, and stops waiting once it does not.
func handleDelayedVMs(
	ctx context.Context,
	ns string,
	delays map[string]time.Duration,
	c2s map[string]map[string]bool,
	c2Check time.Duration,
	started func(host string),
	owns func() bool,
) error {
	if len(delays) == 0 && len(c2s) == 0 {
		return nil
	}

	notes.AddInfo(ctx, true, "Waiting for delayed VMs to be started...")

	var (
		wg      sync.WaitGroup
		errChan = make(chan error, len(delays)+len(c2s))
	)

	for host, delay := range delays {
		wg.Add(1)

		go func(host string, delay time.Duration) {
			defer wg.Done()
			if err := waitForTimeDelay(ctx, ns, host, delay, started, owns); err != nil {
				errChan <- err
			}
		}(host, delay)
	}

	if len(c2s) > 0 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			// at most one error per C2-delayed VM, so errChan has room for them
			for _, err := range waitForC2(ctx, ns, c2s, c2Check, started, owns) {
				errChan <- err
			}
		}()
	}

	wg.Wait()
	close(errChan)

	var errs error
	for err := range errChan {
		errs = multierror.Append(errs, err)
	}

	if errs != nil {
		// If the context was canceled, the experiment is already being (or is
		// about to be) stopped elsewhere (e.g. a user requested the experiment
		// be stopped while delayed VMs were still pending). That in-progress
		// stop already owns tearing down the namespace, so clearing it here too
		// would race with it and can delete resources (such as taps created by
		// the tap app) out from under that cleanup. A start that no longer
		// owns the experiment must not clear the namespace of a later start.
		if errors.Is(ctx.Err(), context.Canceled) || !owns() {
			return errs //nolint:wrapcheck // returning multierror
		}

		err2 := mm.ClearNamespace(ns)
		if err2 != nil {
			errs = multierror.Append(errs, fmt.Errorf("killing experiment VMs: %w", err2))
		}

		return errs //nolint:wrapcheck // returning multierror
	}

	return nil
}

func waitForTimeDelay(
	ctx context.Context, ns, host string, delay time.Duration, started func(string), owns func() bool,
) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		if !owns() {
			return errStartSuperseded
		}

		cmd := mmcli.NewNamespacedCommand(ns)
		cmd.Command = "vm start " + host

		err := mmcli.ErrorResponse(mmcli.Run(cmd))
		if err != nil {
			return NewDelayedVMError(host, err, "starting VM %s", host)
		}

		if started != nil {
			started(host)
		}

		notes.AddInfo(ctx, true, fmt.Sprintf("Time delayed VM %s started", host))
		pubsub.Publish("delayed-start", fmt.Sprintf("%s/%s", ns, host))
	}

	return nil
}

// waitForC2 starts each C2-delayed VM in c2s once the C2 clients of every VM it waits on are active, asking minimega
// about all the clients still waited on at once every interval. It returns the errors from starting them, and the
// context's error, or errStartSuperseded once owns reports that the start no longer owns the experiment, once for
// each VM still waiting.
func waitForC2(
	ctx context.Context, ns string, c2s map[string]map[string]bool, interval time.Duration, started func(string),
	owns func() bool,
) []error {
	var (
		pending = maps.Clone(c2s)
		errs    []error
		ticker  = time.NewTicker(interval)
	)

	defer ticker.Stop()

	for len(pending) > 0 {
		select {
		case <-ctx.Done():
			for range pending {
				errs = append(errs, ctx.Err())
			}

			return errs
		case <-ticker.C:
		}

		// checked every interval, so a start that lost the experiment also stops waiting; before asking minimega,
		// which recreates a namespace a stop cleared
		if !owns() {
			for range pending {
				errs = append(errs, errStartSuperseded)
			}

			return errs
		}

		active := mm.ActiveC2Clients(ns, waitedOnC2Clients(pending))

		for _, host := range slices.Sorted(maps.Keys(pending)) {
			others := pending[host]

			done := true

			for other, useUUID := range others {
				if !active[mm.C2ClientRef{VM: other, ByUUID: useUUID}] {
					done = false

					break
				}
			}

			if !done {
				continue
			}

			delete(pending, host)

			cmd := mmcli.NewNamespacedCommand(ns)
			cmd.Command = "vm start " + host

			err := mmcli.ErrorResponse(mmcli.Run(cmd))
			if err != nil {
				errs = append(errs, NewDelayedVMError(host, err, "starting VM %s", host))

				continue
			}

			if started != nil {
				started(host)
			}

			notes.AddInfo(ctx, true, fmt.Sprintf("C2 delayed VM %s started", host))
			pubsub.Publish("delayed-start", fmt.Sprintf("%s/%s", ns, host))
		}
	}

	return errs
}

// waitedOnC2Clients lists, once each, the C2 clients the pending VMs wait on.
func waitedOnC2Clients(pending map[string]map[string]bool) []mm.C2ClientRef {
	seen := make(map[mm.C2ClientRef]struct{})

	var refs []mm.C2ClientRef

	for _, others := range pending {
		for other, useUUID := range others {
			ref := mm.C2ClientRef{VM: other, ByUUID: useUUID}

			if _, ok := seen[ref]; ok {
				continue
			}

			seen[ref] = struct{}{}
			refs = append(refs, ref)
		}
	}

	slices.SortFunc(refs, func(a, b mm.C2ClientRef) int {
		if c := strings.Compare(a.VM, b.VM); c != 0 {
			return c
		}

		switch {
		case a.ByUUID == b.ByUUID:
			return 0
		case b.ByUUID:
			return -1
		default:
			return 1
		}
	})

	return refs
}

// checkCreateVLANRange returns an error wrapping ErrInvalidVLANRange unless the
// range minID–maxID of a new experiment is within 1–4094, lowest first, where
// 0 leaves an end open, as vlan.CheckRange and the start of an experiment
// check it.
func checkCreateVLANRange(minID, maxID int) error {
	valid := func(id int) bool { return id == 0 || (id >= v1.MinVLANID && id <= v1.MaxVLANID) }

	if !valid(minID) || !valid(maxID) || (minID != 0 && maxID != 0 && minID > maxID) {
		return fmt.Errorf(
			"%w: the range %d–%d is not within %d–%d, lowest first", ErrInvalidVLANRange, minID, maxID, v1.MinVLANID, v1.MaxVLANID,
		)
	}

	return nil
}
