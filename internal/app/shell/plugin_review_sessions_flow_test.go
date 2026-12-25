// plugin_review_sessions_flow_test.go 在无头壳层明暗双主题下验证跨会话消息与 StartPaneItem 路由：
// (a) StartPaneItem 在开始页中的渲染与文件预览 / 目标会话 / 插件槽位路由；
// (b) plume.sessions send_message 跨项目拦截、回执卡 ui.publish 实时刷新与跳转路由。
package shell

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	collabsessions "plume/internal/plugin/builtin/collab/sessions"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func setupPlan07AcceptanceHarness(t *testing.T) (*harness, *pluginruntime.Runtime) {
	t.Helper()
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.Prefs.ReduceMotion = "on"

	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(id string) bool {
		return h.app.RT.Config().IsPluginEnabled(id, true)
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	h.app.PluginSurfaces.SetActionCallback(pluginRT.OnAction)
	pluginRT.Attach(h.app.PluginSurfaces.SetSurfaces)
	if err := h.app.bootstrapBuiltinPlugins(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugins failed: %v", err)
	}
	unregV2, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unregV2)

	h.tester.SetLocale("zh-Hans")
	h.tester.Resize(1440, 900)
	h.applyUntil("Plan 07 纯契约插件 plume.sessions 就绪", func() bool {
		ready := map[string]bool{}
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.Phase == "ready" {
				ready[e.ID] = true
			}
		}
		return ready[collabsessions.PluginID]
	})
	h.settle()
	return h, pluginRT
}

func runAgentToolWithHarness(
	t *testing.T,
	h *harness,
	pluginRT *pluginruntime.Runtime,
	toolName string,
	tc *agent.ToolContext,
	input json.RawMessage,
) agent.ToolOutput {
	t.Helper()
	reg := h.app.RT.Agent.Registry()
	filter := pluginRT.ToolFilter()
	tool, ok := reg.LookupFor(tc.SessionID, toolName, filter)
	if !ok {
		t.Fatalf("agent.Registry 未对会话 %q 暴露工具 %q", tc.SessionID, toolName)
	}
	outCh := make(chan agent.ToolOutput, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		outCh <- tool.Execute(ctx, tc, input)
	}()
	var out agent.ToolOutput
	h.applyUntil("执行插件工具 "+toolName, func() bool {
		select {
		case out = <-outCh:
			return true
		default:
			return false
		}
	})
	return out
}

func pumpHarnessAndTesterUntil(t *testing.T, h *harness, tt *ui.Tester, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		for {
			select {
			case fn := <-h.updates:
				fn()
			default:
				goto drained
			}
		}
	drained:
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		h.tester.Frame()
		if cond() {
			return
		}
		select {
		case fn := <-h.updates:
			fn()
		case <-tick.C:
		case <-deadline:
			t.Fatalf("等待 %s 超时（card texts=%q）", what, tt.Texts())
		}
	}
}

func TestStartPaneItemFilePreviewSessionAndSlotRouting(t *testing.T) {
	h, _ := setupPlan07AcceptanceHarness(t)
	ctx := context.Background()
	wsDir := t.TempDir()

	s1, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "JWT 鉴权改造",
		CWD:       wsDir,
		ProjectID: "proj-review",
	})
	if err != nil {
		t.Fatalf("create session s1: %v", err)
	}
	s2, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "目标跳转会话",
		CWD:       wsDir,
		ProjectID: "proj-review",
	})
	if err != nil {
		t.Fatalf("create session s2: %v", err)
	}
	h.app.Sessions = append(h.app.Sessions, s1, s2)
	h.app.sessions.OpenSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)

	scratchDir, err := h.app.RT.Data.ScratchMgr.EnsureSessionDir(s1.ID)
	if err != nil {
		t.Fatalf("ensure scratch dir: %v", err)
	}
	intentAbsPath := filepath.Join(scratchDir, "review", "intent.md")
	if err := os.MkdirAll(filepath.Dir(intentAbsPath), 0o700); err != nil {
		t.Fatalf("mkdir scratch review dir: %v", err)
	}
	if err := os.WriteFile(intentAbsPath, []byte("# Review Brief\n\n无状态 JWT\n"), 0o600); err != nil {
		t.Fatalf("write review/intent.md: %v", err)
	}
	wantIntentPath := capabilities.ResolveExistingSymlinkPath(intentAbsPath)

	// 1. 发布外部插件 StartPaneItem（TargetPath=review/intent.md），在明暗双主题下验证渲染与预览路由。
	h.app.PluginSurfaces.SetSurfaces([]pluginsurface.Surface{
		{
			Owner:     "com.plumeai.review",
			SessionID: s1.ID,
			Revision:  1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotStartPaneItem,
				ID:            "review-intent-s1",
				StartPaneItem: &uischema.StartPaneItem{
					ID:         "review-intent-s1",
					Kind:       "review",
					Title:      "审阅简报",
					Subtitle:   "重构鉴权中间件以支持无状态 JWT",
					Badge:      "2 个文件",
					Icon:       "file-search",
					Tone:       uischema.ToneInfo,
					TargetPath: "review/intent.md",
					SessionID:  s1.ID,
					ActionID:   "open_intent",
					Order:      40,
				},
			},
		},
	})

	h.resetPanelToStart()
	h.app.Signals.Notify(kit.DomainPanel, kit.DomainLayout, kit.DomainPlugins)
	h.settle()

	if !h.tester.HasText("审阅简报") {
		t.Fatalf("真实 startpane 浅色主题下应渲染 StartPaneItem，texts=%q", h.tester.Texts())
	}
	h.app.Prefs.Theme = "dark"
	h.tester.SetDark(true)
	h.app.SyncSettingsSignals()
	h.app.Signals.Notify(kit.DomainSettings, kit.DomainPanel)
	h.settle()
	if !h.tester.HasText("审阅简报") {
		t.Fatalf("真实 startpane 暗色主题下应持续渲染 StartPaneItem，texts=%q", h.tester.Texts())
	}
	if err := h.tester.Click("审阅简报"); err != nil {
		t.Fatalf("点击 startpane 中的「审阅简报」失败: %v", err)
	}
	h.settle()
	if tab, ok := h.activePanelTab(); !ok || tab.Kind != string(state.PanelPreview) ||
		capabilities.ResolveExistingSymlinkPath(h.panelTabTooltip(tab)) != wantIntentPath {
		t.Fatalf("点击 startpane 审阅简报应路由打开 %q 预览，实际 tab=%+v", intentAbsPath, tab)
	}

	// 2. 追加验证 TargetSessionID 与 TargetSlotID 两条 startpane 路由接线。
	var openedSlotPlugin, openedSlotID string
	h.app.panels.frame.OpenPluginSlot = func(pid, slotID string) {
		openedSlotPlugin = pid
		openedSlotID = slotID
	}
	h.app.PluginSurfaces.SetSurfaces([]pluginsurface.Surface{
		{
			Owner:     "com.example.route",
			SessionID: s1.ID,
			Revision:  1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotStartPaneItem,
				ID:            "route-session-item",
				StartPaneItem: &uischema.StartPaneItem{
					ID:        "route-session-item",
					Kind:      "artifact",
					Title:     "前往对照会话",
					SessionID: s2.ID,
					Order:     1,
				},
			},
		},
		{
			Owner:     "com.example.route",
			SessionID: s1.ID,
			Revision:  1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotStartPaneItem,
				ID:            "route-slot-item",
				StartPaneItem: &uischema.StartPaneItem{
					ID:           "route-slot-item",
					Kind:         "artifact",
					Title:        "打开插件槽位",
					TargetSlotID: "inspector-panel",
					Order:        2,
				},
			},
		},
	})
	h.resetPanelToStart()
	h.app.Signals.Notify(kit.DomainPanel, kit.DomainPlugins)
	h.settle()

	if err := h.tester.Click("打开插件槽位"); err != nil {
		t.Fatalf("点击 startpane 插件槽位条目失败: %v", err)
	}
	h.settle()
	if openedSlotPlugin != "com.example.route" || openedSlotID != "inspector-panel" {
		t.Fatalf("StartPaneItem TargetSlotID 路由异常: got (%q, %q)", openedSlotPlugin, openedSlotID)
	}

	if err := h.tester.Click("前往对照会话"); err != nil {
		t.Fatalf("点击 startpane 会话跳转条目失败: %v", err)
	}
	h.applyUntil("StartPaneItem TargetSessionID 路由打开目标会话", func() bool {
		return h.app.CurrentID == s2.ID
	})
	h.app.Prefs.Theme = "light"
	h.tester.SetDark(false)
	h.app.SyncSettingsSignals()
	h.app.Signals.Notify(kit.DomainSettings)
	h.settle()
	assertTesterDiagnosticsClean(t, h.tester)
}

func TestSessionsSendMessageReceiptLiveUpdateJumpAndIsolation(t *testing.T) {
	h, pluginRT := setupPlan07AcceptanceHarness(t)
	ctx := context.Background()
	projADir := t.TempDir()
	projBDir := t.TempDir()

	peerA, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "发起方会话",
		CWD:       projADir,
		ProjectID: "proj-alpha",
	})
	if err != nil {
		t.Fatalf("create peerA: %v", err)
	}
	peerB, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "接收方会话",
		CWD:       projADir,
		ProjectID: "proj-alpha",
	})
	if err != nil {
		t.Fatalf("create peerB: %v", err)
	}
	outsider, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "跨项目隔离会话",
		CWD:       projBDir,
		ProjectID: "proj-beta",
	})
	if err != nil {
		t.Fatalf("create outsider: %v", err)
	}
	h.app.Sessions = append(h.app.Sessions, peerA, peerB, outsider)
	h.app.sessions.OpenSession(peerA.ID)
	waitSessionLoaded(t, h, peerA.ID)

	// 1. 验证跨项目会话 send_message 越权被严格拒绝。
	crossInput, _ := json.Marshal(map[string]any{
		"to":      outsider.ID,
		"message": "跨项目越权探测",
	})
	crossOut := runAgentToolWithHarness(t, h, pluginRT, "plume.sessions/send_message", &agent.ToolContext{
		SessionID:  peerA.ID,
		CallID:     "call-send-cross-1",
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: projADir},
	}, crossInput)
	if !crossOut.IsError {
		t.Fatalf("跨项目会话调用 send_message 必须被拒绝，实际成功: %s", crossOut.Content)
	}

	// 2. 同项目跨会话调用 send_message 成功并拿到结构化回执详情。
	sendInput, _ := json.Marshal(map[string]any{
		"to":      peerB.ID,
		"message": "请核对接口契约字段",
	})
	sendOut := runAgentToolWithHarness(t, h, pluginRT, "plume.sessions/send_message", &agent.ToolContext{
		SessionID:  peerA.ID,
		CallID:     "call-send-peer-1",
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: projADir},
	}, sendInput)
	if sendOut.IsError {
		t.Fatalf("同项目 send_message 失败: %s", sendOut.Content)
	}
	var det collabsessions.SendMessageDetails
	if err := json.Unmarshal(sendOut.Details, &det); err != nil || det.LetterID == "" || det.ToSession != peerB.ID {
		t.Fatalf("send_message 回执详情异常: err=%v det=%+v raw=%s", err, det, sendOut.Details)
	}

	// 3. 在明暗双主题下渲染 NativeViewSummaryCard 回执卡，经 ui.publish 实时刷新至「已回复」，再点击「跳转会话」触发 HostActionOpenSession。
	palSig := ui.NewSignal(theme.Compute(false, s.Color{}, 0))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			h.app.extUI.BuildToolCard(stateplugins.ToolCardReq{
				SessionID: peerA.ID,
				CallID:    "call-send-peer-1",
				ToolName:  "plume.sessions/send_message",
				Input:     sendInput,
				Details:   sendOut.Details,
				Summary:   sendOut.Summary,
				Done:      true,
				Width:     640,
			})
		})
	}, 720, 420)
	t.Cleanup(func() {
		assertTesterDiagnosticsClean(t, tt)
		tt.Close()
	})
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("前往目标会话") {
		t.Fatalf("回执卡片应渲染「前往目标会话」动作按钮，实际文本=%q", tt.Texts())
	}

	// 推进账本状态至 replied 并广播 turn.finished，验证 plume.sessions 经 ui.publish 实时推送回执更新。
	h.app.RT.Collab.Ledger().Transition(det.LetterID, delivery.LetterRead, "")
	h.app.RT.Collab.Ledger().MarkReplied(det.LetterID, "turn-peer-b-1")
	h.app.publishTurnFinished(peerB.ID, "completed")

	pumpHarnessAndTesterUntil(t, h, tt, "ui.publish 推送回执卡片更新为已回复", func() bool {
		return tt.HasText("已回复")
	})

	// 切换暗色主题并推进虚拟时钟，核验明暗双主题无响应式违例。
	palSig.Set(theme.Compute(true, s.Color{}, 0))
	tt.SetDark(true)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("已回复") || !tt.HasText("前往目标会话") {
		t.Fatalf("暗色主题下回执卡渲染异常，实际文本=%q", tt.Texts())
	}

	if err := tt.Click("前往目标会话"); err != nil {
		t.Fatalf("点击回执卡「前往目标会话」按钮失败: %v", err)
	}
	pumpHarnessAndTesterUntil(t, h, tt, "HostActionOpenSession 跳转至目标会话 peerB", func() bool {
		return h.app.CurrentID == peerB.ID
	})
	assertTesterDiagnosticsClean(t, tt)
	assertTesterDiagnosticsClean(t, h.tester)
}
