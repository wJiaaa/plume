package shell

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
)

func openPreviewTabs(t *testing.T, h *harness, names ...string) []*panelTab {
	t.Helper()
	dir := t.TempDir()
	out := make([]*panelTab, 0, len(names))
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("package demo\n// "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		h.app.openFilePreview(nil, p)
		out = append(out, h.app.ActivePanelTab())
	}
	h.settle()
	return out
}

func TestSidePanelHeaderLayoutAndRightActionPartition(t *testing.T) {
	h := newHarness(t)
	h.settle()

	openPreviewTabs(t, h, "alpha.go")

	tabRect, ok := h.tester.Find("alpha.go")
	if !ok {
		t.Fatal("找不到 alpha.go 标签")
	}
	addRect, ok := h.tester.Find("添加面板")
	if !ok {
		t.Fatal("找不到 + 添加面板按钮")
	}
	popRect, ok := h.tester.Find("在独立窗口中打开")
	if !ok {
		t.Fatal("找不到弹出独立窗口按钮")
	}
	fullRect, ok := h.tester.Find("全屏")
	if !ok {
		t.Fatal("找不到全屏按钮")
	}
	toggleRect, ok := h.tester.Find("收起面板")
	if !ok {
		t.Fatal("找不到右上角收起面板开关")
	}

	assertNear(t, "+ 按钮宽度", addRect.W, 22)
	assertNear(t, "弹出按钮宽度", popRect.W, 20)
	assertNear(t, "全屏按钮宽度", fullRect.W, 20)

	// 1. + 紧跟在标签后面，右侧弹出与全屏按钮通过弹性留白靠右贴近收起面板开关。
	if gap := addRect.X - (tabRect.X + tabRect.W); gap < 0 || gap > 32 {
		t.Fatalf("+ 按钮应紧跟标签条右侧：tab=%v add=%v", tabRect, addRect)
	}
	if spacerW := popRect.X - (addRect.X + addRect.W); spacerW < 100 {
		t.Fatalf("标签很少时 + 与右端操作区之间应保留弹性拖拽留白：add=%v pop=%v", addRect, popRect)
	}
	assertNear(t, "弹出与全屏按钮间距 2px", fullRect.X-(popRect.X+popRect.W), 2)
	if rightGap := toggleRect.X - (fullRect.X + fullRect.W); rightGap < 4 || rightGap > 10 {
		t.Fatalf("全屏按钮应紧挨右上角面板开关左侧：full=%v toggle=%v", fullRect, toggleRect)
	}

	// 2. 点击标签最左缘内边距也能稳定选中该标签，不存在左缘死区。
	openPreviewTabs(t, h, "beta.go")
	if panelTabLabel(h.app.ActivePanelTab()) != "beta.go" {
		t.Fatalf("当前应激活 beta.go，实际 %q", panelTabLabel(h.app.ActivePanelTab()))
	}
	alphaRect, ok := h.tester.Find("alpha.go")
	if !ok {
		t.Fatal("找不到 alpha.go 标签")
	}
	h.tester.ClickAt(alphaRect.X+2, alphaRect.Y+alphaRect.H/2)
	h.tester.Frame()
	if panelTabLabel(h.app.ActivePanelTab()) != "alpha.go" {
		t.Fatalf("点击标签左缘内边距应选中 alpha.go，实际 %q", panelTabLabel(h.app.ActivePanelTab()))
	}

	// 3. 溢出多标签时，右端操作按钮位置纹丝不动，+ 按钮不会被挤出容器且标签条产生横向滚动量。
	openPreviewTabs(t, h,
		"0001-directory-layout.md",
		"0002-plugin-runtime.go",
		"0003-markdown-renderer.go",
		"0004-session-persistence.go",
	)
	popAfter, ok := h.tester.Find("在独立窗口中打开")
	if !ok {
		t.Fatal("多标签溢出后弹出按钮丢失")
	}
	fullAfter, ok := h.tester.Find("全屏")
	if !ok {
		t.Fatal("多标签溢出后全屏按钮丢失")
	}
	addAfter, ok := h.tester.Find("添加面板")
	if !ok {
		t.Fatal("多标签溢出后 + 按钮丢失")
	}
	assertNear(t, "溢出后弹出按钮横坐标不变", popAfter.X, popRect.X)
	assertNear(t, "溢出后全屏按钮横坐标不变", fullAfter.X, fullRect.X)
	if addAfter.X+addAfter.W > popAfter.X-3 {
		t.Fatalf("溢出后 + 按钮不应压到右侧操作区：add=%v pop=%v", addAfter, popAfter)
	}
	if h.app.PanelTabScroll.MaxX <= 20 {
		t.Fatalf("6 个长标签在默认面板宽下应产生横向溢出：MaxX=%v", h.app.PanelTabScroll.MaxX)
	}
}

func TestSidePanelTabsPlainWheelAutoRevealAndMiddleClickClose(t *testing.T) {
	h := newHarness(t)
	h.settle()

	tabs := openPreviewTabs(t, h,
		"file-one-longname.go",
		"file-two-longname.go",
		"file-three-longname.go",
		"file-four-longname.go",
		"file-five-longname.go",
		"file-six-longname.go",
	)
	if h.app.PanelTabScroll.MaxX <= 50 {
		t.Fatalf("前置条件失败：标签条未发生足够横向溢出 MaxX=%v", h.app.PanelTabScroll.MaxX)
	}

	// 1. 新开的最后一个标签处于激活态，应自动滚入视野（X > 0）。
	if h.app.PanelTabScroll.X <= 0 {
		t.Fatalf("新增并激活末尾标签后应自动向右滚入视野，实际 X=%v MaxX=%v", h.app.PanelTabScroll.X, h.app.PanelTabScroll.MaxX)
	}

	// 2. 切回第一个标签时，自动滚回左端视野。
	h.app.selectPanelTab(nil, tabs[0].Id)
	h.settle()
	if h.app.PanelTabScroll.X > 1 {
		t.Fatalf("切换到首标签后应自动滚回最左端，实际 X=%v", h.app.PanelTabScroll.X)
	}

	// 3. 普通鼠标垂直滚轮（不按 Shift）直接横向滚动标签条；Ctrl+滚轮与 Shift+滚轮不重复拦截。
	firstRect, ok := h.tester.Find("file-one-longname.go")
	if !ok {
		t.Fatal("找不到首标签")
	}
	if h.app.handlePanelTabScrollInput(ui.InputEvent{Kind: ui.InputScroll, DY: 90, Mods: ui.Ctrl, Time: h.tester.Now()}, false) {
		t.Fatal("Ctrl+滚轮应放行给缩放，不应被标签条消费")
	}
	if h.app.handlePanelTabScrollInput(ui.InputEvent{Kind: ui.InputScroll, DY: 90, Mods: ui.Shift, Time: h.tester.Now()}, false) {
		t.Fatal("Shift+滚轮应放行给 MyGo 原生横滚，避免重复滚动")
	}
	wheelX, wheelY := firstRect.X+20, firstRect.Y+firstRect.H/2
	h.tester.Move(wheelX, wheelY)
	h.tester.Wheel(wheelX, wheelY, 0, 90)
	h.tester.Advance(300 * time.Millisecond)
	scrolledX := h.app.PanelTabScroll.X
	if scrolledX <= 20 {
		t.Fatalf("普通垂直滚轮应直接横向滚动标签条，实际 X=%v", scrolledX)
	}

	// 4. 后续帧重建不应强制把用户手动滚走的滚动条拉回当前标签。
	h.tester.Frame()
	h.tester.Frame()
	assertNear(t, "手动滚走后不应被强行拉回", h.app.PanelTabScroll.X, scrolledX)

	// 5. 触摸板原生横向滚动后的 250ms 窗口内，垂直分量不重复叠加；滚回 0 以便中键测试首标签。
	h.tester.Scroll(wheelX, wheelY, 15, 0)
	afterNativeX := h.app.PanelTabScroll.X
	h.tester.Scroll(wheelX, wheelY, 0, 40)
	assertNear(t, "触摸板横划窗口内垂直抖动不应叠加横滚", h.app.PanelTabScroll.X, afterNativeX)

	h.tester.Advance(300 * time.Millisecond)
	h.tester.Wheel(wheelX, wheelY, 0, -500)
	h.tester.Advance(300 * time.Millisecond)
	if h.app.PanelTabScroll.X > 1 {
		t.Fatalf("反向滚轮应滚回左端，实际 X=%v", h.app.PanelTabScroll.X)
	}

	// 6. 中键按下后拖出标签再松开不应关闭标签；在标签内完成中键点击应关闭该标签。
	secondRect, ok := h.tester.Find("file-two-longname.go")
	if !ok {
		t.Fatal("找不到第二个标签")
	}
	midX, midY := secondRect.X+secondRect.W/2, secondRect.Y+secondRect.H/2
	h.tester.PressButton(2, midX, midY)
	h.tester.Move(midX, midY+120)
	h.tester.ReleaseButton(2, midX, midY+120)
	h.tester.Frame()
	if len(h.app.PanelTabs) != 6 {
		t.Fatalf("中键拖出标签外松开不应关闭标签，当前 tabs=%d", len(h.app.PanelTabs))
	}

	h.tester.PressButton(2, midX, midY)
	h.tester.ReleaseButton(2, midX, midY)
	h.settle()
	if len(h.app.PanelTabs) != 5 {
		t.Fatalf("中键点击标签应关闭该标签，期望 5 个，实际 %d", len(h.app.PanelTabs))
	}
	for _, tab := range h.app.PanelTabs {
		if tab.Id == tabs[1].Id {
			t.Fatal("被中键关闭的 file-two-longname.go 仍残留在标签列表中")
		}
	}
}

func TestSidePanelFullScreenEscapeAndPerSessionLifecycle(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.settle()

	// 先创建两个会话用于校验按会话隔离的全屏状态。
	now := time.Now().UnixMilli()
	s1 := seedTestSession(t, h, "全屏会话 A", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "会话 A"}}, Timestamp: now - 2000},
	})
	s2 := seedTestSession(t, h, "全屏会话 B", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "会话 B"}}, Timestamp: now - 1000},
	})
	h.app.openSession(s1.ID)
	h.applyUntil("加载 A", func() bool { return !h.app.CurrentView().Loading })
	h.settle()

	openPreviewTabs(t, h, "fullscreen.go")

	// 1. 点击全屏：隐藏对话主区，面板顶栏铺满工作区且按钮切换为「退出全屏」。
	if err := h.tester.Click("全屏"); err != nil {
		t.Fatalf("点击全屏失败：%v", err)
	}
	h.settle()
	if !h.app.PanelHeader.Maximized {
		t.Fatal("点击全屏后 panelHeader.maximized 应为 true")
	}
	if _, ok := h.tester.Find("退出全屏"); !ok {
		t.Fatal("全屏后按钮应切换为「退出全屏」")
	}
	if _, ok := h.tester.Find("发消息"); ok {
		t.Fatal("全屏模式下对话主区输入框应隐藏")
	}
	// 全屏时右侧面板调宽热区禁用。
	panelDividerX := float32(1240) - kit.CardInset - normalizePanelWidth(h.app.Prefs.PanelWidth)
	h.tester.Move(panelDividerX, 300)
	if h.tester.Cursor() == ui.CursorResizeColumn {
		t.Fatal("全屏模式下不应触发分栏调宽光标")
	}

	// 2. macOS 下全屏并收起侧栏时，顶行左侧自动避让左上角红绿灯与导航按钮，不重叠。
	if runtime.GOOS == "darwin" {
		h.tester.Key(ui.Cmd, ui.KeyB)
		h.settle()
		tabRect, ok := h.tester.Find("fullscreen.go")
		if !ok {
			t.Fatal("收起侧栏后找不到全屏标签")
		}
		sidebarToggle, ok := h.tester.Find("展开侧边栏 (⌘B)")
		if !ok {
			t.Fatal("找不到左上角展开侧边栏按钮")
		}
		if tabRect.X < sidebarToggle.X+sidebarToggle.W+6 {
			t.Fatalf("全屏且侧栏收起时标签应避开左上角导航栏：tab=%v toggle=%v", tabRect, sidebarToggle)
		}
		h.tester.Key(ui.Cmd, ui.KeyB)
		h.settle()
	}

	// 3. 切到会话 B 时不串用会话 A 的全屏态，切回会话 A 恢复全屏。
	h.app.openSession(s2.ID)
	h.settle()
	if h.app.PanelHeader.Maximized || h.app.PanelOpen {
		t.Fatalf("切到会话 B 后应独立为非全屏收起态：open=%v max=%v", h.app.PanelOpen, h.app.PanelHeader.Maximized)
	}
	h.app.openSession(s1.ID)
	h.settle()
	if !h.app.PanelOpen || !h.app.PanelHeader.Maximized {
		t.Fatalf("切回会话 A 后应恢复全屏态：open=%v max=%v", h.app.PanelOpen, h.app.PanelHeader.Maximized)
	}

	// 4. 在非终端全屏面板中按 Esc 退出全屏，恢复对话主区。
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.PanelHeader.Maximized || !h.app.PanelOpen {
		t.Fatalf("按 Esc 应退出全屏并保持面板打开：open=%v max=%v", h.app.PanelOpen, h.app.PanelHeader.Maximized)
	}
	if _, ok := h.tester.Find("全屏"); !ok {
		t.Fatal("退出全屏后应恢复「全屏」按钮")
	}

	// 5. 终端全屏且焦点在终端 PTY 时，按 Esc 交给终端而不强制退出全屏。
	h.app.addTerminalTab(nil)
	h.settle()
	if err := h.tester.Click("全屏"); err != nil {
		t.Fatalf("终端标签点击全屏失败：%v", err)
	}
	h.settle()
	// 点击终端正文区域聚焦 PTY。
	h.tester.ClickAt(600, 360)
	h.tester.Frame()
	h.tester.Key(0, ui.KeyEscape)
	h.tester.Frame()
	if !h.app.PanelHeader.Maximized {
		t.Fatal("焦点在终端 PTY 内时按 Esc 不应抢占并退出全屏")
	}

	// 6. 全屏状态下点击「收起面板」应收起并重置全屏态，再次打开回到分栏模式。
	if err := h.tester.Click("收起面板"); err != nil {
		t.Fatalf("点击收起面板失败：%v", err)
	}
	h.settle()
	if h.app.PanelOpen || h.app.PanelHeader.Maximized {
		t.Fatalf("收起面板应重置全屏态：open=%v max=%v", h.app.PanelOpen, h.app.PanelHeader.Maximized)
	}
	if err := h.tester.Click("打开面板"); err != nil {
		t.Fatalf("重新打开面板失败：%v", err)
	}
	h.settle()
	if !h.app.PanelOpen || h.app.PanelHeader.Maximized {
		t.Fatalf("重新打开后应回到常规分栏态：open=%v max=%v", h.app.PanelOpen, h.app.PanelHeader.Maximized)
	}

	// 7. 窄窗（< compactWindowWidth）下隐藏全屏按钮，拉宽后重新显示。
	h.tester.SetSize(int(kit.CompactWindowWidth)-60, 760)
	h.tester.Frame()
	if _, ok := h.tester.Find("全屏"); ok {
		t.Fatal("窄窗模式下不应显示全屏按钮")
	}
	h.tester.SetSize(1240, 760)
	h.tester.Frame()
	if _, ok := h.tester.Find("全屏"); !ok {
		t.Fatal("恢复宽窗后应重新显示全屏按钮")
	}
}
