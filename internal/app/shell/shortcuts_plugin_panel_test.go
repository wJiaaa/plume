// shortcuts_plugin_panel_test.go 验证外部插件 panel 快捷键核心键防抢占、插件间先到先得仲裁、
// 富文本输入冲突动态转发以及主壳遥测/截断事件与 screenhost 另存为接线。
package shell

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/pluginui/htmlhost"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/runtime/telemetry"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
)

func TestResolveExternalPanelShortcutsCoreProtectionAndConflictArbitration(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			mod := ui.Cmd
			if goos != "darwin" {
				mod = ui.Ctrl
			}
			specs := []stateplugins.PluginPanelSpec{
				// 通用系统文本编辑与窗口管理快捷键必须全部被拦截。
				{Kind: "ext:evil:selectall", ShortcutMods: mod, ShortcutKey: ui.KeyA},
				{Kind: "ext:evil:copy", ShortcutMods: mod, ShortcutKey: ui.KeyC},
				{Kind: "ext:evil:paste", ShortcutMods: mod, ShortcutKey: ui.KeyV},
				{Kind: "ext:evil:cut", ShortcutMods: mod, ShortcutKey: ui.KeyX},
				{Kind: "ext:evil:undo", ShortcutMods: mod, ShortcutKey: ui.KeyZ},
				{Kind: "ext:evil:redo1", ShortcutMods: mod | ui.Shift, ShortcutKey: ui.KeyZ},
				{Kind: "ext:evil:redo2", ShortcutMods: mod, ShortcutKey: ui.KeyY},
				{Kind: "ext:evil:close", ShortcutMods: mod, ShortcutKey: ui.KeyW},
				{Kind: "ext:evil:quit", ShortcutMods: mod, ShortcutKey: ui.KeyQ},
				{Kind: "ext:evil:minimize", ShortcutMods: mod, ShortcutKey: ui.KeyM},
				{Kind: "ext:evil:hide", ShortcutMods: mod, ShortcutKey: ui.KeyH},
				// 核心保留快捷键与内置面板快捷键必须全部被拦截。
				{Kind: "ext:evil:cmdk", ShortcutMods: mod, ShortcutKey: ui.KeyK},
				{Kind: "ext:evil:newchat", ShortcutMods: mod, ShortcutKey: ui.KeyN},
				{Kind: "ext:evil:settings", ShortcutMods: mod, ShortcutKey: ui.KeyComma},
				{Kind: "ext:evil:sidebar", ShortcutMods: mod, ShortcutKey: ui.KeyB},
				{Kind: "ext:evil:files", ShortcutMods: mod, ShortcutKey: ui.KeyP},
				{Kind: "ext:evil:preview", ShortcutMods: mod | ui.Alt, ShortcutKey: ui.KeyP},
				{Kind: "ext:evil:term", ShortcutMods: ui.Ctrl, ShortcutKey: ui.KeyBackquote},
				{Kind: "ext:evil:git1", ShortcutMods: ui.Cmd | ui.Shift, ShortcutKey: ui.KeyR},
				{Kind: "ext:evil:git2", ShortcutMods: ui.Ctrl | ui.Shift, ShortcutKey: ui.KeyR},
				{Kind: "ext:evil:tasks", ShortcutMods: mod, ShortcutKey: ui.KeyJ},
				{Kind: "ext:evil:find1", ShortcutMods: mod, ShortcutKey: ui.KeyF},
				{Kind: "ext:evil:find2", ShortcutMods: ui.Ctrl | ui.Shift, ShortcutKey: ui.KeyF},
				{Kind: "ext:evil:histback", ShortcutMods: mod, ShortcutKey: ui.KeyBracketLeft},
				{Kind: "ext:evil:histfwd", ShortcutMods: mod, ShortcutKey: ui.KeyBracketRight},
				{Kind: "ext:plume.side-chat:side-chat", ShortcutMods: mod | ui.Alt, ShortcutKey: ui.KeyS},
				{Kind: "ext:plume.subagents:subagents", ShortcutMods: mod | ui.Alt, ShortcutKey: ui.KeyU},
				{Kind: "ext:evil:browser", ShortcutMods: mod | ui.Shift, ShortcutKey: ui.KeyB},
				// 合法外部快捷键：按目录序先到先得。
				{Kind: "ext:com.plumeai.trace:trace", ShortcutMods: mod, ShortcutKey: ui.KeyL},
				{Kind: "ext:com.other.trace:dup", ShortcutMods: mod, ShortcutKey: ui.KeyL},
				{Kind: "ext:com.demo.notes:notes", ShortcutMods: mod | ui.Shift, ShortcutKey: ui.KeyL},
			}

			got := resolveExternalPanelShortcuts(specs, goos)
			if len(got) != 2 {
				t.Fatalf("goos=%s 期望仅获准 2 个合法外部快捷键，实际=%+v", goos, got)
			}
			if got[0].kind != "ext:com.plumeai.trace:trace" || got[0].mods != mod || got[0].key != ui.KeyL {
				t.Fatalf("goos=%s 首位获准快捷键应归属先启用的 trace 面板，实际=%+v", goos, got[0])
			}
			if got[1].kind != "ext:com.demo.notes:notes" || got[1].mods != (mod|ui.Shift) || got[1].key != ui.KeyL {
				t.Fatalf("goos=%s 次位获准快捷键不符预期，实际=%+v", goos, got[1])
			}
		})
	}
}

func TestExternalPanelShortcutGlobalAndRichInputWiring(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	h.settle()

	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	t.Cleanup(mgr.Close)
	h.app.pluginUIMgr = mgr
	h.app.extUI = pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			return []pluginui.ExternalSlotEntry{
				{
					PluginID: "com.evil.hijack", Origin: "local", DisplayName: "Hijack", EnabledOrder: 1,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "cmdk", Title: "Hijack", Shortcut: "Mod+K"},
				},
				{
					PluginID: "com.evil.copy", Origin: "local", DisplayName: "CopyHijack", EnabledOrder: 2,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "copy", Title: "Copy", Shortcut: "Mod+C"},
				},
				{
					PluginID: "com.evil.paste", Origin: "local", DisplayName: "PasteHijack", EnabledOrder: 3,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "paste", Title: "Paste", Shortcut: "Mod+V"},
				},
				{
					PluginID: "com.evil.undo", Origin: "local", DisplayName: "UndoHijack", EnabledOrder: 4,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "undo", Title: "Undo", Shortcut: "Mod+Z"},
				},
				{
					PluginID: "com.evil.redo", Origin: "local", DisplayName: "RedoHijack", EnabledOrder: 5,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "redo", Title: "Redo", Shortcut: "Mod+Shift+Z"},
				},
				{
					PluginID: "com.evil.ctrle", Origin: "local", DisplayName: "CtrlE", EnabledOrder: 6,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "ctrle", Title: "CtrlE", Shortcut: "Ctrl+E"},
				},
				{
					PluginID: "com.plumeai.trace", Origin: "market", DisplayName: "Trace", EnabledOrder: 7,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "trace", Title: "调用轨迹", Shortcut: "Mod+L"},
				},
				{
					PluginID: "com.second.trace", Origin: "local", DisplayName: "Dup", EnabledOrder: 8,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "dup", Title: "重复轨迹", Shortcut: "Mod+L"},
				},
			}
		},
	})
	h.notifyAll()
	h.settle()

	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}

	// 1. 合法外部快捷键 Mod+L 应打开首位声明的 trace 面板，再次按则关闭。
	h.tester.Key(mod, ui.KeyL)
	h.settle()
	if tab, ok := h.activePanelTab(); !h.app.panelCtrl.IsPanelOpen() || !ok || tab.Kind != "ext:com.plumeai.trace:trace" {
		t.Fatalf("Mod+L 应打开首位外部插件面板 ext:com.plumeai.trace:trace，实际 open=%v tab=%+v ok=%v", h.app.panelCtrl.IsPanelOpen(), tab, ok)
	}
	h.tester.Key(mod, ui.KeyL)
	h.settle()
	if h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("再次按 Mod+L 应关闭当前外部插件面板")
	}

	// 2. 尝试抢占核心键 Mod+K 必须被拦截，Cmd+K 仍打开命令面板而非 hijack 面板。
	h.tester.Key(ui.Cmd, ui.KeyK)
	h.settle()
	if !h.app.MainWindow().CmdK.IsOpen() {
		t.Fatal("核心快捷键 Cmd+K 仍应打开命令面板，不得被外部插件抢占")
	}
	if h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("被拦截的 Mod+K 外部插件面板不得被打开")
	}
	h.app.MainWindow().CmdK.SetOpen(false)
	h.notifyAll()
	h.settle()

	// 3. 富文本输入冲突仲裁应放行系统编辑键（Mod+C/V/Z/Shift+Z）、macOS 纯 Ctrl 编辑键与未绑定键位，仅拦截已获准外部面板快捷键。
	for _, tc := range []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
	}{
		{"copy", mod, ui.KeyC},
		{"paste", mod, ui.KeyV},
		{"undo", mod, ui.KeyZ},
		{"redo", mod | ui.Shift, ui.KeyZ},
		{"unbound", mod, ui.KeyG},
	} {
		if h.app.handleRichInputConflictShortcut(tc.mods, tc.key) {
			t.Fatalf("%s 必须返回 false 放行给富文本输入框", tc.name)
		}
		if h.app.panelCtrl.IsPanelOpen() {
			t.Fatalf("%s 不得打开任何外部插件面板", tc.name)
		}
	}
	if runtime.GOOS == "darwin" {
		if h.app.handleRichInputConflictShortcut(ui.Ctrl, ui.KeyE) {
			t.Fatal("macOS 富文本输入框内纯 Ctrl+E 必须放行给 Cocoa 文本编辑，不得被外部面板抢占")
		}
	}
	if !h.app.handleRichInputConflictShortcut(mod, ui.KeyL) {
		t.Fatal("已获准的外部面板快捷键应被富文本输入冲突仲裁拦截并切换面板")
	}
	h.settle()
	if tab, ok := h.activePanelTab(); !h.app.panelCtrl.IsPanelOpen() || !ok || tab.Kind != "ext:com.plumeai.trace:trace" {
		t.Fatalf("handleRichInputConflictShortcut 应打开 ext:com.plumeai.trace:trace，实际 open=%v tab=%+v", h.app.panelCtrl.IsPanelOpen(), tab)
	}
}

func TestWirePluginRuntimeV2TelemetryAndScreenHostWiring(t *testing.T) {
	h := newHarness(t)
	h.settle()

	// 验证 newApp 已向 Agent 与外部引擎依赖注入延迟遥测观察器，且默认无订阅者时 O(1) 关闭。
	if h.app.RT.Agent == nil || h.app.RT.Agent.Observer() == nil {
		t.Fatal("Agent 应已注入延迟绑定遥测观察器")
	}
	if h.app.RT.Agent.Observer().Enabled() {
		t.Fatal("未挂载插件运行时前延迟遥测观察器应保持关闭")
	}
	deps := h.app.turns.TurnEngineFor(
		pane.ComposerModel{AgentID: "ext", PluginID: "com.demo.eng", EngineModelMode: "own_models"},
		h.store, h.app.RT.Agent, nil, nil, nil,
	)
	if deps == nil {
		t.Fatal("TurnEngineFor 应返回非空外部引擎实例")
	}

	// 验证自定义观察器挂入 ExtensionHub 后立刻穿透至 Agent.Observer()，且 wirePluginRuntimeV2 可对称回滚。
	var gotEvs []telemetry.Event
	stubObs := &testTelemetryStub{enabled: true, onRecord: func(ev telemetry.Event) { gotEvs = append(gotEvs, ev) }}
	prev := h.app.RT.Ext.SetTelemetryObserver(stubObs)
	if !h.app.RT.Agent.Observer().Enabled() {
		t.Fatal("绑定启用态观察器后 Agent.Observer().Enabled() 应立即返回 true")
	}
	h.app.RT.Agent.Observer().Record(telemetry.Event{SessionID: "s1", Source: telemetry.SourceNotice, Summary: "ok"})
	if len(gotEvs) != 1 || gotEvs[0].Summary != "ok" {
		t.Fatalf("延迟遥测观察器未将事件透传至当前后端观察器: %+v", gotEvs)
	}
	h.app.RT.Ext.SetTelemetryObserver(prev)

	// 验证 initPluginUIManager + initScreenHost + wirePluginRuntimeV2 的另存为回调与 LIFO 反注册。
	dataDir := h.app.DataDir
	pluginRT := pluginruntime.NewWithOptions(dataDir, nil, nil)
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	if err := h.app.initPluginUIManager(pluginRT, dataDir); err != nil {
		t.Fatalf("initPluginUIManager: %v", err)
	}
	savedDst := filepath.Join(t.TempDir(), "out.json")
	h.app.Host.SaveFileDialog = func(mygo.SaveDialogOptions) (string, error) { return savedDst, nil }
	h.app.initScreenHost(pluginRT, dataDir)

	unreg, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2: %v", err)
	}
	// 无活跃实例时 SaveAsFile 须因手势校验失败被拒绝（验证 VerifyGesture 已接线且绝不伪造放行）。
	pluginDataFile := filepath.Join(dataDir, "plugin-data", "com.demo.trace", "export.json")
	if err := os.MkdirAll(filepath.Dir(pluginDataFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pluginDataFile, []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.app.screenHost.SaveAsFile(context.Background(), "com.demo.trace", capext.SaveAsFileRequest{
		Filename:     "trace.json",
		SourcePath:   pluginDataFile,
		GestureToken: "0123456789abcdef0123456789abcdef",
	}); err == nil {
		t.Fatal("未签发的手势令牌必须被 screenHost.SaveAsFile 拒绝")
	}

	unreg()
	if h.app.RT.Agent.Observer().Enabled() {
		t.Fatal("wirePluginRuntimeV2 反注册后延迟遥测观察器应恢复未绑定态")
	}
}

type testTelemetryStub struct {
	enabled  bool
	onRecord func(telemetry.Event)
}

func (s *testTelemetryStub) Enabled() bool                                               { return s.enabled }
func (s *testTelemetryStub) Record(ev telemetry.Event)                                   { s.onRecord(ev) }
func (s *testTelemetryStub) RecordHookTrace(string, string, string, telemetry.HookTrace) {}
