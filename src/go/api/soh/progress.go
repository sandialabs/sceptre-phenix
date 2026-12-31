package soh

import (
	"slices"
	"sync"
	"time"

	"phenix/app"
)

// operationSOH is the operation of the progress reports of a soh run.
const operationSOH = "soh"

// The phases of a soh run, in run order. Each one is named as the check of
// the `checks` run metadata that enables it, and phaseDone ends a run.
const (
	phaseNetworkConfig = "network-config"
	phaseReachability  = "reachability"
	phaseFiles         = "files"
	phaseFilesAbsent   = "files-absent"
	phaseServices      = "services"
	phaseProcesses     = "processes"
	phasePorts         = "ports"
	phaseDocker        = "docker"
	phaseCustom        = "custom"
	phaseCPULoad       = "cpu-load"
	phaseFlows         = "flows"
	phaseDone          = "done"
)

// progressMinGap is the least time between two reports of one phase.
const progressMinGap = 250 * time.Millisecond

// progressReporter reports how far a soh run is. Each phase counts its units
// of work: total grows when one starts and done when one ends. The percent of
// a report never falls below the percent of the report before it. A nil
// reporter reports nothing.
type progressReporter struct {
	mu sync.Mutex

	send    app.ProgressFunc
	persist func(app.RunProgress) // stores the report of each phase change; nil stores nothing
	phases  []string
	now     func() time.Time
	minGap  time.Duration

	current  app.RunProgress
	index    int
	lastSent time.Time
	floor    float64 // the percent of the last report sent
	finished bool
}

// newProgressReporter returns a reporter of a run of phases that checks
// hosts, or every host when hosts is empty.
func newProgressReporter(
	send app.ProgressFunc, persist func(app.RunProgress), phases, hosts []string,
) *progressReporter {
	return &progressReporter{ //nolint:exhaustruct // the state starts empty
		send:    send,
		persist: persist,
		phases:  phases,
		now:     time.Now,
		minGap:  progressMinGap,
		current: app.RunProgress{Operation: operationSOH, Hosts: hosts}, //nolint:exhaustruct // no phase yet
	}
}

// begin starts phase with total units of work, reports it and stores it.
func (r *progressReporter) begin(phase string, total int) {
	if r == nil {
		return
	}

	r.mu.Lock()

	if i := slices.Index(r.phases, phase); i >= 0 {
		r.index = i
	}

	r.current.Phase, r.current.Done, r.current.Total = phase, 0, max(total, 0)
	report := r.reportLocked(true)

	r.mu.Unlock()

	if r.persist != nil {
		r.persist(report)
	}
}

// started counts one more unit of work in the phase.
func (r *progressReporter) started() {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.current.Total++
	r.reportLocked(false)
}

// add counts n more units of work of the phase as done, at most its total.
func (r *progressReporter) add(n int) {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.current.Done = min(r.current.Done+n, r.current.Total)
	r.reportLocked(false)
}

// finish reports that the run completed.
func (r *progressReporter) finish() {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.current.Phase, r.current.Done, r.current.Total = phaseDone, 0, 0
	r.finished = true
	r.reportLocked(true)
}

// isFinished tells if finish was called.
func (r *progressReporter) isFinished() bool {
	if r == nil {
		return false
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	return r.finished
}

// snapshot is the report of the run as it is now, sent or not.
func (r *progressReporter) snapshot() app.RunProgress {
	if r == nil {
		return app.RunProgress{}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	p := r.current
	p.Percent = max(r.percentLocked(), r.floor)

	return p
}

// percentLocked is the share of the run done, from the phase index and the
// work done in the phase, in [0,1].
func (r *progressReporter) percentLocked() float64 {
	if r.finished {
		return 1
	}

	if len(r.phases) == 0 {
		return 0
	}

	phase := float64(min(r.current.Done, r.current.Total)) / float64(max(r.current.Total, 1))

	return min(max((float64(r.index)+phase)/float64(len(r.phases)), 0), 1)
}

// reportLocked sends the report of the run when force is set or minGap has
// passed since the last report, and returns it.
func (r *progressReporter) reportLocked(force bool) app.RunProgress {
	p := r.current
	p.Percent = max(r.percentLocked(), r.floor)

	now := r.now()
	if !force && now.Sub(r.lastSent) < r.minGap {
		return p
	}

	r.lastSent, r.floor = now, p.Percent

	if r.send != nil {
		r.send(p)
	}

	return p
}
