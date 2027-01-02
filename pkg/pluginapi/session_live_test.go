package pluginapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestV2SessionObserveAndManageManifest(t *testing.T) {
	// v2 纯净协议通过 session.observe 作用域与 session.manage 能力表达会话观察与远程响应，不再依赖顶级 observe/manage 字段。
	if !ValidSessionObserveScope(SessionObserveNone) || !ValidSessionObserveScope(SessionObserveOwned) || !ValidSessionObserveScope(SessionObserveAll) {
		t.Fatal("expected valid observe scopes")
	}
	if ValidSessionObserveScope("partial") {
		t.Fatal("unexpected observe scope should be rejected")
	}
	if !ValidCapability(CapSessionObserve) || !ValidCapability(CapSessionManage) {
		t.Fatal("v2 session observe/manage capabilities must be recognized by ValidCapability")
	}
	if ValidCapability("session.observe.all") {
		t.Fatal("legacy session.observe.all must not be accepted")
	}

	// ResolveSessionObserve 唯一真源解析。
	resolveCases := []struct {
		name       string
		grants     []CapabilityGrant
		wantScope  SessionObserveScope
		wantDrafts bool
	}{
		{"none", nil, SessionObserveNone, false},
		{"default_all", []CapabilityGrant{{Name: CapSessionObserve}}, SessionObserveAll, false},
		{"explicit_all", []CapabilityGrant{{Name: CapSessionObserve, Scope: "all"}}, SessionObserveAll, false},
		{"owned", []CapabilityGrant{{Name: CapSessionObserve, Scope: "owned"}}, SessionObserveOwned, false},
		{"all_drafts_fail_closed", []CapabilityGrant{{Name: CapSessionObserve, Scope: "all-drafts"}}, SessionObserveAll, false},
		{"all_drafts_with_read", []CapabilityGrant{{Name: CapSessionObserve, Scope: "all-drafts"}, {Name: CapSessionsRead}}, SessionObserveAll, true},
		{"all_drafts_with_manage", []CapabilityGrant{{Name: CapSessionObserve, Scope: "all-drafts"}, {Name: CapSessionManage}}, SessionObserveAll, true},
		{"owned_drafts_fail_closed", []CapabilityGrant{{Name: CapSessionObserve, Scope: "owned-drafts"}}, SessionObserveOwned, false},
		{"owned_drafts_with_owned_read", []CapabilityGrant{{Name: CapSessionObserve, Scope: "owned-drafts"}, {Name: CapSessionsRead, Scope: "owned"}}, SessionObserveOwned, true},
	}
	for _, tc := range resolveCases {
		gotScope, gotDrafts := ResolveSessionObserve(tc.grants)
		if gotScope != tc.wantScope || gotDrafts != tc.wantDrafts {
			t.Fatalf("ResolveSessionObserve(%s) = (%q, %v), want (%q, %v)", tc.name, gotScope, gotDrafts, tc.wantScope, tc.wantDrafts)
		}
	}

	m := Manifest{
		ManifestVersion: ManifestVersion,
		ID:              "com.example.channel",
		Version:         "2.0.0",
		DisplayName:     "Remote Channel",
		API:             V2_15Range,
		Runtime:         RuntimeNativeBin,
		Artifacts:       map[string]Artifact{"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: validSHA}},
		Activation:      ActivationSpec{Mode: ActivationOnStartup, Reason: "Maintain remote bridge"},
		Capabilities: []CapabilityGrant{
			{Name: CapSessionObserve, Scope: "all-drafts"},
			{Name: CapSessionManage},
		},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("v2 remote channel manifest should be valid: %v", err)
	}

	// 已移除的顶级 observe / observeDrafts / manage 字段必须被 ParseManifest 严格拒绝。
	for _, legacyField := range []string{`"observe":"all"`, `"observeDrafts":true`, `"manage":"sessions"`} {
		raw := `{"manifestVersion":2,"id":"com.example.legacy","version":"1.0.0","displayName":"Legacy","api":{"major":2,"minMinor":15,"maxMinor":15},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"` + validSHA + `"}},` + legacyField + `}`
		if _, err := ParseManifest([]byte(raw)); err == nil {
			t.Fatalf("ParseManifest must reject removed legacy field %s", legacyField)
		}
	}

	// 旧 v1.1 范围必须被 v2 拒绝。
	if _, err := Negotiate(HostAPIRange, VersionRange{Major: 1, MinMinor: 0, MaxMinor: 1}); err == nil {
		t.Fatal("Negotiate must reject v1.1 peer")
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

	// 5. 清单观察与正文流权限规则（统一由 session.observe 作用域表达，零隐式回退）。
	makeObsManifest := func(caps []CapabilityGrant) Manifest {
		return Manifest{
			ManifestVersion: ManifestVersion,
			ID:              "com.example.obs",
			Version:         "1.0.0",
			DisplayName:     "Observer",
			API:             V2_15Range,
			Runtime:         RuntimeNativeBin,
			Artifacts:       map[string]Artifact{"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: validSHA}},
			Capabilities:    caps,
		}
	}
	validManifests := []struct {
		m          Manifest
		wantScope  SessionObserveScope
		wantDrafts bool
	}{
		{makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve}}), SessionObserveAll, false},
		{makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "all"}}), SessionObserveAll, false},
		{makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "all-drafts"}, {Name: CapSessionsRead}}), SessionObserveAll, true},
		{makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "all-drafts"}, {Name: CapSessionManage}}), SessionObserveAll, true},
		{makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "owned"}}), SessionObserveOwned, false},
		{makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "owned-drafts"}, {Name: CapSessionsRead, Scope: "owned"}}), SessionObserveOwned, true},
		{makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "owned-drafts"}, {Name: CapSessionsRead}}), SessionObserveOwned, true},
	}
	for i, tc := range validManifests {
		raw, err := json.Marshal(tc.m)
		if err != nil {
			t.Fatalf("marshal validManifests[%d]: %v", i, err)
		}
		parsed, err := ParseManifest(raw)
		if err != nil {
			t.Fatalf("validManifests[%d] failed ParseManifest: err=%v", i, err)
		}
		gotScope, gotDrafts := ResolveSessionObserve(parsed.Capabilities)
		if gotScope != tc.wantScope || gotDrafts != tc.wantDrafts {
			t.Fatalf("validManifests[%d] ResolveSessionObserve=(%q,%v), want (%q,%v)", i, gotScope, gotDrafts, tc.wantScope, tc.wantDrafts)
		}
	}
	invalidManifests := []struct {
		name string
		m    Manifest
	}{
		{"bad_observe_scope", makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "partial"}})},
		{"manage_non_empty_scope", makeObsManifest([]CapabilityGrant{{Name: CapSessionManage, Scope: "owned"}})},
		{"all_drafts_missing_read_or_manage", makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "all-drafts"}})},
		{"all_drafts_with_owned_read_only", makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "all-drafts"}, {Name: CapSessionsRead, Scope: "owned"}})},
		{"owned_drafts_missing_read_or_manage", makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "owned-drafts"}})},
		{"owned_drafts_bad_read_scope", makeObsManifest([]CapabilityGrant{{Name: CapSessionObserve, Scope: "owned-drafts"}, {Name: CapSessionsRead, Scope: "other"}})},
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
