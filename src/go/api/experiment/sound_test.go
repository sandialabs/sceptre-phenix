package experiment

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/store/storetest"
	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	"phenix/util/notes"
)

// Start writes the sound device of each VM to the minimega script when minimega has the option. When minimega does not
// have it, or gives no answer, the VMs start without sound and the start has one warning. Start asks minimega only when
// a VM asks for a device, and not in a dry run.
func TestStartSound(t *testing.T) { //nolint:paralleltest // replaces package globals
	const probe = "vm config sound"

	var (
		old     = []*minicli.Response{mmtest.Error("head", "invalid command: `vm config sound`")}
		failing = []*minicli.Response{mmtest.Error("head", "busy")}
	)

	tests := map[string]struct {
		answer     []*minicli.Response // to the probe, nil for an empty success
		topology   string
		nodes      []string // the hardware.sound of each node, nil for one node that sets none
		advanced   string   // the sound in the advanced settings of the last node
		doNotBoot  bool     // the last node has do_not_boot
		experiment string
		dryrun     bool
		script     []string // the sound lines of the script
		probes     int
		warnings   int
		noOption   bool // the warning is errNoSoundOption
	}{
		"new minimega": {topology: "ac97", script: []string{"vm config sound ac97"}, probes: 1},
		"old minimega": {answer: old, topology: "hda", probes: 1, warnings: 1, noOption: true},
		"old minimega, first of three nodes sets none": {
			answer: old, topology: "hda", nodes: []string{"none", "", ""}, probes: 1, warnings: 1, noOption: true,
		},
		"failing probe": {answer: failing, topology: "hda", probes: 1, warnings: 1},
		"old minimega, experiment off": {
			answer: old, topology: "hda", experiment: "off",
		},
		"old minimega, no VM asks": {answer: old},
		"old minimega, advanced none": {
			answer: old, topology: "hda", advanced: "none",
		},
		"old minimega, only a node that does not boot asks": {
			answer: old, nodes: []string{"none", "hda"}, doNotBoot: true,
		},
		"old minimega, dry run": {
			answer: old, topology: "hda", dryrun: true, script: []string{"vm config sound hda"},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			storetest.Use(t)

			nodes := []any{launchNode("a", launchImage(t), nil)}
			if tc.nodes != nil {
				nodes = soundNodes(t, tc.nodes)
			}

			last := nodes[len(nodes)-1].(map[string]any) //nolint:forcetypeassert // launchNode's node

			if tc.advanced != "" {
				last["advanced"] = map[string]any{"sound": tc.advanced}
			}

			if tc.doNotBoot {
				last["general"].(map[string]any)["do_not_boot"] = true //nolint:forcetypeassert // launchNode's general
			}

			topology := map[string]any{"nodes": nodes}
			if tc.topology != "" {
				topology["sound"] = tc.topology
			}

			spec := map[string]any{"topology": topology}
			if tc.experiment != "" {
				spec["sound"] = tc.experiment
			}

			base := storeLaunchExperiment(t, spec)

			replies := defaultLaunchReplies()
			if tc.answer != nil {
				replies[probe] = tc.answer
			}

			useDeletedFiles(t)
			received := useLaunchMM(t, replies)

			mm.ForgetCluster()
			t.Cleanup(mm.ForgetCluster)

			ctx := notes.Context(t.Context(), false)

			if err := Start(ctx, StartWithName("exp"), StartWithDryRun(tc.dryrun)); err != nil {
				t.Fatalf("Start(exp) error = %v", err)
			}

			script, err := os.ReadFile(base + "/mm_files/exp.mm")
			if err != nil {
				t.Fatalf("reading the minimega script: %v", err)
			}

			var lines []string

			for line := range strings.Lines(string(script)) {
				if strings.HasPrefix(line, probe) {
					lines = append(lines, strings.TrimSpace(line))
				}
			}

			if diff := cmp.Diff(tc.script, lines, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("sound lines of the minimega script mismatch (-want +got):\n%s", diff)
			}

			if got := mmtest.Count(received(), probe); got != tc.probes {
				t.Errorf("Start(exp) sent %q %d times, want %d", probe, got, tc.probes)
			}

			warnings := notes.Warnings(ctx, true)
			if len(warnings) != tc.warnings {
				t.Fatalf("Start(exp) warnings = %v, want %d", warnings, tc.warnings)
			}

			if tc.warnings == 1 && errors.Is(warnings[0], errNoSoundOption) != tc.noOption {
				t.Errorf("Start(exp) warning = %v, want errNoSoundOption = %t", warnings[0], tc.noOption)
			}
		})
	}
}

// soundNodes returns VM nodes a, b and so on, one for each of sounds, which is its hardware.sound, "" for none.
func soundNodes(t *testing.T, sounds []string) []any {
	t.Helper()

	nodes := make([]any, 0, len(sounds))

	for i, sound := range sounds {
		node := launchNode(string(rune('a'+i)), launchImage(t), nil)

		if sound != "" {
			node["hardware"].(map[string]any)["sound"] = sound //nolint:forcetypeassert // launchNode's hardware
		}

		nodes = append(nodes, node)
	}

	return nodes
}
