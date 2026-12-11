package setfield

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// pathOf prints steps as a path again, with each index as [strconv.Itoa] gives it.
func pathOf(steps []step) string {
	var b strings.Builder

	b.WriteString("spec")

	for _, st := range steps {
		if st.key != "" {
			b.WriteString("." + st.key)
		} else {
			b.WriteString("[" + st.String() + "]")
		}
	}

	return b.String()
}

// A set that parses is its Kind/name, path and value, and its path printed
// again parses to the same steps. Apply changes at most the config it
// returns, and nothing on an error.
func FuzzSet(f *testing.F) {
	for _, tt := range applyCases() {
		f.Add(tt.set)
	}

	for _, tt := range append(applyErrorCases(), parseErrorCases()...) {
		f.Add(tt.set)
	}

	f.Fuzz(func(t *testing.T, arg string) {
		sets, err := Parse([]string{arg})
		if err != nil {
			return
		}

		s := sets[0]

		prefix := ""
		if s.Kind != "" {
			prefix = s.Kind + "/" + s.Name + ":"
		}

		text, ok := strings.CutPrefix(arg, prefix+s.Path+"=")
		if !ok {
			t.Fatalf("Parse(%q) = %q/%q:%q, not a prefix of the set", arg, s.Kind, s.Name, s.Path)
		}

		again, err := Parse([]string{prefix + pathOf(s.steps) + "=" + text})
		if err != nil {
			t.Fatalf("Parse(%q) path printed as %q: %v", arg, pathOf(s.steps), err)
		}

		if diff := cmp.Diff(s.steps, again[0].steps, cmp.AllowUnexported(step{})); diff != "" {
			t.Fatalf("Parse(%q) steps printed again (-want +got):\n%s", arg, diff)
		}

		want := decode(t, siteTopology, labTopology, workflowConfig)
		got := decode(t, siteTopology, labTopology, workflowConfig)

		at, err := Apply(got, sets)
		if err == nil {
			want[at[0]] = got[at[0]]
		}

		if diff := cmp.Diff(want, got, cmpopts.EquateNaNs()); diff != "" {
			t.Fatalf("Apply(%q) error = %v, configs (-want +got):\n%s", arg, err, diff)
		}
	})
}
