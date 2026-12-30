package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/activeshadow/structs"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"

	bapi "phenix/api/builder"
	"phenix/api/experiment"
	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	bdoc "phenix/types/builder"
	ifaces "phenix/types/interfaces"
	v1 "phenix/types/version/v1"
	"phenix/util/common"
	"phenix/util/plog/plogtest"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

func TestBuilderPublishUpdatePreservesAnnotations(t *testing.T) {
	topology := builderConfig(t, builderKindTopology, "existing")
	topology.Metadata.Annotations = store.Annotations{"keep": "value"}

	digest, err := bdoc.SourceDigest(topology)
	if err != nil {
		t.Fatalf("SourceDigest returned error: %v", err)
	}

	document := bdoc.NewDocument("existing")
	document.Source = &bdoc.Source{
		Kind: bdoc.SourceKindTopology, Name: "existing", APIVersion: topology.Version,
		Digest: digest, UpdatedAt: topology.Metadata.Updated, ImportedAt: "", Topology: "", Warnings: nil,
	}

	harness := newBuilderHarness(t, topology)
	draft := createBuilderPublishDraft(t, harness, document)

	publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"existing","action":"update"}}`, http.StatusOK)

	updated, err := harness.getConfig("Topology/existing")
	if err != nil {
		t.Fatalf("updated topology missing: %v", err)
	}
	if got := updated.Metadata.Annotations["keep"]; got != "value" {
		t.Errorf("updating existing: annotation keep = %q, want %q", got, "value")
	}

	if _, err := bapi.DecodeReference(updated.Metadata.Annotations[bapi.DocumentAnnotation]); err != nil {
		t.Errorf("updating existing: DecodeReference(document annotation) returned error: %v", err)
	}
}

func TestBuilderPublishRejectsLegacyAndUnauthorizedTargets(t *testing.T) {
	legacy := builderConfig(t, builderKindTopology, "legacy")
	legacy.Metadata.Annotations = store.Annotations{bdoc.LegacyXMLAnnotation: "<mxfile/>"}

	harness := newBuilderHarness(t, legacy)
	document := bdoc.NewDocument("legacy")
	draft := createBuilderPublishDraft(t, harness, document)

	// A draft that was not imported from the legacy topology does not
	// replace it, and its diagram stays.
	_, refusal := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"legacy","action":"update"}}`, http.StatusConflict)
	if want := "topology legacy is not the source of this draft"; refusal != want {
		t.Errorf("publishing over legacy: refusal = %q, want %q", refusal, want)
	}

	if diff := cmp.Diff(store.Annotations{bdoc.LegacyXMLAnnotation: "<mxfile/>"},
		harness.configs[0].Metadata.Annotations); diff != "" {
		t.Errorf("publishing over legacy: annotations mismatch (-want +got):\n%s", diff)
	}

	role := builderRole(builderPolicy(
		[]string{"configs"},
		[]string{"*"},
		[]string{"update"},
	))
	publishBuilderDraftAs(t, harness, draft, role,
		`{"mode":"topology","topology":{"name":"new","action":"create"}}`, http.StatusForbidden)
	if harness.configWrites != 0 {
		t.Errorf("publishing new without create permission wrote %d configs, want none", harness.configWrites)
	}
}

// TestBuilderPublishReportsBroadcastWarning publishes bob's draft as alice,
// records alice as the publisher, and warns of a failed broadcast.
func TestBuilderPublishReportsBroadcastWarning(t *testing.T) {
	harness := newBuilderHarness(t)
	harness.failBroadcastKind = builderKindTopology
	draft := harness.createDraft(builderBob, "broadcast")

	response, _ := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"broadcast","action":"create"}}`, http.StatusOK)

	if messages := strings.Join(bdoc.IssueMessages(response.Warnings), " "); !strings.Contains(messages, "broadcast") {
		t.Errorf("publishing broadcast: warnings = %q, want one about the broadcast", messages)
	}

	if !slices.ContainsFunc(response.Warnings, func(warning bdoc.Issue) bool {
		return warning.Code == bdoc.CodePublishBroadcastFailed && warning.Severity == bdoc.SeverityWarning
	}) {
		t.Errorf("publishing broadcast: warnings = %+v, want a %s warning", response.Warnings, bdoc.CodePublishBroadcastFailed)
	}

	if response.Draft.Publication == nil {
		t.Error("publishing broadcast: draft publication = nil, want it recorded despite the failed broadcast")
	}

	meta := mustDraftMeta(t, harness, draft.ID)
	if meta.LastModifiedBy != builderAlice {
		t.Errorf("publishing broadcast: draft lastModifiedBy = %q, want %q", meta.LastModifiedBy, builderAlice)
	}

	switch {
	case meta.Publication == nil:
		t.Errorf("publishing broadcast: stored publication = nil, want alice as the publisher")
	case meta.Publication.PublishedBy != builderAlice:
		t.Errorf("publishing broadcast: publishedBy = %q, want %q", meta.Publication.PublishedBy, builderAlice)
	}
}

func TestBuilderPublishReportsPartialFailure(t *testing.T) {
	harness := newBuilderHarness(t)
	draft := harness.createDraft(builderAlice, "partial")
	harness.failConfigKind = builderKindTopology

	var response builderPublishResponse

	recorder := harness.doDecode(builderRequest{
		method: http.MethodPost,
		path:   "/builder/drafts/" + draft.ID + "/publish",
		body:   `{"mode":"topology","topology":{"name":"partial","action":"create"}}`,
		user:   builderAlice, ifMatch: draft.ETag,
	}, http.StatusInternalServerError, &response)
	if response.Status != bapi.PublishPartial {
		t.Errorf("publishing partial: status = %q, want %q", response.Status, bapi.PublishPartial)
	}

	if strings.Contains(recorder.Body.String(), "injected config write failure") {
		t.Errorf("publishing partial = %s, want no internal error in it", recorder.Body)
	}

	meta, err := harness.service.GetDraft(context.Background(), draft.ID)
	if err != nil {
		t.Fatalf("GetDraft returned error: %v", err)
	}

	if meta.Publication != nil {
		t.Errorf("publishing partial: draft publication = %+v, want none", meta.Publication)
	}

	if len(response.Stages) != 2 || len(response.Errors) != 1 {
		t.Fatalf("publishing partial: stages = %+v and errors = %+v, want 2 stages and 1 error", response.Stages, response.Errors)
	}

	wantStages := []builderPublishStage{
		{Name: builderPublishStageDocument, Status: "created"},
		{Name: builderPublishStageTopology, Status: bapi.PublishFailed},
	}
	if diff := cmp.Diff(wantStages, response.Stages, ignorePublishStageDetails()); diff != "" {
		t.Errorf("publishing partial: stages mismatch (-want +got):\n%s", diff)
	}

	// The error is the failed stage's message.
	wantErrors := []issueSummary{{Code: bdoc.CodePublishStageFailed, Message: response.Stages[1].Message}}
	if diff := cmp.Diff(wantErrors, issueSummaries(response.Errors)); diff != "" {
		t.Errorf("publishing partial: errors mismatch (-want +got):\n%s", diff)
	}
}

// TestBuilderPublishConflictsWithAnotherWriter answers 409, not 500, when the
// store answers the write of the topology with ErrExist or ErrNotExist, as it
// does after another writer creates or deletes it.
func TestBuilderPublishConflictsWithAnotherWriter(t *testing.T) {
	for _, cause := range []error{store.ErrExist, store.ErrNotExist} {
		harness := newBuilderHarness(t)
		harness.failConfigKind, harness.failConfigErr = builderKindTopology, cause

		response, _ := publishBuilderDraft(t, harness, harness.createDraft(builderAlice, "raced"),
			`{"mode":"topology","topology":{"name":"raced","action":"create"}}`, http.StatusConflict)

		if response.Status != bapi.PublishPartial {
			t.Errorf("publishing raced when the write answers %v: status = %q, want %q", cause, response.Status, bapi.PublishPartial)
		}
	}
}

// TestBuilderPublishReportsCleanupFailure publishes, with a warning, when the
// server cannot look for the documents that the publication supersedes.
func TestBuilderPublishReportsCleanupFailure(t *testing.T) {
	harness := newBuilderHarness(t)
	harness.records.beforeRead = func(namespace, key string) error {
		if namespace == bapi.NamespacePublished && key == "" {
			return errBuilderRecordsDown
		}

		return nil
	}

	response, _ := publishBuilderDraft(t, harness, harness.createDraft(builderAlice, "kept"),
		`{"mode":"topology","topology":{"name":"kept","action":"create"}}`, http.StatusOK)

	want := []issueSummary{{
		Code:    bdoc.CodePublishCleanupFailed,
		Message: "the publication succeeded, but the server could not remove the superseded Builder documents",
	}}
	if diff := cmp.Diff(want, issueSummaries(response.Warnings)); diff != "" {
		t.Errorf("publishing kept: warnings mismatch (-want +got):\n%s", diff)
	}
}

// ignorePublishStageDetails compares only the name and status of a stage.
func ignorePublishStageDetails() cmp.Options {
	return cmp.Options{cmpopts.IgnoreFields(builderPublishStage{}, "Message", "Config")}
}

func TestBuilderPublishReportsExperimentPartialFailure(t *testing.T) {
	harness := newBuilderHarness(t)
	harness.failExperiment = true
	draft := harness.createDraft(builderAlice, "experiment-partial")

	response, _ := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"partial-topology","action":"create"},`+
			`"experiment":{"name":"partial-experiment","action":"create"}}`, http.StatusInternalServerError)

	if response.Status != bapi.PublishPartial {
		t.Errorf("publishing partial-experiment: status = %q, want %q", response.Status, bapi.PublishPartial)
	}

	if _, err := harness.getConfig("Topology/partial-topology"); err != nil {
		t.Errorf("publishing partial-experiment: the published topology = %v, want it kept", err)
	}

	meta, err := harness.service.GetDraft(context.Background(), draft.ID)
	if err != nil {
		t.Fatalf("GetDraft returned error: %v", err)
	}

	if meta.Publication != nil {
		t.Errorf("publishing partial-experiment: draft publication = %+v, want none", meta.Publication)
	}

	wantStages := []builderPublishStage{
		{Name: builderPublishStageDocument, Status: "created"},
		{Name: builderPublishStageTopology, Status: "created"},
		{Name: builderPublishStageExperiment, Status: bapi.PublishFailed},
	}
	if diff := cmp.Diff(wantStages, response.Stages, ignorePublishStageDetails()); diff != "" {
		t.Errorf("publishing partial-experiment: stages mismatch (-want +got):\n%s", diff)
	}
}

// TestBuilderPublishFinishesAfterPartialFailure fails the experiment stage,
// then the stage that marks the draft published. Each partial answer says
// how to finish, and the same request with the same If-Match finishes the
// publication: the stages already done are skipped.
func TestBuilderPublishFinishesAfterPartialFailure(t *testing.T) {
	const body = `{"mode":"topology-experiment","topology":{"name":"resume-topology","action":"create"},` +
		`"experiment":{"name":"resume-experiment","action":"create"}}`

	injected := errors.New("injected draft write failure")
	advice := bdoc.NewIssue(bdoc.CodePublishRetryAvailable, "",
		"Publish again with the same choices to finish. The server skips the stages that are already done.")

	tests := []struct {
		name string
		// fail makes the stage fail, and returns what undoes it.
		fail       func(*builderHarness) func()
		failed     []builderPublishStage
		resumed    []builderPublishStage
		experiment int
	}{
		{
			name: "experiment stage",
			fail: func(h *builderHarness) func() {
				h.failExperiment = true

				return func() { h.failExperiment = false }
			},
			failed: []builderPublishStage{
				{Name: builderPublishStageDocument, Status: "created"},
				{Name: builderPublishStageTopology, Status: "created"},
				{Name: builderPublishStageExperiment, Status: bapi.PublishFailed},
			},
			resumed: []builderPublishStage{
				{Name: builderPublishStageDocument, Status: "created"},
				{Name: builderPublishStageTopology, Status: bapi.PublishSkipped},
				{Name: builderPublishStageExperiment, Status: "created"},
				{Name: builderPublishStageDraft, Status: "ok"},
			},
			experiment: 1,
		},
		{
			name: "draft stage",
			fail: func(h *builderHarness) func() {
				h.store.BeforeUpdate = func(namespace, _ string) error {
					if namespace == bapi.NamespaceDrafts {
						return injected
					}

					return nil
				}

				return func() { h.store.BeforeUpdate = nil }
			},
			failed: []builderPublishStage{
				{Name: builderPublishStageDocument, Status: "created"},
				{Name: builderPublishStageTopology, Status: "created"},
				{Name: builderPublishStageExperiment, Status: "created"},
				{Name: builderPublishStageDraft, Status: bapi.PublishFailed},
			},
			resumed: []builderPublishStage{
				{Name: builderPublishStageDocument, Status: "created"},
				{Name: builderPublishStageTopology, Status: bapi.PublishSkipped},
				{Name: builderPublishStageExperiment, Status: bapi.PublishSkipped},
				{Name: builderPublishStageDraft, Status: "ok"},
			},
			experiment: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			harness := newBuilderHarness(t)
			draft := harness.createDraft(builderAlice, "resume")
			undo := tt.fail(harness)

			failed, _ := publishBuilderDraft(t, harness, draft, body, http.StatusInternalServerError)

			if failed.Status != bapi.PublishPartial {
				t.Errorf("publish with the %s failing: status = %q, want %q", tt.name, failed.Status, bapi.PublishPartial)
			}

			if diff := cmp.Diff(tt.failed, failed.Stages, ignorePublishStageDetails()); diff != "" {
				t.Errorf("publish with the %s failing: stages mismatch (-want +got):\n%s", tt.name, diff)
			}

			if !slices.Contains(failed.Warnings, advice) {
				t.Errorf("publish with the %s failing: warnings = %+v, want %+v", tt.name, failed.Warnings, advice)
			}

			undo()

			// The same request, with the same If-Match: the draft did not change.
			resumed, _ := publishBuilderDraft(t, harness, draft, body, http.StatusOK)

			if resumed.Status != bapi.PublishSucceeded {
				t.Errorf("publish again after the %s failed: status = %q, want %q", tt.name, resumed.Status, bapi.PublishSucceeded)
			}

			if diff := cmp.Diff(tt.resumed, resumed.Stages, ignorePublishStageDetails()); diff != "" {
				t.Errorf("publish again after the %s failed: stages mismatch (-want +got):\n%s", tt.name, diff)
			}

			if slices.ContainsFunc(resumed.Warnings, func(issue bdoc.Issue) bool {
				return issue.Code == bdoc.CodePublishRetryAvailable
			}) {
				t.Errorf("publish again after the %s failed: warnings = %+v, want no advice to publish again", tt.name, resumed.Warnings)
			}

			// The topology and the experiment were each written once.
			if harness.configWrites != 1 || harness.experimentWrites != tt.experiment {
				t.Errorf("writes after publishing again = %d configs and %d experiments, want 1 and %d",
					harness.configWrites, harness.experimentWrites, tt.experiment)
			}

			meta, err := harness.service.GetDraft(context.Background(), draft.ID)
			if err != nil {
				t.Fatalf("GetDraft returned error: %v", err)
			}

			if meta.Publication == nil || meta.Publication.ExperimentTarget != "resume-experiment" {
				t.Errorf("draft publication after publishing again = %+v, want the experiment resume-experiment", meta.Publication)
			}
		})
	}
}

// TestBuilderPublishOffersNoRetryForChangedDraft asserts a draft that changed
// before it was marked published gets no advice to send the same request:
// its entity tag is stale.
func TestBuilderPublishOffersNoRetryForChangedDraft(t *testing.T) {
	harness := newBuilderHarness(t)
	draft := harness.createDraft(builderAlice, "changed")

	harness.store.BeforeUpdate = func(namespace, _ string) error {
		if namespace == bapi.NamespaceDrafts {
			return store.ErrRecordConflict
		}

		return nil
	}

	failed, _ := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"changed","action":"create"}}`, http.StatusConflict)

	if failed.Status != bapi.PublishPartial {
		t.Errorf("publish of a draft that changed: status = %q, want %q", failed.Status, bapi.PublishPartial)
	}

	if slices.ContainsFunc(failed.Warnings, func(issue bdoc.Issue) bool {
		return issue.Code == bdoc.CodePublishRetryAvailable
	}) {
		t.Errorf("publish of a draft that changed: warnings = %+v, want no advice to publish again", failed.Warnings)
	}
}

func TestBuilderPublishValidatesIntentBeforeWriting(t *testing.T) {
	harness := newBuilderHarness(t)
	draft := harness.createDraft(builderAlice, "invalid-intent")

	tests := []struct{ name, body string }{
		{"empty", `{}`},
		{"unknown mode", `{"mode":"unknown","topology":{"name":"topo","action":"create"}}`},
		{"delete action", `{"mode":"topology","topology":{"name":"topo","action":"delete"}}`},
		{
			"experiment in topology mode",
			`{"mode":"topology","topology":{"name":"topo","action":"create"},"experiment":{"name":"exp","action":"create"}}`,
		},
		{"unknown key", `{"mode":"topology","topology":{"name":"topo","action":"create","unexpected":true}}`},
		// Names outside the config naming rule, which the experiment would
		// otherwise refuse only after the topology is written.
		{
			"experiment name with a space",
			`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
				`"experiment":{"name":"my exp","action":"create"}}`,
		},
		{"topology name with a slash", `{"mode":"topology","topology":{"name":"topo/x","action":"create"}}`},
		// A scenario is named only for the experiment of a
		// topology-and-experiment publication, by its name alone.
		{
			"scenario in topology mode",
			`{"mode":"topology","topology":{"name":"topo","action":"create"},"scenario":{"name":"sc"}}`,
		},
		{
			"scenario with an action",
			`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
				`"scenario":{"name":"sc","action":"use"},"experiment":{"name":"exp","action":"create"}}`,
		},
		{
			"scenario name with a space",
			`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
				`"scenario":{"name":"my sc"},"experiment":{"name":"exp","action":"create"}}`,
		},
		{
			"empty scenario name",
			`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
				`"scenario":{"name":""},"experiment":{"name":"exp","action":"create"}}`,
		},
		{"topology-experiment without an experiment", `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"}}`},
		{
			"experiment with an unknown action",
			`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
				`"experiment":{"name":"exp","action":"replace"}}`,
		},
		{
			"expected digest on update",
			`{"mode":"topology","topology":{"name":"topo","action":"update","expectedDigest":"sha256:` +
				strings.Repeat("0", 64) + `"}}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			publishBuilderDraft(t, harness, draft, test.body, http.StatusBadRequest)
		})
	}

	if writes, documents := harness.configWrites, harness.store.Count(bapi.NamespacePublished); writes != 0 || documents != 0 {
		t.Errorf("invalid publish requests wrote %d configs and %d published documents, want none", writes, documents)
	}
}

// TestBuilderPublishNamesInterfacesWithoutVLAN names the first interfaces without a
// VLAN in the message the Publish dialog shows, and how many more there are.
func TestBuilderPublishNamesInterfacesWithoutVLAN(t *testing.T) {
	document := bdoc.NewDocument("no-vlan")
	document.Nodes = append(document.Nodes, bdoc.Node{
		ID: bdoc.DeviceNodeID("host"), Kind: bdoc.NodeKindDevice, Label: "host",
		Device: &bdoc.Device{
			Hostname: "host",
			Spec: map[string]any{
				"type":    "VirtualMachine",
				"general": map[string]any{"hostname": "host"},
				"network": map[string]any{"interfaces": []any{
					map[string]any{"name": "eth0", "vlan": ""},
					map[string]any{"name": ""},
					map[string]any{"name": "eth0"},
					map[string]any{"name": "eth1", "vlan": "  "},
					map[string]any{"name": "eth2"},
					map[string]any{"name": "eth3", "vlan": "EXP"},
				}},
			},
			Interfaces: []bdoc.InterfaceHandle{},
		},
	})

	harness := newBuilderHarness(t)
	draft := createBuilderPublishDraft(t, harness, document)

	_, body := publishBuilderDraftAs(t, harness, draft, nil,
		`{"mode":"topology","topology":{"name":"no-vlan","action":"create"}}`, http.StatusUnprocessableEntity)

	const fix = " has no VLAN: connect it to a network, or enter a VLAN for it"

	want := `cannot publish topology no-vlan: ` +
		`Interface "eth0" (#1) of device "host"` + fix + `. ` +
		`Interface #2 of device "host"` + fix + `. ` +
		`Interface "eth0" (#3) of device "host"` + fix + `. ` +
		`2 more interfaces have no VLAN`
	if diff := cmp.Diff(want, body.Message); diff != "" {
		t.Errorf("publishing no-vlan: message mismatch (-want +got):\n%s", diff)
	}

	// The cause still lists every one.
	if !strings.Contains(body.Cause, `interface "eth2" of device "host"`+fix) {
		t.Errorf("publishing no-vlan: cause = %q, want it to name eth2", body.Cause)
	}

	if writes, documents := harness.configWrites, harness.store.Count(bapi.NamespacePublished); writes != 0 || documents != 0 {
		t.Errorf("publishing no-vlan wrote %d configs and %d published documents, want none", writes, documents)
	}
}

// TestBuilderPublishNamesSharedAddresses names the first IP or MAC addresses that
// interfaces share, however each is written.
func TestBuilderPublishNamesSharedAddresses(t *testing.T) {
	document := bdoc.NewDocument("shared")

	for _, host := range []struct{ name, separator, prefix string }{{"aa", ":", ""}, {"bb", "-", "/24"}} {
		mac := func(last string) string {
			return strings.Join([]string{"00", "00", "00", "00", "00", last}, host.separator)
		}

		document.Nodes = append(document.Nodes, bdoc.Node{
			ID: bdoc.DeviceNodeID(host.name), Kind: bdoc.NodeKindDevice, Label: host.name,
			Device: &bdoc.Device{
				Hostname: host.name,
				Spec: map[string]any{
					"type":    "VirtualMachine",
					"general": map[string]any{"hostname": host.name},
					"network": map[string]any{"interfaces": []any{
						map[string]any{
							"name": "eth0", "vlan": "EXP", "proto": "static",
							"address": "10.0.0.1" + host.prefix, "mac": mac("01"),
						},
						map[string]any{
							"name": "eth1", "vlan": "EXP", "proto": "static",
							"address": "10.0.0.2" + host.prefix, "mac": mac("02"),
						},
					}},
				},
				Interfaces: []bdoc.InterfaceHandle{},
			},
		})
	}

	harness := newBuilderHarness(t)
	draft := createBuilderPublishDraft(t, harness, document)

	_, body := publishBuilderDraftAs(t, harness, draft, nil,
		`{"mode":"topology","topology":{"name":"shared","action":"create"}}`, http.StatusUnprocessableEntity)

	users := func(name string) string {
		return `interface "` + name + `" of device "aa" and interface "` + name + `" of device "bb"`
	}

	want := `cannot publish topology shared: ` +
		`IP address 10.0.0.1 on VLAN "EXP" is used by ` + users("eth0") + `. ` +
		`MAC address 00:00:00:00:00:01 on VLAN "EXP" is used by ` + users("eth0") + `. ` +
		`IP address 10.0.0.2 on VLAN "EXP" is used by ` + users("eth1") + `. ` +
		`1 more duplicate address`
	if diff := cmp.Diff(want, body.Message); diff != "" {
		t.Errorf("publishing shared: message mismatch (-want +got):\n%s", diff)
	}

	// The cause still lists every one.
	if !strings.Contains(body.Cause, `MAC address 00:00:00:00:00:02 on VLAN "EXP" is used by `+users("eth1")) {
		t.Errorf("publishing shared: cause = %q, want it to name the second MAC address", body.Cause)
	}

	if writes, documents := harness.configWrites, harness.store.Count(bapi.NamespacePublished); writes != 0 || documents != 0 {
		t.Errorf("publishing shared wrote %d configs and %d published documents, want none", writes, documents)
	}
}

func TestBuilderPublishRejectsStaleSource(t *testing.T) {
	source := builderConfig(t, builderKindTopology, "source")

	digest, err := bdoc.SourceDigest(source)
	if err != nil {
		t.Fatalf("SourceDigest returned error: %v", err)
	}

	document := bdoc.NewDocument("generated")
	document.Source = &bdoc.Source{
		Kind: bdoc.SourceKindTopology, Name: "source", APIVersion: source.Version,
		Digest: digest, UpdatedAt: source.Metadata.Updated, ImportedAt: "", Topology: "", Warnings: nil,
	}

	harness := newBuilderHarness(t, source)
	draft := createBuilderPublishDraft(t, harness, document)
	harness.configs[0].Spec["changed"] = true

	const (
		create = `{"mode":"topology","topology":{"name":"generated","action":"create"}}`
		dryRun = `{"mode":"topology","topology":{"name":"generated","action":"create"},"dryRun":true}`
	)

	want := bdoc.Issue{
		Code: bdoc.CodePublishSourceChanged, Severity: bdoc.SeverityError,
		Message: "topology source changed on the server after this diagram was made from it, " +
			"so the diagram cannot be published under any name. " +
			"Import it again or open its published diagram, then copy your changes to the new draft",
	}

	// The Publish dialog warns of the refusal from the dry run, before Publish is selected.
	recorder, preview := previewBuilderDraft(t, harness, draft, nil, dryRun)
	if recorder.Code != http.StatusOK {
		t.Fatalf("dry run from a stale source: status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body)
	}

	if diff := cmp.Diff([]bdoc.Issue{want}, preview.Errors); diff != "" {
		t.Errorf("dry run from a stale source: errors mismatch (-want +got):\n%s", diff)
	}

	_, refusal := publishBuilderDraftAs(t, harness, draft, nil, create, http.StatusConflict)
	if refusal.Code != string(want.Code) || refusal.Message != want.Message {
		t.Errorf("publishing from a stale source: refusal = %s %q, want %s %q",
			refusal.Code, refusal.Message, want.Code, want.Message)
	}

	if writes, documents := harness.configWrites, harness.store.Count(bapi.NamespacePublished); writes != 0 || documents != 0 {
		t.Errorf("publishing from a stale source wrote %d configs and %d published documents, want none", writes, documents)
	}
}

// TestBuilderPublishAnnotatesListedScenarios adds the topology to the topology
// annotation of each listed scenario that does not name it exactly, in either mode.
func TestBuilderPublishAnnotatesListedScenarios(t *testing.T) {
	for mode, body := range map[string]string{
		"topology": `{"mode":"topology","topology":{"name":"topo","action":"create"}}`,
		"topology-experiment": `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
			`"experiment":{"name":"exp","action":"create"}}`,
	} {
		t.Run(mode, func(t *testing.T) {
			harness := newBuilderHarness(t,
				namedScenario(t, "sc-a", "other , other"),
				namedScenario(t, "sc-b", ""),
				namedScenario(t, "sc-c", "topo-old, topo"),
				namedScenario(t, "sc-d", "topology2,xtopo"),
			)

			document := bdoc.NewDocument("annotated")
			document.Scenarios = []string{"sc-a", "sc-b", "sc-c", "sc-d"}
			draft := createBuilderPublishDraft(t, harness, document)

			response, _ := publishBuilderDraft(t, harness, draft, body, http.StatusOK)

			for name, want := range map[string]string{
				"sc-a": "other , other,topo", "sc-b": "topo", "sc-c": "topo-old, topo", "sc-d": "topology2,xtopo,topo",
			} {
				scenario, err := harness.getConfig("Scenario/" + name)
				if err != nil {
					t.Errorf("getConfig(Scenario/%s) returned error: %v", name, err)

					continue
				}

				if got := scenario.Metadata.Annotations["topology"]; got != want {
					t.Errorf("scenario %s topology annotation = %q, want %q", name, got, want)
				}

				if got := scenario.Metadata.Annotations["keep"]; got != "yes" {
					t.Errorf("scenario %s keep annotation = %q, want %q", name, got, "yes")
				}
			}

			// The topology and the three scenarios that changed.
			if harness.configWrites != 4 {
				t.Errorf("publishing topo: config writes = %d, want 4", harness.configWrites)
			}

			stage := builderStageNamed(t, response, builderPublishStageScenario)
			want := builderPublishStage{
				Name: builderPublishStageScenario, Status: "updated", Config: "",
				Message: "added topology topo to scenarios sc-a, sc-b, sc-d, and scenario sc-c already names it",
			}
			if diff := cmp.Diff(want, stage); diff != "" {
				t.Errorf("publishing topo: scenario stage mismatch (-want +got):\n%s", diff)
			}

			if response.Scenario != nil {
				t.Errorf("publishing topo: scenario = %+v, want none: no experiment scenario was picked", response.Scenario)
			}
		})
	}
}

// TestBuilderPublishScenarioStageReports names the scenario it annotates, and
// skips the stage when every scenario names the topology already.
func TestBuilderPublishScenarioStageReports(t *testing.T) {
	for name, test := range map[string]struct {
		configs []store.Config
		listed  []string
		want    builderPublishStage
	}{
		"one scenario": {
			configs: []store.Config{namedScenario(t, "sc", "")},
			listed:  []string{"sc"},
			want: builderPublishStage{
				Name: builderPublishStageScenario, Status: "updated", Config: "Scenario/sc",
				Message: "added topology topo to scenario sc",
			},
		},
		"every scenario names the topology": {
			configs: []store.Config{namedScenario(t, "sc-a", "topo"), namedScenario(t, "sc-b", "a,topo")},
			listed:  []string{"sc-a", "sc-b"},
			want: builderPublishStage{
				Name: builderPublishStageScenario, Status: bapi.PublishSkipped, Config: "",
				Message: "scenarios sc-a, sc-b already name topology topo",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			harness := newBuilderHarness(t, test.configs...)

			document := bdoc.NewDocument("reported")
			document.Scenarios = test.listed
			draft := createBuilderPublishDraft(t, harness, document)

			response, _ := publishBuilderDraft(t, harness, draft,
				`{"mode":"topology","topology":{"name":"topo","action":"create"}}`, http.StatusOK)

			if diff := cmp.Diff(test.want, builderStageNamed(t, response, builderPublishStageScenario)); diff != "" {
				t.Errorf("publishing topo: scenario stage mismatch (-want +got):\n%s", diff)
			}
		})
	}

	// A draft that lists no scenario has no scenario stage.
	harness := newBuilderHarness(t, namedScenario(t, "sc", ""))
	draft := harness.createDraft(builderAlice, "plain")

	response, _ := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"plain","action":"create"}}`, http.StatusOK)

	if slices.ContainsFunc(response.Stages, func(stage builderPublishStage) bool {
		return stage.Name == builderPublishStageScenario
	}) {
		t.Errorf("publishing plain: stages = %+v, want no scenario stage", response.Stages)
	}

	scenario, err := harness.getConfig("Scenario/sc")
	if err != nil {
		t.Fatalf("getConfig(Scenario/sc) returned error: %v", err)
	}

	if got := scenario.Metadata.Annotations["topology"]; got != "" {
		t.Errorf("publishing plain: unlisted scenario sc topology annotation = %q, want none", got)
	}
}

// TestBuilderPublishRefusesScenarioProblems refuses, before any write, a scenario
// that is missing, hidden or not updatable, and an unlisted experiment scenario.
func TestBuilderPublishRefusesScenarioProblems(t *testing.T) {
	everything := []string{"list", "get", "create", "update", "delete"}
	others := builderPolicy([]string{"topologies", "experiments", "scenarios", "schemas"}, []string{"*"}, everything)
	allTargets := builderPolicy([]string{"configs"}, []string{"*", "Topology/*", "Experiment/*"}, everything)

	hidden := builderRole(
		allTargets, others,
		builderPolicy([]string{"configs"}, []string{"Scenario/sc"}, everything),
	)
	unlisted := builderRole(
		allTargets,
		builderPolicy([]string{"topologies", "experiments", "schemas"}, []string{"*"}, everything),
		builderPolicy([]string{"configs"}, []string{"Scenario/*"}, everything),
		builderPolicy([]string{"scenarios"}, []string{"sc"}, everything),
	)
	readOnly := builderRole(
		allTargets, others,
		builderPolicy([]string{"configs"}, []string{"Scenario/*"}, []string{"list", "get"}),
	)

	invalid := namedScenario(t, "invalid", "")
	invalid.Spec = map[string]any{"apps": "none"}

	experiment := `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
		`"scenario":{"name":"%s"},"experiment":{"name":"exp","action":"create"}}`

	for name, test := range map[string]struct {
		listed []string
		role   *rbac.Role
		body   string
		status int
		want   string
	}{
		"missing": {
			listed: []string{"sc", "gone"}, body: fmt.Sprintf(experiment, "sc"),
			status: http.StatusUnprocessableEntity, want: "scenario gone does not exist",
		},
		"hidden": {
			listed: []string{"sc", "secret"}, role: hidden, body: fmt.Sprintf(experiment, "sc"),
			status: http.StatusUnprocessableEntity, want: "scenario secret does not exist",
		},
		"hidden from the scenarios list": {
			listed: []string{"sc", "secret"}, role: unlisted, body: fmt.Sprintf(experiment, "sc"),
			status: http.StatusUnprocessableEntity, want: "scenario secret does not exist",
		},
		"invalid": {
			listed: []string{"sc", "invalid"}, body: fmt.Sprintf(experiment, "sc"),
			status: http.StatusUnprocessableEntity, want: "scenario invalid is not valid",
		},
		"not updatable": {
			listed: []string{"sc"}, role: readOnly,
			body:   `{"mode":"topology","topology":{"name":"topo","action":"create"}}`,
			status: http.StatusForbidden, want: "adding topology topo to scenario sc: user alice does not have permission",
		},
		"not listed": {
			listed: []string{"sc"}, body: fmt.Sprintf(experiment, "secret"),
			status: http.StatusUnprocessableEntity, want: "scenario secret is not in this diagram",
		},
		"listed by none": {
			listed: nil, body: fmt.Sprintf(experiment, "sc"),
			status: http.StatusUnprocessableEntity, want: "scenario sc is not in this diagram",
		},
	} {
		t.Run(name, func(t *testing.T) {
			harness := newBuilderHarness(t, namedScenario(t, "sc", "other"), namedScenario(t, "secret", ""), invalid)

			document := bdoc.NewDocument("refused")
			document.Scenarios = test.listed
			draft := createBuilderPublishDraft(t, harness, document)

			_, refusal := publishBuilderDraftAs(t, harness, draft, test.role, test.body, test.status)
			if !strings.Contains(refusal.Message, test.want) {
				t.Errorf("publish %s: refusal = %q, want it to say %q", test.body, refusal.Message, test.want)
			}

			if configs, experiments, documents := harness.configWrites, harness.experimentWrites,
				harness.store.Count(bapi.NamespacePublished); configs != 0 || experiments != 0 || documents != 0 {
				t.Errorf("publish %s wrote %d configs, %d experiments and %d published documents, want none",
					test.body, configs, experiments, documents)
			}
		})
	}

	// A scenario that names the topology already needs no update permission.
	harness := newBuilderHarness(t, namedScenario(t, "sc", "topo"))

	document := bdoc.NewDocument("annotated")
	document.Scenarios = []string{"sc"}
	draft := createBuilderPublishDraft(t, harness, document)

	publishBuilderDraftAs(t, harness, draft, readOnly,
		`{"mode":"topology","topology":{"name":"topo","action":"create"}}`, http.StatusOK)
}

// namedScenario returns a Scenario config with one app, the topology annotation
// topologies (left out when empty) and the annotation keep.
func namedScenario(t *testing.T, name, topologies string) store.Config {
	t.Helper()

	scenario, err := store.NewConfig("Scenario/" + name)
	if err != nil {
		t.Fatalf("NewConfig returned error: %v", err)
	}

	scenario.Version = builderScenarioVersion
	scenario.Spec = map[string]any{"apps": []any{map[string]any{"name": name + "-app"}}}
	scenario.Metadata.Annotations = store.Annotations{"keep": "yes"}

	if topologies != "" {
		scenario.Metadata.Annotations["topology"] = topologies
	}

	return *scenario
}

// builderStageNamed returns the stage of a publish response named name.
func builderStageNamed(t *testing.T, response builderPublishResponse, name string) builderPublishStage {
	t.Helper()

	for _, stage := range response.Stages {
		if stage.Name == name {
			return stage
		}
	}

	t.Fatalf("stages = %+v, want a %s stage", response.Stages, name)

	return builderPublishStage{Name: "", Status: "", Message: "", Config: ""}
}

func TestBuilderPublishRejectsUnrelatedExperimentUpdate(t *testing.T) {
	experiment := builderConfig(t, kindExperiment, "existing-exp")
	harness := newBuilderHarness(t, experiment)
	draft := harness.createDraft(builderAlice, "unrelated")

	publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"new-topology","action":"create"},`+
			`"experiment":{"name":"existing-exp","action":"update"}}`, http.StatusConflict)
	if writes, documents := harness.configWrites, harness.store.Count(bapi.NamespacePublished); writes != 0 || documents != 0 {
		t.Errorf("updating unrelated existing-exp wrote %d configs and %d published documents, want none", writes, documents)
	}
}

func TestBuilderPublishRejectsRunningExperimentUpdateBeforeWriting(t *testing.T) {
	experiment := builderConfig(t, kindExperiment, "running-exp")
	experiment.Spec = map[string]any{
		"topology": map[string]any{"nodes": []any{}},
		"vlans":    map[string]any{"aliases": map[string]any{"old": 100}},
	}
	experiment.Status = map[string]any{"startTime": "2026-01-01T00:00:00Z"}
	experiment.Metadata.Annotations = store.Annotations{"topology": "source-topology"}

	digest, err := bdoc.SourceDigest(experiment)
	if err != nil {
		t.Fatalf("SourceDigest returned error: %v", err)
	}

	document := bdoc.NewDocument("running")
	document.Source = &bdoc.Source{
		Kind: bdoc.SourceKindExperiment, Name: "running-exp", APIVersion: experiment.Version,
		Digest: digest, UpdatedAt: experiment.Metadata.Updated, ImportedAt: "",
		Topology: "source-topology", Warnings: nil,
	}

	harness := newBuilderHarness(t, experiment)
	draft := createBuilderPublishDraft(t, harness, document, "Experiment/running-exp")

	publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"source-topology","action":"create"},`+
			`"experiment":{"name":"running-exp","action":"update"}}`, http.StatusConflict)
	if writes, documents := harness.configWrites, harness.store.Count(bapi.NamespacePublished); writes != 0 || documents != 0 {
		t.Errorf("updating running-exp wrote %d configs and %d published documents, want none", writes, documents)
	}
}

func TestBuilderPublishUpdatesSourceExperiment(t *testing.T) {
	experiment := builderConfig(t, kindExperiment, "source-exp")
	experiment.Spec = map[string]any{
		"topology": map[string]any{"nodes": []any{}},
		"vlans":    map[string]any{"aliases": map[string]any{}},
		"sound":    "off",
	}
	experiment.Metadata.Annotations = store.Annotations{"topology": "source-topology", "keep": "yes"}

	digest, err := bdoc.SourceDigest(experiment)
	if err != nil {
		t.Fatalf("SourceDigest returned error: %v", err)
	}

	document := bdoc.NewDocument("experiment-update")
	document.Source = &bdoc.Source{
		Kind: bdoc.SourceKindExperiment, Name: "source-exp", APIVersion: experiment.Version,
		Digest: digest, UpdatedAt: experiment.Metadata.Updated, ImportedAt: "",
		Topology: "source-topology", Warnings: nil,
	}

	// The schema allows a string for memory, which phenix decodes weakly, and
	// so does the update.
	spec := includeNode("host")
	spec["hardware"].(map[string]any)["memory"] = "4096"
	document.Nodes = append(document.Nodes, bdoc.Node{
		ID: bdoc.DeviceNodeID("host"), Kind: bdoc.NodeKindDevice, Label: "host",
		Device: &bdoc.Device{Hostname: "host", Spec: spec, Interfaces: []bdoc.InterfaceHandle{}},
	})

	harness := newBuilderHarness(t, experiment)
	draft := createBuilderPublishDraft(t, harness, document, "Experiment/source-exp")

	publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"source-topology","action":"create"},`+
			`"experiment":{"name":"source-exp","action":"update"}}`, http.StatusOK)

	updated, err := harness.getConfig("Experiment/source-exp")
	if err != nil {
		t.Fatalf("updated experiment missing: %v", err)
	}
	for key, want := range map[string]string{"topology": "source-topology", "keep": "yes"} {
		if got := updated.Metadata.Annotations[key]; got != want {
			t.Errorf("updating source-exp: annotation %s = %q, want %q", key, got, want)
		}
	}

	if got := updated.Spec["sound"]; got != "off" {
		t.Errorf("updating source-exp: sound = %v, want off", got)
	}

	exp, err := types.DecodeExperimentFromConfig(*updated)
	if err != nil {
		t.Fatalf("DecodeExperimentFromConfig returned error: %v", err)
	}

	switch node := exp.Spec.Topology().FindNodeByName("host"); {
	case node == nil:
		t.Errorf("updating source-exp: node host = nil, want it with 4096 MB of memory")
	case node.Hardware().Memory() != 4096:
		t.Errorf("updating source-exp: node host memory = %d, want 4096", node.Hardware().Memory())
	}
}

// builderScenarioVersion is the apiVersion of the Scenario configs the tests
// store, the latest phenix stores scenarios at.
const builderScenarioVersion = "phenix.sandia.gov/v2"

// scenarioConfig returns a Scenario config named "sc" with the given spec.
func scenarioConfig(t *testing.T, spec map[string]any) *store.Config {
	t.Helper()

	scenario, err := store.NewConfig("Scenario/sc")
	if err != nil {
		t.Fatalf("NewConfig returned error: %v", err)
	}

	scenario.Version = builderScenarioVersion
	scenario.Spec = spec

	return scenario
}

// TestBuilderPublishExperimentUsesPickedScenario creates the experiment with the
// picked scenario, after the topology was added to both.
func TestBuilderPublishExperimentUsesPickedScenario(t *testing.T) {
	harness := newBuilderHarness(t, namedScenario(t, "sc-a", ""), namedScenario(t, "sc-b", "other"))

	document := bdoc.NewDocument("picked")
	document.Scenarios = []string{"sc-a", "sc-b"}
	draft := createBuilderPublishDraft(t, harness, document)

	response, _ := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},`+
			`"scenario":{"name":"sc-b"},"experiment":{"name":"exp","action":"create"}}`, http.StatusOK)

	created, err := harness.getConfig("Experiment/exp")
	if err != nil {
		t.Fatalf("experiment missing: %v", err)
	}

	if got := created.Metadata.Annotations["scenario"]; got != "sc-b" {
		t.Errorf("publishing exp with sc-b: scenario annotation = %q, want %q", got, "sc-b")
	}

	if harness.experimentWrites != 1 {
		t.Errorf("publishing exp with sc-b: experiment writes = %d, want 1", harness.experimentWrites)
	}

	if response.Scenario == nil || response.Scenario.Name != "sc-b" {
		t.Errorf("publishing exp with sc-b: scenario = %+v, want sc-b", response.Scenario)
	}

	meta, err := harness.service.GetDraft(context.Background(), draft.ID)
	if err != nil {
		t.Fatalf("GetDraft returned error: %v", err)
	}

	if meta.Publication == nil || meta.Publication.ScenarioTarget != "sc-b" {
		t.Errorf("publishing exp with sc-b: draft publication = %+v, want scenario target sc-b", meta.Publication)
	}

	// The scenarios are annotated before the experiment, which phenix creates only
	// with a scenario that names its topology.
	names := make([]string, len(response.Stages))
	for i, stage := range response.Stages {
		names[i] = stage.Name
	}

	if want := []string{"document", "topology", "scenario", "experiment", "draft"}; !slices.Equal(names, want) {
		t.Errorf("publishing exp with sc-b: stages = %q, want %q", names, want)
	}
}

// TestBuilderExperimentScenarioRoundTrip imports an experiment with a stored
// scenario and publishes it back with that scenario, then with none.
func TestBuilderExperimentScenarioRoundTrip(t *testing.T) {
	stored := scenarioConfig(t, map[string]any{
		"apps": []any{map[string]any{"name": "app", "metadata": map[string]any{"k": "v"}}},
	})

	experiment := builderConfig(t, kindExperiment, "exp")
	experiment.Spec = map[string]any{
		"topology": map[string]any{"nodes": []any{}},
		"vlans":    map[string]any{"aliases": map[string]any{}},
		"scenario": map[string]any{"apps": []any{map[string]any{
			"name": "old-app", "disabled": false,
		}}},
	}
	experiment.Metadata.Annotations = store.Annotations{"topology": "topo", "scenario": "sc"}

	harness := newBuilderHarness(t, experiment, *stored)
	document, warnings := postBuilderGenerate(t, harness, nil, `{"source":"Experiment/exp"}`)

	if !slices.Equal(document.Scenarios, []string{"sc"}) {
		t.Errorf("generating from exp: scenarios = %q with warnings %q, want [sc]", document.Scenarios, warnings)
	}

	// A device added in the editor, so the update has a topology to write.
	document.Nodes = append(document.Nodes, bdoc.Node{
		ID: bdoc.DeviceNodeID("host"), Kind: bdoc.NodeKindDevice, Label: "host",
		Device: &bdoc.Device{Hostname: "host", Spec: includeNode("host"), Interfaces: []bdoc.InterfaceHandle{}},
	})

	draft := createBuilderPublishDraft(t, harness, document, "Experiment/exp")
	response, _ := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},`+
			`"scenario":{"name":"sc"},"experiment":{"name":"exp","action":"update"}}`, http.StatusOK)

	updated, err := harness.getConfig("Experiment/exp")
	if err != nil {
		t.Fatalf("experiment missing: %v", err)
	}

	if got := updated.Metadata.Annotations["scenario"]; got != "sc" {
		t.Errorf("publishing exp with sc: scenario annotation = %q, want %q", got, "sc")
	}

	if apps := experimentAppNames(t, updated); !slices.Equal(apps, []string{"app"}) {
		t.Errorf("publishing exp with sc: apps = %q, want the stored scenario's [app]", apps)
	}

	scenario, err := harness.getConfig("Scenario/sc")
	if err != nil {
		t.Fatalf("getConfig(Scenario/sc) returned error: %v", err)
	}

	if got := scenario.Metadata.Annotations["topology"]; got != "topo" {
		t.Errorf("publishing exp with sc: scenario sc topology annotation = %q, want %q", got, "topo")
	}

	// Published again without a scenario, the experiment has none.
	publishBuilderDraft(t, harness, response.Draft,
		`{"mode":"topology-experiment","topology":{"name":"topo","action":"update"},`+
			`"experiment":{"name":"exp","action":"update"}}`, http.StatusOK)

	cleared, err := harness.getConfig("Experiment/exp")
	if err != nil {
		t.Fatalf("experiment missing: %v", err)
	}

	if got, ok := cleared.Metadata.Annotations["scenario"]; ok {
		t.Errorf("publishing exp without a scenario: scenario annotation = %q, want none", got)
	}

	if apps := experimentAppNames(t, cleared); len(apps) != 0 {
		t.Errorf("publishing exp without a scenario: apps = %q, want none", apps)
	}
}

// TestBuilderPublishUnchangedExperimentImport imports an experiment as phenix
// stores it, with the Init defaults, and publishes it back unchanged. The
// import drops the defaults, but the update is already applied.
func TestBuilderPublishUnchangedExperimentImport(t *testing.T) {
	experiment := phenixStoredExperiment(t, "exp", "topo", map[string]any{
		"topology": map[string]any{"nodes": []any{includeNode("host"), includeNode("web")}},
		"vlans":    map[string]any{"aliases": map[string]any{"EXP": 101}},
	})

	harness := newBuilderHarness(t, experiment)
	document, warnings := postBuilderGenerate(t, harness, nil, `{"source":"Experiment/exp"}`)
	draft := createBuilderPublishDraft(t, harness, document, "Experiment/exp")

	response, _ := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},`+
			`"experiment":{"name":"exp","action":"update"}}`, http.StatusOK)

	if stage := builderStageNamed(t, response, builderPublishStageExperiment); stage.Status != bapi.PublishSkipped {
		t.Errorf("publishing the unchanged import of exp (warnings %q): experiment stage = %+v, want it skipped",
			warnings, stage)
	}

	stored, err := harness.getConfig("Experiment/exp")
	if err != nil {
		t.Fatalf("experiment missing: %v", err)
	}

	if diff := cmp.Diff(experiment.Spec, builderJSONValue(t, stored.Spec)); diff != "" {
		t.Errorf("publishing the unchanged import of exp: experiment spec mismatch (-want +got):\n%s", diff)
	}

	// A changed device is not applied yet.
	document.Nodes[0].Device.Spec["hardware"].(map[string]any)["memory"] = 2048
	changed := createBuilderPublishDraft(t, harness, document, "Experiment/exp")

	response, _ = publishBuilderDraft(t, harness, changed,
		`{"mode":"topology-experiment","topology":{"name":"topo","action":"update"},`+
			`"experiment":{"name":"exp","action":"update"}}`, http.StatusOK)

	if stage := builderStageNamed(t, response, builderPublishStageExperiment); stage.Status != "updated" {
		t.Errorf("publishing exp with 2048 MB of memory: experiment stage = %+v, want it updated", stage)
	}
}

// phenixStoredExperiment returns experiment name of topology as phenix stores
// it: it runs Init on spec, and stores every field (see hookCreate in
// api/experiment).
func phenixStoredExperiment(t *testing.T, name, topology string, spec map[string]any) store.Config {
	t.Helper()

	config := builderConfig(t, kindExperiment, name)
	config.Metadata.Annotations = store.Annotations{"topology": topology}
	config.Spec = spec
	config.Spec["experimentName"] = name

	exp, err := types.DecodeExperimentFromConfig(config)
	if err != nil {
		t.Fatalf("DecodeExperimentFromConfig returned error: %v", err)
	}

	if err := exp.Spec.Init(); err != nil {
		t.Fatalf("ExperimentSpec.Init returned error: %v", err)
	}

	config.Spec = builderJSONValue(t, structs.MapDefaultCase(exp.Spec, structs.CASESNAKE)).(map[string]any)

	return config
}

// experimentAppNames returns the names of the scenario apps an experiment
// config holds.
func experimentAppNames(t *testing.T, config *store.Config) []string {
	t.Helper()

	exp, err := types.DecodeExperimentFromConfig(*config)
	if err != nil {
		t.Fatalf("DecodeExperimentFromConfig returned error: %v", err)
	}

	var names []string

	if exp.Spec.Scenario() != nil {
		for _, app := range exp.Spec.Scenario().Apps() {
			names = append(names, app.Name())
		}
	}

	return names
}

// TestBuilderGenerateExperimentScenario lists an experiment's scenario only when
// the caller may list its config, and warns otherwise.
func TestBuilderGenerateExperimentScenario(t *testing.T) {
	stored := scenarioConfig(t, map[string]any{"apps": []any{map[string]any{"name": "app"}}})

	experiment := builderConfig(t, kindExperiment, "exp")
	experiment.Spec = map[string]any{
		"topology": map[string]any{"nodes": []any{}},
		"vlans":    map[string]any{"aliases": map[string]any{}},
		"scenario": map[string]any{"apps": []any{map[string]any{"name": "embedded-app"}}},
	}
	experiment.Metadata.Annotations = store.Annotations{"topology": "topo", "scenario": "sc"}

	content, err := json.Marshal(experiment)
	if err != nil {
		t.Fatalf("encoding the experiment file: %v", err)
	}

	upload := builderJSON(t, map[string]string{"content": string(content)})

	hidden := builderRole(
		builderPolicy([]string{"configs"}, []string{"*", "*/*"}, []string{"list", "get", "create"}),
		builderPolicy([]string{"experiments"}, []string{"*"}, []string{"list"}),
	)

	unlisted := builderRole(
		builderPolicy([]string{"configs"}, []string{"*", "*/*"}, []string{"get", "create"}),
		builderPolicy([]string{"configs"}, []string{"Experiment/*"}, []string{"list"}),
		builderPolicy([]string{"experiments", "scenarios"}, []string{"*"}, []string{"list"}),
	)

	const notStored = `the experiment's scenario "sc" is not a stored Scenario config, so the diagram does not list it`

	for name, test := range map[string]struct {
		configs []store.Config
		role    *rbac.Role
		body    string
		listed  []string
		warning string
	}{
		"stored": {
			configs: []store.Config{experiment, *stored}, body: `{"source":"Experiment/exp"}`,
			listed: []string{"sc"},
		},
		"missing": {
			configs: []store.Config{experiment}, body: `{"source":"Experiment/exp"}`, warning: notStored,
		},
		"hidden": {
			configs: []store.Config{experiment, *stored}, role: hidden, body: `{"source":"Experiment/exp"}`,
			warning: notStored,
		},
		"without configs list": {
			configs: []store.Config{experiment, *stored}, role: unlisted, body: `{"source":"Experiment/exp"}`,
			warning: notStored,
		},
		"file with a stored scenario": {
			configs: []store.Config{*stored}, body: upload, listed: []string{"sc"},
			warning: `scenario "sc" is this server's Scenario config of that name, not the copy in the experiment file`,
		},
		"file without one": {
			configs: nil, body: upload, warning: notStored,
		},
	} {
		t.Run(name, func(t *testing.T) {
			harness := newBuilderHarness(t, test.configs...)
			document, warnings := postBuilderGenerate(t, harness, test.role, test.body)

			if !slices.Equal(document.Scenarios, test.listed) {
				t.Errorf("generating %s: scenarios = %q, want %q", test.body, document.Scenarios, test.listed)
			}

			if test.warning == "" && slices.ContainsFunc(warnings, func(warning string) bool {
				return strings.Contains(warning, "scenario")
			}) {
				t.Errorf("generating %s: warnings = %q, want none about the scenario", test.body, warnings)
			}

			if test.warning != "" && !slices.Contains(warnings, test.warning) {
				t.Errorf("generating %s: warnings = %q, want %q", test.body, warnings, test.warning)
			}

			// The document leaves out warnings it has none of.
			if !slices.Equal(document.Source.Warnings, warnings) {
				t.Errorf("generating %s: source warnings = %q, want %q", test.body, document.Source.Warnings, warnings)
			}

			data, err := bapi.EncodeDocument(document)
			if err != nil {
				t.Fatalf("EncodeDocument returned error: %v", err)
			}

			if strings.Contains(string(data), "embedded-app") {
				t.Errorf("generating %s = %s, want no content of the experiment's scenario", test.body, data)
			}
		})
	}
}

// postBuilderGenerate posts body to /builder/generate and returns the
// generated document and its warnings.
func postBuilderGenerate(
	t *testing.T,
	harness *builderHarness,
	role *rbac.Role,
	body string,
) (*bdoc.Document, []string) {
	t.Helper()

	var response builderGenerateResponse

	harness.doDecode(builderRequest{
		method: http.MethodPost, path: "/builder/generate", body: body,
		user: builderAlice, role: role,
	}, http.StatusOK, &response)

	document, err := bdoc.Parse(response.Document)
	if err != nil {
		t.Fatalf("generated document: %v", err)
	}

	return document, response.Warnings
}

// TestBuilderPublishResumesAfterScenarioFailure fails the scenario stage, then
// publishes again from there, and a retry skips every stage.
func TestBuilderPublishResumesAfterScenarioFailure(t *testing.T) {
	harness := newBuilderHarness(t, namedScenario(t, "sc-a", ""), namedScenario(t, "sc-b", ""))

	document := bdoc.NewDocument("resume")
	document.Scenarios = []string{"sc-a", "sc-b"}
	draft := createBuilderPublishDraft(t, harness, document)
	body := `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
		`"scenario":{"name":"sc-a"},"experiment":{"name":"exp","action":"create"}}`

	harness.failConfigKind = builderKindScenario
	failed, _ := publishBuilderDraft(t, harness, draft, body, http.StatusInternalServerError)

	if failed.Status != bapi.PublishPartial {
		t.Errorf("publishing with the scenario write failing: status = %q, want %q", failed.Status, bapi.PublishPartial)
	}

	if len(failed.Stages) == 0 {
		t.Fatalf("publishing with the scenario write failing: stages = none, want the scenario stage failed last")
	}

	wantFailed := builderPublishStage{
		Name: builderPublishStageScenario, Status: bapi.PublishFailed, Message: "scenario publication failed",
	}
	if diff := cmp.Diff(wantFailed, failed.Stages[len(failed.Stages)-1],
		cmpopts.IgnoreFields(builderPublishStage{}, "Config")); diff != "" {
		t.Errorf("publishing with the scenario write failing: last stage mismatch (-want +got):\n%s", diff)
	}

	if harness.experimentWrites != 0 {
		t.Errorf("publishing with the scenario write failing: experiment writes = %d, want none", harness.experimentWrites)
	}

	harness.failConfigKind = ""
	published, _ := publishBuilderDraft(t, harness, draft, body, http.StatusOK)

	if stage := builderStageNamed(t, published, builderPublishStageTopology); stage.Status != bapi.PublishSkipped {
		t.Errorf("publishing again: topology stage = %+v, want it skipped", stage)
	}

	if stage := builderStageNamed(t, published, builderPublishStageScenario); stage.Status != "updated" {
		t.Errorf("publishing again: scenario stage = %+v, want it updated", stage)
	}

	retried, _ := publishBuilderDraft(t, harness, draft, body, http.StatusOK)

	if slices.ContainsFunc(retried.Stages, func(stage builderPublishStage) bool {
		return stage.Status != bapi.PublishSkipped
	}) {
		t.Errorf("retrying the publication: stages = %+v, want every stage skipped", retried.Stages)
	}

	if stage := builderStageNamed(t, retried, builderPublishStageScenario); stage.Config != "" {
		t.Errorf("retrying the publication: scenario stage = %+v, want no one config named for two scenarios", stage)
	}

	topology, err := harness.getConfig("Topology/topo")
	if err != nil {
		t.Fatalf("published topology missing: %v", err)
	}

	ref, err := bapi.DecodeReference(topology.Metadata.Annotations[bapi.DocumentAnnotation])
	if err != nil {
		t.Fatalf("DecodeReference returned error: %v", err)
	}
	if _, _, err := harness.service.GetPublishedDocumentData(context.Background(), ref.ID); err != nil {
		t.Errorf("GetPublishedDocumentData(the topology's document) returned error: %v", err)
	}

	if count := harness.store.Count(bapi.NamespacePublished); count != 1 {
		t.Errorf("published documents = %d, want 1", count)
	}

	// The topology once, then each scenario once.
	if harness.configWrites != 3 || harness.experimentWrites != 1 {
		t.Errorf("writes after the retry = %d configs and %d experiments, want 3 and 1",
			harness.configWrites, harness.experimentWrites)
	}

	for _, name := range []string{"sc-a", "sc-b"} {
		scenario, err := harness.getConfig("Scenario/" + name)
		if err != nil {
			t.Errorf("getConfig(Scenario/%s) returned error: %v", name, err)

			continue
		}

		if got := scenario.Metadata.Annotations["topology"]; got != "topo" {
			t.Errorf("scenario %s topology annotation = %q, want %q", name, got, "topo")
		}
	}
}

// TestBuilderPublishReportsScenariosWrittenBeforeFailure warns of the scenario
// written before the next one failed, and finishes when published again.
func TestBuilderPublishReportsScenariosWrittenBeforeFailure(t *testing.T) {
	harness := newBuilderHarness(t, namedScenario(t, "sc-a", "other"), namedScenario(t, "sc-b", ""))

	document := bdoc.NewDocument("partway")
	document.Scenarios = []string{"sc-a", "sc-b"}
	draft := createBuilderPublishDraft(t, harness, document)
	body := `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
		`"scenario":{"name":"sc-b"},"experiment":{"name":"exp","action":"create"}}`

	annotations := func() []string {
		t.Helper()

		values := make([]string, 0, len(document.Scenarios))

		for _, name := range document.Scenarios {
			scenario, err := harness.getConfig("Scenario/" + name)
			if err != nil {
				t.Fatalf("scenario %s missing: %v", name, err)
			}

			values = append(values, scenario.Metadata.Annotations["topology"])
		}

		return values
	}

	harness.failConfigName = "Scenario/sc-b"
	failed, _ := publishBuilderDraft(t, harness, draft, body, http.StatusInternalServerError)

	if failed.Status != bapi.PublishPartial {
		t.Errorf("publishing with sc-b failing: status = %q, want %q", failed.Status, bapi.PublishPartial)
	}

	if len(failed.Stages) == 0 {
		t.Fatalf("publishing with sc-b failing: stages = none, want the scenario stage failed last")
	}

	if stage := failed.Stages[len(failed.Stages)-1]; stage.Name != builderPublishStageScenario || stage.Status != bapi.PublishFailed {
		t.Errorf("publishing with sc-b failing: last stage = %+v, want the scenario stage failed", stage)
	}

	warning := bdoc.NewIssue(bdoc.CodePublishScenarioPartial, "",
		"the server added topology topo to scenario sc-a before the scenario stage failed")
	if !slices.Contains(failed.Warnings, warning) {
		t.Errorf("publishing with sc-b failing: warnings = %+v, want %+v", failed.Warnings, warning)
	}

	if got, want := annotations(), []string{"other,topo", ""}; !slices.Equal(got, want) {
		t.Errorf("publishing with sc-b failing: topology annotations = %q, want %q", got, want)
	}

	if harness.experimentWrites != 0 {
		t.Errorf("publishing with sc-b failing: experiment writes = %d, want none", harness.experimentWrites)
	}

	harness.failConfigName = ""
	published, _ := publishBuilderDraft(t, harness, draft, body, http.StatusOK)

	stage := builderStageNamed(t, published, builderPublishStageScenario)
	want := builderPublishStage{
		Name: builderPublishStageScenario, Status: "updated", Config: "",
		Message: "added topology topo to scenario sc-b, and scenario sc-a already names it",
	}
	if diff := cmp.Diff(want, stage); diff != "" {
		t.Errorf("publishing again: scenario stage mismatch (-want +got):\n%s", diff)
	}

	if got, want := annotations(), []string{"other,topo", "topo"}; !slices.Equal(got, want) {
		t.Errorf("publishing again: topology annotations = %q, want %q", got, want)
	}

	// The topology and each scenario once, then the experiment.
	if harness.configWrites != 3 || harness.experimentWrites != 1 {
		t.Errorf("writes after the retry = %d configs and %d experiments, want 3 and 1",
			harness.configWrites, harness.experimentWrites)
	}

	created, err := harness.getConfig("Experiment/exp")
	if err != nil {
		t.Fatalf("getConfig(Experiment/exp) returned error: %v", err)
	}

	if got := created.Metadata.Annotations["scenario"]; got != "sc-b" {
		t.Errorf("publishing again: experiment scenario annotation = %q, want %q", got, "sc-b")
	}
}

// TestBuilderPublishSwitchesExperimentScenario publishes the experiment with one
// scenario, then another, whose apps replace the first's.
func TestBuilderPublishSwitchesExperimentScenario(t *testing.T) {
	experiment := builderConfig(t, kindExperiment, "exp")
	experiment.Spec = map[string]any{
		"topology": map[string]any{"nodes": []any{}},
		"vlans":    map[string]any{"aliases": map[string]any{}},
	}
	experiment.Metadata.Annotations = store.Annotations{"topology": "topo", "scenario": "sc-a"}

	harness := newBuilderHarness(t, experiment, namedScenario(t, "sc-a", "topo"), namedScenario(t, "sc-b", ""))
	document, warnings := postBuilderGenerate(t, harness, nil, `{"source":"Experiment/exp"}`)

	if !slices.Equal(document.Scenarios, []string{"sc-a"}) {
		t.Errorf("generating from exp: scenarios = %q with warnings %q, want [sc-a]", document.Scenarios, warnings)
	}

	document.Scenarios = append(document.Scenarios, "sc-b")
	document.Nodes = append(document.Nodes, bdoc.Node{
		ID: bdoc.DeviceNodeID("host"), Kind: bdoc.NodeKindDevice, Label: "host",
		Device: &bdoc.Device{Hostname: "host", Spec: includeNode("host"), Interfaces: []bdoc.InterfaceHandle{}},
	})

	draft := createBuilderPublishDraft(t, harness, document, "Experiment/exp")
	body := `{"mode":"topology-experiment","topology":{"name":"topo","action":"%s"},` +
		`"scenario":{"name":"%s"},"experiment":{"name":"exp","action":"update"}}`

	// The experiment's scenario as the experiment config holds it: the name
	// it is annotated with, and the apps it holds.
	scenarioOf := func() (string, []string) {
		t.Helper()

		updated, err := harness.getConfig("Experiment/exp")
		if err != nil {
			t.Fatalf("experiment missing: %v", err)
		}

		return updated.Metadata.Annotations["scenario"], experimentAppNames(t, updated)
	}

	first, _ := publishBuilderDraft(t, harness, draft, fmt.Sprintf(body, "create", "sc-a"), http.StatusOK)

	if name, apps := scenarioOf(); name != "sc-a" || !slices.Equal(apps, []string{"sc-a-app"}) {
		t.Errorf("publishing exp with sc-a: scenario = %s with apps %q, want sc-a with [sc-a-app]", name, apps)
	}

	second, _ := publishBuilderDraft(t, harness, first.Draft, fmt.Sprintf(body, "update", "sc-b"), http.StatusOK)

	if name, apps := scenarioOf(); name != "sc-b" || !slices.Equal(apps, []string{"sc-b-app"}) {
		t.Errorf("publishing exp with sc-b: scenario = %s with apps %q, want sc-b with [sc-b-app]", name, apps)
	}

	if stage := builderStageNamed(t, second, builderPublishStageExperiment); stage.Status != "updated" {
		t.Errorf("publishing exp with sc-b: experiment stage = %+v, want it updated", stage)
	}

	// Both scenarios named the topology since the first publication.
	if stage := builderStageNamed(t, second, builderPublishStageScenario); stage.Status != bapi.PublishSkipped {
		t.Errorf("publishing exp with sc-b: scenario stage = %+v, want it skipped", stage)
	}

	if second.Scenario == nil || second.Scenario.Name != "sc-b" {
		t.Errorf("publishing exp with sc-b: scenario = %+v, want sc-b", second.Scenario)
	}
}

// TestAddTopologyAnnotation adds a topology to a scenario's annotation unless a
// name of it is the topology, keeping the others byte for byte.
func TestAddTopologyAnnotation(t *testing.T) {
	for _, test := range []struct{ name, value, want string }{
		{"empty", "", "topo"},
		{"another topology", "other", "other,topo"},
		{"blank names", " a , ,a,", " a , ,a,,topo"},
		{"names that contain the topology", "xtopo,topology", "xtopo,topology,topo"},
		{"the topology with spaces", "a, topo ,b", "a, topo ,b"},
		{"the topology", "topo", "topo"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := addTopologyAnnotation(test.value, "topo"); got != test.want {
				t.Errorf("addTopologyAnnotation(%q, %q) = %q, want %q", test.value, "topo", got, test.want)
			}
		})
	}
}

func TestBuilderPublishRetryIsIdempotent(t *testing.T) {
	harness := newBuilderHarness(t)
	draft := harness.createDraft(builderAlice, "retry")
	body := `{"mode":"topology","topology":{"name":"retry","action":"create"}}`

	publishBuilderDraft(t, harness, draft, body, http.StatusOK)

	tooStale := harness.do(builderRequest{
		method: http.MethodPost,
		path:   "/builder/drafts/" + draft.ID + "/publish",
		body:   body, user: builderAlice, ifMatch: `"0"`,
	})
	if tooStale.Code != http.StatusPreconditionFailed {
		t.Errorf("publishing retry with If-Match \"0\": status = %d, want %d", tooStale.Code, http.StatusPreconditionFailed)
	}

	response, _ := publishBuilderDraft(t, harness, draft, body, http.StatusOK)

	if response.Status != bapi.PublishSucceeded {
		t.Errorf("publishing retry again: status = %q, want %q", response.Status, bapi.PublishSucceeded)
	}

	if messages := strings.Join(bdoc.IssueMessages(response.Warnings), " "); !strings.Contains(messages, "already complete") {
		t.Errorf("publishing retry again: warnings = %q, want one saying it is already complete", messages)
	}

	if len(response.Warnings) == 0 || response.Warnings[0].Code != bdoc.CodePublishRetryComplete {
		t.Errorf("publishing retry again: warnings = %+v, want the first of code %s", response.Warnings, bdoc.CodePublishRetryComplete)
	}

	if harness.configWrites != 1 {
		t.Errorf("publishing retry twice: config writes = %d, want 1", harness.configWrites)
	}
}

// TestBuilderPublishRetry takes a request for a retry only when it asks for
// exactly what the draft last published, and the draft still holds that.
func TestBuilderPublishRetry(t *testing.T) {
	const digest = "sha256:0"

	tests := []struct {
		name    string
		change  func(meta *bapi.DraftMetadata, request *builderPublishRequest)
		ifMatch string
		want    bool
	}{
		{name: "the same request", want: true},
		{name: "another entity tag", ifMatch: `"8"`},
		{name: "a draft never published", change: func(meta *bapi.DraftMetadata, _ *builderPublishRequest) { meta.Publication = nil }},
		{name: "a draft without a snapshot", change: func(meta *bapi.DraftMetadata, _ *builderPublishRequest) { meta.History = nil }},
		{name: "a newer snapshot", change: func(meta *bapi.DraftMetadata, _ *builderPublishRequest) { meta.History[0].ID = "s2" }},
		{name: "another content", change: func(meta *bapi.DraftMetadata, _ *builderPublishRequest) { meta.History[0].Digest = "sha256:1" }},
		{
			name:   "another mode",
			change: func(_ *bapi.DraftMetadata, request *builderPublishRequest) { request.Mode = bapi.PublishModeTopology },
		},
		{name: "another topology", change: func(_ *bapi.DraftMetadata, request *builderPublishRequest) { request.Topology.Name = "other" }},
		{
			name:   "another action",
			change: func(_ *bapi.DraftMetadata, request *builderPublishRequest) { request.Topology.Action = "update" },
		},
		{name: "another experiment", change: func(_ *bapi.DraftMetadata, request *builderPublishRequest) { request.Experiment = nil }},
		{name: "another scenario", change: func(_ *bapi.DraftMetadata, request *builderPublishRequest) { request.Scenario = nil }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := &bapi.DraftMetadata{
				ID: "draft-1", History: []bapi.SnapshotManifest{{ID: "s1", Digest: digest}},
				Publication: &bapi.PublicationState{
					Mode: bapi.PublishModeTopologyExperiment, TopologyTarget: "topo", TopologyAction: "create",
					ExperimentTarget: "exp", ScenarioTarget: "sc", SnapshotID: "s1", Digest: digest, Revision: 7,
				},
			}
			request := builderPublishRequest{
				Mode: bapi.PublishModeTopologyExperiment, Topology: builderPublishTarget{Name: "topo", Action: "create"},
				Scenario:   &builderPublishScenario{Name: "sc"},
				Experiment: &builderPublishTarget{Name: "exp", Action: "create"},
			}

			if tt.change != nil {
				tt.change(meta, &request)
			}

			ifMatch := tt.ifMatch
			if ifMatch == "" {
				ifMatch = bapi.RevisionETag(7)
			}

			if got := builderPublishRetry(meta, request, ifMatch); got != tt.want {
				t.Errorf("builderPublishRetry(%s) = %t, want %t", tt.name, got, tt.want)
			}
		})
	}
}

// TestPreflightPublishRefusesAnUnreadableSpec refuses with 422 a topology whose spec
// has a key that is not text, before it reads a config.
func TestPreflightPublishRefusesAnUnreadableSpec(t *testing.T) {
	api := &builderAPI{}
	actor := builderActor{user: builderAlice, role: *builderFullRole()}
	projection := &bdoc.Topology{Spec: map[string]any{"nodes": map[any]any{1: "aa"}}}
	request := builderPublishRequest{Topology: builderPublishTarget{Name: "topo", Action: "create"}}

	_, err := api.preflightPublish(t.Context(), actor, nil, nil, nil, nil, projection, request)

	got, ok := builderPublishRefusalOf(err)
	if want := "Builder document cannot be projected"; !ok || got.Status != http.StatusUnprocessableEntity || got.Message != want {
		t.Errorf("preflightPublish(a spec with a numeric key) = %v, want %d %q", err, http.StatusUnprocessableEntity, want)
	}
}

func TestProblemSentences(t *testing.T) {
	problems := []string{"élan has no VLAN.", " . ", "b"}
	if got, want := problemSentences(problems), "Élan has no VLAN. . B"; got != want {
		t.Errorf("problemSentences(%q) = %q, want %q", problems, got, want)
	}
}

// TestBuilderPublishExperimentWithIncludedTopology writes the topology with its
// include, and the experiment keeps the included node once.
func TestBuilderPublishExperimentWithIncludedTopology(t *testing.T) {
	harness := newBuilderHarness(t, includedTopologyFixture(t, "shared")...)
	document := generateBuilderDocument(t, harness, "Experiment/exp")

	if included := document.FindDevice("inc-host"); included == nil || included.Device.IncludedFrom != "shared" {
		t.Errorf("generating from exp = %s, want inc-host included from shared", builderJSON(t, document))
	}

	draft := createBuilderPublishDraft(t, harness, document, "Experiment/exp")

	publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"root","action":"update"},`+
			`"experiment":{"name":"exp","action":"update"}}`, http.StatusOK)

	hostnames := func(topology any) []string {
		spec, _ := topology.(map[string]any)
		nodes, _ := spec["nodes"].([]any)
		names := make([]string, 0, len(nodes))

		for _, entry := range nodes {
			general, _ := entry.(map[string]any)["general"].(map[string]any)
			name, _ := general["hostname"].(string)
			names = append(names, name)
		}

		return names
	}

	topology, err := harness.getConfig("Topology/root")
	if err != nil {
		t.Fatalf("published topology missing: %v", err)
	}

	if got := hostnames(topology.Spec); !slices.Equal(got, []string{"web"}) {
		t.Errorf("publishing root: nodes = %q, want [web]", got)
	}

	if diff := cmp.Diff(any([]string{"shared"}), topology.Spec["includeTopologies"]); diff != "" {
		t.Errorf("publishing root: includeTopologies mismatch (-want +got):\n%s", diff)
	}

	updated, err := harness.getConfig("Experiment/exp")
	if err != nil {
		t.Fatalf("updated experiment missing: %v", err)
	}

	if got := hostnames(updated.Spec["topology"]); !slices.Equal(got, []string{"web", "inc-host"}) {
		t.Errorf("publishing exp: nodes = %q, want web and the merged inc-host once", got)
	}
}

// includeNode is a complete node spec named hostname, for include tests. Its
// address is the hostname's own, as publishing refuses two interfaces with one.
func includeNode(hostname string) map[string]any {
	sum := crc32.ChecksumIEEE([]byte(hostname))

	return map[string]any{
		"type":     "VirtualMachine",
		"general":  map[string]any{"hostname": hostname, "vm_type": "kvm"},
		"hardware": map[string]any{"os_type": "linux", "drives": []any{map[string]any{"image": "miniccc.qc2"}}},
		"network": map[string]any{"interfaces": []any{map[string]any{
			"name": "eth0", "vlan": "EXP", "type": "ethernet", "proto": "static",
			"address": fmt.Sprintf("10.%d.%d.%d", byte(sum>>16), byte(sum>>8), byte(sum)), "mask": 8,
		}}},
	}
}

// includedTopologyFixture returns topologies shared (inc-host) and root (web,
// including includes), and experiment exp of root holding both nodes.
func includedTopologyFixture(t *testing.T, includes ...any) []store.Config {
	t.Helper()

	shared := builderConfig(t, builderKindTopology, "shared")
	shared.Spec = map[string]any{"nodes": []any{includeNode("inc-host")}}

	root := builderConfig(t, builderKindTopology, "root")
	root.Spec = map[string]any{"nodes": []any{includeNode("web")}, "includeTopologies": includes}

	experiment := builderConfig(t, kindExperiment, "exp")
	experiment.Spec = map[string]any{
		"topology": map[string]any{
			"nodes":             []any{includeNode("web"), includeNode("inc-host")},
			"includeTopologies": includes,
		},
		"vlans": map[string]any{"aliases": map[string]any{}},
	}
	experiment.Metadata.Annotations = store.Annotations{"topology": "root"}

	return []store.Config{shared, root, experiment}
}

// generateBuilderDocument generates a document from a stored config.
func generateBuilderDocument(t *testing.T, harness *builderHarness, source string) *bdoc.Document {
	t.Helper()

	document, _ := postBuilderGenerate(t, harness, nil, `{"source":"`+source+`"}`)

	return document
}

// TestBuilderPublishRejectsIncludedHostnameClash refuses, before any write, a
// topology whose included topology gained a node of the same name.
func TestBuilderPublishRejectsIncludedHostnameClash(t *testing.T) {
	for _, test := range []struct{ source, body string }{
		{source: "Topology/root", body: `{"mode":"topology","topology":{"name":"root","action":"update"}}`},
		// Refused on the topology, before the experiment update fails to
		// merge the includes for the same reason.
		{
			source: "Experiment/exp",
			body: `{"mode":"topology-experiment","topology":{"name":"root","action":"update"},` +
				`"experiment":{"name":"exp","action":"update"}}`,
		},
	} {
		t.Run(test.source, func(t *testing.T) {
			harness := newBuilderHarness(t, includedTopologyFixture(t, "shared")...)
			document := generateBuilderDocument(t, harness, test.source)
			draft := createBuilderPublishDraft(t, harness, document, test.source)

			for i := range harness.configs {
				if harness.configs[i].FullName() == "Topology/shared" {
					harness.configs[i].Spec = map[string]any{"nodes": []any{includeNode("inc-host"), includeNode("WEB")}}
				}
			}

			_, reason := publishBuilderDraft(t, harness, draft, test.body, http.StatusConflict)

			want := "cannot publish topology root: node WEB is also in its included topology shared"
			if !strings.Contains(reason, want) {
				t.Errorf("publish %s: refusal = %q, want it to say %q", test.body, reason, want)
			}

			if harness.configWrites != 0 || harness.experimentWrites != 0 {
				t.Errorf("publish %s wrote %d configs and %d experiments, want none",
					test.body, harness.configWrites, harness.experimentWrites)
			}
		})
	}
}

// TestBuilderPublishCopyCreatesNewTopology creates the copy's topology with the
// includes of the original, and never updates the original.
func TestBuilderPublishCopyCreatesNewTopology(t *testing.T) {
	harness := newBuilderHarness(t, includedTopologyFixture(t, "shared")...)

	original, err := harness.getConfig("Topology/root")
	if err != nil {
		t.Fatalf("topology root missing: %v", err)
	}

	document, _ := postBuilderGenerate(t, harness, nil, `{"source":"Topology/root","copy":true}`)

	// A copy's draft has no source token. One sent all the same is refused too.
	for name, token := range map[string]string{"no source token": "", "the source token": "Topology/root"} {
		t.Run(name, func(t *testing.T) {
			draft := createBuilderPublishDraft(t, harness, document, token)

			_, refusal := publishBuilderDraft(t, harness, draft,
				`{"mode":"topology","topology":{"name":"root","action":"update"}}`, http.StatusConflict)
			if want := "topology root is not the source of this draft"; refusal != want {
				t.Errorf("publishing the copy over root: refusal = %q, want %q", refusal, want)
			}

			if harness.configWrites != 0 {
				t.Errorf("publishing the copy over root wrote %d configs, want none", harness.configWrites)
			}
		})
	}

	draft := createBuilderPublishDraft(t, harness, document, "")

	response, _ := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"root-copy","action":"create"}}`, http.StatusOK)
	if response.Topology == nil || response.Topology.Name != "root-copy" {
		t.Errorf("publishing the copy as root-copy: topology = %+v, want root-copy", response.Topology)
	}

	created, err := harness.getConfig("Topology/root-copy")
	if err != nil {
		t.Fatalf("topology root-copy missing: %v", err)
	}

	// The included node stays included: the copy holds the topology's own
	// node and the reference.
	if got := topologyHostnames(t, harness, "root-copy"); !slices.Equal(got, []string{"web"}) {
		t.Errorf("publishing the copy as root-copy: nodes = %q, want [web]", got)
	}

	if diff := cmp.Diff(any([]string{"shared"}), created.Spec["includeTopologies"]); diff != "" {
		t.Errorf("publishing the copy as root-copy: includeTopologies mismatch (-want +got):\n%s", diff)
	}

	if _, err := bapi.DecodeReference(created.Metadata.Annotations[bapi.DocumentAnnotation]); err != nil {
		t.Errorf("publishing the copy as root-copy: DecodeReference(document annotation) returned error: %v", err)
	}

	after, err := harness.getConfig("Topology/root")
	if err != nil {
		t.Fatalf("topology root missing: %v", err)
	}

	if diff := cmp.Diff(original, after); diff != "" {
		t.Errorf("publishing the copy as root-copy changed root (-want +got):\n%s", diff)
	}

	if harness.configWrites != 1 {
		t.Errorf("publishing the copy as root-copy: config writes = %d, want only the new topology", harness.configWrites)
	}
}

// TestBuilderPublishCombinedCreatesNewTopology creates a topology of every node,
// with no includes, and leaves the sources as they were.
func TestBuilderPublishCombinedCreatesNewTopology(t *testing.T) {
	harness := newBuilderHarness(t, includedTopologyFixture(t, "shared")...)
	before := builderJSONValue(t, harness.configs)

	document, _ := postBuilderGenerate(t, harness, nil, `{"source":"Topology/root","includes":"combine"}`)
	draft := createBuilderPublishDraft(t, harness, document, "")

	publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"root","action":"update"}}`, http.StatusConflict)
	publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"root-combined","action":"create"}}`, http.StatusOK)

	created, err := harness.getConfig("Topology/root-combined")
	if err != nil {
		t.Fatalf("topology root-combined missing: %v", err)
	}

	if got := topologyHostnames(t, harness, "root-combined"); !slices.Equal(got, []string{"inc-host", "web"}) {
		t.Errorf("publishing root-combined: nodes = %q, want [inc-host web]", got)
	}

	if included, ok := created.Spec["includeTopologies"]; ok {
		t.Errorf("publishing root-combined: includeTopologies = %v, want none", included)
	}

	if diff := cmp.Diff(before, builderJSONValue(t, harness.configs[:3])); diff != "" {
		t.Errorf("publishing root-combined changed the configs it was combined from (-want +got):\n%s", diff)
	}
}

// TestBuilderPublishCombinedRefusesKeptIncludeClash refuses a combined draft
// whose kept include defines a hostname of the document.
func TestBuilderPublishCombinedRefusesKeptIncludeClash(t *testing.T) {
	harness := newBuilderHarness(t, includedTopologyFixture(t, "shared", "later")...)

	document, warnings := postBuilderGenerate(t, harness, nil, `{"source":"Topology/root","includes":"combine"}`)

	if got := document.Source.IncludeTopologies; !slices.Equal(got, []string{"later"}) {
		t.Errorf("combining root: includes = %q, want only the include that cannot be read, [later]", got)
	}

	const kept = "Included topology later was not combined. It stays in includeTopologies, and publishing keeps the reference."
	if !slices.Contains(warnings, kept) {
		t.Errorf("combining root: warnings = %q, want %q", warnings, kept)
	}

	draft := createBuilderPublishDraft(t, harness, document, "")

	// The topology appears, with a node named like one the draft copied.
	later := builderConfig(t, builderKindTopology, "later")
	later.Spec = map[string]any{"nodes": []any{includeNode("INC-HOST")}}
	harness.configs = append(harness.configs, later)

	_, refusal := publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"root-combined","action":"create"}}`, http.StatusConflict)

	want := "cannot publish topology root-combined: node INC-HOST is also in its included topology later"
	if !strings.Contains(refusal, want) {
		t.Errorf("publishing root-combined with a clash: refusal = %q, want it to say %q", refusal, want)
	}

	if harness.configWrites != 0 {
		t.Errorf("publishing root-combined with a clash wrote %d configs, want none", harness.configWrites)
	}

	// Once the clash is gone the draft publishes, and keeps the reference.
	harness.configs[len(harness.configs)-1].Spec = map[string]any{"nodes": []any{includeNode("later-host")}}

	publishBuilderDraft(t, harness, draft,
		`{"mode":"topology","topology":{"name":"root-combined","action":"create"}}`, http.StatusOK)

	created, err := harness.getConfig("Topology/root-combined")
	if err != nil {
		t.Fatalf("topology root-combined missing: %v", err)
	}

	if got := topologyHostnames(t, harness, "root-combined"); !slices.Equal(got, []string{"inc-host", "web"}) {
		t.Errorf("publishing root-combined: nodes = %q, want [inc-host web]", got)
	}

	if diff := cmp.Diff(any([]string{"later"}), created.Spec["includeTopologies"]); diff != "" {
		t.Errorf("publishing root-combined: includeTopologies mismatch (-want +got):\n%s", diff)
	}
}

// TestBuilderPublishRefusesIncludedHostnamePhenixRefuses refuses an experiment
// whose included topology holds a hostname phenix refuses. A topology publishes.
func TestBuilderPublishRefusesIncludedHostnamePhenixRefuses(t *testing.T) {
	publications := []struct {
		name, source, body, experiment string
		code                           int
	}{
		{
			name: "topology", source: "Topology/root",
			body: `{"mode":"topology","topology":{"name":"root","action":"update"}}`,
			code: http.StatusOK,
		},
		{
			name: "experiment create", source: "Topology/root",
			body: `{"mode":"topology-experiment","topology":{"name":"root","action":"update"},` +
				`"experiment":{"name":"fresh","action":"create"}}`,
			experiment: "fresh", code: http.StatusUnprocessableEntity,
		},
		{
			name: "experiment update", source: "Experiment/exp",
			body: `{"mode":"topology-experiment","topology":{"name":"root","action":"update"},` +
				`"experiment":{"name":"exp","action":"update"}}`,
			experiment: "exp", code: http.StatusUnprocessableEntity,
		},
	}

	for _, refused := range []struct{ hostname, reason string }{
		{hostname: "all", reason: "hostname 'all' is reserved: "},
		{hostname: "x", reason: "hostname 'x' is 1 character long: "},
	} {
		t.Run(refused.hostname, func(t *testing.T) {
			for _, test := range publications {
				t.Run(test.name, func(t *testing.T) {
					harness := newBuilderHarness(t, includedTopologyFixture(t, "shared")...)
					document := generateBuilderDocument(t, harness, test.source)
					draft := createBuilderPublishDraft(t, harness, document, test.source)

					for i := range harness.configs {
						if harness.configs[i].FullName() == "Topology/shared" {
							harness.configs[i].Spec = map[string]any{
								"nodes": []any{includeNode("inc-host"), includeNode(refused.hostname)},
							}
						}
					}

					_, refusal := publishBuilderDraft(t, harness, draft, test.body, test.code)

					if test.code == http.StatusOK {
						return
					}

					want := "cannot publish experiment " + test.experiment + ": In included topology shared, " + refused.reason
					if !strings.Contains(refusal, want) {
						t.Errorf("publish %s: refusal = %q, want it to say %q", test.body, refusal, want)
					}

					if harness.configWrites != 0 || harness.experimentWrites != 0 {
						t.Errorf("publish %s wrote %d configs and %d experiments, want none",
							test.body, harness.configWrites, harness.experimentWrites)
					}
				})
			}
		})
	}
}

// TestBuilderPublishExperimentUpdateChecksIncludes stops an experiment update
// before any write at an include the caller may not read, or a file path.
func TestBuilderPublishExperimentUpdateChecksIncludes(t *testing.T) {
	everything := []string{"list", "get", "create", "update", "delete"}
	noShared := builderRole(
		builderPolicy([]string{"configs", "schemas", "experiments", "scenarios"}, []string{"*", "*/*"}, everything),
		builderPolicy([]string{"topologies"}, []string{"root"}, everything),
	)

	for _, test := range []struct {
		name     string
		includes []any
		role     *rbac.Role
		status   int
		want     string
		// merge is how phenix fails to merge the includes, when it does.
		merge error
	}{
		{
			name: "not merged", includes: []any{"shared"}, role: nil, status: http.StatusUnprocessableEntity,
			want: "could not update experiment exp", merge: errors.New("injected merge failure"),
		},
		{
			name: "forbidden", includes: []any{"shared"}, role: noShared, status: http.StatusForbidden,
			want: "merging included topology shared into experiment exp: user alice does not have permission",
		},
		{
			name: "file", includes: []any{"shared", "/srv/extra.yml"}, role: nil, status: http.StatusUnprocessableEntity,
			want: "cannot update experiment exp: cannot merge included topology /srv/extra.yml: " +
				"included topologies are read from the config store only",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newBuilderHarness(t, includedTopologyFixture(t, test.includes...)...)
			document := generateBuilderDocument(t, harness, "Experiment/exp")
			draft := createBuilderPublishDraft(t, harness, document, "Experiment/exp")

			if test.merge != nil {
				ops := harness.publishOps()
				ops.decodeTopology = func(store.Config) (ifaces.TopologySpec, error) { return nil, test.merge }
				harness.reroute(withBuilderPublishOps(ops))
			}

			_, refusal := publishBuilderDraftAs(t, harness, draft, test.role,
				`{"mode":"topology-experiment","topology":{"name":"root","action":"update"},`+
					`"experiment":{"name":"exp","action":"update"}}`, test.status)
			if !strings.Contains(refusal.Message, test.want) {
				t.Errorf("updating exp: refusal = %q, want it to say %q", refusal.Message, test.want)
			}

			if harness.configWrites != 0 || harness.experimentWrites != 0 {
				t.Errorf("updating exp wrote %d configs and %d experiments, want none",
					harness.configWrites, harness.experimentWrites)
			}
		})
	}
}

// openedBuilderDocument is a published document as the editor opens it.
type openedBuilderDocument struct {
	id, etag string
	document *bdoc.Document
}

// openPublishedBuilderDocument reads the published document of a stored
// topology through GET /builder/documents/{id}.
func openPublishedBuilderDocument(t *testing.T, harness *builderHarness, topology string) openedBuilderDocument {
	t.Helper()

	config, err := harness.getConfig(builderKindTopology + "/" + topology)
	if err != nil {
		t.Fatalf("topology %s missing: %v", topology, err)
	}

	ref, err := bapi.DecodeReference(config.Metadata.Annotations[bapi.DocumentAnnotation])
	if err != nil {
		t.Fatalf("DecodeReference returned error: %v", err)
	}

	recorder := harness.do(builderRequest{method: http.MethodGet, path: "/builder/documents/" + ref.ID, user: builderAlice})
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /builder/documents/%s: status = %d, want %d: %s", ref.ID, recorder.Code, http.StatusOK, recorder.Body)
	}

	var response builderDocumentResponse

	decodeBuilderAnswer(t, recorder, &response)

	document, err := bdoc.Decode(response.Document)
	if err != nil {
		t.Fatalf("decoding document %s: %v", ref.ID, err)
	}

	if got := recorder.Header().Get("ETag"); got == "" || got != response.ETag {
		t.Errorf("GET /builder/documents/%s: ETag header = %q, want the etag %q of the body", ref.ID, got, response.ETag)
	}

	return openedBuilderDocument{id: ref.ID, etag: response.ETag, document: document}
}

// topologyHostnames returns the hostnames of a stored topology's nodes.
func topologyHostnames(t *testing.T, harness *builderHarness, name string) []string {
	t.Helper()

	topology, err := harness.getConfig(builderKindTopology + "/" + name)
	if err != nil {
		t.Fatalf("topology %s missing: %v", name, err)
	}

	nodes, _ := topology.Spec["nodes"].([]any)
	names := make([]string, 0, len(nodes))

	for _, entry := range nodes {
		node, _ := entry.(map[string]any)
		general, _ := node["general"].(map[string]any)
		hostname, _ := general["hostname"].(string)
		names = append(names, hostname)
	}

	slices.Sort(names)

	return names
}

// TestBuilderPublishAgainAfterEdits publishes edits again from each kind of
// draft, and refuses to overwrite a change made to the topology since.
func TestBuilderPublishAgainAfterEdits(t *testing.T) {
	const update = `{"mode":"topology","topology":{"name":"lab","action":"update"}}`

	for _, test := range []struct {
		name  string
		start func(*testing.T, *builderHarness) (builderDraftResponse, *bdoc.Document)
	}{
		{
			name: "new diagram",
			start: func(t *testing.T, harness *builderHarness) (builderDraftResponse, *bdoc.Document) {
				t.Helper()

				document := bdoc.NewDocument("lab")
				draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document), document, "aa")
				published, _ := publishBuilderDraft(t, harness, draft,
					`{"mode":"topology","topology":{"name":"lab","action":"create"}}`, http.StatusOK)

				return published.Draft, document
			},
		},
		{
			name: "imported topology",
			start: func(t *testing.T, harness *builderHarness) (builderDraftResponse, *bdoc.Document) {
				t.Helper()

				lab := builderConfig(t, builderKindTopology, "lab")
				lab.Spec = map[string]any{"nodes": []any{includeNode("aa")}}
				harness.configs = append(harness.configs, lab)

				document := generateBuilderDocument(t, harness, "Topology/lab")

				return createBuilderPublishDraft(t, harness, document, "Topology/lab"), document
			},
		},
		{
			name: "published diagram",
			start: func(t *testing.T, harness *builderHarness) (builderDraftResponse, *bdoc.Document) {
				t.Helper()

				document := bdoc.NewDocument("lab")
				first := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document), document, "aa")
				publishBuilderDraft(t, harness, first,
					`{"mode":"topology","topology":{"name":"lab","action":"create"}}`, http.StatusOK)

				topology, err := harness.getConfig("Topology/lab")
				if err != nil {
					t.Fatalf("published topology missing: %v", err)
				}

				ref, err := bapi.DecodeReference(topology.Metadata.Annotations[bapi.DocumentAnnotation])
				if err != nil {
					t.Fatalf("DecodeReference returned error: %v", err)
				}

				return createBuilderPublishDraft(t, harness, document, "builder-doc/"+ref.ID), document
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newBuilderHarness(t)
			draft, document := test.start(t, harness)

			for _, hostname := range []string{"bb", "cc"} {
				draft = editBuilderDraft(t, harness, draft, document, hostname)
				published, _ := publishBuilderDraft(t, harness, draft, update, http.StatusOK)

				if len(published.Stages) < 2 || published.Stages[1].Status != "updated" {
					t.Errorf("publishing lab with %s: stages = %+v, want the topology updated", hostname, published.Stages)
				}

				draft = published.Draft
			}

			if got := topologyHostnames(t, harness, "lab"); !slices.Equal(got, []string{"aa", "bb", "cc"}) {
				t.Errorf("publishing lab twice: nodes = %q, want [aa bb cc]", got)
			}

			// Someone else changes the topology, keeping its annotation.
			for i := range harness.configs {
				if harness.configs[i].FullName() == "Topology/lab" {
					harness.configs[i].Spec = maps.Clone(harness.configs[i].Spec)
					harness.configs[i].Spec["nodes"] = append(slices.Clone(harness.configs[i].Spec["nodes"].([]any)),
						includeNode("theirs"))
				}
			}

			draft = editBuilderDraft(t, harness, draft, document, "dd")
			writes := harness.configWrites

			const changed = "topology lab changed after this draft published it"

			if _, reason := publishBuilderDraft(t, harness, draft, update, http.StatusConflict); reason != changed {
				t.Errorf("publishing lab after their change: refusal = %q, want %q", reason, changed)
			}

			other := harness.createDraft(builderAlice, "other")
			if _, reason := publishBuilderDraft(t, harness, other, update, http.StatusConflict); reason !=
				"topology lab is not the source of this draft" {
				t.Errorf("publishing another draft over lab: refusal = %q, want %q",
					reason, "topology lab is not the source of this draft")
			}

			// A draft opened from the published diagram after their change may not
			// overwrite it either.
			opened := openPublishedBuilderDocument(t, harness, "lab")
			reopened := editBuilderDraft(t, harness,
				createBuilderPublishDraft(t, harness, opened.document, "builder-doc/"+opened.id), opened.document, "ee")

			if _, reason := publishBuilderDraft(t, harness, reopened, update, http.StatusConflict); reason != changed {
				t.Errorf("publishing a draft reopened after their change: refusal = %q, want %q", reason, changed)
			}

			if got := harness.configWrites - writes; got != 0 {
				t.Errorf("refused publications of lab wrote %d configs, want none", got)
			}
		})
	}
}

// TestBuilderPublishAgainAfterTopologyDeleted creates a deleted topology again
// from an imported draft and from one opened from its diagram.
func TestBuilderPublishAgainAfterTopologyDeleted(t *testing.T) {
	const create = `{"mode":"topology","topology":{"name":"range","action":"create"}}`

	harness := newBuilderHarness(t)

	source := builderConfig(t, builderKindTopology, "range")
	source.Spec = map[string]any{"nodes": []any{includeNode("aa")}}
	harness.configs = append(harness.configs, source)

	document := generateBuilderDocument(t, harness, "Topology/range")
	imported := editBuilderDraft(t, harness,
		createBuilderPublishDraft(t, harness, document, "Topology/range"), document, "bb")
	published, _ := publishBuilderDraft(t, harness, imported,
		`{"mode":"topology","topology":{"name":"range","action":"update"}}`, http.StatusOK)

	diagram := openPublishedBuilderDocument(t, harness, "range")
	opened := createBuilderPublishDraft(t, harness, diagram.document, "builder-doc/"+diagram.id)

	for _, test := range []struct {
		name  string
		draft builderDraftResponse
	}{
		{name: "imported draft", draft: published.Draft},
		{name: "draft opened from the diagram", draft: opened},
	} {
		t.Run(test.name, func(t *testing.T) {
			current := openPublishedBuilderDocument(t, harness, "range")

			deleted := harness.do(builderRequest{
				method: http.MethodDelete, path: "/builder/documents/" + current.id, user: builderAlice, ifMatch: current.etag,
			})
			if deleted.Code != http.StatusNoContent {
				t.Fatalf("DELETE /builder/documents/%s: status = %d, want %d: %s",
					current.id, deleted.Code, http.StatusNoContent, deleted.Body)
			}

			again, _ := publishBuilderDraft(t, harness, test.draft, create, http.StatusOK)
			if len(again.Stages) < 2 || again.Stages[1].Status != "created" {
				t.Errorf("publishing range again: stages = %+v, want the topology created", again.Stages)
			}

			if got := topologyHostnames(t, harness, "range"); !slices.Equal(got, []string{"aa", "bb"}) {
				t.Errorf("publishing range again: nodes = %q, want [aa bb]", got)
			}
		})
	}
}

// TestBuilderPublishForkUpdatesWhatItsDraftPublished publishes a fork of a
// draft over what the draft published, but not over a later publication.
func TestBuilderPublishForkUpdatesWhatItsDraftPublished(t *testing.T) {
	const update = `{"mode":"topology","topology":{"name":"lab","action":"update"}}`

	// Draft "original" publishes topology lab with node aa, with the body
	// given or the topology alone.
	start := func(t *testing.T, body ...string) (*builderHarness, builderDraftResponse, *bdoc.Document) {
		t.Helper()

		body = append(body, `{"mode":"topology","topology":{"name":"lab","action":"create"}}`)
		harness := newBuilderHarness(t)
		document := bdoc.NewDocument("lab")
		original := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document), document, "aa")
		published, _ := publishBuilderDraft(t, harness, original, body[0], http.StatusOK)

		return harness, published.Draft, document
	}

	// Forks the draft as user. The fork keeps the draft's source token and
	// records what the draft last published.
	fork := func(
		t *testing.T, harness *builderHarness, original builderDraftResponse, document *bdoc.Document,
	) builderDraftResponse {
		t.Helper()

		recorder := forkBuilderDraft(t, harness, builderAlice, nil, original.ID, document)
		if recorder.Code != http.StatusCreated {
			t.Fatalf("forking %s: status = %d, want %d: %s", original.ID, recorder.Code, http.StatusCreated, recorder.Body)
		}

		var forked builderDraftResponse
		decodeBuilderAnswer(t, recorder, &forked)

		if forked.SourceToken != original.SourceToken {
			t.Errorf("forking %s: source token = %q, want the draft's %q", original.ID, forked.SourceToken, original.SourceToken)
		}

		published := original.Publication
		if published == nil {
			t.Fatalf("draft %s has no publication to fork", original.ID)
		}

		want := &bapi.ForkedPublication{
			DocumentID: published.DocumentID, TopologyTarget: published.TopologyTarget, ExperimentTarget: published.ExperimentTarget,
		}
		if diff := cmp.Diff(want, forked.Forked); diff != "" {
			t.Errorf("forking %s: forked publication mismatch (-want +got):\n%s", original.ID, diff)
		}

		return forked
	}

	// Adds node bb to the fork and publishes it with body, expecting status.
	// Returns the reason for a refusal.
	publishFork := func(
		t *testing.T, harness *builderHarness, forked builderDraftResponse, document *bdoc.Document,
		body string, status int,
	) string {
		t.Helper()

		document.Nodes = append(document.Nodes, bdoc.Node{
			ID: bdoc.DeviceNodeID("bb"), Kind: bdoc.NodeKindDevice, Label: "bb",
			Device: &bdoc.Device{Hostname: "bb", Spec: includeNode("bb"), Interfaces: []bdoc.InterfaceHandle{}},
		})

		data, err := bapi.EncodeDocument(document)
		if err != nil {
			t.Fatalf("EncodeDocument returned error: %v", err)
		}

		path := "/builder/drafts/" + forked.ID
		recorder := harness.do(builderRequest{
			method: http.MethodPost, path: path + "/snapshots", body: `{"summary":"added b","document":` + string(data) + `}`,
			user: forked.CreatedBy, ifMatch: forked.ETag,
		})
		if recorder.Code != http.StatusCreated {
			t.Fatalf("saving the fork's edit: status = %d, want %d: %s", recorder.Code, http.StatusCreated, recorder.Body)
		}

		decodeBuilderAnswer(t, recorder, &forked)

		recorder = harness.do(builderRequest{
			method: http.MethodPost, path: path + "/publish", body: body, user: forked.CreatedBy, ifMatch: forked.ETag,
		})
		if recorder.Code != status {
			t.Fatalf("publishing the fork %s: status = %d, want %d: %s", body, recorder.Code, status, recorder.Body)
		}

		return builderRefusal(t, recorder).Message
	}

	t.Run("the topology the draft published", func(t *testing.T) {
		harness, original, document := start(t)

		publishFork(t, harness, fork(t, harness, original, document), document, update, http.StatusOK)

		if got := topologyHostnames(t, harness, "lab"); !slices.Equal(got, []string{"aa", "bb"}) {
			t.Errorf("publishing the fork: nodes = %q, want [aa bb]", got)
		}
	})

	t.Run("with the experiment the draft published", func(t *testing.T) {
		harness, original, document := start(t, `{"mode":"topology-experiment",`+
			`"topology":{"name":"lab","action":"create"},"experiment":{"name":"exp","action":"create"}}`)

		publishFork(t, harness, fork(t, harness, original, document), document,
			`{"mode":"topology-experiment","topology":{"name":"lab","action":"update"},`+
				`"experiment":{"name":"exp","action":"update"}}`, http.StatusOK)

		if !slices.Equal(harness.reconfigured, []string{"exp"}) {
			t.Errorf("publishing the fork: configured = %q, want [exp]", harness.reconfigured)
		}
	})

	t.Run("published again after the fork", func(t *testing.T) {
		harness, original, document := start(t)
		forked := *document
		forked.Nodes = slices.Clone(document.Nodes)
		draft := fork(t, harness, original, &forked)

		// The original draft publishes again, so lab no longer holds what it
		// published when it was forked.
		edited := editBuilderDraft(t, harness, original, document, "cc")
		publishBuilderDraft(t, harness, edited, update, http.StatusOK)

		writes := harness.configWrites
		if reason := publishFork(t, harness, draft, &forked, update, http.StatusConflict); reason !=
			"topology lab is not the source of this draft" {
			t.Errorf("publishing the fork: refusal = %q, want %q", reason, "topology lab is not the source of this draft")
		}

		if got := harness.configWrites - writes; got != 0 {
			t.Errorf("publishing the refused fork wrote %d configs, want none", got)
		}
	})

	t.Run("refused for a draft that does not exist", func(t *testing.T) {
		harness, _, document := start(t)
		role := builderUserRole()

		recorder := forkBuilderDraft(t, harness, builderBob, role, "id-missing", document)
		if recorder.Code != http.StatusNotFound {
			t.Errorf("fork: status = %d, want %d: %s", recorder.Code, http.StatusNotFound, recorder.Body.String())
		}

		var listing struct {
			Drafts []builderDraftResponse `json:"drafts"`
		}

		harness.as(builderBob, role).doDecode(builderRequest{method: http.MethodGet, path: "/builder/drafts"}, http.StatusOK, &listing)

		if slices.ContainsFunc(listing.Drafts, func(draft builderDraftResponse) bool {
			return draft.CreatedBy == builderBob
		}) {
			t.Errorf("GET /builder/drafts as bob = %+v, want none created by the refused fork", listing.Drafts)
		}
	})
}

func TestBuilderPublishAfterThePublishedSnapshotAgedOut(t *testing.T) {
	const update = `{"mode":"topology-experiment","topology":{"name":"lab","action":"update"},` +
		`"experiment":{"name":"exp","action":"update"}}`

	// Publishes lab and exp, saves once and deletes the published snapshot, as
	// TestPruningKeepsAnAgedOutPublication in api/builder ages it out.
	aged := func(t *testing.T) (*builderHarness, builderDraftResponse, *bdoc.Document) {
		t.Helper()

		harness := newBuilderHarness(t)
		document := bdoc.NewDocument("lab")
		draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document), document, "aa")
		response, _ := publishBuilderDraft(t, harness, draft, `{"mode":"topology-experiment",`+
			`"topology":{"name":"lab","action":"create"},"experiment":{"name":"exp","action":"create"}}`, http.StatusOK)
		published := response.Draft.Publication
		if published == nil {
			t.Fatalf("publishing lab and exp: draft publication = nil, want one")
		}

		draft = response.Draft

		draft = editBuilderDraft(t, harness, draft, document, "bb")

		deleted := harness.do(builderRequest{
			method: http.MethodDelete, user: builderAlice, ifMatch: draft.ETag,
			path: "/builder/drafts/" + draft.ID + "/snapshots/" + published.SnapshotID,
		})
		if deleted.Code != http.StatusOK {
			t.Fatalf("deleting the published snapshot: status = %d, want %d: %s", deleted.Code, http.StatusOK, deleted.Body)
		}

		decodeBuilderAnswer(t, deleted, &draft)

		if draft.Snapshots != 2 {
			t.Errorf("deleting the published snapshot: snapshots = %d, want 2", draft.Snapshots)
		}

		if draft.Publication == nil || draft.Publication.SnapshotID != published.SnapshotID ||
			draft.Publication.DocumentID != published.DocumentID {
			t.Errorf("deleting the published snapshot: publication = %+v, want it kept as %+v", draft.Publication, published)
		}

		if !draft.Dirty {
			t.Error("deleting the published snapshot: dirty = false, want true")
		}

		recorder := harness.do(builderRequest{
			method: http.MethodGet, user: builderAlice,
			path: "/builder/drafts/" + draft.ID + "/snapshots/" + published.SnapshotID,
		})
		if recorder.Code != http.StatusNotFound {
			t.Errorf("GET the published snapshot %s: status = %d, want %d: %s",
				published.SnapshotID, recorder.Code, http.StatusNotFound, recorder.Body)
		}

		return harness, draft, document
	}

	t.Run("by the draft", func(t *testing.T) {
		harness, draft, _ := aged(t)

		response, _ := publishBuilderDraft(t, harness, draft, update, http.StatusOK)

		if !slices.Equal(harness.reconfigured, []string{"exp"}) {
			t.Errorf("publishing lab and exp: configured = %q, want [exp]", harness.reconfigured)
		}

		if response.Draft.Dirty {
			t.Error("publishing lab and exp: dirty = true, want false")
		}

		if published := response.Draft.Publication; published == nil || published.SnapshotID != response.Draft.SnapshotID {
			t.Errorf("publishing lab and exp: publication = %+v, want the current snapshot %s published",
				published, response.Draft.SnapshotID)
		}
	})

	t.Run("by a draft that forks it", func(t *testing.T) {
		harness, draft, document := aged(t)

		recorder := forkBuilderDraft(t, harness, builderAlice, nil, draft.ID, document)
		if recorder.Code != http.StatusCreated {
			t.Fatalf("forking %s: status = %d, want %d: %s", draft.ID, recorder.Code, http.StatusCreated, recorder.Body)
		}

		var forked builderDraftResponse
		decodeBuilderAnswer(t, recorder, &forked)

		if forked.Forked == nil || draft.Publication == nil || forked.Forked.DocumentID != draft.Publication.DocumentID {
			t.Errorf("forking %s: forked publication = %+v, want the draft's %+v", draft.ID, forked.Forked, draft.Publication)
		}

		publishBuilderDraft(t, harness, editBuilderDraft(t, harness, forked, document, "cc"), update, http.StatusOK)

		if !slices.Equal(harness.reconfigured, []string{"exp"}) {
			t.Errorf("publishing the fork: configured = %q, want [exp]", harness.reconfigured)
		}
	})
}

// TestBuilderForkOfAnUnnamedPublication forks a draft whose publication, of
// an older version, does not name its document: the fork then owns none.
func TestBuilderForkOfAnUnnamedPublication(t *testing.T) {
	harness := newBuilderHarness(t)
	document := bdoc.NewDocument("lab")
	published, _ := publishBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document),
		`{"mode":"topology","topology":{"name":"lab","action":"create"}}`, http.StatusOK)

	record, err := harness.store.GetRecord(bapi.NamespaceDrafts, published.Draft.ID)
	if err != nil {
		t.Fatalf("reading draft %s: %v", published.Draft.ID, err)
	}

	named := `"documentId":"` + published.Draft.Publication.DocumentID + `"`
	if !strings.Contains(string(record.Value), named) {
		t.Fatalf("draft %s = %s, want it to hold %s", published.Draft.ID, record.Value, named)
	}

	harness.store.SetValue(bapi.NamespaceDrafts, published.Draft.ID,
		[]byte(strings.Replace(string(record.Value), named, `"documentId":""`, 1)))

	recorder := forkBuilderDraft(t, harness, builderBob, nil, published.Draft.ID, document)
	if err := builderStatusError(recorder, http.StatusCreated); err != nil {
		t.Fatalf("POST /builder/drafts forking %s: %v", published.Draft.ID, err)
	}

	var fork builderDraftResponse

	harness.decode(recorder, &fork)

	if fork.Forked != nil {
		t.Errorf("fork of %s: forked = %+v, want none", published.Draft.ID, fork.Forked)
	}
}

// labExperimentFixture returns topology "lab" with node a, and experiment
// "exp" built from it.
func labExperimentFixture(t *testing.T) []store.Config {
	t.Helper()

	lab := builderConfig(t, builderKindTopology, "lab")
	lab.Spec = map[string]any{"nodes": []any{includeNode("aa")}}

	experiment := builderConfig(t, kindExperiment, "exp")
	experiment.Spec = map[string]any{
		"topology": map[string]any{"nodes": []any{includeNode("aa")}},
		"vlans":    map[string]any{"aliases": map[string]any{}},
	}
	experiment.Metadata.Annotations = store.Annotations{"topology": "lab"}

	return []store.Config{lab, experiment}
}

// TestBuilderPublishExperimentAgainAfterEdits publishes a topology and an
// experiment again. Each update runs configure, and a failed one is retried.
func TestBuilderPublishExperimentAgainAfterEdits(t *testing.T) {
	const update = `{"mode":"topology-experiment","topology":{"name":"lab","action":"update"},` +
		`"experiment":{"name":"exp","action":"update"}}`

	for _, test := range []struct {
		name  string
		start func(*testing.T, *builderHarness) (builderDraftResponse, *bdoc.Document)
	}{
		{
			name: "imported experiment",
			start: func(t *testing.T, harness *builderHarness) (builderDraftResponse, *bdoc.Document) {
				t.Helper()

				harness.configs = append(harness.configs, labExperimentFixture(t)...)
				document := generateBuilderDocument(t, harness, "Experiment/exp")

				return createBuilderPublishDraft(t, harness, document, "Experiment/exp"), document
			},
		},
		{
			name: "new diagram",
			start: func(t *testing.T, harness *builderHarness) (builderDraftResponse, *bdoc.Document) {
				t.Helper()

				document := bdoc.NewDocument("lab")
				draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document), document, "aa")
				published, _ := publishBuilderDraft(t, harness, draft,
					`{"mode":"topology-experiment","topology":{"name":"lab","action":"create"},`+
						`"experiment":{"name":"exp","action":"create"}}`, http.StatusOK)

				if harness.experimentWrites != 1 || len(harness.reconfigured) != 0 {
					t.Errorf("creating exp: %d experiments created and %q configured, want 1 created, which configures it",
						harness.experimentWrites, harness.reconfigured)
				}

				return published.Draft, document
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newBuilderHarness(t)
			draft, document := test.start(t, harness)

			// The configure stage changes the experiment's spec, as apps do, so
			// publishing again compares the experiment with its digest after it.
			harness.configuring = func(name string) {
				setExperimentSpec(harness, name, "schedules", map[string]any{"aa": fmt.Sprintf("host%d", len(harness.reconfigured))})
			}

			draft = editBuilderDraft(t, harness, draft, document, "bb")
			before, err := harness.getConfig("Experiment/exp")
			if err != nil {
				t.Fatalf("experiment missing: %v", err)
			}

			harness.failReconfigure = true
			failed, _ := publishBuilderDraft(t, harness, draft, update, http.StatusInternalServerError)
			harness.failReconfigure = false

			if failed.Status != bapi.PublishPartial {
				t.Errorf("publishing with configure failing: status = %q, want %q", failed.Status, bapi.PublishPartial)
			}

			if len(failed.Stages) == 0 {
				t.Fatalf("publishing with configure failing: stages = none, want the experiment stage failed last")
			}

			if last := failed.Stages[len(failed.Stages)-1]; last.Name != builderPublishStageExperiment ||
				last.Status != bapi.PublishFailed {
				t.Errorf("publishing with configure failing: last stage = %+v, want the experiment stage failed", last)
			}

			after, err := harness.getConfig("Experiment/exp")
			if err != nil {
				t.Fatalf("experiment missing: %v", err)
			}

			if diff := cmp.Diff(before.Spec, after.Spec); diff != "" {
				t.Errorf("publishing with configure failing changed the experiment spec (-want +got):\n%s", diff)
			}

			for _, hostname := range []string{"", "cc"} {
				if hostname != "" {
					draft = editBuilderDraft(t, harness, draft, document, hostname)
				}

				published, _ := publishBuilderDraft(t, harness, draft, update, http.StatusOK)
				if len(published.Stages) < 2 {
					t.Errorf("publishing lab and exp with %q: stages = %+v, want the experiment updated", hostname, published.Stages)
				} else if last := published.Stages[len(published.Stages)-2]; last.Name != builderPublishStageExperiment ||
					last.Status != "updated" {
					t.Errorf("publishing lab and exp with %q: stages = %+v, want the experiment updated", hostname, published.Stages)
				}

				draft = published.Draft
			}

			if !slices.Equal(harness.reconfigured, []string{"exp", "exp"}) {
				t.Errorf("publishing lab and exp twice: configured = %q, want exp after each update", harness.reconfigured)
			}

			if got := topologyHostnames(t, harness, "lab"); !slices.Equal(got, []string{"aa", "bb", "cc"}) {
				t.Errorf("publishing lab and exp twice: nodes = %q, want [aa bb cc]", got)
			}
		})
	}
}

// TestBuilderPublishRepairsDocument repairs a damaged document copy: the
// metadata and the new content are stored together, so nothing is left to
// clean up and nothing warns.
func TestBuilderPublishRepairsDocument(t *testing.T) {
	for _, tt := range []struct {
		name   string
		damage func(harness *builderHarness, id string)
	}{
		{name: "missing content", damage: func(harness *builderHarness, id string) {
			harness.store.Drop(bapi.NamespaceContent, "published/"+id)
		}},
		{name: "damaged metadata", damage: func(harness *builderHarness, id string) {
			harness.store.SetValue(bapi.NamespacePublished, id, []byte("not metadata"))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			harness := newBuilderHarness(t)
			document := bdoc.NewDocument("rep")
			draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document), document, "aa")
			published, _ := publishBuilderDraft(t, harness, draft,
				`{"mode":"topology","topology":{"name":"rep","action":"create"}}`, http.StatusOK)

			id := builderTopologyReference(t, harness, "rep").StoredID("rep")
			tt.damage(harness, id)

			if _, _, err := harness.service.GetPublishedDocumentData(context.Background(), id); !errors.Is(err, bapi.ErrCorrupt) {
				t.Fatalf("GetPublishedDocumentData(the damaged document of rep) error = %v, want ErrCorrupt", err)
			}

			var response builderPublishResponse

			recorder := harness.doDecode(builderRequest{
				method: http.MethodPost,
				path:   "/builder/drafts/" + published.Draft.ID + "/publish",
				body:   `{"mode":"topology","topology":{"name":"rep","action":"update"}}`,
				user:   builderAlice, ifMatch: published.Draft.ETag,
			}, http.StatusOK, &response)

			if warning := builderWarning(recorder); warning != "" {
				t.Errorf("republishing rep: Warning header = %q, want none", warning)
			}

			if len(response.Warnings) != 0 {
				t.Errorf("republishing rep: warnings = %+v, want none", response.Warnings)
			}

			if got := builderTopologyReference(t, harness, "rep").StoredID("rep"); got != id {
				t.Errorf("republishing rep: topology names document %q, want %q", got, id)
			}

			if _, _, err := harness.service.GetPublishedDocumentData(context.Background(), id); err != nil {
				t.Errorf("GetPublishedDocumentData(the repaired document of rep) returned error: %v", err)
			}
		})
	}
}

// TestBuilderPublishOverAnUnreadableDocument answers a publication to a topology
// whose own document cannot be read. A damaged one counts as changed by someone
// else, or as published when the draft publishes the same content again.
func TestBuilderPublishOverAnUnreadableDocument(t *testing.T) {
	const unreadable = "unable to read the Builder document of topology rep"

	for _, tt := range []struct {
		name string
		// edited is set when the draft changed after it published the topology.
		edited bool
		// down is set when the store fails, and not when the record is damaged.
		down    bool
		status  int
		message string
	}{
		{name: "damaged, the same content", status: http.StatusOK},
		{
			name: "damaged, an edited draft", edited: true,
			status: http.StatusConflict, message: "topology rep changed after this draft published it",
		},
		{name: "store down, the same content", down: true, status: http.StatusInternalServerError, message: unreadable},
		{
			name: "store down, an edited draft", down: true, edited: true,
			status: http.StatusInternalServerError, message: unreadable,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			harness := newBuilderHarnessWith(t, []builderOption{previewDisks(nil)})
			document := bdoc.NewDocument("rep")
			draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document), document, "aa")
			published, _ := publishBuilderDraft(t, harness, draft,
				`{"mode":"topology","topology":{"name":"rep","action":"create"}}`, http.StatusOK)
			draft = published.Draft

			// With a file too, whether the topology holds the publication is read from the store.
			reference := builderTopologyReference(t, harness, "rep")
			reference.Path = builderTestFile
			setBuilderTopologyReference(t, harness, "rep", reference)

			if tt.edited {
				draft = editBuilderDraft(t, harness, draft, document, "bb")
			}

			if tt.down {
				harness.records.beforeRead = builderRecordsDown(bapi.NamespacePublished)
			} else {
				harness.store.SetValue(bapi.NamespacePublished, reference.ID, []byte("not metadata"))
			}

			if tt.status == http.StatusOK {
				recorder, preview := previewBuilderDraft(t, harness, draft, nil,
					`{"mode":"topology","topology":{"name":"rep","action":"update"},"dryRun":true}`)
				if preview.Changes == nil || preview.Changes.Topology.Action != bapi.ChangeUnchanged {
					t.Errorf("dry run of rep = %d %s, want the topology unchanged", recorder.Code, recorder.Body)
				}

				return
			}

			if _, message := publishBuilderDraft(t, harness, draft,
				`{"mode":"topology","topology":{"name":"rep","action":"update"}}`, tt.status); message != tt.message {
				t.Errorf("publishing rep: message = %q, want %q", message, tt.message)
			}
		})
	}
}

// setExperimentSpec changes one field of a stored experiment's spec, as
// someone else, or an app, does.
func setExperimentSpec(harness *builderHarness, name, key string, value any) {
	for i := range harness.configs {
		if harness.configs[i].FullName() == "Experiment/"+name {
			harness.configs[i].Spec = maps.Clone(harness.configs[i].Spec)
			harness.configs[i].Spec[key] = value
		}
	}
}

// TestBuilderPublishExperimentRefusesOthersChanges refuses to update an
// experiment this draft did not publish, or one changed since.
func TestBuilderPublishExperimentRefusesOthersChanges(t *testing.T) {
	const (
		topologyUpdate = `{"mode":"topology","topology":{"name":"lab","action":"update"}}`
		bothUpdate     = `{"mode":"topology-experiment","topology":{"name":"lab","action":"update"},` +
			`"experiment":{"name":"%s","action":"update"}}`
	)

	for _, test := range []struct {
		name, experiment, reason string
		start                    func(*testing.T, *builderHarness) (builderDraftResponse, *bdoc.Document)
	}{
		{
			// It published only the topology of the experiment it was imported
			// from, which someone has changed since the import.
			name: "imported experiment", experiment: "exp",
			reason: "experiment exp changed on the server after this diagram was made from it, " +
				"so the diagram cannot be published under any name. " +
				"Import it again, then copy your changes to the new draft",
			start: func(t *testing.T, harness *builderHarness) (builderDraftResponse, *bdoc.Document) {
				t.Helper()

				harness.configs = append(harness.configs, labExperimentFixture(t)...)
				document := generateBuilderDocument(t, harness, "Experiment/exp")
				draft := editBuilderDraft(t, harness,
					createBuilderPublishDraft(t, harness, document, "Experiment/exp"), document, "bb")
				published, _ := publishBuilderDraft(t, harness, draft, topologyUpdate, http.StatusOK)

				return published.Draft, document
			},
		},
		{
			// Someone else built an experiment from the topology it published.
			name: "experiment of its topology", experiment: "other",
			reason: "experiment other is not the source of this draft",
			start: func(t *testing.T, harness *builderHarness) (builderDraftResponse, *bdoc.Document) {
				t.Helper()

				document := bdoc.NewDocument("lab")
				draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document), document, "aa")
				published, _ := publishBuilderDraft(t, harness, draft,
					`{"mode":"topology","topology":{"name":"lab","action":"create"}}`, http.StatusOK)

				other := builderConfig(t, kindExperiment, "other")
				other.Spec = map[string]any{
					"topology": map[string]any{"nodes": []any{includeNode("aa")}},
					"vlans":    map[string]any{"aliases": map[string]any{}},
				}
				other.Metadata.Annotations = store.Annotations{"topology": "lab"}
				harness.configs = append(harness.configs, other)

				return published.Draft, document
			},
		},
		{
			// It published the experiment, which someone has changed since.
			name: "published experiment", experiment: "exp",
			reason: "experiment exp changed after this draft published it",
			start: func(t *testing.T, harness *builderHarness) (builderDraftResponse, *bdoc.Document) {
				t.Helper()

				document := bdoc.NewDocument("lab")
				draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document), document, "aa")
				published, _ := publishBuilderDraft(t, harness, draft,
					`{"mode":"topology-experiment","topology":{"name":"lab","action":"create"},`+
						`"experiment":{"name":"exp","action":"create"}}`, http.StatusOK)

				return published.Draft, document
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newBuilderHarness(t)
			draft, document := test.start(t, harness)

			setExperimentSpec(harness, test.experiment, "schedules", map[string]any{"aa": "theirs"})
			draft = editBuilderDraft(t, harness, draft, document, "cc")
			writes := harness.configWrites

			if _, reason := publishBuilderDraft(t, harness, draft,
				fmt.Sprintf(bothUpdate, test.experiment), http.StatusConflict); reason != test.reason {
				t.Errorf("updating %s: refusal = %q, want %q", test.experiment, reason, test.reason)
			}

			if harness.configWrites != writes || len(harness.reconfigured) != 0 {
				t.Errorf("updating %s wrote %d configs and configured %q, want none",
					test.experiment, harness.configWrites-writes, harness.reconfigured)
			}

			exp, err := harness.getConfig("Experiment/" + test.experiment)
			if err != nil {
				t.Fatalf("experiment %s missing: %v", test.experiment, err)
			}

			if diff := cmp.Diff(any(map[string]any{"aa": "theirs"}), exp.Spec["schedules"]); diff != "" {
				t.Errorf("updating %s changed their schedules (-want +got):\n%s", test.experiment, diff)
			}
		})
	}
}

// TestBuilderPublishKeepsExperimentStartedWhileConfiguring leaves an experiment
// the CLI started during a failed configure stage as it is.
func TestBuilderPublishKeepsExperimentStartedWhileConfiguring(t *testing.T) {
	harness := newBuilderHarness(t, labExperimentFixture(t)...)
	document := generateBuilderDocument(t, harness, "Experiment/exp")
	draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document, "Experiment/exp"), document, "bb")

	started := map[string]any{"startTime": "2026-01-01T00:00:00Z"}
	harness.failReconfigure = true
	harness.configuring = func(name string) {
		for i := range harness.configs {
			if harness.configs[i].FullName() == "Experiment/"+name {
				harness.configs[i].Status = started
			}
		}
	}

	publishBuilderDraft(t, harness, draft,
		`{"mode":"topology-experiment","topology":{"name":"lab","action":"update"},`+
			`"experiment":{"name":"exp","action":"update"}}`, http.StatusInternalServerError)

	exp, err := harness.getConfig("Experiment/exp")
	if err != nil {
		t.Fatalf("experiment missing: %v", err)
	}

	if diff := cmp.Diff(started, exp.Status); diff != "" {
		t.Errorf("publishing exp with configure failing: status mismatch (-want +got):\n%s", diff)
	}
}

// TestBuilderPublishExperimentUpdateRereadsUnderLock reads the experiment again
// under its lock: a started one is refused, and other changes are kept.
func TestBuilderPublishExperimentUpdateRereadsUnderLock(t *testing.T) {
	const update = `{"mode":"topology-experiment","topology":{"name":"lab","action":"update"},` +
		`"experiment":{"name":"exp","action":"update"}}`

	harness := newBuilderHarness(t, labExperimentFixture(t)...)
	document := generateBuilderDocument(t, harness, "Experiment/exp")
	draft := editBuilderDraft(t, harness, createBuilderPublishDraft(t, harness, document, "Experiment/exp"), document, "bb")

	// change sets the experiment's status and, unless deployMode is "", its
	// deploy mode.
	change := func(status map[string]any, deployMode string) func(string) {
		return func(name string) {
			for i := range harness.configs {
				if harness.configs[i].FullName() == "Experiment/"+name {
					harness.configs[i].Status = status

					if deployMode != "" {
						harness.configs[i].Spec = maps.Clone(harness.configs[i].Spec)
						harness.configs[i].Spec["deployMode"] = deployMode
					}
				}
			}
		}
	}

	harness.lockedExperiment = change(map[string]any{"startTime": "2026-01-01T00:00:00Z"}, "")
	running, _ := publishBuilderDraft(t, harness, draft, update, http.StatusConflict)

	if running.Status != bapi.PublishPartial {
		t.Errorf("publishing to a started exp: status = %q, want %q", running.Status, bapi.PublishPartial)
	}

	if len(running.Stages) == 0 {
		t.Fatalf("publishing to a started exp: stages = none, want the experiment stage failed last")
	}

	want := builderPublishStage{
		Name: builderPublishStageExperiment, Status: bapi.PublishFailed,
		Message: "experiment publication failed: cannot update a running experiment",
	}
	if diff := cmp.Diff(want, running.Stages[len(running.Stages)-1],
		cmpopts.IgnoreFields(builderPublishStage{}, "Config")); diff != "" {
		t.Errorf("publishing to a started exp: last stage mismatch (-want +got):\n%s", diff)
	}

	if len(harness.reconfigured) != 0 {
		t.Errorf("publishing to a started exp: configured = %q, want none", harness.reconfigured)
	}

	// Stopped again, it is changed once more after preflight.
	change(nil, "")("exp")
	harness.lockedExperiment = change(map[string]any{"apps": map[string]any{"kept": true}}, "no-headnode")
	publishBuilderDraft(t, harness, draft, update, http.StatusOK)

	updated, err := harness.getConfig("Experiment/exp")
	if err != nil {
		t.Fatalf("experiment missing: %v", err)
	}

	if diff := cmp.Diff(map[string]any{"apps": map[string]any{"kept": true}}, updated.Status); diff != "" {
		t.Errorf("publishing exp: status set under the lock mismatch (-want +got):\n%s", diff)
	}

	if got := updated.Spec["deployMode"]; got != "no-headnode" {
		t.Errorf("publishing exp: deployMode = %v, want the no-headnode set under the lock", got)
	}

	topology, _ := updated.Spec["topology"].(map[string]any)
	if nodes, _ := topology["nodes"].([]any); len(nodes) != 2 {
		t.Errorf("publishing exp: topology = %v, want nodes aa and bb", topology)
	}
}

// TestBuilderPublishRefusesExperimentNamesBeforeWriting refuses, before any
// write, the name "all" and, in auto bridge mode, a name too long for a bridge.
func TestBuilderPublishRefusesExperimentNamesBeforeWriting(t *testing.T) {
	mode := string(common.BridgeMode)
	t.Cleanup(func() { _ = common.SetBridgeMode(mode) })

	setBridgeMode := func(t *testing.T, mode common.BridgingMode) {
		t.Helper()

		if err := common.SetBridgeMode(string(mode)); err != nil {
			t.Fatalf("SetBridgeMode(%q) returned error: %v", mode, err)
		}
	}

	for _, test := range []struct {
		name, experiment string
		bridge           common.BridgingMode
		want             string
	}{
		{name: "reserved", experiment: "ALL", bridge: common.BridgeModeManual, want: "experiment ALL is reserved"},
		{
			name: "auto bridge", experiment: "sixteen-chars-xy", bridge: common.BridgeModeAuto,
			want: "experiment sixteen-chars-xy has a name longer than 15 characters",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			setBridgeMode(t, test.bridge)
			harness := newBuilderHarness(t)
			draft := harness.createDraft(builderAlice, "names")

			_, reason := publishBuilderDraft(t, harness, draft,
				`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},`+
					`"experiment":{"name":"`+test.experiment+`","action":"create"}}`, http.StatusUnprocessableEntity)
			if !strings.HasPrefix(reason, test.want) {
				t.Errorf("publishing experiment %s: refusal = %q, want it to start with %q", test.experiment, reason, test.want)
			}

			if writes, documents := harness.configWrites, harness.store.Count(bapi.NamespacePublished); writes != 0 || documents != 0 {
				t.Errorf("publishing experiment %s wrote %d configs and %d published documents, want none",
					test.experiment, writes, documents)
			}
		})
	}

	// Fifteen characters are allowed.
	setBridgeMode(t, common.BridgeModeAuto)
	harness := newBuilderHarness(t)
	publishBuilderDraft(t, harness, harness.createDraft(builderAlice, "names"),
		`{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},`+
			`"experiment":{"name":"fifteen-chars-x","action":"create"}}`, http.StatusOK)
}

// TestIncludeClashRefusal checks the refusal for each number of include
// clashes: none, one, a few, and more than it lists by name.
func TestIncludeClashRefusal(t *testing.T) {
	clash := func(hostname, include string) bdoc.HostnameClash {
		return bdoc.HostnameClash{Include: include, Hostname: hostname}
	}

	const rename = ", and phēnix rejects duplicate hostnames. Rename them here or in those topologies"

	tests := []struct {
		name    string
		clashes []bdoc.HostnameClash
		want    string
	}{
		{name: "none"},
		{
			name:    "one",
			clashes: []bdoc.HostnameClash{clash("web", "shared")},
			want: "cannot publish topology root: node web is also in its included topology shared, " +
				"and phēnix rejects duplicate hostnames. Rename the node here or in shared",
		},
		{
			name:    "two",
			clashes: []bdoc.HostnameClash{clash("web", "shared"), clash("db", "other")},
			want: "cannot publish topology root: nodes web (in shared) and db (in other) are also " +
				"in its included topologies" + rename,
		},
		{
			name: "three",
			clashes: []bdoc.HostnameClash{
				clash("web", "shared"), clash("db", "other"), clash("dns", "shared"),
			},
			want: "cannot publish topology root: nodes web (in shared), db (in other) and dns (in shared) " +
				"are also in its included topologies" + rename,
		},
		{
			name: "five",
			clashes: []bdoc.HostnameClash{
				clash("web", "shared"), clash("db", "other"), clash("dns", "shared"),
				clash("ntp", "shared"), clash("log", "other"),
			},
			want: "cannot publish topology root: nodes web (in shared), db (in other), dns (in shared) and " +
				"2 more are also in its included topologies" + rename,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := includeClashRefusal("root", bdoc.IncludeReport{Clashes: tt.clashes})

			if tt.want == "" {
				if err != nil {
					t.Fatalf("includeClashRefusal(root, %d clashes) = %v, want nil", len(tt.clashes), err)
				}

				return
			}

			var werr *weberror.WebError
			if !errors.As(err, &werr) {
				t.Fatalf("includeClashRefusal(root, %d clashes) = %v, want a *weberror.WebError", len(tt.clashes), err)
			}

			got := []any{werr.Status, string(werr.Code), werr.Message}
			want := []any{http.StatusConflict, string(bdoc.CodePublishIncludeClash), tt.want}

			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("includeClashRefusal(root, %d clashes) mismatch (-want +got):\n%s", len(tt.clashes), diff)
			}
		})
	}
}

// TestBuilderPublishOpsBroadcast asserts the production publish operations
// broadcast a stored config and a stored experiment that runs no VMs, and
// report an experiment that the store does not hold.
func TestBuilderPublishOpsBroadcast(t *testing.T) {
	storetest.UseBolt(t)

	experiment := store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     kindExperiment,
		Metadata: store.ConfigMetadata{Name: "exp"},
		Spec:     map[string]any{"experimentName": "exp", "topology": map[string]any{"nodes": []any{}}},
	}
	if err := store.Create(&experiment); err != nil {
		t.Fatalf("store.Create(Experiment/exp) returned error: %v", err)
	}

	ops := newBuilderPublishOps()

	if err := ops.broadcastConfig(&experiment, "create"); err != nil {
		t.Errorf("broadcastConfig(Experiment/exp, create) = %v, want nil", err)
	}

	if err := ops.broadcastExperiment(t.Context(), "exp", "update"); err != nil {
		t.Errorf("broadcastExperiment(exp, update) = %v, want nil", err)
	}

	if err := ops.broadcastExperiment(t.Context(), "missing", "update"); !errors.Is(err, store.ErrNotExist) {
		t.Errorf("broadcastExperiment(missing, update) = %v, want store.ErrNotExist", err)
	}

	storetest.Use(t, builderInvalidTextStore{store.DefaultStore})

	if err := ops.broadcastExperiment(t.Context(), "exp", "update"); err == nil {
		t.Error("broadcastExperiment(exp, update) of a topology name that is not UTF-8 = nil, want an error")
	}
}

// builderInvalidTextStore gives each config it reads a topology annotation
// that is not UTF-8, which no broadcast can hold.
type builderInvalidTextStore struct{ store.Store }

func (s builderInvalidTextStore) Get(config *store.Config) error {
	err := s.Store.Get(config)
	config.Metadata.Annotations = store.Annotations{"topology": "\xff"}

	return err //nolint:wrapcheck // the wrapped store's answer
}

// TestBuilderPublishToThePhenixStore creates a topology and its experiment, and
// then updates both, with the operations and the config store of the server.
func TestBuilderPublishToThePhenixStore(t *testing.T) {
	useBaseDirTest(t)

	harness := newBuilderStoreHarness(t, nil)
	document := bdoc.NewDocument("lab")
	draft := createBuilderPublishDraft(t, harness, document)

	for _, step := range []struct {
		action, hostname string
		want             []string
	}{
		{action: "create", hostname: "aa", want: []string{"aa"}},
		{action: "update", hostname: "bb", want: []string{"aa", "bb"}},
	} {
		draft = editBuilderDraft(t, harness, draft, document, step.hostname)
		published, _ := publishBuilderDraft(t, harness, draft, fmt.Sprintf(
			`{"mode":"topology-experiment","topology":{"name":"lab","action":%[1]q},"experiment":{"name":"exp","action":%[1]q}}`,
			step.action), http.StatusOK)
		draft = published.Draft

		if len(published.Warnings) != 0 {
			t.Errorf("%s of lab and exp: warnings = %+v, want none", step.action, published.Warnings)
		}

		stored, err := experiment.Get("exp")
		if err != nil {
			t.Fatalf("experiment.Get(exp) after the %s error: %v", step.action, err)
		}

		if got := nodeHostnames(stored.Spec.Topology()); !slices.Equal(got, step.want) {
			t.Errorf("%s of lab and exp: nodes of exp = %q, want %q", step.action, got, step.want)
		}
	}
}

// builderPublishRefusalView is what a client sees of a refusal.
type builderPublishRefusalView struct {
	Status  int
	Code    string
	Message string
}

// builderPublishRefusalOf returns the view of err, the zero view for nil. It
// reports false for an error that is not a *weberror.WebError.
func builderPublishRefusalOf(err error) (builderPublishRefusalView, bool) {
	if err == nil {
		return builderPublishRefusalView{}, true
	}

	var werr *weberror.WebError
	if !errors.As(err, &werr) {
		return builderPublishRefusalView{}, false
	}

	return builderPublishRefusalView{Status: werr.Status, Code: string(werr.Code), Message: werr.Message}, true
}

// TestIncludedHostnameRefusal checks the refusal for each number of refused
// included hostnames: none, one, as many as it lists, and more.
func TestIncludedHostnameRefusal(t *testing.T) {
	refused := func(count int) []bdoc.RefusedHostname {
		names := make([]bdoc.RefusedHostname, count)
		for i := range names {
			names[i] = bdoc.RefusedHostname{Include: "shared", Reason: fmt.Sprintf("hostname h%d is reserved.", i)}
		}

		return names
	}

	const (
		prefix = "cannot publish experiment exp: In included topology shared, hostname h0 is reserved"
		listed = prefix + ". In included topology shared, hostname h1 is reserved" +
			". In included topology shared, hostname h2 is reserved"
	)

	refusal := func(message string) builderPublishRefusalView {
		return builderPublishRefusalView{
			Status: http.StatusUnprocessableEntity, Code: string(bdoc.CodePublishIncludeHostname), Message: message,
		}
	}

	tests := []struct {
		name  string
		count int
		want  builderPublishRefusalView
	}{
		{name: "none", count: 0},
		{name: "one", count: 1, want: refusal(prefix)},
		{name: "three", count: 3, want: refusal(listed)},
		{name: "four", count: 4, want: refusal(listed + ". 1 more invalid hostname")},
		{name: "five", count: 5, want: refusal(listed + ". 2 more invalid hostnames")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := builderPublishRefusalOf(includedHostnameRefusal("exp", bdoc.IncludeReport{Refused: refused(tt.count)}))
			if !ok {
				t.Fatalf("includedHostnameRefusal(exp, %d refused) is not a *weberror.WebError", tt.count)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("includedHostnameRefusal(exp, %d refused) mismatch (-want +got):\n%s", tt.count, diff)
			}
		})
	}
}

// TestBuilderPublishRoleChecks checks the experiment and source permission
// checks of a publication, and the config verb of each publish action.
func TestBuilderPublishRoleChecks(t *testing.T) {
	role := *nonBuilderRole(
		builderPolicy([]string{"experiments"}, []string{"exp"}, []string{"create", "update", "delete", "get"}),
		builderPolicy([]string{"topologies"}, []string{"topo"}, []string{"get"}),
		builderPolicy([]string{"scenarios"}, []string{"*"}, []string{"get"}),
	)

	tests := []struct {
		name string
		got  bool
		want bool
	}{
		{"experiment create", builderExperimentAllowed(role, "create", "exp"), true},
		{"experiment update", builderExperimentAllowed(role, "update", "exp"), true},
		{"experiment delete is no publish action", builderExperimentAllowed(role, "delete", "exp"), false},
		{"experiment of another name", builderExperimentAllowed(role, "create", "other"), false},
		{"topology source", builderSourceGetAllowed(role, builderKindTopology, "topo"), true},
		{"topology source of another name", builderSourceGetAllowed(role, builderKindTopology, "other"), false},
		{"experiment source", builderSourceGetAllowed(role, kindExperiment, "exp"), true},
		{"scenario source is no publish source", builderSourceGetAllowed(role, builderKindScenario, "sc"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("allowed = %t, want %t", tt.got, tt.want)
			}
		})
	}

	verbs := map[string]builderVerb{}
	for _, action := range []string{"create", "update", ""} {
		verbs[action] = builderPublishVerb(action)
	}

	want := map[string]builderVerb{"create": builderVerbCreate, "update": builderVerbUpdate, "": builderVerbUpdate}
	if diff := cmp.Diff(want, verbs); diff != "" {
		t.Errorf("builderPublishVerb mismatch (-want +got):\n%s", diff)
	}
}

// TestAuthorizePublishTargets refuses a publication whose caller may not
// write the topology, or may not write the experiment as an experiment and
// as a config.
func TestAuthorizePublishTargets(t *testing.T) {
	writes := []string{"create", "update"}
	forbidden := func(action string) builderPublishRefusalView {
		return builderPublishRefusalView{
			Status: http.StatusForbidden, Message: action + ": user alice does not have permission",
		}
	}

	topologyOnly := builderPublishRequest{Topology: builderPublishTarget{Name: "topo", Action: "create"}}
	withExperiment := builderPublishRequest{
		Topology:   builderPublishTarget{Name: "topo", Action: "update"},
		Experiment: &builderPublishTarget{Name: "exp", Action: "create"},
	}

	tests := []struct {
		name    string
		role    *rbac.Role
		request builderPublishRequest
		want    builderPublishRefusalView
	}{
		{name: "topology", role: builderFullRole(), request: topologyOnly},
		{name: "topology and experiment", role: builderFullRole(), request: withExperiment},
		{
			name:    "no topology create",
			role:    nonBuilderRole(builderPolicy([]string{"configs"}, []string{"*", "*/*"}, []string{"update"})),
			request: topologyOnly,
			want:    forbidden("publishing topology topo"),
		},
		{
			name:    "no experiment permission",
			role:    nonBuilderRole(builderPolicy([]string{"configs"}, []string{"*", "*/*"}, writes)),
			request: withExperiment,
			want:    forbidden("publishing experiment config exp"),
		},
		{
			name: "no experiment config permission",
			role: nonBuilderRole(
				builderPolicy([]string{"configs"}, []string{"Topology/*"}, writes),
				builderPolicy([]string{"experiments"}, []string{"*"}, writes),
			),
			request: withExperiment,
			want:    forbidden("publishing experiment config exp"),
		},
	}

	api := &builderAPI{}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := api.authorizePublishTargets(builderActor{user: builderAlice, role: *tt.role}, tt.request)

			got, ok := builderPublishRefusalOf(err)
			if !ok {
				t.Fatalf("authorizePublishTargets = %v, want a *weberror.WebError", err)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("authorizePublishTargets mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCheckSourceFreshness checks the source of a draft against the stored
// config before a publication writes anything.
func TestCheckSourceFreshness(t *testing.T) {
	topology := builderConfig(t, builderKindTopology, "topo")
	experiment := builderConfig(t, kindExperiment, "exp")
	undigestable := builderConfig(t, builderKindTopology, "nan")
	undigestable.Spec["weight"] = math.NaN()

	digest := func(config store.Config) string {
		t.Helper()

		value, err := bdoc.ImportDigest(config)
		if err != nil {
			t.Fatalf("ImportDigest(%s) returned error: %v", config.FullName(), err)
		}

		return value
	}

	held := documentsTestTopology(t, "held", bapi.DocumentReference{ID: "doc-1"}.EncodeReference())

	stored := map[string]*store.Config{
		topology.FullName(): &topology, experiment.FullName(): &experiment, undigestable.FullName(): &undigestable,
		held.FullName(): &held,
	}
	api := &builderAPI{drafts: newBuilderFailingHarness(t).service, getConfig: func(name string) (*store.Config, error) {
		if name == "Topology/broken" {
			return nil, errors.New("store offline")
		}

		if config, ok := stored[name]; ok {
			return config, nil
		}

		return nil, store.ErrNotExist
	}}

	source := func(kind bdoc.SourceKind, name, digest string) *bdoc.Source {
		return &bdoc.Source{Kind: kind, Name: name, Digest: digest}
	}

	const stale = "sha256:" + "00000000000000000000000000000000" + "00000000000000000000000000000000"

	changed := func(kind, name, again string) builderPublishRefusalView {
		return builderPublishRefusalView{
			Status: http.StatusConflict, Code: string(bdoc.CodePublishSourceChanged),
			Message: fmt.Sprintf("%s %s changed on the server after this diagram was made from it, "+
				"so the diagram cannot be published under any name. %s, then copy your changes to the new draft",
				kind, name, again),
		}
	}

	tests := []struct {
		name   string
		source *bdoc.Source
		token  string
		role   *rbac.Role
		want   builderPublishRefusalView
	}{
		{name: "no source"},
		{name: "a manual diagram", source: source(bdoc.SourceKindManual, "", "")},
		{name: "an upload", source: source(bdoc.SourceKindTopology, "topo", stale), token: "uploaded/Topology/topo"},
		{name: "an unchanged topology", source: source(bdoc.SourceKindTopology, "topo", digest(topology))},
		{name: "an unchanged experiment", source: source(bdoc.SourceKindExperiment, "exp", digest(experiment))},
		{name: "a deleted topology", source: source(bdoc.SourceKindTopology, "gone", stale)},
		{
			name: "a source of an unknown kind", source: source("image", "img", stale),
			want: builderPublishRefusalView{
				Status: http.StatusUnprocessableEntity, Message: "cannot publish a Builder source of kind image",
			},
		},
		{
			name: "a source the caller may not get", source: source(bdoc.SourceKindTopology, "topo", stale),
			role: nonBuilderRole(builderPolicy([]string{"configs"}, []string{"*", "*/*"}, []string{"get"})),
			want: builderPublishRefusalView{
				Status:  http.StatusForbidden,
				Message: "checking Builder source Topology/topo: user alice does not have permission",
			},
		},
		{
			name: "a source whose config the caller may not get", source: source(bdoc.SourceKindTopology, "topo", stale),
			role: nonBuilderRole(builderPolicy([]string{"topologies"}, []string{"*"}, []string{"get"})),
			want: builderPublishRefusalView{
				Status:  http.StatusForbidden,
				Message: "checking Builder source Topology/topo: user alice does not have permission",
			},
		},
		{
			name: "a document that cannot be read", source: source(bdoc.SourceKindTopology, "held", stale),
			want: builderPublishRefusalView{
				Status: http.StatusInternalServerError, Message: "unable to read the Builder document of topology held",
			},
		},
		{
			name: "a store failure", source: source(bdoc.SourceKindTopology, "broken", stale),
			want: builderPublishRefusalView{
				Status: http.StatusInternalServerError, Message: "unable to reload Builder source Topology/broken",
			},
		},
		{
			name: "a source with no digest", source: source(bdoc.SourceKindTopology, "nan", stale),
			want: builderPublishRefusalView{
				Status:  http.StatusInternalServerError,
				Message: "unable to calculate the digest of Builder source Topology/nan",
			},
		},
		{
			name: "a changed topology", source: source(bdoc.SourceKindTopology, "topo", stale),
			want: changed(builderSourceTopology, "topo", "Import it again or open its published diagram"),
		},
		{
			name: "a changed experiment", source: source(bdoc.SourceKindExperiment, "exp", stale),
			want: changed(builderSourceExperiment, "exp", "Import it again"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			role := builderFullRole()
			if tt.role != nil {
				role = tt.role
			}

			document := bdoc.NewDocument("draft")
			document.Source = tt.source
			meta := &bapi.DraftMetadata{ID: "draft-1", SourceToken: tt.token}

			err := api.checkSourceFreshness(
				t.Context(), builderActor{user: builderAlice, role: *role}, meta, &bapi.Snapshot{}, document,
			)

			got, ok := builderPublishRefusalOf(err)
			if !ok {
				t.Fatalf("checkSourceFreshness = %v, want a *weberror.WebError", err)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("checkSourceFreshness mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestExperimentHoldsDraftPublication reports whether an experiment records
// the draft, or its opened document, as its last publisher, and whether the
// experiment changed since.
func TestExperimentHoldsDraftPublication(t *testing.T) {
	meta := &bapi.DraftMetadata{ID: "draft-1", SourceToken: builderDocTokenPrefix + "doc-9"}

	experiment := func(t *testing.T, record string, spec map[string]any) *store.Config {
		t.Helper()

		config := builderConfig(t, kindExperiment, "exp")
		if spec != nil {
			config.Spec = spec
		}

		if record != "" {
			config.Metadata.Annotations = store.Annotations{builderExperimentAnnotation: record}
		}

		return &config
	}

	digest, err := bdoc.SourceDigest(*experiment(t, "", nil))
	if err != nil {
		t.Fatalf("SourceDigest returned error: %v", err)
	}

	record := func(draft, document, digest string) string {
		return builderJSON(t, builderExperimentPublication{DraftID: draft, DocumentID: document, Digest: digest})
	}

	type held struct{ Owned, Unchanged, Failed bool }

	tests := []struct {
		name   string
		config *store.Config
		want   held
	}{
		{name: "no record", config: experiment(t, "", nil)},
		{name: "an unreadable record", config: experiment(t, "{", nil)},
		{name: "another draft", config: experiment(t, record("draft-2", "doc-2", digest), nil)},
		{name: "this draft", config: experiment(t, record("draft-1", "", digest), nil), want: held{true, true, false}},
		{
			name: "the opened document", config: experiment(t, record("draft-2", "doc-9", digest), nil),
			want: held{true, true, false},
		},
		{
			name: "this draft, changed since", config: experiment(t, record("draft-1", "", "sha256:old"), nil),
			want: held{true, false, false},
		},
		{
			name:   "this draft, with no digest",
			config: experiment(t, record("draft-1", "", digest), map[string]any{"weight": math.NaN()}),
			want:   held{true, false, true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owned, unchanged, err := experimentHoldsDraftPublication(meta, tt.config)

			if diff := cmp.Diff(tt.want, held{owned, unchanged, err != nil}); diff != "" {
				t.Errorf("experimentHoldsDraftPublication mismatch (-want +got):\n%s", diff)
			}

			// An update is refused as the caller's fault, unless the experiment has no digest.
			want := http.StatusConflict

			switch {
			case tt.want.Failed:
				want = http.StatusInternalServerError
			case tt.want.Unchanged:
				want = 0
			}

			if got := builderWebStatus(experimentUpdateRefusal(meta, bdoc.NewDocument("draft"), tt.config)); got != want {
				t.Errorf("experimentUpdateRefusal status = %d, want %d", got, want)
			}
		})
	}
}

// TestBuilderUpdateMatchesSource lets a draft update only the topology and the
// experiment that its diagram was imported from.
func TestBuilderUpdateMatchesSource(t *testing.T) {
	fromTopology := &bdoc.Source{Kind: bdoc.SourceKindTopology, Name: "topo"}
	fromExperiment := &bdoc.Source{Kind: bdoc.SourceKindExperiment, Name: "exp", Topology: "topo"}

	type matches struct{ Topology, Experiment bool }

	tests := []struct {
		name   string
		source *bdoc.Source
		token  string
		// others is set to update another topology and another experiment.
		others bool
		want   matches
	}{
		{name: "no source"},
		{name: "a manual diagram", source: &bdoc.Source{Kind: bdoc.SourceKindManual}},
		{name: "a source of a later version", source: &bdoc.Source{Kind: "image", Name: "topo"}},
		{name: "the topology", source: fromTopology, want: matches{Topology: true}},
		{name: "the experiment and its topology", source: fromExperiment, want: matches{Topology: true, Experiment: true}},
		{name: "another topology", source: fromTopology, others: true},
		{name: "another experiment", source: fromExperiment, others: true},
		{name: "an uploaded topology", source: fromTopology, token: "uploaded/Topology/topo"},
		{name: "an uploaded experiment", source: fromExperiment, token: "uploaded/Experiment/exp"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			document := bdoc.NewDocument("draft")
			document.Source = tt.source
			meta := &bapi.DraftMetadata{ID: "draft-1", SourceToken: tt.token}
			topology, experiment := builderConfig(t, builderKindTopology, "topo"), "exp"

			if tt.others {
				topology.Metadata.Name, experiment = "other", "other"
			}

			got := matches{
				Topology:   topologyUpdateMatchesSource(meta, document, &topology),
				Experiment: experimentUpdateMatchesSource(meta, document, experiment),
			}
			if got != tt.want {
				t.Errorf("updates that match the source = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestExperimentPublishedDocument reads the document an experiment records
// as its last publisher, and nothing for a record it cannot follow.
func TestExperimentPublishedDocument(t *testing.T) {
	harness := newBuilderHarness(t)
	published := builderPutDocument(t, harness, builderKindTopology, "topo", "lab")
	api := &builderAPI{drafts: harness.service}

	experiment := func(record string) *store.Config {
		config := builderConfig(t, kindExperiment, "exp")
		if record != "" {
			config.Metadata.Annotations = store.Annotations{builderExperimentAnnotation: record}
		}

		return &config
	}

	record := func(document string) string {
		return builderJSON(t, builderExperimentPublication{DraftID: "draft-1", DocumentID: document, Digest: ""})
	}

	tests := []struct {
		name   string
		config *store.Config
		want   string
	}{
		{name: "no record", config: experiment("")},
		{name: "no document", config: experiment(record(""))},
		{name: "a removed document", config: experiment(record("no-such"))},
		{name: "a stored document", config: experiment(record(published.ID)), want: "lab"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ""
			if document := api.experimentPublishedDocument(t.Context(), tt.config); document != nil {
				got = document.Metadata.Name
			}

			if got != tt.want {
				t.Errorf("experimentPublishedDocument: document name = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestBuilderConfigIfExists reads a publication target, and refuses a name
// that is not one.
func TestBuilderConfigIfExists(t *testing.T) {
	stored := builderConfig(t, builderKindTopology, "topo")
	api := &builderAPI{getConfig: func(name string) (*store.Config, error) {
		switch name {
		case stored.FullName():
			return &stored, nil
		case "Topology/broken":
			return nil, errors.New("store offline")
		}

		return nil, store.ErrNotExist
	}}

	invalid := func(name string) builderPublishRefusalView {
		return builderPublishRefusalView{
			Status: http.StatusBadRequest, Code: string(bdoc.CodePublishTargetInvalid),
			Message: fmt.Sprintf("topology target %q is not a valid config name", name),
		}
	}

	type answer struct {
		Name    string
		Exists  bool
		Refusal builderPublishRefusalView
	}

	tests := []struct {
		name, kind, target string
		want               answer
	}{
		{name: "stored", kind: builderKindTopology, target: "topo", want: answer{Name: "topo", Exists: true}},
		{name: "missing", kind: builderKindTopology, target: "new"},
		{name: "empty name", kind: builderKindTopology, target: "", want: answer{Refusal: invalid("")}},
		{name: "spaces around the name", kind: builderKindTopology, target: " topo ", want: answer{Refusal: invalid(" topo ")}},
		{
			name: "unknown kind", kind: "Nope", target: "topo",
			want: answer{Refusal: builderPublishRefusalView{
				Status: http.StatusBadRequest, Code: string(bdoc.CodePublishTargetInvalid),
				Message: `nope target "topo" is not a valid config name`,
			}},
		},
		{
			name: "store failure", kind: builderKindTopology, target: "broken",
			want: answer{Refusal: builderPublishRefusalView{
				Status: http.StatusInternalServerError, Message: "unable to inspect config Topology/broken",
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config, exists, err := api.configIfExists(tt.kind, tt.target)

			refusal, ok := builderPublishRefusalOf(err)
			if !ok {
				t.Fatalf("configIfExists(%s, %q) = %v, want a *weberror.WebError", tt.kind, tt.target, err)
			}

			got := answer{Exists: exists, Refusal: refusal}
			if config != nil {
				got.Name = config.Metadata.Name
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("configIfExists(%s, %q) mismatch (-want +got):\n%s", tt.kind, tt.target, diff)
			}
		})
	}
}

// TestBuilderWriteExperimentFailures fails an experiment update at each step
// before its configure stage, and releases the lock it took.
func TestBuilderWriteExperimentFailures(t *testing.T) {
	stored := builderConfig(t, kindExperiment, "exp")
	undecodable := builderConfig(t, kindExperiment, "exp")
	undecodable.Version = "phenix.sandia.gov/v0"
	running := builderConfig(t, kindExperiment, "exp")
	running.Status = map[string]any{"startTime": "2026-01-01T00:00:00Z"}

	var (
		locked   = errors.New("experiment is locked")
		offline  = errors.New("store offline")
		rebuilt  = errors.New("rebuild failed")
		rejected = errors.New("update rejected")
	)

	tests := []struct {
		name                     string
		lock, reload, rebuild    error
		update                   error
		current                  *store.Config
		want                     error
		wantUnlocks, wantUpdates int
	}{
		{name: "the lock", lock: locked, current: &stored, want: locked},
		{name: "the reload", reload: offline, want: offline, wantUnlocks: 1},
		{name: "an undecodable experiment", current: &undecodable, wantUnlocks: 1},
		{name: "a started experiment", current: &running, want: errBuilderExperimentRunning, wantUnlocks: 1},
		{name: "the rebuild", rebuild: rebuilt, current: &stored, want: rebuilt, wantUnlocks: 1},
		{name: "the write", update: rejected, current: &stored, want: rejected, wantUnlocks: 1, wantUpdates: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unlocks, updates := 0, 0
			api := &builderAPI{
				getConfig: func(string) (*store.Config, error) {
					if tt.reload != nil {
						return nil, tt.reload
					}

					return cloneBuilderConfig(tt.current), nil
				},
				publish: builderPublishOps{
					lockExperiment:   func(string, string) error { return tt.lock },
					unlockExperiment: func(string) { unlocks++ },
					updateConfig: func(string, *store.Config) error {
						updates++

						return tt.update
					},
				},
			}
			plan := builderPublishExperimentPlan{
				action: builderPublishActionUpdate, name: "exp",
				rebuild: func(current *store.Config) (*store.Config, []bapi.HostPin, error) {
					return current, nil, tt.rebuild
				},
			}

			recorded, removed, err := api.writeExperiment(
				t.Context(), plan, &store.Config{}, nil, "", builderExperimentPublication{},
			)

			switch {
			case err == nil:
				t.Errorf("writeExperiment = nil error, want one")
			case tt.want != nil && !errors.Is(err, tt.want):
				t.Errorf("writeExperiment = %v, want %v", err, tt.want)
			}

			if recorded || removed != nil {
				t.Errorf("writeExperiment = recorded %t, removed %v, want false and none", recorded, removed)
			}

			if got := [2]int{unlocks, updates}; got != [2]int{tt.wantUnlocks, tt.wantUpdates} {
				t.Errorf("writeExperiment: unlocks and updates = %v, want %v", got, [2]int{tt.wantUnlocks, tt.wantUpdates})
			}
		})
	}
}

// TestBuilderPublishExperimentStageWarnings warns of an experiment that was
// stored but not recorded or broadcast, and writes nothing for one that an
// earlier attempt applied.
func TestBuilderPublishExperimentStageWarnings(t *testing.T) {
	tests := []struct {
		name    string
		applied bool
		want    builderPublishResponse
	}{
		{
			name: "created",
			want: builderPublishResponse{
				Stages: []builderPublishStage{{Name: "experiment", Status: "created", Config: "Experiment/exp"}},
				Warnings: []bdoc.Issue{
					bdoc.NewIssue(bdoc.CodePublishExperimentUnrecorded, "", "the server stored the experiment, but did not "+
						"record which draft published it, so this draft cannot update it again"),
					bdoc.NewIssue(bdoc.CodePublishBroadcastFailed, "",
						"the server stored the experiment, but could not broadcast its live update"),
				},
			},
		},
		{
			name: "applied", applied: true,
			want: builderPublishResponse{
				Stages: []builderPublishStage{{Name: "experiment", Status: bapi.PublishSkipped, Config: "Experiment/exp"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writes := 0
			api := &builderAPI{
				getConfig: func(string) (*store.Config, error) { return nil, errors.New("store offline") },
				publish: builderPublishOps{
					lockExperiment:   func(string, string) error { return nil },
					unlockExperiment: func(string) {},
					createExperiment: func(context.Context, string, string, string, map[string]int) error {
						writes++

						return nil
					},
					broadcastExperiment: func(context.Context, string, string) error { return errors.New("injected broadcast failure") },
				},
			}
			plan := builderPublishExperimentPlan{action: builderPublishActionCreate, name: "exp", applied: tt.applied}
			topology := builderConfig(t, builderKindTopology, "topo")

			var response builderPublishResponse

			if err := api.publishExperimentStage(
				t.Context(), plan, &topology, nil, "", builderExperimentPublication{}, &response,
			); err != nil {
				t.Fatalf("publishExperimentStage returned error: %v", err)
			}

			if diff := cmp.Diff(tt.want, response, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("publishExperimentStage mismatch (-want +got):\n%s", diff)
			}

			if want := map[bool]int{false: 1, true: 0}[tt.applied]; writes != want {
				t.Errorf("publishExperimentStage created %d experiments, want %d", writes, want)
			}
		})
	}
}

// TestRecordExperimentPublication stores which draft published an
// experiment, with the experiment's digest, and reports a record it could
// not store.
func TestRecordExperimentPublication(t *testing.T) {
	stored := builderConfig(t, kindExperiment, "exp")
	undigestable := builderConfig(t, kindExperiment, "exp")
	undigestable.Spec["weight"] = math.NaN()

	digest, err := bdoc.SourceDigest(stored)
	if err != nil {
		t.Fatalf("SourceDigest returned error: %v", err)
	}

	tests := []struct {
		name     string
		current  *store.Config
		reload   error
		annotate error
		want     *builderExperimentPublication
	}{
		{
			name: "recorded", current: &stored,
			want: &builderExperimentPublication{DraftID: "draft-1", DocumentID: "doc-1", Digest: digest},
		},
		{name: "the reload fails", reload: errors.New("store offline")},
		{name: "the experiment has no digest", current: &undigestable},
		{name: "the write fails", current: &stored, annotate: errors.New("write rejected")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var annotated *store.Config

			api := &builderAPI{
				getConfig: func(string) (*store.Config, error) {
					if tt.reload != nil {
						return nil, tt.reload
					}

					return cloneBuilderConfig(tt.current), nil
				},
				publish: builderPublishOps{annotateConfig: func(config *store.Config) error {
					annotated = config

					return tt.annotate
				}},
			}

			recorded := api.recordExperimentPublication("exp", builderExperimentPublication{DraftID: "draft-1", DocumentID: "doc-1"})
			if recorded != (tt.want != nil) {
				t.Errorf("recordExperimentPublication = %t, want %t", recorded, tt.want != nil)
			}

			if tt.want == nil {
				return
			}

			record, ok := experimentPublicationRecord(annotated)
			if !ok {
				t.Fatalf("recordExperimentPublication stored no readable record: %v", annotated.Metadata.Annotations)
			}

			if diff := cmp.Diff(*tt.want, record); diff != "" {
				t.Errorf("recordExperimentPublication record mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRestoreExperiment puts back an experiment whose configure stage failed,
// with its current status, and leaves one it cannot read or that started.
func TestRestoreExperiment(t *testing.T) {
	previous := builderConfig(t, kindExperiment, "exp")
	previous.Spec["marker"] = "previous"

	current := builderConfig(t, kindExperiment, "exp")
	current.Status = map[string]any{"vms": []any{}}

	undecodable := builderConfig(t, kindExperiment, "exp")
	undecodable.Version = "phenix.sandia.gov/v0"
	running := builderConfig(t, kindExperiment, "exp")
	running.Status = map[string]any{"startTime": "2026-01-01T00:00:00Z"}

	restored := cloneBuilderConfig(&previous)
	restored.Status = current.Status

	tests := []struct {
		name    string
		current *store.Config
		reload  error
		want    []*store.Config
	}{
		{name: "restored", current: &current, want: []*store.Config{restored}},
		{name: "the reload fails", reload: errors.New("store offline")},
		{name: "an undecodable experiment", current: &undecodable},
		{name: "a started experiment", current: &running},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := plogtest.Capture(t)

			var written []*store.Config

			api := &builderAPI{
				getConfig: func(string) (*store.Config, error) {
					if tt.reload != nil {
						return nil, tt.reload
					}

					return cloneBuilderConfig(tt.current), nil
				},
				publish: builderPublishOps{updateConfig: func(name string, config *store.Config) error {
					if name != previous.FullName() {
						t.Errorf("restoreExperiment updated %s, want %s", name, previous.FullName())
					}

					written = append(written, config)

					return nil
				}},
			}

			api.restoreExperiment(&previous)

			if diff := cmp.Diff(tt.want, written); diff != "" {
				t.Errorf("restoreExperiment writes mismatch (-want +got):\n%s", diff)
			}

			failures := len(logs.Records(t, plogtest.Message("restoring experiment after its configure stage failed")))
			if want := map[bool]int{true: 0, false: 1}[tt.want != nil]; failures != want {
				t.Errorf("restoreExperiment logged %d failures, want %d: %s", failures, want, logs)
			}
		})
	}
}

// TestPublishScenarioStageBroadcastFailure warns of a scenario that was
// stored but not broadcast, and still reports the stage.
func TestPublishScenarioStageBroadcastFailure(t *testing.T) {
	scenario := builderConfig(t, builderKindScenario, "sc")
	changed := cloneBuilderConfig(&scenario)
	changed.Metadata.Annotations = store.Annotations{"topology": "topo"}

	var updated []string

	api := &builderAPI{publish: builderPublishOps{
		updateConfig: func(name string, _ *store.Config) error {
			updated = append(updated, name)

			return nil
		},
		broadcastConfig: func(*store.Config, string) error { return errors.New("injected broadcast failure") },
	}}
	plan := builderPublishScenarioPlan{
		changed:   []builderPublishConfigPlan{{action: builderPublishActionUpdate, existing: &scenario, config: changed}},
		unchanged: []string{"other"},
		listed:    []string{"sc", "other"},
	}

	var response builderPublishResponse

	if err := api.publishScenarioStage("topo", plan, &response); err != nil {
		t.Fatalf("publishScenarioStage returned error: %v", err)
	}

	want := builderPublishResponse{
		Stages: []builderPublishStage{{
			Name: "scenario", Status: "updated",
			Message: "added topology topo to scenario sc, and scenario other already names it",
		}},
		Warnings: []bdoc.Issue{bdoc.NewIssue(bdoc.CodePublishBroadcastFailed, "",
			"the server stored scenario sc, but could not broadcast its live update")},
	}

	if diff := cmp.Diff(want, response, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("publishScenarioStage mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string{"Scenario/sc"}, updated); diff != "" {
		t.Errorf("publishScenarioStage updates mismatch (-want +got):\n%s", diff)
	}
}

// TestExperimentAlreadyApplied reports an experiment as applied only when
// it names the topology and scenario and decodes, and refuses an
// experiment config that does not decode.
func TestExperimentAlreadyApplied(t *testing.T) {
	projection := &bdoc.Topology{Spec: map[string]any{"nodes": []any{}}, VLANAliases: map[string]int{}}

	spec, err := projection.SpecV1()
	if err != nil {
		t.Fatalf("SpecV1 returned error: %v", err)
	}

	experiment := func(version string, annotations store.Annotations) *store.Config {
		config := builderConfig(t, kindExperiment, "exp")
		config.Version = version
		config.Metadata.Annotations = annotations

		return &config
	}

	const v1 = "phenix.sandia.gov/v1"

	tests := []struct {
		name     string
		existing *store.Config
	}{
		{name: "none"},
		{name: "another topology", existing: experiment(v1, store.Annotations{"topology": "other"})},
		{name: "another scenario", existing: experiment(v1, store.Annotations{"topology": "topo", "scenario": "sc"})},
		{name: "an undecodable experiment", existing: experiment("phenix.sandia.gov/v0", store.Annotations{"topology": "topo"})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if experimentAlreadyApplied(tt.existing, spec, projection, "topo", "") {
				t.Errorf("experimentAlreadyApplied = true, want false")
			}
		})
	}

	// phenix refuses to start an experiment with such a VLAN alias.
	refused := &bdoc.Topology{Spec: projection.Spec, VLANAliases: map[string]int{"$HOME": 5}}
	if experimentAlreadyApplied(experiment(v1, store.Annotations{"topology": "topo"}), spec, refused, "topo", "") {
		t.Errorf("experimentAlreadyApplied(a VLAN alias that phenix refuses) = true, want false")
	}

	if _, _, err := updatedExperimentConfig(
		experiment("phenix.sandia.gov/v0", nil), spec, projection, "topo", "", nil,
	); err == nil {
		t.Errorf("updatedExperimentConfig(Experiment at v0) = nil error, want one")
	}

	updated, _, err := updatedExperimentConfig(experiment(v1, nil), spec, projection, "topo", "", nil)
	if err != nil {
		t.Fatalf("updatedExperimentConfig(Experiment without annotations) returned error: %v", err)
	}

	if diff := cmp.Diff(store.Annotations{"topology": "topo"}, updated.Metadata.Annotations); diff != "" {
		t.Errorf("updatedExperimentConfig(Experiment without annotations): annotations mismatch (-want +got):\n%s", diff)
	}

	if _, err := initializedExperiment(experiment("phenix.sandia.gov/v0", nil)); err == nil {
		t.Errorf("initializedExperiment(Experiment at v0) = nil error, want one")
	}

	if _, err := initializedExperiment(experiment(v1, nil)); err != nil {
		t.Errorf("initializedExperiment(Experiment at v1) returned error: %v", err)
	}
}

// TestExperimentCreateRefusal refuses, before anything is written, an
// experiment name or spec that experiment.Create refuses.
func TestExperimentCreateRefusal(t *testing.T) {
	valid := &bdoc.Topology{Spec: map[string]any{"nodes": []any{}}, VLANAliases: map[string]int{}}
	invalid := &bdoc.Topology{Spec: map[string]any{"nodes": "none"}, VLANAliases: map[string]int{}}

	tests := []struct {
		name, experiment string
		projection       *bdoc.Topology
		want             builderPublishRefusalView
	}{
		{name: "valid", experiment: "exp", projection: valid},
		{
			name: "reserved, in any case", experiment: "ALL", projection: valid,
			want: builderPublishRefusalView{
				Status: http.StatusUnprocessableEntity, Code: string(bdoc.CodePublishExperimentReserved),
				Message: "experiment ALL is reserved: phēnix uses the name to mean every experiment",
			},
		},
		{
			name: "not a config name", experiment: "a/b", projection: valid,
			want: builderPublishRefusalView{
				Status: http.StatusBadRequest, Code: string(bdoc.CodePublishTargetInvalid),
				Message: `experiment target "a/b" is not a valid config name`,
			},
		},
		{
			name: "an invalid spec", experiment: "exp", projection: invalid,
			want: builderPublishRefusalView{
				Status: http.StatusUnprocessableEntity, Code: string(bdoc.CodePublishExperimentInvalid),
				Message: "experiment exp is not valid",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := experimentCreateRefusal(tt.experiment, tt.projection)

			got, ok := builderPublishRefusalOf(err)
			if !ok {
				t.Fatalf("experimentCreateRefusal(%q) = %v, want a *weberror.WebError", tt.experiment, err)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("experimentCreateRefusal(%q) mismatch (-want +got):\n%s", tt.experiment, diff)
			}
		})
	}
}

// TestExperimentTopology merges a projection's included topologies as phenix
// does, and reads a projection without includes as it is.
func TestExperimentTopology(t *testing.T) {
	var decoded []store.Config

	api := &builderAPI{publish: builderPublishOps{decodeTopology: func(config store.Config) (ifaces.TopologySpec, error) {
		decoded = append(decoded, config)

		return &v1.TopologySpec{}, nil
	}}}

	includes := map[string]any{"nodes": []any{}, "includeTopologies": []any{"shared"}}

	tests := []struct {
		name, topology string
		spec           map[string]any
		wantErr        bool
		wantDecoded    []string
	}{
		{name: "no includes", topology: "topo", spec: map[string]any{"nodes": []any{}}},
		{name: "includes", topology: "topo", spec: includes, wantDecoded: []string{"Topology/topo"}},
		{name: "an undecodable spec", topology: "topo", spec: map[string]any{"nodes": "none"}, wantErr: true},
		{name: "includes of a topology with no config name", topology: "a/b", spec: includes, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decoded = nil

			spec, err := api.experimentTopology(&bdoc.Topology{Spec: tt.spec}, tt.topology)
			if (err != nil) != tt.wantErr {
				t.Fatalf("experimentTopology(%s) = %v, want error %t", tt.topology, err, tt.wantErr)
			}

			if !tt.wantErr && spec == nil {
				t.Errorf("experimentTopology(%s) = nil spec, want one", tt.topology)
			}

			names := make([]string, 0, len(decoded))
			for _, config := range decoded {
				names = append(names, config.FullName())

				if config.Version != bdoc.TopologyAPIVersion {
					t.Errorf("experimentTopology(%s) decoded version %q, want %q", tt.topology, config.Version, bdoc.TopologyAPIVersion)
				}
			}

			if diff := cmp.Diff(tt.wantDecoded, names, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("experimentTopology(%s) decoded mismatch (-want +got):\n%s", tt.topology, diff)
			}
		})
	}
}

// TestOpenedBuilderFile reads the topology and digest of a Builder file
// source token, and refuses any other token.
func TestOpenedBuilderFile(t *testing.T) {
	digest := "sha256:" + strings.Repeat("ab", 32)

	type opened struct {
		Topology, Digest string
		OK               bool
	}

	tests := []struct {
		name, token string
		want        opened
	}{
		{name: "a file", token: "builder-file/topo/" + digest, want: opened{"topo", digest, true}},
		{name: "a document", token: "builder-doc/doc-1"},
		{name: "no topology", token: "builder-file//" + digest},
		{name: "no digest", token: "builder-file/topo"},
		{name: "a topology with a slash", token: "builder-file/a/b/" + digest},
		{name: "a digest in upper case", token: "builder-file/topo/sha256:" + strings.Repeat("AB", 32)},
		{name: "a short digest", token: "builder-file/topo/sha256:abcd"},
		{name: "empty", token: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			topology, digest, ok := openedBuilderFile(tt.token)

			if diff := cmp.Diff(tt.want, opened{topology, digest, ok}); diff != "" {
				t.Errorf("openedBuilderFile(%q) mismatch (-want +got):\n%s", tt.token, diff)
			}

			meta := &bapi.DraftMetadata{SourceToken: tt.token}
			if got := draftOpenedFile(meta, "topo", tt.want.Digest); got != tt.want.OK {
				t.Errorf("draftOpenedFile(%q, topo) = %t, want %t", tt.token, got, tt.want.OK)
			}

			if draftOpenedFile(meta, "other", tt.want.Digest) {
				t.Errorf("draftOpenedFile(%q, other) = true, want false", tt.token)
			}
		})
	}
}

// FuzzOpenedBuilderFile asserts a token that openedBuilderFile accepts is
// exactly the token of the topology and digest it returns.
func FuzzOpenedBuilderFile(f *testing.F) {
	f.Add("builder-file/topo/sha256:" + strings.Repeat("0f", 32))
	f.Add("builder-file/a/b/sha256:" + strings.Repeat("0f", 32))
	f.Add("builder-file//sha256:")
	f.Add("builder-doc/doc-1")

	f.Fuzz(func(t *testing.T, token string) {
		topology, digest, ok := openedBuilderFile(token)
		if !ok {
			if topology != "" || digest != "" {
				t.Errorf("openedBuilderFile(%q) refused it with %q and %q, want both empty", token, topology, digest)
			}

			return
		}

		if topology == "" || strings.Contains(topology, "/") || !bdoc.IsDigest(digest) {
			t.Errorf("openedBuilderFile(%q) = %q, %q, want a topology name and a digest", token, topology, digest)
		}

		if rebuilt := builderFileTokenPrefix + topology + "/" + digest; rebuilt != token {
			t.Errorf("openedBuilderFile(%q) = %q, %q, which make the token %q", token, topology, digest, rebuilt)
		}
	})
}

// TestAddTopologyAnnotationProperties asserts that the annotation names the
// topology once it is added, that a second add changes nothing, and that
// the value before it stays as it was.
func TestAddTopologyAnnotationProperties(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		value := rapid.StringMatching(`[a-z ,]{0,12}`).Draw(rt, "value")
		topology := rapid.StringMatching(`[a-zA-Z0-9_@.-]{1,8}`).Draw(rt, "topology")

		added := addTopologyAnnotation(value, topology)

		if !hasTopologyAnnotation(added, topology) {
			rt.Errorf("addTopologyAnnotation(%q, %q) = %q, which does not name the topology", value, topology, added)
		}

		if again := addTopologyAnnotation(added, topology); again != added {
			rt.Errorf("addTopologyAnnotation(%q, %q) = %q, want it unchanged", added, topology, again)
		}

		if !strings.HasPrefix(added, value) {
			rt.Errorf("addTopologyAnnotation(%q, %q) = %q, which does not keep the value", value, topology, added)
		}

		if hasTopologyAnnotation(value, topology) && added != value {
			rt.Errorf("addTopologyAnnotation(%q, %q) = %q, want the value as it was", value, topology, added)
		}
	})
}

// TestBuilderPublishExperimentTargetRefusals refuses, before anything is
// written, an experiment action that does not match the stored experiment,
// and a publication of a draft that does not exist.
func TestBuilderPublishExperimentTargetRefusals(t *testing.T) {
	harness := newBuilderHarness(t, builderConfig(t, kindExperiment, "taken"))
	draft := harness.createDraft(builderAlice, "topo")

	tests := []struct {
		name, experiment string
		want             bdoc.Code
	}{
		{
			name: "create of a stored experiment", experiment: `{"name":"taken","action":"create"}`,
			want: bdoc.CodePublishExperimentExists,
		},
		{
			name: "update of a missing experiment", experiment: `{"name":"absent","action":"update"}`,
			want: bdoc.CodePublishExperimentMissing,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},"experiment":` + tt.experiment + `}`

			_, refusal := publishBuilderDraftAs(t, harness, draft, nil, body, http.StatusConflict)
			if refusal.Code != string(tt.want) {
				t.Errorf("publish %s: refusal code = %q, want %q: %+v", body, refusal.Code, tt.want, refusal)
			}
		})
	}

	missing := harness.do(builderRequest{
		method: http.MethodPost, path: "/builder/drafts/no-such/publish", user: builderAlice, ifMatch: `"1"`,
		body: `{"mode":"topology","topology":{"name":"topo","action":"create"}}`,
	})
	if err := builderStatusError(missing, http.StatusNotFound); err != nil {
		t.Errorf("publishing a missing draft: %v", err)
	}

	if writes := harness.configWrites + harness.experimentWrites; writes != 0 {
		t.Errorf("refused publications wrote %d configs, want none", writes)
	}
}

// TestBuilderPublishTargetReadFailures answers 500, and writes nothing, when
// the store cannot read a config that the publication names.
func TestBuilderPublishTargetReadFailures(t *testing.T) {
	const (
		topologyOnly   = `{"mode":"topology","topology":{"name":"topo","action":"create"}}`
		withExperiment = `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
			`"experiment":{"name":"exp","action":"create"}}`
	)

	tests := []struct {
		name, failing, body string
		scenarios           []string
	}{
		{name: "the topology", failing: "Topology/topo", body: topologyOnly},
		{name: "a listed scenario", failing: "Scenario/sc", body: topologyOnly, scenarios: []string{"sc"}},
		{name: "the experiment", failing: "Experiment/exp", body: withExperiment},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			harness := newBuilderHarness(t)
			document := bdoc.NewDocument("topo")
			document.Scenarios = tt.scenarios
			draft := createBuilderPublishDraft(t, harness, document)

			harness.reroute(withBuilderConfigs(harness.listConfigs, func(name string) (*store.Config, error) {
				if name == tt.failing {
					return nil, errors.New("store offline")
				}

				return harness.getConfig(name)
			}))

			_, refusal := publishBuilderDraft(t, harness, draft, tt.body, http.StatusInternalServerError)
			if want := "unable to inspect config " + tt.failing; refusal != want {
				t.Errorf("publish %s: refusal = %q, want %q", tt.body, refusal, want)
			}

			if writes, documents := harness.configWrites, harness.store.Count(bapi.NamespacePublished); writes != 0 || documents != 0 {
				t.Errorf("publish %s wrote %d configs and %d published documents, want none", tt.body, writes, documents)
			}
		})
	}
}

// TestBuilderPublishExperimentUpdateRefusals refuses, before anything is
// written, an update of a source experiment that phenix cannot decode or
// rebuild.
func TestBuilderPublishExperimentUpdateRefusals(t *testing.T) {
	scenario := builderConfig(t, builderKindScenario, "sc")
	scenario.Version = "phenix.sandia.gov/v0"
	scenario.Metadata.Annotations = store.Annotations{"topology": "topo"}

	// phenix reads the scenario that an app is copied from in its own store.
	storetest.UseBolt(t)

	copying := namedScenario(t, "sc", "topo")
	copying.Spec = map[string]any{"apps": []any{map[string]any{"name": "app", "fromScenario": "gone"}}}

	const withScenario = `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
		`"scenario":{"name":"sc"},"experiment":{"name":"exp","action":"update"}}`

	tests := []struct {
		name, version, body, want string
		configs                   []store.Config
		scenarios                 []string
		// spec is the spec of the stored experiment, unless it is nil.
		spec map[string]any
	}{
		{
			name: "an app copied from a scenario that does not exist", version: "phenix.sandia.gov/v1",
			configs: []store.Config{copying}, scenarios: []string{"sc"}, body: withScenario,
			want: "could not update experiment exp",
		},
		{
			name: "a deploy mode that phenix does not have", version: "phenix.sandia.gov/v1",
			spec: map[string]any{"topology": map[string]any{"nodes": []any{includeNode("aa")}}, "deployMode": "everywhere"},
			body: `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
				`"experiment":{"name":"exp","action":"update"}}`,
			want: "experiment exp is not valid",
		},
		{
			name: "an undecodable experiment", version: "phenix.sandia.gov/v0",
			body: `{"mode":"topology-experiment","topology":{"name":"topo","action":"create"},` +
				`"experiment":{"name":"exp","action":"update"}}`,
			want: "could not decode experiment exp",
		},
		{
			name: "a scenario phenix cannot read", version: "phenix.sandia.gov/v1",
			configs: []store.Config{scenario}, scenarios: []string{"sc"}, body: withScenario,
			want: "could not update experiment exp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			experiment := builderConfig(t, kindExperiment, "exp")
			experiment.Version = tt.version
			experiment.Spec = map[string]any{"topology": map[string]any{"nodes": []any{}}}
			experiment.Metadata.Annotations = store.Annotations{"topology": "topo"}

			if tt.spec != nil {
				experiment.Spec = tt.spec
			}

			document := bdoc.NewDocument("topo")
			document.Scenarios = tt.scenarios
			document.Source = &bdoc.Source{
				Kind: bdoc.SourceKindExperiment, Name: "exp", APIVersion: tt.version, Topology: "topo",
			}

			harness := newBuilderHarness(t, append(tt.configs, experiment)...)
			draft := createBuilderPublishDraft(t, harness, document, "Experiment/exp")

			_, refusal := publishBuilderDraftAs(t, harness, draft, nil, tt.body, http.StatusUnprocessableEntity)

			got := builderPublishRefusalView{Code: refusal.Code, Message: refusal.Message}
			want := builderPublishRefusalView{Code: string(bdoc.CodePublishExperimentInvalid), Message: tt.want}

			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("publish %s mismatch (-want +got):\n%s", tt.body, diff)
			}

			if writes, documents := harness.configWrites, harness.store.Count(bapi.NamespacePublished); writes != 0 || documents != 0 {
				t.Errorf("publish %s wrote %d configs and %d published documents, want none", tt.body, writes, documents)
			}
		})
	}
}
