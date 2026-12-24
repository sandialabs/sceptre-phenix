package builder

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/store/recordtest/memrecord"
)

// deleteTestSnapshot deletes the snapshot of a draft as actor, failing the
// test on error.
func deleteTestSnapshot(t *testing.T, h *testHarness, meta *DraftMetadata, snapshotID, actor string) *DraftMetadata {
	t.Helper()

	updated, err := h.service.DeleteSnapshot(context.Background(), DeleteSnapshotRequest{
		DraftID: meta.ID, Actor: actor, ExpectedRevision: meta.Revision, SnapshotID: snapshotID,
	})
	if err != nil {
		t.Fatalf("DeleteSnapshot(%s) returned error: %s", snapshotID, fmtErr(err))
	}

	return updated
}

// historyState is what a history edit leaves in a draft's metadata.
type historyState struct {
	History        []string
	Cursor         int
	Current        string
	CanRedo        bool
	Publication    string
	Dirty          bool
	LastModifiedBy string
}

func historyStateOf(meta *DraftMetadata) historyState {
	state := historyState{
		History: make([]string, 0, len(meta.History)), Cursor: meta.Cursor, Current: "", CanRedo: meta.CanRedo(),
		Publication: "", Dirty: meta.Dirty(), LastModifiedBy: meta.LastModifiedBy,
	}

	for i := range meta.History {
		state.History = append(state.History, meta.History[i].ID)
	}

	if current := meta.Current(); current != nil {
		state.Current = current.ID
	}

	if meta.Publication != nil {
		state.Publication = meta.Publication.SnapshotID
	}

	return state
}

// TestDeleteSnapshot deletes snapshots before and after the cursor, in a history
// with two snapshots of the same content, one of them published.
func TestDeleteSnapshot(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	meta := createTestDraft(t, h, "topo")
	meta = appendTestSnapshot(t, h, meta, "topo-v1", testActor)

	meta, err := h.service.MarkPublished(ctx, markPublishedRequest(meta, meta.Revision))
	if err != nil {
		t.Fatalf("MarkPublished returned error: %v", err)
	}

	// The published document is the snapshot's own bytes, as a publication
	// stores them.
	saved, err := h.service.GetCurrentDocument(ctx, meta.ID)
	if err != nil {
		t.Fatalf("GetCurrentDocument returned error: %v", err)
	}

	published := publishTestDocument(t, h, "topo", saved.Data)

	if published.Digest != saved.Manifest.Digest {
		t.Errorf("PutPublishedDocument(snapshot bytes).Digest = %s, want the snapshot's %s", published.Digest, saved.Manifest.Digest)
	}

	meta = appendTestSnapshot(t, h, meta, "topo-v1", testActor)
	meta = appendTestSnapshot(t, h, meta, "topo-v3", testActor)

	meta, err = h.service.MoveCursor(ctx, MoveCursorRequest{
		DraftID: meta.ID, Actor: testActor, ExpectedRevision: meta.Revision, Index: 2, SnapshotID: "",
	})
	if err != nil {
		t.Fatalf("MoveCursor returned error: %v", err)
	}

	if len(meta.History) != 4 {
		t.Fatalf("MoveCursor returned a history of %d snapshots, want 4", len(meta.History))
	}

	first, v1, same, v3 := meta.History[0], meta.History[1], meta.History[2], meta.History[3]

	// Each save is stamped with its own time, so two saves of the same
	// content are two documents.
	if v1.Digest == same.Digest {
		t.Errorf("digest of the second save of the same content = %s, want it to differ from the first because it is stamped", same.Digest)
	}

	again, err := h.service.GetCurrentDocument(ctx, meta.ID)
	if err != nil {
		t.Fatalf("GetCurrentDocument(draft) at the second save returned error: %s", fmtErr(err))
	}

	if diff := contentDiff(t, saved.Data, again.Data); diff != "" {
		t.Errorf("GetCurrentDocument(draft) at the second save content mismatch with the first (-want +got):\n%s", diff)
	}

	// A snapshot before the cursor: the cursor keeps pointing at the same
	// snapshot, and the publication naming the deleted snapshot is kept.
	meta = deleteTestSnapshot(t, h, meta, v1.ID, testPeer)

	want := historyState{
		History: []string{first.ID, same.ID, v3.ID}, Cursor: 1, Current: same.ID, CanRedo: true,
		Publication: v1.ID, Dirty: true, LastModifiedBy: testPeer,
	}
	if diff := cmp.Diff(want, historyStateOf(meta)); diff != "" {
		t.Errorf("DeleteSnapshot(before the cursor) mismatch (-want +got):\n%s", diff)
	}

	if keys := contentKeysOf(h, snapshotKey(meta.ID, v1.ID)); len(keys) != 0 {
		t.Errorf("content of the deleted snapshot = %v, want none", keys)
	}

	if _, err := h.service.GetSnapshot(ctx, meta.ID, v1.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetSnapshot(deleted snapshot) error = %s, want ErrNotFound", fmtErr(err))
	}

	// Content is never shared: the snapshot and the published document of
	// the same content keep theirs.
	if _, err := h.service.GetSnapshot(ctx, meta.ID, same.ID); err != nil {
		t.Errorf("GetSnapshot(snapshot of the same content) returned error: %s", fmtErr(err))
	}

	if _, _, err := h.service.GetPublishedDocumentData(ctx, published.ID); err != nil {
		t.Errorf("GetPublishedDocumentData(published) returned error: %s", fmtErr(err))
	}

	// A snapshot after the cursor, in the redo branch.
	meta = deleteTestSnapshot(t, h, meta, v3.ID, testActor)

	want = historyState{
		History: []string{first.ID, same.ID}, Cursor: 1, Current: same.ID, CanRedo: false,
		Publication: v1.ID, Dirty: true, LastModifiedBy: testActor,
	}
	if diff := cmp.Diff(want, historyStateOf(meta)); diff != "" {
		t.Errorf("DeleteSnapshot(after the cursor) mismatch (-want +got):\n%s", diff)
	}

	stored, err := h.service.GetDraft(ctx, meta.ID)
	if err != nil {
		t.Fatalf("GetDraft returned error: %s", fmtErr(err))
	}

	if diff := cmp.Diff(meta, stored); diff != "" {
		t.Errorf("GetDraft mismatch with the draft DeleteSnapshot returned (-want +got):\n%s", diff)
	}
}

func TestDeleteSnapshotRefusals(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	meta := createTestDraft(t, h, "topo")
	meta = appendTestSnapshot(t, h, meta, "topo-v1", testActor)
	current := meta.Current().ID

	for _, tt := range []struct {
		name     string
		snapshot string
		revision int64
		want     error
	}{
		{name: "current snapshot", snapshot: current, revision: meta.Revision, want: ErrConflict},
		{name: "unknown snapshot", snapshot: "id-999", revision: meta.Revision, want: ErrNotFound},
		{name: "stale revision", snapshot: meta.History[0].ID, revision: meta.Revision - 1, want: ErrConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := h.service.DeleteSnapshot(ctx, DeleteSnapshotRequest{
				DraftID: meta.ID, Actor: testActor, ExpectedRevision: tt.revision, SnapshotID: tt.snapshot,
			})
			if !errors.Is(err, tt.want) {
				t.Errorf("DeleteSnapshot(%s) error = %s, want %v", tt.name, fmtErr(err), tt.want)
			}
		})
	}

	if stored, err := h.service.GetDraft(ctx, meta.ID); err != nil {
		t.Errorf("GetDraft after refused deletes returned error: %s", fmtErr(err))
	} else if stored.Revision != meta.Revision {
		t.Errorf("GetDraft after refused deletes revision = %d, want %d of the untouched draft", stored.Revision, meta.Revision)
	}

	// The content goes with the metadata, or neither goes.
	refused := errors.New("content store is unavailable")
	h.store.FailDelete = func(namespace, _ string) error {
		if namespace == NamespaceContent {
			return refused
		}

		return nil
	}

	updated, err := h.service.DeleteSnapshot(ctx, DeleteSnapshotRequest{
		DraftID: meta.ID, Actor: testActor, ExpectedRevision: meta.Revision, SnapshotID: meta.History[0].ID,
	})
	if !errors.Is(err, refused) || updated != nil {
		t.Errorf("DeleteSnapshot(content delete fails) = %v, %s, want no draft and the refused delete", updated, fmtErr(err))
	}

	if stored, err := h.service.GetDraft(ctx, meta.ID); err != nil {
		t.Errorf("GetDraft after a failed delete returned error: %s", fmtErr(err))
	} else if len(stored.History) != 2 || stored.Revision != meta.Revision {
		t.Errorf("GetDraft after a failed delete = %d snapshots at revision %d, want 2 at %d",
			len(stored.History), stored.Revision, meta.Revision)
	}
}

// TestDraftMetadataWithoutACurrentSnapshot asks metadata whose cursor names
// no snapshot for its current snapshot: there is none, and it is dirty. Such a
// draft is corrupt. It has no document, and no publication of it is recorded.
func TestDraftMetadataWithoutACurrentSnapshot(t *testing.T) {
	t.Parallel()

	manifest := SnapshotManifest{ID: "snap-1", Digest: digestOf([]byte("content")), Size: 7, CompressedSize: 1}

	for name, meta := range map[string]*DraftMetadata{
		"no history":                {ID: "draft", History: nil, Cursor: 0},
		"a cursor before the start": {ID: "draft", History: []SnapshotManifest{manifest}, Cursor: -1},
		"a cursor past the end":     {ID: "draft", History: []SnapshotManifest{manifest}, Cursor: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if current := meta.Current(); current != nil {
				t.Errorf("Current() = %+v, want nil", current)
			}

			if !meta.Dirty() {
				t.Error("Dirty() = false, want true")
			}

			want := &CorruptError{Kind: kindDraft, ID: "draft", Reason: "history is empty"}
			request := MarkPublishedRequest{DraftID: "draft", SnapshotID: "snap-1"}

			_, readErr := new(Service).currentSnapshot(meta)
			_, snapshotErr := publishedSnapshot(meta, request)

			for call, err := range map[string]error{"currentSnapshot": readErr, "publishedSnapshot": snapshotErr} {
				var corrupt *CorruptError
				if !errors.As(err, &corrupt) {
					t.Errorf("%s error = %s, want a *CorruptError", call, fmtErr(err))
				} else if diff := cmp.Diff(want, corrupt); diff != "" {
					t.Errorf("%s error mismatch (-want +got):\n%s", call, diff)
				}
			}

			meta.Publication = &PublicationState{SnapshotID: "snap-1", Digest: manifest.Digest}
			if isPublishRetry(meta, request) {
				t.Error("isPublishRetry() = true, want false")
			}
		})
	}
}

// TestDraftMetadataState asks metadata with one published snapshot, and with a
// second one after it, whether it is dirty and where its cursor can move.
func TestDraftMetadataState(t *testing.T) {
	t.Parallel()

	first := SnapshotManifest{ID: "snap-1", Digest: digestOf([]byte("first")), Size: 5, CompressedSize: 1}
	second := SnapshotManifest{ID: "snap-2", Digest: digestOf([]byte("second")), Size: 6, CompressedSize: 1}

	type state struct{ Dirty, CanUndo, CanRedo bool }

	for _, tt := range []struct {
		name      string
		history   []SnapshotManifest
		cursor    int
		published PublicationState
		want      state
	}{
		{
			name: "the only snapshot is published", history: []SnapshotManifest{first},
			published: PublicationState{SnapshotID: first.ID, Digest: first.Digest}, want: state{},
		},
		{
			name: "a publication with the digest of another document", history: []SnapshotManifest{first},
			published: PublicationState{SnapshotID: first.ID, Digest: second.Digest}, want: state{Dirty: true},
		},
		{
			name: "the first of two", history: []SnapshotManifest{first, second},
			published: PublicationState{SnapshotID: first.ID, Digest: first.Digest}, want: state{CanRedo: true},
		},
		{
			name: "the second of two", history: []SnapshotManifest{first, second}, cursor: 1,
			published: PublicationState{SnapshotID: first.ID, Digest: first.Digest}, want: state{Dirty: true, CanUndo: true},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			meta := &DraftMetadata{History: tt.history, Cursor: tt.cursor, Publication: &tt.published}

			got := state{Dirty: meta.Dirty(), CanUndo: meta.CanUndo(), CanRedo: meta.CanRedo()}
			if got != tt.want {
				t.Errorf("draft with cursor %d = %+v, want %+v", tt.cursor, got, tt.want)
			}
		})
	}
}

// TestEncodeDraftLimits refuses to encode metadata a read would refuse, or
// that is larger than a record may be.
func TestEncodeDraftLimits(t *testing.T) {
	meta := &DraftMetadata{
		ID: "draft", CreatedBy: testActor, Title: "", SourceToken: "",
		Created: memrecord.Time(1), Updated: memrecord.Time(1), LastModifiedBy: testActor,
		History: make([]SnapshotManifest, 0, MaxSnapshots), Cursor: 0, Publication: nil, Revision: 0,
	}

	digest := digestOf([]byte("content"))
	summary := strings.Repeat("s", MaxMetadataBytes/MaxSnapshots)

	for i := range MaxSnapshots {
		meta.History = append(meta.History, SnapshotManifest{
			ID: "snap-" + strconv.Itoa(i), Digest: digest, Size: 1, CompressedSize: 1,
			CreatedAt: memrecord.Time(1), CreatedBy: testActor, Summary: summary, OpID: "",
		})
	}

	if _, err := encodeDraft(meta); !errors.Is(err, ErrTooLarge) {
		t.Errorf("encodeDraft(%d snapshots of %d byte summaries) error = %s, want ErrTooLarge for metadata past %d bytes",
			MaxSnapshots, len(summary), fmtErr(err), MaxMetadataBytes)
	}

	meta.History = []SnapshotManifest{{ID: "snap", Digest: digest, Size: MaxDraftHistoryBytes, CompressedSize: 1}}

	if _, err := encodeDraft(meta); err != nil {
		t.Errorf("encodeDraft(history of %d bytes) returned error: %s", meta.HistoryBytes(), fmtErr(err))
	}

	meta.History[0].Size++

	var tooLarge *TooLargeError
	if _, err := encodeDraft(meta); !errors.As(err, &tooLarge) {
		t.Errorf("encodeDraft(history of %d bytes) error = %s, want a *TooLargeError", meta.HistoryBytes(), fmtErr(err))
	} else if tooLarge.Limit != MaxDraftHistoryBytes {
		t.Errorf("encodeDraft(history of %d bytes) limit = %d, want %d", meta.HistoryBytes(), tooLarge.Limit, MaxDraftHistoryBytes)
	}
}
