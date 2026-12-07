package shell

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func dumpShortcutShot(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := os.Getenv("PLUME_DUMP_SHORTCUTS_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatalf("创建截图文件失败: %v", err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, h.tester.Image()); err != nil {
		t.Fatalf("编码截图失败: %v", err)
	}
}

func TestSidebarShortcutsFullShellInteractionsAndVisualStates(t *testing.T) {
	h := newSplitE2EHarness(t)
	h.app.setGateway(testGateway)
	h.app.SidebarOpen = true
	h.tester.SetSize(1240, 760)
	h.tester.SetLocale("zh-Hans")

	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "定制侧栏体验讨论", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "帮我把侧栏自定义改为长按或右键呼出，加号放顶部且防菜单跳动。"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已升级为静息零干扰导航，长按蓄力或右键菜单进入编辑态，顶部圆角虚线加号与右侧浮层位置纹丝不动，增删条目支持丝滑进退场动效。"}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载测试会话", func() bool {
		v := h.app.Views[s1.ID]
		return v != nil && !v.Loading
	})
	h.settle()

	// 态 1：浅色静息悬停态——鼠标滑在「画廊」上，绝不弹出虚线「+」或单行「×」，极度清爽。
	galRect, ok := h.tester.Find("画廊")
	if !ok {
		t.Fatal("默认侧栏应展示「画廊」")
	}
	h.tester.Move(galRect.X+30, galRect.Y+galRect.H/2)
	h.tester.Advance(300 * time.Millisecond)
	h.settle()
	if _, ok := h.tester.Find("自定义侧栏功能"); ok {
		t.Fatal("平时悬停快捷区不应展开虚线「+」槽")
	}
	if _, ok := h.tester.Find("从侧栏移出 画廊"); ok {
		t.Fatal("平时悬停快捷项不应露出「×」按钮")
	}
	dumpShortcutShot(t, h, "01_light_idle_hover_clean")

	// 态 2：长按「画廊」蓄力中（约 280ms），展示底部柔和强调色蓄力进度细线。
	gx, gy := galRect.X+30, galRect.Y+galRect.H/2
	h.tester.Press(gx, gy)
	h.tester.Advance(280 * time.Millisecond)
	h.tester.Frame()
	dumpShortcutShot(t, h, "02_light_longpress_charge")

	// 继续按满 420ms 触发自定义编辑态与稳锚浮层，并松手。
	h.tester.Advance(180 * time.Millisecond)
	h.tester.Frame()
	h.tester.Release(gx, gy)
	h.settle()
	if !h.app.SessionList.Shortcuts.EditMode || !h.app.SessionList.Shortcuts.PickerOpen {
		t.Fatalf("长按满 420ms 应进入编辑态并弹出自定义浮层：edit=%v picker=%v", h.app.SessionList.Shortcuts.EditMode, h.app.SessionList.Shortcuts.PickerOpen)
	}

	// 态 4（先记下浮层位置并截 3/5 图）：顶部圆角虚线「+ 添加功能」「完成」位于所有快捷项上方 + 右侧浮层。
	pickerBefore, okP0 := h.tester.AccessByRole(ui.RoleDialog, "自定义侧栏功能")
	if !okP0 {
		t.Fatal("未找到自定义侧栏浮层")
	}
	dumpShortcutShot(t, h, "04_light_edit_picker_3of5")

	// 态 5：在浮层里连续添加「拉取请求」「SSH 主机」变成 5/5，验证右侧浮层 Y 坐标 0px 移动！
	if err := h.tester.Click("拉取请求 · 固定到侧栏"); err != nil {
		t.Fatalf("添加「拉取请求」失败: %v", err)
	}
	h.settle()
	if err := h.tester.Click("SSH 主机 · 固定到侧栏"); err != nil {
		t.Fatalf("添加「SSH 主机」失败: %v", err)
	}
	h.settle()
	pickerAfter, okP1 := h.tester.AccessByRole(ui.RoleDialog, "自定义侧栏功能")
	if !okP1 || math.Abs(float64(pickerAfter.Bounds.Y-pickerBefore.Bounds.Y)) > 0.5 {
		t.Fatalf("连续添加快捷项时右侧自定义浮层 Y 坐标不得跳动：before=%v after=%v", pickerBefore.Bounds.Y, pickerAfter.Bounds.Y)
	}
	dumpShortcutShot(t, h, "05_light_edit_picker_5of5_stable")

	// 态 6：按 Esc 关闭浮层后留在左侧编辑态（可拖拽重排、点 × 或点「完成」）。
	h.tester.Move(600, 420)
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.SessionList.Shortcuts.PickerOpen || !h.app.SessionList.Shortcuts.EditMode {
		t.Fatalf("按 Esc 应先关浮层并留在左侧编辑态：picker=%v edit=%v", h.app.SessionList.Shortcuts.PickerOpen, h.app.SessionList.Shortcuts.EditMode)
	}
	dumpShortcutShot(t, h, "06_light_edit_mode_only")

	// 再按一次 Esc 退出编辑态（且不误停会话或误关页面）。
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.SessionList.Shortcuts.EditMode {
		t.Fatal("无浮层时再按 Esc 应退出侧栏快捷编辑态")
	}

	// 态 3：右键「定时任务」弹出精致上下文菜单。
	if err := h.tester.RightClick("定时任务"); err != nil {
		t.Fatalf("右键「定时任务」失败: %v", err)
	}
	h.settle()
	if h.app.SessionList.Shortcuts.ContextMenu == nil || !h.tester.HasText("自定义快捷功能") {
		t.Fatalf("右键快捷项应弹出上下文菜单，texts=%q", h.tester.Texts())
	}
	dumpShortcutShot(t, h, "03_light_context_menu")
	h.tester.Key(0, ui.KeyEscape)
	h.settle()

	// 态 7：点击「插件市场」进入扩展中心，验证侧栏常驻 + 左侧激活强调色伸缩指示条 + 顶行面包屑对齐。
	if err := h.tester.Click("插件市场"); err != nil {
		t.Fatalf("点击「插件市场」失败: %v", err)
	}
	h.settle()
	if !h.app.AgentRuntime.SidebarNav.IsExtensions() || !h.app.SidebarOpen {
		t.Fatalf("点击插件市场应保持侧栏常驻并进入扩展中心：ext=%v open=%v", h.app.AgentRuntime.SidebarNav.IsExtensions(), h.app.SidebarOpen)
	}
	dumpShortcutShot(t, h, "07_light_extensions_active_pill")

	// 点回会话 + 验证左下角换肤与通知按钮仍完整可用。
	if err := h.tester.Click("定制侧栏体验讨论"); err != nil {
		t.Fatalf("点击历史会话返回聊天失败: %v", err)
	}
	h.settle()
	m := locales.In("zh-Hans")
	if err := h.tester.Click(m.RailNotifications()); err != nil {
		t.Fatalf("点击左下角通知按钮失败: %v", err)
	}
	h.settle()
	if !h.app.Overlays.NotifyMenuOpen {
		t.Fatal("点击左下角通知按钮应打开通知中心")
	}

	// 态 8：深色模式右键进入编辑态 + 稳锚自定义浮层 + 存在更新按钮。
	h.app.CloseTransientPopovers()
	h.app.Host.Upd.Status = state.UpdateReady
	h.app.Host.Upd.Version = "1.9.0"
	h.tester.SetDark(true)
	h.settle()
	if err := h.tester.RightClick("插件市场"); err != nil {
		t.Fatalf("深色模式下右键「插件市场」失败: %v", err)
	}
	h.settle()
	if err := h.tester.Click("自定义快捷功能"); err != nil {
		t.Fatalf("深色模式下点击右键菜单「自定义快捷功能」失败: %v", err)
	}
	h.settle()
	if pickRow, ok := h.tester.Find("定时任务 · 从侧栏移出"); ok {
		h.tester.Move(pickRow.X+40, pickRow.Y+pickRow.H/2)
		h.settle()
	}
	dumpShortcutShot(t, h, "08_dark_edit_picker_stable")
}
