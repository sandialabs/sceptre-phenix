package soh

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/mitchellh/mapstructure"

	"phenix/api/vm"
	"phenix/types"
	"phenix/util/mm"
)

const (
	defaultEdgeLength = 150

	// vmTypeRouter is the VM type of a router.
	vmTypeRouter = "Router"
)

var vlanAliasRegex = regexp.MustCompile(`(.*) \(\d*\)`)

// GetFor builds the experiment's state-of-health network from an experiment
// the caller already read from the store. Once ctx is done, its minimega
// commands give up (see mm.Context) and it returns an error wrapping ctx's
// error.
func GetFor(ctx context.Context, exp *types.Experiment, statusFilter string) (*Network, error) { //nolint:funlen // complex logic
	var (
		// an empty network, whose lists are never null
		network = &Network{Nodes: []Node{}, Edges: []Edge{}, Hosts: []string{}, HostFlows: [][]int{}} //nolint:exhaustruct // set below
		err     error
	)

	// fetch all the VMs in the experiment (minimega's full VM info, not a
	// narrow listing such as mm.GetVMStates: this uses each VM's state,
	// networks, and tags)
	vms := vm.ListFor(ctx, exp)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("listing VMs of experiment %s: %w", exp.Metadata.Name, err)
	}

	status := make(map[string]*HostState)
	network.SOHDisabled = Disabled(exp)

	if exp.Running() {
		network.ExpStarted = true
		network.SOHInitialized = Initialized(exp)
		network.SOHRunning = Running(exp)

		if network.SOHRunning {
			network.SOHProgress = storedProgress(exp)
		}

		if app, ok := exp.Status.AppStatus()["soh"]; ok {
			data, ok2 := app.(map[string]any)
			if !ok2 {
				return nil, errors.New("unable to decode state of health details")
			}

			var states []*HostState

			err = mapstructure.Decode(data["hosts"], &states)
			if err != nil {
				return nil, fmt.Errorf("unable to decode state of health host details: %w", err)
			}

			for _, state := range states {
				for _, s := range state.AllStates() {
					if s.Error != "" {
						state.Errors = true

						break
					}
				}

				status[state.Hostname] = state
			}
		}
	}

	// Internally use to track connections, VM's state, and whether or not the
	// VM is in minimega. VM ids are topology indexes, so VLAN ids start after
	// the last node, also when the listing leaves a VM out.
	var (
		interfaces = make(map[string]int)
		ifaceCount = len(exp.Spec.Topology().Nodes()) + 1
		edgeCount  int
	)

	// Traverse the experiment VMs and create topology
	for _, vm := range vms {
		var vmState string

		/*
			An empty `vm.State` means the VM was not found in minimega. If the VM
			was supposed to boot (ie. DNB is false) and it's not in minimega then
			it's likely that someone has flushed it since deployment.
		*/
		switch vm.State {
		case "":
			if vm.DoNotBoot {
				vmState = "notboot"
			} else {
				vmState = "notdeploy"
			}
		case "EXTERNAL":
			vmState = "external"
		default:
			if vm.Running {
				vmState = "running"
			} else {
				vmState = "notrunning"
			}
		}

		if statusFilter != "" && vmState != statusFilter {
			continue
		}

		node := Node{ //nolint:exhaustruct // partial initialization
			ID:     vm.ID,
			Label:  vm.Name,
			Image:  vm.OSType,
			Tags:   vm.Tags,
			Status: vmState,
			IPs:    vmIPs(vm),
		}

		if vm.Type == vmTypeRouter || vm.Type == "Firewall" {
			node.Image = vm.Type
		}

		if soh, ok := status[vm.Name]; ok {
			node.SOH = soh
		}

		network.Nodes = append(network.Nodes, node)

		// Look at the VM's interface and create an interface node
		// Unless it is a member of the ignore list
		var vlanIgnoreList = []string{
			"MGMT",
			"MIRROR", // default in mirror app https://github.com/sandialabs/sceptre-phenix-apps/blob/92c1e8c5fd48b5da2c333aad26d13803d7e25e9d/src/go/cmd/phenix-app-mirror/types.go#L56
		}

		for _, vmIface := range vm.Networks {
			vmIface = vlanAlias(vmIface)

			if slices.Contains(vlanIgnoreList, strings.ToUpper(vmIface)) {
				continue
			}

			// If we got a new interface create the node
			if _, ok := interfaces[vmIface]; !ok {
				interfaces[vmIface] = ifaceCount

				ifaceNode := Node{ //nolint:exhaustruct // partial initialization
					ID:     ifaceCount,
					Label:  vmIface,
					Image:  "switch",
					Tags:   vm.Tags,
					Status: "ignore",
					IPs:    []string{},
				}

				network.Nodes = append(network.Nodes, ifaceNode)
				ifaceCount++
			}

			// If already exists get interface's id and connect the node
			id := interfaces[vmIface]

			// create and edge for the node and interface
			edge := Edge{
				ID:     edgeCount,
				Source: vm.ID,
				Target: id,
				Length: defaultEdgeLength,
			}

			network.Edges = append(network.Edges, edge)
			edgeCount++
		}
	}

	return network, err
}

// vmIPs are the addresses of vm that minimega or the topology gives: not
// empty and not the "n/a" of an interface that has none.
func vmIPs(vm mm.VM) []string {
	ips := make([]string, 0, len(vm.IPv4))

	for _, ip := range vm.IPv4 {
		if ip != "" && ip != "n/a" {
			ips = append(ips, ip)
		}
	}

	return ips
}

// vlanAlias is the VLAN alias of a minimega network name, without the
// " (id)" that minimega adds.
func vlanAlias(network string) string {
	if match := vlanAliasRegex.FindStringSubmatch(network); match != nil {
		return match[1]
	}

	return network
}

// GetFlowsFor returns the experiment's SoH flow names and matrix from an
// experiment the caller already read from the store.
func GetFlowsFor(exp *types.Experiment) ([]string, [][]int, error) {
	if exp.Status == nil {
		return nil, nil, nil
	}

	soh, ok := exp.Status.AppStatus()["soh"]
	if !ok {
		return nil, nil, nil
	}

	status, ok := soh.(map[string]any)
	if !ok {
		return nil, nil, errors.New("invalid format for SoH app status")
	}

	capture, ok := status["packetCapture"]
	if !ok {
		return nil, nil, nil
	}

	packets := struct { //nolint:exhaustruct // partial initialization
		Hosts []string
		Flows [][]int
	}{}

	if err := mapstructure.Decode(capture, &packets); err != nil { //nolint:musttag // struct is used for decoding
		return nil, nil, errors.New("invalid format for SoH packet capture status")
	}

	return packets.Hosts, packets.Flows, nil
}
