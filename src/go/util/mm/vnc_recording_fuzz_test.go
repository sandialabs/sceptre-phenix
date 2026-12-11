package mm

import (
	"path"
	"strings"
	"testing"

	"github.com/sandia-minimega/minimega/v2/pkg/minicli"
)

// FuzzValidateVNCName checks ValidateVNCName, which reads VM names of requests, against minimega's own parser and sh:
// an accepted name reaches minimega's vnc handlers as exactly the VM name and file that phenix wrote, names one VM,
// and is one path part that sh reads as one word.
func FuzzValidateVNCName(f *testing.F) {
	registerVNCPatterns()

	for _, seed := range []string{
		"web", "web-01", "a.b_c", "all", "..", ".x", "a/b", "a b", "a,b", "a[1-3]", "$HOME", `a"b`, "a#b", "ü", "",
		"kb", "fb", "-x", "a\tb",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, name string) {
		if ValidateVNCName(name) != nil {
			return
		}

		if path.Clean(name) != name || strings.ContainsAny(name, "/,[]*") || name == "all" ||
			strings.HasPrefix(name, ".") || strings.HasPrefix(name, "-") {
			t.Fatalf("ValidateVNCName(%q) accepted a name that is not one VM and one path part", name)
		}

		if ValidateShellWord(name) != nil {
			t.Fatalf("ValidateVNCName(%q) accepted a name that sh does not read as one word", name)
		}

		file := "exp/vnc/" + name + "/20261128T093015.250Z.kb"

		record, err := vncRecordCommand(VNCKeyboard, name, file)
		if err != nil {
			t.Fatalf("vncRecordCommand(%q) = %v", name, err)
		}

		cmd, err := minicli.Compile(record)
		if err != nil || cmd == nil || cmd.StringArgs["vm"] != name || cmd.StringArgs["filename"] != file {
			t.Fatalf("minimega reads %q as %#v (error %v)", record, cmd, err)
		}

		cmd, err = minicli.Compile("vnc play " + name + " " + file)
		if err != nil || cmd == nil || cmd.StringArgs["vm"] != name || cmd.StringArgs["filename"] != file {
			t.Fatalf("minimega reads the playback of %q as %#v (error %v)", name, cmd, err)
		}
	})
}
