package experiment

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"phenix/store"
	"phenix/types"
	v1 "phenix/types/version/v1"
	"phenix/util/file"
	"phenix/util/mm"
)

type recordingClusterFiles struct {
	file.ClusterFiles

	deleted []string
}

func (f *recordingClusterFiles) DeleteFile(path string) error {
	f.deleted = append(f.deleted, path)

	return nil
}

type headnodeMM struct {
	mm.MM

	clearErr error
}

func (headnodeMM) Headnode() string {
	return "headnode"
}

func (m headnodeMM) ClearNamespace(string) error {
	return m.clearErr
}

func TestDeleteSnapshotsDeletesInternalVMSnapshots(t *testing.T) {
	clusterFiles := new(recordingClusterFiles)
	originalClusterFiles := file.DefaultClusterFiles
	originalMM := mm.DefaultMM

	file.DefaultClusterFiles = clusterFiles //nolint:reassign // install test double
	mm.DefaultMM = headnodeMM{}             //nolint:reassign // install test double

	t.Cleanup(func() {
		file.DefaultClusterFiles = originalClusterFiles //nolint:reassign // restore default
		mm.DefaultMM = originalMM                       //nolint:reassign // restore default
	})

	external := true
	exp := types.NewExperiment(store.ConfigMetadata{Name: "test-exp"})
	exp.Spec.SetTopology(&v1.TopologySpec{
		NodesF: []*v1.Node{
			{GeneralF: &v1.General{HostnameF: "vm-one"}},
			{GeneralF: &v1.General{HostnameF: "outside"}, ExternalF: &external},
		},
	})

	if err := deleteSnapshots(exp); err != nil {
		t.Fatalf("deleting snapshots: %v", err)
	}

	want := []string{"headnode_test-exp_vm-one_snapshot"}
	if !slices.Equal(clusterFiles.deleted, want) {
		t.Fatalf("expected deleted snapshots %v, got %v", want, clusterFiles.deleted)
	}
}

func TestStopVMsDoesNotDeleteSnapshotsWhenNamespaceClearFails(t *testing.T) {
	clusterFiles := new(recordingClusterFiles)
	originalClusterFiles := file.DefaultClusterFiles
	originalMM := mm.DefaultMM

	file.DefaultClusterFiles = clusterFiles                         //nolint:reassign // install test double
	mm.DefaultMM = headnodeMM{clearErr: errors.New("clear failed")} //nolint:reassign // install test double

	t.Cleanup(func() {
		file.DefaultClusterFiles = originalClusterFiles //nolint:reassign // restore default
		mm.DefaultMM = originalMM                       //nolint:reassign // restore default
	})

	exp := types.NewExperiment(store.ConfigMetadata{Name: "test-exp"})
	exp.Spec.SetExperimentName("test-exp")
	exp.Spec.SetTopology(&v1.TopologySpec{
		NodesF: []*v1.Node{{GeneralF: &v1.General{HostnameF: "vm-one"}}},
	})

	killed, err := stopVMsAndDeleteSnapshots(exp, false, nil)
	if killed || !errors.Is(err, ErrTeardownFailed) {
		t.Fatalf("stopVMsAndDeleteSnapshots() = %t, %v, want false and an error wrapping ErrTeardownFailed", killed, err)
	}

	if len(clusterFiles.deleted) != 0 {
		t.Fatalf("expected no deleted snapshots, got %v", clusterFiles.deleted)
	}
}

// The delete of an experiment removes the startup scripts staged for the C2
// delivery to its VMs, along with their snapshots, and none of an external
// node.
func TestHookDeleteRemovesStagedStartupScripts(t *testing.T) { //nolint:paralleltest // replaces package globals
	clusterFiles := new(recordingClusterFiles)
	originalClusterFiles := file.DefaultClusterFiles
	originalMM := mm.DefaultMM

	file.DefaultClusterFiles = clusterFiles //nolint:reassign // install test double
	mm.DefaultMM = headnodeMM{}             //nolint:reassign // install test double

	t.Cleanup(func() {
		file.DefaultClusterFiles = originalClusterFiles //nolint:reassign // restore default
		mm.DefaultMM = originalMM                       //nolint:reassign // restore default
	})

	external := true
	exp := types.NewExperiment(store.ConfigMetadata{Name: "test-exp"})
	exp.Spec.SetExperimentName("test-exp")
	exp.Spec.SetBaseDir(t.TempDir())
	exp.Spec.SetTopology(&v1.TopologySpec{
		NodesF: []*v1.Node{
			{GeneralF: &v1.General{HostnameF: "vm-one"}},
			{GeneralF: &v1.General{HostnameF: "outside"}, ExternalF: &external},
		},
	})

	if err := hookDelete(t.Context(), exp, ""); err != nil {
		t.Fatalf("hookDelete() error = %v", err)
	}

	for _, want := range []string{
		"test-exp/vm-one-hostname.sh", "test-exp/vm-one-timezone.sh", "test-exp/vm-one-interfaces.sh",
		"test-exp/vm-one-domain.sh", "test-exp/vm-one-startup.txt", "test-exp/vm-one-startup.ps1", "headnode_test-exp_vm-one_snapshot",
	} {
		if !slices.Contains(clusterFiles.deleted, want) {
			t.Errorf("hookDelete() deleted %v, which lacks %s", clusterFiles.deleted, want)
		}
	}

	for _, name := range clusterFiles.deleted {
		if strings.Contains(name, "outside") {
			t.Errorf("hookDelete() deleted %s of the external node", name)
		}
	}
}
