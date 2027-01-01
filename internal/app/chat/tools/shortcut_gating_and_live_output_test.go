// shortcut_gating_and_live_output_test.go 验证工具交互卡的按键卸载门控、自定义行垂直对齐与实时输出原地更新。
package tools

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveDiagnostics(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("检测到 Untracked 信号读取: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("检测到 OwnedWrites 视图构建期写信号: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("检测到 StaticEffects 静态副作用: %v", got)
	}
}

func TestAskUserShortcutUnmountedWhenTextInputFocused(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	cp := pane.NewChatPane("primary", pane.ModeFull)
	cp.SessionID = "s-ask-p4"
	a.Composer.Panes.Primary = cp
	a.CurrentID = cp.SessionID

	var resolved workflow.AskUserReply
	resolvedCount := 0
	h := &Host{Deps: Deps{
		ResolveAskUser: func(_ string, reply workflow.AskUserReply) {
			resolved = reply
			resolvedCount++
		},
	},
	}
	pa := &state.PendingApproval{
		Req:  agent.ApprovalRequest{ID: "req-ask-p4", SessionID: cp.SessionID},
		Kind: statewf.RequestKindQuestion,
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				ID:               "q1",
				Question:         "请选择构建目标",
				AllowCustomInput: true,
				Options: []workflow.AskOption{
					{Label: "桌面端"},
					{Label: "命令行"},
				},
			}},
		},
	}

	// 外层哨兵：
	// - MyGo v1.0.0-beta.11（#3263）起，FocusTakesText() 时所有无修饰字母/数字 ui.Shortcut 会自动让路给输入框，
	//   因此输入态按 Key1 既不应被 ask_user 消费、也不应触发外层 sentinelKey1；
	// - 用同组 ui.Show(canConsumeMemo) 内的非输入键 KeyEscape 验证 ask_user 确实在输入框获焦时整组卸载了快捷键。
	sentinelKey1 := 0
	sentinelEsc := 0
	extVal := ui.NewSignal("")
	var neutralBtn ui.Element
	tt := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(p))
		ui.Shortcut(0, ui.Key1, func() { sentinelKey1++ })
		ui.Shortcut(0, ui.KeyEscape, func() { sentinelEsc++ })
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			neutralBtn = ui.ButtonBase().Key("neutral-btn").Label("空白区域").Style(s.Width(80), s.Height(24)).Children(func() {
				ui.Text("空白区域")
			})
			ui.TextInputBase(extVal).Placeholder("主输入框").Ref(&cp.Composer.InputHandle).Style(s.Width(200), s.Height(24))
			newView(a, h).buildAskUserCardFor(cp, pa, nil, nil)
		})
	}, 640, 480)
	defer tt.Close()

	// 1. 聚焦提问卡自带的自定义输入框：按 Key1 必须让路给输入框（不截断 IME），且应能正常输入数字 123。
	if err := tt.Click("其他"); err != nil {
		t.Fatalf("点击 ask_user 自定义行失败: %v", err)
	}
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatalf("点击「其他」后自定义输入框应处于文本输入激活态")
	}
	tt.Key(0, ui.Key1)
	if sentinelKey1 != 0 || resolvedCount != 0 {
		t.Fatalf("聚焦自定义输入框时 Key1 应让路给输入框而不触发窗口快捷键，sentinelKey1=%d resolvedCount=%d", sentinelKey1, resolvedCount)
	}
	tt.Type("123")
	if got := tt.TextInputState().Text; got != "123" {
		t.Fatalf("自定义输入框应正常写入数字 123，实际 TextInputState.Text=%q", got)
	}

	// 2. 聚焦同窗格主输入框：按 Key1 让路给输入框，按 KeyEscape 穿透到外层哨兵以验证 ask_user 已整组卸载快捷键，且可正常写入数字 9。
	if err := tt.Focus("主输入框"); err != nil {
		t.Fatalf("聚焦主输入框失败: %v", err)
	}
	tt.Key(0, ui.Key1)
	if sentinelKey1 != 0 {
		t.Fatalf("聚焦主输入框时 Key1 应让路给输入框而不触发窗口快捷键，实际 sentinelKey1=%d", sentinelKey1)
	}
	tt.Key(0, ui.KeyEscape)
	if sentinelEsc != 1 || resolvedCount != 0 {
		t.Fatalf("聚焦主输入框时 ask_user 应整组卸载快捷键（KeyEscape 应穿透到外层哨兵且不关闭提问卡），sentinelEsc=%d resolvedCount=%d", sentinelEsc, resolvedCount)
	}
	tt.Type("9")
	if got := extVal.Peek(); got != "9" {
		t.Fatalf("主输入框应收到输入 9，实际=%q", got)
	}

	// 3. 将焦点移回非输入控件后：按 Key1 应由 ask_user 消费选中选项 1（不穿透到外层哨兵），按 Enter 提交。
	neutralBtn.Focus()
	tt.Frame()
	tt.Key(0, ui.Key1)
	if sentinelKey1 != 0 {
		t.Fatalf("非输入态按 Key1 应由 ask_user 消费，不应穿透到外层哨兵，实际 sentinelKey1=%d", sentinelKey1)
	}
	tt.Key(0, ui.KeyEnter)
	if resolvedCount != 1 {
		t.Fatalf("非输入态按 1 + Enter 应提交选项 1，实际 resolvedCount=%d", resolvedCount)
	}
	if len(resolved.Answers) != 1 || len(resolved.Answers[0].Selected) != 1 || resolved.Answers[0].Selected[0] != 0 {
		t.Fatalf("期望选中提交索引 0（桌面端），实际=%+v", resolved)
	}
	assertNoReactiveDiagnostics(t, tt)
}

func TestPlanApprovalShortcutUnmountedWhenTextInputFocused(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	cp := pane.NewChatPane("primary", pane.ModeFull)
	cp.SessionID = "s-plan-p4"
	a.Composer.Panes.Primary = cp
	a.CurrentID = cp.SessionID

	var gotReply statewf.PlanReply
	resolved := 0
	h := &Host{Deps: Deps{
		ResolvePlanApproval: func(_ string, reply statewf.PlanReply) {
			gotReply = reply
			resolved++
		},
	},
	}
	pa := &state.PendingApproval{
		Req:  agent.ApprovalRequest{ID: "req-plan-p4", SessionID: cp.SessionID},
		Kind: statewf.RequestKindPlan,
		PlanPayload: &statewf.PlanPayload{
			Title: "测试实施计划",
			Plan:  "# 计划\n\n1. 验证门控",
		},
	}

	sentinelCmdEnter := 0
	extVal := ui.NewSignal("")
	var neutralBtn ui.Element
	tt := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(p))
		ui.Shortcut(ui.Cmd, ui.KeyEnter, func() { sentinelCmdEnter++ })
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			neutralBtn = ui.ButtonBase().Key("plan-neutral").Label("非输入区").Style(s.Width(80), s.Height(24)).Children(func() {
				ui.Text("非输入区")
			})
			ui.TextInputBase(extVal).Placeholder("主输入框").Ref(&cp.Composer.InputHandle).Style(s.Width(200), s.Height(24))
			BuildPlanApprovalCardFor(a, h, cp, pa, 0)
		})
	}, 720, 520)
	defer tt.Close()

	// 1. 聚焦主输入框时：submit_plan 必须卸载 Cmd+Enter 快捷键。
	if err := tt.Focus("主输入框"); err != nil {
		t.Fatalf("聚焦主输入框失败: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	if sentinelCmdEnter != 1 || resolved != 0 {
		t.Fatalf("聚焦主输入框时 submit_plan 应卸载 Cmd+Enter 快捷键，sentinel=%d resolved=%d", sentinelCmdEnter, resolved)
	}

	// 2. 1px 宽幅微调不应重建底部操作区或触发异常信号。
	beforeResize := tt.Stats()
	tt.Resize(721, 520)
	tt.Frame()
	if afterResize := tt.Stats(); afterResize.Made > beforeResize.Made {
		t.Fatalf("1px 宽幅微调不应重建计划卡操作按钮：beforeMade=%d afterMade=%d", beforeResize.Made, afterResize.Made)
	}

	// 3. 移焦到非输入控件后按 Cmd+Enter 正常同意计划。
	neutralBtn.Focus()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	if resolved != 1 || gotReply.Action != workflow.PlanDecisionApprove {
		t.Fatalf("非输入态按 Cmd+Enter 应同意计划，resolved=%d reply=%+v", resolved, gotReply)
	}
	assertNoReactiveDiagnostics(t, tt)
}

func TestToolCallDetailLiveOutputUpdatesInPlaceWithoutRebuild(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	bashIn, _ := json.Marshal(map[string]any{"command": "echo stream"})
	tc := &statetranscript.ToolCallEntry{
		Id:         "tc-live-p4",
		Name:       "bash",
		Input:      bashIn,
		LiveOutput: "line-1\n",
		StartedAt:  time.Now(),
		Done:       false,
	}

	tt := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			newView(a, &Host{}).buildToolCallDetail(nil, "s-live-p4", "item-live-p4", tc, "")
		})
	}, 640, 360)
	defer tt.Close()

	if !tt.HasText("line-1") {
		t.Fatalf("首帧应渲染实时输出 line-1，实际=%v", tt.Texts())
	}
	firstStats := tt.Stats()

	// 连续追加实时输出并推送工具增量信号：正文应原地更新且不重建整卡。
	tc.LiveOutput = "line-1\nline-2\nline-3\n"
	tc.BumpDelta()
	tt.Frame()

	if !tt.HasText("line-3") {
		t.Fatalf("追加 LiveOutput 后应原地更新显示 line-3，实际=%v", tt.Texts())
	}
	afterStats := tt.Stats()
	if afterStats.Made > firstStats.Made {
		t.Fatalf("实时输出增量更新不应重建任何节点：beforeMade=%d afterMade=%d", firstStats.Made, afterStats.Made)
	}
	assertNoReactiveDiagnostics(t, tt)
}

func TestAskUserCustomRowVerticalAlignment(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	cp := pane.NewChatPane("primary", pane.ModeFull)
	cp.SessionID = "s-ask-align"
	a.Composer.Panes.Primary = cp
	a.CurrentID = cp.SessionID

	pa := &state.PendingApproval{
		Req:  agent.ApprovalRequest{ID: "req-ask-align", SessionID: cp.SessionID},
		Kind: statewf.RequestKindQuestion,
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				ID:               "q1",
				Question:         "请选择方案",
				AllowCustomInput: true,
				Options: []workflow.AskOption{
					{Label: "方案一"},
					{Label: "方案二"},
					{Label: "方案三"},
				},
			}},
		},
	}

	tt := ui.NewTester(func() {
		p := theme.Compute(true, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Background(p.Shell)).Children(func() {
			newView(a, &Host{}).buildAskUserCardFor(cp, pa, nil, nil)
		})
	}, 520, 360)
	defer tt.Close()
	tt.SetScale(2)

	if err := tt.Click("其他"); err != nil {
		t.Fatalf("点击 ask_user 自定义行失败: %v", err)
	}
	tt.Frame()

	otherRect, ok := tt.Find("其他")
	if !ok {
		t.Fatalf("未找到「其他」标签区域")
	}
	caretRect, ok := tt.TextCaret()
	if !ok {
		t.Fatalf("聚焦自定义输入框后应存在可见文本光标")
	}
	otherMid := otherRect.Y + otherRect.H/2
	caretMid := caretRect.Y + caretRect.H/2
	if diff := math.Abs(float64(caretMid - otherMid)); diff > 0.5 {
		t.Fatalf("自定义输入行未垂直对齐: otherRect=%+v(mid=%.2f) caretRect=%+v(mid=%.2f) diff=%.2fpt",
			otherRect, otherMid, caretRect, caretMid, diff)
	}

	// 验证真渲染画面中「其他」与右侧占位文案的墨迹垂直中心一致（不依赖纯布局估算）。
	img := tt.Image()
	measureInkMidPt := func(x0Pt, x1Pt, y0Pt, y1Pt float32) (float64, bool) {
		b := img.Bounds()
		x0, x1 := max(b.Min.X, int(x0Pt*2)), min(b.Max.X, int(x1Pt*2))
		y0, y1 := max(b.Min.Y, int(y0Pt*2)), min(b.Max.Y, int(y1Pt*2))
		sampleX := min(b.Max.X-1, int((caretRect.X+160)*2))
		sampleY := min(b.Max.Y-1, max(b.Min.Y, int(otherMid*2)))
		bg := img.RGBAAt(sampleX, sampleY)
		bgGray := (int(bg.R) + int(bg.G) + int(bg.B)) / 3
		minY, maxY := b.Max.Y, b.Min.Y-1
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				c := img.RGBAAt(x, y)
				if (int(c.R)+int(c.G)+int(c.B))/3 > bgGray+18 {
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}
		if maxY < minY {
			return 0, false
		}
		return float64(minY+maxY) / 4.0, true
	}
	// 跳过左侧 18pt 键帽 + 9pt 间距，仅测「其他」文字与右侧「说说你的想法」占位字形。
	bandTop, bandBot := otherMid-10, otherMid+10
	otherInkMid, okOther := measureInkMidPt(otherRect.X+27, otherRect.X+otherRect.W, bandTop, bandBot)
	inputInkMid, okInput := measureInkMidPt(caretRect.X+3, caretRect.X+120, bandTop, bandBot)
	if !okOther || !okInput {
		t.Fatalf("真渲染像素采样失败: okOther=%v okInput=%v", okOther, okInput)
	}
	if diff := math.Abs(inputInkMid - otherInkMid); diff > 1.0 {
		t.Fatalf("真渲染字形垂直中心偏离: otherInkMid=%.2fpt inputInkMid=%.2fpt diff=%.2fpt",
			otherInkMid, inputInkMid, diff)
	}
	saveToolVisualPNG(t, "ask-custom-aligned", tt)

	// 键入正文后光标与正文行同样应保持垂直居中对齐。
	tt.Type("自定义内容")
	tt.Frame()
	typedCaret, ok := tt.TextCaret()
	if !ok {
		t.Fatalf("输入自定义文本后应仍存在可见文本光标")
	}
	typedMid := typedCaret.Y + typedCaret.H/2
	if diff := math.Abs(float64(typedMid - otherMid)); diff > 0.5 {
		t.Fatalf("输入正文后光标未垂直对齐: otherMid=%.2f typedMid=%.2f diff=%.2fpt",
			otherMid, typedMid, diff)
	}
	assertNoReactiveDiagnostics(t, tt)
}

func TestAskUserShortcutUnmountedWhenApprovalExiting(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	cp := pane.NewChatPane("primary", pane.ModeFull)
	cp.SessionID = "s-ask-exiting"
	a.Composer.Panes.Primary = cp
	a.CurrentID = cp.SessionID

	resolvedCount := 0
	h := &Host{Deps: Deps{
		ResolveAskUser: func(_ string, _ workflow.AskUserReply) {
			resolvedCount++
		},
	},
	}
	pa := &state.PendingApproval{
		Req:  agent.ApprovalRequest{ID: "req-ask-exiting", SessionID: cp.SessionID},
		Kind: statewf.RequestKindQuestion,
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				ID:       "q1",
				Question: "请选择操作",
				Options:  []workflow.AskOption{{Label: "继续"}, {Label: "取消"}},
			}},
		},
	}

	sentinelEsc := 0
	var neutralBtn ui.Element
	tt := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(p))
		ui.Shortcut(0, ui.KeyEscape, func() { sentinelEsc++ })
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			neutralBtn = ui.ButtonBase().Key("exit-neutral-btn").Label("空白区域").Style(s.Width(80), s.Height(24)).Children(func() {
				ui.Text("空白区域")
			})
			newView(a, h).buildAskUserCardFor(cp, pa, nil, nil)
		})
	}, 640, 480)
	defer tt.Close()

	neutralBtn.Focus()
	tt.Frame()

	// 仅推进 ApprovalExiting 退场信号（不改动焦点或舞台）：提问卡快捷键应即时卸载，Escape 穿透至外层哨兵。
	cp.SetApprovalExiting(true)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if sentinelEsc != 1 || resolvedCount != 0 {
		t.Fatalf("ApprovalExiting 置为 true 后提问卡应立即卸载快捷键，sentinelEsc=%d resolvedCount=%d", sentinelEsc, resolvedCount)
	}
	assertNoReactiveDiagnostics(t, tt)
}
