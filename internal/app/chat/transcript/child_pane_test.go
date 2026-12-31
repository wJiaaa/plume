// child_pane_test.go 无头验证通用嵌入式子会话组件 ChildPane 的多模式渲染、审批认领、拖放隔离、主题热切换与滚动条避让。
package transcript

import (
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

type stubOverlayState struct {
	hasModal   func() bool
	watchModal func() bool
	watchAny   func() bool
}

func (s stubOverlayState) HasModalBackdropOpen() bool   { return s.hasModal != nil && s.hasModal() }
func (s stubOverlayState) WatchModalBackdropOpen() bool { return s.watchModal != nil && s.watchModal() }
func (s stubOverlayState) WatchAnyOverlayOpen() bool    { return s.watchAny != nil && s.watchAny() }

func TestChildPaneLightDarkSlotsAndNoChromeAt340x640(t *testing.T) {
	a := newWiringTestApp()
	a.ReplaceSessionList([]session.Summary{
		{ID: "child-s1", Title: "代码评审子会话", CWD: "/tmp/proj", Owner: "plume.subagents"},
		{ID: "child-empty", Title: "空白子会话", CWD: "/tmp/proj", Owner: "plume.side-chat"},
	})
	a.Views["child-s1"] = &state.SessionView{
		Id: "child-s1",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请核查并发锁边界", Done: true},
			{
				Id:       2,
				Seq:      1,
				Mine:     false,
				Thinking: "先检查互斥锁和通道关闭顺序。",
				Text:     "已检查锁边界，建议缩短临界区。",
				Done:     true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "tc-1", Name: "edit_file", Done: true, DiffAdded: 4, DiffRemoved: 2},
				},
			},
			{Id: 3, Seq: 2, Mine: true, Text: "顺便看看边界用例", Done: true},
			{Id: 4, Seq: 3, Mine: false, Text: "边界用例已覆盖完毕。", Done: true},
			{Id: 5, Seq: 4, Mine: true, Text: "输出总结即可", Done: true},
			{Id: 6, Seq: 5, Mine: false, Text: "总结：零竞态风险。", Done: true},
		},
		Queue: []session.QueueItem{{ID: "q-1", Text: "后续再补一轮压测"}},
	}
	a.Views["child-empty"] = &state.SessionView{Id: "child-empty"}

	cp := NewChildPane(nil)
	darkSig := ui.NewSignal(false)
	readOnlySig := ui.NewSignal(false)
	currentSIDSig := ui.NewSignal("child-s1")
	withAboveSlotSig := ui.NewSignal(true)
	headerClicks := 0
	aboveClicks := 0

	type buildKey struct {
		dark      bool
		readOnly  bool
		sid       string
		withAbove bool
	}

	tester := ui.NewTester(func() {
		palMemo := ui.NewMemo(func() theme.Palette {
			return theme.Compute(darkSig.Get(), s.RGB(59, 130, 246), 1.0)
		})
		theme.Bind(palMemo)
		ui.DynamicOn(func() buildKey {
			return buildKey{
				dark:      darkSig.Get(),
				readOnly:  readOnlySig.Get(),
				sid:       currentSIDSig.Get(),
				withAbove: withAboveSlotSig.Get(),
			}
		}, func(bk buildKey) {
			opts := ChildPaneOptions{
				PaneID:    "subagent-detail",
				SessionID: bk.sid,
				Width:     340,
				Height:    640,
				ReadOnly:  bk.readOnly,
				HeaderSlot: func() {
					pal := theme.Reader()
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:       "hdr-slot-btn",
						Label:     func() string { return "子智能体头部槽" },
						Tone:      primitive.ToneCard,
						Height:    28,
						FillWidth: true,
						Padding:   s.Padding(0, 8),
						OnClick:   func() { headerClicks++ },
						Children: func(_ primitive.InteractiveState) {
							ui.Text("子智能体头部槽").Style(s.FontSize(12), s.TextColor(palInk(pal)), s.SingleLine(true))
						},
					})
				},
			}
			if bk.withAbove {
				opts.AboveComposerSlot = func() {
					pal := theme.Reader()
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:       "above-slot-btn",
						Label:     func() string { return "输入框上方协作槽" },
						Tone:      primitive.ToneCard,
						Height:    26,
						FillWidth: true,
						Padding:   s.Padding(0, 8),
						OnClick:   func() { aboveClicks++ },
						Children: func(_ primitive.InteractiveState) {
							ui.Text("输入框上方协作槽").Style(s.FontSize(12), s.TextColor(palMuted(pal)), s.SingleLine(true))
						},
					})
				}
			}
			cp.Build(a, opts)
		})
	}, 340, 640)
	defer tester.Close()
	tester.SetLocale("zh-Hans")

	tester.Frame()
	tester.Frame()
	var compCardRect ui.Rect
	if sub := cp.Lookup("subagent-detail"); sub != nil {
		compCardRect = sub.Composer.ComposerHandle.Bounds()
	}
	for _, want := range []string{"子智能体头部槽", "输入框上方协作槽", "顺便看看边界用例", "总结：零竞态风险。", "后续再补一轮压测"} {
		if !tester.HasText(want) {
			t.Fatalf("340x640 浅色子窗格应渲染 %q，实际画面=%q", want, tester.Texts())
		}
	}
	if navInfo, ok := tester.AccessByRole(ui.RoleGroup, locales.In("zh-Hans").ChatQuestionNavLabel()); ok {
		t.Fatalf("340px 窄子会话（左留白 28px < 48px）下应自动隐藏 QuestionNav，实际渲染于 %+v", navInfo.Bounds)
	}
	if _, ok := tester.Find(locales.In("zh-Hans").ChatComposerLabel()); !ok {
		t.Fatalf("非只读模式应渲染富文本输入框，实际画面=%q", tester.Texts())
	}
	if math.Abs(float64(compCardRect.X-16)) > 1 || math.Abs(float64(340-(compCardRect.X+compCardRect.W)-16)) > 1 || math.Abs(float64(640-(compCardRect.Y+compCardRect.H)-19)) > 1 {
		t.Fatalf("340x640 子会话输入框应保持左右 16px、底 19px 外边距，实际 rect=%+v", compCardRect)
	}
	if got := cp.Lookup("subagent-detail"); got == nil || got.Mode != pane.ModeChild || got.StageW != 340 || got.SessionID != "child-s1" {
		t.Fatalf("ChatPane 元数据不符：%+v", got)
	}
	if err := tester.Click("子智能体头部槽"); err != nil {
		t.Fatalf("点击 HeaderSlot 失败: %v", err)
	}
	if err := tester.Click("输入框上方协作槽"); err != nil {
		t.Fatalf("点击 AboveComposerSlot 失败: %v", err)
	}
	if headerClicks != 1 || aboveClicks != 1 {
		t.Fatalf("插槽点击计数不符：header=%d above=%d", headerClicks, aboveClicks)
	}

	// 深色模式 + 默认 BuildChatPaneFor 路径（无 AboveComposerSlot）。
	darkSig.Set(true)
	withAboveSlotSig.Set(false)
	tester.Frame()
	tester.Frame()
	if !tester.HasText("子智能体头部槽") || !tester.HasText("顺便看看边界用例") {
		t.Fatalf("深色模式下子窗格渲染异常，画面=%q", tester.Texts())
	}

	// 空白子会话：跳过欢迎大卡片，直接呈现输入框与头部槽。
	currentSIDSig.Set("child-empty")
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("Plume Logo"); ok {
		t.Fatalf("空白子会话不应渲染主舞台欢迎大卡，画面=%q", tester.Texts())
	}
	if _, ok := tester.Find(locales.In("zh-Hans").ChatComposerLabel()); !ok {
		t.Fatalf("空白子会话仍应渲染输入框，画面=%q", tester.Texts())
	}

	// ReadOnly 模式：仅渲染消息流，不渲染输入框。
	currentSIDSig.Set("child-s1")
	readOnlySig.Set(true)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find(locales.In("zh-Hans").ChatComposerLabel()); ok {
		t.Fatal("ReadOnly 模式不应渲染输入框")
	}
	if !tester.HasText("顺便看看边界用例") {
		t.Fatalf("ReadOnly 模式应继续展示消息正文，画面=%q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestChildPaneIsolationApprovalClaimFocusAndMarkdown(t *testing.T) {
	a := newWiringTestApp()
	a.Views["s-a"] = &state.SessionView{
		Id:       "s-a",
		Messages: []*statetranscript.ChatMessage{{Id: 1, Mine: true, Text: "子面板A消息", Done: true}},
	}
	a.Views["s-b"] = &state.SessionView{
		Id:       "s-b",
		Messages: []*statetranscript.ChatMessage{{Id: 2, Mine: true, Text: "子面板B消息", Done: true}},
	}
	a.Views["s-c"] = &state.SessionView{
		Id:       "s-c",
		Messages: []*statetranscript.ChatMessage{{Id: 3, Mine: true, Text: "子面板C消息", Done: true}},
	}

	mdHost := &chatmd.Host{}
	host := &Host{Deps: Deps{Markdown: mdHost}}
	cp := NewChildPane(host)
	if got := cp.Pane("pre-created"); got == nil || got.Mode != pane.ModeChild {
		t.Fatalf("Pane 惰性创建应返回 ModeChild 实例，got=%+v", got)
	}
	cp.Release("pre-created")
	if cp.Lookup("pre-created") != nil {
		t.Fatal("Release 后应移除 pre-created")
	}

	var events []string
	claimFn := func(sid, owner string) func() {
		events = append(events, "claim:"+owner+":"+sid)
		released := false
		return func() {
			if released {
				return
			}
			released = true
			events = append(events, "release:"+owner+":"+sid)
		}
	}

	sidASig := ui.NewSignal("s-a")
	claimASig := ui.NewSignal(true)
	pal := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
	type side1Key struct {
		sid   string
		claim bool
	}

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.DynamicOn(func() side1Key {
				return side1Key{sid: sidASig.Get(), claim: claimASig.Get()}
			}, func(k side1Key) {
				cp.Build(a, ChildPaneOptions{
					PaneID:         "side-1",
					SessionID:      k.sid,
					Width:          340,
					Height:         520,
					ClaimApprovals: k.claim,
					OnClaim:        claimFn,
					HeaderSlot: func() {
						BuildChildMarkdown(a, host, "brief-md", "**任务简报正文**")
					},
				})
			})
			cp.Build(a, ChildPaneOptions{
				PaneID:         "side-2",
				SessionID:      "s-b",
				Width:          340,
				Height:         520,
				ClaimApprovals: true,
				OnClaim:        claimFn,
			})
		})
	}, 700, 560)
	defer tester.Close()

	tester.Frame()
	tester.Frame()
	if !tester.HasText("子面板A消息") || !tester.HasText("子面板B消息") || !tester.HasText("任务简报正文") {
		t.Fatalf("同帧双子窗格与 BuildChildMarkdown 应各自渲染，画面=%q", tester.Texts())
	}
	if th1, th2 := chatmd.ReplyMarkdownTheme(a, mdHost, pal), chatmd.ReplyMarkdownTheme(a, mdHost, pal); th1 == nil || th1 != th2 {
		t.Fatalf("BuildChildMarkdown 传入真实 Markdown Host 后应稳定复用主题缓存指针：th1=%p th2=%p", th1, th2)
	}
	if len(events) != 2 || events[0] != "claim:side-1:s-a" || events[1] != "claim:side-2:s-b" {
		t.Fatalf("首帧认领事件不符：%v", events)
	}
	cp.FocusComposer("side-1")
	tester.Frame()

	// side-1 切换会话至 s-c：先认领新会话再释放旧会话，防引用计数归零闪烁。
	sidASig.Set("s-c")
	tester.Frame()
	if len(events) != 4 || events[2] != "claim:side-1:s-c" || events[3] != "release:side-1:s-a" {
		t.Fatalf("切换会话应先 claim 新再 release 旧：%v", events)
	}

	// 关闭 ClaimApprovals 立即释放 side-1 认领。
	claimASig.Set(false)
	tester.Frame()
	if len(events) != 5 || events[4] != "release:side-1:s-c" {
		t.Fatalf("关闭 ClaimApprovals 应释放认领：%v", events)
	}

	// ReleaseAll 释放剩余全部窗格与认领。
	cp.ReleaseAll()
	if len(events) != 6 || events[5] != "release:side-2:s-b" {
		t.Fatalf("ReleaseAll 应释放剩余认领：%v", events)
	}
	if cp.Lookup("side-1") != nil || cp.Lookup("side-2") != nil {
		t.Fatal("ReleaseAll 后应清空已缓存的 ChatPane")
	}
	assertCleanReactive(t, tester)
}

func TestChildPaneDropRoutingPopoutIsolationAndReadOnly(t *testing.T) {
	a := newWiringTestApp()
	a.Views["s-drop"] = &state.SessionView{Id: "s-drop"}

	var gotPane *pane.ChatPane
	var gotFiles []string
	cp := NewChildPane(&Host{Deps: Deps{
		AttachFilePaths: func(target *pane.ChatPane, paths []string) {
			gotPane = target
			gotFiles = append([]string(nil), paths...)
		},
	},
	})
	readOnlySig := ui.NewSignal(false)
	popoutSig := ui.NewSignal(false)
	pal := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
	type dropKey struct {
		readOnly bool
		popout   bool
	}
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.DynamicOn(func() dropKey {
			return dropKey{readOnly: readOnlySig.Get(), popout: popoutSig.Get()}
		}, func(k dropKey) {
			cp.Build(a, ChildPaneOptions{
				PaneID:    "sidechat-drop-1",
				SessionID: "s-drop",
				Width:     360,
				Height:    520,
				ReadOnly:  k.readOnly,
				Popout:    k.popout,
				EmptySlot: func() {
					ui.Box().Key("empty-slot").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
				},
				AboveComposerSlot: func() {
					ui.Box().Key("above-slot").Style(s.Height(20), s.Width(s.Fill))
				},
			})
		})
	}, 360, 520)
	defer tester.Close()

	// 1. 停靠可写自定义分支：登记 VisibleChildPanes，并把 DropFiles 精确路由给 chatPane。
	tester.Frame()
	tester.Frame()
	wantPane := cp.Lookup("sidechat-drop-1")
	if wantPane == nil {
		t.Fatal("应已创建 sidechat-drop-1 子窗格")
	}
	if a.ChildPaneAtPoint(180, 240) != wantPane {
		t.Fatalf("停靠可写子窗格应登记进 VisibleChildPanes，got=%v rect=%+v", a.ChildPaneAtPoint(180, 240), wantPane.PaneRect)
	}
	if taken := tester.DropFiles(ui.Point{X: 180, Y: 240}, "/tmp/demo.go"); !taken {
		t.Fatal("可写 ChildPane 应接管拖放文件")
	}
	if gotPane != wantPane || len(gotFiles) != 1 || gotFiles[0] != "/tmp/demo.go" {
		t.Fatalf("DropFiles 应路由给 sidechat-drop-1，gotPane=%v files=%v", gotPane, gotFiles)
	}

	// 2. 独立弹出窗（Popout=true）：不写入主窗 VisibleChildPanes，仍直接接管拖放文件。
	popoutSig.Set(true)
	gotPane, gotFiles = nil, nil
	tester.Frame()
	if len(a.Composer.VisibleChildPanes) != 0 {
		t.Fatalf("Popout 子窗格不应污染主窗 VisibleChildPanes，got=%d", len(a.Composer.VisibleChildPanes))
	}
	if taken := tester.DropFiles(ui.Point{X: 180, Y: 240}, "/tmp/popout.png"); !taken {
		t.Fatal("独立弹出窗内的可写 ChildPane 仍应直接接管拖放文件")
	}
	if gotPane != wantPane || len(gotFiles) != 1 || gotFiles[0] != "/tmp/popout.png" {
		t.Fatalf("弹出窗 DropFiles 应路由给子窗格，gotPane=%v files=%v", gotPane, gotFiles)
	}

	// 3. 只读模式：不登记 VisibleChildPanes，也不消费 DropFiles。
	popoutSig.Set(false)
	readOnlySig.Set(true)
	gotPane, gotFiles = nil, nil
	tester.Frame()
	tester.Frame()
	if len(a.Composer.VisibleChildPanes) != 0 {
		t.Fatalf("ReadOnly 子窗格不应登记进 VisibleChildPanes，got=%d", len(a.Composer.VisibleChildPanes))
	}
	if taken := tester.DropFiles(ui.Point{X: 180, Y: 240}, "/tmp/ro.txt"); taken {
		t.Fatal("ReadOnly 子窗格不应消费拖放文件")
	}
	if gotPane != nil || len(gotFiles) != 0 {
		t.Fatalf("ReadOnly 子窗格不应触发附件回调，gotPane=%v files=%v", gotPane, gotFiles)
	}
	assertCleanReactive(t, tester)
}

func TestChildPaneThemeSwitchZeroRemountAndCleanSignals(t *testing.T) {
	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("on")
	a.ReplaceSessionList([]session.Summary{
		{ID: "child-p8", Title: "P8 子会话", CWD: "/tmp/proj", Owner: "plume.side-chat"},
	})
	a.Views["child-p8"] = &state.SessionView{
		Id: "child-p8",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "核验主题零重建", Done: true},
			{Id: 2, Seq: 1, Mine: false, Text: "已挂载保留模式。", Done: true},
		},
	}

	cp := NewChildPane(nil)
	darkSig := ui.NewSignal(false)
	rootBuilds, headerBuilds, aboveBuilds := 0, 0, 0

	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   s.RGB(59, 130, 246),
				Contrast: 0.6,
				Reduced:  true,
			}
		})
		theme.Bind(res)
		rootBuilds++
		cp.Build(a, ChildPaneOptions{
			PaneID:    "p8-child",
			SessionID: "child-p8",
			Width:     360,
			Height:    600,
			HeaderSlot: func() {
				headerBuilds++
				ui.Box().Key("p8-child-hdr").Style(
					s.Width(s.Fill), s.Height(28),
					s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Card })),
				).Children(func() {
					ui.Text("子会话头").Style(
						s.FontSize(12),
						s.TextColor(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Ink })),
					)
				})
			},
			AboveComposerSlot: func() {
				aboveBuilds++
				ui.Box().Key("p8-child-above").Style(
					s.Width(s.Fill), s.Height(22),
					s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Card })),
				)
			},
		})
	}, 360, 600)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	beforeRoot, beforeHdr, beforeAbove := rootBuilds, headerBuilds, aboveBuilds
	if beforeRoot == 0 || beforeHdr == 0 || beforeAbove == 0 {
		t.Fatalf("expected child pane mounted before theme switch: root=%d hdr=%d above=%d", beforeRoot, beforeHdr, beforeAbove)
	}
	lightPx := tester.Image().RGBAAt(2, 40)

	darkSig.Set(true)
	tester.SetDark(true)
	tester.Frame()
	tester.Frame()

	if rootBuilds != beforeRoot || headerBuilds != beforeHdr || aboveBuilds != beforeAbove {
		t.Fatalf("theme switch must not remount child pane: before=(%d,%d,%d) after=(%d,%d,%d)",
			beforeRoot, beforeHdr, beforeAbove, rootBuilds, headerBuilds, aboveBuilds)
	}
	if tester.Image().RGBAAt(2, 40) == lightPx {
		t.Fatal("child pane background pixel must update reactively on dark theme switch")
	}
	assertCleanReactive(t, tester)
}

func TestChildPaneScrollbarAvoidsFloatingComposer(t *testing.T) {
	for _, mode := range []string{"floating", "above-slot", "readonly"} {
		t.Run(mode, func(t *testing.T) {
			a := newWiringTestApp()
			const sid = "dock-child"
			a.ReplaceSessionList([]session.Summary{{ID: sid, Title: "子会话滚动回归"}})
			sv := &state.SessionView{Id: sid}
			for i := range 20 {
				sv.Messages = append(
					sv.Messages,
					&statetranscript.ChatMessage{Id: i*2 + 1, Seq: i * 2, Mine: true, Text: fmt.Sprintf("第%d轮问题", i), Done: true},
					&statetranscript.ChatMessage{Id: i*2 + 2, Seq: i*2 + 1, Text: "这是子会话用于验证滚动条的长消息。\n\n回复正文通过真实消息列表渲染。", Done: true},
				)
			}
			a.Views[sid] = sv
			child := NewChildPane(nil)
			pal := theme.Compute(false, s.RGB(59, 130, 246), 1)
			opts := ChildPaneOptions{PaneID: "dock-child-pane", SessionID: sid, Width: 420, Height: 640, ReadOnly: mode == "readonly"}
			if mode == "above-slot" {
				opts.AboveComposerSlot = func() { ui.Text("输入框上方槽位") }
			}
			tt := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(pal))
				ui.Current().Root().Style(s.Background(pal.Shell))
				child.Build(a, opts)
			}, 420, 640)
			defer tt.Close()
			tt.Frame()
			tt.Frame()
			tt.Advance(time.Second)
			cp := child.Lookup(opts.PaneID)
			vp := a.TranscriptViewportFor(cp, sv)
			r := vp.ListEl.Bounds()
			if mode != "floating" {
				if mode == "above-slot" && r.Y+r.H > cp.EnsureComposer().ComposerHandle.Bounds().Y {
					t.Fatal("行内输入框被消息列表覆盖")
				}
				assertCleanReactive(t, tt)
				return
			}
			x, y := r.X+r.W-5, r.Y+r.H-42
			tt.MoveTo(ui.Point{X: r.X + 30, Y: r.Y + 30})
			tt.Advance(2 * time.Second)
			tt.Frame()
			before := tt.Image().RGBAAt(int(x), int(y))
			tt.MoveTo(ui.Point{X: x, Y: y})
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			after := tt.Image().RGBAAt(int(x), int(y))
			if before != after {
				t.Fatalf("子会话输入框右侧唤醒滚动条：%v→%v", before, after)
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestChildPaneSelectionQuotePopoutAndReadOnlyGuards(t *testing.T) {
	t.Run("popout-panel-child-pane", func(t *testing.T) {
		a := newWiringTestApp()
		a.Prefs.SetReduceMotion("on")
		const sid = "child-popout-quote"
		a.ReplaceSessionList([]session.Summary{{ID: sid, Title: "独立弹出侧聊", Owner: "plume.side-chat"}})
		replyLine := "独立弹出侧边聊天窗格的回复正文用于验证划词引用。"
		sv := &state.SessionView{
			Id: sid,
			Messages: []*statetranscript.ChatMessage{
				{Id: 1, Seq: 0, Mine: true, Text: "弹出侧聊提问", Done: true},
				{Id: 2, Seq: 1, Mine: false, Text: replyLine, Done: true},
			},
		}
		a.Views[sid] = sv

		popWin := a.EnsureWindow(state.PanelWindowID(9), true)
		// 模拟主窗口存在打开弹层，验证独立面板弹出窗内的子窗格绝不被主窗弹层误拦截。
		host := &Host{Deps: Deps{OverlayState: stubOverlayState{watchAny: func() bool { return true }}}}
		child := NewChildPane(host)
		pal := theme.Compute(false, s.RGB(59, 130, 246), 1)
		tt := ui.NewTester(func() {
			c := ui.Current()
			popWin.BindContext(c)
			theme.Bind(theme.StaticReader(pal))
			c.Root().Style(s.Background(pal.Shell)).ObserveInput(func(ev ui.InputEvent) {
				popWin.ObserveRootInput(ev, c.Now())
			})
			child.Build(a, ChildPaneOptions{
				PaneID:            "sidechat-popout-9",
				SessionID:         sid,
				Popout:            true,
				Width:             460,
				Height:            620,
				AboveComposerSlot: func() { ui.Box().Style(s.Height(1)) },
			})
		}, 460, 620)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		tt.Frame()
		tt.Frame()

		rect, ok := tt.Find(replyLine)
		if !ok {
			t.Fatalf("找不到独立弹出侧聊回复正文，画面=%q", tt.Texts())
		}
		dragY := rect.Y + rect.H/2
		tt.Press(ui.Point{X: rect.X + 8, Y: dragY}, 0)
		tt.MoveTo(ui.Point{X: rect.X + min(rect.W-8, 120), Y: dragY})
		tt.Frame()
		tt.Release(ui.Point{X: rect.X + min(rect.W-8, 120), Y: dragY})
		tt.Frame()
		if !tt.HasText("引用到输入框") {
			t.Fatalf("独立面板弹出窗内划词松手后应弹出「引用到输入框」，且不受主窗弹层误拦：selQuote=%+v", sv.SelQuote)
		}

		// 本弹出窗自身打开模态层时应隐藏浮条，关闭后恢复，随后 CloseTransientPopovers 应立刻收起。
		popWin.CmdK.SetOpen(true)
		tt.Frame()
		if tt.HasText("引用到输入框") {
			t.Fatal("独立弹出窗自身存在模态层时应隐藏划词浮条")
		}
		popWin.CmdK.Close()
		tt.Frame()
		if !tt.HasText("引用到输入框") {
			t.Fatal("本弹出窗模态层关闭后选区仍在，划词浮条应恢复展示")
		}

		if err := tt.Click("引用到输入框"); err != nil {
			t.Fatalf("点击独立弹出窗「引用到输入框」失败：%v", err)
		}
		tt.Frame()
		cp := child.Lookup("sidechat-popout-9")
		if cp == nil || len(cp.Composer.Quotes) != 1 || cp.Composer.Quotes[0].From != "assistant" {
			t.Fatalf("独立弹出侧聊应收到 1 条 assistant 引用：cp=%+v", cp)
		}
		if tt.HasText("引用到输入框") {
			t.Fatal("点击引用后浮条应立刻收起")
		}
		assertCleanReactive(t, tt)
	})

	for _, tc := range []struct {
		name     string
		readOnly bool
		disabled bool
	}{
		{name: "readonly", readOnly: true},
		{name: "composer-disabled", disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newWiringTestApp()
			a.Prefs.SetReduceMotion("on")
			const sid = "child-ro-quote"
			a.ReplaceSessionList([]session.Summary{{ID: sid, Title: "只读子会话"}})
			replyLine := "只读或禁用输入子窗格的普通正文内容。"
			a.Views[sid] = &state.SessionView{
				Id: sid,
				Messages: []*statetranscript.ChatMessage{
					{Id: 1, Seq: 0, Mine: false, Text: replyLine, Done: true},
				},
			}
			child := NewChildPane(nil)
			pal := theme.Compute(false, s.RGB(59, 130, 246), 1)
			tt := ui.NewTester(func() {
				c := ui.Current()
				a.MainWindow().BindContext(c)
				theme.Bind(theme.StaticReader(pal))
				c.Root().Style(s.Background(pal.Shell)).ObserveInput(func(ev ui.InputEvent) {
					a.MainWindow().ObserveRootInput(ev, c.Now())
				})
				child.Build(a, ChildPaneOptions{
					PaneID:           "ro-child-pane",
					SessionID:        sid,
					Width:            460,
					Height:           620,
					ReadOnly:         tc.readOnly,
					ComposerDisabled: tc.disabled,
				})
			}, 460, 620)
			defer tt.Close()
			tt.SetLocale("zh-Hans")
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			tt.Frame()
			tt.Frame()

			rect, ok := tt.Find(replyLine)
			if !ok {
				t.Fatalf("找不到只读子窗格正文，画面=%q", tt.Texts())
			}
			dragY := rect.Y + rect.H/2
			tt.Press(ui.Point{X: rect.X + 8, Y: dragY}, 0)
			tt.MoveTo(ui.Point{X: rect.X + min(rect.W-8, 120), Y: dragY})
			tt.Frame()
			tt.Release(ui.Point{X: rect.X + min(rect.W-8, 120), Y: dragY})
			tt.Frame()
			if tt.HasText("引用到输入框") {
				t.Fatalf("%s 子窗格无法输入，不应弹出「引用到输入框」浮条", tc.name)
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestChildPaneTriggersEnsureSessionLoadedWithoutEmptyFlash(t *testing.T) {
	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("on")
	const sid = "child-persisted-1"
	a.ReplaceSessionList([]session.Summary{{
		ID:           sid,
		Title:        "重启恢复子会话",
		Owner:        "plume.side-chat",
		MessageCount: 2,
	}})

	var loadedIDs []string
	var emptyShown int
	h := &Host{Deps: Deps{
		EnsureSessionLoaded: func(id string) {
			loadedIDs = append(loadedIDs, id)
			a.Views[id] = &state.SessionView{
				Id: id,
				Messages: []*statetranscript.ChatMessage{
					{Id: 1, Seq: 0, Mine: true, Text: "重启前的侧聊问题", Done: true},
					{Id: 2, Seq: 1, Mine: false, Text: "重启前的侧聊回答", Done: true},
				},
			}
			a.BumpViewsRev()
			a.ViewSignal(id, a.Views[id]).BumpMessages()
		},
	},
	}
	child := NewChildPane(h)
	pal := theme.Compute(false, s.RGB(59, 130, 246), 1)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		child.Build(a, ChildPaneOptions{
			PaneID:    "sidechat-persisted",
			SessionID: sid,
			Width:     360,
			Height:    520,
			EmptySlot: func() {
				emptyShown++
				ui.Text("EMPTY_FLASH_SENTINEL")
			},
		})
	}, 360, 520)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})

	tt.Frame()
	tt.Frame()
	if emptyShown != 0 {
		t.Fatalf("有历史消息的子会话水合期间不应闪现 EmptySlot，emptyShown=%d", emptyShown)
	}
	if len(loadedIDs) != 1 || loadedIDs[0] != sid {
		t.Fatalf("ChildPane 挂载未加载子会话应触发一次 EnsureSessionLoaded(%q)，got=%v", sid, loadedIDs)
	}
	if !tt.HasText("重启前的侧聊回答") {
		t.Fatalf("水合完成后应渲染历史消息，画面=%q", tt.Texts())
	}
	tt.Frame()
	if len(loadedIDs) != 1 {
		t.Fatalf("已加载视图重绘不应重复触发 EnsureSessionLoaded，got=%v", loadedIDs)
	}
	assertCleanReactive(t, tt)
}

func TestChildPaneDynamicWidthSyncsStageWAndUserBubble(t *testing.T) {
	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("on")
	const sid = "child-dynamic-width"
	// 构造与 SSH 运维助手一致的单行长标题 + 围栏代码块，验证动态拖宽时用户气泡同步放宽、无回缩跳变。
	const longHeader = "SSH prod-gateway (root@203.0.113.10:2222, session_id=ssh-0123456789abcdef):"
	msgText := longHeader + "\n\n```text\nLinux host 6.12.0-amd64 #1 SMP PREEMPT_DYNAMIC Debian 6.12 x86_64 GNU/Linux\nroot@host:~# ls -la /var/log/nginx/access.log\n```"
	a.ReplaceSessionList([]session.Summary{{ID: sid, Title: "SSH 运维助手", Owner: "com.plumeai.ssh"}})
	a.Views[sid] = &state.SessionView{
		Id: sid,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: msgText, Done: true},
		},
	}

	child := NewChildPane(nil)
	paneW := ui.NewSignal[float32](340)
	pal := theme.Compute(false, s.RGB(59, 130, 246), 1)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(s.Fill))
			ui.Column().Style(
				s.Width(func() s.Length { return s.Px(paneW.Get()) }),
				s.Height(s.Fill),
				s.NoShrink(true),
			).Children(func() {
				child.Build(a, ChildPaneOptions{
					PaneID:    "ssh-ops",
					SessionID: sid,
				})
			})
		})
	}, 1280, 640)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})

	measureBubbleW := func() float32 {
		r, ok := tt.Find(longHeader)
		if !ok {
			t.Fatalf("未找到用户消息首行，画面=%q", tt.Texts())
		}
		return r.W
	}

	advanceFrames(tt, 4, 16*time.Millisecond)
	cp := child.Lookup("ssh-ops")
	if cp == nil {
		t.Fatal("未找到 ssh-ops 子窗格实例")
	}
	w340 := measureBubbleW()
	if math.Abs(float64(cp.StageW-340)) > 2 {
		t.Fatalf("初始 340px 下 StageW 应为 340，got=%.1f", cp.StageW)
	}

	// 拖宽至 560px -> 572px（跨过 colW=520px 临界点）-> 720px，气泡宽度应严格单调增大。
	paneW.Set(560)
	advanceFrames(tt, 4, 16*time.Millisecond)
	w560 := measureBubbleW()
	if math.Abs(float64(cp.StageW-560)) > 2 {
		t.Fatalf("拖宽至 560px 后 StageW 应同步更新为 560，got=%.1f", cp.StageW)
	}
	if w560 <= w340+80 {
		t.Fatalf("拖宽至 560px 后用户气泡内容宽应明显放宽：w340=%.1f w560=%.1f", w340, w560)
	}

	paneW.Set(572)
	advanceFrames(tt, 4, 16*time.Millisecond)
	w572 := measureBubbleW()
	if w572+1 < w560 {
		t.Fatalf("拖宽跨过 568px 时用户气泡不应回缩：w560=%.1f w572=%.1f", w560, w572)
	}

	paneW.Set(720)
	advanceFrames(tt, 4, 16*time.Millisecond)
	w720 := measureBubbleW()
	if math.Abs(float64(cp.StageW-720)) > 2 {
		t.Fatalf("拖宽至 720px 后 StageW 应同步更新为 720，got=%.1f", cp.StageW)
	}
	if w720 < 430 {
		t.Fatalf("720px 面板下长文本用户气泡内宽应放宽至接近 472px（外宽 504px），实际 got=%.1f (w340=%.1f)", w720, w340)
	}

	// 缩回 340px 后气泡应随之收窄回初始档位。
	paneW.Set(340)
	advanceFrames(tt, 4, 16*time.Millisecond)
	wBack := measureBubbleW()
	if math.Abs(float64(cp.StageW-340)) > 2 || wBack > 240 {
		t.Fatalf("缩回 340px 后 StageW 与气泡宽度应同步回落：StageW=%.1f wBack=%.1f", cp.StageW, wBack)
	}
	assertCleanReactive(t, tt)
}

func TestChildPaneVisibilityTogglesClaimAndVisibleRegistration(t *testing.T) {
	a := newWiringTestApp()
	a.Views["s-vis"] = &state.SessionView{Id: "s-vis"}

	var events []string
	claimFn := func(sid, owner string) func() {
		events = append(events, "claim:"+owner+":"+sid)
		return func() {
			events = append(events, "release:"+owner+":"+sid)
		}
	}

	cp := NewChildPane(&Host{})
	visibleSig := ui.NewSignal(true)
	pal := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Key("child-vis-wrap").Style(s.Width(360), s.Height(520)).Hidden(func() bool {
			return !visibleSig.Get()
		}).Children(func() {
			cp.Build(a, ChildPaneOptions{
				PaneID:         "plugin-chat-vis",
				SessionID:      "s-vis",
				Width:          360,
				Height:         520,
				ClaimApprovals: true,
				OnClaim:        claimFn,
				Visible:        visibleSig.Get,
			})
		})
	}, 360, 520)
	defer tester.Close()

	tester.Frame()
	if len(events) != 1 || events[0] != "claim:plugin-chat-vis:s-vis" {
		t.Fatalf("初始可见态应认领审批，got=%v", events)
	}
	if len(a.Composer.VisibleChildPanes) != 1 {
		t.Fatalf("初始可见态应登记进 VisibleChildPanes，got=%d", len(a.Composer.VisibleChildPanes))
	}

	// 外层保活隐藏：必须释放审批认领与 VisibleChildPanes，避免吞掉全局审批浮条或拦截拖放。
	visibleSig.Set(false)
	tester.Frame()
	if len(events) != 2 || events[1] != "release:plugin-chat-vis:s-vis" {
		t.Fatalf("隐藏保活态应释放审批认领，got=%v", events)
	}
	if len(a.Composer.VisibleChildPanes) != 0 {
		t.Fatalf("隐藏保活态应移出 VisibleChildPanes，got=%d", len(a.Composer.VisibleChildPanes))
	}

	// 切回可见：必须恢复审批认领与 VisibleChildPanes，且零重建。
	visibleSig.Set(true)
	tester.Frame()
	if len(events) != 3 || events[2] != "claim:plugin-chat-vis:s-vis" {
		t.Fatalf("恢复可见态应重新认领审批，got=%v", events)
	}
	if len(a.Composer.VisibleChildPanes) != 1 {
		t.Fatalf("恢复可见态应重新登记进 VisibleChildPanes，got=%d", len(a.Composer.VisibleChildPanes))
	}

	cp.ReleaseAll()
	assertCleanReactive(t, tester)
}

func TestChildPaneReleasePersistsDraftAndDiscardPreventsOrphan(t *testing.T) {
	a := newWiringTestApp()
	a.Views["s-write"] = &state.SessionView{Id: "s-write"}
	a.Views["s-ro"] = &state.SessionView{Id: "s-ro"}
	a.Views["s-del"] = &state.SessionView{Id: "s-del"}
	a.SaveSessionDraft("s-ro", state.SessionDraft{Text: "保留原草稿"})

	cp := NewChildPane(&Host{})
	pal := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
	mountSig := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Show(mountSig.Get, func() {
			cp.Build(a, ChildPaneOptions{PaneID: "p-write", SessionID: "s-write", Width: 320, Height: 400})
			cp.Build(a, ChildPaneOptions{PaneID: "p-ro", SessionID: "s-ro", Width: 320, Height: 400, ReadOnly: true})
			cp.Build(a, ChildPaneOptions{PaneID: "p-del", SessionID: "s-del", Width: 320, Height: 400})
		})
	}, 960, 420)
	defer tester.Close()
	tester.Frame()

	wPane := cp.Lookup("p-write")
	wPane.EnsureComposer().Input = "切走前的未发输入"
	wPane.EnsureComposer().Quotes = []pane.DraftQuote{{Id: "sq-1", Text: "引文一", From: "assistant"}}

	dPane := cp.Lookup("p-del")
	dPane.EnsureComposer().Input = "即将删除的草稿"

	// 1. 可写窗格 Release 必须把最新草稿同步落盘；只读窗格不得覆盖原有草稿。
	cp.Release("p-write")
	cp.Release("p-ro")
	gotWrite := a.SavedSessionDraft("s-write")
	if gotWrite.Text != "切走前的未发输入" || len(gotWrite.Quotes) != 1 || gotWrite.Quotes[0].Id != "sq-1" {
		t.Fatalf("可写子窗格 Release 应落存当前草稿，got=%+v", gotWrite)
	}
	if gotRO := a.SavedSessionDraft("s-ro"); gotRO.Text != "保留原草稿" {
		t.Fatalf("只读子窗格 Release 不得覆盖既有草稿，got=%+v", gotRO)
	}

	// 2. 删除会话先调用 DiscardSessionDraft 再 Release：绝不回写孤儿草稿。
	cp.DiscardSessionDraft("s-del")
	cp.Release("p-del")
	if !cp.Empty() {
		t.Fatal("全部释放后 ChildPane.Empty() 应返回 true")
	}
	if a.HasSessionDraft("s-del") {
		t.Fatalf("已丢弃会话在 Release 后不得残留草稿，got=%+v", a.SavedSessionDraft("s-del"))
	}

	// 3. 重新挂载后恢复草稿，且再次分配引文 ID 不与已恢复引文或撤销池冲突。
	mountSig.Set(false)
	tester.Frame()
	mountSig.Set(true)
	tester.Frame()
	rebuilt := cp.Lookup("p-write")
	if rebuilt == nil || rebuilt.Composer.Input != "切走前的未发输入" || len(rebuilt.Composer.Quotes) != 1 {
		t.Fatalf("重建子窗格后应完整恢复草稿：pane=%+v", rebuilt)
	}
	nextID := rebuilt.Composer.NextUniqueQuoteID("sq")
	if nextID == "sq-1" {
		t.Fatalf("恢复草稿后新分配引文 ID 不得与既有 sq-1 冲突，got=%q", nextID)
	}
	cp.ReleaseAll()
	assertCleanReactive(t, tester)
}

func TestChildPaneSteerModeGuardsOwnTurnAndSuppressesDuplicatePausedRow(t *testing.T) {
	mZH := locales.In("zh-Hans")
	if (pane.ChildHooks{SteerMode: true}).CanStartOwnTurn() {
		t.Fatal("SteerMode 窗格 CanStartOwnTurn 必须返回 false")
	}
	if (pane.ChildHooks{ReadOnly: true}).CanStartOwnTurn() {
		t.Fatal("ReadOnly 窗格 CanStartOwnTurn 必须返回 false")
	}
	if !(pane.ChildHooks{}).CanStartOwnTurn() {
		t.Fatal("普通可写窗格 CanStartOwnTurn 必须返回 true")
	}

	makeApp := func(stop *session.TurnStop) *state.App {
		a := newWiringTestApp()
		a.Views["child-steer"] = &state.SessionView{
			Id:       "child-steer",
			LastStop: stop,
			Messages: []*statetranscript.ChatMessage{
				{Id: 1, Seq: 0, Mine: true, Text: "请排查子任务状态", Done: true},
				{Id: 2, Seq: 1, Mine: false, Text: "已开始排查。", Done: true},
			},
		}
		return a
	}

	pal := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
	continueCalls, retryCalls := 0, 0
	host := &Host{Deps: Deps{
		ContinueSession:  func(string) { continueCalls++ },
		RetryLastTurnFor: func(string) { retryCalls++ },
	}}

	// 1. SteerMode + RenderTurnFooter + StopReasonAborted：不画重复的「⏸ 已暂停」行，且不暴露继续/重发/撤回/编辑入口。
	aPaused := makeApp(&session.TurnStop{Reason: session.StopReasonAborted})
	cpSteer := NewChildPane(host)
	ttSteer := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		cpSteer.Build(aPaused, ChildPaneOptions{
			PaneID:    "steer-paused",
			SessionID: "child-steer",
			Width:     420,
			Height:    520,
			SteerMode: true,
			RenderTurnFooter: func(float32) {
				ui.Text("子面板专属回报与续跑区").Style(s.FontSize(12))
			},
		})
	}, 420, 520)
	defer ttSteer.Close()
	ttSteer.SetLocale("zh-Hans")
	ttSteer.Frame()
	ttSteer.Frame()

	if !ttSteer.HasText("子面板专属回报与续跑区") {
		t.Fatalf("SteerMode 应正常渲染 RenderTurnFooter，画面=%v", ttSteer.Texts())
	}
	if ttSteer.HasText(mZH.ResumeStoppedUser()) {
		t.Fatalf("SteerMode + RenderTurnFooter 下不得重复画底部「已暂停」行，画面=%v", ttSteer.Texts())
	}
	for _, bannedBtn := range []string{mZH.ChatContinue(), mZH.RetryConfirmButton(), mZH.ChatRevertEditLabel(), mZH.ChatEditResendLabel()} {
		if _, ok := ttSteer.AccessByRole(ui.RoleButton, bannedBtn); ok {
			t.Fatalf("SteerMode 子窗格不应暴露自主起轮按钮 %q", bannedBtn)
		}
	}
	cpSteer.ReleaseAll()
	assertCleanReactive(t, ttSteer)

	// 2. SteerMode + last.Failed：保留失败卡片（mode=2）错误摘要展示，但屏蔽「继续 / 重试」旁路按钮。
	aErr := makeApp(&session.TurnStop{Reason: session.StopReasonError, Error: "upstream timeout"})
	aErr.Views["child-steer"].Messages[1].Failed = "upstream timeout"
	cpErr := NewChildPane(host)
	ttErr := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		cpErr.Build(aErr, ChildPaneOptions{
			PaneID:    "steer-error",
			SessionID: "child-steer",
			Width:     420,
			Height:    520,
			SteerMode: true,
			RenderTurnFooter: func(float32) {
				ui.Text("子面板错误尾槽").Style(s.FontSize(12))
			},
		})
	}, 420, 520)
	defer ttErr.Close()
	ttErr.SetLocale("zh-Hans")
	ttErr.Frame()
	ttErr.Frame()

	if !ttErr.HasText("upstream timeout") {
		t.Fatalf("SteerMode 失败态仍应保留错误文案展示，画面=%v", ttErr.Texts())
	}
	for _, bannedBtn := range []string{mZH.ChatContinue(), mZH.RetryConfirmButton()} {
		if _, ok := ttErr.AccessByRole(ui.RoleButton, bannedBtn); ok {
			t.Fatalf("SteerMode 失败卡片不应暴露 %q 按钮", bannedBtn)
		}
	}
	cpErr.ReleaseAll()
	assertCleanReactive(t, ttErr)

	// 3. 对照组（普通非 SteerMode 子窗格，如侧聊）：暂停态正常显示「已暂停」和「继续」按钮。
	aNormal := makeApp(&session.TurnStop{Reason: session.StopReasonAborted})
	cpNormal := NewChildPane(host)
	ttNormal := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		cpNormal.Build(aNormal, ChildPaneOptions{
			PaneID:    "normal-paused",
			SessionID: "child-steer",
			Width:     420,
			Height:    520,
			SteerMode: false,
		})
	}, 420, 520)
	defer ttNormal.Close()
	ttNormal.SetLocale("zh-Hans")
	ttNormal.Frame()
	ttNormal.Frame()

	if !ttNormal.HasText(mZH.ResumeStoppedUser()) {
		t.Fatalf("普通可写子窗格应保留「已暂停」提示，画面=%v", ttNormal.Texts())
	}
	if _, ok := ttNormal.AccessByRole(ui.RoleButton, mZH.ChatContinue()); !ok {
		t.Fatalf("普通可写子窗格暂停态应保留「继续」按钮，画面=%v", ttNormal.Texts())
	}
	if continueCalls != 0 || retryCalls != 0 {
		t.Fatalf("未点击前不应误触发续跑/重试回调：continue=%d retry=%d", continueCalls, retryCalls)
	}
	cpNormal.ReleaseAll()
	assertCleanReactive(t, ttNormal)
}

func TestChildPaneOptionsCoversAllChildHooksFields(t *testing.T) {
	hookTyp := reflect.TypeFor[pane.ChildHooks]()
	optTyp := reflect.TypeFor[ChildPaneOptions]()
	for i := range hookTyp.NumField() {
		hf := hookTyp.Field(i)
		of, ok := optTyp.FieldByName(hf.Name)
		if !ok {
			t.Fatalf("ChildPaneOptions 缺少 pane.ChildHooks 字段 %q", hf.Name)
		}
		if of.Type != hf.Type {
			t.Fatalf("ChildPaneOptions.%s 类型=%v 与 pane.ChildHooks.%s 类型=%v 不一致", hf.Name, of.Type, hf.Name, hf.Type)
		}
	}

	opts := ChildPaneOptions{
		ReadOnly:           true,
		SteerMode:          true,
		ComposerDisabled:   true,
		ReadOnlyModelBadge: true,
		ModelBadgeTip:      "locked-tip",
		HidePermission:     true,
		RenderFirstUserMsg: func(string, int, float32) bool { return true },
		RenderTurnFooter:   func(float32) {},
		FilterReplyText:    func(_ int, _ bool, s string) string { return s },
		UserText:           func(s string) string { return s },
		WaitingText:        func() string { return "waiting" },
	}
	got := reflect.ValueOf(opts.childHooks())
	for i := range hookTyp.NumField() {
		hf := hookTyp.Field(i)
		if got.Field(i).IsZero() {
			t.Fatalf("ChildPaneOptions.childHooks() 漏传字段 pane.ChildHooks.%s", hf.Name)
		}
	}
}
