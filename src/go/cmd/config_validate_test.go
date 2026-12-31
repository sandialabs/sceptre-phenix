package cmd

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/config"
	"phenix/store"
	"phenix/store/storetest"
)

// validateCmdExperiment is an experiment whose scenario names a host that its
// topology does not have, which a create only warns about.
const validateCmdExperiment = "apiVersion: phenix.sandia.gov/v1\nkind: Experiment\nmetadata:\n  name: lab\n" +
	"spec:\n  deployMode: all\n  topology:\n    nodes:\n    - type: VirtualMachine\n      general:\n        hostname: host-00\n" +
	"      hardware:\n        os_type: linux\n        drives:\n        - image: ubuntu.qc2\n" +
	"  scenario:\n    apps:\n    - name: app1\n      hosts:\n      - hostname: missing\n"

// config validate checks every file, prints a line for each valid config with
// its notes and warnings, prints the error of each config that failed, then
// fails. It stores nothing and changes no stored config.
func TestConfigValidate(t *testing.T) { //nolint:paralleltest // replaces the store
	storetest.UseBolt(t)

	stored, err := config.Create(config.CreateFromYAML([]byte(applyCmdTopology)), config.CreateWithValidation())
	if err != nil {
		t.Fatalf("config.Create(topology demo) error = %v", err)
	}

	dir := writeConfigFiles(t, map[string]string{
		"a-scenario.yml": applyCmdScenario,
		"b-topology.yml": applyCmdTopology,
		"c-new.yml":      strings.Replace(applyCmdTopology, "name: demo", "name: fresh", 1),
		"d-exp.yml":      validateCmdExperiment,
		"e-bad.yml": strings.Replace(
			strings.Replace(applyCmdTopology, "name: demo", "name: bad", 1),
			"os_type: linux",
			"os_type: [linux]",
			1,
		),
		"f-badname.yml":   strings.Replace(applyCmdTopology, "name: demo", "name: has/slash", 1),
		"g-broken.yml":    "kind: [\n",
		"h-reserved.yml":  strings.Replace(validateCmdExperiment, "name: lab", "name: all", 1),
		"i-not-config.md": "text\n",
	})

	files := append(configFilesIn(t, dir), writeTestBytes(t, dir, "diagram.json", exampleFile(t, builderExample)))

	stdout, stderr, err := runConfigSubcommand(t, newConfigValidateCmd(), append([]string{"validate"}, files...)...)

	if want := "6 of 10 configurations failed"; err == nil || err.Error() != want {
		t.Errorf("config validate error = %v, want %q", err, want)
	}

	if err != nil && exitCode(err) == 0 {
		t.Errorf("config validate exit code = 0, want non-zero")
	}

	wantStdout := "topology/demo valid\n  note: would update topology/demo\n" +
		"topology/fresh valid\n" +
		"scenario/demo valid\n" +
		"experiment/lab valid\n  warning: host missing in app app1 not in topology\n"
	if diff := cmp.Diff(wantStdout, stdout); diff != "" {
		t.Errorf("config validate stdout mismatch (-want +got):\n%s", diff)
	}

	for _, want := range []string{
		"g-broken.yml: error: invalid formatting",
		"i-not-config.md: error: not a .json, .yaml or .yml file",
		"diagram.json: error: " + filepath.Join(dir, "diagram.json") + " is a Builder document, not a configuration.",
		"topology/bad: error: validating config: ",
		"\n  nodes[0] \"host-00\" (line 11): ",
		"topology/has/slash: error: ",
		"experiment/all: error: ",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("config validate stderr = %q, want it to contain %q", stderr, want)
		}
	}

	if got := strings.Count(stderr, ": error: "); got != 6 {
		t.Errorf("config validate printed %d errors, want 6:\n%s", got, stderr)
	}

	configs, err := config.List("all")
	if err != nil {
		t.Fatalf("config.List(all) error = %v", err)
	}

	for _, c := range configs {
		if c.Kind == "Topology" && c.Metadata.Name == "demo" {
			if c.Metadata.Revision != stored.Metadata.Revision {
				t.Errorf("topology/demo revision after config validate = %d, want %d", c.Metadata.Revision, stored.Metadata.Revision)
			}

			continue
		}

		if c.Kind != "Role" && c.Kind != "User" {
			t.Errorf("config validate stored %s, want no new config", c.FullName())
		}
	}
}

// config validate needs a file, as an argument or with -f, refuses a
// directory, fills in the variables of -e, and checks the fields of --set.
func TestConfigValidateArgs(t *testing.T) { //nolint:paralleltest // replaces the store
	storetest.UseBolt(t)

	dir := writeConfigFiles(t, map[string]string{
		"t.yml": strings.Replace(applyCmdTopology, "name: demo", "name: ${NAME}", 1),
		"s.yml": applyCmdScenario,
		"b.yml": strings.Replace(applyCmdTopology, "os_type: linux", "os_type: [linux]", 1),
	})
	topology, scenario, bad := filepath.Join(dir, "t.yml"), filepath.Join(dir, "s.yml"), filepath.Join(dir, "b.yml")

	if _, _, err := runConfigSubcommand(t, newConfigValidateCmd(), "validate"); err == nil {
		t.Error("config validate with no file error = nil, want an error")
	}

	if _, _, err := runConfigSubcommand(t, newConfigValidateCmd(), "validate", "-f", dir); !errors.Is(err, errConfigDirectory) {
		t.Errorf("config validate -f <directory> error = %v, want errConfigDirectory", err)
	}

	stdout, stderr, err := runConfigSubcommand(t, newConfigValidateCmd(), "validate", "-f", scenario, topology, "-e", "NAME=site")
	if want := "topology/site valid\nscenario/demo valid\n"; err != nil || stderr != "" || stdout != want {
		t.Errorf("config validate -f and an argument = %q, stderr %q, %v, want %q, nil", stdout, stderr, err, want)
	}

	// --set fixes the field that fails the schema, so the file is valid
	stdout, stderr, err = runConfigSubcommand(t, newConfigValidateCmd(), "validate", bad, "--set", "spec.nodes[0].hardware.os_type=linux")
	if want := "topology/demo valid\n"; err != nil || stderr != "" || stdout != want {
		t.Errorf("config validate --set = %q, stderr %q, %v, want %q, nil", stdout, stderr, err, want)
	}
}

// A signal stops config validate before the next config. The error counts
// the configs that it checked.
func TestConfigValidateCanceled(t *testing.T) { //nolint:paralleltest // replaces the store
	storetest.UseBolt(t)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	c, err := store.DecodeConfigYAML([]byte(applyCmdTopology))
	if err != nil {
		t.Fatalf("store.DecodeConfigYAML(topology) error = %v", err)
	}

	var stdout, stderr bytes.Buffer

	err = validateConfigs(ctx, &stdout, &stderr, []fileConfig{{path: "t.yml", name: "topology/demo", config: c}})

	want := "checked 0 of 1 configurations: the command was canceled: context canceled"
	if err == nil || err.Error() != want || !errors.Is(err, context.Canceled) {
		t.Errorf("validateConfigs() error = %v, want %q that wraps context.Canceled", err, want)
	}

	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("validateConfigs() stdout = %q, stderr = %q, want both empty", stdout.String(), stderr.String())
	}
}
