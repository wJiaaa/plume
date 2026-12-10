// agentplan_013_q1_q2_test.go 回归验证需求 #013 Q1 与 Q2：
// 1. 窄屏（300px）下进行中超长中文步骤标题开启扫光时，右侧严格截断留出安全间距，绝不撞击右侧 5m 18s 计时器；
// 2. 计划卡彻底无折叠控件、清爽直呈全部步骤，用户点击任意步骤或顶栏「详情」精准触发外部详情面板回调。
package agentplan

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestRequirement013Q1ActiveGlideNeverCollidesWithTimerAndQ2DetailsEntry(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	longActive := "分析现有对话状态、消息流转、菜单浮层与右侧代码视图布局确保零溢出碰撞"
	snap := Snapshot{
		Goal:   "收口界面原语与动效体系",
		Status: StatusRunning,
		Steps: []Step{
			{ID: "s1", Title: "整理动效曲线与原子底座", State: StepDone, DurationSec: 18},
			{ID: "s2", Title: longActive, State: StepActive, DurationSec: 318}, // 5m 18s
			{ID: "s3", Title: "补齐端到端交互核验", State: StepPending},
		},
	}

	var openedDetail int
	var selectedID string
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12)).Children(func() {
				Card(Options{
					Key:      "q1-q2-card",
					Snapshot: func() Snapshot { return snap },
					Labels: func() Labels {
						return Labels{
							PlanTitle:  "计划",
							OpenDetail: "详情",
						}
					},
					Callbacks: Callbacks{
						OnOpenDetail: func() { openedDetail++ },
						OnSelectStep: func(id string) { selectedID = id },
					},
				})
			})
		})
	}, 310, 320)
	defer tt.Close()
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()

	// Q1：进行中扫光标题与右侧 5m 18s 计时器严格无重叠且留有明确安全间距（≥ 8px）。
	glideNode, okGlide := tt.AccessByRole(ui.RoleText, longActive)
	timerRect, okTimer := tt.Find("5m 18s")
	if !okGlide || !okTimer {
		t.Fatalf("未找到进行中扫光标题或右侧计时器：okGlide=%v okTimer=%v texts=%q", okGlide, okTimer, tt.Texts())
	}
	if gap := timerRect.X - (glideNode.Bounds.X + glideNode.Bounds.W); gap < 8 {
		t.Fatalf("Q1 回归：进行中扫光标题溢出逼近/撞击计时器 5m 18s：glide=%+v timer=%+v gap=%.1f",
			glideNode.Bounds, timerRect, gap)
	}

	// Q2：点击顶栏「详情」与点击步骤 2 分别触发 OnOpenDetail 与 OnSelectStep("s2")。
	if err := tt.Click("详情"); err != nil {
		t.Fatalf("点击顶栏「详情」入口失败：%v", err)
	}
	if openedDetail != 1 {
		t.Fatalf("点击「详情」应触发 OnOpenDetail 1 次，got=%d", openedDetail)
	}
	stepBtn, okBtn := tt.AccessByRole(ui.RoleButton, longActive)
	if !okBtn {
		t.Fatalf("未找到步骤 2 点击热区")
	}
	tt.ClickAt(ui.Point{X: stepBtn.Bounds.X + 40, Y: stepBtn.Bounds.Y + stepBtn.Bounds.H/2})
	tt.Frame()
	if selectedID != "s2" {
		t.Fatalf("点击步骤 2 应触发 OnSelectStep(\"s2\")，got=%q", selectedID)
	}
	assertCleanReactive(t, tt)
}
