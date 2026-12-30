package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"

	"phenix/store"
	"phenix/types"
	v1 "phenix/types/version/v1"
	v2 "phenix/types/version/v2"
	"phenix/util/mm"
	"phenix/util/notes"
	"phenix/util/polltest"
	"phenix/util/pubsub"
)

func TestStartupPreStartC2TriggerMatrix(t *testing.T) {
	tests := []struct {
		name             string
		annotations      map[string]any
		snapshot         bool
		injectPartition  int
		wantCommands     bool
		wantStartupInj   bool
		wantStagedScript bool
	}{
		{
			name:             "annotation enabled on injectable node",
			annotations:      map[string]any{startupViaCCAnnotation: true},
			snapshot:         true,
			injectPartition:  1,
			wantCommands:     true,
			wantStartupInj:   false,
			wantStagedScript: true,
		},
		{
			name:             "inject partition zero",
			snapshot:         true,
			injectPartition:  0,
			wantCommands:     true,
			wantStartupInj:   true,
			wantStagedScript: true,
		},
		{
			name:            "snapshot false without annotation",
			snapshot:        false,
			injectPartition: 1,
			wantCommands:    false,
			wantStartupInj:  true,
		},
		{
			name:            "normal injectable node",
			snapshot:        true,
			injectPartition: 1,
			wantCommands:    false,
			wantStartupInj:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := newStartupTestNode(t, "linux1", osLinux, tt.snapshot, tt.injectPartition)
			node.AnnotationsF = tt.annotations

			if got := StartupUsesC2(node); got != tt.wantCommands {
				t.Errorf("StartupUsesC2() = %v, want %v as PreStart sends commands", got, tt.wantCommands)
			}

			if got := StartupInjects(node); got != tt.wantStartupInj {
				t.Errorf("StartupInjects() = %v, want %v as PreStart adds injects", got, tt.wantStartupInj)
			}

			exp, mmDir := newStartupTestExperiment(t, node, nil)
			runStartupPreStart(t, exp, mmDir)

			wantCommands := []string{
				"send exp1/linux1-hostname.sh",
				"exec bash /tmp/miniccc/files/exp1/linux1-hostname.sh",
				"send exp1/linux1-timezone.sh",
				"exec bash /tmp/miniccc/files/exp1/linux1-timezone.sh",
				"send exp1/linux1-interfaces.sh",
				"exec bash /tmp/miniccc/files/exp1/linux1-interfaces.sh",
			}

			for _, command := range wantCommands {
				if got := hasCommand(node, command); got != tt.wantCommands {
					t.Fatalf("command %q present = %v, want %v", command, got, tt.wantCommands)
				}
			}

			for _, dst := range []string{linuxHostnameInjectDst, linuxTimezoneInjectDst, linuxIfaceInjectDst} {
				if got := hasInjection(node, dst); got != tt.wantStartupInj {
					t.Fatalf("injection %q present = %v, want %v", dst, got, tt.wantStartupInj)
				}
			}

			staged := filepath.Join(mmDir, "exp1", "linux1-hostname.sh")
			_, err := os.Stat(staged)
			if tt.wantStagedScript && err != nil {
				t.Fatalf("expected staged script %s: %v", staged, err)
			}
			if !tt.wantStagedScript && !os.IsNotExist(err) {
				t.Fatalf("unexpected staged script %s", staged)
			}
		})
	}
}

// StartupUsesC2 is false for the nodes whose startup scripts PreStart skips: routers, nodes with the default apps
// off or set to not boot, and operating systems it makes no scripts for.
func TestStartupUsesC2Skips(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		modify func(*v1.Node)
		want   bool
	}{
		"windows":           {modify: func(n *v1.Node) { n.HardwareF.OSTypeF = osWindows }, want: true},
		"router":            {modify: func(n *v1.Node) { n.TypeF = "Router" }},
		"default apps off":  {modify: func(n *v1.Node) { n.AnnotationsF[defaultAppsAnnotation] = false }},
		"other os":          {modify: func(n *v1.Node) { n.HardwareF.OSTypeF = "plan9" }},
		"do not boot":       {modify: func(n *v1.Node) { n.GeneralF.DoNotBootF = boolPtr(true) }},
		"linux, C2 enabled": {modify: func(*v1.Node) {}, want: true},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			node := newStartupTestNode(t, "n1", osLinux, true, 1)
			node.AnnotationsF = map[string]any{startupViaCCAnnotation: true}
			tc.modify(node)

			if got := StartupUsesC2(node); got != tc.want {
				t.Errorf("StartupUsesC2() = %v, want %v", got, tc.want)
			}
		})
	}
}

// StartupInjects is false for the nodes whose startup scripts PreStart does not inject: routers, nodes with the
// default apps off or startup via cc on, and other operating systems.
func TestStartupInjects(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		modify func(*v1.Node)
		want   bool
	}{
		"linux":            {modify: func(*v1.Node) {}, want: true},
		"windows":          {modify: func(n *v1.Node) { n.HardwareF.OSTypeF = osWindows }, want: true},
		"router":           {modify: func(n *v1.Node) { n.TypeF = "Router" }},
		"default apps off": {modify: func(n *v1.Node) { n.AnnotationsF = map[string]any{defaultAppsAnnotation: false} }},
		"startup via cc":   {modify: func(n *v1.Node) { n.AnnotationsF = map[string]any{startupViaCCAnnotation: true} }},
		"other os":         {modify: func(n *v1.Node) { n.HardwareF.OSTypeF = "plan9" }},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			node := newStartupTestNode(t, "n1", osLinux, true, 1)
			tc.modify(node)

			if got := StartupInjects(node); got != tc.want {
				t.Errorf("StartupInjects() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStartupPreStartWindowsC2Commands(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 0)
	exp, mmDir := newStartupTestExperiment(t, node, nil)

	runStartupPreStart(t, exp, mmDir)

	wantSend := "send exp1/win1-startup.ps1"
	wantExec := "exec cmd /c 'powershell.exe -noprofile -executionpolicy bypass -file /tmp/miniccc/files/exp1/win1-startup.ps1'"

	if !hasCommand(node, wantSend) {
		t.Fatalf("missing command %q", wantSend)
	}
	if !hasCommand(node, wantExec) {
		t.Fatalf("missing command %q", wantExec)
	}
	if !hasInjection(node, windowsStartupInjectDst) {
		t.Fatalf("expected Windows startup script injection to remain for inject partition 0")
	}
	if hasInjection(node, windowsStartupWrapperDst) {
		t.Fatalf("unexpected Windows startup wrapper injection with C2 delivery")
	}
	if hasInjection(node, windowsSchedulerDst) || hasInjection(node, "/"+windowsSchedulerDst) {
		t.Fatalf("unexpected Windows Start Menu scheduler injection with C2 delivery")
	}

	staged := filepath.Join(mmDir, "exp1", "win1-startup.ps1")
	if _, err := os.Stat(staged); err != nil {
		t.Fatalf("expected staged Windows script %s: %v", staged, err)
	}
}

func TestStartupPreStartWindowsWrapperInjections(t *testing.T) {
	tests := []struct {
		name        string
		annotations map[string]any
		wantWrapper bool
	}{
		{
			name:        "disk injection",
			wantWrapper: true,
		},
		{
			name:        "startup via cc suppresses wrapper",
			annotations: map[string]any{startupViaCCAnnotation: true},
			wantWrapper: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := newStartupTestNode(t, "win1", osWindows, true, 1)
			node.AnnotationsF = tt.annotations

			exp, mmDir := newStartupTestExperiment(t, node, nil)
			runStartupPreStart(t, exp, mmDir)

			for _, dst := range []string{windowsStartupWrapperDst, windowsSchedulerDst} {
				if got := hasInjection(node, dst); got != tt.wantWrapper {
					t.Fatalf("injection %q present = %v, want %v", dst, got, tt.wantWrapper)
				}
			}

			if !tt.wantWrapper {
				return
			}

			startupDir := filepath.Join(exp.Spec.BaseDir(), "startup")

			for _, asset := range []string{windowsStartupWrapperAsset, windowsSchedulerAsset} {
				if _, err := os.Stat(filepath.Join(startupDir, asset)); err != nil {
					t.Fatalf("expected restored asset %s: %v", asset, err)
				}
			}
		})
	}
}

func TestStartupPreStartAnnotationPreservesUnrelatedInjections(t *testing.T) {
	node := newStartupTestNode(t, "linux1", osLinux, true, 1)
	node.AnnotationsF = map[string]any{startupViaCCAnnotation: true}
	node.InjectionsF = []*v1.Injection{
		{SrcF: "user-file", DstF: "/etc/user-file"},
		{SrcF: "old-hostname", DstF: linuxHostnameInjectDst},
		{SrcF: "old-wrapper", DstF: windowsStartupWrapperDst},
		{SrcF: "old-scheduler", DstF: windowsSchedulerDst},
	}

	exp, mmDir := newStartupTestExperiment(t, node, nil)
	runStartupPreStart(t, exp, mmDir)

	if !hasInjection(node, "/etc/user-file") {
		t.Fatalf("expected unrelated user injection to remain")
	}
	if hasInjection(node, linuxHostnameInjectDst) {
		t.Fatalf("unexpected startup app injection")
	}
	if hasInjection(node, windowsStartupWrapperDst) {
		t.Fatalf("unexpected Windows startup wrapper injection")
	}
	if hasInjection(node, windowsSchedulerDst) {
		t.Fatalf("unexpected scheduler injection")
	}
	if !hasCommand(node, "send exp1/linux1-hostname.sh") {
		t.Fatalf("expected startup C2 send command")
	}
}

func TestStartupPreStartRemovesWindowsWrapperInjectionsForC2Delivery(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 0)
	node.InjectionsF = []*v1.Injection{
		{SrcF: "user-file", DstF: "/etc/user-file"},
		{SrcF: "old-wrapper", DstF: windowsStartupWrapperDst},
		{SrcF: "old-scheduler", DstF: windowsSchedulerDst},
		{SrcF: "old-scheduler-abs", DstF: "/" + windowsSchedulerDst},
	}

	exp, mmDir := newStartupTestExperiment(t, node, nil)
	runStartupPreStart(t, exp, mmDir)

	if !hasInjection(node, "/etc/user-file") {
		t.Fatalf("expected unrelated user injection to remain")
	}
	if !hasInjection(node, windowsStartupInjectDst) {
		t.Fatalf("expected current Windows startup injection to remain")
	}
	if hasInjection(node, windowsStartupWrapperDst) {
		t.Fatalf("unexpected Windows startup wrapper injection with C2 delivery")
	}
	if hasInjection(node, windowsSchedulerDst) || hasInjection(node, "/"+windowsSchedulerDst) {
		t.Fatalf("unexpected Windows Start Menu scheduler injection with C2 delivery")
	}
	if !hasCommand(node, "send exp1/win1-startup.ps1") {
		t.Fatalf("expected startup C2 command")
	}
}

func TestStartupPreStartC2CommandsAreIdempotent(t *testing.T) {
	node := newStartupTestNode(t, "linux1", osLinux, true, 0)
	exp, mmDir := newStartupTestExperiment(t, node, nil)

	runStartupPreStart(t, exp, mmDir)
	first := append([]string(nil), node.CommandsF...)

	runStartupPreStart(t, exp, mmDir)
	second := append([]string(nil), node.CommandsF...)

	if !reflect.DeepEqual(first, second) {
		t.Fatalf("commands changed after second PreStart:\nfirst:  %#v\nsecond: %#v", first, second)
	}
	if len(second) != 6 {
		t.Fatalf("expected 6 startup C2 commands, got %d: %#v", len(second), second)
	}
}

func TestStartupPreStartRemovesStaleC2Commands(t *testing.T) {
	node := newStartupTestNode(t, "linux1", osLinux, true, 1)
	node.CommandsF = []string{
		"send exp1/linux1-hostname.sh",
		"exec bash /tmp/miniccc/files/exp1/linux1-hostname.sh",
		"exec df -h",
	}

	exp, mmDir := newStartupTestExperiment(t, node, nil)
	runStartupPreStart(t, exp, mmDir)

	if hasCommand(node, "send exp1/linux1-hostname.sh") {
		t.Fatalf("unexpected stale startup C2 send command")
	}
	if hasCommand(node, "exec bash /tmp/miniccc/files/exp1/linux1-hostname.sh") {
		t.Fatalf("unexpected stale startup C2 exec command")
	}
	if !hasCommand(node, "exec df -h") {
		t.Fatalf("expected user command to remain")
	}
}

func TestStartupViaCCAnnotationValues(t *testing.T) {
	tests := []struct {
		name string
		val  any
		want bool
	}{
		{name: "bool true", val: true, want: true},
		{name: "bool false", val: false, want: false},
		{name: "string true", val: "true", want: true},
		{name: "string false", val: "false", want: false},
		{name: "string zero", val: "0", want: false},
		{name: "int zero", val: 0, want: false},
		{name: "int one", val: 1, want: true},
		{name: "int64 zero", val: int64(0), want: false},
		{name: "int64 one", val: int64(1), want: true},
		{name: "float zero", val: float64(0), want: false},
		{name: "float one", val: float64(1), want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := newStartupTestNode(t, "linux1", osLinux, true, 1)
			node.AnnotationsF = map[string]any{startupViaCCAnnotation: tt.val}

			if got := startupViaCCEnabled(node); got != tt.want {
				t.Fatalf("startupViaCCEnabled = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStartupPreStartLinuxDomainScriptUsesC2(t *testing.T) {
	node := newStartupTestNode(t, "linux1", osLinux, true, 0)
	scenario := &v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{
		{
			NameF: "startup",
			HostsF: []*v2.ScenarioAppHost{
				{
					HostnameF: "linux1",
					MetadataF: map[string]any{
						"domain_controller": map[string]any{
							"username": "admin",
							"password": "password",
							"domain":   "example.test",
						},
					},
				},
			},
		},
	}}

	exp, mmDir := newStartupTestExperiment(t, node, scenario)
	runStartupPreStart(t, exp, mmDir)

	if !hasCommand(node, "send exp1/linux1-domain.sh") {
		t.Fatalf("expected domain script send command")
	}
	if !hasCommand(node, "exec bash /tmp/miniccc/files/exp1/linux1-domain.sh") {
		t.Fatalf("expected domain script exec command")
	}
	if _, err := os.Stat(filepath.Join(mmDir, "exp1", "linux1-domain.sh")); err != nil {
		t.Fatalf("expected staged domain script: %v", err)
	}
}

func TestStartupSetHostnameAnnotationValues(t *testing.T) {
	tests := []struct {
		name        string
		annotations map[string]any
		want        bool
	}{
		{name: "absent defaults to true", annotations: nil, want: true},
		{name: "bool true", annotations: map[string]any{startupSetHostnameAnnotation: true}, want: true},
		{name: "bool false", annotations: map[string]any{startupSetHostnameAnnotation: false}, want: false},
		{name: "string true ignored", annotations: map[string]any{startupSetHostnameAnnotation: "true"}, want: true},
		{name: "string false ignored", annotations: map[string]any{startupSetHostnameAnnotation: "false"}, want: true},
		{name: "string zero ignored", annotations: map[string]any{startupSetHostnameAnnotation: "0"}, want: true},
		{name: "int zero ignored", annotations: map[string]any{startupSetHostnameAnnotation: 0}, want: true},
		{name: "int64 zero ignored", annotations: map[string]any{startupSetHostnameAnnotation: int64(0)}, want: true},
		{name: "float64 zero ignored", annotations: map[string]any{startupSetHostnameAnnotation: float64(0)}, want: true},
		{name: "int one ignored", annotations: map[string]any{startupSetHostnameAnnotation: 1}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := newStartupTestNode(t, "linux1", osLinux, true, 1)
			node.AnnotationsF = tt.annotations

			if got := startupSetHostnameEnabled(node); got != tt.want {
				t.Fatalf("startupSetHostnameEnabled = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStartupPreStartLinuxSkipsHostname(t *testing.T) {
	node := newStartupTestNode(t, "linux1", osLinux, true, 1)
	node.AnnotationsF = map[string]any{startupSetHostnameAnnotation: false}
	node.InjectionsF = []*v1.Injection{
		{SrcF: "user-file", DstF: "/etc/user-file"},
		{SrcF: "old-hostname", DstF: linuxHostnameInjectDst},
	}

	exp, mmDir := newStartupTestExperiment(t, node, nil)
	runStartupPreStart(t, exp, mmDir)

	if hasInjection(node, linuxHostnameInjectDst) {
		t.Fatalf("unexpected hostname injection %q when %s is false", linuxHostnameInjectDst, startupSetHostnameAnnotation)
	}
	if !hasInjection(node, "/etc/user-file") {
		t.Fatalf("expected unrelated user injection to remain")
	}
	for _, dst := range []string{linuxTimezoneInjectDst, linuxIfaceInjectDst} {
		if !hasInjection(node, dst) {
			t.Fatalf("expected injection %q to remain", dst)
		}
	}

	hostnameScript := filepath.Join(exp.Spec.BaseDir(), "startup", "linux1-hostname.sh")
	if _, err := os.Stat(hostnameScript); !os.IsNotExist(err) {
		t.Fatalf("unexpected hostname script %s", hostnameScript)
	}
}

func TestStartupPreStartLinuxC2SkipsHostname(t *testing.T) {
	node := newStartupTestNode(t, "linux1", osLinux, true, 0)
	node.AnnotationsF = map[string]any{startupSetHostnameAnnotation: false}

	exp, mmDir := newStartupTestExperiment(t, node, nil)
	runStartupPreStart(t, exp, mmDir)

	for _, cmd := range []string{
		"send exp1/linux1-hostname.sh",
		"exec bash /tmp/miniccc/files/exp1/linux1-hostname.sh",
	} {
		if hasCommand(node, cmd) {
			t.Fatalf("unexpected hostname C2 command %q", cmd)
		}
	}
	for _, cmd := range []string{
		"send exp1/linux1-timezone.sh",
		"exec bash /tmp/miniccc/files/exp1/linux1-timezone.sh",
		"send exp1/linux1-interfaces.sh",
		"exec bash /tmp/miniccc/files/exp1/linux1-interfaces.sh",
	} {
		if !hasCommand(node, cmd) {
			t.Fatalf("expected C2 command %q", cmd)
		}
	}

	staged := filepath.Join(mmDir, "exp1", "linux1-hostname.sh")
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("unexpected staged hostname script %s", staged)
	}
}

// PowerShell logs the text of the Windows startup script, so PreStart gives the
// passwords to the guest in a separate file, which the script deletes.
func TestStartupPreStartWindowsCredentials(t *testing.T) {
	joinPassword := "join'$pw\u00e9\r\nend"

	node := newStartupTestNode(t, "win1", osWindows, true, 0)
	exp, mmDir := newStartupTestExperiment(t, node, &v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{
		{
			NameF: appNameStartup,
			HostsF: []*v2.ScenarioAppHost{{
				HostnameF: "win1",
				MetadataF: map[string]any{
					"domain_controller": map[string]any{
						"ip": "192.0.2.10", "domain": "example.test", "username": "admin", "password": joinPassword,
					},
					"auto_logon": map[string]any{"username": "student", "password": "logon-pw"},
				},
			}},
		},
	}})

	runStartupPreStart(t, exp, mmDir)

	startupDir := filepath.Join(exp.Spec.BaseDir(), "startup")

	credentials, err := os.ReadFile(filepath.Join(startupDir, "win1-startup.txt"))
	if err != nil {
		t.Fatalf("reading generated credentials file: %v", err)
	}
	want := base64.StdEncoding.EncodeToString([]byte(joinPassword)) + "\nbG9nb24tcHc=\n"
	if got := string(credentials); got != want {
		t.Errorf("credentials file = %q, want %q", got, want)
	}

	script, err := os.ReadFile(filepath.Join(startupDir, "win1-startup.ps1"))
	if err != nil {
		t.Fatalf("reading generated windows startup script: %v", err)
	}
	for _, password := range []string{"join'", "$pw", "logon-pw"} {
		if strings.Contains(string(script), password) {
			t.Errorf("windows startup script contains the password text %q", password)
		}
	}
	if !strings.Contains(string(script), "Phenix-DeletePasswords\n    Restart-Computer") {
		t.Error("windows startup script does not delete the credentials file before the restart")
	}

	if !hasInjection(node, windowsCredentialsInjectDst) {
		t.Errorf("missing injection %q", windowsCredentialsInjectDst)
	}

	send := slices.Index(node.CommandsF, "send exp1/win1-startup.txt")
	exec := slices.IndexFunc(node.CommandsF, func(cmd string) bool { return strings.HasPrefix(cmd, "exec ") })
	if send < 0 || exec < send {
		t.Errorf("commands = %q, want the credentials file sent before the script runs", node.CommandsF)
	}
}

func TestStartupPreStartWindowsSkipsHostname(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 1)
	node.AnnotationsF = map[string]any{startupSetHostnameAnnotation: false}

	exp, mmDir := newStartupTestExperiment(t, node, nil)
	runStartupPreStart(t, exp, mmDir)

	startupScript := filepath.Join(exp.Spec.BaseDir(), "startup", "win1-startup.ps1")
	content, err := os.ReadFile(startupScript)
	if err != nil {
		t.Fatalf("reading generated windows startup script: %v", err)
	}

	if !strings.Contains(string(content), "if ($true) {") {
		t.Fatalf("expected windows startup script to bypass hostname check, got:\n%s", content)
	}
	if strings.Contains(string(content), `$host_name -ceq "win1"`) {
		t.Fatalf("unexpected hostname comparison in windows startup script")
	}
}

func TestWindowsSerialQEMUArgumentsPreserveUserText(t *testing.T) {
	socket := windowsSerialSocket("exp1", "win1")
	generated := windowsSerialQEMUArgs(socket)
	tests := []struct {
		name, input, want string
	}{
		{"generated only", generated, ""},
		{"quoted spaces", `-smbios "type=1,product=Control  Room"  ` + " " + generated,
			`-smbios "type=1,product=Control  Room"  `},
		{"unrelated device", `-device virtio-rng-pci,id=` + windowsSerialArgID + `-rng`,
			`-device virtio-rng-pci,id=` + windowsSerialArgID + `-rng`},
		{"quoted generated text", `-smbios "` + generated + `"`, `-smbios "` + generated + `"`},
		{"commented generated text", "# " + generated, "# " + generated},
		{"following argument", "-enable-kvm " + generated + " -no-reboot", "-enable-kvm -no-reboot"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := withoutWindowsSerialArgs(tt.input, socket); got != tt.want {
				t.Errorf("withoutWindowsSerialArgs() = %q, want %q", got, tt.want)
			}
		})
	}

	rapid.Check(t, func(t *rapid.T) {
		user := rapid.SampledFrom([]string{
			`-smbios "type=1,product=Control  Room"`,
			`-device virtio-rng-pci,id=` + windowsSerialArgID + `-rng`,
			"-enable-kvm\t ",
		}).Draw(t, "user")
		if got := withoutWindowsSerialArgs(user+" "+generated, socket); got != user {
			t.Fatalf("round trip = %q, want %q", got, user)
		}
	})
}

func TestWindowsSerialReconfigure(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*v1.Node)
	}{
		{"default apps disabled", func(n *v1.Node) { n.AnnotationsF = map[string]any{defaultAppsAnnotation: false} }},
		{"OS changed", func(n *v1.Node) { n.HardwareF.OSTypeF = "other" }},
		{"serial removed", func(n *v1.Node) { n.NetworkF.InterfacesF[0].TypeF = "ethernet" }},
		{"snapshot disabled", func(n *v1.Node) { n.GeneralF.SetSnapshot(false) }},
		{"injects disabled", func(n *v1.Node) { n.LabelsF = map[string]string{"disable-injects": ""} }},
		{"C2 enabled", func(n *v1.Node) { n.AnnotationsF = map[string]any{startupViaCCAnnotation: true} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			node := newStartupTestNode(t, "win1", osWindows, true, 1)
			node.NetworkF.InterfacesF = []*v1.Interface{{NameF: "S0", TypeF: "serial"}}
			exp, _ := newStartupTestExperiment(t, node, nil)
			original := `-smbios "type=1,product=Control  Room"  `
			node.AddAdvanced(qemuAppendKey, original)
			if err := (Serial{}).Configure(t.Context(), exp); err != nil {
				t.Fatal(err)
			}
			if !hasInjection(node, windowsSerialLauncherDst) || !hasInjection(node, windowsSerialBridgeDst) {
				t.Fatal("Configure() did not add serial injections")
			}
			tt.change(node)
			if err := (Serial{}).Configure(t.Context(), exp); err != nil {
				t.Fatal(err)
			}
			if got := node.Advanced()[qemuAppendKey]; got != original {
				t.Errorf("qemu-append after reconfigure = %q, want %q", got, original)
			}
			if hasInjection(node, windowsSerialLauncherDst) || hasInjection(node, windowsSerialBridgeDst) {
				t.Error("reconfigure retained serial injections")
			}
		})
	}
}

func TestWindowsSerialRenameAndReconfigure(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 1)
	node.NetworkF.InterfacesF = []*v1.Interface{{NameF: "S0", TypeF: "serial"}}
	exp, _ := newStartupTestExperiment(t, node, nil)

	if err := (Serial{}).Configure(t.Context(), exp); err != nil {
		t.Fatal(err)
	}

	oldSocket := windowsSerialSocket(exp.Metadata.Name, node.General().Hostname())
	exp.Metadata.Name = "exp-renamed"
	node.Advanced()[qemuAppendKey] = "-enable-kvm " + node.Advanced()[qemuAppendKey] +
		` -smbios "type=1,product=Control  Room"`
	if err := (Serial{}).Configure(t.Context(), exp); err != nil {
		t.Fatal(err)
	}

	got := node.Advanced()[qemuAppendKey]
	if strings.Contains(got, oldSocket) {
		t.Errorf("reconfigure after rename retained old socket path %q: %q", oldSocket, got)
	}
	if count := strings.Count(got, "-chardev socket,id="+windowsSerialArgID+"0a"); count != 1 {
		t.Errorf("reconfigure after rename has %d COM2 char devices, want 1: %q", count, got)
	}
	if !strings.Contains(got, "-enable-kvm") ||
		!strings.Contains(got, `-smbios "type=1,product=Control  Room"`) {
		t.Errorf("reconfigure after rename changed user qemu-append: %q", got)
	}
}

func TestWindowsSerialPrependBeforeTrailingComment(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 1)
	node.NetworkF.InterfacesF = []*v1.Interface{{NameF: "S0", TypeF: "serial"}}
	exp, _ := newStartupTestExperiment(t, node, nil)
	node.AddAdvanced(qemuAppendKey, "-enable-kvm # user comment")

	if err := (Serial{}).Configure(t.Context(), exp); err != nil {
		t.Fatal(err)
	}

	got := node.Advanced()[qemuAppendKey]
	generated := windowsSerialQEMUArgs(windowsSerialSocket(exp.Metadata.Name, node.General().Hostname()))
	if !strings.HasPrefix(got, generated+" ") {
		t.Errorf("generated QEMU options were not prepended: %q", got)
	}
	if !strings.HasSuffix(got, "-enable-kvm # user comment") {
		t.Errorf("user qemu-append text changed: %q", got)
	}
}

func TestWindowsSerialPreservesUserInjections(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 1)
	node.NetworkF.InterfacesF = []*v1.Interface{{NameF: "S0", TypeF: "serial"}}
	exp, _ := newStartupTestExperiment(t, node, nil)
	node.AddInject("/custom/serial.ps1", windowsSerialLauncherDst, "", "")
	node.AddInject("/custom/bridge.ps1", windowsSerialBridgeDst, "", "")
	ctx := notes.Context(t.Context(), false)
	if err := (Serial{}).Configure(ctx, exp); err != nil {
		t.Fatal(err)
	}
	if got := node.Injections(); len(got) != 2 || got[0].Src() != "/custom/serial.ps1" ||
		got[1].Src() != "/custom/bridge.ps1" {
		t.Errorf("Configure() changed user injections: %v", got)
	}
	if node.Advanced()[qemuAppendKey] != "" {
		t.Errorf("Configure() added UARTs despite injection collisions: %q", node.Advanced()[qemuAppendKey])
	}
	warnings := notes.Warnings(ctx, true)
	if len(warnings) != 1 || !strings.Contains(warnings[0].Error(), "injection destination") {
		t.Errorf("warnings = %v, want an injection collision warning", warnings)
	}
}

func TestWindowsSerialInjectionEligibilityWarnings(t *testing.T) {
	tests := []struct {
		name   string
		change func(*v1.Node)
		reason string
	}{
		{"snapshot disabled", func(n *v1.Node) { n.GeneralF.SetSnapshot(false) }, "snapshot is disabled"},
		{"injects disabled", func(n *v1.Node) { n.LabelsF = map[string]string{"disable-injects": ""} }, "injections are disabled"},
		{"C2 enabled", func(n *v1.Node) { n.AnnotationsF = map[string]any{startupViaCCAnnotation: true} }, "delivered by C2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := newStartupTestNode(t, "win1", osWindows, true, 1)
			node.NetworkF.InterfacesF = []*v1.Interface{{NameF: "S0", TypeF: "serial"}}
			exp, _ := newStartupTestExperiment(t, node, nil)
			tt.change(node)
			ctx := notes.Context(t.Context(), false)
			if err := (Serial{}).Configure(ctx, exp); err != nil {
				t.Fatal(err)
			}
			if err := (Serial{}).PreStart(ctx, exp); err != nil {
				t.Fatal(err)
			}
			if node.Advanced()[qemuAppendKey] != "" || len(node.Injections()) != 0 {
				t.Error("ineligible node received serial configuration")
			}
			warnings := notes.Warnings(ctx, true)
			if len(warnings) != 1 || !strings.Contains(warnings[0].Error(), tt.reason) {
				t.Errorf("warnings = %v, want reason %q", warnings, tt.reason)
			}
		})
	}
}

func TestWindowsSerialStartupRequiresConfiguredMACs(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 1)
	node.NetworkF.InterfacesF = []*v1.Interface{{NameF: "S0", TypeF: "serial"}}
	exp, _ := newStartupTestExperiment(t, node, nil)
	if err := (Startup{}).PreStart(t.Context(), exp); err == nil ||
		!strings.Contains(err.Error(), "reconfigure the experiment") {
		t.Errorf("Startup.PreStart() = %v, want a reconfiguration error", err)
	}
}

func TestWindowsSerialDoNotBootSkipsMACPrerequisite(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 1)
	node.GeneralF.DoNotBootF = boolPtr(true)
	node.NetworkF.InterfacesF = []*v1.Interface{{NameF: "S0", TypeF: "serial"}}
	exp, _ := newStartupTestExperiment(t, node, nil)

	if err := (Startup{}).PreStart(t.Context(), exp); err != nil {
		t.Errorf("Startup.PreStart() = %v, want inactive VM to be skipped", err)
	}
}

func TestWindowsSerialInjectionCollisionSkipsMACPrerequisite(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 1)
	node.NetworkF.InterfacesF = []*v1.Interface{{NameF: "S0", TypeF: "serial"}}
	exp, _ := newStartupTestExperiment(t, node, nil)
	node.AddInject("/custom/serial.ps1", windowsSerialLauncherDst, "", "")
	node.AddInject("/custom/bridge.ps1", windowsSerialBridgeDst, "", "")

	if err := (Startup{}).PreStart(t.Context(), exp); err != nil {
		t.Errorf("Startup.PreStart() = %v, want injection collision to skip serial MAC setup", err)
	}

	startup, err := os.ReadFile(filepath.Join(exp.Spec.BaseDir(), "startup", "win1-startup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(startup), "expectedMACs") {
		t.Errorf("startup script enabled serial MAC mapping despite injection collision")
	}
}

func TestWindowsSerialBridgeServicesCOMAndUDP(t *testing.T) {
	path := filepath.Join("..", "tmpl", "templates", "serial-bridge.ps1")
	bridge, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	content := string(bridge)
	for _, want := range []string{
		"$sp.BytesToRead -gt 0",
		"$udp.Available -gt 0",
		"$d = $udp.Receive([ref]$from)",
		"$sp.Write($d, 0, $d.Length)",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("serial bridge missing %q", want)
		}
	}
}

func TestWindowsSerialMACMappingAndLauncher(t *testing.T) {
	node := newStartupTestNode(t, "win1", osWindows, true, 1)
	node.NetworkF.InterfacesF = []*v1.Interface{
		{NameF: "eth0", TypeF: "ethernet", MACF: "02-00-00-00-00-01"},
		{NameF: "S0", TypeF: "serial", ProtoF: "static", AddressF: "10.0.0.2", MaskF: 24, UDPPortF: 8989, BaudRateF: 9600},
	}
	exp, mmDir := newStartupTestExperiment(t, node, nil)
	if err := (Serial{}).Configure(t.Context(), exp); err != nil {
		t.Fatal(err)
	}
	mac := node.NetworkF.InterfacesF[1].MACF
	if mac == "" || mac == node.NetworkF.InterfacesF[0].MACF {
		t.Fatalf("assigned MAC = %q", mac)
	}
	if err := (Serial{}).Configure(t.Context(), exp); err != nil {
		t.Fatal(err)
	}
	if got := node.NetworkF.InterfacesF[1].MACF; got != mac {
		t.Errorf("reconfigure MAC = %q, want %q", got, mac)
	}
	runStartupPreStart(t, exp, mmDir)
	if err := (Serial{}).PreStart(t.Context(), exp); err != nil {
		t.Fatal(err)
	}
	startup, err := os.ReadFile(filepath.Join(exp.Spec.BaseDir(), "startup", "win1-startup.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"02-00-00-00-00-01", mac, "$_.MACAddress -eq ($mac -replace '-', ':')", "$matches.Count -ne 1"} {
		if !strings.Contains(string(startup), want) {
			t.Errorf("startup script missing %q", want)
		}
	}
	launcher, err := os.ReadFile(filepath.Join(exp.Spec.BaseDir(), "startup", "win1-serial.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"$rule.Interfaces = @($adapter.NetConnectionID)", "$rule.LocalAddresses = '224.1.0.1'",
		"$rule.RemoteAddresses = '10.0.0.2/255.255.255.0'", "$rule.ApplicationName = Join-Path $PSHOME 'powershell.exe'"} {
		if !strings.Contains(string(launcher), want) {
			t.Errorf("serial launcher missing %q", want)
		}
	}
}

// startupCommand is a node command and whether the startup app generated it for that node.
type startupCommand struct {
	cmd   string
	stale bool
}

// genStartupCommand draws a command the startup app generated for host in exp1, or one of another host or
// experiment, or a user's command.
func genStartupCommand(host string) *rapid.Generator[startupCommand] {
	exp1 := &types.Experiment{Spec: &v1.ExperimentSpec{ExperimentNameF: "exp1"}}
	exp2 := &types.Experiment{Spec: &v1.ExperimentSpec{ExperimentNameF: "exp2"}}

	return rapid.Custom(func(t *rapid.T) startupCommand {
		if rapid.Bool().Draw(t, "user") {
			return startupCommand{cmd: rapid.SampledFrom([]string{
				"exec df -h", "send exp1/notes.txt", "exec-once bash /tmp/miniccc/files/exp1/" + host + "-custom.sh",
			}).Draw(t, "cmd")}
		}

		owner := rapid.SampledFrom([]string{host, host + "-x", "other"}).Draw(t, "owner")
		exp := rapid.SampledFrom([]*types.Experiment{exp1, exp2}).Draw(t, "exp")
		script := rapid.SampledFrom(startupC2ScriptNames(owner)).Draw(t, "script")
		executor := rapid.SampledFrom([]startupC2Executor{startupC2Linux, startupC2Windows}).Draw(t, "executor")

		send, exec, _ := startupC2Commands(exp, filepath.Join("/startup", script), executor)
		cmd := rapid.SampledFrom([]string{send, exec}).Draw(t, "cmd")

		return startupCommand{cmd: cmd, stale: owner == host && exp == exp1}
	})
}

// removeStartupC2Commands drops exactly the commands generated for the node, keeps the rest in order, and
// changes nothing when run again.
func TestRemoveStartupC2CommandsProperties(t *testing.T) {
	t.Parallel()

	exp := &types.Experiment{Spec: &v1.ExperimentSpec{ExperimentNameF: "exp1"}}

	rapid.Check(t, func(t *rapid.T) {
		host := rapid.SampledFrom([]string{"linux1", "win1", "a-b"}).Draw(t, "host")
		commands := rapid.SliceOfN(genStartupCommand(host), 0, 8).Draw(t, "commands")

		node := &v1.Node{GeneralF: &v1.General{HostnameF: host}}

		var want []string

		for _, c := range commands {
			node.CommandsF = append(node.CommandsF, c.cmd)

			if !c.stale {
				want = append(want, c.cmd)
			}
		}

		removeStartupC2Commands(exp, node)

		if diff := cmp.Diff(want, node.CommandsF, cmpopts.EquateEmpty()); diff != "" {
			t.Fatalf("removeStartupC2Commands(%s) commands mismatch (-want +got):\n%s", host, diff)
		}

		removeStartupC2Commands(exp, node)

		if diff := cmp.Diff(want, node.CommandsF, cmpopts.EquateEmpty()); diff != "" {
			t.Fatalf("removeStartupC2Commands(%s) run again mismatch (-want +got):\n%s", host, diff)
		}
	})
}

// newStartupTestNode builds a minimal VM node with a real test disk path.
func newStartupTestNode(t *testing.T, hostname, osType string, snapshot bool, injectPartition int) *v1.Node {
	t.Helper()

	image := filepath.Join(t.TempDir(), hostname+".qc2")
	if err := os.WriteFile(image, []byte("disk"), 0o600); err != nil {
		t.Fatalf("creating test image: %v", err)
	}

	return &v1.Node{
		TypeF: "VirtualMachine",
		GeneralF: &v1.General{
			HostnameF:  hostname,
			SnapshotF:  &snapshot,
			DoNotBootF: boolPtr(false),
		},
		HardwareF: &v1.Hardware{
			OSTypeF: osType,
			DrivesF: []*v1.Drive{
				{
					ImageF:           image,
					InjectPartitionF: &injectPartition,
				},
			},
		},
		NetworkF: &v1.Network{},
	}
}

// newStartupTestExperiment builds a minimal experiment and redirects minimega file staging.
func newStartupTestExperiment(t *testing.T, node *v1.Node, scenario *v2.ScenarioSpec) (*types.Experiment, string) {
	t.Helper()

	root := t.TempDir()
	mmDir := filepath.Join(root, "images")

	oldStartupMMFullPath := startupMMFullPath
	startupMMFullPath = func(rel string) string {
		return filepath.Join(mmDir, filepath.FromSlash(rel))
	}

	t.Cleanup(func() {
		startupMMFullPath = oldStartupMMFullPath
	})

	spec := &v1.ExperimentSpec{
		ExperimentNameF: "exp1",
		BaseDirF:        filepath.Join(root, "experiments", "exp1"),
		TopologyF:       &v1.TopologySpec{NodesF: []*v1.Node{node}},
		ScenarioF:       scenario,
	}
	if err := spec.Init(); err != nil {
		t.Fatalf("initializing test experiment spec: %v", err)
	}

	status := &v1.ExperimentStatus{}
	if err := status.Init(); err != nil {
		t.Fatalf("initializing test experiment status: %v", err)
	}

	return &types.Experiment{
		Metadata: store.ConfigMetadata{Name: "exp1"},
		Spec:     spec,
		Status:   status,
	}, mmDir
}

// runStartupPreStart creates the staged file directory and invokes startup PreStart.
func runStartupPreStart(t *testing.T, exp *types.Experiment, mmDir string) {
	t.Helper()

	if err := os.MkdirAll(mmDir, 0o750); err != nil {
		t.Fatalf("creating minimega file directory: %v", err)
	}

	if err := (Startup{}).PreStart(context.Background(), exp); err != nil {
		t.Fatalf("running startup PreStart: %v", err)
	}
}

// hasCommand reports whether the node contains command.
func hasCommand(node *v1.Node, command string) bool {
	return slices.Contains(node.CommandsF, command)
}

// hasInjection reports whether the node contains an injection targeting dst.
func hasInjection(node *v1.Node, dst string) bool {
	for _, injection := range node.InjectionsF {
		if injection.DstF == dst {
			return true
		}
	}

	return false
}

// boolPtr returns a pointer to v.
func boolPtr(v bool) *bool {
	return &v
}

// startupHostScenario returns a scenario whose startup app lists host with md.
func startupHostScenario(host string, md map[string]any) *v2.ScenarioSpec {
	return &v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{
		{NameF: appNameStartup, HostsF: []*v2.ScenarioAppHost{{HostnameF: host, MetadataF: md}}},
	}}
}

// PreStart makes and injects the Linux domain join script only for a host
// with domain_controller metadata, and refuses metadata that lacks a key.
func TestStartupPreStartLinuxDomainScript(t *testing.T) {
	dc := func(omit string) map[string]any {
		m := map[string]any{"domain": "example.test", "username": "admin", "password": "pw"}
		delete(m, omit)

		return map[string]any{"domain_controller": m}
	}

	tests := []struct {
		name     string
		md       map[string]any
		want     string // the join line of the script, none for no script
		wantErr  bool
		sentinel error
	}{
		{name: "no domain_controller", md: map[string]any{}},
		{name: "null domain_controller", md: map[string]any{"domain_controller": nil}},
		{name: "empty domain_controller", md: map[string]any{"domain_controller": map[string]any{}}},
		{name: "complete", md: dc(""), want: `printf '%s\n' 'pw' | realm join --user='admin' 'example.test'`},
		{name: "no domain", md: dc("domain"), wantErr: true, sentinel: ErrDomainControllerIncomplete},
		{name: "no username", md: dc("username"), wantErr: true, sentinel: ErrDomainControllerIncomplete},
		{name: "no password", md: dc("password"), wantErr: true, sentinel: ErrDomainControllerIncomplete},
		{name: "not a map", md: map[string]any{"domain_controller": "dc1"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := newStartupTestNode(t, "linux1", osLinux, true, 1)
			exp, mmDir := newStartupTestExperiment(t, node, startupHostScenario("linux1", tt.md))

			if tt.wantErr {
				err := (Startup{}).PreStart(context.Background(), exp)
				if err == nil {
					t.Fatalf("PreStart() with metadata %v error = nil, want an error", tt.md)
				}

				if tt.sentinel != nil && !errors.Is(err, tt.sentinel) {
					t.Errorf("PreStart() with metadata %v error = %v, want %v", tt.md, err, tt.sentinel)
				}

				return
			}

			runStartupPreStart(t, exp, mmDir)

			script := filepath.Join(exp.Spec.BaseDir(), "startup", "linux1-domain.sh")
			content, err := os.ReadFile(script)

			if tt.want == "" {
				if !os.IsNotExist(err) {
					t.Errorf("domain script %s exists, want none", script)
				}

				if hasInjection(node, linuxDomainInjectDst) {
					t.Errorf("node injects %s, want no domain script", linuxDomainInjectDst)
				}

				return
			}

			if err != nil {
				t.Fatalf("reading domain script: %v", err)
			}

			if !strings.Contains(string(content), tt.want) {
				t.Errorf("domain script does not contain %q:\n%s", tt.want, content)
			}

			if !hasInjection(node, linuxDomainInjectDst) {
				t.Errorf("node does not inject %s", linuxDomainInjectDst)
			}
		})
	}
}

// The Windows startup script uses the same domain_controller metadata, and
// its address too.
func TestStartupPreStartWindowsDomainControllerIncomplete(t *testing.T) {
	md := map[string]any{"domain_controller": map[string]any{"domain": "example.test", "username": "admin", "password": "pw"}}

	node := newStartupTestNode(t, "win1", osWindows, true, 1)
	exp, mmDir := newStartupTestExperiment(t, node, startupHostScenario("win1", md))

	if err := os.MkdirAll(mmDir, 0o750); err != nil {
		t.Fatal(err)
	}

	if err := (Startup{}).PreStart(context.Background(), exp); !errors.Is(err, ErrDomainControllerIncomplete) {
		t.Errorf("PreStart() with domain_controller without ip error = %v, want %v", err, ErrDomainControllerIncomplete)
	}
}

// startupTunnelMM holds each C2 client check until release closes, so a tunnel
// goroutine of PostStart cannot end before the test lets it; other mm.MM methods panic.
type startupTunnelMM struct {
	mm.MM

	release chan struct{}
	checks  atomic.Int32
}

func (m *startupTunnelMM) IsC2ClientActive(...mm.C2Option) error {
	m.checks.Add(1)
	<-m.release

	return nil
}

// startupTunnelGoroutines counts the live goroutines that PostStart of the
// startup app started.
func startupTunnelGoroutines() int {
	buf := make([]byte, 1<<16)

	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]

			break
		}

		buf = make([]byte, 2*len(buf))
	}

	created := regexp.MustCompile(`(?m)^created by phenix/app\.\(?\*?Startup\)?\.PostStart\b`)

	return len(created.FindAll(buf, -1))
}

// PostStart starts a goroutine for each autotunnel of a node, which asks
// minimega for the node's C2 client and publishes the tunnel; a dry run
// starts none.
func TestStartupPostStartAutotunnel(t *testing.T) { //nolint:paralleltest // replaces mm.DefaultMM
	for _, dryRun := range []bool{false, true} {
		t.Run(fmt.Sprintf("dry run %t", dryRun), func(t *testing.T) {
			fake := &startupTunnelMM{release: make(chan struct{})}
			original := mm.DefaultMM
			mm.DefaultMM = fake //nolint:reassign // install test double

			t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore test double

			release := sync.OnceFunc(func() { close(fake.release) })
			t.Cleanup(release)

			tunnels := pubsub.Subscribe("create-tunnel")
			t.Cleanup(func() { pubsub.Unsubscribe("create-tunnel", tunnels) })

			node := &v1.Node{
				GeneralF:     &v1.General{HostnameF: "vm"},
				AnnotationsF: map[string]any{"phenix/startup-autotunnel": []any{"8080"}},
			}
			exp := &types.Experiment{
				Metadata: store.ConfigMetadata{Name: "exp"},
				Spec:     &v1.ExperimentSpec{ExperimentNameF: "exp", TopologyF: &v1.TopologySpec{NodesF: []*v1.Node{node}}},
			}

			s := new(Startup)
			_ = s.Init(Name(appNameStartup), DryRun(dryRun))

			if err := s.PostStart(t.Context(), exp); err != nil {
				t.Fatalf("PostStart() error = %v", err)
			}

			// a started goroutine waits in the fake until release, so the count is final
			want := 1
			if dryRun {
				want = 0
			}

			got := startupTunnelGoroutines()
			if got != want {
				t.Errorf("PostStart() started %d tunnel goroutines, want %d", got, want)
			}

			if got == 0 {
				if n := fake.checks.Load(); n != 0 {
					t.Errorf("PostStart() checked %d C2 clients, want 0", n)
				}

				return
			}

			polltest.Until(t, "the tunnel goroutine checks the C2 client", func() bool { return fake.checks.Load() > 0 })
			release()

			select {
			case msg := <-tunnels:
				wantMsg := CreateTunnel{
					Experiment: "exp", VM: "vm", Sport: "8080", Dhost: "127.0.0.1", Dport: "8080", User: "bot",
				}
				if diff := cmp.Diff(wantMsg, msg); diff != "" {
					t.Errorf("create-tunnel message mismatch (-want +got):\n%s", diff)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for the create-tunnel message")
			}

			polltest.Until(t, "the tunnel goroutine ends", func() bool { return startupTunnelGoroutines() == 0 })
		})
	}
}
