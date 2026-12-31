package util

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"

	expcapture "phenix/api/capture"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util/mm"
	"phenix/web/cache"
	"phenix/web/proto"
)

// ExperimentToProtobuf converts the experiment with the given VMs; its
// vm_count and delayed_vms count those VMs.
func ExperimentToProtobuf(
	exp types.Experiment,
	status cache.Status,
	vms []mm.VM,
) *proto.Experiment {
	var (
		pb     = experimentToProtobuf(exp, status)
		nodes  = IndexTopology(exp.Spec.Topology())
		counts vmCounts
	)

	pb.Vms = make([]*proto.VM, len(vms))

	for i, v := range vms {
		vm := VMToProtobufIndexed(pb.GetName(), v, nodes)

		pb.Vms[i] = vm
		counts.add(pb.GetRunning(), vm.GetDoNotBoot(), vm.GetExternal(), vm.GetDelayedStart())
	}

	pb.VmCount, pb.DelayedVms = counts.total, counts.delayed

	return pb
}

// ExperimentSummaryToProtobuf converts the experiment without its VMs. Its
// counts are those ExperimentToProtobuf gives for vm.ListConfigured(exp), read
// straight from the topology instead of from a VM built for every node.
func ExperimentSummaryToProtobuf(exp types.Experiment, status cache.Status) *proto.Experiment {
	pb := experimentToProtobuf(exp, status)

	topology := exp.Spec.Topology()
	if topology == nil {
		return pb
	}

	var (
		nodes  = IndexTopology(topology)
		counts vmCounts
	)

	for _, node := range topology.Nodes() {
		// A VM takes its delay and external flag from the first node with its
		// name, as VMToProtobufIndexed reads them, and do-not-boot from its own.
		first := nodes[node.General().Hostname()]
		dnb := node.General().DoNotBoot() != nil && *node.General().DoNotBoot()

		counts.add(pb.GetRunning(), dnb, first.External(), first.Delayed())
	}

	pb.VmCount, pb.DelayedVms = counts.total, counts.delayed

	return pb
}

// vmCounts is an experiment's vm_count and delayed_vms.
type vmCounts struct {
	total, delayed uint32
}

// add counts one VM: a stopped experiment counts every VM, a running one only
// those that boot and are not external. Delayed VMs count either way.
func (c *vmCounts) add(running, doNotBoot, external bool, delay string) {
	if !running || (!doNotBoot && !external) {
		c.total++
	}

	if delay != "" {
		c.delayed++
	}
}

// experimentScenarios lists the scenario an experiment was created from, then
// each other scenario its apps take configuration from, once each in app order.
func experimentScenarios(scenario string, apps []ifaces.ScenarioApp) []string {
	var names []string

	if scenario != "" {
		names = append(names, scenario)
	}

	for _, app := range apps {
		if from := app.FromScenario(); from != "" && !slices.Contains(names, from) {
			names = append(names, from)
		}
	}

	return names
}

// experimentToProtobuf converts all of the experiment but its VMs.
func experimentToProtobuf(exp types.Experiment, status cache.Status) *proto.Experiment {
	pb := &proto.Experiment{ //nolint:exhaustruct // partial initialization
		Name:      exp.Spec.ExperimentName(),
		Topology:  exp.Metadata.Annotations["topology"],
		Scenario:  exp.Metadata.Annotations["scenario"],
		StartTime: exp.Status.StartTime(),
		Running:   exp.Running(),
		Status:    string(status),
	}

	if exp.Running() {
		pb.Interrupted = exp.Status.Interrupted()
	}

	apps := make([]string, 0, len(exp.Apps()))

	for _, app := range exp.Apps() {
		apps = append(apps, app.Name())
	}

	pb.Apps = apps
	pb.Scenarios = experimentScenarios(exp.Metadata.Annotations["scenario"], exp.Apps())
	pb.Builder = BuilderLink(exp.Metadata.Annotations)

	var aliases map[string]int

	if exp.Running() {
		aliases = exp.Status.VLANs()

		var (
			minVal = 0
			maxVal = 0
		)

		for _, k := range exp.Status.VLANs() {
			if minVal == 0 || k < minVal {
				minVal = k
			}

			if maxVal == 0 || k > maxVal {
				maxVal = k
			}
		}

		pb.VlanMin = uint32(minVal)
		pb.VlanMax = uint32(maxVal)
	} else {
		aliases = exp.Spec.VLANs().Aliases()

		pb.VlanMin = uint32(exp.Spec.VLANs().Min()) //nolint:gosec // G115 VLAN IDs fit in a uint32
		pb.VlanMax = uint32(exp.Spec.VLANs().Max()) //nolint:gosec // G115 VLAN IDs fit in a uint32
	}

	if aliases != nil {
		vlans := make([]*proto.VLAN, 0, len(aliases))

		for alias := range aliases {
			vlan := &proto.VLAN{
				Vlan:  uint32(aliases[alias]), //nolint:gosec // G115 VLAN IDs fit in a uint32
				Alias: alias,
			}

			vlans = append(vlans, vlan)
		}

		pb.Vlans = vlans
		pb.VlanCount = uint32(len(aliases)) //nolint:gosec // G115 counts fit in a uint32
	}

	return pb
}

// BuilderExperimentAnnotation is the experiment annotation that records the
// Builder draft and published document that last published the experiment.
const BuilderExperimentAnnotation = "builder-experiment"

// BuilderLink returns the draft and the published document that the
// annotations' BuilderExperimentAnnotation names. It returns nil when the
// annotation is absent, does not decode, or names neither.
func BuilderLink(annotations map[string]string) *proto.BuilderLink {
	value, ok := annotations[BuilderExperimentAnnotation]
	if !ok {
		return nil
	}

	var record struct {
		DraftID    string `json:"draftId"`
		DocumentID string `json:"documentId"`
	}

	if err := json.Unmarshal([]byte(value), &record); err != nil {
		return nil
	}

	if record.DraftID == "" && record.DocumentID == "" {
		return nil
	}

	return &proto.BuilderLink{Draft: record.DraftID, Document: record.DocumentID}
}

// NodeIndex maps topology hostnames to their nodes so converting a list of VMs
// does one map lookup per VM instead of a linear topology scan.
type NodeIndex map[string]ifaces.NodeSpec

// IndexTopology builds a NodeIndex for the topology. Like FindNodeByName, the
// first node with a given hostname wins. A nil topology yields a nil index.
func IndexTopology(topology ifaces.TopologySpec) NodeIndex {
	if topology == nil {
		return nil
	}

	nodes := topology.Nodes()
	index := make(NodeIndex, len(nodes))

	for _, node := range nodes {
		name := node.General().Hostname()
		if _, ok := index[name]; !ok {
			index[name] = node
		}
	}

	return index
}

// VMToProtobuf converts one VM, looking its node up in the topology. Use
// VMToProtobufIndexed with IndexTopology when converting a list of VMs.
func VMToProtobuf(exp string, vm mm.VM, topology ifaces.TopologySpec) *proto.VM {
	return VMToProtobufIndexed(exp, vm, IndexTopology(topology))
}

// VMToProtobufIndexed converts one VM using a prebuilt topology node index.
func VMToProtobufIndexed(exp string, vm mm.VM, nodes NodeIndex) *proto.VM {
	v := vmToProtobuf(exp, vm)

	if node, ok := nodes[vm.Name]; ok {
		v.DelayedStart = node.Delayed()
		v.External = node.External()
	}

	return v
}

// AnnotationsToProtobuf converts a node's annotations for a single VM's
// response. No annotations convert to an empty object, so a response that
// carries them never reads as one that does not (VM lists send null).
func AnnotationsToProtobuf(annotations map[string]any) (*structpb.Struct, error) {
	out := new(structpb.Struct)

	if len(annotations) == 0 {
		return out, nil
	}

	// through JSON, which takes the nested lists and maps a config decodes to
	body, err := json.Marshal(annotations)
	if err != nil {
		return nil, fmt.Errorf("encoding annotations: %w", err)
	}

	if err := protojson.Unmarshal(body, out); err != nil {
		return nil, fmt.Errorf("converting annotations: %w", err)
	}

	return out, nil
}

func vmToProtobuf(exp string, vm mm.VM) *proto.VM {
	return &proto.VM{ //nolint:exhaustruct // partial initialization
		Name:            vm.Name,
		Description:     vm.Description,
		Host:            vm.Host,
		Ipv4:            vm.IPv4,
		Cpus:            uint32(vm.CPUs), //nolint:gosec // G115 VM sizes fit in a uint32
		Ram:             uint32(vm.RAM),  //nolint:gosec // G115 VM sizes fit in a uint32
		Disk:            vm.Disk,
		InjectPartition: uint32(vm.InjectPartition), //nolint:gosec // G115 partition numbers are small
		OsType:          vm.OSType,
		Uptime:          vm.Uptime,
		Networks:        vm.Networks,
		Taps:            vm.Taps,
		Captures:        CapturesToProtobuf(vm.Captures),
		DoNotBoot:       vm.DoNotBoot,
		Screenshot:      vm.Screenshot,
		Running:         vm.Running,
		Busy:            vm.Busy,
		Experiment:      exp,
		State:           vm.State,
		CdRom:           vm.CdRom,
		Tags:            vm.Tags,
		CcActive:        vm.CCActive,
		Snapshot:        vm.Snapshot,
	}
}

func CaptureToProtobuf(capture mm.Capture) *proto.Capture {
	return &proto.Capture{
		Vm:        capture.VM,
		Interface: uint32(capture.Interface), //nolint:gosec // G115 interface indexes are small
		Filepath:  capture.Filepath,
		Id:        capture.ID,
		State:     capture.State,
		Format:    capture.Format,
		Packets:   capture.Packets,
		Kdrops:    capture.KDrops,
		Size:      capture.Size,
		Error:     capture.Error,
		Kind:      "",
		Vlan:      "",
		Start:     "",
		Stop:      "",
		File:      "",
	}
}

// VMCaptureToProtobuf converts a VM interface capture with what the server recorded of it. Its start and stop are
// RFC 3339 times in UTC, empty when unknown or while it runs.
func VMCaptureToProtobuf(c expcapture.VMCapture) *proto.Capture {
	pb := CaptureToProtobuf(c.Capture)

	pb.Kind, pb.Vlan, pb.File = c.Kind, c.VLAN, c.File
	pb.Start, pb.Stop = rfc3339(c.Start), rfc3339(c.Stop)

	return pb
}

// VMCapturesToProtobuf converts VM interface captures as VMCaptureToProtobuf does; never nil.
func VMCapturesToProtobuf(captures []expcapture.VMCapture) []*proto.Capture {
	pb := make([]*proto.Capture, len(captures))

	for i, c := range captures {
		pb[i] = VMCaptureToProtobuf(c)
	}

	return pb
}

// rfc3339 is t as an RFC 3339 time in UTC, empty for the zero time.
func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}

	return t.UTC().Format(time.RFC3339)
}

// skewWarning is how far a stream's clock may be from the head node's before its rows warn: half of minimega's
// default reorder window of 1 s.
const skewWarning = 500 * time.Millisecond

// ExperimentCaptureToProtobuf converts an experiment capture whose file, relative to the experiment's files
// directory, is file ("" when it is not there).
func ExperimentCaptureToProtobuf(c mm.NamespaceCapture, file string) *proto.ExperimentCapture {
	streams := make([]*proto.CaptureStream, len(c.Streams))

	for i, s := range c.Streams {
		streams[i] = &proto.CaptureStream{
			Host:        s.Host,
			Bridge:      s.Bridge,
			State:       s.State,
			Counters:    captureCountersToProtobuf(s.CaptureCounters),
			SkewWarning: s.Skew > skewWarning || s.Skew < -skewWarning,
		}
	}

	vlans := c.VLANs
	if vlans == nil {
		vlans = []string{}
	}

	return &proto.ExperimentCapture{
		Id:       c.ID,
		State:    c.State,
		Running:  c.Running(),
		Path:     c.Path,
		File:     file,
		Format:   c.Format,
		Vlans:    vlans,
		Filter:   c.Filter,
		Start:    c.Start,
		Size:     c.Size,
		Error:    c.Error,
		Counters: captureCountersToProtobuf(c.CaptureCounters),
		Streams:  streams,
	}
}

func captureCountersToProtobuf(c mm.CaptureCounters) *proto.CaptureCounters {
	return &proto.CaptureCounters{
		Ports:   c.Ports,
		Packets: c.Packets,
		Bytes:   c.Bytes,
		Kdrops:  c.KDrops,
		Pdrops:  c.PDrops,
		Qdrops:  c.QDrops,
		Lost:    c.Lost,
		Late:    c.Late,
		LagMs:   float64(c.Lag) / float64(time.Millisecond),
		SkewMs:  float64(c.Skew) / float64(time.Millisecond),
	}
}

func CapturesToProtobuf(captures []mm.Capture) []*proto.Capture {
	pb := make([]*proto.Capture, len(captures))

	for i, capture := range captures {
		pb[i] = CaptureToProtobuf(capture)
	}

	return pb
}

func ExperimentScheduleToProtobuf(exp types.Experiment) *proto.ExperimentSchedule {
	sched := make([]*proto.Schedule, 0, len(exp.Spec.Schedules()))

	for vm, host := range exp.Spec.Schedules() {
		sched = append(sched, &proto.Schedule{Vm: vm, Host: host}) //nolint:exhaustruct // partial initialization
	}

	return &proto.ExperimentSchedule{Schedule: sched, Warnings: nil}
}
