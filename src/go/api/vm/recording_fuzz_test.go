package vm_test

import (
	"strings"
	"testing"
	"time"

	"phenix/api/vm"
)

// FuzzParseRecordingName checks that a name that ParseRecordingName accepts is built again from its parts, and that a
// name of recordingBase always gives its VM and its time back, however many names are taken before it.
func FuzzParseRecordingName(f *testing.F) {
	for name := range recordingNames() {
		f.Add(name, "web", int64(1790695812), uint8(0))
	}

	f.Add("web.kb", "web-20260929-153012", int64(0), uint8(99))
	f.Add("web.kb", "a b", int64(-1), uint8(1))

	const maxUnix = 253402300800 // the year 10000, which the name has no room for

	f.Fuzz(func(t *testing.T, name, vmName string, unix int64, taken uint8) {
		if gotVM, started, typ, ok := vm.ParseRecordingName(name); ok {
			rest, found := strings.CutPrefix(name, gotVM+"-"+started.Format("20060102-150405"))
			ext := map[string]string{"screen": ".fb", "keyboard": ".kb"}[typ]
			number, isNumber := strings.CutPrefix(strings.TrimSuffix(rest, ext), "_")

			if !found || gotVM == "" || ext == "" || !strings.HasSuffix(rest, ext) || isNumber == (number == "") ||
				len(number) > 2 || strings.HasPrefix(number, "0") || strings.Trim(number, "0123456789") != "" {
				t.Fatalf("ParseRecordingName(%q) = %q, %s, %q, which do not make the name again", name, gotVM, started, typ)
			}
		}

		if vmName == "" || strings.Contains(vmName, "\n") {
			return
		}

		var (
			now  = time.Unix(((unix%maxUnix)+maxUnix)%maxUnix, 0)
			left = int(taken % 100)
		)

		base, err := vm.RecordingBaseOf(vmName, now, func(string) (bool, error) {
			left--

			return left >= 0, nil
		})
		if err != nil {
			t.Fatalf("recordingBase(%q, %s) with %d names taken: %v", vmName, now, taken%100, err)
		}

		gotVM, started, typ, ok := vm.ParseRecordingName(base + ".kb")
		if !ok || gotVM != vmName || !started.Equal(now) || typ != vm.RecordingTypeKeyboard {
			t.Fatalf("ParseRecordingName(%q) = %q, %s, %q, %t, want %q, %s, keyboard, true",
				base+".kb", gotVM, started, typ, ok, vmName, now.UTC())
		}
	})
}
