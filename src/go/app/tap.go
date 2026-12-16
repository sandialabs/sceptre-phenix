package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/hashicorp/go-multierror"
	"inet.af/netaddr"

	"phenix/types"
	"phenix/util"
	"phenix/util/mm"
	"phenix/util/tap"
)

const (
	tapNameRandomLength = 8

	// tapStagePreStart runs tap creation during the experiment's pre-start stage.
	tapStagePreStart = "pre-start"
	// tapStagePostStart runs tap creation during the experiment's post-start
	// stage. This is the default to preserve backwards compatibility.
	tapStagePostStart = "post-start"
)

func init() { //nolint:gochecknoinits // app registration
	err := RegisterUserApp("tap", func() App { return new(Tap) })
	if err != nil {
		panic(err)
	}
}

type TapAppMetadata struct {
	// Stage controls which experiment lifecycle stage the taps are created in.
	// Valid values are "pre-start" and "post-start". Defaults to "post-start"
	// when unset.
	Stage string     `mapstructure:"stage"`
	Taps  []*tap.Tap `mapstructure:"taps"`
}

type TapAppStatus struct {
	Host string     `mapstructure:"host" structs:"host"`
	Taps []*tap.Tap `mapstructure:"taps" structs:"taps"`
}

type Tap struct {
	options Options
}

func (t *Tap) Init(opts ...Option) error {
	t.options = NewOptions(opts...)

	return nil
}

func (Tap) Name() string {
	return "tap"
}

func (Tap) Configure(ctx context.Context, exp *types.Experiment) error {
	return nil
}

func (t *Tap) PreStart(ctx context.Context, exp *types.Experiment) error {
	return t.createTaps(ctx, exp, tapStagePreStart)
}

func (*Tap) PostLaunch(context.Context, *types.Experiment) error {
	return nil
}

func (t *Tap) PostStart(ctx context.Context, exp *types.Experiment) error {
	return t.createTaps(ctx, exp, tapStagePostStart)
}

// createTaps creates the configured host taps if the app's configured stage
// matches the given stage. The stage defaults to "post-start" when unset in the
// app metadata, preserving the original behavior.
func (t *Tap) createTaps(ctx context.Context, exp *types.Experiment, stage string) error {
	app := exp.App(t.Name())
	if app == nil {
		// this should never happen...
		return fmt.Errorf("%s app not defined in experiment scenario", t.Name())
	}

	var amd TapAppMetadata
	if err := app.ParseMetadata(&amd); err != nil {
		return fmt.Errorf("decoding %s app metadata: %w", t.Name(), err)
	}

	configuredStage := amd.Stage
	if configuredStage == "" {
		configuredStage = tapStagePostStart
	}

	switch configuredStage {
	case tapStagePreStart, tapStagePostStart:
	default:
		return fmt.Errorf(
			"invalid stage %q for %s app: must be %q or %q",
			amd.Stage, t.Name(), tapStagePreStart, tapStagePostStart,
		)
	}

	// Check every tap in each stage, before minimega is asked for anything.
	var vlans []string

	for _, tp := range amd.Taps {
		if err := tp.Validate(); err != nil {
			return fmt.Errorf("checking %s app metadata: %w", t.Name(), err)
		}

		if slices.Contains(vlans, tp.VLAN) {
			return fmt.Errorf("checking %s app metadata: more than one tap for VLAN %s", t.Name(), tp.VLAN)
		}

		vlans = append(vlans, tp.VLAN)
	}

	// Only create taps during the stage the app is configured to run in.
	if configuredStage != stage {
		return nil
	}

	// a dry run changes no host: an API dry run leaves the experiment stopped, so no cleanup would delete the taps
	if t.options.DryRun {
		return nil
	}

	hosts, err := mm.GetNamespaceHosts(ctx, exp.Metadata.Name)
	if err != nil {
		return fmt.Errorf("getting list of experiment hosts: %w", err)
	}

	host, err := tapHost(hosts)
	if err != nil {
		return err
	}

	pairs := t.discoverUsedPairs()

	status := TapAppStatus{Host: host} //nolint:exhaustruct // partial initialization

	for _, t := range amd.Taps {
		opts := []tap.Option{tap.Experiment(exp.Metadata.Name), tap.UsedPairs(pairs)}

		if subnet, err := netaddr.ParseIPPrefix(t.Subnet); err == nil {
			opts = append(opts, tap.PairSubnet(subnet))
		}

		t.Init(exp.Spec.DefaultBridge(), opts...)

		// Tap name is random, yet descriptive to the fact that it's a "tapapp" tap.
		t.Name = util.RandomString(tapNameRandomLength) + "-tapapp"

		pair, err := t.Create(host)
		if err != nil {
			return fmt.Errorf("creating host tap for VLAN %s: %w", t.VLAN, err)
		}

		if !pair.IsZero() {
			// Include pair just created for this tap to list of used pairs in case
			// more than one tap is being created for this experiment.
			pairs = append(pairs, pair)
		}

		status.Taps = append(status.Taps, t)
	}

	exp.Status.SetAppStatus(t.Name(), status)

	return nil
}

// tapHost picks the experiment host with the fewest VMs, the first by name
// among equals, so every run places the taps the same way.
func tapHost(hosts mm.Hosts) (string, error) {
	if len(hosts) == 0 {
		return "", errors.New("no experiment hosts to create the taps on")
	}

	best := hosts[0]

	for _, h := range hosts[1:] {
		if h.VMs < best.VMs || (h.VMs == best.VMs && h.Name < best.Name) {
			best = h
		}
	}

	return best.Name, nil
}

func (Tap) Running(ctx context.Context, exp *types.Experiment) error {
	return nil
}

func (t *Tap) Cleanup(ctx context.Context, exp *types.Experiment) error {
	if _, ok := exp.Status.AppStatus()[t.Name()]; !ok {
		// No status was ever recorded for this app, meaning its taps were never
		// created. This happens, for example, when the app is configured to run
		// in the post-start stage but the experiment is stopped before delayed
		// VMs finish starting, so post-start (and thus createTaps) never runs.
		// There's nothing to clean up in that case.
		return nil
	}

	var status TapAppStatus

	err := exp.Status.ParseAppStatus(t.Name(), &status)
	if err != nil {
		return fmt.Errorf("getting experiment status for %s app: %w", t.Name(), err)
	}

	var (
		host = status.Host
		errs error
	)

	for _, t := range status.Taps {
		t.Init(exp.Spec.DefaultBridge(), tap.Experiment(exp.Metadata.Name))

		err := t.Delete(host)
		if err != nil {
			errs = multierror.Append(
				errs,
				fmt.Errorf("deleting host tap for VLAN %s: %w", t.VLAN, err),
			)
		}
	}

	return errs
}

func (t Tap) discoverUsedPairs() []netaddr.IPPrefix {
	var pairs []netaddr.IPPrefix

	running, err := types.Experiments(true)
	if err != nil {
		return nil
	}

	for _, exp := range running {
		var status TapAppStatus

		err := exp.Status.ParseAppStatus(t.Name(), &status)
		if err == nil {
			for _, tap := range status.Taps {
				if pair, err := netaddr.ParseIPPrefix(tap.Subnet); err == nil {
					pairs = append(pairs, pair)
				}
			}
		}
	}

	return pairs
}
