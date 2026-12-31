package builder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"phenix/types/builder"
	v1 "phenix/types/version/v1"
	"phenix/util/firecracker"
	"phenix/util/mm"
)

// PreflightCheck names one of the preflight checks that can run on the
// document of a draft before an experiment starts from it (see
// [RunPreflight]).
type PreflightCheck string

// The preflight checks, in the order the editor lists them.
const (
	// PreflightCapacity compares the CPUs and memory the document's devices
	// take with what the schedulable cluster hosts have free, and checks that
	// each device fits on at least one host and each firecracker device fits
	// the limits of a Firecracker VM.
	PreflightCapacity PreflightCheck = "capacity"
	// PreflightNetwork compares the VLANs of the document with the experiment VLAN
	// range, its VLAN aliases with the VLANs of running experiments, and its
	// bridges with the bridges of the cluster hosts.
	PreflightNetwork PreflightCheck = "network"
	// PreflightDisks finds each drive image among the disk images of the
	// server, and checks that it is of the kind its device needs.
	PreflightDisks PreflightCheck = "disks"
	// PreflightApps finds each app that the scenarios of the document name
	// among the apps the server has.
	PreflightApps PreflightCheck = "apps"
)

// PreflightStatus is the outcome of one preflight check.
type PreflightStatus string

// The outcomes of a preflight check (see [PreflightResult]).
const (
	PreflightPassed      PreflightStatus = "passed"
	PreflightFailed      PreflightStatus = "failed"
	PreflightUnavailable PreflightStatus = "unavailable"
)

// The kinds of disk image a [PreflightImage] names, as phenix/api/disk names
// them. Any other kind is unknown, and fits any device.
const (
	PreflightImageVM        = "VM"
	PreflightImageContainer = "Container"
	PreflightImageISO       = "ISO"
)

const (
	// PreflightTimeout bounds one preflight check. A check that takes longer
	// is reported unavailable, and the other checks are reported as they
	// finish.
	PreflightTimeout = 20 * time.Second

	// preflightDefaultVCPUs and preflightDefaultMemory are what a node spec
	// without hardware.vcpus or hardware.memory gets, in vCPUs and MB, when
	// phenix sets a topology's defaults.
	preflightDefaultVCPUs  = 1
	preflightDefaultMemory = 512

	// preflightDefaultBridge is the bridge of the interfaces of an experiment,
	// unless the experiment names another default bridge. An interface that
	// names this bridge, or no bridge, is on the default bridge of the
	// experiment.
	preflightDefaultBridge = "phenix"

	// preflightContainerType is the general.vm_type of a device that phenix
	// starts as a container, and [firecracker.VMType] that of a device it
	// starts as a Firecracker microVM. Any other device is a kvm VM
	// (preflightKVMType).
	preflightContainerType = "container"
	preflightKVMType       = "kvm"

	// preflightListed is how many names a message lists before it says how
	// many more there are.
	preflightListed = 3
)

// PreflightUnavailableError is what a [PreflightEnvironment] returns for data
// it may not or cannot read. Either the role of the caller does not allow it,
// or the service that holds it cannot be reached. Reason says which, in words
// shown to the caller.
type PreflightUnavailableError struct {
	Reason string
}

func (e *PreflightUnavailableError) Error() string {
	return e.Reason
}

// NewPreflightUnavailable returns the error that a [PreflightEnvironment]
// returns for data it may not or cannot read. reason is a lowercase phrase
// such as "your role may not list the cluster hosts".
func NewPreflightUnavailable(reason string) error {
	return &PreflightUnavailableError{Reason: reason}
}

// PreflightHost is a cluster host that VMs can be scheduled on, as minimega
// reports it: its CPUs and its memory in MB, and how much of each the VMs on
// it already take.
type PreflightHost struct {
	Name      string
	CPUs      int
	CPUCommit int
	MemTotal  int
	MemCommit int
}

// PreflightImage is a disk image of the server: its file name, and its kind,
// one of [PreflightImageVM], [PreflightImageContainer] and
// [PreflightImageISO], or another for an image of unknown kind.
type PreflightImage struct {
	Name string
	Kind string
}

// PreflightExperiment is what the network check reads of the experiment a
// request names: its VLAN range, and its default bridge ("" for the phenix
// default). phenix applies the VLAN range only when both ends are set.
type PreflightExperiment struct {
	VLANMin       int
	VLANMax       int
	DefaultBridge string
}

// PreflightVLAN is a VLAN a running experiment holds: its ID, its alias there,
// and the experiment.
type PreflightVLAN struct {
	ID         int
	Alias      string
	Experiment string
}

// PreflightVLANs is what the network check reads of the running experiments:
// the VLANs held by the experiments the caller may see, and whether it left
// out a running experiment the caller may not see. Nothing names such an
// experiment or its VLANs, and the check does not compare them.
type PreflightVLANs struct {
	InUse  []PreflightVLAN
	Hidden bool
}

// PreflightEnvironment is what the preflight checks read, as the caller may
// read it. Each method returns a [PreflightUnavailableError] for data the role
// of the caller does not allow, and any other error for data that cannot be
// read. Several goroutines may call its methods at once. The methods must
// never write anything.
type PreflightEnvironment interface {
	// ClusterHosts returns the hosts VMs can be scheduled on.
	ClusterHosts(ctx context.Context) ([]PreflightHost, error)
	// DiskImages returns the server's disk images.
	DiskImages(ctx context.Context) ([]PreflightImage, error)
	// Apps returns the names of the apps the server can run: the default
	// apps, the built-in ones, and the user apps on its PATH.
	Apps(ctx context.Context) ([]string, error)
	// ScenarioApps returns the names of the apps the named Scenario config
	// runs (those it does not disable), or an error matching [ErrNotFound]
	// when there is no such config.
	ScenarioApps(ctx context.Context, scenario string) ([]string, error)
	// Experiment returns the VLAN range and default bridge of the named
	// experiment.
	Experiment(ctx context.Context, name string) (PreflightExperiment, error)
	// VLANsInUse returns the VLANs held by the running experiments the caller
	// may see, except the experiment named except. It also reports whether it
	// left out a running experiment the caller may not see.
	VLANsInUse(ctx context.Context, except string) (PreflightVLANs, error)
	// Bridges returns the bridges each schedulable host has, by host name.
	Bridges(ctx context.Context) (map[string][]string, error)
}

// PreflightResult is what one check found: its status, a one-line summary, and
// its issues. The status is failed when an issue is an error, unavailable when
// a part of the check could not run (a warning says why), else passed.
type PreflightResult struct {
	Name    PreflightCheck  `json:"name"`
	Status  PreflightStatus `json:"status"`
	Summary string          `json:"summary"`
	Issues  []builder.Issue `json:"issues"`
}

// PreflightReport is the result of each check a request names, in request
// order. It also gives the names of the checks that passed, failed and were
// unavailable, in the same order.
type PreflightReport struct {
	Checks      []PreflightResult `json:"checks"`
	Passed      []PreflightCheck  `json:"passed"`
	Failed      []PreflightCheck  `json:"failed"`
	Unavailable []PreflightCheck  `json:"unavailable"`
}

// PreflightRequest names the checks to make, in order, and the experiment
// whose VLAN range and default bridge the network check uses ("" for none).
// Timeout bounds each check. Zero means [PreflightTimeout].
type PreflightRequest struct {
	Checks     []PreflightCheck
	Experiment string
	Timeout    time.Duration
}

// PreflightChecks returns every preflight check, in the order the editor
// lists them.
func PreflightChecks() []PreflightCheck {
	return []PreflightCheck{PreflightCapacity, PreflightNetwork, PreflightDisks, PreflightApps}
}

// ParsePreflightCheck returns the check that name names, and whether such a
// check exists.
func ParsePreflightCheck(name string) (PreflightCheck, bool) {
	check := PreflightCheck(name)

	return check, slices.Contains(PreflightChecks(), check)
}

// RunPreflight runs the checks that request names on doc, in parallel, each for
// at most request.Timeout, and reports them in the requested order. The checks
// only read. A check that cannot read its source or times out is unavailable.
func RunPreflight(
	ctx context.Context,
	doc *builder.Document,
	request PreflightRequest,
	env PreflightEnvironment,
) PreflightReport {
	timeout := request.Timeout
	if timeout <= 0 {
		timeout = PreflightTimeout
	}

	results := make([]PreflightResult, len(request.Checks))

	var group sync.WaitGroup

	for i, check := range request.Checks {
		group.Add(1)

		go func() {
			defer group.Done()

			results[i] = runPreflightCheck(ctx, doc, check, request.Experiment, timeout, env)
		}()
	}

	group.Wait()

	named := map[PreflightStatus][]PreflightCheck{
		PreflightPassed: {}, PreflightFailed: {}, PreflightUnavailable: {},
	}

	for _, result := range results {
		named[result.Status] = append(named[result.Status], result.Name)
	}

	return PreflightReport{
		Checks:      results,
		Passed:      named[PreflightPassed],
		Failed:      named[PreflightFailed],
		Unavailable: named[PreflightUnavailable],
	}
}

// runPreflightCheck makes one check, and reports it unavailable when it takes
// longer than timeout. A check that continues after that finishes on its own,
// and its result is dropped.
func runPreflightCheck(
	ctx context.Context,
	doc *builder.Document,
	check PreflightCheck,
	experiment string,
	timeout time.Duration,
	env PreflightEnvironment,
) PreflightResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	done := make(chan PreflightResult, 1)

	go func() {
		done <- preflightCheck(ctx, doc, check, experiment, env)
	}()

	select {
	case result := <-done:
		return result
	case <-ctx.Done():
		return unavailableResult(check, fmt.Sprintf("the check did not finish within %s", timeout))
	}
}

// preflightCheck makes one check.
func preflightCheck(
	ctx context.Context,
	doc *builder.Document,
	check PreflightCheck,
	experiment string,
	env PreflightEnvironment,
) PreflightResult {
	switch check {
	case PreflightCapacity:
		return capacityCheck(ctx, doc, env)
	case PreflightNetwork:
		return networkCheck(ctx, doc, experiment, env)
	case PreflightDisks:
		return disksCheck(ctx, doc, env)
	case PreflightApps:
		return appsCheck(ctx, doc, env)
	}

	return unavailableResult(check, "there is no such check")
}

// preflightResult is the result of a check that found issues. It is failed
// when an issue is an error, else unavailable when the check is incomplete,
// else passed.
func preflightResult(check PreflightCheck, summary string, issues []builder.Issue, incomplete bool) PreflightResult {
	status := PreflightPassed

	switch {
	case slices.ContainsFunc(issues, func(issue builder.Issue) bool { return issue.Severity == builder.SeverityError }):
		status = PreflightFailed
	case incomplete:
		status = PreflightUnavailable
	}

	if issues == nil {
		issues = []builder.Issue{}
	}

	return PreflightResult{Name: check, Status: status, Summary: summary, Issues: issues}
}

// unavailableResult is the result of a check that could not be made, for
// the reason given.
func unavailableResult(check PreflightCheck, reason string) PreflightResult {
	return preflightResult(check, sentence(reason), []builder.Issue{unavailableIssue(reason)}, true)
}

// unavailableIssue is the issue saying why a check, or a part of one, could
// not be made.
func unavailableIssue(reason string) builder.Issue {
	return builder.NewIssue(builder.CodePreflightUnavailable, "", reason)
}

// unavailableReason says why a source of a check could not be read. It returns
// the reason of a [PreflightUnavailableError]. For any other error, it says
// that what cannot be read, and why.
func unavailableReason(what string, err error) string {
	var unavailable *PreflightUnavailableError
	if errors.As(err, &unavailable) {
		return unavailable.Reason
	}

	return fmt.Sprintf("the server could not read %s: %v", what, err)
}

// preflightDevice is a device of the document that phenix starts, as a VM or a
// container. This is every device except an external one. It includes the
// devices from another topology, because an experiment merges them in.
type preflightDevice struct {
	index    int
	node     *builder.Node
	hostname string
	spec     map[string]any
}

// preflightDevices returns the devices of doc phenix starts, in document
// order.
func preflightDevices(doc *builder.Document) []preflightDevice {
	devices := make([]preflightDevice, 0, len(doc.Nodes))

	for i := range doc.Nodes {
		node := &doc.Nodes[i]
		if node.Kind != builder.NodeKindDevice || node.Device == nil {
			continue
		}

		if external, _ := node.Device.Spec["external"].(bool); external {
			continue
		}

		devices = append(devices, preflightDevice{
			index: i, node: node, hostname: node.Device.Hostname, spec: node.Device.Spec,
		})
	}

	return devices
}

// issue returns the issue of code about a field of the device spec. path is
// the field below the device payload, with bracketed indexes. field is the
// same path as the Inspector names it. message is the text of the issue.
func (d preflightDevice) issue(code builder.Code, path, field, message string) builder.Issue {
	issue := builder.NewIssue(code, fmt.Sprintf("nodes[%d].device.%s", d.index, path), message)
	issue.NodeID = d.node.ID
	issue.Field = field

	return issue
}

// vmType returns the general.vm_type of the device in lowercase: container,
// firecracker, or kvm for any other value.
func (d preflightDevice) vmType() string {
	switch vmType := strings.ToLower(specString(specMap(d.spec["general"])["vm_type"])); vmType {
	case preflightContainerType, firecracker.VMType:
		return vmType
	}

	return preflightKVMType
}

// specMap reads an object of a node spec, or nil for anything else.
func specMap(value any) map[string]any {
	object, _ := value.(map[string]any)

	return object
}

// specItems reads a list of a node spec, or nil for anything else.
func specItems(value any) []any {
	items, _ := value.([]any)

	return items
}

// specString reads text of a node spec without the white space around it,
// or "" for anything else.
func specString(value any) string {
	text, _ := value.(string)

	return strings.TrimSpace(text)
}

// specText reads text of a node spec as it is, or "" for anything else.
func specText(value any) string {
	text, _ := value.(string)

	return text
}

// specWhole reads a positive whole number of a node spec: a number, or text
// that holds one. The phenix schema allows both for vcpus and memory. It
// reports none for zero, which phenix replaces with its default, and for any
// other value.
func specWhole(value any) (int, bool) {
	if number, ok := specInteger(value); ok && number > 0 {
		return number, true
	}

	return 0, false
}

// specInteger reads a whole number of a node spec, as [specWhole] does, of any
// sign.
func specInteger(value any) (int, bool) {
	switch number := value.(type) {
	case float64:
		if math.Abs(number) <= math.MaxInt32 && number == math.Trunc(number) {
			return int(number), true
		}
	case int:
		return number, true
	case json.Number:
		return textInteger(number.String())
	case string:
		return textInteger(number)
	}

	return 0, false
}

// textInteger reads text holding a whole number.
func textInteger(text string) (int, bool) {
	number, err := strconv.Atoi(strings.TrimSpace(text))

	return number, err == nil
}

// capacityCheck compares what the devices take with the free CPUs and memory
// of all schedulable hosts, and with each host. Too few free CPUs is a warning,
// because VMs share CPUs. Too little memory, or a device that no host holds,
// is an error. It also checks each firecracker device against what a
// Firecracker VM can have (see [firecrackerIssues]), even when the hosts
// cannot be read.
func capacityCheck(ctx context.Context, doc *builder.Document, env PreflightEnvironment) PreflightResult {
	devices := preflightDevices(doc)

	var issues []builder.Issue

	for _, device := range devices {
		issues = append(issues, firecrackerIssues(device)...)
	}

	unavailable := func(reason string) PreflightResult {
		return preflightResult(PreflightCapacity, sentence(reason), append(issues, unavailableIssue(reason)), true)
	}

	hosts, err := env.ClusterHosts(ctx)
	if err != nil {
		return unavailable(unavailableReason("the cluster hosts", err))
	}

	if len(hosts) == 0 {
		return unavailable("the server lists no schedulable cluster host")
	}

	var freeCPUs, freeMemory int

	for _, host := range hosts {
		freeCPUs += max(host.CPUs-host.CPUCommit, 0)
		freeMemory += max(host.MemTotal-host.MemCommit, 0)
	}

	neededCPUs, neededMemory := 0, 0

	for _, device := range devices {
		hardware := specMap(device.spec["hardware"])

		vcpus, ok := specWhole(hardware["vcpus"])
		if !ok {
			vcpus = preflightDefaultVCPUs
		}

		memory, ok := specWhole(hardware["memory"])
		if !ok {
			memory = preflightDefaultMemory
		}

		neededCPUs += vcpus
		neededMemory += memory

		issues = append(issues, deviceFit(device, vcpus, memory, hosts)...)
	}

	if neededMemory > freeMemory {
		issues = append(issues, builder.NewIssue(builder.CodePreflightCapacityMemory, "", fmt.Sprintf(
			"the diagram's devices take %d MB of memory. The schedulable hosts have %d MB free",
			neededMemory, freeMemory,
		)))
	}

	if neededCPUs > freeCPUs {
		issues = append(issues, builder.NewIssue(builder.CodePreflightCapacityCPU, "", fmt.Sprintf(
			"the diagram's devices take %s. The schedulable hosts have %d free. The VMs would share CPUs",
			plural(neededCPUs, "vCPU", "vCPUs"), freeCPUs,
		)))
	}

	summary := fmt.Sprintf(
		"Needed: %s and %d MB of memory for %s. Free: %s and %d MB on %s.",
		plural(neededCPUs, "vCPU", "vCPUs"), neededMemory, plural(len(devices), "device", "devices"),
		plural(freeCPUs, "vCPU", "vCPUs"), freeMemory, plural(len(hosts), "schedulable host", "schedulable hosts"),
	)

	return preflightResult(PreflightCapacity, summary, issues, false)
}

// deviceFit returns the issues of a device that no single host can hold: an
// issue at each field that exceeds every host, or else one issue at its vcpus.
func deviceFit(device preflightDevice, vcpus, memory int, hosts []PreflightHost) []builder.Issue {
	var largestCPUs, largestMemory int

	for _, host := range hosts {
		if vcpus <= host.CPUs && memory <= host.MemTotal {
			return nil
		}

		largestCPUs = max(largestCPUs, host.CPUs)
		largestMemory = max(largestMemory, host.MemTotal)
	}

	const (
		vcpusField  = "spec.hardware.vcpus"
		memoryField = "spec.hardware.memory"
	)

	tooBig := func(field, message string) builder.Issue {
		return device.issue(builder.CodePreflightCapacityVMTooBig, field, field, message)
	}

	var issues []builder.Issue

	if vcpus > largestCPUs {
		issues = append(issues, tooBig(vcpusField, fmt.Sprintf(
			"device %q takes %s, more than any schedulable host has (at most %d)",
			device.hostname, plural(vcpus, "vCPU", "vCPUs"), largestCPUs,
		)))
	}

	if memory > largestMemory {
		issues = append(issues, tooBig(memoryField, fmt.Sprintf(
			"device %q takes %d MB of memory, more than any schedulable host has (at most %d MB)",
			device.hostname, memory, largestMemory,
		)))
	}

	if len(issues) == 0 {
		issues = append(issues, tooBig(vcpusField, fmt.Sprintf(
			"device %q takes %s and %d MB of memory, and no single schedulable host has both that many CPUs "+
				"and that much memory",
			device.hostname, plural(vcpus, "vCPU", "vCPUs"), memory,
		)))
	}

	return issues
}

// firecrackerIssues returns the issues of a firecracker device that topology
// validation also finds, so that minimega could not launch it: an OS type
// other than linux, no kernel, fewer than 1 or too many vCPUs, too many
// devices, a qcow2 drive without a snapshot (unless it is read only), an
// invalid scratch size, file injections into a read-only first drive, a serial
// or QinQ interface, and a boot file path, an injection path, kernel arguments,
// or an advanced setting that minimega refuses. It also warns about the
// machine type, display adapter, QEMU overrides, and drive interfaces, which
// Firecracker ignores. Any other device has the issues of
// [firecrackerOnlyIssues].
func firecrackerIssues(device preflightDevice) []builder.Issue {
	if device.vmType() != firecracker.VMType {
		return firecrackerOnlyIssues(device)
	}

	var (
		general  = specMap(device.spec["general"])
		hardware = specMap(device.spec["hardware"])
		advanced = specMap(device.spec["advanced"])
		drives   = specItems(hardware["drives"])
		readOnly = len(drives) > 0 && specReadOnly(drives[0])
		issues   = slices.Concat(
			firecrackerHardwareIssues(device, hardware), firecrackerSettingIssues(device, advanced),
		)
	)

	snapshot, set := general["snapshot"].(bool)
	driveIssues, disks := firecrackerDriveIssues(device, drives, snapshot || !set)
	issues = append(issues, driveIssues...)

	nicIssues, nics := firecrackerInterfaceIssues(device, specItems(specMap(device.spec["network"])["interfaces"]))
	issues = append(issues, nicIssues...)

	issues = append(issues, firecrackerInjectIssues(device, drives, snapshot || !set)...)
	add := firecrackerAdder(device, &issues)

	scratch, _ := firecracker.ParseSize(specText(hardware["scratch"]))

	devices := firecracker.NewDevices(
		disks, nics, scratch > 0, specText(advanced[firecracker.EntropyKey]), specText(advanced[firecracker.PCIKey]),
	)

	if !devices.Fits() {
		add(builder.CodePreflightCapacityFirecrackerDevices, "network.interfaces", "network.interfaces",
			fmt.Sprintf("device %q needs %s", device.hostname, devices))
	}

	if err := firecracker.CheckKernelArgs(specText(hardware["kernel_args"]), readOnly, devices); err != nil {
		add(builder.CodePreflightCapacityFirecracker, "hardware.kernel_args", "hardware.kernel_args", fmt.Sprintf(
			"device %q is a firecracker VM, but minimega refuses its kernel arguments: %v", device.hostname, err,
		))
	}

	for _, setting := range []struct{ field, name string }{{"machine", "machine type"}, {"vga", "display adapter"}} {
		if specText(hardware[setting.field]) != "" {
			field := "hardware." + setting.field
			add(builder.CodePreflightCapacityFirecrackerIgnored, field, field, fmt.Sprintf(
				"device %q is a firecracker VM, which ignores its QEMU %s", device.hostname, setting.name,
			))
		}
	}

	if len(specMap(device.spec["overrides"])) > 0 {
		add(builder.CodePreflightCapacityFirecrackerIgnored, "overrides", "overrides", fmt.Sprintf(
			"device %q is a firecracker VM, which ignores its QEMU overrides", device.hostname,
		))
	}

	return issues
}

// firecrackerAdder returns a function that appends an issue of the device at
// the spec path and field to issues.
func firecrackerAdder(device preflightDevice, issues *[]builder.Issue) func(builder.Code, string, string, string) {
	return func(code builder.Code, path, field, message string) {
		*issues = append(*issues, device.issue(code, "spec."+path, "spec."+field, message))
	}
}

// firecrackerSettingIssues returns the issues of the advanced settings of a
// firecracker device that minimega refuses.
func firecrackerSettingIssues(device preflightDevice, advanced map[string]any) []builder.Issue {
	var issues []builder.Issue

	add := firecrackerAdder(device, &issues)

	for _, key := range slices.Sorted(maps.Keys(advanced)) {
		value, ok := advanced[key].(string)
		if !ok {
			continue // the phenix schema refuses it
		}

		if err := firecracker.CheckSetting(key, value); err != nil {
			add(builder.CodePreflightCapacityFirecracker, "advanced."+key, "advanced."+key, fmt.Sprintf(
				"device %q is a firecracker VM with an advanced setting that it cannot use: %v", device.hostname, err,
			))
		}
	}

	return issues
}

// firecrackerBootIssues returns the OS type, kernel, and initrd issues of a
// firecracker device: an OS type other than linux, no kernel, or a path that
// minimega does not take as one argument.
func firecrackerBootIssues(device preflightDevice, hardware map[string]any) []builder.Issue {
	var issues []builder.Issue

	add := firecrackerAdder(device, &issues)

	if osType := specString(hardware["os_type"]); osType != "" && osType != "linux" {
		add(builder.CodePreflightCapacityFirecracker, "hardware.os_type", "hardware.os_type", fmt.Sprintf(
			"device %q is a firecracker VM, which runs only linux, but its OS type is %q", device.hostname, osType,
		))
	}

	if specString(hardware["kernel"]) == "" {
		add(builder.CodePreflightCapacityFirecracker, "hardware.kernel", "hardware.kernel", fmt.Sprintf(
			"device %q is a firecracker VM, which boots a kernel file, but it names no kernel", device.hostname,
		))
	} else if err := mm.ValidateArg(specText(hardware["kernel"])); err != nil {
		add(builder.CodePreflightCapacityFirecracker, "hardware.kernel", "hardware.kernel", fmt.Sprintf(
			"device %q is a firecracker VM, but minimega refuses its kernel path: %v", device.hostname, err,
		))
	}

	if initrd := specText(hardware["initrd"]); initrd != "" {
		if err := mm.ValidateArg(initrd); err != nil {
			add(builder.CodePreflightCapacityFirecracker, "hardware.initrd", "hardware.initrd", fmt.Sprintf(
				"device %q is a firecracker VM, but minimega refuses its initrd path: %v", device.hostname, err,
			))
		}
	}

	return issues
}

// firecrackerHardwareIssues returns the OS type, boot file, vCPU, and scratch
// drive issues of a firecracker device.
func firecrackerHardwareIssues(device preflightDevice, hardware map[string]any) []builder.Issue {
	issues := firecrackerBootIssues(device, hardware)
	add := firecrackerAdder(device, &issues)

	// phenix replaces 0 with its default.
	if vcpus, ok := specInteger(hardware["vcpus"]); ok && vcpus != 0 && !firecracker.VCPUsFit(vcpus) {
		add(builder.CodePreflightCapacityFirecracker, "hardware.vcpus", "hardware.vcpus", fmt.Sprintf(
			"device %q takes %s, but a firecracker VM has 1 to %d",
			device.hostname, plural(vcpus, "vCPU", "vCPUs"), firecracker.MaxVCPUs,
		))
	}

	if size := specText(hardware["scratch"]); size != "" {
		if _, err := firecracker.ParseSize(size); err != nil {
			add(builder.CodePreflightCapacityFirecracker, "hardware.scratch", "hardware.scratch", fmt.Sprintf(
				"device %q is a firecracker VM, but minimega refuses its scratch drive size: %v", device.hostname, err,
			))
		}
	}

	return issues
}

// firecrackerOnlyIssues returns the issues of a device that is not a
// firecracker VM but sets a field that only firecracker VMs use: a read-only
// drive, which minimega refuses for it, or a scratch drive.
func firecrackerOnlyIssues(device preflightDevice) []builder.Issue {
	var issues []builder.Issue

	add := firecrackerAdder(device, &issues)
	hardware := specMap(device.spec["hardware"])

	for position, entry := range specItems(hardware["drives"]) {
		if !specReadOnly(entry) {
			continue
		}

		add(builder.CodePreflightCapacityFirecracker,
			fmt.Sprintf("hardware.drives[%d].read_only", position), fmt.Sprintf("hardware.drives.%d.read_only", position),
			fmt.Sprintf(
				"device %q is %s, but drive %d is read only, which only firecracker VMs support",
				device.hostname, deviceKind(device.vmType()), position,
			))
	}

	if specText(hardware["scratch"]) != "" {
		add(builder.CodePreflightCapacityFirecracker, "hardware.scratch", "hardware.scratch", fmt.Sprintf(
			"device %q is %s, but it sets a scratch drive, which only firecracker VMs have",
			device.hostname, deviceKind(device.vmType()),
		))
	}

	return issues
}

// specReadOnly reports whether a drive of a node spec is read only.
func specReadOnly(drive any) bool {
	readOnly, _ := specMap(drive)["read_only"].(bool)

	return readOnly
}

// firecrackerInjectIssues returns the issues of the file injections and
// deletions of a firecracker device, which minimega applies to the first drive
// at launch: a read-only first drive, or a path that is not below the root of
// the disk. phenix sends minimega none when the drive has inject partition 0,
// or without a snapshot.
func firecrackerInjectIssues(device preflightDevice, drives []any, snapshot bool) []builder.Issue {
	if len(drives) == 0 || !injectsIntoFirstDrive(device.spec, specMap(drives[0])) {
		return nil
	}

	var issues []builder.Issue

	add := firecrackerAdder(device, &issues)

	if specReadOnly(drives[0]) {
		add(builder.CodePreflightCapacityFirecracker, "hardware.drives[0].read_only", "hardware.drives.0.read_only",
			fmt.Sprintf(
				"device %q is a firecracker VM with file injections or deletions, but its first drive is read only, "+
					"and injections need a writable first drive",
				device.hostname,
			))

		return issues
	}

	if !snapshot {
		return nil
	}

	for _, files := range []struct{ list, key, kind string }{
		{list: "injections", key: "dst", kind: "injection destination"},
		{list: "deletions", key: "path", kind: "deletion path"},
	} {
		for position, entry := range specItems(device.spec[files.list]) {
			value, ok := specMap(entry)[files.key].(string)
			if !ok {
				continue // the phenix schema refuses it
			}

			if err := firecracker.CheckInjectPath(value); err != nil {
				add(builder.CodePreflightCapacityFirecracker,
					fmt.Sprintf("%s[%d].%s", files.list, position, files.key),
					fmt.Sprintf("%s.%d.%s", files.list, position, files.key),
					fmt.Sprintf(
						"device %q is a firecracker VM, but minimega refuses its %s: %v", device.hostname, files.kind, err,
					))
			}
		}
	}

	return issues
}

// injectsIntoFirstDrive reports whether phenix injects files into the first
// drive of a node spec: the spec has file injections or deletions, and the
// inject partition of the drive is not 0.
func injectsIntoFirstDrive(spec, first map[string]any) bool {
	if len(specItems(spec["injections"]))+len(specItems(spec["deletions"])) == 0 {
		return false
	}

	return !specZero(first["inject_partition"])
}

// specZero reports whether a value of a node spec is the number 0.
func specZero(value any) bool {
	switch number := value.(type) {
	case float64:
		return number == 0
	case int:
		return number == 0
	case json.Number:
		zero, err := number.Float64()

		return err == nil && zero == 0
	}

	return false
}

// firecrackerDriveIssues returns the drive issues of a firecracker device and
// the number of its drives. A qcow2 image is an issue only without a snapshot,
// and not on a read-only drive, which minimega converts once into its cache.
func firecrackerDriveIssues(device preflightDevice, drives []any, snapshot bool) ([]builder.Issue, int) {
	var (
		issues []builder.Issue
		disks  int
	)

	add := firecrackerAdder(device, &issues)

	for position, entry := range drives {
		drive := specMap(entry)
		if drive == nil {
			continue
		}

		disks++

		if image := specString(drive["image"]); !snapshot && !specReadOnly(drive) && firecracker.IsQCOW2(image) {
			add(builder.CodePreflightCapacityFirecracker,
				fmt.Sprintf("hardware.drives[%d].image", position), fmt.Sprintf("hardware.drives.%d.image", position),
				fmt.Sprintf(
					"device %q is a firecracker VM without a snapshot, which needs a raw image, but drive image %q is qcow2",
					device.hostname, image,
				))
		}

		if iface := specString(drive["interface"]); iface != "" && iface != "virtio" {
			add(builder.CodePreflightCapacityFirecrackerIgnored,
				fmt.Sprintf("hardware.drives[%d].interface", position), fmt.Sprintf("hardware.drives.%d.interface", position),
				fmt.Sprintf(
					"device %q is a firecracker VM, which ignores drive interface %q and always uses virtio",
					device.hostname, iface,
				))
		}
	}

	return issues, disks
}

// firecrackerInterfaceIssues returns the interface issues of a firecracker
// device and the number of its interfaces.
func firecrackerInterfaceIssues(device preflightDevice, interfaces []any) ([]builder.Issue, int) {
	var (
		issues []builder.Issue
		nics   int
	)

	add := firecrackerAdder(device, &issues)

	for position, entry := range interfaces {
		iface := specMap(entry)
		if iface == nil {
			continue
		}

		nics++

		if specString(iface["type"]) == "serial" {
			add(builder.CodePreflightCapacityFirecracker,
				fmt.Sprintf("network.interfaces[%d].type", position), fmt.Sprintf("network.interfaces.%d.type", position),
				fmt.Sprintf(
					"device %q is a firecracker VM, whose one serial port is its console, so it cannot have serial interface %q",
					device.hostname, specString(iface["name"]),
				))
		}

		if qinq, _ := iface["qinq"].(bool); qinq {
			add(builder.CodePreflightCapacityFirecracker,
				fmt.Sprintf("network.interfaces[%d].qinq", position), fmt.Sprintf("network.interfaces.%d.qinq", position),
				fmt.Sprintf(
					"device %q is a firecracker VM, and interface %q uses QinQ, which is not supported for firecracker nodes yet",
					device.hostname, specString(iface["name"]),
				))
		}
	}

	return issues, nics
}

// preflightBridgeUse is the first interface of a device that names a bridge.
// An issue about the bridge is located at this interface.
type preflightBridgeUse struct {
	device   preflightDevice
	position int
}

// preflightNetworks is what the devices of the document need of the network.
// It holds the VLANs their interfaces are on, each name once and sorted. It
// also holds the bridges they name, each with its first use. The key "" is the
// default bridge of the experiment, which an interface names when it names no
// bridge or "phenix".
type preflightNetworks struct {
	vlans   []string
	bridges map[string]*preflightBridgeUse
}

// networkNeeds reads what the devices of the document need of the network. An
// interface whose connection point is connected on the canvas is on the
// network it is connected to, as publishing writes it. Any other interface is
// on the VLAN its spec names, if any.
func networkNeeds(doc *builder.Document) preflightNetworks {
	var (
		connected = connectedNetworks(doc)
		vlans     = map[string]bool{}
		needs     = preflightNetworks{vlans: nil, bridges: map[string]*preflightBridgeUse{}}
	)

	for _, device := range preflightDevices(doc) {
		for position, entry := range specItems(specMap(device.spec["network"])["interfaces"]) {
			iface := specMap(entry)
			if iface == nil {
				continue
			}

			vlan := specString(iface["vlan"])
			if network, ok := handleNetwork(device, specString(iface["name"]), connected); ok {
				vlan = network
			}

			if vlan != "" {
				vlans[vlan] = true
			}

			bridge := specString(iface["bridge"])
			if bridge == preflightDefaultBridge {
				bridge = ""
			}

			if needs.bridges[bridge] == nil {
				needs.bridges[bridge] = &preflightBridgeUse{device: device, position: position}
			}
		}
	}

	needs.vlans = slices.Sorted(maps.Keys(vlans))

	return needs
}

// connectedNetworks returns the name of the network that each connected
// connection point of a device is connected to. The key is the node ID of the
// device and the ID of the connection point, joined by a slash.
func connectedNetworks(doc *builder.Document) map[string]string {
	devices := make(map[string]bool, len(doc.Nodes))

	for i := range doc.Nodes {
		if doc.Nodes[i].Kind == builder.NodeKindDevice {
			devices[doc.Nodes[i].ID] = true
		}
	}

	networks := make(map[string]string, len(doc.Networks))

	for i := range doc.Networks {
		networks[doc.Networks[i].ID] = doc.Networks[i].Name
	}

	connected := make(map[string]string, len(doc.Edges))

	for i := range doc.Edges {
		edge := &doc.Edges[i]

		network, ok := networks[edge.NetworkID]
		if !ok {
			continue
		}

		if devices[edge.SourceNodeID] && edge.SourceHandleID != "" {
			connected[edge.SourceNodeID+"/"+edge.SourceHandleID] = network
		}

		if devices[edge.TargetNodeID] && edge.TargetHandleID != "" {
			connected[edge.TargetNodeID+"/"+edge.TargetHandleID] = network
		}
	}

	return connected
}

// handleNetwork returns the network that the connection point of the device
// for the spec interface name is connected to. It matches the name exactly,
// else ignoring case, as publishing does.
func handleNetwork(device preflightDevice, name string, connected map[string]string) (string, bool) {
	var (
		fallback string
		found    bool
	)

	for _, handle := range device.node.Device.Interfaces {
		network, ok := connected[device.node.ID+"/"+handle.ID]
		if !ok {
			continue
		}

		if handle.Name == name {
			return network, true
		}

		if !found && strings.EqualFold(handle.Name, name) {
			fallback, found = network, true
		}
	}

	return fallback, found
}

// networkCheck compares what the devices of the document need of the network
// with the named experiment (if any), the VLANs running experiments hold and
// the bridges of the cluster hosts. A part that cannot be read leaves only
// that part unchecked.
func networkCheck(ctx context.Context, doc *builder.Document, experiment string, env PreflightEnvironment) PreflightResult {
	var (
		needs         = networkNeeds(doc)
		parts         []string
		unchecked     []string
		issues        []builder.Issue
		defaultBridge = preflightDefaultBridge
		bridgeKnown   = true
	)

	switch experiment {
	case "":
		parts = append(parts,
			"the diagram's devices use "+plural(len(needs.vlans), "VLAN", "VLANs"),
			"no VLAN range applies, because the check has no experiment",
		)
	default:
		settings, err := env.Experiment(ctx, experiment)
		if err != nil {
			bridgeKnown = false

			unchecked = append(unchecked, unavailableReason("experiment "+experiment, err)+
				". The check did not compare the VLAN range and default bridge of the experiment")

			break
		}

		if settings.DefaultBridge != "" {
			defaultBridge = settings.DefaultBridge
		}

		rangeIssues, part := vlanRangeIssues(doc, needs.vlans, experiment, settings)
		issues = append(issues, rangeIssues...)
		parts = append(parts, part)
	}

	aliasIssues, aliasPart, aliasUnchecked := aliasesInUse(ctx, doc, experiment, env)
	issues = append(issues, aliasIssues...)
	parts = append(parts, aliasPart...)
	unchecked = append(unchecked, aliasUnchecked...)

	wanted := wantedBridges(needs.bridges, defaultBridge, bridgeKnown)

	bridgeIssues, bridgePart, bridgeUnchecked := missingBridges(ctx, wanted, env)
	issues = append(issues, bridgeIssues...)
	parts = append(parts, bridgePart...)
	unchecked = append(unchecked, bridgeUnchecked...)

	for _, reason := range unchecked {
		issues = append(issues, unavailableIssue(reason))
	}

	sentences := make([]string, 0, len(parts)+len(unchecked))
	for _, part := range slices.Concat(parts, unchecked) {
		sentences = append(sentences, sentence(part))
	}

	summary := strings.Join(sentences, " ")

	return preflightResult(PreflightNetwork, summary, issues, len(unchecked) > 0)
}

// vlanRangeIssues compares the VLANs the devices of the document use, and the
// VLAN aliases of its networks, with the VLAN range of the experiment (see
// [v1.VLANSpec.Range]). It returns the issues and the part of the summary that
// says what was compared.
func vlanRangeIssues(
	doc *builder.Document,
	vlans []string,
	experiment string,
	settings PreflightExperiment,
) ([]builder.Issue, string) {
	used := plural(len(vlans), "VLAN", "VLANs")

	low, high, ok := v1.VLANSpec{AliasesF: nil, MinF: settings.VLANMin, MaxF: settings.VLANMax}.Range()
	if !ok {
		return nil, fmt.Sprintf("the diagram's devices use %s. Experiment %s sets no VLAN range", used, experiment)
	}

	var (
		size   = max(high-low+1, 0)
		issues []builder.Issue
	)

	if len(vlans) > size {
		issues = append(issues, builder.NewIssue(builder.CodePreflightNetworkVLANRange, "", fmt.Sprintf(
			"the diagram's devices use %s, and experiment %s's VLAN range %d to %d has %s",
			used, experiment, low, high, plural(size, "VLAN", "VLANs"),
		)))
	}

	for i := range doc.Networks {
		network := &doc.Networks[i]
		if network.Alias == nil || (*network.Alias >= low && *network.Alias <= high) {
			continue
		}

		issue := builder.NewIssue(builder.CodePreflightNetworkVLANRange, fmt.Sprintf("networks[%d].alias", i), fmt.Sprintf(
			"network %q has VLAN alias %d, outside experiment %s's VLAN range %d to %d",
			network.Name, *network.Alias, experiment, low, high,
		))
		issue.NetworkID = network.ID
		issues = append(issues, issue)
	}

	return issues, fmt.Sprintf(
		"the diagram's devices use %s. The VLAN range of experiment %s is %d to %d", used, experiment, low, high,
	)
}

// aliasesInUse finds the VLAN aliases of the document among the VLANs of the
// running experiments the caller may see, except the named one. When it leaves
// out an experiment the caller may not see, it says so without naming it.
func aliasesInUse(
	ctx context.Context,
	doc *builder.Document,
	experiment string,
	env PreflightEnvironment,
) ([]builder.Issue, []string, []string) {
	aliased := 0

	for i := range doc.Networks {
		if doc.Networks[i].Alias != nil {
			aliased++
		}
	}

	if aliased == 0 {
		return nil, nil, nil
	}

	used, err := env.VLANsInUse(ctx, experiment)
	if err != nil {
		return nil, nil, []string{
			unavailableReason("the VLANs of running experiments", err) + ". The check did not compare VLAN aliases",
		}
	}

	byID := make(map[int]PreflightVLAN, len(used.InUse))

	for _, vlan := range used.InUse {
		if _, ok := byID[vlan.ID]; !ok {
			byID[vlan.ID] = vlan
		}
	}

	var issues []builder.Issue

	for i := range doc.Networks {
		network := &doc.Networks[i]
		if network.Alias == nil {
			continue
		}

		vlan, ok := byID[*network.Alias]
		if !ok {
			continue
		}

		message := fmt.Sprintf(
			"network %q has VLAN alias %d, which running experiment %s uses for VLAN %q",
			network.Name, *network.Alias, vlan.Experiment, vlan.Alias,
		)

		issue := builder.NewIssue(builder.CodePreflightNetworkAliasInUse, fmt.Sprintf("networks[%d].alias", i), message)
		issue.NetworkID = network.ID
		issues = append(issues, issue)
	}

	part := "the check compared " + plural(aliased, "VLAN alias", "VLAN aliases") + " with running experiments"
	if used.Hidden {
		part += ". The check did not compare running experiments that your role cannot list"
	}

	return issues, []string{part}, nil
}

// wantedBridges returns the bridges the devices of the document are on, by
// name. Each bridge has the interface an issue about it is located at (none
// for the default bridge of the experiment, which no interface names). It
// leaves out the default bridge when it is not known.
func wantedBridges(
	uses map[string]*preflightBridgeUse,
	defaultBridge string,
	known bool,
) map[string]*preflightBridgeUse {
	wanted := make(map[string]*preflightBridgeUse, len(uses))

	if _, used := uses[""]; used && known {
		wanted[defaultBridge] = nil
	}

	// An interface can also name the default bridge.
	for name, use := range uses {
		if name != "" {
			wanted[name] = use
		}
	}

	return wanted
}

// missingBridges finds each wanted bridge among the bridges of the schedulable
// hosts. A bridge that a host does not have is a warning, because minimega
// creates a bridge when a VM starts on it. It returns the issues, the part of
// the summary that says what was compared, and why the bridges could not be
// compared, if they could not.
func missingBridges(
	ctx context.Context,
	wanted map[string]*preflightBridgeUse,
	env PreflightEnvironment,
) ([]builder.Issue, []string, []string) {
	if len(wanted) == 0 {
		return nil, nil, nil
	}

	hostBridges, err := env.Bridges(ctx)

	switch {
	case err != nil:
		return nil, nil, []string{unavailableReason("the bridges of the cluster hosts", err) + ". The check did not compare bridges"}
	case len(hostBridges) == 0:
		return nil, nil, []string{"no cluster host listed its bridges. The check did not compare bridges"}
	}

	var (
		hosts  = slices.Sorted(maps.Keys(hostBridges))
		names  = slices.Sorted(maps.Keys(wanted))
		issues []builder.Issue
	)

	for _, name := range names {
		var missing []string

		for _, host := range hosts {
			if !slices.Contains(hostBridges[host], name) {
				missing = append(missing, host)
			}
		}

		if len(missing) == 0 {
			continue
		}

		message := fmt.Sprintf(
			"bridge %q does not exist on %s %s. minimega creates it there when the experiment starts",
			name, pluralWord(len(missing), "host", "hosts"), listed(missing),
		)

		if use := wanted[name]; use != nil {
			issues = append(issues, use.device.issue(
				builder.CodePreflightNetworkBridge,
				fmt.Sprintf("spec.network.interfaces[%d].bridge", use.position),
				fmt.Sprintf("spec.network.interfaces.%d.bridge", use.position),
				message,
			))

			continue
		}

		issues = append(issues, builder.NewIssue(builder.CodePreflightNetworkBridge, "", message))
	}

	return issues, []string{fmt.Sprintf(
		"the check compared %s with the bridges of %s",
		plural(len(names), "bridge", "bridges"), plural(len(hosts), "host", "hosts"),
	)}, nil
}

// disksCheck finds each drive image of the document among the disk images of
// the server, by file name, as the editor does, and checks its kind. An empty
// image list means minimega did not answer, so the check is unavailable.
func disksCheck(ctx context.Context, doc *builder.Document, env PreflightEnvironment) PreflightResult {
	images, err := env.DiskImages(ctx)
	if err != nil {
		return unavailableResult(PreflightDisks, unavailableReason("the server's disk images", err))
	}

	if len(images) == 0 {
		return unavailableResult(PreflightDisks, "the server listed no disk images, as it does when it cannot reach minimega")
	}

	kinds := make(map[string]string, len(images))
	for _, image := range images {
		kinds[image.Name] = image.Kind
	}

	var (
		issues []builder.Issue
		drives int
	)

	for _, device := range preflightDevices(doc) {
		vmType := device.vmType()

		for position, entry := range specItems(specMap(device.spec["hardware"])["drives"]) {
			image := specString(specMap(entry)["image"])
			if image == "" {
				continue
			}

			drives++

			var (
				path  = fmt.Sprintf("spec.hardware.drives[%d].image", position)
				field = fmt.Sprintf("spec.hardware.drives.%d.image", position)
			)

			kind, found := kinds[image[strings.LastIndex(image, "/")+1:]]

			switch {
			case !found:
				issues = append(issues, device.issue(builder.CodePreflightDiskMissing, path, field, fmt.Sprintf(
					"device %q uses drive image %q, which is not one of the server's disk images", device.hostname, image,
				)))
			case !imageFits(kind, vmType):
				issues = append(issues, device.issue(builder.CodePreflightDiskKind, path, field, fmt.Sprintf(
					"device %q is %s, but its drive image %q is %s",
					device.hostname, deviceKind(vmType), image, imageKind(kind),
				)))
			}
		}
	}

	summary := "No device names a drive image."
	if drives > 0 {
		summary = fmt.Sprintf(
			"Found: %d of %s, among the server's %s.",
			drives-len(issues), plural(drives, "drive image", "drive images"),
			plural(len(images), "disk image", "disk images"),
		)
	}

	return preflightResult(PreflightDisks, summary, issues, false)
}

// imageFits reports whether an image of kind fits a device of vmType (see
// [preflightDevice.vmType]). A container takes a container image, a kvm VM a
// VM or ISO image, and a firecracker VM, which has no CD-ROM, a VM image. An
// image of unknown kind fits any device.
func imageFits(kind, vmType string) bool {
	switch kind {
	case PreflightImageContainer:
		return vmType == preflightContainerType
	case PreflightImageVM:
		return vmType != preflightContainerType
	case PreflightImageISO:
		return vmType == preflightKVMType
	}

	return true
}

// deviceKind names what a device of vmType is, as a message says it.
func deviceKind(vmType string) string {
	switch vmType {
	case preflightContainerType:
		return "a container"
	case firecracker.VMType:
		return "a firecracker VM"
	}

	return "a kvm VM"
}

// imageKind names the kind of an image, as a message says it.
func imageKind(kind string) string {
	switch kind {
	case PreflightImageContainer:
		return "a container image"
	case PreflightImageISO:
		return "an ISO image"
	case PreflightImageVM:
		return "a VM image"
	}

	return "an image of unknown kind"
}

// appsCheck reads each Scenario config the document lists, and finds each app
// it runs among the apps the server has. A scenario that does not exist fails
// the check. A scenario the caller may not read, or that cannot be read, makes
// the check unavailable, unless something else fails it.
func appsCheck(ctx context.Context, doc *builder.Document, env PreflightEnvironment) PreflightResult {
	if len(doc.Scenarios) == 0 {
		return preflightResult(PreflightApps, "The diagram lists no scenarios, so it needs no apps.", nil, false)
	}

	available, err := env.Apps(ctx)
	if err != nil {
		return unavailableResult(PreflightApps, unavailableReason("the server's apps", err))
	}

	var (
		issues     []builder.Issue
		apps       int
		missing    int
		read       int
		unreadable int
	)

	for i, scenario := range doc.Scenarios {
		path := fmt.Sprintf("scenarios[%d]", i)

		names, err := env.ScenarioApps(ctx, scenario)
		if err != nil {
			issue := scenarioIssue(path, scenario, err)
			if issue.Severity != builder.SeverityError {
				unreadable++
			}

			issues = append(issues, issue)

			continue
		}

		read++

		for _, name := range names {
			apps++

			if slices.Contains(available, name) {
				continue
			}

			missing++

			issues = append(issues, builder.NewIssue(builder.CodePreflightAppMissing, path, fmt.Sprintf(
				"scenario %q names app %q, which is not a default app, a built-in app or a user app "+
					"(phenix-app-%s on the server's PATH) of this server",
				scenario, name, name,
			)))
		}
	}

	summary := fmt.Sprintf(
		"Found: %d of %s in %s.",
		apps-missing, plural(apps, "app", "apps"), plural(read, "scenario", "scenarios"),
	)

	if unread := len(doc.Scenarios) - read; unread > 0 {
		summary += fmt.Sprintf(" The server could not read %s.", plural(unread, "scenario", "scenarios"))
	}

	return preflightResult(PreflightApps, summary, issues, unreadable > 0)
}

// scenarioIssue is the issue of a listed scenario that could not be read. It
// is the error preflight.app.scenario-missing for a scenario that does not
// exist. It is the warning preflight.app.scenario-unreadable for a scenario
// the caller may not read or that cannot be read now.
func scenarioIssue(path, scenario string, err error) builder.Issue {
	if errors.Is(err, ErrNotFound) {
		return builder.NewIssue(
			builder.CodePreflightScenarioMissing, path, fmt.Sprintf("scenario %q does not exist", scenario),
		)
	}

	return builder.NewIssue(
		builder.CodePreflightScenarioUnread, path, unavailableReason(fmt.Sprintf("scenario %q", scenario), err),
	)
}

// plural is n and the word for that many: "1 host", "2 hosts".
func plural(n int, one, many string) string {
	return strconv.Itoa(n) + " " + pluralWord(n, one, many)
}

// pluralWord is the word for n things.
func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

// listed names the first few of names, then how many more there are.
func listed(names []string) string {
	if len(names) <= preflightListed {
		return strings.Join(names, ", ")
	}

	return fmt.Sprintf("%s and %d more", strings.Join(names[:preflightListed], ", "), len(names)-preflightListed)
}

// sentence is text with its first letter capitalized and a final period.
func sentence(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return text
	}

	text = string(unicode.ToUpper(first)) + text[size:]
	if !strings.HasSuffix(text, ".") {
		text += "."
	}

	return text
}
