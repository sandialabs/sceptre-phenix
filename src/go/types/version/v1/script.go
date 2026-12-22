package v1

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/hashicorp/go-multierror"

	"phenix/util/mm"
)

// ValidateScript returns an error wrapping [mm.ErrUnsafeArg] for each value of e that would leave its place in the
// minimega scripts phenix renders from e: a bare value that is not one argument, a part of a drive or an interface
// with a comma, a path that ends its double quotes or has the separator that minimega splits it at, or an advanced
// setting or command that ends its line. It also refuses an advanced setting with a quote that does not end, a backslash
// that starts no escape of minimega, or a comment, an injection with no source or with a ".." in its destination, a
// deletion with no path, with a ".." in it or of the root of the disk image, and a base directory that is not one
// argument, because minimega reads the scripts from it. Each error of a node names the node and the field. It does not
// check external nodes, VLAN aliases without an ID, and the injections and deletions of a node that the minimega script
// does not inject files into.
func (e ExperimentSpec) ValidateScript() error {
	var errs error

	if e.ExperimentNameF != "" {
		if err := mm.ValidateArg(e.ExperimentNameF); err != nil {
			errs = multierror.Append(errs, fmt.Errorf("experiment name: %w", err))
		}
	}

	if e.BaseDirF != "" {
		if err := mm.ValidateArg(e.BaseDirF); err != nil {
			errs = multierror.Append(errs, fmt.Errorf("base directory: %w", err))
		}
	}

	if e.VLANsF != nil {
		for _, alias := range slices.Sorted(maps.Keys(e.VLANsF.AliasesF)) {
			if e.VLANsF.AliasesF[alias] == 0 {
				continue
			}

			if err := mm.ValidateArg(alias); err != nil {
				errs = multierror.Append(errs, fmt.Errorf("VLAN alias: %w", err))
			}
		}
	}

	if e.TopologyF == nil {
		return errs
	}

	for _, n := range e.TopologyF.NodesF {
		if n == nil || n.External() {
			continue
		}

		name := n.GeneralF.Hostname()

		if err := n.validateScript(e.BaseDirF); err != nil {
			errs = multierror.Append(errs, fmt.Errorf("validating node %s: %w", printable(name), err))
		}
	}

	return errs
}

// validateScript is ExperimentSpec.ValidateScript for n.
func (n *Node) validateScript(baseDir string) error {
	type field struct{ name, value string }

	bare := []field{
		{"hostname", n.GeneralF.Hostname()},
		{"vm_type", n.GeneralF.VMType()},
		{"hardware cpu", n.HardwareF.CPU()},
	}

	// the parts of a drive or an interface, which the script joins with commas
	var parts []field

	if n.HardwareF != nil {
		for i, d := range n.HardwareF.DrivesF {
			if d == nil {
				continue
			}

			if err := validateImage(d.ImageF); err != nil {
				return fmt.Errorf("drive %d image: %w", i+1, err)
			}

			drive := fmt.Sprintf("drive %d ", i+1)
			bare = append(bare, field{drive + "interface", d.IfaceF}, field{drive + "cache_mode", d.CacheModeF})
			parts = append(parts, field{drive + "interface", d.IfaceF}, field{drive + "cache_mode", d.CacheModeF})

			// the VM boots from a snapshot of its first image, so that image is not a part of the drive
			if snapshot := n.GeneralF.Snapshot(); i > 0 || snapshot == nil || !*snapshot {
				parts = append(parts, field{drive + "image", d.ImageF})
			}
		}
	}

	if n.NetworkF != nil {
		for _, i := range n.NetworkF.InterfacesF {
			if i == nil {
				continue
			}

			iface := fmt.Sprintf("interface %q ", i.NameF)
			fields := []field{
				{iface + "bridge", i.BridgeF}, {iface + "vlan", i.VLANF},
				{iface + "mac", i.MACF}, {iface + "driver", i.DriverF},
			}
			bare = append(bare, fields...)
			parts = append(parts, fields...)
		}
	}

	for _, f := range parts {
		if strings.Contains(f.value, ",") {
			return fmt.Errorf("%s: %w: %q has a comma", f.name, mm.ErrUnsafeArg, f.value)
		}
	}

	for _, f := range bare {
		if f.value == "" {
			continue // the script leaves out an empty value, or minimega uses its default
		}

		if err := mm.ValidateArg(f.value); err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
	}

	if err := validateAdvanced(n.AdvancedF); err != nil {
		return err
	}

	for i, command := range n.CommandsF {
		if !oneLine(command) {
			return fmt.Errorf("command %d: %w: %q has a line break or a control character", i+1, mm.ErrUnsafeArg, command)
		}
	}

	if !n.injectedAtStart() {
		return nil
	}

	return n.validateDiskPaths(baseDir)
}

// injectedAtStart reports whether the minimega script injects files into n: phenix launches it from a snapshot of its
// first drive, which has an inject partition.
func (n *Node) injectedAtStart() bool {
	if !n.Launchable() || n.HardwareF == nil || len(n.HardwareF.DrivesF) == 0 || n.HardwareF.DrivesF[0] == nil {
		return false
	}

	snapshot := n.GeneralF.Snapshot()

	return snapshot != nil && *snapshot && n.HardwareF.DrivesF[0].GetInjectPartition() != 0
}

// validateImage is mm.ValidateArg for a drive image, which can also name a variable or a file: path that minimega
// expands in place.
func validateImage(image string) error {
	if i := strings.IndexFunc(image, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(`"'\#`, r)
	}); i >= 0 {
		return fmt.Errorf("%w: %q has white space, a control character, a quote, a backslash or a \"#\"", mm.ErrUnsafeArg, image)
	}

	return nil
}

// validateAdvanced checks the `vm config <key> <value>` settings. A value can hold several arguments, with quotes, but
// each quote must end, each backslash must start an escape that minimega knows, and minimega must not read a part of the
// value as a comment.
func validateAdvanced(advanced map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(advanced)) {
		if err := mm.ValidateArg(key); err != nil {
			return fmt.Errorf("advanced setting: %w", err)
		}

		if !oneLine(advanced[key]) {
			return fmt.Errorf(
				"advanced setting %q: %w: %q has a line break or a control character", key, mm.ErrUnsafeArg, advanced[key],
			)
		}

		if problem := misread(advanced[key]); problem != "" {
			return fmt.Errorf("advanced setting %q: %w: %q %s", key, mm.ErrUnsafeArg, advanced[key], problem)
		}
	}

	return nil
}

// misread returns the reason that minimega does not read s, which ends a line of a script, to its end: a quote that
// does not end, a backslash that does not start an escape, or a "#" that starts a comment. It returns "" for no reason.
// It follows inputLexer of the minicli package: a "#" starts a comment anywhere outside quotes, a quote of one kind
// holds the other kind and a "#", and a backslash escapes the next character, inside quotes of both kinds too. The
// escapes are \r, \n, \t, \\, \", \' and \#. It accepts \r, \n and \t, which minimega reads as control characters.
func misread(s string) string {
	var (
		quote   rune // the quote that is open, 0 for none
		escaped bool
	)

	for _, r := range s {
		switch {
		case escaped:
			if !strings.ContainsRune(`rnt\"'#`, r) {
				return fmt.Sprintf("has a backslash before %q, which is not an escape in minimega", r)
			}

			escaped = false
		case r == '\\':
			escaped = true
		case r == quote:
			quote = 0
		case quote != 0:
		case r == '"', r == '\'':
			quote = r
		case r == '#':
			return `has a "#" outside quotes, which starts a comment in minimega`
		}
	}

	if escaped {
		return "ends with a backslash"
	}

	if quote != 0 {
		return fmt.Sprintf("has a %c quote that does not end", quote)
	}

	return ""
}

// oneLine reports whether s, which ends a line of a script, stays on it: it has no control character but a tab. s can
// end with the line break of a YAML block scalar, which only adds an empty line.
func oneLine(s string) bool {
	return !strings.ContainsFunc(strings.TrimRight(s, " \t\r\n"), func(r rune) bool {
		return unicode.IsControl(r) && r != '\t'
	})
}

// validateDiskPaths checks the paths of the injections and deletions, which the script writes in double quotes.
// minimega joins a destination or a deletion to the folder where it mounts the disk, so a ".." could leave the disk.
func (n *Node) validateDiskPaths(baseDir string) error {
	for i, inject := range n.InjectionsF {
		if inject == nil || inject.SrcF == "" {
			return fmt.Errorf("injection %d src: %w: empty value", i+1, mm.ErrUnsafeArg)
		}

		if err := validatePairPath(injectionSource(baseDir, inject.SrcF)); err != nil {
			return fmt.Errorf("injection %d src: %w", i+1, err)
		}

		if _, ok := inject.mode(); ok {
			// the script can name a staged copy of the source, in the base directory
			if err := validatePairPath(baseDir); err != nil {
				return fmt.Errorf("injection %d base directory: %w", i+1, err)
			}
		}

		if err := validatePairPath(inject.DstF); err != nil {
			return fmt.Errorf("injection %d dst: %w", i+1, err)
		}

		if slices.Contains(strings.Split(inject.DstF, "/"), "..") {
			return fmt.Errorf("injection %d dst: %w: %q has a \"..\"", i+1, mm.ErrUnsafeArg, inject.DstF)
		}
	}

	for i, deletion := range n.DeletionsF {
		if deletion == nil {
			return fmt.Errorf("deletion %d path: %w: empty value", i+1, mm.ErrUnsafeArg)
		}

		if err := validateDeletion(deletion.PathF); err != nil {
			return fmt.Errorf("deletion %d path: %w", i+1, err)
		}
	}

	return nil
}

// validatePairPath is validateQuotedPath for a part of a "src":"dst" pair, which minimega splits at each colon.
func validatePairPath(path string) error {
	if strings.Contains(path, ":") {
		return fmt.Errorf("%w: %q has a colon", mm.ErrUnsafeArg, path)
	}

	return validateQuotedPath(path)
}

// validateDeletion is validateQuotedPath for the path of a deletion. minimega splits the paths at each comma,
// and would delete everything in the disk image for a path such as "/" or ".".
func validateDeletion(path string) error {
	switch {
	case path == "":
		return fmt.Errorf("%w: empty value", mm.ErrUnsafeArg)
	case strings.Contains(path, ","):
		return fmt.Errorf("%w: %q has a comma", mm.ErrUnsafeArg, path)
	case slices.Contains(strings.Split(path, "/"), ".."):
		return fmt.Errorf("%w: %q has a \"..\"", mm.ErrUnsafeArg, path)
	case filepath.Clean("/"+path) == "/":
		return fmt.Errorf("%w: %q is the root of the disk image", mm.ErrUnsafeArg, path)
	}

	return validateQuotedPath(path)
}

// validateQuotedPath is mm.ValidateQuotedArg, which allows a line break, for a value on one line of a script.
func validateQuotedPath(path string) error {
	if strings.Contains(path, "\n") {
		return fmt.Errorf("%w: %q has a line break", mm.ErrUnsafeArg, path)
	}

	return mm.ValidateQuotedArg(path)
}

// printable returns name, quoted when it holds a character that would break up an error message.
func printable(name string) string {
	if strings.ContainsFunc(name, unicode.IsControl) {
		return fmt.Sprintf("%q", name)
	}

	return name
}
