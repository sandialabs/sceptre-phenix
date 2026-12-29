package types_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/store"
	"phenix/store/storetest"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	"phenix/util/envsubst"
)

func topologyNode(hostname string) map[string]any {
	return map[string]any{
		"type":     "VirtualMachine",
		"general":  map[string]any{"hostname": hostname},
		"hardware": map[string]any{"os_type": "linux"},
	}
}

func topoConfig(name string, includes []string, hostnames ...string) store.Config {
	nodes := make([]any, len(hostnames))
	for i, h := range hostnames {
		nodes[i] = topologyNode(h)
	}

	spec := map[string]any{"nodes": nodes}
	if includes != nil {
		spec["includeTopologies"] = includes
	}

	return store.Config{
		Version:  store.APIGroup + "/v1",
		Kind:     "Topology",
		Metadata: store.ConfigMetadata{Name: name},
		Spec:     spec,
	}
}

func storeTopology(t *testing.T, c store.Config) {
	t.Helper()

	if err := store.Create(&c); err != nil {
		t.Fatalf("store.Create(%s) error = %v", c.Metadata.Name, err)
	}
}

func nodeHostnames(spec ifaces.TopologySpec) []string {
	names := make([]string, 0, len(spec.Nodes()))
	for _, n := range spec.Nodes() {
		names = append(names, n.General().Hostname())
	}

	return names
}

func TestDecodeTopologyFromConfig(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	storeTopology(t, topoConfig("base", nil, "router"))
	storeTopology(t, topoConfig("middle", []string{"base"}, "fw"))
	storeTopology(t, topoConfig("dup", nil, "web"))
	storeTopology(t, topoConfig("cycle-a", []string{"cycle-b"}, "a"))
	storeTopology(t, topoConfig("cycle-b", []string{"cycle-a"}, "b"))
	storeTopology(t, store.Config{
		Version:  store.APIGroup + "/v9",
		Kind:     "Topology",
		Metadata: store.ConfigMetadata{Name: "future"},
	})

	tests := []struct {
		name    string
		config  store.Config
		want    []string
		wantErr bool
	}{
		{name: "no includes", config: topoConfig("plain", nil, "web", "db"), want: []string{"web", "db"}},
		{name: "nested includes", config: topoConfig("top", []string{"middle"}, "web"), want: []string{"web", "fw", "router"}},
		{name: "duplicate hostname in include", config: topoConfig("top", []string{"dup"}, "web"), wantErr: true},
		{name: "cyclic include", config: topoConfig("cycle-a", []string{"cycle-b"}, "a"), wantErr: true},
		{name: "self include", config: topoConfig("base", []string{"base"}, "x"), wantErr: true},
		{name: "missing include", config: topoConfig("top", []string{"missing"}, "web"), wantErr: true},
		{name: "include of unknown version", config: topoConfig("top", []string{"future"}, "web"), wantErr: true},
		{
			name:    "unknown version",
			config:  store.Config{Version: store.APIGroup + "/v2", Kind: "Topology"},
			wantErr: true,
		},
		{
			name:    "kind without a versioned spec",
			config:  store.Config{Version: store.APIGroup + "/v1", Kind: "Image"},
			wantErr: true,
		},
		{
			name:    "spec that is not a topology",
			config:  store.Config{Version: store.APIGroup + "/v1", Kind: "Node", Spec: map[string]any{}},
			wantErr: true,
		},
		{
			name:    "spec that does not decode",
			config:  store.Config{Version: store.APIGroup + "/v1", Kind: "Topology", Spec: map[string]any{"nodes": 5}},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.DecodeTopologyFromConfig(tt.config)
			if tt.wantErr {
				if err == nil {
					t.Errorf("DecodeTopologyFromConfig(%s) = %v, want an error", tt.config.Metadata.Name, nodeHostnames(got))
				}

				return
			}

			if err != nil {
				t.Fatalf("DecodeTopologyFromConfig(%s) error = %v", tt.config.Metadata.Name, err)
			}

			if diff := cmp.Diff(tt.want, nodeHostnames(got)); diff != "" {
				t.Errorf("DecodeTopologyFromConfig(%s) hostnames (-want +got):\n%s", tt.config.Metadata.Name, diff)
			}
		})
	}
}

func TestDecodeTopologyFromConfigFileInclude(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	path := filepath.Join(t.TempDir(), "child.yaml")
	body := `apiVersion: phenix.sandia.gov/v1
kind: Topology
metadata:
  name: child
spec:
  nodes:
  - type: VirtualMachine
    general:
      hostname: from-file
    hardware:
      os_type: linux
`

	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := types.DecodeTopologyFromConfig(topoConfig("top", []string{path}, "web"))
	if err != nil {
		t.Fatalf("DecodeTopologyFromConfig() error = %v", err)
	}

	if diff := cmp.Diff([]string{"web", "from-file"}, nodeHostnames(got)); diff != "" {
		t.Errorf("DecodeTopologyFromConfig() hostnames (-want +got):\n%s", diff)
	}
}

// An included topology file is not checked against the schema, so the decode
// refuses empty text for a number, which a ${NAME} placeholder with no value
// gives.
func TestDecodeTopologyFromConfigRefusesEmptyNumbers(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	tests := []struct {
		name string
		line string
		key  string
	}{
		{name: "partition of a drive", line: `drives: [{image: child.qc2, inject_partition: ""}]`, key: "inject_partition"},
		{name: "memory", line: `memory: ""`, key: "memory"},
	}

	for _, tt := range tests { //nolint:paralleltest // replaces the phenix store
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "child.yaml")
			body := `apiVersion: phenix.sandia.gov/v1
kind: Topology
metadata:
  name: child
spec:
  nodes:
  - type: VirtualMachine
    general:
      hostname: from-file
    hardware:
      os_type: linux
      ` + tt.line + "\n"

			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}

			got, err := types.DecodeTopologyFromConfig(topoConfig("top", []string{path}, "web"))
			if err == nil {
				t.Fatalf("DecodeTopologyFromConfig() = %v, want an error", nodeHostnames(got))
			}

			for _, want := range []string{tt.key, "empty text is not a number"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("DecodeTopologyFromConfig() error = %q, want %q in it", err, want)
				}
			}
		})
	}
}

func TestLoadTopology(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)
	storeTopology(t, topoConfig("stored", nil, "web"))

	dir := t.TempDir()

	file := filepath.Join(dir, "file.yaml")
	if err := os.WriteFile(file, []byte("apiVersion: phenix.sandia.gov/v1\nkind: Topology\nmetadata:\n  name: file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("kind: [unclosed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		source   string
		wantName string
		wantErr  bool
	}{
		{name: "from store", source: "stored", wantName: "stored"},
		{name: "from file", source: file, wantName: "file"},
		{name: "file is not YAML", source: bad, wantErr: true},
		{name: "path is a directory", source: dir, wantErr: true},
		{name: "not found", source: "missing", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.LoadTopology(tt.source, types.ExpandIncludes(os.LookupEnv))
			if tt.wantErr {
				if err == nil {
					t.Errorf("LoadTopology(%s) = %+v, want an error", tt.source, got)
				}

				return
			}

			if err != nil {
				t.Fatalf("LoadTopology(%s) error = %v", tt.source, err)
			}

			if got.Kind != "Topology" || got.Metadata.Name != tt.wantName {
				t.Errorf("LoadTopology(%s) = %s/%s, want Topology/%s", tt.source, got.Kind, got.Metadata.Name, tt.wantName)
			}
		})
	}
}

// TestDecodeTopologyIncludeReader checks that the reader gets the path and the
// text of each included file, that its text is decoded, and that its error
// stops the decode.
func TestDecodeTopologyIncludeReader(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	path := filepath.Join(t.TempDir(), "inc.yaml")
	text := "apiVersion: phenix.sandia.gov/v1\nkind: Topology\nmetadata:\n  name: inc\nspec:\n  nodes:\n" +
		"  - type: VirtualMachine\n    general:\n      hostname: ${HOST}\n"

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	var read []string

	fill := func(file string, got []byte) ([]byte, error) {
		read = append(read, file+"\n"+string(got))

		return envsubst.Expand(got, envsubst.Fixed("from-reader")), nil
	}

	spec, err := types.DecodeTopologyFromConfigWith(topoConfig("top", []string{path}, "web"), fill)
	if err != nil {
		t.Fatalf("DecodeTopologyFromConfigWith() error = %v", err)
	}

	if diff := cmp.Diff([]string{"web", "from-reader"}, nodeHostnames(spec)); diff != "" {
		t.Errorf("DecodeTopologyFromConfigWith() hostnames (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([]string{path + "\n" + text}, read); diff != "" {
		t.Errorf("DecodeTopologyFromConfigWith() reader calls (-want +got):\n%s", diff)
	}

	errStop := errors.New("stop")
	refuse := func(string, []byte) ([]byte, error) { return nil, errStop }

	if _, err := types.DecodeTopologyFromConfigWith(topoConfig("top", []string{path}, "web"), refuse); !errors.Is(err, errStop) {
		t.Errorf("DecodeTopologyFromConfigWith() with a failing reader error = %v, want %v", err, errStop)
	}
}

// TestIncludedTopologyFiles checks that the walk finds each included file once,
// as read, through files and stored topologies, and stops at a cycle.
func TestIncludedTopologyFiles(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)

	dir := t.TempDir()
	t.Chdir(dir)

	file := func(name, includes string) envsubst.File {
		path := filepath.Join(dir, name)
		text := "apiVersion: phenix.sandia.gov/v1\nkind: Topology\nmetadata:\n  name: " + name +
			"\nspec:\n  includeTopologies: [" + includes + "]\n  nodes: []\n"

		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}

		return envsubst.File{Path: path, Text: []byte(text)}
	}

	var (
		c     = file("c.yaml", "")
		r     = file("r.yaml", filepath.Join(dir, "a.yaml"))
		b     = file("b.yaml", filepath.Join(dir, "a.yaml")+", "+r.Path)
		a     = file("a.yaml", "'${DIR}/b.yaml', base, missing")
		fromA = envsubst.File{Path: dir + "/b.yaml", Text: b.Text}
	)

	storeTopology(t, topoConfig("base", []string{c.Path}, "router"))

	lookup := func(name string) (string, bool) { return dir, name == "DIR" }

	root, err := store.DecodeConfigYAML(r.Text)
	if err != nil {
		t.Fatalf("DecodeConfigYAML(%s) error = %v", r.Path, err)
	}

	tests := []struct {
		name   string
		config store.Config
		path   string
		want   []envsubst.File
	}{
		{name: "stored", config: topoConfig("top", []string{a.Path, a.Path}, "web"), want: []envsubst.File{a, fromA, r, c}},
		{name: "file", config: *root, path: r.Path, want: []envsubst.File{a, fromA, c}},
		{name: "file by a relative path", config: *root, path: "r.yaml", want: []envsubst.File{a, fromA, c}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := types.IncludedTopologyFiles(tt.config, tt.path, lookup)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("IncludedTopologyFiles(%s, %q) mismatch (-want +got):\n%s", tt.config.Metadata.Name, tt.path, diff)
			}
		})
	}
}

// TestStoredTopologies checks that the walk finds each stored topology once,
// through files and stored topologies, stops at a cycle, and does not take the
// name of the topology as a path.
func TestStoredTopologies(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	storetest.UseBolt(t)
	t.Chdir(t.TempDir())

	text := "apiVersion: phenix.sandia.gov/v1\nkind: Topology\nmetadata:\n  name: file\n" +
		"spec:\n  includeTopologies: ['${NAME:core}', '${UNSET}']\n  nodes: []\n"
	if err := os.WriteFile("file.yaml", []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	storeTopology(t, topoConfig("site", []string{"net", "missing"}))
	storeTopology(t, topoConfig("net", []string{"site", "file.yaml"}))
	storeTopology(t, topoConfig("core", nil))

	tests := []struct {
		name, topology string
		includes       []string
		want           []string
	}{
		{name: "nested, with a cycle and a file", topology: "site", want: []string{"core", "net", "site"}},
		{name: "own includes", topology: "gone", includes: []string{"file.yaml", "gone-too"}, want: []string{"core"}},
		{name: "name of a file", topology: "file.yaml", want: nil},
		{name: "none", topology: "", want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := types.StoredTopologies(tt.topology, tt.includes)
			if err != nil {
				t.Fatalf("StoredTopologies(%q, %q) error = %v", tt.topology, tt.includes, err)
			}

			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("StoredTopologies(%q, %q) mismatch (-want +got):\n%s", tt.topology, tt.includes, diff)
			}
		})
	}
}

// unreadableStore is a store whose Get fails with err for the config named name.
type unreadableStore struct {
	store.Store

	name string
	err  error
}

func (s unreadableStore) Get(c *store.Config) error {
	if c.Metadata.Name == s.name {
		return s.err
	}

	return s.Store.Get(c) //nolint:wrapcheck // the store under test
}

// TestLoadTopologyUnreadableStore checks that a store that cannot be read does
// not stop the load of a file, and is the cause in the error without a file.
func TestLoadTopologyUnreadableStore(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	busy := errors.New("timeout")

	storetest.Use(t, unreadableStore{Store: storetest.UseBolt(t), name: "net", err: busy})
	t.Chdir(t.TempDir())

	read := types.ExpandIncludes(os.LookupEnv)

	if got, err := types.LoadTopology("net", read); !errors.Is(err, busy) {
		t.Errorf("LoadTopology(net) without a file = %+v, %v, want errors.Is(err, %v)", got, err, busy)
	}

	if err := os.Mkdir("net", 0o700); err != nil {
		t.Fatal(err)
	}

	if got, err := types.LoadTopology("net", read); !errors.Is(err, busy) {
		t.Errorf("LoadTopology(net) with a directory = %+v, %v, want errors.Is(err, %v)", got, err, busy)
	}

	if err := os.Remove("net"); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile("net", []byte("kind: Topology\nmetadata:\n  name: file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := types.LoadTopology("net", read)
	if err != nil {
		t.Fatalf("LoadTopology(net) with a file error = %v", err)
	}

	if got.Metadata.Name != "file" {
		t.Errorf("LoadTopology(net) with a file = %s, want file", got.Metadata.Name)
	}
}

// TestStoredTopologiesUnreadableStore checks that a topology that the store
// cannot read is an error, wherever the walk meets it: its includes are
// unknown. A file or a directory of that name does not hide the error.
func TestStoredTopologiesUnreadableStore(t *testing.T) { //nolint:paralleltest // replaces the phenix store
	busy := errors.New("timeout")

	paths := map[string]func(name string) error{
		"no file":   func(string) error { return nil },
		"file":      func(name string) error { return os.WriteFile(name, []byte("kind: Topology\n"), 0o600) },
		"directory": func(name string) error { return os.Mkdir(name, 0o700) },
	}

	for _, name := range []string{"site", "net", "own"} {
		for path, create := range paths {
			t.Run(name+", "+path, func(t *testing.T) {
				db := storetest.UseBolt(t)

				t.Chdir(t.TempDir())

				if err := create(name); err != nil {
					t.Fatal(err)
				}

				storeTopology(t, topoConfig("site", []string{"net"}))
				storeTopology(t, topoConfig("net", nil))
				storeTopology(t, topoConfig("own", nil))
				storetest.Use(t, unreadableStore{Store: db, name: name, err: busy})

				if got, err := types.StoredTopologies("site", []string{"own"}); !errors.Is(err, busy) {
					t.Errorf("StoredTopologies(site) = %q, %v, want errors.Is(err, %v)", got, err, busy)
				}
			})
		}
	}
}
