// wire_test.go 验证 newApp 装配的控制器、全部垂直业务域 Host、OverlayBuilders 与 turnhost.Host 零空函数槽。
package shell

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	turnengine "plume/internal/plugin/engine"
	"plume/internal/plugin/runtime/extproviders"
)

func hasOptionalWireTag(sf reflect.StructField) bool {
	return slices.Contains(strings.Split(sf.Tag.Get("wire"), ","), "optional")
}

func structHasWireableFields(t reflect.Type, visiting map[reflect.Type]bool) bool {
	if t.Kind() != reflect.Struct || visiting[t] {
		return false
	}
	visiting[t] = true
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		ft := sf.Type
		switch ft.Kind() {
		case reflect.Func, reflect.Interface:
			return true
		case reflect.Struct:
			if structHasWireableFields(ft, visiting) {
				return true
			}
		case reflect.Ptr:
			if ft.Elem().Kind() == reflect.Struct && structHasWireableFields(ft.Elem(), visiting) {
				return true
			}
		}
	}
	return false
}

func collectUnwiredHostFields(label string, v reflect.Value, seen map[uintptr]bool) (int, []string) {
	typ := v.Type()
	checked := 0
	var errs []string
	for i := 0; i < v.NumField(); i++ {
		sf := typ.Field(i)
		if !sf.IsExported() {
			continue
		}
		optional := hasOptionalWireTag(sf)
		f := v.Field(i)
		fieldName := sf.Name
		switch f.Kind() {
		case reflect.Func:
			checked++
			if f.IsNil() && !optional {
				errs = append(errs, fmt.Sprintf("%s.%s 未在 wireHosts() 中绑定", label, fieldName))
			}
		case reflect.Interface:
			checked++
			if f.IsNil() {
				if !optional {
					errs = append(errs, fmt.Sprintf("%s.%s 接口为 nil（未在 wireHosts() 中装配）", label, fieldName))
				}
				continue
			}
			elem := f.Elem()
			switch elem.Kind() {
			case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
				if elem.IsNil() {
					errs = append(errs, fmt.Sprintf("%s.%s 接口持有 typed nil (%s)", label, fieldName, elem.Type()))
				}
			}
		case reflect.Struct:
			if !sf.Anonymous && !structHasWireableFields(f.Type(), map[reflect.Type]bool{}) {
				continue
			}
			checked++
			subChecked, subErrs := collectUnwiredHostFields(label+"."+fieldName, f, seen)
			if subChecked == 0 {
				errs = append(errs, fmt.Sprintf("未检测到任何 %s.%s 函数、接口或嵌套 Host 字段", label, fieldName))
			}
			errs = append(errs, subErrs...)
		case reflect.Ptr:
			if f.Type().Elem().Kind() != reflect.Struct {
				continue
			}
			checked++
			if f.IsNil() {
				if !optional {
					errs = append(errs, fmt.Sprintf("%s.%s 嵌套 Host 指针为 nil（未在 wireHosts() 中装配）", label, fieldName))
				}
				continue
			}
			elemType := f.Type().Elem()
			hasExported := false
			for j := 0; j < elemType.NumField(); j++ {
				if elemType.Field(j).IsExported() {
					hasExported = true
					break
				}
			}
			if !hasExported {
				continue
			}
			ptr := f.Pointer()
			if !seen[ptr] {
				seen[ptr] = true
				subChecked, subErrs := collectUnwiredHostFields(label+"."+fieldName, f.Elem(), seen)
				if subChecked == 0 {
					errs = append(errs, fmt.Sprintf("未检测到任何 %s.%s 函数、接口或嵌套 Host 字段", label, fieldName))
				}
				errs = append(errs, subErrs...)
			}
		}
	}
	return checked, errs
}

func assertAllHostFieldsWired(t *testing.T, label string, v reflect.Value, seen map[uintptr]bool) {
	t.Helper()
	checked, errs := collectUnwiredHostFields(label, v, seen)
	if checked == 0 {
		t.Fatalf("未检测到任何 %s 函数、接口或嵌套 Host 字段", label)
	}
	for _, msg := range errs {
		t.Error(msg)
	}
}

func assertAllFuncFieldsWired(t *testing.T, label string, v reflect.Value) {
	t.Helper()
	assertAllHostFieldsWired(t, label, v, map[uintptr]bool{})
}

// TestWiringCompleteOnNewApp 断言 newApp 返回后控制器、全部 34 个域/桥接 Host（含插件槽位）、OverlayBuilders、turnhost.Host、控制器 Deps 与 state.App.Host 桥接槽均已装配。
func TestWiringCompleteOnNewApp(t *testing.T) {
	a := newApp(t.TempDir(), nil, prefs.DefaultPreferences(), nil)
	t.Cleanup(a.close)

	if a.sessions == nil || a.turns == nil || a.stage == nil || a.nativeWeb == nil || a.nativeWeb.PanelCtrl() == nil || a.nativeWeb.Tools() == nil || a.nativeCollab == nil {
		t.Fatalf("期望 newApp 初始化 sessions/turns/stage/nativeWeb/nativeCollab 控制器：sessions=%v turns=%v stage=%v nativeWeb=%v webPanelCtrl=%v webTools=%v nativeCollab=%v",
			a.sessions != nil, a.turns != nil, a.stage != nil, a.nativeWeb != nil, a.nativeWeb.PanelCtrl() != nil, a.nativeWeb.Tools() != nil, a.nativeCollab != nil)
	}
	if a.sessions.Worktree == nil || a.turns.Worktree != a.sessions.Worktree {
		t.Fatalf("期望 sessions/turns 共享同一非空 Worktree 协调器实例：sessions=%p turns=%p", a.sessions.Worktree, a.turns.Worktree)
	}
	assertAllFuncFieldsWired(t, "overlays.OverlayBuilders", reflect.ValueOf(a.overlayBuilders))
	assertAllFuncFieldsWired(t, "settings.providers.Host", reflect.ValueOf(a.settings.providers))
	assertAllFuncFieldsWired(t, "settings.models.Host", reflect.ValueOf(a.settings.models))
	assertAllFuncFieldsWired(t, "settings.appearance.Host", reflect.ValueOf(a.settings.appearance))
	assertAllFuncFieldsWired(t, "settings.storage.Host", reflect.ValueOf(a.settings.storage))
	assertAllFuncFieldsWired(t, "settings.dialog.Host", reflect.ValueOf(a.settings.dialog))
	assertAllFuncFieldsWired(t, "panel.browser.Host", reflect.ValueOf(a.panels.browser))
	assertAllFuncFieldsWired(t, "panel.webpreview.Host", reflect.ValueOf(a.panels.webpreview))
	assertAllFuncFieldsWired(t, "panel.sidechat.Host", reflect.ValueOf(a.panels.sidechat))
	assertAllFuncFieldsWired(t, "panel.subagents.Host", reflect.ValueOf(a.panels.subagents))
	assertAllFuncFieldsWired(t, "panel.files.Host", reflect.ValueOf(a.panels.files))
	assertAllFuncFieldsWired(t, "panel.preview.Host", reflect.ValueOf(a.panels.preview))
	assertAllFuncFieldsWired(t, "panel.git.Host", reflect.ValueOf(a.panels.git))
	assertAllFuncFieldsWired(t, "panel.plan.Host", reflect.ValueOf(a.panels.plan))
	assertAllFuncFieldsWired(t, "panel.terminal.Host", reflect.ValueOf(a.panels.terminal))
	assertAllFuncFieldsWired(t, "appearancehost.Host", reflect.ValueOf(a.appearanceHost))
	assertAllFuncFieldsWired(t, "panel.frame.Host", reflect.ValueOf(a.panels.frame))
	assertAllFuncFieldsWired(t, "sidebar.sessions.Host", reflect.ValueOf(a.sidebar.sessions))
	assertAllFuncFieldsWired(t, "sidebar.projects.Host", reflect.ValueOf(a.sidebar.projects))
	assertAllFuncFieldsWired(t, "sidebar.rail.Host", reflect.ValueOf(a.sidebar.rail))
	assertAllFuncFieldsWired(t, "desktop.annotate.Host", reflect.ValueOf(a.desktop.annotate))
	assertAllFuncFieldsWired(t, "desktop.onboarding.Host", reflect.ValueOf(a.desktop.onboarding))
	assertAllFuncFieldsWired(t, "desktop.updater.Host", reflect.ValueOf(a.desktop.updater))
	assertAllFuncFieldsWired(t, "desktop.bridge.Host", reflect.ValueOf(a.desktop.bridge))
	assertAllFuncFieldsWired(t, "desktop.overlays.Host", reflect.ValueOf(a.desktop.overlays))
	assertAllFuncFieldsWired(t, "desktop.stage.Host", reflect.ValueOf(a.desktop.stage))
	assertAllFuncFieldsWired(t, "desktop.windows.Host", reflect.ValueOf(a.desktop.windows))
	assertAllFuncFieldsWired(t, "chat.filelink.Host", reflect.ValueOf(a.chat.filelink))
	assertAllFuncFieldsWired(t, "chat.modelmenu.Host", reflect.ValueOf(a.chat.modelmenu))
	assertAllFuncFieldsWired(t, "chat.markdown.Host", reflect.ValueOf(a.chat.markdown))
	assertAllFuncFieldsWired(t, "chat.cards.Host", reflect.ValueOf(a.chat.cards))
	assertAllFuncFieldsWired(t, "chat.tools.Host", reflect.ValueOf(a.chat.tools))
	assertAllFuncFieldsWired(t, "chat.running.Host", reflect.ValueOf(a.chat.running))
	assertAllFuncFieldsWired(t, "chat.composer.Host", reflect.ValueOf(a.chat.composer))
	assertAllFuncFieldsWired(t, "chat.transcript.Host", reflect.ValueOf(a.chat.transcript))
	assertAllFuncFieldsWired(t, "turnhost.Host", reflect.ValueOf(a.turnHost))
	assertAllFuncFieldsWired(t, "sessionctl.Deps", reflect.ValueOf(a.sessions.Deps))
	assertAllFuncFieldsWired(t, "turnctl.Deps", reflect.ValueOf(a.turns.Deps))

	if a.settings.providers.ExternalEngines != nil {
		t.Fatal("静态 wireHosts() 在插件运行时绑定前不应预填 ExternalEngines 假占位")
	}
	if a.sessions.OnSessionLoaded != nil || a.turns.WakeCollabSession != nil || a.turns.EngineRunner != nil {
		t.Fatalf("动态生命周期钩子不应在静态 wireHosts() 期间预填：onLoaded=%v wakeCollab=%v engine=%v",
			a.sessions.OnSessionLoaded != nil, a.turns.WakeCollabSession != nil, a.turns.EngineRunner != nil)
	}

	if a.Host.ReadClipboardImage == nil || a.Host.ReadClipboardFiles == nil ||
		a.Host.WriteClipboardText == nil || a.Host.WriteClipboardImage == nil {
		t.Fatalf("newApp 必须装配全部剪贴板宿主桥接：readImg=%v readFiles=%v writeText=%v writeImg=%v",
			a.Host.ReadClipboardImage != nil, a.Host.ReadClipboardFiles != nil,
			a.Host.WriteClipboardText != nil, a.Host.WriteClipboardImage != nil)
	}
	if a.Host.NotifyPopoutWindows == nil || a.Host.PushPanelWindowToast == nil ||
		a.Host.IsPanelAddMenuOpen == nil || a.Host.ClosePanelAddMenu == nil ||
		a.Host.IsPluginFooterPopoverOpen == nil || a.Host.ClosePluginFooterPopover == nil ||
		a.Host.HasActiveTerminals == nil || a.Host.OnSessionChanged == nil {
		t.Fatalf("newApp 必须装配全部 state.App.Host 窗口宿主桥接：notifyPopout=%v panelToast=%v isAddMenu=%v closeAddMenu=%v isFooterPop=%v closeFooterPop=%v activeTerm=%v onSessChanged=%v",
			a.Host.NotifyPopoutWindows != nil, a.Host.PushPanelWindowToast != nil,
			a.Host.IsPanelAddMenuOpen != nil, a.Host.ClosePanelAddMenu != nil,
			a.Host.IsPluginFooterPopoverOpen != nil, a.Host.ClosePluginFooterPopover != nil,
			a.Host.HasActiveTerminals != nil, a.Host.OnSessionChanged != nil)
	}
}

// TestNewAppPreservesExternalEnginePrefBeforePluginBind 断言 newApp 在 pluginRT 未绑定前保留 ExternalEngines == nil，
// 从而使冷启动期间 RebuildModels 将外部引擎模型视为 pending，不会误覆写用户持久化的外部引擎偏好。
func TestNewAppPreservesExternalEnginePrefBeforePluginBind(t *testing.T) {
	p := prefs.DefaultPreferences()
	p.Model = "codex/gpt-5.4"
	a := newApp(t.TempDir(), nil, p, nil)
	t.Cleanup(a.close)

	a.Providers = []llm.ProviderConfig{{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://api.openai.com/v1",
		APIKey:  "sk-test",
		HasKey:  true,
		Enabled: true,
		Models:  []llm.ProviderModel{{ModelID: "gpt-4o", Name: "GPT-4o", ContextWindow: 128000}},
	}}

	if a.settings.providers.ExternalEngines != nil {
		t.Fatal("pluginRT 尚未绑定前 ExternalEngines 必须为 nil")
	}
	setproviders.RebuildModels(&a.App, &a.settings.providers)
	if got := a.Prefs.Model(); got != "codex/gpt-5.4" {
		t.Fatalf("pluginRT 绑定前 RebuildModels 不得覆写外部引擎模型偏好，got=%q want=%q", got, "codex/gpt-5.4")
	}
}

// TestWireSettingsHostsPreservesRuntimeState 断言重复执行 wireSettingsHosts() 时四个设置域 Host 的长生命周期运行态指针均被原样保留。
func TestWireSettingsHostsPreservesRuntimeState(t *testing.T) {
	a := newApp(t.TempDir(), nil, prefs.DefaultPreferences(), nil)
	t.Cleanup(a.close)

	modelsBefore := a.settings.providers.ModelsState()
	storeBefore := a.settings.providers.EnsureStore(a.DataDir)
	fontsBefore := a.settings.appearance.FontsState()
	appUIBefore := a.settings.appearance.UIState()
	storBefore := a.settings.storage.State()
	dlgUIBefore := a.settings.dialog.UIState()
	scriptsBefore := a.settings.dialog.ScriptsState()

	modelsBefore.SetSelectedID("prov-keep")
	appUIBefore.SetColorPickerKey("set-color-accent")
	storBefore.SetArchivedClearConfirm(true)
	dlgUIBefore.SettingsCommandsActive = true

	a.wireSettingsHosts()

	if a.settings.providers.ModelsState() != modelsBefore || a.settings.providers.EnsureStore(a.DataDir) != storeBefore {
		t.Fatal("wireSettingsHosts 重接线丢失了 providers 域的 models/providerStore 运行态指针")
	}
	if a.settings.appearance.FontsState() != fontsBefore || a.settings.appearance.UIState() != appUIBefore {
		t.Fatal("wireSettingsHosts 重接线丢失了 appearance 域的 fonts/ui 运行态指针")
	}
	if a.settings.storage.State() != storBefore {
		t.Fatal("wireSettingsHosts 重接线丢失了 storage 域的 ui 运行态指针")
	}
	if a.settings.dialog.UIState() != dlgUIBefore || a.settings.dialog.ScriptsState() != scriptsBefore {
		t.Fatal("wireSettingsHosts 重接线丢失了 dialog 域的 ui/scripts 运行态指针")
	}
	if a.settings.providers.ModelsState().SelectedID != "prov-keep" ||
		a.settings.appearance.UIState().PeekColorPickerKey() != "set-color-accent" ||
		!a.settings.storage.WatchArchivedClearConfirm() ||
		!a.settings.dialog.UIState().SettingsCommandsActive {
		t.Fatal("wireSettingsHosts 重接线未完整保留设置域既有状态值")
	}
}

func TestNewAppRespectsSplitViewDisabledPref(t *testing.T) {
	pref := prefs.DefaultPreferences()
	pref.SetSplitViewEnabled(false)
	pref.SetPluginEnabled("plume.worktree", false)

	a := newApp(t.TempDir(), nil, pref, nil)
	t.Cleanup(a.close)

	if a.Prefs.IsSplitViewEnabled() {
		t.Fatal("newApp 应保留内建分屏关闭偏好")
	}
	if a.Prefs.PluginEnabled("plume.worktree", true) {
		t.Fatal("关闭内建分屏不应破坏其他插件偏好")
	}
	if a.Host.ExtraSessionVisible != nil {
		t.Fatal("分屏为关闭态时不应挂载分屏额外可见性钩子")
	}
}

func TestControllerDynamicHooksMountAndUnmountPreservingDeps(t *testing.T) {
	a := newApp(t.TempDir(), nil, prefs.DefaultPreferences(), nil)
	t.Cleanup(a.close)

	origWorktree := a.sessions.Worktree
	unwire := a.wireCollabHub()
	if a.turns.WakeCollabSession == nil {
		t.Fatal("wireCollabHub 应挂载动态钩子 turns.WakeCollabSession")
	}
	unwire()
	if a.turns.WakeCollabSession != nil || a.sessions.OnSessionLoaded != nil {
		t.Fatalf("wireCollabHub 清理函数应对称卸载动态钩子：wake=%v loaded=%v",
			a.turns.WakeCollabSession != nil, a.sessions.OnSessionLoaded != nil)
	}
	if a.sessions.Worktree != origWorktree || a.turns.Worktree != origWorktree {
		t.Fatalf("动态钩子挂卸不应影响构造期 Worktree 实例：orig=%p sessions=%p turns=%p",
			origWorktree, a.sessions.Worktree, a.turns.Worktree)
	}
}

type fakePluginEngineBackend struct {
	lastPluginID     string
	lastInput        pluginapi.EngineTurnRequest
	clearedIDs       []string
	clearedPluginIDs []string
	deletedMCPIDs    []string
	boundMCP         bool
	unboundMCP       bool
	emitEvents       []pluginapi.EngineTurnEvent
	turnRes          *pluginapi.EngineTurnResult
}

func (f *fakePluginEngineBackend) ResolveEngineProvider(agentID string) (string, string, bool) {
	return "plug." + agentID, "eng." + agentID, true
}
func (f *fakePluginEngineBackend) BindTurnToolContext(string, string, string, uint64, *agent.ToolContext) {
}
func (f *fakePluginEngineBackend) UnbindTurnToolContext(string) {}
func (f *fakePluginEngineBackend) RunEngineTurn(_ context.Context, pid string, in pluginapi.EngineTurnRequest, onEv func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
	f.lastPluginID = pid
	f.lastInput = in
	for _, ev := range f.emitEvents {
		if onEv != nil {
			onEv(ev)
		}
	}
	if f.turnRes != nil {
		return *f.turnRes, nil
	}
	return pluginapi.EngineTurnResult{StopReason: "done", Text: "forwarded"}, nil
}
func (f *fakePluginEngineBackend) SteerEngineTurn(context.Context, string, pluginapi.EngineTurnSteerRequest) (bool, string, error) {
	return true, "ok", nil
}
func (f *fakePluginEngineBackend) CancelEngineTurn(string, string, string, string) error { return nil }
func (f *fakePluginEngineBackend) BindTurnMCPBridge(string, string, string, uint64, bool, bool, bool, []string, *agent.ToolContext) (pluginapi.EngineMCPServer, bool, error) {
	f.boundMCP = true
	return pluginapi.EngineMCPServer{Name: "host", URL: "http://127.0.0.1:1234/mcp"}, true, nil
}
func (f *fakePluginEngineBackend) UnbindTurnMCPBridge(string, string) { f.unboundMCP = true }
func (f *fakePluginEngineBackend) DeleteSessionMCPBridge(sid string) {
	f.deletedMCPIDs = append(f.deletedMCPIDs, sid)
}
func (f *fakePluginEngineBackend) ClearPluginSessionStore(_ context.Context, sid string) error {
	f.clearedIDs = append(f.clearedIDs, sid)
	return nil
}
func (f *fakePluginEngineBackend) ClearPluginSessionStoreForPlugin(_ context.Context, pid, sid string) error {
	f.clearedPluginIDs = append(f.clearedPluginIDs, pid+":"+sid)
	return nil
}
func (f *fakePluginEngineBackend) InstanceGen(string) uint64                  { return 7 }
func (f *fakePluginEngineBackend) AgentRegistry() *extproviders.AgentRegistry { return nil }

func TestPluginEngineRunnerAndSlashCommandsWiring(t *testing.T) {
	backend := &fakePluginEngineBackend{
		emitEvents: []pluginapi.EngineTurnEvent{
			{
				Kind: "tool_done", ToolCallID: "c1", ToolName: "edit", ToolOutput: "ok",
				DiffPath: "a.go", DiffOld: "old", DiffNew: "new",
				PreImageState: pluginapi.EngineFilePreImagePresent,
			},
			{Kind: "context_estimate", UsedTokens: 1024, WindowTokens: 1048576},
		},
	}
	var runner turnengine.Runner = turnengine.NewRuntimeRunnerFromBackend(backend)
	resetter, ok := runner.(turnengine.SessionResetter)
	if !ok {
		t.Fatal("pluginEngineRunner 必须实现 turnengine.SessionResetter")
	}
	mcpBridge, ok := runner.(turnengine.MCPBridge)
	if !ok {
		t.Fatal("pluginEngineRunner 必须实现 turnengine.MCPBridge")
	}

	var gotEvents []pluginapi.EngineTurnEvent
	res, err := runner.RunEngineTurn(context.Background(), "demo.plug", pluginapi.EngineTurnRequest{
		TurnID: "t1", SessionID: "s1", EngineID: "e1", ModelID: "m1",
		Text: "/compact", Action: "compact", ResetSession: true, SystemPromptAppend: "sys", Briefing: "brief",
		Attachments: []pluginapi.MediaRef{{URI: "/tmp/a.png", MediaURI: "media://s1/a.png"}},
		MCPServers:  []pluginapi.EngineMCPServer{{Name: "host", URL: "http://127.0.0.1:9999"}},
	}, func(ev pluginapi.EngineTurnEvent) {
		gotEvents = append(gotEvents, ev)
	})
	if err != nil || res.Text != "forwarded" {
		t.Fatalf("RunEngineTurn 转发失败: res=%+v err=%v", res, err)
	}
	if backend.lastPluginID != "demo.plug" || backend.lastInput.Action != "compact" || !backend.lastInput.ResetSession {
		t.Fatalf("Action 或 ResetSession 未正确透传: pid=%q in=%+v", backend.lastPluginID, backend.lastInput)
	}
	if backend.lastInput.SystemPromptAppend != "sys" || backend.lastInput.Briefing != "brief" || len(backend.lastInput.Attachments) != 1 || len(backend.lastInput.MCPServers) != 1 {
		t.Fatalf("侧边会话扩展上下文未保留: in=%+v", backend.lastInput)
	}
	if len(gotEvents) != 2 || gotEvents[0].DiffPath != "a.go" || gotEvents[0].PreImageState != pluginapi.EngineFilePreImagePresent || gotEvents[1].WindowTokens != 1048576 {
		t.Fatalf("事件回调未完整透传 Diff、PreImageState 与 WindowTokens: %+v", gotEvents)
	}

	if err := resetter.ClearPluginSessionStore(context.Background(), "s1"); err != nil {
		t.Fatalf("ClearPluginSessionStore 失败: %v", err)
	}
	if len(backend.clearedIDs) != 1 || backend.clearedIDs[0] != "s1" {
		t.Fatalf("ClearPluginSessionStore 未转发 sessionID: %v", backend.clearedIDs)
	}
	if srv, ok, err := mcpBridge.BindTurnMCPBridge("s1", "t1", "demo.plug", 7, true, false, false, nil, nil); err != nil || !ok || srv.URL == "" {
		t.Fatalf("BindTurnMCPBridge 转发异常: srv=%+v ok=%v err=%v", srv, ok, err)
	}
	mcpBridge.UnbindTurnMCPBridge("s1", "t1")
	if !backend.boundMCP || !backend.unboundMCP {
		t.Fatalf("MCP Bridge 绑定/解绑未转发: bound=%v unbound=%v", backend.boundMCP, backend.unboundMCP)
	}

	a := newApp(t.TempDir(), nil, prefs.DefaultPreferences(), nil)
	t.Cleanup(a.close)
	if a.chat.composer.EngineSlashCommands == nil {
		t.Fatal("composer.Host.EngineSlashCommands 未装配")
	}
	if got := a.chat.composer.EngineSlashCommands("prov", "/ws"); len(got) != 0 {
		t.Fatalf("无 pluginRT 时 EngineSlashCommands 应返回空切片，got=%+v", got)
	}
	mapped := actions.MapEngineSlashCommands([]pluginapi.EngineSlashCommand{
		{EngineID: "e1", Name: "review", Description: "Code review", ArgumentHint: "<path>"},
	})
	if len(mapped) != 1 || mapped[0].Name != "review" || mapped[0].Description != "Code review" || mapped[0].ArgumentHint != "<path>" {
		t.Fatalf("mapEngineSlashCommands 字段映射异常: %+v", mapped)
	}
}

func TestRunOneshotTextAndPricingHostWiring(t *testing.T) {
	a := newApp(t.TempDir(), nil, prefs.DefaultPreferences(), nil)
	t.Cleanup(a.close)

	backend := &fakePluginEngineBackend{
		turnRes: &pluginapi.EngineTurnResult{
			StopReason:      "done",
			Text:            "feat(shell): wire oneshot",
			InputTokens:     120,
			OutputTokens:    45,
			CacheReadTokens: 10,
		},
	}
	a.turns.EngineRunner = turnengine.NewRuntimeRunnerFromBackend(backend)

	extModel := pane.ComposerModel{
		Id:              "ext-agent/m1",
		AgentID:         "ext-agent",
		PluginID:        "com.example.ext",
		ProviderID:      "ext-agent",
		ModelID:         "m1",
		EngineModelMode: pluginapi.EngineModelModeOwnModels,
		EngineCaps:      pluginapi.EngineCapabilities{OneshotText: true},
	}

	out, usage, err := a.panels.git.RunOneshotText(context.Background(), extModel, "sess-git", "/repo", "git-sys", "git-diff")
	if err != nil || out != "feat(shell): wire oneshot" {
		t.Fatalf("panelgit.Host.RunOneshotText 失败: out=%q err=%v", out, err)
	}
	if usage.InputTokens != 120 || usage.OutputTokens != 45 || usage.CacheReadTokens != 10 {
		t.Fatalf("panelgit.Host.RunOneshotText 未透传真实用量: %+v", usage)
	}
	if backend.lastInput.Action != "oneshot" || !backend.lastInput.ReadOnly ||
		backend.lastInput.SystemPromptAppend != "git-sys" || backend.lastInput.Text != "git-diff" || backend.lastInput.CWD != "/repo" {
		t.Fatalf("panelgit oneshot 请求参数未完整透传: %+v", backend.lastInput)
	}

	out, usage, err = a.turnHost.RunOneshotText(context.Background(), extModel, "sess-mem", "/ws", "mem-sys", "mem-transcript")
	if err != nil || out != "feat(shell): wire oneshot" || usage.InputTokens != 120 {
		t.Fatalf("turnhost.Host.RunOneshotText 失败: out=%q usage=%+v err=%v", out, usage, err)
	}
	if backend.lastInput.Action != "oneshot" || !backend.lastInput.ReadOnly ||
		backend.lastInput.SystemPromptAppend != "mem-sys" || backend.lastInput.Text != "mem-transcript" || backend.lastInput.CWD != "/ws" {
		t.Fatalf("turnhost oneshot 请求参数未完整透传: %+v", backend.lastInput)
	}

	a.Providers = []llm.ProviderConfig{{
		ID:      "demo",
		Name:    "Demo",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://api.example.com/v1",
		Enabled: true,
		Models: []llm.ProviderModel{{
			ModelID: "demo-1",
			Pricing: &llm.ModelPricing{Input: 3, Output: 15, Source: llm.PricingSourceManual},
		}},
	}}
	directModel := pane.ComposerModel{Id: "demo/demo-1", ProviderID: "demo", ModelID: "demo-1"}
	gotTurnPricing := a.turnHost.ResolveComposerModelPricing(directModel)
	gotGitPricing := a.panels.git.ResolveComposerModelPricing(directModel)
	if gotTurnPricing == nil || gotGitPricing == nil || gotTurnPricing.Input != 3 || gotTurnPricing.Output != 15 || gotGitPricing.Output != 15 {
		t.Fatalf("ResolveComposerModelPricing 接线异常: turn=%+v git=%+v", gotTurnPricing, gotGitPricing)
	}
}

// TestAssertAllHostFieldsWiredRejectsNilAndTypedNilInterface 断言反射装配校验拦截 nil 与 typed nil 接口字段。
func TestAssertAllHostFieldsWiredRejectsNilAndTypedNilInterface(t *testing.T) {
	type sampleSyncer interface{ sync() }
	type sampleRefresher interface{ refresh() }
	type sampleHost struct {
		Syncer    sampleSyncer
		Refresher sampleRefresher
		Callback  func()
	}

	var nilSyncer *stubWiredSyncer
	var nilRefresher *stubWiredRefresher
	checked, errs := collectUnwiredHostFields("sampleHost", reflect.ValueOf(sampleHost{
		Syncer:    nil,
		Refresher: nilRefresher,
		Callback:  func() {},
	}), map[uintptr]bool{})
	if checked != 3 {
		t.Fatalf("期望检测 3 个字段，实际 %d", checked)
	}
	if len(errs) != 2 {
		t.Fatalf("期望拦截 nil 与 typed nil 2 处错误，实际 %d: %v", len(errs), errs)
	}
	if !strings.Contains(errs[0], "sampleHost.Syncer") || !strings.Contains(errs[0], "nil") {
		t.Fatalf("期望首条错误指向 Syncer nil，实际: %s", errs[0])
	}
	if !strings.Contains(errs[1], "sampleHost.Refresher") || !strings.Contains(errs[1], "typed nil") {
		t.Fatalf("期望次条错误指向 Refresher typed nil，实际: %s", errs[1])
	}

	checked, errs = collectUnwiredHostFields("sampleHost", reflect.ValueOf(sampleHost{
		Syncer:    nilSyncer,
		Refresher: &stubWiredRefresher{},
		Callback:  func() {},
	}), map[uintptr]bool{})
	if checked != 3 || len(errs) != 1 || !strings.Contains(errs[0], "typed nil") {
		t.Fatalf("期望拦截 Syncer typed nil 且放行有效 Refresher，实际 checked=%d errs=%v", checked, errs)
	}
}

type stubWiredSyncer struct{}

func (*stubWiredSyncer) sync() {}

type stubWiredRefresher struct{}

func (*stubWiredRefresher) refresh() {}

// TestAssertAllHostFieldsWiredOptionalTagAndNamedSubHost 断言 wire:"optional" 放行合法 nil、拦截 typed nil，且递归校验具名子 Host 结构体字段。
func TestAssertAllHostFieldsWiredOptionalTagAndNamedSubHost(t *testing.T) {
	type sampleSyncer interface{ sync() }
	type namedSubHost struct {
		Required func()
		Lazy     func() `wire:"optional"`
	}
	type optionalPtrTarget struct {
		Required func()
	}
	type sampleHost struct {
		OptFn      func()             `wire:"optional"`
		OptIface   sampleSyncer       `wire:"optional"`
		OptPtr     *optionalPtrTarget `wire:"optional"`
		Sub        namedSubHost
		PlainValue struct{ Count int }
	}

	// 1. 可选字段 nil 且具名子 Host 必填项齐全时放行（纯数据结构体不误报）。
	checked, errs := collectUnwiredHostFields("sampleHost", reflect.ValueOf(sampleHost{
		Sub: namedSubHost{Required: func() {}},
	}), map[uintptr]bool{})
	if checked != 4 || len(errs) != 0 {
		t.Fatalf("期望放行合法 optional 字段与完整具名子 Host，实际 checked=%d errs=%v", checked, errs)
	}

	// 2. 具名子 Host 漏绑必填回调、可选接口持 typed nil、可选指针非空但内部漏绑均须报错。
	var typedNil *stubWiredSyncer
	_, errs = collectUnwiredHostFields("sampleHost", reflect.ValueOf(sampleHost{
		OptIface: typedNil,
		OptPtr:   &optionalPtrTarget{},
		Sub:      namedSubHost{},
	}), map[uintptr]bool{})
	if len(errs) != 3 {
		t.Fatalf("期望拦截 3 处错误（typed nil / 非空可选指针内部漏绑 / 具名子 Host 必填漏绑），实际 %d: %v", len(errs), errs)
	}
}
