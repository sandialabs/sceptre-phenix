package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"phenix/api/vm"
	"phenix/util/common"
	"phenix/util/mm"
	"phenix/util/plog"
)

// savedScreenshotPath is the path that POST .../screenshots saves test-vm's screenshot at.
var savedScreenshotPath = regexp.MustCompile(`^screenshots/test-vm-\d{8}-\d{6}(-\d+)?\.png$`)

// saveScreenshot sends POST /experiments/test-experiment/vms/test-vm/screenshots as role, and returns the answer and
// the path that its body names.
func saveScreenshot(t *testing.T, role string) (handlerAnswer, string) {
	t.Helper()

	r := testRole("vms/screenshot", role, "test-experiment/test-vm")
	vars := map[string]string{"exp": "test-experiment", "name": "test-vm"}

	got, rec := serveHandler(SaveScreenshot, roleRequest(http.MethodPost, "/", "", vars, r))
	if got.Status != http.StatusCreated {
		return got, ""
	}

	if ct := rec.Header().Get("Content-Type"); ct != mimeJSON {
		t.Errorf("POST screenshots Content-Type = %q, want %q", ct, mimeJSON)
	}

	var body SavedScreenshot
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding POST screenshots body %s: %v", rec.Body, err)
	}

	return got, body.Path
}

// screenshotErrors records the screenshot errors that phenix logs until the test ends.
func screenshotErrors(t *testing.T) *[]string {
	t.Helper()

	var logged []string

	plog.AddHandler(t.Name(), slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		if strings.Contains(string(p), "getting screenshot") {
			logged = append(logged, string(p))
		}

		return len(p), nil
	}), &slog.HandlerOptions{Level: slog.LevelError}))
	t.Cleanup(func() { plog.RemoveHandler(t.Name()) })

	return &logged
}

// A failed screenshot is logged, unless the VM type has no screen.
//
//nolint:paralleltest // adds a log handler
func TestLogScreenshotError(t *testing.T) {
	logged := screenshotErrors(t)

	logScreenshotError(fmt.Errorf("getting screenshot for VM: %w", vm.NotSupportedError("taking a screenshot")))

	if len(*logged) != 0 {
		t.Errorf("logScreenshotError(not supported) logged %q, want nothing", *logged)
	}

	logScreenshotError(errors.New("no answer"))

	if len(*logged) != 1 {
		t.Errorf("logScreenshotError(no answer) logged %d errors, want 1", len(*logged))
	}
}

// Each read of a running VM with a screenshot logs an error when minimega cannot take it, but not for a Firecracker VM.
//
//nolint:paralleltest // replaces the store and minimega, and adds a log handler
func TestReadsOfFirecrackerVMLogNoScreenshotError(t *testing.T) {
	serve := func(h func(http.ResponseWriter, *http.Request) error) func(*testing.T, string) {
		return func(t *testing.T, exp string) {
			t.Helper()

			r := roleRequest(http.MethodGet, "/?screenshot=215", "", map[string]string{"exp": exp, "name": "vm"}, adminRole())
			if got, rec := serveHandler(h, r); got.Status != http.StatusOK || !strings.Contains(rec.Body.String(), `"vm"`) {
				t.Errorf("GET of the VM = %d %s, want %d with the VM", got.Status, rec.Body, http.StatusOK)
			}
		}
	}

	reads := map[string]func(t *testing.T, exp string){
		"GetVM":     serve(GetVM),
		"GetVMs":    serve(GetVMs),
		"GetAllVMs": serve(GetAllVMs),
		"readBackVM": func(t *testing.T, exp string) {
			t.Helper()

			if readBackVM(t.Context(), roleRequest(http.MethodPatch, "/", "", nil, adminRole()), exp, "vm") == nil {
				t.Errorf("readBackVM(%s, vm) = nil, want the VM", exp)
			}
		},
		"vmScreenshot": func(t *testing.T, exp string) {
			t.Helper()

			if got := vmScreenshot(t.Context(), exp, "vm", "215"); got != "" {
				t.Errorf("vmScreenshot(%s, vm) = %q, want none", exp, got)
			}
		},
	}

	for vmType, want := range map[string]int{"firecracker": 0, "kvm": 1} {
		for name, read := range reads {
			t.Run(vmType+" "+name, func(t *testing.T) {
				exp := vmType + "-shots"
				node := diskVM("vm", "a.raw")
				node["general"] = map[string]any{"hostname": "vm", "vm_type": vmType}

				useTestStore(t, namedExperiment(t, exp, "2024-01-01T00:00:00Z", node))
				useTestMM(t, &testMM{
					vms:           mm.VMs{{Name: "vm", State: "RUNNING", Running: true, VMType: vmType}},
					screenshotErr: errors.New("no answer"),
				})

				logged := screenshotErrors(t)

				read(t, exp)

				if len(*logged) != want {
					t.Errorf("%s of a %s VM logged %q, want %d errors", name, vmType, *logged, want)
				}
			})
		}
	}
}

// POST /experiments/{exp}/vms/{name}/screenshots saves a full-size PNG of the running VM in the experiment's files,
// never in place of a file, and refuses a role without vms/screenshot create or a VM that does not run.
//
//nolint:paralleltest // replaces the store, minimega and the phenix base
func TestSaveScreenshot(t *testing.T) {
	png := []byte("\x89PNG not really")
	running := mm.VMs{{Name: "test-vm", State: "RUNNING", Running: true}}

	errorCases := map[string]struct {
		role string
		mm   *testMM
		want int
	}{
		"a role that may only get screenshots": {role: "get", mm: &testMM{vms: running, screenshot: png}, want: http.StatusForbidden},
		"a VM that is not running": {
			role: "create", mm: &testMM{vms: mm.VMs{{Name: "test-vm", State: "QUIT"}}, screenshot: png},
			want: http.StatusConflict,
		},
		"a screenshot that minimega cannot take": {
			role: "create", mm: &testMM{vms: running, screenshotErr: errors.New("no screen")},
			want: http.StatusInternalServerError,
		},
		"a Firecracker VM, which has no screen": {
			role: "create",
			mm:   &testMM{vms: mm.VMs{{Name: "test-vm", State: "RUNNING", Running: true, VMType: "firecracker"}}, screenshot: png},
			want: http.StatusBadRequest,
		},
		"an empty screenshot": {role: "create", mm: &testMM{vms: running}, want: http.StatusInternalServerError},
	}

	for name, tc := range errorCases {
		t.Run(name, func(t *testing.T) {
			useTestExperiment(t)
			useTestMM(t, tc.mm)
			useExperimentFilesDir(t, nil)

			events := captureAudit(t)

			if got, _ := saveScreenshot(t, tc.role); got.Status != tc.want {
				t.Fatalf("POST screenshots = %+v, want %d", got, tc.want)
			}

			if tc.want == http.StatusForbidden {
				wantDenied(t, events(), "vm-screenshot")
			} else {
				wantAudit(t, events(), "vm-screenshot", "failure", map[string]any{"phenix.vm.name": "test-vm"})
			}

			dir := filepath.Join(common.PhenixBase, "images", "test-experiment", "files", "screenshots")
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("POST screenshots refused, but saved %d files", len(entries))
			}
		})
	}

	t.Run("an experiment that is not running", func(t *testing.T) {
		useTestStore(t, testExperiment(t, "", map[string]any{
			"type": "VirtualMachine", "general": map[string]any{"hostname": "test-vm"},
		}))
		useTestMM(t, &testMM{vms: running, screenshot: png})

		if got, _ := saveScreenshot(t, "create"); got.Status != http.StatusConflict {
			t.Errorf("POST screenshots of a stopped experiment = %+v, want 409", got)
		}
	})

	t.Run("saves each screenshot in a new file", func(t *testing.T) {
		useTestExperiment(t)
		useTestMM(t, &testMM{vms: running, screenshot: png})
		useExperimentFilesDir(t, nil)

		events := captureAudit(t)
		saved := make([]string, 0, 2)

		for range 2 {
			got, path := saveScreenshot(t, "create")
			if got.Status != http.StatusCreated {
				t.Fatalf("POST screenshots = %+v, want 201", got)
			}

			if !savedScreenshotPath.MatchString(path) {
				t.Errorf("POST screenshots saved %q, want a path matching %s", path, savedScreenshotPath)
			}

			wantAudit(t, events(), "vm-screenshot", "success", map[string]any{"phenix.file.target_path": path})

			saved = append(saved, path)
		}

		if saved[0] == saved[1] {
			t.Fatalf("two POST screenshots both saved %q", saved[0])
		}

		for _, path := range saved {
			data, err := os.ReadFile(filepath.Join(common.PhenixBase, "images", "test-experiment", "files", path))
			if err != nil {
				t.Fatalf("reading saved screenshot: %v", err)
			}

			if diff := cmp.Diff(png, data); diff != "" {
				t.Errorf("saved screenshot %s mismatch (-want +got):\n%s", path, diff)
			}
		}
	})
}
