package forwardtypes

import "fmt"

// The status of a port forward.
const (
	// StatusActive is a forward whose tunnel is open.
	StatusActive = "active"
	// StatusWaiting is a forward that waits for its VM or the VM's miniccc client before phenix opens its tunnel.
	StatusWaiting = "waiting"
	// StatusRetrying is a forward whose tunnel phenix failed to open, and tries to open again.
	StatusRetrying = "retrying"
)

type Listener struct {
	Exp string `json:"exp"`
	VM  string `json:"vm"`

	SrcPort int    `json:"srcPort"`
	DstHost string `json:"dstHost"`
	DstPort int    `json:"dstPort"`
	Owner   string `json:"owner"`

	// one of StatusActive, StatusWaiting and StatusRetrying
	Status string `json:"status"`
	// the forward is one of the VM's phenix/startup-autotunnel annotation
	Auto bool `json:"auto"`
	// why the last try to open the tunnel failed
	Error string `json:"error,omitempty"`

	ClusterHost string `json:"-"`
	ClusterPort int    `json:"-"`

	QEMU bool `json:"-"`
}

func (l Listener) ToKey() string {
	return fmt.Sprintf("%s:%s:%s:%d:%s", l.Exp, l.VM, l.DstHost, l.DstPort, l.Owner)
}

func (l Listener) ClusterEndpoint() string {
	return fmt.Sprintf("%s:%d", l.ClusterHost, l.ClusterPort)
}

func (l Listener) WebSocketURL(endpoint string) string {
	return fmt.Sprintf(
		"%s/api/v1/experiments/%s/vms/%s/forwards/%s/%d/ws",
		endpoint,
		l.Exp,
		l.VM,
		l.DstHost,
		l.DstPort,
	)
}
