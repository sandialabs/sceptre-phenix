package app

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/mitchellh/mapstructure"

	"phenix/types"
)

const (
	// AutotunnelAnnotation is the node annotation that lists the port forwards phenix keeps open to a VM while its
	// experiment runs.
	AutotunnelAnnotation = "phenix/startup-autotunnel"

	// AutotunnelUser owns the port forwards of AutotunnelAnnotation.
	AutotunnelUser = "bot"

	autotunnelDefaultHost = "127.0.0.1"
	autotunnelVNC         = "VNC"
	maxPort               = 65535
	maxPortDigits         = 5
)

// ErrInvalidAutotunnel is the cause of an AutotunnelError.
var ErrInvalidAutotunnel = errors.New("invalid phenix/startup-autotunnel annotation")

// AutotunnelError is a phenix/startup-autotunnel annotation, or one entry of it, that phenix cannot use.
type AutotunnelError struct {
	Experiment string
	VM         string
	// the entry, or the whole annotation when it is not a list of text
	Value  any
	Reason string
}

// Error names the VM, the value and the reason.
func (e AutotunnelError) Error() string {
	return fmt.Sprintf("%s of VM %s in experiment %s: %v: %s", ErrInvalidAutotunnel, e.VM, e.Experiment, e.Value, e.Reason)
}

// Unwrap gives ErrInvalidAutotunnel.
func (e AutotunnelError) Unwrap() error {
	return ErrInvalidAutotunnel
}

// Autotunnels returns the port forwards that the phenix/startup-autotunnel annotations of the experiment's VMs ask
// for, in topology order, and an AutotunnelError for each annotation or entry that phenix cannot use. An entry is
// "<sport>", "<sport>:<dport>" or "<sport>:<dhost>:<dport>"; dport is a port number or VNC (in any letter case), and
// dhost is 127.0.0.1 when the entry does not set it or leaves it empty. A port can have leading zeros.
func Autotunnels(exp *types.Experiment) ([]CreateTunnel, []AutotunnelError) {
	if exp == nil || exp.Spec == nil || exp.Spec.Topology() == nil {
		return nil, nil
	}

	var (
		tunnels  []CreateTunnel
		problems []AutotunnelError
	)

	for _, node := range exp.Spec.Topology().Nodes() {
		if node.External() || node.General() == nil {
			continue
		}

		annotation, ok := node.GetAnnotation(AutotunnelAnnotation)
		if !ok {
			continue
		}

		vm := node.General().Hostname()

		var entries []string

		if err := mapstructure.Decode(annotation, &entries); err != nil {
			problems = append(problems, AutotunnelError{
				Experiment: exp.Metadata.Name, VM: vm, Value: annotation, Reason: "it is not a list of port forwards",
			})

			continue
		}

		for _, entry := range entries {
			tunnel, reason := parseAutotunnel(entry)
			if reason != "" {
				problems = append(problems, AutotunnelError{Experiment: exp.Metadata.Name, VM: vm, Value: entry, Reason: reason})

				continue
			}

			tunnel.Experiment, tunnel.VM = exp.Metadata.Name, vm
			tunnels = append(tunnels, tunnel)
		}
	}

	return tunnels, problems
}

// parseAutotunnel parses one entry of the annotation, or returns why it is not valid.
func parseAutotunnel(entry string) (CreateTunnel, string) {
	tunnel := CreateTunnel{User: AutotunnelUser, Dhost: autotunnelDefaultHost, Auto: true} //nolint:exhaustruct // the caller names the VM

	tokens := strings.Split(entry, ":")

	switch len(tokens) {
	case tunnelConfigPartsPortOnly:
		tunnel.Sport, tunnel.Dport = tokens[0], tokens[0]
	case tunnelConfigPartsPortHost:
		tunnel.Sport, tunnel.Dport = tokens[0], tokens[1]
	case tunnelConfigPartsPortHostDest:
		tunnel.Sport, tunnel.Dhost, tunnel.Dport = tokens[0], tokens[1], tokens[2]
	default:
		return tunnel, "it is not <sport>, <sport>:<dport> or <sport>:<dhost>:<dport>"
	}

	sport, ok := portNumber(tunnel.Sport)
	if !ok {
		return tunnel, fmt.Sprintf("the source port %q is not a port number", tunnel.Sport)
	}

	tunnel.Sport = sport

	if strings.TrimSpace(tunnel.Dhost) == "" {
		tunnel.Dhost = autotunnelDefaultHost
	}

	if strings.EqualFold(tunnel.Dport, autotunnelVNC) {
		tunnel.Dport = autotunnelVNC
	} else if dport, ok := portNumber(tunnel.Dport); ok {
		tunnel.Dport = dport
	} else {
		return tunnel, fmt.Sprintf("the destination port %q is not a port number or VNC", tunnel.Dport)
	}

	return tunnel, ""
}

// portNumber gives s without leading zeros when it is a TCP port number, 1 to 65535, of 1 to 5 digits.
func portNumber(s string) (string, bool) {
	if len(s) == 0 || len(s) > maxPortDigits || strings.Trim(s, "0123456789") != "" {
		return "", false
	}

	port, err := strconv.Atoi(s)
	if err != nil || port < 1 || port > maxPort {
		return "", false
	}

	return strconv.Itoa(port), true
}
