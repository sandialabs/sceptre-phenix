package main

import (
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
