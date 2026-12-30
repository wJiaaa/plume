// ask_typed_questions_test.go 验证 ask_user 单轨多题（choice/text/number）、Markdown 只读预览、Header 胶囊步进、单题补充说明与跨窗草稿保持。
package tools

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestAskUserMultiKindChoiceTextNumberPreviewAndHeaderPills(t *testing.T) {
	minW, maxW, stepW := float64(1), float64(16), float64(1)
	a := &state.App{CurrentID: "s-ask-typed"}
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	cp.SessionID = a.CurrentID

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
		Kind: statewf.RequestKindQuestion,
		Req:  agent.ApprovalRequest{ID: "req-ask-typed", SessionID: cp.SessionID},
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{
				{
					ID:            "deploy",
					Header:        "部署方式",
					Question:      "选择目标部署形态",
					Kind:          workflow.AskKindChoice,
					SelectionMode: "single",
					Options: []workflow.AskOption{
						{Label: "单机模式", Recommended: true, Preview: "**单机方案**：内置 SQLite\n\n![remote](https://example.com/preview.png)"},
						{Label: "集群模式", Preview: "**集群方案**：多副本部署"},
					},
				},
				{
					ID:          "note",
					Header:      "变更说明",
					Question:    "请简述本次发布目标",
					Kind:        workflow.AskKindText,
					Placeholder: "输入发布目标",
				},
				{
					ID:          "workers",
					Header:      "并发度",
					Question:    "设置工作线程数",
					Kind:        workflow.AskKindNumber,
					Placeholder: "线程数",
					Min:         &minW,
					Max:         &maxW,
					Step:        &stepW,
					Unit:        "workers",
				},
			},
		},
	}

	var neutralBtn ui.Element
	mount := func() *ui.Tester {
		tt := ui.NewTester(func() {
			p := theme.Compute(false, s.Hex("#339cff"), 0.5)
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				neutralBtn = ui.ButtonBase().Key("typed-neutral").Label("非输入区").Style(s.Width(80), s.Height(24)).Children(func() {
					ui.Text("非输入区")
				})
				newView(a, h).buildAskUserCardFor(cp, pa, nil, nil)
			})
		}, 720, 620)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		return tt
	}

	// 1. 首次挂载：Header 胶囊展示 3 个标题，且第 1 题渲染 Markdown 只读预览。
	tt := mount()
	for _, header := range []string{"部署方式", "变更说明", "并发度"} {
		if !tt.HasText(header) {
			t.Fatalf("多题步进条应显示 Header 胶囊 %q，texts=%q", header, tt.Texts())
		}
	}
	if !tt.HasText("方案预览") || !tt.HasText("单机方案") {
		t.Fatalf("带 Preview 的选择题应渲染只读 Markdown 预览内容，texts=%q", tt.Texts())
	}
	// 选择第 2 项「集群模式」后，预览同步切换到「集群方案」。
	if err := tt.Click("集群模式"); err != nil {
		t.Fatalf("选择集群模式失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("集群方案") {
		t.Fatalf("切换选中项后预览区应切换为集群方案，texts=%q", tt.Texts())
	}

	// 按 Tab 切到第 2 题（text 题型）并输入内容。
	neutralBtn.Focus()
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.HasText("2 / 3") || !tt.HasText("请简述本次发布目标") {
		t.Fatalf("按 Tab 应切换到第 2 题，texts=%q", tt.Texts())
	}
	if err := tt.Focus("输入发布目标"); err != nil {
		t.Fatalf("聚焦第 2 题文本框失败: %v", err)
	}
	tt.Frame()
	tt.Type("上线单对话完全访问")
	tt.Frame()
	assertCleanReactive(t, tt)
	tt.Close()

	// 2. 模拟切换窗口/窗格后重新挂载（全新 *ui.Context）：步骤与前两题草稿保持不丢。
	tt2 := mount()
	defer tt2.Close()
	if !tt2.HasText("2 / 3") {
		t.Fatalf("跨窗格重挂后应保留当前步骤 2 / 3，texts=%q", tt2.Texts())
	}
	if err := tt2.Click("下一题"); err != nil {
		t.Fatalf("从第 2 题进入第 3 题失败: %v", err)
	}
	tt2.Frame()
	if !tt2.HasText("3 / 3") || !tt2.HasText("workers") {
		t.Fatalf("第 3 题数值输入应展示单位 workers，texts=%q", tt2.Texts())
	}
	// 通过 NumberField 输入 8 并回车确认，再点击「确认提交」。
	if err := tt2.Focus("线程数"); err != nil {
		t.Fatalf("聚焦第 3 题数值输入框失败: %v", err)
	}
	tt2.Frame()
	tt2.Key(ui.Cmd, ui.KeyA)
	tt2.Type("8")
	tt2.Key(0, ui.KeyEnter)
	tt2.Frame()
	if err := tt2.Click("确认提交"); err != nil {
		t.Fatalf("点击确认提交失败: %v (texts=%q)", err, tt2.Texts())
	}
	tt2.Frame()

	if resolvedCount != 1 || resolved.Outcome != workflow.AskOutcomeAnswered || len(resolved.Answers) != 3 {
		t.Fatalf("期望一次性提交 3 题结果，count=%d reply=%+v", resolvedCount, resolved)
	}
	if resolved.Answers[0].QuestionID != "deploy" || !slices.Equal(resolved.Answers[0].Selected, []int{1}) {
		t.Fatalf("第 1 题结果异常: %+v", resolved.Answers[0])
	}
	if resolved.Answers[1].QuestionID != "note" || resolved.Answers[1].CustomText != "上线单对话完全访问" {
		t.Fatalf("第 2 题文本结果异常: %+v", resolved.Answers[1])
	}
	if resolved.Answers[2].QuestionID != "workers" || resolved.Answers[2].Number == nil || *resolved.Answers[2].Number != 8 {
		t.Fatalf("第 3 题数值结果异常: %+v", resolved.Answers[2])
	}
	if _, _, _, err := workflow.CheckAskReply(*pa.AskPayload, resolved); err != nil {
		t.Fatalf("提交结果未通过后端 CheckAskReply 校验: %v", err)
	}
	assertCleanReactive(t, tt2)
}

func TestAskUserSingleQuestionHidesStepperAndSupportsOptionalNotes(t *testing.T) {
	a := &state.App{CurrentID: "s-ask-single"}
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	cp.SessionID = a.CurrentID
	msgs := locales.In("zh-Hans")

	var resolved workflow.AskUserReply
	h := &Host{Deps: Deps{
		ResolveAskUser: func(_ string, reply workflow.AskUserReply) {
			resolved = reply
		},
	},
	}
	pa := &state.PendingApproval{
		Kind: statewf.RequestKindQuestion,
		Req:  agent.ApprovalRequest{ID: "req-ask-single", SessionID: cp.SessionID},
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				ID:            "q1",
				Header:        "策略",
				Question:      "选择缓存策略",
				Kind:          workflow.AskKindChoice,
				SelectionMode: "single",
				Options:       []workflow.AskOption{{Label: "内存缓存"}, {Label: "磁盘缓存"}},
			}},
		},
	}

	tt := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(p))
		newView(a, h).buildAskUserCardFor(cp, pa, nil, nil)
	}, 680, 480)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 单题单选隐藏步进进度与冗余确认底栏，点击选项即刻提交。
	if tt.HasText("1 / 1") {
		t.Fatalf("单题提问卡应隐藏步进头，texts=%q", tt.Texts())
	}
	if tt.HasText(msgs.AskUserSubmitButton()) {
		t.Fatalf("单题单选提问卡应隐藏冗余确认底栏，texts=%q", tt.Texts())
	}
	if err := tt.Click("内存缓存"); err != nil {
		t.Fatalf("选择内存缓存失败: %v", err)
	}
	tt.Frame()

	if resolved.Outcome != workflow.AskOutcomeAnswered || len(resolved.Answers) != 1 ||
		!slices.Equal(resolved.Answers[0].Selected, []int{0}) {
		t.Fatalf("单题单选直达提交不符: %+v", resolved)
	}
	assertCleanReactive(t, tt)

	// 单题多选保留补充说明入口与确认底栏，支持勾选后附注统一提交。
	var multiResolved workflow.AskUserReply
	hMulti := &Host{Deps: Deps{
		ResolveAskUser: func(_ string, reply workflow.AskUserReply) {
			multiResolved = reply
		},
	},
	}
	paMulti := &state.PendingApproval{
		Kind: statewf.RequestKindQuestion,
		Req:  agent.ApprovalRequest{ID: "req-ask-single-multi", SessionID: cp.SessionID},
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				ID:            "q1",
				Header:        "策略",
				Question:      "选择缓存策略（多选）",
				Kind:          workflow.AskKindChoice,
				SelectionMode: "multi",
				Options:       []workflow.AskOption{{Label: "内存缓存"}, {Label: "磁盘缓存"}},
			}},
		},
	}
	ttMulti := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(p))
		newView(a, hMulti).buildAskUserCardFor(cp, paMulti, nil, nil)
	}, 680, 480)
	defer ttMulti.Close()
	ttMulti.SetLocale("zh-Hans")
	ttMulti.Frame()

	if err := ttMulti.Click("内存缓存"); err != nil {
		t.Fatalf("选择多选内存缓存失败: %v", err)
	}
	ttMulti.Frame()
	if err := ttMulti.Click(msgs.AskUserNotesLabel()); err != nil {
		t.Fatalf("展开单题补充说明失败: %v", err)
	}
	ttMulti.Frame()
	ttMulti.Type("优先保持低内存占用")
	ttMulti.Frame()
	if err := ttMulti.Click(msgs.AskUserSubmitButton()); err != nil {
		t.Fatalf("提交单题多选失败: %v", err)
	}
	ttMulti.Frame()

	if multiResolved.Outcome != workflow.AskOutcomeAnswered || len(multiResolved.Answers) != 1 ||
		!slices.Equal(multiResolved.Answers[0].Selected, []int{0}) || multiResolved.Answers[0].Notes != "优先保持低内存占用" {
		t.Fatalf("单题多选选项与补充说明提交不符: %+v", multiResolved)
	}
	assertCleanReactive(t, ttMulti)
}
