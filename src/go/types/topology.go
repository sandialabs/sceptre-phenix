package types

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mitchellh/mapstructure"

	"phenix/store"
	ifaces "phenix/types/interfaces"
	"phenix/types/version"
	v1 "phenix/types/version/v1"
	"phenix/util/envsubst"
)

// IncludeReader returns the text of the topology file at path, which a
// topology includes, with its variables filled in. text is the file as read.
// An error stops the load of the topology.
type IncludeReader func(path string, text []byte) ([]byte, error)

// ExpandIncludes returns an [IncludeReader] that replaces each placeholder
// with the value from lookup, as [envsubst.Expand] does. It never fails.
func ExpandIncludes(lookup envsubst.Lookup) IncludeReader {
	return func(_ string, text []byte) ([]byte, error) {
		return envsubst.Expand(text, lookup), nil
	}
}

func DecodeTopologyFromConfig(c store.Config) (ifaces.TopologySpec, error) {
	return DecodeTopologyFromConfigWith(c, ExpandIncludes(os.LookupEnv))
}

// DecodeTopologyFromConfigWith is [DecodeTopologyFromConfig] with read for
// the variables of an included topology file.
func DecodeTopologyFromConfigWith(c store.Config, read IncludeReader) (ifaces.TopologySpec, error) {
	return decodeTopologyRecursive(c, map[string]bool{}, read)
}

func decodeTopologyRecursive(
	c store.Config,
	visited map[string]bool,
	read IncludeReader,
) (ifaces.TopologySpec, error) {
	if visited[c.Metadata.Name] {
		return nil, fmt.Errorf("cyclic import detected: %s", c.Metadata.Name)
	}

	newVisited := make(map[string]bool)
	maps.Copy(newVisited, visited)

	newVisited[c.Metadata.Name] = true

	spec, err := decodeTopologySpec(c)
	if err != nil {
		return nil, err
	}

	if v1Spec, ok := spec.(*v1.TopologySpec); ok {
		for _, include := range v1Spec.IncludeTopologiesF {
			childConfig, err := LoadTopology(include, read)
			if err != nil {
				return nil, fmt.Errorf("loading included topology %s: %w", include, err)
			}

			childSpec, err := decodeTopologyRecursive(*childConfig, newVisited, read)
			if err != nil {
				return nil, fmt.Errorf("decoding included topology %s: %w", include, err)
			}

			if childV1Spec, ok := childSpec.(*v1.TopologySpec); ok {
				existingHosts := make(map[string]bool)
				for _, n := range v1Spec.NodesF {
					existingHosts[n.GeneralF.HostnameF] = true
				}

				for _, n := range childV1Spec.NodesF {
					// check for duplicate hostnames
					if existingHosts[n.GeneralF.HostnameF] {
						return nil, fmt.Errorf(
							"duplicate node hostname found in included topology %s: %s",
							include,
							n.GeneralF.HostnameF,
						)
					}

					v1Spec.NodesF = append(v1Spec.NodesF, n)
					existingHosts[n.GeneralF.HostnameF] = true
				}
			} else {
				return nil, fmt.Errorf("included topology %s is not v1 compatible", include)
			}
		}
	}

	return spec, nil
}

// decodeTopologySpec decodes the spec of c, a topology at its stored version.
func decodeTopologySpec(c store.Config) (ifaces.TopologySpec, error) {
	if c.APIVersion() != version.StoredVersion[c.Kind] {
		return nil, fmt.Errorf("unknown topology version %s", c.APIVersion())
	}

	iface, err := version.GetVersionedSpecForKind(c.Kind, c.APIVersion())
	if err != nil {
		return nil, fmt.Errorf("getting versioned spec for config: %w", err)
	}

	if err := mapstructure.WeakDecode(c.Spec, &iface); err != nil {
		return nil, fmt.Errorf("decoding versioned spec: %w", err)
	}

	spec, ok := iface.(ifaces.TopologySpec)
	if !ok {
		return nil, errors.New("invalid spec in config")
	}

	return spec, nil
}

// LoadTopology returns the topology config named source: the stored one, else
// the YAML file at that path, with its ${NAME} placeholders filled in by read.
// Including a topology loads it this way.
func LoadTopology(source string, read IncludeReader) (*store.Config, error) {
	// Try to load from the store first
	stored, storeErr := storedTopology(source)
	if storeErr == nil {
		return stored, nil
	}

	// Fallback to loading from a file (absolute or relative)
	text, err := readTopologyFile(source)
	if err != nil {
		if !errors.Is(storeErr, store.ErrNotExist) {
			return nil, fmt.Errorf("%w: %w", err, storeErr)
		}

		return nil, err
	}

	text, err = read(source, text)
	if err != nil {
		return nil, err
	}

	return store.DecodeConfigYAML(text)
}

// storedTopology returns the stored topology config named name. The error
// wraps [store.ErrNotExist] when the store does not have it, which includes a
// path. Each other error means that the store could not tell.
func storedTopology(name string) (*store.Config, error) {
	c, err := store.NewConfig("Topology/" + name)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", store.ErrNotExist, err)
	}

	if err := store.Get(c); err != nil {
		return nil, fmt.Errorf("getting topology %s: %w", name, err)
	}

	return c, nil
}

// readTopologyFile returns the text of the topology file at path.
func readTopologyFile(path string) ([]byte, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("could not find topology %s", path)
	}

	return os.ReadFile(path)
}

// IncludedTopologyFiles returns each topology file that c includes by a path,
// directly or through other includes, once and as read. path is the file of
// c, or "" for a stored c. lookup fills in a file only to read its includes.
// An include that is stored is used as stored. An include that cannot be read
// is skipped: the decode of the topology reports it.
func IncludedTopologyFiles(c store.Config, path string, lookup envsubst.Lookup) []envsubst.File {
	root := includeKey(&c, "")
	if path != "" {
		root = includeKey(nil, path)
	}

	walk := includeWalk{lookup: lookup, seen: map[string]bool{root: true}, files: nil, err: nil}
	walk.follow(c)

	return walk.files
}

// StoredTopologies returns the sorted names of the stored topologies that an
// experiment is made of: the topology named name, those in includes, and each
// one that these include, directly or through other includes. An include is a
// name or a path. A placeholder in an included file takes its default. A
// topology that does not exist or does not decode is skipped, and so is a file
// that cannot be read. The error is about the store: it could not read a
// topology, so the names can lack some.
func StoredTopologies(name string, includes []string) ([]string, error) {
	unset := func(string) (string, bool) { return "", false }
	walk := includeWalk{lookup: unset, seen: map[string]bool{}, files: nil, err: nil}

	// Unlike an include, name is never a path.
	if c := walk.stored(name); c != nil {
		walk.seen[includeKey(c, "")] = true
		walk.follow(*c)
	}

	walk.followAll(includes)

	var names []string

	for key := range walk.seen {
		if stored, ok := strings.CutPrefix(key, storedKey); ok {
			names = append(names, stored)
		}
	}

	slices.Sort(names)

	return names, walk.err
}

// includeWalk is the state of one [IncludedTopologyFiles] or
// [StoredTopologies] call. err holds the errors of the store.
type includeWalk struct {
	lookup envsubst.Lookup
	seen   map[string]bool
	files  []envsubst.File
	err    error
}

// stored returns the stored topology config named name, or nil. It keeps the
// error of a store that could not tell.
func (w *includeWalk) stored(name string) *store.Config {
	c, err := storedTopology(name)
	if err != nil && !errors.Is(err, store.ErrNotExist) {
		w.err = errors.Join(w.err, err)
	}

	return c
}

func (w *includeWalk) follow(c store.Config) {
	spec, err := decodeTopologySpec(c)
	if err != nil {
		return
	}

	if v1Spec, ok := spec.(*v1.TopologySpec); ok {
		w.followAll(v1Spec.IncludeTopologiesF)
	}
}

func (w *includeWalk) followAll(includes []string) {
	for _, include := range includes {
		stored := w.stored(include)

		key := includeKey(stored, include)
		if w.seen[key] {
			continue
		}

		if stored != nil {
			w.seen[key] = true
			w.follow(*stored)

			continue
		}

		text, err := readTopologyFile(include)
		if err != nil {
			continue
		}

		w.seen[key] = true
		w.files = append(w.files, envsubst.File{Path: include, Text: text})

		if child, err := store.DecodeConfigYAML(envsubst.Expand(text, w.lookup)); err == nil {
			w.follow(*child)
		}
	}
}

// storedKey starts the [includeKey] of a stored config.
const storedKey = "stored:"

// includeKey names a topology once in a walk: the name of a stored config, or
// the absolute path of a file.
func includeKey(stored *store.Config, path string) string {
	if stored != nil {
		return storedKey + stored.Metadata.Name
	}

	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	return "file:" + path
}
