package forward

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"phenix/util/plog"
	"phenix/web/broker"
	bt "phenix/web/broker/brokertypes"
	ft "phenix/web/forward/forwardtypes"
)

// forwardExists reports whether the tunnel behind a forward is still open among the VM's tunnels, matching each part the
// forward sets case-insensitively, as minimega's filters do. The source port is the tunnel's own port on the cluster
// host, so another user's tunnel to the same destination does not count; a QEMU forward always counts as open.
func forwardExists(l ft.Listener, tunnels []map[string]string) bool {
	if l.QEMU {
		return true
	}

	for _, row := range tunnels {
		if l.DstHost != "" && !strings.EqualFold(row["dst"], l.DstHost) {
			continue
		}

		if l.DstPort != 0 && row["dst port"] != strconv.Itoa(l.DstPort) {
			continue
		}

		if l.ClusterPort != 0 && row["src port"] != strconv.Itoa(l.ClusterPort) {
			continue
		}

		return true
	}

	return false
}

// removeLocked forgets a forward and how restoring it goes. forwardsMu must be held.
func removeLocked(l ft.Listener) {
	delete(forwards, l.ToKey())
	delete(restores, l.ToKey())
}

// announceDeleted tells clients the forwards are gone. It broadcasts, so it is
// called after forwardsMu is released.
func announceDeleted(ls []ft.Listener) {
	announce("delete", ls)
}

// announce tells clients about each forward with an experiment/vm/forward message of the action: create, update or
// delete. A delete carries the forward's key, the others the forward. Each goes to the roles that can list the VM's
// forwards, as it has nothing that GetPortForwards leaves out. It broadcasts, so it is called after forwardsMu is
// released.
func announce(action string, ls []ft.Listener) {
	for _, l := range ls {
		var data any = l
		if action == "delete" {
			data = map[string]any{"key": l.ToKey()}
		}

		body, err := json.Marshal(data)
		if err != nil {
			plog.Error(plog.TypeSystem, "encoding a port forward message", "exp", l.Exp, "vm", l.VM, "err", err)

			continue
		}

		broker.Broadcast(
			bt.NewRequestPolicy("vms/forwards", "list", fmt.Sprintf("%s/%s", l.Exp, l.VM)),
			bt.NewResource("experiment/vm/forward", fmt.Sprintf("%s/%s", l.Exp, l.VM), action),
			body,
		)
	}
}
