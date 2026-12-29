// plugin_catalog_budget_flow_test.go 在无头壳层中验证内置纯契约插件目录热启停矩阵、Cmd+K 与开始页路由，
// 以及全部内置插件叠加外部契约插件全开下的 120fps（P95 <= 8.33ms）帧耗预算。
package shell

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"

	deskoverlays "plume/internal/app/desktop/overlays"
	panelframe "plume/internal/app/panel/frame"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statenav "plume/internal/app/state/interaction/navigation"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
)

var plan13BuiltinContractPluginIDs = []string{
	"plume.session-status-cards",
	"plume.usage",
	"plume.sessions",
	"plume.worktree",
	"plume.spawn-session",
	"plume.side-chat",
	"plume.subagents",
	"plume.browser",
	"plume.preview",
}

func assertPlan13DiagnosticsClean(t *testing.T, label string, tt *ui.Tester) {
	t.Helper()
	if tt == nil {
		return
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("%s 存在 Untracked 读取 (%d): %v", label, len(u), u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("%s 存在 OwnedWrites (%d): %v", label, len(w), w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("%s 存在 StaticEffects (%d): %v", label, len(se), se)
	}
}

func TestPluginsAll15HotToggleMatrix(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	h.tester.SetLocale("zh-Hans")
	t.Cleanup(func() { h.tester.SetLocale("") })
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.tester.Resize(1280, 820)
	_ = attachContractPluginsForCollabE2E(t, h)
	h.settle()

	// 1. 校验唯一目录快照精准包含全部 9 个原生内置模块（均为 SourceBuiltin / builtin / StatusEnabled），
	// 且 4 个核心协作模块声明为常驻不可停用（CanDisable=false），其余 5 个可正常启停。
	alwaysOnCore := map[string]bool{
		"plume.sessions":      true,
		"plume.spawn-session": true,
		"plume.side-chat":     true,
		"plume.subagents":     true,
	}
	m := locales.In("zh-Hans")
	cat := h.app.settings.dialog.Plugins.Catalog(m)
	if len(cat) != len(plan13BuiltinContractPluginIDs) {
		t.Fatalf("设置插件目录应精准包含 %d 个内置模块，实际=%d (%+v)", len(plan13BuiltinContractPluginIDs), len(cat), cat)
	}
	byID := make(map[string]stateplugins.PluginOverview, len(cat))
	for _, item := range cat {
		if item.Source != stateplugins.SourceBuiltin || item.Origin != "builtin" || item.Status != stateplugins.StatusEnabled {
			t.Fatalf("内置插件目录条目异常：%+v", item)
		}
		if wantCanDisable := !alwaysOnCore[item.ID]; item.CanDisable != wantCanDisable {
			t.Fatalf("内置模块 %s CanDisable 期望=%v 实际=%v", item.ID, wantCanDisable, item.CanDisable)
		}
		byID[item.ID] = item
	}
	for _, id := range plan13BuiltinContractPluginIDs {
		if _, ok := byID[id]; !ok {
			t.Fatalf("目录缺少内置模块 %q", id)
		}
	}

	// 2. 打开设置 › 插件页，验证真实渲染包含内置分组标题与插件条目且零响应式缺陷。
	h.app.OpenSettings(statenav.SecPlugins)
	h.app.PluginsSignals().BumpCatalog()
	h.settle()
	if !h.tester.HasText(m.SettingsPluginsSectionBuiltin()) {
		t.Fatalf("设置 › 插件页缺少内置插件分组标题 %q，texts=%q", m.SettingsPluginsSectionBuiltin(), h.tester.Texts())
	}

	// 3. 4 个常驻核心协作模块拒绝停用并保持启用；其余 5 个可切换模块热停用后目录、运行时与 Prefs 同步落为禁用。
	for _, id := range plan13BuiltinContractPluginIDs {
		if alwaysOnCore[id] {
			if err := h.app.settings.dialog.Plugins.SetEnabled(id, false); err == nil {
				t.Fatalf("常驻核心模块 %s 必须拒绝停用", id)
			}
			if !h.app.actions.IsPluginEnabled(id) {
				t.Fatalf("常驻核心模块 %s 应保持启用态", id)
			}
			h.tester.Frame()
			continue
		}
		if err := h.app.settings.dialog.Plugins.SetEnabled(id, false); err != nil {
			t.Fatalf("热停用插件 %s 失败: %v", id, err)
		}
		h.applyUntil("等待插件 "+id+" 热停用落稳", func() bool {
			return !h.app.actions.IsPluginEnabled(id) && !h.app.Prefs.PluginEnabled(id, true)
		})
		h.tester.Frame()
	}
	disabledCat := h.app.settings.dialog.Plugins.Catalog(m)
	for _, item := range disabledCat {
		wantStatus := stateplugins.StatusDisabled
		if alwaysOnCore[item.ID] {
			wantStatus = stateplugins.StatusEnabled
		}
		if item.Status != wantStatus {
			t.Fatalf("停用矩阵后模块 %s 状态期望=%v 实际=%v", item.ID, wantStatus, item.Status)
		}
	}
	if len(h.app.extUI.RailPages(m)) != 0 || len(h.app.extUI.PanelSpecs(m)) != 0 {
		t.Fatalf("全量停用后预编译槽位快照应清空：railPages=%d panels=%d",
			len(h.app.extUI.RailPages(m)), len(h.app.extUI.PanelSpecs(m)))
	}

	// 4. 逐个热启用可切换内置模块，验证目录、预编译槽位快照与启用态全部恢复。
	for _, id := range plan13BuiltinContractPluginIDs {
		if alwaysOnCore[id] {
			continue
		}
		if err := h.app.settings.dialog.Plugins.SetEnabled(id, true); err != nil {
			t.Fatalf("热启用插件 %s 失败: %v", id, err)
		}
		h.applyUntil("等待插件 "+id+" 热启用落稳", func() bool {
			return h.app.actions.IsPluginEnabled(id) && h.app.Prefs.PluginEnabled(id, false)
		})
		h.tester.Frame()
	}
	h.applyUntil("全量热启用后预编译槽位与目录恢复", func() bool {
		return h.app.actions.IsPluginEnabled("plume.usage") &&
			h.app.actions.IsPluginEnabled("plume.side-chat") &&
			len(h.app.settings.dialog.Plugins.Catalog(m)) == len(plan13BuiltinContractPluginIDs)
	})
	h.settle()
	for _, item := range h.app.settings.dialog.Plugins.Catalog(m) {
		if item.Status != stateplugins.StatusEnabled {
			t.Fatalf("全量热启用后插件 %s 状态应为 StatusEnabled，实际=%v", item.ID, item.Status)
		}
	}
	assertPlan13DiagnosticsClean(t, "场景2-15插件热启停矩阵", h.tester)
}

func TestPluginsCmdKAndStartPaneNavigation(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	h.tester.SetLocale("zh-Hans")
	t.Cleanup(func() { h.tester.SetLocale("") })
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.tester.Resize(1280, 820)
	pluginRT := attachContractPluginsForCollabE2E(t, h)
	const navPluginID = "vendor.plan13-nav"
	const navRailPageID = "ext:" + navPluginID + ":board"
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              navPluginID,
			Version:         "1.0.0",
			DisplayName:     "导航看板",
			Description:     "Cmd+K 与开始页槽位导航验证页",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			UISlots: []pluginapi.UISlotDecl{{
				Kind:  pluginapi.UISlotPage,
				ID:    "board",
				Title: "导航看板",
				Icon:  "grid",
				Order: 45,
			}},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: navPluginID, Version: "1.0.0", API: pluginapi.V2_15Range})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册测试导航独立页插件失败: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("刷新导航测试插件目录失败: %v", err)
	}
	h.app.extUI.InvalidateCatalogCache()
	h.settle()

	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "Plan13 导航回归会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "验证 Cmd+K 与开始页槽位跳转"}}, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)
	h.settle()

	m := locales.In("zh-Hans")

	// 1. 验证 Cmd+K 收录纯契约插件独立页与异步缓存的插件命令条目，并在真实命令面板中导航打开独立页后按 Esc 退出。
	var boardEntry *deskoverlays.CmdKEntry
	var foundPluginCmd bool
	h.applyUntil("Cmd+K 汇总纯契约插件独立页与命令条目", func() bool {
		boardEntry, foundPluginCmd = nil, false
		entries := deskoverlays.CmdKEntries(&h.app.App, &h.app.desktop.overlays, m, "")
		for i := range entries {
			e := entries[i]
			if strings.Contains(e.ID, navPluginID+":board") || e.Title == "导航看板" {
				cp := e
				boardEntry = &cp
			}
			if strings.HasPrefix(e.ID, "plugin-ext-cmd:") || e.ID == "plugin-sidechat-toggle" || e.ID == "plugin-subagents-panel" {
				foundPluginCmd = true
			}
		}
		return boardEntry != nil && foundPluginCmd
	})
	if err := h.tester.Click("搜索"); err != nil {
		t.Fatalf("打开 Cmd+K 失败: %v", err)
	}
	h.settle()
	h.tester.Type("导航看板")
	h.settle()
	if !h.tester.HasText("导航看板") {
		t.Fatalf("Cmd+K 搜索应展示「导航看板」，texts=%q", h.tester.Texts())
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	// 移开停留在顶栏「搜索」按钮上的指针，避免原生 Tooltip 在 settle 停留后弹出并以 layerEscape 拦截后续独立页退出键。
	h.tester.MoveTo(ui.Point{X: 640, Y: 410})
	h.settle()
	if boardEntry.Run == nil {
		t.Fatal("导航看板 Cmd+K 条目缺少 Run 回调")
	}
	boardEntry.Run()
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != navRailPageID {
		t.Fatalf("通过 Cmd+K 导航应打开独立页 %q，实际=%q", navRailPageID, h.app.MainWindow().ActivePluginRailPage)
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != "" {
		t.Fatalf("按 Esc 应退出独立页，实际=%q", h.app.MainWindow().ActivePluginRailPage)
	}

	// 2. 验证开始页快照收集纯契约独立页列表，以及 openPluginSlot 精确路由面板与独立页两类目标。
	panelframe.OpenPanel(&h.app.panels.frame)
	h.settle()
	startSnap := h.app.actions.CollectStartPanePlugins(s1.ID, "", m)
	foundBoardInStart := false
	for _, rp := range startSnap.RailPages {
		if rp.ID == navRailPageID {
			foundBoardInStart = true
			break
		}
	}
	if !foundBoardInStart {
		t.Fatalf("StartPanePluginSnapshot 应包含纯契约独立页 %q，实际=%+v", navRailPageID, startSnap.RailPages)
	}

	panelframe.LaunchPanelKind(&h.app.panels.frame, statewf.PanelSideChat)
	h.settle()
	if tab, ok := h.activePanelTab(); !ok || tab.Kind != string(statewf.PanelSideChat) {
		t.Fatalf("LaunchPanelKind(PanelSideChat) 应打开右侧侧边聊天面板，实际=%+v (ok=%v)", tab, ok)
	}

	h.app.actions.OpenPluginSlot(navPluginID, "board")
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != navRailPageID {
		t.Fatalf("openPluginSlot(board) 应打开独立页 %q，实际=%q", navRailPageID, h.app.MainWindow().ActivePluginRailPage)
	}
	assertPlan13DiagnosticsClean(t, "场景3-CmdK与开始页导航", h.tester)
}

func computePlan13FrameStatsMS(samples []time.Duration) (p50, p95, maxMS float64) {
	if len(samples) == 0 {
		return 0, 0, 0
	}
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	toMS := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	idx := func(q float64) int {
		pos := int(math.Ceil(q*float64(len(sorted)))) - 1
		if pos < 0 {
			return 0
		}
		if pos >= len(sorted) {
			return len(sorted) - 1
		}
		return pos
	}
	return toMS(sorted[idx(0.50)]), toMS(sorted[idx(0.95)]), toMS(sorted[len(sorted)-1])
}

func TestPluginsAll15PlusExternal120FPSFrameBudget(t *testing.T) {
	skipPerfTestUnderRace(t, "全量插件槽位 120fps 帧预算压测")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	h.tester.SetLocale("zh-Hans")
	t.Cleanup(func() { h.tester.SetLocale("") })
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.Prefs.SetReduceMotion("on")
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	h.tester.Resize(1360, 860)

	pluginRT := attachContractPluginsForCollabE2E(t, h)

	// 叠加第 16 个外部形态纯契约插件（覆盖 page / panel / composer_above / tool_card / native_settings 槽位）。
	const extID = "vendor.plan13-ext"
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              extID,
			Version:         "1.0.0",
			DisplayName:     "Plan13 基准扩展",
			Description:     "120fps 多插件槽位帧预算验证扩展",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapUIPublish, Reason: "publish settings and composer slot"},
			},
			UISlots: []pluginapi.UISlotDecl{
				{Kind: pluginapi.UISlotPage, ID: "board", Title: "基准看板", Icon: "grid", Order: 90},
				{Kind: pluginapi.UISlotPanel, ID: "inspector", Title: "基准检查器", Icon: "code", Order: 90},
				{Kind: pluginapi.UISlotComposerAbove, ID: "banner", Title: "基准提示条", Order: 90},
				{Kind: pluginapi.UISlotToolCard, ID: "card", Title: "基准工具卡", Tools: []string{"plan13_probe"}},
				{Kind: pluginapi.UISlotNativeSettings, ID: "settings", Title: "基准扩展设置"},
			},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: extID, Version: "1.0.0"})
			_ = srv.OnStarted(func(sCtx context.Context, host *pluginsdk.Host) {
				_ = host.PublishDocument(sCtx, 1, uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotNativeSettings,
					ID:            "settings",
					Title:         "基准扩展设置",
					Nodes:         []uischema.Node{{Kind: uischema.NodeText, Text: "120fps 基准配置正常"}},
				})
			})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册第 16 个基准扩展插件失败: %v", err)
	}
	h.applyUntil("全部内置模块/契约插件 + 1 扩展插件就绪", func() bool {
		return len(h.app.actions.PluginCatalog(locales.In("zh-Hans"))) == len(plan13BuiltinContractPluginIDs)+1 &&
			h.app.actions.IsPluginEnabled(extID) &&
			h.app.extUI.HasRailPage("ext:"+extID+":board") &&
			h.app.extUI.HasPanelKind("ext:"+extID+":inspector") &&
			h.app.extUI.MatchToolCard(stateplugins.ToolCardReq{ToolName: "plan13_probe"})
	})

	// 构造 30 轮（60 条消息）对话 + 20 个侧栏会话 + 打开右侧开始页，全面覆盖侧栏/对话流/开始页/设置插件页热路径。
	now := time.Now().UnixMilli()
	msgs := make([]llm.Message, 0, 60)
	for i := 0; i < 30; i++ {
		msgs = append(msgs,
			llm.Message{
				Role:      llm.RoleUser,
				Content:   []llm.Content{{Type: "text", Text: fmt.Sprintf("第 %02d 轮：检查 14+1 纯契约插件零注册表后的主线程帧预算。", i+1)}},
				Timestamp: now - int64((60-i*2)*1000),
			},
			llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: fmt.Sprintf("第 %02d 轮结论：预编译槽位快照全部 O(1) 无锁命中，零跨进程阻塞。\n\n- 目录版本稳定\n- 槽位读取无额外分配", i+1)}},
				StopReason: llm.StopDone,
				Timestamp:  now - int64((59-i*2)*1000),
			},
		)
	}
	mainSess := seedTestSession(t, h, "Plan13 120fps 主会话", msgs)
	for i := 0; i < 19; i++ {
		seedTestSession(t, h, fmt.Sprintf("侧栏并发会话 #%02d", i+1), []llm.Message{
			{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "摘要"}}, Timestamp: now - int64((i+2)*60_000)},
		})
	}
	h.app.sessions.OpenSession(mainSess.ID)
	waitSessionLoaded(t, h, mainSess.ID)
	panelframe.OpenPanel(&h.app.panels.frame)
	h.settle()

	m := locales.In("zh-Hans")
	chatPt := ui.Point{X: 540, Y: 420}
	sidePt := ui.Point{X: 140, Y: 420}

	// 预热 30 帧稳定字形缓存与布局池。
	for i := 0; i < 30; i++ {
		dy := float32(-60)
		if i%2 == 1 {
			dy = 60
		}
		h.tester.Scroll(chatPt, 0, dy)
		h.tester.Advance(8 * time.Millisecond)
		h.tester.Frame()
	}

	const measureFrames = 120
	samples := make([]time.Duration, 0, measureFrames)
	for i := 0; i < measureFrames; i++ {
		// 覆盖三段真实交互面：对话流+侧栏+开始页滚动（0..79）、设置 › 插件页（80..119），并同帧压测预编译槽位 O(1) 查询。
		if i == 80 {
			h.app.OpenSettings(statenav.SecPlugins)
			h.app.PluginsSignals().BumpCatalog()
			h.tester.Frame()
		}
		start := time.Now()
		if i < 80 {
			dy := float32(-48)
			if i%20 >= 10 {
				dy = 48
			}
			if i%3 == 0 {
				h.tester.Scroll(sidePt, 0, dy)
			} else {
				h.tester.Scroll(chatPt, 0, dy)
			}
		} else {
			h.tester.Advance(8 * time.Millisecond)
		}
		_ = h.app.extUI.SlotSnapshotVersion()
		_ = h.app.extUI.ComposerAboveSignature()
		_ = h.app.extUI.PanelSpecs(m)
		_ = h.app.extUI.RailPages(m)
		_ = h.app.extUI.MatchToolCard(stateplugins.ToolCardReq{ToolName: "plan13_probe"})
		_ = h.app.extUI.MatchRequestCard(stateplugins.RequestCardReq{ToolName: "bash"})
		_ = h.app.extUI.SessionBadges(stateplugins.SidebarSessionReq{SessionID: mainSess.ID}, m)
		h.tester.Frame()
		samples = append(samples, time.Since(start))
	}

	p50, p95, maxMS := computePlan13FrameStatsMS(samples)
	t.Logf("Plan13 14+1 插件 120fps 帧预算基准（%d 帧）：P50=%.2fms P95=%.2fms Max=%.2fms", measureFrames, p50, p95, maxMS)
	if perfStrictWallClock() && p95 > 8.33 {
		t.Fatalf("Plan13 14+1 插件帧耗时 P95=%.2fms 超过 120fps 预算上限 8.33ms（P50=%.2fms Max=%.2fms）", p95, p50, maxMS)
	}
	assertPlan13DiagnosticsClean(t, "场景4-14+1插件120fps基准", h.tester)
}
