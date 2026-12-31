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

		exp.SetSpec(result.Spec)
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

// appFields says which of the fields that phenix keeps the output of an app has.
type appFields struct {
	Spec struct {
		Sound    json.RawMessage `json:"sound"`
		Topology struct {
			Sound json.RawMessage `json:"sound"`
			Nodes []struct {
				Hardware appHardwareFields `json:"hardware"`
			} `json:"nodes"`
		} `json:"topology"`
	} `json:"spec"`
}

type appHardwareFields struct {
	Machine json.RawMessage `json:"machine"`
	VGA     json.RawMessage `json:"vga"`
	Sound   json.RawMessage `json:"sound"`
}

// keep gives hardware the value in was of each field that the output left out.
func (present appHardwareFields) keep(hardware, was *v1.Hardware) {
	if present.Machine == nil {
		hardware.MachineF = was.MachineF
	}

	if present.VGA == nil {
		hardware.VGAF = was.VGAF
	}

	if present.Sound == nil {
		hardware.SoundF = was.SoundF
	}
}

// appSavedHardware returns the hardware of each KVM node of input that sets a machine, a vga or a sound, by hostname.
func appSavedHardware(input *v1.TopologySpec) map[string]*v1.Hardware {
	saved := make(map[string]*v1.Hardware)
	if input == nil {
		return saved
	}

	for _, node := range input.NodesF {
		if !appKVMNode(node) || node.HardwareF == nil {
			continue
		}

		if h := node.HardwareF; h.MachineF != "" || h.VGAF != "" || h.SoundF != "" {
			saved[node.GeneralF.HostnameF] = h
		}
	}

	return saved
}

// Older apps omit the fields that their model does not know: the machine, vga and sound of the hardware of a KVM
// node, and the sound of the experiment and of the topology. An explicit null or empty string clears the field. Each
// KVM node that the app returns then gets the hardware and sound checks of a topology node.
func preserveAppHardware(before, after ifaces.ExperimentSpec, output []byte) error {
	var (
		old, _        = before.(*v1.ExperimentSpec)
		kept, _       = after.(*v1.ExperimentSpec)
		input, result = appTopology(before), appTopology(after)
		saved         = appSavedHardware(input)
		fields        appFields
	)

	if len(saved) > 0 || (old != nil && old.SoundF != "") || (input != nil && input.SoundF != "") {
		if err := json.Unmarshal(output, &fields); err != nil {
			return fmt.Errorf("reading hardware field presence: %w", err)
		}

		if old != nil && kept != nil && fields.Spec.Sound == nil {
			kept.SoundF = old.SoundF
		}

		if input != nil && result != nil && fields.Spec.Topology.Sound == nil {
			result.SoundF = input.SoundF
		}
	}

	if result == nil {
		return nil
	}

	for i, node := range result.NodesF {
		if !appKVMNode(node) || node.HardwareF == nil {
			continue
		}

		hardware := node.HardwareF

		if was, ok := saved[node.GeneralF.HostnameF]; ok && i < len(fields.Spec.Topology.Nodes) {
			fields.Spec.Topology.Nodes[i].Hardware.keep(hardware, was)
		}

		if err := v1.ValidateHardware(hardware.MachineF, hardware.VGAF, node.AdvancedF); err != nil {
			return fmt.Errorf("VM %s: %w", node.GeneralF.HostnameF, err)
		}

		if err := v1.ValidateSound(hardware.SoundF, node.AdvancedF["sound"]); err != nil {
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
