package forward

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/mux"
	"golang.org/x/net/websocket"

	"phenix/api/experiment"
	"phenix/api/vm"
	"phenix/util/mm"
	"phenix/util/plog"
	"phenix/web/audit"
	ft "phenix/web/forward/forwardtypes"
	"phenix/web/lifecycle"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/util"
	"phenix/web/weberror"
)

const (
	forwardTickerInterval = 10 * time.Second
	forwardPortBase       = 50000
	forwardPortRange      = 15000
	// cluster ports a new tunnel tries before giving up.
	maxTunnelPortAttempts = 20
	// in minimega's error for a cluster port that something else listens on.
	portInUse = "bind: address already in use"
)

// how long creating or deleting a forward gives minimega, as the web package
// gives a VM change.
var changeTimeout = 5 * time.Minute //nolint:gochecknoglobals // tests shorten it

// errUnknownForward is why a port forward's websocket cannot attach to it.
var errUnknownForward = errors.New("unknown forward")

// forwardsMu guards forwards, pending, restores and works, and only them:
// nothing that asks minimega or the store, or broadcasts, runs while it is held.
var (
	// every forward phenix keeps open, active or not, by key.
	forwards = make(map[string]ft.Listener) //nolint:gochecknoglobals // global state
	// keys of the forwards being created, by experiment; a stop drops them.
	pending = make(map[string]string) //nolint:gochecknoglobals // global state
	// how restoring each forward that is not active goes, by key.
	restores = make(map[string]*restore) //nolint:gochecknoglobals // global state
	// the running experiments the reconciler follows, by name.
	works      = make(map[string]*work) //nolint:gochecknoglobals // global state
	forwardsMu sync.Mutex               //nolint:gochecknoglobals // global lock
)

func init() { //nolint:gochecknoinits // hooks of other packages
	experiment.RegisterHook("stop", func(_, name string) {
		dropExperimentForwards(name)
	})

	experiment.RegisterHook("delete", func(_, name string) {
		dropExperimentForwards(name)
	})

	vm.RegisterLifecycleHook(vmChanged)
}

// dropExperimentForwards forgets a stopped experiment's forwards, and the ones
// being created for it, and stops the reconciler's work for it.
func dropExperimentForwards(exp string) {
	forwardsMu.Lock()
	gone := dropLocked(exp)
	forwardsMu.Unlock()

	announceDeleted(gone)
}

// createTunnel opens a minimega tunnel from a random free cluster port to the
// VM's destination, and returns the port. It tries maxTunnelPortAttempts ports
// before giving up.
func createTunnel(ctx context.Context, exp, vm, host string, dst int) (int, error) {
	var err error

	for range maxTunnelPortAttempts {
		port := forwardPortBase + rand.IntN(forwardPortRange) //nolint:gosec // G404 picks a port, not a secret

		err = mm.CreateTunnel(
			mm.NS(exp),
			mm.VMName(vm),
			mm.TunnelSourcePort(port),
			mm.TunnelDestinationPort(dst),
			mm.TunnelDestinationHost(host),
			mm.Context(ctx),
		)
		if err == nil {
			return port, nil
		}

		if !strings.Contains(err.Error(), portInUse) {
			return 0, fmt.Errorf("creating tunnel: %w", err)
		}
	}

	return 0, fmt.Errorf("creating tunnel: no free cluster port in %d tries: %w", maxTunnelPortAttempts, err)
}

// createPortForward creates the user's forward; once ctx is done, a minimega
// command not yet sent gives up (see mm.Context).
func createPortForward(ctx context.Context, exp, vm, src, host, dst, user string) error {
	var err error

	listener := ft.Listener{Exp: exp, VM: vm, Owner: user, Status: ft.StatusActive} //nolint:exhaustruct // partial initialization

	if host == "" {
		listener.DstHost = "127.0.0.1"
	} else {
		listener.DstHost = host
	}

	listener.SrcPort, err = strconv.Atoi(src)
	if err != nil {
		return fmt.Errorf("parsing source port %s for forward: %w", src, err)
	}

	switch strings.ToUpper(dst) {
	case "VNC":
		info, err := mm.GetVNCInfo(mm.NS(exp), mm.VMName(vm), mm.Context(ctx))
		if err != nil {
			return fmt.Errorf("getting VNC endpoint for vm %s in experiment %s: %w", vm, exp, err)
		}

		listener.ClusterHost = info.Host
		listener.ClusterPort = info.Port

		listener.DstPort = 5900

		listener.QEMU = true
	default:
		clusterHost, err := mm.GetVMHost(mm.NS(exp), mm.VMName(vm), mm.Context(ctx))
		if err != nil {
			return fmt.Errorf("vm %s not found for experiment %s: %w", vm, exp, err)
		}

		listener.ClusterHost = clusterHost

		listener.DstPort, err = strconv.Atoi(dst)
		if err != nil {
			return fmt.Errorf("parsing destination port %s for forward: %w", dst, err)
		}
	}

	// the key is reserved, so the tunnel is made without holding forwardsMu
	if !reserve(listener) {
		return fmt.Errorf("forward already exists for user %s", user)
	}

	if listener.ClusterPort == 0 {
		listener.ClusterPort, err = createTunnel(ctx, exp, vm, listener.DstHost, listener.DstPort)
		if err != nil {
			forwardsMu.Lock()
			delete(pending, listener.ToKey())
			forwardsMu.Unlock()

			return err
		}
	}

	// The experiment stopped meanwhile, taking the tunnel with its VMs.
	// Closing it here would recreate the experiment's minimega namespace.
	if !commit(listener) {
		return fmt.Errorf("creating forward: %w", experiment.ErrExperimentNotRunning)
	}

	announce("create", []ft.Listener{listener})

	return nil
}

// reserve claims a new forward's key while its tunnel is made. It reports
// false when the key is taken.
func reserve(l ft.Listener) bool {
	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	key := l.ToKey()

	_, exists := forwards[key]
	_, creating := pending[key]

	if exists || creating {
		return false
	}

	pending[key] = l.Exp

	return true
}

// commit adds a reserved forward. It reports false when its experiment's stop
// dropped the reservation.
func commit(l ft.Listener) bool {
	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	key := l.ToKey()

	if _, ok := pending[key]; !ok {
		return false
	}

	delete(pending, key)

	forwards[key] = l

	// the reconciler keeps the forward open from now on
	workLocked(l.Exp)

	return true
}

// GetPortForwards - GET /experiments/{exp}/vms/{name}/forwards.
func GetPortForwards(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "GetPortForwards")

	var (
		ctx     = r.Context()
		user, _ = ctx.Value(middleware.ContextKeyUser).(string)
		role    = ctx.Value(middleware.ContextKeyRole).(rbac.Role)

		vars = mux.Vars(r)
		exp  = vars["exp"]
		vm   = vars["name"]
	)

	if !role.Allowed("vms/forwards", "list", fmt.Sprintf("%s/%s", exp, vm)) {
		plog.Warn(
			plog.TypeSecurity,
			"listing port forwards not allowed",
			"user",
			user,
			"exp",
			exp,
			"vm",
			vm,
		)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	var listeners []ft.Listener

	forwardsMu.Lock()

	// by field, as a key prefix would also match a VM whose name extends this one's
	for _, l := range forwards {
		if l.Exp == exp && l.VM == vm {
			listeners = append(listeners, l)
		}
	}

	forwardsMu.Unlock()

	slices.SortFunc(listeners, func(a, b ft.Listener) int { return strings.Compare(a.ToKey(), b.ToKey()) })

	body, err := json.Marshal(util.WithRoot("listeners", listeners))
	if err != nil {
		return weberror.NewWebError(err, "encoding port forwards")
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)

	return nil
}

// CreatePortForward - POST /experiments/{exp}/vms/{name}/forwards?src=<int>&host=<ip>&dst=<int>.
func CreatePortForward(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "CreatePortForward")

	var (
		ctx     = r.Context()
		user, _ = ctx.Value(middleware.ContextKeyUser).(string)
		role    = ctx.Value(middleware.ContextKeyRole).(rbac.Role)

		vars = mux.Vars(r)
		exp  = vars["exp"]
		vm   = vars["name"]

		query = r.URL.Query()
		src   = query.Get("src")
		host  = query.Get("host")
		dst   = query.Get("dst")
	)

	if !role.Allowed("vms/forwards", "create", fmt.Sprintf("%s/%s", exp, vm)) {
		plog.Warn(
			plog.TypeSecurity,
			"creating port forwards not allowed",
			"user",
			user,
			"exp",
			exp,
			"vm",
			vm,
		)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	// an empty host is the default one (see createPortForward)
	if host != "" && ft.CheckHost(host) != nil {
		return weberror.New(http.StatusBadRequest, "host must be an IP address or a host name")
	}

	change, cancel := context.WithTimeout(ctx, changeTimeout)
	defer cancel()

	err := createPortForward(change, exp, vm, src, host, dst, user)
	if ended, endErr := changeEnded(r, change, err); ended {
		return endErr
	}

	if err != nil {
		plog.Error(
			plog.TypeSystem,
			"creating port forward",
			"exp",
			exp,
			"vm",
			vm,
			"src",
			src,
			"host",
			host,
			"dst",
			dst,
			"user",
			user,
			"err",
			err,
		)

		return weberror.New(http.StatusBadRequest, "unable to create tunnel to vm")
	}

	w.WriteHeader(http.StatusNoContent)

	return nil
}

// DeletePortForward - DELETE /experiments/{exp}/vms/{name}/forwards?host=<ip>&dst=<int>.
func DeletePortForward(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "DeletePortForward")

	var (
		ctx     = r.Context()
		user, _ = ctx.Value(middleware.ContextKeyUser).(string)
		role    = ctx.Value(middleware.ContextKeyRole).(rbac.Role)

		vars = mux.Vars(r)
		exp  = vars["exp"]
		vm   = vars["name"]

		query = r.URL.Query()
		host  = query.Get("host")
		dst   = query.Get("dst")
	)

	if !role.Allowed("vms/forwards", "delete", fmt.Sprintf("%s/%s", exp, vm)) {
		plog.Warn(
			plog.TypeSecurity,
			"deleting port forwards not allowed",
			"user",
			user,
			"exp",
			exp,
			"vm",
			vm,
		)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	if host == "" {
		host = "127.0.0.1"
	}

	if err := ft.CheckHost(host); err != nil {
		return weberror.New(http.StatusBadRequest, "host must be an IP address or a host name")
	}

	change, cancel := context.WithTimeout(ctx, changeTimeout)
	defer cancel()

	if _, err := mm.GetVMHost(mm.NS(exp), mm.VMName(vm), mm.Context(change)); err != nil {
		if ended, endErr := changeEnded(r, change, err); ended {
			return endErr
		}

		// a forward that waits for its VM has no tunnel to close
		if l, ok := takeIdleForward(exp, vm, host, dst, user); ok {
			announceDeleted([]ft.Listener{l})
			w.WriteHeader(http.StatusNoContent)

			return nil
		}

		return weberror.New(http.StatusNotFound, "vm not found")
	}

	remoteDst, err := strconv.Atoi(dst)
	if err != nil {
		plog.Error(plog.TypeSystem, "parsing destination port for forward", "port", dst, "err", err)

		return weberror.New(http.StatusBadRequest, "invalid destination port")
	}

	key := fmt.Sprintf("%s:%s:%s:%d:%s", exp, vm, host, remoteDst, user)

	l, status, refusal := takeForward(key, user)
	if status != 0 {
		return weberror.New(status, refusal)
	}

	// without a cluster port, the close would match every tunnel to the destination
	if !l.QEMU && l.ClusterPort != 0 {
		err := mm.CloseTunnel(
			mm.NS(exp),
			mm.VMName(vm),
			mm.TunnelSourcePort(l.ClusterPort),
			mm.TunnelDestinationPort(remoteDst),
			mm.TunnelDestinationHost(host),
			mm.Context(change),
		)
		if err != nil {
			restoreForward(l)

			if ended, endErr := changeEnded(r, change, err); ended {
				return endErr
			}

			plog.Error(plog.TypeSystem, "closing tunnel", "err", err)

			return weberror.New(http.StatusInternalServerError, "unable to close tunnel to vm")
		}
	}

	announceDeleted([]ft.Listener{l})

	w.WriteHeader(http.StatusNoContent)

	return nil
}

// takeForward removes the user's forward under key before its tunnel closes, so no one else uses or closes it. With
// no such forward of the user's, it returns the refusing status and message, else a zero status.
func takeForward(key, user string) (ft.Listener, int, string) {
	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	l, ok := forwards[key]
	if !ok {
		return l, http.StatusBadRequest, "forward not found (are you the owner?)"
	}

	// TODO: how would we go about allowing admins to close all port forwards?
	if l.Owner != user {
		return l, http.StatusForbidden, "forbidden"
	}

	removeLocked(l)

	return l, 0, ""
}

// takeIdleForward removes the user's forward to host and port dst of the VM when it is not active, so it has no
// tunnel, and reports whether it did.
func takeIdleForward(exp, vm, host, dst, user string) (ft.Listener, bool) {
	port, err := strconv.Atoi(dst)
	if err != nil {
		return ft.Listener{}, false
	}

	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	l, ok := forwards[fmt.Sprintf("%s:%s:%s:%d:%s", exp, vm, host, port, user)]
	if !ok || l.Owner != user || !idle(l) {
		return l, false
	}

	removeLocked(l)

	return l, true
}

// changeEnded reports whether err is the forward change giving up because change is done, and the error to answer:
// a 504 at the deadline, none to a client that left.
func changeEnded(r *http.Request, change context.Context, err error) (bool, error) {
	ended := change.Err()
	if err == nil || ended == nil || !errors.Is(err, ended) {
		return false, nil
	}

	uri := middleware.RedactURI(r.RequestURI)

	if r.Context().Err() != nil {
		plog.Debug(plog.TypeHTTP, "request canceled", "method", r.Method, "url", uri, "err", err)

		return true, nil //nolint:nilerr // nothing to answer a client that left
	}

	plog.Error(plog.TypeSystem, "minimega did not answer in time", "method", r.Method, "url", uri, "err", err)

	return true, weberror.New(http.StatusGatewayTimeout, "timed out waiting for minimega")
}

// restoreForward puts back a forward whose tunnel failed to close, unless its
// key was taken or its experiment stopped meanwhile.
func restoreForward(l ft.Listener) {
	running := experiment.Running(l.Exp)

	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	key := l.ToKey()

	_, exists := forwards[key]
	_, creating := pending[key]

	if running && !exists && !creating {
		forwards[key] = l

		workLocked(l.Exp)
	}
}

// GetPortForwardWebSocket - GET /experiments/{exp}/vms/{name}/forwards/{host}/{port}/ws.
func GetPortForwardWebSocket(w http.ResponseWriter, r *http.Request) error {
	plog.Debug(plog.TypeSystem, "HTTP handler called", "handler", "GetPortForwardWebSocket")

	var (
		ctx     = r.Context()
		user, _ = ctx.Value(middleware.ContextKeyUser).(string)
		role    = ctx.Value(middleware.ContextKeyRole).(rbac.Role)

		vars = mux.Vars(r)
		exp  = vars["exp"]
		vm   = vars["name"]
		host = vars["host"]
		port = vars["port"]
	)

	fields := audit.Fields{Experiment: exp, VM: vm, Extra: []any{"destination.address", host}}
	if p, err := strconv.Atoi(port); err == nil {
		fields.Extra = append(fields.Extra, "destination.port", p)
	}

	if !role.Allowed("vms/forwards", "get", fmt.Sprintf("%s/%s", exp, vm)) {
		audit.Denied(r, audit.PortForwardAttach, "accessing port forwards not allowed", fields)

		return weberror.New(http.StatusForbidden, "forbidden")
	}

	key := fmt.Sprintf("%s:%s:%s:%s:%s", exp, vm, host, port, user)

	forwardsMu.Lock()

	// Check to see if a forward exists that this user created.
	if listener, ok := forwards[key]; ok && !idle(listener) {
		forwardsMu.Unlock()

		serveForward(w, r, listener, fields)

		return nil
	}

	var matches []string

	// Check to see if a forward exists that anyone created: by field, as a
	// key prefix would also match a longer port, such as 2222 for 22.
	for key, l := range forwards {
		if l.Exp == exp && l.VM == vm && l.DstHost == host && strconv.Itoa(l.DstPort) == port && !idle(l) {
			matches = append(matches, key)
		}
	}

	if len(matches) == 0 {
		forwardsMu.Unlock()

		plog.Error(plog.TypeSystem, "listener not found for forward", "key", key)
		audit.Failure(r, audit.PortForwardAttach, "port forward attach failed", fields, errUnknownForward)

		return weberror.New(http.StatusBadRequest, "unknown forward")
	}

	var (
		rsrc  = rand.NewPCG(uint64(time.Now().Unix()), 1) //nolint:gosec // G115 the clock is after 1970
		rando = rand.New(rsrc)                            //nolint:gosec // G404 picks a forward, not a secret
	)

	// Use a random forward so the same one doesn't get overwhelmed.
	key = matches[rando.IntN(len(matches))]
	listener := forwards[key]

	forwardsMu.Unlock()

	serveForward(w, r, listener, fields)

	return nil
}

// idle reports whether the forward has no open tunnel to attach to.
func idle(l ft.Listener) bool {
	return l.Status == ft.StatusWaiting || l.Status == ft.StatusRetrying
}

// serveForward proxies the request's websocket to the forward's listener,
// auditing the attach once the websocket is open.
func serveForward(w http.ResponseWriter, r *http.Request, listener ft.Listener, fields audit.Fields) {
	if lifecycle.RefuseWhileStopping(w) {
		return
	}

	fields.Extra = append(fields.Extra, "phenix.forward.owner", listener.Owner)
	proxy := util.ConnectWSHandler(listener.ClusterEndpoint())

	websocket.Handler(func(ws *websocket.Conn) {
		defer lifecycle.TrackConn("port forward", ws)()

		audit.Success(r, audit.PortForwardAttach, "port forward attached", fields)
		proxy(ws)
	}).ServeHTTP(w, r)
}
