package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/spf13/cobra"

	"phenix/store"
	"phenix/store/storetest"
)

// runTopologyTestCommand runs phenix topology with args and returns what it
// writes.
func runTopologyTestCommand(args ...string) (string, error) {
	root := &cobra.Command{Use: "phenix", SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(newTopologyCmd())
	root.SetArgs(append([]string{"topology"}, args...))

	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(io.Discard)

	_, err := root.ExecuteC()

	return output.String(), err
}

// storeTopologyTestConfig stores the Topology config name with nodes.
func storeTopologyTestConfig(t *testing.T, name string, nodes []any) {
	t.Helper()

	c, err := store.NewConfig("topology/" + name)
	if err != nil {
		t.Fatalf("store.NewConfig(topology/%s) error = %v", name, err)
	}

	c.Spec = map[string]any{"nodes": nodes}

	if err := store.Create(c); err != nil {
		t.Fatalf("store.Create(topology/%s) error = %v", name, err)
	}
}

// topologyTestTableRows returns the cells of each row of a table whose first
// header is header.
func topologyTestTableRows(output, header string) [][]string {
	var rows [][]string

	for line := range strings.Lines(output) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}

		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i, cell := range cells {
			cells[i] = strings.TrimSpace(cell)
		}

		if cells[0] != header {
			rows = append(rows, cells)
		}
	}

	return rows
}

func TestTopologyNetworkSegments(t *testing.T) {
	storetest.UseBolt(t)

	storeTopologyTestConfig(t, "lab", []any{
		map[string]any{
			"general": map[string]any{"hostname": "vm"},
			"network": map[string]any{"interfaces": []any{
				map[string]any{
					"name": "eth0", "type": "ethernet", "proto": "static", "vlan": "control",
					"address": "10.0.0.2", "mask": 24, "gateway": "10.0.0.1", "mac": "00:00:00:00:00:01", "mtu": 1500,
				},
				map[string]any{"name": "eth1", "type": "ethernet", "proto": "dhcp"},
			}},
		},
		map[string]any{
			"general": map[string]any{"hostname": "held", "do_not_boot": true},
			"network": map[string]any{"interfaces": []any{
				map[string]any{"name": "eth0", "bridge": "phenix", "vlan": "control"},
			}},
		},
		map[string]any{
			"external": true,
			"general":  map[string]any{"hostname": "hil"},
			"network": map[string]any{"interfaces": []any{
				map[string]any{"name": "eth0", "bridge": "plant", "vlan": "ics", "qinq": true},
			}},
		},
	})
	storeTopologyTestConfig(t, "bare", []any{map[string]any{"general": map[string]any{"hostname": "vm"}}})

	t.Run("table", func(t *testing.T) {
		output, err := runTopologyTestCommand("network-segments", "lab")
		if err != nil {
			t.Fatalf("network-segments returned error: %v", err)
		}

		want := [][]string{
			{
				"phenix", "control", "vm", "eth0", "ethernet", "static", "10.0.0.2/24", "10.0.0.1",
				"00:00:00:00:00:01", "1500", "false", "false", "true",
			},
			{"phenix", "control", "held", "eth0", "", "", "", "", "", "", "false", "false", "false"},
			{"phenix", "(none)", "vm", "eth1", "ethernet", "dhcp", "", "", "", "", "false", "false", "true"},
			{"plant", "ics", "hil", "eth0", "", "", "", "", "", "", "true", "true", "false"},
		}

		if diff := cmp.Diff(want, topologyTestTableRows(output, "BRIDGE")); diff != "" {
			t.Errorf("network-segments rows mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("json", func(t *testing.T) {
		output, err := runTopologyTestCommand("network-segments", "lab", "-o", "json")
		if err != nil {
			t.Fatalf("network-segments -o json returned error: %v", err)
		}

		var got struct {
			NetworkSegments []struct {
				Bridge    string           `json:"bridge"`
				VLAN      string           `json:"vlan"`
				Endpoints []map[string]any `json:"endpoints"`
			} `json:"network_segments"`
		}

		if err := json.Unmarshal([]byte(output), &got); err != nil {
			t.Fatalf("decoding network-segments -o json: %v\n%s", err, output)
		}

		keys := make([][2]string, 0, len(got.NetworkSegments))
		for _, segment := range got.NetworkSegments {
			keys = append(keys, [2]string{segment.Bridge, segment.VLAN})
		}

		if diff := cmp.Diff([][2]string{{"phenix", "control"}, {"phenix", ""}, {"plant", "ics"}}, keys); diff != "" {
			t.Errorf("network-segments -o json segments mismatch (-want +got):\n%s", diff)
		}

		// Each endpoint has every field of the API's NetworkSegmentEndpoint.
		wantFields := []string{
			"address", "external", "gateway", "hostname", "interface", "launchable", "mac", "mask", "mtu", "proto", "qinq",
			"type",
		}

		for _, segment := range got.NetworkSegments {
			for _, endpoint := range segment.Endpoints {
				fields := slices.Sorted(maps.Keys(endpoint))

				if diff := cmp.Diff(wantFields, fields); diff != "" {
					t.Errorf("network-segments -o json endpoint fields mismatch (-want +got):\n%s", diff)
				}
			}
		}
	})

	t.Run("no interfaces", func(t *testing.T) {
		output, err := runTopologyTestCommand("network-segments", "bare")
		if err != nil {
			t.Fatalf("network-segments returned error: %v", err)
		}

		if output != "No network segments\n" {
			t.Errorf("network-segments output = %q, want No network segments", output)
		}

		output, err = runTopologyTestCommand("network-segments", "bare", "-o", "json")
		if err != nil {
			t.Fatalf("network-segments -o json returned error: %v", err)
		}

		var got map[string]any
		if err := json.Unmarshal([]byte(output), &got); err != nil {
			t.Fatalf("decoding network-segments -o json: %v\n%s", err, output)
		}

		if diff := cmp.Diff(map[string]any{"network_segments": []any{}}, got); diff != "" {
			t.Errorf("network-segments -o json mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("unknown topology", func(t *testing.T) {
		if _, err := runTopologyTestCommand("network-segments", "none"); err == nil {
			t.Error("network-segments of an unknown topology succeeded, want an error")
		}
	})

	t.Run("no topology name", func(t *testing.T) {
		if _, err := runTopologyTestCommand("network-segments"); err == nil {
			t.Error("network-segments without a topology name succeeded, want an error")
		}
	})
}

func TestTopologyLaunchableVMNames(t *testing.T) {
	storetest.UseBolt(t)

	storeTopologyTestConfig(t, "lab", []any{
		map[string]any{"general": map[string]any{"hostname": "vm"}},
		map[string]any{"general": map[string]any{"hostname": "held", "do_not_boot": true}},
		map[string]any{"external": true, "general": map[string]any{"hostname": "hil"}},
		map[string]any{"type": "Router", "general": map[string]any{"hostname": "router"}},
	})
	storeTopologyTestConfig(t, "held", []any{
		map[string]any{"general": map[string]any{"hostname": "held", "do_not_boot": true}},
	})

	t.Run("table", func(t *testing.T) {
		output, err := runTopologyTestCommand("launchable-vm-names", "lab")
		if err != nil {
			t.Fatalf("launchable-vm-names returned error: %v", err)
		}

		want := [][]string{{"vm"}, {"router"}}

		if diff := cmp.Diff(want, topologyTestTableRows(output, "VM NAME")); diff != "" {
			t.Errorf("launchable-vm-names rows mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("json", func(t *testing.T) {
		output, err := runTopologyTestCommand("launchable-vm-names", "lab", "-o", "json")
		if err != nil {
			t.Fatalf("launchable-vm-names -o json returned error: %v", err)
		}

		var got map[string]any
		if err := json.Unmarshal([]byte(output), &got); err != nil {
			t.Fatalf("decoding launchable-vm-names -o json: %v\n%s", err, output)
		}

		if diff := cmp.Diff(map[string]any{"vm_names": []any{"vm", "router"}}, got); diff != "" {
			t.Errorf("launchable-vm-names -o json mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("none launchable", func(t *testing.T) {
		output, err := runTopologyTestCommand("launchable-vm-names", "held")
		if err != nil {
			t.Fatalf("launchable-vm-names returned error: %v", err)
		}

		if output != "No launchable VMs\n" {
			t.Errorf("launchable-vm-names output = %q, want No launchable VMs", output)
		}

		output, err = runTopologyTestCommand("launchable-vm-names", "held", "-o", "json")
		if err != nil {
			t.Fatalf("launchable-vm-names -o json returned error: %v", err)
		}

		var got map[string]any
		if err := json.Unmarshal([]byte(output), &got); err != nil {
			t.Fatalf("decoding launchable-vm-names -o json: %v\n%s", err, output)
		}

		if diff := cmp.Diff(map[string]any{"vm_names": []any{}}, got); diff != "" {
			t.Errorf("launchable-vm-names -o json mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("unknown topology", func(t *testing.T) {
		if _, err := runTopologyTestCommand("launchable-vm-names", "none"); err == nil {
			t.Error("launchable-vm-names of an unknown topology succeeded, want an error")
		}
	})
}
