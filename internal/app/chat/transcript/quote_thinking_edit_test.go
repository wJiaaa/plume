// quote_thinking_edit_test.go 验证选区引用浮条滚动零重建、思考计时器延迟动态启停与内联编辑 Esc 不劫持。
package transcript

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func TestSelectionQuotePopoverScrollsWithoutRebuild(t *testing.T) {
	a := newWiringTestApp()
	cp := a.Composer.Panes.Primary
	cp.SessionID = "sess-sel"
	cp.PaneRect = ui.Rect{X: 0, Y: 0, W: 640, H: 480}
	sv := &state.SessionView{Id: "sess-sel"}
	sv.SelQuote.HasAnchor = true
	sv.SelQuote.Dismissed = false
	sv.SelQuote.AnchorLocalX = 160
	sv.SelQuote.AnchorTopDocY = 260
	sv.SelQuote.AnchorSpanH = 24
	a.Views["sess-sel"] = sv

	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	palSig := ui.NewSignal(p)
	scrollY := ui.NewSignal(float32(0))
	var quotes []string
	host := &Host{Deps: Deps{AddQuote: func(rawText, from string) { quotes = append(quotes, from+":"+rawText) }}}

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		selHost := ui.Box().Key("sel-host").Style(s.Width(s.Fill), s.Height(s.Fill)).Focusable().AutoFocus()
		newView(a, host).buildSelectionQuoteHostCore(
			sv, cp, selHost,
			func() ui.Rect { return ui.Rect{X: 0, Y: 0, W: 640, H: 480} },
			func() ui.Rect { return ui.Rect{X: 20, Y: 260, W: 300, H: 24} },
			nil,
			func() string { return "划选内容" },
			func() string { return "assistant" },
			scrollY.Get, nil, nil, theme.Reader(),
		)
	}, 640, 480)
	tt.Frame()
	tt.Frame()

	beforeRect, ok := tt.Find("引用到输入框")
	if !ok {
		t.Fatalf("初始选区浮条应渲染「引用到输入框」，画面=%q", tt.Texts())
	}
	// 向上滚动 60px：浮条应原地跟移而不销毁重建。
	scrollY.Set(60)
	tt.Frame()
	afterRect, ok := tt.Find("引用到输入框")
	if !ok {
		t.Fatalf("滚动后选区浮条仍应可见，画面=%q", tt.Texts())
	}
	if afterRect.Y >= beforeRect.Y-20 {
		t.Fatalf("滚动 60px 后浮条应随 scrollY 向上移动：before=%+v after=%+v", beforeRect, afterRect)
	}
	if err := tt.Click("引用到输入框"); err != nil {
		t.Fatalf("点击引用按钮失败: %v", err)
	}
	if len(quotes) != 1 || quotes[0] != "assistant:划选内容" {
		t.Fatalf("点击后应添加引用，got=%v", quotes)
	}
	palSig.Set(theme.Compute(true, s.Hex("#3b82f6"), 0))
	tt.Frame()
	assertCleanReactive(t, tt)
}

func TestSelectionQuotePopoverReactsToComposerOverlays(t *testing.T) {
	a := newWiringTestApp()
	cp := a.Composer.Panes.Primary
	cp.SessionID = "sess-sel-overlay"
	cp.PaneRect = ui.Rect{X: 0, Y: 0, W: 640, H: 480}
	sv := &state.SessionView{Id: "sess-sel-overlay"}
	sv.SelQuote.HasAnchor = true
	sv.SelQuote.Dismissed = false
	sv.SelQuote.AnchorLocalX = 160
	sv.SelQuote.AnchorTopDocY = 260
	sv.SelQuote.AnchorSpanH = 24
	a.Views["sess-sel-overlay"] = sv

	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		selHost := ui.Box().Key("sel-overlay-host").Style(s.Width(s.Fill), s.Height(s.Fill)).Focusable().AutoFocus()
		newView(a, &Host{}).buildSelectionQuoteHostCore(
			sv, cp, selHost,
			func() ui.Rect { return ui.Rect{X: 0, Y: 0, W: 640, H: 480} },
			func() ui.Rect { return ui.Rect{X: 20, Y: 260, W: 300, H: 24} },
			nil,
			func() string { return "划选内容" },
			func() string { return "assistant" },
			func() float32 { return 0 }, nil, nil, theme.Reader(),
		)
	}, 640, 480)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	if !tt.HasText("引用到输入框") {
		t.Fatalf("初始选区浮条应可见，画面=%q", tt.Texts())
	}

	comp := cp.EnsureComposer()
	compSig := comp.ComposerSignals()

	// 焦点不变时打开/关闭自动补全应通过 WatchAutocompleteRev 响应式隐藏与恢复划选浮条。
	comp.Ac.Open = true
	compSig.BumpAutocomplete()
	tt.Frame()
	if tt.HasText("引用到输入框") {
		t.Fatalf("打开补全浮层后应立即隐藏划选引用条，画面=%q", tt.Texts())
	}
	comp.Ac.Open = false
	compSig.BumpAutocomplete()
	tt.Frame()
	if !tt.HasText("引用到输入框") {
		t.Fatalf("关闭补全浮层后应恢复划选引用条，画面=%q", tt.Texts())
	}

	// 焦点不变时打开/关闭引文预览与粘贴预览应通过 WatchDraftRev 响应式隐藏与恢复划选浮条。
	comp.QuotePreviewID = "q-1"
	compSig.BumpDraft()
	tt.Frame()
	if tt.HasText("引用到输入框") {
		t.Fatalf("打开引文预览后应立即隐藏划选引用条，画面=%q", tt.Texts())
	}
	comp.QuotePreviewID = ""
	comp.PastePreviewID = "p-1"
	compSig.BumpDraft()
	tt.Frame()
	if tt.HasText("引用到输入框") {
		t.Fatalf("打开粘贴预览后应立即隐藏划选引用条，画面=%q", tt.Texts())
	}
	comp.PastePreviewID = ""
	compSig.BumpDraft()
	tt.Frame()
	if !tt.HasText("引用到输入框") {
		t.Fatalf("关闭粘贴预览后应恢复划选引用条，画面=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestThinkingBlockTimerStartsDynamicallyWhenThinkingBegins(t *testing.T) {
	a := newWiringTestApp()
	cp := a.Composer.Panes.Primary
	cp.SessionID = "sess-think"
	msg := &statetranscript.ChatMessage{Id: 7, Thinking: "初始思考", Done: false} // 挂载首帧 ThinkingStartedAt 为零
	sv := &state.SessionView{Id: "sess-think", Messages: []*statetranscript.ChatMessage{msg}, Cancel: func() {}}
	a.Views["sess-think"] = sv

	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	palSig := ui.NewSignal(p)
	liveSig := ui.NewSignal(true)

	var mountNow time.Time
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		if mountNow.IsZero() {
			mountNow = ui.Current().Now()
		}
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12)).Children(func() {
			newView(a, nil).buildThinkingBlockLiveFor(sv, cp, msg, liveSig.Get)
		})
	}, 640, 240)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 挂载之后思考时间戳才落定并通知会话消息信号：计时器必须动态启动！
	msg.ThinkingStartedAt = mountNow
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	tt.Advance(2200 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("2s") {
		t.Fatalf("思考开始后推进 2.2s 计时器应动态启动并展示 2s，画面=%q", tt.Texts())
	}

	// 思考结束后停表并转为总结文案。
	msg.Done = true
	msg.ThinkingDurationMs = 3000
	liveSig.Set(false)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	assertCleanReactive(t, tt)
}

func TestInlineEditEscapeCancelsWithoutGlobalShortcutHijack(t *testing.T) {
	a := newWiringTestApp()
	cp := a.Composer.Panes.Primary
	cp.SessionID = "sess-edit"
	msg := &statetranscript.ChatMessage{Id: 9, Mine: true, Text: "原消息", InlineEditing: true, InlineEditDraft: "草稿内容", InlineEditFocus: true}
	sv := &state.SessionView{Id: "sess-edit", Messages: []*statetranscript.ChatMessage{msg}}
	a.Views["sess-edit"] = sv

	canceled := false
	host := &Host{Deps: Deps{CancelInlineEdit: func(m *statetranscript.ChatMessage) { canceled = true; m.InlineEditing = false }}}
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12)).Children(func() {
			newView(a, host).buildUserBubbleFor(sv, cp, msg, func() bool { return true }, func() bool { return false }, false, nil, nil, nil, func() float32 { return 520 }, nil, nil)
		})
	}, 640, 260)
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !canceled || msg.InlineEditing {
		t.Fatalf("编辑框内按 Esc 应正常取消内联编辑：canceled=%v editing=%v", canceled, msg.InlineEditing)
	}
	assertCleanReactive(t, tt)
}

func setupDragSelectionScrollChatPane(t *testing.T, id string) (*pane.ChatPane, *statetranscript.TranscriptViewport, *ui.Tester) {
	t.Helper()
	sv := makeMultiRoundView(id, 2, true)
	sv.Messages[1].Text = "划选滚动测试首段正文，用于确认向下拖选能越过底部输入框顺滑滚屏。\n\n" +
		"```go\n" +
		"func veryLongFunctionNameForHorizontalCodeBlockDragScroll(alpha, beta, gamma, delta, epsilon, zeta string) string {\n" +
		"    return alpha + beta + gamma + delta + epsilon + zeta\n" +
		"}\n" +
		"```\n\n" +
		sv.Messages[1].Text

	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("off")
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "划选滚动测试", CWD: "/tmp/drag-select"}})
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 900
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	host := &Host{Deps: Deps{Composer: &composer.Host{Tools: &chattools.Host{}}}}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.5)
	tt := ui.NewTester(func() {
		c := ui.Current()
		mainWin := a.MainWindow()
		c.Root().ObserveInput(func(ev ui.InputEvent) {
			mainWin.ObserveRootInput(ev, c.Now())
		})
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, host, cp)
	}, 900, 720)
	tt.SetLocale("zh-Hans")
	for range 4 {
		tt.Advance(16 * time.Millisecond)
	}
	vp := a.TranscriptViewportFor(cp, sv)
	if vp == nil || vp.ListEl == nil || vp.ScrollState == nil {
		t.Fatalf("对话列表视口未完成挂载")
	}
	return cp, vp, tt
}

func TestTranscriptDragSelectionAutoScrollsAndQuoteBarScrolls(t *testing.T) {
	const topPara = "划选滚动测试首段正文，用于确认向下拖选能越过底部输入框顺滑滚屏。"
	const codeBody = "func veryLongFunctionNameForHorizontalCodeBlockDragScroll(alpha, beta, gamma, delta, epsilon, zeta string) string {\n    return alpha + beta + gamma + delta + epsilon + zeta\n}"

	t.Run("drag_down_above_floating_composer_and_no_false_trigger_on_visible_line", func(t *testing.T) {
		cp, vp, tt := setupDragSelectionScrollChatPane(t, "drag-sel-down")
		st := vp.ScrollState
		vp.ListEl.Element.ScrollTo(0, 0)
		for range 4 {
			tt.Advance(16 * time.Millisecond)
		}
		listRect := vp.ListEl.Bounds()
		dockH := cp.EnsureComposerDockH().Peek()
		if dockH <= 24 {
			t.Fatalf("浮动输入区应已测量高度，got=%.1f", dockH)
		}

		// 在输入框上方可见正文行内水平划选不应误触发自动滚屏。
		if midRect, ok := tt.Find("要点 A：回合 1 小节 1 的验证条目"); ok {
			p1 := ui.Point{X: midRect.X + 4, Y: midRect.Y + midRect.H/2}
			p2 := ui.Point{X: midRect.X + 120, Y: midRect.Y + midRect.H/2}
			tt.PressButton(p1, 0, 1)
			tt.MoveTo(p2)
			for range 6 {
				tt.Advance(16 * time.Millisecond)
			}
			tt.ReleaseButton(p2, 0)
			if st.Y() > 1 {
				t.Fatalf("在可见正文行水平划选不应误触发下滚：Y=%.1f", st.Y())
			}
		}

		// 从顶部正文按住向下拖到浮动输入框上沿（无需拖出窗口底边），应连续自动下滚并扩展选区。
		anchor, ok := tt.Find(topPara)
		if !ok {
			t.Fatalf("未找到首段正文，texts=%q", tt.Texts())
		}
		startPt := ui.Point{X: anchor.X + 6, Y: anchor.Y + anchor.H/2}
		aboveComposer := ui.Point{X: startPt.X + 40, Y: listRect.Y + listRect.H - dockH - 12}
		tt.PressButton(startPt, 0, 1)
		tt.MoveTo(aboveComposer)
		for range 30 {
			tt.Advance(16 * time.Millisecond)
		}
		scrolledY := st.Y()
		tt.ReleaseButton(aboveComposer, 0)
		tt.Key(ui.Cmd, ui.KeyC)
		copied := tt.Clipboard()

		if scrolledY < 200 {
			t.Fatalf("拖选到浮动输入框上沿应触发连续自动下滚：Y=%.1f dockH=%.1f listRect=%+v", scrolledY, dockH, listRect)
		}
		if !strings.Contains(copied, "小节 1.4") {
			t.Fatalf("自动下滚后的选区应延伸至初始视口下方段落，copiedLen=%d", len(copied))
		}
		assertCleanReactive(t, tt)
	})

	t.Run("drag_down_from_horizontal_code_block_scrolls_transcript", func(t *testing.T) {
		cp, vp, tt := setupDragSelectionScrollChatPane(t, "drag-sel-code")
		st := vp.ScrollState
		vp.ListEl.Element.ScrollTo(0, 0)
		for range 4 {
			tt.Advance(16 * time.Millisecond)
		}
		listRect := vp.ListEl.Bounds()
		dockH := cp.EnsureComposerDockH().Peek()
		codeRect, ok := tt.Find(codeBody)
		if !ok {
			t.Fatalf("未找到代码块正文，texts=%q", tt.Texts())
		}
		startPt := ui.Point{X: codeRect.X + 24, Y: codeRect.Y + codeRect.H/2}
		aboveComposer := ui.Point{X: startPt.X + 20, Y: listRect.Y + listRect.H - dockH - 8}
		tt.PressButton(startPt, 0, 1)
		tt.MoveTo(aboveComposer)
		for range 30 {
			tt.Advance(16 * time.Millisecond)
		}
		scrolledY := st.Y()
		tt.ReleaseButton(aboveComposer, 0)
		tt.Key(ui.Cmd, ui.KeyC)
		copied := tt.Clipboard()

		if scrolledY < 150 {
			t.Fatalf("从横向滚动代码块内向下拖选应穿透至外层会话列表自动下滚：Y=%.1f", scrolledY)
		}
		if !strings.Contains(copied, "第 1 轮回复概览") {
			t.Fatalf("从代码块向下拖选后应选中代码块下方正文，copiedLen=%d", len(copied))
		}
		assertCleanReactive(t, tt)
	})

	t.Run("drag_up_from_bottom_scrolls_up_and_releases_follow", func(t *testing.T) {
		_, vp, tt := setupDragSelectionScrollChatPane(t, "drag-sel-up")
		st := vp.ScrollState
		vp.ListEl.ScrollToEnd()
		for range 4 {
			tt.Advance(16 * time.Millisecond)
		}
		listRect := vp.ListEl.Bounds()
		startY := st.Y()
		midPt := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
		pastTop := ui.Point{X: midPt.X, Y: listRect.Y - 12}
		tt.PressButton(midPt, 0, 1)
		tt.MoveTo(pastTop)
		for range 25 {
			tt.Advance(16 * time.Millisecond)
		}
		endY := st.Y()
		tt.ReleaseButton(pastTop, 0)
		tt.Frame()

		if endY >= startY-150 || vp.ListEl.AtEnd() {
			t.Fatalf("从底部向上拖选超出顶边应自动上滚并脱离跟底：startY=%.1f endY=%.1f AtEnd=%v", startY, endY, vp.ListEl.AtEnd())
		}
		assertCleanReactive(t, tt)
	})

	t.Run("trackpad_scroll_over_selection_quote_bar_scrolls_transcript", func(t *testing.T) {
		_, vp, tt := setupDragSelectionScrollChatPane(t, "drag-sel-quote-scroll")
		st := vp.ScrollState
		vp.ListEl.Element.ScrollTo(0, 0)
		for range 4 {
			tt.Advance(16 * time.Millisecond)
		}
		anchor, ok := tt.Find(topPara)
		if !ok {
			t.Fatalf("未找到首段正文")
		}
		p1 := ui.Point{X: anchor.X + 4, Y: anchor.Y + anchor.H/2}
		p2 := ui.Point{X: anchor.X + 160, Y: anchor.Y + anchor.H/2}
		tt.PressButton(p1, 0, 1)
		tt.MoveTo(p2)
		tt.ReleaseButton(p2, 0)
		for range 4 {
			tt.Advance(16 * time.Millisecond)
		}
		quoteRect, ok := tt.Find("引用到输入框")
		if !ok {
			t.Fatalf("划选松手后应弹出「引用到输入框」浮条，texts=%q", tt.Texts())
		}
		midQuote := ui.Point{X: quoteRect.X + quoteRect.W/2, Y: quoteRect.Y + quoteRect.H/2}
		tt.SendScroll(midQuote, ui.ScrollEvent{DY: 24, Precise: true, Phase: ui.ScrollBegan})
		for range 5 {
			tt.Advance(16 * time.Millisecond)
			tt.SendScroll(midQuote, ui.ScrollEvent{DY: 24, Precise: true, Phase: ui.ScrollMoved})
		}
		tt.Advance(16 * time.Millisecond)
		tt.SendScroll(midQuote, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
		tt.Advance(16 * time.Millisecond)

		if st.Y() < 40 {
			t.Fatalf("光标停在「引用到输入框」浮条上双指下滚应透传给会话列表：Y=%.1f", st.Y())
		}
		assertCleanReactive(t, tt)
	})
}
