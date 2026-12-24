package store

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"go.etcd.io/bbolt"
)

func newTestBolt(t *testing.T, path string) *BoltDB {
	t.Helper()

	b, _ := NewBoltDB().(*BoltDB)
	if err := b.Init(Endpoint("bolt://" + path)); err != nil {
		t.Fatalf("BoltDB.Init(bolt://%s) error = %v", path, err)
	}

	return b
}

// newTestConfig returns a new config for name, given as kind/name.
func newTestConfig(t *testing.T, name string) *Config {
	t.Helper()

	c, err := NewConfig(name)
	if err != nil {
		t.Fatalf("NewConfig(%q) error = %v", name, err)
	}

	return c
}

// listedRevisions returns each config as kind/name@revision, in order.
func listedRevisions(configs Configs) []string {
	out := make([]string, 0, len(configs))

	for _, c := range configs {
		out = append(out, fmt.Sprintf("%s/%s@%d", c.Kind, c.Metadata.Name, c.Metadata.Revision))
	}

	return out
}

func TestBoltReadsAndWrites(t *testing.T) {
	b := newTestBolt(t, filepath.Join(t.TempDir(), "store.bdb"))

	if b.IsInitialized(ComponentConfigs) {
		t.Errorf("IsInitialized(%s) on a new store = true, want false", ComponentConfigs)
	}

	if err := b.InitializeComponent(ComponentConfigs); err != nil {
		t.Fatalf("InitializeComponent(%s) error = %v", ComponentConfigs, err)
	}

	if !b.IsInitialized(ComponentConfigs) {
		t.Errorf("IsInitialized(%s) after InitializeComponent = false, want true", ComponentConfigs)
	}

	if b.IsInitialized(Component("other")) {
		t.Error("IsInitialized(other) never initialized = true, want false")
	}

	// nothing of this kind has been stored yet
	missing := newTestConfig(t, "topology/none")
	if err := b.Get(missing); !errors.Is(err, ErrNotExist) {
		t.Errorf("Get(topology/none) from an empty kind error = %v, want %v", err, ErrNotExist)
	}

	if err := b.Update(missing); !errors.Is(err, ErrNotExist) {
		t.Errorf("Update(topology/none) in an empty kind error = %v, want %v", err, ErrNotExist)
	}

	if missing.Metadata.Updated != "" {
		t.Errorf("Update(topology/none) in an empty kind set updated = %q, want it unchanged", missing.Metadata.Updated)
	}

	if err := b.Delete(missing); !errors.Is(err, ErrNotExist) {
		t.Errorf("Delete(topology/none) from an empty kind error = %v, want %v", err, ErrNotExist)
	}

	if configs, err := b.List("Topology"); err != nil || len(configs) != 0 {
		t.Errorf("List(Topology) of an empty kind = %v, %v; want none, nil", configs, err)
	}

	for _, name := range []string{"topology/a", "topology/b"} {
		c := newTestConfig(t, name)
		if err := b.Create(c); err != nil {
			t.Fatalf("Create(%s) error = %v", name, err)
		}

		if c.Metadata.Created == "" || c.Metadata.Updated == "" {
			t.Errorf("Create(%s) metadata = %+v, want created and updated set", name, c.Metadata)
		}
	}

	duplicate := newTestConfig(t, "topology/a")
	if err := b.Create(duplicate); !errors.Is(err, ErrExist) {
		t.Errorf("Create(topology/a) of an existing name error = %v, want %v", err, ErrExist)
	}

	if diff := cmp.Diff(ConfigMetadata{Name: "a"}, duplicate.Metadata); diff != "" {
		t.Errorf("Create(topology/a) of an existing name changed the metadata (-want +got):\n%s", diff)
	}

	// gets and updates from many goroutines at once all succeed
	var wg sync.WaitGroup

	for i := range 20 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			got, _ := NewConfig("topology/a")
			if err := b.Get(got); err != nil || got.Metadata.Created == "" {
				t.Errorf("concurrent Get(topology/a) = %+v, %v; want it created, nil", got.Metadata, err)

				return
			}

			if i%4 == 0 {
				if err := b.Update(got); err != nil {
					t.Errorf("concurrent Update(topology/a) error = %v", err)
				}
			}
		}()
	}

	wg.Wait()

	configs, err := b.List("Topology", "Scenario")
	if err != nil {
		t.Fatalf("List(Topology, Scenario) error = %v", err)
	}

	names := make([]string, 0, len(configs))
	for _, c := range configs {
		names = append(names, c.Metadata.Name)
	}

	if diff := cmp.Diff([]string{"a", "b"}, names); diff != "" {
		t.Errorf("List(Topology, Scenario) names mismatch (-want +got):\n%s", diff)
	}

	gone := newTestConfig(t, "topology/b")
	if err := b.Delete(gone); err != nil {
		t.Fatalf("Delete(topology/b) error = %v", err)
	}

	if err := b.Get(gone); !errors.Is(err, ErrNotExist) {
		t.Errorf("Get(topology/b) after Delete error = %v, want %v", err, ErrNotExist)
	}
}

// Every operation on a store whose file cannot be opened fails, and leaves
// the store free for the next one.
func TestBoltFailsWithoutItsFile(t *testing.T) {
	dir := t.TempDir()
	b := newTestBolt(t, filepath.Join(dir, "store.bdb"))

	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("os.RemoveAll(%s) error = %v", dir, err)
	}

	c := newTestConfig(t, "topology/a")

	operations := map[string]func() error{
		"Create(topology/a)": func() error { return b.Create(c) },
		"Update(topology/a)": func() error { return b.Update(c) },
		"Delete(topology/a)": func() error { return b.Delete(c) },
		"Get(topology/a)":    func() error { return b.Get(c) },
		"List(Topology)": func() error {
			_, err := b.List("Topology")

			return err
		},
	}

	for range 2 { // an operation that kept the store locked would hang the next
		for name, operation := range operations {
			if err := operation(); err == nil {
				t.Errorf("%s without the store file error = nil, want one", name)
			}
		}

		if b.IsInitialized(ComponentConfigs) {
			t.Errorf("IsInitialized(%s) without the store file = true, want false", ComponentConfigs)
		}
	}
}

// A store written without the free page list (NoFreelistSync, as earlier releases wrote it) reads
// and updates, and stays readable by those releases.
func TestBoltOpensStoreWithoutFreelist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.bdb")
	withoutFreelist := &bbolt.Options{NoFreelistSync: true}

	old, err := bbolt.Open(path, boltFileMode, withoutFreelist)
	if err != nil {
		t.Fatalf("bbolt.Open(NoFreelistSync) error = %v", err)
	}

	c := newTestConfig(t, "topology/a")
	c.Metadata.Created = "then"

	v, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("json.Marshal(topology/a) error = %v", err)
	}

	err = old.Update(func(tx *bbolt.Tx) error {
		bucket, err := tx.CreateBucketIfNotExists([]byte(c.Kind))
		if err != nil {
			return err
		}

		return bucket.Put([]byte(c.Metadata.Name), v)
	})
	if err != nil {
		t.Fatalf("writing topology/a with NoFreelistSync error = %v", err)
	}

	_ = old.Close()

	b := newTestBolt(t, path)

	got := newTestConfig(t, "topology/a")
	if err := b.Get(got); err != nil {
		t.Fatalf("Get(topology/a) error = %v", err)
	}

	if got.Metadata.Created != "then" {
		t.Errorf("Get(topology/a) created = %q, want %q", got.Metadata.Created, "then")
	}

	if err := b.Update(got); err != nil {
		t.Fatalf("Update(topology/a) error = %v", err)
	}

	again, err := bbolt.Open(path, boltFileMode, withoutFreelist)
	if err != nil {
		t.Fatalf("bbolt.Open(NoFreelistSync) after the update error = %v", err)
	}

	defer func() { _ = again.Close() }()

	var read Config

	err = again.View(func(tx *bbolt.Tx) error {
		return json.Unmarshal(tx.Bucket([]byte(c.Kind)).Get([]byte(c.Metadata.Name)), &read)
	})
	if err != nil {
		t.Fatalf("reading topology/a with NoFreelistSync error = %v", err)
	}

	if diff := cmp.Diff(got.Metadata, read.Metadata); diff != "" {
		t.Errorf("topology/a metadata read with NoFreelistSync after Update mismatch (-want +got):\n%s", diff)
	}
}

// Every write gives a config the store's next revision, across kinds and
// names, and reads return it.
func TestBoltRevisionsIncreaseAcrossConfigs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.bdb")
	b := newTestBolt(t, path)

	a := newTestConfig(t, "topology/a")
	if err := b.Create(a); err != nil {
		t.Fatalf("Create(topology/a) error = %v", err)
	}

	if a.Metadata.Revision != 1 {
		t.Errorf("Create(topology/a) revision = %d, want 1", a.Metadata.Revision)
	}

	if err := b.Update(a); err != nil {
		t.Fatalf("Update(topology/a) error = %v", err)
	}

	if a.Metadata.Revision != 2 {
		t.Errorf("Update(topology/a) revision = %d, want 2", a.Metadata.Revision)
	}

	s := newTestConfig(t, "scenario/b")
	if err := b.Create(s); err != nil {
		t.Fatalf("Create(scenario/b) error = %v", err)
	}

	if s.Metadata.Revision != 3 {
		t.Errorf("Create(scenario/b) revision = %d, want 3", s.Metadata.Revision)
	}

	got := newTestConfig(t, "topology/a")
	if err := b.Get(got); err != nil {
		t.Fatalf("Get(topology/a) error = %v", err)
	}

	if got.Metadata.Revision != 2 {
		t.Errorf("Get(topology/a) revision = %d, want 2", got.Metadata.Revision)
	}

	configs, err := b.List("Topology", "Scenario")
	if err != nil {
		t.Fatalf("List(Topology, Scenario) error = %v", err)
	}

	if diff := cmp.Diff([]string{"Topology/a@2", "Scenario/b@3"}, listedRevisions(configs)); diff != "" {
		t.Errorf("List(Topology, Scenario) revisions mismatch (-want +got):\n%s", diff)
	}

	// a config written before revisions existed reads as revision 0, and gets
	// the next revision on its next write
	legacy := newTestConfig(t, "topology/legacy")

	v, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("json.Marshal(topology/legacy) error = %v", err)
	}

	if err := b.open(); err != nil {
		t.Fatalf("BoltDB.open() error = %v", err)
	}

	err = b.put("Topology", "legacy", v)
	_ = b.close()

	if err != nil {
		t.Fatalf("BoltDB.put(Topology, legacy) error = %v", err)
	}

	if err := b.Get(legacy); err != nil {
		t.Fatalf("Get(topology/legacy) error = %v", err)
	}

	if legacy.Metadata.Revision != 0 {
		t.Errorf("Get(topology/legacy) revision = %d, want 0", legacy.Metadata.Revision)
	}

	if err := b.Update(legacy); err != nil {
		t.Fatalf("Update(topology/legacy) error = %v", err)
	}

	if legacy.Metadata.Revision != 4 {
		t.Errorf("Update(topology/legacy) revision = %d, want 4", legacy.Metadata.Revision)
	}

	// the counter is in the file, so another store on it continues from there
	other := newTestBolt(t, path)

	c := newTestConfig(t, "topology/c")
	if err := other.Create(c); err != nil {
		t.Fatalf("Create(topology/c) through a second store error = %v", err)
	}

	if c.Metadata.Revision != 5 {
		t.Errorf("Create(topology/c) through a second store revision = %d, want 5", c.Metadata.Revision)
	}
}

// An update or delete with IfRevision runs only while the stored config is at
// that revision, and a refused one changes neither the store nor the config.
func TestBoltIfRevision(t *testing.T) {
	b := newTestBolt(t, filepath.Join(t.TempDir(), "store.bdb"))

	c := newTestConfig(t, "topology/a")
	if err := b.Create(c); err != nil {
		t.Fatalf("Create(topology/a) error = %v", err)
	}

	if err := b.Update(c); err != nil { // revision 2
		t.Fatalf("Update(topology/a) error = %v", err)
	}

	stale := newTestConfig(t, "topology/a")
	stale.Spec = map[string]any{"edited": true}
	stale.IfRevision = 1

	if err := b.Update(stale); !errors.Is(err, ErrConflict) {
		t.Errorf("Update(topology/a, IfRevision 1) at revision 2 error = %v, want %v", err, ErrConflict)
	}

	if diff := cmp.Diff(ConfigMetadata{Name: "a"}, stale.Metadata); diff != "" {
		t.Errorf("refused Update(topology/a, IfRevision 1) changed the metadata (-want +got):\n%s", diff)
	}

	got := newTestConfig(t, "topology/a")
	if err := b.Get(got); err != nil {
		t.Fatalf("Get(topology/a) after a refused update error = %v", err)
	}

	if diff := cmp.Diff(c, got); diff != "" {
		t.Errorf("Get(topology/a) after a refused update mismatch (-want +got):\n%s", diff)
	}

	if err := b.Delete(stale); !errors.Is(err, ErrConflict) {
		t.Errorf("Delete(topology/a, IfRevision 1) at revision 2 error = %v, want %v", err, ErrConflict)
	}

	current := newTestConfig(t, "topology/a")
	current.IfRevision = 2

	if err := b.Update(current); err != nil {
		t.Fatalf("Update(topology/a, IfRevision 2) at revision 2 error = %v", err)
	}

	if current.Metadata.Revision != 3 {
		t.Errorf("Update(topology/a, IfRevision 2) revision = %d, want 3", current.Metadata.Revision)
	}

	current.IfRevision = 3

	if err := b.Delete(current); err != nil {
		t.Fatalf("Delete(topology/a, IfRevision 3) at revision 3 error = %v", err)
	}

	if err := b.Get(got); !errors.Is(err, ErrNotExist) {
		t.Errorf("Get(topology/a) after Delete error = %v, want %v", err, ErrNotExist)
	}
}

// A bolt:// endpoint names its file, with or without a host part, and any
// other endpoint is refused.
func TestBoltPath(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		endpoint string
		want     string
		wantErr  bool
	}{
		"absolute":  {endpoint: "bolt:///etc/phenix/store.bdb", want: "/etc/phenix/store.bdb"},
		"relative":  {endpoint: "bolt://store.bdb", want: "store.bdb"},
		"etcd":      {endpoint: "etcd://localhost:2379", wantErr: true},
		"no scheme": {endpoint: "/etc/phenix/store.bdb", wantErr: true},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := BoltPath(tc.endpoint)
			if (err != nil) != tc.wantErr {
				t.Fatalf("BoltPath(%q) error = %v, want error %t", tc.endpoint, err, tc.wantErr)
			}

			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("BoltPath(%q) mismatch (-want +got):\n%s", tc.endpoint, diff)
			}
		})
	}
}

func TestBoltDBOpenFailure(t *testing.T) {
	cfg := &Config{Kind: "Topology", Metadata: ConfigMetadata{Name: "foo"}}

	tests := []struct {
		name string
		call func(*BoltDB) error
	}{
		{name: "get", call: func(b *BoltDB) error { return b.Get(cfg) }},
		{name: "update", call: func(b *BoltDB) error { return b.Update(cfg) }},
		{name: "delete", call: func(b *BoltDB) error { return b.Delete(cfg) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The parent directory does not exist, so every open fails.
			b := &BoltDB{path: filepath.Join(t.TempDir(), "missing", "store.bdb")}

			done := make(chan error, 2)

			go func() {
				done <- tt.call(b)
				done <- tt.call(b)
			}()

			for range 2 {
				select {
				case err := <-done:
					if !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("expected the BoltDB open error, got %v", err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("call blocked after a failed open")
				}
			}
		})
	}
}

func TestBoltDBOpenTimeout(t *testing.T) {
	orig := boltOpenTimeout
	boltOpenTimeout = 100 * time.Millisecond

	t.Cleanup(func() { boltOpenTimeout = orig })

	path := filepath.Join(t.TempDir(), "store.bdb")

	// Holding the file open takes its exclusive lock, as another phenix process would.
	holder, err := bbolt.Open(path, boltFileMode, nil)
	if err != nil {
		t.Fatalf("opening BoltDB file: %v", err)
	}

	t.Cleanup(func() { _ = holder.Close() })

	b := &BoltDB{path: path}
	cfg := &Config{Kind: "Topology", Metadata: ConfigMetadata{Name: "foo"}}
	done := make(chan error, 1)

	go func() { done <- b.Get(cfg) }()

	select {
	case err := <-done:
		if !errors.Is(err, bbolt.ErrTimeout) {
			t.Fatalf("expected bbolt.ErrTimeout, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("open waited for the file lock without a timeout")
	}
}

// boltRawPut writes value at key in bucket of the BoltDB file at path,
// creating the bucket, as a damaged or older file may hold it.
func boltRawPut(t *testing.T, path, bucket, key string, value []byte) {
	t.Helper()

	db, err := bbolt.Open(path, boltFileMode, nil)
	if err != nil {
		t.Fatalf("bbolt.Open(%s) error = %v", path, err)
	}

	defer func() { _ = db.Close() }()

	err = db.Update(func(tx *bbolt.Tx) error {
		bkt, err := tx.CreateBucketIfNotExists([]byte(bucket))
		if err != nil {
			return err
		}

		if value == nil {
			_, err = bkt.CreateBucketIfNotExists([]byte(key))

			return err
		}

		return bkt.Put([]byte(key), value)
	})
	if err != nil {
		t.Fatalf("writing %s/%s to %s error = %v", bucket, key, path, err)
	}
}

// Init refuses an endpoint that is not bolt:// and a file it cannot create.
func TestBoltInitErrors(t *testing.T) {
	t.Parallel()

	for name, endpoint := range map[string]string{
		"etcd":           "etcd://localhost:2379",
		"bad URL":        "bolt://%zz",
		"missing folder": "bolt://" + filepath.Join(t.TempDir(), "missing", "store.bdb"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if err := new(BoltDB).Init(Endpoint(endpoint)); err == nil {
				t.Errorf("BoltDB.Init(%s) error = nil, want one", endpoint)
			}
		})
	}
}

// InitializeComponent fails, marking nothing, for a store whose file cannot
// be opened or a component without a name.
func TestBoltInitializeComponentErrors(t *testing.T) {
	t.Parallel()

	missing := &BoltDB{path: filepath.Join(t.TempDir(), "missing", "store.bdb")}
	if err := missing.InitializeComponent(ComponentConfigs); err == nil {
		t.Errorf("InitializeComponent(%s) without the store file error = nil, want one", ComponentConfigs)
	}

	b := newTestBolt(t, filepath.Join(t.TempDir(), "store.bdb"))
	if err := b.InitializeComponent(""); err == nil {
		t.Error(`InitializeComponent("") error = nil, want one`)
	}

	if b.IsInitialized("") || b.IsInitialized(ComponentConfigs) {
		t.Error("IsInitialized() after failed InitializeComponent calls = true, want false")
	}

	// a mark other than 1 is not initialized
	boltRawPut(t, b.path, "phenix", string(ComponentConfigs), []byte{2})

	if b.IsInitialized(ComponentConfigs) {
		t.Errorf("IsInitialized(%s) marked 2 = true, want false", ComponentConfigs)
	}
}

// A config whose stored JSON is damaged fails every read of it, and every
// write guarded by IfRevision, without changing the store.
func TestBoltReportsDamagedConfigs(t *testing.T) {
	t.Parallel()

	b := newTestBolt(t, filepath.Join(t.TempDir(), "store.bdb"))
	boltRawPut(t, b.path, "Topology", "bad", []byte("{not json"))

	guarded := func() *Config {
		c := newTestConfig(t, "topology/bad")
		c.IfRevision = 1

		return c
	}

	for name, operation := range map[string]func() error{
		"List(Topology)": func() error {
			_, err := b.List("Topology")

			return err
		},
		"Get(topology/bad)":                  func() error { return b.Get(newTestConfig(t, "topology/bad")) },
		"Update(topology/bad, IfRevision 1)": func() error { return b.Update(guarded()) },
		"Delete(topology/bad, IfRevision 1)": func() error { return b.Delete(guarded()) },
	} {
		err := operation()
		if err == nil || errors.Is(err, ErrConflict) || errors.Is(err, ErrNotExist) {
			t.Errorf("%s of damaged JSON error = %v, want an unmarshaling error", name, err)
		}
	}

	// a write without IfRevision replaces it
	if err := b.Update(newTestConfig(t, "topology/bad")); err != nil {
		t.Errorf("Update(topology/bad) of damaged JSON error = %v, want nil", err)
	}
}

// A write the store cannot make fails, leaving the store and the caller's
// metadata as they were; an update or delete of a name its kind lacks does
// not exist.
func TestBoltRefusedWrites(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		// a raw entry to write first: a bucket in place of a nil value
		bucket, key string
		value       []byte
		// the config to write: topology/a, without a kind, with spec
		noKind bool
		spec   map[string]any
		write  func(b *BoltDB, c *Config) error
		// the error the write wraps, if a known one
		wantErr error
	}{
		"create without a kind": {noKind: true, write: (*BoltDB).Create},
		"create of a spec that is not JSON": {
			spec: map[string]any{"ch": make(chan int)}, write: (*BoltDB).Create,
		},
		"create with a damaged revision counter": {bucket: "phenix", key: revisionKey, write: (*BoltDB).Create},
		"update of a missing name": {
			bucket: "Topology", key: "other", value: []byte("{}"), write: (*BoltDB).Update, wantErr: ErrNotExist,
		},
		"delete of a missing name": {
			bucket: "Topology", key: "other", value: []byte("{}"), write: (*BoltDB).Delete, wantErr: ErrNotExist,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			b := newTestBolt(t, filepath.Join(t.TempDir(), "store.bdb"))
			if tc.bucket != "" {
				boltRawPut(t, b.path, tc.bucket, tc.key, tc.value)
			}

			c := &Config{Metadata: ConfigMetadata{Name: "a"}}
			if !tc.noKind {
				c = newTestConfig(t, "topology/a")
				c.Spec = tc.spec
			}

			before := c.Metadata

			err := tc.write(b, c)
			if err == nil || (tc.wantErr != nil && !errors.Is(err, tc.wantErr)) {
				t.Fatalf("%s error = %v, want an error (%v)", name, err, tc.wantErr)
			}

			if diff := cmp.Diff(before, c.Metadata); diff != "" {
				t.Errorf("%s changed the metadata (-before +after):\n%s", name, diff)
			}

			if c.Kind != "" {
				if err := b.Get(&Config{Kind: c.Kind, Metadata: ConfigMetadata{Name: "a"}}); !errors.Is(err, ErrNotExist) {
					t.Errorf("Get(%s/a) after %s error = %v, want %v", c.Kind, name, err, ErrNotExist)
				}
			}
		})
	}
}

// put and putWithRevision report a bucket they cannot create.
func TestBoltPutErrors(t *testing.T) {
	t.Parallel()

	b := newTestBolt(t, filepath.Join(t.TempDir(), "store.bdb"))

	if err := b.open(); err != nil {
		t.Fatalf("BoltDB.open() error = %v", err)
	}

	err := b.put("", "k", []byte{1})
	if err == nil {
		t.Error(`BoltDB.put("", k) error = nil, want one`)
	}

	err = b.db.View(func(tx *bbolt.Tx) error {
		return putWithRevision(tx, nil, newTestConfig(t, "topology/a"))
	})
	if err == nil {
		t.Error("putWithRevision() in a read-only transaction error = nil, want one")
	}

	if err := b.close(); err != nil {
		t.Errorf("BoltDB.close() error = %v", err)
	}
}

// boltDump returns every value of the BoltDB file at path, by bucket and key.
// A nested bucket is a key that ends in a slash.
func boltDump(t *testing.T, path string) map[string]map[string]string {
	t.Helper()

	db, err := bbolt.Open(path, boltFileMode, &bbolt.Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("bbolt.Open(%s) error = %v", path, err)
	}

	defer func() { _ = db.Close() }()

	dump := make(map[string]map[string]string)

	var read func(name string, bucket *bbolt.Bucket) error

	read = func(name string, bucket *bbolt.Bucket) error {
		values := make(map[string]string)
		dump[name] = values

		return bucket.ForEach(func(k, v []byte) error {
			if v == nil {
				return read(name+"/"+string(k), bucket.Bucket(k))
			}

			values[string(k)] = string(v)

			return nil
		})
	}

	err = db.View(func(tx *bbolt.Tx) error {
		return tx.ForEach(func(name []byte, bucket *bbolt.Bucket) error { return read(string(name), bucket) })
	})
	if err != nil {
		t.Fatalf("reading %s error = %v", path, err)
	}

	return dump
}

// decodeExactJSON decodes text with each number kept as it is written.
func decodeExactJSON(t *testing.T, text string) map[string]any {
	t.Helper()

	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()

	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("decoding %s error = %v", text, err)
	}

	return value
}

// The first Init of a store gives each config that has no revision one of its
// own, and changes nothing else in the store. The next Init writes nothing.
func TestBoltInitAddsMissingRevisions(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "store.bdb")

	// configs that get a revision, by bucket and key
	unrevised := map[string]map[string]string{
		"Experiment": {
			"exp": `{"apiVersion":"phenix.sandia.gov/v1","kind":"Experiment",` +
				`"metadata":{"name":"exp","created":"c","updated":"u","annotations":{"topology":"a"},"owner":"later"},` +
				`"spec":{"id":12345678901234567890,"cmd":"a && b > <c>","ratio":1.0},"status":{"startTime":""},` +
				`"extra":{"kept":[1,null,true]}}`,
			"zero": `{"kind":"Experiment","metadata":{"name":"zero","updated":"u","revision":0}}`,
			"null": `{"kind":"Experiment","metadata":{"name":"null","updated":"u","revision":null}}`,
		},
		"Topology": {
			"a": `{"kind":"Topology","metadata":{"name":"a","created":"c","updated":"u"},"spec":{"nodes":[]}}`,
		},
		"Setting": {
			"s": `{"kind":"Setting","metadata":{"name":"s","updated":"u"},"spec":{"value":"1"}}`,
		},
	}

	// values that stay as they are
	kept := map[string]map[string]string{
		"Topology": {
			"revised":     `{"kind":"Topology", "metadata":{"name":"revised","revision":7}}`,
			"damaged":     `{not json`,
			"empty":       ``,
			"list":        `[{"metadata":{}}]`,
			"null":        `null`,
			"no-metadata": `{"kind":"Topology"}`,
			"no-object":   `{"kind":"Topology","metadata":"text"}`,
			"null-object": `{"kind":"Topology","metadata":null}`,
			"odd":         `{"kind":"Topology","metadata":{"revision":"seven"}}`,
		},
		"phenix": {
			string(ComponentConfigs): "\x01",
			"object":                 `{"metadata":{"name":"object"}}`,
			revisionKey:              string(binary.BigEndian.AppendUint64(nil, 7)),
		},
		boltRecordsBucket: {
			"object": `{"metadata":{"name":"object"}}`,
		},
		"UnknownKind": {
			"x": `{"kind":"UnknownKind","metadata":{"name":"x"}}`,
		},
		// earlier releases stored events, whose metadata holds only text
		"events": {
			"e": `{"id":"e","type":"error","message":"m","metadata":{"cause":"boom"}}`,
		},
	}

	for _, values := range []map[string]map[string]string{unrevised, kept} {
		for bucket, entries := range values {
			for key, value := range entries {
				boltRawPut(t, path, bucket, key, []byte(value))
			}
		}
	}

	boltRawPut(t, path, "Topology", "nested", nil)
	writeRawBoltRecords(t, path, "drafts", map[string][]byte{"d": []byte(`{"metadata":{"name":"d"}}`)})

	want := boltDump(t, path)

	newTestBolt(t, path)

	got := boltDump(t, path)

	var revisions []string

	for bucket, entries := range unrevised {
		for key, before := range entries {
			after := decodeExactJSON(t, got[bucket][key])

			metadata, _ := after["metadata"].(map[string]any)
			revisions = append(revisions, fmt.Sprint(metadata["revision"]))

			wantConfig := decodeExactJSON(t, before)
			for _, config := range []map[string]any{after, wantConfig} {
				if metadata, ok := config["metadata"].(map[string]any); ok {
					delete(metadata, "revision")
				}
			}

			if diff := cmp.Diff(wantConfig, after); diff != "" {
				t.Errorf("Init changed %s/%s apart from its revision (-want +got):\n%s", bucket, key, diff)
			}

			delete(want[bucket], key)
			delete(got[bucket], key)
		}
	}

	slices.Sort(revisions)

	// the counter was at 7
	if diff := cmp.Diff([]string{"10", "11", "12", "8", "9"}, revisions); diff != "" {
		t.Errorf("revisions after Init mismatch (-want +got):\n%s", diff)
	}

	want["phenix"][revisionKey] = string(binary.BigEndian.AppendUint64(nil, 12))
	want["phenix"][revisionsEnsuredKey] = "\x01"

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Init changed other values (-want +got):\n%s", diff)
	}

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) error = %v", path, err)
	}

	newTestBolt(t, path)

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) error = %v", path, err)
	}

	if !bytes.Equal(before, after) {
		t.Error("the second Init wrote to the store file, want no write")
	}
}

// The first Init of a new store leaves only the marker, so the first config
// gets revision 1.
func TestBoltInitMarksNewStore(t *testing.T) {
	t.Parallel()

	b := newTestBolt(t, filepath.Join(t.TempDir(), "store.bdb"))

	want := map[string]map[string]string{"phenix": {revisionsEnsuredKey: "\x01"}}
	if diff := cmp.Diff(want, boltDump(t, b.path)); diff != "" {
		t.Errorf("new store after Init mismatch (-want +got):\n%s", diff)
	}
}

// After Init, IfRevision guards a config that was stored without a revision.
func TestBoltIfRevisionAfterInitOfUnrevisedConfig(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "store.bdb")
	boltRawPut(t, path, "Topology", "a", []byte(`{"kind":"Topology","metadata":{"name":"a"}}`))

	b := newTestBolt(t, path)

	read := newTestConfig(t, "topology/a")
	if err := b.Get(read); err != nil {
		t.Fatalf("Get(topology/a) error = %v", err)
	}

	if err := b.Update(newTestConfig(t, "topology/a")); err != nil {
		t.Fatalf("Update(topology/a) of another writer error = %v", err)
	}

	read.IfRevision = read.Metadata.Revision

	if err := b.Update(read); !errors.Is(err, ErrConflict) {
		t.Errorf("Update(topology/a, IfRevision %d) after another write error = %v, want %v", read.IfRevision, err, ErrConflict)
	}

	if err := b.Delete(read); !errors.Is(err, ErrConflict) {
		t.Errorf("Delete(topology/a, IfRevision %d) after another write error = %v, want %v", read.IfRevision, err, ErrConflict)
	}
}

// Init of a store that cannot take the revisions works, and leaves the store
// as it was, for the next Init to try again.
func TestBoltInitWithoutRevisionWrites(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "store.bdb")
	boltRawPut(t, path, "Scenario", "a", []byte(`{"kind":"Scenario","metadata":{"name":"a"}}`))
	boltRawPut(t, path, "phenix", revisionKey, nil) // a bucket in place of the counter refuses its write

	want := boltDump(t, path)
	b := newTestBolt(t, path)

	if diff := cmp.Diff(want, boltDump(t, path)); diff != "" {
		t.Errorf("Init that cannot write revisions changed the store (-want +got):\n%s", diff)
	}

	if err := b.Get(newTestConfig(t, "scenario/a")); err != nil {
		t.Errorf("Get(scenario/a) error = %v, want nil", err)
	}
}
