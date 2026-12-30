package main

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/go-multierror"
	"inet.af/netaddr"

	"phenix/store"
	"phenix/types"
	ifaces "phenix/types/interfaces"
	putil "phenix/util"
	"phenix/util/mm"
	"phenix/version"
)

//go:embed templates/*
var templates embed.FS

const (
	expectedArgs     = 2
	tapNameLength    = 8
	mirrorNameLength = 15
	erspanVersion2   = 2
)

func main() {
	setupLogging()
	log := slog.Default()

	if len(os.Args) != expectedArgs {
		log.Error("incorrect amount of args provided")
		os.Exit(1)
	}

	var (
		stage  = os.Args[1]
		dryrun = isDryRun()
	)

	if stage == "version" {
		printVersion()

		return
	}

	err := processExperiment(log, stage, dryrun)
	if err != nil {
		log.Error("mirror app failed", "stage", stage, "err", err)
		os.Exit(1)
	}
}

func printVersion() {
	fmt.Fprintf(os.Stdout, "%s - %s (%s)\n", version.Tag, version.Commit, version.Date)
}

func processExperiment(log *slog.Logger, stage string, dryrun bool) error {
	body, err := io.ReadAll(os.Stdin)
	if err != nil {
		return fmt.Errorf("reading JSON from STDIN: %w", err)
	}

	exp, err := decodeExperiment(body)
	if err != nil {
		return fmt.Errorf("decoding experiment: %w", err)
	}

	endpoint := os.Getenv("PHENIX_STORE_ENDPOINT")

	err = store.Init(store.Endpoint(endpoint))
	if err != nil {
		log.Error("initializing store", "err", err)
	}

	handled, err := runStage(log, stage, exp, dryrun)
	if err != nil {
		return err
	}

	if !handled {
		_, _ = os.Stdout.Write(body)

		return nil
	}

	body, err = json.Marshal(exp)
	if err != nil {
		return fmt.Errorf("converting experiment to JSON: %w", err)
	}

	_, _ = os.Stdout.Write(body)

	return nil
}

// runStage runs the given stage and reports whether the app handles it.
func runStage(log *slog.Logger, stage string, exp *types.Experiment, dryrun bool) (bool, error) {
	var err error

	switch stage {
	case "configure":
		err = configure(log, exp)
	case "pre-start":
		err = preStart(log, exp, dryrun)
	case "post-start":
		err = postStart(log, exp, dryrun)
	case "cleanup":
		err = cleanup(log, exp, dryrun)
	default:
		return false, nil
	}

	if err != nil {
		return true, fmt.Errorf("executing %s stage: %w", stage, err)
	}

	return true, nil
}

func configure(log *slog.Logger, exp *types.Experiment) error {
	app := extractMirrorApp(exp.Spec.Scenario())

	amd, err := extractMetadata(app.Metadata(), exp.Spec.DefaultBridge())
	if err != nil {
		return fmt.Errorf("extracting app metadata: %w", err)
	}

	nw, err := mirrorNet(log, &amd, exp.Metadata.Name)
	if err != nil {
		return fmt.Errorf("determining mirror network: %w", err)
	}

	// For configurations where multiple hosts are configured to receive mirrored
	// traffic, we'll start addressing them at the end of the network range and
	// work our way backwards, and the cluster hosts will be addressed at the
	// beginning of the network range forward.
	ip := nw.Range().To().Prior()

	for _, host := range app.Hosts() {
		var hmd MirrorHostMetadata
		hmd, err = extractHostMetadata(host.Metadata())
		if err != nil {
			return fmt.Errorf("extracting host metadata for %s: %w", host.Hostname(), err)
		}

		if hmd.Interface == "" {
			return fmt.Errorf("no interface specified for host %s", host.Hostname())
		}

		node := exp.Spec.Topology().FindNodeByName(host.Hostname())
		if node == nil {
			return fmt.Errorf("no node found in topology for %s", host.Hostname())
		}

		var iface ifaces.NodeNetworkInterface

		for _, i := range node.Network().Interfaces() {
			if i.Name() == hmd.Interface {
				iface = i

				break
			}
		}

		// If the configured interface isn't present in the topology, create it.
		if iface == nil {
			iface = node.AddNetworkInterface("ethernet", hmd.Interface, amd.MirrorVLAN)
		}

		// No matter what, set the IP for the configured interface, even if it was
		// already set in the topology.
		iface.SetBridge(amd.MirrorBridge)
		iface.SetProto("static")
		iface.SetAddress(ip.String())
		iface.SetMask(int(nw.Bits()))
		iface.SetGateway("") // just in case it was set in the topology...
		iface.SetVLAN(amd.MirrorVLAN)

		// Decrement IP for next target VM.
		ip = ip.Prior()
	}

	return nil
}

func preStart(log *slog.Logger, exp *types.Experiment, dryrun bool) error {
	app := extractMirrorApp(exp.Spec.Scenario())
	startupDir := exp.Spec.BaseDir() + "/startup"

	for _, host := range app.Hosts() {
		hmd, err := extractHostMetadata(host.Metadata())
		if err != nil {
			return fmt.Errorf("extracting host metadata for %s: %w", host.Hostname(), err)
		}

		if !hmd.SetupOVS {
			continue
		}

		node := exp.Spec.Topology().FindNodeByName(host.Hostname())
		if node == nil {
			return fmt.Errorf("no node found in topology for %s", host.Hostname())
		}

		if strings.EqualFold(node.Hardware().OSType(), "windows") {
			log.Error("setting up OVS not supported on Windows", "host", host.Hostname())

			continue
		}

		setupFile := startupDir + "/" + host.Hostname() + "-setup-ovs.sh"

		node.AddInject(
			setupFile,
			"/etc/phenix/startup/99-setup-ovs.sh",
			"0755", "",
		)

		err = restoreAsset(templates, setupFile, "templates/setup-ovs.tmpl")
		if err != nil {
			return fmt.Errorf("writing OVS setup script to file: %w", err)
		}
	}

	// no need to try to clean up previous experiments if this is a dry run
	if dryrun {
		return nil
	}

	// The remaining code in this function is essentially the same as the cleanup
	// function, but without logging. We are running the cleanup code here just in
	// case the previous experiment didn't exit cleanly, so we can avoid any
	// post-start errors arising from GRE taps and mirrors already existing on
	// cluster nodes.

	var status MirrorAppStatus

	err := exp.Status.ParseAppStatus("mirror", &status)
	if err != nil {
		//nolint:nilerr // Likely no mirror app data in experiment status, so nothing else to do here.
		return nil
	}

	cluster := cluster(exp)

	for _, cfg := range status.Mirrors {
		// Ignoring errors here since in most cases all the mirrors would have
		// already been removed when the previous experiment was stopped.
		_ = deleteMirror(log, cfg.MirrorName, cfg.MirrorBridge, cluster)
	}

	// Ignoring errors here since in most cases all the taps would have already
	// been removed when the previous experiment was stopped.
	_ = deleteTap(log, status.TapName, exp.Metadata.Name, cluster)

	return nil
}

func postStart(log *slog.Logger, exp *types.Experiment, dryrun bool) error {
	var err error

	app := extractMirrorApp(exp.Spec.Scenario())

	var amd MirrorAppMetadataV1
	amd, err = extractMetadata(app.Metadata(), exp.Spec.DefaultBridge())
	if err != nil {
		return fmt.Errorf("extracting app metadata: %w", err)
	}

	// Use the subnet configure gave the mirror hosts, so the cluster host taps
	// end up on the same network as the hosts receiving the mirrored traffic.
	nw, ok := sensorSubnet(exp)
	if !ok {
		nw, err = mirrorNet(log, &amd, exp.Metadata.Name)
		if err != nil {
			return fmt.Errorf("determining mirror network: %w", err)
		}
	}

	cluster := cluster(exp)

	status := MirrorAppStatus{
		TapName: mirrorTapName(amd),
		Subnet:  nw.Masked().String(),
		Mirrors: make(map[string]MirrorConfig),
	}

	defer func() {
		// don't do any cleanup if no error is being returned or this is a dry run
		if err == nil || dryrun {
			return
		}

		// clean up any taps already created for this mirror
		_ = deleteTap(log, status.TapName, exp.Metadata.Name, cluster)

		// clean up any mirrors already created for this mirror
		for _, mirror := range status.Mirrors {
			_ = deleteMirror(log, mirror.MirrorName, mirror.MirrorBridge, cluster)
		}
	}()

	err = createMirrorTaps(log, exp, amd, nw, status, cluster, dryrun)
	if err != nil {
		return err
	}

	err = setupMirrors(log, exp, app, amd, status, cluster, dryrun)
	if err != nil {
		return err
	}

	exp.Status.SetAppStatus("mirror", status)

	return nil
}

func mirrorTapName(md MirrorAppMetadataV1) string {
	if md.TapName != "" {
		return md.TapName
	}

	// Keep the historical random default when no tap name is configured.
	return putil.RandomString(tapNameLength) + "-mirror"
}

func createMirrorTaps(
	log *slog.Logger,
	exp *types.Experiment,
	amd MirrorAppMetadataV1,
	nw netaddr.IPPrefix,
	status MirrorAppStatus,
	cluster map[string][]string,
	dryrun bool,
) error {
	// Cluster hosts will be addressed at the beginning of the mirror network
	// going forward (target VMs to receive mirrored data are addressed from the
	// end of the mirror network backwards).
	ip := nw.Range().From().Next()

	// For each cluster host, create tap on mirror VLAN with IP in mirror network.
	// The tap's name is either configured in app metadata or generated as
	// `<random 8 character string>-mirror`.
	// The maximum length of the name is dictated by the maximum length of a Linux
	// interface name, which is 15 characters. Once created, move the tap into a
	// network namespace on the cluster host so it doesn't interfere with other
	// experiments on the same cluster hosts that might be using the same mirror
	// network.
	for host := range cluster {
		log.Info(
			"creating mirror tap",
			"tap",
			status.TapName,
			"vlan",
			amd.MirrorVLAN,
			"host",
			host,
		)

		addr := fmt.Sprintf("%s/%d", ip, nw.Bits())

		if dryrun {
			log.Debug("[DRYRUN] using IP %s for tap", "ip", addr)
		} else {
			opts := []mm.TapOption{
				mm.TapHost(host), mm.TapNS(exp.Metadata.Name), mm.TapName(status.TapName),
				mm.TapBridge(amd.MirrorBridge), mm.TapVLANAlias(amd.MirrorVLAN), mm.TapIP(addr),
			}

			err := mm.TapVLAN(opts...)
			if err != nil {
				return fmt.Errorf(
					"creating tap using VLAN %s on host %s: %w",
					amd.MirrorVLAN,
					host,
					err,
				)
			}
		}

		// Increment IP for next cluster host.
		ip = ip.Next()
	}

	return nil
}

func setupMirrors(
	log *slog.Logger,
	exp *types.Experiment,
	app ifaces.ScenarioApp,
	amd MirrorAppMetadataV1,
	status MirrorAppStatus,
	cluster map[string][]string,
	dryrun bool,
) error {
	// For each target VM specified in the app config, create a GRE tunnel from
	// each host to the VM (mirror network IP was configured for VM in configure
	// stage) and create a mirror on each host using the GRE tunnel as the
	// mirror's output port.
	for _, host := range app.Hosts() {
		hmd, err := extractHostMetadata(host.Metadata())
		if err != nil {
			return fmt.Errorf("extracting host metadata for %s: %w", host.Hostname(), err)
		}

		log.Info(
			"setting up mirror",
			"to",
			host.Hostname(),
			"vlans",
			len(hmd.VLANs),
			"mirrored_route",
			hmd.MirrorRouted,
		)

		node := exp.Spec.Topology().FindNodeByName(host.Hostname())

		if node == nil {
			log.Warn("no node found in topology", "host", host.Hostname())

			continue
		}

		if hmd.Interface == "" {
			log.Warn("no target interface provided for host", "host", host.Hostname())

			continue
		}

		targetIP := getTargetIP(node, hmd.Interface)

		if targetIP.IsZero() {
			log.Warn("no target interface IP configured for host", "host", host.Hostname())

			continue
		}

		name := mirrorName(exp.Metadata.Name, host.Hostname())

		cfg := MirrorConfig{MirrorName: name, MirrorBridge: amd.MirrorBridge, IP: targetIP.String()}
		status.Mirrors[host.Hostname()] = cfg

		for h := range cluster {
			err = setupTunnelAndMirror(
				log,
				exp,
				amd,
				host,
				hmd,
				name,
				targetIP,
				h,
				cluster[h],
				dryrun,
			)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// mirrorName names the GRE port and mirror of a target host. It is the same on
// every start, so a start can find what an earlier one left behind without its
// status, and at most 15 characters, the Linux limit for an interface name.
func mirrorName(exp, host string) string {
	sum := sha256.Sum256([]byte(exp + "/" + host))

	return hex.EncodeToString(sum[:])[:mirrorNameLength]
}

// clearMirror removes the port and mirrors named name from bridge on host. A
// start that was killed in post-start never records them in its status, and the
// stale port makes the next add-port fail.
func clearMirror(log *slog.Logger, bridge, name, host string) error {
	ids, err := mm.MeshShellRead(context.Background(), host, "ovs-vsctl --bare --columns=_uuid find mirror name="+name)
	if err != nil {
		return fmt.Errorf("finding mirror %s on cluster host %s: %w", name, host, err)
	}

	for id := range strings.FieldsSeq(ids) {
		log.Info("removing stale mirror", "mirror", name, "host", host)

		err = mm.MeshShell(host, fmt.Sprintf("ovs-vsctl remove bridge %s mirrors %s", bridge, id))
		if err != nil {
			return fmt.Errorf("removing stale mirror %s on cluster host %s: %w", name, host, err)
		}
	}

	err = mm.MeshShell(host, fmt.Sprintf("ovs-vsctl --if-exists del-port %s %s", bridge, name))
	if err != nil {
		return fmt.Errorf("removing stale port %s on cluster host %s: %w", name, host, err)
	}

	return nil
}

func getTargetIP(node ifaces.NodeSpec, ifaceName string) netaddr.IP {
	// Get IP to mirror packets to via GRE
	for _, iface := range node.Network().Interfaces() {
		if iface.Name() == ifaceName {
			return netaddr.MustParseIP(iface.Address())
		}
	}

	return netaddr.IP{}
}

func setupTunnelAndMirror(
	log *slog.Logger,
	exp *types.Experiment,
	amd MirrorAppMetadataV1,
	host ifaces.ScenarioAppHost,
	hmd MirrorHostMetadata,
	name string,
	targetIP netaddr.IP,
	clusterHost string,
	clusterVMs []string,
	dryrun bool,
) error {
	if !dryrun {
		err := clearMirror(log, amd.MirrorBridge, name, clusterHost)
		if err != nil {
			return err
		}
	}

	err := createTunnel(log, amd, name, targetIP, host.Hostname(), clusterHost, dryrun)
	if err != nil {
		return err
	}

	vms := filterVMs(log, clusterVMs, hmd, host.Hostname(), func(name string) string {
		node := exp.Spec.Topology().FindNodeByName(name)

		return node.Type()
	})

	var command []string

	// only try to build the mirror command if this is not a dry run since
	// building the mirror command uses info about VMs actually deployed
	if !dryrun {
		// Create mirror, using GRE tunnel as the output port
		command, err = buildMirrorCommand(log, exp, name, amd.MirrorBridge, name, vms, hmd)
		if err != nil {
			return err
		}

		if command == nil {
			// Likely means no VMs scheduled on this cluster host have interfaces in
			// VLANs being mirrored to the target VM.
			return nil
		}

		err = checkMirrorBudget(context.Background(), mm.MeshShellRead, amd.MirrorBridge, clusterHost)
		if err != nil {
			return err
		}
	}

	log.Info("creating mirror", "name", name, "for", host.Hostname(), "host", clusterHost)

	// only create the mirror if this is not a dry run
	if !dryrun {
		err = mm.MeshShell(clusterHost, strings.Join(command, " -- "))
		if err != nil {
			return fmt.Errorf(
				"adding ingress-only mirror %s on cluster host %s: %w",
				name,
				clusterHost,
				err,
			)
		}
	}

	return nil
}

func createTunnel(
	log *slog.Logger,
	amd MirrorAppMetadataV1,
	name string,
	targetIP netaddr.IP,
	targetHostname string,
	clusterHost string,
	dryrun bool,
) error {
	if amd.ERSPAN.Enabled {
		return createERSPANTunnel(log, amd, name, targetIP, targetHostname, clusterHost, dryrun)
	}

	return createGRETunnel(log, amd, name, targetIP, targetHostname, clusterHost, dryrun)
}

func createERSPANTunnel(
	log *slog.Logger,
	amd MirrorAppMetadataV1,
	name string,
	targetIP netaddr.IP,
	targetHostname string,
	clusterHost string,
	dryrun bool,
) error {
	log.Info("creating ERSPAN port", "name", name, "to", targetHostname, "host", clusterHost)

	var cmd string

	switch amd.ERSPAN.Version {
	case 1:
		//nolint:lll // command
		// Create ERSPAN v1 tunnel to target VM
		cmd = fmt.Sprintf(
			`ovs-vsctl add-port %s %s -- set interface %s type=erspan options:remote_ip=%s options:erspan_ver=%d options:erspan_idx=%d`,
			amd.MirrorBridge,
			name,
			name,
			targetIP,
			amd.ERSPAN.Version,
			amd.ERSPAN.Index,
		)
	case erspanVersion2:
		//nolint:lll // command
		// Create ERSPAN v2 tunnel to target VM
		cmd = fmt.Sprintf(
			`ovs-vsctl add-port %s %s -- set interface %s type=erspan options:remote_ip=%s options:erspan_ver=%d options:erspan_dir=%d options:erspan_hwid=%d`,
			amd.MirrorBridge,
			name,
			name,
			targetIP,
			amd.ERSPAN.Version,
			amd.ERSPAN.Direction,
			amd.ERSPAN.HardwareID,
		)
	default:
		return fmt.Errorf(
			"unknown ERSPAN version (%d) configured for %s",
			amd.ERSPAN.Version,
			targetHostname,
		)
	}

	if dryrun {
		log.Debug("[DRYRUN] ERSPAN tunnel command", "cmd", cmd)
	} else {
		err := mm.MeshShell(clusterHost, cmd)
		if err != nil {
			return fmt.Errorf(
				"adding ERSPAN tunnel %s from cluster host %s: %w",
				name,
				clusterHost,
				err,
			)
		}
	}

	return nil
}

func createGRETunnel(
	log *slog.Logger,
	amd MirrorAppMetadataV1,
	name string,
	targetIP netaddr.IP,
	targetHostname string,
	clusterHost string,
	dryrun bool,
) error {
	log.Info("creating GRE port", "name", name, "to", targetHostname, "host", clusterHost)

	// Create GRE tunnel to target VM
	cmd := fmt.Sprintf(
		`ovs-vsctl add-port %s %s -- set interface %s type=gre options:remote_ip=%s`,
		amd.MirrorBridge, name, name, targetIP,
	)

	if dryrun {
		log.Debug("[DRYRUN] GRE tunnel command", "cmd", cmd)
	} else {
		err := mm.MeshShell(clusterHost, cmd)
		if err != nil {
			return fmt.Errorf(
				"adding GRE tunnel %s from cluster host %s: %w",
				name,
				clusterHost,
				err,
			)
		}
	}

	return nil
}

func filterVMs(
	log *slog.Logger,
	clusterVMs []string,
	hmd MirrorHostMetadata,
	targetHostname string,
	getNodeType func(string) string,
) []string {
	// list of VMs currently scheduled on this cluster host
	// (we make a copy since we potentially modify it below)
	vms := make([]string, len(clusterVMs))
	copy(vms, clusterVMs)

	// If more than one VLAN is being monitored, don't include router/firewall
	// interfaces in the mirror to avoid duplicate packets. By default, we
	// include routers and firewalls since doing so when monitoring a single
	// VLAN allows the capture of packets leaving the VLAN as well.
	if len(hmd.VLANs) > 1 && !hmd.MirrorRouted {
		// Iterate backwards so elements can be removed while iterating.
		for i, vmName := range slices.Backward(vms) {
			vmType := getNodeType(vmName)

			// check to see if this VM is a router or firewall
			if strings.EqualFold(vmType, "router") ||
				strings.EqualFold(vmType, "firewall") {
				log.Debug(
					"removing VM from list of VMs to mirror",
					"vm",
					vmName,
					"type",
					vmType,
					"mirrored_to",
					targetHostname,
					"vlans",
					len(hmd.VLANs),
					"mirrored_route",
					hmd.MirrorRouted,
				)

				// remove current VM from list of VMs
				vms = append(vms[:i], vms[i+1:]...)
			}
		}
	}

	return vms
}

func cleanup(log *slog.Logger, exp *types.Experiment, dryrun bool) error {
	// cleanup is not needed if this is a dry run
	if dryrun {
		log.Debug("[DRYRUN] skipping cleanup code")

		return nil
	}

	app := extractMirrorApp(exp.Spec.Scenario())

	_, err := extractMetadata(app.Metadata(), exp.Spec.DefaultBridge())
	if err != nil {
		return fmt.Errorf("extracting app metadata: %w", err)
	}

	// post-start records the status, and it does not run when the experiment
	// stops first, for example while delayed VMs still wait to start.
	if exp.Status == nil || exp.Status.AppStatus()["mirror"] == nil {
		log.Info("no mirror app status in experiment, nothing to clean up")

		return nil
	}

	cluster := cluster(exp)

	var status MirrorAppStatus

	err = exp.Status.ParseAppStatus("mirror", &status)
	if err != nil {
		return fmt.Errorf("decoding app status: %w", err)
	}

	for _, cfg := range status.Mirrors {
		err = deleteMirror(log, cfg.MirrorName, cfg.MirrorBridge, cluster)
		if err != nil {
			log.Error("removing mirror from cluster", "mirror", cfg.MirrorName, "err", err)
		}
	}

	err = deleteTap(log, status.TapName, exp.Metadata.Name, cluster)
	if err != nil {
		log.Error("deleting tap from cluster", "tap", status.TapName, "err", err)
	}

	return nil
}

func deleteTap(log *slog.Logger, name, exp string, cluster map[string][]string) error {
	var errs *multierror.Error

	for host := range cluster {
		errs = multierror.Append(errs, deleteTapFromHost(log, name, exp, host))
	}

	//nolint:wrapcheck // multierror already wraps errors
	return errs.ErrorOrNil()
}

func deleteTapFromHost(log *slog.Logger, name, exp, host string) error {
	log.Info("deleting mirror tap", "mirror", name, "host", host)

	opts := []mm.TapOption{
		mm.TapHost(host), mm.TapNS(exp),
		mm.TapName(name), mm.TapDelete(),
	}

	err := mm.TapVLAN(opts...)
	if err != nil {
		return fmt.Errorf("deleting tap %s on host %s: %w", name, host, err)
	}

	return nil
}

func deleteMirror(log *slog.Logger, mirror, bridge string, cluster map[string][]string) error {
	var errs *multierror.Error

	for host := range cluster {
		errs = multierror.Append(errs, deleteMirrorFromHost(log, mirror, bridge, host))
	}

	//nolint:wrapcheck // multierror already wraps errors
	return errs.ErrorOrNil()
}

func deleteMirrorFromHost(log *slog.Logger, mirror, bridge, host string) error {
	log.Info("deleting mirror", "mirror", mirror, "bridge", bridge, "host", host)

	var errs *multierror.Error

	cmd := fmt.Sprintf(
		`ovs-vsctl -- --id=@m get mirror %s -- remove bridge %s mirrors @m`,
		mirror, bridge,
	)

	err := mm.MeshShell(host, cmd)
	if err != nil {
		errs = multierror.Append(
			errs,
			fmt.Errorf(
				"removing mirror %s from bridge %s on cluster host %s: %w",
				mirror,
				bridge,
				host,
				err,
			),
		)
	}

	cmd = fmt.Sprintf(`ovs-vsctl del-port %s %s`, bridge, mirror)

	err = mm.MeshShell(host, cmd)
	if err != nil {
		errs = multierror.Append(
			errs,
			fmt.Errorf(
				"deleting GRE tunnel %s from bridge %s on cluster host %s: %w",
				mirror,
				bridge,
				host,
				err,
			),
		)
	}

	//nolint:wrapcheck // multierror already wraps errors
	return errs.ErrorOrNil()
}

// mirrorNet returns the first subnet, starting at the configured mirror net,
// that no other stored experiment uses. name is the experiment being
// configured.
func mirrorNet(log *slog.Logger, md *MirrorAppMetadataV1, name string) (netaddr.IPPrefix, error) {
	md.Init()

	subnet, err := netaddr.ParseIPPrefix(md.MirrorNet)
	if err != nil {
		return netaddr.IPPrefix{}, fmt.Errorf("parsing mirror net: %w", err)
	}

	stored, err := storedExperiments(log)
	if err != nil {
		// Without the other experiments, the subnet picked could already be in use.
		return netaddr.IPPrefix{}, fmt.Errorf("getting stored experiments: %w", err)
	}

	subnet, err = putil.UnusedSubnet(subnet, usedSubnets(stored, name))
	if err != nil {
		return netaddr.IPPrefix{}, fmt.Errorf("searching for unused subnet for mirror net: %w", err)
	}

	return subnet, nil
}

// usedSubnets returns the mirror subnets of every experiment except the one
// named name. Mirror hosts are addressed in configure, which runs when an
// experiment is created, but the mirror status is only written at the end of
// post-start, so both are checked.
func usedSubnets(exps []*types.Experiment, name string) []netaddr.IPPrefix {
	var used []netaddr.IPPrefix

	for _, exp := range exps {
		if exp.Metadata.Name == name {
			continue
		}

		var status MirrorAppStatus

		// Not every experiment uses the mirror app, so don't worry about errors.
		if exp.Status != nil && exp.Status.ParseAppStatus("mirror", &status) == nil {
			prefix, err := netaddr.ParseIPPrefix(status.Subnet)
			if err == nil {
				used = append(used, prefix.Masked())
			}
		}

		if subnet, ok := sensorSubnet(exp); ok {
			used = append(used, subnet)
		}
	}

	return used
}

// sensorSubnet returns the mirror network configure assigned to the mirror
// hosts' interfaces in the experiment topology.
func sensorSubnet(exp *types.Experiment) (netaddr.IPPrefix, bool) {
	if exp.Spec == nil || exp.Spec.Topology() == nil {
		return netaddr.IPPrefix{}, false
	}

	app := extractMirrorApp(exp.Spec.Scenario())
	if app == nil {
		return netaddr.IPPrefix{}, false
	}

	for _, host := range app.Hosts() {
		hmd, err := extractHostMetadata(host.Metadata())
		if err != nil || hmd.Interface == "" {
			continue
		}

		node := exp.Spec.Topology().FindNodeByName(host.Hostname())
		if node == nil {
			continue
		}

		for _, iface := range node.Network().Interfaces() {
			if iface.Name() != hmd.Interface || iface.Address() == "" {
				continue
			}

			prefix, pErr := netaddr.ParseIPPrefix(fmt.Sprintf("%s/%d", iface.Address(), iface.Mask()))
			if pErr == nil {
				return prefix.Masked(), true
			}
		}
	}

	return netaddr.IPPrefix{}, false
}

// Returns a map of cluster hosts, each referencing a slice of names of VMs
// scheduled on the host.
func cluster(exp *types.Experiment) map[string][]string {
	cluster := make(map[string][]string)

	for vm, host := range exp.Status.Schedules() {
		cluster[host] = append(cluster[host], vm)
	}

	return cluster
}

func buildMirrorCommand(
	log *slog.Logger,
	exp *types.Experiment,
	name, bridge, port string,
	vms []string,
	hmd MirrorHostMetadata,
) ([]string, error) {
	var (
		vlans   []string
		command = []string{"ovs-vsctl"}
	)

	// convert VLAN aliases to IDs
	for _, vlan := range hmd.VLANs {
		id, ok := exp.Status.VLANs()[vlan]
		if ok {
			vlans = append(vlans, strconv.Itoa(id))
		}
	}

	taps := vlanTaps(log, exp.Spec.ExperimentName(), vms, vlans)

	// add HIL interfaces to list of taps to mirror
	log.Info("adding HIL taps to list of taps to mirror", "taps", hmd.HIL)
	taps = append(taps, hmd.HIL...)

	if len(taps) == 0 {
		return nil, nil
	}

	ids := make([]string, len(taps))

	for i, tap := range taps {
		id := fmt.Sprintf("@i%d", i)

		ids[i] = id
		command = append(command, fmt.Sprintf(`--id=%s get port %s`, id, tap))
	}

	create, err := createMirrorArg(name, exp.Spec.ExperimentName(), ids, vlans)
	if err != nil {
		return nil, err
	}

	command = append(command, "--id=@o get port "+port)
	command = append(command, create)
	command = append(command, fmt.Sprintf(`add bridge %s mirrors @m`, bridge))

	return command, nil
}

// createMirrorArg returns the ovs-vsctl argument that creates the mirror. The
// minimega tags let phenix count the mirror in the budget of the experiment.
func createMirrorArg(name, experiment string, ids, vlans []string) (string, error) {
	err := validateToken("experiment name", experiment, experimentNameRegex)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf(
		`--id=@m create mirror name=%s select-dst-port=%s select-vlan=%s output-port=@o `+
			`external_ids:minimega-namespace=%s external_ids:minimega-kind=%s`,
		name,
		strings.Join(ids, ","),
		strings.Join(vlans, ","),
		experiment,
		mirrorKind,
	), nil
}

// checkMirrorBudget fails when the bridge on the cluster host already has the
// most mirrors that Open vSwitch applies. It ignores one more without an error.
func checkMirrorBudget(
	ctx context.Context,
	shell func(ctx context.Context, host, cmd string) (string, error),
	bridge, clusterHost string,
) error {
	out, err := shell(ctx, clusterHost, "ovs-vsctl get bridge "+bridge+" mirrors")
	if err != nil {
		return fmt.Errorf(
			"counting mirrors on bridge %s of cluster host %s: %w",
			bridge,
			clusterHost,
			err,
		)
	}

	count, err := countMirrors(out)
	if err != nil {
		return fmt.Errorf("counting mirrors on bridge %s of cluster host %s: %w", bridge, clusterHost, err)
	}

	if count >= ovsMirrorLimit {
		return fmt.Errorf(
			"%w: bridge %s on cluster host %s has %d of %d Open vSwitch mirrors",
			errMirrorBudget,
			bridge,
			clusterHost,
			count,
			ovsMirrorLimit,
		)
	}

	return nil
}

func vlanTaps(log *slog.Logger, ns string, vms, vlans []string) []string {
	var (
		vmSet = make(map[string]struct{})
		taps  []string
	)

	for _, vm := range vms {
		vmSet[vm] = struct{}{}
	}

	vlanAliasRegex := regexp.MustCompile(`(.*) \((\d*)\)`)

	for _, vm := range mm.GetVMInfo(mm.NS(ns)) {
		if _, ok := vmSet[vm.Name]; !ok {
			continue
		}

		for idx, alias := range vm.Networks {
			// assume by default that `alias` is the actual VLAN ID
			vlanID := alias

			// check to see if `alias` is indeed a VLAN alias (e.g., EXP_1 (101), EXP_2 (102))
			if match := vlanAliasRegex.FindStringSubmatch(alias); match != nil {
				// `match` will be a slice of regex matches (e.g., EXP_1 (101), EXP_1, 101)
				vlanID = match[2]
			}

			// `vlans` will be a slice of VLAN IDs (e.g., 101, 102)
			if slices.Contains(vlans, vlanID) {
				log.Info("adding tap for VM", "tap", vm.Taps[idx], "vlan", vlanID, "vm", vm)

				taps = append(taps, vm.Taps[idx])
			}
		}
	}

	return taps
}

func storedExperiments(log *slog.Logger) ([]*types.Experiment, error) {
	configs, err := store.List("Experiment")
	if err != nil {
		return nil, fmt.Errorf("getting list of experiment configs from store: %w", err)
	}

	var experiments []*types.Experiment

	for _, c := range configs {
		var exp *types.Experiment
		exp, err = types.DecodeExperimentFromConfig(c)
		if err != nil {
			log.Error("decoding experiment from config", "name", c.Metadata.Name, "err", err)

			continue
		}

		experiments = append(experiments, exp)
	}

	return experiments, nil
}
