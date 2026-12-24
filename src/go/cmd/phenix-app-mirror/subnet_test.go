package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/store"
	"phenix/types"
)

// mirrorExperiment returns an experiment with one mirror host, monitor, whose
// mirror interface IF0 has the given address ("" leaves it unset), and an
// optional mirror status subnet.
func mirrorExperiment(t *testing.T, name, address, statusSubnet string) *types.Experiment {
	t.Helper()

	iface := map[string]any{"name": "IF0", "vlan": "mirror", "type": "ethernet"}
	if address != "" {
		iface["address"] = address
		iface["mask"] = 24
		iface["proto"] = "static"
	}

	status := map[string]any{}
	if statusSubnet != "" {
		status["apps"] = map[string]any{
			"mirror": map[string]any{"tapName": "abcdefgh-mirror", "subnet": statusSubnet},
		}
	}

	doc := map[string]any{
		"metadata": map[string]any{"name": name},
		"spec": map[string]any{
			"experimentName": name,
			"baseDir":        t.TempDir(),
			"defaultBridge":  "phenix",
			"topology": map[string]any{
				"nodes": []any{
					map[string]any{
						"type":     "VirtualMachine",
						"general":  map[string]any{"hostname": "monitor"},
						"hardware": map[string]any{"os_type": "linux"},
						"network":  map[string]any{"interfaces": []any{iface}},
					},
				},
			},
			"scenario": map[string]any{
				"apps": []any{
					map[string]any{
						"name":     "mirror",
						"metadata": map[string]any{"version": "v1"},
						"hosts": []any{
							map[string]any{
								"hostname": "monitor",
								"metadata": map[string]any{"interface": "IF0", "vlans": []any{"EXP_1"}},
							},
						},
					},
				},
			},
		},
		"status": status,
	}

	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal(experiment) = %v, want nil", err)
	}

	exp, err := decodeExperiment(body)
	if err != nil {
		t.Fatalf("decodeExperiment(%s) = %v, want nil", name, err)
	}

	return exp
}

func monitorAddress(t *testing.T, exp *types.Experiment) string {
	t.Helper()

	for _, iface := range exp.Spec.Topology().FindNodeByName("monitor").Network().Interfaces() {
		if iface.Name() == "IF0" {
			return fmt.Sprintf("%s/%d", iface.Address(), iface.Mask())
		}
	}

	t.Fatal("monitor has no IF0 interface")

	return ""
}

func storeExperiment(t *testing.T, exp *types.Experiment) {
	t.Helper()

	body, err := json.Marshal(exp)
	if err != nil {
		t.Fatalf("json.Marshal(%s) = %v, want nil", exp.Metadata.Name, err)
	}

	var doc struct {
		Spec   map[string]any `json:"spec"`
		Status map[string]any `json:"status"`
	}

	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("json.Unmarshal(%s) = %v, want nil", body, err)
	}

	cfg, err := store.NewConfig("experiment/" + exp.Metadata.Name)
	if err != nil {
		t.Fatalf("store.NewConfig(%s) = %v, want nil", exp.Metadata.Name, err)
	}

	cfg.Spec, cfg.Status = doc.Spec, doc.Status

	if err := store.Create(cfg); err != nil {
		t.Fatalf("store.Create(%s) = %v, want nil", exp.Metadata.Name, err)
	}
}

func TestSensorSubnet(t *testing.T) {
	t.Parallel()

	subnet, ok := sensorSubnet(mirrorExperiment(t, "exp1", "10.248.172.254", ""))
	if !ok || subnet.String() != "10.248.172.0/24" {
		t.Errorf("sensorSubnet() = %s, %t, want 10.248.172.0/24, true", subnet, ok)
	}

	if subnet, ok := sensorSubnet(mirrorExperiment(t, "exp2", "", "")); ok {
		t.Errorf("sensorSubnet() with no address = %s, true, want false", subnet)
	}
}

func TestUsedSubnets(t *testing.T) {
	t.Parallel()

	invalid := mirrorExperiment(t, "invalid status", "", "")
	invalid.Status.SetAppStatus("mirror", map[string]any{"tapName": "x"})

	used := usedSubnets([]*types.Experiment{
		mirrorExperiment(t, "created", "10.248.171.254", ""),
		mirrorExperiment(t, "running", "10.248.172.254", "10.248.172.0/24"),
		mirrorExperiment(t, "self", "10.248.173.254", ""),
		invalid,
	}, "self")

	got := make([]string, 0, len(used))
	for _, subnet := range used {
		got = append(got, subnet.String())
	}

	if diff := cmp.Diff([]string{"10.248.171.0/24", "10.248.172.0/24", "10.248.172.0/24"}, got); diff != "" {
		t.Errorf("usedSubnets() mismatch (-want +got):\n%s", diff)
	}
}

// Experiments created before any of them is started must each get their own
// mirror network. The experiments are configured one after another; two
// configures running at the same moment can still pick the same subnet.
//
//nolint:paralleltest // uses the global store
func TestConfigureExperimentsCreatedBeforeStart(t *testing.T) {
	endpoint := "bolt://" + filepath.Join(t.TempDir(), "phenix.bdb")
	if err := store.Init(store.Endpoint(endpoint)); err != nil {
		t.Fatalf("store.Init(%s) = %v, want nil", endpoint, err)
	}

	// configure returns the address that the configure stage gives the monitor
	configure := func(name string) (*types.Experiment, string) {
		exp := mirrorExperiment(t, name, "", "")

		handled, err := runStage(slog.Default(), "configure", exp, true)
		if err != nil || !handled {
			t.Fatalf("runStage(configure) of %s = %t, %v, want true, nil", name, handled, err)
		}

		return exp, monitorAddress(t, exp)
	}

	for i := 1; i <= 4; i++ {
		name, want := fmt.Sprintf("exp%d", i), fmt.Sprintf("10.248.%d.254/24", 170+i)

		exp, got := configure(name)
		if got != want {
			t.Errorf("address of the monitor of %s = %s, want %s", name, got, want)
		}

		storeExperiment(t, exp)
	}

	if _, got := configure("exp1"); got != "10.248.171.254/24" {
		t.Errorf("address after a second configure of exp1 = %s, want its own subnet again, 10.248.171.254/24", got)
	}
}

func TestPostStartUsesConfiguredSubnet(t *testing.T) {
	t.Parallel()

	exp := mirrorExperiment(t, "exp3", "10.248.173.254", "")

	handled, err := runStage(slog.Default(), "post-start", exp, true)
	if err != nil || !handled {
		t.Fatalf("runStage(post-start) = %t, %v, want true, nil", handled, err)
	}

	var status MirrorAppStatus
	if err := exp.Status.ParseAppStatus("mirror", &status); err != nil || status.Subnet != "10.248.173.0/24" {
		t.Errorf("mirror status after post-start = %+v, %v, want the subnet 10.248.173.0/24", status, err)
	}
}

func TestRunStageReturnsStageError(t *testing.T) {
	t.Parallel()

	exp := mirrorExperiment(t, "exp1", "", "")
	exp.Spec.Scenario().Apps()[0].Hosts()[0].Metadata()["hilInterfaces"] = []any{"eth1 eth2"}

	handled, err := runStage(slog.Default(), "pre-start", exp, true)
	if !handled || err == nil || !strings.Contains(err.Error(), "executing pre-start stage") {
		t.Errorf("runStage(pre-start) = %t, %v, want true and an error on the pre-start stage", handled, err)
	}
}

func TestRunStageCleansUpWithoutStatus(t *testing.T) {
	t.Parallel()

	handled, err := runStage(slog.Default(), "cleanup", mirrorExperiment(t, "exp1", "10.248.171.254", ""), false)
	if !handled || err != nil {
		t.Errorf("runStage(cleanup) with no mirror status = %t, %v, want true, nil", handled, err)
	}
}

// The app returns the experiment unchanged for a stage that it does not use.
func TestRunStageIgnoresOtherStages(t *testing.T) {
	t.Parallel()

	for _, stage := range []string{"post-launch", "running"} {
		handled, err := runStage(slog.Default(), stage, mirrorExperiment(t, "exp1", "", ""), true)
		if handled || err != nil {
			t.Errorf("runStage(%s) = %t, %v, want false, nil", stage, handled, err)
		}
	}
}
