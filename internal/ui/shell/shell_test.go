package shell

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/magpie"
	"plume/internal/prefs"
	"plume/internal/session"
	"plume/internal/ui/chat"
	"plume/internal/ui/design"
	"plume/internal/ui/modelpicker"
	"plume/internal/ui/settings"
	"plume/internal/ui/sidebar"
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

type testBackend struct {
	store   *session.Store
	agent   *agent.Agent
	model   *scriptedModel
	usedIDs *[]string
}

func (b *testBackend) ListSessions(ctx context.Context) ([]session.Summary, error) {
	return b.store.List(ctx)
}

func (b *testBackend) CreateSession(ctx context.Context) (session.Summary, error) {
	return b.store.Create(ctx)
}

func (b *testBackend) LoadMessages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	return b.store.Messages(ctx, sessionID)
}

func (b *testBackend) PrepareTurn(modelID string) TurnFunc {
	*b.usedIDs = append(*b.usedIDs, modelID)
	turnAgent := b.agent
	turnModel := b.model
	return func(ctx context.Context, sessionID, text string, onDelta func(string)) (llm.Message, error) {
		return turnAgent.Send(ctx, turnModel, sessionID, text, onDelta)
	}
}

// harness 把后台送回主线程的更新排成队，由测试在自己的 goroutine 上执行，模拟 Window.Update。
type harness struct {
	t       *testing.T
	app     *App
	tester  *ui.Tester
	store   *session.Store
	model   *scriptedModel
	usedIDs []string
	updates chan func()
}

var testGateway = GatewayStatus{
	Connected:    true,
	Models:       []GatewayModel{{ID: "company/a", Name: "模型 A", Context: 400_000}, {ID: "company/b", Name: "模型 B"}},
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
	backend := &testBackend{
		store:   store,
		agent:   agent.New(store),
		model:   h.model,
		usedIDs: &h.usedIDs,
	}
	h.app = New(Options{
		DataDir:      dataDir,
		AgentDir:     magpie.AgentDir(dataDir),
		InitialPrefs: DefaultPreferences(),
		Backend:      backend,
		Update:       func(fn func()) { h.updates <- fn },
	})
	t.Cleanup(func() { h.app.Close() })
	h.tester = ui.NewTester(h.app.View, 1240, 760)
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
	if view := h.app.currentView(); !h.app.isViewRunning(view) {
		h.t.Fatalf("按 Enter 没有发出去，输入框里是 %q", h.app.chat.Input)
	}
}

func TestWithoutMagpie(t *testing.T) {
	h := newHarness(t)
	if !h.tester.HasText(chat.Greeting(h.tester.Now())) {
		t.Errorf("没接 Magpie 时欢迎页应显示问候语，画面上是 %q", h.tester.Texts())
	}
	if _, ok := h.tester.Find(design.AppName); ok {
		t.Errorf("欢迎页不应显示多余品牌文字 %q，画面上是 %q", design.AppName, h.tester.Texts())
	}
	if h.tester.HasText("先在设置 › 模型里把 Plume 接到 Magpie") || h.tester.HasText("今天想做点什么？") {
		t.Errorf("欢迎页不应显示多余副标题文案，画面上是 %q", h.tester.Texts())
	}
	h.tester.Type("你好")
	h.tester.Key(0, ui.KeyEnter)
	if h.app.currentView() != nil {
		t.Error("没有模型时不应发出消息")
	}
	if err := h.tester.Click("连接 Magpie"); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if !h.app.settings.Open || !h.tester.HasText(magpie.AgentDir(h.app.dataDir)) {
		t.Errorf("应打开设置的模型页并写出 Agent 插件文件夹，画面上是 %q", h.tester.Texts())
	}
}

func TestSendFromWelcome(t *testing.T) {
	h := newHarness(t)
	h.app.SetGateway(testGateway)
	h.tester.Frame()
	if !h.tester.HasText("模型 B") || h.app.prefs.Model != "magpie/company/b" {
		t.Errorf("应选上 Magpie 给的默认模型，偏好 %+v，画面上是 %q", h.app.prefs, h.tester.Texts())
	}

	h.sendByEnter("第一句话")
	if !h.tester.HasText("第一句话") || !h.tester.HasText("Thinking…") {
		t.Errorf("发出后画面上是 %q", h.tester.Texts())
	}
	h.applyUntil("会话建好", func() bool { return h.app.currentID != "" })
	h.model.next <- "**流式**"
	h.model.next <- "回复"
	close(h.model.next)
	h.applyUntil("回复答完", func() bool { return !h.app.isViewRunning(h.app.currentView()) })
	h.applyUntil("侧栏拿到标题", func() bool { return len(h.app.sessions) == 1 && h.app.sessions[0].Title == "第一句话" })
	h.settle()

	if len(h.usedIDs) != 1 || h.usedIDs[0] != "company/b" {
		t.Errorf("用的模型 %q", h.usedIDs)
	}
	reply := h.app.currentView().Messages[1]
	if reply.Text != "**流式**回复" || h.tester.HasText("Thinking…") || h.tester.HasText("Writing…") || h.tester.HasText("tokens") {
		t.Errorf("回复 %q，画面上是 %q", reply.Text, h.tester.Texts())
	}
	stored, err := h.store.Messages(context.Background(), h.app.currentID)
	if err != nil || len(stored) != 2 || stored[1].Text() != "**流式**回复" {
		t.Errorf("会话库里 %+v，错误 %v", stored, err)
	}

	// 回到新对话，再从侧栏点回来：消息从会话库里读。
	sessionID := h.app.currentID
	h.app.openSession("")
	h.tester.Frame()
	if !h.tester.HasText(chat.Greeting(h.tester.Now())) {
		t.Errorf("新对话应是欢迎页，画面上是 %q", h.tester.Texts())
	}
	delete(h.app.views, sessionID)
	h.app.openSession(sessionID)
	h.applyUntil("读出会话", func() bool { return !h.app.currentView().Loading })
	h.settle()
	if !h.tester.HasText("第一句话") || len(h.app.currentView().Messages) != 2 {
		t.Errorf("重新打开的会话，画面上是 %q", h.tester.Texts())
	}
	h.app.stepHistory(-1)
	if h.app.currentID != "" {
		t.Errorf("后退应回到新对话，现在是 %q", h.app.currentID)
	}
}

func TestStop(t *testing.T) {
	h := newHarness(t)
	h.app.SetGateway(testGateway)
	h.tester.Frame()
	h.sendByEnter("写长一点")
	h.applyUntil("会话建好", func() bool { return h.app.currentID != "" })
	h.model.next <- "开头"
	h.applyUntil("第一段", func() bool { return h.app.currentView().Messages[1].Text == "开头" })
	if err := h.tester.Click("停止"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("停下", func() bool { return !h.app.isViewRunning(h.app.currentView()) })
	h.settle()
	if !h.tester.HasText("已停止") {
		t.Errorf("画面上是 %q", h.tester.Texts())
	}
	stored, _ := h.store.Messages(context.Background(), h.app.currentID)
	if len(stored) != 2 || stored[1].StopReason != llm.StopAborted {
		t.Errorf("停下的回复应照样存下：%+v", stored)
	}
}

func TestRunningIndicatorLifecycle(t *testing.T) {
	h := newHarness(t)
	h.app.SetGateway(testGateway)
	h.tester.Frame()

	h.sendByEnter("讲一下运行行")
	h.applyUntil("会话建好", func() bool { return h.app.currentID != "" })

	// 等首字期间显示运行行；纯空白还不算正文开口，满 15 秒提示「静候回音」。
	if !h.tester.HasText("Thinking…") || h.tester.HasText("tokens") || h.tester.HasText("tok/s") {
		t.Fatalf("等首字时应只显示思考短语与耗时，画面上是 %q", h.tester.Texts())
	}
	h.model.next <- "   \n"
	h.applyUntil("收到空白", func() bool { return h.app.currentView().Messages[1].Text == "   \n" })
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
		want := h.app.currentView().Messages[1].Text + part
		h.model.next <- part
		h.applyUntil("收到正文增量", func() bool { return h.app.currentView().Messages[1].Text == want })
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

	// 断流满 4 秒：收起 tok/s，行尾提示「静候下文 4 秒」。
	h.tester.Advance(2 * time.Second)
	if h.tester.HasText("tok/s") || !h.tester.HasText("静候下文 4 秒") {
		t.Fatalf("断流满 4 秒应收起 tok/s 并提示静候下文，画面上是 %q", h.tester.Texts())
	}

	// 恢复出字后当帧再次隐藏；回复结束、末尾渐显期间也不闪回运行行。
	sendChunk("收尾一句")
	if h.tester.HasText("静候下文") || h.tester.HasText("tokens") || h.tester.HasText("tok/s") {
		t.Fatalf("恢复出字后应立即隐藏运行行，画面上是 %q", h.tester.Texts())
	}
	close(h.model.next)
	h.applyUntil("回复答完", func() bool { return !h.app.isViewRunning(h.app.currentView()) })
	if h.tester.HasText("tokens") || h.tester.HasText("tok/s") || h.tester.HasText("静候下文") {
		t.Fatalf("答完淡入收尾期间不应闪回运行行，画面上是 %q", h.tester.Texts())
	}
	h.settle()
}

func TestGatewayModelChoice(t *testing.T) {
	h := newHarness(t)
	h.app.SetGateway(testGateway)
	h.app.chooseModel(modelpicker.IndexByID(h.app.models, "magpie/company/a"))

	// Magpie 没换默认模型时，重读网关不会把人选的盖回去。
	h.app.SetGateway(testGateway)
	if model, _ := h.app.activeModel(); model.ModelID != "company/a" {
		t.Errorf("人选的模型被盖掉了：%q", model.ModelID)
	}
	// Magpie 在 Agent 页换了模型，跟着换。
	changed := testGateway
	changed.DefaultModel = "company/a"
	changed.Models = changed.Models[:1]
	h.app.SetGateway(changed)
	if model, _ := h.app.activeModel(); model.ModelID != "company/a" || model.Window != "400K" {
		t.Errorf("模型 %+v", model)
	}
	h.app.SetGateway(GatewayStatus{})
	if _, ok := h.app.activeModel(); ok {
		t.Error("Magpie 断开后不应还有模型")
	}

	// 偏好按顺序写盘。
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, _ := os.ReadFile(prefs.Path(h.app.dataDir))
		var saved prefs.Value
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
			saved, err := LoadPreferences(h.app.dataDir)
			if err == nil && saved.SidebarWidth == want {
				return
			}
			if time.Now().After(deadline) {
				raw, _ := os.ReadFile(prefs.Path(h.app.dataDir))
				t.Fatalf("落盘侧栏宽度应为 %v，文件是 %s", want, raw)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// 悬停在分界处显示左右调宽光标，移开恢复默认。
	h.tester.Move(design.SidebarDefaultWidth, 300)
	if got := h.tester.Cursor(); got != ui.CursorResizeColumn {
		t.Fatalf("悬停侧栏边界应显示调宽光标，实际是 %v", got)
	}
	h.tester.Move(400, 300)
	if got := h.tester.Cursor(); got != ui.CursorDefault {
		t.Fatalf("移开后应恢复默认光标，实际是 %v", got)
	}

	// 拖宽 100px，侧栏开关位置同步右移，松手后落盘。
	toggleBefore, ok := h.tester.Find("收起侧边栏 (" + design.ShortcutLabel("B") + ")")
	if !ok {
		t.Fatal("找不到侧栏开关")
	}
	h.tester.Move(design.SidebarDefaultWidth, 300)
	h.tester.Press(design.SidebarDefaultWidth, 300)
	h.tester.Move(design.SidebarDefaultWidth+100, 300)
	if h.app.prefs.SidebarWidth != design.SidebarDefaultWidth+100 {
		t.Fatalf("拖宽后宽度应为 %v，实际 %v", design.SidebarDefaultWidth+100, h.app.prefs.SidebarWidth)
	}
	toggleAfter, ok := h.tester.Find("收起侧边栏 (" + design.ShortcutLabel("B") + ")")
	if !ok || toggleAfter.X != toggleBefore.X+100 {
		t.Fatalf("侧栏开关应跟着右移 100px：之前 %v，之后 %v", toggleBefore, toggleAfter)
	}
	h.tester.Release(design.SidebarDefaultWidth+100, 300)
	waitSavedWidth(design.SidebarDefaultWidth + 100)

	// 拖过上限后回拉：指针回到边界内之前保持上限，过线后重新跟手。
	startX := h.app.prefs.SidebarWidth
	h.tester.Press(startX, 300)
	h.tester.Move(design.SidebarMaxWidth+40, 300)
	if h.app.prefs.SidebarWidth != design.SidebarMaxWidth {
		t.Fatalf("拖过上限应夹在 %v，实际 %v", design.SidebarMaxWidth, h.app.prefs.SidebarWidth)
	}
	h.tester.Move(design.SidebarMaxWidth+20, 300)
	if h.app.prefs.SidebarWidth != design.SidebarMaxWidth {
		t.Fatalf("指针还在上限外侧时不应提前回缩，实际 %v", h.app.prefs.SidebarWidth)
	}
	h.tester.Move(400, 300)
	if h.app.prefs.SidebarWidth != 400 {
		t.Fatalf("指针回到边界内后应跟到 400，实际 %v", h.app.prefs.SidebarWidth)
	}
	h.tester.Release(400, 300)
	waitSavedWidth(400)

	// 窗口缩窄只临时收窄实际显示宽度，不改写偏好；窗口拉宽后恢复。
	h.tester.SetSize(760, 760)
	h.tester.Frame()
	if h.app.prefs.SidebarWidth != 400 {
		t.Fatalf("窗口缩窄不应改写偏好宽度，实际 %v", h.app.prefs.SidebarWidth)
	}
	if shown, _ := sidebar.WidthFor(h.app.prefs.SidebarWidth, 760); shown != 340 {
		t.Fatalf("760px 窗口下侧栏显示宽度应夹到 340，实际 %v", shown)
	}
	toggleNarrow, ok := h.tester.Find("收起侧边栏 (" + design.ShortcutLabel("B") + ")")
	if !ok || toggleNarrow.X != 340-10-28 {
		t.Fatalf("窄窗下侧栏开关应停在 %v，实际 %v", 340-10-28, toggleNarrow)
	}
	h.tester.SetSize(1240, 760)
	h.tester.Frame()
	toggleWide, ok := h.tester.Find("收起侧边栏 (" + design.ShortcutLabel("B") + ")")
	if !ok || toggleWide.X != 400-10-28 {
		t.Fatalf("窗口拉宽后侧栏开关应回到 %v，实际 %v", 400-10-28, toggleWide)
	}

	// 拖过下限夹在 design.SidebarMinWidth。
	h.tester.Press(400, 300)
	h.tester.Move(180, 300)
	if h.app.prefs.SidebarWidth != design.SidebarMinWidth {
		t.Fatalf("拖过下限应夹在 %v，实际 %v", design.SidebarMinWidth, h.app.prefs.SidebarWidth)
	}
	h.tester.Release(180, 300)
	waitSavedWidth(design.SidebarMinWidth)

	// 双击边界恢复默认宽度。
	h.tester.ClickAt(design.SidebarMinWidth, 300)
	h.tester.ClickAt(design.SidebarMinWidth, 300)
	if h.app.prefs.SidebarWidth != design.SidebarDefaultWidth {
		t.Fatalf("双击边界应恢复默认宽度 %v，实际 %v", design.SidebarDefaultWidth, h.app.prefs.SidebarWidth)
	}
	waitSavedWidth(design.SidebarDefaultWidth)

	// 先拖到 310，再收起侧栏：收起后边界不再响应，重新展开后保持 310。
	h.tester.Press(design.SidebarDefaultWidth, 300)
	h.tester.Move(310, 300)
	h.tester.Release(310, 300)
	waitSavedWidth(310)

	h.tester.Key(ui.Cmd, ui.KeyB)
	h.settle()
	h.tester.Move(310, 300)
	if got := h.tester.Cursor(); got == ui.CursorResizeColumn {
		t.Fatal("侧栏收起后不应再命中调宽热区")
	}
	h.tester.Key(ui.Cmd, ui.KeyB)
	h.settle()
	if h.app.prefs.SidebarWidth != 310 {
		t.Fatalf("重新展开后宽度应保持 310，实际 %v", h.app.prefs.SidebarWidth)
	}
	toggleRestored, ok := h.tester.Find("收起侧边栏 (" + design.ShortcutLabel("B") + ")")
	if !ok || toggleRestored.X != 310-10-28 {
		t.Fatalf("重新展开后侧栏开关应在 %v，实际 %v", 310-10-28, toggleRestored)
	}
}

func TestTopBarNavButtonsBesideTrafficLights(t *testing.T) {
	h := newHarness(t)
	h.tester.SetTitleBar(ui.TitleBar{Height: 40, Left: 72})
	h.settle()

	back, ok := h.tester.Find("后退")
	if !ok {
		t.Fatal("找不到后退按钮")
	}
	forward, ok := h.tester.Find("前进")
	if !ok {
		t.Fatal("找不到前进按钮")
	}
	toggle, ok := h.tester.Find("收起侧边栏 (" + design.ShortcutLabel("B") + ")")
	if !ok {
		t.Fatal("找不到侧栏开关")
	}
	if back.X != 82 || forward.X != back.X+28+4 {
		t.Fatalf("后退/前进应紧挨红绿灯右侧（x=82 起）：back=%v forward=%v", back, forward)
	}
	if back.Y != toggle.Y || forward.Y != toggle.Y {
		t.Fatalf("后退/前进应与侧栏开关垂直对齐：back=%v forward=%v toggle=%v", back, forward, toggle)
	}
	if forward.X+forward.W >= toggle.X {
		t.Fatalf("展开时后退/前进不应压到侧栏开关：forward=%v toggle=%v", forward, toggle)
	}

	// 收起侧栏：后退/前进位置不变，侧栏开关退到前进按钮右侧且不重叠。
	h.tester.Key(ui.Cmd, ui.KeyB)
	h.settle()
	backCollapsed, ok := h.tester.Find("后退")
	if !ok || backCollapsed.X != back.X {
		t.Fatalf("收起后后退按钮位置不应变化：before=%v after=%v", back, backCollapsed)
	}
	toggleCollapsed, ok := h.tester.Find("展开侧边栏 (" + design.ShortcutLabel("B") + ")")
	if !ok || toggleCollapsed.X != forward.X+forward.W+4 {
		t.Fatalf("收起后侧栏开关应在前进按钮右侧 4px：forward=%v toggle=%v", forward, toggleCollapsed)
	}
}

func TestBackToLatestButtonPositionAndGlide(t *testing.T) {
	h := newHarness(t)
	h.tester.SetDark(true)
	h.app.SetGateway(testGateway)

	// 准备一段足够长、可滚多屏的对话，使列表初始停在底部。
	view := &chat.SessionState{ID: "long-chat"}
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
		view.Messages = append(view.Messages, &chat.Message{
			ID:        i + 1,
			Mine:      mine,
			Text:      text,
			Done:      true,
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
	}
	h.app.views[view.ID] = view
	h.app.currentID = view.ID
	h.settle()

	if !view.ListState.AtEnd() {
		t.Fatal("初始应停在消息流底部")
	}
	if _, ok := h.tester.Find("回到底部"); ok {
		t.Fatal("在底部时不应显示回到底部按钮")
	}

	// 在对话区中央向上轻滚一格（<= 160px）：离开底部但未达显现门槛，按钮不应出现。
	paneLeft := design.SidebarDefaultWidth
	paneRight := float32(1240) - design.CardInset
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
	if !view.ListState.AtEnd() || view.ScrollState.Scrolling() {
		t.Fatalf("滑行结束后应准确落底并恢复跟随：atEnd=%v scrolling=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.ScrollState.Scrolling(), view.ScrollState.Y, view.ScrollState.MaxY)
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
	if !view.ListState.AtEnd() || view.ScrollState.Scrolling() {
		t.Fatalf("滑行途中内容继续长高，结束后仍应落到新的真实底部：atEnd=%v scrolling=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.ScrollState.Scrolling(), view.ScrollState.Y, view.ScrollState.MaxY)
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
	if !view.ListState.AtEnd() || view.ScrollState.Scrolling() {
		t.Fatalf("重排清缓存后点击回到底部仍应准确落底：atEnd=%v scrolling=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.ScrollState.Scrolling(), view.ScrollState.Y, view.ScrollState.MaxY)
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
	tr := design.BackToLatestTransition()
	if tr.Enter == nil || tr.Enter.Y != 6 || tr.Enter.Opacity != 0 {
		t.Fatalf("入场过渡应从下方 6px 淡入，实际 %+v", tr.Enter)
	}
	if tr.Exit == nil || tr.Exit.Y != 0 || tr.Exit.Opacity != 0 {
		t.Fatalf("退场过渡应原地纯淡出（Y=0），实际 %+v", tr.Exit)
	}
}

func findRepoManifest(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		candidate := filepath.Join(dir, "mygo.json")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("未找到仓库根目录 mygo.json")
		}
		dir = parent
	}
}

func TestWelcomeAndAboutBrandLogo(t *testing.T) {
	// 核对 mygo.json 中应用名与代码常量保持一致（大写 Plume）。
	rawManifest, err := os.ReadFile(findRepoManifest(t))
	if err != nil {
		t.Fatalf("读取 mygo.json 失败：%v", err)
	}
	var manifest struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatalf("解析 mygo.json 失败：%v", err)
	}
	if design.AppName != "Plume" {
		t.Fatalf("AppName 应为 Plume，实际 %q", design.AppName)
	}
	if manifest.Name != design.AppName {
		t.Fatalf("mygo.json 应用名应为 %q，实际 %q", design.AppName, manifest.Name)
	}
	if manifest.Version != design.AppVersion {
		t.Fatalf("mygo.json 版本 %q 与 AppVersion %q 不一致", manifest.Version, design.AppVersion)
	}

	assertLogoRendered := func(t *testing.T, tester *ui.Tester, rect ui.Rect, dark bool, scene string) {
		t.Helper()
		if rect.W != 56 || rect.H != 56 {
			t.Fatalf("%s 标志尺寸应为 56×56，实际 %v", scene, rect)
		}
		img := tester.Image()
		// 检查四角透明透出当前主题画布底色（绝无浅色正方“膏药”）。
		wantBG := uint8(255)
		if dark {
			wantBG = 25 // #191919
		}
		corners := [][2]int{
			{int(rect.X) + 1, int(rect.Y) + 1},
			{int(rect.X) + 1, int(rect.Y+rect.H) - 2},
			{int(rect.X+rect.W) - 2, int(rect.Y+rect.H) - 2},
		}
		for _, pt := range corners {
			c := img.RGBAAt(pt[0], pt[1])
			if absDiffU8(c.R, wantBG) > 3 || absDiffU8(c.G, wantBG) > 3 || absDiffU8(c.B, wantBG) > 3 {
				t.Fatalf("%s（dark=%v）标志外角 (%d,%d) 应透出画布底色 %d，实际 RGBA=%v", scene, dark, pt[0], pt[1], wantBG, c)
			}
		}
		// 检查标志内部真实渲染出钴蓝轮廓与深藏蓝面罩。
		var bluePx, darkPx int
		for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
			for x := int(rect.X); x < int(rect.X+rect.W); x++ {
				c := img.RGBAAt(x, y)
				if int(c.B)-int(c.R) > 80 && c.B > 150 {
					bluePx++
				}
				if c.R < 35 && c.G < 45 && c.B < 65 && c.B > c.R+10 {
					darkPx++
				}
			}
		}
		if bluePx < 200 || darkPx < 100 {
			t.Fatalf("%s（dark=%v）标志区域未正常绘制羽灵主体：bluePx=%d darkPx=%d rect=%v", scene, dark, bluePx, darkPx, rect)
		}
	}

	for _, dark := range []bool{false, true} {
		h := newHarness(t)
		h.tester.SetDark(dark)
		h.app.SetGateway(testGateway)
		h.settle()

		// 1. 欢迎页：问候语与 56×56 透明羽灵标志水平居中，不显示多余品牌文字与副标题。
		greeting := chat.Greeting(h.tester.Now())
		if !h.tester.HasText(greeting) {
			t.Fatalf("欢迎页（dark=%v）应显示问候语，画面上是 %q", dark, h.tester.Texts())
		}
		if _, ok := h.tester.Find(design.AppName); ok {
			t.Fatalf("欢迎页（dark=%v）不应显示多余品牌文字 %q，画面上是 %q", dark, design.AppName, h.tester.Texts())
		}
		if h.tester.HasText("今天想做点什么？") || h.tester.HasText("先在设置 › 模型里把 Plume 接到 Magpie") {
			t.Fatalf("欢迎页（dark=%v）不应显示多余副标题文案，画面上是 %q", dark, h.tester.Texts())
		}
		welcomeLogo, ok := h.tester.Find("Plume 标志")
		if !ok {
			t.Fatalf("欢迎页（dark=%v）找不到 Plume 标志", dark)
		}
		greetingRect, ok := h.tester.Find(greeting)
		if !ok {
			t.Fatalf("欢迎页（dark=%v）找不到问候语 %q", dark, greeting)
		}
		if gap := greetingRect.Y - (welcomeLogo.Y + welcomeLogo.H); gap < 15 || gap > 17 {
			t.Fatalf("欢迎页（dark=%v）标志与问候语垂直间距应为 16px，实际 %.1f（logo=%v greeting=%v）", dark, gap, welcomeLogo, greetingRect)
		}
		paneCenterX := (design.SidebarDefaultWidth + (1240 - design.CardInset)) / 2
		logoCenterX := welcomeLogo.X + welcomeLogo.W/2
		if diff := logoCenterX - paneCenterX; diff < -2 || diff > 2 {
			t.Fatalf("欢迎页标志应水平居中在对话区（期望 %.1f，实际 %.1f，rect=%v）", paneCenterX, logoCenterX, welcomeLogo)
		}
		assertLogoRendered(t, h.tester, welcomeLogo, dark, "欢迎页")

		// 最小窗口尺寸下欢迎页标志仍完整位于视口内。
		h.tester.SetSize(760, 500)
		h.settle()
		narrowLogo, ok := h.tester.Find("Plume 标志")
		if !ok || narrowLogo.Y < 0 || narrowLogo.Y+narrowLogo.H > 500 {
			t.Fatalf("最小窗口下欢迎页标志应完整可见：ok=%v rect=%v", ok, narrowLogo)
		}
		h.tester.SetSize(1240, 760)
		h.settle()

		// 2. 设置 › 关于页：切到非空会话以卸下欢迎页，确保 Find 唯一命中关于页的 Plume 标志。
		h.app.views["about-check"] = &chat.SessionState{
			ID:       "about-check",
			Messages: []*chat.Message{{ID: 1, Mine: true, Text: "hello", Done: true, CreatedAt: h.tester.Now()}},
		}
		h.app.currentID = "about-check"
		h.settle()
		if _, ok := h.tester.Find("Plume 标志"); ok {
			t.Fatalf("切离欢迎页后不应再残留欢迎页标志（dark=%v）", dark)
		}

		h.tester.Key(ui.Cmd, ui.KeyComma)
		h.settle()
		if !h.app.settings.Open {
			t.Fatalf("按 ⌘, 应打开设置弹窗（dark=%v）", dark)
		}
		// 左侧设置导航中「关于」分组标题紧邻「关于」导航项，点击其下方一行命中导航按钮。
		aboutHeader, ok := h.tester.Find("关于")
		if !ok {
			t.Fatalf("设置导航中找不到关于分组（dark=%v）", dark)
		}
		h.tester.ClickAt(aboutHeader.X+aboutHeader.W/2, aboutHeader.Y+aboutHeader.H+16)
		h.settle()
		if h.app.settings.Section != settings.SecAbout {
			t.Fatalf("点击关于导航项后应切到关于页，实际 %q（dark=%v）", h.app.settings.Section, dark)
		}
		if !h.tester.HasText("Plume") || !h.tester.HasText("v"+design.AppVersion) || !h.tester.HasText(h.app.dataDir) {
			t.Fatalf("关于页（dark=%v）应显示 Plume、版本号与数据目录，画面上是 %q", dark, h.tester.Texts())
		}
		aboutLogo, ok := h.tester.Find("Plume 标志")
		if !ok {
			t.Fatalf("关于页（dark=%v）找不到 Plume 标志", dark)
		}
		assertLogoRendered(t, h.tester, aboutLogo, dark, "关于页")
	}
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestWelcomeComposerVerticalCentering(t *testing.T) {
	h := newHarness(t)
	h.tester.SetDark(true)
	h.app.SetGateway(testGateway)

	type sample struct {
		canvasTop, canvasBottom      float32
		canvasCenterX, canvasCenterY float32
		logoRect, greetingRect       ui.Rect
		composerRect                 ui.Rect
		deltaX, deltaY               float32
		topMargin, bottomMargin      float32
	}

	measure := func(winW, winH int, scene string) sample {
		t.Helper()
		h.tester.SetSize(winW, winH)
		h.settle()

		sidebarW, _ := sidebar.WidthFor(h.app.prefs.SidebarWidth, float32(winW))
		// 右侧欢迎页主画布即 main-frame 1px 内边框之内、chat-top-row 之下的 chat-pane 区域。
		const border float32 = 1
		topRowH := design.MainToolbarHeight - 2*design.CardInset
		canvasLeft := sidebarW + border
		canvasRight := float32(winW) - design.CardInset - border
		canvasTop := design.CardInset + border + topRowH
		canvasBottom := float32(winH) - design.CardInset - border

		logoRect, ok := h.tester.Find("Plume 标志")
		if !ok {
			t.Fatalf("%s 找不到 Plume 标志", scene)
		}
		greeting := chat.Greeting(h.tester.Now())
		greetingRect, ok := h.tester.Find(greeting)
		if !ok {
			t.Fatalf("%s 找不到问候语 %q", scene, greeting)
		}
		inputRect, ok := h.tester.Find("消息")
		if !ok {
			t.Fatalf("%s 找不到消息输入框", scene)
		}
		sendRect, ok := h.tester.Find("发送")
		if !ok {
			t.Fatalf("%s 找不到发送按钮", scene)
		}

		// composer-tray 外框：上/左/右贴合 TextArea 外 1px 边框，下边为工具栏底边距 10px 加 1px 边框。
		composerLeft := inputRect.X - border
		composerRight := inputRect.X + inputRect.W + border
		composerTop := inputRect.Y - border
		composerBottom := sendRect.Y + sendRect.H + 10 + border
		composerRect := ui.Rect{
			X: composerLeft,
			Y: composerTop,
			W: composerRight - composerLeft,
			H: composerBottom - composerTop,
		}

		// 像素核验：深色画布底色为 #191919（R=25），验证 composerRect 上边外侧 2px 为画布底色、
		// 内侧为输入框卡片底色，确保测量矩形与实际绘制的 Composer 卡片完全一致。
		img := h.tester.Image()
		midX := int(composerRect.X + composerRect.W/2)
		aboveBG := img.RGBAAt(midX, int(composerRect.Y)-2)
		insideTop := img.RGBAAt(midX, int(composerRect.Y)+2)
		insideBottom := img.RGBAAt(midX, int(composerRect.Y+composerRect.H)-3)
		if absDiffU8(aboveBG.R, 25) > 2 {
			t.Fatalf("%s 输入框卡片上外侧像素应为画布底色 25，实际 RGBA=%v（composer=%v）", scene, aboveBG, composerRect)
		}
		if insideTop.R <= 26 || insideBottom.R <= 26 {
			t.Fatalf("%s 输入框卡片内侧像素应亮于画布底色 25，实际 top=%v bottom=%v（composer=%v）", scene, insideTop, insideBottom, composerRect)
		}

		canvasCenterX := (canvasLeft + canvasRight) / 2
		canvasCenterY := (canvasTop + canvasBottom) / 2
		composerCenterX := composerRect.X + composerRect.W/2
		composerCenterY := composerRect.Y + composerRect.H/2

		s := sample{
			canvasTop:     canvasTop,
			canvasBottom:  canvasBottom,
			canvasCenterX: canvasCenterX,
			canvasCenterY: canvasCenterY,
			logoRect:      logoRect,
			greetingRect:  greetingRect,
			composerRect:  composerRect,
			deltaX:        composerCenterX - canvasCenterX,
			deltaY:        composerCenterY - canvasCenterY,
			topMargin:     logoRect.Y - canvasTop,
			bottomMargin:  canvasBottom - (composerRect.Y + composerRect.H),
		}
		t.Logf("%s: canvas=[Y:%.1f..%.1f, centerY=%.1f, centerX=%.1f] composer=[Y:%.1f..%.1f, H=%.1f, centerY=%.1f, centerX=%.1f] deltaY=%.2fpx deltaX=%.2fpx topMargin=%.1fpx bottomMargin=%.1fpx",
			scene, canvasTop, canvasBottom, canvasCenterY, canvasCenterX,
			composerRect.Y, composerRect.Y+composerRect.H, composerRect.H, composerCenterY, composerCenterX,
			s.deltaY, s.deltaX, s.topMargin, s.bottomMargin)
		return s
	}

	assertHeaderRhythm := func(s sample, scene string) {
		t.Helper()
		if gap := s.greetingRect.Y - (s.logoRect.Y + s.logoRect.H); gap < 15 || gap > 17 {
			t.Fatalf("%s Logo 与问候语间距应为 16px，实际 %.1f", scene, gap)
		}
		if gap := s.composerRect.Y - (s.greetingRect.Y + s.greetingRect.H); gap < 31 || gap > 33 {
			t.Fatalf("%s 问候语与输入框间距应为 32px，实际 %.1f", scene, gap)
		}
		if diff := absF32((s.logoRect.X + s.logoRect.W/2) - s.canvasCenterX); diff > 2 {
			t.Fatalf("%s Logo 应水平居中（偏差 %.2fpx > 2px）", scene, diff)
		}
		if diff := absF32((s.greetingRect.X + s.greetingRect.W/2) - s.canvasCenterX); diff > 2 {
			t.Fatalf("%s 问候语应水平居中（偏差 %.2fpx > 2px）", scene, diff)
		}
	}

	// 1. 标准窗口（1240×760）与高窗口（1440×960）：输入框水平+垂直严格居中（误差 <= 2px）。
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"标准窗口 1240x760", 1240, 760},
		{"高窗口 1440x960", 1440, 960},
	} {
		s := measure(tc.w, tc.h, tc.name)
		if absF32(s.deltaY) > 2 {
			t.Fatalf("%s 输入框垂直居中偏差 %.2fpx 超出 2px（主画布中心 Y=%.1f，输入框中心 Y=%.1f）",
				tc.name, s.deltaY, s.canvasCenterY, s.composerRect.Y+s.composerRect.H/2)
		}
		if absF32(s.deltaX) > 2 {
			t.Fatalf("%s 输入框水平居中偏差 %.2fpx 超出 2px", tc.name, s.deltaX)
		}
		if s.topMargin < 0 || s.bottomMargin < 0 {
			t.Fatalf("%s 欢迎页内容越界：topMargin=%.1f bottomMargin=%.1f", tc.name, s.topMargin, s.bottomMargin)
		}
		assertHeaderRhythm(s, tc.name)
	}

	// 2. 最小窗口（760×500）：Logo/问候语不超出主画布顶边，输入框不超出底边，且默认高度下仍居中。
	minSample := measure(760, 500, "最小窗口 760x500")
	if minSample.topMargin < 0 {
		t.Fatalf("最小窗口 Logo 超出主画布顶边：logoY=%.1f canvasTop=%.1f", minSample.logoRect.Y, minSample.canvasTop)
	}
	if minSample.greetingRect.Y < minSample.canvasTop {
		t.Fatalf("最小窗口问候语超出主画布顶边：greetingY=%.1f canvasTop=%.1f", minSample.greetingRect.Y, minSample.canvasTop)
	}
	if minSample.bottomMargin < 0 {
		t.Fatalf("最小窗口输入框超出主画布底边：composerBottom=%.1f canvasBottom=%.1f",
			minSample.composerRect.Y+minSample.composerRect.H, minSample.canvasBottom)
	}
	if absF32(minSample.deltaX) > 2 {
		t.Fatalf("最小窗口输入框水平居中偏差 %.2fpx 超出 2px", minSample.deltaX)
	}
	if absF32(minSample.deltaY) > 2 {
		t.Fatalf("最小窗口默认高度下输入框垂直居中偏差 %.2fpx 超出 2px", minSample.deltaY)
	}
	assertHeaderRhythm(minSample, "最小窗口 760x500")

	// 3. 多行输入撑满 8 行上限：验证标准窗口仍严格居中、最小窗口仍不越界。
	baseHeight := minSample.composerRect.H
	h.app.chat.Input = "第 1 行\n第 2 行\n第 3 行\n第 4 行\n第 5 行\n第 6 行\n第 7 行\n第 8 行"
	h.tester.Frame()

	stdMulti := measure(1240, 760, "标准窗口 1240x760 多行(8行)")
	if stdMulti.composerRect.H <= baseHeight+80 {
		t.Fatalf("8 行输入应明显撑高输入框：baseH=%.1f multiH=%.1f", baseHeight, stdMulti.composerRect.H)
	}
	if absF32(stdMulti.deltaY) > 2 {
		t.Fatalf("标准窗口多行输入时输入框仍应垂直居中，偏差 %.2fpx", stdMulti.deltaY)
	}
	if stdMulti.topMargin < 0 || stdMulti.bottomMargin < 0 {
		t.Fatalf("标准窗口多行输入越界：topMargin=%.1f bottomMargin=%.1f", stdMulti.topMargin, stdMulti.bottomMargin)
	}
	assertHeaderRhythm(stdMulti, "标准窗口 1240x760 多行(8行)")

	minMulti := measure(760, 500, "最小窗口 760x500 多行(8行)")
	if minMulti.topMargin < 0 {
		t.Fatalf("最小窗口多行输入时 Logo 不得超出主画布顶边：logoY=%.1f canvasTop=%.1f", minMulti.logoRect.Y, minMulti.canvasTop)
	}
	if minMulti.bottomMargin < 0 {
		t.Fatalf("最小窗口多行输入时输入框不得超出主画布底边：composerBottom=%.1f canvasBottom=%.1f",
			minMulti.composerRect.Y+minMulti.composerRect.H, minMulti.canvasBottom)
	}
	if absF32(minMulti.deltaX) > 2 {
		t.Fatalf("最小窗口多行输入时输入框应保持水平居中，偏差 %.2fpx", minMulti.deltaX)
	}
	assertHeaderRhythm(minMulti, "最小窗口 760x500 多行(8行)")

	// 4. 浅色模式下清空输入回到默认态：验证居中精度在浅色主题下完全一致。
	h.app.chat.Input = ""
	h.tester.SetDark(false)
	h.tester.SetSize(1240, 760)
	h.settle()
	lightInput, ok := h.tester.Find("消息")
	if !ok {
		t.Fatal("浅色模式找不到消息输入框")
	}
	lightSend, ok := h.tester.Find("发送")
	if !ok {
		t.Fatal("浅色模式找不到发送按钮")
	}
	lightCenterY := ((lightInput.Y - 1) + (lightSend.Y + lightSend.H + 10 + 1)) / 2
	const stdCanvasCenterY = (design.CardInset + 1 + (design.MainToolbarHeight - 2*design.CardInset) + (760 - design.CardInset - 1)) / 2
	if diff := absF32(lightCenterY - stdCanvasCenterY); diff > 2 {
		t.Fatalf("浅色模式标准窗口输入框垂直居中偏差 %.2fpx > 2px", diff)
	}
}
