package experiment

import (
	"context"
	"os"

	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util/common"
	"phenix/util/envsubst"
)

const defaultBridgeName = "phenix"

type CreateOption func(*createOptions)

type createOptions struct {
	name            string
	annotations     map[string]string
	nodeAnnotations map[string]any
	topology        string
	scenario        string
	disabledApps    []string
	vlanMin         int
	vlanMax         int
	vlanAliases     map[string]int
	schedules       map[string]string
	baseDir         string
	deployMode      common.DeploymentMode
	useGREMesh      bool
	defaultBridge   string
	baseDirRoot     string
	includes        types.IncludeReader
	scriptPrepend   []string
}

func newCreateOptions(opts ...CreateOption) createOptions {
	o := createOptions{ //nolint:exhaustruct // functional options pattern
		deployMode: common.DeployMode,
		useGREMesh: common.UseGREMesh,
		includes:   types.ExpandIncludes(os.LookupEnv),
	}

	for _, opt := range opts {
		opt(&o)
	}

	if o.baseDir == "" {
		o.baseDir = common.PhenixBase + "/experiments/" + o.name
	}

	if o.defaultBridge == "" {
		o.defaultBridge = defaultBridgeName
	}

	return o
}

func CreateWithName(n string) CreateOption {
	return func(o *createOptions) {
		o.name = n
	}
}

func CreateWithAnnotations(a map[string]string) CreateOption {
	return func(o *createOptions) {
		o.annotations = a
	}
}

// CreateWithNodeAnnotations adds the given annotations to every VM in the
// experiment's copy of its topology. A VM's own annotation for the same key
// wins, and the topology config itself is left unchanged.
func CreateWithNodeAnnotations(a map[string]any) CreateOption {
	return func(o *createOptions) {
		o.nodeAnnotations = a
	}
}

func CreateWithTopology(t string) CreateOption {
	return func(o *createOptions) {
		o.topology = t
	}
}

func CreateWithScenario(s string) CreateOption {
	return func(o *createOptions) {
		o.scenario = s
	}
}

func CreatedWithDisabledApplications(a []string) CreateOption {
	return func(o *createOptions) {
		o.disabledApps = a
	}
}

func CreateWithVLANMin(m int) CreateOption {
	return func(o *createOptions) {
		o.vlanMin = m
	}
}

func CreateWithVLANMax(m int) CreateOption {
	return func(o *createOptions) {
		o.vlanMax = m
	}
}

func CreateWithVLANAliases(a map[string]int) CreateOption {
	return func(o *createOptions) {
		o.vlanAliases = a
	}
}

func CreateWithSchedules(s map[string]string) CreateOption {
	return func(o *createOptions) {
		o.schedules = s
	}
}

func CreateWithBaseDirectory(b string) CreateOption {
	return func(o *createOptions) {
		o.baseDir = b
	}
}

func CreateWithDeployMode(m common.DeploymentMode) CreateOption {
	return func(o *createOptions) {
		o.deployMode = m
	}
}

// CreateWithScriptPrepend sets the spec.scriptPrepend commands of the
// experiment. The create refuses a command that minimega would not run as
// written.
func CreateWithScriptPrepend(cmds []string) CreateOption {
	return func(o *createOptions) {
		o.scriptPrepend = cmds
	}
}

func CreateWithGREMesh(g bool) CreateOption {
	return func(o *createOptions) {
		// Keep use GRE mesh enabled if enabled globally.
		o.useGREMesh = o.useGREMesh || g
	}
}

func CreateWithDefaultBridge(b string) CreateOption {
	return func(o *createOptions) {
		o.defaultBridge = b
	}
}

// CreateWithBaseDirInside makes Create refuse a base directory that is not a
// folder inside root, such as [BaseDirRoot] for a create through the web API.
func CreateWithBaseDirInside(root string) CreateOption {
	return func(o *createOptions) {
		o.baseDirRoot = root
	}
}

// CreateWithLookup sets the lookup for the variables of a topology file that
// the topology includes. The default is the environment.
func CreateWithLookup(lookup envsubst.Lookup) CreateOption {
	return CreateWithIncludes(types.ExpandIncludes(lookup))
}

// CreateWithIncludes sets the reader that fills in the variables of a topology
// file that the topology includes. Of it and [CreateWithLookup], the last
// option given wins.
func CreateWithIncludes(read types.IncludeReader) CreateOption {
	return func(o *createOptions) {
		o.includes = read
	}
}

// DeleteOption changes how Delete deletes an experiment.
type DeleteOption func(*deleteOptions)

type deleteOptions struct {
	baseDirRoot string
	ctx         context.Context //nolint:containedctx // passed on to the namespace clear
}

func newDeleteOptions(opts ...DeleteOption) deleteOptions {
	o := deleteOptions{ctx: context.Background()} //nolint:exhaustruct // no base directory root

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

// DeleteWithBaseDirInside makes Delete leave the base directory of the
// experiment, with a warning, when it is not a folder inside root, such as
// [BaseDirRoot] for a delete through the web API.
func DeleteWithBaseDirInside(root string) DeleteOption {
	return func(o *deleteOptions) {
		o.baseDirRoot = root
	}
}

// DeleteWithContext makes Delete give up, keeping the experiment, when ctx is
// done before it sends minimega the clear of the experiment's namespace, such
// as when the client of a web request goes away. The clear, once sent, and the
// rest of the delete are not interrupted.
func DeleteWithContext(ctx context.Context) DeleteOption {
	return func(o *deleteOptions) {
		o.ctx = ctx
	}
}

type SaveOption func(*saveOptions)

type saveOptions struct {
	name string
	spec ifaces.ExperimentSpec
}

func newSaveOptions(opts ...SaveOption) saveOptions {
	var o saveOptions

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

func SaveWithName(n string) SaveOption {
	return func(o *saveOptions) {
		o.name = n
	}
}

func SaveWithSpec(s ifaces.ExperimentSpec) SaveOption {
	return func(o *saveOptions) {
		o.spec = s
	}
}

type ScheduleOption func(*scheduleOptions)

type scheduleOptions struct {
	name      string
	algorithm string
}

func newScheduleOptions(opts ...ScheduleOption) scheduleOptions {
	var o scheduleOptions

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

func ScheduleForName(n string) ScheduleOption {
	return func(o *scheduleOptions) {
		o.name = n
	}
}

func ScheduleWithAlgorithm(a string) ScheduleOption {
	return func(o *scheduleOptions) {
		o.algorithm = a
	}
}

type StartOption func(*startOptions)

type startOptions struct {
	name    string
	dryrun  bool
	vlanMin int
	vlanMax int
	errChan chan error

	// Option to treat all errors generated by minimega as warnings when launching
	// an experiment.
	mmErrAsWarn bool

	// a dry run that does not record the start, so the experiment stays stopped
	keepStopped bool
	result      *StartResult
	progress    ProgressFunc
}

// StartResult is what Start reports of a start that StartWithResult asked for.
type StartResult struct {
	// MMScript is the path of the minimega script that the start wrote.
	MMScript string
}

func newStartOptions(opts ...StartOption) startOptions {
	var o startOptions

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

func StartWithName(n string) StartOption {
	return func(o *startOptions) {
		o.name = n
	}
}

func StartWithDryRun(d bool) StartOption {
	return func(o *startOptions) {
		o.dryrun = d
	}
}

func StartWithVLANMin(m int) StartOption {
	return func(o *startOptions) {
		o.vlanMin = m
	}
}

func StartWithVLANMax(m int) StartOption {
	return func(o *startOptions) {
		o.vlanMax = m
	}
}

func StartWithErrorChannel(c chan error) StartOption {
	return func(o *startOptions) {
		o.errChan = c
	}
}

func StartWithMMErrorsAsWarnings(w bool) StartOption {
	return func(o *startOptions) {
		o.mmErrAsWarn = w
	}
}

// StartWithKeepStopped has a dry run (StartWithDryRun) do all of the start but record it: the store does not mark
// the experiment as started, so it stays stopped, and the start hooks do not run. A start that is not a dry run
// ignores it.
func StartWithKeepStopped(k bool) StartOption {
	return func(o *startOptions) {
		o.keepStopped = k
	}
}

// StartWithResult has Start fill r with what it did.
func StartWithResult(r *StartResult) StartOption {
	return func(o *startOptions) {
		o.result = r
	}
}

// StartWithProgress has Start call f with each change of its progress, until the post-start work ends.
func StartWithProgress(f ProgressFunc) StartOption {
	return func(o *startOptions) {
		o.progress = f
	}
}

type StopOption func(*stopOptions)

type stopOptions struct {
	keepInjectionSnapshots bool
	force                  bool
	progress               ProgressFunc
}

func newStopOptions(opts ...StopOption) stopOptions {
	var o stopOptions

	for _, opt := range opts {
		opt(&o)
	}

	return o
}

func StopWithKeepInjectionSnapshots(k bool) StopOption {
	return func(o *stopOptions) {
		o.keepInjectionSnapshots = k
	}
}

// StopWithForce marks the experiment stopped even when minimega cannot kill its VMs, as for an unreachable
// minimega; the VMs left behind need clearing by hand.
func StopWithForce(f bool) StopOption {
	return func(o *stopOptions) {
		o.force = f
	}
}

// StopWithProgress has Stop call f with each change of its progress.
func StopWithProgress(f ProgressFunc) StopOption {
	return func(o *stopOptions) {
		o.progress = f
	}
}
