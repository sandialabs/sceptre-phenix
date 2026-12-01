package main

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"inet.af/netaddr"

	"phenix/types"
	"phenix/util/mm"
)

func TestFilterVMs(t *testing.T) {
	t.Parallel()

	var (
		log = slog.Default()
		vms = []string{"vm1", "router1", "vm2", "firewall1"}
	)

	getNodeType := func(name string) string {
		switch name {
		case "router1":
			return "router"
		case "firewall1":
			return "firewall"
		default:
			return "vm"
		}
	}

	tests := []struct {
		name     string
		hmd      MirrorHostMetadata
		expected []string
	}{
		{
			name:     "single vlan",
			hmd:      testMetadata([]string{"100"}, false),
			expected: []string{"vm1", "router1", "vm2", "firewall1"},
		},
		{
			name:     "multiple vlans, no mirror routed",
			hmd:      testMetadata([]string{"100", "101"}, false),
			expected: []string{"vm1", "vm2"},
		},
		{
			name:     "multiple vlans, mirror routed",
			hmd:      testMetadata([]string{"100", "101"}, true),
			expected: []string{"vm1", "router1", "vm2", "firewall1"},
		},
		{
			name:     "empty vms",
			hmd:      testMetadata([]string{"100", "101"}, false),
			expected: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var inputVMs []string
			if tt.name != "empty vms" {
				inputVMs = make([]string, len(vms))
				copy(inputVMs, vms)
			}

			got := filterVMs(log, inputVMs, tt.hmd, "target", getNodeType)
			if diff := cmp.Diff(tt.expected, got); diff != "" {
				t.Errorf("filterVMs() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFilterVMs_CaseInsensitive(t *testing.T) {
	t.Parallel()

	log := slog.Default()
	vms := []string{"ROUTER1"}
	hmd := testMetadata([]string{"1", "2"}, false)

	getNodeType := func(_ string) string {
		return "ROUTER"
	}

	got := filterVMs(log, vms, hmd, "target", getNodeType)
	if len(got) != 0 {
		t.Errorf("filterVMs() = %q, want no VMs (ROUTER is a router, case insensitive)", got)
	}
}

func TestMirrorTapNameUsesConfiguredNameOrRandomFallback(t *testing.T) {
	t.Parallel()

	var configured MirrorAppMetadataV1
	configured.TapName = "guarded-mirror"

	if got := mirrorTapName(configured); got != "guarded-mirror" {
		t.Errorf("mirrorTapName(configured) = %q, want %q", got, "guarded-mirror")
	}

	generated := mirrorTapName(MirrorAppMetadataV1{})

	want := regexp.MustCompile(`^[A-Za-z0-9]{8}-mirror$`)
	if !want.MatchString(generated) {
		t.Errorf("mirrorTapName(empty) = %q, want a match for %s", generated, want)
	}
}

func testMetadata(vlans []string, routed bool) MirrorHostMetadata {
	return MirrorHostMetadata{
		Interface:    "",
		VLANs:        vlans,
		HIL:          nil,
		SetupOVS:     false,
		MirrorRouted: routed,
	}
}

func TestCleanupWithoutMirrorStatusIsNoOp(t *testing.T) {
	t.Parallel()

	for name, apps := range map[string]string{
		"no app status":    `{}`,
		"only another app": `{"tap": {"host": "node1"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if err := cleanup(slog.Default(), testExperiment(t, apps), false); err != nil {
				t.Errorf("cleanup() = %v, want nil", err)
			}
		})
	}
}

func TestCleanupRejectsMalformedMirrorStatus(t *testing.T) {
	t.Parallel()

	err := cleanup(slog.Default(), testExperiment(t, `{"mirror": "not a status"}`), false)
	if err == nil || !strings.Contains(err.Error(), "decoding app status") {
		t.Errorf("cleanup() = %v, want an error on decoding the app status", err)
	}
}

// testExperiment has the mirror app and no scheduled VMs, so cleanup makes no
// minimega calls.
func testExperiment(t *testing.T, appStatus string) *types.Experiment {
	t.Helper()

	exp, err := decodeExperiment([]byte(`{
		"metadata": {"name": "exp"},
		"spec": {
			"experimentName": "exp",
			"defaultBridge": "phenix",
			"scenario": {"apps": [{"name": "mirror"}]}
		},
		"status": {"apps": ` + appStatus + `}
	}`))
	if err != nil {
		t.Fatalf("decodeExperiment() = %v, want nil", err)
	}

	return exp
}

// fakeMM answers the mirror lookup with stale, the mirror count with mirrors,
// and the VM query with vms. It records the shell commands.
type fakeMM struct {
	mm.MM

	stale   string
	mirrors string
	vms     mm.VMs
	cmds    []string
}

func (f *fakeMM) GetVMInfo(_ ...mm.Option) mm.VMs {
	return f.vms
}

func (f *fakeMM) MeshShellRead(_ context.Context, _, cmd string) (string, error) {
	f.cmds = append(f.cmds, cmd)

	if strings.HasSuffix(cmd, " mirrors") {
		return f.mirrors, nil
	}

	return f.stale, nil
}

func (f *fakeMM) MeshShell(_, cmd string) error {
	f.cmds = append(f.cmds, cmd)

	return nil
}

//nolint:paralleltest // replaces the package-wide mm.DefaultMM
func TestClearMirrorRemovesWhatAKilledStartLeft(t *testing.T) {
	name := mirrorName("exp", "monitor")
	if len(name) != mirrorNameLength || name != mirrorName("exp", "monitor") {
		t.Errorf("mirrorName(exp, monitor) = %q, want the same %d characters each time", name, mirrorNameLength)
	}

	var (
		find   = "ovs-vsctl --bare --columns=_uuid find mirror name=" + name
		remove = "ovs-vsctl remove bridge phenix mirrors 6b1d6d52-6f0e-4c2c-9d4f-0d3c4e5f6a7b"
		del    = "ovs-vsctl --if-exists del-port phenix " + name
	)

	for stale, want := range map[string][]string{
		"6b1d6d52-6f0e-4c2c-9d4f-0d3c4e5f6a7b": {find, remove, del},
		"":                                     {find, del},
	} {
		fake := &fakeMM{stale: stale}
		orig := mm.DefaultMM
		mm.DefaultMM = fake //nolint:reassign // DefaultMM is how phenix swaps minimega out

		err := clearMirror(slog.Default(), "phenix", name, "node1")
		mm.DefaultMM = orig //nolint:reassign // restores the swap above

		if err != nil {
			t.Errorf("clearMirror() with stale mirror %q = %v, want nil", stale, err)
		}

		if diff := cmp.Diff(want, fake.cmds); diff != "" {
			t.Errorf("clearMirror() with stale mirror %q commands mismatch (-want +got):\n%s", stale, diff)
		}
	}
}

// mirrorRows is the answer of ovs-vsctl for a bridge with this many mirrors.
func mirrorRows(count int) string {
	return "[" + strings.Join(slices.Repeat([]string{"uuid"}, count), ", ") + "]"
}

func TestCheckMirrorBudget(t *testing.T) {
	t.Parallel()

	errShell := errors.New("mesh failed")

	for name, tt := range map[string]struct {
		out     string
		err     error
		wantErr error
	}{
		"empty":         {out: "[]"},
		"one left":      {out: mirrorRows(31)},
		"full":          {out: mirrorRows(32), wantErr: errMirrorBudget},
		"unreadable":    {out: "no row", wantErr: errMirrorList},
		"command fails": {err: errShell, wantErr: errShell},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var sent []string

			shell := func(_ context.Context, host, cmd string) (string, error) {
				sent = append(sent, host+": "+cmd)

				return tt.out, tt.err
			}

			if err := checkMirrorBudget(t.Context(), shell, "phenix", "compute1"); !errors.Is(err, tt.wantErr) {
				t.Errorf("checkMirrorBudget() = %v, want %v", err, tt.wantErr)
			}

			if diff := cmp.Diff([]string{"compute1: ovs-vsctl get bridge phenix mirrors"}, sent); diff != "" {
				t.Errorf("checkMirrorBudget() commands mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

//nolint:paralleltest // replaces the package-wide mm.DefaultMM
func TestSetupTunnelAndMirror(t *testing.T) {
	orig := mm.DefaultMM

	t.Cleanup(func() { mm.DefaultMM = orig }) //nolint:reassign // restores the swap below

	const (
		name   = "0123456789abcde"
		create = "ovs-vsctl -- --id=@i0 get port tap0 -- --id=@o get port " + name +
			" -- --id=@m create mirror name=" + name + " select-dst-port=@i0 select-vlan=101" +
			" output-port=@o external_ids:minimega-namespace=exp1" +
			" external_ids:minimega-kind=app-mirror -- add bridge phenix mirrors @m"
	)

	for title, tt := range map[string]struct {
		experiment string
		mirrors    string
		wantErr    string
	}{
		"one mirror left":   {experiment: "exp1", mirrors: mirrorRows(31)},
		"no mirror left":    {experiment: "exp1", mirrors: mirrorRows(32), wantErr: errMirrorBudget.Error()},
		"unsafe experiment": {experiment: "exp1;id", mirrors: "[]", wantErr: "experiment name"},
	} {
		t.Run(title, func(t *testing.T) {
			fake := &fakeMM{
				mirrors: tt.mirrors,
				vms: mm.VMs{{
					Name:     "vm1",
					Networks: []string{"EXP (101)", "MGMT (100)"},
					Taps:     []string{"tap0", "tap1"},
				}},
			}
			mm.DefaultMM = fake //nolint:reassign // DefaultMM is how phenix swaps minimega out

			exp, err := decodeExperiment([]byte(`{
				"metadata": {"name": "exp1"},
				"spec": {
					"experimentName": "` + tt.experiment + `",
					"defaultBridge": "phenix",
					"scenario": {"apps": [{"name": "mirror", "hosts": [{"hostname": "monitor"}]}]}
				},
				"status": {"vlans": {"EXP": 101, "MGMT": 100}}
			}`))
			if err != nil {
				t.Fatalf("decodeExperiment() = %v, want nil", err)
			}

			err = setupTunnelAndMirror(
				slog.Default(),
				exp,
				MirrorAppMetadataV1{MirrorBridge: "phenix"},
				exp.Spec.Scenario().Apps()[0].Hosts()[0],
				testMetadata([]string{"EXP"}, false),
				name,
				netaddr.MustParseIP("10.0.0.1"),
				"compute1",
				[]string{"vm1"},
				false,
			)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("setupTunnelAndMirror() = %v, want an error with %q", err, tt.wantErr)
				}

				if cmds := strings.Join(fake.cmds, "\n"); strings.Contains(cmds, "create mirror") {
					t.Errorf("setupTunnelAndMirror() created a mirror:\n%s", cmds)
				}

				return
			}

			if err != nil {
				t.Fatalf("setupTunnelAndMirror() = %v, want nil", err)
			}

			if diff := cmp.Diff(create, fake.cmds[len(fake.cmds)-1]); diff != "" {
				t.Errorf("setupTunnelAndMirror() last command mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
