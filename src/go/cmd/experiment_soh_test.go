package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/soh"
	"phenix/util/mm"
)

func TestExperimentSoHArguments(t *testing.T) {
	expCmdUseStore(t)

	if _, err := runExpFilesCmd(t, newExperimentSoHCmd(), "exp1", "--status", "stopped"); !errors.Is(err,
		soh.ErrInvalidStatusFilter) {
		t.Errorf("soh exp1 --status stopped error = %v, want %v", err, soh.ErrInvalidStatusFilter)
	}

	if _, err := runExpFilesCmd(t, newExperimentSoHCmd(), "--status", "running"); err == nil {
		t.Errorf("soh --status running without an experiment error = nil, want an error")
	}

	if _, err := runExpFilesCmd(t, newExperimentSoHCmd(), "nope"); err == nil {
		t.Errorf("soh of an unknown experiment error = nil, want an error")
	}
}

// The summary of stopped experiments asks minimega nothing.
func TestExperimentSoHSummary(t *testing.T) {
	expCmdUseStore(t, vmCmdExperiment(t, "b-exp", false), vmCmdExperiment(t, "a-exp", false))

	out, err := runExpFilesCmd(t, newExperimentSoHCmd())
	if err != nil {
		t.Fatalf("soh error = %v", err)
	}

	if a, b := strings.Index(out, "a-exp"), strings.Index(out, "b-exp"); a < 0 || b < a {
		t.Errorf("soh = %q, want a-exp, then b-exp", out)
	}

	if !strings.Contains(out, "not configured") {
		t.Errorf("soh = %q, want the soh app not configured", out)
	}
}

func TestPrintSoHNetwork(t *testing.T) {
	t.Parallel()

	var (
		out     bytes.Buffer
		summary = soh.Summary{
			Name: "exp1", Configured: true, Running: true, SOHInitialized: true,
			VMs:           soh.VMCounts{Known: true, Total: 2, Running: 1},
			Checks:        soh.Tally{Total: 3, Passing: 2, Failing: 1},
			FailingChecks: []soh.FailingCheck{{Host: "web", Check: "service", Target: "nginx", Error: "not running"}},
		}
		network = &soh.Network{Nodes: []soh.Node{
			{Label: "web", Status: "running", SOH: &soh.HostState{CPULoad: "0.5", Services: []soh.State{{Error: "not running"}}}},
			{Label: "LAN", Status: "ignore"},
		}}
	)

	printSoHNetwork(&out, summary, network)

	for _, want := range []string{"state of health initialized", "VMs 1/2 running", "checks 2/3", "nginx", "0.5"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("printSoHNetwork() = %q, want it to contain %q", out.String(), want)
		}
	}

	if strings.Contains(out.String(), "LAN") {
		t.Errorf("printSoHNetwork() = %q, want no row for the LAN network node", out.String())
	}
}

func TestPrintHosts(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	printHosts(&out, []mm.Host{{
		Name: "head", Headnode: true, Schedulable: true, CPUs: 8, Load: []string{"0.1", "0.2", "0.3"},
		MemUsed: 1024, MemTotal: 4096, VMs: 2, Tx: 1.25, Uptime: 90.4, QEMU: "11.1.3",
	}})

	for _, want := range []string{"head", "0.1 0.2 0.3", "4096", "1.2", "1m30s", "QEMU", "11.1.3"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("printHosts() = %q, want it to contain %q", out.String(), want)
		}
	}
}

// experiment soh --vm needs an experiment, and does not work with --status.
func TestExperimentSoHVMArguments(t *testing.T) {
	expCmdUseStore(t, vmCmdExperiment(t, "exp1", false))

	for _, args := range [][]string{{"--vm", "web"}, {"exp1", "--vm", "web", "--status", "running"}} {
		if _, err := runExpFilesCmd(t, newExperimentSoHCmd(), args...); err == nil {
			t.Errorf("soh %q error = nil, want an error", args)
		}
	}

	if _, err := runExpFilesCmd(t, newExperimentSoHCmd(), "exp1", "--vm", "nope"); err == nil {
		t.Errorf("soh exp1 --vm nope error = nil, want an error for a VM that is not in the experiment")
	}
}

// experiment soh --vm shows the VM with the checks that the soh app configures for it, as JSON too.
func TestExperimentSoHVM(t *testing.T) {
	c := vmCmdExperiment(t, "exp1", false)
	c.Spec["scenario"] = map[string]any{"apps": []any{map[string]any{
		"name": "soh", "metadata": map[string]any{"hostServices": map[string]any{"web": []any{"sshd"}}},
	}}}

	expCmdUseStore(t, c)

	out, err := runExpFilesCmd(t, newExperimentSoHCmd(), "exp1", "--vm", "web")
	if err != nil {
		t.Fatalf("soh exp1 --vm web error = %v", err)
	}

	for _, want := range []string{"VM web of experiment exp1: state stopped", "sshd", "not checked"} {
		if !strings.Contains(out, want) {
			t.Errorf("soh exp1 --vm web = %q, want it to contain %q", out, want)
		}
	}

	out, err = runExpFilesCmd(t, newExperimentSoHCmd(), "exp1", "--vm", "web", "-o", "json")
	if err != nil {
		t.Fatalf("soh exp1 --vm web -o json error = %v", err)
	}

	var detail soh.VMDetail
	if err := json.Unmarshal([]byte(out), &detail); err != nil {
		t.Fatalf("soh exp1 --vm web -o json = %q, not a VM detail: %v", out, err)
	}

	if detail.Name != "web" || !slices.Equal(detail.Configured.Services, []string{"sshd"}) {
		t.Errorf("soh exp1 --vm web -o json = %+v, want web with the service sshd", detail)
	}
}

// The table of a VM has a row for each result, which tells if a configured target gave it, and a row for each
// configured target without a result.
func TestPrintSoHVM(t *testing.T) {
	t.Parallel()

	var (
		out    bytes.Buffer
		detail = &soh.VMDetail{
			Name: "web", State: "running", Host: "node1", IPs: []string{"10.0.0.1"},
			Configured: soh.HostConfig{
				Checked: true, Reachability: "full", Services: []string{"sshd", "cron"},
				CustomReachability: []soh.ReachabilityConfig{
					{Dst: "db|IF0", Proto: "tcp", Port: 22}, {Dst: "10.0.0.9", Proto: "udp", Port: 53},
				},
				CustomTests: []soh.CustomTestConfig{{Name: "login"}, {Name: "backup"}},
			},
			Results: &soh.HostState{
				CPULoad: "0.5",
				Services: []soh.State{
					{Metadata: map[string]any{"service": "sshd"}, Error: "inactive", Timestamp: "2026-12-01T14:03:40Z"},
					{Metadata: map[string]any{"service": "nginx"}, Success: "active"},
				},
				CustomTests: []soh.State{{Metadata: map[string]any{"test": "login"}, Success: "passed"}},
			},
		}
	)

	printSoHVM(&out, "exp1", detail)

	rows := map[string][]string{}

	for line := range strings.Lines(out.String()) {
		fields := strings.Split(line, "|")
		if len(fields) < 6 || strings.TrimSpace(fields[1]) == "CHECK" {
			continue
		}

		cells := make([]string, 0, 4)
		for _, f := range fields[2:6] {
			cells = append(cells, strings.TrimSpace(f))
		}

		rows[cells[0]] = cells[1:]
	}

	want := map[string][]string{
		"sshd":  {"yes", "failed: inactive", "2026-12-01T14:03:40Z"},
		"nginx": {"no", "passed", ""},
		"cron":  {"yes", "not checked", ""},

		"login":  {"yes", "passed", ""},
		"backup": {"yes", "not checked", ""},
	}
	if diff := cmp.Diff(want, rows); diff != "" {
		t.Errorf("printSoHVM() rows mismatch (-want +got):\n%s\n%s", diff, out.String())
	}

	for _, wantText := range []string{
		"state running, host node1, IPs 10.0.0.1", "Reachability full, CPU load 0.5",
		"Custom reachability check to db|IF0 tcp/22", "Custom reachability check to 10.0.0.9 udp/53",
	} {
		if !strings.Contains(out.String(), wantText) {
			t.Errorf("printSoHVM() = %q, want it to contain %q", out.String(), wantText)
		}
	}
}

// The text of a VM that the soh app does not check says why, in place of the reachability and the CPU load.
func TestPrintSoHVMNotChecked(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		configured soh.HostConfig
		want       string
	}{
		"a skipped VM": {
			configured: soh.HostConfig{SkipReason: "listed in skipHosts", Reachability: "off"},
			want:       "The soh app does not check this VM: listed in skipHosts",
		},
		"settings that phenix cannot read": {
			configured: soh.HostConfig{Error: "invalid duration"},
			want:       "phenix cannot read the soh app settings: invalid duration",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer

			printSoHVM(&out, "exp1", &soh.VMDetail{Name: "web", State: "running", Configured: tc.configured})

			if !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), "CPU load") {
				t.Errorf("printSoHVM() = %q, want it to contain %q and no CPU load", out.String(), tc.want)
			}
		})
	}
}
