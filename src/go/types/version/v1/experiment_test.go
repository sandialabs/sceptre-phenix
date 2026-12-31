package v1

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"

	ifaces "phenix/types/interfaces"
	v2 "phenix/types/version/v2"
	"phenix/util/common"
	"phenix/util/mm"
	"phenix/util/notes"
)

// testBridge is the default bridge that ExperimentSpec.Init sets.
const testBridge = "phenix"

func TestVLANSpecValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		spec    VLANSpec
		wantErr string
	}{
		{name: "no range", spec: VLANSpec{AliasesF: map[string]int{"a": 5000}}},
		{name: "inside range", spec: VLANSpec{AliasesF: map[string]int{"a": 150}, MinF: 100, MaxF: 200}},
		{name: "unassigned alias", spec: VLANSpec{AliasesF: map[string]int{"a": 0, "b": 150}, MinF: 100, MaxF: 200}},
		{
			name:    "below min",
			spec:    VLANSpec{AliasesF: map[string]int{"a": 50}, MinF: 100, MaxF: 200},
			wantErr: "less than experiment min VLAN ID of 100",
		},
		{
			name:    "above max",
			spec:    VLANSpec{AliasesF: map[string]int{"a": 250}, MinF: 100, MaxF: 200},
			wantErr: "greater than experiment max VLAN ID of 200",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.spec.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("Validate() error = %v, want nil", err)
				}

				return
			}

			// The text is checked because B9 fixed a max check that said "min".
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() error = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestVLANSpecAccessors(t *testing.T) {
	t.Parallel()

	var v VLANSpec

	if got := v.Aliases(); got == nil || len(got) != 0 {
		t.Errorf("Aliases() of a zero VLANSpec = %v, want an empty map", got)
	}

	if err := v.Init(); err != nil || v.AliasesF == nil {
		t.Errorf("Init() = %v with aliases %v, want nil and an empty map", err, v.AliasesF)
	}

	v.SetAliases(map[string]int{"a": 1})
	v.SetMin(10)
	v.SetMax(20)

	if diff := cmp.Diff(VLANSpec{AliasesF: map[string]int{"a": 1}, MinF: 10, MaxF: 20}, v); diff != "" {
		t.Errorf("VLANSpec after setters (-want +got):\n%s", diff)
	}

	if v.Min() != 10 || v.Max() != 20 || v.Aliases()["a"] != 1 {
		t.Errorf("Min(), Max(), Aliases() = %d, %d, %v; want 10, 20, map[a:1]", v.Min(), v.Max(), v.Aliases())
	}
}

func TestExperimentSpecInitDefaults(t *testing.T) {
	t.Parallel()

	spec := &ExperimentSpec{
		ExperimentNameF: "exp",
		TopologyF: &TopologySpec{NodesF: []*Node{{
			GeneralF:  &General{HostnameF: "host"},
			HardwareF: &Hardware{},
			NetworkF:  &Network{InterfacesF: []*Interface{{NameF: "eth0", VLANF: "EXP"}, {NameF: "eth1", VLANF: "MGMT"}}},
		}, {
			GeneralF:  &General{HostnameF: "trunk"},
			HardwareF: &Hardware{},
			NetworkF:  &Network{InterfacesF: []*Interface{{NameF: "ens1", VLANF: "0"}}},
		}, {
			GeneralF:  &General{HostnameF: "nonet"},
			HardwareF: &Hardware{},
		}}},
		VLANsF: &VLANSpec{AliasesF: map[string]int{"EXP": 101}},
	}

	if err := spec.Init(); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	if got, want := spec.BaseDir(), common.PhenixBase+"/experiments/exp"; got != want {
		t.Errorf("BaseDir() = %q, want %q", got, want)
	}

	if got := spec.DefaultBridge(); got != testBridge {
		t.Errorf("DefaultBridge() = %q, want phenix", got)
	}

	if diff := cmp.Diff(map[string]int{"EXP": 101, "MGMT": 0}, spec.VLANs().Aliases()); diff != "" {
		t.Errorf("VLAN aliases after Init() (-want +got):\n%s", diff)
	}

	if got := spec.Schedules(); got == nil || len(got) != 0 {
		t.Errorf("Schedules() after Init() = %v, want an empty map", got)
	}

	if got := spec.TopologyF.NodesF[0].NetworkF.InterfacesF[0].BridgeF; got != testBridge {
		t.Errorf("interface bridge after Init() = %q, want phenix", got)
	}
}

func TestExperimentSpecInitPaths(t *testing.T) {
	t.Parallel()

	abs, err := filepath.Abs("relative/dir")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		spec       ExperimentSpec
		wantDir    string
		wantBridge string
	}{
		{name: "relative base dir", spec: ExperimentSpec{BaseDirF: "relative/dir"}, wantDir: abs, wantBridge: testBridge},
		{
			name:       "absolute base dir and bridge",
			spec:       ExperimentSpec{BaseDirF: "/abs", DefaultBridgeF: "br0"},
			wantDir:    "/abs",
			wantBridge: "br0",
		},
		{
			name:       "VLAN spec without aliases",
			spec:       ExperimentSpec{BaseDirF: "/abs", VLANsF: &VLANSpec{MinF: 1}},
			wantDir:    "/abs",
			wantBridge: testBridge,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spec := tt.spec
			if err := spec.Init(); err != nil {
				t.Fatalf("Init() error = %v", err)
			}

			if spec.BaseDir() != tt.wantDir || spec.DefaultBridge() != tt.wantBridge {
				t.Errorf("Init() gives base dir %q and bridge %q, want %q and %q",
					spec.BaseDir(), spec.DefaultBridge(), tt.wantDir, tt.wantBridge)
			}

			if spec.VLANsF == nil || spec.VLANsF.AliasesF == nil {
				t.Errorf("Init() gives VLANs %+v, want a spec with an aliases map", spec.VLANsF)
			}
		})
	}
}

func TestExperimentSpecInitTopologyError(t *testing.T) {
	t.Parallel()

	spec := &ExperimentSpec{
		BaseDirF: "/abs",
		TopologyF: &TopologySpec{NodesF: []*Node{
			{GeneralF: &General{HostnameF: "dup"}, HardwareF: &Hardware{}},
			{GeneralF: &General{HostnameF: "dup"}, HardwareF: &Hardware{}},
		}},
	}

	if err := spec.Init(); err == nil {
		t.Error("Init() with duplicate hostnames error = nil, want an error")
	}
}

func TestExperimentSpecAccessors(t *testing.T) {
	t.Parallel()

	var spec ExperimentSpec

	if spec.Topology() == nil || spec.Scenario() == nil || spec.VLANs() == nil || spec.Schedules() == nil {
		t.Fatal("accessors of a zero ExperimentSpec return nil, want empty values")
	}

	topo := &TopologySpec{}
	scenario := &v2.ScenarioSpec{}

	spec.SetExperimentName("exp")
	spec.SetBaseDir("/base")
	spec.SetDefaultBridge("br")
	spec.SetDeployMode("all")
	spec.SetSchedule(map[string]string{"a": "h1"})
	spec.SetTopology(topo)
	spec.SetScenario(scenario)
	spec.SetUseGREMesh(true)

	if err := spec.ScheduleNode("b", "h2"); err != nil {
		t.Fatalf("ScheduleNode() error = %v", err)
	}

	want := ExperimentSpec{
		ExperimentNameF: "exp",
		BaseDirF:        "/base",
		DefaultBridgeF:  "br",
		DeployModeF:     "all",
		SchedulesF:      map[string]string{"a": "h1", "b": "h2"},
		TopologyF:       topo,
		ScenarioF:       scenario,
		UseGREMeshF:     true,
	}

	if diff := cmp.Diff(want, spec); diff != "" {
		t.Errorf("ExperimentSpec after setters (-want +got):\n%s", diff)
	}

	if spec.ExperimentName() != "exp" || spec.DeployMode() != "all" || !spec.UseGREMesh() {
		t.Errorf("ExperimentName(), DeployMode(), UseGREMesh() = %q, %q, %t", spec.ExperimentName(), spec.DeployMode(), spec.UseGREMesh())
	}

	if spec.Topology() != ifaces.TopologySpec(topo) || spec.Scenario() != ifaces.ScenarioSpec(scenario) {
		t.Error("Topology() or Scenario() does not return the spec that was set")
	}
}

// A spec decoded from the store without Init has no schedules map; scheduling
// a node in it does not panic.
func TestScheduleNodeWithoutSchedules(t *testing.T) {
	t.Parallel()

	spec := &ExperimentSpec{}

	if err := spec.ScheduleNode("a", "h1"); err != nil {
		t.Fatalf("ScheduleNode() error = %v", err)
	}

	if diff := cmp.Diff(map[string]string{"a": "h1"}, spec.SchedulesF); diff != "" {
		t.Errorf("ScheduleNode(a, h1) schedules mismatch (-want +got):\n%s", diff)
	}
}

// headnodeMM fakes the minimega head node name; other mm.MM methods panic.
type headnodeMM struct{ mm.MM }

func (headnodeMM) Headnode() string { return "head" }

func TestExperimentSpecSnapshotName(t *testing.T) { //nolint:paralleltest // replaces mm.DefaultMM
	original := mm.DefaultMM
	t.Cleanup(func() { mm.DefaultMM = original }) //nolint:reassign // restore test double

	mm.DefaultMM = headnodeMM{} //nolint:reassign // install test double

	spec := ExperimentSpec{ExperimentNameF: "exp"}
	if got, want := spec.SnapshotName("node"), "head_exp_node_snapshot"; got != want {
		t.Errorf("SnapshotName(node) = %q, want %q", got, want)
	}
}

func TestExperimentSpecSetVLANAlias(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		vlans   *VLANSpec
		alias   string
		id      int
		force   bool
		want    map[string]int
		wantErr string
	}{
		{name: "nil VLAN spec", alias: "a", id: 5, want: map[string]int{"a": 5}},
		{
			name:  "new alias in range",
			vlans: &VLANSpec{AliasesF: map[string]int{}, MinF: 1, MaxF: 10},
			alias: "a",
			id:    5,
			want:  map[string]int{"a": 5},
		},
		{name: "existing alias", vlans: &VLANSpec{AliasesF: map[string]int{"a": 1}}, alias: "a", id: 5, wantErr: "already exists"},
		{
			name:  "existing alias forced",
			vlans: &VLANSpec{AliasesF: map[string]int{"a": 1}},
			alias: "a",
			id:    5,
			force: true,
			want:  map[string]int{"a": 5},
		},
		{name: "below min", vlans: &VLANSpec{AliasesF: map[string]int{}, MinF: 10}, alias: "a", id: 5, wantErr: "less than experiment min"},
		{
			name:    "above max",
			vlans:   &VLANSpec{AliasesF: map[string]int{}, MaxF: 10},
			alias:   "a",
			id:      50,
			wantErr: "greater than experiment max",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spec := ExperimentSpec{ExperimentNameF: "exp", VLANsF: tt.vlans}

			err := spec.SetVLANAlias(tt.alias, tt.id, tt.force)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("SetVLANAlias(%q, %d, %t) error = %v, want one containing %q", tt.alias, tt.id, tt.force, err, tt.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatalf("SetVLANAlias(%q, %d, %t) error = %v", tt.alias, tt.id, tt.force, err)
			}

			if diff := cmp.Diff(tt.want, spec.VLANsF.AliasesF); diff != "" {
				t.Errorf("aliases after SetVLANAlias (-want +got):\n%s", diff)
			}
		})
	}
}

func TestExperimentSpecSetVLANRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		vlans    *VLANSpec
		min, max int
		force    bool
		wantErr  string
	}{
		{name: "nil VLAN spec", min: 100, max: 200},
		{name: "aliases inside", vlans: &VLANSpec{AliasesF: map[string]int{"a": 150}}, min: 100, max: 200},
		{name: "unassigned alias", vlans: &VLANSpec{AliasesF: map[string]int{"a": 0, "b": 150}}, min: 100, max: 200},
		{name: "existing range", vlans: &VLANSpec{MinF: 1, MaxF: 2}, min: 100, max: 200, wantErr: "already exists"},
		{name: "existing range forced", vlans: &VLANSpec{MinF: 1, MaxF: 2}, min: 100, max: 200, force: true},
		{
			name:    "alias below min",
			vlans:   &VLANSpec{AliasesF: map[string]int{"a": 50}},
			min:     100,
			max:     200,
			wantErr: "less than proposed experiment min",
		},
		{
			name:    "alias above max",
			vlans:   &VLANSpec{AliasesF: map[string]int{"a": 250}},
			min:     100,
			max:     200,
			wantErr: "greater than proposed experiment max",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spec := ExperimentSpec{ExperimentNameF: "exp", VLANsF: tt.vlans}

			err := spec.SetVLANRange(tt.min, tt.max, tt.force)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("SetVLANRange(%d, %d, %t) error = %v, want one containing %q", tt.min, tt.max, tt.force, err, tt.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatalf("SetVLANRange(%d, %d, %t) error = %v", tt.min, tt.max, tt.force, err)
			}

			if spec.VLANsF.MinF != tt.min || spec.VLANsF.MaxF != tt.max {
				t.Errorf("range after SetVLANRange = %d-%d, want %d-%d", spec.VLANsF.MinF, spec.VLANsF.MaxF, tt.min, tt.max)
			}
		})
	}
}

// A VLAN alias set with SetVLANAlias passes Validate, and an ID that
// SetVLANAlias refuses is outside the range.
func TestExperimentSpecSetVLANAliasProperties(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		minVal := rapid.IntRange(0, 100).Draw(t, "min")
		maxVal := rapid.IntRange(0, 200).Draw(t, "max")
		id := rapid.IntRange(1, 300).Draw(t, "id")

		spec := ExperimentSpec{VLANsF: &VLANSpec{AliasesF: map[string]int{}, MinF: minVal, MaxF: maxVal}}

		err := spec.SetVLANAlias("a", id, false)
		inRange := (minVal == 0 || id >= minVal) && (maxVal == 0 || id <= maxVal)

		if inRange != (err == nil) {
			t.Fatalf("SetVLANAlias(a, %d) with range %d-%d error = %v, want error %t", id, minVal, maxVal, err, !inRange)
		}

		if err == nil {
			if verr := spec.VLANsF.Validate(); verr != nil {
				t.Fatalf("Validate() after SetVLANAlias(a, %d) with range %d-%d error = %v", id, minVal, maxVal, verr)
			}
		}
	})
}

func TestExperimentSpecVerifyScenario(t *testing.T) {
	t.Parallel()

	spec := ExperimentSpec{
		TopologyF: &TopologySpec{NodesF: []*Node{{GeneralF: &General{HostnameF: "host"}}}},
		ScenarioF: &v2.ScenarioSpec{AppsF: []*v2.ScenarioApp{{
			NameF:  "app",
			HostsF: []*v2.ScenarioAppHost{{HostnameF: "host"}, {HostnameF: "ghost"}},
		}}},
	}

	ctx := notes.Context(context.Background(), false)

	if err := spec.VerifyScenario(ctx); err != nil {
		t.Fatalf("VerifyScenario() error = %v", err)
	}

	warnings := notes.Warnings(ctx, true)

	got := make([]string, 0, len(warnings))
	for _, w := range warnings {
		got = append(got, w.Error())
	}

	if diff := cmp.Diff([]string{"host ghost in app app not in topology"}, got); diff != "" {
		t.Errorf("VerifyScenario() warnings (-want +got):\n%s", diff)
	}

	if err := (ExperimentSpec{}).VerifyScenario(ctx); err != nil {
		t.Errorf("VerifyScenario() without a scenario error = %v, want nil", err)
	}
}

func TestExperimentStatusAccessors(t *testing.T) {
	t.Parallel()

	var zero ExperimentStatus

	for name, n := range map[string]int{
		"AppStatus":     len(zero.AppStatus()),
		"AppFrequency":  len(zero.AppFrequency()),
		"AppRunning":    len(zero.AppRunning()),
		"AppCleanup":    len(zero.AppCleanup()),
		"VLANs":         len(zero.VLANs()),
		"Schedules":     len(zero.Schedules()),
		"DelayedTimers": len(zero.DelayedTimers()),
		"DelayedC2":     len(zero.DelayedC2()),
	} {
		if n != 0 {
			t.Errorf("%s() of a zero ExperimentStatus has %d entries, want 0", name, n)
		}
	}

	if zero.AppStatus() == nil || zero.DelayedC2() == nil || zero.Schedules() == nil {
		t.Error("map accessors of a zero ExperimentStatus return nil, want empty maps")
	}

	var s ExperimentStatus
	if err := s.Init(); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	s.SetStartTime("now")
	s.SetVLANs(map[string]int{"EXP": 101})
	s.SetSchedule(map[string]string{"n": "h"})
	s.SetAppFrequency("app", "5m")
	s.SetAppFrequency("gone", "1m")
	s.SetAppFrequency("gone", "")
	s.SetAppRunning("app", true)
	s.SetAppCleanup("app", true)
	s.SetAppCleanup("gone", true)
	s.SetAppCleanup("gone", false)
	s.SetInterrupted("restart")
	s.SetStarting(ifaces.StartMarker{PID: 7})
	s.SetDelayedStarts(map[string]string{"n": "5m"}, map[string]map[string]bool{"n": {"h": true}}, true)

	want := ExperimentStatus{
		StartTimeF:        "now",
		SchedulesF:        map[string]string{"n": "h"},
		AppsF:             map[string]any{},
		VLANsF:            map[string]int{"EXP": 101},
		FrequencyF:        map[string]string{"app": "5m"},
		RunningF:          map[string]bool{"app": true},
		CleanupF:          map[string]bool{"app": true},
		DelayedTimersF:    map[string]string{"n": "5m"},
		DelayedC2F:        map[string]map[string]bool{"n": {"h": true}},
		PostStartPendingF: true,
		InterruptedF:      "restart",
		StartingF:         ifaces.StartMarker{PID: 7},
	}

	if diff := cmp.Diff(want, s); diff != "" {
		t.Errorf("ExperimentStatus after setters (-want +got):\n%s", diff)
	}

	if s.StartTime() != "now" || s.Interrupted() != "restart" || !s.PostStartPending() || s.Starting().PID != 7 {
		t.Errorf("StartTime(), Interrupted(), PostStartPending(), Starting() = %q, %q, %t, %+v",
			s.StartTime(), s.Interrupted(), s.PostStartPending(), s.Starting())
	}

	if s.AppFrequency()["app"] != "5m" || !s.AppRunning()["app"] || !s.AppCleanup()["app"] ||
		s.VLANs()["EXP"] != 101 || s.Schedules()["n"] != "h" || s.DelayedTimers()["n"] != "5m" || !s.DelayedC2()["n"]["h"] {
		t.Error("map accessors do not return the values that were set")
	}

	s.SetDelayedStarts(map[string]string{}, map[string]map[string]bool{}, false)

	if s.DelayedTimersF != nil || s.DelayedC2F != nil || s.PostStartPendingF {
		t.Errorf("SetDelayedStarts(empty, empty, false) gives %v, %v, %t; want nil, nil, false",
			s.DelayedTimersF, s.DelayedC2F, s.PostStartPendingF)
	}

	var unset ExperimentStatus

	unset.SetVLANs(map[string]int{"a": 1})
	unset.SetSchedule(map[string]string{"a": "b"})
	unset.SetAppFrequency("a", "")
	unset.SetAppRunning("a", false)
	unset.SetAppCleanup("a", false)

	if unset.FrequencyF == nil || unset.RunningF == nil || unset.CleanupF == nil || len(unset.CleanupF) != 0 {
		t.Errorf("setters on a zero ExperimentStatus give %+v, want made maps", unset)
	}
}

type appStatus struct {
	Host  string
	Count int
}

func TestExperimentStatusAppStatus(t *testing.T) {
	t.Parallel()

	var s ExperimentStatus

	if err := s.ParseAppStatus("app", new(appStatus)); err == nil {
		t.Error("ParseAppStatus() with no status error = nil, want an error")
	}

	s.SetAppStatus("app", appStatus{Host: "h", Count: 2})
	s.SetAppStatus("raw", map[string]any{"host": "x"})
	s.SetAppStatus("gone", "x")
	s.SetAppStatus("gone", nil)

	wantApps := map[string]any{
		"app": map[string]any{"host": "h", "count": 2},
		"raw": map[string]any{"host": "x"},
	}

	if diff := cmp.Diff(wantApps, s.AppStatus()); diff != "" {
		t.Errorf("AppStatus() (-want +got):\n%s", diff)
	}

	var got appStatus
	if err := s.ParseAppStatus("app", &got); err != nil {
		t.Fatalf("ParseAppStatus(app) error = %v", err)
	}

	if diff := cmp.Diff(appStatus{Host: "h", Count: 2}, got); diff != "" {
		t.Errorf("ParseAppStatus(app) (-want +got):\n%s", diff)
	}

	if err := s.ParseAppStatus("missing", &got); err == nil {
		t.Error("ParseAppStatus(missing) error = nil, want an error")
	}

	if err := s.ParseAppStatus("app", new(int)); err == nil {
		t.Error("ParseAppStatus(app) into an int error = nil, want an error")
	}

	s.SetAppFrequency("app", "1m")
	s.SetAppRunning("app", true)
	s.SetAppCleanup("app", true)
	s.ResetAppStatus()

	want := ExperimentStatus{AppsF: map[string]any{}, CleanupF: map[string]bool{"app": true}}
	if diff := cmp.Diff(want, s, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("ExperimentStatus after ResetAppStatus() (-want +got):\n%s", diff)
	}
}

// Init refuses a value that phenix writes into a minimega command or script
// and that minimega would change, and names the value.
func TestInitRefusesValuesMinimegaWouldChange(t *testing.T) {
	t.Parallel()

	node := func(change func(*Node)) *Node {
		n := &Node{
			TypeF:     "VirtualMachine",
			GeneralF:  &General{HostnameF: "host-01"},
			HardwareF: &Hardware{OSTypeF: "linux", DrivesF: []*Drive{{ImageF: "$IMAGES/a.qc2"}}},
			NetworkF: &Network{InterfacesF: []*Interface{
				{NameF: "eth0", BridgeF: "br0", VLANF: "EXP_1", AddressF: "10.0.0.2", GatewayF: "10.0.0.1", ProtoF: "static"},
			}},
		}

		if change != nil {
			change(n)
		}

		return n
	}

	for name, tc := range map[string]struct {
		node    *Node
		change  func(*ExperimentSpec)
		wantMsg string // "" for no error
	}{
		// disk paths are not checked
		"plain values":   {node: node(nil)},
		"cpu":            {node: node(func(n *Node) { n.HardwareF.CPUF = "$CPU" }), wantMsg: "hardware cpu"},
		"bridge":         {node: node(func(n *Node) { n.NetworkF.InterfacesF[0].BridgeF = "${BR}" }), wantMsg: `"eth0" bridge`},
		"vlan":           {node: node(func(n *Node) { n.NetworkF.InterfacesF[0].VLANF = "$1" }), wantMsg: `"eth0" vlan`},
		"driver":         {node: node(func(n *Node) { n.NetworkF.InterfacesF[0].DriverF = "file:x" }), wantMsg: `"eth0" driver`},
		"address":        {node: node(func(n *Node) { n.NetworkF.InterfacesF[0].AddressF = "$IP" }), wantMsg: `"eth0" address`},
		"gateway":        {node: node(func(n *Node) { n.NetworkF.InterfacesF[0].GatewayF = "$GW" }), wantMsg: `"eth0" gateway`},
		"default bridge": {node: node(nil), change: func(e *ExperimentSpec) { e.DefaultBridgeF = "$B" }, wantMsg: "default bridge"},
		"VLAN alias": {
			node: node(nil), change: func(e *ExperimentSpec) { e.VLANsF = &VLANSpec{AliasesF: map[string]int{"$V": 0}} },
			wantMsg: "VLAN alias",
		},
		"schedule": {
			node: node(nil), change: func(e *ExperimentSpec) { e.SchedulesF = map[string]string{"host-01": "${HOST}"} },
			wantMsg: "schedule of node",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			spec := &ExperimentSpec{ExperimentNameF: "exp", TopologyF: &TopologySpec{NodesF: []*Node{tc.node}}}
			if tc.change != nil {
				tc.change(spec)
			}

			err := spec.Init()

			switch {
			case tc.wantMsg == "" && err != nil:
				t.Errorf("Init() error = %v, want nil", err)
			case tc.wantMsg != "" && (!errors.Is(err, mm.ErrUnsafeArg) || !strings.Contains(err.Error(), tc.wantMsg)):
				t.Errorf("Init() error = %v, want %v holding %q", err, mm.ErrUnsafeArg, tc.wantMsg)
			}
		})
	}
}

// An experiment's VLAN range takes an open end as the lowest or highest VLAN ID, and has none when neither end is set.
func TestVLANSpecRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		min, max       int
		wantLo, wantHi int
		wantOK         bool
		wantArgs       string
	}{
		{name: "both ends", min: 300, max: 310, wantLo: 300, wantHi: 310, wantOK: true, wantArgs: "300 310"},
		{name: "only the min", min: 320, wantLo: 320, wantHi: MaxVLANID, wantOK: true, wantArgs: "320 4094"},
		{name: "only the max", max: 330, wantLo: MinVLANID, wantHi: 330, wantOK: true, wantArgs: "1 330"},
		{name: "no range"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			spec := VLANSpec{MinF: tc.min, MaxF: tc.max}

			if lo, hi, ok := spec.Range(); lo != tc.wantLo || hi != tc.wantHi || ok != tc.wantOK {
				t.Errorf("Range() = %d, %d, %t, want %d, %d, %t", lo, hi, ok, tc.wantLo, tc.wantHi, tc.wantOK)
			}

			if got := spec.RangeArgs(); got != tc.wantArgs {
				t.Errorf("RangeArgs() = %q, want %q", got, tc.wantArgs)
			}
		})
	}
}

// Init takes scriptPrepend commands that minimega runs as written, one to a line, and refuses any other command
// with an error that names its index.
func TestInitValidatesScriptPrepend(t *testing.T) {
	t.Parallel()

	long := "cc exec echo " + strings.Repeat("a", 4096-len("cc exec echo "))

	for name, tc := range map[string]struct {
		commands []string
		wantMsg  string // the start of the error, "" for no error
	}{
		"none":            {commands: nil},
		"empty list":      {commands: []string{}},
		"commands":        {commands: []string{"cc auto-update true", "vm config tags \"a b\" c"}},
		"comment":         {commands: []string{"# turn on cc auto-update", "cc auto-update true"}},
		"non-ASCII":       {commands: []string{"cc exec echo grüße ✓"}},
		"long":            {commands: []string{long}},
		"too long":        {commands: []string{"cc auto-update true", long + "a"}, wantMsg: "scriptPrepend[1]: "},
		"empty entry":     {commands: []string{"cc auto-update true", ""}, wantMsg: "scriptPrepend[1]: "},
		"blank entry":     {commands: []string{"  "}, wantMsg: "scriptPrepend[0]: "},
		"line feed":       {commands: []string{"cc auto-update true\nshell id"}, wantMsg: "scriptPrepend[0]: "},
		"carriage return": {commands: []string{"a", "b", "cc auto-update true\rshell id"}, wantMsg: "scriptPrepend[2]: "},
		"variable":        {commands: []string{"cc auto-update true", "shell echo $HOME"}, wantMsg: "scriptPrepend[1]: "},
		"bare $":          {commands: []string{"shell echo $(id)"}, wantMsg: "scriptPrepend[0]: "},
		"first refused":   {commands: []string{"ok", "$A", "\n"}, wantMsg: "scriptPrepend[1]: "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			spec := &ExperimentSpec{ExperimentNameF: "exp", ScriptPrependF: tc.commands}

			err := spec.Init()

			switch {
			case tc.wantMsg == "" && err != nil:
				t.Errorf("Init() error = %v, want nil", err)
			case tc.wantMsg != "" && (!errors.Is(err, mm.ErrUnsafeArg) || !strings.HasPrefix(err.Error(), tc.wantMsg)):
				t.Errorf("Init() error = %v, want %v starting with %q", err, mm.ErrUnsafeArg, tc.wantMsg)
			}

			if diff := cmp.Diff(tc.commands, spec.ScriptPrepend()); diff != "" {
				t.Errorf("ScriptPrepend() after Init() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
