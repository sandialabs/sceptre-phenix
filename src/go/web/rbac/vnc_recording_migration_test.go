package rbac

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	v1 "phenix/types/version/v1"
)

// The VNC recording migration lets the Experiment User roles and users that may start and stop VM packet captures
// start and stop the VNC recordings of the same VMs and the playback to them, on the same names, once. A custom role
// with capture permissions gains nothing, and no role gains the deletion of recordings.
//
//nolint:paralleltest // replaces the store
func TestEnsureVNCRecordingPermission(t *testing.T) {
	var (
		experiments = policy("experiments", nil, "list", "get")
		captures    = policy(capturesResource, nil, "create", "delete")
		scoped      = policy(capturesResource, []string{"exp-a/*"}, "create")
		allVMs      = policy("vms/*", nil, "*")
		listOnly    = policy(capturesResource, nil, "list")
		recordings  = func(verb string, names []string) *v1.PolicySpec { return policy(vncRecordingsResource, names, verb) }
		playback    = func(verb string, names []string) *v1.PolicySpec { return policy(vncPlaybackResource, names, verb) }
	)

	useStore(t,
		[]*v1.RoleSpec{
			role(experimentUserRole, experiments, captures),
			role("VM Admin", experiments, allVMs),
			role("Lister", listOnly),
			role("Recorder", captures, recordings("create", nil)),
			role("Capturer", experiments, captures),
		},
		[]*v1.UserSpec{
			{Username: "scoped-user", Role: role(experimentUserRole, scoped)},
			{Username: "viewer", Role: role("Viewer", experiments)},
			{Username: "custom", Role: role("Capturer", captures)},
		},
	)

	want := map[string][]*v1.PolicySpec{
		"role Experiment User": {
			experiments, captures, recordings("create", nil), recordings("update", nil), playback("create", nil),
			playback("delete", nil),
		},
		"role VM Admin":    {experiments, allVMs},
		"role Lister":      {listOnly},
		"role Recorder":    {captures, recordings("create", nil)},
		"role Capturer":    {experiments, captures},
		"user scoped-user": {scoped, recordings("create", []string{"exp-a/*"}), playback("create", []string{"exp-a/*"})},
		"user viewer":      {experiments},
		"user custom":      {captures},
	}

	for _, pass := range []string{"first", "repeated"} {
		if diff := cmp.Diff(want, migrate(t, EnsureVNCRecordingPermission)); diff != "" {
			t.Errorf("EnsureVNCRecordingPermission() %s pass: stored policies mismatch (-want +got):\n%s", pass, diff)
		}
	}
}
