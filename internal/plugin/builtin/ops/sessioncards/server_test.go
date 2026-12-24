// server_test.go 通过 plugintest 真双工管道端到端验证 plume.session-status-cards 纯契约插件的
// 清单声明、KV 偏好持久化、原生设置表单交互、多语切换以及跨会话 session_mark 发布与清理。
package sessioncards

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/uischema"
)

type testClock struct {
	mu  sync.Mutex
	cur time.Time
}

func newTestClock(initial time.Time) *testClock {
	return &testClock{cur: initial}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *testClock) Set(ts time.Time) {
	c.mu.Lock()
	c.cur = ts
	c.mu.Unlock()
}

func waitForPublishedUI(
	t *testing.T,
	h *plugintest.Harness,
	desc string,
	match func(pub pluginapi.UIPublishBody, doc uischema.Document) bool,
) (pluginapi.UIPublishBody, uischema.Document) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pubs := h.PublishedUIs()
		for i := len(pubs) - 1; i >= 0; i-- {
			if len(pubs[i].Document) == 0 {
				continue
			}
			doc, err := uischema.DecodeDocument(pubs[i].Document)
			if err != nil {
				t.Fatalf("invalid published UI document (%s): %v raw=%s", desc, err, string(pubs[i].Document))
			}
			if match(pubs[i], doc) {
				return pubs[i], doc
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for published UI: %s (total=%d)", desc, len(h.PublishedUIs()))
	return pluginapi.UIPublishBody{}, uischema.Document{}
}

func mustMarshalPayload(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal payload failed: %v", err)
	}
	return raw
}

func TestManifestDefaultsAndExternalPortabilityValidation(t *testing.T) {
	wantAPI := pluginapi.V2_12Range
	srv, m := NewServer(pluginapi.Identity{})
	if srv.Identity().ID != PluginID || srv.Identity().Version != "1.0.0" || srv.Identity().API != wantAPI {
		t.Fatalf("unexpected default server identity: %+v", srv.Identity())
	}
	if m.ManifestVersion != pluginapi.ManifestVersion || m.ID != PluginID || m.Version != "1.0.0" || m.API != wantAPI {
		t.Fatalf("unexpected default manifest header: %+v", m)
	}
	if m.Runtime != pluginapi.RuntimeNativeBin || m.Activation.Mode != pluginapi.ActivationOnStartup || m.Observe != pluginapi.StewardObserveAll || m.ObserveDrafts {
		t.Fatalf("unexpected runtime/activation/observe: runtime=%q act=%+v observe=%q observeDrafts=%v", m.Runtime, m.Activation, m.Observe, m.ObserveDrafts)
	}
	wantCaps := map[pluginapi.Capability]bool{
		pluginapi.CapUIPublish:         false,
		pluginapi.CapStoreRead:         false,
		pluginapi.CapStoreWrite:        false,
		pluginapi.CapSessionObserveAll: false,
	}
	for _, cg := range m.Capabilities {
		if _, ok := wantCaps[cg.Name]; ok {
			wantCaps[cg.Name] = true
		}
	}
	for capName, seen := range wantCaps {
		if !seen {
			t.Fatalf("manifest missing required capability %q", capName)
		}
	}
	wantEvents := map[pluginapi.EventHook]bool{
		pluginapi.EventSessionOpened:   false,
		pluginapi.EventSessionDeleted:  false,
		pluginapi.EventSessionArchived: false,
		pluginapi.EventTurnStarted:     false,
		pluginapi.EventTurnFinished:    false,
	}
	for _, ev := range m.Events {
		if _, ok := wantEvents[ev]; ok {
			wantEvents[ev] = true
		}
	}
	for ev, seen := range wantEvents {
		if !seen {
			t.Fatalf("manifest missing required event %q", ev)
		}
	}
	hasMark, hasSettings := false, false
	for _, sl := range m.UISlots {
		if sl.Kind == pluginapi.UISlotSessionMark {
			hasMark = true
		}
		if sl.Kind == pluginapi.UISlotNativeSettings {
			hasSettings = true
		}
	}
	if !hasMark || !hasSettings {
		t.Fatalf("manifest must declare session_mark and native_settings slots: %+v", m.UISlots)
	}

	// 使用外部非保留发行 ID + 占位产物必须完整通过 pluginapi.Manifest.Validate。
	_, extM := NewServer(pluginapi.Identity{ID: "market.session-status-cards", Version: "1.2.3"})
	extM.Artifacts = map[string]pluginapi.Artifact{
		"linux-amd64": {
			Path:   "bin/linux-amd64/plugin",
			SHA256: strings.Repeat("a", 64),
			Size:   1024,
		},
	}
	if err := extM.Validate(); err != nil {
		t.Fatalf("external manifest validation failed: %v", err)
	}
}

func TestServerApprovalFreezeReapprovalCompletedAndCleanup(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	clk := newTestClock(t0)
	srv, _ := newServerWithClock(pluginapi.Identity{ID: PluginID, Version: "1.0.0"}, clk.Now)
	h := plugintest.New(t, srv, plugintest.WithCapabilities(
		pluginapi.CapStoreRead,
		pluginapi.CapStoreWrite,
		pluginapi.CapUIPublish,
		pluginapi.CapSessionObserveAll,
	))

	// 启动后自动发布 native_settings 表单。
	waitForPublishedUI(t, h, "initial native_settings", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotNativeSettings && doc.ID == settingsDocID && len(doc.Nodes) == 2
	})

	// 1. 回合开始：运行中不发布卡片装饰（经 OnHook 消费 EventTurnStarted）。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnStarted,
		EventID:   "ev-start-run",
		SessionID: "s-run",
		TurnID:    "turn-run-1",
		Payload:   mustMarshalPayload(t, pluginapi.TurnStartedPayload{TurnID: "turn-run-1", TimestampMs: t0.UnixMilli()}),
	}); err != nil {
		t.Fatal(err)
	}

	// 2. 进入待审批（+1m43s）：琥珀色卡片 + 01:43 定格胶囊 + circle-help 尾部图标（忽略任何 TextDelta）。
	tWait1 := t0.Add(time.Minute + 43*time.Second)
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-run",
		Seq:          5,
		TurnID:       "turn-run-1",
		Phase:        pluginapi.LivePhaseWaitingApproval,
		Running:      true,
		WaitingCount: 1,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: tWait1.UnixMilli(),
		TextDelta:    "must-be-ignored-draft-delta",
	}); err != nil {
		t.Fatal(err)
	}
	pub1, doc1 := waitForPublishedUI(t, h, "first approval 01:43", func(pub pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-run" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.PillText == "01:43"
	})
	if pub1.SurfaceID != "session:s-run:row" {
		t.Fatalf("expected session-scoped SurfaceID session:s-run:row, got %q", pub1.SurfaceID)
	}
	sm1 := doc1.SessionMark
	if sm1.Tone != uischema.ToneWarning || sm1.PillIcon != "" || !sm1.PillMono ||
		sm1.TrailingIcon != "circle-help" || sm1.TrailingTooltip == "" || !sm1.HideLeadingStatus || !sm1.HideUpdatedAt {
		t.Fatalf("unexpected approval SessionMarkSpec: %+v", sm1)
	}

	// 单调 Seq 屏障：乱序/陈旧初始快照（Seq=2 <= 5）尝试将状态改为普通运行中，必须被直接忽略，不得清除待审批卡片。
	countBeforeStale := len(h.PublishedUIs())
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-run",
		Seq:          2,
		TurnID:       "turn-run-1",
		Phase:        pluginapi.LivePhaseStreaming,
		Running:      true,
		WaitingCount: 0,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: t0.Add(10 * time.Second).UnixMilli(),
		TextDelta:    "stale-snapshot-delta",
	}); err != nil {
		t.Fatal(err)
	}

	// 待审批持续期间时间推进 50 秒（Seq=6），仍保持冻结在 01:43（且不重复刷无效变更）。
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-run",
		Seq:          6,
		TurnID:       "turn-run-1",
		Phase:        pluginapi.LivePhaseWaitingApproval,
		Running:      true,
		WaitingCount: 1,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: tWait1.Add(50 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if got := len(h.PublishedUIs()); got != countBeforeStale {
		t.Fatalf("expected stale seq and frozen approval to skip publish: before=%d after=%d", countBeforeStale, got)
	}

	// 3. 审批解除恢复运行（Seq=7）：立即发布 Disabled=true 清空旧框并 ClearPaused。
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-run",
		Seq:          7,
		TurnID:       "turn-run-1",
		Phase:        pluginapi.LivePhaseStreaming,
		Running:      true,
		WaitingCount: 0,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: tWait1.Add(60 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	clearPub, clearDoc := waitForPublishedUI(t, h, "clear approval on resume", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-run" && doc.Disabled
	})
	if clearPub.SurfaceID != "session:s-run:row" || len(clearDoc.Nodes) != 0 {
		t.Fatalf("clear doc must carry session scope and empty nodes for uibatch quota reclamation: pub=%+v doc=%+v", clearPub, clearDoc)
	}

	// 4. 同一轮二次审批（+2m10s，Seq=8）：重新定格为 02:10。
	tWait2 := t0.Add(2*time.Minute + 10*time.Second)
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-run",
		Seq:          8,
		TurnID:       "turn-run-1",
		Phase:        pluginapi.LivePhaseWaitingApproval,
		Running:      true,
		WaitingCount: 1,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: tWait2.UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	waitForPublishedUI(t, h, "second approval 02:10", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-run" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.Tone == uischema.ToneWarning && doc.SessionMark.PillText == "02:10"
	})

	// 5. 回合完成（+2m27s，由注入时钟驱动而非遗留载荷字段）：绿色完成卡片 + check 图标 + 02:27 等宽胶囊。
	tDone := t0.Add(2*time.Minute + 27*time.Second)
	clk.Set(tDone)
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-fin-run",
		SessionID: "s-run",
		TurnID:    "turn-run-1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatal(err)
	}
	_, doneDoc := waitForPublishedUI(t, h, "completed 02:27", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-run" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.Tone == uischema.ToneSuccess && doc.SessionMark.PillText == "02:27"
	})
	if doneDoc.SessionMark.PillIcon != "check" || !doneDoc.SessionMark.PillMono || doneDoc.SessionMark.TrailingIcon != "" {
		t.Fatalf("unexpected completed SessionMarkSpec: %+v", doneDoc.SessionMark)
	}

	// 6. 打开会话后（默认 ClearDoneOnView=true）：立即清除绿色卡片。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		EventID:   "ev-open-run",
		SessionID: "s-run",
	}); err != nil {
		t.Fatal(err)
	}
	waitForPublishedUI(t, h, "clear done on open", func(pub pluginapi.UIPublishBody, doc uischema.Document) bool {
		return pub.Revision > clearPub.Revision && doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-run" && doc.Disabled
	})

	// 7. 热启用回退：直接收到 session.live 初始快照（含 startedAtMs/finishedAtMs）即可渲染待审批与已完成耗时，删除/归档立即清除。
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-hot",
		Seq:          1,
		Phase:        pluginapi.LivePhaseIdle,
		Done:         true,
		StartedAtMs:  t0.UnixMilli(),
		FinishedAtMs: t0.Add(4*time.Minute + 16*time.Second).UnixMilli(),
		ObservedAtMs: t0.Add(5 * time.Minute).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	waitForPublishedUI(t, h, "hot-enable done 04:16", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-hot" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.Tone == uischema.ToneSuccess && doc.SessionMark.PillText == "04:16"
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionDeleted,
		EventID:   "ev-del-hot",
		SessionID: "s-hot",
	}); err != nil {
		t.Fatal(err)
	}
	waitForPublishedUI(t, h, "clear on deleted", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-hot" && doc.Disabled
	})

	// 归档隐藏装饰；取消归档（archived=false 且剥离 cwd=""）立即恢复原待审批卡片。
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-arch",
		Seq:          1,
		Phase:        pluginapi.LivePhaseWaitingApproval,
		WaitingCount: 1,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: t0.Add(35 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	archPub1, _ := waitForPublishedUI(t, h, "archive target 00:35", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-arch" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.PillText == "00:35"
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		EventID:   "ev-arch-true",
		SessionID: "s-arch",
		Payload:   mustMarshalPayload(t, pluginapi.SessionArchivedPayload{Archived: true, CWD: ""}),
	}); err != nil {
		t.Fatal(err)
	}
	archClearPub, _ := waitForPublishedUI(t, h, "clear on archived", func(pub pluginapi.UIPublishBody, doc uischema.Document) bool {
		return pub.Revision > archPub1.Revision && doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-arch" && doc.Disabled
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		EventID:   "ev-arch-false",
		SessionID: "s-arch",
		Payload:   mustMarshalPayload(t, pluginapi.SessionArchivedPayload{Archived: false, CWD: ""}),
	}); err != nil {
		t.Fatal(err)
	}
	waitForPublishedUI(t, h, "restore on unarchived (archived=false, cwd stripped)", func(pub pluginapi.UIPublishBody, doc uischema.Document) bool {
		return pub.Revision > archClearPub.Revision && doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-arch" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.Tone == uischema.ToneWarning && doc.SessionMark.PillText == "00:35"
	})

	// 8. 审批态遭遇失败/取消终态时立即清框，不滞留旧琥珀框。
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-fail",
		Seq:          1,
		Phase:        pluginapi.LivePhaseWaitingApproval,
		Running:      true,
		WaitingCount: 1,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: t0.Add(20 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	waitForPublishedUI(t, h, "s-fail approval before cancel", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-fail" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.Tone == uischema.ToneWarning
	})
	clk.Set(t0.Add(25 * time.Second))
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-fail-fin",
		SessionID: "s-fail",
		TurnID:    "turn-fail-1",
		Outcome:   pluginapi.OutcomeFailed,
	}); err != nil {
		t.Fatal(err)
	}
	waitForPublishedUI(t, h, "clear s-fail on failed outcome", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-fail" && doc.Disabled
	})
}

func TestServerKVSettingsActionsAndLocaleSwitch(t *testing.T) {
	// 1. 启动时直接读取插件 KV 中的已持久化配置并生效。
	t0 := time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC)
	clk1 := newTestClock(t0)
	srv1, _ := newServerWithClock(pluginapi.Identity{ID: PluginID, Version: "1.0.0"}, clk1.Now)
	h1 := plugintest.New(t, srv1,
		plugintest.WithCapabilities(
			pluginapi.CapStoreRead,
			pluginapi.CapStoreWrite,
			pluginapi.CapUIPublish,
			pluginapi.CapSessionObserveAll,
		),
		plugintest.WithStore(map[string]any{
			settingsKVKey: Settings{ShowTimer: BoolPtr(false), ClearDoneOnView: BoolPtr(false)},
		}),
	)

	_, setDoc1 := waitForPublishedUI(t, h1, "loaded native_settings", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotNativeSettings && doc.ID == settingsDocID
	})
	if v0, _ := setDoc1.Nodes[0].BoolValue(); v0 {
		t.Fatalf("expected loaded show_timer=false, got true")
	}
	if v1, _ := setDoc1.Nodes[1].BoolValue(); v1 {
		t.Fatalf("expected loaded clear_done_on_view=false, got true")
	}

	// 在 ShowTimer=false 与 ClearDoneOnView=false 下验证待审批无胶囊文字、已完成保留纯 check 图标且打开不清除。
	_ = h1.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-wait",
		Seq:          1,
		Phase:        pluginapi.LivePhaseWaitingApproval,
		WaitingCount: 1,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: t0.Add(time.Minute + 5*time.Second).UnixMilli(),
	})
	_, waitNoTimer := waitForPublishedUI(t, h1, "waiting without timer", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-wait" && !doc.Disabled
	})
	if waitNoTimer.SessionMark.PillText != "" || waitNoTimer.SessionMark.TrailingIcon != "circle-help" {
		t.Fatalf("ShowTimer=false waiting card must omit pillText and keep trailing icon: %+v", waitNoTimer.SessionMark)
	}

	_ = h1.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnStarted,
		EventID:   "ev-kv-start",
		SessionID: "s-done",
		TurnID:    "turn-kv-1",
		Payload:   mustMarshalPayload(t, pluginapi.TurnStartedPayload{TurnID: "turn-kv-1", TimestampMs: t0.UnixMilli()}),
	})
	clk1.Set(t0.Add(5 * time.Minute))
	_ = h1.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-kv-fin",
		SessionID: "s-done",
		TurnID:    "turn-kv-1",
		Outcome:   pluginapi.OutcomeCompleted,
	})
	_ = h1.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		EventID:   "ev-kv-open",
		SessionID: "s-done",
	})
	_, doneNoTimer := waitForPublishedUI(t, h1, "done without timer kept on open", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-done" && !doc.Disabled
	})
	if doneNoTimer.SessionMark.PillIcon != "check" || doneNoTimer.SessionMark.PillText != "" {
		t.Fatalf("ShowTimer=false done card must keep check icon without text: %+v", doneNoTimer.SessionMark)
	}

	// 2. 原生设置表单交互（ui.action）：打开 ShowTimer=true、保持 ClearDoneOnView=false -> 写回 KV 并即时刷新所有会话卡片。
	actPayload1, err := json.Marshal(uischema.ActionEvent{
		DocumentID: settingsDocID,
		Slot:       uischema.SlotNativeSettings,
		Revision:   1,
		ActionID:   toggleShowTimerID,
		Values: map[string]json.RawMessage{
			toggleShowTimerID: json.RawMessage(`true`),
			toggleClearDoneID: json.RawMessage(`false`),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h1.TriggerUIAction(pluginapi.UIActionRequest{
		SurfaceID: settingsDocID,
		SlotID:    settingsDocID,
		ActionID:  toggleShowTimerID,
		Payload:   actPayload1,
	}); err != nil {
		t.Fatalf("TriggerUIAction(show_timer=true) failed: %v", err)
	}
	waitForPublishedUI(t, h1, "waiting card refreshed with 01:05", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-wait" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.PillText == "01:05"
	})
	waitForPublishedUI(t, h1, "done card refreshed with 05:00", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-done" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.PillText == "05:00"
	})

	// 再开启 ClearDoneOnView=true -> 已查看的 s-done 立即清除绿色卡片。
	actPayload2, err := json.Marshal(uischema.ActionEvent{
		DocumentID: settingsDocID,
		Slot:       uischema.SlotNativeSettings,
		Revision:   2,
		ActionID:   toggleClearDoneID,
		Values: map[string]json.RawMessage{
			toggleShowTimerID: json.RawMessage(`true`),
			toggleClearDoneID: json.RawMessage(`true`),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h1.TriggerUIAction(pluginapi.UIActionRequest{
		SurfaceID: settingsDocID,
		SlotID:    settingsDocID,
		ActionID:  toggleClearDoneID,
		Payload:   actPayload2,
	}); err != nil {
		t.Fatalf("TriggerUIAction(clear_done_on_view=true) failed: %v", err)
	}
	waitForPublishedUI(t, h1, "done card cleared after enabling ClearDoneOnView", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-done" && doc.Disabled
	})

	// 3. 切换界面语言至 en：native_settings 表单文案与待审批卡片 tooltip 同步切换英文。
	if err := h1.EmitStateSync(pluginapi.StateSyncBody{
		Scope: pluginapi.StateScopeLocale,
		Data:  json.RawMessage(`{"locale":"en"}`),
	}); err != nil {
		t.Fatal(err)
	}
	waitForPublishedUI(t, h1, "english native_settings", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotNativeSettings && doc.Title == "Sidebar session cards" &&
			len(doc.Nodes) == 2 && doc.Nodes[0].Label == "Show duration pill"
	})
	waitForPublishedUI(t, h1, "english approval tooltip", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-wait" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.TrailingTooltip == "Waiting for approval"
	})

	// 4. 重启后从 KV 恢复已有偏好并支持 MountUI 重推设置文档。
	srv2, _ := NewServer(pluginapi.Identity{ID: PluginID, Version: "1.0.0"})
	h2 := plugintest.New(t, srv2,
		plugintest.WithCapabilities(pluginapi.CapStoreRead, pluginapi.CapStoreWrite, pluginapi.CapUIPublish),
		plugintest.WithStore(map[string]any{
			settingsKVKey: Settings{ShowTimer: BoolPtr(true), ClearDoneOnView: BoolPtr(false)},
		}),
	)
	_, setDoc2 := waitForPublishedUI(t, h2, "existing KV loaded on restart", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotNativeSettings && doc.ID == settingsDocID
	})
	if v0, _ := setDoc2.Nodes[0].BoolValue(); !v0 {
		t.Fatalf("expected existing KV show_timer=true to be preserved")
	}
	if v1, _ := setDoc2.Nodes[1].BoolValue(); v1 {
		t.Fatalf("expected existing KV clear_done_on_view=false to be preserved")
	}

	// MountUI 对 native_settings 触发重推设置文档。
	beforeMount := len(h2.PublishedUIs())
	if err := h2.MountUI(pluginapi.UIMountRequest{
		SurfaceID: "ext:plume.session-status-cards:settings",
		SlotID:    settingsDocID,
		Kind:      pluginapi.UISlotNativeSettings,
	}); err != nil {
		t.Fatalf("MountUI(native_settings) failed: %v", err)
	}
	if len(h2.PublishedUIs()) <= beforeMount {
		t.Fatalf("expected MountUI to re-publish native_settings doc")
	}
}

func TestContractSpecSupportsRepeatedRestart(t *testing.T) {
	manifest, runStream := ContractSpec(pluginapi.Identity{ID: PluginID, Version: "1.0.0"})
	if manifest.ID != PluginID || runStream == nil {
		t.Fatalf("unexpected ContractSpec result: manifest=%+v", manifest)
	}
	for round := 0; round < 2; round++ {
		h2pR, h2pW := io.Pipe()
		p2hR, p2hW := io.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			err := runStream(ctx, h2pR, p2hW)
			_ = p2hW.Close()
			done <- err
		}()
		cancel()
		_ = h2pW.Close()
		_ = p2hR.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("ContractSpec round %d did not exit cleanly", round)
		}
	}
}

func TestCrossChannelTurnFinishedVsLateLiveFramesAndTrailingIdle(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	clk := newTestClock(t0)
	srv, _ := newServerWithClock(pluginapi.Identity{ID: PluginID, Version: "1.0.0"}, clk.Now)
	h := plugintest.New(t, srv, plugintest.WithCapabilities(
		pluginapi.CapStoreRead,
		pluginapi.CapStoreWrite,
		pluginapi.CapUIPublish,
		pluginapi.CapSessionObserveAll,
	))

	waitForPublishedUI(t, h, "initial native_settings", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotNativeSettings && doc.ID == settingsDocID
	})

	// 1. 回合 turn-1 启动并先由 EventTurnFinished 完成（+2m27s），发布绿色完成卡片。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnStarted,
		EventID:   "ev-cc-start-1",
		SessionID: "s-cc",
		TurnID:    "turn-1",
		Payload:   mustMarshalPayload(t, pluginapi.TurnStartedPayload{TurnID: "turn-1", TimestampMs: t0.UnixMilli()}),
	}); err != nil {
		t.Fatal(err)
	}
	clk.Set(t0.Add(2*time.Minute + 27*time.Second))
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-cc-fin-1",
		SessionID: "s-cc",
		TurnID:    "turn-1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatal(err)
	}
	donePub, _ := waitForPublishedUI(t, h, "completed green card 02:27", func(_ pluginapi.UIPublishBody, doc uischema.Document) bool {
		return doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-cc" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.Tone == uischema.ToneSuccess && doc.SessionMark.PillText == "02:27"
	})
	pubsAfterDone := len(h.PublishedUIs())

	// 2. 跨通道迟到的同回合（turn-1）running / waiting 帧必须被忽略，绝不把完成绿卡复活为运行或待审批态。
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-cc",
		Seq:          10,
		TurnID:       "turn-1",
		Phase:        pluginapi.LivePhaseStreaming,
		Running:      true,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: t0.Add(time.Minute).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-cc",
		Seq:          11,
		TurnID:       "turn-1",
		Phase:        pluginapi.LivePhaseWaitingApproval,
		Running:      true,
		WaitingCount: 1,
		StartedAtMs:  t0.UnixMilli(),
		ObservedAtMs: t0.Add(90 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}

	// 3. 早于 ActivityDone 同步到达的拖尾 FinishSession 空闲帧（!Running && WaitingCount==0 && !Done && !Active）
	// 必须保留 st.done=true，不得清除刚发布的绿色完成卡片。
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-cc",
		Seq:          12,
		TurnID:       "turn-1",
		Phase:        pluginapi.LivePhaseIdle,
		Running:      false,
		WaitingCount: 0,
		Done:         false,
		Active:       false,
		ObservedAtMs: t0.Add(2*time.Minute + 28*time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-cc",
		Seq:          13,
		Phase:        pluginapi.LivePhaseIdle,
		Running:      false,
		WaitingCount: 0,
		Done:         false,
		Active:       false,
		ObservedAtMs: t0.Add(2*time.Minute + 29*time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if got := len(h.PublishedUIs()); got != pubsAfterDone {
		t.Fatalf("late running/waiting and trailing idle frames must not overwrite done card: before=%d after=%d", pubsAfterDone, got)
	}

	// 4. 用户实际聚焦该会话（Active=true）仍须清除完成卡片。
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID: "s-cc",
		Seq:       14,
		Phase:     pluginapi.LivePhaseIdle,
		Running:   false,
		Done:      false,
		Active:    true,
	}); err != nil {
		t.Fatal(err)
	}
	clearPub, _ := waitForPublishedUI(t, h, "clear done card on focus", func(pub pluginapi.UIPublishBody, doc uischema.Document) bool {
		return pub.Revision > donePub.Revision && doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-cc" && doc.Disabled
	})

	// 5. 真正的新回合（turn-2 != turn-1）启动时清除 lastFinishedTurnID 并正常进入待审批冻结。
	t2 := t0.Add(5 * time.Minute)
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "s-cc",
		Seq:          15,
		TurnID:       "turn-2",
		Phase:        pluginapi.LivePhaseWaitingApproval,
		Running:      true,
		WaitingCount: 1,
		StartedAtMs:  t2.UnixMilli(),
		ObservedAtMs: t2.Add(40 * time.Second).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	waitForPublishedUI(t, h, "new turn-2 waiting 00:40", func(pub pluginapi.UIPublishBody, doc uischema.Document) bool {
		return pub.Revision > clearPub.Revision && doc.Slot == uischema.SlotSessionMark && doc.ID == "row:s-cc" && !doc.Disabled &&
			doc.SessionMark != nil && doc.SessionMark.Tone == uischema.ToneWarning && doc.SessionMark.PillText == "00:40"
	})
}
