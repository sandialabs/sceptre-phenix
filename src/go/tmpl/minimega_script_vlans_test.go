package tmpl_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	v1 "phenix/types/version/v1"
)

// The minimega script sets the experiment's VLAN range, an open end taken as
// the lowest or highest VLAN ID, and none when neither end is set.
func TestMinimegaScriptVLANRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		min, max int
		want     []string
	}{
		{name: "both ends", min: 300, max: 310, want: []string{"vlans range 300 310"}},
		{name: "only the min", min: 320, want: []string{"vlans range 320 4094"}},
		{name: "only the max", max: 330, want: []string{"vlans range 1 330"}},
		{name: "no range"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			spec := scriptSpec(nil)
			spec.VLANsF = &v1.VLANSpec{MinF: tc.min, MaxF: tc.max}

			got := slices.DeleteFunc(renderScript(t, spec), func(line string) bool {
				return !strings.HasPrefix(line, "vlans range")
			})

			if diff := cmp.Diff(tc.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("vlans range lines mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
