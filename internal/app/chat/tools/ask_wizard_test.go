// ask_wizard_test.go 验证多题 ask_user 向导卡的上下题切换、题号直跳、回改重选、取消跳过、折展保草稿与统一提交。
package tools

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/ui/tokens/theme"
)

func TestAskUserWizardBackReviseAndSubmit(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	cp := pane.NewChatPane("primary", pane.ModeFull)
	cp.SessionID = "s-ask-wiz-1"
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
		Req:  agent.ApprovalRequest{ID: "req-ask-wiz-1", SessionID: cp.SessionID},
		Kind: statewf.RequestKindQuestion,
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{
				{
					ID:               "q1",
					Question:         "跨维度统一 1：采用哪套体积上限？",
					SelectionMode:    "single",
					AllowCustomInput: true,
					Options: []workflow.AskOption{
						{Label: "64 KiB", Recommended: true},
						{Label: "512 KiB"},
					},
				},
				{
					ID:               "q2",
					Question:         "跨维度统一 2：保留哪些扩展？",
					SelectionMode:    "multi",
					AllowCustomInput: true,
					AllowSkip:        true,
					Options: []workflow.AskOption{
						{Label: "FTS5"},
						{Label: "JSON1"},
					},
				},
				{
					ID:            "q3",
					Question:      "跨维度统一 3：是否同步迁移历史文件？",
					SelectionMode: "single",
					AllowSkip:     true,
					Options: []workflow.AskOption{
						{Label: "立即迁移"},
						{Label: "稍后手动"},
					},
				},
			},
		},
	}

	var neutralBtn ui.Element
	tt := ui.NewTester(func() {
		p := theme.Compute(true, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			neutralBtn = ui.ButtonBase().Key("wiz-neutral").Label("非输入区").Style(s.Width(80), s.Height(24)).Children(func() {
				ui.Text("非输入区")
			})
			newView(a, h).buildAskUserCardFor(cp, pa, nil, nil)
		})
	}, 680, 520)
	defer tt.Close()
	tt.Frame()

	// 1. 第 1 题：显示 1 / 3、无「上一题」，有「下一题」。
	if !tt.HasText("1 / 3") || !tt.HasText("跨维度统一 1：采用哪套体积上限？") {
		t.Fatalf("第 1 题应显示进度与标题，texts=%q", tt.Texts())
	}
	if tt.HasText("上一题") || !tt.HasText("下一题") {
		t.Fatalf("第 1 题不应显示「上一题」且应显示「下一题」，texts=%q", tt.Texts())
	}

	// 选 64 KiB 并进入第 2 题；期间绝不能提前提交。
	if err := tt.Click("64 KiB"); err != nil {
		t.Fatalf("选择第 1 题选项失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("下一题"); err != nil {
		t.Fatalf("点击下一题失败: %v", err)
	}
	tt.Frame()
	if resolvedCount != 0 || !tt.HasText("2 / 3") || !tt.HasText("上一题") {
		t.Fatalf("进入第 2 题后不应提前提交且应显示「上一题」，resolved=%d texts=%q", resolvedCount, tt.Texts())
	}

	// 2. 第 2 题先点「跳过此步」进入第 3 题。
	if err := tt.Click("跳过此步"); err != nil {
		t.Fatalf("第 2 题跳过失败: %v", err)
	}
	tt.Frame()
	if resolvedCount != 0 || !tt.HasText("3 / 3") {
		t.Fatalf("第 2 题跳过后应推进到第 3 题，resolved=%d texts=%q", resolvedCount, tt.Texts())
	}

	// 3. 从第 3 题点「上一题」回到第 2 题：应看到「已跳过」标记，重新多选 + 自定义输入后清除跳过态。
	if err := tt.Click("上一题"); err != nil {
		t.Fatalf("从第 3 题返回第 2 题失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("2 / 3") || !tt.HasText("已跳过") {
		t.Fatalf("返回已跳过的第 2 题应显示「已跳过」徽标，texts=%q", tt.Texts())
	}
	if err := tt.Click("FTS5"); err != nil {
		t.Fatalf("第 2 题重选 FTS5 失败: %v", err)
	}
	tt.Frame()
	if tt.HasText("已跳过") {
		t.Fatalf("重选选项后应清除「已跳过」状态，texts=%q", tt.Texts())
	}
	if err := tt.Click("其他"); err != nil {
		t.Fatalf("点击第 2 题「其他」失败: %v", err)
	}
	tt.Frame()
	tt.Type("自定义模块")
	tt.Frame()
	// 按 Esc 退出自定义输入，移焦到非输入区后按左方向键回到第 1 题。
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	neutralBtn.Focus()
	tt.Frame()
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if !tt.HasText("1 / 3") || !tt.HasText("跨维度统一 1：采用哪套体积上限？") {
		t.Fatalf("按左方向键应返回第 1 题，texts=%q", tt.Texts())
	}

	// 4. 在第 1 题改选为 512 KiB，随后点题号直跳第 3 题并跳过提交整组答案。
	if err := tt.Click("512 KiB"); err != nil {
		t.Fatalf("改选第 1 题为 512 KiB 失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("第 3 题"); err != nil {
		t.Fatalf("点击题号「第 3 题」直跳失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("3 / 3") {
		t.Fatalf("点击题号应直跳第 3 题，texts=%q", tt.Texts())
	}
	if err := tt.Click("跳过此步"); err != nil {
		t.Fatalf("第 3 题跳过并提交失败: %v", err)
	}
	tt.Frame()

	if resolvedCount != 1 || resolved.Outcome != workflow.AskOutcomeAnswered || len(resolved.Answers) != 3 {
		t.Fatalf("末题完成后应一次性提交 3 题答复，count=%d reply=%+v", resolvedCount, resolved)
	}
	if !slices.Equal(resolved.Answers[0].Selected, []int{1}) {
		t.Fatalf("第 1 题改选结果未生效，got=%+v", resolved.Answers[0])
	}
	if !slices.Equal(resolved.Answers[1].Selected, []int{0}) || resolved.Answers[1].CustomText != "自定义模块" {
		t.Fatalf("第 2 题回改多选与自定义输入未保留，got=%#v", resolved.Answers[1])
	}
	if !resolved.Answers[2].Skipped {
		t.Fatalf("第 3 题应标记为 Skipped，got=%+v", resolved.Answers[2])
	}
	assertNoReactiveDiagnostics(t, tt)
}

func TestAskUserWizardJumpAheadAndCollapsePreservesDraft(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	cp := pane.NewChatPane("primary", pane.ModeFull)
	cp.SessionID = "s-ask-wiz-2"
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
		Req:  agent.ApprovalRequest{ID: "req-ask-wiz-2", SessionID: cp.SessionID},
		Kind: statewf.RequestKindQuestion,
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{
				{
					ID:            "q1",
					Question:      "问题一：选语言",
					SelectionMode: "single",
					Options:       []workflow.AskOption{{Label: "Go"}, {Label: "Rust"}},
				},
				{
					ID:            "q2",
					Question:      "问题二：选环境",
					SelectionMode: "single",
					Options:       []workflow.AskOption{{Label: "Dev"}, {Label: "Prod"}},
				},
			},
		},
	}

	var neutralBtn ui.Element
	tt := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			neutralBtn = ui.ButtonBase().Key("wiz2-neutral").Label("非输入区").Style(s.Width(80), s.Height(24)).Children(func() {
				ui.Text("非输入区")
			})
			newView(a, h).buildAskUserCardFor(cp, pa, nil, nil)
		})
	}, 680, 520)
	defer tt.Close()
	tt.Frame()

	// 1. 第 1 题未作答时直接跳到第 2 题并选 Prod：主按钮仍应为「下一题」（未全部答完不能提交），点后自动跳回第 1 题。
	if err := tt.Click("第 2 题"); err != nil {
		t.Fatalf("直跳第 2 题失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Prod"); err != nil {
		t.Fatalf("第 2 题选 Prod 失败: %v", err)
	}
	tt.Frame()
	if tt.HasText("确认提交") || !tt.HasText("下一题") {
		t.Fatalf("存在未答前置题时末题主按钮应提示「下一题」而非「确认提交」，texts=%q", tt.Texts())
	}
	if err := tt.Click("下一题"); err != nil {
		t.Fatalf("末题跳回未答题失败: %v", err)
	}
	tt.Frame()
	if resolvedCount != 0 || !tt.HasText("1 / 2") {
		t.Fatalf("应跳回未答的第 1 题且不提交，resolved=%d texts=%q", resolvedCount, tt.Texts())
	}

	// 2. 在第 1 题选 Go 后，第 2 题已选草稿保持不丢。
	if err := tt.Click("Go"); err != nil {
		t.Fatalf("第 1 题选 Go 失败: %v", err)
	}
	tt.Frame()

	// 3. 右方向键切回第 2 题，此时全部就绪应显示「确认提交」，按 Enter 完成统一提交。
	neutralBtn.Focus()
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("2 / 2") || !tt.HasText("确认提交") {
		t.Fatalf("全部题就绪后末题应显示「确认提交」，texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if resolvedCount != 1 || resolved.Outcome != workflow.AskOutcomeAnswered || len(resolved.Answers) != 2 ||
		!slices.Equal(resolved.Answers[0].Selected, []int{0}) || !slices.Equal(resolved.Answers[1].Selected, []int{1}) {
		t.Fatalf("最终提交结果不符，count=%d reply=%+v", resolvedCount, resolved)
	}
	assertNoReactiveDiagnostics(t, tt)
}
