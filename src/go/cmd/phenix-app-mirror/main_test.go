package main

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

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

// fakeMM answers the mirror lookup with stale and records the shell commands.
type fakeMM struct {
	mm.MM

	stale string
	cmds  []string
}

func (f *fakeMM) MeshShellRead(_ context.Context, _, cmd string) (string, error) {
	f.cmds = append(f.cmds, cmd)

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
