package main

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateOVSToken(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"phenix", "br-0", "eth1.100", "mirror", "a_b", "abcdefghijklmno"} {
		t.Run("valid "+value, func(t *testing.T) {
			t.Parallel()

			if err := validateOVSToken("field", value); err != nil {
				t.Errorf("validateOVSToken(%q) = %v, want nil", value, err)
			}
		})
	}

	for _, value := range []string{"", "--", "two words", "tab\there", "new\nline", "br0;reboot", "abcdefghijklmnop", "$(id)"} {
		t.Run("invalid "+value, func(t *testing.T) {
			t.Parallel()

			if err := validateOVSToken("field", value); err == nil {
				t.Errorf("validateOVSToken(%q) = nil, want an error", value)
			}
		})
	}
}

func TestExtractMetadataRejectsUnsafeTokens(t *testing.T) {
	t.Parallel()

	_, err := extractMetadata(map[string]any{"version": "v1", "mirrorBridge": "phenix -- del-br phenix"}, "phenix")
	if err == nil {
		t.Error("extractMetadata(mirrorBridge with `--`) = nil error, want an error")
	}

	_, err = extractMetadata(map[string]any{"version": "v1", "mirrorVLAN": "mirror;id"}, "phenix")
	if err == nil {
		t.Error("extractMetadata(mirrorVLAN with `;`) = nil error, want an error")
	}

	amd, err := extractMetadata(map[string]any{"version": "v1", "mirrorBridge": "phenix", "mirrorVLAN": "mirror"}, "")
	if err != nil {
		t.Fatalf("extractMetadata(mirrorBridge phenix) = %v, want nil", err)
	}

	if amd.MirrorBridge != "phenix" {
		t.Errorf("extractMetadata(mirrorBridge phenix).MirrorBridge = %q, want %q", amd.MirrorBridge, "phenix")
	}

	// VLAN aliases are phenix names, not OVS interface names: no 15-character cap.
	amd, err = extractMetadata(map[string]any{"version": "v1", "mirrorVLAN": "mirror_capture_net"}, "phenix")
	if err != nil {
		t.Fatalf("extractMetadata(long mirrorVLAN) = %v, want nil", err)
	}

	if amd.MirrorVLAN != "mirror_capture_net" {
		t.Errorf("extractMetadata(long mirrorVLAN).MirrorVLAN = %q, want %q", amd.MirrorVLAN, "mirror_capture_net")
	}

	// Defaults are applied before validation, so a bad default bridge is caught.
	amd, err = extractMetadata(map[string]any{"version": "v1"}, "phenix")
	if err != nil {
		t.Fatalf("extractMetadata(defaults) = %v, want nil", err)
	}

	if amd.MirrorBridge != "phenix" {
		t.Errorf("extractMetadata(defaults).MirrorBridge = %q, want %q", amd.MirrorBridge, "phenix")
	}

	if amd.MirrorVLAN != "mirror" {
		t.Errorf("extractMetadata(defaults).MirrorVLAN = %q, want %q", amd.MirrorVLAN, "mirror")
	}

	_, err = extractMetadata(map[string]any{"version": "v1"}, "br0 -- del-br br0")
	if err == nil {
		t.Error("extractMetadata(unsafe default bridge) = nil error, want an error")
	}

	_, err = extractHostMetadata(map[string]any{"hilInterfaces": []any{"eth1", "eth2 eth3"}})
	if err == nil {
		t.Error("extractHostMetadata(hilInterfaces with a space) = nil error, want an error")
	}
}

func TestExtractMetadataValidatesTapName(t *testing.T) {
	t.Parallel()

	amd, err := extractMetadata(map[string]any{"version": "v1", "tapName": "guarded-mirror"}, "phenix")
	if err != nil {
		t.Fatalf("extractMetadata(tapName guarded-mirror) = %v, want nil", err)
	}

	if amd.TapName != "guarded-mirror" {
		t.Errorf("extractMetadata(tapName guarded-mirror).TapName = %q, want %q", amd.TapName, "guarded-mirror")
	}

	_, err = extractMetadata(map[string]any{"version": "v1", "tapName": "bad name"}, "phenix")
	if err == nil {
		t.Error("extractMetadata(tapName with a space) = nil error, want an error")
	}

	_, err = extractMetadata(map[string]any{"version": "v1", "tapName": ""}, "phenix")
	if err == nil {
		t.Error("extractMetadata(empty tapName) = nil error, want an error")
	}
}

func TestUpgradeLeavesTapNameUnset(t *testing.T) {
	t.Parallel()

	amd, err := extractMetadata(map[string]any{"version": "v0", "directGRE": map[string]any{}}, "phenix")
	if err != nil {
		t.Fatalf("extractMetadata(v0) = %v, want nil", err)
	}

	if amd.TapName != "" {
		t.Errorf("extractMetadata(v0).TapName = %q, want empty", amd.TapName)
	}
}

func TestCountMirrors(t *testing.T) {
	t.Parallel()

	for out, want := range map[string]int{
		"[]":                       0,
		" [] \n":                   0,
		"[1b2c]":                   1,
		"[1b2c, 3d4e]":             2,
		"[1b2c,3d4e,5f60]":         3,
		"[1b2c, 3d4e, 5f60, 7182]": 4,
	} {
		if got, err := countMirrors(out); err != nil || got != want {
			t.Errorf("countMirrors(%q) = %d, %v, want %d, nil", out, got, err, want)
		}
	}

	for _, out := range []string{"", "ovs-vsctl: no row", "1b2c, 3d4e"} {
		if _, err := countMirrors(out); !errors.Is(err, errMirrorList) {
			t.Errorf("countMirrors(%q) = %v, want %v", out, err, errMirrorList)
		}
	}
}

func TestCreateMirrorArg(t *testing.T) {
	t.Parallel()

	const want = "--id=@m create mirror name=abc123 select-dst-port=@i0,@i1 select-vlan=101,102 output-port=@o " +
		"external_ids:minimega-namespace=exp1 external_ids:minimega-kind=app-mirror"

	got, err := createMirrorArg("abc123", "exp1", []string{"@i0", "@i1"}, []string{"101", "102"})
	if err != nil || got != want {
		t.Errorf("createMirrorArg(exp1) = %q, %v, want %q, nil", got, err, want)
	}

	// phenix accepts each of these as an experiment name
	for _, name := range []string{"lab@1", "exp_1.a-b"} {
		got, err := createMirrorArg("abc123", name, []string{"@i0"}, []string{"101"})
		if err != nil || !strings.Contains(got, "external_ids:minimega-namespace="+name+" ") {
			t.Errorf("createMirrorArg(experiment %q) = %q, %v, want the name in the tag, nil", name, got, err)
		}
	}

	for _, name := range []string{"", "exp 1", "exp1 -- del-br phenix", "$(id)", "--"} {
		if _, err := createMirrorArg("abc123", name, []string{"@i0"}, []string{"101"}); err == nil {
			t.Errorf("createMirrorArg(experiment %q) = nil error, want an error", name)
		}
	}
}
