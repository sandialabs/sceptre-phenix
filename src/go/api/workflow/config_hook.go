package workflow

import (
	"context"
	"fmt"

	"github.com/mitchellh/mapstructure"

	"phenix/api/config"
	"phenix/store"
	"phenix/types"
	v1 "phenix/types/version/v1"
)

func init() { //nolint:gochecknoinits // config hook
	config.RegisterConfigHook(topologyKind, checkConfigHook)
}

// checkConfigHook runs [CheckConfig] at the [config.StageValidate] stage, so
// that config.Check refuses a topology that no experiment could use, as a
// config dry run of a workflow does. At the create and update stages it
// refuses an advanced node setting that [v1.ValidateAdvanced] refuses, so that
// a stored topology never has one. It does nothing at other stages.
func checkConfigHook(_ context.Context, stage string, c *store.Config) error {
	switch stage {
	case config.StageValidate:
		return CheckConfig(*c)
	case "create", "update":
		return checkAdvanced(c)
	}

	return nil
}

// checkAdvanced returns an error that wraps [types.ErrValidationFailed] for
// the first node of the Topology config c with an advanced setting that
// [v1.ValidateTopologyAdvanced] refuses. It accepts a spec that does not
// decode: no experiment can use it, and the schema and [CheckConfig] report it.
func checkAdvanced(c *store.Config) error {
	var spec v1.TopologySpec
	if err := mapstructure.WeakDecode(c.Spec, &spec); err != nil {
		return nil //nolint:nilerr // see the doc comment
	}

	if err := v1.ValidateTopologyAdvanced(&spec); err != nil {
		return fmt.Errorf("%w: topology %q: %w", types.ErrValidationFailed, c.Metadata.Name, err)
	}

	return nil
}
