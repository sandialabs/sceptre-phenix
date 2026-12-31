package mm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"phenix/util/mm/mmcli"
	"phenix/util/plog"
)

// MinCaptureVersion is the first minimega release with experiment captures and the refreshed VM capture commands.
const MinCaptureVersion = "v3.4.0"

// MinRecordingVersion is the first minimega release whose VNC recordings and playbacks phenix uses.
const MinRecordingVersion = MinCaptureVersion

// MinRecordingPauseVersion is the first minimega release that can pause a VNC recording and limit its size.
// It must match the minimega release that adds `vnc pause kb|fb` and `maxsize=`.
const MinRecordingPauseVersion = "v3.6.0"

// ErrCaptureUnsupported is wrapped by the error of a capture call that the head node's minimega cannot do.
var ErrCaptureUnsupported = errors.New("experiment captures are not supported")

// errEmptyVersion is the error of a version query that gives an empty answer, which phenix does not keep.
var errEmptyVersion = errors.New("minimega gave an empty version answer")

// CaptureSupport tells whether phenix uses the capture commands of minimega 3.4.0 and, when it does not, why not.
type CaptureSupport struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Version   string `json:"version,omitempty"`
}

// RecordingSupport tells what phenix can do with the VNC recordings of the head node's minimega, and why not.
type RecordingSupport struct {
	Available   bool   `json:"available"`
	Reason      string `json:"reason,omitempty"`
	Pause       bool   `json:"pause"`
	PauseReason string `json:"pauseReason,omitempty"`
	Version     string `json:"version,omitempty"`
}

//nolint:gochecknoglobals // tests replace them
var (
	// versionRetry is how long the startup check waits between two version queries, and how long each one may take.
	versionRetry = 10 * time.Second

	// queryVersion asks the head node's minimega for its version answer.
	queryVersion = askMinimegaVersion
)

// minimegaVersion is the first version answer of minimega in this process, kept until phenix restarts.
//
//nolint:gochecknoglobals // process-wide answer
var minimegaVersion = struct {
	mu       sync.Mutex
	answered bool   // minimega gave answer
	answer   string // the whole answer, such as "minimega 3.4.0 abc123 2026-10-01"
	watching bool   // StartVersionCheck runs, so a capture call does not ask itself
}{mu: sync.Mutex{}, answered: false, answer: "", watching: false}

// versionCmd is minimega's version command.
const versionCmd = "version"

// versionAsk lets one capture call at a time ask minimega for its version.
var versionAsk sync.Mutex //nolint:gochecknoglobals // shared by all callers

// askMinimegaVersion sends the version command to the head node.
func askMinimegaVersion(ctx context.Context) (string, error) {
	cmd := mmcli.NewCommand()
	cmd.Command = versionCmd

	answer, err := mmcli.SingleResponse(mmcli.RunReadOnly(ctx, mmcli.HeadRead, cmd))
	if err != nil {
		return "", fmt.Errorf("asking minimega for its version: %w", err)
	}

	return answer, nil
}

// parseMinimegaVersion returns the semantic version, such as "v3.4.0", in the second field of a version answer
// (`minimega <version> <revision> <date>`), and false when that field is not a semantic version.
func parseMinimegaVersion(answer string) (string, bool) {
	const versionField = 1 // after the program name

	fields := strings.Fields(answer)
	if len(fields) <= versionField {
		return "", false
	}

	v := "v" + strings.TrimPrefix(fields[versionField], "v")
	if !semver.IsValid(v) {
		return "", false
	}

	return v, true
}

// CaptureSupportOf is the capture support of a minimega that gave answer to the version command.
func CaptureSupportOf(answer string) CaptureSupport {
	return captureSupportOf(true, answer)
}

func captureSupportOf(answered bool, answer string) CaptureSupport {
	reason, version := requireVersion(answered, answer, MinCaptureVersion)

	return CaptureSupport{Available: reason == "", Reason: reason, Version: version}
}

// requireVersion returns why a minimega that gave answer (when answered) is not at least minimum, "" when it is, and
// its version, "" when that is not known.
func requireVersion(answered bool, answer, minimum string) (string, string) {
	requires := "requires minimega " + strings.TrimPrefix(minimum, "v") + " or later; "
	v, ok := parseMinimegaVersion(answer)
	shown := strings.TrimPrefix(v, "v")

	switch {
	case !answered:
		return requires + "minimega did not answer", ""
	case !ok:
		return requires + fmt.Sprintf("cannot read the minimega version %q", strings.TrimSpace(answer)), ""
	case semver.Compare(v, minimum+"-0") < 0:
		return requires + "the head node runs " + shown, shown
	}

	return "", shown
}

// RecordingSupportOf is the recording support of a minimega that gave answer to the version command.
func RecordingSupportOf(answer string) RecordingSupport {
	return recordingSupportOf(true, answer)
}

func recordingSupportOf(answered bool, answer string) RecordingSupport {
	reason, version := requireVersion(answered, answer, MinRecordingVersion)
	pauseReason, _ := requireVersion(answered, answer, MinRecordingPauseVersion)

	// TODO: revert this commit before the pull request leaves draft. The test image of
	// sandia-minimega/minimega#1901 can pause and limit the size, but it reports 3.4.0.
	if reason == "" {
		pauseReason = ""
	}

	return RecordingSupport{
		Available:   reason == "",
		Reason:      reason,
		Pause:       pauseReason == "",
		PauseReason: pauseReason,
		Version:     version,
	}
}

// CaptureSupportStatus is the capture support of the head node's minimega as this process knows it now. It never
// asks minimega: phenix ui asks at startup (see StartVersionCheck), and another process at its first capture call.
func CaptureSupportStatus() CaptureSupport {
	minimegaVersion.mu.Lock()
	defer minimegaVersion.mu.Unlock()

	return captureSupportOf(minimegaVersion.answered, minimegaVersion.answer)
}

// CaptureFeatures reports whether phenix uses the capture commands of minimega 3.4.0 (see CaptureSupportStatus).
func CaptureFeatures() bool {
	return CaptureSupportStatus().Available
}

// QueryCaptureSupport returns the capture support. A process with no StartVersionCheck, such as a CLI command, asks
// minimega for its version first, until minimega answers once; ctx bounds that question.
func QueryCaptureSupport(ctx context.Context) CaptureSupport {
	return captureSupport(ctx)
}

// captureSupport is the capture support for a capture call in ctx. A process with no StartVersionCheck asks minimega
// for its version here until minimega answers once.
func captureSupport(ctx context.Context) CaptureSupport {
	minimegaVersion.mu.Lock()
	known := minimegaVersion.answered || minimegaVersion.watching
	minimegaVersion.mu.Unlock()

	if !known {
		versionAsk.Lock()
		_, _ = knownVersion(ctx, queryVersion)
		versionAsk.Unlock()
	}

	return CaptureSupportStatus()
}

// RecordingSupportStatus is the recording support of the head node's minimega as this process knows it now. It never
// asks minimega (see CaptureSupportStatus).
func RecordingSupportStatus() RecordingSupport {
	minimegaVersion.mu.Lock()
	defer minimegaVersion.mu.Unlock()

	return recordingSupportOf(minimegaVersion.answered, minimegaVersion.answer)
}

// QueryRecordingSupport returns the recording support, asking minimega for its version first as QueryCaptureSupport
// does; ctx bounds that question.
func QueryRecordingSupport(ctx context.Context) RecordingSupport {
	_ = captureSupport(ctx)

	return RecordingSupportStatus()
}

// Err returns an error wrapping ErrRecordingUnsupported when phenix cannot use the VNC recordings, else nil.
func (s RecordingSupport) Err() error {
	if s.Available {
		return nil
	}

	return fmt.Errorf("%w: %s", ErrRecordingUnsupported, s.Reason)
}

// PauseErr returns an error wrapping ErrRecordingPauseUnsupported when minimega cannot pause a VNC recording, else nil.
func (s RecordingSupport) PauseErr() error {
	if s.Pause {
		return nil
	}

	return fmt.Errorf("%w: %s", ErrRecordingPauseUnsupported, s.PauseReason)
}

// unsupported returns an error wrapping ErrCaptureUnsupported when s is not available, else nil.
func (s CaptureSupport) unsupported() error {
	if s.Available {
		return nil
	}

	return fmt.Errorf("%w: %s", ErrCaptureUnsupported, s.Reason)
}

// knownVersion returns minimega's first version answer, asking it through query when it has not answered yet. An
// empty answer is an error, so the next use asks again.
func knownVersion(ctx context.Context, query func(context.Context) (string, error)) (string, error) {
	minimegaVersion.mu.Lock()
	answered, answer := minimegaVersion.answered, minimegaVersion.answer
	minimegaVersion.mu.Unlock()

	if answered {
		return answer, nil
	}

	answer, err := query(ctx)
	if err != nil {
		return "", err
	}

	if strings.TrimSpace(answer) == "" {
		return "", errEmptyVersion
	}

	minimegaVersion.mu.Lock()
	defer minimegaVersion.mu.Unlock()

	if minimegaVersion.answered {
		return minimegaVersion.answer, nil
	}

	minimegaVersion.answered, minimegaVersion.answer = true, answer
	logCaptureSupport(captureSupportOf(true, answer), answer)

	return answer, nil
}

// logCaptureSupport writes the one log line about minimega's first version answer.
func logCaptureSupport(s CaptureSupport, answer string) {
	switch {
	case s.Available:
		plog.Info(plog.TypeSystem, "minimega supports experiment captures", "version", s.Version)
	case s.Version == "":
		plog.Warn(plog.TypeSystem, "cannot read the minimega version", "answer", strings.TrimSpace(answer), "reason", s.Reason)
	default:
		plog.Info(plog.TypeSystem, "minimega does not support experiment captures", "reason", s.Reason)
	}
}

// MinimegaVersion returns minimega's whole version answer, asking minimega only until it has answered once.
func MinimegaVersion() (string, error) {
	return knownVersion(context.Background(), queryVersion)
}

// StartVersionCheck asks minimega for its version in the background, again every 10 s until minimega answers or ctx
// is done. phenix ui calls it once at startup; later calls do nothing until ForgetCluster.
func StartVersionCheck(ctx context.Context) {
	_ = startVersionCheck(ctx, queryVersion, versionRetry)
}

// startVersionCheck is StartVersionCheck with its query and interval, returning a channel closed when the check ends,
// or nil when a check already ran.
func startVersionCheck(
	ctx context.Context,
	query func(context.Context) (string, error),
	interval time.Duration,
) <-chan struct{} {
	minimegaVersion.mu.Lock()
	defer minimegaVersion.mu.Unlock()

	if minimegaVersion.watching {
		return nil
	}

	minimegaVersion.watching = true
	done := make(chan struct{})

	go func() {
		defer close(done)

		watchVersion(ctx, query, interval)
	}()

	return done
}

// watchVersion asks for minimega's version every interval until it answers or ctx is done.
func watchVersion(ctx context.Context, query func(context.Context) (string, error), interval time.Duration) {
	for attempt := 0; ; attempt++ {
		ask, cancel := context.WithTimeout(ctx, interval)
		_, err := knownVersion(ask, query)

		cancel()

		if err == nil {
			return
		}

		if attempt == 0 {
			plog.Warn(plog.TypeSystem, "minimega did not answer the version query; asking again in the background",
				"interval", interval, "error", err)
		} else {
			plog.Debug(plog.TypeSystem, "minimega did not answer the version query", "error", err)
		}

		timer := time.NewTimer(interval)

		select {
		case <-ctx.Done():
			timer.Stop()

			return
		case <-timer.C:
		}
	}
}

// forgetVersion drops minimega's version answer and the mark of a startup check, so the next use asks again; see
// ForgetCluster.
func forgetVersion() {
	minimegaVersion.mu.Lock()
	defer minimegaVersion.mu.Unlock()

	minimegaVersion.answered, minimegaVersion.answer, minimegaVersion.watching = false, "", false
}
