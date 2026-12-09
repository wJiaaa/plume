// substeps_018_regression_test.go 先红后绿回归验证 Bug #018 第 3 点：
// 运行态计划卡从默认收起态手动展开后，单步骤克制展示最新 3 条 Substeps（超出显示展开全部按钮），
// 且当前步骤标题完整落在可视边界内 0 裁切。
package agentplan

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestIssue018PlanSubstepsCapAtThreeAndNoStepTitleClipping(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	openSig := ui.NewSignal(false)
	scrollSt := ui.NewScrollState()

	subs := make([]Substep, 0, 9)
	for i := 1; i <= 9; i++ {
		st := SubstepDone
		if i == 9 {
			st = SubstepRunning
		}
		subs = append(subs, Substep{
			ID:    fmt.Sprintf("sub-%d", i),
			Kind:  SubstepRead,
			Text:  fmt.Sprintf("Inspect module file_%02d.go", i),
			State: st,
		})
	}
	snap := Snapshot{
		Goal:          "Multi-module architecture refactor",
		Status:        StatusRunning,
		ActiveStepNum: 2,
		HasHeadAction: true,
		ListMaxHeight: 280,
		Steps: []Step{
			{ID: "1", Title: "Audit existing boundaries", State: StepDone, DurationSec: 14},
			{ID: "2", Title: "Implement unified plan lifecycle", State: StepActive, Substeps: subs},
			{ID: "3", Title: "Wire dual-pane node inspector", State: StepPending},
			{ID: "4", Title: "Run full CI and race verification", State: StepPending},
		},
	}

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
				Card(Options{
					Key:         "plan-018-substeps",
					Open:        openSig,
					ScrollState: scrollSt,
					Snapshot:    func() Snapshot { return snap },
				})
			})
		})
	}, 520, 480)
	tt.Frame()

	// 初始收起态：不展示步骤列表。
	if tt.HasText("Implement unified plan lifecycle") {
		t.Fatalf("非 Draft 计划卡初始收起态不应铺开步骤列表，texts=%q", tt.Texts())
	}

	// 手动点击顶栏展开。
	if err := tt.Click("Plan · 4 steps 1 of 4 · 2 to go"); err != nil {
		t.Fatalf("点击顶栏展开计划卡失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// #021 双重默认收起：点开计划卡片后，所有非 Draft 步骤（含进行中步骤）子项明细默认全部收起，仅以轻量计数提示。
	if !tt.HasText("9 actions") {
		t.Fatalf("展开卡片后应显示进行中步骤的轻量计数 9 actions，texts=%q", tt.Texts())
	}
	if tt.HasText("Inspect module file_09.go") || tt.HasText("Show all 9 actions") {
		t.Fatalf("展开卡片后进行中步骤子项明细默认必须全部收起，texts=%q", tt.Texts())
	}

	// 用户主动点击步骤 2 行后，克制展示最新 3 条 Substeps（file_07..file_09），隐藏更早 6 条并提供「Show all 9 actions」。
	step2Btn, ok := tt.AccessByRole(ui.RoleButton, "Implement unified plan lifecycle · 9 actions")
	if !ok {
		t.Fatalf("未找到步骤 2 展开热区，texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: step2Btn.Bounds.X + 40, Y: step2Btn.Bounds.Y + step2Btn.Bounds.H/2})
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"Inspect module file_07.go", "Inspect module file_08.go", "Inspect module file_09.go", "Show all 9 actions"} {
		if !tt.HasText(want) {
			t.Fatalf("手动点击步骤 2 后应克制展示最新 3 条 Substeps 及展开按钮 %q，texts=%q", want, tt.Texts())
		}
	}
	if tt.HasText("Inspect module file_01.go") || tt.HasText("Inspect module file_06.go") {
		t.Fatalf("展开后默认不应铺开超过 3 条的早期 Substeps，texts=%q", tt.Texts())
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
		t.Fatalf("默认展开最新 3 条 Substeps 后滚动偏移应保持在顶部 0，实际=%.1f", scrollSt.Y())
	}

	// 点击「Show all 9 actions」可按需查看全部 9 条记录。
	if err := tt.Click("Show all 9 actions"); err != nil {
		t.Fatalf("点击 Show all 9 actions 失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Inspect module file_01.go") || !tt.HasText("Show recent") {
		t.Fatalf("点击展开全部后应呈现全部 9 条记录，texts=%q", tt.Texts())
	}
}
