package file

import (
	"regexp"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/util/mm/mmtest"
)

func TestAnyFileExists(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	for name, tc := range map[string]struct {
		answers map[string][]*minicli.Response // by command; anything else succeeds with no output
		names   []string
		want    bool
		wantCmd []string
		wantErr string // pattern the error matches, "" for none
	}{
		"a file on the headnode": {
			answers: map[string][]*minicli.Response{
				"file list /exp/k2_0.pcap*": {fileListing("head", "exp/k2_0.pcapng")},
			},
			names:   []string{"exp/k2_0.pcap", "exp/k2_0.pcapng"},
			want:    true,
			wantCmd: []string{"file list /exp/k2_0.pcap*"},
		},
		"a file on a mesh node": {
			answers: map[string][]*minicli.Response{
				"mesh send all file list /exp/k2_0.pcap*": {fileListing("n1"), fileListing("n2", "exp/k2_0.pcap")},
			},
			names:   []string{"exp/k2_0.pcap", "exp/k2_0.pcapng"},
			want:    true,
			wantCmd: []string{"file list /exp/k2_0.pcap*", "mesh send all file list /exp/k2_0.pcap*"},
		},
		"a file with no folder": {
			answers: map[string][]*minicli.Response{
				"mesh send all file list /new.qc2*": {fileListing("n1", "new.qc2")},
			},
			names:   []string{"new.qc2"},
			want:    true,
			wantCmd: []string{"file list /new.qc2*", "mesh send all file list /new.qc2*"},
		},
		"only files that share the prefix": {
			answers: map[string][]*minicli.Response{
				"file list /exp/k2_0.pcap*":               {fileListing("head", "exp/k2_0.pcap.bak")},
				"mesh send all file list /exp/k2_0.pcap*": {fileListing("n1", "exp/k2_0.pcapng2")},
			},
			names:   []string{"exp/k2_0.pcap", "exp/k2_0.pcapng"},
			wantCmd: []string{"file list /exp/k2_0.pcap*", "mesh send all file list /exp/k2_0.pcap*"},
		},
		"no names": {},
		"a node that cannot list": {
			answers: map[string][]*minicli.Response{
				"mesh send all file list /exp/a*": {{Host: "n1", Error: "timed out"}},
			},
			names:   []string{"exp/a"},
			wantCmd: []string{"file list /exp/a*", "mesh send all file list /exp/a*"},
			wantErr: `(?s)^checking files in exp: .*timed out`,
		},
		"files in two directories": {
			names:   []string{"a/x", "b/x"},
			wantErr: `^checking files a/x and b/x: not in one directory$`,
		},
		"a name minimega would expand": {
			names:   []string{"exp/$HOME"},
			wantErr: `^checking files in exp: minimega cannot take this value`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			received := mmtest.Use(t, func(cmd mmtest.Command) []*minicli.Response {
				return tc.answers[cmd.Base]
			})

			got, err := AnyFileExists(tc.names)

			switch {
			case tc.wantErr == "" && err != nil:
				t.Errorf("AnyFileExists(%q) error = %v, want nil", tc.names, err)
			case tc.wantErr != "" && (err == nil || !regexp.MustCompile(tc.wantErr).MatchString(err.Error())):
				t.Errorf("AnyFileExists(%q) error = %v, want one matching %q", tc.names, err, tc.wantErr)
			}

			if got != tc.want {
				t.Errorf("AnyFileExists(%q) = %t, want %t", tc.names, got, tc.want)
			}

			if diff := cmp.Diff(tc.wantCmd, mmtest.Bases(received()), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("AnyFileExists(%q) commands mismatch (-want +got):\n%s", tc.names, diff)
			}
		})
	}
}
