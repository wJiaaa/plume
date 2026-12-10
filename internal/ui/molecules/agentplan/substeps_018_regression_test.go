// substeps_018_regression_test.go 回归验证计划卡极简无折叠直呈（#013 Q2）：
// 运行态计划卡直接清爽展示全部步骤（零整卡折叠与零行内子步骤抽屉），且每步标题完整落在可视边界内 0 裁切，
// 用户点击任意步骤精准触发 OnSelectStep 定位右侧详情面板。
package agentplan

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestIssue018PlanSubstepsCapAtThreeAndNoStepTitleClipping(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	scrollSt := ui.NewScrollState()

	subs := make([]Substep, 0, 9)
	for i := 1; i <= 9; i++ {
		subs = append(subs, Substep{
			ID:    fmt.Sprintf("sub-%d", i),
			Kind:  SubstepRead,
			Text:  fmt.Sprintf("Inspect module file_%02d.go", i),
			State: SubstepDone,
		})
	}
	snap := Snapshot{
		Goal:          "Multi-module architecture refactor",
		Status:        StatusRunning,
		ListMaxHeight: 280,
		Steps: []Step{
			{ID: "1", Title: "Audit existing boundaries", State: StepDone, DurationSec: 14},
			{ID: "2", Title: "Implement unified plan lifecycle", State: StepActive, Substeps: subs},
			{ID: "3", Title: "Wire dual-pane node inspector", State: StepPending},
			{ID: "4", Title: "Run full CI and race verification", State: StepPending},
		},
	}

	var pickedID string
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
				Card(Options{
					Key:         "plan-018-substeps",
					ScrollState: scrollSt,
					Snapshot:    func() Snapshot { return snap },
					Callbacks: Callbacks{
						OnSelectStep: func(id string) { pickedID = id },
					},
				})
			})
		})
	}, 520, 480)
	tt.Frame()

	// 极简无折叠：全部步骤直接可见，且不渲染行内 9 actions 计数芯片或冗长子步骤流。
	if !tt.HasText("Implement unified plan lifecycle") || !tt.HasText("Run full CI and race verification") {
		t.Fatalf("无折叠计划卡应直接渲染全部步骤，texts=%q", tt.Texts())
	}
	if tt.HasText("9 actions") || tt.HasText("Inspect module file_09.go") || tt.HasText("Show all 9 actions") {
		t.Fatalf("极简计划卡不应再渲染行内子步骤抽屉或计数芯片，texts=%q", tt.Texts())
	}

	// 硬断言：步骤 1 与当前步骤 2 的标题均完整落在顶栏下方与视口边界之内，绝不被滚区顶边裁切！
	headRect, ok := tt.Find("Multi-module architecture refactor")
	if !ok {
		t.Fatalf("未找到卡片顶栏副标题")
	}
	step1Rect, ok := tt.Find("Audit existing boundaries")
	if !ok {
		t.Fatalf("未找到步骤 1 标题")
	}
	step2Rect, ok := tt.Find("Implement unified plan lifecycle")
	if !ok {
		t.Fatalf("未找到当前步骤 2 标题")
	}
	if step1Rect.Y < headRect.Y+headRect.H || step1Rect.H < 12 {
		t.Fatalf("步骤 1 标题不得被顶边裁切：head=%+v step1=%+v", headRect, step1Rect)
	}
	if step2Rect.Y < step1Rect.Y+step1Rect.H || step2Rect.H < 12 {
		t.Fatalf("当前步骤 2 标题不得被裁切或与步骤 1 重叠：step1=%+v step2=%+v", step1Rect, step2Rect)
	}
	if scrollSt.Y() != 0 {
		t.Fatalf("初始滚动偏移应保持在顶部 0，实际=%.1f", scrollSt.Y())
	}

	// 用户点击步骤 2 行，精准触发 OnSelectStep("2") 打开右侧详情。
	if err := tt.Click("Implement unified plan lifecycle"); err != nil {
		t.Fatalf("点击步骤 2 失败：%v", err)
	}
	if pickedID != "2" {
		t.Fatalf("点击步骤 2 应回调 OnSelectStep(\"2\")，got=%q", pickedID)
	}
	assertCleanReactive(t, tt)
}
