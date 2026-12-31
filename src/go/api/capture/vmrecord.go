package capture

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"phenix/api/experiment"
	"phenix/store"
	"phenix/util/mm"
)

// The kinds of VM interface capture that phenix starts.
const (
	KindVM     = "vm"     // one interface of one VM
	KindVLAN   = "vlan"   // each interface on a VLAN
	KindSubnet = "subnet" // each interface in a subnet
)

// maxCompleted is how many completed VM interface captures one experiment keeps; the oldest stop goes first.
const maxCompleted = 500

// VMCapture is a VM interface capture with what phenix knows of it: the kind of start, the alias of the VLAN of the
// interface, the file relative to the experiment's files directory, the host of the VM, and when the capture started
// and stopped. Kind and Start are empty for a capture that this process did not start; Stop is zero while it runs.
type VMCapture struct {
	mm.Capture

	Kind  string
	VLAN  string
	File  string
	Host  string
	Start time.Time
	Stop  time.Time
}

// key tells one capture from another: its VM, interface and file.
func (c VMCapture) key() string {
	return c.VM + ":" + strconv.Itoa(c.Interface) + ":" + c.File
}

// recordedCapture is a VM interface capture in the record, with when its start returned.
type recordedCapture struct {
	VMCapture

	recorded time.Time
}

// overwrittenBy reports whether c completed and lost its file to a later capture that writes to file.
func (c recordedCapture) overwrittenBy(file string) bool {
	return !c.Stop.IsZero() && c.File != "" && c.File == file
}

// vmCaptureRecord holds the VM interface captures that phenix started, by experiment, running and completed. minimega
// forgets a VM capture when it stops, so without this record a stopped capture leaves the list. The record is in
// memory only: a restart of phenix, or a start or stop from another phenix process, is not in it.
type vmCaptureRecord struct {
	mu   sync.Mutex
	runs map[string]vmCaptureRun
}

// vmCaptureRun is the recorded captures of one run of an experiment, in start order.
type vmCaptureRun struct {
	start    string // the experiment's start time, which tells one run from the next
	captures []recordedCapture
}

var vmRecord vmCaptureRecord //nolint:gochecknoglobals // one record for the process

// runStart returns the start time of the run of exp, and whether exp runs. An experiment that does not exist does not
// run; the error is that of another failed read of exp.
func runStart(exp string) (string, bool, error) {
	stored, running, err := runningExperiment(exp)
	if errors.Is(err, store.ErrNotExist) {
		return "", false, nil
	}

	if err != nil || !running {
		return "", false, err
	}

	return stored.Status.StartTime(), true, nil
}

// RecordVMCaptureStart records that phenix started the VM interface capture c of exp. Its file is the base of
// c.Filepath in the experiment's files directory. It replaces a recorded capture with the same VM, interface and file,
// and the completed captures of any VM into that file. When exp cannot be read, the capture goes to the run that the
// record has of exp, and is not recorded without one.
func RecordVMCaptureStart(exp string, c VMCapture) {
	run, _, err := runStart(exp)

	vmRecord.start(exp, run, err == nil, c, time.Now())
}

// runOf is the record of exp for the run that started at run, a new one for another run. When known is false, the
// run is not known: it is the run that the record has, and ok is false when it has none.
func (r *vmCaptureRecord) runOf(exp, run string, known bool) (vmCaptureRun, bool) {
	captures, ok := r.runs[exp]
	if !known {
		return captures, ok
	}

	if captures.start != run {
		captures = vmCaptureRun{start: run, captures: nil}
	}

	return captures, true
}

// start records the capture c of the run of exp that started at run (see runOf for known); its start returned at
// recorded.
func (r *vmCaptureRecord) start(exp, run string, known bool, c VMCapture, recorded time.Time) {
	c.File, _ = experiment.CaptureFile(exp, c.Filepath)
	c.Stop = time.Time{}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.runs == nil {
		r.runs = make(map[string]vmCaptureRun)
	}

	captures, ok := r.runOf(exp, run, known)
	if !ok {
		return
	}

	key := c.key()
	captures.captures = slices.DeleteFunc(captures.captures, func(o recordedCapture) bool {
		return o.key() == key || o.overwrittenBy(c.File)
	})
	captures.captures = append(captures.captures, recordedCapture{VMCapture: c, recorded: recorded})

	r.runs[exp] = captures
}

// RecordVMCaptureStop records that phenix stopped the running captures of the VM vm of exp at at: the one on the
// interface iface, or each one when iface is nil. last are the VM's captures as minimega listed them before the stop:
// they give the counters of the completed captures, and a stopped capture that the record does not have is added
// without a kind or a start, in place of the completed captures into its file. When exp cannot be read, the stop goes
// to the run that the record has of exp.
func RecordVMCaptureStop(exp, vm string, iface *int, last []mm.Capture, at time.Time) {
	run, _, err := runStart(exp)

	vmRecord.stop(exp, run, err == nil, vm, iface, last, at)
}

// stop is RecordVMCaptureStop for the run of exp that started at run (see runOf for known).
func (r *vmCaptureRecord) stop(exp, run string, known bool, vm string, iface *int, last []mm.Capture, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.runs == nil {
		r.runs = make(map[string]vmCaptureRun)
	}

	captures, ok := r.runOf(exp, run, known)
	if !ok {
		return
	}

	stopped := func(vmName string, i int) bool { return vmName == vm && (iface == nil || i == *iface) }

	for _, l := range last {
		if !stopped(l.VM, l.Interface) {
			continue
		}

		file, _ := experiment.CaptureFile(exp, l.Filepath)
		c := VMCapture{Capture: l, File: file} //nolint:exhaustruct // not started by this process
		key := c.key()

		i := slices.IndexFunc(captures.captures, func(o recordedCapture) bool { return o.key() == key })
		if i < 0 {
			captures.captures = slices.DeleteFunc(captures.captures, func(o recordedCapture) bool {
				return o.overwrittenBy(file)
			})
			captures.captures = append(captures.captures, recordedCapture{VMCapture: c, recorded: at})

			continue
		}

		if captures.captures[i].Stop.IsZero() {
			captures.captures[i].Capture = counters(captures.captures[i].Capture, l)
		}
	}

	for i, c := range captures.captures {
		if c.Stop.IsZero() && stopped(c.VM, c.Interface) {
			captures.captures[i] = completed(c, at)
		}
	}

	if len(captures.captures) == 0 {
		return
	}

	r.runs[exp] = trimCompleted(captures)
}

// counters is the capture c with the path, ID, state, format, counters and error that minimega listed for it in l. A
// format that l does not give stays.
func counters(c, l mm.Capture) mm.Capture {
	format := c.Format

	c.Filepath, c.ID, c.State, c.Format = l.Filepath, l.ID, l.State, l.Format
	c.Packets, c.KDrops, c.Size, c.Error = l.Packets, l.KDrops, l.Size, l.Error

	if c.Format == "" {
		c.Format = format
	}

	return c
}

// completed is the capture c, completed at at, in the stopped state unless minimega gave another end.
func completed(c recordedCapture, at time.Time) recordedCapture {
	c.Stop = at

	if c.State == "" || c.State == "running" {
		c.State = stateStopped
	}

	return c
}

// trimCompleted drops the completed captures of run that stopped first, past maxCompleted.
func trimCompleted(run vmCaptureRun) vmCaptureRun {
	var done []int

	for i, c := range run.captures {
		if !c.Stop.IsZero() {
			done = append(done, i)
		}
	}

	over := len(done) - maxCompleted
	if over <= 0 {
		return run
	}

	slices.SortStableFunc(done, func(a, b int) int { return run.captures[a].Stop.Compare(run.captures[b].Stop) })

	drop := make(map[int]bool, over)
	for _, i := range done[:over] {
		drop[i] = true
	}

	kept := make([]recordedCapture, 0, len(run.captures)-over)

	for i, c := range run.captures {
		if !drop[i] {
			kept = append(kept, c)
		}
	}

	run.captures = kept

	return run
}

// VMCaptures returns the running VM interface captures of exp, sorted by VM, interface and file, and the completed ones
// that the record keeps for the run of exp, sorted by VM, interface and start. listed are the captures that minimega
// gave for a listing that began at listedAt, and listErr is the error of that listing. The listing tells only of what
// came before it:
//
//   - A listed capture runs, with what the record knows of it, unless the record has its stop at listedAt or later.
//   - A recorded capture that is not listed ended when its start returned before listedAt: it completes at listedAt.
//     Else, or when listErr is not nil, it runs.
//   - A completed capture leaves the record when the head node no longer has its file, or when another capture writes to
//     its file: one that phenix starts, or one listed after the stop.
//
// The record of exp ends when exp no longer runs or runs again. When exp cannot be read, the record is kept, and the
// listed captures return without it.
func VMCaptures(exp string, listed []mm.Capture, listedAt time.Time, listErr error) ([]VMCapture, []VMCapture) {
	run, running, err := runStart(exp)
	if !running {
		if err == nil {
			vmRecord.forget(exp)
		}

		return enrich(exp, vmCaptureRun{start: "", captures: nil}, listed), []VMCapture{}
	}

	return vmRecord.merge(exp, run, listed, listedAt, listErr == nil)
}

// enrich is the captures that minimega listed for exp, with what run knows of each.
func enrich(exp string, run vmCaptureRun, listed []mm.Capture) []VMCapture {
	byKey := make(map[string]VMCapture, len(run.captures))
	for _, c := range run.captures {
		byKey[c.key()] = c.VMCapture
	}

	captures := make([]VMCapture, 0, len(listed))

	for _, l := range listed {
		file, _ := experiment.CaptureFile(exp, l.Filepath)
		c := VMCapture{Capture: l, File: file} //nolint:exhaustruct // the record gives the rest

		if recorded, ok := byKey[c.key()]; ok && recorded.Stop.IsZero() {
			c.Kind, c.VLAN, c.Host, c.Start = recorded.Kind, recorded.VLAN, recorded.Host, recorded.Start
		}

		captures = append(captures, c)
	}

	slices.SortFunc(captures, compareRunning)

	return captures
}

// compareRunning orders running captures by VM, interface and file.
func compareRunning(a, b VMCapture) int {
	return cmp.Or(cmp.Compare(a.VM, b.VM), cmp.Compare(a.Interface, b.Interface), cmp.Compare(a.File, b.File))
}

// merge is VMCaptures for the run of exp that started at run. complete is whether the listing has every capture that
// minimega ran at listedAt.
func (r *vmCaptureRecord) merge(
	exp, run string, listed []mm.Capture, listedAt time.Time, complete bool,
) ([]VMCapture, []VMCapture) {
	r.mu.Lock()
	defer r.mu.Unlock()

	captures, ok := r.runs[exp]
	if ok && captures.start != run {
		delete(r.runs, exp)

		captures, ok = vmCaptureRun{start: run, captures: nil}, false
	}

	running := enrich(exp, captures, listed)

	if !ok {
		return running, []VMCapture{}
	}

	live := make(map[string]mm.Capture, len(running))
	writing := make(map[string]bool, len(running))

	for _, c := range running {
		live[c.key()] = c.Capture
		writing[c.File] = true
	}

	captures.captures = slices.DeleteFunc(captures.captures, func(c recordedCapture) bool {
		return !c.Stop.IsZero() && ((writing[c.File] && c.Stop.Before(listedAt)) || !fileExists(exp, c.VMCapture))
	})

	for i, c := range captures.captures {
		l, isListed := live[c.key()]

		switch {
		case !c.Stop.IsZero() && isListed:
			// the listing is older than the stop
			running = slices.DeleteFunc(running, func(o VMCapture) bool { return o.key() == c.key() })
		case !c.Stop.IsZero():
		case isListed:
			captures.captures[i].Capture = counters(c.Capture, l)
		case complete && c.recorded.Before(listedAt):
			captures.captures[i] = completed(c, listedAt)
		default:
			running = append(running, c.VMCapture)
		}
	}

	slices.SortFunc(running, compareRunning)

	captures = trimCompleted(captures)

	done := []VMCapture{}

	for _, c := range captures.captures {
		if !c.Stop.IsZero() {
			done = append(done, c.VMCapture)
		}
	}

	if len(captures.captures) == 0 {
		delete(r.runs, exp)
	} else {
		r.runs[exp] = captures
	}

	slices.SortFunc(done, func(a, b VMCapture) int {
		return cmp.Or(cmp.Compare(a.VM, b.VM), cmp.Compare(a.Interface, b.Interface), a.Start.Compare(b.Start),
			cmp.Compare(a.File, b.File))
	})

	return running, done
}

// fileExists reports whether the file of the completed capture c of exp is still there. The head node tells for a
// capture of a VM on the head node; the file of a VM on another host is on that host, which it does not ask. A capture
// that this process did not start has no known host, so its file is not asked about either.
func fileExists(exp string, c VMCapture) bool {
	if c.File == "" {
		return false
	}

	if c.Host == "" && c.Start.IsZero() {
		return true
	}

	if c.Host != "" && !mm.IsHeadnode(c.Host) {
		return true
	}

	return experiment.LocalFileExists(exp, c.File)
}

// forget drops the VM interface captures that the record holds for exp.
func (r *vmCaptureRecord) forget(exp string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.runs, exp)
}
