package soh

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/mitchellh/mapstructure"

	"phenix/app"
	"phenix/store"
	"phenix/types"
	v1 "phenix/types/version/v1"
	v2 "phenix/types/version/v2"
	"phenix/util/mm"
)

// scopeExperiment is an experiment with the VMs web and db, the external node
// ext, the node spare that does not boot and the VM old in skipHosts. The soh
// app is in its scenario when withSOH is set, and has run for every VM when
// initialized is set.
func scopeExperiment(withSOH, initialized bool) *types.Experiment {
	dnb, ext := true, true

	spare := sohNode("spare", "linux")
	spare.GeneralF.DoNotBootF = &dnb

	external := sohNode("ext", "linux")
	external.ExternalF = &ext

	scenario := &v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{{NameF: "other"}}}
	if withSOH {
		scenario.AppsF = append(scenario.AppsF, &v2.ScenarioApp{NameF: "soh", MetadataF: map[string]any{"skipHosts": []any{"old"}}})
	}

	return &types.Experiment{
		Metadata: store.ConfigMetadata{Name: "exp"},
		Spec: &v1.ExperimentSpec{
			ExperimentNameF: "exp",
			TopologyF: &v1.TopologySpec{NodesF: []*v1.Node{
				sohNode("web", "linux"), sohNode("db", "linux"), external, spare, sohNode("old", "linux"),
			}},
			ScenarioF: scenario,
		},
		Status: &v1.ExperimentStatus{AppsF: map[string]any{"soh": map[string]any{"initialized": initialized}}},
	}
}

// ValidateScope accepts VMs of the topology that the soh app checks, once the
// checks have run for every VM, and refuses others with the reason.
func TestValidateScope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		hosts       []string
		withSOH     bool
		initialized bool
		want        error
		wantText    string
	}{
		{name: "VMs the app checks", hosts: []string{"web", "db"}, withSOH: true, initialized: true},
		{name: "no VM", withSOH: true, initialized: true, want: ErrBadVMName, wantText: "name one or more VMs"},
		{
			name: "a name with $", hosts: []string{"web", "$HOME"}, withSOH: true, initialized: true,
			want: ErrBadVMName, wantText: `VM name "$HOME" is not valid`,
		},
		{
			name: "an unknown VM", hosts: []string{"Web"}, withSOH: true, initialized: true,
			want: ErrUnknownVM, wantText: "VM Web is not in experiment exp",
		},
		{
			name: "an external node", hosts: []string{"ext"}, withSOH: true, initialized: true,
			want: ErrVMNotChecked, wantText: "the soh app does not check VM ext: external node",
		},
		{
			name: "a node that does not boot", hosts: []string{"spare"}, withSOH: true, initialized: true,
			want: ErrVMNotChecked, wantText: "the soh app does not check VM spare: do not boot",
		},
		{
			name: "a VM in skipHosts", hosts: []string{"web", "old"}, withSOH: true, initialized: true,
			want: ErrVMNotChecked, wantText: "the soh app does not check VM old: listed in skipHosts",
		},
		{
			name: "no soh app", hosts: []string{"web"}, initialized: true,
			want: ErrVMNotChecked, wantText: "the soh app does not check VM web: soh app not in scenario",
		},
		{
			name: "no run of every VM yet", hosts: []string{"web"}, withSOH: true,
			want: ErrFirstRunPending, wantText: "run the State of Health checks of the whole experiment first",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := ValidateScope(scopeExperiment(tc.withSOH, tc.initialized), tc.hosts)
			if !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
				t.Fatalf("ValidateScope(%v) error = %v, want %v", tc.hosts, err, tc.want)
			}

			if err != nil && err.Error() != tc.wantText {
				t.Errorf("ValidateScope(%v) error text = %q, want %q", tc.hosts, err, tc.wantText)
			}
		})
	}
}

// ScopeHosts reads the hosts of the run metadata as the REST trigger and the
// CLI give them: sorted, with no duplicates.
func TestScopeHosts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		val  any
		want []string
	}{
		{val: nil, want: nil},
		{val: "web", want: []string{"web"}},
		{val: []string{"web, db", "web", " "}, want: []string{"db", "web"}},
	}

	for _, tc := range tests {
		if diff := cmp.Diff(tc.want, ScopeHosts(tc.val)); diff != "" {
			t.Errorf("ScopeHosts(%#v) mismatch (-want +got):\n%s", tc.val, diff)
		}
	}
}

// A run of one VM sends C2 commands only to that VM and checks reachability
// from it to the static addresses of the other VMs, but no flows and no custom
// reachability from other VMs. Its results replace the stored results of the
// VM and the reachability results from it on every host, keep the others, and
// add a history entry of the VM; the time of the last run and the initialized
// flag do not change.
func TestRunChecksOfOneVM(t *testing.T) { //nolint:paralleltest // replaces package globals
	elastic := sohNode("elastic", "linux")
	elastic.LabelsF = map[string]string{"soh-elastic-server": "true"}

	exp := sohExperiment(t, map[string]any{
		"testReachability": "full",
		"hostFiles":        map[string]any{"web": []any{"/etc/motd"}, "db": []any{"/etc/db"}},
		"hostServices":     map[string]any{"db": []any{"postgres"}},
		"testCustomReachability": []any{
			map[string]any{"src": "web", "dst": "db|eth0", "proto": "tcp", "port": 5432},
			map[string]any{"src": "db", "dst": "web|eth0", "proto": "tcp", "port": 80},
		},
	}, []*v1.Node{
		sohNode("web", "linux", sohIface("eth0", "A", "static", "10.0.0.1", "")),
		sohNode("db", "linux", sohIface("eth0", "A", "static", "10.0.0.2", "")),
		sohNode("app", "linux", sohIface("eth0", "A", "dhcp", "", "")),
		elastic,
	})

	const at = "2026-11-30T10:00:00Z"

	old := func(src, dst, ip, outcome string) State {
		return State{Metadata: map[string]any{hostKey: src, targetKey: dst, "ip": ip}, Timestamp: at, Success: outcome}
	}

	exp.Status.SetAppStatus("soh", map[string]any{
		"initialized": true,
		"lastRun":     at,
		"hosts": storedHosts(t,
			HostState{
				Hostname: "web", CPULoad: "0.10",
				Files: []State{{Metadata: map[string]any{hostKey: "web", "path": "/etc/old"}, Timestamp: at, Success: "file found"}},
				Reachability: []State{
					old("web", "db", "10.0.0.2", "old web-db"), old("db", "web", "10.0.0.1", "old db-web"),
				},
			},
			HostState{
				Hostname: "db",
				CPULoad:  "0.50",
				Services: []State{
					{Metadata: map[string]any{hostKey: "db", "service": "postgres"}, Timestamp: at, Success: "service running"},
				},
				Reachability: []State{
					old("web", "db", "10.0.0.2", "old web-db"), old("db", "web", "10.0.0.1", "old db-web"),
				},
			},
		),
	})

	answers := map[string]string{
		"exp/web: ip addr":                             "inet 10.0.0.1/24",
		"exp/web: ping -c 1 10.0.0.1":                  "1 received",
		"exp/web: ping -c 1 10.0.0.2":                  "1 received",
		"exp/web: test-conn tcp 10.0.0.2 5432 wait 5s": "success",
		"exp/web: stat -c present -- /etc/motd":        "present",
		"exp/web: cat /proc/loadavg":                   "0.25 0.30 0.35 1/200 4242",
	}

	fake := useSOHMM(t, answerFrom(answers))
	ctx := app.SetContextMetadata(t.Context(), map[string]any{"hosts": []string{"web"}})

	if err := newSOH().Running(ctx, exp); err != nil {
		t.Fatalf("Running(exp, hosts web) error = %v", err)
	}

	if diff := cmp.Diff(slices.Sorted(maps.Keys(answers)), fake.commands()); diff != "" {
		t.Errorf("Running(exp, hosts web) C2 commands mismatch (-want +got):\n%s", diff)
	}

	reach := func(from, to, ip, outcome string) string {
		return fmt.Sprintf("reachability map[host:%s ip:%s target:%s] = %s", from, ip, to, outcome)
	}

	var (
		pingWeb  = reach("web", "web", "10.0.0.1", "pinging 10.0.0.1 succeeded")
		pingDB   = reach("web", "db", "10.0.0.2", "pinging 10.0.0.2 succeeded")
		conn     = "reachability map[host:web ip:10.0.0.2 port:5432 proto:tcp target:db] = connection to tcp://10.0.0.2:5432 succeeded"
		fromDB   = reach("db", "web", "10.0.0.1", "old db-web")
		dbResult = "service map[host:db service:postgres] = service running"
	)

	want := map[string]hostResult{
		"web": {CPULoad: "0.25", Checks: sorted(
			"network map[host:web] = IP 10.0.0.1 configured",
			pingWeb, pingWeb, pingDB, conn, fromDB,
			"file map[host:web path:/etc/motd] = file found",
		)},
		"db": {CPULoad: "0.50", Checks: sorted(dbResult, fromDB, pingDB, conn)},
	}
	if diff := cmp.Diff(want, storedResults(t)); diff != "" {
		t.Errorf("Running(exp, hosts web) stored results mismatch (-want +got):\n%s", diff)
	}

	stored := storedExperiment(t)
	status, _ := stored.Status.AppStatus()["soh"].(map[string]any)

	if !Initialized(stored) || status[statusLastRun] != at {
		t.Errorf("Running(exp, hosts web) initialized, lastRun = %t, %v; want true, %s", Initialized(stored), status[statusLastRun], at)
	}

	var history []RunSummary
	if err := mapstructure.Decode(status[statusHistory], &history); err != nil {
		t.Fatalf("decoding the stored history: %v", err)
	}

	if len(history) != 1 {
		t.Fatalf("Running(exp, hosts web) history = %+v, want one entry", history)
	}

	got := history[0]
	got.Time, got.Duration = "", 0

	if diff := cmp.Diff(RunSummary{Total: 7, Scope: []string{"web"}}, got); diff != "" {
		t.Errorf("Running(exp, hosts web) history entry mismatch (-want +got):\n%s", diff)
	}

	if _, err := time.Parse(time.RFC3339, history[0].Time); err != nil {
		t.Errorf("Running(exp, hosts web) history time %q is not RFC 3339: %v", history[0].Time, err)
	}
}

// A run of one VM checks reachability from it to the addresses that a run of
// every VM checks, those that other VMs get from DHCP included, and stores the
// same results: none on a VM in skipHosts or with only a MGMT address. One
// listing gives the DHCP addresses. Without one, the run does not check the
// address and keeps the earlier results to it.
func TestRunChecksOfOneVMMatchesARunOfEveryVM(t *testing.T) { //nolint:paralleltest // replaces package globals
	toApp := []string{"exp/web: ping -c 1 10.0.0.7", "exp/web: test-conn tcp 10.0.0.7 22 wait 5s"}

	tests := []struct {
		name    string
		vms     mm.VMs
		listErr error
		skipped []string // commands of a run of every VM that the run of web does not send
	}{
		{name: "minimega lists the DHCP address", vms: mm.VMs{{Name: "app", IPv4: []string{"172.16.0.9", "10.0.0.7"}}}},
		{name: "minimega has no address yet", vms: mm.VMs{{Name: "app", IPv4: []string{"172.16.0.9", ""}}}, skipped: toApp},
		{name: "minimega cannot list the VMs", listErr: errors.New("minimega is busy"), skipped: toApp},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			exp := sohExperiment(t, map[string]any{
				"testReachability": "full",
				"skipHosts":        []any{"old"},
				"testCustomReachability": []any{
					map[string]any{"src": "web", "dst": "app|eth0", "proto": "tcp", "port": 22},
					map[string]any{"src": "web", "dst": "10.0.0.9", "proto": "tcp", "port": 80},
				},
			}, []*v1.Node{
				sohNode("web", "linux", sohIface("eth0", "A", "static", "10.0.0.1", "")),
				sohNode("app", "linux", sohIface("mgmt", "MGMT", "dhcp", "", ""), sohIface("eth0", "A", "dhcp", "", "")),
				sohNode("elastic", "linux", sohIface("IF0", "MGMT", "static", "172.16.0.1", "")),
				sohNode("old", "linux", sohIface("eth0", "A", "static", "10.0.0.9", "")),
			})

			answer := func(c c2Call) (string, error) {
				switch {
				case c.TestConn != "":
					return "success", nil
				case strings.HasPrefix(c.Command, "ping"):
					return "1 received", nil
				case c.Command == "ip addr":
					return "inet 10.0.0.1/24", nil
				default:
					return "0.25 0.30 0.35 1/200 4242", nil
				}
			}

			every := useSOHMM(t, answer, []string{"172.16.0.9", "10.0.0.7"})

			if err := newSOH().Running(t.Context(), exp); err != nil {
				t.Fatalf("Running(exp) error = %v", err)
			}

			if every.lists != 0 {
				t.Errorf("Running(exp) VM listings = %d, want 0", every.lists)
			}

			want := storedResults(t)
			wantCmds := slices.DeleteFunc(every.commands(), func(cmd string) bool {
				return !strings.HasPrefix(cmd, "exp/web: ") || slices.Contains(tc.skipped, cmd)
			})

			fake := useSOHMM(t, answer)
			fake.vms, fake.listErr = tc.vms, tc.listErr

			ctx := app.SetContextMetadata(t.Context(), map[string]any{"hosts": "web"})

			if err := newSOH().Running(ctx, exp); err != nil {
				t.Errorf("Running(exp, hosts web) error = %v", err)
			}

			if diff := cmp.Diff(wantCmds, fake.commands()); diff != "" {
				t.Errorf("Running(exp, hosts web) C2 commands mismatch (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(want, storedResults(t)); diff != "" {
				t.Errorf("Running(exp, hosts web) stored results mismatch (-want +got):\n%s", diff)
			}

			if fake.lists != 1 || fake.calls != 0 {
				t.Errorf("Running(exp, hosts web) VM listings, reads of one VM = %d, %d; want 1, 0", fake.lists, fake.calls)
			}
		})
	}
}

// A run of one VM keeps the stored result of a check to no address only when it
// skips that check: a result from before the other VM had an address goes.
func TestRunChecksOfOneVMDropsResultsToNoAddress(t *testing.T) { //nolint:paralleltest // replaces package globals
	exp := sohExperiment(t, map[string]any{
		"testCustomReachability": []any{
			map[string]any{"src": "web", "dst": "app|eth0", "proto": "tcp", "port": 22},
			map[string]any{"src": "web", "dst": "db|eth0", "proto": "tcp", "port": 22},
			map[string]any{"src": "web", "dst": "db|eth0", "proto": "tcp", "port": 5432},
		},
	}, []*v1.Node{
		sohNode("web", "linux", sohIface("eth0", "A", "static", "10.0.0.1", "")),
		sohNode("app", "linux", sohIface("eth0", "A", "dhcp", "", "")),
		sohNode("db", "linux", sohIface("eth0", "A", "dhcp", "", "")),
	})

	old := func(port int) State {
		return State{
			Metadata:  map[string]any{hostKey: "web", targetKey: "", "ip": "", protoKey: "tcp", "port": port},
			Timestamp: "2026-11-30T10:00:00Z", Error: "old result",
		}
	}

	exp.Status.SetAppStatus("soh", map[string]any{
		"initialized": true,
		"hosts":       storedHosts(t, HostState{Hostname: "web", Reachability: []State{old(22), old(22), old(5432)}}),
	})

	fake := useSOHMM(t, answerFrom(map[string]string{
		"exp/web: ip addr":                             "inet 10.0.0.1/24",
		"exp/web: test-conn tcp 10.0.0.2 22 wait 5s":   "success",
		"exp/web: test-conn tcp 10.0.0.2 5432 wait 5s": "success",
		"exp/web: cat /proc/loadavg":                   "0.25 0.30 0.35 1/200 4242",
	}))
	fake.vms = mm.VMs{{Name: "app", IPv4: []string{""}}, {Name: "db", IPv4: []string{"10.0.0.2"}}}

	ctx := app.SetContextMetadata(t.Context(), map[string]any{"hosts": "web"})

	if err := newSOH().Running(ctx, exp); err != nil {
		t.Fatalf("Running(exp, hosts web) error = %v", err)
	}

	want := sorted(
		"network map[host:web] = IP 10.0.0.1 configured",
		"reachability map[host:web ip: port:22 proto:tcp target:] = error: old result",
		"reachability map[host:web ip:10.0.0.2 port:22 proto:tcp target:db] = connection to tcp://10.0.0.2:22 succeeded",
		"reachability map[host:web ip:10.0.0.2 port:5432 proto:tcp target:db] = connection to tcp://10.0.0.2:5432 succeeded",
	)
	if diff := cmp.Diff(want, storedResults(t)["web"].Checks); diff != "" {
		t.Errorf("Running(exp, hosts web) stored results of web mismatch (-want +got):\n%s", diff)
	}
}

// A run of one VM that tests no reachability asks minimega for no address.
func TestRunChecksOfOneVMWithoutReachability(t *testing.T) { //nolint:paralleltest // replaces package globals
	for name, md := range map[string]map[string]any{
		"checks without reachability": {"hosts": "web", "checks": "network-config,files"},
		"no network-config check":     {"hosts": "web", "checks": "reachability,files"},
	} {
		t.Run(name, func(t *testing.T) {
			exp := sohExperiment(t, map[string]any{"testReachability": "full"}, []*v1.Node{
				sohNode("web", "linux"), sohNode("app", "linux", sohIface("eth0", "A", "dhcp", "", "")),
			})
			exp.Status.SetAppStatus("soh", map[string]any{"initialized": true})

			fake := useSOHMM(t, answerFrom(nil))

			if err := newSOH().Running(app.SetContextMetadata(t.Context(), md), exp); err != nil {
				t.Fatalf("Running(exp, %v) error = %v", md, err)
			}

			if fake.lists != 0 {
				t.Errorf("Running(exp, %v) VM listings = %d, want 0", md, fake.lists)
			}
		})
	}
}

// A run of one VM that leaves no result replaces the stored results of the VM.
func TestRunChecksOfOneVMWithoutChecks(t *testing.T) { //nolint:paralleltest // replaces package globals
	exp := sohExperiment(t, map[string]any{}, []*v1.Node{sohNode("web", "linux")})
	exp.Status.SetAppStatus("soh", map[string]any{
		"initialized": true,
		"hosts":       storedHosts(t, HostState{Hostname: "web", Files: []State{{Success: "file found"}}}),
	})

	useSOHMM(t, answerFrom(nil))

	ctx := app.SetContextMetadata(t.Context(), map[string]any{"hosts": "web", "checks": phaseFiles})

	if err := newSOH().Running(ctx, exp); err != nil {
		t.Fatalf("Running(exp, hosts web) error = %v", err)
	}

	if diff := cmp.Diff(map[string]hostResult{}, storedResults(t)); diff != "" {
		t.Errorf("Running(exp, hosts web) stored results mismatch (-want +got):\n%s", diff)
	}
}

// A run of some VMs is refused as ValidateScope refuses its VMs, and sends no
// command.
func TestRunChecksRefusesAScopeThatIsNotValid(t *testing.T) { //nolint:paralleltest // replaces package globals
	exp := sohExperiment(t, map[string]any{}, []*v1.Node{sohNode("web", "linux")})
	fake := useSOHMM(t, answerFrom(nil))

	ctx := app.SetContextMetadata(t.Context(), map[string]any{"hosts": "web"})

	if err := newSOH().Running(ctx, exp); !errors.Is(err, ErrFirstRunPending) {
		t.Errorf("Running(exp before a run of every VM, hosts web) error = %v, want %v", err, ErrFirstRunPending)
	}

	if got := fake.commands(); len(got) != 0 {
		t.Errorf("Running(refused scope) sent C2 commands %q, want none", got)
	}
}
