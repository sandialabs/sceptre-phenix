package soh

import "fmt"

// mergeScoped returns the results of each host after a run that checked only
// the hosts of scope, from the results stored before it (previous) and the
// results of the run (fresh). A reachability result belongs to its source
// host, the host of its metadata: on each host, the results of a source in
// scope come from fresh and the others from previous. Every other result of a
// host in scope comes from fresh, and of another host from previous. A host
// left with no result is left out.
//
// The run did not know every address of a host of noAddress. A previous
// reachability result to such a host, or to no address, stays, unless fresh has
// a result of the same check.
func mergeScoped(previous, fresh map[string]HostState, scope, noAddress map[string]struct{}) map[string]HostState {
	merged := make(map[string]HostState, len(previous)+len(fresh))

	scoped := func(st State) bool {
		source, _ := st.Metadata[hostKey].(string)
		_, ok := scope[source]

		return ok
	}

	hosts := make(map[string]struct{}, len(previous)+len(fresh))
	for host := range previous {
		hosts[host] = struct{}{}
	}

	tested := make(map[string]struct{})

	for host, state := range fresh {
		hosts[host] = struct{}{}

		for _, st := range state.Reachability {
			tested[reachabilityKey(st)] = struct{}{}
		}
	}

	untested := func(st State) bool {
		target, _ := st.Metadata[targetKey].(string)
		_, missing := noAddress[target]
		_, ok := tested[reachabilityKey(st)]

		return (missing || (target == "" && len(noAddress) > 0)) && !ok
	}

	for host := range hosts {
		var h HostState

		if _, ok := scope[host]; ok {
			h = fresh[host]
		} else {
			h = previous[host]
		}

		var reach []State

		for _, st := range previous[host].Reachability {
			if !scoped(st) || untested(st) {
				reach = append(reach, st)
			}
		}

		for _, st := range fresh[host].Reachability {
			if scoped(st) {
				reach = append(reach, st)
			}
		}

		h.Hostname, h.Reachability = host, reach

		if h.CPULoad == "" && len(h.AllStates()) == 0 {
			continue
		}

		merged[host] = h
	}

	return merged
}

// reachabilityKey identifies the check of a reachability result: its source,
// address, protocol and port.
func reachabilityKey(st State) string {
	return fmt.Sprintf("%v %v %v %v", st.Metadata[hostKey], st.Metadata["ip"], st.Metadata[protoKey], st.Metadata["port"])
}
