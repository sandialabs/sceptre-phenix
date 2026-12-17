package v1

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	ifaces "phenix/types/interfaces"
)

func TestTopologyNetworkSegments(t *testing.T) {
	t.Parallel()

	yes := true
	topology := &TopologySpec{NodesF: []*Node{
		{
			GeneralF: &General{HostnameF: "vm1"},
			NetworkF: &Network{InterfacesF: []*Interface{
				{
					NameF: "eth0", TypeF: "ethernet", ProtoF: "static", VLANF: "control",
					AddressF: "10.0.0.2", MaskF: 24, GatewayF: "10.0.0.1", MACF: "00:00:00:00:00:01", MTUF: 1500,
				},
				{NameF: "eth1", BridgeF: "plant", VLANF: "ics", QinQF: true},
				{NameF: "eth2"},
			}},
		},
		{
			GeneralF: &General{HostnameF: "held", DoNotBootF: &yes},
			NetworkF: &Network{InterfacesF: []*Interface{
				{NameF: "eth0", BridgeF: "phenix", VLANF: "control"},
				{NameF: "eth1", BridgeF: "other", VLANF: "ics"},
			}},
		},
		{
			GeneralF:  &General{HostnameF: "hil"},
			ExternalF: &yes,
			NetworkF: &Network{InterfacesF: []*Interface{
				{NameF: "eth0", BridgeF: "plant", VLANF: "ics"},
			}},
		},
		{GeneralF: &General{HostnameF: "no-network"}},
		{GeneralF: &General{HostnameF: "nil-interface"}, NetworkF: &Network{InterfacesF: []*Interface{nil}}},
		nil,
	}}

	want := []ifaces.NetworkSegment{
		{
			Bridge: "phenix",
			VLAN:   "control",
			Endpoints: []ifaces.NetworkSegmentEndpoint{
				{
					Hostname: "vm1", Interface: "eth0", Type: "ethernet", Proto: "static",
					Address: "10.0.0.2", Mask: 24, Gateway: "10.0.0.1", MAC: "00:00:00:00:00:01", MTU: 1500,
					Launchable: true,
				},
				{Hostname: "held", Interface: "eth0"},
			},
		},
		{
			Bridge: "plant",
			VLAN:   "ics",
			Endpoints: []ifaces.NetworkSegmentEndpoint{
				{Hostname: "vm1", Interface: "eth1", QinQ: true, Launchable: true},
				{Hostname: "hil", Interface: "eth0", External: true},
			},
		},
		{
			Bridge:    "phenix",
			VLAN:      "",
			Endpoints: []ifaces.NetworkSegmentEndpoint{{Hostname: "vm1", Interface: "eth2", Launchable: true}},
		},
		{
			Bridge:    "other",
			VLAN:      "ics",
			Endpoints: []ifaces.NetworkSegmentEndpoint{{Hostname: "held", Interface: "eth1"}},
		},
	}

	if diff := cmp.Diff(want, topology.NetworkSegments()); diff != "" {
		t.Errorf("TopologySpec.NetworkSegments() mismatch (-want +got):\n%s", diff)
	}
}

func TestTopologyNetworkSegmentsEmpty(t *testing.T) {
	t.Parallel()

	var nilTopology *TopologySpec

	if got := nilTopology.NetworkSegments(); got != nil {
		t.Errorf("(*TopologySpec)(nil).NetworkSegments() = %v, want nil", got)
	}

	noInterfaces := &TopologySpec{NodesF: []*Node{{GeneralF: &General{HostnameF: "vm"}}}}

	if got := noInterfaces.NetworkSegments(); got != nil {
		t.Errorf("NetworkSegments() of a topology without interfaces = %v, want nil", got)
	}
}
