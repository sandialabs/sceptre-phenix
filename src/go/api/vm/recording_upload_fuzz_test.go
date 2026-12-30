package vm_test

import (
	"strings"
	"testing"

	"phenix/api/vm"
	"phenix/util/file"
	"phenix/util/mm"
)

// FuzzValidateRecordingName checks that a name that an upload takes is one file name, that minimega takes it as written,
// and that a replay takes that of a keyboard recording.
func FuzzValidateRecordingName(f *testing.F) {
	for name := range uploadNames() {
		f.Add(name)
	}

	f.Fuzz(func(t *testing.T, name string) {
		if vm.ValidateRecordingNameOf(name) != nil {
			return
		}

		if strings.Contains(name, "/") || len(name) > 255 {
			t.Errorf("validateRecordingName(%q) = nil, want an error for a name that is not one file name", name)
		}

		if err := mm.ValidateArg(name); err != nil {
			t.Errorf("validateRecordingName(%q) = nil, but minimega does not take it: %v", name, err)
		}

		if !file.CommandSafe(name) {
			t.Errorf("validateRecordingName(%q) = nil, but file.CommandSafe = false", name)
		}

		err := vm.ValidateReplayPath(file.RecordingsDir + "/" + name)
		if (err == nil) != strings.HasSuffix(name, ".kb") {
			t.Errorf("validateRecordingName(%q) = nil, but ValidateReplayPath() = %v, want nil for a .kb file only", name, err)
		}
	})
}
