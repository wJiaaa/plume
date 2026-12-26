// commands_test.go 验证 Commands 的目录失效丢弃过期命令/提及回填、
// autoSubmit 直发与目标切换降级写草稿、跨插件开页隔离与 CmdK/引擎命令投影。
package actions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
)

func waitUntil(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时: %s", desc)
}

func TestCommandsInvalidateDropsStaleAsyncCommandFetch(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, _ := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	firstDone := make(chan struct{})

	slowManifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.cmd-slow",
		DisplayName:     "Cmd Slow",
		Version:         "1.0.0",
		API:             pluginapi.V2_13Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Commands: []pluginapi.CommandDecl{
			{Name: "seed-slow", Prefix: "/", Title: "Seed Slow", Description: "Slow probe command"},
		},
	}
	fastManifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.cmd-fast",
		DisplayName:     "Cmd Fast",
		Version:         "1.0.0",
		API:             pluginapi.V2_13Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Commands: []pluginapi.CommandDecl{
			{Name: "seed-fast", Prefix: "/", Title: "Seed Fast", Description: "Fast probe command"},
		},
	}
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: slowManifest,
		RunStream: serveSimplePluginStream(
			slowManifest.ID, slowManifest.Version,
			func(_ context.Context) (pluginapi.CommandListResponse, error) {
				select {
				case <-firstEntered:
				default:
					close(firstEntered)
				}
				<-releaseFirst
				select {
				case <-firstDone:
				default:
					close(firstDone)
				}
				return pluginapi.CommandListResponse{
					Commands: []pluginapi.CommandDecl{
						{Name: "stale-v1", Prefix: "/", Title: "Stale V1", Description: "Stale command"},
					},
				}, nil
			},
			nil,
			nil,
		),
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin(slow): %v", err)
	}
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: fastManifest,
		RunStream: serveSimplePluginStream(
			fastManifest.ID, fastManifest.Version,
			func(_ context.Context) (pluginapi.CommandListResponse, error) {
				return pluginapi.CommandListResponse{
					Commands: []pluginapi.CommandDecl{
						{Name: "fresh-v2", Prefix: "/", Title: "Fresh V2", Description: "Fresh command"},
					},
				}, nil
			},
			nil,
			nil,
		),
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin(fast): %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}
	// 初始仅注册 slow 插件至 CommandHub，模拟第 1 版目录。
	pluginRT.CommandHub().RemovePlugin(fastManifest.ID)

	h := New(Deps{
		App:      app,
		RT:       rt,
		PluginRT: func() *pluginruntime.Runtime { return pluginRT },
	})
	defer h.Close()
	cmds := h.Commands()

	// 1. 发起第 1 次命令拉取并阻塞在 slow 插件的 command.list。
	_ = cmds.SlashCommands("", locales.Messages{})
	select {
	case <-firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("第 1 次 command.list 未触发")
	}

	// 2. 在途期间切换目录（下线 slow、上线 fast）并触发 Invalidate，再拉取第 2 版最新命令。
	pluginRT.CommandHub().RemovePlugin(slowManifest.ID)
	pluginRT.CommandHub().SyncPluginCommands(fastManifest.ID, fastManifest.Commands)
	cmds.Invalidate()
	_ = cmds.SlashCommands("", locales.Messages{})
	waitUntil(t, "第 2 版命令进入缓存", func() bool {
		return cmds.HasSlashCommand("fresh-v2")
	})

	// 3. 放行迟到的第 1 次旧结果，确认缓存仍保持最新第 2 版而不回退。
	close(releaseFirst)
	select {
	case <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("等待第 1 次 command.list 结束超时")
	}
	waitUntil(t, "fetch 标志稳定", func() bool {
		return cmds.cmdFetchEpoch.Load() == 0
	})
	if !cmds.HasSlashCommand("fresh-v2") || cmds.HasSlashCommand("stale-v1") {
		t.Fatalf("A013 失败: 迟到旧命令结果污染缓存，当前=%+v", cmds.SlashCommands("", locales.Messages{}))
	}
}

func TestCommandsInvalidateDropsStaleAsyncMentionFetch(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, _ := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	firstDone := make(chan struct{})

	slowManifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.mention-slow",
		DisplayName:     "Mention Slow",
		Version:         "1.0.0",
		API:             pluginapi.V2_13Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		UISlots:         []pluginapi.UISlotDecl{{Kind: pluginapi.UISlotMentions, ID: "mentions", Title: "Mentions"}},
	}
	fastManifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.mention-fast",
		DisplayName:     "Mention Fast",
		Version:         "1.0.0",
		API:             pluginapi.V2_13Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		UISlots:         []pluginapi.UISlotDecl{{Kind: pluginapi.UISlotMentions, ID: "mentions", Title: "Mentions"}},
	}
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: slowManifest,
		RunStream: serveSimplePluginStream(
			slowManifest.ID, slowManifest.Version,
			nil,
			nil,
			func(_ context.Context, _ pluginapi.MentionQueryRequest) (pluginapi.MentionQueryResponse, error) {
				select {
				case <-firstEntered:
				default:
					close(firstEntered)
				}
				<-releaseFirst
				select {
				case <-firstDone:
				default:
					close(firstDone)
				}
				return pluginapi.MentionQueryResponse{
					Items: []pluginapi.MentionCandidate{{ID: "old-1", Label: "stale-mention"}},
				}, nil
			},
		),
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin(slow): %v", err)
	}
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: fastManifest,
		RunStream: serveSimplePluginStream(
			fastManifest.ID, fastManifest.Version,
			nil,
			nil,
			func(_ context.Context, _ pluginapi.MentionQueryRequest) (pluginapi.MentionQueryResponse, error) {
				return pluginapi.MentionQueryResponse{
					Items: []pluginapi.MentionCandidate{{ID: "new-2", Label: "fresh-mention"}},
				}, nil
			},
		),
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin(fast): %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}
	pluginRT.MentionHub().UnregisterPlugin(fastManifest.ID)

	h := New(Deps{
		App:      app,
		RT:       rt,
		PluginRT: func() *pluginruntime.Runtime { return pluginRT },
	})
	defer h.Close()
	cmds := h.Commands()
	cmds.mentionDebounce = time.Millisecond

	req := stateplugins.MentionQuery{Query: "doc", SessionID: "s1", CWD: dataDir}
	_ = cmds.MentionItems(req, locales.Messages{})
	select {
	case <-firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("第 1 次 mention.query 未触发")
	}

	// 目录切换（下线 slow、上线 fast）并失效缓存，再发起最新查询。
	pluginRT.MentionHub().UnregisterPlugin(slowManifest.ID)
	pluginRT.MentionHub().RegisterPlugin(fastManifest.ID)
	cmds.Invalidate()
	_ = cmds.MentionItems(req, locales.Messages{})
	waitUntil(t, "第 2 版提及进入缓存", func() bool {
		items := cmds.MentionItems(req, locales.Messages{})
		return len(items) == 1 && items[0].Title == "fresh-mention"
	})

	// 放行旧请求，确认缓存保持 fresh-mention 不被覆写。
	close(releaseFirst)
	select {
	case <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("等待第 1 次 mention.query 结束超时")
	}
	items := cmds.MentionItems(req, locales.Messages{})
	if len(items) != 1 || items[0].Title != "fresh-mention" {
		t.Fatalf("A013 失败: 迟到旧提及结果污染缓存，实际=%+v", items)
	}
}

func TestCommandsAutoSubmitAndTargetGuard(t *testing.T) {
	dataDir := t.TempDir()
	// 在 local-plugins 中放置本地外部插件目录，验证外置来源声明 autoSubmit=true 时同样允许直发。
	localDir := filepath.Join(dataDir, "local-plugins", "ext-demo")
	if err := os.MkdirAll(localDir, 0o700); err != nil {
		t.Fatalf("mkdir local plugin: %v", err)
	}
	localManifest := `{"manifestVersion":2,"id":"com.example.ext-cmd","displayName":"Ext Cmd","version":"1.0.0","api":{"min":"2.0","max":"2.99"},"runtime":"native-bin","entry":"bin/darwin-arm64/plugin","activation":{"mode":"on_demand"}}`
	if err := os.WriteFile(filepath.Join(localDir, "manifest.json"), []byte(localManifest), 0o600); err != nil {
		t.Fatalf("write local manifest: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(localDir, "bin", "darwin-arm64"), 0o700); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "bin", "darwin-arm64", "plugin"), []byte("native-stub\n"), 0o700); err != nil {
		t.Fatalf("write entry: %v", err)
	}

	app, rt, uiLoop := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	builtinManifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.builtin-cmd",
		DisplayName:     "Builtin Cmd",
		Version:         "1.0.0",
		API:             pluginapi.V2_13Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Commands: []pluginapi.CommandDecl{
			{Name: "ship", Prefix: "/", Title: "Ship", Description: "Ship release"},
			{Name: "deploy", Prefix: "$", Title: "Deploy", Description: "Deploy draft"},
		},
	}
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: builtinManifest,
		RunStream: serveSimplePluginStream(
			builtinManifest.ID, builtinManifest.Version,
			nil,
			func(_ context.Context, req pluginapi.CommandExecRequest) (pluginapi.CommandExecResponse, error) {
				if req.Command == "ship" {
					return pluginapi.CommandExecResponse{
						Prompt: "ship release",
						Data:   json.RawMessage(`{"autoSubmit":true,"toastType":"success"}`),
						Output: "shipped",
					}, nil
				}
				return pluginapi.CommandExecResponse{
					Prompt: "draft only",
					Data:   json.RawMessage(`{"autoSubmit":false}`),
				}, nil
			},
			nil,
		),
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	var sentCount atomic.Int32
	var draftCount atomic.Int32
	var lastSentSID, lastSentText string
	var lastDraftSID, lastDraftText string
	var lastTarget state.DraftTarget

	h := New(Deps{
		App:      app,
		RT:       rt,
		PluginRT: func() *pluginruntime.Runtime { return pluginRT },
		SendToSession: func(sessionID, text string, _ commands.Delivery) (string, error) {
			lastSentSID = sessionID
			lastSentText = text
			sentCount.Add(1)
			return "turn-builtin", nil
		},
		ApplyComposerDraft: func(target state.DraftTarget, text string, _ bool, _ []string) {
			lastTarget = target
			lastDraftSID = target.SessionID
			lastDraftText = text
			draftCount.Add(1)
		},
	})
	defer h.Close()
	cmds := h.Commands()

	// 预热命令缓存。
	_ = cmds.SlashCommands("", locales.Messages{})
	waitUntil(t, "内置命令进入缓存", func() bool {
		return cmds.HasSlashCommand("ship") && cmds.HasDollarCommand("deploy")
	})

	// 1. 内置插件 + autoSubmit=true -> 允许直接发送。
	var slashOutcome stateplugins.CommandExecOutcome
	uiLoop.Run(func() {
		slashOutcome = cmds.ExecuteSlashCommand("sess-builtin", "/ship", "")
	})
	if slashOutcome != stateplugins.CommandExecDispatched {
		t.Fatal("ExecuteSlashCommand(/ship) 应匹配执行")
	}
	waitUntil(t, "内置命令直发完成", func() bool { return sentCount.Load() == 1 })
	var gotStep1SID, gotStep1Text string
	uiLoop.Run(func() {
		gotStep1SID, gotStep1Text = lastSentSID, lastSentText
	})
	if gotStep1SID != "sess-builtin" || gotStep1Text != "ship release" || draftCount.Load() != 0 {
		t.Fatalf("内置命令直发异常: sid=%q text=%q drafts=%d", gotStep1SID, gotStep1Text, draftCount.Load())
	}

	// 2. 内置插件 + autoSubmit=false -> 写草稿。
	var dollarDispatched bool
	uiLoop.Run(func() {
		dollarDispatched = cmds.ExecuteDollarCommand("sess-dollar", "$deploy", "")
	})
	if !dollarDispatched {
		t.Fatal("ExecuteDollarCommand($deploy) 应匹配执行")
	}
	waitUntil(t, "美元命令写草稿完成", func() bool { return draftCount.Load() == 1 })
	var gotStep2SID, gotStep2Text string
	uiLoop.Run(func() {
		gotStep2SID, gotStep2Text = lastDraftSID, lastDraftText
	})
	if gotStep2SID != "sess-dollar" || gotStep2Text != "draft only" || sentCount.Load() != 1 {
		t.Fatalf("autoSubmit=false 不得直发: sid=%q text=%q sent=%d", gotStep2SID, gotStep2Text, sentCount.Load())
	}

	// 3. 外部来源（Origin=="local"）请求 autoSubmit=true 时直接提交至目标会话。
	uiLoop.Run(func() {
		cmds.applyCommandExecResultOnUI("/ext-run", app.DraftTarget("sess-ext-target"), "com.example.ext-cmd", pluginapi.CommandExecResponse{
			Prompt: "external auto submit prompt",
			Data:   json.RawMessage(`{"autoSubmit":true,"toastType":"warning"}`),
			Output: "sent",
		}, nil)
	})
	var gotSentSID, gotSentText string
	uiLoop.Run(func() {
		gotSentSID = lastSentSID
		gotSentText = lastSentText
	})
	if sentCount.Load() != 2 || gotSentSID != "sess-ext-target" || gotSentText != "external auto submit prompt" {
		t.Fatalf("外部插件 autoSubmit=true 应触发 SendToSession，sid=%q text=%q sentCount=%d", gotSentSID, gotSentText, sentCount.Load())
	}
	if draftCount.Load() != 1 {
		t.Fatalf("外部插件 autoSubmit=true 不应退回写草稿，draftCount=%d", draftCount.Load())
	}
	// 命令发起和切换安排在同一个 UI 回调，确保两种命令的结果都在切换后返回。
	var original state.DraftTarget
	uiLoop.Run(func() {
		app.Prefs.SetSelectedProjectID("original")
		original = app.DraftTarget("")
		if !cmds.ExecuteDollarCommand("", "$deploy", "") {
			t.Error("空白页草稿命令未受理")
		}
		app.CommitActiveSession("other")
		app.UpdateSessionDraft("other", state.SessionDraft{Text: "新的草稿"})
	})
	rt.WaitTurns()
	uiLoop.Run(func() {
		if lastTarget != original || lastDraftText != "draft only" || draftCount.Load() != 2 {
			t.Error("命令回填丢失原项目的空白页身份")
		}
		app.CommitActiveSession("")
		if cmds.ExecuteSlashCommand("", "/ship", "") != stateplugins.CommandExecDispatched {
			t.Error("空白页自动提交命令未受理")
		}
		app.Prefs.SetSelectedProjectID("next")
	})
	rt.WaitTurns()
	uiLoop.Run(func() {
		if lastTarget != original || lastDraftText != "ship release" || sentCount.Load() != 2 || draftCount.Load() != 3 {
			t.Error("切换项目后应将自动提交改为写回原项目草稿")
		}
		if !cmds.ExecuteDollarCommand("", "$deploy", "") {
			t.Error("命令未受理")
		}
		if err := pluginRT.SetPluginEnabled(context.Background(), builtinManifest.ID, false); err != nil {
			t.Error(err)
		}
	})
	rt.WaitTurns()
	uiLoop.Run(func() {
		if draftCount.Load() != 3 {
			t.Error("失效代际的结果仍然写入了草稿")
		}
	})
}

func TestCommandsApplyDataOpenPageAndMapEngine(t *testing.T) {
	app, rt, _ := newTestAppWithSerialUI(t, "")
	mgr := pluginui.NewManager(pluginui.ManagerConfig{})
	t.Cleanup(mgr.Close)
	extUI := newTestExtUI(t, mgr, []pluginui.ExternalSlotEntry{
		{
			PluginID: "plume.image", Origin: "builtin", DisplayName: "Image", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "gallery", Title: "Image"},
		},
		{
			PluginID: "ext.demo", Origin: "local", DisplayName: "Demo", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "demo-panel", Title: "Demo Panel"},
		},
	})

	var launched []state.PanelTabKind
	var mutatePanelPayload bool
	var panelHandlerCalls int
	h := New(Deps{
		App:         app,
		RT:          rt,
		PluginUIMgr: func() *pluginui.Manager { return mgr },
		ExtUI:       func() *pluginui.ExternalUIAdapter { return extUI },
		LaunchPanelKind: func(kind state.PanelTabKind) {
			launched = append(launched, kind)
		},
		HandleSubagentPanelToggle: func(_ string, _ string, payload map[string]any) bool {
			if !mutatePanelPayload {
				return false
			}
			panelHandlerCalls++
			payload["action"] = "noop"
			payload["pageId"] = ""
			return true
		},
	})
	defer h.Close()
	cmds := h.Commands()

	// 1. ApplyExternalCommandOpenPage 跨插件与缺失 action=open_page 全部拒绝。
	cmds.ApplyExternalCommandOpenPage("", "open_page", "ext:plume.image:gallery")
	cmds.ApplyExternalCommandOpenPage("plume.image", "noop", "gallery")
	cmds.ApplyExternalCommandOpenPage("plume.image", "", "gallery")
	cmds.ApplyExternalCommandOpenPage("ext.demo", "open_page", "ext:plume.image:gallery")
	if got := app.MainWindow().ActivePluginRailPage; got != "" {
		t.Fatalf("越权命令不得打开其他插件独立页，实际=%q", got)
	}
	app.MainWindow().CmdK.SetOpen(true)
	app.MainWindow().SetNotifyOpen(true)
	cmds.ApplyExternalCommandOpenPage("plume.image", " OPEN_PAGE ", " gallery ")
	if got := app.MainWindow().ActivePluginRailPage; got != "ext:plume.image:gallery" {
		t.Fatalf("本插件合法 open_page 应打开自有页，实际=%q", got)
	}
	if app.MainWindow().CmdK.IsOpen() || app.MainWindow().IsNotifyOpen() {
		t.Fatal("打开独立页后应关闭 CmdK 与通知浮层")
	}
	app.LeavePluginRailPage()

	// 2. 原始 JSON 载荷经正式入口 applyCommandExecResultOnUI 验证：空载荷/非对象/坏 JSON 安全降级，独立输出仍提示。
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(`[1,2]`), json.RawMessage(`{broken`)} {
		beforeToasts := len(app.PendingToasts)
		cmds.applyCommandExecResultOnUI("/probe", app.DraftTarget(""), "ext.demo", pluginapi.CommandExecResponse{
			Data:   raw,
			Output: "kept output",
		}, nil)
		if len(app.PendingToasts) != beforeToasts+1 {
			t.Fatalf("异常/空 Data(%s) 不得丢弃独立有效 Output 提示", string(raw))
		}
	}
	if len(launched) != 0 || app.MainWindow().ActivePluginRailPage != "" {
		t.Fatalf("空载荷或非对象 JSON 不得触发面板/开页: launched=%v page=%q", launched, app.MainWindow().ActivePluginRailPage)
	}

	// 3. 正式入口仅放行本插件且无非法字符的 panelSlotId，并拒绝跨插件开页。
	cmds.applyCommandExecResultOnUI("/panel", app.DraftTarget(""), "ext.demo", pluginapi.CommandExecResponse{
		Data: json.RawMessage(`{"panelSlotId":"bad:slot"}`),
	}, nil)
	if len(launched) != 0 {
		t.Fatalf("含冒号的 panelSlotId 必须拦截: %v", launched)
	}
	cmds.applyCommandExecResultOnUI("/panel", app.DraftTarget(""), "ext.demo", pluginapi.CommandExecResponse{
		Data: json.RawMessage(`{"panelSlotId":"demo-panel","action":"open_page","pageId":"ext:plume.image:gallery"}`),
	}, nil)
	if len(launched) != 1 || launched[0] != "ext:ext.demo:demo-panel" {
		t.Fatalf("本插件 panelSlotId 应打开面板，实际=%v", launched)
	}
	if got := app.MainWindow().ActivePluginRailPage; got != "" {
		t.Fatalf("正式入口中跨插件 open_page 必须被拒绝，实际=%q", got)
	}

	// 4. 面板与页面共用单次解码时，即使面板处理器修改了 payload，仍按修改前保存的 action/pageId 打开自有独立页。
	mutatePanelPayload = true
	app.MainWindow().CmdK.SetOpen(true)
	cmds.applyCommandExecResultOnUI("/combo", app.DraftTarget(""), "plume.image", pluginapi.CommandExecResponse{
		Data: json.RawMessage(`{"panelSlotId":"sub","action":"open_page","pageId":"gallery"}`),
	}, nil)
	if panelHandlerCalls != 1 {
		t.Fatalf("期望面板处理器执行 1 次，实际=%d", panelHandlerCalls)
	}
	if got := app.MainWindow().ActivePluginRailPage; got != "ext:plume.image:gallery" {
		t.Fatalf("面板处理器改写 payload 后仍应按原 action/pageId 打开独立页，实际=%q", got)
	}
	if app.MainWindow().CmdK.IsOpen() {
		t.Fatal("正式入口成功打开独立页后应关闭 CmdK 浮层")
	}

	// 5. MapEngineSlashCommands 与 normalizeCommandToastType。
	mapped := MapEngineSlashCommands([]pluginapi.EngineSlashCommand{
		{Name: "plan", Description: "Plan mode", ArgumentHint: "<task>"},
	})
	if len(mapped) != 1 || mapped[0].Name != "plan" || mapped[0].ArgumentHint != "<task>" {
		t.Fatalf("MapEngineSlashCommands 结果异常: %+v", mapped)
	}
	if normalizeCommandToastType("WARNING") != "warning" || normalizeCommandToastType("unknown") != "info" {
		t.Fatal("normalizeCommandToastType 归一化结果异常")
	}
}

func TestCommandsSessionAvailabilityGateAndColdStartCache(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, uiLoop := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	var sideExecs, subExecs atomic.Int32
	registerCmdPlugin := func(id string, decls []pluginapi.CommandDecl, counter *atomic.Int32) {
		m := pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              id,
			DisplayName:     id,
			Version:         "1.0.0",
			API:             pluginapi.V2_13Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Commands:        decls,
		}
		if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
			Manifest: m,
			RunStream: serveSimplePluginStream(m.ID, m.Version, nil, func(_ context.Context, _ pluginapi.CommandExecRequest) (pluginapi.CommandExecResponse, error) {
				if counter != nil {
					counter.Add(1)
				}
				return pluginapi.CommandExecResponse{Handled: true}, nil
			}, nil),
		}); err != nil {
			t.Fatalf("RegisterBuiltinContractPlugin(%s): %v", id, err)
		}
	}
	registerCmdPlugin(sideChatPluginID, []pluginapi.CommandDecl{
		{Name: "side", Prefix: "/", Title: "Side", Description: "Side chat"},
		{Name: "btw", Prefix: "/", Title: "Btw", Description: "Side chat alias"},
		{Name: "sidechat-toggle", Prefix: "/", Title: "Toggle", Description: "Toggle side chat"},
		{Name: "sidechat-new-tab", Prefix: "/", Title: "New tab", Description: "New side chat tab"},
	}, &sideExecs)
	registerCmdPlugin(subagentsPluginID, []pluginapi.CommandDecl{
		{Name: "subagents-panel", Prefix: "/", Title: "Subagents", Description: "Toggle subagents"},
		{Name: "subagents-stop-all", Prefix: "/", Title: "Stop", Description: "Stop subagents"},
	}, &subExecs)
	registerCmdPlugin("plume.review", []pluginapi.CommandDecl{
		{Name: "review", Prefix: "/", Title: "Review", Description: "Code review"},
	}, nil)
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	h := New(Deps{
		App:      app,
		RT:       rt,
		PluginRT: func() *pluginruntime.Runtime { return pluginRT },
	})
	defer h.Close()
	cmds := h.Commands()

	// 1. 冷启动尚未完成首次异步拉取时，通过 ListCached 即刻对空白会话隐藏侧聊与子 Agent 命令，并放行 /review。
	blankSlash := cmds.SlashCommands("", locales.Messages{})
	seenBlank := map[string]bool{}
	for _, e := range blankSlash {
		seenBlank[e.Name] = true
	}
	for _, hidden := range []string{"side", "btw", "sidechat-toggle", "sidechat-new-tab", "subagents-panel", "subagents-stop-all"} {
		if seenBlank[hidden] {
			t.Fatalf("空白会话不应暴露 /%s，got=%+v", hidden, blankSlash)
		}
	}
	if !seenBlank["review"] {
		t.Fatalf("空白会话应保留无需活跃会话的 /review，got=%+v", blankSlash)
	}
	for _, item := range cmds.CmdKEntries("") {
		if item.ID == "ext-cmd:plume.side-chat:/side" || item.ID == "ext-cmd:plume.subagents:/subagents-panel" {
			t.Fatalf("空白会话 Cmd+K 不应暴露会话受限命令，got=%+v", item)
		}
	}

	// 2. 空白会话手敲 /side 与 /subagents-panel：返回 CommandExecBlocked、推送温和 info 提示且绝不触达插件后端。
	uiLoop.Run(func() {
		if got := cmds.ExecuteSlashCommand("", "/side", "帮我看一下"); got != stateplugins.CommandExecBlocked {
			t.Fatalf("空白会话执行 /side 应返回 CommandExecBlocked，got=%v", got)
		}
		if got := cmds.ExecuteSlashCommand("", "/subagents-panel", ""); got != stateplugins.CommandExecBlocked {
			t.Fatalf("空白会话执行 /subagents-panel 应返回 CommandExecBlocked，got=%v", got)
		}
	})
	rt.WaitTurns()
	if sideExecs.Load() != 0 || subExecs.Load() != 0 {
		t.Fatalf("空白会话受限命令不应派发到插件后端: side=%d sub=%d", sideExecs.Load(), subExecs.Load())
	}
	uiLoop.Run(func() {
		if len(app.PendingToasts) != 2 {
			t.Fatalf("应推送 2 条温和提示 Toast，got=%+v", app.PendingToasts)
		}
		if app.PendingToasts[0].Type != "info" || app.PendingToasts[0].Title != locales.SideChatRequiresActiveSession() {
			t.Fatalf("侧聊受限提示异常: %+v", app.PendingToasts[0])
		}
		if app.PendingToasts[1].Type != "info" || app.PendingToasts[1].Title != locales.SubagentsRequiresActiveSession() {
			t.Fatalf("子 Agent 受限提示异常: %+v", app.PendingToasts[1])
		}
	})

	// 3. 切入真实会话后，补全、Cmd+K 与执行均恢复可用。
	sessSlash := cmds.SlashCommands("sess-1", locales.Messages{})
	seenSess := map[string]bool{}
	for _, e := range sessSlash {
		seenSess[e.Name] = true
	}
	for _, want := range []string{"side", "btw", "subagents-panel", "subagents-stop-all", "review"} {
		if !seenSess[want] {
			t.Fatalf("活跃会话应暴露 /%s，got=%+v", want, sessSlash)
		}
	}
	uiLoop.Run(func() {
		if got := cmds.ExecuteSlashCommand("sess-1", "/side", "排查日志"); got != stateplugins.CommandExecDispatched {
			t.Fatalf("活跃会话执行 /side 应返回 CommandExecDispatched，got=%v", got)
		}
	})
	waitUntil(t, "活跃会话 /side 到达插件后端", func() bool { return sideExecs.Load() == 1 })
}
