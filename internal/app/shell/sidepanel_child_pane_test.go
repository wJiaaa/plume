// sidepanel_child_pane_test.go 验证侧边聊天与子智能体子窗格的划词引用、拖拽/粘贴/选文件附件发送，以及与主聊天的零污染隔离。
package shell

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	panelsidechat "plume/internal/app/panel/sidechat"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestSideChatOpenKeepsWelcomePosition(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")
	h.tester.Resize(1440, 880)
	mainSession := seedTestSession(t, h, "主会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "测试"}}, Timestamp: time.Now().UnixMilli()},
	})
	h.app.sessions.OpenSession(mainSession.ID)
	waitSessionLoaded(t, h, mainSession.ID)
	h.settle()
	if err := h.tester.Click("打开面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if err := h.tester.Click("侧边聊天"); err != nil {
		t.Fatal(err)
	}

	// 先不消费插件回调，保留点击后尚未绑定子会话的首帧。
	const subtitle = "围绕当前对话聊一聊"
	h.tester.Frame()
	initial, ok := h.tester.Find(subtitle)
	if !ok || len(h.app.Composer.VisibleChildPanes) != 0 {
		t.Fatal("首帧应显示欢迎提示，且不能提前挂载可写子窗格")
	}
	first := h.tester.Image()
	h.applyUntil("侧聊子窗格就绪", func() bool {
		h.tester.Frame()
		current, visible := h.tester.Find(subtitle)
		if !visible || absDiffF(initial.Y, current.Y) > 0.5 {
			t.Fatalf("侧聊欢迎提示在绑定过程中消失或跳动：首帧=%v，当前=%v", initial, current)
		}
		return len(h.app.Composer.VisibleChildPanes) == 1
	})
	h.settle()
	ready, ok := h.tester.Find(subtitle)
	panes := h.app.Composer.VisibleChildPanes
	if !ok || len(panes) != 1 || !panes[0].Composer.InputHandle.Valid() {
		t.Fatal("绑定后应同时显示欢迎提示和输入框")
	}
	if absDiffF(initial.Y, ready.Y) > 0.5 {
		t.Fatalf("侧聊输入框挂载时欢迎提示跳动：首帧 y=%.2f，绑定后 y=%.2f", initial.Y, ready.Y)
	}
	area := image.Rect(int(ready.X), int(ready.Y), int(ready.X+ready.W), int(ready.Y+ready.H))
	if changed := slotDiff(first, h.tester.Image(), area); changed != 0 {
		t.Fatalf("侧聊欢迎提示在绑定前后有 %d 个像素变化", changed)
	}
}

func TestSideChatSecondTabOpensWithLiveComposer(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")
	h.tester.Resize(1440, 880)

	mainSession := seedTestSession(t, h, "多侧聊主会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "主会话上下文"}}, Timestamp: time.Now().UnixMilli()},
	})
	h.app.sessions.OpenSession(mainSession.ID)
	waitSessionLoaded(t, h, mainSession.ID)
	h.settle()

	const subtitle = "围绕当前对话聊一聊"

	// 1. 打开第 1 个侧边聊天标签并等待子会话就绪，同时模拟该侧聊正在运行。
	panelframe.LaunchPanelKind(&h.app.panels.frame, statewf.PanelSideChat)
	h.applyUntil("第 1 个侧聊标签绑定真实子会话", func() bool {
		h.tester.Frame()
		return len(h.app.Composer.VisibleChildPanes) == 1 &&
			h.app.Composer.VisibleChildPanes[0].SessionID != "" &&
			h.app.Composer.VisibleChildPanes[0].Composer.InputHandle.Valid()
	})
	tab1, ok := h.activePanelTab()
	if !ok || tab1.Kind != string(statewf.PanelSideChat) {
		t.Fatalf("预期激活第 1 个侧聊标签，实际 ok=%v tab=%+v", ok, tab1)
	}
	firstChildID := h.app.Composer.VisibleChildPanes[0].SessionID
	sv1, _ := h.app.EnsureSessionView(firstChildID)
	sv1.Loading = false
	sv1.Cancel = func() {}
	sv1.Messages = []*statetranscript.ChatMessage{
		{Id: 1, Seq: 0, Mine: true, Text: "第 1 个侧聊提问", CreatedAt: time.Now()},
		{Id: 2, Seq: 1, Mine: false, Text: "第 1 个侧聊正在输出...", Done: false, CreatedAt: time.Now()},
	}
	h.app.SessionSignal(firstChildID).BumpLifecycle()
	h.settle()

	// 2. 通过面板启动入口再开第 2 个侧边聊天标签（框架分配去重键 side-chat:2），首帧与绑定后均不得白屏。
	panelframe.LaunchPanelKind(&h.app.panels.frame, statewf.PanelSideChat)
	h.tester.Frame()
	tab2, ok := h.activePanelTab()
	if !ok || tab2.ID == tab1.ID || tab2.Kind != string(statewf.PanelSideChat) {
		t.Fatalf("预期打开独立第 2 个侧聊标签，实际 ok=%v tab1=%+v tab2=%+v", ok, tab1, tab2)
	}
	if _, visible := h.tester.Find(subtitle); !visible {
		t.Fatalf("第 2 个侧聊标签（key=%q）首帧白屏，未渲染空态引导文案 %q；当前画面=%q", tab2.Key, subtitle, h.tester.Texts())
	}
	h.applyUntil("第 2 个侧聊标签绑定独立真实子会话并挂载输入框", func() bool {
		h.tester.Frame()
		return len(h.app.Composer.VisibleChildPanes) == 1 &&
			h.app.Composer.VisibleChildPanes[0].SessionID != "" &&
			h.app.Composer.VisibleChildPanes[0].SessionID != firstChildID &&
			h.app.Composer.VisibleChildPanes[0].Composer.InputHandle.Valid()
	})
	secondChildID := h.app.Composer.VisibleChildPanes[0].SessionID

	// 3. 通过窗格快捷键 ⌥⌘N 再开第 3 个侧聊标签，验证同样能独立建会话并渲染。
	h.tester.Key(ui.Cmd|ui.Alt, ui.KeyN)
	h.applyUntil("第 3 个侧聊标签绑定独立真实子会话并挂载输入框", func() bool {
		h.tester.Frame()
		tab, ok := h.activePanelTab()
		return ok && tab.ID != tab1.ID && tab.ID != tab2.ID &&
			len(h.app.Composer.VisibleChildPanes) == 1 &&
			h.app.Composer.VisibleChildPanes[0].SessionID != "" &&
			h.app.Composer.VisibleChildPanes[0].SessionID != firstChildID &&
			h.app.Composer.VisibleChildPanes[0].SessionID != secondChildID &&
			h.app.Composer.VisibleChildPanes[0].Composer.InputHandle.Valid()
	})

	// 4. 切回第 1 个侧聊标签，确认原运行中子会话完好无损。
	h.app.panelCtrl.Select(tab1.ID)
	h.applyUntil("切回第 1 个侧聊标签恢复原会话", func() bool {
		h.tester.Frame()
		return len(h.app.Composer.VisibleChildPanes) == 1 &&
			h.app.Composer.VisibleChildPanes[0].SessionID == firstChildID
	})
	if !h.tester.HasText("第 1 个侧聊正在输出...") {
		t.Fatalf("切回第 1 个侧聊标签后未恢复原消息流，画面=%q", h.tester.Texts())
	}
	if got := h.tester.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := h.tester.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在构建期写信号告警：%v", got)
	}
	if got := h.tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态 Effect 告警：%v", got)
	}
}

func TestSideChatSelectionQuotePopoverAndIsolation(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})

	now := time.Now().UnixMilli()
	mainSess := seedTestSession(t, h, "主会话划词隔离", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "主会话提问正文"}}, Timestamp: now - 4000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "主会话回复正文，用于验证外部点击收起。"}}, StopReason: llm.StopDone, Timestamp: now - 3000},
	})
	h.app.sessions.OpenSession(mainSess.ID)
	waitSessionLoaded(t, h, mainSess.ID)
	h.settle()

	// 打开右侧「侧边聊天」面板并确保挂载可写子窗格。
	h.tester.Key(ui.Cmd|ui.Alt, ui.KeyS)
	h.settle()
	h.app.nativeCollab.OpenSideChatSession(mainSess.ID, "")
	h.applyUntil("侧边聊天面板就绪并挂载可写子窗格", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		tab, ok := h.activePanelTab()
		return h.app.panelCtrl.IsPanelOpen() && ok &&
			tab.Kind == string(statewf.PanelSideChat) &&
			len(h.app.Composer.VisibleChildPanes) == 1 &&
			h.app.Composer.VisibleChildPanes[0].PaneRect.W > 0 &&
			h.app.Composer.VisibleChildPanes[0].SessionID != ""
	})
	sidePane := h.app.Composer.VisibleChildPanes[0]
	sideSID := sidePane.SessionID

	// 向侧边聊天子会话写入一轮真实问答。
	sideUserLine := "侧边聊天用户提问内容"
	sideReplyLine := "侧边聊天助手回复的关键结论用于划词引用测试。"
	sv, _ := h.app.EnsureSessionView(sideSID)
	sv.Loading = false
	sv.Messages = []*statetranscript.ChatMessage{
		{Id: 1, Seq: 0, Mine: true, Text: sideUserLine, CreatedAt: time.Now().Add(-2 * time.Second)},
		{Id: 2, Seq: 1, Mine: false, Text: sideReplyLine, Done: true, CreatedAt: time.Now().Add(-time.Second)},
	}
	h.app.PanelSignals().BumpFrame()
	h.app.SessionSignal(sideSID).BumpLifecycle()
	h.settle()

	// 1. 拖选侧边聊天助手回复文字：松手后必须弹出「引用到输入框」，且不得出现套娃按钮「在侧边聊天中提问」。
	replyRect, ok := h.tester.Find(sideReplyLine)
	if !ok {
		t.Fatalf("找不到侧边聊天助手回复，画面=%q", h.tester.Texts())
	}
	dragY := replyRect.Y + replyRect.H/2
	h.tester.Press(ui.Point{X: replyRect.X + 8, Y: dragY}, 0)
	h.tester.MoveTo(ui.Point{X: replyRect.X + min(replyRect.W-8, 120), Y: dragY})
	h.tester.Frame()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("侧边聊天拖拽尚未松手时不应提前弹出引用浮条")
	}
	h.tester.Release(ui.Point{X: replyRect.X + min(replyRect.W-8, 120), Y: dragY})
	h.tester.Frame()

	quoteBtn, ok := h.tester.Find("引用到输入框")
	if !ok {
		t.Fatalf("侧边聊天划词松手后未弹出「引用到输入框」浮条：replyRect=%+v selQuote=%+v", replyRect, sv.SelQuote)
	}
	if h.tester.HasText("在侧边聊天中提问") {
		t.Fatal("侧边聊天子窗格划词浮条不应套娃展示「在侧边聊天中提问」")
	}
	if quoteBtn.X < sidePane.PaneRect.X-2 || quoteBtn.X+quoteBtn.W > sidePane.PaneRect.X+sidePane.PaneRect.W+2 {
		t.Fatalf("侧边聊天引用浮条应保持在侧边栏列内：quoteBtn=%+v sideRect=%+v", quoteBtn, sidePane.PaneRect)
	}

	// 点击「引用到输入框」：写入侧边聊天输入框，不污染主聊天，浮条立刻收起。
	if err := h.tester.Click("引用到输入框"); err != nil {
		t.Fatalf("点击侧边聊天「引用到输入框」失败：%v", err)
	}
	h.settle()
	if len(h.app.Composer.Quotes) != 0 {
		t.Fatalf("侧边聊天引用绝不能污染主聊天输入框：mainQuotes=%+v", h.app.Composer.Quotes)
	}
	if len(sidePane.Composer.Quotes) != 1 || sidePane.Composer.Quotes[0].From != "assistant" || strings.TrimSpace(sidePane.Composer.Quotes[0].Text) == "" {
		t.Fatalf("侧边聊天输入框应收到 1 条 assistant 引用：got=%+v", sidePane.Composer.Quotes)
	}
	if h.tester.HasText("引用到输入框") {
		t.Fatal("点击引用后侧边聊天浮条应立即收起")
	}

	// 2. 拖选侧边聊天用户气泡文字：来源应记为 user。
	userRect, ok := h.tester.Find(sideUserLine)
	if !ok {
		t.Fatalf("找不到侧边聊天用户气泡，画面=%q", h.tester.Texts())
	}
	userY := userRect.Y + userRect.H/2
	h.tester.Press(ui.Point{X: userRect.X + 8, Y: userY}, 0)
	h.tester.MoveTo(ui.Point{X: userRect.X + min(userRect.W-8, 100), Y: userY})
	h.tester.Frame()
	h.tester.Release(ui.Point{X: userRect.X + min(userRect.W-8, 100), Y: userY})
	h.tester.Frame()
	if !h.tester.HasText("引用到输入框") {
		t.Fatalf("侧边聊天用户气泡划词松手后应弹出浮条：selQuote=%+v", sv.SelQuote)
	}
	if err := h.tester.Click("引用到输入框"); err != nil {
		t.Fatalf("点击侧边聊天用户气泡引用按钮失败：%v", err)
	}
	h.settle()
	if len(sidePane.Composer.Quotes) != 2 || sidePane.Composer.Quotes[1].From != "user" {
		t.Fatalf("侧边聊天用户气泡引用应标记为 user：got=%+v", sidePane.Composer.Quotes)
	}

	// 3. 再次在侧边聊天划词弹出浮条后，点击主聊天区域应立刻收起侧边聊天浮条。
	h.tester.Press(ui.Point{X: replyRect.X + 8, Y: dragY}, 0)
	h.tester.MoveTo(ui.Point{X: replyRect.X + min(replyRect.W-8, 100), Y: dragY})
	h.tester.Frame()
	h.tester.Release(ui.Point{X: replyRect.X + min(replyRect.W-8, 100), Y: dragY})
	h.tester.Frame()
	if !h.tester.HasText("引用到输入框") {
		t.Fatal("二次拖选侧边聊天回复后应再次弹出浮条")
	}
	mainRect, ok := h.tester.Find("主会话回复正文，用于验证外部点击收起。")
	if !ok {
		t.Fatalf("找不到主会话回复正文，画面=%q", h.tester.Texts())
	}
	h.tester.ClickAt(ui.Point{X: mainRect.X + 10, Y: mainRect.Y + mainRect.H/2})
	h.tester.Frame()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("点击侧边聊天外部区域后应立刻收起其划词浮条")
	}

	// 4. 再次弹出后调用 MainWindow().CloseTransientPopovers() 也应关闭子窗格划词浮条。
	h.tester.Press(ui.Point{X: replyRect.X + 8, Y: dragY}, 0)
	h.tester.MoveTo(ui.Point{X: replyRect.X + min(replyRect.W-8, 100), Y: dragY})
	h.tester.Frame()
	h.tester.Release(ui.Point{X: replyRect.X + min(replyRect.W-8, 100), Y: dragY})
	h.tester.Frame()
	if !h.tester.HasText("引用到输入框") {
		t.Fatal("拖选侧边聊天回复后应弹出浮条")
	}
	h.app.MainWindow().CloseTransientPopovers()
	h.tester.Frame()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("CloseTransientPopovers 应同步收起子窗格划词浮条")
	}

	if got := h.tester.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := h.tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态 Effect 告警：%v", got)
	}
}

func findAccessInfoWithin(t *ui.Tester, label string, container ui.Rect) (ui.AccessInfo, bool) {
	for _, info := range t.AccessAll() {
		if info.Name != label || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			continue
		}
		cx := info.Bounds.X + info.Bounds.W/2
		cy := info.Bounds.Y + info.Bounds.H/2
		if cx >= container.X && cx <= container.X+container.W && cy >= container.Y && cy <= container.Y+container.H {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func findAccessBoundsWithin(t *ui.Tester, label string, container ui.Rect) (ui.Rect, bool) {
	info, ok := findAccessInfoWithin(t, label, container)
	return info.Bounds, ok
}

func TestSidePanelAttachmentsSideChatDragPasteDialogAndSend(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")

	workDir := t.TempDir()
	codePath := filepath.Join(workDir, "side_note.go")
	if err := os.WriteFile(codePath, []byte("package side\nfunc Hi() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dialogPath := filepath.Join(workDir, "picked.md")
	if err := os.WriteFile(dialogPath, []byte("# picked doc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clipFilePath := filepath.Join(workDir, "finder_copy.txt")
	if err := os.WriteFile(clipFilePath, []byte("copied from finder\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UnixMilli()
	mainSess := seedTestSession(t, h, "主开发会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "主会话上下文"}}, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(mainSess.ID)
	waitSessionLoaded(t, h, mainSess.ID)
	h.settle()

	// 打开右侧「侧边聊天」面板（⌥⌘S）并激活新侧聊标签页，验证 ModeChild 可写子窗格挂载。
	h.tester.Key(ui.Cmd|ui.Alt, ui.KeyS)
	h.settle()
	h.app.nativeCollab.OpenSideChatSession(mainSess.ID, "")
	h.applyUntil("纯契约 side-chat 面板就绪并挂载可写子窗格", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		tab, ok := h.activePanelTab()
		return h.app.panelCtrl.IsPanelOpen() && ok &&
			tab.Kind == string(statewf.PanelSideChat) &&
			len(h.app.Composer.VisibleChildPanes) == 1 &&
			h.app.Composer.VisibleChildPanes[0].PaneRect.W > 0
	})
	sidePane := h.app.Composer.VisibleChildPanes[0]

	// 1. 元素级拖拽文件到侧边聊天区：落入 sidePane，主聊天零污染，焦点落在侧边聊天输入框。
	dropX := sidePane.PaneRect.X + sidePane.PaneRect.W/2
	dropY := sidePane.PaneRect.Y + sidePane.PaneRect.H/2
	if !h.tester.DropFiles(ui.Point{X: dropX, Y: dropY}, codePath) {
		t.Fatalf("拖拽文件到侧边聊天 (%.1f, %.1f) 应被子窗格消费", dropX, dropY)
	}
	h.settle()
	if len(h.app.Composer.Attachments) != 0 || h.app.Composer.Input != "" {
		t.Fatalf("拖拽到侧边聊天绝不能污染主聊天输入框，mainAtts=%d mainInput=%q", len(h.app.Composer.Attachments), h.app.Composer.Input)
	}
	if len(sidePane.Composer.Attachments) != 1 || sidePane.Composer.Attachments[0].Name != "side_note.go" {
		t.Fatalf("侧边聊天应挂载 side_note.go，got=%+v", sidePane.Composer.Attachments)
	}
	if !strings.Contains(sidePane.Composer.Input, "【side_note.go】") {
		t.Fatalf("侧边聊天输入框应插入内联芯片占位符，got=%q", sidePane.Composer.Input)
	}

	// 2. 聚焦侧边聊天输入框并 Cmd+V 粘贴图片：落入 sidePane，不污染主聊天。
	pngBytes := makeTinyPNG(t)
	h.app.Host.ReadClipboardFiles = nil
	h.app.Host.ReadClipboardImage = func() []byte { return pngBytes }
	h.tester.Key(ui.Cmd, ui.KeyV)
	h.settle()
	if len(h.app.Composer.Attachments) != 0 {
		t.Fatalf("在侧边聊天按 Cmd+V 粘贴图片不应写入主聊天，mainAtts=%d", len(h.app.Composer.Attachments))
	}
	if len(sidePane.Composer.Attachments) != 2 || !sidePane.Composer.Attachments[1].IsImage {
		t.Fatalf("侧边聊天应新增 1 张剪贴板图片附件，got=%+v", sidePane.Composer.Attachments)
	}

	// 3. 访达文件优先于 TIFF 图标：同时有 ReadClipboardFiles 与 ReadClipboardImage 时按文件挂载，不误贴图标图片。
	h.app.Host.ReadClipboardFiles = func() ([]string, error) { return []string{clipFilePath}, nil }
	h.app.Host.ReadClipboardImage = func() []byte { return pngBytes }
	h.tester.Key(ui.Cmd, ui.KeyV)
	h.settle()
	if len(sidePane.Composer.Attachments) != 3 {
		t.Fatalf("侧边聊天应追加剪贴板文件附件，got=%d", len(sidePane.Composer.Attachments))
	}
	gotFinderAtt := sidePane.Composer.Attachments[2]
	if gotFinderAtt.IsImage || gotFinderAtt.Name != "finder_copy.txt" {
		t.Fatalf("访达复制非图片文件应按真实文件挂载而非图标图片，got=%+v", gotFinderAtt)
	}
	if len(h.app.Composer.Attachments) != 0 {
		t.Fatalf("访达粘贴文件到侧边聊天不应污染主聊天，mainAtts=%d", len(h.app.Composer.Attachments))
	}

	// 4. 点击侧边聊天输入框内的「+」附件按钮：文件对话框选中文件落入 sidePane。
	h.app.Host.OpenFileDialog = func(_ mygo.OpenDialogOptions) ([]string, error) {
		return []string{dialogPath}, nil
	}
	m := locales.In("zh-Hans")
	attRect, ok := findAccessBoundsWithin(h.tester, m.AppAttachDialogTitle(), sidePane.PaneRect)
	if !ok {
		t.Fatalf("未在侧边聊天区域 %+v 内找到附件按钮 %q", sidePane.PaneRect, m.AppAttachDialogTitle())
	}
	h.tester.ClickAt(ui.Point{X: attRect.X + attRect.W/2, Y: attRect.Y + attRect.H/2})
	h.applyUntil("侧边聊天文件对话框回调落位", func() bool {
		return len(sidePane.Composer.Attachments) == 4
	})
	if sidePane.Composer.Attachments[3].Name != "picked.md" {
		t.Fatalf("侧边聊天第 4 份附件应为 picked.md，got=%+v", sidePane.Composer.Attachments[3])
	}
	if len(h.app.Composer.Attachments) != 0 {
		t.Fatalf("侧边聊天 + 选文件不应污染主聊天，mainAtts=%d", len(h.app.Composer.Attachments))
	}

	// 5. 在侧边聊天按 Enter 发送：附件随消息发入侧边会话，而非主会话。
	var sentViewID string
	var sentAttCount int
	sendCapture := func(v *state.SessionView, _ bool, _ string, atts []pane.PendingAttachment, _ []pane.DraftQuote, _ commands.Delivery, _ bool) bool {
		if v != nil {
			sentViewID = v.Id
		}
		sentAttCount = len(atts)
		return true
	}
	h.app.chat.composer.SendMessageToViewWithDelivery = sendCapture
	h.tester.Key(0, ui.KeyEnter)
	h.settle()
	if sentViewID != sidePane.SessionID || sentAttCount != 4 {
		t.Fatalf("侧边聊天发送应携带 4 份附件进入侧边会话 %q，实际 view=%q atts=%d", sidePane.SessionID, sentViewID, sentAttCount)
	}
	if len(sidePane.Composer.Attachments) != 0 {
		t.Fatalf("发送后应清空侧边聊天草稿附件，got=%d", len(sidePane.Composer.Attachments))
	}
}

func TestSidePanelAttachmentsSubagentsActiveAndReadOnly(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")

	workDir := t.TempDir()
	specPath := filepath.Join(workDir, "task_spec.txt")
	if err := os.WriteFile(specPath, []byte("subagent attachment spec\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UnixMilli()
	mainSess := seedTestSession(t, h, "子智能体宿主会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "派发子任务"}}, Timestamp: now - 1000},
	})
	childSess, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{
		ParentID: mainSess.ID,
		Owner:    subagent.ModuleID,
		CWD:      workDir,
		Title:    "@explore · 检查路由",
	})
	if err != nil {
		t.Fatalf("创建子智能体会话失败: %v", err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, childSess))
	attachTestSessionView(&h.app.App, childSess.ID, &state.SessionView{
		Id: childSess.ID,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请分析附件", Done: true},
		},
	})

	task := delivery.TaskRecord{
		ID:              "sa-attach-1",
		ParentSessionID: mainSess.ID,
		ChildSessionID:  childSess.ID,
		ToolCallID:      "call-attach-1",
		Owner:           subagent.ModuleID,
		Origin:          delivery.TaskOriginLocal,
		Agent:           "explore",
		Description:     "检查附件路由",
		Prompt:          "检查附件路由",
		CWD:             workDir,
		Model:           "company/b",
		State:           delivery.TaskRunning,
	}
	if err := h.app.RT.Collab.Tasks().Upsert(task); err != nil {
		t.Fatalf("写入活跃子任务失败: %v", err)
	}

	h.app.sessions.OpenSession(mainSess.ID)
	waitSessionLoaded(t, h, mainSess.ID)
	h.settle()

	// 活跃子任务 0→1 自动展板后，先收起再验证全局快捷键 ⌥⌘U 打开右侧纯契约「子智能体」面板。
	if h.app.panelCtrl.IsPanelOpen() {
		h.setPanelOpen(false)
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
	}
	h.tester.Key(ui.Cmd|ui.Alt, ui.KeyU)
	h.applyUntil("纯契约 subagents 面板就绪并挂载可写子窗格", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		tab, ok := h.activePanelTab()
		return h.app.panelCtrl.IsPanelOpen() && ok &&
			tab.Kind == string(statewf.PanelSubagents) &&
			len(h.app.Composer.VisibleChildPanes) == 1 &&
			h.app.Composer.VisibleChildPanes[0].PaneRect.W > 0
	})
	saPane := h.app.Composer.VisibleChildPanes[0]

	// 1. 拖拽文件到活跃子智能体：落入 saPane，主聊天零污染。
	dropX := saPane.PaneRect.X + saPane.PaneRect.W/2
	dropY := saPane.PaneRect.Y + saPane.PaneRect.H/2
	if !h.tester.DropFiles(ui.Point{X: dropX, Y: dropY}, specPath) {
		t.Fatalf("拖拽文件到活跃子智能体 (%.1f, %.1f) 应被消费", dropX, dropY)
	}
	h.settle()
	if len(h.app.Composer.Attachments) != 0 || h.app.Composer.Input != "" {
		t.Fatalf("拖拽到活跃子智能体不应污染主聊天，mainAtts=%d mainInput=%q", len(h.app.Composer.Attachments), h.app.Composer.Input)
	}
	if len(saPane.Composer.Attachments) != 1 || saPane.Composer.Attachments[0].Name != "task_spec.txt" {
		t.Fatalf("活跃子智能体应挂载 task_spec.txt，got=%+v", saPane.Composer.Attachments)
	}

	// 2. 在活跃子智能体输入框按 Cmd+V 粘贴图片：落入 saPane，主聊天零污染。
	pngBytes := makeTinyPNG(t)
	h.app.Host.ReadClipboardFiles = nil
	h.app.Host.ReadClipboardImage = func() []byte { return pngBytes }
	h.tester.Key(ui.Cmd, ui.KeyV)
	h.settle()
	if len(saPane.Composer.Attachments) != 2 || !saPane.Composer.Attachments[1].IsImage {
		t.Fatalf("活跃子智能体应挂载粘贴图片，got=%+v", saPane.Composer.Attachments)
	}
	if len(h.app.Composer.Attachments) != 0 {
		t.Fatalf("粘贴图片到活跃子智能体不应污染主聊天，mainAtts=%d", len(h.app.Composer.Attachments))
	}

	// 3. 子任务结束后切为完成禁用态：VisibleChildPanes 清空，禁用态输入框附件按钮不可点击，窗口级 dispatchFileDrop 被拦截且不误挂主聊天。
	task.State = delivery.TaskDone
	if err := h.app.RT.Collab.Tasks().Upsert(task); err != nil {
		t.Fatalf("更新子任务完成态失败: %v", err)
	}
	h.app.nativeCollab.OpenSubagentTask(mainSess.ID, task.ID)
	h.applyUntil("只读子智能体清空可写子窗格登记", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		return len(h.app.Composer.VisibleChildPanes) == 0
	})
	m := locales.In("zh-Hans")
	attInfo, ok := findAccessInfoWithin(h.tester, m.AppAttachDialogTitle(), h.panelRect())
	if !ok {
		t.Fatalf("完成态子智能体应保留禁用态 SteerMode 附件按钮（%s）", m.AppAttachDialogTitle())
	}
	if !attInfo.Disabled {
		t.Fatalf("完成态子智能体附件按钮必须处于禁用态，got=%+v", attInfo)
	}
	pickCalls := 0
	h.app.Host.OpenFileDialog = func(_ mygo.OpenDialogOptions) ([]string, error) {
		pickCalls++
		return []string{specPath}, nil
	}
	h.tester.ClickAt(ui.Point{X: attInfo.Bounds.X + attInfo.Bounds.W/2, Y: attInfo.Bounds.Y + attInfo.Bounds.H/2})
	h.settle()
	if pickCalls != 0 {
		t.Fatalf("点击完成态禁用附件按钮不应打开选文件弹窗，pickCalls=%d", pickCalls)
	}
	if len(saPane.Composer.Attachments) != 2 {
		t.Fatalf("点击完成态禁用附件按钮不应追加子窗格附件，got=%d", len(saPane.Composer.Attachments))
	}
	panelCenterX := h.panelRect().X + h.panelRect().W/2
	panelCenterY := h.panelRect().Y + h.panelRect().H/2
	h.tester.DropFiles(ui.Point{X: panelCenterX, Y: panelCenterY}, specPath)
	h.settle()
	if len(h.app.Composer.Attachments) != 0 {
		t.Fatalf("拖放到只读子智能体面板应拦截，不应误挂到主聊天，mainAtts=%d", len(h.app.Composer.Attachments))
	}
}

func TestSideChatDraftSendClearManualRemoveAndTabSwitch(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})

	now := time.Now().UnixMilli()
	mainSess := seedTestSession(t, h, "主会话侧聊草稿", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "主会话上下文"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "下一步最有价值的是补齐状态与事件的一致性。"}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(mainSess.ID)
	waitSessionLoaded(t, h, mainSess.ID)
	h.settle()

	waitSidePane := func() *pane.ChatPane {
		t.Helper()
		h.applyUntil("侧边聊天可写子窗格挂载就绪", func() bool {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
			tab, ok := h.activePanelTab()
			return h.app.panelCtrl.IsPanelOpen() && ok &&
				tab.Kind == string(statewf.PanelSideChat) &&
				len(h.app.Composer.VisibleChildPanes) == 1 &&
				h.app.Composer.VisibleChildPanes[0].SessionID != ""
		})
		return h.app.Composer.VisibleChildPanes[0]
	}

	// 1. 主对话划选提问创建侧聊并注入引文，确认引文落入侧聊输入框。
	const quote1 = "下一步最有价值的是补齐状态与事件的一致性。"
	h.app.nativeCollab.AskInSideChatFromSelection(mainSess.ID, quote1, "assistant")
	sidePane := waitSidePane()
	sideSID := sidePane.SessionID
	sideTab, ok := h.activePanelTab()
	if !ok || sideTab.Kind != string(statewf.PanelSideChat) {
		t.Fatalf("应激活侧边聊天标签页，got=%+v ok=%v", sideTab, ok)
	}
	h.applyUntil("侧聊引文芯片完成物化", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		return len(sidePane.Composer.Quotes) == 1 && sidePane.Composer.Input != ""
	})
	if sv, _ := h.app.EnsureSessionView(sideSID); sv != nil {
		sv.Loading = false
	}

	// 2. 在侧聊输入框发送引文：发送成功后内存与 app.drafts 均应立即清零。
	var sentViewID string
	var sentQuoteCount int
	h.app.chat.composer.SendMessageToViewWithDelivery = func(v *state.SessionView, _ bool, _ string, _ []pane.PendingAttachment, qs []pane.DraftQuote, _ commands.Delivery, _ bool) bool {
		if v != nil {
			sentViewID = v.Id
		}
		sentQuoteCount = len(qs)
		return true
	}
	sidePane.Composer.InputHandle.Focus()
	h.tester.Frame()
	h.tester.Key(0, ui.KeyEnter)
	h.settle()
	if sentViewID != sideSID || sentQuoteCount != 1 {
		t.Fatalf("侧聊发送应携带 1 条引文进入 %q，实际 view=%q quotes=%d", sideSID, sentViewID, sentQuoteCount)
	}
	if sidePane.Composer.Input != "" || len(sidePane.Composer.Quotes) != 0 {
		t.Fatalf("发送后侧聊窗格应清空：input=%q quotes=%+v", sidePane.Composer.Input, sidePane.Composer.Quotes)
	}
	if h.app.HasSessionDraft(sideSID) {
		t.Fatalf("发送后会话草稿池必须同步清零，实际残留=%+v", h.app.SavedSessionDraft(sideSID))
	}

	// 3. 切到其他面板 Tab 再切回侧边聊天：已发送的引文与内容绝不能复活。
	otherTab, ok := h.app.panelCtrl.Open(panelframe.OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	if !ok || otherTab.ID <= 0 {
		t.Fatalf("打开文件面板标签失败：%v", otherTab)
	}
	h.settle()
	h.app.panelCtrl.Select(sideTab.ID)
	sidePane = waitSidePane()
	h.settle()
	if sidePane.Composer.Input != "" || len(sidePane.Composer.Quotes) != 0 || len(sidePane.Composer.Attachments) != 0 {
		t.Fatalf("切 Tab 切回侧边聊天后已发送内容不得复活：input=%q quotes=%+v atts=%+v",
			sidePane.Composer.Input, sidePane.Composer.Quotes, sidePane.Composer.Attachments)
	}

	// 4. 再次划选注入引文后不发送，手动删掉引文并切 Tab 再切回：被删引文不得复活。
	const quote2 = "手动删除后切签不得复活的引文"
	h.app.nativeCollab.AskInSideChatFromSelection(mainSess.ID, quote2, "assistant")
	h.applyUntil("二次划选引文落入侧聊输入框", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		return len(sidePane.Composer.Quotes) == 1 && !sidePane.Composer.Quotes[0].PendingInsert
	})
	sidePane.Composer.InputHandle.Focus()
	h.tester.Frame()
	h.tester.Key(0, ui.KeyBackspace)
	h.settle()
	if len(sidePane.Composer.Quotes) != 0 || strings.TrimSpace(sidePane.Composer.Input) != "" {
		t.Fatalf("退格应删除当前引文芯片：input=%q quotes=%+v", sidePane.Composer.Input, sidePane.Composer.Quotes)
	}
	h.app.panelCtrl.Select(otherTab.ID)
	h.settle()
	h.app.panelCtrl.Select(sideTab.ID)
	sidePane = waitSidePane()
	h.settle()
	if len(sidePane.Composer.Quotes) != 0 || strings.TrimSpace(sidePane.Composer.Input) != "" {
		t.Fatalf("手动删除引文并切 Tab 切回后不得复活：input=%q quotes=%+v", sidePane.Composer.Input, sidePane.Composer.Quotes)
	}

	// 5. 未发送引文+文本切 Tab 再切回：草稿应完整保留，且再次划选引用时 ID 不冲突、两条并存。
	const quote3 = "保留中的第一条未发引文"
	h.app.nativeCollab.AskInSideChatFromSelection(mainSess.ID, quote3, "assistant")
	h.applyUntil("未发引文落入侧聊输入框", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		return len(sidePane.Composer.Quotes) == 1 && !sidePane.Composer.Quotes[0].PendingInsert
	})
	sidePane.Composer.InputHandle.Focus()
	h.tester.Frame()
	h.tester.Type(" 补充追问")
	h.settle()
	h.app.panelCtrl.Select(otherTab.ID)
	h.settle()
	h.app.panelCtrl.Select(sideTab.ID)
	sidePane = waitSidePane()
	h.settle()
	if len(sidePane.Composer.Quotes) != 1 || !strings.Contains(sidePane.Composer.Input, "补充追问") {
		t.Fatalf("切 Tab 切回后未发送草稿应完整保留：input=%q quotes=%+v", sidePane.Composer.Input, sidePane.Composer.Quotes)
	}
	const quote4 = "恢复后追加的第二条引文"
	h.app.nativeCollab.AskInSideChatFromSelection(mainSess.ID, quote4, "assistant")
	h.applyUntil("恢复后追加的第二条引文应独立物化不撞 ID", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		return len(sidePane.Composer.Quotes) == 2 && !sidePane.Composer.Quotes[1].PendingInsert
	})
	if sidePane.Composer.Quotes[0].Id == sidePane.Composer.Quotes[1].Id {
		t.Fatalf("切 Tab 恢复后再划选引用不得产生重复 ID：quotes=%+v", sidePane.Composer.Quotes)
	}

	// 6. 删除带未发草稿的侧聊标签：关闭卸载后草稿池不得残留已删会话的孤儿草稿。
	panelsidechat.ConfirmCloseTab(&h.app.panels.sidechat, sideTab.ID, false)
	h.applyUntil("侧聊删除并关闭标签完成", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		_, exists := h.app.panelCtrl.TabByID(sideTab.ID)
		return !exists && len(h.app.Composer.VisibleChildPanes) == 0
	})
	h.settle()
	if h.app.HasSessionDraft(sideSID) {
		t.Fatalf("删除侧聊标签后不得残留已删会话的草稿：%#v", h.app.SavedSessionDraft(sideSID))
	}
	if h.app.Views[sideSID] != nil {
		t.Fatalf("删除侧聊标签后应同步清理会话视图缓存：view=%+v", h.app.Views[sideSID])
	}
	if got := h.tester.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := h.tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态 Effect 告警：%v", got)
	}
}
