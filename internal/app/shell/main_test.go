package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	panelframe "plume/internal/app/panel/frame"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
)

// scriptedModel 每收到 next 里的一段就吐一段，next 关掉时答完，ctx 取消时按停下收尾。
type scriptedModel struct {
	next chan string
}

func (m *scriptedModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	text := ""
	reply := func(stopReason string) (llm.Message, error) {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: text}}, StopReason: stopReason, Timestamp: time.Now().UnixMilli()}, nil
	}
	for {
		select {
		case <-ctx.Done():
			return reply(llm.StopAborted)
		case part, ok := <-m.next:
			if !ok {
				return reply(llm.StopDone)
			}
			text += part
			onText(part)
		}
	}
}

// harness 把后台送回主线程的更新排成队，由测试在自己的 goroutine 上执行，模拟 Window.Update。
type harness struct {
	t       *testing.T
	app     *app
	tester  *ui.Tester
	store   *session.Store
	model   *scriptedModel
	usedIDs []string
	updates chan func()
}

var testGateway = magpie.Gateway{
	Connected:    true,
	BaseURL:      "http://127.0.0.1:1",
	APIKey:       "k",
	Models:       []magpie.Model{{ID: "company/a", Name: "模型 A", Context: 400_000}, {ID: "company/b", Name: "模型 B"}},
	DefaultModel: "company/b",
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dataDir := t.TempDir()
	store, err := session.Open(context.Background(), filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	h := &harness{t: t, store: store, model: &scriptedModel{next: make(chan string)}, updates: make(chan func(), 256)}
	h.app = newApp(dataDir, store, state.DefaultPreferences(), func(fn func()) { h.updates <- fn })
	h.app.RT.MarketClient = nil
	h.app.Host.ReadClipboardFiles = nil
	h.app.NewModel = func(gateway magpie.Gateway, modelID string) agent.Model {
		h.usedIDs = append(h.usedIDs, modelID)
		return h.model
	}
	h.app.Panels.NewTerminal = func(opts terminal.Options) (*terminal.Terminal, error) {
		opts.Command = []string{"/bin/sh"}
		opts.Dir = dataDir
		opts.ShellIntegration = false
		return terminal.New(opts)
	}
	t.Cleanup(func() { panelframe.CloseAllTerminals(&h.app.App) })
	t.Cleanup(h.app.close)
	h.tester = ui.NewTester(h.app.view, 1240, 760)
	h.app.Host.ApplyThemeSource = func(source mygo.ThemeSource) {
		switch source {
		case mygo.ThemeLight:
			h.tester.SetDark(false)
		case mygo.ThemeDark:
			h.tester.SetDark(true)
		}
	}
	return h
}

// applyUntil 在“主线程”上执行送回来的更新，直到 done 成立。
func (h *harness) applyUntil(what string, done func() bool) {
	h.t.Helper()
	deadline := time.After(5 * time.Second)
	for !done() {
		select {
		case fn := <-h.updates:
			fn()
		case <-deadline:
			h.t.Fatalf("等不到%s", what)
		}
	}
	h.tester.Frame()
}

// settle 让动效和渐显走完。
func (h *harness) settle() {
	h.tester.Advance(3 * time.Second)
	h.tester.Frame()
}

func (h *harness) sendByEnter(text string) {
	h.t.Helper()
	h.tester.Type(text)
	h.tester.Key(0, ui.KeyEnter)
	if view := h.app.CurrentView(); view == nil || view.Cancel == nil {
		h.t.Fatalf("按 Enter 没有发出去，输入框里是 %q", h.app.Composer.Input)
	}
}

func TestWithoutMagpie(t *testing.T) {
	h := newHarness(t)
	if !h.tester.HasText("先在设置 › 模型里把 Plume 接到 Magpie") {
		t.Errorf("没接 Magpie 时欢迎页应说明，画面上是 %q", h.tester.Texts())
	}
	h.tester.Type("你好")
	h.tester.Key(0, ui.KeyEnter)
	if h.app.CurrentView() != nil {
		t.Error("没有模型时不应发出消息")
	}
	if err := h.tester.Click("连接 Magpie"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.app.Settings.SettingsOpen || h.app.Settings.SettingsSection != state.SecModels || h.tester.HasText(magpie.AgentDir(h.app.DataDir)) {
		t.Errorf("应打开设置的模型页且不再渲染 Magpie 插件目录说明，open=%v sec=%v 画面上是 %q", h.app.Settings.SettingsOpen, h.app.Settings.SettingsSection, h.tester.Texts())
	}
}

func TestSendFromWelcome(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.tester.Frame()
	if !h.tester.HasText("模型 B") || h.app.Prefs.Model != "magpie/company/b" {
		t.Errorf("应选上 Magpie 给的默认模型，偏好 %+v，画面上是 %q", h.app.Prefs, h.tester.Texts())
	}

	h.sendByEnter("第一句话")
	if !h.tester.HasText("第一句话") || !h.tester.HasText("Thinking…") {
		t.Errorf("发出后画面上是 %q", h.tester.Texts())
	}
	h.applyUntil("会话建好", func() bool { return h.app.CurrentID != "" })
	h.model.next <- "**流式**"
	h.model.next <- "回复"
	close(h.model.next)
	h.applyUntil("回复答完", func() bool { return h.app.CurrentView().Cancel == nil })
	h.applyUntil("侧栏拿到标题", func() bool { return len(h.app.Sessions) == 1 && h.app.Sessions[0].Title == "第一句话" })
	h.settle()

	if len(h.usedIDs) != 1 || h.usedIDs[0] != "company/b" {
		t.Errorf("用的模型 %q", h.usedIDs)
	}
	reply := h.app.CurrentView().Messages[1]
	if reply.Text != "**流式**回复" || h.tester.HasText("Thinking…") || h.tester.HasText("Writing…") || h.tester.HasText("tokens") {
		t.Errorf("回复 %q，画面上是 %q", reply.Text, h.tester.Texts())
	}
	stored, err := h.store.Messages(context.Background(), h.app.CurrentID)
	if err != nil || len(stored) != 2 || stored[1].Text() != "**流式**回复" {
		t.Errorf("会话库里 %+v，错误 %v", stored, err)
	}

	// 回到新对话，再从侧栏点回来：消息从会话库里读。
	sessionID := h.app.CurrentID
	h.app.sessions.OpenSession("")
	h.tester.Frame()
	if !h.tester.HasText(chatrun.Greeting(h.tester.Now())) {
		t.Errorf("新对话应是欢迎页，画面上是 %q", h.tester.Texts())
	}
	delete(h.app.Views, sessionID)
	h.app.sessions.OpenSession(sessionID)
	h.applyUntil("读出会话", func() bool { return !h.app.CurrentView().Loading })
	h.settle()
	if !h.tester.HasText("第一句话") || len(h.app.CurrentView().Messages) != 2 {
		t.Errorf("重新打开的会话，画面上是 %q", h.tester.Texts())
	}
	h.app.sessions.StepHistory(-1)
	if h.app.CurrentID != "" {
		t.Errorf("后退应回到新对话，现在是 %q", h.app.CurrentID)
	}
}

func TestStop(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.tester.Frame()
	h.sendByEnter("写长一点")
	h.applyUntil("会话建好", func() bool { return h.app.CurrentID != "" })
	h.model.next <- "开头"
	h.applyUntil("第一段", func() bool { return h.app.CurrentView().Messages[1].Text == "开头" })
	if err := h.tester.Click("停止"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("停下", func() bool { return h.app.CurrentView().Cancel == nil })
	h.settle()
	if !h.tester.HasText("已暂停") {
		t.Errorf("画面上是 %q", h.tester.Texts())
	}
	stored, _ := h.store.Messages(context.Background(), h.app.CurrentID)
	if len(stored) != 2 || stored[1].StopReason != llm.StopAborted {
		t.Errorf("停下的回复应照样存下：%+v", stored)
	}
}

func TestRunningIndicatorLifecycle(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.tester.Frame()

	h.sendByEnter("讲一下运行行")
	h.applyUntil("会话建好", func() bool { return h.app.CurrentID != "" })

	// 等首字期间显示运行行；纯空白还不算正文开口，满 15 秒提示「静候回音」。
	if !h.tester.HasText("Thinking…") || h.tester.HasText("tokens") || h.tester.HasText("tok/s") {
		t.Fatalf("等首字时应只显示思考短语与耗时，画面上是 %q", h.tester.Texts())
	}
	h.model.next <- "   \n"
	h.applyUntil("收到空白", func() bool { return h.app.CurrentView().Messages[1].Text == "   \n" })
	if !h.tester.HasText("Thinking…") || h.tester.HasText("tokens") {
		t.Fatalf("纯空白不应提前隐藏运行行，也不应报 token，画面上是 %q", h.tester.Texts())
	}
	h.tester.Advance(15 * time.Second)
	if !h.tester.HasText("静候回音") {
		t.Fatalf("等首字满 15 秒应提示静候回音，画面上是 %q", h.tester.Texts())
	}

	// 正文开始流式输出：当帧隐藏运行行；持续出字超过 1.2s 攒稳速率期间仍保持隐藏。
	sendChunk := func(part string) {
		t.Helper()
		want := h.app.CurrentView().Messages[1].Text + part
		h.model.next <- part
		h.applyUntil("收到正文增量", func() bool { return h.app.CurrentView().Messages[1].Text == want })
	}
	sendChunk("第一段正文内容")
	if h.tester.HasText("Thinking…") || h.tester.HasText("Writing…") || h.tester.HasText("tokens") || h.tester.HasText("tok/s") || h.tester.HasText("静候回音") {
		t.Fatalf("正文开始输出后应立即隐藏运行行，画面上是 %q", h.tester.Texts())
	}
	for range 3 {
		h.tester.Advance(500 * time.Millisecond)
		sendChunk("继续流式输出更多字数")
		if h.tester.HasText("Writing…") || h.tester.HasText("tokens") || h.tester.HasText("tok/s") {
			t.Fatalf("持续出字时运行行应保持隐藏，画面上是 %q", h.tester.Texts())
		}
	}

	// 停顿未满 2 秒仍隐藏；满 2 秒后运行行淡入，带 token 数与速率。
	h.tester.Advance(1500 * time.Millisecond)
	if h.tester.HasText("tokens") || h.tester.HasText("tok/s") {
		t.Fatalf("断流不足 2 秒不应显示运行行，画面上是 %q", h.tester.Texts())
	}
	h.tester.Advance(500 * time.Millisecond)
	if !h.tester.HasText("tokens") || !h.tester.HasText("tok/s") {
		t.Fatalf("断流满 2 秒应重新显出运行行与读数，画面上是 %q", h.tester.Texts())
	}

	// 断流满 4 秒：行尾当帧提示「静候下文 4 秒」，tok/s 读数宽度与透明度一起收起（300ms，对齐旧 Readout），收完卸掉。
	h.tester.Advance(2 * time.Second)
	if !h.tester.HasText("静候下文 4 秒") {
		t.Fatalf("断流满 4 秒应提示静候下文，画面上是 %q", h.tester.Texts())
	}
	h.tester.Advance(350 * time.Millisecond)
	if h.tester.HasText("tok/s") || !h.tester.HasText("静候下文 4 秒") {
		t.Fatalf("断流满 4 秒后 tok/s 应在 300ms 内收起，画面上是 %q", h.tester.Texts())
	}

	// 恢复出字后当帧再次隐藏；回复结束、末尾渐显期间也不闪回运行行。
	sendChunk("收尾一句")
	if h.tester.HasText("静候下文") || h.tester.HasText("tokens") || h.tester.HasText("tok/s") {
		t.Fatalf("恢复出字后应立即隐藏运行行，画面上是 %q", h.tester.Texts())
	}
	close(h.model.next)
	h.applyUntil("回复答完", func() bool { return h.app.CurrentView().Cancel == nil })
	if h.tester.HasText("tokens") || h.tester.HasText("tok/s") || h.tester.HasText("静候下文") {
		t.Fatalf("答完淡入收尾期间不应闪回运行行，画面上是 %q", h.tester.Texts())
	}
	h.settle()
}

func TestGatewayModelChoice(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	chatmodelmenu.ChooseModel(&h.app.App, &h.app.chat.modelmenu, h.app.ModelIndexByID("magpie/company/a"))

	// Magpie 没换默认模型时，重读网关不会把人选的盖回去。
	h.app.setGateway(testGateway)
	if model, _ := h.app.ActiveModel(); model.ModelID != "company/a" {
		t.Errorf("人选的模型被盖掉了：%q", model.ModelID)
	}
	// Magpie 在 Agent 页换了模型，跟着换。
	changed := testGateway
	changed.DefaultModel = "company/a"
	changed.Models = changed.Models[:1]
	h.app.setGateway(changed)
	if model, _ := h.app.ActiveModel(); model.ModelID != "company/a" || model.Window != "400K" {
		t.Errorf("模型 %+v", model)
	}
	h.app.setGateway(magpie.Gateway{})
	if _, ok := h.app.ActiveModel(); ok {
		t.Error("Magpie 断开后不应还有模型")
	}

	// 偏好按顺序写盘。
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, _ := os.ReadFile(state.PreferencesPath(h.app.DataDir))
		var saved state.Preferences
		if json.Unmarshal(raw, &saved) == nil && saved.MagpieDefault == "company/a" && saved.Model == "magpie/company/a" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("偏好没写对：%s", raw)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSidebarResize(t *testing.T) {
	h := newHarness(t)
	h.settle()

	waitSavedWidth := func(want float32) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			saved, err := state.LoadPreferences(h.app.DataDir)
			if err == nil && saved.SidebarWidth == want {
				return
			}
			if time.Now().After(deadline) {
				raw, _ := os.ReadFile(state.PreferencesPath(h.app.DataDir))
				t.Fatalf("落盘侧栏宽度应为 %v，文件是 %s", want, raw)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// 悬停在分界处显示左右调宽光标，移开恢复默认。
	h.tester.Move(kit.RailWidth+kit.SidebarDefaultWidth, 300)
	if got := h.tester.Cursor(); got != ui.CursorResizeColumn {
		t.Fatalf("悬停侧栏边界应显示调宽光标，实际是 %v", got)
	}
	h.tester.Move(kit.RailWidth+kit.SidebarDefaultWidth+40, 100)
	if got := h.tester.Cursor(); got != ui.CursorDefault {
		t.Fatalf("移开后应恢复默认光标，实际是 %v", got)
	}

	// 拖宽 100px，侧栏开关保持固定在顶行左端，松手后落盘。
	toggleBefore, ok := h.tester.Find("收起侧边栏 (" + kit.ShortcutLabel("B") + ")")
	if !ok {
		t.Fatal("找不到侧栏开关")
	}
	h.tester.Move(kit.RailWidth+kit.SidebarDefaultWidth, 300)
	h.tester.Press(kit.RailWidth+kit.SidebarDefaultWidth, 300)
	h.tester.Move(kit.RailWidth+kit.SidebarDefaultWidth+100, 300)
	if h.app.Prefs.SidebarWidth != kit.SidebarDefaultWidth+100 {
		t.Fatalf("拖宽后宽度应为 %v，实际 %v", kit.SidebarDefaultWidth+100, h.app.Prefs.SidebarWidth)
	}
	toggleAfter, ok := h.tester.Find("收起侧边栏 (" + kit.ShortcutLabel("B") + ")")
	if !ok || toggleAfter.X != toggleBefore.X {
		t.Fatalf("侧栏开关应固定在顶行左端不随宽度移动：之前 %v，之后 %v", toggleBefore, toggleAfter)
	}
	h.tester.Release(kit.RailWidth+kit.SidebarDefaultWidth+100, 300)
	waitSavedWidth(kit.SidebarDefaultWidth + 100)

	// 拖过上限后回拉：指针回到边界内之前保持上限，过线后重新跟手。
	startX := kit.RailWidth + h.app.Prefs.SidebarWidth
	h.tester.Press(startX, 300)
	h.tester.Move(kit.RailWidth+kit.SidebarMaxWidth+40, 300)
	if h.app.Prefs.SidebarWidth != kit.SidebarMaxWidth {
		t.Fatalf("拖过上限应夹在 %v，实际 %v", kit.SidebarMaxWidth, h.app.Prefs.SidebarWidth)
	}
	h.tester.Move(kit.RailWidth+kit.SidebarMaxWidth+20, 300)
	if h.app.Prefs.SidebarWidth != kit.SidebarMaxWidth {
		t.Fatalf("指针还在上限外侧时不应提前回缩，实际 %v", h.app.Prefs.SidebarWidth)
	}
	h.tester.Move(kit.RailWidth+400, 300)
	if h.app.Prefs.SidebarWidth != 400 {
		t.Fatalf("指针回到边界内后应跟到 400，实际 %v", h.app.Prefs.SidebarWidth)
	}
	h.tester.Release(kit.RailWidth+400, 300)
	waitSavedWidth(400)

	// 窗口缩窄只临时收窄实际显示宽度，不改写偏好；窗口拉宽后恢复。
	h.tester.SetSize(760, 760)
	h.tester.Frame()
	if h.app.Prefs.SidebarWidth != 400 {
		t.Fatalf("窗口缩窄不应改写偏好宽度，实际 %v", h.app.Prefs.SidebarWidth)
	}
	if shown, _ := sidebarrail.SidebarWidthFor(&h.app.App, 760); shown != 292 {
		t.Fatalf("760px 窗口下扣除 48px 活动栏后侧栏显示宽度应夹到 292，实际 %v", shown)
	}
	h.tester.Move(kit.RailWidth+292, 300)
	if got := h.tester.Cursor(); got != ui.CursorResizeColumn {
		t.Fatalf("窄窗下侧栏分界应在 %v，实际光标 %v", kit.RailWidth+292, got)
	}
	h.tester.SetSize(1240, 760)
	h.tester.Frame()
	h.tester.Move(kit.RailWidth+400, 300)
	if got := h.tester.Cursor(); got != ui.CursorResizeColumn {
		t.Fatalf("窗口拉宽后侧栏分界应回到 %v，实际光标 %v", kit.RailWidth+400, got)
	}

	// 拖过下限夹在 sidebarMinWidth。
	h.tester.Press(kit.RailWidth+400, 300)
	h.tester.Move(kit.RailWidth+180, 300)
	if h.app.Prefs.SidebarWidth != kit.SidebarMinWidth {
		t.Fatalf("拖过下限应夹在 %v，实际 %v", kit.SidebarMinWidth, h.app.Prefs.SidebarWidth)
	}
	h.tester.Release(kit.RailWidth+180, 300)
	waitSavedWidth(kit.SidebarMinWidth)

	// 双击边界恢复默认宽度。
	h.tester.ClickAt(kit.RailWidth+kit.SidebarMinWidth, 300)
	h.tester.ClickAt(kit.RailWidth+kit.SidebarMinWidth, 300)
	if h.app.Prefs.SidebarWidth != kit.SidebarDefaultWidth {
		t.Fatalf("双击边界应恢复默认宽度 %v，实际 %v", kit.SidebarDefaultWidth, h.app.Prefs.SidebarWidth)
	}
	waitSavedWidth(kit.SidebarDefaultWidth)

	// 先拖到 310，再收起侧栏：收起后边界不再响应，重新展开后保持 310。
	h.tester.Press(kit.RailWidth+kit.SidebarDefaultWidth, 300)
	h.tester.Move(kit.RailWidth+310, 300)
	h.tester.Release(kit.RailWidth+310, 300)
	waitSavedWidth(310)

	h.tester.Key(ui.Cmd, ui.KeyB)
	h.settle()
	h.tester.Move(kit.RailWidth+310, 300)
	if got := h.tester.Cursor(); got == ui.CursorResizeColumn {
		t.Fatal("侧栏收起后不应再命中调宽热区")
	}
	h.tester.Key(ui.Cmd, ui.KeyB)
	h.settle()
	if h.app.Prefs.SidebarWidth != 310 {
		t.Fatalf("重新展开后宽度应保持 310，实际 %v", h.app.Prefs.SidebarWidth)
	}
	h.tester.Move(kit.RailWidth+310, 300)
	if got := h.tester.Cursor(); got != ui.CursorResizeColumn {
		t.Fatalf("重新展开后侧栏分界应在 %v，实际光标 %v", kit.RailWidth+310, got)
	}
}

func TestShellStructureAndTopBar(t *testing.T) {
	h := newHarness(t)
	h.tester.SetTitleBar(ui.TitleBar{Height: 40, Left: 72})
	h.app.Sessions = []session.Summary{{ID: "s1", Title: "外壳测试会话", UpdatedAt: time.Now().UnixMilli()}}
	h.app.Views["s1"] = &state.SessionView{Id: "s1"}
	h.app.CurrentID = "s1"
	h.settle()

	// 活动栏：48px 固定在最左侧，顶部是对话入口，底部是设置入口。
	railChat, ok := h.tester.Find("对话")
	if !ok {
		t.Fatal("找不到活动栏对话按钮")
	}
	railSettings, ok := h.tester.Find("设置")
	if !ok {
		t.Fatal("找不到活动栏设置按钮")
	}
	if railChat.X < 0 || railChat.X+railChat.W > kit.RailWidth || railSettings.X < 0 || railSettings.X+railSettings.W > kit.RailWidth {
		t.Fatalf("对话与设置按钮应在最左侧 48px 活动栏内：chat=%v settings=%v", railChat, railSettings)
	}
	if railChat.Y < kit.MainToolbarHeight {
		t.Fatalf("活动栏对话按钮应在 40px 顶行下方：chat=%v", railChat)
	}
	if railSettings.Y <= railChat.Y+400 {
		t.Fatalf("活动栏设置按钮应在活动栏底部：chat=%v settings=%v", railChat, railSettings)
	}

	// 顶行按钮：后退、前进、侧栏开关固定排在红绿灯右侧，位置不随侧栏开合变化。
	back, ok := h.tester.Find("后退")
	if !ok {
		t.Fatal("找不到后退按钮")
	}
	forward, ok := h.tester.Find("前进")
	if !ok {
		t.Fatal("找不到前进按钮")
	}
	toggle, ok := h.tester.Find("收起侧边栏 (" + kit.ShortcutLabel("B") + ")")
	if !ok {
		t.Fatal("找不到侧栏开关")
	}
	if back.X != 82 || forward.X != back.X+28+6 || toggle.X != forward.X+28+2 {
		t.Fatalf("后退/前进/侧栏开关应紧挨红绿灯右侧固定排列（x=82 起，间距 6/2）：back=%v forward=%v toggle=%v", back, forward, toggle)
	}
	if back.Y != toggle.Y || forward.Y != toggle.Y {
		t.Fatalf("后退/前进应与侧栏开关垂直对齐：back=%v forward=%v toggle=%v", back, forward, toggle)
	}

	// 对话标题位于卡片外圈的 40px 顶行中：展开时左缘留白 10px + 15px 文件夹图标 + 6px 间距，右侧紧跟 28×28 的「⋯」按钮。
	titleOpen, ok := h.tester.Find("外壳测试会话")
	if !ok {
		t.Fatal("找不到顶行对话标题")
	}
	const folderOffset float32 = 15 + 6
	if titleOpen.Y >= kit.MainToolbarHeight || titleOpen.X != kit.RailWidth+kit.SidebarDefaultWidth+10+folderOffset {
		t.Fatalf("展开时对话标题应位于顶行且紧跟侧栏右侧 10px 留白与 15px 图标：title=%v", titleOpen)
	}
	titleActionOpen, ok := h.tester.Find("会话操作")
	if !ok || titleActionOpen.Y >= kit.MainToolbarHeight || titleActionOpen.W != 28 || titleActionOpen.H != 28 || titleActionOpen.X != titleOpen.X+titleOpen.W+6 {
		t.Fatalf("展开时会话操作按钮应为 28×28 并位于标题右侧 6px：title=%v action=%v", titleOpen, titleActionOpen)
	}

	// 侧栏展开时，侧栏内「新对话」落在活动栏右侧、顶行下方的合体圆角卡片左半边。
	newChat, ok := h.tester.Find("新对话")
	if !ok {
		t.Fatal("找不到侧栏内的新对话按钮")
	}
	if newChat.X <= kit.RailWidth || newChat.X+newChat.W >= kit.RailWidth+kit.SidebarDefaultWidth || newChat.Y < kit.MainToolbarHeight {
		t.Fatalf("新对话按钮应在活动栏右侧、顶行下方的卡片侧栏内：newChat=%v", newChat)
	}

	// 收起侧栏：后退/前进/侧栏开关与活动栏按钮位置全部不变，顶行图标与标题左移并避开侧栏开关右侧 10px。
	h.tester.Key(ui.Cmd, ui.KeyB)
	h.settle()
	backCollapsed, ok := h.tester.Find("后退")
	if !ok || backCollapsed.X != back.X {
		t.Fatalf("收起后后退按钮位置不应变化：before=%v after=%v", back, backCollapsed)
	}
	toggleCollapsed, ok := h.tester.Find("展开侧边栏 (" + kit.ShortcutLabel("B") + ")")
	if !ok || toggleCollapsed.X != toggle.X {
		t.Fatalf("收起后侧栏开关位置不应变化：before=%v after=%v", toggle, toggleCollapsed)
	}
	titleCollapsed, ok := h.tester.Find("外壳测试会话")
	if !ok || titleCollapsed.Y >= kit.MainToolbarHeight || titleCollapsed.X != toggleCollapsed.X+toggleCollapsed.W+10+folderOffset {
		t.Fatalf("收起后标题应留在顶行且在侧栏开关右侧 10px 留白与 15px 图标之后：toggle=%v title=%v", toggleCollapsed, titleCollapsed)
	}
	railSettingsCollapsed, ok := h.tester.Find("设置")
	if !ok || railSettingsCollapsed.X != railSettings.X || railSettingsCollapsed.Y != railSettings.Y {
		t.Fatalf("收起后活动栏设置按钮位置不应变化：before=%v after=%v", railSettings, railSettingsCollapsed)
	}

	// 点击活动栏底部的设置按钮打开设置弹窗。
	if err := h.tester.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !h.app.Settings.SettingsOpen {
		t.Fatal("点击活动栏设置按钮应打开设置弹窗")
	}
	h.app.Settings.SettingsOpen = false
	h.settle()

	// 展开侧栏途中：顶行 20px 分隔线越过按钮区后即与下方卡片 1px 分隔线同列同步显出，不延迟到滑完后再淡入。
	h.tester.Key(ui.Cmd, ui.KeyB)
	h.tester.Advance(180 * time.Millisecond)
	img := h.tester.Image()
	bg := img.RGBAAt(int(kit.RailWidth+kit.SidebarDefaultWidth)+100, 20)
	// 找到顶行 20px 竖线当前所在的像素列，并核对卡片内侧栏右描边正好落在同一列。
	foundTopX := -1
	for x := int(toggleCollapsed.X+toggleCollapsed.W) + 10; x < int(kit.RailWidth+kit.SidebarDefaultWidth)+4; x++ {
		if img.RGBAAt(x, 20) != bg {
			foundTopX = x
			break
		}
	}
	if foundTopX < 0 {
		t.Fatal("展开侧栏 180ms（越过按钮区后）顶行分隔线应已同步显现，不应延迟到展开结束后才出现")
	}
	cardDivider := img.RGBAAt(foundTopX, 120)
	cardSidebarBg := img.RGBAAt(foundTopX-4, 120)
	cardChatBg := img.RGBAAt(foundTopX+4, 120)
	if cardDivider == cardSidebarBg || cardDivider == cardChatBg {
		t.Fatalf("展开途中顶行分隔线（x=%d）应与下方卡片内 1px 分隔线严格同列：divider=%v sidebar=%v chat=%v", foundTopX, cardDivider, cardSidebarBg, cardChatBg)
	}

	// 回到新对话（无顶行标题）：顶行 20px 分隔线隐藏，下方卡片内 1px 分隔线保留。
	h.settle()
	h.app.sessions.OpenSession("")
	h.settle()
	welcomeImg := h.tester.Image()
	dividerX := int(kit.RailWidth + kit.SidebarDefaultWidth - 1)
	welcomeBg := welcomeImg.RGBAAt(dividerX+40, 20)
	if got := welcomeImg.RGBAAt(dividerX, 20); got != welcomeBg {
		t.Fatalf("新对话无标题时顶行不应显示竖向分隔线（x=%d）：got=%v bg=%v", dividerX, got, welcomeBg)
	}
	if welcomeImg.RGBAAt(dividerX, 120) == welcomeImg.RGBAAt(dividerX-4, 120) {
		t.Fatalf("新对话时下方卡片内侧栏 1px 分隔线应继续显示（x=%d）", dividerX)
	}
}

func TestBackToLatestButtonPositionAndGlide(t *testing.T) {
	h := newHarness(t)
	h.tester.SetDark(true)
	h.app.setGateway(testGateway)

	// 准备一段足够长、可滚多屏的对话，使列表初始停在底部。
	view := &state.SessionView{Id: "long-chat"}
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local)
	for i := range 24 {
		mine := i%2 == 0
		text := "这是一条用于填充消息流高度的历史消息，用来保证对话高度远超一屏。\n第二行内容继续撑开高度，让向上滚动超过阈值后可以验证回到底部按钮的位置与滑行。"
		if i == 0 {
			text = "最早一条消息"
		}
		if i == 23 {
			text = "最新一条消息"
		}
		view.Messages = append(view.Messages, &state.ChatMessage{
			Id:        i + 1,
			Mine:      mine,
			Text:      text,
			Done:      true,
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
	}
	h.app.Views[view.Id] = view
	h.app.CurrentID = view.Id
	h.settle()

	if !view.ListState.AtEnd() {
		t.Fatal("初始应停在消息流底部")
	}
	if _, ok := h.tester.Find("回到底部"); ok {
		t.Fatal("在底部时不应显示回到底部按钮")
	}

	// 在对话区中央向上轻滚一格（<= 160px）：离开底部但未达显现门槛，按钮不应出现。
	paneLeft := kit.RailWidth + kit.SidebarDefaultWidth
	paneRight := float32(1240) - kit.CardInset - 1
	paneCenterX := (paneLeft + paneRight) / 2
	h.tester.Move(paneCenterX, 320)
	h.tester.Scroll(paneCenterX, 320, 0, -80)
	h.tester.Frame()
	if view.ListState.AtEnd() {
		t.Fatal("向上滚动 80px 后应离开底部")
	}
	if _, ok := h.tester.Find("回到底部"); ok {
		t.Fatal("距底部未超过 160px 时不应显示回到底部按钮")
	}

	// 再向上滚出一大截（远超 160px）：按钮出现，且水平居中在对话区底部（而非靠右）。
	h.tester.Scroll(paneCenterX, 320, 0, -900)
	h.tester.Advance(300 * time.Millisecond)
	back, ok := h.tester.Find("回到底部")
	if !ok {
		t.Fatal("距底部超过 160px 后应显示回到底部按钮")
	}
	if back.W != 32 || back.H != 32 {
		t.Fatalf("回到底部按钮尺寸应为 32×32，实际 %v", back)
	}
	btnCenterX := back.X + back.W/2
	if diff := btnCenterX - paneCenterX; diff < -2 || diff > 2 {
		t.Fatalf("回到底部按钮应水平居中在对话区（期望中心 %.1f，实际 %.1f，rect=%v）", paneCenterX, btnCenterX, back)
	}
	// 居中容器设了 PassThrough，按钮左右空白处滚轮仍能正常滚到消息流。
	beforePassY := view.ScrollState.Y
	h.tester.Scroll(back.X-60, back.Y+back.H/2, 0, -40)
	h.tester.Frame()
	if view.ScrollState.Y >= beforePassY {
		t.Fatalf("按钮旁空白区域应穿透滚轮事件：before=%.1f after=%.1f", beforePassY, view.ScrollState.Y)
	}

	// 点击回到底部：按钮立即开始原地退场，列表在 420ms 内按三次缓出单调平滑滑行而不是单帧瞬跳。
	btnSampleX, btnSampleY := int(back.X+back.W/2), int(back.Y)+2
	beforeExitR := h.tester.Image().RGBAAt(btnSampleX, btnSampleY).R
	startY := view.ScrollState.Y
	targetY := view.ScrollState.MaxY
	if err := h.tester.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	if view.ListState.AtEnd() {
		t.Fatal("点击回到底部后应平滑滑行，不应在点击当帧瞬跳到底部")
	}
	if _, ok := h.tester.Find("回到底部"); ok {
		t.Fatal("点击回到底部后按钮应立即进入退场，不应继续留在交互层")
	}

	// 逐段推进检查单调性与三次缓出节奏（前快后慢，无回跳），并在第 1 步（30ms）验证按钮副本留在原位淡出而非塌陷下移。
	prevY := startY
	var halfY float32
	for step := 1; step <= 14; step++ {
		h.tester.Advance(30 * time.Millisecond)
		if step == 1 {
			midExitR := h.tester.Image().RGBAAt(btnSampleX, btnSampleY).R
			if midExitR <= 26 || midExitR >= beforeExitR {
				t.Fatalf("点击后 30ms 按钮应在原像素位置淡出（期望亮度介于底色 25 与原值 %d 之间，实际 %d）", beforeExitR, midExitR)
			}
		}
		curY := view.ScrollState.Y
		if curY < prevY-0.5 {
			t.Fatalf("第 %d 步（%dms）滑行出现回跳：prev=%.1f cur=%.1f", step, step*30, prevY, curY)
		}
		prevY = curY
		if step == 7 { // 210ms = 420ms 一半
			halfY = curY
			if view.ListState.AtEnd() {
				t.Fatalf("滑行到一半（210ms）不应已经落底：y=%.1f max=%.1f", curY, view.ScrollState.MaxY)
			}
		}
	}
	// 三次缓出在 50% 时间处走了 1 - 0.5^3 = 87.5%，应明显超过线性中点 50% 且未越界。
	progressAtHalf := (halfY - startY) / (targetY - startY)
	if progressAtHalf < 0.70 || progressAtHalf > 0.96 {
		t.Fatalf("210ms 处应符合三次缓出节奏（约 0.875），实际进度 %.3f（start=%.1f half=%.1f target=%.1f）", progressAtHalf, startY, halfY, targetY)
	}
	h.tester.Advance(80 * time.Millisecond)
	if !view.ListState.AtEnd() || view.Returning || view.ScrollState.Scrolling() {
		t.Fatalf("滑行结束后应准确落底并恢复跟随：atEnd=%v returning=%v scrolling=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.Returning, view.ScrollState.Scrolling(), view.ScrollState.Y, view.ScrollState.MaxY)
	}

	// 滑行途中流式输出拉长最后一条回复，仍应平滑追到新的真实底部。
	h.tester.Scroll(paneCenterX, 320, 0, -900)
	h.tester.Advance(300 * time.Millisecond)
	if err := h.tester.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	h.tester.Advance(150 * time.Millisecond)
	lastMsg := view.Messages[len(view.Messages)-1]
	lastMsg.Done = false
	for range 12 {
		lastMsg.Text += "\n流式新增的一行回复内容，用来在回底滑行途中撑高消息流底部。"
	}
	h.tester.Frame()
	h.tester.Advance(400 * time.Millisecond)
	if !view.ListState.AtEnd() || view.Returning {
		t.Fatalf("滑行途中内容继续长高，结束后仍应落到新的真实底部：atEnd=%v returning=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.Returning, view.ScrollState.Y, view.ScrollState.MaxY)
	}
	lastMsg.Done = true
	h.tester.Frame()

	// 窗口调宽重排（清除旧行高缓存）后再从高处点击回到底部，滑行途中测量变高行也不应卡在半路。
	h.tester.Scroll(paneCenterX, 320, 0, -1400)
	h.tester.Advance(300 * time.Millisecond)
	h.tester.SetSize(1020, 760)
	h.tester.Frame()
	if err := h.tester.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	h.tester.Advance(500 * time.Millisecond)
	if !view.ListState.AtEnd() || view.Returning {
		t.Fatalf("重排清缓存后点击回到底部仍应准确落底：atEnd=%v returning=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.Returning, view.ScrollState.Y, view.ScrollState.MaxY)
	}
	h.tester.SetSize(1240, 760)
	h.tester.Frame()

	// 滑行途中用户向上滚动应立即打断，不再继续拉回底部。
	h.tester.Scroll(paneCenterX, 320, 0, -900)
	h.tester.Advance(300 * time.Millisecond)
	if err := h.tester.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	h.tester.Advance(120 * time.Millisecond)
	h.tester.Scroll(paneCenterX, 320, 0, -60)
	h.tester.Advance(600 * time.Millisecond)
	if view.ListState.AtEnd() {
		t.Fatal("滑行途中用户向上滚动应打断回底，不应再被拉到底部")
	}

	// 开启减少动态效果时，点击直接一步到位。
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	h.tester.Frame()
	if err := h.tester.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	if !view.ListState.AtEnd() {
		t.Fatal("减少动态效果下点击回到底部应一步到位")
	}

	// 退场过渡原地纯淡出（不往下掉），入场从下方 6px 上浮淡入。
	tr := anim.BackToLatestTransition()
	if tr.Enter == nil || tr.Enter.Y != 6 || tr.Enter.Opacity != 0 {
		t.Fatalf("入场过渡应从下方 6px 淡入，实际 %+v", tr.Enter)
	}
	if tr.Exit == nil || tr.Exit.Y != 0 || tr.Exit.Opacity != 0 {
		t.Fatalf("退场过渡应原地纯淡出（Y=0），实际 %+v", tr.Exit)
	}
}

func (h *harness) waitTerminalText(tab *state.PanelTab, substr string) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for {
			select {
			case fn := <-h.updates:
				fn()
			default:
				goto checked
			}
		}
	checked:
		if tab.Term != nil && strings.Contains(tab.Term.Text(), substr) {
			return
		}
		if time.Now().After(deadline) {
			var got string
			if tab.Term != nil {
				got = tab.Term.Text()
			}
			h.t.Fatalf("等不到终端输出 %q，当前内容 %q", substr, got)
		}
		time.Sleep(15 * time.Millisecond)
		h.tester.Frame()
	}
}

func TestSidePanelToggleTabsAndTerminal(t *testing.T) {
	h := newHarness(t)
	h.settle()

	if h.app.Panels.PanelOpen || len(h.app.Panels.PanelTabs) != 0 {
		t.Fatalf("初始面板应关闭且未启动终端：open=%v tabs=%d", h.app.Panels.PanelOpen, len(h.app.Panels.PanelTabs))
	}
	toggleClosed, ok := h.tester.Find("打开面板")
	if !ok {
		t.Fatal("找不到右上角打开面板按钮")
	}

	// 点击打开面板：首次打开展示「开始」页，不自动启动终端；按钮位置原地不动并切换为「收起面板」。
	if err := h.tester.Click("打开面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.app.Panels.PanelOpen || len(h.app.Panels.PanelTabs) != 1 || h.app.ActivePanelTab().Kind != state.PanelStart {
		t.Fatalf("首次打开面板应展示开始页：open=%v tabs=%d active=%+v", h.app.Panels.PanelOpen, len(h.app.Panels.PanelTabs), h.app.ActivePanelTab())
	}
	toggleOpen, ok := h.tester.Find("收起面板")
	if !ok || toggleOpen.X != toggleClosed.X || toggleOpen.Y != toggleClosed.Y {
		t.Fatalf("面板开关开合时应原地不动：closed=%v open=%v", toggleClosed, toggleOpen)
	}
	if !h.tester.HasText("开始") || !h.tester.HasText("打开面板") || !h.tester.HasText("在会话工作区运行命令") {
		t.Fatalf("打开后应渲染开始页标签与面板卡片，画面上是 %q", h.tester.Texts())
	}
	if _, ok := h.tester.Find("打开项目文件"); ok {
		t.Fatal("顶行不应再出现独立的文件树快捷按钮，应统一收进 + 菜单")
	}
	if _, ok := h.tester.Find("打开 Git"); ok {
		t.Fatal("顶行不应再出现独立的 Git 快捷按钮，应统一收进 + 菜单")
	}

	// 在开始页点击「终端」：原地替换开始页为终端 1，焦点落入终端，可直接键入命令并看到输出。
	if err := h.tester.Click("终端"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if len(h.app.Panels.PanelTabs) != 1 || h.app.ActivePanelTab().Kind != state.PanelTerminal || h.app.ActivePanelTab().Number != 1 {
		t.Fatalf("从开始页启动终端应原地替换为终端 1：tabs=%d active=%+v", len(h.app.Panels.PanelTabs), h.app.ActivePanelTab())
	}
	if !h.tester.HasText("终端 1") || h.tester.HasText("关闭开始") {
		t.Fatalf("顶行应显示终端 1 且不残留开始页，画面上是 %q", h.tester.Texts())
	}

	tab1 := h.app.ActivePanelTab()
	h.tester.Type("echo plume-term-ok")
	h.tester.Key(0, ui.KeyEnter)
	h.waitTerminalText(tab1, "\nplume-term-ok")

	// ⌃` 收起面板：保留后台终端，再按一次恢复同一终端和已有输出。
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	if h.app.Panels.PanelOpen {
		t.Fatal("按 Ctrl+` 应收起面板")
	}
	if len(h.app.Panels.PanelTabs) != 1 || tab1.Term == nil {
		t.Fatalf("收起面板不应销毁后台终端：tabs=%d term=%v", len(h.app.Panels.PanelTabs), tab1.Term)
	}
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	if !h.app.Panels.PanelOpen || h.app.ActivePanelTab() != tab1 {
		t.Fatalf("重新打开应恢复原终端：open=%v active=%v", h.app.Panels.PanelOpen, h.app.ActivePanelTab())
	}
	if !strings.Contains(tab1.Term.Text(), "plume-term-ok") {
		t.Fatalf("重新打开后原终端输出应保留，实际 %q", tab1.Term.Text())
	}

	// 点「+」（添加面板）弹出菜单，在菜单里点「终端」新建终端 2，切回终端 1，再逐个关闭，关完最后一个自动收起面板。
	if err := h.tester.Click("添加面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.app.Panels.PanelAddMenuOpen {
		t.Fatal("点击 + 按钮应打开添加面板弹窗")
	}
	if err := h.tester.Click("终端"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.Panels.PanelAddMenuOpen {
		t.Fatal("从添加面板弹窗选择后应关闭弹窗")
	}
	if len(h.app.Panels.PanelTabs) != 2 || h.app.ActivePanelTab().Number != 2 {
		t.Fatalf("通过添加面板弹窗新建后应切到终端 2：tabs=%d active=%+v", len(h.app.Panels.PanelTabs), h.app.ActivePanelTab())
	}
	if err := h.tester.Click("终端 1"); err != nil {
		t.Fatal(err)
	}
	h.tester.Frame()
	if h.app.ActivePanelTab().Id != tab1.Id {
		t.Fatalf("点击终端 1 应切回终端 1，实际 %+v", h.app.ActivePanelTab())
	}
	if err := h.tester.Click("关闭终端 2"); err != nil {
		t.Fatal(err)
	}
	h.tester.Frame()
	if len(h.app.Panels.PanelTabs) != 1 || !h.app.Panels.PanelOpen {
		t.Fatalf("关闭终端 2 后应保留终端 1 且面板仍开着：tabs=%d open=%v", len(h.app.Panels.PanelTabs), h.app.Panels.PanelOpen)
	}
	if err := h.tester.Click("关闭终端 1"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if len(h.app.Panels.PanelTabs) != 0 || h.app.Panels.PanelOpen {
		t.Fatalf("关掉最后一个终端标签后应收起面板：tabs=%d open=%v", len(h.app.Panels.PanelTabs), h.app.Panels.PanelOpen)
	}

	// 全部关闭后再次点击「打开面板」，应重新展示新的开始页。
	if err := h.tester.Click("打开面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.app.Panels.PanelOpen || len(h.app.Panels.PanelTabs) != 1 || h.app.ActivePanelTab().Kind != state.PanelStart {
		t.Fatalf("关闭所有标签后再次打开应回到开始页：open=%v tabs=%d active=%+v", h.app.Panels.PanelOpen, len(h.app.Panels.PanelTabs), h.app.ActivePanelTab())
	}
	if err := h.tester.Click("关闭开始"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.Panels.PanelOpen || len(h.app.Panels.PanelTabs) != 0 {
		t.Fatalf("关闭开始页后应收起面板：open=%v tabs=%d", h.app.Panels.PanelOpen, len(h.app.Panels.PanelTabs))
	}
}

func TestSidePanelAddMenuPopoverAndShortcuts(t *testing.T) {
	h := newHarness(t)
	projDir := t.TempDir()
	sidebarproj.AddProjectPath(&h.app.App, &h.app.sidebar.projects, projDir)
	projID := ""
	if len(h.app.Projects) > 0 {
		projID = h.app.Projects[len(h.app.Projects)-1].ID
	}
	h.app.Sessions = append(h.app.Sessions, session.Summary{ID: "s-add-menu", Title: "菜单测试会话", ProjectID: projID, CWD: projDir})
	h.app.CurrentID = "s-add-menu"
	h.app.Composer.Panes.EnsureInit()
	h.app.Composer.Panes.Primary.SessionID = "s-add-menu"
	h.settle()

	// 打开面板进入开始页，点击 + 弹出菜单并校验锚点几何与二次点击关闭。
	if err := h.tester.Click("打开面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()

	addBtn, ok := h.tester.Find("添加面板")
	if !ok {
		t.Fatal("找不到面板顶行 + 按钮")
	}
	if err := h.tester.Click("添加面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	menuCard, ok := h.tester.Find("添加面板菜单")
	if !ok {
		t.Fatal("点击 + 后未弹出添加面板菜单")
	}
	assertNear(t, "添加面板菜单宽度", menuCard.W, kit.PopoverWidthDefault)
	assertNear(t, "添加面板菜单左对齐 + 按钮", menuCard.X, addBtn.X)
	assertNear(t, "添加面板菜单顶边距 + 按钮底边 8px", menuCard.Y, addBtn.Y+addBtn.H+kit.PopoverGap)

	// 再点一次 + 按钮应直接关闭，不能被 PressedOutside 抢关后又重开。
	if err := h.tester.Click("添加面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.app.Panels.PanelAddMenuOpen {
		t.Fatal("再次点击 + 按钮应关闭添加面板菜单")
	}

	// 开始页上打开 + 菜单并用快捷键尾键 p 直接打开「项目文件」：原地替换开始页，不留空开始页。
	if err := h.tester.Click("添加面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.tester.Key(0, ui.KeyP)
	h.settle()
	if h.app.Panels.PanelAddMenuOpen {
		t.Fatal("尾键直达打开面板后应关闭添加面板菜单")
	}
	if len(h.app.Panels.PanelTabs) != 1 || h.app.ActivePanelTab().Kind != state.PanelFiles {
		t.Fatalf("从开始页通过 + 菜单打开项目文件应替换开始页：tabs=%d active=%+v", len(h.app.Panels.PanelTabs), h.app.ActivePanelTab())
	}

	// 单实例「项目文件」已打开时，再开 + 菜单：按 p 无效，方向键跳过已置灰项，按 Enter 选中「终端」。
	if err := h.tester.Click("添加面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.tester.Key(0, ui.KeyP)
	h.tester.Frame()
	if !h.app.Panels.PanelAddMenuOpen || len(h.app.Panels.PanelTabs) != 1 {
		t.Fatalf("已打开的单实例项目文件在菜单里应不可重复打开：open=%v tabs=%d", h.app.Panels.PanelAddMenuOpen, len(h.app.Panels.PanelTabs))
	}
	// Down -> Git(0)，再 Down -> 跳过已禁用的项目文件(1) 落到 终端(2)，按 Enter 打开终端 1。
	h.tester.Key(0, ui.KeyDown)
	h.tester.Frame()
	if h.app.Panels.PanelAddMenuIdx != 0 {
		t.Fatalf("第一次按 Down 应高亮 Git(0)，实际 %d", h.app.Panels.PanelAddMenuIdx)
	}
	h.tester.Key(0, ui.KeyDown)
	h.tester.Frame()
	if h.app.Panels.PanelAddMenuIdx != 2 {
		t.Fatalf("第二次按 Down 应跳过禁用的项目文件落到终端(2)，实际 %d", h.app.Panels.PanelAddMenuIdx)
	}
	h.tester.Key(0, ui.KeyEnter)
	h.settle()
	if h.app.Panels.PanelAddMenuOpen || len(h.app.Panels.PanelTabs) != 2 || h.app.ActivePanelTab().Kind != state.PanelTerminal {
		t.Fatalf("按 Enter 应打开终端并关闭菜单：menuOpen=%v tabs=%d active=%+v", h.app.Panels.PanelAddMenuOpen, len(h.app.Panels.PanelTabs), h.app.ActivePanelTab())
	}

	// 再开 + 菜单按 Esc 关闭；再开按 g 直达 Git，焦点不会泄漏到终端里。
	if err := h.tester.Click("添加面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.Panels.PanelAddMenuOpen {
		t.Fatal("按 Escape 应关闭添加面板菜单")
	}

	if err := h.tester.Click("添加面板"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	h.tester.Key(0, ui.KeyR)
	h.settle()
	if h.app.Panels.PanelAddMenuOpen || len(h.app.Panels.PanelTabs) != 3 || h.app.ActivePanelTab().Kind != state.PanelGit {
		t.Fatalf("在添加面板菜单里按 r 应打开 Git：menuOpen=%v tabs=%d active=%+v", h.app.Panels.PanelAddMenuOpen, len(h.app.Panels.PanelTabs), h.app.ActivePanelTab())
	}

	// 面板快捷键切关语义：当前就在 Git 上，按 ⇧⌘R 收起面板；再按 ⌘P 直接打开并切到项目文件；再按 ⌃` 切到终端；再按 ⌃` 收起。
	h.tester.Key(ui.Cmd|ui.Shift, ui.KeyR)
	h.settle()
	if h.app.Panels.PanelOpen {
		t.Fatal("当前停在 Git 面板时按 ⇧⌘R 应收起面板")
	}
	h.tester.Key(ui.Cmd, ui.KeyP)
	h.settle()
	if !h.app.Panels.PanelOpen || h.app.ActivePanelTab().Kind != state.PanelFiles {
		t.Fatalf("按 ⌘P 应展开并切到项目文件：open=%v active=%+v", h.app.Panels.PanelOpen, h.app.ActivePanelTab())
	}
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	if !h.app.Panels.PanelOpen || h.app.ActivePanelTab().Kind != state.PanelTerminal {
		t.Fatalf("在项目文件上按 ⌃` 应切到已有终端而非收起：open=%v active=%+v", h.app.Panels.PanelOpen, h.app.ActivePanelTab())
	}
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	if h.app.Panels.PanelOpen {
		t.Fatal("当前停在终端面板时按 ⌃` 应收起面板")
	}
}

func TestSidePanelEscapeFocusIsolationAndExitRestart(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.tester.Frame()

	// 先启动一轮流式对话。
	h.sendByEnter("测试终端聚焦时的 Esc")
	h.applyUntil("会话建好", func() bool { return h.app.CurrentID != "" })

	// 打开终端面板后焦点在终端里，按 Esc 不应误停正在生成的对话。
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	h.tester.Key(0, ui.KeyEscape)
	h.tester.Frame()
	if h.app.CurrentView().Cancel == nil {
		t.Fatal("焦点在终端内时按 Esc 不应停止对话生成")
	}

	// 收起面板后焦点回到对话输入框，此时按 Esc 正常停下这一轮。
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	h.tester.Key(0, ui.KeyEscape)
	h.applyUntil("停下对话", func() bool { return h.app.CurrentView().Cancel == nil })

	// 重新打开终端，先清空刚才 Esc 留在 sh readline 里的前缀，再执行 exit，验证退出底栏与一键重启。
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	tab := h.app.ActivePanelTab()
	oldTerm := tab.Term
	h.tester.Key(ui.Ctrl, ui.KeyC)
	h.tester.Type("exit 0")
	h.tester.Key(0, ui.KeyEnter)
	h.applyUntil("终端退出", func() bool { return tab.Exited })
	if !h.tester.HasText("shell 已退出（代码 0）。") {
		t.Fatalf("终端退出后应显示退出码提示，画面上是 %q", h.tester.Texts())
	}
	// 底栏「新建终端」与顶行「+」按钮同名，直接点底栏按钮文本所在区域或查底部按钮。
	restartRect, ok := h.tester.Find("shell 已退出（代码 0）。")
	if !ok {
		t.Fatal("找不到终端退出提示行")
	}
	h.tester.ClickAt(1240-kit.CardInset-44, restartRect.Y+restartRect.H/2)
	h.tester.Frame()
	if tab.Exited || tab.Term == nil || tab.Term == oldTerm {
		t.Fatalf("点重启后应启动新终端：exited=%v same=%v", tab.Exited, tab.Term == oldTerm)
	}
}

func TestSidePanelResizeAndNarrowWindow(t *testing.T) {
	h := newHarness(t)
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()

	waitSavedPanelWidth := func(want float32) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			saved, err := state.LoadPreferences(h.app.DataDir)
			if err == nil && saved.PanelWidth == want {
				return
			}
			if time.Now().After(deadline) {
				raw, _ := os.ReadFile(state.PreferencesPath(h.app.DataDir))
				t.Fatalf("落盘面板宽度应为 %v，文件是 %s", want, raw)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	dividerX := func(panelW float32) float32 { return 1240 - kit.CardInset - panelW }

	// 悬停分界线显示调宽光标，移开恢复默认。
	h.tester.Move(dividerX(kit.PanelDefaultWidth), 300)
	if got := h.tester.Cursor(); got != ui.CursorResizeColumn {
		t.Fatalf("悬停面板分界线应显示调宽光标，实际 %v", got)
	}
	h.tester.Move(600, 300)
	if got := h.tester.Cursor(); got != ui.CursorDefault {
		t.Fatalf("移开分界线后应恢复默认光标，实际 %v", got)
	}

	// 向左拖 80px 变宽到 500，松手落盘。
	h.tester.Press(dividerX(kit.PanelDefaultWidth), 300)
	h.tester.Move(dividerX(kit.PanelDefaultWidth+80), 300)
	if h.app.Prefs.PanelWidth != kit.PanelDefaultWidth+80 {
		t.Fatalf("拖宽后偏好宽度应为 %v，实际 %v", kit.PanelDefaultWidth+80, h.app.Prefs.PanelWidth)
	}
	h.tester.Release(dividerX(kit.PanelDefaultWidth+80), 300)
	waitSavedPanelWidth(kit.PanelDefaultWidth + 80)

	// 拖过上限（1240 - 48 - 4 - 248 - 420 = 520）后回拉具备越界滞回。
	maxW := float32(1240 - kit.RailWidth - kit.CardInset - kit.SidebarDefaultWidth - kit.ContentMinWidth)
	h.tester.Press(dividerX(500), 300)
	h.tester.Move(dividerX(maxW+40), 300)
	if h.app.Prefs.PanelWidth != maxW {
		t.Fatalf("拖过上限应夹在 %v，实际 %v", maxW, h.app.Prefs.PanelWidth)
	}
	h.tester.Move(dividerX(maxW+20), 300)
	if h.app.Prefs.PanelWidth != maxW {
		t.Fatalf("指针还在上限外侧时不应提前回缩，实际 %v", h.app.Prefs.PanelWidth)
	}
	h.tester.Move(dividerX(460), 300)
	if h.app.Prefs.PanelWidth != 460 {
		t.Fatalf("指针回到边界内后应跟到 460，实际 %v", h.app.Prefs.PanelWidth)
	}
	h.tester.Release(dividerX(460), 300)
	waitSavedPanelWidth(460)

	// 窗口缩窄只临时收窄显示宽度，不改写偏好宽度；拉宽后恢复。
	h.tester.SetSize(760, 760)
	h.tester.Frame()
	if h.app.Prefs.PanelWidth != 460 {
		t.Fatalf("窄窗不应改写面板偏好宽度，实际 %v", h.app.Prefs.PanelWidth)
	}
	if shown, _, _ := panelframe.PanelWidthFor(&h.app.App, 760, kit.SidebarDefaultWidth); shown >= 300 {
		t.Fatalf("760px 窄窗带侧栏时面板显示宽度应临时收窄，实际 %v", shown)
	}
	h.tester.SetSize(1240, 760)
	h.tester.Frame()

	// 拖过下限夹在 panelMinWidth，双击分界线回默认宽度。
	h.tester.Press(dividerX(460), 300)
	h.tester.Move(dividerX(200), 300)
	if h.app.Prefs.PanelWidth != kit.PanelMinWidth {
		t.Fatalf("拖过下限应夹在 %v，实际 %v", kit.PanelMinWidth, h.app.Prefs.PanelWidth)
	}
	h.tester.Release(dividerX(200), 300)
	waitSavedPanelWidth(kit.PanelMinWidth)

	h.tester.ClickAt(dividerX(kit.PanelMinWidth), 300)
	h.tester.ClickAt(dividerX(kit.PanelMinWidth), 300)
	if h.app.Prefs.PanelWidth != kit.PanelDefaultWidth {
		t.Fatalf("双击分界线应恢复默认宽度 %v，实际 %v", kit.PanelDefaultWidth, h.app.Prefs.PanelWidth)
	}
	waitSavedPanelWidth(kit.PanelDefaultWidth)

	// 拖拽/双击分界线后焦点已离开终端：第一次 ⌃` 先聚焦终端，第二次 ⌃` 才收起面板；收起后分界线不再响应悬停。
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	if !h.app.Panels.PanelOpen {
		t.Fatal("焦点在终端外时第一次 ⌃` 应先聚焦终端而不收起面板")
	}
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	h.tester.Move(dividerX(kit.PanelDefaultWidth), 300)
	if got := h.tester.Cursor(); got == ui.CursorResizeColumn {
		t.Fatal("面板收起后不应再命中调宽热区")
	}
}

func TestSidePanelInitErrorFallback(t *testing.T) {
	h := newHarness(t)
	fail := true
	realNew := h.app.Panels.NewTerminal
	h.app.Panels.NewTerminal = func(opts terminal.Options) (*terminal.Terminal, error) {
		if fail {
			return nil, errors.New("mock pty unavailable")
		}
		return realNew(opts)
	}
	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	if !h.tester.HasText("终端无法启动") || !h.tester.HasText("mock pty unavailable") {
		t.Fatalf("启动失败时应展示降级提示，画面上是 %q", h.tester.Texts())
	}
	fail = false
	if err := h.tester.Click("重试"); err != nil {
		t.Fatal(err)
	}
	h.tester.Frame()
	if tab := h.app.ActivePanelTab(); tab == nil || tab.InitErr != "" || tab.Term == nil {
		t.Fatalf("重试后应成功启动终端：%+v", tab)
	}
}

type testTerminalPipe struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (p *testTerminalPipe) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *testTerminalPipe) Write(b []byte) (int, error) { return len(b), nil }
func (p *testTerminalPipe) Close() error {
	_ = p.w.Close()
	return p.r.Close()
}

func TestTerminalResizeFrozenDuringDrag(t *testing.T) {
	h := newHarness(t)
	h.app.Panels.NewTerminal = func(opts terminal.Options) (*terminal.Terminal, error) {
		r, w := io.Pipe()
		opts.Conn = &testTerminalPipe{r: r, w: w}
		opts.ShellIntegration = true
		return terminal.New(opts)
	}

	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	tab := h.app.ActivePanelTab()
	if tab == nil || tab.Term == nil {
		t.Fatal("终端标签未创建")
	}

	feedPrompt := func() {
		tab.Term.Feed([]byte("\x1b]133;A;cl=line;redraw=1\aplume$ \x1b]133;B\a"))
		h.tester.Frame()
		if got := tab.Term.Text(); !strings.Contains(got, "plume$") {
			t.Fatalf("喂入提示符后终端应包含 plume$，实际是 %q", got)
		}
	}
	feedPrompt()

	dividerX := func(panelW float32) float32 { return 1240 - kit.CardInset - panelW }
	colsBefore, _ := tab.Term.Size()

	// 拖拽右侧面板分界线（先缩窄再拉宽）：拖拽期间不触发终端列数变更，提示符不被清空。
	h.tester.Press(dividerX(kit.PanelDefaultWidth), 300)
	h.tester.Move(dividerX(340), 300)
	if cols, _ := tab.Term.Size(); cols != colsBefore {
		t.Fatalf("拖拽面板缩窄期间终端列数应保持 %d，实际变为 %d", colsBefore, cols)
	}
	if got := tab.Term.Text(); !strings.Contains(got, "plume$") {
		t.Fatalf("拖拽面板缩窄期间提示符不应被清空闪烁，实际是 %q", got)
	}
	h.tester.Move(dividerX(500), 300)
	if cols, _ := tab.Term.Size(); cols != colsBefore {
		t.Fatalf("拖拽面板拉宽期间终端列数应保持 %d，实际变为 %d", colsBefore, cols)
	}
	if got := tab.Term.Text(); !strings.Contains(got, "plume$") {
		t.Fatalf("拖拽面板拉宽期间提示符不应被清空闪烁，实际是 %q", got)
	}

	// 松手后一次性提交新宽度，终端列数增大。
	h.tester.Release(dividerX(500), 300)
	h.tester.Frame()
	colsAfterPanelDrag, _ := tab.Term.Size()
	if colsAfterPanelDrag <= colsBefore {
		t.Fatalf("松手后终端列数应大于拖拽前的 %d，实际是 %d", colsBefore, colsAfterPanelDrag)
	}

	// 侧栏拖拽挤压右侧面板时同样在拖拽期间冻结终端宽度，松手后一次性提交。
	feedPrompt()
	h.tester.Press(kit.RailWidth+kit.SidebarDefaultWidth, 300)
	h.tester.Move(kit.RailWidth+340, 300)
	if cols, _ := tab.Term.Size(); cols != colsAfterPanelDrag {
		t.Fatalf("拖拽侧栏挤压面板期间终端列数应保持 %d，实际变为 %d", colsAfterPanelDrag, cols)
	}
	if got := tab.Term.Text(); !strings.Contains(got, "plume$") {
		t.Fatalf("拖拽侧栏挤压面板期间提示符不应被清空闪烁，实际是 %q", got)
	}
	h.tester.Release(kit.RailWidth+340, 300)
	h.tester.Frame()
	colsAfterSidebarDrag, _ := tab.Term.Size()
	if colsAfterSidebarDrag >= colsAfterPanelDrag {
		t.Fatalf("侧栏拖宽挤压松手后终端列数应小于 %d，实际是 %d", colsAfterPanelDrag, colsAfterSidebarDrag)
	}
}
