package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/hashicorp/go-multierror"
	"github.com/mitchellh/mapstructure"
	"inet.af/netaddr"

	"phenix/tmpl"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/types/version"
	"phenix/util"
	"phenix/util/mm"
	"phenix/util/mm/mmcli"
	"phenix/util/plog"
)

const (
	appNameVrouter    = "vrouter"
	appNameNTP        = "ntp"
	osTypeVyos        = "vyos"
	ipsecSecretLength = 32
)

var (
	ErrIPSecConfigNotFound = errors.New("ipsec config not found")
	ErrSNMPConfigNotFound  = errors.New("snmp config not found")
	ErrNTPConfigNotFound   = errors.New("ntp config not found")
	ErrIPSecSiteIncomplete = errors.New("ipsec site is incomplete")
	ErrNATTranslation      = errors.New("nat rule has no valid translation")
	ErrNATInterfaceAddress = errors.New("nat inside interface has no valid address")
	ErrEmulatorInterface   = errors.New("emulator interface not found")
	ErrUnsafeVyosPassword  = errors.New("vyos password cannot be written safely")

	// ErrHostInterfaceAddress is the error for a hostname|iface value that
	// names no interface address in the topology.
	ErrHostInterfaceAddress = errors.New("hostname|iface address not found")

	ErrNTPServerAddressNotFound = errors.New("ntp server address not found")
)

type ACLConfig struct {
	Ingress  map[string]string `mapstructure:"ingress"`
	Egress   map[string]string `mapstructure:"egress"`
	Rulesets []any             `mapstructure:"rulesets"`
}

type IPSecConfig struct {
	Interfaces map[string]string `mapstructure:"-"`
	Sites      []struct {
		Local        string `mapstructure:"local"`
		Remote       string `mapstructure:"remote"`
		Peer         string `mapstructure:"peer"`
		PresharedKey string `mapstructure:"secret"`
		Tunnels      []struct {
			Local  string `mapstructure:"local"`
			Remote string `mapstructure:"remote"`
		} `mapstructure:"tunnels"`
	} `mapstructure:"ipsec"`
}

type DHCPConfig struct {
	ListenAddr string `mapstructure:"listenAddress"`
	Ranges     []struct {
		LowAddr  string `mapstructure:"lowAddress"`
		HighAddr string `mapstructure:"highAddress"`
	} `mapstructure:"ranges"`
	DefaultRoute string            `mapstructure:"defaultRoute"`
	DNS          []string          `mapstructure:"dnsServers"`
	Static       map[string]string `mapstructure:"staticAssignments"`
}

type SNMPConfig struct {
	ListenAddr  string `mapstructure:"listenAddress"`
	SystemName  string `mapstructure:"systemName"`
	Location    string `mapstructure:"location"`
	Contact     string `mapstructure:"contact"`
	Communities []struct {
		Name          string   `mapstructure:"name"`
		Authorization string   `mapstructure:"authorization"`
		Clients       []string `mapstructure:"clients"`
		TrapTargets   []string `mapstructure:"trapTargets"`
	} `mapstructure:"communities"`
}

type Emulator struct {
	Ingress    []string `mapstructure:"ingress"`
	Egress     []string `mapstructure:"egress"`
	Name       string   `mapstructure:"name"`
	Bandwidth  string   `mapstructure:"bandwidth"`
	Delay      int      `mapstructure:"delay"`
	Corruption int      `mapstructure:"corruption"`
	Loss       int      `mapstructure:"loss"`
	Reordering int      `mapstructure:"reordering"`
}

type NATRule struct {
	Interface          string `mapstructure:"interface"`
	SourceAddress      string `mapstructure:"srcAddr"`
	SourcePort         int    `mapstructure:"srcPort"`
	DestinationAddress string `mapstructure:"destAddr"`
	DestinationPort    int    `mapstructure:"dstPort"`
	Protocol           string `mapstructure:"protocol"`
	Translation        string `mapstructure:"translation"`

	// Needs to be set via configuration code.
	ifaceIndex int
}

func (r NATRule) InterfaceIndex() int {
	return r.ifaceIndex
}

func (r NATRule) TranslationAddress() string {
	addr, _ := r.splitTranslation()

	return addr
}

func (r NATRule) TranslationPort() string {
	_, port := r.splitTranslation()

	return port
}

// splitTranslation returns the address and the port of r.Translation, which
// is host:port, [v6]:port, or an address, network, range or masquerade with no port.
func (r NATRule) splitTranslation() (string, string) {
	bare := strings.TrimSuffix(strings.TrimPrefix(r.Translation, "["), "]")
	if _, err := netip.ParseAddr(bare); err == nil {
		return bare, ""
	}

	if host, port, err := net.SplitHostPort(r.Translation); err == nil {
		return host, port
	}

	return r.Translation, ""
}

// topologyAddress returns addr, or for an addr of the form hostname|iface the
// address of interface iface of node hostname in topo.
func topologyAddress(topo ifaces.TopologySpec, addr string) (string, error) {
	host, name, ok := strings.Cut(addr, "|")
	if !ok {
		return addr, nil
	}

	if host == "" || name == "" {
		return "", fmt.Errorf("%w: %q does not have the form hostname|iface", ErrHostInterfaceAddress, addr)
	}

	node := topo.FindNodeByName(host)
	if node == nil {
		return "", fmt.Errorf("%w: %q names host %s, which is not in the topology", ErrHostInterfaceAddress, addr, host)
	}

	for _, iface := range node.Network().Interfaces() {
		if iface.Name() != name {
			continue
		}

		if iface.Address() == "" {
			return "", fmt.Errorf(
				"%w: %q names interface %s of host %s, which has no address", ErrHostInterfaceAddress, addr, name, host,
			)
		}

		// the address goes into router commands as it is
		ip, err := netip.ParseAddr(iface.Address())
		if err != nil || ip.Zone() != "" {
			return "", fmt.Errorf(
				"%w: %q names interface %s of host %s, whose address %q is not an IP address without a zone",
				ErrHostInterfaceAddress, addr, name, host, iface.Address(),
			)
		}

		return iface.Address(), nil
	}

	return "", fmt.Errorf(
		"%w: %q names interface %s, which host %s does not have", ErrHostInterfaceAddress, addr, name, host,
	)
}

// resolveAddrs replaces each hostname|iface value in addrs with its address
// in topo (see topologyAddress).
func resolveAddrs(topo ifaces.TopologySpec, addrs ...*string) error {
	for _, addr := range addrs {
		resolved, err := topologyAddress(topo, *addr)
		if err != nil {
			return err
		}

		*addr = resolved
	}

	return nil
}

// resolveAddrs replaces the hostname|iface values of the listen address, the
// default route, the DNS servers and the static assignments (see topologyAddress).
func (c *DHCPConfig) resolveAddrs(topo ifaces.TopologySpec) error {
	if err := resolveAddrs(topo, &c.ListenAddr, &c.DefaultRoute); err != nil {
		return err
	}

	for i := range c.DNS {
		if err := resolveAddrs(topo, &c.DNS[i]); err != nil {
			return err
		}
	}

	for mac, addr := range c.Static {
		if err := resolveAddrs(topo, &addr); err != nil {
			return err
		}

		c.Static[mac] = addr
	}

	return nil
}

// resolveAddrs replaces the hostname|iface values of the listen address, the
// clients and the trap targets (see topologyAddress).
func (c *SNMPConfig) resolveAddrs(topo ifaces.TopologySpec) error {
	addrs := []*string{&c.ListenAddr}

	for i := range c.Communities {
		community := &c.Communities[i]

		for j := range community.Clients {
			addrs = append(addrs, &community.Clients[j])
		}

		for j := range community.TrapTargets {
			addrs = append(addrs, &community.TrapTargets[j])
		}
	}

	return resolveAddrs(topo, addrs...)
}

// resolveAddrs replaces the hostname|iface values of the source address, the
// destination address and the translation address (see topologyAddress).
func (r *NATRule) resolveAddrs(topo ifaces.TopologySpec) error {
	addr, port := r.splitTranslation()
	translation := addr

	if err := resolveAddrs(topo, &r.SourceAddress, &r.DestinationAddress, &translation); err != nil {
		return err
	}

	if translation != addr {
		r.Translation = translation

		if port != "" {
			r.Translation = net.JoinHostPort(translation, port)
		}
	}

	return nil
}

// resolvedRule is a ruleset rule with the addresses that resolveRulesets found
// for its source and its destination.
type resolvedRule struct {
	ifaces.NodeNetworkRulesetRule

	source, destination string
}

func (r resolvedRule) Source() ifaces.NodeNetworkRulesetRuleAddrPort {
	return resolvedAddrPort(r.NodeNetworkRulesetRule.Source(), r.source)
}

func (r resolvedRule) Destination() ifaces.NodeNetworkRulesetRuleAddrPort {
	return resolvedAddrPort(r.NodeNetworkRulesetRule.Destination(), r.destination)
}

// resolvedRuleset is a ruleset whose rules are resolvedRule values.
type resolvedRuleset struct {
	ifaces.NodeNetworkRuleset

	rules []ifaces.NodeNetworkRulesetRule
}

func (rs resolvedRuleset) Rules() []ifaces.NodeNetworkRulesetRule {
	return rs.rules
}

// addrPort is the source or the destination of a resolvedRule.
type addrPort struct {
	address string
	port    int
}

func (ap addrPort) Address() string {
	return ap.address
}

func (ap addrPort) Port() int {
	return ap.port
}

// resolvedAddrPort returns ap with address in place of its address, or nil for a nil ap.
func resolvedAddrPort(ap ifaces.NodeNetworkRulesetRuleAddrPort, address string) ifaces.NodeNetworkRulesetRuleAddrPort {
	if ap == nil {
		return nil
	}

	return addrPort{address: address, port: ap.Port()}
}

// resolveRulesets returns the rulesets of network with the interface address
// in place of each hostname|iface rule address (see topologyAddress). It does
// not change network.
func resolveRulesets(topo ifaces.TopologySpec, network ifaces.NodeNetwork) ([]ifaces.NodeNetworkRuleset, error) {
	rulesets := make([]ifaces.NodeNetworkRuleset, 0, len(network.Rulesets()))

	for _, ruleset := range network.Rulesets() {
		rules := make([]ifaces.NodeNetworkRulesetRule, 0, len(ruleset.Rules()))

		for _, rule := range ruleset.Rules() {
			resolved := resolvedRule{NodeNetworkRulesetRule: rule, source: "", destination: ""}

			if source := rule.Source(); source != nil {
				resolved.source = source.Address()
			}

			if destination := rule.Destination(); destination != nil {
				resolved.destination = destination.Address()
			}

			if err := resolveAddrs(topo, &resolved.source, &resolved.destination); err != nil {
				return nil, fmt.Errorf("rule %d of ruleset %s: %w", rule.ID(), ruleset.Name(), err)
			}

			rules = append(rules, resolved)
		}

		rulesets = append(rulesets, resolvedRuleset{NodeNetworkRuleset: ruleset, rules: rules})
	}

	return rulesets, nil
}

type Vrouter struct {
	ipsecPresharedKeys map[string]string
	options            Options
}

func (v *Vrouter) Init(opts ...Option) error {
	v.options = NewOptions(opts...)

	return nil
}

func (Vrouter) Name() string {
	return appNameVrouter
}

func (v Vrouter) Configure(ctx context.Context, exp *types.Experiment) error {
	// Check to see if a scenario exists for this experiment and if it contains
	// a "vrouter" app. If so, update the topology with the app's ACL configs.
	for _, app := range exp.Apps() {
		if app.Name() == appNameVrouter {
			for _, host := range app.Hosts() {
				node := exp.Spec.Topology().FindNodeByName(host.Hostname())

				if node == nil {
					// TODO: handle this better? Like warn the user perhaps?
					continue
				}

				if !defaultAppsEnabled(node) {
					continue
				}

				err := v.processACL(host.Metadata(), node.Network())
				if err != nil {
					return fmt.Errorf(
						"processing ACL metadata for host %s: %w",
						host.Hostname(),
						err,
					)
				}
			}
		}
	}

	return nil
}

//nolint:cyclop,funlen,gocyclo,maintidx // complex logic
func (v *Vrouter) PreStart(ctx context.Context, exp *types.Experiment) error {
	var (
		topo       = exp.Spec.Topology()
		ntpServers = topo.FindNodesWithLabels("ntp-server")
		ntpAddr    string
	)

	if len(ntpServers) != 0 {
		// Just take first server if more than one are labeled.
		server := ntpServers[0]
		ifaceName := server.Labels()["ntp-server"]

		if ntpAddr = server.Network().InterfaceAddress(ifaceName); ntpAddr == "" {
			return fmt.Errorf(
				"interface %q named by ntp-server label on node %s does not exist or has no IP address: %w",
				ifaceName,
				server.General().Hostname(),
				ErrNTPServerAddressNotFound,
			)
		}
	}

	// loop through nodes
	for _, node := range topo.Nodes() {
		if node.External() || !defaultAppsEnabled(node) {
			continue
		}

		if !strings.EqualFold(node.Type(), "router") &&
			!strings.EqualFold(node.Type(), "firewall") {
			continue
		}

		// We ignore os_type `minirouter` here since its config is handled entirely
		// in the post-start stage. We also don't log if `minirouter` since it is
		// supported, just not here. Including os_type `linux` is for legacy
		// support.
		if !util.StringSliceContains(
			[]string{"vyatta", osTypeVyos, osLinux},
			strings.ToLower(node.Hardware().OSType()),
		) {
			if strings.ToLower(node.Hardware().OSType()) != "minirouter" {
				plog.Warn(
					plog.TypePhenixApp,
					"OS Type unsupported for Node Type",
					"os",
					node.Hardware().OSType(),
					"type",
					node.Type(),
				)
			}

			continue
		}

		if strings.EqualFold(node.Hardware().OSType(), osLinux) {
			plog.Warn(
				plog.TypePhenixApp,
				"OS Type 'linux' for Node Type is deprecated; use 'vyatta', 'vyos', or 'minirouter' instead",
				"type",
				node.Type(),
			)
		}

		var (
			isVyos       = strings.EqualFold(node.Hardware().OSType(), osTypeVyos)
			vrouterDir   = exp.Spec.BaseDir() + "/vrouter"
			vyattaFile   = vrouterDir + "/" + node.General().Hostname() + ".boot"
			vyattaConfig = "/opt/vyatta/etc/config/config.boot"
		)

		if isVyos {
			vyattaConfig = "/boot/vyos/rw/config/scripts/custom/vyos.script"
		}

		node.AddInject(
			vyattaFile,
			vyattaConfig,
			"", "",
		)

		if ntpAddr == "" {
			var err error

			if ntpAddr, err = configureNTP(
				exp,
				node.General().Hostname(),
			); err != nil &&
				!errors.Is(err, ErrNTPConfigNotFound) {
				return fmt.Errorf("configuring NTP for host %s: %w", node.General().Hostname(), err)
			}
		}

		// The NTP server itself can have a source in the ntp app metadata. If it
		// has none, or the metadata is not valid for a router, it keeps ntpAddr.
		routerNTPAddr := ntpAddr

		if len(ntpServers) != 0 && node == ntpServers[0] {
			if source, err := configureNTP(exp, node.General().Hostname()); err == nil {
				routerNTPAddr = source
			}
		}

		data := map[string]any{
			"node":     node,
			"ntp-addr": routerNTPAddr,
			osTypeVyos: isVyos,
		}

		if val, ok := node.GetAnnotation("vrouter/vyos-password"); ok && isVyos {
			passwd, err := vyosPassword(val)
			if err != nil {
				return fmt.Errorf("annotation vrouter/vyos-password of router %s: %w", node.General().Hostname(), err)
			}

			data["passwd"] = passwd
		}

		if val, ok := node.GetAnnotation("vrouter/enable-ssh"); ok {
			if addrOrIface, ok := val.(string); ok {
				if ip := net.ParseIP(addrOrIface); ip != nil {
					data["ssh"] = ip.String()
				} else if addr := node.Network().InterfaceAddress(addrOrIface); addr != "" {
					data["ssh"] = addr
				}
			}
		}

		// Check to see if a scenario exists for this experiment and if it contains
		// a "vrouter" app. If so, see if this node has an ipsec metadata entry in
		// the scenario app configuration.
		for _, app := range exp.Apps() {
			if app.Name() == appNameVrouter {
				for _, host := range app.Hosts() {
					if host.Hostname() == node.General().Hostname() {
						md := host.Metadata()

						ipsec, err := v.processIPSec(md, topo, node.Network().Interfaces(), isVyos)
						if err != nil && !errors.Is(err, ErrIPSecConfigNotFound) {
							return fmt.Errorf(
								"processing IPSec metadata for host %s: %w",
								host.Hostname(),
								err,
							)
						}

						data["ipsec"] = ipsec

						if e, ok := md["emulators"]; ok {
							var emulators []Emulator

							err := mapstructure.Decode(e, &emulators)
							if err != nil {
								return fmt.Errorf(
									"processing emulator metadata for host %s: %w",
									host.Hostname(),
									err,
								)
							}

							err = checkEmulatorInterfaces(emulators, node.Network().Interfaces(), host.Hostname())
							if err != nil {
								return err
							}

							data["emulators"] = emulators
						}

						snmp, err := v.processSNMP(md, topo)
						if err != nil && !errors.Is(err, ErrSNMPConfigNotFound) {
							return fmt.Errorf(
								"processing SNMP metadata for host %s: %w",
								host.Hostname(),
								err,
							)
						}

						data["snmp"] = snmp

						sources, destinations, err := v.processNAT(md, topo, node.Network().Interfaces())
						if err != nil {
							return fmt.Errorf(
								"processing NAT metadata for host %s: %w",
								host.Hostname(),
								err,
							)
						}

						data["snat"] = sources
						data["dnat"] = destinations

						break
					}
				}

				break
			}
		}

		// If app host metadata didn't include NAT configs, then see if NAT was
		// specified in the topology network config.
		if snat, _ := data["snat"].([]NATRule); len(snat) == 0 {
			var sources []NATRule

			for _, n := range node.Network().NAT() {
				ifaceIndex := -1

				var rules []NATRule

				for i, iface := range node.Network().Interfaces() {
					if iface.Name() == n.Out() {
						ifaceIndex = i

						continue
					}

					if iface.Type() != "ethernet" || iface.Proto() != "static" {
						continue
					}

					if !util.StringSliceContains(n.In(), iface.Name()) {
						continue
					}

					addr, err := netaddr.ParseIP(iface.Address())
					if err != nil {
						return fmt.Errorf(
							"%w: interface %s of host %s has address %q",
							ErrNATInterfaceAddress, iface.Name(), node.General().Hostname(), iface.Address(),
						)
					}

					net := netaddr.IPPrefixFrom(
						addr,
						uint8(iface.Mask()), //nolint:gosec // G115 (integer overflow conversion): a prefix length fits in a uint8
					)

					rules = append(rules, NATRule{SourceAddress: net.Masked().String()}) //nolint:exhaustruct // partial initialization
				}

				if ifaceIndex < 0 {
					return fmt.Errorf(
						"nat outbound interface %s specified for host %s not found",
						n.Out(),
						node.General().Hostname(),
					)
				}

				// Go back and set the outbound interface index for each rule.
				for i, rule := range rules {
					rule.ifaceIndex = ifaceIndex
					rules[i] = rule
				}

				sources = append(sources, rules...)
			}

			if len(sources) > 0 {
				data["snat"] = sources
			}
		}

		rulesets, err := resolveRulesets(topo, node.Network())
		if err != nil {
			return fmt.Errorf("processing rulesets for host %s: %w", node.General().Hostname(), err)
		}

		data["rulesets"] = rulesets

		err = os.MkdirAll(vrouterDir, 0o750)
		if err != nil {
			return fmt.Errorf("creating experiment vrouter directory path: %w", err)
		}

		err = tmpl.CreateFileFromTemplate("vyatta.tmpl", data, vyattaFile)
		if err != nil {
			return fmt.Errorf("generating %s config: %w", node.Hardware().OSType(), err)
		}
	}

	return nil
}

func (*Vrouter) PostLaunch(context.Context, *types.Experiment) error {
	return nil
}

func (v *Vrouter) PostStart(ctx context.Context, exp *types.Experiment) error {
	var app ifaces.ScenarioApp

	// check if experiment contains a scenario config for this app
	for _, a := range exp.Apps() {
		if a.Name() == appNameVrouter {
			app = a

			break
		}
	}

	for _, node := range exp.Spec.Topology().Nodes() {
		if node.External() || !defaultAppsEnabled(node) {
			continue
		}

		if !strings.EqualFold(node.Type(), "router") &&
			!strings.EqualFold(node.Type(), "firewall") {
			continue
		}

		if !strings.EqualFold(node.Hardware().OSType(), "minirouter") {
			continue
		}

		if *node.General().DoNotBoot() {
			continue
		}

		// check every command first, so that a bad value does not leave the router half configured
		if err := configureRouter(checkRouterCommand, exp.Metadata.Name, exp.Spec.Topology(), node, app); err != nil {
			return err
		}

		// a dry run launches no VMs, so there is no router to configure
		if v.options.DryRun {
			continue
		}

		if err := configureRouter(runRouterCommand, exp.Metadata.Name, exp.Spec.Topology(), node, app); err != nil {
			return err
		}
	}

	return nil
}

func (Vrouter) Running(ctx context.Context, exp *types.Experiment) error {
	return nil
}

func (Vrouter) Cleanup(ctx context.Context, exp *types.Experiment) error {
	return nil
}

//nolint:funlen // complex logic
func (Vrouter) processACL(md map[string]any, network ifaces.NodeNetwork) error {
	if _, ok := md["acl"]; !ok {
		return nil
	}

	var acl ACLConfig

	err := mapstructure.Decode(md["acl"], &acl)
	if err != nil {
		return fmt.Errorf("decoding ACL ingress/egress config: %w", err)
	}

	for _, rule := range acl.Rulesets {
		iface, _ := version.GetStoredSpecForKind("Ruleset")

		err := mapstructure.Decode(rule, &iface)
		if err != nil {
			return fmt.Errorf("decoding ACL ruleset: %w", err)
		}

		ruleset, ok := iface.(ifaces.NodeNetworkRuleset)
		if !ok {
			// TODO: handle this better? Like warn the user perhaps?
			continue
		}

		var exists bool

		for _, r := range network.Rulesets() {
			if ruleset.Name() == r.Name() {
				exists = true

				break
			}
		}

		if !exists {
			network.AddRuleset(ruleset)
		}
	}

	for iface, rule := range acl.Ingress {
		var found bool

		for _, ruleset := range network.Rulesets() {
			if rule == ruleset.Name() {
				found = true

				break
			}
		}

		if !found {
			return fmt.Errorf("no ruleset named %s (for interface %s ingress) found", rule, iface)
		}

		found = false

		for _, net := range network.Interfaces() {
			if iface == net.Name() {
				net.SetRulesetOut(rule)

				found = true

				break
			}
		}

		if !found {
			return fmt.Errorf("no interface named %s (for ruleset %s) found", iface, rule)
		}
	}

	for iface, rule := range acl.Egress {
		var found bool

		for _, ruleset := range network.Rulesets() {
			if rule == ruleset.Name() {
				found = true

				break
			}
		}

		if !found {
			return fmt.Errorf("no ruleset named %s (for interface %s egress) found", rule, iface)
		}

		found = false

		for _, net := range network.Interfaces() {
			if iface == net.Name() {
				net.SetRulesetIn(rule)

				found = true

				break
			}
		}

		if !found {
			return fmt.Errorf("no interface named %s (for ruleset %s) found", iface, rule)
		}
	}

	return nil
}

func (v *Vrouter) processIPSec(
	md map[string]any,
	topo ifaces.TopologySpec,
	nets []ifaces.NodeNetworkInterface,
	vyos bool,
) (*IPSecConfig, error) {
	if _, ok := md["ipsec"]; !ok {
		return nil, ErrIPSecConfigNotFound
	}

	if v.ipsecPresharedKeys == nil {
		v.ipsecPresharedKeys = make(map[string]string)
	}

	var ipsec IPSecConfig

	err := mapstructure.Decode(md, &ipsec)
	if err != nil {
		return nil, fmt.Errorf("decoding IPSec config: %w", err)
	}

	ipsec.Interfaces = make(map[string]string)

	for idx, site := range ipsec.Sites {
		if key := missingIPSecKey(site.Local, site.Remote, site.Peer, vyos); key != "" {
			return nil, fmt.Errorf("%w: site %d has no %s", ErrIPSecSiteIncomplete, idx, key)
		}

		for tidx, tunnel := range site.Tunnels {
			if tunnel.Local == "" || tunnel.Remote == "" {
				return nil, fmt.Errorf(
					"%w: tunnel %d of site %d needs a local and a remote prefix", ErrIPSecSiteIncomplete, tidx, idx,
				)
			}
		}

		if err := resolveAddrs(topo, &site.Local, &site.Remote); err != nil {
			return nil, fmt.Errorf("site %d: %w", idx, err)
		}

		var found bool

		for i, net := range nets {
			if site.Local == net.Address() {
				iface := fmt.Sprintf("eth%d", i)
				ipsec.Interfaces[iface] = iface

				found = true

				break
			}
		}

		if !found {
			return nil, fmt.Errorf("no router interface found for local address %s", site.Local)
		}

		if site.PresharedKey == "" {
			k := site.Local + "-" + site.Remote

			if key, ok := v.ipsecPresharedKeys[k]; ok {
				site.PresharedKey = key
			} else {
				k := site.Remote + "-" + site.Local

				if key, ok := v.ipsecPresharedKeys[k]; ok {
					site.PresharedKey = key
				} else {
					key := generateSecret(ipsecSecretLength)

					v.ipsecPresharedKeys[k] = key
					site.PresharedKey = key
				}
			}
		}

		ipsec.Sites[idx] = site
	}

	return &ipsec, nil
}

// missingIPSecKey returns the first key of an ipsec site that the template
// needs and that is empty, or "" when the site has them all. Only VyOS uses
// peer: Vyatta names the peer after remote.
func missingIPSecKey(local, remote, peer string, vyos bool) string {
	switch {
	case local == "":
		return "local"
	case remote == "":
		return "remote"
	case vyos && peer == "":
		return "peer"
	default:
		return ""
	}
}

// checkEmulatorInterfaces returns an error when an ingress or egress name of
// an emulator is not the name of an interface of router.
func checkEmulatorInterfaces(emulators []Emulator, nets []ifaces.NodeNetworkInterface, router string) error {
	for _, emu := range emulators {
		for _, name := range slices.Concat(emu.Ingress, emu.Egress) {
			if !slices.ContainsFunc(nets, func(n ifaces.NodeNetworkInterface) bool { return n.Name() == name }) {
				return fmt.Errorf(
					"%w: emulator %s names interface %s, which router %s does not have",
					ErrEmulatorInterface, emu.Name, name, router,
				)
			}
		}
	}

	return nil
}

// vyosPassword returns val, the vrouter/vyos-password annotation, if the VyOS
// script can hold it in single quotes: a string that is not empty and has no
// single quote or control character.
func vyosPassword(val any) (string, error) {
	passwd, ok := val.(string)

	switch {
	case !ok:
		return "", fmt.Errorf("%w: it is not a string", ErrUnsafeVyosPassword)
	case passwd == "":
		return "", fmt.Errorf("%w: it is empty", ErrUnsafeVyosPassword)
	case strings.ContainsFunc(passwd, func(r rune) bool { return r == '\'' || unicode.IsControl(r) }):
		return "", fmt.Errorf("%w: it has a single quote or a control character", ErrUnsafeVyosPassword)
	default:
		return passwd, nil
	}
}

func (Vrouter) processSNMP(md map[string]any, topo ifaces.TopologySpec) (*SNMPConfig, error) {
	raw, ok := md["snmp"]
	if !ok {
		return nil, ErrSNMPConfigNotFound
	}

	var snmp SNMPConfig

	err := mapstructure.Decode(raw, &snmp)
	if err != nil {
		return nil, fmt.Errorf("decoding SNMP config: %w", err)
	}

	for cidx := range snmp.Communities {
		community := &snmp.Communities[cidx]
		if community.Name == "" {
			return nil, fmt.Errorf("snmp community at index %d must include a name", cidx)
		}
	}

	if snmp.ListenAddr == "" && snmp.SystemName == "" && snmp.Location == "" &&
		snmp.Contact == "" &&
		len(snmp.Communities) == 0 {
		return nil, ErrSNMPConfigNotFound
	}

	if err := snmp.resolveAddrs(topo); err != nil {
		return nil, err
	}

	return &snmp, nil
}

func (v *Vrouter) processNAT(
	md map[string]any,
	topo ifaces.TopologySpec,
	nets []ifaces.NodeNetworkInterface,
) ([]NATRule, []NATRule, error) {
	var (
		sources      []NATRule
		destinations []NATRule
	)

	if _, ok := md["snat"]; ok {
		err := mapstructure.Decode(md["snat"], &sources)
		if err != nil {
			return nil, nil, fmt.Errorf("processing SNAT metadata: %w", err)
		}

		for i, rule := range sources {
			if err := rule.resolveAddrs(topo); err != nil {
				return nil, nil, fmt.Errorf("snat rule %d: %w", i, err)
			}

			rule.ifaceIndex = -1

			for j, iface := range nets {
				if rule.Interface == iface.Name() {
					rule.ifaceIndex = j
					sources[i] = rule

					break
				}
			}

			if rule.ifaceIndex < 0 {
				return nil, nil, fmt.Errorf("nat outbound interface %s not found", rule.Interface)
			}
		}
	}

	if _, ok := md["dnat"]; ok {
		err := mapstructure.Decode(md["dnat"], &destinations)
		if err != nil {
			return nil, nil, fmt.Errorf("processing DNAT metadata: %w", err)
		}

		for i, rule := range destinations {
			if addr := rule.TranslationAddress(); addr == "" || strings.EqualFold(addr, "masquerade") {
				return nil, nil, fmt.Errorf(
					"%w: dnat rule %d (interface %s) has translation %q, want an address",
					ErrNATTranslation, i, rule.Interface, rule.Translation,
				)
			}

			if err := rule.resolveAddrs(topo); err != nil {
				return nil, nil, fmt.Errorf("dnat rule %d: %w", i, err)
			}

			rule.ifaceIndex = -1

			for j, iface := range nets {
				if rule.Interface == iface.Name() {
					rule.ifaceIndex = j
					destinations[i] = rule

					break
				}
			}

			if rule.ifaceIndex < 0 {
				return nil, nil, fmt.Errorf("nat inbound interface %s not found", rule.Interface)
			}
		}
	}

	return sources, destinations, nil
}

func configureNTP(exp *types.Experiment, hostname string) (string, error) {
	// Check to see if a scenario exists for this experiment and if it contains
	// a "ntp" app. If so, use it to configure NTP for the experiment.
	for _, app := range exp.Apps() {
		if app.Name() == appNameNTP {
			var amd NTPAppMetadata

			_ = mapstructure.Decode(app.Metadata(), &amd)

			// Might be an empty string, but that's okay... for now.
			defaultSource := amd.DefaultSource.IPAddress(exp)

			for _, host := range app.Hosts() {
				if host.Hostname() != hostname {
					continue
				}

				var hmd NTPAppHostMetadata
				_ = mapstructure.Decode(host.Metadata(), &hmd)

				source := hmd.Source.IPAddress(exp)

				if hmd.Client == appNameNTP {
					if source == "" {
						if defaultSource == "" {
							return "", fmt.Errorf(
								"no NTP source configured for host %s (and no default source configured)",
								host.Hostname(),
							)
						}

						source = defaultSource
					}

					return source, nil
				} else {
					return "", fmt.Errorf(
						"the only valid NTP client for vrouters is 'ntp' (%s was provided)",
						hmd.Client,
					)
				}
			}
		}
	}

	return "", ErrNTPConfigNotFound
}

// chainAddr returns ap as the address, or address:port, of a minimega chain
// rule. A nil ap, or one with no address, matches every IPv4 address.
func chainAddr(ap ifaces.NodeNetworkRulesetRuleAddrPort) string {
	addr, port := "0.0.0.0/0", 0

	if ap != nil {
		if a := ap.Address(); a != "" {
			addr = a
		}

		port = ap.Port()
	}

	if port != 0 {
		return fmt.Sprintf("%s:%d", addr, port)
	}

	return addr
}

func addChainRules(
	run func(*mmcli.Command) error, cmd *mmcli.Command, node string, ruleset ifaces.NodeNetworkRuleset,
) error {
	for _, rule := range ruleset.Rules() {
		dst := chainAddr(rule.Destination())
		proto := rule.Protocol()

		if rule.Source() != nil {
			src := chainAddr(rule.Source())

			cmd.Command = fmt.Sprintf(
				"router %s fw chain %s action %s %s %s %s",
				node,
				ruleset.Name(),
				rule.Action(),
				src,
				dst,
				proto,
			)
		} else {
			cmd.Command = fmt.Sprintf(
				"router %s fw chain %s action %s %s %s",
				node,
				ruleset.Name(),
				rule.Action(),
				dst,
				proto,
			)
		}

		err := run(cmd)
		if err != nil {
			return fmt.Errorf("adding firewall rule for router %s: %w", node, err)
		}
	}

	cmd.Command = fmt.Sprintf(
		"router %s fw chain %s default action %s",
		node,
		ruleset.Name(),
		ruleset.Default(),
	)

	if err := run(cmd); err != nil {
		return fmt.Errorf("setting default firewall chain action for router %s: %w", node, err)
	}

	return nil
}

// generateSecret returns n letters and digits drawn from crypto/rand.
func generateSecret(n int) string {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

	limit := big.NewInt(int64(len(chars)))
	b := make([]byte, n)

	for i := range b {
		idx, _ := rand.Int(rand.Reader, limit) // crypto/rand never fails since Go 1.24
		b[i] = chars[idx.Int64()]
	}

	return string(b)
}

// noSuchRouter and noSuchVM start minimega's errors for clearing the config of a VM that has none staged yet, and of
// a VM that the answering host does not run.
const (
	noSuchRouter = "no such router "
	noSuchVM     = "no such vm "
)

// clearRouterError returns the failures in err, the error of a `clear router <vm>`. minimega runs that command on
// every host of the namespace. A host with nothing staged for the VM answers noSuchRouter, and a host without the VM
// answers noSuchVM: neither is a failure. If no host has the VM, the next router command fails.
func clearRouterError(err error) error {
	var hosts *multierror.Error
	if !errors.As(err, &hosts) {
		return err
	}

	var failed *multierror.Error

	for _, hostErr := range hosts.Errors {
		if msg := hostErr.Error(); !strings.HasPrefix(msg, noSuchRouter) && !strings.HasPrefix(msg, noSuchVM) {
			failed = multierror.Append(failed, hostErr)
		}
	}

	return failed.ErrorOrNil() //nolint:wrapcheck // the caller adds the step that failed
}

// configureRouter sends the minimega router commands that configure node, a
// minirouter of topo in namespace ns, with run. app is the vrouter app of the
// scenario, or nil.
//
//nolint:cyclop,funlen,gocyclo,maintidx // complex logic
func configureRouter(
	run func(*mmcli.Command) error, ns string, topo ifaces.TopologySpec, node ifaces.NodeSpec, app ifaces.ScenarioApp,
) error {
	cmd := mmcli.NewNamespacedCommand(ns)

	// drop what an earlier post-start staged, so that a re-run adds each value once rather than failing on an
	// interface address the router already has
	cmd.Command = "clear router " + node.General().Hostname()

	if err := clearRouterError(run(cmd)); err != nil {
		return fmt.Errorf("clearing config for router %s: %w", node.General().Hostname(), err)
	}

	for idx, iface := range node.Network().Interfaces() {
		switch strings.ToLower(iface.Proto()) {
		case "static":
			// We only want to set a default route if OSPF isn't being used.
			if iface.Gateway() != "" {
				cmd.Command = fmt.Sprintf(
					"router %s gw %s",
					node.General().Hostname(),
					iface.Gateway(),
				)

				err := run(cmd)
				if err != nil {
					return fmt.Errorf(
						"configuring default gateway for router %s: %w",
						node.General().Hostname(),
						err,
					)
				}
			}

			// We need to set the IP address for both static and OSPF interfaces, so we fallthrough here.
			fallthrough
		case "ospf":
			cmd.Command = fmt.Sprintf(
				"router %s interface %d %s/%d",
				node.General().Hostname(),
				idx,
				iface.Address(),
				iface.Mask(),
			)

			err := run(cmd)
			if err != nil {
				return fmt.Errorf(
					"configuring interface for router %s: %w",
					node.General().Hostname(),
					err,
				)
			}
		case "dhcp":
			cmd.Command = fmt.Sprintf(
				"router %s interface %d dhcp",
				node.General().Hostname(),
				idx,
			)

			err := run(cmd)
			if err != nil {
				return fmt.Errorf(
					"configuring interface for router %s: %w",
					node.General().Hostname(),
					err,
				)
			}
		}
	}

	for _, route := range node.Network().Routes() {
		cmd.Command = fmt.Sprintf(
			"router %s route static %s %s",
			node.General().Hostname(),
			route.Destination(),
			route.Next(),
		)

		err := run(cmd)
		if err != nil {
			return fmt.Errorf(
				"configuring static route for router %s: %w",
				node.General().Hostname(),
				err,
			)
		}
	}

	if node.Network().OSPF() != nil {
		cmd.Command = fmt.Sprintf(
			"router %s rid %s",
			node.General().Hostname(),
			node.Network().OSPF().RouterID(),
		)

		err := run(cmd)
		if err != nil {
			return fmt.Errorf(
				"configuring router ID for router %s: %w",
				node.General().Hostname(),
				err,
			)
		}

		for _, area := range node.Network().OSPF().Areas() {
			for idx, iface := range node.Network().Interfaces() {
				if !strings.EqualFold(iface.Proto(), "ospf") {
					continue
				}

				ip := net.ParseIP(iface.Address())
				if ip == nil {
					continue
				}

				for _, network := range area.AreaNetworks() {
					_, ipnet, err := net.ParseCIDR(network.Network())
					if err != nil {
						continue
					}

					if ipnet.Contains(ip) {
						var aid int // assume area ID of 0 if not provided

						if area.AreaID() != nil {
							aid = *area.AreaID()
						}

						cmd.Command = fmt.Sprintf(
							"router %s route ospf %d %d",
							node.General().Hostname(),
							aid,
							idx,
						)

						err := run(cmd)
						if err != nil {
							return fmt.Errorf(
								"configuring OSPF area network for router %s: %w",
								node.General().Hostname(),
								err,
							)
						}
					}
				}
			}
		}
	}

	rulesets, err := resolveRulesets(topo, node.Network())
	if err != nil {
		return fmt.Errorf("processing rulesets for router %s: %w", node.General().Hostname(), err)
	}

	for idx, iface := range node.Network().Interfaces() {
		if name := iface.RulesetIn(); name != "" {
			for _, ruleset := range rulesets {
				if ruleset.Name() == name {
					err := addChainRules(run, cmd, node.General().Hostname(), ruleset)
					if err != nil {
						return fmt.Errorf("processing ruleset rules: %w", err)
					}

					cmd.Command = fmt.Sprintf(
						"router %s fw chain %s apply in %d",
						node.General().Hostname(),
						ruleset.Name(),
						idx,
					)

					err = run(cmd)
					if err != nil {
						return fmt.Errorf(
							"applying firewall chain to interface for router %s: %w",
							node.General().Hostname(),
							err,
						)
					}

					break
				}
			}
		}

		if name := iface.RulesetOut(); name != "" {
			for _, ruleset := range rulesets {
				if ruleset.Name() == name {
					err := addChainRules(run, cmd, node.General().Hostname(), ruleset)
					if err != nil {
						return fmt.Errorf("processing ruleset rules: %w", err)
					}

					cmd.Command = fmt.Sprintf(
						"router %s fw chain %s apply out %d",
						node.General().Hostname(),
						ruleset.Name(),
						idx,
					)

					err = run(cmd)
					if err != nil {
						return fmt.Errorf(
							"applying firewall chain to interface for router %s: %w",
							node.General().Hostname(),
							err,
						)
					}

					break
				}
			}
		}
	}

	if app != nil {
		for _, host := range app.Hosts() {
			if host.Hostname() != node.General().Hostname() {
				continue
			}

			md := host.Metadata()

			if _, ok := md["dhcp"]; ok {
				var dhcp []DHCPConfig

				err := mapstructure.Decode(md["dhcp"], &dhcp)
				if err != nil {
					return fmt.Errorf("decoding DHCP config: %w", err)
				}

				for _, d := range dhcp {
					if err := d.resolveAddrs(topo); err != nil {
						return fmt.Errorf("processing DHCP config for router %s: %w", host.Hostname(), err)
					}

					for _, r := range d.Ranges {
						cmd.Command = fmt.Sprintf(
							"router %s dhcp %s range %s %s",
							host.Hostname(),
							d.ListenAddr,
							r.LowAddr,
							r.HighAddr,
						)

						err := run(cmd)
						if err != nil {
							return fmt.Errorf(
								"configuring DHCP range for router %s: %w",
								host.Hostname(),
								err,
							)
						}
					}

					if d.DefaultRoute != "" {
						cmd.Command = fmt.Sprintf(
							"router %s dhcp %s router %s",
							host.Hostname(),
							d.ListenAddr,
							d.DefaultRoute,
						)

						err := run(cmd)
						if err != nil {
							return fmt.Errorf(
								"configuring DHCP default route for router %s: %w",
								host.Hostname(),
								err,
							)
						}
					}

					for _, ns := range d.DNS {
						cmd.Command = fmt.Sprintf(
							"router %s dhcp %s dns %s",
							host.Hostname(),
							d.ListenAddr,
							ns,
						)

						err := run(cmd)
						if err != nil {
							return fmt.Errorf(
								"configuring DHCP DNS server for router %s: %w",
								host.Hostname(),
								err,
							)
						}
					}

					for mac, ip := range d.Static {
						cmd.Command = fmt.Sprintf(
							"router %s dhcp %s static %s %s",
							host.Hostname(),
							d.ListenAddr,
							mac,
							ip,
						)

						err := run(cmd)
						if err != nil {
							return fmt.Errorf(
								"configuring DHCP static assignment for router %s: %w",
								host.Hostname(),
								err,
							)
						}
					}
				}
			}

			if _, ok := md["dns"]; ok {
				var dns map[string]string

				err := mapstructure.Decode(md["dns"], &dns)
				if err != nil {
					return fmt.Errorf("decoding DNS config: %w", err)
				}

				for ip, name := range dns {
					if err := resolveAddrs(topo, &ip); err != nil {
						return fmt.Errorf("processing DNS config for router %s: %w", host.Hostname(), err)
					}

					cmd.Command = fmt.Sprintf("router %s dns %s %s", host.Hostname(), ip, name)

					err := run(cmd)
					if err != nil {
						return fmt.Errorf(
							"configuring DNS mapping for router %s: %w",
							host.Hostname(),
							err,
						)
					}
				}
			}
		}
	}

	cmd.Command = fmt.Sprintf("router %s commit", node.General().Hostname())

	err = run(cmd)
	if err != nil {
		return fmt.Errorf("committing config for router %s: %w", node.General().Hostname(), err)
	}

	return nil
}

// checkRouterCommand returns an error if minimega would change one of the
// topology values phenix wrote into cmd, a minimega router command (see
// [mm.ValidateUnexpanded]).
func checkRouterCommand(cmd *mmcli.Command) error {
	if err := mm.ValidateUnexpanded(cmd.Command); err != nil {
		return fmt.Errorf("router command: %w", err)
	}

	return nil
}

// runRouterCommand runs cmd, a minimega router command, if checkRouterCommand takes it.
func runRouterCommand(cmd *mmcli.Command) error {
	if err := checkRouterCommand(cmd); err != nil {
		return err
	}

	return mmcli.ErrorResponse(mmcli.Run(cmd)) //nolint:wrapcheck // callers add the step that failed
}
