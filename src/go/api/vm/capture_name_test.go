package vm

import (
	"errors"
	"slices"
	"testing"
	"time"

	"phenix/util/file"
)

// captureNameFiles has the files named in files, and answers every check with err when err is set. It records the
// checks it answers.
type captureNameFiles struct {
	file.ClusterFiles

	files  []string
	err    error
	checks *[][]string
}

func (f captureNameFiles) AnyFileExists(names []string) (bool, error) {
	if f.checks != nil {
		*f.checks = append(*f.checks, names)
	}

	if f.err != nil {
		return false, f.err
	}

	for _, name := range names {
		if slices.Contains(f.files, name) {
			return true, nil
		}
	}

	return false, nil
}

// useCaptureNameFiles makes files the cluster's files until the test ends.
func useCaptureNameFiles(t *testing.T, files captureNameFiles) {
	t.Helper()

	original := file.DefaultClusterFiles
	t.Cleanup(func() { file.DefaultClusterFiles = original }) //nolint:reassign // restore test double

	file.DefaultClusterFiles = files //nolint:reassign // install test double
}

// A capture is named after the second it starts, and takes the first free _<n> when a capture of that name exists,
// since minimega truncates an existing capture file.
func TestCaptureNameSkipsTakenNames(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 3, 14, 5, 9, 0, time.UTC)

	tests := map[string]struct {
		taken []string
		want  string
	}{
		"free":               {want: "k2_0_20261203_140509.pcap"},
		"taken once":         {taken: []string{"k2_0_20261203_140509"}, want: "k2_0_20261203_140509_1.pcap"},
		"taken with _1":      {taken: []string{"k2_0_20261203_140509", "k2_0_20261203_140509_1"}, want: "k2_0_20261203_140509_2.pcap"},
		"other second taken": {taken: []string{"k2_0_20261203_140508"}, want: "k2_0_20261203_140509.pcap"},
		"only _1 taken":      {taken: []string{"k2_0_20261203_140509_1"}, want: "k2_0_20261203_140509.pcap"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			taken := func(n string) bool { return slices.Contains(tt.taken, n) }

			got, err := captureName("k2", 0, now, taken)
			if err != nil || got != tt.want {
				t.Errorf("captureName(k2, 0, %s) = %q, %v, want %q", now, got, err, tt.want)
			}
		})
	}
}

// A free name is found with one check, and the search stops after _99.
func TestCaptureNameChecks(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 3, 14, 5, 9, 0, time.UTC)

	var checked []string

	free := func(n string) bool {
		checked = append(checked, n)

		return false
	}

	if _, err := captureName("k2", 0, now, free); err != nil || len(checked) != 1 {
		t.Errorf("captureName with a free name: err %v after checks %q, want one check", err, checked)
	}

	checked = nil

	all := func(n string) bool {
		checked = append(checked, n)

		return true
	}

	_, err := captureName("k2", 0, now, all)
	if !errors.Is(err, errCaptureNamesTaken) {
		t.Errorf("captureName with every name taken: err %v, want %v", err, errCaptureNamesTaken)
	}

	if last := checked[len(checked)-1]; len(checked) != maxCaptureSuffix+1 || last != "k2_0_20261203_140509_99" {
		t.Errorf("captureName with every name taken checked %d names up to %q, want %d up to _99",
			len(checked), last, maxCaptureSuffix+1)
	}
}

// A capture name is taken by a pcap or pcapng file of that name in the experiment's files directory.
func TestCaptureExistsChecksTheExperimentCaptures(t *testing.T) {
	var checks [][]string

	useCaptureNameFiles(t, captureNameFiles{
		files:  []string{"e2e-name/files/k2_0_20261203_140509.pcapng", "e2e-name/files/k1_1_20261203_140509.pcap"},
		checks: &checks,
	})

	exists := captureExists("e2e-name")

	for name, want := range map[string]bool{
		"k2_0_20261203_140509": true,
		"k1_1_20261203_140509": true,
		"k2_0_20261203_140510": false,
	} {
		if got := exists(name); got != want {
			t.Errorf("captureExists: exists(%q) = %t, want %t", name, got, want)
		}
	}

	want := []string{"e2e-name/files/k2_0_20261203_140510.pcap", "e2e-name/files/k2_0_20261203_140510.pcapng"}
	if !slices.ContainsFunc(checks, func(c []string) bool { return slices.Equal(c, want) }) {
		t.Errorf("captureExists checked %q, want a check of %q", checks, want)
	}
}

// A check that fails takes no name, so the captures still start.
func TestCaptureExistsWithoutACheck(t *testing.T) {
	useCaptureNameFiles(t, captureNameFiles{err: errors.New("mesh down")})

	if captureExists("e2e-name")("k2_0_20261203_140509") {
		t.Error("captureExists with a failed check reports a name taken")
	}
}
