package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"phenix/scheduler"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	v1 "phenix/types/version/v1"
	"phenix/util"
	"phenix/util/common"
	"phenix/util/plog"
	"phenix/util/shell"
)

const (
	ExitSchedule int = 101
)

var (
	UserAppPrefix      = "phenix-app-" //nolint:gochecknoglobals // global constant
	ErrUserAppNotFound = errors.New("user app not found")
)

type UserApp struct {
	options Options
}

func (u *UserApp) Init(opts ...Option) error {
	u.options = NewOptions(opts...)

	return nil
}

func (u UserApp) Name() string {
	return u.options.Name
}

func (u UserApp) Configure(ctx context.Context, exp *types.Experiment) error {
	err := u.shellOut(ctx, ActionConfigure, exp)
	if err != nil {
		return fmt.Errorf("running user app: %w", err)
	}

	return nil
}

func (u UserApp) PreStart(ctx context.Context, exp *types.Experiment) error {
	err := u.shellOut(ctx, ActionPreStart, exp)
	if err != nil {
		return fmt.Errorf("running user app: %w", err)
	}

	return nil
}

func (u UserApp) PostLaunch(ctx context.Context, exp *types.Experiment) error {
	err := u.shellOut(ctx, ActionPostLaunch, exp)
	if err != nil {
		return fmt.Errorf("running user app: %w", err)
	}

	return nil
}

func (u UserApp) PostStart(ctx context.Context, exp *types.Experiment) error {
	err := u.shellOut(ctx, ActionPostStart, exp)
	if err != nil {
		return fmt.Errorf("running user app: %w", err)
	}

	return nil
}

func (u UserApp) Running(ctx context.Context, exp *types.Experiment) error {
	err := u.shellOut(ctx, ActionRunning, exp)
	if err != nil {
		return fmt.Errorf("running user app: %w", err)
	}

	return nil
}

func (u UserApp) Cleanup(ctx context.Context, exp *types.Experiment) error {
	err := u.shellOut(ctx, ActionCleanup, exp)
	if err != nil {
		return fmt.Errorf("running user app: %w", err)
	}

	return nil
}

func (u UserApp) shellOut(ctx context.Context, action Action, exp *types.Experiment) error {
	cmdName := UserAppPrefix + u.options.Name

	if !shell.CommandExists(cmdName) {
		return fmt.Errorf(
			"external user app %s does not exist in your path: %w",
			cmdName,
			ErrUserAppNotFound,
		)
	}

	if err := populateStageRuntime(ctx, exp); err != nil {
		return err
	}

	data, err := json.Marshal(exp)
	if err != nil {
		return fmt.Errorf("marshaling experiment to JSON: %w", err)
	}

	stderrChan := make(chan []byte)
	go plog.ProcessStderrLogs(
		stderrChan,
		plog.TypePhenixApp,
		"app",
		u.options.Name,
		"action",
		action,
		"exp",
		exp.Metadata.Name,
	)

	opts := []shell.Option{
		shell.Command(cmdName),
		shell.Args(string(action)),
		shell.Stdin(data),
		shell.SplitBytes(),
		shell.Env(
			"PHENIX_DIR="+common.PhenixBase,
			"PHENIX_FILES_DIR="+exp.FilesDir(),
			"PHENIX_LOG_LEVEL="+util.GetEnv("PHENIX_LOG_LEVEL", "DEBUG"),
			"PHENIX_LOG_FILE=stderr",
			"PHENIX_DRYRUN="+strconv.FormatBool(u.options.DryRun),
			"PHENIX_STORE_ENDPOINT="+common.StoreEndpoint,
		),
		shell.StreamStderr(stderrChan),
	}

	stdOut, _, err := shell.ExecCommand(ctx, opts...)
	if err != nil {
		var exitErr *exec.ExitError

		// The user app returned a non-zero exit status, so see if it matches any of
		// our special exit codes and handle accordingly.
		if errors.As(err, &exitErr) && exitErr.ExitCode() == ExitSchedule {
			sched := strings.TrimSpace(string(stdOut))

			warnings, err := scheduler.Schedule(ctx, sched, exp.Spec)
			if err != nil {
				return fmt.Errorf("scheduling experiment with %s: %w", sched, err)
			}

			for _, warning := range warnings {
				plog.Warn(plog.TypeSystem, "schedule warning", "exp", exp.Spec.ExperimentName(), "algorithm", sched,
					"warning", warning)
			}

			return u.shellOut(ctx, action, exp)
		}

		return fmt.Errorf("user app %s command %s failed: %w", u.options.Name, cmdName, err)
	}

	// If we make it to this point, then the user app exited with a 0 exit code.
	// If the user app didn't make any modifications, then we don't require it to
	// output an experiment config. So, if there's nothing on STDOUT then just
	// return immediately without error.
	if len(stdOut) == 0 {
		return nil
	}

	result := types.NewExperiment(exp.Metadata)

	if err := json.Unmarshal(stdOut, &result); err != nil {
		return fmt.Errorf("unmarshaling experiment from JSON: %w", err)
	}

	if action == ActionConfigure || action == ActionPreStart || action == ActionCleanup {
		if err := preserveAppHardware(exp.Spec, result.Spec, stdOut); err != nil {
			return fmt.Errorf("applying hardware settings from user app %s: %w", u.options.Name, err)
		}

		setOutputSpec(exp, result.Spec)
	}

	switch action {
	case ActionConfigure, ActionPreStart:
		// These stages only return spec updates.
	case ActionPostLaunch, ActionPostStart, ActionRunning, ActionCleanup:
		if metadata, ok := result.Status.AppStatus()[u.options.Name]; ok {
			exp.Status.SetAppStatus(u.options.Name, metadata)
		}
	}

	return nil
}

// Older apps omit hardware fields their model does not know. An explicit null or empty string clears the field.
// Each KVM node that the app returns then gets the hardware check of a topology node.
func preserveAppHardware(before, after ifaces.ExperimentSpec, output []byte) error {
	input, result := appTopology(before), appTopology(after)
	if input == nil || result == nil {
		return nil
	}

	saved := make(map[string]*v1.Hardware)
	for _, node := range input.NodesF {
		if !appKVMNode(node) || node.HardwareF == nil {
			continue
		}

		if h := node.HardwareF; h.MachineF != "" || h.VGAF != "" {
			saved[node.GeneralF.HostnameF] = h
		}
	}

	var fields struct {
		Spec struct {
			Topology struct {
				Nodes []struct {
					Hardware struct {
						Machine json.RawMessage `json:"machine"`
						VGA     json.RawMessage `json:"vga"`
					} `json:"hardware"`
				} `json:"nodes"`
			} `json:"topology"`
		} `json:"spec"`
	}

	if len(saved) > 0 {
		if err := json.Unmarshal(output, &fields); err != nil {
			return fmt.Errorf("reading hardware field presence: %w", err)
		}
	}

	for i, node := range result.NodesF {
		if !appKVMNode(node) || node.HardwareF == nil {
			continue
		}

		hardware := node.HardwareF

		if old, ok := saved[node.GeneralF.HostnameF]; ok && i < len(fields.Spec.Topology.Nodes) {
			present := fields.Spec.Topology.Nodes[i].Hardware
			if present.Machine == nil {
				hardware.MachineF = old.MachineF
			}

			if present.VGA == nil {
				hardware.VGAF = old.VGAF
			}
		}

		if err := v1.ValidateHardware(hardware.MachineF, hardware.VGAF, node.AdvancedF); err != nil {
			return fmt.Errorf("VM %s: %w", node.GeneralF.HostnameF, err)
		}
	}

	return nil
}

func appTopology(spec ifaces.ExperimentSpec) *v1.TopologySpec {
	if spec == nil {
		return nil
	}

	topo, _ := spec.Topology().(*v1.TopologySpec)

	return topo
}

func appKVMNode(node *v1.Node) bool {
	return node != nil && !node.External() && node.GeneralF != nil && node.GeneralF.HostnameF != "" &&
		(node.GeneralF.VMTypeF == "kvm" || node.GeneralF.VMTypeF == "")
}

// setOutputSpec makes spec, which a user app returned, the spec of exp. It
// keeps the scriptPrepend commands of exp when spec has no such field, because
// an app built with an older phenix drops it. An empty list removes them.
func setOutputSpec(exp *types.Experiment, spec ifaces.ExperimentSpec) {
	if spec != nil && spec.ScriptPrepend() == nil {
		spec.SetScriptPrepend(exp.Spec.ScriptPrepend())
	}

	exp.SetSpec(spec)
}
