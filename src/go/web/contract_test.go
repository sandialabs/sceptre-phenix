package web

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dgrijalva/jwt-go"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/api/job"
	"phenix/api/workflow"
	"phenix/store"
	v1 "phenix/types/version/v1"
	"phenix/util/common"
	"phenix/util/freshness"
	"phenix/util/mm"
	"phenix/web/capability"
	"phenix/web/rbac"
	"phenix/web/weberror"
)

// The API contract drives each contractRoutes route through phenix ui's router in each auth mode, with and without
// its permissions, behind a base path and with refused inputs; a new route adds a row there and its openapi.yml path.

// The experiment, VM, disk image and topology of the contract fixture, the
// topology's revision, and an experiment it does not have.
const (
	contractExp      = "test-experiment"
	contractVM       = "test-vm"
	contractDisk     = "test-disk.qc2"
	contractTopo     = "demo"
	contractRevision = 5
	contractOther    = "other-experiment"
	contractNetflow  = "20261028T153012.345Z"
)

// serveContractAs is serveContract with every request taken as one from alice
// with role, as dev authentication does.
func serveContractAs(t *testing.T, role rbac.Role, set func(*serverOptions)) *httptest.Server {
	t.Helper()

	key := devKey(t, "alice", role)

	return serveContract(t, func(o *serverOptions) {
		o.jwtKey = key

		if set != nil {
			set(o)
		}
	})
}

// contractFixture: running test-experiment with test-vm mounted (etc/hostname), files a.log, a.pcap and a netflow capture, test-disk.qc2,
// demo at revision 5, bob's finished job (3-byte artifact), on-demand capture tokens and consoles; fake minimega says ok,
// supports experiment captures and runs capture 1 (capture 2 stopped, leaving a.pcap).
type contractFixture struct {
	jobs     *job.Registry
	bobsJob  job.Job
	consoles *consoleRegistry
}

// useContractFixture sets up the contract fixture until the test ends.
func useContractFixture(t *testing.T) contractFixture {
	t.Helper()

	files := useDiskFilesDir(t)
	writeDisks(t, filepath.Join(files.dir, contractDisk))

	useTestExperiment(t)
	listed := useTestFiles(t, "a.log", "a.pcap")
	listed.files[1].CaptureFormat = mm.CaptureFormatPcap // as the cluster listing reads it from the first bytes

	expFiles := filepath.Join(files.dir, contractExp, "files")
	if err := os.MkdirAll(expFiles, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(expFiles, "netflow"), 0o750); err != nil {
		t.Fatal(err)
	}

	for name, contents := range map[string]string{
		"a.log": "alpha", "a.pcap": string(testPcapHeader()),
		"netflow/" + contractNetflow + ".txt": "2026-10-28T15:30:12Z\t1s\t6\t10.0.0.1:1\t<->\t10.0.0.2:2\t1\t1\n",
	} {
		if err := os.WriteFile(filepath.Join(expFiles, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	useCaptureGrants(t)
	useContractMount(t)
	useContractCaptures(t, expFiles)

	// another user, for routes that act on a user other than the requester, and its role
	useTestStore(t, store.Config{
		Version: "phenix.sandia.gov/v1", Kind: "User", Metadata: store.ConfigMetadata{Name: "bob"},
		Spec: map[string]any{"username": "bob", "rbac": map[string]any{"roleName": "test-role", "policies": []any{}}},
	}, store.Config{
		Version: "phenix.sandia.gov/v1", Kind: "Role", Metadata: store.ConfigMetadata{Name: "test-role"},
		Spec: map[string]any{
			"roleName": "test-role",
			"policies": []any{map[string]any{"resources": []any{"users"}, "resourceNames": []any{"bob"}, "verbs": []any{"get"}}},
		},
	})

	topology, err := store.DecodeConfigJSON([]byte(revisionTestTopology))
	if err != nil {
		t.Fatal(err)
	}

	topology.Metadata.Revision = contractRevision
	useTestStore(t, *topology)

	registry := useJobs(t)
	bobs := waitJob(t, registry, startTestJob(t, registry, "bob", contractExp, nil, "zip").ID)

	return contractFixture{jobs: registry, bobsJob: bobs, consoles: useTestConsoles(t, time.Minute)}
}

// useContractMount mounts test-vm of test-experiment, with the file
// etc/hostname, under the files directory's parent until the test ends.
func useContractMount(t *testing.T) {
	t.Helper()

	original := common.MountBase
	common.MountBase = "" //nolint:reassign // mounts go under the temporary PhenixBase

	t.Cleanup(func() { common.MountBase = original }) //nolint:reassign // restore

	base := mm.GetLocalMountPath(contractExp, contractVM)
	hostname := filepath.Join(base, "etc", "hostname")

	if err := os.MkdirAll(filepath.Dir(hostname), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(hostname, []byte(contractVM), 0o600); err != nil {
		t.Fatal(err)
	}

	activeMountsMu.Lock()
	activeMounts[base] = &MountInfo{users: 1, lock: &sync.RWMutex{}}
	activeMountsMu.Unlock()

	t.Cleanup(func() {
		activeMountsMu.Lock()
		delete(activeMounts, base)
		activeMountsMu.Unlock()
	})
}

// captureToken gives user a capture token for a.pcap, and returns its ID.
func (f contractFixture) captureToken(user string) string {
	return captureGrants.Mint("contract-"+user+".pcap", capability.Grant{
		User: user, Target: capability.Target{Exp: contractExp, File: "a.pcap"},
		Ops: viewOps, Expires: time.Now().Add(time.Hour),
	}).ID
}

// console starts a console of user's, and returns its pid.
func (f contractFixture) console(t *testing.T, user string) string {
	t.Helper()

	console, err := f.consoles.start(context.WithoutCancel(t.Context()), user, "")
	if err != nil {
		t.Fatalf("starting a console of %s: %v", user, err)
	}

	return strconv.Itoa(console.pid)
}

// serveContract serves newRouter's routes over testPublic as phenix ui does,
// with WebShark installed and the server options set changes. The options
// stay in effect until the test ends, as handlers read some per request.
func serveContract(t *testing.T, set func(*serverOptions)) *httptest.Server {
	t.Helper()

	original := o
	t.Cleanup(func() { o = original })

	o = newServerOptions()
	o.features = map[string]bool{"webshark": true, "vm-mount": true, "tunneler-download": true}
	o.websharkDir = t.TempDir()
	o.systemLog = contractSystemLog(t)

	if set != nil {
		set(&o)
	}

	public := testPublic()

	router, err := newRouter(http.FS(public), testBuilderRecords(t))
	if err != nil {
		t.Fatalf("newRouter() error = %v", err)
	}

	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	return server
}

// contractSystemLog writes a system log file of one entry, and returns the
// systemLog server option that names it.
func contractSystemLog(t *testing.T) func() string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "phenix.log")
	if err := os.WriteFile(path, []byte(`{"level":"INFO","msg":"contract"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return func() string { return path }
}

// contractRoute is one API route of the contract, as a request the fixture
// answers past RBAC.
type contractRoute struct {
	method string
	// path is the request's path and query; {job} stands for bob's job, and
	// {token} and {console} for a capture token and a console of the user's
	path string
	body string
	// header is the request's headers, as name and value pairs
	header []string
	// need is each permission the route needs, one policy per role; none
	// for a route that acts only on the user's own things
	need []rbac.Role
	// hidden is the status a role without need gets when the route answers
	// as if the thing did not exist, rather than 403
	hidden int
	// want is the statuses the route answers once past authentication and
	// RBAC; when empty, anything but 401, 403 and its hidden status, short of
	// a server error
	want []int
	// code is the code of an error body that is not its status's (see weberror.CodeFor)
	code weberror.Code
}

func (c contractRoute) String() string { return c.method + " " + c.path }

// url is the route's URL on server for the fixture, when user sends it.
func (c contractRoute) url(t *testing.T, server string, f contractFixture, user string) string {
	t.Helper()

	path := strings.ReplaceAll(c.path, "{job}", f.bobsJob.ID)

	if strings.Contains(path, "{token}") {
		path = strings.ReplaceAll(path, "{token}", f.captureToken(user))
	}

	if strings.Contains(path, "{console}") {
		path = strings.ReplaceAll(path, "{console}", f.console(t, user))
	}

	return server + path
}

// passed reports whether the route answered past authentication and RBAC
// with status.
func (c contractRoute) passed(status int) bool {
	if len(c.want) > 0 {
		return slices.Contains(c.want, status)
	}

	return status != http.StatusUnauthorized && status != http.StatusForbidden &&
		(c.hidden == 0 || status != c.hidden) && status < http.StatusInternalServerError
}

// denied is the status the route answers a role without need.
func (c contractRoute) denied() int {
	if c.hidden != 0 {
		return c.hidden
	}

	return http.StatusForbidden
}

// contractUploadHeader is the header of a request with the body of contractUpload.
func contractUploadHeader() []string {
	return []string{"Content-Type", "multipart/form-data; boundary=x"}
}

// contractUpload is a multipart body with one file of text, in the part named part.
func contractUpload(part, name string) string {
	return "--x\r\nContent-Disposition: form-data; name=\"" + part + "\"; filename=\"" + name + "\"\r\n\r\ntext\r\n--x--\r\n"
}

// contractRoutes are the API routes of the contract: the routes phenix ui
// gained on this branch, and those whose contract it changed.
//
//nolint:maintidx // the route table
func contractRoutes() []contractRoute {
	const (
		exp    = "/api/v1/experiments/" + contractExp
		vm     = exp + "/vms/" + contractVM
		files  = `{"paths":["a.log"]}`
		config = "/api/v1/configs/topology/" + contractTopo
	)

	var (
		filesGet    = testRole("experiments/files", "get", contractExp)
		netflowGet  = testRole("experiments/netflow", "get", contractExp)
		captures    = testRole("vms/captures", "list", contractExp+"/"+contractVM)
		trigger     = testRole("experiments/trigger", "create", contractExp)
		diskGet     = testRole("disks", "get", contractDisk)
		mount       = testRole("vms/mount", "get", contractExp+"/"+contractVM)
		one         = func(r rbac.Role) []rbac.Role { return []rbac.Role{r} }
		expCaptures = func(verb string) rbac.Role { return testRole("experiments/captures", verb, contractExp) }
		jobs        = func(verb string) []rbac.Role { return one(testRole("jobs", verb, contractExp)) }
		configs     = func(verb string) []rbac.Role { return one(testRole("configs", verb, "Topology/"+contractTopo)) }
		current     = []string{"If-Match", freshness.ETag(contractRevision), "Content-Type", mimeJSON}
		ok          = []int{http.StatusOK}
		created     = []int{http.StatusCreated}
		done        = []int{http.StatusNoContent}
		running     = []int{http.StatusConflict}
		recordings  = func(verb string) []rbac.Role {
			return one(testRole("vms/recordings", verb, contractExp+"/"+contractVM))
		}
		playback    = func(verb string) []rbac.Role { return one(testRole("vms/playback", verb, contractExp+"/"+contractVM)) }
		replay      = append(playback("create"), filesGet)
		unsupported = []int{http.StatusNotImplemented}
		none        = []int{http.StatusNotFound}
		vlansList   = testRole("vlans", "list")
		expPatch    = testRole("experiments", verbPatch, contractExp)
	)

	return []contractRoute{
		// jobs: another user's job is hidden without a jobs permission on
		// its experiment; GET /jobs lists only what the role may see
		{method: "GET", path: "/api/v1/jobs", want: ok},
		{method: "GET", path: "/api/v1/jobs/{job}", need: jobs("get"), hidden: http.StatusNotFound},
		{method: "POST", path: "/api/v1/jobs/{job}/cancel", need: jobs("update"), hidden: http.StatusNotFound},
		{method: "DELETE", path: "/api/v1/jobs/{job}", need: jobs("delete"), hidden: http.StatusNotFound},
		{method: "GET", path: "/api/v1/jobs/{job}/artifact", need: jobs("get"), hidden: http.StatusNotFound},
		{method: "HEAD", path: "/api/v1/jobs/{job}/artifact", need: jobs("get"), hidden: http.StatusNotFound},

		// captures and WebShark: a user lists and revokes only their own
		// capture tokens
		{method: "GET", path: exp + "/captureTokens", want: ok},
		{method: "POST", path: exp + "/captureTokens", body: `{"operations":["view"],"path":"a.pcap"}`, need: one(filesGet)},
		{method: "DELETE", path: exp + "/captureTokens/{token}", want: done},
		{method: "POST", path: exp + "/webshark", body: `{"path":"a.pcap"}`, need: one(filesGet)},
		{method: "GET", path: vm + "/captures/0/stream", need: []rbac.Role{captures, filesGet}},
		// experiment captures: the stream and WebShark also need the experiment's files
		{method: "GET", path: exp + "/captures", need: one(expCaptures("list")), want: ok},
		{method: "POST", path: exp + "/captures", body: `{"vlans":["EXP_1"]}`, need: one(expCaptures("create")), want: created},
		{method: "GET", path: exp + "/captures/" + contractRunningCapture, need: one(expCaptures("get")), want: ok},
		{method: "DELETE", path: exp + "/captures/" + contractRunningCapture, need: one(expCaptures("delete")), want: ok},
		{
			method: "GET", path: exp + "/captures/" + contractStoppedCapture + "/stream",
			need: []rbac.Role{expCaptures("get"), filesGet}, want: []int{http.StatusNotFound},
		},
		{
			method: "POST", path: exp + "/webshark", body: `{"capture":"` + contractStoppedCapture + `"}`,
			need: []rbac.Role{expCaptures("get"), filesGet}, want: ok,
		},
		// VLAN captures refuse a role that may change the captures of none of the experiment's VMs
		{
			method: "POST", path: exp + "/captureVlan", body: `{"vlan":"EXP_1"}`, want: ok,
			need: one(testRole("vms/captures", "create", contractExp+"/"+contractVM)),
		},
		{
			method: "POST", path: exp + "/stopCaptureVlan", body: `{"vlan":"EXP_1"}`, want: ok,
			need: one(testRole("vms/captures", "delete", contractExp+"/"+contractVM)),
		},

		// recorded netflow captures
		{method: "GET", path: exp + "/netflow/captures", need: one(netflowGet), want: ok},
		{method: "GET", path: exp + "/netflow/captures/" + contractNetflow + "?format=csv", need: one(netflowGet), want: ok},
		{method: "HEAD", path: exp + "/netflow/captures/" + contractNetflow, need: one(netflowGet), want: ok},

		// experiment files
		{method: "GET", path: exp + "/files", need: one(testRole("experiments/files", "list", contractExp)), want: ok},
		{method: "GET", path: exp + "/files/a.log?path=a.log", need: one(filesGet)},
		{method: "HEAD", path: exp + "/files/a.log?path=a.log", need: one(filesGet)},
		{method: "GET", path: exp + "/files/a.log/checksum?path=a.log", need: one(filesGet)},
		{method: "POST", path: exp + "/files/archive", body: files, need: one(filesGet)},
		{method: "POST", path: exp + "/files/download", body: files, need: one(filesGet)},
		{
			method: "POST", path: exp + "/files/delete", body: files,
			need: one(testRole("experiments/files", "delete", contractExp)),
		},
		{
			method: "DELETE", path: exp + "/files/a.log?path=a.log",
			need: one(testRole("experiments/files", "delete", contractExp)), want: done,
		},

		// SCORCH
		{
			method: "POST", path: exp + "/scorch/pipelines/0/cleanup",
			need: []rbac.Role{trigger, testRole("experiments", "get", contractExp)},
		},
		{method: "POST", path: exp + "/scorch/pipelines/0/clear", need: one(trigger)},

		// VMs: a bulk update refuses a role that may patch none of its VMs
		{
			method: "PATCH", path: exp + "/vms", body: `{"vms":[{"name":"test-vm","interface":{"index":0,"vlan":"EXP"}}]}`,
			need: one(testRole("vms", "patch", contractExp+"/"+contractVM)),
		},
		{
			method: "POST", path: exp + "/vms/actions", body: `{"action":"start","vms":["test-vm"]}`,
			need: one(testRole("vms/start", "update", contractExp+"/"+contractVM)),
		},
		// the contract's minimega has no running VM
		{
			method: "GET", path: vm + "/vnc", need: one(testRole("vms/vnc", "get", contractExp+"/"+contractVM)),
			want: []int{http.StatusConflict},
		},
		{method: "GET", path: vm + "/vnc/ws", need: one(testRole("vms/vnc", "get", contractExp+"/"+contractVM))},
		// recordings and replays: minimega 3.4.0 cannot pause a recording
		{method: "GET", path: exp + "/recordings", need: one(testRole("experiments/files", "list", contractExp)), want: ok},
		{
			method: "POST", path: exp + "/recordings", header: contractUploadHeader(), body: contractUpload("files", "a.kb"),
			need: one(testRole("experiments/files", "create", contractExp)), want: []int{http.StatusCreated, http.StatusConflict},
		},
		{method: "GET", path: vm + "/recordings", need: recordings("list"), want: ok},
		{method: "POST", path: vm + "/recordings", body: `{"types":["screen"]}`, need: recordings("create"), want: running},
		{method: "PATCH", path: vm + "/recordings", body: `{"paused":true}`, need: recordings("update"), want: unsupported},
		{method: "DELETE", path: vm + "/recordings", need: recordings("delete"), want: none},
		{method: "POST", path: vm + "/playback", body: `{"path":"recordings/a.kb"}`, need: replay, want: running},
		{method: "PATCH", path: vm + "/playback", body: `{"paused":true}`, need: playback("update"), want: none},
		{method: "DELETE", path: vm + "/playback", need: playback("delete"), want: none},
		{method: "POST", path: exp + "/vms/actions", body: `{"action":"record","vms":["test-vm"]}`, need: recordings("create")},
		{method: "POST", path: exp + "/vms/actions", body: `{"action":"pauseRecording","vms":["test-vm"]}`, need: recordings("update")},
		{method: "POST", path: exp + "/vms/actions", body: `{"action":"resumeRecording","vms":["test-vm"]}`, need: recordings("update")},
		{method: "POST", path: exp + "/vms/actions", body: `{"action":"stopRecording","vms":["test-vm"]}`, need: recordings("delete")},
		{
			method: "POST", path: exp + "/vms/actions", body: `{"action":"replay","vms":["test-vm"],"path":"recordings/a.kb"}`,
			need: replay,
		},
		{
			method: "POST", path: vm + "/screenshots", need: one(testRole("vms/screenshot", "create", contractExp+"/"+contractVM)),
			want: running,
		},
		// saved settings and link quality need vms patch on the VM
		{
			method: "POST", path: exp + "/vms/resetSettings", body: `{"vms":["test-vm"]}`,
			need: one(testRole("vms", "patch", contractExp+"/"+contractVM)), want: []int{http.StatusConflict},
		},
		{method: "GET", path: vm + "/qos", need: one(testRole("vms", "patch", contractExp+"/"+contractVM))},
		{
			method: "PUT", path: vm + "/interfaces/0/qos", body: `{"loss":"1"}`,
			need: one(testRole("vms", "patch", contractExp+"/"+contractVM)),
		},
		{method: "DELETE", path: vm + "/interfaces/0/qos", need: one(testRole("vms", "patch", contractExp+"/"+contractVM))},
		{method: "DELETE", path: vm + "/snapshots/before", need: one(testRole("vms/snapshots", "delete", contractExp+"/"+contractVM))},
		{method: "GET", path: "/api/v1/schedulers", need: one(testRole("experiments/schedule", "create")), want: ok},
		{method: "GET", path: vm + "/files/download?path=etc/hostname", need: one(mount), want: ok},
		{method: "HEAD", path: vm + "/files/download?path=etc/hostname", need: one(mount), want: ok},

		// disks
		{method: "GET", path: "/api/v1/disks/checksum?disk=" + contractDisk, need: one(diskGet)},
		{method: "GET", path: "/api/v1/disks/details?disk=" + contractDisk, need: one(testRole("disks", "list", contractDisk))},
		{method: "GET", path: "/api/v1/disks/download?disk=" + contractDisk, need: one(diskGet)},
		{method: "HEAD", path: "/api/v1/disks/download?disk=" + contractDisk, need: one(diskGet)},
		{
			method: "POST", path: "/api/v1/disks/clone/jobs?disk=" + contractDisk + "&new=copy",
			need: []rbac.Role{testRole("disks", "create", "copy.qcow2"), diskGet},
		},

		// consoles: a user reaches only their own
		{method: "GET", path: "/api/v1/console/{console}", need: one(testRole("miniconsole", "get")), want: ok},
		{method: "DELETE", path: "/api/v1/console/{console}", need: one(testRole("miniconsole", "post")), want: done},

		// a user app's input; the contract's minimega does not answer
		{
			method: "GET", path: exp + "/apps/input", want: []int{http.StatusBadGateway},
			need: []rbac.Role{
				testRole("experiments", "get", contractExp), testRole("vms", "list", contractExp+"/*"),
				testRole("configs", "get", "Experiment/"+contractExp),
			},
		},

		// a user scheduler's and a SCORCH component's input; the experiment has no scorch app
		{
			method: "GET", path: exp + "/schedule/input", want: []int{http.StatusBadGateway},
			need: []rbac.Role{
				testRole("experiments", "get", contractExp), testRole("configs", "get", "Experiment/"+contractExp),
				testRole("hosts", "list", "*"),
			},
		},
		{
			method: "GET", path: exp + "/scorch/components/probe/input", want: []int{http.StatusNotFound},
			need: []rbac.Role{
				testRole("experiments", "get", contractExp), testRole("configs", "get", "Experiment/"+contractExp),
			},
		},
		{
			method: "GET", path: exp + "/scorch/components/probe/input?runtime=true", want: []int{http.StatusNotFound},
			need: []rbac.Role{
				testRole("experiments", "get", contractExp), testRole("configs", "get", "Experiment/"+contractExp),
				testRole("vms", "list", contractExp+"/*"),
			},
		},

		// state of health
		{method: "GET", path: "/api/v1/soh", need: []rbac.Role{testRole("experiments", "list"), testRole("vms", "list")}},

		// the server's log files
		{method: "GET", path: "/api/v1/logs/files", need: one(testRole("logs", "get")), want: ok},
		{method: "GET", path: "/api/v1/logs/files/phenix", need: one(testRole("logs", "get")), want: ok},
		{method: "HEAD", path: "/api/v1/logs/files/phenix", need: one(testRole("logs", "get")), want: ok},

		// users: a token for another user also needs users/tokens create
		{
			method: "POST", path: "/api/v1/users/bob/tokens", body: `{"lifetime":"1h"}`, want: ok,
			need: []rbac.Role{testRole(resourceUsers, verbPatch, "bob"), testRole("users/tokens", "create", "bob")},
		},

		// roles: a change also needs what the role grants; bob has test-role
		{method: "GET", path: "/api/v1/roles/test-role?permissions=true", need: one(testRole("roles", "get", "test-role")), want: ok},
		{
			method: "POST", path: "/api/v1/roles", body: `{"name":"Contract Role","policies":[]}`,
			need: one(testRole("roles", "create")), want: []int{http.StatusCreated},
		},
		{
			method: "PATCH", path: "/api/v1/roles/test-role",
			body: `{"policies":[{"resources":["users"],"resourceNames":["bob"],"verbs":["get"]}]}`,
			need: []rbac.Role{testRole("roles", verbPatch, "test-role"), testRole(resourceUsers, verbGet, "bob")}, want: ok,
		},
		{method: "DELETE", path: "/api/v1/roles/test-role", need: one(testRole("roles", "delete", "test-role")), want: running},

		// VLANs: the cluster view filters rows by resource name; the blacklist
		// and unowned namespaces need "*"; pins and ranges need experiments patch
		{method: "GET", path: "/api/v1/vlans", need: one(vlansList), want: ok},
		{method: "GET", path: "/api/v1/vlans/100", need: one(testRole("vlans", "get")), want: ok},
		{method: "GET", path: "/api/v1/vlans/free?count=2", need: one(vlansList), want: ok},
		{
			method: "POST", path: "/api/v1/vlans/check", body: `{"experiment":"test-experiment","aliases":{"EXP_1":100}}`,
			need: one(vlansList), want: ok,
		},
		{method: "GET", path: "/api/v1/vlans/blacklist", need: one(testRole("vlans", "list", "*")), want: ok},
		{method: "PUT", path: "/api/v1/vlans/blacklist/100", need: one(testRole("vlans/blacklist", "create", "*")), want: done},
		// the fake minimega has no blacklist removal
		{
			method: "DELETE", path: "/api/v1/vlans/blacklist/100", need: one(testRole("vlans/blacklist", "delete", "*")),
			want: []int{http.StatusNotImplemented},
		},
		{
			method: "DELETE", path: "/api/v1/vlans/allocations/old-demo",
			need: one(testRole("vlans/allocations", "delete", "*")), want: []int{http.StatusNotFound},
		},
		{method: "GET", path: exp + "/vlans", need: one(testRole("vlans", "get", contractExp)), want: ok},
		// test-experiment runs, so only pin-live changes it
		{method: "PUT", path: exp + "/vlans/aliases/EXP_1", body: `{"id":105}`, need: one(expPatch), want: running},
		{method: "DELETE", path: exp + "/vlans/aliases/EXP_1", need: one(expPatch), want: running},
		{method: "PUT", path: exp + "/vlans/range", body: `{"min":100,"max":199}`, need: one(expPatch), want: running},
		{method: "DELETE", path: exp + "/vlans/range", need: one(expPatch), want: running},
		{method: "POST", path: exp + "/vlans/pin-live", need: one(expPatch), want: ok},

		// configs, read and written at a revision
		{
			method: "GET", path: "/api/v1/configs/experiment/" + contractExp,
			need: one(testRole("configs", "get", "Experiment/"+contractExp)),
		},
		{method: "GET", path: config, need: configs("get"), want: ok},
		{
			method: "PUT", path: config, body: revisionTestTopology, header: current,
			need: configs("update"), want: done,
		},
		{method: "DELETE", path: config, header: current, need: configs("delete"), want: done},

		// the VM names phenix launches for a topology
		{
			method: "GET", path: "/api/v1/topologies/" + contractTopo + "/launchable-vm-names",
			need: one(testRole("topologies", "get", contractTopo)), want: ok,
		},
		// the layer-2 network segments of a topology
		{
			method: "GET", path: "/api/v1/topologies/" + contractTopo + "/network-segments",
			need: one(testRole("topologies", "get", contractTopo)), want: ok,
		},

		// every config of a kind, every experiment, permissions, minimega commands and runtime settings
		{method: "POST", path: "/api/v1/configs/delete", body: `{"kind":"topology"}`, need: configs("delete"), want: ok},
		{
			method: "POST", path: "/api/v1/experiments/all/start",
			need: one(testRole("experiments/start", "update", contractExp)), want: []int{http.StatusAccepted},
		},
		// a force that is not a boolean and a dry run are refused past RBAC, so nothing stops or restarts
		{
			method: "POST", path: "/api/v1/experiments/all/stop?force=maybe",
			need: one(testRole("experiments/stop", "update", contractExp)),
		},
		{
			method: "POST", path: "/api/v1/experiments/all/restart", body: `{"dryRun":true}`,
			need: []rbac.Role{
				testRole("experiments/stop", "update", contractExp), testRole("experiments/start", "update", contractExp),
			},
		},
		// a restart needs both lifecycle permissions; a dry run is refused past RBAC, so nothing restarts
		{
			method: "POST", path: exp + "/restart", body: `{"dryRun":true}`,
			need: []rbac.Role{
				testRole("experiments/stop", "update", contractExp), testRole("experiments/start", "update", contractExp),
			},
			want: []int{http.StatusBadRequest},
		},
		{
			method: "POST", path: "/api/v1/experiments/all/trigger?apps=nosuch",
			need: one(trigger), want: []int{http.StatusAccepted},
		},
		{method: "GET", path: "/api/v1/permissions", need: one(testRole("roles", "list")), want: ok},
		{
			method: "POST", path: "/api/v1/minimega/commands", body: `{"command":"version"}`,
			need: one(testRole("minimega/commands", "create")), want: []int{http.StatusOK, http.StatusBadGateway},
		},
		{method: "GET", path: "/api/v1/runtimeSettings", need: one(testRole("runtimeSettings", "read")), want: ok},
		{
			method: "GET", path: "/api/v1/runtimeSettings/log.level",
			need: one(testRole("runtimeSettings", "read")), want: []int{http.StatusNotFound},
		},
		{
			method: "PUT", path: "/api/v1/runtimeSettings/log.level", body: `{"value":"debug"}`,
			need: one(testRole("runtimeSettings", "update")), want: running,
		},
		{
			method: "DELETE", path: "/api/v1/runtimeSettings/log.level",
			need: one(testRole("runtimeSettings", "update")), want: running,
		},

		// the experiment of a workflow branch; no experiment is mapped to main,
		// so the delete needs no permission for one
		{
			method: "DELETE", path: "/api/v1/workflow/apply/main?dryRun=true",
			need: one(testRole("workflow", "delete")), want: ok,
		},

		// web UI settings; a negative log file limit is refused before any change
		{
			method: "POST", path: "/api/v1/settings", body: `{"logging_settings":{"max_file_size":-1}}`,
			need: one(testRole("settings", "update")), want: []int{http.StatusBadRequest},
		},
	}
}

// signedJWT is a session JWT for user, signed with key, that expires at exp.
func signedJWT(t *testing.T, user, key string, exp time.Time) string {
	t.Helper()

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		jwtClaimSub: user,
		jwtClaimExp: exp.Unix(),
	}).SignedString([]byte(key))
	if err != nil {
		t.Fatal(err)
	}

	return signed
}

// heldJWT returns a proxy JWT of user that expires at exp, which user holds.
func heldJWT(t *testing.T, user string, exp time.Time) string {
	t.Helper()

	token := signedJWT(t, user, "proxy key", exp)

	u, err := rbac.GetUser(user)
	if err != nil {
		t.Fatalf("rbac.GetUser(%s) error = %v", user, err)
	}

	if err := u.AddToken(token, "proxied"); err != nil {
		t.Fatalf("AddToken(a JWT of %s) error = %v", user, err)
	}

	return token
}

// Each route needs a held session: no token is 403, an untrusted one 401, and a --proxy-auth-header proxy must name the
// token's user; proxy-jwt needs an unexpired token in the header naming a user who holds it; with auth off, every request
// passes.
func TestContractAuth(t *testing.T) {
	bearer := func(token string) []string { return []string{"X-Phenix-Auth-Token", "Bearer " + token} }

	type request struct {
		// the server's --jwt-signing-key, testJWTKey when empty, and whether
		// it takes the user from X-Remote-User
		key   string
		proxy bool
		send  func(t *testing.T, route contractRoute, url, session string) *http.Response
		// the status it is refused with, or 0 when it passes
		refuse int
	}

	session := func(_ *testing.T, session string) []string { return bearer(session) }

	header := func(h func(t *testing.T, session string) []string) func(*testing.T, contractRoute, string, string) *http.Response {
		return func(t *testing.T, route contractRoute, url, session string) *http.Response {
			t.Helper()

			return do(t, route.method, url, route.body, append(slices.Clone(route.header), h(t, session)...)...)
		}
	}

	parameter := func(t *testing.T, route contractRoute, url, session string) *http.Response {
		t.Helper()

		sep := "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}

		return do(t, route.method, url+sep+"token="+session, route.body, route.header...)
	}

	none := header(func(*testing.T, string) []string { return nil })

	unknownUser := header(func(t *testing.T, _ string) []string {
		t.Helper()

		return bearer(signedJWT(t, "mallory", testJWTKey, time.Now().Add(time.Hour)))
	})

	requests := map[string]request{
		"no token": {send: none, refuse: http.StatusForbidden},
		"malformed token": {send: header(func(*testing.T, string) []string {
			return bearer("not.a.jwt")
		}), refuse: http.StatusUnauthorized},
		"not a bearer token": {send: header(func(_ *testing.T, session string) []string {
			return []string{"X-Phenix-Auth-Token", session}
		}), refuse: http.StatusUnauthorized},
		"token of another key": {send: header(func(t *testing.T, _ string) []string {
			t.Helper()

			return bearer(signedJWT(t, "alice", "another-key", time.Now().Add(time.Hour)))
		}), refuse: http.StatusUnauthorized},
		"expired token": {send: header(func(t *testing.T, _ string) []string {
			t.Helper()

			return bearer(signedJWT(t, "alice", testJWTKey, time.Now().Add(-time.Minute)))
		}), refuse: http.StatusUnauthorized},
		"signed-out token": {send: header(func(t *testing.T, _ string) []string {
			t.Helper()

			return bearer(signedJWT(t, "alice", testJWTKey, time.Now().Add(2*time.Hour)))
		}), refuse: http.StatusUnauthorized},
		"unknown user": {send: unknownUser, refuse: http.StatusUnauthorized},
		"another proxy user": {proxy: true, send: header(func(_ *testing.T, session string) []string {
			return append(bearer(session), "X-Remote-User", "bob")
		}), refuse: http.StatusUnauthorized},
		"no proxy user":   {proxy: true, send: header(session), refuse: http.StatusUnauthorized},
		"token header":    {send: header(session)},
		"token parameter": {send: parameter},
		"the token's proxy user": {proxy: true, send: header(func(_ *testing.T, session string) []string {
			return append(bearer(session), "X-Remote-User", "alice")
		})},
		"proxy-jwt without token":   {key: "proxy-jwt", send: none, refuse: http.StatusBadRequest},
		"proxy-jwt token parameter": {key: "proxy-jwt", send: parameter, refuse: http.StatusBadRequest},
		"proxy-jwt malformed token": {
			key:    "proxy-jwt",
			send:   header(func(*testing.T, string) []string { return bearer("x") }),
			refuse: http.StatusBadRequest,
		},
		"proxy-jwt unknown user": {key: "proxy-jwt", send: unknownUser, refuse: http.StatusUnauthorized},
		"proxy-jwt expired token": {key: "proxy-jwt", send: header(func(t *testing.T, _ string) []string {
			t.Helper()

			return bearer(heldJWT(t, "alice", time.Now().Add(-time.Minute)))
		}), refuse: http.StatusUnauthorized},
		"proxy-jwt token header":       {key: "proxy-jwt", send: header(session)},
		"authentication off, no token": {key: "off", send: none},
	}

	for _, route := range contractRoutes() {
		t.Run(route.String(), func(t *testing.T) {
			for name, req := range requests {
				t.Run(name, func(t *testing.T) {
					f := useContractFixture(t)
					session := useTestUser(t, combinedRole(route.need...))

					key, user := testJWTKey, "alice"

					switch req.key {
					case "off":
						key, user = "", "global-admin"
						useGlobalAdmin(t)
					case "proxy-jwt":
						key = req.key
					}

					server := serveContract(t, func(o *serverOptions) {
						o.jwtKey = key
						if req.proxy {
							o.proxyAuthHeader = "X-Remote-User"
						}
					}).URL

					resp := req.send(t, route, route.url(t, server, f, user), session)

					switch {
					case req.refuse == 0:
						if !route.passed(resp.StatusCode) {
							t.Errorf("%s with %s = %d, want it past auth and RBAC: %s", route, name, resp.StatusCode, readBody(t, resp))
						}
					case resp.StatusCode != req.refuse:
						t.Errorf("%s with %s = %d, want %d", route, name, resp.StatusCode, req.refuse)
					default:
						wantErrorBody(t, route, resp)
					}
				})
			}
		})
	}
}

// Each route refuses a role missing any needed permission, or holding one only for another experiment, VM, disk or config,
// with 403 (or its hidden status) and its error body, and lets exactly those permissions past RBAC with a sequence number.
func TestContractRBAC(t *testing.T) {
	for _, route := range contractRoutes() {
		if len(route.need) == 0 {
			continue
		}

		t.Run(route.String(), func(t *testing.T) {
			denied := otherNames(route.need)

			for i := range route.need {
				rest := make([]rbac.Role, 0, len(route.need)-1)
				rest = append(rest, route.need[:i]...)
				rest = append(rest, route.need[i+1:]...)

				denied["without "+route.need[i].Spec.Policies[0].Resources[0]] = combinedRole(rest...)
			}

			for name, role := range denied {
				t.Run(name, func(t *testing.T) {
					f := useContractFixture(t)
					server := serveContractAs(t, role, nil).URL

					url := route.url(t, server, f, "alice")

					resp := do(t, route.method, url, route.body, route.header...)
					if resp.StatusCode != route.denied() {
						t.Fatalf("%s %s = %d, want %d", route, name, resp.StatusCode, route.denied())
					}

					wantDocumentedBody(t, route.method, strings.TrimPrefix(url, server), resp)
					wantErrorBody(t, route, resp)
				})
			}

			t.Run("with exactly what it needs", func(t *testing.T) {
				f := useContractFixture(t)
				server := serveContractAs(t, combinedRole(route.need...), nil).URL

				url := route.url(t, server, f, "alice")

				resp := do(t, route.method, url, route.body, route.header...)
				if !route.passed(resp.StatusCode) {
					t.Errorf("%s with exactly what it needs = %d, want it past RBAC: %s", route, resp.StatusCode, readBody(t, resp))
				}

				wantDocumentedBody(t, route.method, strings.TrimPrefix(url, server), resp)

				// ordered against websocket messages, as every API route's
				if resp.Header.Get("X-Phenix-Seq") == "" {
					t.Errorf("%s with exactly what it needs: X-Phenix-Seq is missing", route)
				}
			})
		})
	}
}

// otherNames returns, for each role naming the fixture's things, the roles with its names changed to another experiment,
// disk or config, and, if it names test-vm, to another VM of the experiment; keyed by that role's resource and the change.
func otherNames(roles []rbac.Role) map[string]rbac.Role {
	changes := map[string]*strings.Replacer{
		"another experiment, disk or config": strings.NewReplacer(
			contractExp, contractOther, contractDisk, "other-disk.qc2", "copy.qcow2", "other.qcow2",
			"/"+contractTopo, "/other-topology",
		),
		"another VM": strings.NewReplacer(contractVM, "other-vm"),
	}

	other := map[string]rbac.Role{}

	for i, role := range roles {
		for change, replacer := range changes {
			renamed, ok := renameRole(role, replacer)
			if !ok {
				continue
			}

			all := slices.Clone(roles)
			all[i] = renamed

			other[role.Spec.Policies[0].Resources[0]+" for "+change] = combinedRole(all...)
		}
	}

	return other
}

// renameRole returns role with its policies' resource names changed by
// replacer, and whether any changed.
func renameRole(role rbac.Role, replacer *strings.Replacer) (rbac.Role, bool) {
	var (
		spec    = &v1.RoleSpec{}
		changed bool
	)

	for _, p := range role.Spec.Policies {
		copied := *p
		copied.ResourceNames = nil

		for _, name := range p.ResourceNames {
			renamed := replacer.Replace(name)
			changed = changed || renamed != name
			copied.ResourceNames = append(copied.ResourceNames, renamed)
		}

		spec.Policies = append(spec.Policies, &copied)
	}

	return rbac.Role{Spec: spec}, changed
}

// wantErrorBody fails the test unless resp has the JSON Error body, with a
// message and its status's code, or route's code.
func wantErrorBody(t *testing.T, route contractRoute, resp *http.Response) {
	t.Helper()

	if got := resp.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("%s error: Content-Type = %q, want application/json", route, got)
	}

	if route.method == http.MethodHead {
		return
	}

	var body struct {
		Message string        `json:"message"`
		Code    weberror.Code `json:"code"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Errorf("%s error body is not JSON: %v", route, err)

		return
	}

	if body.Message == "" {
		t.Errorf("%s error body message = %q, want one", route, body.Message)
	}

	want := weberror.CodeFor(resp.StatusCode)
	if route.code != "" {
		want = route.code
	}

	if body.Code != want {
		t.Errorf("%s error body code = %q, want %q", route, body.Code, want)
	}
}

// GET /jobs lists another user's job only for a role that may list the jobs
// of its experiment.
func TestContractJobListing(t *testing.T) {
	for name, tc := range map[string]struct {
		role rbac.Role
		want bool
	}{
		"jobs list":                     {testRole("jobs", "list", contractExp), true},
		"jobs list on other experiment": {testRole("jobs", "list", contractOther), false},
		"jobs get":                      {testRole("jobs", "get", contractExp), false},
	} {
		t.Run(name, func(t *testing.T) {
			f := useContractFixture(t)
			server := serveContractAs(t, tc.role, nil).URL

			resp := do(t, http.MethodGet, server+"/api/v1/jobs", "")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/v1/jobs = %d, want %d", resp.StatusCode, http.StatusOK)
			}

			var body struct {
				Jobs []job.Job `json:"jobs"`
			}

			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decoding GET /api/v1/jobs: %v", err)
			}

			ids := make([]string, 0, len(body.Jobs))
			for _, j := range body.Jobs {
				ids = append(ids, j.ID)
			}

			var want []string
			if tc.want {
				want = []string{f.bobsJob.ID}
			}

			if diff := cmp.Diff(want, ids, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("GET /api/v1/jobs job IDs mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// useGlobalAdmin stores the global-admin role every request has with auth off and over the Unix socket;
// the server keeps that role for 30 seconds across tests, so every test stores this one.
func useGlobalAdmin(t *testing.T) {
	t.Helper()

	useTestStore(t, store.Config{
		Version:  "phenix.sandia.gov/v1",
		Kind:     "Role",
		Metadata: store.ConfigMetadata{Name: "global-admin"},
		Spec:     map[string]any{"roleName": "Global Admin", "policies": rolePolicies(adminRole())},
	})
}

// contractErrorCase is a request TestContractErrors makes and the status it wants.
type contractErrorCase struct {
	method, path, body string
	header             []string
	// prepare returns the path to request when it depends on the fixture
	prepare func(t *testing.T, f contractFixture) string
	want    int
	// code is the error body's code when it is not the status's
	code weberror.Code
}

const (
	contractExpPath    = "/api/v1/experiments/" + contractExp
	contractConfigPath = "/api/v1/configs/topology/" + contractTopo

	// contractRolePolicies is a PATCH /roles/{name} body that an admin may send.
	contractRolePolicies = `{"policies":[{"resources":["users"],"verbs":["get"]}]}`
)

// jobAndCaptureErrorCases are TestContractErrors' job, capture and WebShark cases.
func jobAndCaptureErrorCases() map[string]contractErrorCase {
	const exp = contractExpPath

	// a job of alice's that runs until the test ends
	running := func(t *testing.T, f contractFixture) string {
		t.Helper()

		release := make(chan struct{})
		t.Cleanup(func() { close(release) })

		return "/api/v1/jobs/" + startTestJob(t, f.jobs, "alice", contractExp, release, "").ID
	}

	bobs := func(suffix string) func(*testing.T, contractFixture) string {
		return func(_ *testing.T, f contractFixture) string { return "/api/v1/jobs/" + f.bobsJob.ID + suffix }
	}

	return map[string]contractErrorCase{
		"unknown job":             {method: "GET", path: "/api/v1/jobs/none", want: http.StatusNotFound},
		"cancel unknown job":      {method: "POST", path: "/api/v1/jobs/none/cancel", want: http.StatusNotFound},
		"dismiss unknown job":     {method: "DELETE", path: "/api/v1/jobs/none", want: http.StatusNotFound},
		"artifact of unknown job": {method: "GET", path: "/api/v1/jobs/none/artifact", want: http.StatusNotFound},
		"cancel finished job":     {method: "POST", prepare: bobs("/cancel"), want: http.StatusConflict},
		"dismiss running job":     {method: "DELETE", prepare: running, want: http.StatusConflict},
		"artifact range past its end": {
			method: "GET", prepare: bobs("/artifact"), header: []string{"Range", "bytes=10-"},
			want: http.StatusRequestedRangeNotSatisfiable,
		},
		"artifact of job without one": {
			method: "GET", want: http.StatusNotFound,
			prepare: func(t *testing.T, f contractFixture) string {
				t.Helper()

				return "/api/v1/jobs/" + waitJob(t, f.jobs, startTestJob(t, f.jobs, "alice", "", nil, "").ID).ID + "/artifact"
			},
		},
		"capture token of malformed body": {method: "POST", path: exp + "/captureTokens", body: "{", want: http.StatusBadRequest},
		"VLAN capture without a VLAN":     {method: "POST", path: exp + "/captureVlan", body: `{}`, want: http.StatusBadRequest},
		"VLAN capture stop without a VLAN": {
			method: "POST", path: exp + "/stopCaptureVlan", body: `{"vms":["test-vm"]}`, want: http.StatusBadRequest,
		},
		"VLAN capture of unknown experiment": {
			method: "POST", path: "/api/v1/experiments/" + contractOther + "/captureVlan", body: `{"vlan":"EXP_1"}`,
			want: http.StatusNotFound,
		},
		"capture token of unknown operation": {
			method: "POST", path: exp + "/captureTokens", body: `{"operations":["fly"],"path":"a.pcap"}`,
			want: http.StatusBadRequest,
		},
		"stream token of saved capture": {
			method: "POST", path: exp + "/captureTokens", body: `{"operations":["stream"],"path":"a.pcap"}`,
			want: http.StatusBadRequest,
		},
		"revoke unknown capture token": {method: "DELETE", path: exp + "/captureTokens/none", want: http.StatusNotFound},
		"revoke another user's capture token": {
			method: "DELETE", want: http.StatusNotFound,
			prepare: func(_ *testing.T, f contractFixture) string { return exp + "/captureTokens/" + f.captureToken("bob") },
		},
		"WebShark without capture": {method: "POST", path: exp + "/webshark", body: "{}", want: http.StatusBadRequest},
		"WebShark of non-capture":  {method: "POST", path: exp + "/webshark", body: `{"path":"a.log"}`, want: http.StatusBadRequest},
		"WebShark of missing capture": {
			method: "POST", path: exp + "/webshark", body: `{"path":"none.pcap"}`, want: http.StatusNotFound,
		},
		"stream of VM without capture": {
			method: "GET", path: exp + "/vms/" + contractVM + "/captures/0/stream", want: http.StatusNotFound,
		},
		"method a job takes not": {method: "PUT", prepare: bobs(""), want: http.StatusMethodNotAllowed},
	}
}

// fileAndVMErrorCases are TestContractErrors' file, disk, VM and console cases.
func fileAndVMErrorCases() map[string]contractErrorCase {
	const exp = contractExpPath

	bobsConsole := func(t *testing.T, f contractFixture) string {
		t.Helper()

		return "/api/v1/console/" + f.console(t, "bob")
	}

	// an image backed by the contract disk, so that a delete of that disk is refused
	diskInUse := func(t *testing.T, _ contractFixture) string {
		t.Helper()

		child := mm.GetMMFullPath("child.qc2")
		writeDisks(t, child)
		backedBy(t, child, contractDisk)

		return "/api/v1/disks?disk=" + contractDisk
	}

	return map[string]contractErrorCase{
		"delete disk in use": {
			method: "DELETE", prepare: diskInUse, want: http.StatusConflict, code: weberror.CodeDiskInUse,
		},
		"delete disk with a force not a boolean": {
			method: "DELETE", path: "/api/v1/disks?disk=" + contractDisk + "&force=maybe", want: http.StatusBadRequest,
		},
		"checksum of missing file": {
			method: "GET", path: exp + "/files/none.log/checksum?path=none.log", want: http.StatusNotFound,
		},
		"archive of no files": {method: "POST", path: exp + "/files/archive", body: "{}", want: http.StatusBadRequest},
		"archive of missing file": {
			method: "POST",
			path:   exp + "/files/archive",
			body:   `{"paths":["none.log"]}`,
			want:   http.StatusNotFound,
		},
		"stop with a force that is not a boolean": {
			method: "POST", path: exp + "/stop?force=maybe", want: http.StatusBadRequest,
		},
		"start with an unknown option": {
			method: "POST", path: exp + "/start", body: `{"dry_run":true}`, want: http.StatusBadRequest,
		},
		"start with a VLAN range highest first": {
			method: "POST", path: exp + "/start", body: `{"vlanMin":300,"vlanMax":200}`, want: http.StatusBadRequest,
		},
		"restart with a dry run": {
			method: "POST", path: exp + "/restart", body: `{"dryRun":true}`, want: http.StatusBadRequest,
		},
		"restart with an unknown option": {
			method: "POST", path: exp + "/restart", body: `{"dry_run":true}`, want: http.StatusBadRequest,
		},
		"restart of all with a dry run": {
			method: "POST", path: "/api/v1/experiments/all/restart", body: `{"dryRun":true}`, want: http.StatusBadRequest,
		},
		"stop of all with a force that is not a boolean": {
			method: "POST", path: "/api/v1/experiments/all/stop?force=maybe", want: http.StatusBadRequest,
		},
		"restart of missing experiment": {
			method: "POST", path: "/api/v1/experiments/" + contractOther + "/restart", want: http.StatusNotFound,
		},
		"start all with a dry run and scheduled runs": {
			method: "POST", path: "/api/v1/experiments/all/start", body: `{"dryRun":true,"honorRunPeriodically":true}`,
			want: http.StatusBadRequest,
		},
		"VM action unknown": {
			method: "POST", path: exp + "/vms/actions", body: `{"action":"fly","vms":["test-vm"]}`, want: http.StatusBadRequest,
		},
		"VM action of no VMs": {
			method: "POST", path: exp + "/vms/actions", body: `{"action":"start","vms":[]}`, want: http.StatusBadRequest,
		},
		"screenshot with a base64 that is not a boolean": {
			method: "GET", path: exp + "/vms/" + contractVM + "/screenshot.png?base64=maybe", want: http.StatusBadRequest,
		},
		"screenshot saved of a VM the topology does not have": {
			method: "POST", path: exp + "/vms/missing-vm/screenshots", want: http.StatusNotFound,
		},
		"screenshot saved of a VM that is not running": {
			method: "POST", path: exp + "/vms/" + contractVM + "/screenshots", want: http.StatusConflict,
		},
		"VNC session with a probe that is not a boolean": {
			method: "GET", path: exp + "/vms/" + contractVM + "/vnc?probe=maybe", want: http.StatusBadRequest,
		},
		"VNC session of a VM the topology does not have": {
			method: "GET", path: exp + "/vms/missing-vm/vnc", want: http.StatusNotFound,
		},
		"VNC session of a VM that is not running": {
			method: "GET", path: exp + "/vms/" + contractVM + "/vnc", want: http.StatusConflict,
		},
		"netflow that is not running": {method: "GET", path: exp + "/netflow", want: http.StatusNotFound},
		"netflow captures of unknown experiment": {
			method: "GET", path: "/api/v1/experiments/" + contractOther + "/netflow/captures", want: http.StatusNotFound,
		},
		"netflow capture in unknown format": {
			method: "GET", path: exp + "/netflow/captures/" + contractNetflow + "?format=pcap", want: http.StatusBadRequest,
		},
		"netflow capture with invalid id": {
			method: "GET", path: exp + "/netflow/captures/latest", want: http.StatusBadRequest,
		},
		"netflow capture that is missing": {
			method: "GET", path: exp + "/netflow/captures/20200101T000000.000Z?format=jsonl", want: http.StatusNotFound,
		},
		"checksum of missing disk": {method: "GET", path: "/api/v1/disks/checksum?disk=none.qc2", want: http.StatusNotFound},
		"checksum of disk outside": {method: "GET", path: "/api/v1/disks/checksum?disk=../none.qc2", want: http.StatusBadRequest},
		"details of missing disk":  {method: "GET", path: "/api/v1/disks/details?disk=none.qc2", want: http.StatusNotFound},
		"details of disk outside":  {method: "GET", path: "/api/v1/disks/details?disk=../none.qc2", want: http.StatusBadRequest},
		"details of no disk":       {method: "GET", path: "/api/v1/disks/details?disk=", want: http.StatusBadRequest},
		"clone onto existing disk": {
			method: "POST", path: "/api/v1/disks/clone/jobs?disk=" + contractDisk + "&new=" + contractDisk,
			want: http.StatusConflict,
		},
		"clone to another image extension": {
			method: "POST", path: "/api/v1/disks/clone/jobs?disk=" + contractDisk + "&new=copy.iso",
			want: http.StatusBadRequest,
		},
		"unknown console":            {method: "GET", path: "/api/v1/console/1", want: http.StatusNotFound},
		"another user's console":     {method: "GET", prepare: bobsConsole, want: http.StatusNotFound},
		"end another user's console": {method: "DELETE", prepare: bobsConsole, want: http.StatusNotFound},
		"delete missing file": {
			method: "DELETE", path: exp + "/files/none.log?path=none.log", want: http.StatusNotFound,
		},
		"mount download of missing file": {
			method: "GET", path: exp + "/vms/" + contractVM + "/files/download?path=etc/none", want: http.StatusNotFound,
		},
		"mount download of directory": {
			method: "GET", path: exp + "/vms/" + contractVM + "/files/download?path=etc", want: http.StatusBadRequest,
		},
		"change disc to a path minimega cannot use": {
			method: "POST", path: exp + "/vms/" + contractVM + "/cdrom?isoPath=a%20b.iso", want: http.StatusBadRequest,
		},
		"change disc to no path": {
			method: "POST", path: exp + "/vms/" + contractVM + "/cdrom", want: http.StatusBadRequest,
		},
	}
}

// configAndRouteErrorCases are TestContractErrors' config, SCORCH, user and routing cases.
func configAndRouteErrorCases() map[string]contractErrorCase {
	const (
		exp    = contractExpPath
		config = contractConfigPath
	)

	var (
		current = freshness.ETag(contractRevision)
		stale   = freshness.ETag(contractRevision - 1)
	)

	return map[string]contractErrorCase{
		"configs delete without a kind": {method: "POST", path: "/api/v1/configs/delete", body: `{}`, want: http.StatusBadRequest},
		"configs delete of an unknown kind": {
			method: "POST", path: "/api/v1/configs/delete", body: `{"kind":"vm"}`, want: http.StatusBadRequest,
		},
		"trigger of every experiment without apps": {
			method: "POST", path: "/api/v1/experiments/all/trigger", want: http.StatusBadRequest,
		},
		"minimega command without a command": {
			method: "POST", path: "/api/v1/minimega/commands", body: `{}`, want: http.StatusBadRequest,
		},
		"runtime setting of a bad key": {method: "GET", path: "/api/v1/runtimeSettings/a..b", want: http.StatusBadRequest},
		"unknown runtime setting":      {method: "GET", path: "/api/v1/runtimeSettings/no.such", want: http.StatusNotFound},
		"runtime setting of a list": {
			method: "PUT", path: "/api/v1/runtimeSettings/log.level", body: `{"value":["a"]}`, want: http.StatusBadRequest,
		},
		"settings with a negative log file limit": {
			method: "POST", path: "/api/v1/settings",
			body: `{"password_settings":{"min_length":8},"logging_settings":{"max_file_size":-1}}`, want: http.StatusBadRequest,
		},
		"settings with a log file limit and no config file": {
			method: "POST", path: "/api/v1/settings",
			body: `{"password_settings":{"min_length":8},"logging_settings":{"max_file_size":50}}`, want: http.StatusConflict,
		},
		"unknown config": {method: "GET", path: "/api/v1/configs/topology/none", want: http.StatusNotFound},
		"launchable VM names of unknown topology": {
			method: "GET", path: "/api/v1/topologies/none/launchable-vm-names", want: http.StatusNotFound,
		},
		"network segments of unknown topology": {
			method: "GET", path: "/api/v1/topologies/none/network-segments", want: http.StatusNotFound,
		},
		"unknown log file": {method: "GET", path: "/api/v1/logs/files/none", want: http.StatusNotFound},
		"unknown role":     {method: "GET", path: "/api/v1/roles/none", want: http.StatusNotFound},
		"role with a bad permissions value": {
			method: "GET", path: "/api/v1/roles/test-role?permissions=yes", want: http.StatusBadRequest,
		},
		"role of malformed body": {method: "POST", path: "/api/v1/roles", body: `{`, want: http.StatusBadRequest},
		"role of a body over 1 MiB": {
			method: "POST", path: "/api/v1/roles", body: `{"name":"` + strings.Repeat("a", maxRoleBody) + `"}`,
			want: http.StatusRequestEntityTooLarge,
		},
		"role that changes roles": {
			method: "POST", path: "/api/v1/roles", body: `{"name":"x","policies":[{"resources":["roles"],"verbs":["*"]}]}`,
			want: http.StatusBadRequest,
		},
		"role with a taken name": {
			method: "POST",
			path:   "/api/v1/roles",
			body:   `{"name":"test-role","policies":[]}`,
			want:   http.StatusConflict,
		},
		"update of unknown role": {
			method: "PATCH",
			path:   "/api/v1/roles/none",
			body:   contractRolePolicies,
			want:   http.StatusNotFound,
		},
		"update of role without policies": {method: "PATCH", path: "/api/v1/roles/test-role", body: `{}`, want: http.StatusBadRequest},
		"update of built-in role": {
			method: "PATCH", body: contractRolePolicies, want: http.StatusConflict,
			prepare: func(t *testing.T, _ contractFixture) string {
				t.Helper()

				useGlobalAdmin(t)

				return "/api/v1/roles/global-admin"
			},
		},
		"delete of unknown role":         {method: "DELETE", path: "/api/v1/roles/none", want: http.StatusNotFound},
		"delete of role that a user has": {method: "DELETE", path: "/api/v1/roles/test-role", want: http.StatusConflict},
		"delete of built-in role": {
			method: "DELETE", want: http.StatusConflict,
			prepare: func(t *testing.T, _ contractFixture) string {
				t.Helper()

				useGlobalAdmin(t)

				return "/api/v1/roles/global-admin"
			},
		},
		"unconfigured minimega log file": {
			method: "GET", path: "/api/v1/logs/files/minimega", want: http.StatusNotFound,
		},
		"current config": {method: "GET", path: config, header: []string{"If-None-Match", current}, want: http.StatusNotModified},
		"update of stale config": {
			method: "PUT", path: config, body: revisionTestTopology, want: http.StatusPreconditionFailed,
			header: []string{"If-Match", stale, "Content-Type", mimeJSON},
		},
		"update of malformed revision": {
			method: "PUT", path: config, body: revisionTestTopology, want: http.StatusBadRequest,
			header: []string{"If-Match", "r5", "Content-Type", mimeJSON},
		},
		"update of missing config at a revision": {
			method: "PUT", path: "/api/v1/configs/topology/none", body: revisionTestTopology,
			want: http.StatusPreconditionFailed, header: []string{"If-Match", current, "Content-Type", mimeJSON},
		},
		"update of missing config": {
			method: "PUT", path: "/api/v1/configs/topology/none", body: revisionTestTopology,
			want: http.StatusNotFound, header: []string{"Content-Type", mimeJSON},
		},
		"delete of missing config": {method: "DELETE", path: "/api/v1/configs/topology/none", want: http.StatusNotFound},
		"delete of stale config": {
			method: "DELETE", path: config, header: []string{"If-Match", stale}, want: http.StatusPreconditionFailed,
		},
		"clear run that is not a number": {
			method: "POST", path: exp + "/scorch/pipelines/x/clear", want: http.StatusBadRequest,
		},
		"clear run the experiment lacks": {
			method: "POST", path: exp + "/scorch/pipelines/0/clear", want: http.StatusNotFound,
		},
		"clean up run the experiment lacks": {
			method: "POST", path: exp + "/scorch/pipelines/0/cleanup", want: http.StatusNotFound,
		},
		"component input of an experiment without SCORCH": {
			method: "GET", path: exp + "/scorch/components/probe/input", want: http.StatusNotFound,
		},
		"component input with a run that is not a number": {
			method: "GET", path: exp + "/scorch/components/probe/input?run=x", want: http.StatusBadRequest,
		},
		"component input with an unknown stage": {
			method: "GET", path: exp + "/scorch/components/probe/input?stage=done", want: http.StatusBadRequest,
		},
		"component input with a replacement that is not KEY=VALUE": {
			method: "GET", path: exp + "/scorch/components/probe/input?replace=x", want: http.StatusBadRequest,
		},
		"component input with runtime that is not a boolean": {
			method: "GET", path: exp + "/scorch/components/probe/input?runtime=maybe", want: http.StatusBadRequest,
		},
		"user with unknown role": {
			method: "POST", path: "/api/v1/users", body: createUserBody("carol", "No Such Role"), want: http.StatusBadRequest,
		},
		"user of malformed body": {method: "POST", path: "/api/v1/users", body: `{`, want: http.StatusBadRequest},
		"user update of malformed body": {
			method: "PATCH", path: "/api/v1/users/bob", body: `{`, want: http.StatusBadRequest,
		},
		// dev auth names the user of each request, so no one is left to sign in or up
		"sign-up under dev auth": {
			method: "POST", path: "/api/v1/signup", want: http.StatusBadRequest,
			body: `{"username":"carol","password":"` + testPassword + `","first_name":"C","last_name":"D"}`,
		},
		"sign-in under dev auth": {
			method: "GET", path: "/api/v1/login?user=bob&pass=" + testPassword, want: http.StatusBadRequest,
		},
		"sign-in by POST under dev auth": {
			method: "POST", path: "/api/v1/login", body: `{"user":"bob","pass":"` + testPassword + `"}`,
			want: http.StatusBadRequest,
		},
		"update of malformed config": {
			method: "PUT", path: config, body: `{`, want: http.StatusBadRequest,
			header: []string{"Content-Type", mimeJSON},
		},
		"user with taken username": {
			method: "POST", path: "/api/v1/users", body: createUserBody("bob", "Global Admin"), want: http.StatusConflict,
			prepare: func(t *testing.T, _ contractFixture) string {
				t.Helper()

				useGlobalAdmin(t)

				return "/api/v1/users"
			},
		},
		"schedule of running experiment": {
			method: "POST", path: exp + "/schedule", body: `{"algorithm":"round-robin"}`, want: http.StatusConflict,
		},
		"schedule of unknown experiment": {
			method: "POST", path: "/api/v1/experiments/none/schedule", body: `{"algorithm":"round-robin"}`,
			want: http.StatusNotFound,
		},
		"VM settings reset of running experiment": {
			method: "POST", path: exp + "/vms/resetSettings", body: `{"vms":["test-vm"]}`, want: http.StatusConflict,
		},
		"VM settings reset of unknown experiment": {
			method: "POST", path: "/api/v1/experiments/none/vms/resetSettings", want: http.StatusNotFound,
		},
		"VM settings reset of malformed body": {
			method: "POST", path: exp + "/vms/resetSettings", body: `{"vms":`, want: http.StatusBadRequest,
		},
		"link quality of unknown VM": {method: "GET", path: exp + "/vms/none/qos", want: http.StatusNotFound},
		"link quality of bad interface": {
			method: "PUT", path: exp + "/vms/" + contractVM + "/interfaces/x/qos", body: `{"loss":"1"}`, want: http.StatusBadRequest,
		},
		"link quality of rate and loss": {
			method: "PUT", path: exp + "/vms/" + contractVM + "/interfaces/0/qos", body: `{"rate":"1mbit","loss":"1"}`,
			want: http.StatusBadRequest,
		},
		"link quality clear of bad interface": {
			method: "DELETE", path: exp + "/vms/" + contractVM + "/interfaces/-1/qos", want: http.StatusBadRequest,
		},
		"unknown API path":     {method: "GET", path: "/api/v1/no-such-route", want: http.StatusNotFound},
		"method SOH takes not": {method: "PATCH", path: "/api/v1/soh", want: http.StatusMethodNotAllowed},
		"VM restart by GET":    {method: "GET", path: exp + "/vms/" + contractVM + "/restart", want: http.StatusMethodNotAllowed},
		"VM shutdown by GET":   {method: "GET", path: exp + "/vms/" + contractVM + "/shutdown", want: http.StatusMethodNotAllowed},
		"VM disk reset by GET": {method: "GET", path: exp + "/vms/" + contractVM + "/reset", want: http.StatusMethodNotAllowed},
		"logout by GET":        {method: "GET", path: "/api/v1/logout", want: http.StatusMethodNotAllowed},
	}
}

// Refusals get openapi.yml's status for the route (405 and unknown paths' 404 in its errors text) and the JSON Error body:
// unknown things, others' tokens or consoles 404, bad input 400, conflict 409, stale revision 412, bad range 416; current revision 304.

// strictQueryErrorCases are requests with a boolean or enum query parameter
// whose value is not allowed, also an empty one or a bare name: each gets 400.
func strictQueryErrorCases() map[string]contractErrorCase {
	const exp = contractExpPath

	bad := func(path string) contractErrorCase {
		return contractErrorCase{method: "GET", path: path, want: http.StatusBadRequest}
	}

	return map[string]contractErrorCase{
		"jobs with active not a boolean":     bad("/api/v1/jobs?active=yes"),
		"jobs of an unknown kind":            bad("/api/v1/jobs?kind=other"),
		"experiments with an empty vms":      bad("/api/v1/experiments?vms="),
		"experiment with show_dnb not bool":  bad(exp + "?show_dnb=yes"),
		"experiment sorted by a bad column":  bad(exp + "?sortCol=bogus&sortDir=asc"),
		"experiment VMs in a bad direction":  bad(exp + "/vms?sortCol=name&sortDir=up"),
		"files sorted by a bad column":       bad(exp + "/files?sortCol=category&sortDir=asc"),
		"disks of an unknown kind":           bad("/api/v1/disks?diskType=floppy"),
		"disks with a bare refresh":          bad("/api/v1/disks?refresh"),
		"VLANs of an empty state":            bad("/api/v1/vlans?state="),
		"VLANs with an empty issues":         bad("/api/v1/vlans?issues="),
		"free VLANs outside_ranges not bool": bad("/api/v1/vlans/free?outside_ranges=yes"),
		"configs of an empty kind":           bad("/api/v1/configs?kind="),
		"SoH of an empty statusFilter":       bad(exp + "/soh?statusFilter="),
		"recording stop of an empty type": {
			method: "DELETE", path: exp + "/vms/" + contractVM + "/recordings?type=", want: http.StatusBadRequest,
		},
	}
}

// workflowDeleteErrorCases are TestContractErrors' DELETE /workflow/apply/{branch} cases.
func workflowDeleteErrorCases() map[string]contractErrorCase {
	const path = "/api/v1/workflow/apply/lab"

	// a running experiment lab mapped to the branch lab
	mapped := func(t *testing.T, _ contractFixture) string {
		t.Helper()

		exp := namedExperiment(t, "lab", "2024-01-01T00:00:00Z")
		exp.Metadata.Annotations = store.Annotations{workflow.BranchAnnotation: "lab"}
		useTestStore(t, exp)

		return path + "?dryRun=true"
	}

	return map[string]contractErrorCase{
		"workflow delete of an invalid branch name": {
			method: "DELETE", path: "/api/v1/workflow/apply/.lab", want: http.StatusBadRequest,
		},
		"workflow delete with a relative injects": {
			method: "DELETE", path: path + "?injects=injects%2Flab", want: http.StatusBadRequest,
		},
		"workflow delete with a bare force": {method: "DELETE", path: path + "?force", want: http.StatusBadRequest},
		"workflow delete of a running experiment without force": {
			method: "DELETE", prepare: mapped, want: http.StatusConflict,
		},
	}
}

// recordingErrorCases are TestContractErrors' VNC recording and replay cases.
func recordingErrorCases() map[string]contractErrorCase {
	const (
		vm      = contractExpPath + "/vms/" + contractVM
		missing = contractExpPath + "/vms/missing-vm"
		other   = "/api/v1/experiments/" + contractOther
		upload  = contractExpPath + "/recordings"
		play    = `{"path":"recordings/a.kb"}`
		pause   = `{"paused":true}`
	)

	form := contractUploadHeader()

	return map[string]contractErrorCase{
		"recording of an unknown type": {
			method: "POST", path: vm + "/recordings", body: `{"types":["fb"]}`, want: http.StatusBadRequest,
		},
		"recording with an unknown field": {
			method: "POST", path: vm + "/recordings", body: `{"type":"screen"}`, want: http.StatusBadRequest,
		},
		"recording of a VM that is not running": {method: "POST", path: vm + "/recordings", want: http.StatusConflict},
		"recording of unknown VM":               {method: "POST", path: missing + "/recordings", want: http.StatusNotFound},
		"recording in unknown experiment": {
			method: "POST", path: other + "/vms/" + contractVM + "/recordings", want: http.StatusNotFound,
		},
		"recordings of unknown experiment": {method: "GET", path: other + "/recordings", want: http.StatusNotFound},
		"recordings of unknown VM":         {method: "GET", path: missing + "/recordings", want: http.StatusNotFound},
		"recordings of a VM of unknown experiment": {
			method: "GET", path: other + "/vms/" + contractVM + "/recordings", want: http.StatusNotFound,
		},
		"upload that is not multipart": {method: "POST", path: upload, body: `{}`, want: http.StatusBadRequest},
		"upload with no file":          {method: "POST", path: upload, header: form, body: "--x--\r\n", want: http.StatusBadRequest},
		"upload in another part": {
			method: "POST", path: upload, header: form, body: contractUpload("file", "a.kb"), want: http.StatusBadRequest,
		},
		"upload of a bad file name": {
			method: "POST", path: upload, header: form, body: contractUpload("files", "a.txt"), want: http.StatusBadRequest,
		},
		"upload of a screen recording that is text": {
			method: "POST", path: upload, header: form, body: contractUpload("files", "a.fb"), want: http.StatusBadRequest,
		},
		"upload to unknown experiment": {
			method: "POST", path: other + "/recordings", header: form, body: contractUpload("files", "a.kb"),
			want: http.StatusNotFound,
		},
		"recording pause without paused": {method: "PATCH", path: vm + "/recordings", body: `{}`, want: http.StatusBadRequest},
		"recording pause of an unknown type": {
			method: "PATCH", path: vm + "/recordings?type=fb", body: pause, want: http.StatusBadRequest,
		},
		"recording pause that minimega cannot do": {
			method: "PATCH", path: vm + "/recordings", body: pause, want: http.StatusNotImplemented,
		},
		"recording pause of unknown VM": {
			method: "PATCH", path: missing + "/recordings", body: pause, want: http.StatusNotFound,
		},
		"recording stop of an unknown type": {
			method: "DELETE", path: vm + "/recordings?type=fb", want: http.StatusBadRequest,
		},
		"recording stop with nothing recorded": {method: "DELETE", path: vm + "/recordings", want: http.StatusNotFound},
		"recording stop of unknown VM":         {method: "DELETE", path: missing + "/recordings", want: http.StatusNotFound},
		"replay outside recordings": {
			method: "POST", path: vm + "/playback", body: `{"path":"a.log"}`, want: http.StatusBadRequest,
		},
		"replay without a path": {method: "POST", path: vm + "/playback", body: `{}`, want: http.StatusBadRequest},
		"replay with an unknown field": {
			method: "POST", path: vm + "/playback", body: `{"path":"recordings/a.kb","vm":"x"}`, want: http.StatusBadRequest,
		},
		"replay on a VM that is not running": {method: "POST", path: vm + "/playback", body: play, want: http.StatusConflict},
		"replay on unknown VM":               {method: "POST", path: missing + "/playback", body: play, want: http.StatusNotFound},
		"replay in unknown experiment": {
			method: "POST", path: other + "/vms/" + contractVM + "/playback", body: play, want: http.StatusNotFound,
		},
		"replay pause without paused": {method: "PATCH", path: vm + "/playback", body: `{}`, want: http.StatusBadRequest},
		"replay pause of unknown VM":  {method: "PATCH", path: missing + "/playback", body: pause, want: http.StatusNotFound},
		"replay stop of unknown VM":   {method: "DELETE", path: missing + "/playback", want: http.StatusNotFound},
		"replay stop with no replay":  {method: "DELETE", path: vm + "/playback", want: http.StatusNotFound},
		"VM action with an unknown recording type": {
			method: "POST", path: contractExpPath + "/vms/actions", body: `{"action":"record","vms":["test-vm"],"types":["fb"]}`,
			want: http.StatusBadRequest,
		},
		"VM action replay without a path": {
			method: "POST", path: contractExpPath + "/vms/actions", body: `{"action":"replay","vms":["test-vm"]}`,
			want: http.StatusBadRequest,
		},
	}
}

// vlanErrorCases are TestContractErrors' VLAN cases.
func vlanErrorCases() map[string]contractErrorCase {
	const (
		exp   = contractExpPath
		other = "/api/v1/experiments/" + contractOther
	)

	return map[string]contractErrorCase{
		"VLAN of an ID that is not a number": {method: "GET", path: "/api/v1/vlans/abc", want: http.StatusBadRequest},
		"VLAN of an ID out of range":         {method: "GET", path: "/api/v1/vlans/4095", want: http.StatusBadRequest},
		"VLANs of an unknown state":          {method: "GET", path: "/api/v1/vlans?state=free", want: http.StatusBadRequest},
		"VLANs in an unknown format":         {method: "GET", path: "/api/v1/vlans?format=xml", want: http.StatusBadRequest},
		"free VLANs with min above max": {
			method: "GET", path: "/api/v1/vlans/free?min=10&max=5", want: http.StatusBadRequest,
		},
		"free VLANs that do not fit": {
			method: "GET", path: "/api/v1/vlans/free?min=1&max=1&count=2", want: http.StatusNotFound,
		},
		"VLAN check of malformed body": {method: "POST", path: "/api/v1/vlans/check", body: "{", want: http.StatusBadRequest},
		"VLAN check without experiment": {
			method: "POST", path: "/api/v1/vlans/check", body: "{}", want: http.StatusBadRequest,
		},
		"VLAN check of an ID out of range": {
			method: "POST", path: "/api/v1/vlans/check", body: `{"experiment":"x","aliases":{"A":5000}}`,
			want: http.StatusBadRequest,
		},
		"blacklist of ID 0":         {method: "PUT", path: "/api/v1/vlans/blacklist/0", want: http.StatusBadRequest},
		"blacklist removal of ID 0": {method: "DELETE", path: "/api/v1/vlans/blacklist/0", want: http.StatusBadRequest},
		"blacklist removal unsupported": {
			method: "DELETE", path: "/api/v1/vlans/blacklist/100", want: http.StatusNotImplemented,
		},
		"release of unknown namespace": {
			method: "DELETE", path: "/api/v1/vlans/allocations/none", want: http.StatusNotFound,
		},
		"release of an experiment's namespace": {
			method: "DELETE", path: "/api/v1/vlans/allocations/" + contractExp, want: http.StatusConflict,
		},
		"VLANs of unknown experiment":     {method: "GET", path: other + "/vlans", want: http.StatusNotFound},
		"app input of unknown experiment": {method: "GET", path: other + "/apps/input", want: http.StatusNotFound},
		"scheduler input of unknown experiment": {
			method: "GET", path: other + "/schedule/input", want: http.StatusNotFound,
		},
		"component input of unknown experiment": {
			method: "GET", path: other + "/scorch/components/probe/input", want: http.StatusNotFound,
		},
		"pin of running experiment": {
			method: "PUT", path: exp + "/vlans/aliases/EXP_1", body: `{"id":105}`, want: http.StatusConflict,
		},
		"pin of malformed body": {method: "PUT", path: exp + "/vlans/aliases/EXP_1", body: "{", want: http.StatusBadRequest},
		"pin of ID out of range": {
			method: "PUT", path: exp + "/vlans/aliases/EXP_1", body: `{"id":4095}`, want: http.StatusBadRequest,
		},
		"pin of unknown experiment": {
			method: "PUT", path: other + "/vlans/aliases/EXP_1", body: `{"id":105}`, want: http.StatusNotFound,
		},
		"unpin of running experiment": {method: "DELETE", path: exp + "/vlans/aliases/EXP_1", want: http.StatusConflict},
		"range lowest last": {
			method: "PUT", path: exp + "/vlans/range", body: `{"min":200,"max":100}`, want: http.StatusBadRequest,
		},
		"range clear of running experiment": {method: "DELETE", path: exp + "/vlans/range", want: http.StatusConflict},
		"pin-live of unknown experiment":    {method: "POST", path: other + "/vlans/pin-live", want: http.StatusNotFound},
	}
}

func TestContractErrors(t *testing.T) {
	spec := loadOpenAPI(t)

	for _, cases := range []map[string]contractErrorCase{
		jobAndCaptureErrorCases(), experimentCaptureErrorCases(), fileAndVMErrorCases(), configAndRouteErrorCases(),
		vlanErrorCases(), strictQueryErrorCases(), workflowDeleteErrorCases(), recordingErrorCases(),
	} {
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) { checkContractError(t, spec, name, tc) })
		}
	}
}

// checkContractError makes tc's request as an admin and checks its status and body.
func checkContractError(t *testing.T, spec openAPISpec, name string, tc contractErrorCase) {
	t.Helper()

	f := useContractFixture(t)
	server := serveContractAs(t, adminRole(), nil).URL

	path := tc.path
	if tc.prepare != nil {
		path = tc.prepare(t, f)
	}

	resp := do(t, tc.method, server+path, tc.body, tc.header...)
	if resp.StatusCode != tc.want {
		t.Fatalf("%s %s = %d, want %d: %s", tc.method, path, resp.StatusCode, tc.want, readBody(t, resp))
	}

	// a 304 has no body
	if tc.want == http.StatusNotModified {
		return
	}

	// openapi.yml's errors text documents these for every path
	everyPath := name == "unknown API path" || tc.want == http.StatusMethodNotAllowed

	if !everyPath {
		wantDocumentedBody(t, tc.method, path, resp)
	}

	wantErrorBody(t, contractRoute{method: tc.method, path: path, code: tc.code}, resp)

	if !everyPath && !spec.documents(tc.method, path, tc.want) {
		t.Errorf("openapi.yml documents %d for %s %s = false, want true", tc.want, tc.method, path)
	}
}

// The experiment files list gives each file's capture format from the cluster listing, as openapi.yml documents it:
// a.pcap is a pcap, and a.log is not a capture.
func TestContractExperimentFilesCaptureFormat(t *testing.T) {
	const path = "/api/v1/experiments/" + contractExp + "/files"

	useContractFixture(t)
	server := serveContractAs(t, adminRole(), nil).URL

	resp := do(t, http.MethodGet, server+path, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d: %s", path, resp.StatusCode, http.StatusOK, readBody(t, resp))
	}

	wantDocumentedBody(t, http.MethodGet, path, resp)

	body := []byte(readBody(t, resp))

	var list struct {
		Files []struct {
			Path          string `json:"path"`
			CaptureFormat string `json:"captureFormat"`
		} `json:"files"`
	}

	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("GET %s = %s, not a files list: %v", path, body, err)
	}

	got := make(map[string]string, len(list.Files))
	for _, f := range list.Files {
		got[f.Path] = f.CaptureFormat
	}

	if diff := cmp.Diff(map[string]string{"a.log": "", "a.pcap": "pcap"}, got); diff != "" {
		t.Errorf("GET %s capture formats mismatch (-want +got):\n%s", path, diff)
	}
}

// The routes that answer JSON say so in Content-Type, as openapi.yml
// documents, rather than leaving the server to sniff text/plain.
func TestContractJSONContentType(t *testing.T) {
	const (
		exp = "/api/v1/experiments/" + contractExp
		vm  = exp + "/vms/" + contractVM
	)

	for _, path := range []string{
		"/api/v1/experiments",
		exp,
		exp + "/schedule",
		exp + "/captures",
		exp + "/topology",
		exp + "/topology/search?hostname=" + contractVM,
		exp + "/soh",
		exp + "/vms",
		vm,
		vm + "/captures",
		exp + "/recordings",
		vm + "/recordings",
		vm + "/forwards",
		vm + "/files?path=etc",
		exp + "/scorch/terminals",
		"/api/v1/vms",
		"/api/v1/disks",
		"/api/v1/applications",
		"/api/v1/topologies",
		"/api/v1/topologies/" + contractTopo + "/launchable-vm-names",
		"/api/v1/topologies/" + contractTopo + "/network-segments",
		"/api/v1/topologies/" + contractTopo + "/scenarios",
		"/api/v1/users",
		"/api/v1/roles",
		"/api/v1/roles/test-role?permissions=true",
	} {
		t.Run(path, func(t *testing.T) {
			useContractFixture(t)
			server := serveContractAs(t, adminRole(), nil).URL

			resp := do(t, http.MethodGet, server+path, "")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s = %d, want %d: %s", path, resp.StatusCode, http.StatusOK, readBody(t, resp))
			}

			if got := resp.Header.Get("Content-Type"); got != mimeJSON {
				t.Errorf("GET %s Content-Type = %q, want %s", path, got, mimeJSON)
			}

			wantDocumentedBody(t, http.MethodGet, path, resp)
		})
	}
}

// Behind a base-path proxy that strips it, server-given URLs work through the proxy: job and config locations carry the
// base path, a capture token's relative URL opens WebShark on the capture, and WebShark's pages name the base path.
func TestContractBasePath(t *testing.T) {
	const base = "/phenix/"

	useContractFixture(t)
	server := serveContractAs(t, adminRole(), func(o *serverOptions) {
		o.basePath = base

		page := `<html><head><base href="/webshark/"></head></html>`
		if err := os.WriteFile(filepath.Join(o.websharkDir, "index.html"), []byte(page), 0o600); err != nil {
			t.Fatal(err)
		}
	}).URL

	// through the proxy, which strips the base path
	proxied := func(t *testing.T, method, url string) *http.Response {
		t.Helper()

		rest, ok := strings.CutPrefix(url, base)
		if !ok {
			t.Fatalf("%s is not under the base path %s", url, base)
		}

		return do(t, method, server+"/"+rest, "")
	}

	const exp = "/api/v1/experiments/" + contractExp

	for _, start := range []struct{ path, body string }{
		{exp + "/files/archive", `{"paths":["a.log"]}`},
		{exp + "/vms/actions", `{"action":"start","vms":["test-vm"]}`},
		{"/api/v1/disks/clone/jobs?disk=" + contractDisk + "&new=copy", ""},
	} {
		resp := do(t, http.MethodPost, server+start.path, start.body)
		if resp.StatusCode != http.StatusAccepted {
			t.Errorf("POST %s = %d, want %d: %s", start.path, resp.StatusCode, http.StatusAccepted, readBody(t, resp))

			continue
		}

		var started job.Job
		if err := json.NewDecoder(resp.Body).Decode(&started); err != nil {
			t.Errorf("decoding POST %s: %v", start.path, err)

			continue
		}

		location := resp.Header.Get("Location")
		if want := base + "api/v1/jobs/" + started.ID; location != want {
			t.Errorf("POST %s Location = %q, want %q", start.path, location, want)

			continue
		}

		if got := proxied(t, http.MethodGet, location); got.StatusCode != http.StatusOK {
			t.Errorf("GET %s through the proxy = %d, want %d", location, got.StatusCode, http.StatusOK)
		}
	}

	// a config the workflow routes upsert
	upserted := do(t, http.MethodPost, server+"/api/v1/workflow/configs/main", upsertTestTopology, "Content-Type", mimeYAML)
	if upserted.StatusCode != http.StatusCreated {
		t.Errorf("POST /api/v1/workflow/configs/main = %d, want %d: %s",
			upserted.StatusCode, http.StatusCreated, readBody(t, upserted))
	} else if location, want := upserted.Header.Get("Location"), base+"api/v1/configs/topology/main-topo"; location != want {
		t.Errorf("POST /api/v1/workflow/configs/main Location = %q, want %q", location, want)
	} else if got := proxied(t, http.MethodGet, location); got.StatusCode != http.StatusOK {
		t.Errorf("GET %s through the proxy = %d, want %d", location, got.StatusCode, http.StatusOK)
	}

	resp := do(t, http.MethodPost, server+exp+"/captureTokens", `{"operations":["view"],"path":"a.pcap"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST %s/captureTokens = %d, want %d: %s", exp, resp.StatusCode, http.StatusCreated, readBody(t, resp))
	}

	var token captureToken
	if err := json.NewDecoder(resp.Body).Decode(&token); err != nil {
		t.Fatalf("decoding POST %s/captureTokens: %v", exp, err)
	}

	// the view URL, resolved against the page phenix is served at, and the
	// capture WebShark's page then asks for
	view, err := url.Parse(base + token.URLs["view"])
	if err != nil {
		t.Fatalf("capture token view URL %q: %v", token.URLs["view"], err)
	}

	if got := proxied(t, http.MethodGet, view.String()); got.StatusCode != http.StatusOK {
		t.Errorf("GET %s through the proxy = %d, want %d", view, got.StatusCode, http.StatusOK)
	}

	capture := base + "webshark/captures/" + view.Query().Get("capture")
	if got := proxied(t, http.MethodGet, capture); got.StatusCode != http.StatusOK {
		t.Errorf("GET %s through the proxy = %d, want %d", capture, got.StatusCode, http.StatusOK)
	}

	if page := readBody(t, proxied(t, http.MethodGet, base+"webshark/")); !strings.Contains(page, `"`+base+`webshark/"`) {
		t.Errorf("GET %swebshark/ through the proxy = %s, want the base path named", base, page)
	}
}

// Routes outside API auth answer without credentials, with their own statuses: health, features, version, tunneler
// downloads, and WebShark, whose capture name or stream token is the route's credential.
func TestContractPublicRoutes(t *testing.T) {
	useContractFixture(t)

	server := serveContract(t, func(o *serverOptions) { o.jwtKey = testJWTKey }).URL

	for path, tc := range map[string]struct {
		want        []int
		contentType string
	}{
		"/healthz":  {[]int{http.StatusOK}, "application/health+json"},
		"/readyz":   {[]int{http.StatusOK, http.StatusServiceUnavailable}, "application/health+json"},
		"/features": {[]int{http.StatusOK}, "application/json"},
		"/version":  {[]int{http.StatusOK}, "application/json"},
		// the tunneler builds there are to download
		"/downloads/tunneler": {[]int{http.StatusOK}, "application/json"},
		// a capture name or stream token that is not one
		"/webshark/streams/pcs_none": {[]int{http.StatusNotFound}, "application/json"},
		// WebShark's own requests, answered as WebShark's server would
		"/webshark/captures/none.pcap":                {[]int{http.StatusNotFound}, "application/json"},
		"/webshark/json?method=download&capture=none": {[]int{http.StatusNotFound}, "application/json"},
		"/webshark/watch?capture=none":                {[]int{http.StatusNotFound}, "application/json"},
		"/webshark/json?method=files":                 {[]int{http.StatusOK}, "application/json"},
	} {
		t.Run(path, func(t *testing.T) {
			resp := do(t, http.MethodGet, server+path, "")
			if !slices.Contains(tc.want, resp.StatusCode) {
				t.Errorf("GET %s without credentials = %d, want one of %v: %s", path, resp.StatusCode, tc.want, readBody(t, resp))
			}

			if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, tc.contentType) {
				t.Errorf("GET %s Content-Type = %q, want %s", path, got, tc.contentType)
			}
		})
	}
}

// The Unix socket serves its routes to every local client, as global-admin,
// with the response's sequence number, and no other API route: each socket
// route answers, and an HTTP-only route or method is not there.
func TestContractSocket(t *testing.T) {
	f := useContractFixture(t)
	useGlobalAdmin(t)

	original := o
	t.Cleanup(func() { o = original })

	o = newServerOptions()

	server := httptest.NewServer(newSocketRouter())
	t.Cleanup(server.Close)

	covered := map[string]bool{}

	const forwards = "/experiments/{exp}/vms/{name}/forwards"

	for _, tc := range []struct {
		method, path, body, contentType string
		// route is the socket route's path template, or empty for a route or
		// method only HTTP serves
		route string
		want  int
	}{
		{method: "GET", path: "/options", route: "/options", want: http.StatusOK},
		{method: "GET", path: "/jobs", route: "/jobs", want: http.StatusOK},
		{method: "GET", path: "/jobs/{job}", route: "/jobs/{id}", want: http.StatusOK},
		{method: "POST", path: "/jobs/{job}/cancel", route: "/jobs/{id}/cancel", want: http.StatusConflict},
		{
			method: "POST", path: "/workflow/configs/main?dryRun=true", body: upsertTestTopology, contentType: mimeYAML,
			route: "/workflow/configs/{branch}", want: http.StatusOK,
		},
		// without a workflow config's content type
		{
			method: "POST", path: "/workflow/apply/main?dryRun=true", body: "{}",
			route: "/workflow/apply/{branch}", want: http.StatusBadRequest,
		},
		// no experiment is mapped to main
		{
			method: "DELETE", path: "/workflow/apply/main?dryRun=true",
			route: "/workflow/apply/{branch}", want: http.StatusOK,
		},
		// phenix experiment trigger --cancel and phenix experiment scorch
		{
			method: "DELETE", path: "/experiments/" + contractExp + "/trigger",
			route: "/experiments/{name}/trigger", want: http.StatusNoContent,
		},
		{
			method: "GET", path: "/experiments/" + contractExp + "/scorch/pipelines",
			route: "/experiments/{name}/scorch/pipelines", want: http.StatusOK,
		},
		{
			method: "POST", path: "/experiments/" + contractExp + "/scorch/pipelines/0",
			route: "/experiments/{name}/scorch/pipelines/{run}", want: http.StatusNotFound,
		},
		{
			method: "DELETE", path: "/experiments/" + contractExp + "/scorch/pipelines/0",
			route: "/experiments/{name}/scorch/pipelines/{run}", want: http.StatusNoContent,
		},
		{
			method: "POST", path: "/experiments/" + contractExp + "/scorch/pipelines/0/cleanup",
			route: "/experiments/{name}/scorch/pipelines/{run}/cleanup", want: http.StatusNotFound,
		},
		{
			method: "POST", path: "/experiments/" + contractExp + "/scorch/pipelines/0/clear",
			route: "/experiments/{name}/scorch/pipelines/{run}/clear", want: http.StatusNotFound,
		},
		{method: "POST", path: "/experiments/" + contractExp + "/trigger", want: http.StatusMethodNotAllowed},
		{method: "GET", path: "/experiments/" + contractExp + "/scorch/pipelines/0/0", want: http.StatusNotFound},
		{
			method: "GET", path: "/experiments/" + contractExp + "/netflow",
			route: "/experiments/{exp}/netflow", want: http.StatusNotFound,
		},
		{
			method: "POST", path: "/experiments/" + contractOther + "/netflow",
			route: "/experiments/{exp}/netflow", want: http.StatusNotFound,
		},
		{
			method: "DELETE", path: "/experiments/" + contractExp + "/netflow",
			route: "/experiments/{exp}/netflow", want: http.StatusNotFound,
		},
		{
			method: "GET", path: "/experiments/" + contractExp + "/netflow/captures",
			route: "/experiments/{exp}/netflow/captures", want: http.StatusOK,
		},
		{
			method: "GET", path: "/experiments/" + contractExp + "/netflow/captures/" + contractNetflow + "?format=csv",
			route: "/experiments/{exp}/netflow/captures/{id}", want: http.StatusOK,
		},
		{
			method: "HEAD", path: "/experiments/" + contractExp + "/netflow/captures/" + contractNetflow,
			route: "/experiments/{exp}/netflow/captures/{id}", want: http.StatusOK,
		},
		// without a start time
		{method: "GET", path: "/logs", route: "/logs", want: http.StatusBadRequest},
		{method: "GET", path: "/logs/files", route: "/logs/files", want: http.StatusOK},
		{method: "GET", path: "/logs/files/none", route: "/logs/files/{name}", want: http.StatusNotFound},
		{method: "HEAD", path: "/logs/files/none", route: "/logs/files/{name}", want: http.StatusNotFound},
		{method: "GET", path: "/experiments/" + contractExp + "/netflow/ws", want: http.StatusNotFound},
		{method: "GET", path: "/experiments/" + contractExp + "/vms/" + contractVM + "/forwards", route: forwards, want: http.StatusOK},
		{method: "POST", path: "/experiments/" + contractExp + "/vms/" + contractVM + "/forwards", route: forwards, want: http.StatusBadRequest},
		{method: "DELETE", path: "/experiments/" + contractExp + "/vms/" + contractVM + "/forwards?dst=1", route: forwards, want: http.StatusNotFound},
		{method: "POST", path: "/users", body: `{`, route: "/users", want: http.StatusBadRequest},
		{method: "PATCH", path: "/users/bob", body: `{`, route: "/users/{username}", want: http.StatusBadRequest},
		{method: "DELETE", path: "/users/nobody", route: "/users/{username}", want: http.StatusNotFound},
		{method: "POST", path: "/users/bob/tokens", body: `{"lifetime":"0"}`, route: "/users/{username}/tokens", want: http.StatusBadRequest},
		{method: "POST", path: "/roles", body: `{`, route: "/roles", want: http.StatusBadRequest},
		{method: "PATCH", path: "/roles/test-role", body: `{}`, route: "/roles/{name}", want: http.StatusBadRequest},
		{method: "DELETE", path: "/roles/none", route: "/roles/{name}", want: http.StatusNotFound},
		{method: "GET", path: "/users", want: http.StatusMethodNotAllowed},
		{method: "DELETE", path: "/jobs/{job}", want: http.StatusMethodNotAllowed},
		{method: "OPTIONS", path: "/jobs", want: http.StatusMethodNotAllowed},
		{method: "GET", path: "/jobs/{job}/artifact", want: http.StatusNotFound},
		{method: "GET", path: "/soh", want: http.StatusNotFound},
	} {
		if tc.route != "" {
			covered[tc.method+" "+tc.route] = true
		}

		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			var header []string
			if tc.contentType != "" {
				header = []string{"Content-Type", tc.contentType}
			}

			resp := do(t, tc.method, server.URL+"/api/v1"+strings.ReplaceAll(tc.path, "{job}", f.bobsJob.ID), tc.body, header...)
			if resp.StatusCode != tc.want {
				t.Errorf("socket %s %s = %d, want %d: %s", tc.method, tc.path, resp.StatusCode, tc.want, readBody(t, resp))
			}

			if tc.route != "" && resp.Header.Get("X-Phenix-Seq") == "" {
				t.Errorf("socket %s %s: X-Phenix-Seq is missing", tc.method, tc.path)
			}
		})
	}

	for _, r := range socketRoutes() {
		for _, method := range r.methods {
			if !covered[method+" "+r.path] {
				t.Errorf("socket route %s %s has no case", method, r.path)
			}
		}
	}
}

// A route passes once past authentication and RBAC: with an answer it lists,
// or, listing none, with any but 401, 403, its hidden status or a 5xx. A role
// without its permissions gets its hidden status, else 403.
func TestContractRouteVerdicts(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		route  contractRoute
		passed []int
		failed []int
		denied int
	}{
		"any status": {
			route:  contractRoute{},
			passed: []int{http.StatusOK, http.StatusNotFound, http.StatusConflict},
			failed: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError, http.StatusBadGateway},
			denied: http.StatusForbidden,
		},
		"hidden": {
			route:  contractRoute{hidden: http.StatusNotFound},
			passed: []int{http.StatusOK, http.StatusBadRequest},
			failed: []int{http.StatusNotFound, http.StatusForbidden},
			denied: http.StatusNotFound,
		},
		"listed": {
			route:  contractRoute{want: []int{http.StatusAccepted, http.StatusServiceUnavailable}},
			passed: []int{http.StatusAccepted, http.StatusServiceUnavailable},
			failed: []int{http.StatusOK, http.StatusNotFound},
			denied: http.StatusForbidden,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, status := range tc.passed {
				if !tc.route.passed(status) {
					t.Errorf("passed(%d) = false, want true", status)
				}
			}

			for _, status := range tc.failed {
				if tc.route.passed(status) {
					t.Errorf("passed(%d) = true, want false", status)
				}
			}

			if got := tc.route.denied(); got != tc.denied {
				t.Errorf("denied() = %d, want %d", got, tc.denied)
			}
		})
	}
}

// renameRole changes only the resource names of a copy of the role, and says
// whether any changed; otherNames gives a renamed variant per role and change.
func TestContractRenameRoles(t *testing.T) {
	t.Parallel()

	var (
		vmRole  = testRole("vms", "get", contractExp+"/"+contractVM)
		expRole = testRole("experiments", "get", contractExp)
		anyRole = testRole("hosts", "list")
	)

	renamed, changed := renameRole(vmRole, strings.NewReplacer(contractVM, "other-vm"))
	if !changed {
		t.Error("renameRole(test-vm to other-vm) changed = false, want true")
	}

	want := testRole("vms", "get", contractExp+"/other-vm")
	if diff := cmp.Diff(want.Spec, renamed.Spec); diff != "" {
		t.Errorf("renameRole() mismatch (-want +got):\n%s", diff)
	}

	if got := vmRole.Spec.Policies[0].ResourceNames[0]; got != contractExp+"/"+contractVM {
		t.Errorf("renameRole() changed the original's resource name to %q", got)
	}

	if _, changed := renameRole(anyRole, strings.NewReplacer(contractVM, "other-vm")); changed {
		t.Error("renameRole() of a role naming nothing changed = true, want false")
	}

	got := slices.Sorted(maps.Keys(otherNames([]rbac.Role{vmRole, expRole, anyRole})))

	wantKeys := []string{
		"experiments for another experiment, disk or config",
		"vms for another VM",
		"vms for another experiment, disk or config",
	}
	if diff := cmp.Diff(wantKeys, got); diff != "" {
		t.Errorf("otherNames() keys mismatch (-want +got):\n%s", diff)
	}
}
