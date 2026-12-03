package mm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"phenix/util/mm/mmcli"
	"phenix/util/plog"
)

const (
	// ccWithFilterPrefix starts a cc command that names its own filter.
	ccWithFilterPrefix = "cc with-filter "
	// helpCCCmd asks minimega for the usage of its cc commands.
	helpCCCmd = "help cc"
)

// ccWithFilter keeps the answer of ccWithFilterSupported until phenix dials
// minimega again (see mmcli.Redials), as minimega may then be another build.
var ccWithFilter struct { //nolint:gochecknoglobals // process-wide cache
	mu        sync.Mutex
	known     bool
	supported bool
	redials   uint64 // mmcli.Redials before the answer was asked for
	// failing is set while the help cannot be read, so that only the first
	// failure of a row is logged as a warning.
	failing bool
}

// ccWithFilterSupported reports whether minimega has the command `cc
// with-filter <filter> ...`, from the usage lines of the head node's `help
// cc`. The command names the filter of one cc command, so it does not use the
// `cc filter` that minimega keeps for a namespace. It keeps an answer until
// phenix dials minimega again, and keeps no failure.
//
// The head node answers for itself alone. A compute node with an older
// minimega rejects the command, which rejectCCWithFilter records.
func ccWithFilterSupported(ctx context.Context) (bool, error) {
	redials := mmcli.Redials()

	ccWithFilter.mu.Lock()
	known, supported := ccWithFilter.known && ccWithFilter.redials == redials, ccWithFilter.supported
	ccWithFilter.mu.Unlock()

	if known {
		return supported, nil
	}

	cmd := mmcli.NewCommand()
	cmd.Command = helpCCCmd

	help, err := mmcli.SingleResponse(mmcli.RunReadOnly(ctx, mmcli.HeadRead, cmd))
	if err != nil {
		return false, fmt.Errorf("reading minimega help for cc: %w", err)
	}

	supported = usageHasCommand(help, "cc", "with-filter")

	ccWithFilter.mu.Lock()
	ccWithFilter.known, ccWithFilter.supported, ccWithFilter.redials = true, supported, redials
	ccWithFilter.failing = false
	ccWithFilter.mu.Unlock()

	return supported, nil
}

// rejectCCWithFilter records that a minimega host rejected a `cc with-filter`
// command, so that ccWithFilterSupported answers false until phenix dials
// minimega again or ForgetCluster.
func rejectCCWithFilter() {
	redials := mmcli.Redials()

	ccWithFilter.mu.Lock()
	ccWithFilter.known, ccWithFilter.supported, ccWithFilter.redials = true, false, redials
	ccWithFilter.mu.Unlock()
}

// ccWithFilterFailing records a failure to read the help and reports whether
// it is the first since the help was last read.
func ccWithFilterFailing() bool {
	ccWithFilter.mu.Lock()
	defer ccWithFilter.mu.Unlock()

	first := !ccWithFilter.failing
	ccWithFilter.failing = true

	return first
}

// forgetCCWithFilter drops the answer ccWithFilterSupported keeps.
func forgetCCWithFilter() {
	ccWithFilter.mu.Lock()
	ccWithFilter.known, ccWithFilter.failing = false, false
	ccWithFilter.mu.Unlock()
}

// isInvalidCommand reports whether err is minimega's answer to a command that
// it does not have.
func isInvalidCommand(err error) bool {
	return err != nil && strings.Contains(err.Error(), "invalid command")
}

// ccCommandWithFilter returns cmd, a cc command that minimega sends to the
// clients matching the cc filter (such as `cc exec hostname`), naming filter
// as its own: `cc with-filter <filter> exec hostname`. A `.preprocess false`
// prefix is kept. It returns false for a command it cannot name a filter in.
func ccCommandWithFilter(cmd, filter string) (string, bool) {
	const noPreprocess = ".preprocess false "

	prefix := ""

	rest, found := strings.CutPrefix(cmd, noPreprocess)
	if found {
		prefix = noPreprocess
	}

	sub, ok := strings.CutPrefix(rest, "cc ")
	if !ok || filter == "" || strings.HasPrefix(sub, "with-filter ") {
		return "", false
	}

	if !plainCCFilter(filter) {
		return "", false
	}

	return prefix + ccWithFilterPrefix + filter + " " + sub, true
}

// plainCCFilter reports whether filter is one id=value pair that minimega
// reads the same way as the argument of `cc with-filter` and as the argument
// of `cc filter`. minimega splits the argument of `cc with-filter` once more
// into pairs, drops a comment from it and does not expand variables in it, so
// a filter with a space, a quote, a backslash, a `#` or a `$` is not plain.
// phenix filters on a UUID or a VM name, which have none of these.
func plainCCFilter(filter string) bool {
	return filter != "" && !strings.ContainsAny(filter, " \t\r\n\"'\\#$")
}

// c2Exec posts the cc commands of one ExecC2Command call for its VM alone.
type c2Exec struct {
	o      c2Options
	target c2Target
	// post runs a cc command for a context on a host and returns the ID
	// minimega answers with, and postErr words its error.
	post    func(ctx context.Context, cmd, host string) (string, error)
	postErr func(cmd string, err error) error
}

// filter is the cc filter that matches the VM alone: by UUID where there is
// one, as `name=` falls through to an implicit tag filter matched against the
// VM name with a plain string compare.
func (e c2Exec) filter() string {
	if e.target.uuid != "" {
		return "uuid=" + e.target.uuid
	}

	return "name=" + e.target.name
}

// exec posts cmd, a cc command such as `cc exec hostname`, for the VM alone
// and returns its ID on the VM's host. Where minimega has `cc with-filter`,
// the command names its filter itself: nothing is set in the namespace, so
// there is no lock to hold and no filter to leave behind, and cc commands
// from other programs neither change the VM this one reaches nor are changed
// by it. Otherwise the filter is set around the command (see setFilterExec).
func (e c2Exec) exec(cmd string) (string, error) {
	named, ok := ccCommandWithFilter(cmd, e.filter())
	if ok {
		supported, err := ccWithFilterSupported(e.o.ctx)
		if err != nil {
			// The filter set around the command works on every minimega.
			logf := plog.Debug
			if ccWithFilterFailing() {
				logf = plog.Warn
			}

			logf(plog.TypeSystem, "cannot tell whether minimega has cc with-filter; setting the cc filter",
				"ns", e.o.ns, "err", err)
		}

		ok = supported
	}

	if !ok {
		return e.setFilterExec(cmd)
	}

	if err := e.o.ctx.Err(); err != nil {
		return "", e.postErr(cmd, err)
	}

	// The context was checked just above. From here the command is not
	// given up on, so that its ID is known and it can be waited on and
	// deleted, as in setFilterExec.
	id, err := e.post(context.WithoutCancel(e.o.ctx), named, e.target.host)

	switch {
	case isInvalidCommand(err):
		// A host with an older minimega than the head node's, or a minimega
		// that changed without a redial. The hosts that took the command hold
		// it for this VM alone, which none of them runs, so it is safe to
		// post the command again with the filter set around it.
		rejectCCWithFilter()

		plog.Warn(plog.TypeSystem, "a minimega host rejected cc with-filter; setting the cc filter from now on",
			"ns", e.o.ns, "vm", e.target.name, "host", e.target.host, "err", err)

		return e.setFilterExec(cmd)
	case errors.Is(err, mmcli.ErrTimeout) || errors.Is(err, mmcli.ErrNoResponse):
		// minimega may yet post the command, for this VM alone. Its ID is
		// not known, so it is not waited on or deleted.
		plog.Warn(plog.TypeSystem, "cc command was not answered and may still run",
			"ns", e.o.ns, "vm", e.target.name, "cmd", cmd, "err", err)

		return "", e.postErr(cmd, err)
	case err != nil:
		return "", e.postErr(cmd, err)
	}

	return postedID(id, cmd, e.target.name)
}

// setFilterExec posts cmd for the VM alone on a minimega without `cc
// with-filter`, by setting the namespace's `cc filter` around it. That filter
// is one setting for the whole namespace, applied to every cc command posted
// while it is set, so the namespace's cc lock is held from setting it until it
// has been cleared again. Left set, it would also keep later unfiltered cc
// commands (such as `phenix mm cc ...`) from reaching any other VM.
func (e c2Exec) setFilterExec(cmd string) (string, error) {
	defer ccLocks.lock(e.o.ns)()

	vm := e.target.name

	c := mmcli.NewNamespacedCommand(e.o.ns)
	c.Command = "cc filter " + e.filter()

	if err := mmcli.ErrorResponse(mmcli.RunContext(e.o.ctx, c)); err != nil {
		return "", fmt.Errorf("setting host filter to %s: %w", vm, err)
	}

	// With the filter set, the command is posted and the filter cleared
	// whatever the call's context says.
	committed := context.WithoutCancel(e.o.ctx)

	id, err := e.post(committed, cmd, e.target.host)
	if errors.Is(err, mmcli.ErrTimeout) || errors.Is(err, mmcli.ErrNoResponse) {
		// minimega may yet post the command. With the filter cleared by
		// then, it would reach every VM.
		plog.Warn(
			plog.TypeSystem,
			"leaving cc filter set after an unanswered cc command",
			"ns", e.o.ns, "vm", vm, "cmd", cmd, "err", err,
		)

		return "", e.postErr(cmd, err)
	}

	c.Command = clearCCFilterCmd

	if clearErr := mmcli.ErrorResponse(mmcli.RunContext(committed, c)); clearErr != nil {
		// Whatever the command's outcome, it was posted with this VM's
		// filter. phenix sets its own filter before each cc command, so
		// only unfiltered commands from elsewhere are affected.
		plog.Error(
			plog.TypeSystem,
			"clearing cc filter",
			"ns", e.o.ns, "vm", vm, "cmd", cmd, "err", clearErr,
		)
	}

	if err != nil {
		return "", e.postErr(cmd, err)
	}

	return postedID(id, cmd, vm)
}
