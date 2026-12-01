package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	bapi "phenix/api/builder"
	"phenix/app"
	"phenix/store"
	bdoc "phenix/types/builder"
	"phenix/util/mm"
	"phenix/util/plog"
	"phenix/web/weberror"
)

const (
	// builderPreflightMaxBytes bounds the body of a preflight request, which
	// holds the names of the checks and of an experiment.
	builderPreflightMaxBytes = 4096

	// builderExperimentVLANs is the key of an experiment's spec that holds
	// its VLAN range, and of its status that holds the VLANs it was given.
	builderExperimentVLANs = "vlans"
)

// builderPreflightRequest asks for preflight checks of a draft's current
// document (see [bapi.RunPreflight]).
type builderPreflightRequest struct {
	// Checks names the checks to make, in the order they are reported: at
	// least one, each one of capacity, network, disks and apps, none twice.
	Checks []string `json:"checks"`
	// Experiment names the experiment whose VLAN range and default bridge
	// the network check uses. It is empty for none.
	Experiment string `json:"experiment"`
}

// builderPreflightSources is where the preflight checks read the cluster and
// the server from: minimega's schedulable hosts and their bridges, and the
// apps. The disk images are read through the API's disk lister, which the
// other routes that compare a document with them share. Tests replace them,
// so no test needs minimega.
type builderPreflightSources struct {
	clusterHosts func(ctx context.Context) (mm.Hosts, error)
	bridges      func(ctx context.Context, hosts ...string) (map[string][]string, error)
	// defaultApps are the apps that every experiment runs. apps are the
	// others that the server can run, built in, in <base-dir.apps>/bin or
	// on its PATH.
	defaultApps func() []string
	apps        func() []string
	// timeout bounds each check.
	timeout time.Duration
}

// defaultBuilderPreflightSources reads the cluster through minimega and the
// apps as GET /applications does.
func defaultBuilderPreflightSources() builderPreflightSources {
	return builderPreflightSources{
		clusterHosts: func(ctx context.Context) (mm.Hosts, error) {
			hosts, _, err := mm.GetClusterHostsObserved(ctx, true, false)

			return hosts, err //nolint:wrapcheck // as GetClusterHostsObserved
		},
		bridges:     mm.GetBridges,
		defaultApps: app.DefaultApps,
		apps:        app.List,
		timeout:     bapi.PreflightTimeout,
	}
}

// preflightDraft - POST /builder/drafts/{draft}/preflight.
// Each check reads only what the caller's role allows. It writes nothing and starts nothing.
func (b *builderAPI) preflightDraft(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "BuilderPreflightDraft")

	actor, err := builderAuthorizeConfig(r, builderVerbGet, "running the preflight checks of a Builder draft")
	if err != nil {
		return err
	}

	meta, err := b.pathDraft(r, false)
	if err != nil {
		return err
	}

	var request builderPreflightRequest

	if err := builderDecodeLimit(w, r, &request, builderPreflightMaxBytes); err != nil {
		return err
	}

	checks, err := builderPreflightChecks(request.Checks)
	if err != nil {
		return err
	}

	if request.Experiment != "" && !validPublishName(builderSourceExperiment, request.Experiment) {
		return builderPreflightInvalid("the experiment name is not a config name")
	}

	snapshot, err := b.drafts.GetCurrentDocument(r.Context(), meta.ID)
	if err != nil {
		return builderWebError(err, "unable to get the current document of Builder draft %s", meta.ID)
	}

	document, err := bapi.ParseDocument(snapshot.Data)
	if err != nil {
		return builderWebError(err, "unable to read the current document of Builder draft %s", meta.ID)
	}

	report := bapi.RunPreflight(r.Context(), document, bapi.PreflightRequest{
		Checks: checks, Experiment: request.Experiment, Timeout: b.preflight.timeout,
	}, newBuilderPreflightEnvironment(r.Context(), b, actor))

	return builderWriteJSON(w, http.StatusOK, "", report)
}

// builderPreflightChecks reads the checks a preflight request names: at
// least one, each known, none twice.
func builderPreflightChecks(names []string) ([]bapi.PreflightCheck, error) {
	if len(names) == 0 {
		return nil, builderPreflightInvalid("name at least one preflight check: capacity, network, disks or apps")
	}

	checks := make([]bapi.PreflightCheck, 0, len(names))

	for _, name := range names {
		check, ok := bapi.ParsePreflightCheck(name)

		switch {
		case !ok:
			return nil, builderPreflightInvalid("a preflight check is unknown. The checks are capacity, network, disks and apps")
		case slices.Contains(checks, check):
			return nil, builderPreflightInvalid(fmt.Sprintf("the request names preflight check %s twice", check))
		}

		checks = append(checks, check)
	}

	return checks, nil
}

// builderPreflightInvalid is the 400 of a malformed preflight request.
func builderPreflightInvalid(message string) error {
	return weberror.NewWebError(nil, "%s", message).
		SetStatus(http.StatusBadRequest).WithCode(weberror.Code(bdoc.CodeRequestInvalid))
}

// builderPreflightEnvironment is what the preflight checks of one request
// read, as its caller may read it (see [bapi.PreflightEnvironment]). The
// cluster hosts are read at most once, for both checks that need them.
type builderPreflightEnvironment struct {
	api   *builderAPI
	actor builderActor
	hosts func() (mm.Hosts, error)
}

// newBuilderPreflightEnvironment returns the environment of a request of
// actor. The read of the cluster hosts gives up once ctx, the request's
// context, is done.
func newBuilderPreflightEnvironment(
	ctx context.Context, api *builderAPI, actor builderActor,
) *builderPreflightEnvironment {
	return &builderPreflightEnvironment{
		api: api, actor: actor,
		hosts: sync.OnceValues(func() (mm.Hosts, error) { return api.preflight.clusterHosts(ctx) }),
	}
}

// ClusterHosts returns the schedulable hosts the caller may list.
func (e *builderPreflightEnvironment) ClusterHosts(context.Context) ([]bapi.PreflightHost, error) {
	hosts, err := e.schedulableHosts()
	if err != nil {
		return nil, err
	}

	listed := make([]bapi.PreflightHost, 0, len(hosts))

	for _, host := range hosts {
		listed = append(listed, bapi.PreflightHost{
			Name: host.Name, CPUs: host.CPUs, CPUCommit: host.CPUCommit, MemTotal: host.MemTotal, MemCommit: host.MemCommit,
		})
	}

	return listed, nil
}

// Bridges returns the bridges of each schedulable host the caller may list.
// Bridges are a facility of the hosts, so listing them takes what listing
// the hosts takes.
func (e *builderPreflightEnvironment) Bridges(ctx context.Context) (map[string][]string, error) {
	hosts, err := e.schedulableHosts()
	if err != nil {
		return nil, err
	}

	if len(hosts) == 0 {
		return map[string][]string{}, nil
	}

	names := make([]string, 0, len(hosts))
	for _, host := range hosts {
		names = append(names, host.Name)
	}

	return e.api.preflight.bridges(ctx, names...)
}

// schedulableHosts returns the hosts that VMs can be scheduled on and that
// the caller may list, as GET /hosts lists hosts. This needs the hosts list
// permission, and that permission for each host by name.
func (e *builderPreflightEnvironment) schedulableHosts() (mm.Hosts, error) {
	if !e.actor.role.Allowed("hosts", "list") {
		return nil, bapi.NewPreflightUnavailable("your role may not list the cluster hosts")
	}

	hosts, err := e.hosts()
	if err != nil {
		return nil, err
	}

	visible := make(mm.Hosts, 0, len(hosts))

	for _, host := range hosts {
		if host.Schedulable && e.actor.role.Allowed("hosts", "list", host.Name) {
			visible = append(visible, host)
		}
	}

	return visible, nil
}

// DiskImages returns the disk images that the caller may list, as GET
// /disks lists them. This needs the disks list permission, and that
// permission for each image by name. A listing that does not end in time
// (see [builderDiskLister.images]) makes the check unavailable.
func (e *builderPreflightEnvironment) DiskImages(ctx context.Context) ([]bapi.PreflightImage, error) {
	if !e.actor.role.Allowed("disks", "list") {
		return nil, bapi.NewPreflightUnavailable("your role may not list the disk images")
	}

	images, err := e.api.disks.images(ctx)
	if errors.Is(err, errBuilderDiskListWait) {
		return nil, bapi.NewPreflightUnavailable("the server did not list its disk images in time")
	}

	if err != nil {
		return nil, err
	}

	listed := make([]bapi.PreflightImage, 0, len(images))

	for _, image := range images {
		if e.actor.role.Allowed("disks", "list", image.Name) {
			listed = append(listed, bapi.PreflightImage{Name: image.Name, Kind: image.Kind.String()})
		}
	}

	return listed, nil
}

// Apps returns the default apps, which every experiment runs, and the other
// apps that the caller may list, as GET /applications lists them. This needs
// the applications list permission, and that permission for each app by
// name.
func (e *builderPreflightEnvironment) Apps(context.Context) ([]string, error) {
	if !e.actor.role.Allowed("applications", "list") {
		return nil, bapi.NewPreflightUnavailable("your role may not list the apps")
	}

	available := slices.Clone(e.api.preflight.defaultApps())

	for _, name := range e.api.preflight.apps() {
		if e.actor.role.Allowed("applications", "list", name) {
			available = append(available, name)
		}
	}

	return available, nil
}

// ScenarioApps returns the apps that a Scenario config runs. It reads the
// config as a publish reads the scenarios that a document lists, with the
// configs get and the scenarios list permissions. It reports a scenario that
// the caller may not read as such, without a lookup, so whether it exists is
// not disclosed.
func (e *builderPreflightEnvironment) ScenarioApps(_ context.Context, scenario string) ([]string, error) {
	full := store.ConfigFullName(builderKindScenario, scenario)
	if full == "" {
		return nil, fmt.Errorf("scenario %s: %w", scenario, bapi.ErrNotFound)
	}

	if !builderConfigAllowed(e.actor.role, builderVerbGet, full) ||
		!builderKindAllowed(e.actor.role, builderScenarios, scenario) {
		return nil, bapi.NewPreflightUnavailable(fmt.Sprintf("your role may not read scenario %s", scenario))
	}

	config, err := e.api.getConfig(full)

	switch {
	case errors.Is(err, store.ErrNotExist):
		return nil, fmt.Errorf("scenario %s: %w", scenario, bapi.ErrNotFound)
	case err != nil:
		return nil, err
	}

	return builderScenarioApps(config), nil
}

// builderScenarioApps returns the names of the apps a Scenario config runs:
// those its spec lists that it does not disable.
func builderScenarioApps(config *store.Config) []string {
	entries, _ := config.Spec["apps"].([]any)
	names := make([]string, 0, len(entries))

	for _, entry := range entries {
		object, _ := entry.(map[string]any)

		if disabled, _ := object["disabled"].(bool); disabled {
			continue
		}

		if name, _ := object["name"].(string); strings.TrimSpace(name) != "" {
			names = append(names, strings.TrimSpace(name))
		}
	}

	return names
}

// Experiment returns the VLAN range and default bridge of an experiment the
// caller may read (the configs get and experiments get permissions). One it
// may not read and one that does not exist are reported alike.
func (e *builderPreflightEnvironment) Experiment(_ context.Context, name string) (bapi.PreflightExperiment, error) {
	hidden := bapi.NewPreflightUnavailable(fmt.Sprintf("experiment %s does not exist, or your role may not read it", name))

	full := store.ConfigFullName(kindExperiment, name)
	if full == "" || !builderConfigAllowed(e.actor.role, builderVerbGet, full) ||
		!builderSourceGetAllowed(e.actor.role, kindExperiment, name) {
		return bapi.PreflightExperiment{}, hidden
	}

	config, err := e.api.getConfig(full)

	switch {
	case errors.Is(err, store.ErrNotExist):
		return bapi.PreflightExperiment{}, hidden
	case err != nil:
		return bapi.PreflightExperiment{}, err
	}

	vlans, _ := config.Spec[builderExperimentVLANs].(map[string]any)
	bridge, _ := config.Spec["defaultBridge"].(string)

	return bapi.PreflightExperiment{
		VLANMin:       builderConfigInt(vlans["min"]),
		VLANMax:       builderConfigInt(vlans["max"]),
		DefaultBridge: strings.TrimSpace(bridge),
	}, nil
}

// VLANsInUse returns the VLANs of the running experiments that the caller may list, except the one named except.
// It leaves out the VLANs of an experiment the caller may not list, because their IDs would tell that it exists.
// The visibility check runs before the except skip, so naming an experiment never tells whether it runs.
func (e *builderPreflightEnvironment) VLANsInUse(_ context.Context, except string) (bapi.PreflightVLANs, error) {
	var used bapi.PreflightVLANs

	if !e.actor.role.Allowed("experiments", "list") {
		return used, bapi.NewPreflightUnavailable("your role may not list experiments")
	}

	experiments, err := e.api.listConfigs(builderSourceExperiment)
	if err != nil {
		return used, err
	}

	for _, experiment := range experiments {
		name := experiment.Metadata.Name

		if started, _ := experiment.Status["startTime"].(string); started == "" {
			continue
		}

		if !builderKindAllowed(e.actor.role, builderExperiments, name) ||
			!builderConfigAllowed(e.actor.role, builderVerbList, experiment.FullName()) {
			used.Hidden = true

			continue
		}

		if name == except {
			continue
		}

		vlans, _ := experiment.Status[builderExperimentVLANs].(map[string]any)

		for alias, id := range vlans {
			used.InUse = append(used.InUse, bapi.PreflightVLAN{ID: builderConfigInt(id), Alias: alias, Experiment: name})
		}
	}

	return used, nil
}

// builderConfigInt reads a whole number of a config, as JSON (a float) or
// YAML (an integer) decodes it, or 0 for anything else.
func builderConfigInt(value any) int {
	switch number := value.(type) {
	case int:
		return number
	case int64:
		return int(number)
	case float64:
		return int(number)
	}

	return 0
}
