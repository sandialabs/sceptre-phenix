package soh

import (
	"errors"
	"fmt"
	"net/netip"
	"time"

	"phenix/app"
)

const (
	reachabilityOff  = "off"
	defaultC2Timeout = 5 * time.Minute
	notifyInterval   = 5 * time.Second
	c2RetryDelay     = 5 * time.Second
	monitorMemory    = 512

	// defaultC2Concurrency is how many C2 probes of a run can run at the same time.
	defaultC2Concurrency = 16
)

// errElasticServerAddress reports a packet capture Elastic server IP address
// that is not an IPv4 address in CIDR notation.
var errElasticServerAddress = errors.New(
	"packet capture Elastic server IP address must be an IPv4 address in CIDR notation",
)

type Node struct {
	ID     int               `json:"id"`
	Label  string            `json:"label"`
	Image  string            `json:"image"`
	Tags   map[string]string `json:"tags"`
	Status string            `json:"status"`
	SOH    *HostState        `json:"soh"`
	// IPs are the addresses of a VM; a VLAN node has none.
	IPs []string `json:"ips"`
}

type Edge struct {
	ID     int `json:"id"`
	Source int `json:"source"`
	Target int `json:"target"`
	Length int `json:"length"`
}

type Network struct {
	ExpStarted     bool     `json:"started"`
	SOHDisabled    bool     `json:"soh_disabled"`
	SOHInitialized bool     `json:"soh_initialized"`
	SOHRunning     bool     `json:"soh_running"`
	Nodes          []Node   `json:"nodes"`
	Edges          []Edge   `json:"edges"`
	Hosts          []string `json:"hosts"`
	HostFlows      [][]int  `json:"host_flows"`

	// SOHProgress is how far the run of the soh checks is, while one is in progress.
	SOHProgress *app.RunProgress `json:"soh_progress,omitempty"`
}

type State struct {
	Metadata  map[string]any `json:"metadata"  mapstructure:"metadata"  structs:"metadata"`
	Timestamp string         `json:"timestamp" mapstructure:"timestamp" structs:"timestamp"`
	Success   string         `json:"success"   mapstructure:"success"   structs:"success"`
	Error     string         `json:"error"     mapstructure:"error"     structs:"error"`
}

type HostState struct {
	Hostname     string  `json:"hostname"               mapstructure:"hostname"               structs:"hostname"`
	CPULoad      string  `json:"cpuLoad"                mapstructure:"cpuLoad"                structs:"cpuLoad"`
	Networking   []State `json:"networking,omitempty"   mapstructure:"networking,omitempty"   structs:"networking,omitempty"`
	Reachability []State `json:"reachability,omitempty" mapstructure:"reachability,omitempty" structs:"reachability,omitempty"`
	Files        []State `json:"files,omitempty"        mapstructure:"files,omitempty"        structs:"files,omitempty"`
	FilesAbsent  []State `json:"filesAbsent,omitempty"  mapstructure:"filesAbsent,omitempty"  structs:"filesAbsent,omitempty"`
	Services     []State `json:"services,omitempty"     mapstructure:"services,omitempty"     structs:"services,omitempty"`
	Processes    []State `json:"processes,omitempty"    mapstructure:"processes,omitempty"    structs:"processes,omitempty"`
	Listeners    []State `json:"listeners,omitempty"    mapstructure:"listeners,omitempty"    structs:"listeners,omitempty"`
	Containers   []State `json:"containers,omitempty"   mapstructure:"containers,omitempty"   structs:"containers,omitempty"`
	CustomTests  []State `json:"customTests,omitempty"  mapstructure:"customTests,omitempty"  structs:"customTests,omitempty"`

	// populated before sending to UI client
	Errors bool `json:"errors" mapstructure:"-" structs:"-"`
}

// Target describes what the check of kind looked at, as the failing checks of
// a Summary give it. kind is a check kind of the summary, such as service.
func (s State) Target(kind string) string {
	return checkTarget(kind, s.Metadata)
}

func (h HostState) AllStates() []State {
	total := len(h.Networking) + len(h.Reachability) + len(h.Files) + len(h.FilesAbsent) +
		len(h.Services) + len(h.Processes) + len(h.Listeners) + len(h.Containers) +
		len(h.CustomTests)

	all := make([]State, 0, total)

	all = append(all, h.Networking...)
	all = append(all, h.Reachability...)
	all = append(all, h.Files...)
	all = append(all, h.FilesAbsent...)
	all = append(all, h.Services...)
	all = append(all, h.Processes...)
	all = append(all, h.Listeners...)
	all = append(all, h.Containers...)
	all = append(all, h.CustomTests...)

	return all
}

type flowsStruct struct {
	Source struct {
		IP    string `json:"ip"`
		Bytes int    `json:"bytes"`
	} `json:"source"`
	Destination struct {
		IP    string `json:"ip"`
		Bytes int    `json:"bytes"`
	} `json:"destination"`
}

type packetCapture struct {
	ElasticImage    string              `mapstructure:"elasticImage"`
	PacketBeatImage string              `mapstructure:"packetBeatImage"`
	ElasticServer   elasticServer       `mapstructure:"elasticServer"`
	CaptureHosts    map[string][]string `mapstructure:"captureHosts"`
}

type elasticServer struct {
	Hostname  string `mapstructure:"hostname"`
	VCPU      int    `mapstructure:"vcpus"`
	Memory    int    `mapstructure:"memory"`
	IPAddress string `mapstructure:"ipAddress"`
	VLAN      string `mapstructure:"vlan"`
}

type customReachability struct {
	Src    string `mapstructure:"src"`
	Dst    string `mapstructure:"dst"`
	Proto  string `mapstructure:"proto"`
	Port   int    `mapstructure:"port"`
	Wait   string `mapstructure:"wait"`
	Packet string `mapstructure:"udpPacketBase64"`
}

type customHostTest struct {
	Name           string `mapstructure:"name"`
	TestScript     string `mapstructure:"testScript"`
	Executor       string `mapstructure:"executor"`
	TestStdout     string `mapstructure:"testStdout"`
	TestStderr     string `mapstructure:"testStderr"`
	ValidateStdout string `mapstructure:"validateStdout"`
	ValidateStderr string `mapstructure:"validateStderr"`
}

type sohMetadata struct {
	AppProfileKey      string                      `mapstructure:"appMetadataProfileKey"`
	C2Timeout          string                      `mapstructure:"c2Timeout"`
	C2AppearGrace      string                      `mapstructure:"c2AppearGrace"`
	C2ClientGrace      string                      `mapstructure:"c2ClientGrace"`
	C2Concurrency      *int                        `mapstructure:"c2Concurrency"`
	ExitOnError        bool                        `mapstructure:"exitOnError"`
	HostFiles          map[string][]string         `mapstructure:"hostFiles"`
	HostFilesAbsent    map[string][]string         `mapstructure:"hostFilesAbsent"`
	HostServices       map[string][]string         `mapstructure:"hostServices"`
	HostListeners      map[string][]string         `mapstructure:"hostListeners"`
	HostProcesses      map[string][]string         `mapstructure:"hostProcesses"`
	HostContainers     map[string][]string         `mapstructure:"dockerContainers"`
	CustomHostTests    map[string][]customHostTest `mapstructure:"hostCustomTests"`
	InjectICMPAllow    bool                        `mapstructure:"injectICMPAllow"`
	PacketCapture      packetCapture               `mapstructure:"packetCapture"`
	Reachability       string                      `mapstructure:"testReachability"`
	CustomReachability []customReachability        `mapstructure:"testCustomReachability"`
	SkipNetworkConfig  bool                        `mapstructure:"skipInitialNetworkConfigTests"`
	SkipHosts          []string                    `mapstructure:"skipHosts"`
	StartupDelay       string                      `mapstructure:"startupDelay"`

	// The `hostsToUseUUIDForC2Active` setting can be either a string or a slice
	// of strings. Decoding `hostsToUseUUIDForC2Active` into `UseUUIDForC2Active`
	// as a generic interface{} causes mapstructure.Decode to panic. We are using
	// the `mapstructure:",remain"` option below as a workaround.
	// UseUUIDForC2Active interface{} `mapstructure:"hostsToUseUUIDForC2Active"`

	Other map[string]any `mapstructure:",remain"`

	// set after parsing; a nil grace keeps the mm default
	c2Timeout     time.Duration
	c2AppearGrace *time.Duration
	c2ClientGrace *time.Duration
	c2Concurrency int
	startupDelay  time.Duration
	uuidHosts     map[string]struct{}
}

func (m *sohMetadata) init() error {
	if m.SkipNetworkConfig {
		// Default reachability test to off if skipping initial network config
		// tests.
		m.Reachability = reachabilityOff
	}

	if m.Reachability == "" {
		// Default to reachability test being disabled if not specified in the
		// scenario app config.
		m.Reachability = reachabilityOff
	}

	if m.Reachability == reachabilityOff {
		// Default to ICMP rule injection being disabled if reachability testing is
		// disabled.
		m.InjectICMPAllow = false
	}

	if m.C2Timeout == "" {
		// Default C2 timeout to 5m if not specified in the scenario app config.
		m.c2Timeout = defaultC2Timeout
	} else {
		var err error

		if m.c2Timeout, err = time.ParseDuration(m.C2Timeout); err != nil {
			return fmt.Errorf("parsing C2 timeout setting '%s': %w", m.C2Timeout, err)
		}
	}

	var err error

	if m.c2AppearGrace, err = optionalDuration("C2 appear grace", m.C2AppearGrace); err != nil {
		return err
	}

	if m.c2ClientGrace, err = optionalDuration("C2 client grace", m.C2ClientGrace); err != nil {
		return err
	}

	m.c2Concurrency = defaultC2Concurrency
	if m.C2Concurrency != nil {
		m.c2Concurrency = *m.C2Concurrency
	}

	// Default startup delay is 0 if not set
	if m.StartupDelay != "" {
		if m.startupDelay, err = time.ParseDuration(m.StartupDelay); err != nil {
			return fmt.Errorf("parsing startup delay setting `%s`: %w", m.StartupDelay, err)
		}
	}

	if m.AppProfileKey == "" {
		m.AppProfileKey = "sohProfile"
	}

	// The capture VMs take the addresses after the server's, which only IPv4 supports.
	if len(m.PacketCapture.CaptureHosts) > 0 {
		addr := m.PacketCapture.ElasticServer.IPAddress
		if prefix, err := netip.ParsePrefix(addr); err != nil || !prefix.Addr().Is4() {
			return fmt.Errorf("parsing '%s': %w", addr, errElasticServerAddress)
		}
	}

	m.uuidHosts = make(map[string]struct{})

	if useUUID, ok := m.Other["hostsToUseUUIDForC2Active"]; ok {
		switch hosts := useUUID.(type) {
		case nil: // this is okay
		case string:
			m.uuidHosts[hosts] = struct{}{}
		case []any:
			if len(hosts) > 0 {
				for _, host := range hosts {
					h, ok2 := host.(string)
					if !ok2 {
						return errors.New(
							"parsing 'hostsToUseUUIDForC2Active': must be a string or string slice",
						)
					}

					m.uuidHosts[h] = struct{}{}
				}
			}
		default:
			return errors.New(
				"parsing 'hostsToUseUUIDForC2Active': must be a string or string slice",
			)
		}
	}

	return nil
}

// optionalDuration parses the duration setting name, or gives nil when val is
// empty.
func optionalDuration(name, val string) (*time.Duration, error) {
	if val == "" {
		return nil, nil //nolint:nilnil // an empty setting is not an error
	}

	d, err := time.ParseDuration(val)
	if err != nil {
		return nil, fmt.Errorf("parsing %s setting '%s': %w", name, val, err)
	}

	return &d, nil
}

func (m sohMetadata) useUUIDForC2Active(host string) bool {
	if _, ok := m.uuidHosts["all"]; ok {
		return true
	}

	if _, ok := m.uuidHosts[host]; ok {
		return true
	}

	return false
}

type sohProfile struct {
	Processes   []string         `mapstructure:"processes"`
	Listeners   []string         `mapstructure:"listeners"`
	CustomTests []customHostTest `mapstructure:"customTests"`
	Captures    []string         `mapstructure:"captureInterfaces"`
}
