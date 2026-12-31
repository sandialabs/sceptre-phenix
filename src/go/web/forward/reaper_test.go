package forward

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/gorilla/mux"
	"golang.org/x/net/websocket"
	"pgregory.net/rapid"

	"phenix/store"
	"phenix/store/storetest"
	v1 "phenix/types/version/v1"
	"phenix/util/mm"
	"phenix/util/polltest"
	"phenix/web/broker"
	bt "phenix/web/broker/brokertypes"
	ft "phenix/web/forward/forwardtypes"
	"phenix/web/middleware"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// tunnelsMM is a minimega that lists the same tunnels for every VM and counts
// the listings. Any other method call panics on the embedded nil interface.
type tunnelsMM struct {
	mm.MM

	tunnels  []map[string]string
	calls    atomic.Int32 // the reaper lists the tunnels of several VMs at once
	vncReads atomic.Int32
}

func (m *tunnelsMM) GetTunnels(...mm.Option) []map[string]string {
	m.calls.Add(1)

	return m.tunnels
}

func (m *tunnelsMM) ListTunnels(...mm.Option) ([]map[string]string, error) {
	m.calls.Add(1)

	return m.tunnels, nil
}

// GetVNCInfo gives no endpoint, as the VNC forwards of the tests have none.
func (m *tunnelsMM) GetVNCInfo(...mm.Option) (mm.VNCInfo, error) {
	m.vncReads.Add(1)

	return mm.VNCInfo{}, nil
}

// GetVMStates gives every VM of the tests as running.
func (*tunnelsMM) GetVMStates(...mm.Option) (map[string]string, error) {
	return map[string]string{"a": "RUNNING", "b": "RUNNING", "c": "RUNNING", "vm": "RUNNING"}, nil
}

// useForwards installs a store in which the named experiments are running, a
// minimega listing the given tunnels, and the given forwards.
func useForwards(t *testing.T, running []string, tunnels []map[string]string, forwarded ...ft.Listener) *tunnelsMM {
	t.Helper()

	storetest.Use(t)

	for _, name := range running {
		c, _ := store.NewConfig("experiment/" + name)
		c.Spec = map[string]any{"experimentName": name}
		c.Status = map[string]any{"startTime": "2026-01-01T00:00:00Z"}

		if err := store.Create(c); err != nil {
			t.Fatalf("store.Create(experiment/%s) = %v", name, err)
		}
	}

	fake := &tunnelsMM{tunnels: tunnels}

	originalMM := mm.DefaultMM
	mm.DefaultMM = fake //nolint:reassign // install test double

	forwardsMu.Lock()
	saved, savedPending, savedRestores, savedWorks := forwards, pending, restores, works
	forwards, pending = make(map[string]ft.Listener), make(map[string]string)
	restores, works = make(map[string]*restore), make(map[string]*work)

	for _, l := range forwarded {
		forwards[l.ToKey()] = l
	}

	forwardsMu.Unlock()

	t.Cleanup(func() {
		mm.DefaultMM = originalMM //nolint:reassign // restore test double

		forwardsMu.Lock()
		for _, w := range works {
			w.cancel()
		}

		forwards, pending, restores, works = saved, savedPending, savedRestores, savedWorks
		forwardsMu.Unlock()
	})

	return fake
}

// listForwards asks GET /experiments/{exp}/vms/{name}/forwards for the VM's
// forwards, as a user who may list them, and returns their keys.
func listForwards(t *testing.T, exp, vm string) []string {
	t.Helper()

	router := mux.NewRouter()
	router.Handle("/experiments/{exp}/vms/{name}/forwards", weberror.ErrorHandler(GetPortForwards))

	role := rbac.Role{Spec: &v1.RoleSpec{Policies: []*v1.PolicySpec{
		{Resources: []string{"vms/forwards"}, ResourceNames: []string{"*/*"}, Verbs: []string{"list"}},
	}}}

	req := httptest.NewRequest(http.MethodGet, "/experiments/"+exp+"/vms/"+vm+"/forwards", nil)
	ctx := context.WithValue(req.Context(), middleware.ContextKeyRole, role)
	ctx = context.WithValue(ctx, middleware.ContextKeyUser, "u")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req.WithContext(ctx))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s, want 200", req.URL.Path, rec.Code, rec.Body)
	}

	var body struct {
		Listeners []ft.Listener `json:"listeners"`
	}

	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding GET %s: %v", req.URL.Path, err)
	}

	keys := make([]string, len(body.Listeners))
	for i, l := range body.Listeners {
		keys[i] = l.ToKey()
	}

	slices.Sort(keys)

	return keys
}

// Listing a VM's forwards gives each, whatever its status, without asking minimega: the reconciler keeps the
// statuses current.
//
//nolint:paralleltest // replaces the store, minimega and the forwards
func TestListingForwardsGivesEachStatus(t *testing.T) {
	var (
		active  = ft.Listener{Exp: "exp", VM: "a", DstHost: "127.0.0.1", DstPort: 22, Owner: "u", Status: ft.StatusActive}
		waiting = ft.Listener{
			Exp: "exp", VM: "a", DstHost: "127.0.0.1", DstPort: 80, Owner: "bot", Status: ft.StatusWaiting, Auto: true,
		}
		retrying = ft.Listener{
			Exp: "exp", VM: "a", DstHost: "10.0.0.1", DstPort: 443, Owner: "u", Status: ft.StatusRetrying, Error: "bind failed",
		}
	)

	fake := useForwards(t, []string{"exp"}, nil, active, waiting, retrying)

	router := mux.NewRouter()
	router.Handle("/experiments/{exp}/vms/{name}/forwards", weberror.ErrorHandler(GetPortForwards))

	role := rbac.Role{Spec: &v1.RoleSpec{Policies: []*v1.PolicySpec{
		{Resources: []string{"vms/forwards"}, ResourceNames: []string{"*/*"}, Verbs: []string{"list"}},
	}}}

	req := httptest.NewRequest(http.MethodGet, "/experiments/exp/vms/a/forwards", nil)
	ctx := context.WithValue(req.Context(), middleware.ContextKeyRole, role)
	ctx = context.WithValue(ctx, middleware.ContextKeyUser, "u")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req.WithContext(ctx))

	var body struct {
		Listeners []map[string]any `json:"listeners"`
	}

	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding GET /experiments/exp/vms/a/forwards: %v", err)
	}

	want := []map[string]any{
		{
			"exp": "exp", "vm": "a", "srcPort": 0.0, "dstHost": "10.0.0.1", "dstPort": 443.0, "owner": "u",
			"status": "retrying", "auto": false, "error": "bind failed",
		},
		{
			"exp": "exp", "vm": "a", "srcPort": 0.0, "dstHost": "127.0.0.1", "dstPort": 22.0, "owner": "u",
			"status": "active", "auto": false,
		},
		{
			"exp": "exp", "vm": "a", "srcPort": 0.0, "dstHost": "127.0.0.1", "dstPort": 80.0, "owner": "bot",
			"status": "waiting", "auto": true,
		},
	}

	if diff := cmp.Diff(want, body.Listeners); diff != "" {
		t.Errorf("GET /experiments/exp/vms/a/forwards mismatch (-want +got):\n%s", diff)
	}

	if n := fake.calls.Load(); n != 0 {
		t.Errorf("GET /experiments/exp/vms/a/forwards listed tunnels %d times, want 0", n)
	}
}

// A pass lists the tunnels once per running experiment's VM with tunnel forwards: none for a VM with only QEMU
// forwards, whose VNC endpoint it reads once, and none for a stopped experiment (listing would recreate its namespace).
// It changes no forward whose tunnel is open.
//
//nolint:paralleltest // replaces the store, minimega and the forwards
func TestReconcileAsksMinimegaOnlyWhenNeeded(t *testing.T) {
	tunnelTo := func(exp, vm string) ft.Listener {
		return ft.Listener{
			Exp: exp, VM: vm, DstHost: "127.0.0.1", DstPort: 22, Owner: "u", ClusterPort: 50001, Status: ft.StatusActive,
		}
	}

	var (
		open         = []map[string]string{{"dst": "127.0.0.1", "dst port": "22", "src port": "50001"}}
		qemuC        = ft.Listener{Exp: "exp", VM: "c", DstPort: 5900, Owner: "u", QEMU: true, Status: ft.StatusActive}
		othersQEMU   = ft.Listener{Exp: "exp", VM: "c", DstPort: 5900, Owner: "v", QEMU: true, Status: ft.StatusActive}
		allForwarded = []ft.Listener{
			tunnelTo("exp", "a"), tunnelTo("exp", "b"), qemuC, othersQEMU, tunnelTo("other", "a"), tunnelTo("stopped", "a"),
		}
	)

	fake := useForwards(t, []string{"exp", "other"}, open, allForwarded...)

	reconcile(t.Context())

	// exp/a, exp/b and other/a
	if n := fake.calls.Load(); n != 3 {
		t.Errorf("reconcile() listed tunnels %d times, want 3", n)
	}

	// exp/c
	if n := fake.vncReads.Load(); n != 1 {
		t.Errorf("reconcile() read VNC endpoints %d times, want 1", n)
	}

	byKey := cmpopts.SortSlices(func(a, b ft.Listener) bool { return a.ToKey() < b.ToKey() })
	if diff := cmp.Diff(allForwarded, heldForwards(), byKey); diff != "" {
		t.Errorf("reconcile() with every tunnel open changed the forwards (-want +got):\n%s", diff)
	}
}

// A VM's forwards are its own, not those of a VM whose name starts with its
// name.
//
//nolint:paralleltest // replaces the store, minimega and the forwards
func TestListingForwardsOfOneVM(t *testing.T) {
	forward := func(vm string) ft.Listener {
		return ft.Listener{Exp: "exp", VM: vm, DstHost: "127.0.0.1", DstPort: 5900, Owner: "u", QEMU: true}
	}

	useForwards(t, []string{"exp"}, nil, forward("a"), forward("ab"))

	if diff := cmp.Diff([]string{forward("a").ToKey()}, listForwards(t, "exp", "a")); diff != "" {
		t.Errorf("GET /experiments/exp/vms/a/forwards mismatch (-want +got):\n%s", diff)
	}
}

func genReaperListener() *rapid.Generator[ft.Listener] {
	return rapid.Custom(func(t *rapid.T) ft.Listener {
		return ft.Listener{
			Exp:         "exp",
			VM:          "a",
			DstHost:     rapid.SampledFrom([]string{"", "router.local", "Router.Local", "10.0.0.1"}).Draw(t, "dst"),
			DstPort:     rapid.SampledFrom([]int{0, 22, 80}).Draw(t, "dst port"),
			ClusterPort: rapid.SampledFrom([]int{0, 50001, 50002}).Draw(t, "cluster port"),
			QEMU:        rapid.Bool().Draw(t, "qemu"),
		}
	})
}

func genReaperTunnels() *rapid.Generator[[]map[string]string] {
	row := rapid.Custom(func(t *rapid.T) map[string]string {
		return map[string]string{
			"vm":       "a",
			"dst":      rapid.SampledFrom([]string{"ROUTER.LOCAL", "router.local", "10.0.0.1", "other"}).Draw(t, "dst"),
			"dst port": rapid.SampledFrom([]string{"22", "80", "8080"}).Draw(t, "dst port"),
			"src port": rapid.SampledFrom([]string{"50001", "50002", "50003"}).Draw(t, "src port"),
		}
	})

	return rapid.SliceOfN(row, 0, 4)
}

// A tunnel is found in any listing order, with more listed or fewer parts set,
// and when its own tunnel is listed; a QEMU forward needs none.
func TestForwardExistsProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		l, tunnels := genReaperListener().Draw(t, "listener"), genReaperTunnels().Draw(t, "tunnels")
		exists := forwardExists(l, tunnels)

		switch {
		case l.QEMU && !exists:
			t.Fatalf("forwardExists(%+v, %v) = false, want true for a QEMU forward", l, tunnels)
		case !l.QEMU && len(tunnels) == 0 && exists:
			t.Fatalf("forwardExists(%+v, no tunnels) = true, want false", l)
		}

		if got := forwardExists(l, rapid.Permutation(tunnels).Draw(t, "shuffled")); got != exists {
			t.Fatalf("forwardExists(%+v, shuffled %v) = %t, want %t", l, tunnels, got, exists)
		}

		more := append(slices.Clone(tunnels), genReaperTunnels().Draw(t, "more")...)
		if exists && !forwardExists(l, more) {
			t.Fatalf("forwardExists(%+v, %v) = false, want true as for its first %d tunnels", l, more, len(tunnels))
		}

		looser := l
		looser.DstHost = rapid.SampledFrom([]string{l.DstHost, ""}).Draw(t, "looser dst")
		looser.DstPort = rapid.SampledFrom([]int{l.DstPort, 0}).Draw(t, "looser dst port")
		looser.ClusterPort = rapid.SampledFrom([]int{l.ClusterPort, 0}).Draw(t, "looser cluster port")

		if exists && !forwardExists(looser, tunnels) {
			t.Fatalf("forwardExists(%+v, %v) = false, want true as for %+v", looser, tunnels, l)
		}

		own := map[string]string{
			"vm": l.VM, "dst": strings.ToUpper(l.DstHost), "dst port": strconv.Itoa(l.DstPort), "src port": strconv.Itoa(l.ClusterPort),
		}

		if listed := append(slices.Clone(tunnels), own); !forwardExists(l, listed) {
			t.Fatalf("forwardExists(%+v, %v) = false, want true with its own tunnel listed", l, listed)
		}
	})
}

// reaperQueued returns how many broadcasts wait for the broker, which no test
// in this package starts.
func reaperQueued() int {
	return broker.CurrentStats().Queued
}

// announceDeleted broadcasts one delete for each forward.
//
//nolint:paralleltest // counts the broker's shared queue
func TestAnnounceDeletedBroadcastsEachForward(t *testing.T) {
	for name, tc := range map[string]struct {
		forwards []ft.Listener
		want     int
	}{
		"none": {want: 0},
		"two": {
			forwards: []ft.Listener{{Exp: "exp", VM: "a", DstPort: 22}, {Exp: "exp", VM: "b", DstPort: 80}},
			want:     2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			before := reaperQueued()

			announceDeleted(tc.forwards)

			if got := reaperQueued() - before; got != tc.want {
				t.Errorf("announceDeleted(%d forwards) queued %d broadcasts, want %d", len(tc.forwards), got, tc.want)
			}
		})
	}
}

// reaperChangingMM lists no tunnels, and while it does replaces the forward
// with key with changed, as a user recreating it would. It opens and closes
// tunnels without a word, counting the closes.
type reaperChangingMM struct {
	tunnelsMM

	key     string
	changed ft.Listener
	closes  atomic.Int32
}

func (*reaperChangingMM) GetVMHost(...mm.Option) (string, error) { return "node1", nil }

func (*reaperChangingMM) CreateTunnel(...mm.Option) error { return nil }

func (m *reaperChangingMM) CloseTunnel(...mm.Option) error {
	m.closes.Add(1)

	return nil
}

func (m *reaperChangingMM) ListTunnels(...mm.Option) ([]map[string]string, error) {
	forwardsMu.Lock()
	forwards[m.key] = m.changed
	forwardsMu.Unlock()

	return nil, nil
}

// A pass leaves a forward that changed while minimega was asked about it, announces nothing, and closes the tunnel it
// opened for the forward that is gone.
//
//nolint:paralleltest // replaces the store, minimega and the forwards, and counts the broker's queue
func TestReconcileKeepsAForwardChangedMeanwhile(t *testing.T) {
	closed := ft.Listener{
		Exp: "exp", VM: "a", DstHost: "127.0.0.1", DstPort: 22, Owner: "u", ClusterPort: 50001, Status: ft.StatusActive,
	}
	changed := closed
	changed.ClusterPort = 50002

	useForwards(t, []string{"exp"}, nil, closed)

	fake := &reaperChangingMM{key: closed.ToKey(), changed: changed}
	mm.DefaultMM = fake //nolint:reassign // install test double; useForwards restores minimega

	before := reaperQueued()

	reconcile(t.Context())

	if got := reaperQueued() - before; got != 0 {
		t.Errorf("reconcile() announced %d changes, want 0", got)
	}

	if diff := cmp.Diff([]ft.Listener{changed}, heldForwards()); diff != "" {
		t.Errorf("reconcile() forwards mismatch (-want +got):\n%s", diff)
	}

	if n := fake.closes.Load(); n != 1 {
		t.Errorf("reconcile() closed %d tunnels, want the 1 it opened for the replaced forward", n)
	}
}

// reaperKeys returns the keys of the forwards held, sorted.
func reaperKeys() []string {
	forwardsMu.Lock()
	defer forwardsMu.Unlock()

	keys := make([]string, 0, len(forwards))
	for key := range forwards {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	return keys
}

// removeLocked forgets only the given forward, with how its retries go.
//
//nolint:paralleltest // replaces the forwards
func TestRemoveLockedForgetsOneForward(t *testing.T) {
	a := ft.Listener{Exp: "exp", VM: "a", DstPort: 22}
	b := ft.Listener{Exp: "exp", VM: "b", DstPort: 22}

	useForwards(t, nil, nil, a, b)

	forwardsMu.Lock()

	restores[a.ToKey()], restores[b.ToKey()] = &restore{failures: 3}, &restore{failures: 1}

	removeLocked(a)
	removeLocked(ft.Listener{Exp: "exp", VM: "c", DstPort: 22})

	retried := slices.Sorted(maps.Keys(restores))

	forwardsMu.Unlock()

	if diff := cmp.Diff([]string{b.ToKey()}, reaperKeys()); diff != "" {
		t.Errorf("removeLocked(a) forwards left mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string{b.ToKey()}, retried); diff != "" {
		t.Errorf("removeLocked(a) retries left mismatch (-want +got):\n%s", diff)
	}
}

// forwardVerbs is a role with the verbs on the forwards of every VM.
func forwardVerbs(verbs ...string) rbac.Role {
	return rbac.Role{Spec: &v1.RoleSpec{Policies: []*v1.PolicySpec{
		{Resources: []string{"vms/forwards"}, ResourceNames: []string{"*/*"}, Verbs: verbs},
	}}}
}

// forwardMessages runs the broker with a websocket client of the role while send runs, and returns the port forward
// messages the client gets, as "<action> <VM> <result>".
func forwardMessages(t *testing.T, role rbac.Role, send func()) []string {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})

	go func() {
		defer close(stopped)

		broker.Start(ctx)
	}()

	defer func() {
		cancel()
		<-stopped
	}()

	// earlier tests leave broadcasts in the queue
	polltest.Until(t, "the broker sending the queued broadcasts", func() bool { return reaperQueued() == 0 })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		broker.ServeWS(w, r.WithContext(context.WithValue(r.Context(), middleware.ContextKeyRole, role)))
	}))
	defer server.Close()

	hasClient := func() bool { return broker.CurrentStats().Clients > 0 }

	ws, err := websocket.Dial("ws"+strings.TrimPrefix(server.URL, "http"), "", server.URL)
	if err != nil {
		t.Fatalf("dialing the broker: %v", err)
	}

	defer func() {
		ws.Close()
		polltest.Until(t, "the broker forgetting the client", func() bool { return !hasClient() })
	}()

	polltest.Until(t, "the broker having the client", hasClient)

	send()
	broker.Broadcast(nil, bt.NewResource("end", "", ""), nil) // every client gets it, after the messages of send

	var got []string

	polltest.Within(t, "the client getting its messages", func() {
		for dec := json.NewDecoder(ws); ; {
			var msg bt.Publish

			if err := dec.Decode(&msg); err != nil {
				t.Errorf("reading a broker message: %v", err)

				return
			}

			switch msg.Resource.Type {
			case "end":
				return
			case "experiment/vm/forward":
				got = append(got, strings.Join([]string{msg.Resource.Action, msg.Resource.Name, string(msg.Result)}, " "))
			}
		}
	})

	return got
}

// The messages of a new, a changed and a removed forward go to the clients that can list the VM's forwards, and to no
// one else. They tell nothing that the list leaves out: the forward as the list gives it, and its key.
//
//nolint:paralleltest // runs the broker
func TestForwardMessagesGoToTheRolesThatList(t *testing.T) {
	l := ft.Listener{
		Exp: "exp", VM: "a", SrcPort: 2222, DstHost: "127.0.0.1", DstPort: 22, Owner: "u", ClusterHost: "node1",
		ClusterPort: 50001, Status: ft.StatusRetrying, Error: "vm busy",
	}

	send := func() {
		announce("create", []ft.Listener{l})
		announce("update", []ft.Listener{l})
		announceDeleted([]ft.Listener{l})
	}

	const listed = `{"exp":"exp","vm":"a","srcPort":2222,"dstHost":"127.0.0.1","dstPort":22,"owner":"u",` +
		`"status":"retrying","auto":false,"error":"vm busy"}`

	for name, tc := range map[string]struct {
		role rbac.Role
		want []string
	}{
		"list": {
			role: forwardVerbs("list"),
			want: []string{"create exp/a " + listed, "update exp/a " + listed, `delete exp/a {"key":"exp:a:127.0.0.1:22:u"}`},
		},
		"every verb but list": {role: forwardVerbs("get", "create", "update", "delete")},
	} {
		t.Run(name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, forwardMessages(t, tc.role, send)); diff != "" {
				t.Errorf("messages to a role with %s mismatch (-want +got):\n%s", name, diff)
			}
		})
	}
}
