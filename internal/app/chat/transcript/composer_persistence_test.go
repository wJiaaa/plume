// composer_persistence_test.go 验证每个 ChatPane 全生命周期仅挂载唯一常驻 Composer 实例、
// 双分屏独立常驻互不串扰，以及欢迎页/对话态/加载态/嵌入式子会话间审批宿主归属切换与零高度震荡。
package transcript

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newPersistentComposerTestApp() *state.App {
	a := newWiringTestApp()
	a.RT = &state.Runtime{Agent: &agent.Kernel{}}
	a.Prefs.SetReduceMotion("on")
	return a
}

// TestChatPaneComposerPersistsAcrossWelcomeToChatTransition 验证：
// 1. 从空会话欢迎页发出首条消息过渡到对话态全程，Composer 与 richinput 实例身份及 Document 指针完全不变、零 OnCleanup；
// 2. 首条发送过渡后保留输入框焦点、继续输入与选区状态，并从居中位平稳停靠到底部；
// 3. 往返切换 Chat -> Welcome -> Loading -> Chat 全程保持同一常驻实例，且空草稿下发送按钮处于禁用态。
func TestChatPaneComposerPersistsAcrossWelcomeToChatTransition(t *testing.T) {
	a := newPersistentComposerTestApp()
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.StageW = 920
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID
	a.CurrentID = ""

	composerMounts := 0
	composerCleanups := 0
	var submitted []string
	host := &Host{
		Composer: &composer.Host{
			ChromeHost: composer.ChromeHost{
				Tools: &chattools.Host{},
				BuildSetupStatusBar: func() {
					composerMounts++
					ui.OnCleanup(func() { composerCleanups++ })
				},
			},
			TurnQueueHost: composer.TurnQueueHost{
				SubmitComposer: func(raw string, _ bool, setText func(string)) {
					submitted = append(submitted, raw)
					const sid = "sess-first-turn"
					a.ReplaceSessionList([]session.Summary{{ID: sid, Title: "首条对话", CWD: "/tmp/proj"}})
					a.Views[sid] = &state.SessionView{
						Id: sid,
						Messages: []*state.ChatMessage{
							{Id: 1, Seq: 0, Mine: true, Text: raw, Done: true},
							{Id: 2, Seq: 1, Mine: false, Text: "已收到首条消息。", Done: true},
						},
					}
					cp.SessionID = sid
					a.CommitActiveSession(sid)
					setText("")
					cp.EnsureComposer().ComposerSignals().BumpDraft()
					a.SyncStageNav()
					a.BumpViewsRev()
				},
			},
		},
	}

	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	tt := ui.NewTester(func() {
		a.BindWindowMotion(ui.Current())
		theme.Bind(theme.StaticReader(p))
		BuildChatPaneFor(a, host, cp)
	}, 920, 760)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 5, 16*time.Millisecond)

	// 1. 初始处于欢迎页居中态：记录唯一常驻实例指针、节点句柄与初始位置。
	if composerMounts != 1 || composerCleanups != 0 {
		t.Fatalf("初始欢迎页应恰好挂载 1 次常驻输入框且零清理：mounts=%d cleanups=%d", composerMounts, composerCleanups)
	}
	if _, ok := tt.Find("Plume Logo"); !ok {
		t.Fatalf("初始空会话应显示欢迎页 Plume Logo，texts=%q", tt.Texts())
	}
	comp := cp.EnsureComposer()
	composerHandle0 := comp.ComposerHandle
	inputHandle0 := comp.InputHandle
	docPtr0 := comp.ComposerField.EnsureDoc()
	if !composerHandle0.Valid() || !inputHandle0.Valid() || docPtr0 == nil {
		t.Fatalf("常驻输入框句柄或文档未初始化：compValid=%v inputValid=%v doc=%v", composerHandle0.Valid(), inputHandle0.Valid(), docPtr0 != nil)
	}
	if !inputHandle0.Focused() {
		t.Fatal("欢迎页首帧应自动聚焦输入框")
	}
	welcomeRect := composerHandle0.Bounds()
	if welcomeRect.Y > 480 {
		t.Fatalf("欢迎页输入框应处于光学居中位，实际 rect=%+v", welcomeRect)
	}

	// 空草稿下点击发送按钮处于禁用态，不应触发提交。
	sendLabel := locales.In("zh-Hans").CommonSend()
	if sendRect, ok := tt.Find(sendLabel); ok {
		tt.ClickAt(ui.Point{X: sendRect.X + sendRect.W/2, Y: sendRect.Y + sendRect.H/2})
		advanceFrames(tt, 2, 16*time.Millisecond)
		if len(submitted) != 0 {
			t.Fatalf("空草稿下禁用发送按钮不得触发提交：submitted=%v", submitted)
		}
	}

	// 2. 在欢迎页输入首条消息并回车发送，过渡到对话态（mode 1 -> 2）。
	tt.ClickAt(ui.Point{X: inputHandle0.Bounds().X + 20, Y: inputHandle0.Bounds().Y + 12})
	tt.Type("你好，验证常驻输入框")
	advanceFrames(tt, 2, 16*time.Millisecond)
	if comp.Input != "你好，验证常驻输入框" {
		t.Fatalf("欢迎页输入草稿未同步，got=%q", comp.Input)
	}
	tt.Key(0, ui.KeyEnter)
	advanceFrames(tt, 6, 16*time.Millisecond)

	if len(submitted) != 1 || submitted[0] != "你好，验证常驻输入框" {
		t.Fatalf("回车应提交首条消息，submitted=%v", submitted)
	}
	if _, ok := tt.Find("Plume Logo"); ok {
		t.Fatal("进入对话态后不应再显示欢迎页 Plume Logo")
	}
	if !tt.HasText("已收到首条消息。") {
		t.Fatalf("进入对话态后应渲染消息流，texts=%q", tt.Texts())
	}

	assertSameInstance := func(stage string) {
		t.Helper()
		if composerMounts != 1 || composerCleanups != 0 {
			t.Fatalf("[%s] 常驻输入框发生重建或清理：mounts=%d cleanups=%d", stage, composerMounts, composerCleanups)
		}
		if !composerHandle0.Valid() || comp.ComposerHandle != composerHandle0 {
			t.Fatalf("[%s] ComposerHandle 节点身份发生变化：valid=%v", stage, composerHandle0.Valid())
		}
		if !inputHandle0.Valid() || comp.InputHandle != inputHandle0 {
			t.Fatalf("[%s] InputHandle 节点身份发生变化：valid=%v", stage, inputHandle0.Valid())
		}
		if comp.ComposerField.EnsureDoc() != docPtr0 {
			t.Fatalf("[%s] richtext.Document 指针发生变化", stage)
		}
	}

	assertSameInstance("welcome->chat")
	dockedRect := composerHandle0.Bounds()
	if dockedRect.Y <= welcomeRect.Y+100 {
		t.Fatalf("过渡到对话态后输入框应停靠到底部：welcome=%+v docked=%+v", welcomeRect, dockedRect)
	}
	if !inputHandle0.Focused() {
		t.Fatal("欢迎页首条消息发送过渡到对话态后应保留输入框焦点")
	}

	// 保留焦点的同一编辑器继续键入并设置选区，验证输入态与选区完整延续。
	tt.Type("追问草稿")
	advanceFrames(tt, 2, 16*time.Millisecond)
	docPtr0.SetSelection(1, 3)
	advanceFrames(tt, 2, 16*time.Millisecond)
	anc, car := docPtr0.Selection()
	if comp.Input != "追问草稿" || anc != 1 || car != 3 {
		t.Fatalf("过渡后输入状态或选区丢失：input=%q sel=(%d,%d)", comp.Input, anc, car)
	}

	// 3. 往返切回欢迎页（mode 2 -> 1）、热切语言、加载态（mode 1 -> 0）再回对话态（mode 0 -> 2），全程零重建。
	cp.SessionID = ""
	a.CommitActiveSession("")
	a.SyncStageNav()
	advanceFrames(tt, 5, 16*time.Millisecond)
	assertSameInstance("chat->welcome")
	if _, ok := tt.Find("Plume Logo"); !ok {
		t.Fatal("切回空会话后应恢复欢迎页 Plume Logo")
	}
	recenteredRect := composerHandle0.Bounds()
	if recenteredRect.Y > 480 {
		t.Fatalf("切回欢迎页后输入框应恢复居中：rect=%+v", recenteredRect)
	}

	// 常驻欢迎页下热切语言（zh-Hans -> en -> zh-Hans）：实例不重建，文案实时切换。
	tt.SetLocale("en")
	advanceFrames(tt, 3, 16*time.Millisecond)
	assertSameInstance("welcome-locale-en")
	if _, ok := tt.Find(locales.In("en").CommonSend()); !ok {
		t.Fatalf("热切英文后发送按钮无障碍标签未更新，texts=%q", tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 3, 16*time.Millisecond)
	assertSameInstance("welcome-locale-zh")

	a.Views["sess-loading"] = &state.SessionView{Id: "sess-loading", Loading: true}
	cp.SessionID = "sess-loading"
	a.CommitActiveSession("sess-loading")
	a.SyncStageNav()
	a.BumpViewsRev()
	advanceFrames(tt, 4, 16*time.Millisecond)
	assertSameInstance("welcome->loading")

	a.Views["sess-loading"].Loading = false
	a.Views["sess-loading"].Messages = []*state.ChatMessage{
		{Id: 10, Seq: 0, Mine: true, Text: "加载完毕消息", Done: true},
	}
	a.ViewSignal("sess-loading", a.Views["sess-loading"]).BumpMessages()
	a.BumpViewsRev()
	advanceFrames(tt, 5, 16*time.Millisecond)
	assertSameInstance("loading->chat")
	if !tt.HasText("加载完毕消息") {
		t.Fatalf("加载完成后应展示消息流，texts=%q", tt.Texts())
	}

	assertCleanReactive(t, tt)
}

// TestDualSplitChatPanesPersistComposersIndependently 验证双会话分屏两个窗格各自独立常驻 Composer，
// 任一侧在欢迎页与对话态之间切换时两侧句柄均不重建，且草稿与审批宿主态互不串扰。
func TestDualSplitChatPanesPersistComposersIndependently(t *testing.T) {
	a := newPersistentComposerTestApp()
	a.ReplaceSessionList([]session.Summary{
		{ID: "split-left", Title: "左分屏会话", CWD: "/tmp/left"},
		{ID: "split-right", Title: "右分屏会话", CWD: "/tmp/right"},
	})
	a.Views["split-left"] = &state.SessionView{Id: "split-left"}
	a.Views["split-right"] = &state.SessionView{
		Id: "split-right",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "右屏初始消息", Done: true},
		},
	}

	left := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	left.SessionID = "split-left"
	left.StageW = 640
	right := pane.NewChatPane(pane.SecondaryID, pane.ModeFull)
	right.SessionID = "split-right"
	right.StageW = 640
	a.Composer.Panes.Primary = left
	a.Composer.Panes.Secondary = right
	a.Composer.Panes.ActiveID = left.ID
	a.CurrentID = "split-left"

	right.EnsureComposer().Input = "右侧独立草稿"
	host := &Host{Composer: &composer.Host{ChromeHost: composer.ChromeHost{Tools: &chattools.Host{}}}}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)

	tt := ui.NewTester(func() {
		a.BindWindowMotion(ui.Current())
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildChatPaneFor(a, host, left)
			// 复现双会话分屏非对称 9px 分割线槽位。
			ui.Box().Key("split-divider").Style(s.Width(9), s.Height(s.Fill), s.NoShrink(true))
			BuildChatPaneFor(a, host, right)
		})
	}, 1289, 760)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 6, 16*time.Millisecond)

	leftComp, rightComp := left.EnsureComposer(), right.EnsureComposer()
	leftComp0, leftIn0, leftDoc0 := leftComp.ComposerHandle, leftComp.InputHandle, leftComp.ComposerField.EnsureDoc()
	rightComp0, rightIn0, rightDoc0 := rightComp.ComposerHandle, rightComp.InputHandle, rightComp.ComposerField.EnsureDoc()

	if !leftComp0.Valid() || !rightComp0.Valid() || leftComp0 == rightComp0 || leftIn0 == rightIn0 || leftDoc0 == rightDoc0 {
		t.Fatal("双分屏两个窗格应持有彼此独立的有效 Composer/Input/Document 实例")
	}
	if left.FloatingApprovalHost || !right.FloatingApprovalHost {
		t.Fatalf("初始审批宿主归属异常：left=%v right=%v", left.FloatingApprovalHost, right.FloatingApprovalHost)
	}
	if leftComp0.Bounds().Y >= rightComp0.Bounds().Y-80 {
		t.Fatalf("初始左屏欢迎页应居中、右屏对话态应停底：left=%+v right=%+v", leftComp0.Bounds(), rightComp0.Bounds())
	}

	// 仅左屏从欢迎页过渡到对话态：两侧实例均不重建，且右屏草稿与位置零扰动。
	a.Views["split-left"].Messages = []*state.ChatMessage{
		{Id: 11, Seq: 0, Mine: true, Text: "左屏首条消息", Done: true},
	}
	leftComp.Input = "左侧独立草稿"
	leftComp.ComposerSignals().BumpDraft()
	a.ViewSignal("split-left", a.Views["split-left"]).BumpMessages()
	a.BumpViewsRev()
	advanceFrames(tt, 6, 16*time.Millisecond)

	if leftComp.ComposerHandle != leftComp0 || leftComp.InputHandle != leftIn0 || leftComp.ComposerField.EnsureDoc() != leftDoc0 {
		t.Fatal("左屏由欢迎页进入对话态时常驻实例不应重建")
	}
	if rightComp.ComposerHandle != rightComp0 || rightComp.InputHandle != rightIn0 || rightComp.ComposerField.EnsureDoc() != rightDoc0 {
		t.Fatal("左屏切换模式不得导致右屏常驻实例重建")
	}
	if rightComp.Input != "右侧独立草稿" || leftComp.Input != "左侧独立草稿" {
		t.Fatalf("双分屏草稿发生串扰：left=%q right=%q", leftComp.Input, rightComp.Input)
	}
	if !left.FloatingApprovalHost || !right.FloatingApprovalHost {
		t.Fatalf("双屏均进入对话态后审批宿主应均为 true：left=%v right=%v", left.FloatingApprovalHost, right.FloatingApprovalHost)
	}

	// 仅右屏清空退回欢迎页：两侧仍保持各自原实例，左屏保持对话态且审批宿主仍为 true。
	a.Views["split-right"].Messages = nil
	a.ViewSignal("split-right", a.Views["split-right"]).BumpMessages()
	a.BumpViewsRev()
	advanceFrames(tt, 6, 16*time.Millisecond)

	if leftComp.ComposerHandle != leftComp0 || leftComp.InputHandle != leftIn0 ||
		rightComp.ComposerHandle != rightComp0 || rightComp.InputHandle != rightIn0 {
		t.Fatal("右屏退回欢迎页时两侧常驻实例均不应重建")
	}
	if !left.FloatingApprovalHost || right.FloatingApprovalHost {
		t.Fatalf("右屏退回欢迎页后审批宿主归属应独立切换：left=%v right=%v", left.FloatingApprovalHost, right.FloatingApprovalHost)
	}
	if rightComp0.Bounds().Y >= leftComp0.Bounds().Y-80 {
		t.Fatalf("右屏退回欢迎页应恢复居中、左屏保持停底：left=%+v right=%+v", leftComp0.Bounds(), rightComp0.Bounds())
	}

	assertCleanReactive(t, tt)
}

// TestApprovalHostOwnershipTransitionsAcrossModesAndEmbeddedChild 验证：
//  1. 普通窗格在欢迎页(mode 1) <-> 对话态(mode 2) <-> 加载态(mode 0) 之间切换时，
//     FloatingApprovalHost/InlineRequestHost 派生归属切换准确，审批卡不重复挂载且常驻输入框不重建；
//  2. 嵌入式子会话(!FloatingApprovalHost)在审批卡与提问卡切换后连续多帧零高度震荡。
func TestApprovalHostOwnershipTransitionsAcrossModesAndEmbeddedChild(t *testing.T) {
	t.Run("main_pane_modes", func(t *testing.T) {
		a := newPersistentComposerTestApp()
		const sid = "sess-approval-host"
		a.ReplaceSessionList([]session.Summary{{ID: sid, Title: "审批归属测试", CWD: "/tmp/proj"}})
		a.Views[sid] = &state.SessionView{Id: sid}

		cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
		cp.SessionID = sid
		cp.StageW = 880
		a.Composer.Panes.Primary = cp
		a.Composer.Panes.ActiveID = cp.ID
		a.CurrentID = sid

		a.AgentRuntime.Approvals = []*state.PendingApproval{{
			Kind: statewf.RequestKindApproval,
			Req: agent.ApprovalRequest{
				ID: "req-host-1", SessionID: sid, ToolName: "bash",
				Title: "允许执行归属校验命令", Summary: "echo check-host", Detail: "echo check-host",
			},
			RespCh: make(chan agent.ApprovalDecision, 1),
		}}

		host := &Host{Composer: &composer.Host{ChromeHost: composer.ChromeHost{Tools: &chattools.Host{}}}}
		p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
		tt := ui.NewTester(func() {
			a.BindWindowMotion(ui.Current())
			theme.Bind(theme.StaticReader(p))
			BuildChatPaneFor(a, host, cp)
		}, 880, 720)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		advanceFrames(tt, 6, 16*time.Millisecond)

		comp := cp.EnsureComposer()
		comp0, in0 := comp.ComposerHandle, comp.InputHandle
		assertHost := func(stage string, want bool) {
			t.Helper()
			gotSig := cp.EnsureApprovalHost().Peek()
			if cp.FloatingApprovalHost != want || cp.InlineRequestHost != want || gotSig.Floating != want || gotSig.Inline != want {
				t.Fatalf("[%s] 审批宿主归属不符：want=%v fields=(%v,%v) sig=%+v",
					stage, want, cp.FloatingApprovalHost, cp.InlineRequestHost, gotSig)
			}
			if comp.ComposerHandle != comp0 || comp.InputHandle != in0 {
				t.Fatalf("[%s] 审批宿主切换期间常驻输入框发生重建", stage)
			}
		}

		countText := func(needle string) int {
			n := 0
			for _, s := range tt.Texts() {
				if s == needle {
					n++
				}
			}
			return n
		}

		// mode 1（欢迎页）：由输入框上方承接审批卡（恰好 1 份，不重复挂载）。
		assertHost("welcome", false)
		if got := countText("echo check-host"); got != 1 {
			t.Fatalf("欢迎页态应恰好渲染 1 份审批卡，got=%d texts=%q", got, tt.Texts())
		}

		// mode 1 -> 2（对话态）：切换为舞台悬浮/消息流内联宿主（仍恰好 1 份）。
		a.Views[sid].Messages = []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请执行命令", Done: true},
		}
		a.ViewSignal(sid, a.Views[sid]).BumpMessages()
		a.BumpViewsRev()
		advanceFrames(tt, 6, 16*time.Millisecond)
		assertHost("chat", true)
		if got := countText("echo check-host"); got != 1 {
			t.Fatalf("对话态应恰好渲染 1 份审批卡，got=%d texts=%q", got, tt.Texts())
		}

		// mode 2 -> 0（加载态）：收回悬浮/内联宿主。
		a.Views[sid].Loading = true
		a.ViewSignal(sid, a.Views[sid]).BumpMessages()
		a.BumpViewsRev()
		advanceFrames(tt, 5, 16*time.Millisecond)
		assertHost("loading", false)

		// mode 0 -> 1（空态）：维持输入框上方宿主（仍恰好 1 份）。
		a.Views[sid].Loading = false
		a.Views[sid].Messages = nil
		a.ViewSignal(sid, a.Views[sid]).BumpMessages()
		a.BumpViewsRev()
		advanceFrames(tt, 5, 16*time.Millisecond)
		assertHost("back-to-welcome", false)
		if got := countText("echo check-host"); got != 1 {
			t.Fatalf("退回空态后输入框上方应恰好渲染 1 份审批卡，got=%d texts=%q", got, tt.Texts())
		}

		assertCleanReactive(t, tt)
	})

	t.Run("embedded_child_pane_zero_height_oscillation", func(t *testing.T) {
		a := newPersistentComposerTestApp()
		const sid = "child-approval-osc"
		a.ReplaceSessionList([]session.Summary{{ID: sid, Title: "嵌入式子会话", CWD: "/tmp/proj", Owner: "plume.subagents"}})
		a.Views[sid] = &state.SessionView{
			Id: sid,
			Messages: []*state.ChatMessage{
				{Id: 1, Seq: 0, Mine: true, Text: "子任务开始", Done: true},
				{Id: 2, Seq: 1, Mine: false, Text: "等待确认操作。", Done: true},
			},
		}

		child := NewChildPane(&Host{Composer: &composer.Host{ChromeHost: composer.ChromeHost{Tools: &chattools.Host{}}}})
		p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
		tt := ui.NewTester(func() {
			a.BindWindowMotion(ui.Current())
			theme.Bind(theme.StaticReader(p))
			child.Build(a, ChildPaneOptions{
				PaneID:         "embedded-child",
				SessionID:      sid,
				Width:          380,
				Height:         620,
				ClaimApprovals: true,
				AboveComposerSlot: func() {
					ui.Box().Key("child-slot-bar").Style(s.Width(s.Fill), s.Height(24))
				},
			})
		}, 380, 620)
		defer tt.Close()
		tt.SetLocale("zh-Hans")
		advanceFrames(tt, 6, 16*time.Millisecond)

		entry := child.panes["embedded-child"]
		if entry == nil || entry.pane == nil {
			t.Fatal("嵌入式子窗格未注册")
		}
		cp := entry.pane
		if cp.FloatingApprovalHost || cp.InlineRequestHost {
			t.Fatalf("嵌入式子窗格不得启用悬浮/内联宿主：floating=%v inline=%v", cp.FloatingApprovalHost, cp.InlineRequestHost)
		}
		comp0 := cp.EnsureComposer().ComposerHandle

		// 依次挂载审批卡与提问卡，验证嵌入式子窗格连续多帧高度与纵坐标零震荡。
		a.AgentRuntime.Approvals = []*state.PendingApproval{{
			Kind: statewf.RequestKindApproval,
			Req: agent.ApprovalRequest{
				ID: "child-req-1", SessionID: sid, ToolName: "bash",
				Title: "子会话执行确认", Summary: "echo child-ok", Detail: "echo child-ok",
			},
			RespCh: make(chan agent.ApprovalDecision, 1),
		}}
		a.BumpApprovals()
		advanceFrames(tt, 6, 16*time.Millisecond)
		if !tt.HasText("echo child-ok") {
			t.Fatalf("嵌入式子会话应显示审批卡，texts=%q", tt.Texts())
		}

		assertSteadyBounds := func(stage string) {
			t.Helper()
			base := comp0.Bounds()
			if !comp0.Valid() || base.H <= 40 {
				t.Fatalf("[%s] 子窗格输入框句柄或高度异常：valid=%v bounds=%+v", stage, comp0.Valid(), base)
			}
			for i := range 12 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
				cur := comp0.Bounds()
				if math.Abs(float64(cur.H-base.H)) > 0.5 || math.Abs(float64(cur.Y-base.Y)) > 0.5 {
					t.Fatalf("[%s] 第 %d 帧发生高度或位置震荡：base=%+v cur=%+v", stage, i+1, base, cur)
				}
			}
		}
		assertSteadyBounds("child-approval")

		a.AgentRuntime.Approvals = []*state.PendingApproval{{
			Kind:        statewf.RequestKindQuestion,
			Req:         agent.ApprovalRequest{ID: "child-ask-1", SessionID: sid, ToolName: "ask_user", Title: "选择子任务策略"},
			HumanRespCh: make(chan workflow.HumanResponse, 1),
			AskPayload: &workflow.AskUserInput{
				Questions: []workflow.AskQuestion{{
					Question: "选择子任务策略", SelectionMode: "single",
					Options: []workflow.AskOption{{Label: "方案 A"}, {Label: "方案 B"}},
				}},
			},
		}}
		a.BumpApprovals()
		advanceFrames(tt, 6, 16*time.Millisecond)
		if !tt.HasText("选择子任务策略") {
			t.Fatalf("嵌入式子会话应切换到提问卡，texts=%q", tt.Texts())
		}
		assertSteadyBounds("child-question")
		if cp.FloatingApprovalHost || cp.InlineRequestHost {
			t.Fatalf("切换提问卡后嵌入式子窗格宿主态被意外篡改：floating=%v inline=%v", cp.FloatingApprovalHost, cp.InlineRequestHost)
		}

		assertCleanReactive(t, tt)
	})
}

// TestWelcomeToChatDockSyncsEnvironmentCardOnFirstMount 验证宽屏下：
// 1. 欢迎页预先开启环境卡后首次切入对话态，右侧停靠环境卡挂载瞬间即观察到 DockedActive=true 与正确会话 ID；
// 2. 对话态内由关闭切换为开启环境卡时，右侧停靠环境卡挂载瞬间同样观察到 DockedActive=true（不落入浮层分支）。
func TestWelcomeToChatDockSyncsEnvironmentCardOnFirstMount(t *testing.T) {
	a := newPersistentComposerTestApp()
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.StageW = 1280
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID
	a.CurrentID = ""
	a.SetEnvironmentCardPrefs(envview.Prefs{Open: true})

	var seenDocked []bool
	var seenSID []string
	host := &Host{
		Composer: &composer.Host{ChromeHost: composer.ChromeHost{Tools: &chattools.Host{}}},
		BuildEnvironmentCard: func(sv *state.SessionView, _ float32) {
			env := a.EnvCardStateFor(cp)
			if env == nil || !ui.Untrack(env.IsDockedActive) || !env.DockedActive {
				seenDocked = append(seenDocked, false)
				return
			}
			seenDocked = append(seenDocked, true)
			if sv != nil {
				seenSID = append(seenSID, sv.Id)
			}
			ui.Text("docked-env-ready")
		},
	}

	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
	tt := ui.NewTester(func() {
		a.BindWindowMotion(ui.Current())
		theme.Bind(theme.StaticReader(p))
		BuildChatPaneFor(a, host, cp)
	}, 1280, 760)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 4, 16*time.Millisecond)

	const sid = "sess-env-dock-sync"
	a.ReplaceSessionList([]session.Summary{{ID: sid, Title: "停靠同步", CWD: "/tmp/env-proj"}})
	a.Views[sid] = &state.SessionView{
		Id: sid,
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "检查环境", Done: true},
			{Id: 2, Seq: 1, Mine: false, Text: "已完成", Done: true},
		},
	}
	cp.SessionID = sid
	a.CommitActiveSession(sid)
	a.SyncStageNav()
	a.BumpViewsRev()
	advanceFrames(tt, 6, 16*time.Millisecond)

	if len(seenDocked) == 0 || !seenDocked[0] || !tt.HasText("docked-env-ready") {
		t.Fatalf("欢迎页切入对话首帧应以 DockedActive=true 挂载停靠环境卡：seenDocked=%v texts=%q", seenDocked, tt.Texts())
	}
	if len(seenSID) == 0 || seenSID[0] != sid || a.MainWindow().EnvCard.ActiveSessionID != sid {
		t.Fatalf("停靠环境卡挂载首帧应已同步会话 ID=%q，seenSID=%v activeSID=%q", sid, seenSID, a.MainWindow().EnvCard.ActiveSessionID)
	}

	// 关闭环境卡后在对话态内再次打开，验证 ui.Show 先于外层 ui.Watch 时仍见 DockedActive=true。
	a.SetEnvironmentCardPrefs(envview.Prefs{Open: false})
	a.SyncStageNav()
	advanceFrames(tt, 4, 16*time.Millisecond)
	if a.MainWindow().EnvCard.DockedActive {
		t.Fatal("关闭环境卡后 DockedActive 应回落为 false")
	}

	seenDocked = nil
	a.SetEnvironmentCardPrefs(envview.Prefs{Open: true})
	a.SyncStageNav()
	advanceFrames(tt, 6, 16*time.Millisecond)
	if len(seenDocked) == 0 || !seenDocked[0] || !tt.HasText("docked-env-ready") {
		t.Fatalf("对话态重开环境卡首帧应以 DockedActive=true 挂载：seenDocked=%v texts=%q", seenDocked, tt.Texts())
	}

	assertCleanReactive(t, tt)
}
