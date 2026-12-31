package app_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"

	"phenix/app"
	"phenix/util/pubsub"
)

// A periodic app run is announced once, as an error when it failed and as a
// success only when it did not, so a failure is never followed by a success. A
// run that completed with failed checks is a success.
func TestRunResultIsPublishedOnce(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var runErr error

		want := app.TriggerPublication{Experiment: "exp", App: "periodic", State: "success"}

		switch rapid.SampledFrom([]string{"passed", "failed checks", "failed"}).Draw(t, "run") {
		case "failed checks":
			runErr = fmt.Errorf("running the app: %w", app.ErrChecksFailed)
		case "failed":
			runErr = errors.New(rapid.StringN(1, 20, -1).Draw(t, "err"))
			want.State, want.Error = "error", runErr
		}

		ch := pubsub.Subscribe("trigger-app")
		defer pubsub.Unsubscribe("trigger-app", ch)

		done := make(chan struct{})

		go func() {
			defer close(done)

			app.PublishRunResult("exp", "periodic", runErr)
		}()

		got, _ := (<-ch).(app.TriggerPublication)

		select {
		case <-done:
		case extra := <-ch:
			t.Fatalf("published a second time: %+v", extra)
		}

		if diff := cmp.Diff(want, got, cmpopts.EquateErrors()); diff != "" {
			t.Fatalf("publication (-want +got):\n%s", diff)
		}
	})
}
