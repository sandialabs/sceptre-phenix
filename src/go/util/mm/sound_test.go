package mm

import (
	"sync"
	"testing"

	"github.com/sandia-minimega/minimega/v2/pkg/minicli"

	"phenix/util/mm/mmcli"
	"phenix/util/mm/mmtest"
)

// noSoundOption is the answer of a minimega that has no `vm config sound`.
const noSoundOption = "invalid command: `vm config sound`"

// VMSoundSupported keeps its answer until phenix dials minimega again, and keeps no failure.
func TestVMSoundSupportedCache(t *testing.T) { //nolint:paralleltest // shares the fake minimega
	var (
		mu     sync.Mutex
		answer = []*minicli.Response{mmtest.Error("head", "down")}
	)

	answerWith := func(resps ...*minicli.Response) {
		mu.Lock()
		answer = resps
		mu.Unlock()
	}

	received := useFakeMinimega(t, func(cmd mmtest.Command) []*minicli.Response {
		switch cmd.Base {
		case "vm config sound":
			mu.Lock()
			defer mu.Unlock()

			return answer
		case "break":
			return mmtest.Disconnect()
		}

		return nil
	})

	asked := func() int { return mmtest.Count(received(), "vm config sound") }

	if _, err := (Minimega{}).VMSoundSupported(); err == nil {
		t.Fatal("VMSoundSupported() with minimega failing error = nil, want its error")
	}

	answerWith(mmtest.Text("head", ""))

	for range 2 {
		if got, err := (Minimega{}).VMSoundSupported(); err != nil || !got {
			t.Errorf("VMSoundSupported() = %t, %v; want true", got, err)
		}
	}

	if got := asked(); got != 2 {
		t.Errorf("VMSoundSupported() after a failure, then twice, asked minimega %d times, want 2", got)
	}

	// a lost shared connection, dialed again by the next command
	breaking := mmcli.NewCommand()
	breaking.Command = "break"
	_ = mmcli.ErrorResponse(mmcli.Run(breaking))

	before := mmcli.Redials()

	if err := mmcli.ErrorResponse(mmcli.Run(mmcli.NewCommand())); err != nil {
		t.Fatalf("Run() after a lost connection error = %v", err)
	}

	if mmcli.Redials() == before {
		t.Fatal("mmcli.Redials() did not change after a lost connection was dialed again")
	}

	answerWith(mmtest.Error("head", noSoundOption))

	for range 2 {
		if got, err := (Minimega{}).VMSoundSupported(); err != nil || got {
			t.Errorf("VMSoundSupported() after a redial = %t, %v; want false", got, err)
		}
	}

	if got := asked(); got != 3 {
		t.Errorf("VMSoundSupported() after a redial, then twice, asked minimega %d times in all, want 3", got)
	}
}
