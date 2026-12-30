package capture

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"phenix/store"
	"phenix/util/mm"
)

// useHeadnode makes minimega a fake cluster whose head node is compute1 until the test ends; it answers no command.
func useHeadnode(t *testing.T) {
	t.Helper()

	original := mm.DefaultMM
	t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore the default

	mm.DefaultMM = &fakeCluster{} //nolint:reassign // install the test double
}

// restartExperiment gives exp1 in the store a new start time, as a stop and a start of the experiment do.
func restartExperiment(t *testing.T, start string) {
	t.Helper()

	s, ok := store.DefaultStore.(*fakeStore)
	if !ok {
		t.Fatal("restartExperiment: the store is not a fakeStore; call useExperiment first")
	}

	s.experiment.Status["startTime"] = start
}

// startOf is the record of a capture of the kind kind on the VM a's interface iface, on host, into file, started at
// start.
func startOf(kind, vlan, host string, iface int, file string, start time.Time) VMCapture {
	return VMCapture{
		Capture: mm.Capture{VM: "a", Interface: iface, Filepath: testExp + "/files/" + file, Format: "pcapng"},
		Kind:    kind,
		VLAN:    vlan,
		Host:    host,
		Start:   start,
	}
}

// listedRow is the capture of the VM a's interface iface into file, as minimega 3.4.0 lists it.
func listedRow(iface int, file string, packets uint64) mm.Capture {
	return mm.Capture{
		VM: "a", Interface: iface, Filepath: "/phenix/images/" + testExp + "/files/" + file, ID: strconv.Itoa(iface + 1),
		State: "running", Format: "pcapng", Packets: packets, Size: int64(packets) * 100,
	}
}

// A capture that phenix starts lists with its kind, VLAN, file and start, and once phenix stops it, as completed with
// its stop and the counters that minimega last gave.
func TestRecordedVMCaptureStartAndStop(t *testing.T) { //nolint:paralleltest // shares the record
	useFilesDir(t, "a.pcapng")
	useExperiment(t, false)
	useHeadnode(t)

	var (
		start = time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
		stop  = start.Add(time.Minute)
		row   = listedRow(0, "a.pcapng", 12)
	)

	RecordVMCaptureStart(testExp, startOf(KindVM, "EXP_1", "compute1", 0, "a.pcapng", start))

	running, completed := VMCaptures(testExp, []mm.Capture{row}, time.Now(), nil)

	want := []VMCapture{{Capture: row, Kind: KindVM, VLAN: "EXP_1", File: "a.pcapng", Host: "compute1", Start: start}}
	if diff := cmp.Diff(want, running); diff != "" {
		t.Errorf("VMCaptures() running mismatch (-want +got):\n%s", diff)
	}

	if len(completed) != 0 {
		t.Errorf("VMCaptures() completed = %v, want none while it runs", completed)
	}

	iface := 0
	RecordVMCaptureStop(testExp, "a", &iface, []mm.Capture{row}, stop)

	running, completed = VMCaptures(testExp, nil, time.Now(), nil)

	if len(running) != 0 {
		t.Errorf("VMCaptures() running after the stop = %v, want none", running)
	}

	done := row
	done.State = "stopped"

	want = []VMCapture{{
		Capture: done, Kind: KindVM, VLAN: "EXP_1", File: "a.pcapng", Host: "compute1", Start: start, Stop: stop,
	}}
	if diff := cmp.Diff(want, completed); diff != "" {
		t.Errorf("VMCaptures() completed after the stop mismatch (-want +got):\n%s", diff)
	}
}

// The kind and VLAN of a VLAN or subnet start stay with each capture, and a stop of one interface leaves the other.
func TestRecordedVMCaptureKinds(t *testing.T) { //nolint:paralleltest // shares the record
	useFilesDir(t, "v.pcapng", "s.pcapng")
	useExperiment(t, false)
	useHeadnode(t)

	start := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)

	RecordVMCaptureStart(testExp, startOf(KindVLAN, "EXP_1", "compute1", 0, "v.pcapng", start))
	RecordVMCaptureStart(testExp, startOf(KindSubnet, "EXP_2", "compute1", 1, "s.pcapng", start))

	rows := []mm.Capture{listedRow(0, "v.pcapng", 1), listedRow(1, "s.pcapng", 2)}

	iface := 1
	RecordVMCaptureStop(testExp, "a", &iface, rows, start.Add(time.Second))

	running, completed := VMCaptures(testExp, rows[:1], time.Now(), nil)

	kinds := func(captures []VMCapture) [][3]string {
		got := make([][3]string, 0, len(captures))
		for _, c := range captures {
			got = append(got, [3]string{c.Kind, c.VLAN, c.File})
		}

		return got
	}

	if diff := cmp.Diff([][3]string{{KindVLAN, "EXP_1", "v.pcapng"}}, kinds(running)); diff != "" {
		t.Errorf("VMCaptures() running kinds mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff([][3]string{{KindSubnet, "EXP_2", "s.pcapng"}}, kinds(completed)); diff != "" {
		t.Errorf("VMCaptures() completed kinds mismatch (-want +got):\n%s", diff)
	}
}

// A recorded capture that minimega no longer lists ended: it completes at the listing, unless its start returned after
// the listing began, or the listing failed.
func TestRecordedVMCaptureEnds(t *testing.T) { //nolint:paralleltest // shares the record
	useFilesDir(t, "a.pcapng")
	useExperiment(t, false)
	useHeadnode(t)

	start := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
	before := time.Now()

	RecordVMCaptureStart(testExp, startOf(KindVM, "EXP_1", "compute1", 0, "a.pcapng", start))

	if _, completed := VMCaptures(testExp, nil, before, nil); len(completed) != 0 {
		t.Errorf("VMCaptures(listed before the start) completed = %v, want none", completed)
	}

	if _, completed := VMCaptures(testExp, nil, time.Now(), errListing); len(completed) != 0 {
		t.Errorf("VMCaptures(failed listing) completed = %v, want none", completed)
	}

	listedAt := time.Now()

	_, completed := VMCaptures(testExp, nil, listedAt, nil)
	if len(completed) != 1 || !completed[0].Stop.Equal(listedAt) || completed[0].State != "stopped" {
		t.Fatalf("VMCaptures(listed after the start) completed = %+v, want one stopped at %v", completed, listedAt)
	}

	// a later listing keeps the first stop
	if _, completed := VMCaptures(testExp, nil, listedAt.Add(time.Hour), nil); len(completed) != 1 ||
		!completed[0].Stop.Equal(listedAt) {
		t.Errorf("VMCaptures(a later listing) completed = %+v, want the stop at %v", completed, listedAt)
	}
}

// errListing is the error of a listing that did not get an answer from each host.
var errListing = errors.New("compute2: no answer")

// recordCapture is a capture of a record test: its VM, interface and file, and the packets that minimega counted.
type recordCapture struct {
	vm      string
	iface   int
	file    string
	packets uint64
}

// row is c as minimega lists it.
func (c recordCapture) row() mm.Capture {
	row := listedRow(c.iface, c.file, c.packets)
	row.VM = c.vm

	return row
}

// start records that phenix started c.
func (c recordCapture) start() {
	started := startOf(KindVM, "EXP_1", "compute1", c.iface, c.file, time.Now())
	started.VM = c.vm

	RecordVMCaptureStart(testExp, started)
}

// stop records that phenix stopped c at at, with the counters that minimega gave before it.
func (c recordCapture) stop(at time.Time) {
	RecordVMCaptureStop(testExp, c.vm, &c.iface, []mm.Capture{c.row()}, at)
}

// recordSummary is the part of a VM interface capture that the record tests compare. Stop is in seconds after the first
// start returned, 0 for none.
type recordSummary struct {
	VM        string
	Interface int
	File      string
	Kind      string
	Started   bool
	Format    string
	Packets   uint64
	Stop      int
}

// A listing tells only of what came before it. A completed capture stays until another capture writes to its file, and
// a recorded capture runs until a listing that is newer than its start lacks it.
func TestRecordedVMCaptureMerge(t *testing.T) { //nolint:paralleltest // shares the record
	const (
		x, y = "x.pcapng", "y.pcapng"
		// the listings are later than each start
		stopped, before, after = 200, 100, 300
	)

	var (
		capA = recordCapture{vm: "a", iface: 0, file: x, packets: 5}
		more = recordCapture{vm: "a", iface: 0, file: x, packets: 9}
		capB = recordCapture{vm: "b", iface: 0, file: x, packets: 7}

		runs = func(c recordCapture, kind string) recordSummary {
			return recordSummary{
				VM: c.vm, Interface: c.iface, File: c.file, Kind: kind, Started: kind != "", Format: "pcapng", Packets: c.packets,
			}
		}
		ended = func(c recordCapture, kind string, stop int) recordSummary {
			s := runs(c, kind)
			s.Stop = stop

			return s
		}
		unread = func(c recordCapture) recordSummary {
			c.packets = 0

			return runs(c, KindVM)
		}
	)

	tests := []struct {
		name  string
		steps func(at func(int) time.Time)

		// the last listing
		listed   []mm.Capture
		listedAt int
		listErr  error

		wantRunning   []recordSummary
		wantCompleted []recordSummary
	}{
		{
			name:     "listed again after its stop",
			steps:    func(at func(int) time.Time) { capA.start(); capA.stop(at(stopped)) },
			listed:   []mm.Capture{more.row()},
			listedAt: after, wantRunning: []recordSummary{runs(more, "")},
		},
		{
			name:     "listed again after its stop, by a listing that failed for another host",
			steps:    func(at func(int) time.Time) { capA.start(); capA.stop(at(stopped)) },
			listed:   []mm.Capture{more.row()},
			listErr:  errListing,
			listedAt: after, wantRunning: []recordSummary{runs(more, "")},
		},
		{
			name:     "listed before its stop",
			steps:    func(at func(int) time.Time) { capA.start(); capA.stop(at(stopped)) },
			listed:   []mm.Capture{more.row()},
			listedAt: before, wantCompleted: []recordSummary{ended(capA, KindVM, stopped)},
		},
		{
			name: "not listed, after a listing older than its stop",
			steps: func(at func(int) time.Time) {
				capA.start()
				capA.stop(at(stopped))
				VMCaptures(testExp, []mm.Capture{capA.row()}, at(before), nil)
			},
			listedAt: after, wantCompleted: []recordSummary{ended(capA, KindVM, stopped)},
		},
		{
			name:     "another VM starts into its file",
			steps:    func(at func(int) time.Time) { capA.start(); capA.stop(at(stopped)); capB.start() },
			listed:   []mm.Capture{capB.row()},
			listedAt: before, wantRunning: []recordSummary{runs(capB, KindVM)},
		},
		{
			name:     "another VM is listed with its file after its stop",
			steps:    func(at func(int) time.Time) { capA.start(); capA.stop(at(stopped)) },
			listed:   []mm.Capture{capB.row()},
			listedAt: after, wantRunning: []recordSummary{runs(capB, "")},
		},
		{
			name: "another VM stops an unrecorded capture into its file",
			steps: func(at func(int) time.Time) {
				capA.start()
				capA.stop(at(before))
				capB.stop(at(stopped))
			},
			listedAt: after, wantCompleted: []recordSummary{ended(capB, "", stopped)},
		},
		{
			name: "started and stopped two times into one file",
			steps: func(at func(int) time.Time) {
				capA.start()
				capA.stop(at(before))
				more.start()
				more.stop(at(stopped))
			},
			listedAt: after, wantCompleted: []recordSummary{ended(more, KindVM, stopped)},
		},
		{
			name:     "started two times with no stop",
			steps:    func(func(int) time.Time) { capA.start(); capA.start() },
			listedAt: after, wantCompleted: []recordSummary{{
				VM: "a", File: x, Kind: KindVM, Started: true, Format: "pcapng", Stop: after,
			}},
		},
		{
			name: "stopped two times",
			steps: func(at func(int) time.Time) {
				capA.start()
				capA.stop(at(before))
				more.stop(at(stopped))
			},
			listedAt: after, wantCompleted: []recordSummary{ended(capA, KindVM, before)},
		},
		{
			name: "ends by itself with the counters of the last listing",
			steps: func(at func(int) time.Time) {
				capA.start()
				VMCaptures(testExp, []mm.Capture{more.row()}, at(before), nil)
			},
			listedAt: after, wantCompleted: []recordSummary{ended(more, KindVM, after)},
		},
		{
			name: "listed without a format",
			steps: func(at func(int) time.Time) {
				capA.start()

				row := capA.row()
				row.Format = ""
				VMCaptures(testExp, []mm.Capture{row}, at(before), nil)
			},
			listedAt: after, wantCompleted: []recordSummary{ended(capA, KindVM, after)},
		},
		{
			name:     "the listing fails",
			steps:    func(func(int) time.Time) { capA.start() },
			listErr:  errListing,
			listedAt: after, wantRunning: []recordSummary{unread(capA)},
		},
		{
			name:     "the listing fails for one host",
			steps:    func(func(int) time.Time) { capB.start(); recordCapture{vm: "a", iface: 1, file: y}.start() },
			listed:   []mm.Capture{{VM: "a", Interface: 2, Filepath: testExp + "/files/" + y, Format: "pcapng"}, capB.row()},
			listErr:  errListing,
			listedAt: after,
			wantRunning: []recordSummary{
				unread(recordCapture{vm: "a", iface: 1, file: y}), runs(recordCapture{vm: "a", iface: 2, file: y}, ""),
				runs(capB, KindVM),
			},
		},
		{
			name:     "listed before its start returned",
			steps:    func(func(int) time.Time) { capA.start() },
			listedAt: -after, wantRunning: []recordSummary{unread(capA)},
		},
		{
			name: "completed captures in order",
			steps: func(at func(int) time.Time) {
				capB.start()
				capB.stop(at(stopped))

				for _, c := range []recordCapture{{vm: "a", iface: 1, file: y}, {vm: "a", iface: 0, file: "z.pcapng"}} {
					c.start()
					c.stop(at(stopped))
				}
			},
			listedAt: after,
			wantCompleted: []recordSummary{
				ended(recordCapture{vm: "a", iface: 0, file: "z.pcapng"}, KindVM, stopped),
				ended(recordCapture{vm: "a", iface: 1, file: y}, KindVM, stopped),
				ended(capB, KindVM, stopped),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useFilesDir(t, x, y, "z.pcapng")
			useExperiment(t, false)
			useHeadnode(t)

			began := time.Now()
			at := func(seconds int) time.Time { return began.Add(time.Duration(seconds) * time.Second) }

			summaries := func(captures []VMCapture) []recordSummary {
				got := make([]recordSummary, 0, len(captures))

				for _, c := range captures {
					s := recordSummary{
						VM: c.VM, Interface: c.Interface, File: c.File, Kind: c.Kind, Started: !c.Start.IsZero(),
						Format: c.Format, Packets: c.Packets,
					}
					if !c.Stop.IsZero() {
						s.Stop = int(c.Stop.Sub(began).Seconds())
					}

					got = append(got, s)
				}

				return got
			}

			tt.steps(at)

			running, completed := VMCaptures(testExp, tt.listed, at(tt.listedAt), tt.listErr)

			if diff := cmp.Diff(tt.wantRunning, summaries(running), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("VMCaptures() running mismatch (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(tt.wantCompleted, summaries(completed), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("VMCaptures() completed mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A completed capture leaves the record once the head node no longer has its file; that of a VM on another host stays.
func TestRecordedVMCaptureFileGone(t *testing.T) { //nolint:paralleltest // shares the record
	files := useFilesDir(t, "a.pcapng")
	useExperiment(t, false)
	useHeadnode(t)

	start := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)

	RecordVMCaptureStart(testExp, startOf(KindVM, "EXP_1", "compute1", 0, "a.pcapng", start))
	RecordVMCaptureStart(testExp, startOf(KindVM, "EXP_2", "compute2", 1, "remote.pcapng", start))
	RecordVMCaptureStop(testExp, "a", nil, nil, start.Add(time.Second))

	if err := os.Remove(filepath.Join(files, "a.pcapng")); err != nil {
		t.Fatal(err)
	}

	_, completed := VMCaptures(testExp, nil, time.Now(), nil)

	got := make([]string, 0, len(completed))
	for _, c := range completed {
		got = append(got, c.File)
	}

	if diff := cmp.Diff([]string{"remote.pcapng"}, got); diff != "" {
		t.Errorf("VMCaptures() completed files mismatch (-want +got):\n%s", diff)
	}
}

// The record drops an experiment's captures when it stops (Forget, which its stop hook calls), when it no longer runs,
// and when it runs again.
func TestRecordedVMCapturesEndWithTheRun(t *testing.T) { //nolint:paralleltest // shares the record
	useFilesDir(t, "a.pcapng")
	useExperiment(t, false)
	useHeadnode(t)

	start := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)

	completedCount := func() int {
		t.Helper()

		_, completed := VMCaptures(testExp, nil, time.Now(), nil)

		return len(completed)
	}

	record := func() {
		RecordVMCaptureStart(testExp, startOf(KindVM, "EXP_1", "compute1", 0, "a.pcapng", start))
		RecordVMCaptureStop(testExp, "a", nil, nil, start.Add(time.Second))
	}

	record()

	if n := completedCount(); n != 1 {
		t.Fatalf("VMCaptures() completed = %d, want 1 before the stop", n)
	}

	Forget(testExp)

	if n := completedCount(); n != 0 {
		t.Errorf("VMCaptures() completed after Forget = %d, want 0", n)
	}

	record()
	restartExperiment(t, "2026-11-30T15:00:00Z")

	if n := completedCount(); n != 0 {
		t.Errorf("VMCaptures() completed in the next run = %d, want 0", n)
	}

	record()
	restartExperiment(t, "")

	if running, completed := VMCaptures(testExp, nil, time.Now(), nil); len(running)+len(completed) != 0 {
		t.Errorf("VMCaptures() of a stopped experiment = %v, %v, want none", running, completed)
	}

	restartExperiment(t, "2026-11-30T15:00:00Z")

	if n := completedCount(); n != 0 {
		t.Errorf("VMCaptures() completed after the experiment stopped = %d, want 0", n)
	}
}

// A capture that phenix stops but did not record, as one that the CLI started, completes without a kind or a start.
func TestRecordedVMCaptureStopOfUnrecorded(t *testing.T) { //nolint:paralleltest // shares the record
	useFilesDir(t, "cli.pcapng")
	useExperiment(t, false)
	useHeadnode(t)

	stop := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
	row := listedRow(0, "cli.pcapng", 3)

	RecordVMCaptureStop(testExp, "a", nil, []mm.Capture{row, {VM: "b", Interface: 0, Filepath: "x.pcap"}}, stop)

	_, completed := VMCaptures(testExp, nil, time.Now(), nil)

	done := row
	done.State = "stopped"

	want := []VMCapture{{Capture: done, File: "cli.pcapng", Stop: stop}}
	if diff := cmp.Diff(want, completed); diff != "" {
		t.Errorf("VMCaptures() completed mismatch (-want +got):\n%s", diff)
	}
}

// The completed capture of a stop that phenix did not record has no known host, so the head node's lack of its file
// does not drop it: the file can be on the compute node of the VM.
func TestRecordedVMCaptureStopOfUnrecordedRemote(t *testing.T) { //nolint:paralleltest // shares the record
	useFilesDir(t)
	useExperiment(t, false)
	useHeadnode(t)

	RecordVMCaptureStop(testExp, "a", nil, []mm.Capture{listedRow(0, "remote.pcapng", 3)}, time.Now())

	_, completed := VMCaptures(testExp, nil, time.Now(), nil)
	if len(completed) != 1 || completed[0].File != "remote.pcapng" {
		t.Errorf("VMCaptures() completed = %+v, want remote.pcapng", completed)
	}
}

// brokenStore is a fakeStore whose reads fail while broken is set.
type brokenStore struct {
	*fakeStore

	broken atomic.Bool
}

var errStoreRead = errors.New("store read failed")

func (s *brokenStore) Get(cfg *store.Config) error {
	if s.broken.Load() {
		return errStoreRead
	}

	return s.fakeStore.Get(cfg)
}

// A failed read of the experiment keeps the record: a listing then gives no completed captures, and a start or stop
// goes to the run that the record has.
func TestRecordedVMCapturesKeptOnStoreError(t *testing.T) { //nolint:paralleltest // shares the record
	useFilesDir(t, "a.pcapng", "b.pcapng")
	useExperiment(t, false)
	useHeadnode(t)

	fake, ok := store.DefaultStore.(*fakeStore)
	if !ok {
		t.Fatal("the store is not a fakeStore")
	}

	broken := &brokenStore{fakeStore: fake}
	store.DefaultStore = broken //nolint:reassign // useExperiment restores the default

	start := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)

	RecordVMCaptureStart(testExp, startOf(KindVM, "EXP_1", "compute1", 0, "a.pcapng", start))
	RecordVMCaptureStop(testExp, "a", new(int), nil, start.Add(time.Second))

	broken.broken.Store(true)

	if _, completed := VMCaptures(testExp, nil, time.Now(), nil); len(completed) != 0 {
		t.Errorf("VMCaptures() completed while the store fails = %v, want none", completed)
	}

	RecordVMCaptureStart(testExp, startOf(KindVLAN, "EXP_2", "compute1", 1, "b.pcapng", start))

	broken.broken.Store(false)

	running, completed := VMCaptures(testExp, []mm.Capture{listedRow(1, "b.pcapng", 1)}, time.Now(), nil)

	if len(completed) != 1 || completed[0].File != "a.pcapng" {
		t.Errorf("VMCaptures() completed after the store recovers = %+v, want a.pcapng", completed)
	}

	if len(running) != 1 || running[0].Kind != KindVLAN {
		t.Errorf("VMCaptures() running after the store recovers = %+v, want b.pcapng of kind %s", running, KindVLAN)
	}
}

// An experiment keeps at most maxCompleted completed captures: the first stops go first.
func TestRecordedVMCapturesBound(t *testing.T) { //nolint:paralleltest // shares the record
	names := make([]string, 0, maxCompleted+2)
	for i := range maxCompleted + 2 {
		names = append(names, strconv.Itoa(i)+".pcapng")
	}

	useFilesDir(t, names...)
	useExperiment(t, false)
	useHeadnode(t)

	start := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)

	for i, name := range names {
		RecordVMCaptureStart(testExp, startOf(KindVM, "EXP_1", "compute1", 0, name, start))
		RecordVMCaptureStop(testExp, "a", nil, nil, start.Add(time.Duration(i)*time.Second))
	}

	if got := len(vmRecord.runs[testExp].captures); got != maxCompleted {
		t.Errorf("recorded captures after the stops = %d, want %d", got, maxCompleted)
	}

	_, completed := VMCaptures(testExp, nil, time.Now(), nil)
	if len(completed) != maxCompleted {
		t.Fatalf("VMCaptures() completed = %d, want %d", len(completed), maxCompleted)
	}

	for _, c := range completed {
		if c.File == "0.pcapng" || c.File == "1.pcapng" {
			t.Errorf("VMCaptures() completed has %s, which stopped first", c.File)
		}
	}
}

// Starts, stops and listings from many goroutines keep the record whole (run with -race).
func TestRecordedVMCapturesConcurrent(t *testing.T) { //nolint:paralleltest // shares the record
	const workers = 8

	names := make([]string, 0, workers)
	for i := range workers {
		names = append(names, strconv.Itoa(i)+".pcapng")
	}

	useFilesDir(t, names...)
	useExperiment(t, false)
	useHeadnode(t)

	var wg sync.WaitGroup

	for i, name := range names {
		wg.Add(2)

		go func() {
			defer wg.Done()

			RecordVMCaptureStart(testExp, startOf(KindVLAN, "EXP_1", "compute1", i, name, time.Now()))

			iface := i
			RecordVMCaptureStop(testExp, "a", &iface, nil, time.Now())
		}()

		go func() {
			defer wg.Done()

			VMCaptures(testExp, nil, time.Now(), errListing)
		}()
	}

	wg.Wait()

	_, completed := VMCaptures(testExp, nil, time.Now(), errListing)
	if len(completed) != workers {
		t.Errorf("VMCaptures() completed = %d, want %d", len(completed), workers)
	}
}
