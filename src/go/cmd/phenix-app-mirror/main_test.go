package main

import (
	"log/slog"
	"regexp"
	"testing"

	"github.com/google/go-cmp/cmp"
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
