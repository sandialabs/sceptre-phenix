package app

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"phenix/store"
	"phenix/types"
	v1 "phenix/types/version/v1"
	"phenix/util/mm/mmcli"
	"phenix/util/mm/mmtest"
)

// vrouterWeb returns the host web: 10.0.0.5 on eth0, and eth1 with no address.
func vrouterWeb() *v1.Node {
	return &v1.Node{
		TypeF:    "VirtualMachine",
		GeneralF: &v1.General{HostnameF: "web"},
		NetworkF: &v1.Network{InterfacesF: []*v1.Interface{
			{NameF: "eth0", TypeF: "ethernet", ProtoF: "static", VLANF: "inside", AddressF: "10.0.0.5", MaskF: 24},
			{NameF: "eth1", TypeF: "ethernet", ProtoF: "dhcp", VLANF: "inside"},
		}},
	}
}

// vrouterNodes returns router (the router rtr), the VyOS router rtr2 with
// 192.168.2.1 on eth0, and the host web.
func vrouterNodes(router *v1.Node) []*v1.Node {
	rtr2 := vrouterNode("rtr2", osTypeVyos)
	rtr2.NetworkF.InterfacesF = []*v1.Interface{
		{NameF: "eth0", TypeF: "ethernet", ProtoF: "static", VLANF: "outside", AddressF: "192.168.2.1", MaskF: 24},
	}

	return []*v1.Node{router, rtr2, vrouterWeb()}
}

// vrouterTopology returns a topology with the VyOS routers rtr and rtr2 and the host web.
func vrouterTopology() *v1.TopologySpec {
	return &v1.TopologySpec{NodesF: vrouterNodes(vrouterNode("rtr", osTypeVyos))}
}

func TestTopologyAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, addr, want string
		wantErr          bool
	}{
		{name: "address", addr: "192.168.0.1", want: "192.168.0.1"},
		{name: "network", addr: "192.168.0.0/24", want: "192.168.0.0/24"},
		{name: "empty", addr: "", want: ""},
		{name: "host with no interface", addr: "web", want: "web"},
		{name: "host interface", addr: "web|eth0", want: "10.0.0.5"},
		{name: "router interface", addr: "rtr|eth1", want: "192.168.1.1"},
		{name: "unknown host", addr: "db|eth0", wantErr: true},
		{name: "unknown interface", addr: "web|eth9", wantErr: true},
		{name: "interface with no address", addr: "web|eth1", wantErr: true},
		{name: "host in another case", addr: "WEB|eth0", wantErr: true},
		{name: "interface in another case", addr: "web|ETH0", wantErr: true},
		{name: "no host", addr: "|eth0", wantErr: true},
		{name: "no interface", addr: "web|", wantErr: true},
		{name: "second separator", addr: "web|eth0|eth1", wantErr: true},
		{name: "interface with a mask", addr: "web|eth0/24", wantErr: true},
		{name: "spaces", addr: "web | eth0", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := topologyAddress(vrouterTopology(), tt.addr)
			if tt.wantErr {
				if !errors.Is(err, ErrHostInterfaceAddress) {
					t.Errorf("topologyAddress(%q) = %q, %v, want %v", tt.addr, got, err, ErrHostInterfaceAddress)
				}

				return
			}

			if err != nil || got != tt.want {
				t.Errorf("topologyAddress(%q) = %q, %v, want %q", tt.addr, got, err, tt.want)
			}
		})
	}
}

// A node with no network has no interfaces: topologyAddress returns an error for it.
func TestTopologyAddressNodeWithoutNetwork(t *testing.T) {
	t.Parallel()

	topo := &v1.TopologySpec{NodesF: []*v1.Node{{GeneralF: &v1.General{HostnameF: "bare"}}}}

	if got, err := topologyAddress(topo, "bare|eth0"); !errors.Is(err, ErrHostInterfaceAddress) {
		t.Errorf("topologyAddress(%q) = %q, %v, want %v", "bare|eth0", got, err, ErrHostInterfaceAddress)
	}
}

// topologyAddress refuses an interface address that is not an IP address,
// because the address goes into the router commands as it is.
func TestTopologyAddressRefusesNonIPAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		address string
		wantErr bool
	}{
		{address: "10.0.0.5"},
		{address: "fd00::5"},
		{address: "1.2.3.4; reboot", wantErr: true},
		{address: "10.0.0.5/24", wantErr: true},
		{address: "::1%eth0; reboot", wantErr: true},
		{address: "fe80::1%eth0", wantErr: true},
		{address: "web", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			t.Parallel()

			topo := &v1.TopologySpec{NodesF: []*v1.Node{{
				GeneralF: &v1.General{HostnameF: "host"},
				NetworkF: &v1.Network{InterfacesF: []*v1.Interface{{NameF: "eth0", AddressF: tt.address}}},
			}}}

			got, err := topologyAddress(topo, "host|eth0")
			if tt.wantErr {
				if !errors.Is(err, ErrHostInterfaceAddress) {
					t.Errorf("topologyAddress() = %q, %v for the address %q, want %v", got, err, tt.address, ErrHostInterfaceAddress)
				}

				return
			}

			if err != nil || got != tt.address {
				t.Errorf("topologyAddress() = %q, %v, want %q", got, err, tt.address)
			}
		})
	}
}

// topologyAddress returns a value with no "|" as it is. For a value with a
// "|", it returns an interface address of the topology or ErrHostInterfaceAddress.
func TestTopologyAddressProperties(t *testing.T) {
	t.Parallel()

	topo := vrouterTopology()
	addrs := []string{"10.0.0.1", "192.168.1.1", "192.168.2.1", "10.0.0.5"}
	names := rapid.SampledFrom([]string{"rtr", "rtr2", "web", "eth0", "eth1", ""})

	rapid.Check(t, func(t *rapid.T) {
		parts := rapid.SliceOfN(rapid.OneOf(names, rapid.String()), 1, 3).Draw(t, "parts")
		addr := strings.Join(parts, "|")

		got, err := topologyAddress(topo, addr)

		switch {
		case !strings.Contains(addr, "|"):
			if err != nil || got != addr {
				t.Fatalf("topologyAddress(%q) = %q, %v, want the value as it is", addr, got, err)
			}
		case err != nil:
			if !errors.Is(err, ErrHostInterfaceAddress) || got != "" {
				t.Fatalf("topologyAddress(%q) = %q, %v, want \"\" and %v", addr, got, err, ErrHostInterfaceAddress)
			}
		case !slices.Contains(addrs, got):
			t.Fatalf("topologyAddress(%q) = %q, want one of the interface addresses %q", addr, got, addrs)
		}
	})
}

// hostAddressRuleset returns a ruleset with rule 10 from rtr|eth1 to
// web|eth0 port 80, and rule 20 from the network 172.16.0.0/16.
func hostAddressRuleset() *v1.Ruleset {
	return &v1.Ruleset{NameF: "in-rules", DefaultF: "drop", RulesF: []*v1.Rule{
		{
			IDF: 10, ActionF: "accept", ProtocolF: "tcp",
			SourceF:      &v1.AddrPort{AddressF: "rtr|eth1"},
			DestinationF: &v1.AddrPort{AddressF: "web|eth0", PortF: 80},
		},
		{IDF: 20, ActionF: "accept", ProtocolF: "udp", SourceF: &v1.AddrPort{AddressF: "172.16.0.0/16"}},
	}}
}

// The router config has the interface address of each hostname|iface rule
// address, and the topology keeps the hostname|iface value.
func TestVrouterPreStartRuleHostAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		osType string
		want   []string
	}{
		{osType: osTypeVyos, want: []string{
			"set firewall ipv4 name in-rules rule 10 source address 192.168.1.1\n",
			"set firewall ipv4 name in-rules rule 10 destination address 10.0.0.5\n",
			"set firewall ipv4 name in-rules rule 10 destination port 80\n",
			"set firewall ipv4 name in-rules rule 20 source address 172.16.0.0/16\n",
		}},
		{osType: "vyatta", want: []string{
			"address 192.168.1.1\n",
			"address 10.0.0.5\n",
			"port 80\n",
			"address 172.16.0.0/16\n",
		}},
	}

	for _, tt := range tests {
		t.Run(tt.osType, func(t *testing.T) {
			t.Parallel()

			rtr := vrouterNode("rtr", tt.osType)
			rtr.NetworkF.InterfacesF[0].RulesetInF = "in-rules"
			rtr.NetworkF.RulesetsF = []*v1.Ruleset{hostAddressRuleset()}

			got := renderVrouter(t, vrouterExperiment(t, nil, vrouterNodes(rtr)...))

			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("rendered config does not contain %q:\n%s", want, got)
				}
			}

			if strings.Contains(got, "|") {
				t.Errorf("rendered config contains a hostname|iface value:\n%s", got)
			}

			if diff := cmp.Diff([]*v1.Ruleset{hostAddressRuleset()}, rtr.NetworkF.RulesetsF); diff != "" {
				t.Errorf("topology rulesets after PreStart (-want +got):\n%s", diff)
			}
		})
	}
}

// hostAddressMetadata returns vrouter metadata for rtr that names an
// interface in each key that takes the address of one host.
func hostAddressMetadata() map[string]any {
	return map[string]any{
		"ipsec": []any{map[string]any{
			"local":   "rtr|eth1",
			"remote":  "rtr2|eth0",
			"peer":    "rtr2",
			"secret":  "psk",
			"tunnels": []any{map[string]any{"local": "10.0.0.0/24", "remote": "10.1.0.0/24"}},
		}},
		"snmp": map[string]any{
			"listenAddress": "rtr|eth0",
			"communities": []any{map[string]any{
				"name": "public", "clients": []any{"web|eth0"}, "trapTargets": []any{"rtr2|eth0"},
			}},
		},
		"snat": []any{map[string]any{
			"interface": "eth1", "srcAddr": "web|eth0", "destAddr": "rtr2|eth0", "translation": "rtr|eth1",
		}},
		"dnat": []any{map[string]any{
			"interface": "eth1", "destAddr": "rtr|eth1", "dstPort": 80, "protocol": "tcp", "translation": "web|eth0:8080",
		}},
	}
}

func TestVrouterPreStartScenarioHostAddresses(t *testing.T) {
	t.Parallel()

	md := hostAddressMetadata()
	exp := vrouterExperiment(t, vrouterScenario(vrouterApp(md)), vrouterNodes(vrouterNode("rtr", osTypeVyos))...)

	got := renderVrouter(t, exp)

	for _, want := range []string{
		"set vpn ipsec interface eth1\n",
		"set vpn ipsec authentication psk PSK-0 id '192.168.1.1'\n",
		"set vpn ipsec authentication psk PSK-0 id '192.168.2.1'\n",
		"set vpn ipsec site-to-site peer rtr2 local-address 192.168.1.1\n",
		"set vpn ipsec site-to-site peer rtr2 remote-address 192.168.2.1\n",
		"set service snmp listen-address 10.0.0.1\n",
		"set service snmp community 'public' client 10.0.0.5\n",
		"set service snmp trap-target 192.168.2.1 community 'public'\n",
		"set nat source rule 100 source address 10.0.0.5\n",
		"set nat source rule 100 destination address 192.168.2.1\n",
		"set nat source rule 100 translation address 192.168.1.1\n",
		"set nat destination rule 100 destination address 192.168.1.1\n",
		"set nat destination rule 100 translation address 10.0.0.5\n",
		"set nat destination rule 100 translation port '8080'\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered config does not contain %q:\n%s", want, got)
		}
	}

	if strings.Contains(got, "|") {
		t.Errorf("rendered config contains a hostname|iface value:\n%s", got)
	}

	if diff := cmp.Diff(hostAddressMetadata(), md); diff != "" {
		t.Errorf("scenario metadata after PreStart (-want +got):\n%s", diff)
	}
}

// PreStart returns ErrHostInterfaceAddress for a hostname|iface value that
// names no address, in each place that takes one.
func TestVrouterPreStartHostAddressNotFound(t *testing.T) {
	t.Parallel()

	// with returns hostAddressMetadata with the value at key of section set to db|eth0.
	with := func(section, key string) map[string]any {
		md := hostAddressMetadata()

		switch target := md[section].(type) {
		case []any:
			target[0].(map[string]any)[key] = "db|eth0" //nolint:forcetypeassert // the shape of hostAddressMetadata
		case map[string]any:
			target[key] = "db|eth0"
		}

		return md
	}

	community := func(key string) map[string]any {
		return map[string]any{"snmp": map[string]any{
			"communities": []any{map[string]any{"name": "public", key: []any{"web|eth0", "db|eth0"}}},
		}}
	}

	tests := []struct {
		name string
		md   map[string]any
		rule *v1.Rule
	}{
		{name: "rule source", rule: &v1.Rule{IDF: 10, ActionF: "accept", SourceF: &v1.AddrPort{AddressF: "db|eth0"}}},
		{name: "rule destination", rule: &v1.Rule{IDF: 10, ActionF: "accept", DestinationF: &v1.AddrPort{AddressF: "web|eth9"}}},
		{name: "ipsec local", md: with("ipsec", "local")},
		{name: "ipsec remote", md: with("ipsec", "remote")},
		{name: "snmp listenAddress", md: with("snmp", "listenAddress")},
		{name: "snmp clients", md: community("clients")},
		{name: "snmp trapTargets", md: community("trapTargets")},
		{name: "snat srcAddr", md: with("snat", "srcAddr")},
		{name: "snat destAddr", md: with("snat", "destAddr")},
		{name: "snat translation", md: with("snat", "translation")},
		{name: "dnat srcAddr", md: with("dnat", "srcAddr")},
		{name: "dnat destAddr", md: with("dnat", "destAddr")},
		{name: "dnat translation", md: with("dnat", "translation")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rtr := vrouterNode("rtr", osTypeVyos)
			if tt.rule != nil {
				rtr.NetworkF.RulesetsF = []*v1.Ruleset{{NameF: "in-rules", DefaultF: "drop", RulesF: []*v1.Rule{tt.rule}}}
			}

			exp := vrouterExperiment(t, vrouterScenario(vrouterApp(tt.md)), vrouterNodes(rtr)...)

			var v Vrouter
			if err := v.PreStart(t.Context(), exp); !errors.Is(err, ErrHostInterfaceAddress) {
				t.Errorf("PreStart() error = %v, want %v", err, ErrHostInterfaceAddress)
			}
		})
	}
}

// NATRule.resolveAddrs keeps the port of a translation, and puts an IPv6
// interface address that has a port in brackets.
func TestNATRuleResolveAddrs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, translation, want string
	}{
		{name: "interface", translation: "web|eth0", want: "10.0.0.5"},
		{name: "interface and port", translation: "web|eth0:8080", want: "10.0.0.5:8080"},
		{name: "IPv6 interface", translation: "v6host|eth0", want: "fd00::5"},
		{name: "IPv6 interface and port", translation: "v6host|eth0:8080", want: "[fd00::5]:8080"},
		{name: "masquerade", translation: "masquerade", want: "masquerade"},
		{name: "IPv6 address and port", translation: "[fd00::1]:8080", want: "[fd00::1]:8080"},
		{name: "IPv6 address in brackets", translation: "[fd00::1]", want: "[fd00::1]"},
		{name: "none", translation: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			topo := vrouterTopology()
			topo.NodesF = append(topo.NodesF, &v1.Node{
				GeneralF: &v1.General{HostnameF: "v6host"},
				NetworkF: &v1.Network{InterfacesF: []*v1.Interface{{NameF: "eth0", AddressF: "fd00::5"}}},
			})

			got := NATRule{SourceAddress: "web|eth0", DestinationAddress: "rtr2|eth0", Translation: tt.translation}
			if err := got.resolveAddrs(topo); err != nil {
				t.Fatalf("NATRule{Translation: %q}.resolveAddrs() error = %v", tt.translation, err)
			}

			want := NATRule{SourceAddress: "10.0.0.5", DestinationAddress: "192.168.2.1", Translation: tt.want}
			if diff := cmp.Diff(want, got, cmp.AllowUnexported(NATRule{})); diff != "" {
				t.Errorf("NATRule{Translation: %q} after resolveAddrs() (-want +got):\n%s", tt.translation, diff)
			}
		})
	}
}

// The two routers of a tunnel get the same generated key when one of them
// names the addresses and the other names the interfaces.
func TestVrouterProcessIPSecHostAddressKey(t *testing.T) {
	t.Parallel()

	topo := vrouterTopology()

	var v Vrouter

	keyOf := func(router int, local, remote string) string {
		t.Helper()

		md := map[string]any{"ipsec": []any{map[string]any{"local": local, "remote": remote, "peer": "peer"}}}

		cfg, err := v.processIPSec(md, topo, topo.NodesF[router].Network().Interfaces(), true)
		if err != nil {
			t.Fatalf("processIPSec(%v) error = %v", md, err)
		}

		return cfg.Sites[0].PresharedKey
	}

	key := keyOf(0, "rtr|eth1", "rtr2|eth0")
	if len(key) != ipsecSecretLength {
		t.Errorf("generated preshared key %q has length %d, want %d", key, len(key), ipsecSecretLength)
	}

	if got := keyOf(1, "192.168.2.1", "192.168.1.1"); got != key {
		t.Errorf("preshared key at the other end of the tunnel = %q, want %q", got, key)
	}
}

// minirouterWithHostAddresses returns the minirouter rtr with hostAddressRuleset on eth0.
func minirouterWithHostAddresses() *v1.Node {
	doNotBoot := false

	rtr := vrouterNode("rtr", "minirouter")
	rtr.GeneralF.DoNotBootF = &doNotBoot
	rtr.NetworkF.InterfacesF[0].RulesetInF = "in-rules"
	rtr.NetworkF.RulesetsF = []*v1.Ruleset{hostAddressRuleset()}

	return rtr
}

// minirouterMetadata returns vrouter metadata for the minirouter rtr that
// names an interface in each DHCP and DNS key that takes the address of one host.
func minirouterMetadata() map[string]any {
	return map[string]any{
		"dhcp": []any{map[string]any{
			"listenAddress":     "rtr|eth0",
			"ranges":            []any{map[string]any{"lowAddress": "10.0.0.10", "highAddress": "10.0.0.20"}},
			"defaultRoute":      "rtr|eth0",
			"dnsServers":        []any{"web|eth0"},
			"staticAssignments": map[string]any{"00:00:00:00:00:aa": "web|eth0"},
		}},
		"dns": map[string]any{"web|eth0": "web.example"},
	}
}

func TestConfigureRouterHostAddresses(t *testing.T) {
	t.Parallel()

	rtr := minirouterWithHostAddresses()
	md := minirouterMetadata()
	topo := &v1.TopologySpec{NodesF: vrouterNodes(rtr)}

	var got []string

	run := func(cmd *mmcli.Command) error {
		got = append(got, cmd.Command)

		return nil
	}

	if err := configureRouter(run, "exp", topo, rtr, vrouterApp(md)); err != nil {
		t.Fatalf("configureRouter() error = %v", err)
	}

	want := []string{
		"clear router rtr",
		"router rtr interface 0 10.0.0.1/24",
		"router rtr interface 1 192.168.1.1/24",
		"router rtr fw chain in-rules action accept 192.168.1.1 10.0.0.5:80 tcp",
		"router rtr fw chain in-rules action accept 172.16.0.0/16 0.0.0.0/0 udp",
		"router rtr fw chain in-rules default action drop",
		"router rtr fw chain in-rules apply in 0",
		"router rtr dhcp 10.0.0.1 range 10.0.0.10 10.0.0.20",
		"router rtr dhcp 10.0.0.1 router 10.0.0.1",
		"router rtr dhcp 10.0.0.1 dns 10.0.0.5",
		"router rtr dhcp 10.0.0.1 static 00:00:00:00:00:aa 10.0.0.5",
		"router rtr dns 10.0.0.5 web.example",
		"router rtr commit",
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("configureRouter() commands (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]*v1.Ruleset{hostAddressRuleset()}, rtr.NetworkF.RulesetsF); diff != "" {
		t.Errorf("topology rulesets after configureRouter (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(minirouterMetadata(), md); diff != "" {
		t.Errorf("scenario metadata after configureRouter (-want +got):\n%s", diff)
	}
}

// configureRouter returns ErrHostInterfaceAddress for a hostname|iface value
// that names no address, in each DHCP and DNS key that takes one.
func TestConfigureRouterHostAddressNotFound(t *testing.T) {
	t.Parallel()

	// dhcp returns minirouterMetadata with the DHCP value at key set to value.
	dhcp := func(key string, value any) map[string]any {
		md := minirouterMetadata()
		md["dhcp"].([]any)[0].(map[string]any)[key] = value //nolint:forcetypeassert // the shape of minirouterMetadata

		return md
	}

	tests := []struct {
		name string
		md   map[string]any
	}{
		{name: "dhcp listenAddress", md: dhcp("listenAddress", "db|eth0")},
		{name: "dhcp defaultRoute", md: dhcp("defaultRoute", "db|eth0")},
		{name: "dhcp dnsServers", md: dhcp("dnsServers", []any{"web|eth0", "db|eth0"})},
		{name: "dhcp staticAssignments", md: dhcp("staticAssignments", map[string]any{"00:00:00:00:00:aa": "web|eth1"})},
		{name: "dns", md: map[string]any{"dns": map[string]any{"web|eth9": "web.example"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rtr := vrouterNode("rtr", "minirouter")
			topo := &v1.TopologySpec{NodesF: vrouterNodes(rtr)}
			run := func(*mmcli.Command) error { return nil }

			err := configureRouter(run, "exp", topo, rtr, vrouterApp(tt.md))
			if !errors.Is(err, ErrHostInterfaceAddress) {
				t.Errorf("configureRouter() error = %v, want %v", err, ErrHostInterfaceAddress)
			}
		})
	}
}

// PostStart sends no router command when a rule address names an interface
// that is not in the topology.
func TestVrouterPostStartHostAddressNotFound(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	received := mmtest.Use(t, nil)

	rtr := minirouterWithHostAddresses()
	rtr.NetworkF.RulesetsF[0].RulesF[0].DestinationF.AddressF = "web|eth9"

	exp := &types.Experiment{
		Metadata: store.ConfigMetadata{Name: "exp"},
		Spec:     &v1.ExperimentSpec{ExperimentNameF: "exp", TopologyF: &v1.TopologySpec{NodesF: vrouterNodes(rtr)}},
	}

	if err := new(Vrouter).PostStart(t.Context(), exp); !errors.Is(err, ErrHostInterfaceAddress) {
		t.Errorf("PostStart() error = %v, want %v", err, ErrHostInterfaceAddress)
	}

	if got := mmtest.Bases(received()); len(got) != 0 {
		t.Errorf("PostStart() sent %q, want nothing", got)
	}
}

// PostStart sends the interface address of each hostname|iface rule address.
func TestVrouterPostStartHostAddress(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	received := mmtest.Use(t, nil)

	rtr := minirouterWithHostAddresses()

	exp := &types.Experiment{
		Metadata: store.ConfigMetadata{Name: "exp"},
		Spec:     &v1.ExperimentSpec{ExperimentNameF: "exp", TopologyF: &v1.TopologySpec{NodesF: vrouterNodes(rtr)}},
	}

	if err := new(Vrouter).PostStart(t.Context(), exp); err != nil {
		t.Fatalf("PostStart() error = %v", err)
	}

	want := "router rtr fw chain in-rules action accept 192.168.1.1 10.0.0.5:80 tcp"
	if got := mmtest.Bases(received()); !slices.Contains(got, want) {
		t.Errorf("PostStart() sent %q, want a command %q", got, want)
	}
}
