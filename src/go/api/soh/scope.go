package soh

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"phenix/types"
	ifaces "phenix/types/interfaces"
)

var (
	// ErrBadVMName is wrapped by the error of ValidateScope for an empty list
	// of VMs or a VM name that minimega would expand.
	ErrBadVMName = errors.New("VM name is not valid")

	// ErrUnknownVM is wrapped by the error of ValidateScope for a VM that is
	// not a node of the experiment's topology.
	ErrUnknownVM = errors.New("VM is not in the experiment")

	// ErrVMNotChecked is wrapped by the error of ValidateScope for a VM that
	// the soh app does not check.
	ErrVMNotChecked = errors.New("the soh app does not check the VM")

	// ErrFirstRunPending is wrapped by the error of ValidateScope for an
	// experiment whose checks have not run for every VM yet.
	ErrFirstRunPending = errors.New("run the State of Health checks of the whole experiment first")
)

// The reasons that the soh app does not check a VM, as HostConfig.SkipReason
// and the error of ValidateScope give them.
const (
	skipExternal   = "external node"
	skipDoNotBoot  = "do not boot"
	skipListed     = "listed in skipHosts"
	skipNotInScene = "soh app not in scenario"
)

// scopeError is an error of ValidateScope: its own text, which wraps a
// sentinel error.
type scopeError struct {
	msg string
	err error
}

func (e scopeError) Error() string { return e.msg }

func (e scopeError) Unwrap() error { return e.err }

// ScopeHosts returns the VM names of the `hosts` run metadata, given as a
// string or a slice of strings with names separated by commas: sorted, with
// no duplicates and no empty names.
func ScopeHosts(val any) []string {
	hosts := metadataStrings(val)

	slices.Sort(hosts)

	return slices.Compact(hosts)
}

// ValidateScope checks that the soh app can check only the VMs hosts of exp.
// Each VM must be a node of the topology, by its exact hostname, that the soh
// app checks: not external, not do not boot, not in skipHosts, and in an
// experiment whose scenario has the soh app. The experiment must also have had
// one run of the checks of every VM. The error wraps ErrBadVMName,
// ErrUnknownVM, ErrVMNotChecked or ErrFirstRunPending, or tells why the soh
// metadata cannot be read.
func ValidateScope(exp *types.Experiment, hosts []string) error {
	if len(hosts) == 0 {
		return scopeError{msg: "name one or more VMs", err: ErrBadVMName}
	}

	for _, host := range hosts {
		if host == "" || strings.Contains(host, "$") {
			return scopeError{msg: fmt.Sprintf("VM name %q is not valid", host), err: ErrBadVMName}
		}
	}

	nodes := topologyNodes(exp)

	for _, host := range hosts {
		if _, ok := nodes[host]; !ok {
			return scopeError{
				msg: fmt.Sprintf("VM %s is not in experiment %s", host, exp.Metadata.Name), err: ErrUnknownVM,
			}
		}
	}

	notChecked := func(host, reason string) error {
		return scopeError{msg: fmt.Sprintf("the soh app does not check VM %s: %s", host, reason), err: ErrVMNotChecked}
	}

	if !Configured(exp) {
		return notChecked(hosts[0], skipNotInScene)
	}

	s := newSOH()
	if err := s.decodeMetadata(exp); err != nil {
		return err
	}

	for _, host := range hosts {
		if reason := skipReason(nodes[host], s.md); reason != "" {
			return notChecked(host, reason)
		}
	}

	if !Initialized(exp) {
		return scopeError{msg: ErrFirstRunPending.Error(), err: ErrFirstRunPending}
	}

	return nil
}

// topologyNodes returns the nodes of the topology of exp by hostname.
func topologyNodes(exp *types.Experiment) map[string]ifaces.NodeSpec {
	nodes := make(map[string]ifaces.NodeSpec)

	if exp.Spec == nil || exp.Spec.Topology() == nil {
		return nodes
	}

	for _, node := range exp.Spec.Topology().Nodes() {
		nodes[node.General().Hostname()] = node
	}

	return nodes
}

// skipReason tells why the soh app with the metadata md does not check node,
// or is "" when it checks it.
func skipReason(node ifaces.NodeSpec, md sohMetadata) string {
	switch {
	case node.External():
		return skipExternal
	case doNotBoot(node):
		return skipDoNotBoot
	case skip(node, md.SkipHosts):
		return skipListed
	default:
		return ""
	}
}

// doNotBoot tells if node is set to not boot.
func doNotBoot(node ifaces.NodeSpec) bool {
	dnb := node.General().DoNotBoot()

	return dnb != nil && *dnb
}

// inScope tells if the run checks host: every host when the run has no scope.
func (s *SOH) inScope(host string) bool {
	if s.scope == nil {
		return true
	}

	_, ok := s.scope[host]

	return ok
}
