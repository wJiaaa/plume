package pluginapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestV2StewardSemanticsAndManifest(t *testing.T) {
	// v2 纯净协议直接支持 Steward 作用域与能力，不再依赖 v1.1 协商。
	if !ValidStewardObserveScope(StewardObserveNone) || !ValidStewardObserveScope(StewardObserveAll) {
		t.Fatal("expected valid observe scopes")
	}
	if ValidStewardObserveScope("partial") {
		t.Fatal("unexpected observe scope should be rejected")
	}
	if !ValidStewardManageScope(StewardManageNone) || !ValidStewardManageScope(StewardManageSessions) {
		t.Fatal("expected valid manage scopes")
	}
	if ValidStewardManageScope("global") {
		t.Fatal("unexpected manage scope should be rejected")
	}
	if !ValidCapability(CapSessionObserveAll) || !ValidCapability(CapSessionManage) {
		t.Fatal("v2 Steward capabilities must be recognized by ValidCapability")
	}

	m := Manifest{
		ManifestVersion: ManifestVersion,
		ID:              "com.example.steward",
		Version:         "2.0.0",
		DisplayName:     "Remote Steward",
		API:             V2_0Range,
		Runtime:         RuntimeNativeBin,
		Artifacts:       map[string]Artifact{"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: validSHA}},
		Activation:      ActivationSpec{Mode: ActivationOnStartup, Reason: "Maintain remote bridge"},
		Observe:         StewardObserveAll,
		Manage:          StewardManageSessions,
		Capabilities: []CapabilityGrant{
			{Name: CapSessionObserveAll},
			{Name: CapSessionManage},
		},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("v2 steward manifest should be valid: %v", err)
	}

	// 旧 v1.1 范围必须被 v2 拒绝。
	if _, err := Negotiate(HostAPIRange, VersionRange{Major: 1, MinMinor: 0, MaxMinor: 1}); err == nil {
		t.Fatal("Negotiate must reject v1.1 peer")
	}

	// 验证代管转话提示与未核实标识不变量。
	state := StewardControlState{
		Active:         true,
		PluginID:       "com.example.steward",
		DisplayName:    "Remote Steward",
		ObserveScope:   StewardObserveAll,
		ManageScope:    StewardManageSessions,
		ForbidAlwaysOK: true,
	}
	if notice := state.RelayNotice(); !strings.Contains(notice, "Remote Steward") || !strings.Contains(notice, "以后不再问") {
		t.Fatalf("unexpected relay notice: %q", notice)
	}
	if (StewardControlState{}).RelayNotice() != "" {
		t.Fatal("inactive steward state must return empty relay notice")
	}

	notice := StewardTurnNotice{
		SessionRef:  "sess-1",
		PluginID:    "com.example.steward",
		DisplayName: "Steward Probe",
		RelayOrigin: "telegram:12345",
		Unverified:  true,
	}
	if err := notice.Validate(); err != nil {
		t.Fatalf("valid StewardTurnNotice failed: %v", err)
	}
	notice.Unverified = false
	if err := notice.Validate(); err == nil {
		t.Fatal("Unverified=false must be rejected")
	}
	badNotice := StewardTurnNotice{SessionRef: "s1", PluginID: "com.example.steward", DisplayName: "bad\nname", Unverified: true}
	if err := badNotice.Validate(); err == nil {
		t.Fatal("control characters in DisplayName must be rejected")
	}
}

func TestDecodeSessionEventBody(t *testing.T) {
	ev, err := DecodeSessionEventBody(json.RawMessage(`{"event":"draft.updated","sessionId":"sess-42","draft":"hello","payload":{"seq":3}}`))
	if err != nil {
		t.Fatalf("DecodeSessionEventBody failed: %v", err)
	}
	if ev.Event != "draft.updated" || ev.SessionID != "sess-42" || ev.Draft != "hello" {
		t.Fatalf("unexpected SessionEventBody: %+v", ev)
	}

	for _, raw := range []string{
		`{}`,
		`{"event":"draft.updated","sessionId":"sess-42","extra":true}`,
		`{"event":"draft.updated","sessionId":"sess-42","draft":null}`,
		`{"event":"draft.updated","sessionId":"sess-42","payload":"` + strings.Repeat("a", MaxPayloadBytes) + `"}`,
	} {
		if _, err := DecodeSessionEventBody(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected error for invalid session.event: %s", raw[:minInt(len(raw), 64)])
		}
	}
}
