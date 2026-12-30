package shell

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	panelterminal "plume/internal/app/panel/terminal"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

type railPageHostTestFixture struct {
	pluginID     string
	slotID       string
	pageKey      string
	title        string
	enabled      bool
	shortcutHits int
	adapter      *pluginui.ExternalUIAdapter
}

func (f *railPageHostTestFixture) parseBuilds(t *testing.T, h *harness) int {
	t.Helper()
	for _, txt := range h.tester.Texts() {
		if rest, ok := strings.CutPrefix(txt, "RAIL-PAGE-BUILDS:"); ok {
			n, err := strconv.Atoi(strings.TrimSpace(rest))
			if err != nil {
				t.Fatalf("解析构建计数失败: %q (%v)", txt, err)
			}
			return n
		}
	}
	t.Fatalf("未在独立页找到 RAIL-PAGE-BUILDS 标记，texts=%q", h.tester.Texts())
	return 0
}

func (f *railPageHostTestFixture) pageBounds(t *testing.T, h *harness) ui.Rect {
	t.Helper()
	for _, acc := range h.tester.AccessAll() {
		if acc.Name == "RAIL-PAGE-BODY:"+f.pageKey && acc.Bounds.W > 0 {
			return acc.Bounds
		}
	}
	if r, ok := h.tester.Find("RAIL-PAGE-BODY:" + f.pageKey); ok {
		return r
	}
	t.Fatalf("未定位独立页正文区域，texts=%q", h.tester.Texts())
	return ui.Rect{}
}

func mountRailPageHostFixture(t *testing.T, h *harness, pluginID, slotID, title string) *railPageHostTestFixture {
	t.Helper()
	f := &railPageHostTestFixture{
		pluginID: pluginID,
		slotID:   slotID,
		pageKey:  "ext:" + pluginID + ":" + slotID,
		title:    title,
		enabled:  true,
	}
	rtWrap := newShellTSXTestRuntime(nil)
	pageSrc := fmt.Sprintf(`
import { Column, Text } from "mygo/ui"
import { useSignal } from "mygo/go"
let builds = 0
export default function TestRailPage() {
  builds += 1
  const [w] = useSignal<number>("surfaceWidth")
  return (
    <Column style={{ width: "fill", height: "fill", padding: 20, gap: 8 }}>
      <Text style={{ width: "fill" }}>%s</Text>
      <Text>{() => "RAIL-PAGE-BUILDS:" + String(builds)}</Text>
      <Text>{() => "RAIL-PAGE-WIDTH:" + String(Math.round(w()))}</Text>
      <Text>插件独立页正文内容</Text>
    </Column>
  )
}
`, "RAIL-PAGE-BODY:"+f.pageKey)
	rtWrap.stageFiles(t, f.pluginID, "g1", map[string]string{"Page.tsx": pageSrc})

	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{
		Runtime: rtWrap,
		OnInvalidate: func() {
			h.app.RT.Dispatch(func() {
				h.app.PluginsSignals().BumpUIMount()
				h.app.PanelSignals().BumpFrame()
			})
		},
	})
	t.Cleanup(mgr.Close)
	f.adapter = pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager:  mgr,
		Surfaces: h.app.PluginSurfaces,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			if !f.enabled {
				return nil
			}
			return []pluginui.ExternalSlotEntry{{
				PluginID:    f.pluginID,
				Origin:      "market",
				DisplayName: f.title,
				Generation:  "g1",
				Slot: pluginapi.UISlotDecl{
					Kind:         pluginapi.UISlotPage,
					ID:           f.slotID,
					Title:        f.title,
					Icon:         "clock",
					Presentation: pluginapi.PresentationTSX,
					Entry:        "ui/Page.tsx",
					Order:        10,
				},
			}}
		},
	})
	t.Cleanup(f.adapter.CloseTSXHost)
	h.app.pluginUIMgr = mgr
	h.app.extUI = f.adapter
	h.app.desktop.windows.HandlePluginGlobalShortcut = func(_ string) bool {
		if ui.Current() == nil {
			return false
		}
		ui.Shortcut(ui.Cmd, ui.KeyBackslash, func() {
			f.shortcutHits++
		})
		return false
	}
	h.notifyAll()
	return f
}

func TestRailPageHostOpenEscapeAndShortcutGating(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	plug := mountRailPageHostFixture(t, h, "com.test.railpage-host", "scheduled", "定时任务")

	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "主对话标题", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "主会话正文唯一标"}}, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载主会话", func() bool {
		v := h.app.Views[s1.ID]
		return v != nil && !v.Loading
	})
	h.settle()

	// 先打开真实终端面板，用于验证切到插件独立页后快捷键门控不会偷偷唤醒隐藏终端搜索栏。
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	termTab, ok := h.activePanelTab()
	if !h.app.panelCtrl.IsPanelOpen() || !ok || termTab.Kind != string(statewf.PanelTerminal) || !panelterminal.HasLiveTerminal(&h.app.panels.terminal, termTab.ID) {
		t.Fatalf("前置应打开终端面板: open=%v tab=%+v", h.app.panelCtrl.IsPanelOpen(), termTab)
	}

	// 1. 通过顶栏「搜索」打开 Cmd+K 过滤并点击插件页入口，渲染独立主舞台并隐藏聊天顶栏与右侧面板。
	if err := h.tester.Click("搜索"); err != nil {
		t.Fatalf("点击顶栏「搜索」失败: %v", err)
	}
	h.settle()
	h.tester.Type("定时任务")
	h.settle()
	if err := h.tester.Click("定时任务"); err != nil {
		t.Fatalf("点击命令面板「定时任务」失败: %v", err)
	}
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != plug.pageKey {
		t.Fatalf("点击入口后 ActivePluginRailPage 应为 %q，实际=%q", plug.pageKey, h.app.MainWindow().ActivePluginRailPage)
	}
	h.applyUntil("主工作区应渲染插件独立页内容", func() bool {
		h.tester.Frame()
		return h.tester.HasText("RAIL-PAGE-BODY:" + plug.pageKey)
	})
	if h.tester.HasText("主会话正文唯一标") {
		t.Fatalf("插件独立页开启时不应继续渲染聊天正文")
	}
	if _, found := h.tester.Find("会话操作"); found {
		t.Fatal("插件独立页开启时应隐藏聊天顶栏会话操作菜单按钮")
	}
	if b := plug.pageBounds(t, h); b.W < 900 {
		t.Fatalf("BuildRailPage 在侧栏展开时应收到完整右侧主工作区宽度（不扣除已开面板宽度）：bounds=%+v", b)
	}

	// 1b. 独立页支持按 Cmd+B 随时收起侧栏获得全宽视野，再按 Cmd+B 恢复常驻侧栏，且全程不得销毁重建页面。
	h.tester.Key(ui.Cmd, ui.KeyB)
	h.settle()
	if h.app.SidebarOpen || plug.pageBounds(t, h).W < 1100 {
		t.Fatalf("插件独立页按 Cmd+B 应可收起侧栏获得全宽工作区：open=%v bounds=%+v", h.app.SidebarOpen, plug.pageBounds(t, h))
	}
	if builds := plug.parseBuilds(t, h); builds != 1 {
		t.Fatalf("侧栏收起动画期间插件独立页严禁销毁重建，got builds=%d", builds)
	}
	h.tester.Key(ui.Cmd, ui.KeyB)
	h.settle()
	if !h.app.SidebarOpen {
		t.Fatal("插件独立页再次按 Cmd+B 应重新展开常驻侧栏")
	}
	if builds := plug.parseBuilds(t, h); builds != 1 {
		t.Fatalf("侧栏展开后插件独立页严禁销毁重建，got builds=%d", builds)
	}

	// 2. 窄窗下展开侧栏不应弹出侧栏抽屉遮挡插件独立页。
	m := locales.In("zh-Hans")
	h.app.SetSidebarOpen(true)
	h.notifyAll()
	h.tester.Resize(float32(int(kit.CompactWindowWidth)-60), 760)
	h.settle()
	if _, found := h.tester.Find(m.SidebarNavLabel()); found {
		t.Fatal("窄窗处于插件独立页时严禁渲染侧栏抽屉遮挡正文")
	}
	h.tester.Resize(1240, 760)
	h.settle()

	// 3. inPluginPage 门控：聊天插件全局快捷键与隐藏终端搜索栏均不得误触发。
	h.tester.Key(ui.Cmd, ui.KeyBackslash)
	h.settle()
	if plug.shortcutHits != 0 {
		t.Fatalf("插件独立页开启时应门控聊天插件全局快捷键，got=%d", plug.shortcutHits)
	}
	if runtime.GOOS == "darwin" {
		h.tester.Key(ui.Cmd, ui.KeyF)
	} else {
		h.tester.Key(ui.Ctrl|ui.Shift, ui.KeyF)
	}
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != plug.pageKey {
		t.Fatalf("插件独立页下按终端搜索键不得离开插件页：page=%q", h.app.MainWindow().ActivePluginRailPage)
	}

	// 4. 有模态弹窗或浮层打开时，按 Esc 不得误关闭底层插件独立页。
	h.tester.MoveTo(ui.Point{X: 600, Y: 400})
	h.app.OpenSettings("")
	h.notifyAll()
	h.settle()
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != plug.pageKey {
		t.Fatalf("设置模态弹窗打开时按 Esc 不应关闭底层插件独立页，实际=%q", h.app.MainWindow().ActivePluginRailPage)
	}
	h.app.CloseSettings()
	h.notifyAll()
	h.settle()

	// 5. 无模态弹窗时按 Esc 退出插件独立页回到聊天，且不会误触发后台会话 stopCurrent。
	stopped := false
	h.app.Views[s1.ID].Cancel = func() { stopped = true }
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	h.app.Views[s1.ID].Cancel = nil
	if h.app.MainWindow().ActivePluginRailPage != "" {
		t.Fatalf("无模态弹窗时按 Esc 应退出插件独立页，实际=%q", h.app.MainWindow().ActivePluginRailPage)
	}
	if stopped {
		t.Fatal("按 Esc 退出插件独立页时不应误停止后台运行中的聊天轮次")
	}
	if h.tester.HasText("RAIL-PAGE-BODY:"+plug.pageKey) || !h.tester.HasText("主会话正文唯一标") {
		t.Fatalf("按 Esc 返回后应恢复原聊天内容，texts=%q", h.tester.Texts())
	}
	if h.tester.HasText(m.PanelTerminalSearchPlaceholder()) || h.tester.HasText(m.PanelTerminalSearchClose()) {
		t.Fatalf("返回对话页后隐藏终端的搜索栏必须保持关闭态，texts=%q", h.tester.Texts())
	}
}

func TestRailPageHostOpenSessionAndHotDisableFallback(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	plug := mountRailPageHostFixture(t, h, "com.test.railpage-lifecycle", "scheduled", "定时任务")

	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "会话一", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "会话一正文标"}}, Timestamp: now - 2000},
	})
	s2 := seedTestSession(t, h, "会话二", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "会话二正文标"}}, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载会话一", func() bool {
		v := h.app.Views[s1.ID]
		return v != nil && !v.Loading
	})
	h.settle()

	// 1. openSession 切到另一会话 s2 时自动清零 ActivePluginRailPage 并回到聊天。
	h.app.actions.OpenRailPage(plug.pageKey)
	h.applyUntil("前置应处于插件独立页", func() bool {
		h.tester.Frame()
		return h.tester.HasText("RAIL-PAGE-BODY:" + plug.pageKey)
	})
	h.app.sessions.OpenSession(s2.ID)
	h.applyUntil("加载会话二", func() bool {
		v := h.app.Views[s2.ID]
		return v != nil && !v.Loading
	})
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != "" || h.app.CurrentID != s2.ID {
		t.Fatalf("openSession(s2) 应退出插件独立页并打开 s2：page=%q cur=%q", h.app.MainWindow().ActivePluginRailPage, h.app.CurrentID)
	}
	if !h.tester.HasText("会话二正文标") || h.tester.HasText("RAIL-PAGE-BODY:"+plug.pageKey) {
		t.Fatalf("openSession(s2) 后应展示会话二聊天内容，texts=%q", h.tester.Texts())
	}

	// 2. openSession 重新打开当前同会话 s2 时也必须自动清零 ActivePluginRailPage 回到聊天。
	h.app.actions.OpenRailPage(plug.pageKey)
	h.settle()
	h.app.sessions.OpenSession(s2.ID)
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != "" || !h.tester.HasText("会话二正文标") {
		t.Fatalf("openSession 打开同会话时同样应退出插件独立页：page=%q", h.app.MainWindow().ActivePluginRailPage)
	}

	// 3. 插件热停用时自动清零 ActivePluginRailPage、移除活动栏入口并平滑回退聊天。
	h.app.actions.OpenRailPage(plug.pageKey)
	h.applyUntil("前置应已渲染插件独立页", func() bool {
		h.tester.Frame()
		return h.tester.HasText("RAIL-PAGE-BODY:" + plug.pageKey)
	})
	plug.enabled = false
	plug.adapter.InvalidateCatalogCache()
	h.app.actions.ReconcileActiveRailPage()
	h.app.PluginsSignals().BumpCatalog()
	notifyTestChatSignals(&h.app.App)
	h.notifyAll()
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != "" {
		t.Fatalf("插件热停用后应自动清零 ActivePluginRailPage，实际=%q", h.app.MainWindow().ActivePluginRailPage)
	}
	if h.tester.HasText("RAIL-PAGE-BODY:" + plug.pageKey) {
		t.Fatalf("插件热停用后不应残留旧插件页内容，texts=%q", h.tester.Texts())
	}
	if _, found := h.tester.Find("定时任务"); found {
		t.Fatal("插件热停用后活动栏入口应立即消失")
	}
	if !h.tester.HasText("会话二正文标") {
		t.Fatalf("插件热停用回退后应恢复聊天正文，texts=%q", h.tester.Texts())
	}

	// 4. 热重启插件后经命令面板重新进入，并切暗黑主题渲染独立页无崩溃。
	plug.enabled = true
	plug.adapter.InvalidateCatalogCache()
	h.app.PluginsSignals().BumpCatalog()
	h.notifyAll()
	h.settle()
	if err := h.tester.Click("搜索"); err != nil {
		t.Fatalf("点击顶栏「搜索」失败: %v", err)
	}
	h.settle()
	h.tester.Type("定时任务")
	h.settle()
	if err := h.tester.Click("定时任务"); err != nil {
		t.Fatalf("重新启用后经命令面板点击「定时任务」失败: %v", err)
	}
	h.tester.SetDark(true)
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != plug.pageKey || !h.tester.HasText("RAIL-PAGE-BODY:"+plug.pageKey) {
		t.Fatalf("热重启并切暗黑主题后插件独立页应正常渲染：page=%q", h.app.MainWindow().ActivePluginRailPage)
	}
}

func TestCloseCompactSidebarDrawerOutsideWindowDoesNotPanic(t *testing.T) {
	a := newApp(t.TempDir(), nil, prefs.DefaultPreferences(), nil)
	t.Cleanup(a.close)
	a.SidebarOpen = true
	a.closeCompactSidebarDrawer()
	if !a.SidebarOpen {
		t.Fatal("窗外无主窗尺寸信息时应安全返回并保持 SidebarOpen")
	}
}
