package v1

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	ifaces "phenix/types/interfaces"
	"phenix/util/firecracker"
	"phenix/util/mm"
	"phenix/util/plog"
)

var (
	// ErrFirecrackerNode is the error that node validation wraps when a
	// firecracker node sets something that minimega cannot launch.
	ErrFirecrackerNode = errors.New("firecracker node")

	// ErrFirecrackerOnly is the error that node validation wraps when a node
	// of another VM type sets a field that only firecracker nodes use.
	ErrFirecrackerOnly = errors.New("firecracker-only setting")
)

type Node struct {
	AnnotationsF map[string]any    `json:"annotations" mapstructure:"annotations" structs:"annotations" yaml:"annotations"`
	LabelsF      map[string]string `json:"labels"      mapstructure:"labels"      structs:"labels"      yaml:"labels"`
	TypeF        string            `json:"type"        mapstructure:"type"        structs:"type"        yaml:"type"`
	GeneralF     *General          `json:"general"     mapstructure:"general"     structs:"general"     yaml:"general"`
	HardwareF    *Hardware         `json:"hardware"    mapstructure:"hardware"    structs:"hardware"    yaml:"hardware"`
	NetworkF     *Network          `json:"network"     mapstructure:"network"     structs:"network"     yaml:"network"`
	InjectionsF  []*Injection      `json:"injections"  mapstructure:"injections"  structs:"injections"  yaml:"injections"`
	DeletionsF   []*Deletion       `json:"deletions"   mapstructure:"deletions"   structs:"deletions"   yaml:"deletions"`
	AdvancedF    map[string]string `json:"advanced"    mapstructure:"advanced"    structs:"advanced"    yaml:"advanced"`
	OverridesF   map[string]string `json:"overrides"   mapstructure:"overrides"   structs:"overrides"   yaml:"overrides"`
	DelayF       *Delay            `json:"delay"       mapstructure:"delay"       structs:"delay"       yaml:"delay"`
	CommandsF    []string          `json:"commands"    mapstructure:"commands"    structs:"commands"    yaml:"commands"`
	ExternalF    *bool             `json:"external"    mapstructure:"external"    structs:"external"    yaml:"external"`
}

func (n Node) Annotations() map[string]any {
	return n.AnnotationsF
}

func (n Node) Labels() map[string]string {
	return n.LabelsF
}

func (n Node) Type() string {
	return n.TypeF
}

func (n Node) General() ifaces.NodeGeneral {
	return n.GeneralF
}

func (n Node) Hardware() ifaces.NodeHardware {
	return n.HardwareF
}

func (n Node) Network() ifaces.NodeNetwork {
	return n.NetworkF
}

func (n Node) Injections() []ifaces.NodeInjection {
	injects := make([]ifaces.NodeInjection, len(n.InjectionsF))

	for i, j := range n.InjectionsF {
		injects[i] = j
	}

	return injects
}

func (n Node) Deletions() []ifaces.NodeDeletion {
	deletions := make([]ifaces.NodeDeletion, len(n.DeletionsF))

	for i, j := range n.DeletionsF {
		deletions[i] = j
	}

	return deletions
}

func (n Node) Delay() ifaces.NodeDelay {
	if n.DelayF == nil {
		return new(Delay)
	}

	return n.DelayF
}

func (n Node) Advanced() map[string]string {
	return n.AdvancedF
}

// ErrHardwareConflict is the validation error of a node whose hardware machine or vga field differs from the
// value that its advanced settings set.
var ErrHardwareConflict = errors.New("hardware setting conflicts with the advanced settings")

// EffectiveVGA is the display adapter that phenix sets with `vm config vga` for the node: the hardware vga field.
// It is empty when the field is not set, and the VM then gets the advanced VGA setting or the minimega default (std).
func (n Node) EffectiveVGA() string {
	return n.HardwareF.VGA()
}

// HardwareConflict is a hardware field of a node that differs from the value that the advanced settings set.
type HardwareConflict struct {
	Field    string // machine or vga
	Value    string
	Advanced string
}

// HardwareConflicts returns the first conflict of the hardware machine field and of the hardware vga field with the
// advanced settings: the key of the same name, then the last value in qemu-append, which QEMU reads after the options
// of minimega. An empty field has no conflict. The error wraps [mm.ErrArgSyntax] when minimega cannot split qemu-append.
func HardwareConflicts(machine, vga string, advanced map[string]string) ([]HardwareConflict, error) {
	if machine == "" && vga == "" {
		return nil, nil
	}

	args, err := mm.SplitArgs(advanced["qemu-append"])
	if err != nil {
		return nil, fmt.Errorf("advanced qemu-append: %w", err)
	}

	appended := make(map[string]string)

	for i, arg := range args {
		var value string
		if i+1 < len(args) {
			value = args[i+1]
		}

		// QEMU takes an option with one dash or two.
		switch arg {
		case "-vga", "--vga":
			appended["vga"] = value
		case "-machine", "--machine", "-M", "--M":
			if name := machineType(value); name != "" {
				appended["machine"] = name
			}
		}
	}

	var conflicts []HardwareConflict

	for _, field := range []struct{ name, value string }{{"machine", machine}, {"vga", vga}} {
		if field.value == "" {
			continue
		}

		key := advanced[field.name]
		last, ok := appended[field.name]

		switch {
		case key != "" && key != field.value:
			conflicts = append(conflicts, HardwareConflict{Field: field.name, Value: field.value, Advanced: key})
		case ok && last != field.value:
			conflicts = append(conflicts, HardwareConflict{Field: field.name, Value: field.value, Advanced: last})
		}
	}

	return conflicts, nil
}

// machineType returns the machine type that a value of the QEMU -machine option sets: a first item with no "=", or the
// type property. It returns "" for a value that sets only other properties.
func machineType(value string) string {
	var name string

	for i, item := range strings.Split(value, ",") {
		key, property, found := strings.Cut(item, "=")

		switch {
		case !found && i == 0:
			name = item
		case found && key == "type":
			name = property
		}
	}

	return name
}

// ValidateHardware returns an error wrapping [mm.ErrUnsafeArg] for a non-empty machine or vga that fails
// [mm.ValidateArg], an error wrapping [ErrHardwareConflict] that names each of the [HardwareConflicts], or the error
// of HardwareConflicts. The schema matches a key by exact case and the decode of a node does not, so a key such as
// Vga gets no schema check.
func ValidateHardware(machine, vga string, advanced map[string]string) error {
	for _, field := range []struct{ name, value string }{{"machine", machine}, {"vga", vga}} {
		if field.value == "" {
			continue
		}

		if err := mm.ValidateArg(field.value); err != nil {
			return fmt.Errorf("hardware %s: %w", field.name, err)
		}
	}

	conflicts, err := HardwareConflicts(machine, vga, advanced)
	if err != nil || len(conflicts) == 0 {
		return err
	}

	texts := make([]string, len(conflicts))
	for i, c := range conflicts {
		texts[i] = fmt.Sprintf("hardware %s is %q, but the advanced settings set %s %q; remove one of them",
			c.Field, c.Value, c.Field, c.Advanced)
	}

	return fmt.Errorf("%w: %s", ErrHardwareConflict, strings.Join(texts, "; "))
}

func (n Node) Overrides() map[string]string {
	return n.OverridesF
}

func (n Node) Commands() []string {
	return n.CommandsF
}

func (n Node) External() bool {
	return n.ExternalF != nil && *n.ExternalF
}

// ManagedByPhenix reports whether Phenix owns this node as a managed minimega
// VM-like resource. External/HIL nodes remain part of the topology, but Phenix
// does not schedule or launch them.
func (n Node) ManagedByPhenix() bool {
	return !n.External()
}

// Launchable reports whether Phenix should start this node as a managed VM.
// Nodes marked do_not_boot remain managed and schedulable, but are not started
// automatically.
func (n Node) Launchable() bool {
	return n.ManagedByPhenix() && !n.doNotBoot()
}

// Schedulable reports whether this node participates in Phenix scheduling.
func (n Node) Schedulable() bool {
	return n.ManagedByPhenix()
}

func (n Node) doNotBoot() bool {
	if n.GeneralF == nil || n.GeneralF.DoNotBootF == nil {
		return false
	}

	return *n.GeneralF.DoNotBootF
}

func (n *Node) SetInjections(injections []ifaces.NodeInjection) {
	injects := make([]*Injection, len(injections))

	for i, j := range injections {
		inj, _ := j.(*Injection)
		injects[i] = inj
	}

	n.InjectionsF = injects
}

func (n *Node) SetDeletions(deletions []ifaces.NodeDeletion) {
	deletionList := make([]*Deletion, len(deletions))

	for i, j := range deletions {
		del, _ := j.(*Deletion)
		deletionList[i] = del
	}

	n.DeletionsF = deletionList
}

func (n *Node) SetType(t string) {
	n.TypeF = t
}

func (n *Node) SetLabels(m map[string]string) {
	n.LabelsF = m
}

func (n *Node) SetAnnotations(m map[string]any) {
	n.AnnotationsF = m
}

func (n *Node) AddAnnotation(k string, i any) {
	if n.AnnotationsF == nil {
		n.AnnotationsF = make(map[string]any)
	}

	n.AnnotationsF[k] = i
}

func (n *Node) AddTimerDelay(delay string) {
	n.delay().TimerF = delay
}

func (n *Node) AddUserDelay(delay bool) {
	n.delay().UserF = delay
}

func (n *Node) AddC2Delay(hostname string, useuuid bool) {
	d := n.delay()
	d.C2F = append(d.C2F, C2Delay{HostnameF: hostname, UseUUIDF: useuuid})
}

// delay returns the delay of the node, and makes it first when the node has none.
func (n *Node) delay() *Delay {
	if n.DelayF == nil {
		n.DelayF = new(Delay)
	}

	return n.DelayF
}

func (n *Node) AddLabel(k, v string) {
	if n.LabelsF == nil {
		n.LabelsF = make(map[string]string)
	}

	n.LabelsF[k] = v
}

func (n *Node) AddHardware(os string, vcpu, memory int) ifaces.NodeHardware {
	h := &Hardware{ //nolint:exhaustruct // partial initialization
		OSTypeF: os,
		VCPUF:   vcpu,
		MemoryF: memory,
	}

	n.HardwareF = h

	return h
}

func (n *Node) AddNetworkInterface(typ, name, vlan string) ifaces.NodeNetworkInterface {
	i := &Interface{ //nolint:exhaustruct // partial initialization
		TypeF: typ,
		NameF: name,
		VLANF: vlan,
	}

	if n.NetworkF == nil {
		n.NetworkF = new(Network)
	}

	n.NetworkF.InterfacesF = append(n.NetworkF.InterfacesF, i)

	return i
}

func (n *Node) AddNetworkRoute(dest, next string, cost int) {
	r := Route{
		DestinationF: dest,
		NextF:        next,
		CostF:        &cost,
	}

	if n.NetworkF == nil {
		n.NetworkF = new(Network)
	}

	n.NetworkF.RoutesF = append(n.NetworkF.RoutesF, r)
}

func (n *Node) AddNetworkNAT(nats []map[string][]string) {
	for _, nat := range nats {
		natConfig := new(NAT)
		for out, ins := range nat {
			natConfig.OutF = out
			natConfig.InF = append(natConfig.InF, ins...)
		}

		n.NetworkF.NATF = append(n.NetworkF.NATF, *natConfig)
	}
}

func (n *Node) AddNetworkOSPF(routerID string, dead, hello, retrans int, areas map[int][]string) {
	n.NetworkF.OSPFF = new(OSPF)
	n.NetworkF.OSPFF.RouterIDF = routerID
	n.NetworkF.OSPFF.DeadIntervalF = &dead
	n.NetworkF.OSPFF.HelloIntervalF = &hello
	n.NetworkF.OSPFF.RetransmissionIntervalF = &retrans

	for id, networks := range areas {
		area := new(Area)
		area.AreaIDF = &id

		for _, net := range networks {
			areaNetwork := AreaNetwork{NetworkF: net}
			area.AreaNetworksF = append(area.AreaNetworksF, areaNetwork)
		}

		n.NetworkF.OSPFF.AreasF = append(n.NetworkF.OSPFF.AreasF, *area)
	}
}

// AddInject adds a file injection, or replaces the one with the same
// destination. It adds nothing to a node with the disable-injects label, or to
// a firecracker node whose first drive is read only, which minimega cannot
// inject into.
func (n *Node) AddInject(src, dst, perms, desc string) {
	if _, ok := n.LabelsF["disable-injects"]; ok {
		return
	}

	if n.GeneralF != nil && n.GeneralF.VMTypeF == firecracker.VMType && n.HardwareF.rootReadOnly() {
		plog.Warn(
			plog.TypeSystem,
			"first drive of firecracker node is read only; file not injected",
			"node", n.GeneralF.HostnameF,
			"destination", dst,
		)

		return
	}

	var exists bool

	for _, inject := range n.InjectionsF {
		if inject.DstF == dst {
			inject.SrcF = src
			inject.PermissionsF = perms
			inject.DescriptionF = desc

			exists = true

			break
		}
	}

	if !exists {
		n.InjectionsF = append(n.InjectionsF, &Injection{
			SrcF:         src,
			DstF:         dst,
			PermissionsF: perms,
			DescriptionF: desc,
		})
	}
}

func (n *Node) AddDeletion(path, desc string) {
	if _, ok := n.LabelsF["disable-injects"]; ok {
		return
	}

	var exists bool

	for _, deletion := range n.DeletionsF {
		if deletion.PathF == path {
			deletion.DescriptionF = desc

			exists = true

			break
		}
	}

	if !exists {
		n.DeletionsF = append(n.DeletionsF, &Deletion{
			PathF:        path,
			DescriptionF: desc,
		})
	}
}

func (n *Node) SetAdvanced(adv map[string]string) {
	n.AdvancedF = adv
}

func (n *Node) AddAdvanced(config, value string) {
	if n.AdvancedF == nil {
		n.AdvancedF = make(map[string]string)
	}

	n.AdvancedF[config] = value
}

func (n *Node) AddOverride(match, replace string) {
	if n.OverridesF == nil {
		n.OverridesF = make(map[string]string)
	}

	n.OverridesF[match] = replace
}

func (n *Node) AddCommand(cmd string) {
	// avoid duplicates
	if slices.Contains(n.CommandsF, cmd) {
		return
	}

	n.CommandsF = append(n.CommandsF, cmd)
}

// SetCommands replaces the node command list.
func (n *Node) SetCommands(commands []string) {
	n.CommandsF = commands
}

func (n Node) GetAnnotation(a string) (any, bool) {
	if n.AnnotationsF == nil {
		return nil, false
	}

	for k := range n.AnnotationsF {
		if k == a {
			return n.AnnotationsF[k], true
		}
	}

	return nil, false
}

func (n Node) Delayed() string {
	if n.DelayF == nil {
		return ""
	}

	if n.DelayF.TimerF != "" {
		return "timer:" + n.DelayF.TimerF
	}

	if n.DelayF.UserF {
		return "user"
	}

	if len(n.DelayF.C2F) > 0 {
		hosts := make([]string, len(n.DelayF.C2F))

		for i, host := range n.DelayF.C2F {
			hosts[i] = host.Hostname()
		}

		return "cc:" + strings.Join(hosts, ",")
	}

	return ""
}

type General struct {
	HostnameF    string `json:"hostname"    mapstructure:"hostname"    structs:"hostname"    yaml:"hostname"`
	DescriptionF string `json:"description" mapstructure:"description" structs:"description" yaml:"description"`
	VMTypeF      string `json:"vm_type"     mapstructure:"vm_type"     structs:"vm_type"     yaml:"vm_type"`
	SnapshotF    *bool  `json:"snapshot"    mapstructure:"snapshot"    structs:"snapshot"    yaml:"snapshot"`
	DoNotBootF   *bool  `json:"do_not_boot" mapstructure:"do_not_boot" structs:"do_not_boot" yaml:"do_not_boot"`
}

func (g *General) Hostname() string {
	if g == nil {
		return ""
	}

	return g.HostnameF
}

func (g *General) Description() string {
	if g == nil {
		return ""
	}

	return g.DescriptionF
}

func (g *General) VMType() string {
	if g == nil {
		return ""
	}

	return g.VMTypeF
}

func (g *General) Snapshot() *bool {
	if g == nil {
		return nil
	}

	if g.SnapshotF == nil {
		snapshot := false

		return &snapshot
	}

	return g.SnapshotF
}

func (g *General) SetSnapshot(b bool) {
	g.SnapshotF = &b
}

func (g *General) DoNotBoot() *bool {
	if g == nil {
		return nil
	}

	if g.DoNotBootF == nil {
		dnb := false

		return &dnb
	}

	return g.DoNotBootF
}

func (g *General) SetDoNotBoot(b bool) {
	g.DoNotBootF = &b
}

type Hardware struct {
	CPUF        string   `json:"cpu"                   mapstructure:"cpu"         structs:"cpu"                   yaml:"cpu"`
	VCPUF       int      `json:"vcpus"                 mapstructure:"vcpus"       structs:"vcpus"                 yaml:"vcpus"`
	MemoryF     int      `json:"memory"                mapstructure:"memory"      structs:"memory"                yaml:"memory"`
	OSTypeF     string   `json:"os_type"               mapstructure:"os_type"     structs:"os_type"               yaml:"os_type"`
	MachineF    string   `json:"machine,omitempty"     mapstructure:"machine"     structs:"machine,omitempty"     yaml:"machine,omitempty"`
	VGAF        string   `json:"vga,omitempty"         mapstructure:"vga"         structs:"vga,omitempty"         yaml:"vga,omitempty"`
	DrivesF     []*Drive `json:"drives"                mapstructure:"drives"      structs:"drives"                yaml:"drives"`
	KernelF     string   `json:"kernel,omitempty"      mapstructure:"kernel"      structs:"kernel,omitempty"      yaml:"kernel,omitempty"`
	InitrdF     string   `json:"initrd,omitempty"      mapstructure:"initrd"      structs:"initrd,omitempty"      yaml:"initrd,omitempty"`
	KernelArgsF string   `json:"kernel_args,omitempty" mapstructure:"kernel_args" structs:"kernel_args,omitempty" yaml:"kernel_args,omitempty"`
	ScratchF    string   `json:"scratch,omitempty"     mapstructure:"scratch"     structs:"scratch,omitempty"     yaml:"scratch,omitempty"`
}

func (h *Hardware) CPU() string {
	if h == nil {
		return ""
	}

	return h.CPUF
}

func (h *Hardware) VCPU() int {
	if h == nil {
		return 0
	}

	return h.VCPUF
}

func (h *Hardware) Memory() int {
	if h == nil {
		return 0
	}

	return h.MemoryF
}

func (h *Hardware) OSType() string {
	if h == nil {
		return ""
	}

	return h.OSTypeF
}

// Machine is the QEMU machine type of the VM, such as q35. When it is empty and the advanced settings set no machine,
// the VM gets the QEMU default.
func (h *Hardware) Machine() string {
	if h == nil {
		return ""
	}

	return h.MachineF
}

// VGA is the display adapter that the topology sets for the VM, such as virtio. Empty sets none: see
// [Node.EffectiveVGA] for the adapter that phenix gives the VM.
func (h *Hardware) VGA() string {
	if h == nil {
		return ""
	}

	return h.VGAF
}

func (h *Hardware) Drives() []ifaces.NodeDrive {
	if h == nil {
		return nil
	}

	drives := make([]ifaces.NodeDrive, len(h.DrivesF))

	for i, d := range h.DrivesF {
		drives[i] = d
	}

	return drives
}

func (h *Hardware) Kernel() string {
	if h == nil {
		return ""
	}

	return h.KernelF
}

func (h *Hardware) Initrd() string {
	if h == nil {
		return ""
	}

	return h.InitrdF
}

func (h *Hardware) KernelArgs() string {
	if h == nil {
		return ""
	}

	return h.KernelArgsF
}

// Scratch returns the size of the writable scratch drive that minimega adds
// to a firecracker node, such as 64M, or "" for none.
func (h *Hardware) Scratch() string {
	if h == nil {
		return ""
	}

	return h.ScratchF
}

// FirecrackerAppend returns the kernel command line the minimega script sets
// for a firecracker node: kernel_args, plus root=/dev/vda1 rw when it sets no
// root= for the kernel, or root=/dev/vda ro when the first drive is read only.
func (h *Hardware) FirecrackerAppend() string {
	return firecracker.KernelArgs(h.KernelArgs(), h.rootReadOnly())
}

// rootReadOnly reports whether the first drive is read only.
func (h *Hardware) rootReadOnly() bool {
	return h != nil && len(h.DrivesF) > 0 && h.DrivesF[0] != nil && h.DrivesF[0].ReadOnly()
}

func (h *Hardware) SetVCPU(v int) {
	h.VCPUF = v
}

func (h *Hardware) SetMemory(m int) {
	h.MemoryF = m
}

func (h *Hardware) AddDrive(disk string, part int) ifaces.NodeDrive {
	d := &Drive{ //nolint:exhaustruct // partial initialization
		ImageF:           disk,
		InjectPartitionF: &part,
	}

	h.DrivesF = append(h.DrivesF, d)

	return d
}

type Drive struct {
	ImageF           string `json:"image"               mapstructure:"image"            structs:"image"               yaml:"image"`
	IfaceF           string `json:"interface"           mapstructure:"interface"        structs:"interface"           yaml:"interface"`
	CacheModeF       string `json:"cache_mode"          mapstructure:"cache_mode"       structs:"cache_mode"          yaml:"cache_mode"`
	InjectPartitionF *int   `json:"inject_partition"    mapstructure:"inject_partition" structs:"inject_partition"    yaml:"inject_partition"`
	ReadOnlyF        bool   `json:"read_only,omitempty" mapstructure:"read_only"        structs:"read_only,omitempty" yaml:"read_only,omitempty"`
}

func (d Drive) Image() string {
	return d.ImageF
}

func (d Drive) Interface() string {
	return d.IfaceF
}

func (d Drive) CacheMode() string {
	return d.CacheModeF
}

// ReadOnly reports whether minimega attaches the drive read only. All the
// firecracker VMs that use its image then share it, without a copy.
func (d Drive) ReadOnly() bool {
	return d.ReadOnlyF
}

func (d Drive) InjectPartition() *int {
	if d.InjectPartitionF != nil {
		return d.InjectPartitionF
	}

	part := 1

	return &part
}

func (d *Drive) SetImage(i string) {
	d.ImageF = i
}

func (d *Drive) SetInjectPartition(p *int) {
	d.InjectPartitionF = p
}

type Injection struct {
	SrcF         string `json:"src"         mapstructure:"src"         structs:"src"         yaml:"src"`
	DstF         string `json:"dst"         mapstructure:"dst"         structs:"dst"         yaml:"dst"`
	DescriptionF string `json:"description" mapstructure:"description" structs:"description" yaml:"description"`
	PermissionsF string `json:"permissions" mapstructure:"permissions" structs:"permissions" yaml:"permissions"`
}

func (i Injection) Src() string {
	return i.SrcF
}

func (i Injection) Dst() string {
	return i.DstF
}

func (i Injection) Description() string {
	return i.DescriptionF
}

func (i Injection) Permissions() string {
	return i.PermissionsF
}

type Deletion struct {
	PathF        string `json:"path"        mapstructure:"path"        structs:"path"        yaml:"path"`
	DescriptionF string `json:"description" mapstructure:"description" structs:"description" yaml:"description"`
}

func (del Deletion) Path() string {
	return del.PathF
}

func (del Deletion) Description() string {
	return del.DescriptionF
}

func (n Node) validate() error {
	if n.External() {
		return nil
	}

	// External nodes are skipped above because minimega never launches them.
	var osType string
	if n.HardwareF != nil {
		osType = n.HardwareF.OSTypeF
	}

	warning, err := checkHostnameKeywords(n.GeneralF.HostnameF, osType)
	if err != nil {
		return err
	}

	if warning != "" {
		plog.Warn(
			plog.TypeSystem,
			"node hostname may cause problems; consider renaming the node",
			"node", n.GeneralF.HostnameF,
			"reason", warning,
		)
	}

	if n.HardwareF != nil && n.HardwareF.CPUF != "" {
		if err := mm.ValidateUnexpanded(n.HardwareF.CPUF); err != nil {
			return fmt.Errorf("hardware cpu: %w", err)
		}
	}

	if err := ValidateHardware(n.HardwareF.Machine(), n.HardwareF.VGA(), n.AdvancedF); err != nil {
		return err
	}

	if n.DelayF != nil && n.DelayF.TimerF != "" {
		if _, err := time.ParseDuration(n.DelayF.TimerF); err != nil {
			return fmt.Errorf("delay timer %q is not a duration such as 5m: %w", n.DelayF.TimerF, err)
		}
	}

	if n.GeneralF.VMTypeF == firecracker.VMType {
		if err := n.validateFirecracker(); err != nil {
			return err
		}
	} else if err := n.validateFirecrackerOnly(); err != nil {
		return err
	}

	if n.NetworkF == nil {
		return nil
	}

	var (
		gateways   int
		seenIfaces = make(map[string]struct{})
	)

	for _, iface := range n.NetworkF.InterfacesF {
		if iface == nil {
			continue
		}

		// ensure interface name only used once for each node
		if name := iface.NameF; name != "" {
			if _, ok := seenIfaces[name]; ok {
				return fmt.Errorf("interface name %q is defined more than once", name)
			}

			seenIfaces[name] = struct{}{}
		}

		if err := iface.validateUnexpanded(); err != nil {
			return err
		}

		if iface.GatewayF == "" {
			continue
		}

		// gateway is not relevant for DHCP or manual proto
		switch strings.ToLower(iface.ProtoF) {
		case "dhcp", "manual":
			return fmt.Errorf(
				"interface %q sets a gateway but uses the %q protocol, where the gateway is ignored",
				iface.NameF, iface.ProtoF,
			)
		}

		// Only one interface may define a gateway.
		gateways++
		if gateways > 1 {
			return errors.New("internal nodes should not have more than one gateway interface")
		}
	}

	return nil
}

// validateUnexpanded returns an error for a value of iface that phenix writes
// into a minimega command and that minimega would change (see
// [mm.ValidateUnexpanded]).
func (iface *Interface) validateUnexpanded() error {
	for _, field := range []struct{ name, value string }{
		{"bridge", iface.BridgeF}, {"vlan", iface.VLANF}, {"driver", iface.DriverF},
		{"address", iface.AddressF}, {"gateway", iface.GatewayF},
	} {
		if field.value == "" {
			continue
		}

		if err := mm.ValidateUnexpanded(field.value); err != nil {
			return fmt.Errorf("interface %q %s: %w", iface.NameF, field.name, err)
		}
	}

	return nil
}

// validateFirecracker checks what minimega needs to launch a firecracker node.
// It runs before setDefaults, so an unset os_type, vcpus or snapshot has its
// default value.
func (n Node) validateFirecracker() error {
	hostname := n.GeneralF.HostnameF

	hardware := n.HardwareF
	if hardware == nil {
		hardware = new(Hardware)
	}

	if osType := hardware.OSTypeF; osType != "" && osType != "linux" {
		return fmt.Errorf("%w: hardware.os_type is %q, but firecracker nodes run only linux", ErrFirecrackerNode, osType)
	}

	if strings.TrimSpace(hardware.KernelF) == "" {
		return fmt.Errorf("%w: hardware.kernel is not set, and firecracker nodes boot a kernel file", ErrFirecrackerNode)
	}

	for _, key := range slices.Sorted(maps.Keys(n.AdvancedF)) {
		if err := firecracker.CheckSetting(key, n.AdvancedF[key]); err != nil {
			return fmt.Errorf("%w: advanced: %w", ErrFirecrackerNode, err)
		}
	}

	if err := mm.ValidateArg(hardware.KernelF); err != nil {
		return fmt.Errorf("%w: hardware.kernel: %w", ErrFirecrackerNode, err)
	}

	if hardware.InitrdF != "" {
		if err := mm.ValidateArg(hardware.InitrdF); err != nil {
			return fmt.Errorf("%w: hardware.initrd: %w", ErrFirecrackerNode, err)
		}
	}

	if vcpus := hardware.VCPUF; vcpus != 0 && !firecracker.VCPUsFit(vcpus) {
		return fmt.Errorf(
			"%w: hardware.vcpus is %d, but firecracker nodes have 1 to %d vCPUs",
			ErrFirecrackerNode, vcpus, firecracker.MaxVCPUs,
		)
	}

	scratch, err := firecracker.ParseSize(hardware.Scratch())
	if err != nil {
		return fmt.Errorf("%w: hardware.scratch: %w", ErrFirecrackerNode, err)
	}

	snapshot := n.GeneralF.SnapshotF == nil || *n.GeneralF.SnapshotF

	disks, err := validateFirecrackerDrives(hostname, hardware.DrivesF, snapshot)
	if err != nil {
		return err
	}

	if err := n.validateFirecrackerInjects(hardware.DrivesF, snapshot); err != nil {
		return err
	}

	nics, err := n.firecrackerNICs()
	if err != nil {
		return err
	}

	devices := firecracker.NewDevices(
		disks, nics, scratch > 0, n.AdvancedF[firecracker.EntropyKey], n.AdvancedF[firecracker.PCIKey],
	)

	if !devices.Fits() {
		return fmt.Errorf("%w: node %s needs %s", ErrFirecrackerNode, hostname, devices)
	}

	if err := firecracker.CheckKernelArgs(hardware.KernelArgsF, hardware.rootReadOnly(), devices); err != nil {
		return fmt.Errorf("%w: hardware.kernel_args: %w", ErrFirecrackerNode, err)
	}

	if hardware.MachineF != "" || hardware.VGAF != "" {
		plog.Warn(
			plog.TypeSystem,
			"firecracker nodes ignore the QEMU machine type and display adapter",
			"node", hostname,
			"machine", hardware.MachineF,
			"vga", hardware.VGAF,
		)
	}

	if len(n.OverridesF) > 0 {
		plog.Warn(
			plog.TypeSystem,
			"firecracker nodes ignore QEMU overrides",
			"node", hostname,
			"overrides", len(n.OverridesF),
		)
	}

	return nil
}

// validateFirecrackerInjects checks the file injections and deletions of a
// firecracker node, which minimega applies to disk 0 at launch. phenix sends
// minimega none when drive 0 has inject partition 0, or without a snapshot.
func (n Node) validateFirecrackerInjects(drives []*Drive, snapshot bool) error {
	files := len(n.InjectionsF) + len(n.DeletionsF)
	if files == 0 || len(drives) == 0 || drives[0] == nil || drives[0].GetInjectPartition() == 0 {
		return nil
	}

	if drives[0].ReadOnly() {
		return fmt.Errorf(
			"%w: node %s has file injections or deletions, but drive 0 is read_only, and injections need a writable first drive",
			ErrFirecrackerNode, n.GeneralF.HostnameF,
		)
	}

	if !snapshot {
		return nil
	}

	for i, inject := range n.InjectionsF {
		if inject == nil {
			continue
		}

		if err := firecracker.CheckInjectPath(inject.DstF); err != nil {
			return fmt.Errorf("%w: injections[%d].dst: %w", ErrFirecrackerNode, i, err)
		}
	}

	for i, deletion := range n.DeletionsF {
		if deletion == nil {
			continue
		}

		if err := firecracker.CheckInjectPath(deletion.PathF); err != nil {
			return fmt.Errorf("%w: deletions[%d].path: %w", ErrFirecrackerNode, i, err)
		}
	}

	return nil
}

// firecrackerNICs checks the interfaces of a firecracker node and returns how
// many there are.
func (n Node) firecrackerNICs() (int, error) {
	if n.NetworkF == nil {
		return 0, nil
	}

	var nics int

	for _, iface := range n.NetworkF.InterfacesF {
		if iface == nil {
			continue
		}

		nics++

		if iface.TypeF == "serial" {
			return 0, fmt.Errorf(
				"%w: interface %q is a serial interface, and the one serial port of a firecracker node is its console",
				ErrFirecrackerNode, iface.NameF,
			)
		}

		if iface.QinQF {
			return 0, fmt.Errorf("%w: interface %q uses qinq, which is not supported for firecracker nodes yet",
				ErrFirecrackerNode, iface.NameF)
		}
	}

	return nics, nil
}

// validateFirecrackerOnly refuses the fields that only firecracker nodes use,
// which minimega refuses for the other VM types.
func (n Node) validateFirecrackerOnly() error {
	if n.HardwareF == nil {
		return nil
	}

	for i, drive := range n.HardwareF.DrivesF {
		if drive != nil && drive.ReadOnly() {
			return fmt.Errorf(
				"%w: drive %d of node %s is read_only, which only firecracker nodes support",
				ErrFirecrackerOnly, i, n.GeneralF.HostnameF,
			)
		}
	}

	if n.HardwareF.Scratch() != "" {
		return fmt.Errorf(
			"%w: node %s sets hardware.scratch, which only firecracker nodes support",
			ErrFirecrackerOnly, n.GeneralF.HostnameF,
		)
	}

	return nil
}

// validateFirecrackerDrives checks the drives of a firecracker node and returns
// how many there are. A qcow2 image needs a snapshot, unless the drive is read
// only: minimega converts a read-only image once, into its cache.
func validateFirecrackerDrives(hostname string, drives []*Drive, snapshot bool) (int, error) {
	var disks int

	for i, drive := range drives {
		if drive == nil {
			continue
		}

		disks++

		if !snapshot && !drive.ReadOnly() && firecracker.IsQCOW2(drive.ImageF) {
			return 0, fmt.Errorf(
				"%w: drive %d image %q is qcow2, and firecracker nodes need a raw image or a read_only drive "+
					"when general.snapshot is false",
				ErrFirecrackerNode, i, drive.ImageF,
			)
		}

		if drive.IfaceF != "" && drive.IfaceF != "virtio" {
			plog.Warn(
				plog.TypeSystem,
				"firecracker nodes ignore the drive interface and always use virtio",
				"node", hostname,
				"drive", i,
				"interface", drive.IfaceF,
			)
		}
	}

	return disks, nil
}

func (n *Node) setDefaults(bridge string) {
	if n.External() {
		return
	}

	if n.GeneralF == nil || n.HardwareF == nil {
		return
	}

	if n.GeneralF.VMTypeF == "" {
		n.GeneralF.VMTypeF = "kvm"
	}

	if n.GeneralF.SnapshotF == nil {
		snapshot := true
		n.GeneralF.SnapshotF = &snapshot
	}

	if n.GeneralF.DoNotBootF == nil {
		dnb := false
		n.GeneralF.DoNotBootF = &dnb
	}

	// minimega ignores the CPU model of a firecracker VM.
	if n.HardwareF.CPUF == "" && n.GeneralF.VMTypeF != firecracker.VMType {
		n.HardwareF.CPUF = "Broadwell"
	}

	if n.HardwareF.VCPUF == 0 {
		n.HardwareF.VCPUF = 1
	}

	if n.HardwareF.MemoryF == 0 {
		n.HardwareF.MemoryF = 512
	}

	if n.HardwareF.OSTypeF == "" {
		n.HardwareF.OSTypeF = "linux"
	}

	if n.AdvancedF == nil {
		n.AdvancedF = make(map[string]string)
	}

	if n.OverridesF == nil {
		n.OverridesF = make(map[string]string)
	}

	if n.NetworkF != nil {
		n.NetworkF.SetDefaults(bridge)
	}
}

type Delay struct {
	TimerF string    `json:"timer" mapstructure:"timer" structs:"timer" yaml:"timer"`
	UserF  bool      `json:"user"  mapstructure:"user"  structs:"user"  yaml:"user"`
	C2F    []C2Delay `json:"c2"    mapstructure:"c2"    structs:"c2"    yaml:"c2"`
}

func (delay Delay) Timer() time.Duration {
	if delay.TimerF == "" {
		return 0
	}

	d, _ := time.ParseDuration(delay.TimerF)

	return d
}

func (delay Delay) User() bool {
	return delay.UserF
}

func (delay Delay) C2() []ifaces.NodeC2Delay {
	delays := make([]ifaces.NodeC2Delay, len(delay.C2F))

	for i, d := range delay.C2F {
		delays[i] = d
	}

	return delays
}

type C2Delay struct {
	HostnameF string `json:"hostname" mapstructure:"hostname" structs:"hostname" yaml:"hostname"`
	UseUUIDF  bool   `json:"useUUID"  mapstructure:"useUUID"  structs:"useUUID"  yaml:"useUUID"`
}

func (c C2Delay) Hostname() string {
	return c.HostnameF
}

func (c C2Delay) UseUUID() bool {
	return c.UseUUIDF
}

// DiskInjects returns the minimega commands that inject the node's files into,
// and delete its deletions from, partition part of disk.
func (n Node) DiskInjects(disk string, part int, baseDir string) []string {
	var (
		target = fmt.Sprintf("%s:%d", disk, part)
		osType = n.HardwareF.OSType()
		cmds   []string
	)

	if len(n.InjectionsF) > 0 {
		cmds = mm.InjectCommands(target, osType, n.fileInjects(baseDir)...)
	}

	if len(n.DeletionsF) > 0 {
		cmds = append(cmds, mm.DeleteCommand(target, osType, n.FileDeletions()))
	}

	return cmds
}

func (n Node) FileInjects(baseDir string) string {
	return strings.Join(n.fileInjects(baseDir), " ")
}

func (n Node) fileInjects(baseDir string) []string {
	injects := make([]string, len(n.InjectionsF))

	for i, inject := range n.InjectionsF {
		src := inject.SrcF
		if !strings.HasPrefix(src, "/") {
			src = baseDir + "/" + src
		}

		injects[i] = fmt.Sprintf(`"%s":"%s"`, src, inject.DstF)

		if inject.PermissionsF != "" && len(inject.PermissionsF) <= 4 {
			if perms, err := strconv.ParseUint(strings.TrimPrefix(inject.PermissionsF, "+"), 8, 32); err == nil {
				// Update file permissions on local disk before it gets injected into
				// disk image.
				_ = os.Chmod(src, os.FileMode(perms))
			}
		}
	}

	return injects
}

// StagedInjects returns the node's injections as FileInjects does, with each
// source at its StagedInject path of the experiment expName.
func (n Node) StagedInjects(expName string) string {
	injects := make([]string, len(n.InjectionsF))

	for i, inject := range n.InjectionsF {
		injects[i] = fmt.Sprintf(`"%s":"%s"`, StagedInject(expName, n.GeneralF.Hostname(), i, inject.SrcF), inject.DstF)
	}

	return strings.Join(injects, " ")
}

// StagedInjectDir returns the folder, relative to minimega's files directory,
// that holds the staged injections of the experiment expName.
func StagedInjectDir(expName string) string {
	return path.Join(expName, "inject")
}

// StagedInject returns the path, relative to minimega's files directory, where
// phenix stages src, the source of injection i of VM hostname. It keeps the
// name of src, which minimega gives the copy in a folder of the guest.
func StagedInject(expName, hostname string, i int, src string) string {
	return path.Join(StagedInjectDir(expName), hostname, strconv.Itoa(i), path.Base(path.Join("/", src)))
}

func (n Node) FileDeletions() string {
	deletions := make([]string, len(n.DeletionsF))

	for i, deletion := range n.DeletionsF {
		deletions[i] = fmt.Sprintf(`"%s"`, deletion.PathF)
	}

	return strings.Join(deletions, ",")
}

// FileDeletionArgs returns the quoted paths of the node's deletions, each a
// separate argument, as vm config firecracker-inject delete takes them.
func (n Node) FileDeletionArgs() string {
	deletions := make([]string, len(n.DeletionsF))

	for i, deletion := range n.DeletionsF {
		deletions[i] = fmt.Sprintf(`"%s"`, deletion.PathF)
	}

	return strings.Join(deletions, " ")
}

func (h Hardware) DiskConfig(snapshot string) string {
	configs := make([]string, len(h.DrivesF))

	for i, d := range h.DrivesF {
		config := []string{d.ImageF}

		if snapshot != "" {
			config[0] = DriveSnapshotName(snapshot, i)
		}

		if d.IfaceF != "" {
			config = append(config, d.IfaceF)
		}

		if d.CacheModeF == "" {
			if snapshot != "" {
				config = append(config, "writeback")
			}
		} else {
			config = append(config, d.CacheModeF)
		}

		// minimega takes ro only as the last field, and only for firecracker VMs.
		if d.ReadOnly() {
			config = append(config, "ro")
		}

		configs[i] = strings.Join(config, ",")
	}

	return strings.Join(configs, " ")
}

// DriveSnapshotName returns the snapshot name for the drive at the given index,
// derived from the first drive's snapshot name (which is returned unchanged).
func DriveSnapshotName(snapshot string, drive int) string {
	if drive == 0 {
		return snapshot
	}

	return fmt.Sprintf("%s_%d", snapshot, drive)
}

func (d Drive) GetInjectPartition() int {
	if d.InjectPartitionF == nil {
		return 1
	}

	return *d.InjectPartitionF
}
