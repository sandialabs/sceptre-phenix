package v1

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-multierror"

	ifaces "phenix/types/interfaces"
)

// defaultSegmentBridge is the bridge of an interface that names none, as a
// stored topology has no experiment to give it a default bridge.
const defaultSegmentBridge = "phenix"

type TopologySpec struct {
	IncludeTopologiesF []string `json:"includeTopologies" mapstructure:"includeTopologies" structs:"includeTopologies" yaml:"includeTopologies"`
	NodesF             []*Node  `json:"nodes"             mapstructure:"nodes"             structs:"nodes"             yaml:"nodes"`
}

func (t *TopologySpec) IncludedTopologies() []string {
	if t == nil {
		return nil
	}

	return t.IncludeTopologiesF
}

func (t *TopologySpec) Nodes() []ifaces.NodeSpec {
	if t == nil {
		return nil
	}

	nodes := make([]ifaces.NodeSpec, len(t.NodesF))

	for i, n := range t.NodesF {
		nodes[i] = n
	}

	return nodes
}

func (t *TopologySpec) LaunchableNodes() []ifaces.NodeSpec {
	if t == nil {
		return nil
	}

	var launchable []ifaces.NodeSpec

	for _, n := range t.NodesF {
		if n == nil {
			continue
		}

		if n.Launchable() {
			launchable = append(launchable, n)
		}
	}

	return launchable
}

func (t *TopologySpec) LaunchableVMNames() []string {
	if t == nil {
		return nil
	}

	var names []string

	for _, n := range t.NodesF {
		if n == nil {
			continue
		}

		if n.Launchable() {
			names = append(names, n.General().Hostname())
		}
	}

	return names
}

func (t *TopologySpec) SchedulableNodes(platform string) []ifaces.NodeSpec {
	if t == nil {
		return nil
	}

	var schedulable []ifaces.NodeSpec

	for _, n := range t.NodesF {
		if n.Schedulable() {
			schedulable = append(schedulable, n)
		}
	}

	return schedulable
}

// NetworkSegments groups the interfaces of the topology's nodes by effective
// (bridge, vlan), in the order each segment and endpoint is first seen. An
// interface without a bridge is on defaultSegmentBridge, an interface without
// a VLAN is on the segment with VLAN "", and external nodes are included.
func (t *TopologySpec) NetworkSegments() []ifaces.NetworkSegment {
	if t == nil {
		return nil
	}

	var segments []ifaces.NetworkSegment

	seen := make(map[[2]string]int)

	for _, node := range t.NodesF {
		if node == nil || node.GeneralF == nil || node.NetworkF == nil {
			continue
		}

		for _, iface := range node.NetworkF.InterfacesF {
			if iface == nil {
				continue
			}

			bridge := iface.BridgeF
			if bridge == "" {
				bridge = defaultSegmentBridge
			}

			key := [2]string{bridge, iface.VLANF}

			idx, ok := seen[key]
			if !ok {
				idx = len(segments)
				seen[key] = idx
				segments = append(segments, ifaces.NetworkSegment{Bridge: bridge, VLAN: iface.VLANF, Endpoints: nil})
			}

			segments[idx].Endpoints = append(segments[idx].Endpoints, ifaces.NetworkSegmentEndpoint{
				Hostname:   node.GeneralF.HostnameF,
				Interface:  iface.NameF,
				Type:       iface.TypeF,
				Proto:      iface.ProtoF,
				Address:    iface.AddressF,
				Mask:       iface.MaskF,
				Gateway:    iface.GatewayF,
				MAC:        iface.MACF,
				MTU:        iface.MTUF,
				QinQ:       iface.QinQF,
				External:   node.External(),
				Launchable: node.Launchable(),
			})
		}
	}

	return segments
}

func (t TopologySpec) FindNodeByName(name string) ifaces.NodeSpec {
	for _, node := range t.NodesF {
		if node.GeneralF.HostnameF == name {
			return node
		}
	}

	return nil
}

// FindNodesWithLabels finds all nodes in the topology containing at least one
// of the labels provided. Take note that the node does not have to have all the
// labels provided, just one.
func (t TopologySpec) FindNodesWithLabels(labels ...string) []ifaces.NodeSpec {
	var nodes []ifaces.NodeSpec

	for _, n := range t.NodesF {
		for _, l := range labels {
			if _, ok := n.LabelsF[l]; ok {
				nodes = append(nodes, n)

				break
			}
		}
	}

	return nodes
}

func (t TopologySpec) FindDelayedNodes() []ifaces.NodeSpec {
	var nodes []ifaces.NodeSpec

	for _, n := range t.NodesF {
		if n.Delayed() != "" {
			nodes = append(nodes, n)
		}
	}

	return nodes
}

func (t TopologySpec) FindNodesWithVLAN(vlan string) []ifaces.NodeSpec {
	var nodes []ifaces.NodeSpec

	for _, n := range t.NodesF {
		for _, i := range n.NetworkF.InterfacesF {
			if i.VLAN() == vlan {
				nodes = append(nodes, n)

				break
			}
		}
	}

	return nodes
}

func (t *TopologySpec) AddNode(typ, hostname string) ifaces.NodeSpec {
	n := &Node{ //nolint:exhaustruct // partial initialization
		TypeF: typ,
		GeneralF: &General{ //nolint:exhaustruct // partial initialization
			HostnameF: hostname,
		},
	}

	t.NodesF = append(t.NodesF, n)

	return n
}

func (t *TopologySpec) RemoveNode(hostname string) {
	idx := -1

	for i, node := range t.NodesF {
		if node.GeneralF.HostnameF == hostname {
			idx = i

			break
		}
	}

	if idx != -1 {
		t.NodesF = append(t.NodesF[:idx], t.NodesF[idx+1:]...)
	}
}

func (t TopologySpec) HasCommands() bool {
	for _, node := range t.Nodes() {
		if len(node.Commands()) > 0 {
			return true
		}
	}

	return false
}

// ValidateHardware returns an error wrapping [ErrHardwareConflict] for each node, but external nodes, whose hardware
// machine or vga field conflicts with its advanced settings. Init runs the same check for each node.
func (t *TopologySpec) ValidateHardware() error {
	if t == nil {
		return nil
	}

	var errs *multierror.Error

	for _, n := range t.NodesF {
		if n == nil || n.External() {
			continue
		}

		if err := n.validateHardwareAdvanced(); err != nil {
			errs = multierror.Append(errs, fmt.Errorf("validating node %s: %w", n.GeneralF.Hostname(), err))
		}
	}

	if errs == nil {
		return nil
	}

	errs.ErrorFormat = func(list []error) string {
		texts := make([]string, len(list))
		for i, err := range list {
			texts[i] = err.Error()
		}

		return strings.Join(texts, "; ")
	}

	return errs
}

func (t *TopologySpec) Init(bridge string) error {
	var errs error

	seen := make(map[string]struct{})

	for _, n := range t.NodesF {
		hostname := n.GeneralF.HostnameF

		// Hostnames must be unique across the topology (including case-insensitively)
		hostnameLower := strings.ToLower(hostname)
		if _, ok := seen[hostnameLower]; ok {
			errs = multierror.Append(
				errs,
				fmt.Errorf("duplicate node hostname %q", hostname),
			)
		} else {
			seen[hostnameLower] = struct{}{}
		}

		err := n.validate()
		if err != nil {
			errs = multierror.Append(
				errs,
				fmt.Errorf("validating node %s: %w", hostname, err),
			)
		}

		n.setDefaults(bridge)
	}

	return errs
}
