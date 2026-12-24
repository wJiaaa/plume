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
		API:             V2_13Range,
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

func TestSessionLiveFrameValidationDecodeAndObserveManifestRules(t *testing.T) {
	// 1. 阶段枚举与固定冲突优先级：waiting_approval > compacting > tools > streaming > thinking > idle。
	orderedPhases := []SessionLivePhase{
		LivePhaseIdle, LivePhaseThinking, LivePhaseStreaming,
		LivePhaseTools, LivePhaseCompacting, LivePhaseWaitingApproval,
	}
	for i, ph := range orderedPhases {
		if !ValidSessionLivePhase(ph) {
			t.Fatalf("expected valid SessionLivePhase %q", ph)
		}
		if i > 0 && SessionLivePhasePriority(ph) <= SessionLivePhasePriority(orderedPhases[i-1]) {
			t.Fatalf("phase priority violation: %q (%d) must outrank %q (%d)",
				ph, SessionLivePhasePriority(ph), orderedPhases[i-1], SessionLivePhasePriority(orderedPhases[i-1]))
		}
	}
	if ValidSessionLivePhase("unknown") || SessionLivePhasePriority("unknown") >= 0 {
		t.Fatal("invalid SessionLivePhase must be rejected")
	}

	// 2. 完整 SessionLiveFrame 往返编解码。
	full := SessionLiveFrame{
		SessionID:        "sess-42",
		Seq:              7,
		TurnID:           "turn-3",
		StepIndex:        2,
		StreamGen:        4,
		Reset:            true,
		Gap:              true,
		Phase:            LivePhaseWaitingApproval,
		Running:          true,
		Done:             false,
		Active:           true,
		WaitingCount:     2,
		ActiveTools:      []LiveToolSlot{{CallID: "c1", Name: "bash", Status: "running", Summary: "go test"}},
		ActiveToolsTotal: 3,
		Retry:            &LiveRetryState{Attempt: 1, MaxAttempts: 3, DelayMs: 1500, Reason: "rate limited"},
		StartedAtMs:      1700000000000,
		FinishedAtMs:     1700000005000,
		ObservedAtMs:     1700000005500,
		TextDelta:        "hello 世界",
	}
	rawFull, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal SessionLiveFrame: %v", err)
	}
	got, err := DecodeSessionLiveFrame(rawFull)
	if err != nil || got.SessionID != "sess-42" || got.Seq != 7 || got.StreamGen != 4 ||
		!got.Reset || !got.Gap || got.Phase != LivePhaseWaitingApproval ||
		got.WaitingCount != 2 || len(got.ActiveTools) != 1 || got.ActiveToolsTotal != 3 ||
		got.Retry == nil || got.Retry.Attempt != 1 || got.TextDelta != "hello 世界" {
		t.Fatalf("DecodeSessionLiveFrame mismatch: got=%+v err=%v", got, err)
	}

	// 3. 线协议方向约束：session.live 仅允许 notify，禁止作为 request 发送。
	if !IsNotifyOp(OpSessionLive) {
		t.Fatal("OpSessionLive must be a notify op")
	}
	if _, err := EncodeFrame(Envelope{
		V: ProtocolVersion, Kind: KindRequest, ID: "h:1", Op: OpSessionLive, TimeoutMs: 1000, Body: rawFull,
	}); err == nil {
		t.Fatal("EncodeFrame must reject OpSessionLive as KindRequest")
	}

	// 4. 负例校验：超限工具槽位、过长摘要、非法状态、非法 UTF-8、超 256 KiB 与未知字段。
	tooManyTools := make([]LiveToolSlot, MaxLiveActiveTools+1)
	for i := range tooManyTools {
		tooManyTools[i] = LiveToolSlot{CallID: "c", Name: "t", Status: "running"}
	}
	badFrames := []SessionLiveFrame{
		{Phase: LivePhaseIdle},
		{SessionID: "s1", Phase: "bogus"},
		{SessionID: "s1", Phase: LivePhaseTools, ActiveTools: tooManyTools},
		{SessionID: "s1", Phase: LivePhaseTools, ActiveTools: []LiveToolSlot{{CallID: "c1", Name: "bash", Status: "bad"}}},
		{SessionID: "s1", Phase: LivePhaseTools, ActiveTools: []LiveToolSlot{{CallID: "c1", Name: "bash", Status: "running", Summary: strings.Repeat("字", MaxLiveToolSummaryRunes+1)}}},
		{SessionID: "s1", Phase: LivePhaseTools, ActiveTools: []LiveToolSlot{{CallID: "c1", Name: "bash", Status: "running"}}, ActiveToolsTotal: 0},
		{SessionID: "s1", Phase: LivePhaseStreaming, TextDelta: string([]byte{0xff, 0xfe})},
		{SessionID: "s1", Phase: LivePhaseStreaming, TextDelta: strings.Repeat("a", MaxPayloadBytes)},
		// '<' 经 encoding/json 6 倍转义为 \u003c，48 KiB 原文序列化后约 288 KiB > 256 KiB，Validate 必须直接拦截。
		{SessionID: "s1", Phase: LivePhaseStreaming, TextDelta: strings.Repeat("<", 48*1024)},
	}
	badFrames[5].ActiveTools = append(badFrames[5].ActiveTools, LiveToolSlot{CallID: "c2", Name: "read", Status: "done"})
	badFrames[5].ActiveToolsTotal = 1
	fullTools := make([]LiveToolSlot, MaxLiveActiveTools)
	for i := range fullTools {
		fullTools[i] = LiveToolSlot{CallID: "call-1", Name: "bash", Status: "running", Summary: strings.Repeat("字", MaxLiveToolSummaryRunes)}
	}
	badFrames = append(badFrames, SessionLiveFrame{
		SessionID:   "s1",
		Phase:       LivePhaseTools,
		ActiveTools: fullTools,
		TextDelta:   strings.Repeat("a", MaxPayloadBytes-8*1024),
	})
	for i, bf := range badFrames {
		if err := bf.Validate(); err == nil {
			t.Fatalf("badFrames[%d] expected Validate error, got nil", i)
		}
	}
	for _, raw := range []string{
		`{}`,
		`{"sessionId":"s1","phase":"idle","extra":true}`,
		`{"sessionId":"s1","phase":"idle","textDelta":null}`,
		`{"sessionId":"s1","phase":"tools","activeTools":[{"callId":"c1","name":"bash","status":"running","unknown":1}]}`,
		`{"sessionId":"s1","phase":"idle","retry":{"attempt":1,"bogus":true}}`,
		`{"sessionId":"s1","phase":"streaming","textDelta":"` + strings.Repeat("a", MaxPayloadBytes) + `"}`,
	} {
		if _, err := DecodeSessionLiveFrame(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected error for invalid session.live: %s", raw[:minInt(len(raw), 72)])
		}
	}

	// 5. 清单观察与正文流权限规则（零隐式回退）。
	makeObsManifest := func(observe StewardObserveScope, drafts bool, caps []CapabilityGrant) Manifest {
		return Manifest{
			ManifestVersion: ManifestVersion,
			ID:              "com.example.obs",
			Version:         "1.0.0",
			DisplayName:     "Observer",
			API:             V2_13Range,
			Runtime:         RuntimeNativeBin,
			Artifacts:       map[string]Artifact{"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: validSHA}},
			Observe:         observe,
			ObserveDrafts:   drafts,
			Capabilities:    caps,
		}
	}
	validManifests := []Manifest{
		makeObsManifest(StewardObserveAll, false, []CapabilityGrant{{Name: CapSessionObserveAll}}),
		makeObsManifest(StewardObserveAll, true, []CapabilityGrant{{Name: CapSessionObserveAll}, {Name: CapSessionsRead}}),
		makeObsManifest(StewardObserveAll, true, []CapabilityGrant{{Name: CapSessionObserveAll}, {Name: CapSessionManage}}),
		makeObsManifest(StewardObserveOwned, false, nil),
		makeObsManifest(StewardObserveOwned, true, []CapabilityGrant{{Name: CapSessionsRead, Scope: "owned"}}),
		makeObsManifest(StewardObserveOwned, true, []CapabilityGrant{{Name: CapSessionsRead}}),
	}
	for i, m := range validManifests {
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal validManifests[%d]: %v", i, err)
		}
		parsed, err := ParseManifest(raw)
		if err != nil || parsed.ObserveDrafts != m.ObserveDrafts {
			t.Fatalf("validManifests[%d] failed ParseManifest: parsed=%+v err=%v", i, parsed, err)
		}
	}
	invalidManifests := []struct {
		name string
		m    Manifest
	}{
		{"all_missing_cap", makeObsManifest(StewardObserveAll, false, nil)},
		{"drafts_without_observe", makeObsManifest(StewardObserveNone, true, []CapabilityGrant{{Name: CapSessionsRead}})},
		{"drafts_all_missing_read_or_manage", makeObsManifest(StewardObserveAll, true, []CapabilityGrant{{Name: CapSessionObserveAll}})},
		{"drafts_all_with_owned_read_only", makeObsManifest(StewardObserveAll, true, []CapabilityGrant{{Name: CapSessionObserveAll}, {Name: CapSessionsRead, Scope: "owned"}})},
		{"drafts_owned_missing_read_or_manage", makeObsManifest(StewardObserveOwned, true, nil)},
		{"drafts_owned_bad_read_scope", makeObsManifest(StewardObserveOwned, true, []CapabilityGrant{{Name: CapSessionsRead, Scope: "other"}})},
	}
	for _, tc := range invalidManifests {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(tc.m)
			if _, err := ParseManifest(raw); err == nil {
				t.Fatalf("expected ParseManifest error for %s", tc.name)
			}
			if err := tc.m.Validate(); err == nil {
				t.Fatalf("expected Validate error for %s", tc.name)
			}
		})
	}
}
