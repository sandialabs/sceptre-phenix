package workflow

import (
	"context"

	"phenix/api/config"
	"phenix/store"
)

func init() { //nolint:gochecknoinits // config hook
	config.RegisterConfigHook(topologyKind, checkConfigHook)
}

// checkConfigHook runs [CheckConfig] at the [config.StageValidate] stage, so
// that config.Check refuses a topology that no experiment could use, as a
// config dry run of a workflow does. It does nothing at other stages.
func checkConfigHook(_ context.Context, stage string, c *store.Config) error {
	if stage != config.StageValidate {
		return nil
	}

	return CheckConfig(*c)
}
