package mm

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/util/common"
	"phenix/util/mm/mmcli"
	"phenix/util/mm/mmtest"
	"phenix/util/plog/plogtest"
)

// StartVNCRecording makes the folder of the file on RecordingHost, then sends the record command, with the size limit
// for a screen recording when minimega can limit it. It sends nothing for a value that minimega would not take as
// written, and no record command after a failed mkdir.
func TestStartVNCRecording(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	const (
		screen   = "exp/files/recordings/web.fb"
		keyboard = "exp/files/recordings/web.kb"
	)

	mkdir := "shell mkdir -p " + common.PhenixBase + "/images/exp/files/recordings"
	pauses := mmtest.VersionWithRecordingPause

	for name, tc := range map[string]struct {
		answer  string // minimega's version answer
		opts    []Option
		failing string // the base of the command minimega fails, "" for none
		want    []string
		wantErr error
		wantMsg string // a part of the error, "" for none
	}{
		"on the head node": {
			answer: pauses, opts: []Option{RecordingHost("head")},
			want: []string{bare(" " + mkdir), inExp("vnc record fb web " + screen)},
		},
		"on another node": {
			answer: pauses, opts: []Option{RecordingHost("compute1")},
			want: []string{bare("mesh send compute1 " + mkdir), inExp("vnc record fb web " + screen)},
		},
		"no mkdir without a host": {answer: pauses, want: []string{inExp("vnc record fb web " + screen)}},
		"a screen recording with a limit": {
			answer: pauses, opts: []Option{RecordingMaxSize(10240)},
			want: []string{inExp("vnc record fb web " + screen + " maxsize=10240M")},
		},
		"no limit": {
			answer: pauses, opts: []Option{RecordingMaxSize(0)}, want: []string{inExp("vnc record fb web " + screen)},
		},
		"a keyboard recording gets no limit": {
			answer: pauses, opts: []Option{RecordingKind(RecordingKeyboard), RecordingFile(keyboard), RecordingMaxSize(10240)},
			want: []string{inExp("vnc record kb web " + keyboard)},
		},
		"minimega 3.4.0 gets the limit": {
			answer: supportedAnswer, opts: []Option{RecordingMaxSize(10240)},
			want: []string{inExp("vnc record fb web " + screen + " maxsize=10240M")},
		},
		"minimega 3.3.0": {
			answer: unsupportedAnswer, opts: []Option{RecordingHost("head")}, wantErr: ErrRecordingUnsupported,
			wantMsg: "requires minimega 3.4.0 or later; the head node runs 3.3.0",
		},
		"a failed mkdir": {
			answer: pauses, opts: []Option{RecordingHost("compute1")}, failing: "mesh send compute1 " + mkdir,
			want: []string{bare("mesh send compute1 " + mkdir)}, wantErr: errAny, wantMsg: "boom",
		},
		"a failed start": {
			answer: pauses, failing: "vnc record fb web " + screen, want: []string{inExp("vnc record fb web " + screen)},
			wantErr: errAny, wantMsg: "starting the fb recording of VM web in namespace exp: ",
		},
		"a kind minimega lacks": {
			answer: pauses, opts: []Option{RecordingKind("x")}, wantErr: ErrInvalidRecordingOption,
			wantMsg: `recording kind "x" is not fb or kb`,
		},
		"an absolute file": {
			answer: pauses, opts: []Option{RecordingFile("/" + screen)}, wantErr: ErrInvalidRecordingOption,
			wantMsg: "must be a relative path",
		},
		"no file": {
			answer: pauses, opts: []Option{RecordingFile("")}, wantErr: ErrInvalidRecordingOption,
			wantMsg: "must be a relative path",
		},
		"a file with a space": {
			answer: pauses, opts: []Option{RecordingFile("exp/files/a b.fb")}, wantErr: ErrUnsafeArg, wantMsg: "recording file: ",
		},
		"a file minimega expands": {
			answer: pauses, opts: []Option{RecordingFile("exp/files/$HOME/a.fb"), RecordingHost("head")}, wantErr: ErrUnsafeArg,
			wantMsg: "recording file: ",
		},
		"a file minimega fetches": {
			answer: pauses, opts: []Option{RecordingFile("http://a/b.kb")}, wantErr: ErrUnsafeArg, wantMsg: "recording file: ",
		},
		"a VM name with a space": {
			answer: pauses, opts: []Option{VMName("web 1"), RecordingHost("head")}, wantErr: ErrUnsafeArg, wantMsg: "VM name: ",
		},
		"a host that is not a node name": {
			answer: pauses, opts: []Option{RecordingHost("a;b")}, wantErr: ErrInvalidRecordingOption,
			wantMsg: `host "a;b" is not a node name`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
				if cmd.Base == tc.failing {
					return failed("boom")
				}

				return answering(nil)(cmd)
			})
			useMinimegaVersion(t, answered(tc.answer), true)

			opts := append([]Option{
				NS("exp"), VMName("web"), RecordingKind(RecordingScreen), RecordingFile(screen), Context(t.Context()),
			}, tc.opts...)

			err := StartVNCRecording(opts...)
			checkErr(t, "StartVNCRecording()", err, tc.wantErr)

			if tc.wantMsg != "" && (err == nil || !strings.Contains(err.Error(), tc.wantMsg)) {
				t.Errorf("StartVNCRecording() error = %v, want one holding %q", err, tc.wantMsg)
			}

			if diff := cmp.Diff(tc.want, sentRaw(received())); diff != "" {
				t.Errorf("StartVNCRecording() sent commands mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A timeout of the folder gives ErrRecordingNotSent. One of the record command, which minimega can still do, does not.
func TestStartVNCRecordingNotSent(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	for failing, want := range map[string]bool{"mesh send compute1 shell mkdir -p ": true, "vnc record fb web ": false} {
		t.Run(failing, func(t *testing.T) {
			useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
				if strings.HasPrefix(cmd.Base, failing) {
					return failed(mmcli.ErrTimeout.Error())
				}

				return answering(nil)(cmd)
			})
			useMinimegaVersion(t, answered(mmtest.VersionWithRecordingPause), true)

			err := StartVNCRecording(
				NS("exp"), VMName("web"), RecordingKind(RecordingScreen), RecordingFile("exp/files/recordings/web.fb"),
				RecordingHost("compute1"), Context(t.Context()),
			)
			if !errors.Is(err, mmcli.ErrTimeout) || errors.Is(err, ErrRecordingNotSent) != want {
				t.Errorf("StartVNCRecording() error = %v, want %v, and %v: %t", err, mmcli.ErrTimeout, ErrRecordingNotSent, want)
			}
		})
	}
}

// Each call that changes a recording or a playback sends its one command, and nothing for a minimega that cannot do it
// or for a value that minimega would not take as written.
func TestVNCRecordingCommands(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	kind := RecordingKind(RecordingKeyboard)
	play := func(file string) []Option { return []Option{RecordingFile(file)} }

	for name, tc := range map[string]struct {
		call    func(...Option) error
		answer  string // minimega's version answer, "" for mmtest.VersionWithRecordingPause
		opts    []Option
		want    []string
		wantErr error
		wantMsg string // a part of the error, "" for none
	}{
		"stop a keyboard recording": {
			call: StopVNCRecording, opts: []Option{kind}, want: []string{inExp("vnc stop kb web")},
		},
		"stop a screen recording of an older minimega": {
			call: StopVNCRecording, answer: unsupportedAnswer, opts: []Option{RecordingKind(RecordingScreen)},
			want: []string{inExp("vnc stop fb web")},
		},
		"stop of a kind minimega lacks": {
			call: StopVNCRecording, opts: []Option{RecordingKind("x")}, wantErr: ErrInvalidRecordingOption,
		},
		"stop of an unsafe VM name": {
			call: StopVNCRecording, opts: []Option{kind, VMName("web 1")}, wantErr: ErrUnsafeArg, wantMsg: "VM name: ",
		},
		"pause a recording":    {call: PauseVNCRecording, opts: []Option{kind}, want: []string{inExp("vnc pause kb web")}},
		"continue a recording": {call: ContinueVNCRecording, opts: []Option{kind}, want: []string{inExp("vnc continue kb web")}},
		"pause of a kind minimega lacks": {
			call: PauseVNCRecording, opts: []Option{RecordingKind("")}, wantErr: ErrInvalidRecordingOption,
		},
		"pause with minimega 3.3.0": {
			call: PauseVNCRecording, answer: unsupportedAnswer, opts: []Option{kind}, wantErr: ErrRecordingPauseUnsupported,
			wantMsg: "requires minimega 3.6.0 or later; the head node runs 3.3.0",
		},
		"continue with minimega 3.3.0": {
			call: ContinueVNCRecording, answer: unsupportedAnswer, opts: []Option{kind}, wantErr: ErrRecordingPauseUnsupported,
			wantMsg: "requires minimega 3.6.0 or later; the head node runs 3.3.0",
		},
		"start a playback": {
			call: StartVNCPlayback, answer: supportedAnswer, opts: play("exp/files/recordings/a.kb"),
			want: []string{inExp("vnc play web file:exp/files/recordings/a.kb")},
		},
		"start a playback with minimega 3.3.0": {
			call: StartVNCPlayback, answer: unsupportedAnswer, opts: play("exp/files/a.kb"), wantErr: ErrRecordingUnsupported,
		},
		"a playback of an absolute file": {
			call: StartVNCPlayback, opts: play("/etc/a.kb"), wantErr: ErrInvalidRecordingOption,
		},
		"a playback of no file": {call: StartVNCPlayback, opts: play(""), wantErr: ErrInvalidRecordingOption},
		"a playback file with a ?": {
			call: StartVNCPlayback, opts: play("exp/files/a.kb?x"), wantErr: ErrUnsafeArg, wantMsg: "recording file: ",
		},
		"a playback file with a space": {
			call: StartVNCPlayback, opts: play("exp/files/a b.kb"), wantErr: ErrUnsafeArg, wantMsg: "recording file: ",
		},
		"a playback file minimega expands": {
			call: StartVNCPlayback, opts: play("exp/files/$HOME.kb"), wantErr: ErrUnsafeArg, wantMsg: "recording file: ",
		},
		"a playback on an unsafe VM name": {
			call: StartVNCPlayback, opts: append(play("exp/files/a.kb"), VMName("web 1")), wantErr: ErrUnsafeArg,
			wantMsg: "VM name: ",
		},
		"pause a playback":    {call: PauseVNCPlayback, want: []string{inExp("vnc pause web")}},
		"continue a playback": {call: ContinueVNCPlayback, want: []string{inExp("vnc continue web")}},
		"stop a playback":     {call: StopVNCPlayback, want: []string{inExp("vnc stop web")}},
		"stop a playback on an unsafe VM name": {
			call: StopVNCPlayback, opts: []Option{VMName("$HOME")}, wantErr: ErrUnsafeArg, wantMsg: "VM name: ",
		},
	} {
		t.Run(name, func(t *testing.T) {
			received := useFakeMinimega(t, answering(nil))

			answer := tc.answer
			if answer == "" {
				answer = mmtest.VersionWithRecordingPause
			}

			useMinimegaVersion(t, answered(answer), true)

			err := tc.call(append([]Option{NS("exp"), VMName("web"), Context(t.Context())}, tc.opts...)...)
			checkErr(t, "call", err, tc.wantErr)

			if tc.wantMsg != "" && (err == nil || !strings.Contains(err.Error(), tc.wantMsg)) {
				t.Errorf("error = %v, want one holding %q", err, tc.wantMsg)
			}

			if diff := cmp.Diff(tc.want, sentRaw(received())); diff != "" {
				t.Errorf("sent commands mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// An answer of minimega gives the sentinel of its text, and only that one, and keeps the text.
func TestVNCErrors(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	sentinels := []error{ErrRecordingExists, ErrNoRecording, ErrPlaybackExists, ErrNoPlayback, ErrVMNotFound}

	for text, want := range map[string]error{
		"kb recording for web already running":  ErrRecordingExists,
		"fb recording for web already running":  ErrRecordingExists,
		"kb recording web not found":            ErrNoRecording,
		"fb recording web not found":            ErrNoRecording,
		"kb playback web already playing":       ErrPlaybackExists,
		"kb playback not found for web":         ErrNoPlayback,
		"vm not found: recording1":              ErrVMNotFound,
		"fb recording for web already paused":   nil,
		"open /phenix/a.fb: file not found":     nil,
		"dial tcp 10.0.0.1:5901: i/o timed out": nil,
	} {
		t.Run(text, func(t *testing.T) {
			// a second host answers without an error
			useFakeMinimega(t, func(mmtest.Command) []*minicli.Response {
				return []*minicli.Response{mmtest.Text("head", ""), mmtest.Error("compute1", text)}
			})
			useMinimegaVersion(t, answered(mmtest.VersionWithRecordingPause), true)

			recording := []Option{
				NS("exp"), VMName("web"), RecordingKind(RecordingScreen), RecordingFile("exp/files/recordings/a.fb"),
			}

			for name, call := range map[string]func(...Option) error{
				"StartVNCRecording": StartVNCRecording,
				"StopVNCRecording":  StopVNCRecording,
				"StartVNCPlayback":  StartVNCPlayback,
				"StopVNCPlayback":   StopVNCPlayback,
			} {
				err := call(recording...)
				if err == nil || !strings.Contains(err.Error(), text) || !strings.Contains(err.Error(), "of VM web in namespace exp") &&
					!strings.Contains(err.Error(), "on VM web in namespace exp") {
					t.Errorf("%s() error = %v, want one naming VM web and namespace exp and holding %q", name, err, text)
				}

				for _, sentinel := range sentinels {
					if got := errors.Is(err, sentinel); got != (want != nil && errors.Is(want, sentinel)) {
						t.Errorf("%s() errors.Is(%v, %v) = %t, want %t", name, err, sentinel, got, !got)
					}
				}
			}
		})
	}
}

// vncHeader is the header of minimega's vnc listing.
var vncHeader = []string{"name", "type", "time", "filename"} //nolint:gochecknoglobals // a fixed header

func TestGetVNCRecordings(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	const dir = "/phenix/images/exp/files/recordings/"

	seconds := func(n int) *time.Duration {
		d := time.Duration(n) * time.Second

		return &d
	}

	listing := []*minicli.Response{
		mmtest.Tabular("head", vncHeader,
			[]string{"web", "record kb", "1m5s", dir + "web.kb"},
			[]string{"web", "record fb", "FULL", dir + "web.fb"},
			[]string{"web", "playback kb", "9s remaining", "/tmp/minimega/mm_vnc_123"},
			[]string{"ftp", "playback kb", "PAUSED", dir + "b.kb"},
			[]string{"ftp", "record fb", "soon", dir + "ftp.fb"},
		),
		mmtest.Tabular("compute1", vncHeader,
			[]string{"db", "record kb", "PAUSED", dir + "db.kb"},
			[]string{"db", "record fb", "ENDED", dir + "db.fb"},
			[]string{"db", "playback kb", "7s remaining", dir + "a.kb"},
			[]string{"app", "playback kb", "7s", dir + "a.kb"},
			[]string{"app", "stream fb", "7s", dir + "a.fb"},
		),
	}

	web := []VNCRecording{
		{VM: "web", Kind: "fb", State: RecordingFull, Filepath: dir + "web.fb", Host: "head"},
		{VM: "web", Kind: "kb", State: RecordingRuns, Filepath: dir + "web.kb", Host: "head", Elapsed: seconds(65)},
	}

	tests := map[string]struct {
		resps   []*minicli.Response
		opts    []Option
		want    VNCRecordings
		wantErr error
		wantMsg string // a part of the error, "" for none
	}{
		"every state of two hosts": {
			resps: listing,
			want: VNCRecordings{
				Recordings: append([]VNCRecording{
					{VM: "db", Kind: "fb", State: RecordingEnded, Filepath: dir + "db.fb", Host: "compute1"},
					{VM: "db", Kind: "kb", State: RecordingPaused, Filepath: dir + "db.kb", Host: "compute1"},
					{VM: "ftp", Kind: "fb", State: RecordingRuns, Filepath: dir + "ftp.fb", Host: "head"},
				}, web...),
				Playbacks: []VNCPlayback{
					{VM: "app", Filepath: dir + "a.kb", Host: "compute1"},
					{VM: "db", Filepath: dir + "a.kb", Host: "compute1", Remaining: seconds(7)},
					{VM: "ftp", Filepath: dir + "b.kb", Host: "head", Paused: true},
				},
			},
		},
		"one VM, whose paste is not a playback": {
			resps: listing, opts: []Option{VMName("web")}, want: VNCRecordings{Recordings: web},
		},
		"a VM with none": {resps: listing, opts: []Option{VMName("we")}},
		"none":           {resps: []*minicli.Response{mmtest.Tabular("head", vncHeader)}},
		"an error of one of two hosts": {
			resps: []*minicli.Response{listing[0], mmtest.Error("compute1", "timed out")}, wantErr: errAny,
			wantMsg: "listing the VNC recordings of namespace exp: timed out",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			received := useFakeMinimega(t, answeringAll(tc.resps))
			// the listing has no version gate
			useMinimegaVersion(t, answered(unsupportedAnswer), true)

			got, err := GetVNCRecordings(append([]Option{NS("exp"), Context(t.Context())}, tc.opts...)...)
			checkErr(t, "GetVNCRecordings()", err, tc.wantErr)

			if tc.wantMsg != "" && (err == nil || err.Error() != tc.wantMsg) {
				t.Errorf("GetVNCRecordings() error = %v, want %q", err, tc.wantMsg)
			}

			if diff := cmp.Diff(tc.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("GetVNCRecordings() mismatch (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff([]string{inExp("vnc")}, sentRaw(received())); diff != "" {
				t.Errorf("GetVNCRecordings() sent commands mismatch (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("a canceled context", func(t *testing.T) {
		useFakeMinimega(t, answeringAll(listing))

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		if got, err := GetVNCRecordings(NS("exp"), Context(ctx)); !errors.Is(err, context.Canceled) {
			t.Errorf("GetVNCRecordings(canceled) = %+v, %v; want %v", got, err, context.Canceled)
		}
	})

	t.Run("an unknown type is logged", func(t *testing.T) {
		useFakeMinimega(t, answeringAll(listing))

		logs := plogtest.Capture(t)

		if _, err := GetVNCRecordings(NS("exp")); err != nil {
			t.Fatalf("GetVNCRecordings() error = %v", err)
		}

		records := logs.Records(t, plogtest.Message("unexpected vnc row"))
		if len(records) != 1 || records[0]["level"] != "WARN" || records[0]["type"] != "stream fb" {
			t.Errorf("GetVNCRecordings() logged %v, want one warning about the type stream fb", records)
		}
	})
}

// Only a recording that minimega closed is not written any more.
func TestVNCRecordingWriting(t *testing.T) {
	t.Parallel()

	for state, want := range map[string]bool{
		RecordingRuns: true, RecordingPaused: true, RecordingFull: false, RecordingEnded: false, "": true,
	} {
		if got := (VNCRecording{State: state}).Writing(); got != want {
			t.Errorf("VNCRecording{State: %q}.Writing() = %t, want %t", state, got, want)
		}
	}
}
