package web

import (
	stdcmp "cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/gorilla/mux"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"
	"google.golang.org/protobuf/encoding/protojson"

	"phenix/util/mm"
	"phenix/util/mm/mmtest"
	"phenix/web/middleware"
	"phenix/web/proto"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// vmDiskCase is a disk image to give a VM of exp whose drives are /data/topology.qc2 and win/b.qc2, whose CD-ROM is
// /data/topology.iso, and that runs on a snapshot disk made from /data/parent.qc2.
type vmDiskCase struct {
	name, disk string
	// whether a role that may not update the experiment config can use it, while exp does not run and while it runs
	stopped, running bool
	// what a CD-ROM change sends minimega, "" for disk as it is
	disc string
}

func vmDiskCases() []vmDiskCase {
	images := mm.GetMMFullPath("")

	return []vmDiskCase{
		{name: "an image in the images folder", disk: images + "/new.qc2", stopped: true, running: true},
		{name: "an image in a subfolder", disk: images + "/win/new.qc2", stopped: true, running: true},
		{name: "a relative path", disk: "win/new.qc2", stopped: true, running: true, disc: images + "/win/new.qc2"},
		{name: "a relative path with a parent folder", disk: "win/../new.qc2", stopped: true, running: true,
			disc: images + "/new.qc2"},
		{name: "a relative path of a host file", disk: "etc/shadow", stopped: true, running: true,
			disc: images + "/etc/shadow"},
		{name: "the disk of the topology", disk: "/data/topology.qc2", stopped: true, running: true},
		{name: "the second disk of the topology", disk: images + "/win/b.qc2", stopped: true, running: true},
		{name: "the CD-ROM of the topology", disk: "/data/topology.iso", stopped: true, running: true},
		{name: "the snapshot disk that the VM runs on", disk: images + "/exp/files/a__s1.hdd", running: true},
		{name: "the disk that phenix shows for the running VM", disk: "/data/parent.qc2", running: true},
		{name: "a file of the host", disk: "/etc/shadow"},
		{name: "a relative path out of the images folder", disk: "../other.qc2",
			disc: filepath.Dir(images) + "/other.qc2"},
		{name: "an absolute path out of the images folder", disk: images + "/../other.qc2"},
		{name: "an absolute path with a parent folder", disk: images + "/win/../new.qc2"},
		{name: "a file of the experiment", disk: images + "/exp/files/upload.qc2"},
		{name: "a relative file of the experiment", disk: "exp/files/upload.qc2", disc: images + "/exp/files/upload.qc2"},
		{name: "another snapshot disk", disk: "exp/files/a__s2.hdd", disc: images + "/exp/files/a__s2.hdd"},
		{name: "a URL", disk: "http://example.com/a.qc2"},
	}
}

// vmDiskNode is a VM for vmDiskCases.
func vmDiskNode(name string) map[string]any {
	node := diskVM(name, "/data/topology.qc2", "win/b.qc2")
	node["advanced"] = map[string]any{"cdrom": "/data/topology.iso"}

	return node
}

// vmDiskRoles are Experiment User, with vms/cdrom, by whether it may also update the experiment's config.
func vmDiskRoles(t *testing.T) map[bool]rbac.Role {
	t.Helper()

	user := *builtinRole(t, "experiment-user")
	if err := user.SetResourceNames("exp", "exp/*"); err != nil {
		t.Fatalf("SetResourceNames(exp, exp/*) error = %v", err)
	}

	user = combinedRole(user, testRole("vms/cdrom", "update", "exp/*"))

	return map[bool]rbac.Role{
		false: combinedRole(user, testRole("configs", "update", "Experiment/other", "Topology/*")),
		true:  combinedRole(user, testRole("configs", "update", "Experiment/exp")),
	}
}

// wantVMDiskRefusal returns an error unless status and body refuse the disk of the VM with 403, naming both.
func wantVMDiskRefusal(status int, body, vm, disk string) error {
	if status != http.StatusForbidden || !strings.Contains(body, "VM "+vm+": ") || !strings.Contains(body, disk) {
		return fmt.Errorf("%d %s, want %d naming VM %s and the disk", status, body, http.StatusForbidden, vm)
	}

	return nil
}

// firstImage is the image of the first drive of the VM name of the stored experiment exp.
func firstImage(t *testing.T, name string) string {
	t.Helper()

	return storedExperiment(t, "exp").Spec.Topology().FindNodeByName(name).Hardware().Drives()[0].Image()
}

// A PATCH of one VM gives it only a disk that the role may use, and a refused one leaves the topology as it was.
func TestUpdateVMChecksTheDiskForTheRole(t *testing.T) {
	for config, role := range vmDiskRoles(t) {
		for _, tc := range vmDiskCases() {
			t.Run(fmt.Sprintf("%s, configs update %t", tc.name, config), func(t *testing.T) {
				useTestStore(t, namedExperiment(t, "exp", "", vmDiskNode("a")))

				resp := do(t, http.MethodPatch, serveAs(t, "alice", role).URL+"/api/v1/experiments/exp/vms/a",
					`{"cpus": 4, "disk": "`+tc.disk+`"}`)
				body, want := readBody(t, resp), tc.disk

				if config || tc.stopped {
					if resp.StatusCode != http.StatusOK {
						t.Errorf("PATCH vms/a with disk %s = %d, want %d: %s", tc.disk, resp.StatusCode, http.StatusOK, body)
					}
				} else {
					want = "/data/topology.qc2"

					if err := wantVMDiskRefusal(resp.StatusCode, body, "a", tc.disk); err != nil {
						t.Errorf("PATCH vms/a with disk %s = %v", tc.disk, err)
					}
				}

				if got := firstImage(t, "a"); got != want {
					t.Errorf("after PATCH vms/a with disk %s, the VM has the disk %s, want %s", tc.disk, got, want)
				}
			})
		}
	}
}

// A bulk PATCH skips each VM whose disk the role may not use and updates the others. It answers 403 when it skips all.
func TestUpdateVMsChecksTheDiskForTheRole(t *testing.T) {
	for config, role := range vmDiskRoles(t) {
		for _, tc := range vmDiskCases() {
			t.Run(fmt.Sprintf("%s, configs update %t", tc.name, config), func(t *testing.T) {
				useTestStore(t, namedExperiment(t, "exp", "", vmDiskNode("a"), vmDiskNode("b")))

				path := serveAs(t, "alice", role).URL + "/api/v1/experiments/exp/vms"
				changed := `{"name": "a", "cpus": 4, "disk": "` + tc.disk + `"}`

				resp := do(t, http.MethodPatch, path, `{"vms": [`+changed+`, {"name": "b", "disk": "new.qc2"}]}`)

				body := readBody(t, resp)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("PATCH vms with disk %s = %d, want %d: %s", tc.disk, resp.StatusCode, http.StatusOK, body)
				}

				var list proto.VMList
				if err := protojson.Unmarshal([]byte(body), &list); err != nil {
					t.Fatalf("PATCH vms = %s, not a VM list: %v", body, err)
				}

				want := map[string]string{"a": tc.disk, "b": "new.qc2"}

				if config || tc.stopped {
					if len(list.GetErrors()) != 0 {
						t.Errorf("PATCH vms with disk %s errors = %v, want none", tc.disk, list.GetErrors())
					}
				} else {
					want["a"] = "/data/topology.qc2"

					if len(list.GetErrors()) != 1 || list.GetErrors()[0].GetStatus() != "skipped" {
						t.Fatalf("PATCH vms with disk %s errors = %v, want VM a skipped", tc.disk, list.GetErrors())
					}

					if err := wantVMDiskRefusal(http.StatusForbidden, list.GetErrors()[0].GetError(), "a", tc.disk); err != nil {
						t.Errorf("PATCH vms with disk %s error item = %v", tc.disk, err)
					}

					resp = do(t, http.MethodPatch, path, `{"vms": [`+changed+`]}`)
					if err := wantVMDiskRefusal(resp.StatusCode, readBody(t, resp), "a", tc.disk); err != nil {
						t.Errorf("PATCH vms with only disk %s = %v", tc.disk, err)
					}
				}

				if diff := cmp.Diff(want, map[string]string{"a": firstImage(t, "a"), "b": firstImage(t, "b")}); diff != "" {
					t.Errorf("disks after PATCH vms with disk %s mismatch (-want +got):\n%s", tc.disk, diff)
				}
			})
		}
	}
}

// redeployMM counts the redeploys.
type redeployMM struct {
	*testMM

	mu    sync.Mutex
	count int
}

func (m *redeployMM) RedeployVM(...mm.Option) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.count++

	return nil
}

// A redeploy, with a full disk spec, and a change of the CD-ROM give a running VM only a disk that the role may use. A
// refused one does not reach the VM. A CD-ROM change sends the absolute path of a relative one, as minimega would open
// that from its own working directory.
func TestRunningVMDiskIsCheckedForTheRole(t *testing.T) {
	roles, cases := vmDiskRoles(t), vmDiskCases()

	nodes := make([]map[string]any, 0, len(cases))
	for i := range cases {
		nodes = append(nodes, vmDiskNode(fmt.Sprintf("vm%d", i)))
	}

	useTestStore(t, namedExperiment(t, "exp", "2024-01-01T00:00:00Z", nodes...))

	received := mmtest.Use(t, vmSnapshotInfo(mm.GetMMFullPath("exp/files/a__s1.hdd")+",writeback", "true"))
	fake := &redeployMM{testMM: useTestMM(t, &testMM{vms: mm.VMs{{Name: "a", Running: true, Disk: "/data/parent.qc2"}}})}
	mm.DefaultMM = fake //nolint:reassign // useTestMM restores it

	for config, role := range roles {
		server := serveAs(t, "alice", role).URL + "/api/v1/experiments/exp/vms/"

		fake.count = 0

		var (
			wg       sync.WaitGroup
			accepted int
		)

		for i, tc := range cases {
			allowed := config || tc.running
			name := fmt.Sprintf("vm%d", i)

			resp := do(t, http.MethodPost, server+name+"/cdrom?isoPath="+url.QueryEscape(tc.disk), "")
			body := readBody(t, resp)

			if err := wantVMDiskRefusal(resp.StatusCode, body, name, tc.disk); !allowed && err != nil {
				t.Errorf("POST %s/cdrom of %s, configs update %t = %v", name, tc.name, config, err)
			}

			if allowed && resp.StatusCode != http.StatusNoContent {
				t.Errorf("POST %s/cdrom of %s, configs update %t = %d, want %d: %s",
					name, tc.name, config, resp.StatusCode, http.StatusNoContent, body)
			}

			if allowed {
				accepted++
			}

			// at once, as each redeploy that is not refused takes 5 seconds
			wg.Add(1)

			go func() {
				defer wg.Done()

				status, body, err := postRedeploy(t.Context(), server+name+"/redeploy", tc.disk+",virtio,writeback")
				if err != nil {
					t.Errorf("POST %s/redeploy error = %v", name, err)

					return
				}

				if err := wantVMDiskRefusal(status, body, name, tc.disk); !allowed && err != nil {
					t.Errorf("POST %s/redeploy with %s, configs update %t = %v", name, tc.name, config, err)
				}

				if allowed && status != http.StatusOK {
					t.Errorf("POST %s/redeploy with %s, configs update %t = %d, want %d: %s",
						name, tc.name, config, status, http.StatusOK, body)
				}
			}()
		}

		wg.Wait()

		if fake.count != accepted {
			t.Errorf("configs update %t: %d redeploys reached minimega, want %d", config, fake.count, accepted)
		}
	}

	var discs, want []string

	for _, base := range mmtest.Bases(received()) {
		if strings.HasPrefix(base, "vm cdrom change ") {
			discs = append(discs, base)
		}
	}

	for config := range roles {
		for i, tc := range cases {
			if config || tc.running {
				want = append(want, fmt.Sprintf("vm cdrom change vm%d %s", i, stdcmp.Or(tc.disc, tc.disk)))
			}
		}
	}

	if diff := cmp.Diff(counts(want), counts(discs)); diff != "" {
		t.Errorf("CD-ROM changes that reached minimega mismatch (-want +got):\n%s", diff)
	}
}

// counts is how many times each string is in s.
func counts(s []string) map[string]int {
	n := make(map[string]int, len(s))
	for _, v := range s {
		n[v]++
	}

	return n
}

// postRedeploy asks for a redeploy with disk. Unlike do, it can run on any goroutine.
func postRedeploy(ctx context.Context, target, disk string) (int, string, error) {
	body, err := json.Marshal(map[string]string{"disk": disk})
	if err != nil {
		return 0, "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(string(body)))
	if err != nil {
		return 0, "", err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}

	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)

	return resp.StatusCode, string(raw), err
}

// vmDiskRequest is a request that gives a VM a disk image, and the action of its audit event.
type vmDiskRequest struct {
	handler                           weberror.ErrorHandler
	method, path, query, body, action string
}

// vmDiskRequests are the requests that give the VM a of exp the disk image, by each route.
func vmDiskRequests(image string) []vmDiskRequest {
	const vms = "/api/v1/experiments/exp/vms"

	return []vmDiskRequest{
		{UpdateVM, http.MethodPatch, vms + "/a", "", `{"disk": "` + image + `"}`, "vm-update"},
		{UpdateVMs, http.MethodPatch, vms, "", `{"vms": [{"name": "a", "disk": "` + image + `"}]}`, "vm-update"},
		{RedeployVM, http.MethodPost, vms + "/a/redeploy", "", `{"disk": "` + image + `"}`, "vm-redeploy"},
		{ChangeOpticalDisc, http.MethodPost, vms + "/a/cdrom", "?isoPath=" + image, "", "vm-cdrom-change"},
	}
}

// A refused disk is audited as denied, with its reason.
func TestRefusedVMDiskIsAudited(t *testing.T) {
	role := vmDiskRoles(t)[false]

	useTestStore(t, namedExperiment(t, "exp", "2024-01-01T00:00:00Z", vmDiskNode("a")))
	mmtest.Use(t, vmSnapshotInfo("/data/now.qc2", "true"))
	useTestMM(t, &testMM{vms: mm.VMs{{Name: "a", Running: true, Disk: "/data/parent.qc2"}}})

	events := captureAudit(t)
	server := serveAs(t, "alice", role).URL

	for _, req := range vmDiskRequests("/etc/shadow") {
		do(t, req.method, server+req.path+req.query, req.body)

		fields := map[string]any{
			"phenix.vm.name": "a", "event.reason": diskNotAllowed, "event.type": []string{"change", "denied"},
			"url.path": req.path,
		}
		if req.action == "vm-update" {
			fields["phenix.vm.changed"] = []string{"disk"}
		}

		wantAudit(t, events(), req.action, "failure", fields)
	}
}

// A bulk PATCH that cannot read the experiment to check a disk fails, and does not say that the role may not.
func TestUpdateVMsReportsAFailedDiskCheck(t *testing.T) {
	useTestStore(t)

	events := captureAudit(t)

	resp := do(t, http.MethodPatch, serveAs(t, "alice", testRole("vms", "patch", "exp/*")).URL+"/api/v1/experiments/exp/vms",
		`{"vms": [{"name": "a", "disk": "/data/a.qc2"}]}`)
	if body := readBody(t, resp); resp.StatusCode != http.StatusInternalServerError || !strings.Contains(body, "not found") {
		t.Errorf("PATCH vms of a missing experiment = %d %s, want %d with the reason",
			resp.StatusCode, body, http.StatusInternalServerError)
	}

	for _, event := range events() {
		if event["event.reason"] == diskNotAllowed {
			t.Errorf("PATCH vms of a missing experiment audited %v, want no refusal for the role", event)
		}
	}
}

// When minimega cannot list the disks of the VM, no route gives it the disk, and the answer is an error of the server,
// which is audited as a failure and not as a refusal.
func TestVMDiskIsRefusedWhenTheCheckFails(t *testing.T) {
	role := vmDiskRoles(t)[false]

	useTestStore(t, namedExperiment(t, "exp", "2024-01-01T00:00:00Z", vmDiskNode("a")))

	received := mmtest.Use(t, func(mmtest.Command) []*minicli.Response {
		return []*minicli.Response{mmtest.Error("compute1", "no answer")}
	})
	fake := &redeployMM{testMM: useTestMM(t, &testMM{vms: mm.VMs{{Name: "a", Running: true}}})}
	mm.DefaultMM = fake //nolint:reassign // useTestMM restores it

	events := captureAudit(t)
	server := serveAs(t, "alice", role).URL

	for _, req := range vmDiskRequests("/data/other.qc2") {
		resp := do(t, req.method, server+req.path+req.query, req.body)
		if body := readBody(t, resp); resp.StatusCode != http.StatusInternalServerError {
			t.Errorf("%s %s = %d %s, want %d", req.method, req.path, resp.StatusCode, body, http.StatusInternalServerError)
		}

		event := wantAudit(t, events(), req.action, "failure", map[string]any{
			"phenix.vm.name": "a", "event.type": []string{"change"}, "url.path": req.path,
		})
		if reason, ok := event["event.reason"]; ok {
			t.Errorf("%s %s audited the reason %v, want none", req.method, req.path, reason)
		}
	}

	if got := firstImage(t, "a"); got != "/data/topology.qc2" {
		t.Errorf("the VM has the disk %s, want /data/topology.qc2", got)
	}

	if n := mmtest.Count(received(), "vm cdrom change"); n != 0 || fake.count != 0 {
		t.Errorf("%d CD-ROM changes and %d redeploys reached minimega, want none", n, fake.count)
	}
}

// When the client leaves during the disk check, a route for one VM answers nothing and audits nothing.
func TestVMDiskCheckEndsWhenTheClientLeaves(t *testing.T) {
	role := vmDiskRoles(t)[false]

	for _, req := range vmDiskRequests("/data/other.qc2") {
		if req.path == "/api/v1/experiments/exp/vms" { // see TestUpdateVMsChecksTheDiskWhenTheClientLeaves
			continue
		}

		t.Run(req.action, func(t *testing.T) {
			useTestStore(t, namedExperiment(t, "exp", "2024-01-01T00:00:00Z", vmDiskNode("a")))
			useTestMM(t, &testMM{vms: mm.VMs{{Name: "a", Running: true}}})

			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), middleware.ContextKeyRole, role))
			defer cancel()

			received := mmtest.Use(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == "vm info" {
					cancel()
				}

				return vmSnapshotInfo("/data/now.qc2", "true")(cmd)
			})
			events := captureAudit(t)

			r := httptest.NewRequestWithContext(ctx, req.method, req.path+req.query, strings.NewReader(req.body))
			w := httptest.NewRecorder()
			req.handler.ServeHTTP(w, mux.SetURLVars(r, map[string]string{"exp": "exp", "name": "a"}))

			if n := mmtest.Count(received(), "vm info"); n != 1 {
				t.Errorf("%s %s read the disks of the VM %d times, want 1", req.method, req.path, n)
			}

			if body := w.Body.String(); body != "" {
				t.Errorf("%s %s answered %q, want nothing", req.method, req.path, body)
			}

			if got := events(); len(got) != 0 {
				t.Errorf("%s %s audited %v, want nothing", req.method, req.path, got)
			}
		})
	}
}

// A bulk PATCH checks the disks of its VMs even once the client has left, as it updates every VM then.
func TestUpdateVMsChecksTheDiskWhenTheClientLeaves(t *testing.T) {
	role := vmDiskRoles(t)[false]

	useTestStore(t, namedExperiment(t, "exp", "2024-01-01T00:00:00Z", vmDiskNode("a")))
	mmtest.Use(t, vmSnapshotInfo("/data/now.qc2", "true"))

	events := captureAudit(t)

	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), middleware.ContextKeyRole, role))
	cancel()

	req := httptest.NewRequestWithContext(ctx, http.MethodPatch, "/api/v1/experiments/exp/vms",
		strings.NewReader(`{"vms": [{"name": "a", "disk": "/data/now.qc2"}]}`))
	weberror.ErrorHandler(UpdateVMs).ServeHTTP(httptest.NewRecorder(), mux.SetURLVars(req, map[string]string{"exp": "exp"}))

	// the check allows the disk, and then the update refuses it, as exp runs
	wantAudit(t, events(), "vm-update", "failure", map[string]any{"phenix.vm.name": "a"})
}
