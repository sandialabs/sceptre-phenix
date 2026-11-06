package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"

	"phenix/tmpl"
	"phenix/types"
	"phenix/util"
	"phenix/util/common"
	"phenix/util/firecracker"
	"phenix/util/mm"
	"phenix/util/notes"
	"phenix/util/plog"
	"phenix/util/pubsub"

	"github.com/mitchellh/mapstructure"

	ifaces "phenix/types/interfaces"
)

const (
	appNameStartup                = "startup"
	tunnelConfigPartsPortOnly     = 1
	tunnelConfigPartsPortHost     = 2
	tunnelConfigPartsPortHostDest = 3

	startupViaCCAnnotation       = "phenix/startup-via-cc"
	startupSetHostnameAnnotation = "phenix/startup-set-hostname"

	linuxHostnameInjectDst  = "/etc/phenix/startup/1_hostname-start.sh"
	linuxTimezoneInjectDst  = "/etc/phenix/startup/2_timezone-start.sh"
	linuxIfaceInjectDst     = "/etc/phenix/startup/3_interfaces-start.sh"
	linuxDomainInjectDst    = "/etc/phenix/startup/4_domain-start.sh"
	windowsStartupInjectDst = "/phenix/startup/20-startup.ps1"

	// The Windows startup script reads its passwords from the text file next to
	// it. PowerShell script block logging records the whole text of a script.
	windowsCredentialsInjectDst = "/phenix/startup/20-startup.txt"

	// The Windows startup wrapper runs every script staged in
	// /phenix/startup, and the Start Menu scheduler registers the wrapper as
	// an on-start scheduled task.
	windowsStartupWrapperAsset = "phenix-startup.ps1"
	windowsStartupWrapperDst   = "/phenix/" + windowsStartupWrapperAsset
	windowsSchedulerAsset      = "startup-scheduler.cmd"
	windowsSchedulerDst        = "ProgramData/Microsoft/Windows/Start Menu/Programs/Startup/startup_scheduler.cmd"
)

// ErrDomainControllerIncomplete is returned for domain_controller metadata that lacks a key.
var ErrDomainControllerIncomplete = errors.New("domain_controller metadata is incomplete")

// joinsDomain reports whether md, the startup app metadata of host, has
// domain_controller, and returns an error when it lacks one of keys.
func joinsDomain(host string, md map[string]any, keys ...string) (bool, error) {
	raw, ok := md["domain_controller"]
	if !ok || raw == nil {
		return false, nil
	}

	var dc map[string]any
	if err := mapstructure.Decode(raw, &dc); err != nil {
		return false, fmt.Errorf("decoding domain_controller metadata for host %s: %w", host, err)
	}

	if len(dc) == 0 {
		return false, nil
	}

	for _, key := range keys {
		if v, ok := dc[key]; !ok || v == nil || v == "" {
			return false, fmt.Errorf("%w: host %s has no %s", ErrDomainControllerIncomplete, host, key)
		}
	}

	return true, nil
}

type Startup struct {
	options Options
}

type startupC2Executor string

const (
	startupC2Linux   startupC2Executor = "linux"
	startupC2Windows startupC2Executor = "windows"
)

type commandSetter interface {
	SetCommands([]string)
}

var startupMMFullPath = mm.GetMMFullPath //nolint:gochecknoglobals // overridden by tests

func (s *Startup) Init(opts ...Option) error {
	s.options = NewOptions(opts...)

	return nil
}

func (Startup) Name() string {
	return appNameStartup
}

func (s *Startup) Configure(ctx context.Context, exp *types.Experiment) error {
	return nil
}

// startupViaCCEnabled reports whether the startup app should use C2 delivery.
func startupViaCCEnabled(node ifaces.NodeSpec) bool {
	val, ok := node.GetAnnotation(startupViaCCAnnotation)
	if !ok {
		return false
	}

	switch v := val.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "false", "0":
			return false
		default:
			return true
		}
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	default:
		return true
	}
}

// startupSetHostnameEnabled reports whether the startup app should change the node's hostname.
func startupSetHostnameEnabled(node ifaces.NodeSpec) bool {
	val, ok := node.GetAnnotation(startupSetHostnameAnnotation)
	if !ok {
		return true
	}

	value, ok := val.(bool)

	return !ok || value
}

// startupC2DeliveryEnabled reports whether generated startup scripts need C2 delivery.
func startupC2DeliveryEnabled(node ifaces.NodeSpec) bool {
	if node.General() != nil && node.General().DoNotBoot() != nil && *node.General().DoNotBoot() {
		return false
	}

	return startupViaCCEnabled(node) || firstDriveInjectPartition(node) == 0
}

// StartupUsesC2 reports whether PreStart sends the startup scripts of node through miniccc: a Linux or Windows VM
// that is not a router, with the default apps and C2 delivery on. Such a VM needs a running miniccc client.
func StartupUsesC2(node ifaces.NodeSpec) bool {
	if node == nil || node.External() || node.Hardware() == nil || strings.EqualFold(node.Type(), "Router") ||
		!defaultAppsEnabled(node) || !startupC2DeliveryEnabled(node) {
		return false
	}

	switch strings.ToLower(node.Hardware().OSType()) {
	case osLinux, osRHEL, osCentOS, osWindows:
		return true
	}

	return false
}

// StartupInjects reports whether PreStart adds the startup scripts of node as injects: a Linux or Windows VM that is
// not a router, with the default apps on and without the startup-via-cc annotation.
func StartupInjects(node ifaces.NodeSpec) bool {
	if node == nil || node.External() || node.Hardware() == nil || strings.EqualFold(node.Type(), "Router") ||
		!defaultAppsEnabled(node) || startupViaCCEnabled(node) {
		return false
	}

	switch strings.ToLower(node.Hardware().OSType()) {
	case osLinux, osRHEL, osCentOS, osWindows:
		return true
	}

	return false
}

// firstDriveInjectPartition returns the first disk inject partition, defaulting to one.
func firstDriveInjectPartition(node ifaces.NodeSpec) int {
	if node.Hardware() == nil {
		return 1
	}

	drives := node.Hardware().Drives()
	if len(drives) == 0 {
		return 1
	}

	part := drives[0].InjectPartition()
	if part == nil {
		return 1
	}

	return *part
}

// addStartupInject adds a startup app injection unless startup injection suppression is active.
func addStartupInject(node ifaces.NodeSpec, src, dst string, suppress bool) {
	if suppress {
		return
	}

	node.AddInject(src, dst, "0644", "")
}

// addWindowsStartupWrapperInjects restores the Windows startup wrapper and the
// Start Menu scheduler that registers it as an on-start scheduled task.
func addWindowsStartupWrapperInjects(node ifaces.NodeSpec, startupDir string, suppress bool) error {
	err := tmpl.RestoreAsset(startupDir, windowsStartupWrapperAsset)
	if err != nil {
		return fmt.Errorf("restoring phenix startup script: %w", err)
	}

	addStartupInject(node, startupDir+"/"+windowsStartupWrapperAsset, windowsStartupWrapperDst, suppress)

	err = tmpl.RestoreAsset(startupDir, windowsSchedulerAsset)
	if err != nil {
		return fmt.Errorf("restoring windows startup scheduler: %w", err)
	}

	addStartupInject(node, startupDir+"/"+windowsSchedulerAsset, windowsSchedulerDst, suppress)

	return nil
}

// addStartupC2File stages a file for a startup script and queues its C2 send command.
func addStartupC2File(exp *types.Experiment, node ifaces.NodeSpec, filename string) error {
	send, _, relPath := startupC2Commands(exp, filename, startupC2Linux)
	if err := stageStartupC2Script(filename, relPath); err != nil {
		return fmt.Errorf("staging startup C2 file for node %s: %w", node.General().Hostname(), err)
	}

	node.AddCommand(send)

	return nil
}

// addStartupC2Script stages a generated startup script and queues its C2 commands.
func addStartupC2Script(exp *types.Experiment, node ifaces.NodeSpec, filename string, executor startupC2Executor) error {
	send, exec, relPath := startupC2Commands(exp, filename, executor)
	if err := stageStartupC2Script(filename, relPath); err != nil {
		return fmt.Errorf("staging startup C2 script for node %s: %w", node.General().Hostname(), err)
	}

	node.AddCommand(send)
	node.AddCommand(exec)

	return nil
}

// stageStartupC2Script copies a generated startup script into minimega's file path.
func stageStartupC2Script(src, relPath string) error {
	dst := startupMMFullPath(relPath)

	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return fmt.Errorf("creating startup C2 script directory: %w", err)
	}

	content, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("reading startup script: %w", err)
	}

	if err := os.WriteFile(dst, content, 0o600); err != nil { //nolint:gosec // G703 a script name phenix made
		return fmt.Errorf("writing startup C2 script: %w", err)
	}

	return nil
}

// startupC2Commands builds the minimega send and exec commands for a startup script.
func startupC2Commands(exp *types.Experiment, filename string, executor startupC2Executor) (string, string, string) {
	var (
		relPath   = path.Join(exp.Spec.ExperimentName(), filepath.Base(filename))
		guestPath = path.Join("/tmp/miniccc/files", relPath)

		send = "send " + relPath
	)

	switch executor {
	case startupC2Windows:
		return send, fmt.Sprintf("exec cmd /c 'powershell.exe -noprofile -executionpolicy bypass -file %s'", guestPath), relPath
	case startupC2Linux:
		fallthrough
	default:
		return send, "exec bash " + guestPath, relPath
	}
}

// removeStartupC2Commands removes previously generated startup C2 commands for idempotency.
func removeStartupC2Commands(exp *types.Experiment, node ifaces.NodeSpec) {
	setter, ok := node.(commandSetter)
	if !ok {
		return
	}

	stale := make(map[string]struct{})
	for _, filename := range startupC2ScriptNames(node.General().Hostname()) {
		for _, executor := range []startupC2Executor{startupC2Linux, startupC2Windows} {
			send, exec, _ := startupC2Commands(exp, filename, executor)
			stale[send] = struct{}{}
			stale[exec] = struct{}{}
		}
	}

	commands := node.Commands()
	filtered := make([]string, 0, len(commands))

	for _, command := range commands {
		if _, ok := stale[command]; ok {
			continue
		}

		filtered = append(filtered, command)
	}

	setter.SetCommands(filtered)
}

// StartupC2ScriptFiles returns the startup scripts that the startup app may
// stage for the C2 delivery to exp's VMs, relative to minimega's files
// directory, so the delete of exp can remove them.
func StartupC2ScriptFiles(exp *types.Experiment) []string {
	var files []string

	for _, node := range exp.Spec.Topology().Nodes() {
		if node.External() {
			continue
		}

		for _, name := range startupC2ScriptNames(node.General().Hostname()) {
			_, _, relPath := startupC2Commands(exp, name, startupC2Linux)
			files = append(files, relPath)
		}
	}

	return files
}

// startupC2ScriptNames returns the generated startup script names for a node.
func startupC2ScriptNames(hostname string) []string {
	return []string{
		hostname + "-hostname.sh",
		hostname + "-timezone.sh",
		hostname + "-interfaces.sh",
		hostname + "-domain.sh",
		hostname + "-startup.txt",
		hostname + "-startup.ps1",
	}
}

// removeStartupInjections removes only injections owned by the startup app.
func removeStartupInjections(node ifaces.NodeSpec) {
	removeInjectionDestinations(node, map[string]struct{}{
		linuxHostnameInjectDst:      {},
		linuxTimezoneInjectDst:      {},
		linuxIfaceInjectDst:         {},
		linuxDomainInjectDst:        {},
		windowsStartupInjectDst:     {},
		windowsCredentialsInjectDst: {},
		windowsStartupWrapperDst:    {},
		windowsSchedulerDst:         {},
		"/" + windowsSchedulerDst:   {},
	})
}

// removeWindowsStartupWrapperInjections removes the startup-owned Windows
// wrapper and Start Menu scheduler injections.
func removeWindowsStartupWrapperInjections(node ifaces.NodeSpec) {
	removeInjectionDestinations(node, map[string]struct{}{
		windowsStartupWrapperDst:  {},
		windowsSchedulerDst:       {},
		"/" + windowsSchedulerDst: {},
	})
}

// removeInjectionDestinations filters node injections whose destinations match dsts.
func removeInjectionDestinations(node ifaces.NodeSpec, dsts map[string]struct{}) {
	injections := node.Injections()
	filtered := make([]ifaces.NodeInjection, 0, len(injections))

	for _, injection := range injections {
		if _, ok := dsts[injection.Dst()]; ok {
			continue
		}

		filtered = append(filtered, injection)
	}

	node.SetInjections(filtered)
}

// checkFirecrackerBootFiles marks a firecracker node do-not-boot and warns
// when its kernel or initrd file is missing, as PreStart does for a missing
// disk image. A relative path is in imageDir.
func checkFirecrackerBootFiles(ctx context.Context, node ifaces.NodeSpec, imageDir string) {
	for _, file := range []string{node.Hardware().Kernel(), node.Hardware().Initrd()} {
		if file == "" {
			continue
		}

		if !filepath.IsAbs(file) {
			file = imageDir + file
		}

		if _, err := os.Stat(file); !os.IsNotExist(err) {
			continue
		}

		node.General().SetDoNotBoot(true)
		plog.Warn(
			plog.TypeSystem,
			"firecracker boot file not found; node will not boot",
			"node", node.General().Hostname(),
			"file", file,
		)

		notes.AddWarnings(ctx, false, fmt.Errorf(
			"node %q will not boot: firecracker boot file %q not found",
			node.General().Hostname(), file,
		))
	}
}

//nolint:cyclop,funlen,gocyclo,maintidx // complex logic
func (s Startup) PreStart(ctx context.Context, exp *types.Experiment) error {
	var (
		startupDir = exp.Spec.BaseDir() + "/startup"
		imageDir   = common.PhenixBase + "/images/"

		// detect duplicate IPs within a VLAN (VLAN|IP --> hostname)
		ips = make(map[string]string)
	)

	err := os.MkdirAll(startupDir, 0o750)
	if err != nil {
		return fmt.Errorf("creating experiment startup directory path: %w", err)
	}

	for _, node := range exp.Spec.Topology().Nodes() {
		// check for duplicate IPs (including any non-minimega topology nodes)
		if node.Network() != nil && node.Network().Interfaces() != nil {
			for _, iface := range node.Network().Interfaces() {
				if iface.Address() == "" {
					continue
				}

				ip := net.ParseIP(iface.Address())
				if ip == nil {
					return fmt.Errorf(
						"invalid IP %s provided for %s",
						iface.Address(),
						node.General().Hostname(),
					)
				}

				key := iface.Address()

				if util.PrivateIP(ip) {
					key = fmt.Sprintf("%s|%s", iface.VLAN(), iface.Address())
					if h, ok := ips[key]; ok {
						return fmt.Errorf(
							"duplicate private IP detected on VLAN %s: %s and %s both have %s configured",
							iface.VLAN(),
							h,
							node.General().Hostname(),
							iface.Address(),
						)
					}
				} else {
					if h, ok := ips[key]; ok {
						return fmt.Errorf(
							"duplicate public IP detected: %s and %s both have %s configured",
							h,
							node.General().Hostname(),
							iface.Address(),
						)
					}
				}

				ips[key] = node.General().Hostname()

				// Warn if a gateway is not on the interfaces subnet
				if !node.External() && iface.Gateway() != "" {
					if _, subnet, err := net.ParseCIDR(
						fmt.Sprintf("%s/%d", iface.Address(), iface.Mask()),
					); err == nil {
						if gw := net.ParseIP(iface.Gateway()); gw != nil && !subnet.Contains(gw) {
							notes.AddWarnings(ctx, false, fmt.Errorf(
								"node %q interface %q gateway %s is outside the interface subnet %s (ok only with an on-link route)",
								node.General().Hostname(), iface.Name(), iface.Gateway(), subnet,
							))
						}
					}
				}
			}
		}

		if node.External() {
			continue
		}

		// Ensure a node has at least one drive
		drives := node.Hardware().Drives()
		if len(drives) == 0 {
			return fmt.Errorf(
				"node %q has no drives defined; cannot determine disk image",
				node.General().Hostname(),
			)
		}

		// Check if user provided an absolute path to image. If not, prepend path
		// with default image path.
		imagePath := drives[0].Image()

		if !filepath.IsAbs(imagePath) {
			imagePath = imageDir + imagePath
		}

		// check if the disk image is present, if not set do not boot to true and warn user
		if _, err := os.Stat(imagePath); os.IsNotExist(err) {
			node.General().SetDoNotBoot(true)
			plog.Warn(
				plog.TypeSystem,
				"disk image not found; node will not boot",
				"node", node.General().Hostname(),
				"image", imagePath,
			)

			notes.AddWarnings(ctx, false, fmt.Errorf(
				"node %q will not boot: disk image %q not found",
				node.General().Hostname(), imagePath,
			))
		}

		if node.General().VMType() == firecracker.VMType {
			checkFirecrackerBootFiles(ctx, node, imageDir)
		}

		useC2 := startupC2DeliveryEnabled(node)
		suppressStartupInjects := startupViaCCEnabled(node)

		removeStartupC2Commands(exp, node)

		if suppressStartupInjects {
			removeStartupInjections(node)
		}

		// if type is router, skip it and continue
		if strings.EqualFold(node.Type(), "Router") {
			continue
		}

		// Skip generating startup scripts/templates for this node if default
		// apps are disabled, now that the checks/normalization above (which
		// should always run) have been performed.
		if !defaultAppsEnabled(node) {
			continue
		}

		// Check to see if a scenario exists for this experiment and if it
		// contains a "startup" app. If so, store it for later use
		var startupApp ifaces.ScenarioApp

		for _, app := range exp.Apps() {
			if app.Name() == appNameStartup {
				startupApp = app
			}
		}

		setHostname := startupSetHostnameEnabled(node)

		switch strings.ToLower(node.Hardware().OSType()) {
		case osLinux, osRHEL, osCentOS:
			var (
				hostnameFile = startupDir + "/" + node.General().Hostname() + "-hostname.sh"
				timezoneFile = startupDir + "/" + node.General().Hostname() + "-timezone.sh"
				ifaceFile    = startupDir + "/" + node.General().Hostname() + "-interfaces.sh"
			)

			if setHostname {
				addStartupInject(node, hostnameFile, linuxHostnameInjectDst, suppressStartupInjects)
			} else {
				removeInjectionDestinations(node, map[string]struct{}{
					linuxHostnameInjectDst: {},
				})
			}

			addStartupInject(node, timezoneFile, linuxTimezoneInjectDst, suppressStartupInjects)
			addStartupInject(node, ifaceFile, linuxIfaceInjectDst, suppressStartupInjects)

			timeZone := "Etc/UTC"

			if setHostname {
				err := tmpl.CreateFileFromTemplate(
					"linux_hostname.tmpl",
					node.General().Hostname(),
					hostnameFile,
				)
				if err != nil {
					return fmt.Errorf("generating linux hostname script: %w", err)
				}
			}

			err := tmpl.CreateFileFromTemplate("linux_timezone.tmpl", timeZone, timezoneFile)
			if err != nil {
				return fmt.Errorf("generating linux timezone script: %w", err)
			}

			err = tmpl.CreateFileFromTemplate("linux_interfaces.tmpl", node, ifaceFile)
			if err != nil {
				return fmt.Errorf("generating linux interfaces script: %w", err)
			}

			if useC2 {
				if setHostname {
					if err := addStartupC2Script(exp, node, hostnameFile, startupC2Linux); err != nil {
						return err
					}
				}

				if err := addStartupC2Script(exp, node, timezoneFile, startupC2Linux); err != nil {
					return err
				}

				if err := addStartupC2Script(exp, node, ifaceFile, startupC2Linux); err != nil {
					return err
				}
			}

			if startupApp != nil {
				for _, host := range startupApp.Hosts() {
					if host.Hostname() == node.General().Hostname() {
						join, err := joinsDomain(host.Hostname(), host.Metadata(), "domain", "username", "password")
						if err != nil {
							return err
						}

						if !join {
							continue
						}

						domainFile := startupDir + "/" + node.General().Hostname() + "-domain.sh"

						addStartupInject(node, domainFile, linuxDomainInjectDst, suppressStartupInjects)

						err = tmpl.CreateFileFromTemplate(
							"linux_domain.tmpl",
							host.Metadata(),
							domainFile,
						)
						if err != nil {
							return fmt.Errorf("generating linux domain script: %w", err)
						}

						if useC2 {
							if err := addStartupC2Script(exp, node, domainFile, startupC2Linux); err != nil {
								return err
							}
						}
					}
				}
			}

		case osWindows:
			startupFile := startupDir + "/" + node.General().Hostname() + "-startup.ps1"

			addStartupInject(node, startupFile, windowsStartupInjectDst, suppressStartupInjects)

			// The wrapper runs every script staged in /phenix/startup, and the
			// Start Menu scheduler registers the wrapper as an on-start
			// scheduled task. C2 delivery executes the generated script
			// directly, so neither is needed then.
			if useC2 {
				removeWindowsStartupWrapperInjections(node)
			} else if err := addWindowsStartupWrapperInjects(node, startupDir, suppressStartupInjects); err != nil {
				return err
			}

			// Temporary struct to send to the Windows Startup template.
			data := struct {
				Node        ifaces.NodeSpec
				Metadata    map[string]any
				SetHostname bool
			}{
				Node:        node,
				Metadata:    make(map[string]any),
				SetHostname: setHostname,
			}

			// If startup app exists, see if this node has a metadata entry
			// in the scenario app configuration.
			if startupApp != nil {
				for _, host := range startupApp.Hosts() {
					if host.Hostname() == node.General().Hostname() {
						data.Metadata = host.Metadata()
					}
				}
			}

			// The script also sets the domain controller as the DNS server.
			_, err := joinsDomain(node.General().Hostname(), data.Metadata, "ip", "domain", "username", "password")
			if err != nil {
				return err
			}

			credentialsFile := startupDir + "/" + node.General().Hostname() + "-startup.txt"

			if data.Metadata["domain_controller"] != nil || data.Metadata["auto_logon"] != nil {
				addStartupInject(node, credentialsFile, windowsCredentialsInjectDst, suppressStartupInjects)

				err = tmpl.CreateFileFromTemplate("windows_credentials.tmpl", data.Metadata, credentialsFile)
				if err != nil {
					return fmt.Errorf("generating windows startup credentials: %w", err)
				}

				if useC2 {
					if err := addStartupC2File(exp, node, credentialsFile); err != nil {
						return err
					}
				}
			} else {
				removeInjectionDestinations(node, map[string]struct{}{
					windowsCredentialsInjectDst: {},
				})
			}

			err = tmpl.CreateFileFromTemplate("windows_startup.tmpl", data, startupFile)
			if err != nil {
				return fmt.Errorf("generating windows startup script: %w", err)
			}

			if useC2 {
				if err := addStartupC2Script(exp, node, startupFile, startupC2Windows); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func (*Startup) PostLaunch(context.Context, *types.Experiment) error {
	return nil
}

func (s *Startup) PostStart(ctx context.Context, exp *types.Experiment) error {
	for _, node := range exp.Spec.Topology().Nodes() {
		if node.External() {
			continue
		}

		// The autotunnel annotation is independent of default apps, so it is
		// honored regardless of whether default apps are enabled for this node.
		if annotation, ok := node.GetAnnotation("phenix/startup-autotunnel"); ok {
			var tunnels []string

			err := mapstructure.Decode(annotation, &tunnels)
			if err != nil {
				plog.Error(
					plog.TypeSystem,
					"parsing phenix/startup-autotunnel annotation",
					"exp",
					exp.Metadata.Name,
					"vm",
					node.General().Hostname(),
					"err",
					err,
				)
			} else {
				for _, config := range tunnels {
					tunnel := CreateTunnel{ //nolint:exhaustruct // partial initialization
						Experiment: exp.Metadata.Name,
						VM:         node.General().Hostname(),
						User:       "bot",
					}

					tokens := strings.Split(config, ":")

					switch len(tokens) {
					case tunnelConfigPartsPortOnly:
						tunnel.Sport = tokens[0]
						tunnel.Dhost = "127.0.0.1"
						tunnel.Dport = tokens[0]
					case tunnelConfigPartsPortHost:
						tunnel.Sport = tokens[0]
						tunnel.Dhost = "127.0.0.1"
						tunnel.Dport = tokens[1]
					case tunnelConfigPartsPortHostDest:
						tunnel.Sport = tokens[0]
						tunnel.Dhost = tokens[1]
						tunnel.Dport = tokens[2]
					default:
						plog.Error(
							plog.TypeSystem,
							"invalid phenix/startup-autotunnel annotation",
							"value",
							config,
						)
					}

					// a dry run launches no VMs, so there is nothing to tunnel to
					if tunnel.Sport != "" && !s.options.DryRun {
						go func(exp, vm string, msg CreateTunnel) {
							switch strings.ToUpper(msg.Dport) {
							case "VNC": // doesn't require miniccc agent
								pubsub.Publish("create-tunnel", msg)
							default:
								err := mm.IsC2ClientActive(mm.C2NS(exp), mm.C2VM(vm))
								if err == nil {
									pubsub.Publish("create-tunnel", msg)
								}
							}
						}(exp.Metadata.Name, node.General().Hostname(), tunnel)
					}
				}
			}
		}
	}

	return nil
}

func (Startup) Running(ctx context.Context, exp *types.Experiment) error {
	return nil
}

func (Startup) Cleanup(ctx context.Context, exp *types.Experiment) error {
	return nil
}
