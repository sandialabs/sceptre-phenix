package vm_test

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/util/file"
	"phenix/util/mm/mmtest"
)

const (
	// fakeHost is the headnode of the cluster that useMinimega fakes.
	fakeHost = "head"
	fakeUUID = "11111111-2222-3333-4444-555555555555"
)

// queries are the commands that only read state. Tests compare the other
// commands, which change the VM.
var queries = map[string]bool{ //nolint:gochecknoglobals // test fixture
	"args":            true,
	"host":            true,
	"capture":         true,
	"version":         true,
	"cc client":       true,
	"vm info":         true,
	"vm info summary": true,
}

// vmInfoColumns are the columns of minimega's vm info (vmInfo in
// cmd/minimega/vm.go). minimega answers any other with an error.
var vmInfoColumns = []string{ //nolint:gochecknoglobals // a constant list
	"id", "name", "state", "uptime", "type", "uuid", "cc_active", "pid",
	"vlan", "bridge", "tap", "mac", "ip", "ip6", "qos", "qinq", "bond",
	"memory",
	"vcpus", "disks", "snapshot", "initrd", "kernel", "cdrom", "save",
	"append", "serial-ports", "virtio-ports", "vnc_port", "usb-use-xhci",
	"tpm-socket", "bidirectional-copy-paste", "vga",
	"android_avd", "android_console_port", "android_adb_port", "android_serial", "android_grpc_port",
	"filesystem", "hostname", "init", "preinit", "fifo", "volume", "console_port",
	"tags",
}

// columnsPrefix matches the column list that mmcli puts before a command.
var columnsPrefix = regexp.MustCompile(`\.columns ((?:"[^"]*",)*"[^"]*") `)

// unknownColumn returns the first column of a vm info command that minimega does
// not have, or "".
func unknownColumn(raw string) string {
	match := columnsPrefix.FindStringSubmatch(raw)
	if match == nil {
		return ""
	}

	for column := range strings.SplitSeq(match[1], ",") {
		if column = strings.Trim(column, `"`); !slices.Contains(vmInfoColumns, column) {
			return column
		}
	}

	return ""
}

// fakeMinimega answers minimega commands for one VM and records them.
type fakeMinimega struct {
	mu sync.Mutex

	vm     string
	vmType string
	vmHost string
	state  string
	disks  string // the VM's disks column
	noSnap bool   // the VM's snapshot flag is not set

	failTask  string // this task, such as vm export-disk, ends with an error
	stuckTask string // this task, such as vm export-disk, never ends
	fail      string // a command that starts with this fails
	capture   bool   // the VM's first interface has a capture
	gone      bool   // minimega does not have the VM
	quitPolls int    // how many state queries after a kill find the VM in its old state

	// before, if set, runs before the answer to each command, and can block to hold the answer
	before func(base string)

	stopping bool // a kill has not ended yet
	polled   map[string]bool
	received func() []mmtest.Command
}

// useFakeMinimega points mmcli at a fake minimega (see useMinimega), which
// answers for the VM vmName of type vmType, in the RUNNING state, on host
// vmHost.
func useFakeMinimega(t *testing.T, vmName, vmType, vmHost string) *fakeMinimega {
	t.Helper()

	fake := &fakeMinimega{vm: vmName, vmType: vmType, vmHost: vmHost, state: "RUNNING"}
	fake.received = useMinimega(t, fake.handle)

	return fake
}

func (f *fakeMinimega) handle(cmd mmtest.Command) []*minicli.Response {
	base := strings.TrimSpace(cmd.Base)

	if f.before != nil {
		f.before(base)
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	resp := &minicli.Response{Host: fakeHost}

	switch {
	case f.fail != "" && strings.HasPrefix(base, f.fail):
		resp.Error = "no answer from compute-1"
	case base == "host":
		resp.Header = []string{"name"}
		resp.Tabular = [][]string{{fakeHost}}
	case base == "vm info" && unknownColumn(cmd.Raw) != "":
		resp.Error = fmt.Sprintf("no such column `%s`", unknownColumn(cmd.Raw))
	case strings.HasPrefix(base, "vm info") && f.gone:
		resp.Header = []string{"id", "name"}
	case base == "vm info" || base == "vm info summary":
		resp.Host = f.vmHost
		resp.Header = []string{"id", "name", "state", "type", "uuid", "snapshot", "disks"}
		resp.Tabular = [][]string{{"0", f.vm, f.queryState(), f.vmType, fakeUUID, strconv.FormatBool(!f.noSnap), f.disks}}
	case base == "capture" && f.capture:
		resp.Header = []string{"interface", "path"}
		resp.Tabular = [][]string{{f.vm + ":0", testExp + "/files/a.pcap"}}
	case f.failTask != "" && base == f.failTask:
		resp.Header = []string{"name", "status", "complete (%)"}
		resp.Tabular = [][]string{{f.vm, "failed", "0"}}
	case base == "vm save" || base == "vm export-disk" || base == "vm memory-dump":
		// The first poll finds the task half done, and the next one finds it completed.
		resp.Header = []string{"name", "status", "complete (%)"}
		resp.Tabular = [][]string{{f.vm, "completed", "100"}}

		if f.polled == nil {
			f.polled = make(map[string]bool)
		}

		if !f.polled[base] || base == f.stuckTask {
			f.polled[base] = true
			resp.Tabular = [][]string{{f.vm, "running", "50"}}
		}
	case strings.HasPrefix(base, "vm kill ") && f.state == "ERROR":
		resp.Error = "VM state error: " + f.vm
	case strings.HasPrefix(base, "vm kill ") && f.quitPolls > 0:
		f.stopping = true
	case f.stopping && (strings.HasPrefix(base, "vm start ") || strings.HasPrefix(base, "vm reset-disk ")):
		resp.Error = "VM has not quit: " + f.vm
	case strings.HasPrefix(base, "vm kill "), strings.HasPrefix(base, "vm shutdown "),
		strings.Contains(base, "system_powerdown"):
		f.state = "QUIT"
	case strings.HasPrefix(base, "vm start "):
		f.state = "RUNNING"
	}

	return []*minicli.Response{resp}
}

// queryState returns the VM's state for a state query. It ends a kill that quitPolls queries have seen.
func (f *fakeMinimega) queryState() string {
	switch {
	case f.stopping && f.quitPolls > 0:
		f.quitPolls--
	case f.stopping:
		f.state, f.stopping = "QUIT", false
	}

	return f.state
}

// changes returns the commands that change the VM, in the order sent.
func (f *fakeMinimega) changes() []string {
	var changes []string

	for _, cmd := range f.received() {
		if base := strings.TrimSpace(cmd.Base); !queries[base] {
			changes = append(changes, base)
		}
	}

	return changes
}

// fakeFiles stands in for the cluster file listing and transfers.
type fakeFiles struct {
	file.ClusterFiles

	files     file.Files
	snapshots []string
	images    []string // the names in minimega's files directory of a cluster node
	existsErr error    // the error of a check for one of them
	copied    []string
	synced    []string
	deleted   []string
}

func (f *fakeFiles) GetExperimentFiles(string, string) (file.Files, error) {
	return f.files, nil
}

func (f *fakeFiles) GetExperimentSnapshots(string) ([]string, error) {
	return f.snapshots, nil
}

func (f *fakeFiles) CopyFile(path, dest string, _ file.CopyStatus) error {
	f.copied = append(f.copied, path+" to "+dest)

	return nil
}

func (f *fakeFiles) AnyFileExists(names []string) (bool, error) {
	return slices.ContainsFunc(names, func(name string) bool { return slices.Contains(f.images, name) }), f.existsErr
}

func (f *fakeFiles) DeleteExistingFiles(names []string) error {
	for _, name := range names {
		if !strings.HasPrefix(name, testExp+"/files/") {
			return fmt.Errorf("deleting %s, which is not a file of %s", name, testExp)
		}

		f.deleted = append(f.deleted, name)
	}

	return nil
}

func (f *fakeFiles) SyncFile(path string) error {
	f.synced = append(f.synced, path)

	return nil
}

func useFakeFiles(t *testing.T, files *fakeFiles) {
	t.Helper()

	prev := file.DefaultClusterFiles
	file.DefaultClusterFiles = files //nolint:reassign // test fixture

	t.Cleanup(func() { file.DefaultClusterFiles = prev }) //nolint:reassign // test fixture
}

// useTypedExperiment makes the store hold only testExp with one node, vmName
// of type vmType, running unless running is false (see useExperiment).
func useTypedExperiment(t *testing.T, vmName, vmType string, running bool) {
	t.Helper()

	started := ""
	if running {
		started = startTime
	}

	useExperiment(t, started, typedNode(vmName, vmType))
}

// typedNode is the topology node of the VM vmName of type vmType.
func typedNode(vmName, vmType string) map[string]any {
	return map[string]any{
		"type": "VirtualMachine",
		"general": map[string]any{
			"hostname":    vmName,
			"vm_type":     vmType,
			"do_not_boot": false,
			"snapshot":    true,
		},
		"hardware": map[string]any{
			"vcpus":   1,
			"memory":  512,
			"os_type": "linux",
			"drives": []map[string]any{
				{"image": "test.raw", "inject_partition": 1},
			},
		},
		"injections": []map[string]any{
			{"src": "/tmp/motd", "dst": "/etc/motd"},
		},
	}
}
