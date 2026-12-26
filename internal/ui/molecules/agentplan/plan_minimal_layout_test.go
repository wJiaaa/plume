// plan_minimal_layout_test.go 验证 agentplan.Card 极简布局与交互契约：
// 1. Draft 态保留操作底栏，Running/Paused 零高度底栏，StatusCompleted 退场归 0 高度；
// 2. 窄屏进行中扫光标题不撞击右侧计时器，点击顶栏「详情」与步骤精准回调；
// 3. 运行态直呈全部步骤、无行内子步骤抽屉且步骤标题无顶边裁切。
package agentplan

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestPlanCardCompletedHidesAndExecHasZeroHeightFooter(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			openSig := ui.NewSignal(true)
			reducedSig := ui.NewSignal(false)

			snapSig := ui.NewSignal(&Snapshot{
				Goal:      "Minimal plan card verification",
				Status:    StatusDraft,
				ModelName: "Claude Sonnet 4.6",
				Steps: []Step{
					{ID: "s1", Title: "Strip report block and exec footer", HasDetail: true},
					{ID: "s2", Title: "Verify zero height after completion", HasDetail: true},
				},
			})

			var sentinelEl ui.Element
			tt := ui.NewTester(func() {
				res := theme.NewResolver(func() theme.Target {
					return theme.Target{Dark: tc.dark, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
				})
				theme.Bind(res)
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
					Card(Options{
						Key:      "strip-010-" + tc.name,
						Open:     openSig,
						Snapshot: func() Snapshot { return *snapSig.Get() },
						Callbacks: Callbacks{
							OnAddStep:      func(string) {},
							OnKeepPlanning: func() {},
							OnApprove:      func() {},
						},
					})
					ui.Text("BELOW_CARD_SENTINEL").Ref(&sentinelEl).Style(s.FontSize(12), s.TextColor(p.Ink))
				})
			}, 540, 520)
			tt.Frame()
			tt.Frame()

			// 1. Draft 态保留完整三操作（Add step / Keep planning / Approve plan），且未注册 OnSelectStep 时不渲染 Inspect 按钮。
			for _, want := range []string{"Add step", "Keep planning", "Approve plan"} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] Draft 态缺少操作按钮 %q，画面=%q", tc.name, want, tt.Texts())
				}
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "Inspect step: Strip report block and exec footer"); ok {
				t.Fatalf("[%s] 未注册 OnSelectStep 时 Draft 行尾不应渲染 Inspect 按钮", tc.name)
			}
			sentinelDraftY := sentinelEl.Bounds().Y

			// 2. 批准进入 Running 态：Draft 操作栏折叠为 0 高度，无任何执行态底栏（无 Running step / Pause / Resume）。
			runSnap := *snapSig.Peek()
			runSnap.Status = StatusRunning
			runSnap.Steps = []Step{
				{
					ID: "s1", Title: "Strip report block and exec footer", State: StepDone, DurationSec: 12,
					Substeps: []Substep{{ID: "sub-1", Kind: SubstepEdit, Text: "Deleted plan_report.go", State: SubstepDone}},
				},
				{ID: "s2", Title: "Verify zero height after completion", State: StepActive},
			}
			snapSig.Set(&runSnap)
			tt.Advance(320 * time.Millisecond)
			tt.Frame()

			for _, banned := range []string{"Add step", "Keep planning", "Approve plan", "Running step", "Paused at step", "Pause", "Resume"} {
				if tt.HasText(banned) {
					t.Fatalf("[%s] Running 态不应渲染底栏或草案文案 %q，画面=%q", tc.name, banned, tt.Texts())
				}
			}
			sentinelRunY := sentinelEl.Bounds().Y
			if sentinelRunY >= sentinelDraftY-24 {
				t.Fatalf("[%s] Draft 切入 Running 后底栏与 Add step 应彻底折叠归 0 高度：draftY=%.1f runY=%.1f",
					tc.name, sentinelDraftY, sentinelRunY)
			}
			lastStepRect, ok := tt.Find("Verify zero height after completion")
			if !ok {
				t.Fatalf("[%s] 未找到最后一步文本", tc.name)
			}
			bottomGap := sentinelRunY - (lastStepRect.Y + lastStepRect.H)
			if bottomGap > 24 {
				t.Fatalf("[%s] Running 态最后一步底部不应保留空底栏占位：gap=%.1f (lastStep=%+v sentinelY=%.1f)",
					tc.name, bottomGap, lastStepRect, sentinelRunY)
			}

			// 无折叠无行内子步骤抽屉：不渲染 1 actions 与 Deleted plan_report.go，保持极简清单。
			if tt.HasText("1 actions") || tt.HasText("Deleted plan_report.go") {
				t.Fatalf("[%s] 极简无折叠计划卡不应渲染行内子步骤明细，画面=%q", tc.name, tt.Texts())
			}

			// 3. 切入 Paused 态：同样无执行态底栏。
			pausedSnap := *snapSig.Peek()
			pausedSnap.Status = StatusPaused
			pausedSnap.Steps = []Step{
				{ID: "s1", Title: "Strip report block and exec footer", State: StepDone, DurationSec: 12},
				{ID: "s2", Title: "Verify zero height after completion", State: StepPaused},
			}
			snapSig.Set(&pausedSnap)
			tt.Frame()
			for _, banned := range []string{"Paused at step", "Resume"} {
				if tt.HasText(banned) {
					t.Fatalf("[%s] Paused 态不应渲染执行底栏文案 %q，画面=%q", tc.name, banned, tt.Texts())
				}
			}
			for _, btnLbl := range []string{"Pause", "Resume"} {
				if _, ok := tt.AccessByRole(ui.RoleButton, btnLbl); ok {
					t.Fatalf("[%s] Paused 态不应渲染执行底栏 %q 按钮", tc.name, btnLbl)
				}
			}

			// 4. 进入 StatusCompleted 全完成态：卡片平滑退场为 0 高度，下方哨兵贴回容器顶缘（padding=16），零总报告残留。
			doneSnap := *snapSig.Peek()
			doneSnap.Status = StatusCompleted
			doneSnap.TotalDoneSec = 40
			doneSnap.Steps = []Step{
				{ID: "s1", Title: "Strip report block and exec footer", State: StepDone, DurationSec: 12},
				{ID: "s2", Title: "Verify zero height after completion", State: StepDone, DurationSec: 28},
			}
			snapSig.Set(&doneSnap)
			tt.Advance(320 * time.Millisecond)
			tt.Frame()

			for _, banned := range []string{"Plan", "2 of 2", "Done in", "Verification", "Full report", "Highlights", "Completed"} {
				if tt.HasText(banned) {
					t.Fatalf("[%s] StatusCompleted 计划卡应彻底消失，不应残留 %q，画面=%q", tc.name, banned, tt.Texts())
				}
			}
			if doneY := sentinelEl.Bounds().Y; doneY > 18 {
				t.Fatalf("[%s] StatusCompleted 退场后计划卡高度应严格归 0（哨兵贴顶 Y≈16），实际 Y=%.1f", tc.name, doneY)
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestPlanActiveGlideNeverCollidesWithTimerAndDetailsEntry(t *testing.T) {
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
		theme.Bind(theme.StaticReader(p))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12)).Children(func() {
			Card(Options{
				Key:      "glide-timer-card",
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
	}, 310, 320)
	defer tt.Close()
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()

	// 进行中扫光标题与右侧 5m 18s 计时器严格无重叠且留有明确安全间距（≥ 8px）。
	glideNode, okGlide := tt.AccessByRole(ui.RoleText, longActive)
	timerRect, okTimer := tt.Find("5m 18s")
	if !okGlide || !okTimer {
		t.Fatalf("未找到进行中扫光标题或右侧计时器：okGlide=%v okTimer=%v texts=%q", okGlide, okTimer, tt.Texts())
	}
	if gap := timerRect.X - (glideNode.Bounds.X + glideNode.Bounds.W); gap < 8 {
		t.Fatalf("进行中扫光标题溢出逼近/撞击计时器 5m 18s：glide=%+v timer=%+v gap=%.1f",
			glideNode.Bounds, timerRect, gap)
	}

	// 点击顶栏「详情」与点击步骤 2 分别触发 OnOpenDetail 与 OnSelectStep("s2")。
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

func TestPlanFlatStepListNoInlineSubstepsAndNoTitleClipping(t *testing.T) {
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
		theme.Bind(theme.StaticReader(p))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
			Card(Options{
				Key:         "plan-flat-steps",
				ScrollState: scrollSt,
				Snapshot:    func() Snapshot { return snap },
				Callbacks: Callbacks{
					OnSelectStep: func(id string) { pickedID = id },
				},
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

func TestCardCollapseExpandMonotonicAndStableStepPosition(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width float32
	}{
		{name: "wide", width: 540},
		{name: "compact", width: 340},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(true, theme.AccentBlue, 0.5)
			openSig := ui.NewSignal(true)
			reducedSig := ui.NewSignal(false)
			snap := Snapshot{
				Goal:   "Verify collapse and expand frame continuity",
				Status: StatusRunning,
				Steps: []Step{
					{ID: "1", Title: "First step stays anchored", State: StepDone},
					{ID: "2", Title: "Second step stays anchored", State: StepActive},
					{ID: "3", Title: "Third step pending", State: StepPending},
					{ID: "4", Title: "Fourth step pending", State: StepPending},
				},
			}

			var sentinelEl ui.Element
			tt := ui.NewTester(func() {
				res := theme.NewResolver(func() theme.Target {
					return theme.Target{Dark: true, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
				})
				theme.Bind(res)
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16), s.Gap(12)).Children(func() {
					Card(Options{
						Key:      "collapse-monotonic-" + tc.name,
						Open:     openSig,
						Snapshot: func() Snapshot { return snap },
					})
					ui.Text("BELOW_PLAN_CARD").Ref(&sentinelEl).Style(s.FontSize(12), s.TextColor(p.Ink))
				})
			}, tc.width, 460)
			defer tt.Close()

			tt.Frame()
			tt.Frame()

			openSentinelY := sentinelEl.Bounds().Y
			openTitleRect, ok := tt.Find("Plan")
			if !ok {
				t.Fatalf("[%s] 初始展开态未找到顶栏标题 Plan", tc.name)
			}
			openStep1Rect, ok := tt.Find("First step stays anchored")
			if !ok {
				t.Fatalf("[%s] 初始展开态未找到步骤 1", tc.name)
			}

			// 1. 折叠阶段：每帧下方哨兵严格单调上移（绝不先向下塌），且顶栏标题与仍在可视区内的步骤 1 纵向零漂移。
			openSig.Set(false)
			closeYs := []float32{openSentinelY}
			for f := 1; f <= 40; f++ {
				tt.Frame()
				curY := sentinelEl.Bounds().Y
				closeYs = append(closeYs, curY)
				if curY > closeYs[f-1]+0.5 {
					t.Fatalf("[%s] 折叠第 %d 帧下方元素反向下塌：prevY=%.2f curY=%.2f ys=%v",
						tc.name, f, closeYs[f-1], curY, closeYs)
				}
				if titleRect, found := tt.Find("Plan"); found {
					if diff := titleRect.Y - openTitleRect.Y; diff > 0.5 || diff < -0.5 {
						t.Fatalf("[%s] 折叠第 %d 帧顶栏标题位移异常：openY=%.2f curY=%.2f",
							tc.name, f, openTitleRect.Y, titleRect.Y)
					}
				}
				if step1Rect, found := tt.Find("First step stays anchored"); found {
					if diff := step1Rect.Y - openStep1Rect.Y; diff > 0.5 || diff < -0.5 {
						t.Fatalf("[%s] 折叠第 %d 帧步骤 1 纵向位移（顶栏内边距跳变导致下沉）：openY=%.2f curY=%.2f",
							tc.name, f, openStep1Rect.Y, step1Rect.Y)
					}
				}
			}

			closedSentinelY := closeYs[len(closeYs)-1]
			totalTravel := openSentinelY - closedSentinelY
			if totalTravel < 60 {
				t.Fatalf("[%s] 折叠行程异常偏小：openY=%.2f closedY=%.2f travel=%.2f",
					tc.name, openSentinelY, closedSentinelY, totalTravel)
			}

			// 2. 展开阶段：每帧下方哨兵严格单调下移（绝不先向上缩），单帧步长不突跳，步骤 1 位置与终态高度精确还原。
			openSig.Set(true)
			expandYs := []float32{closedSentinelY}
			for f := 1; f <= 40; f++ {
				tt.Frame()
				curY := sentinelEl.Bounds().Y
				expandYs = append(expandYs, curY)
				if curY < expandYs[f-1]-0.5 {
					t.Fatalf("[%s] 展开第 %d 帧下方元素反向缩跳：prevY=%.2f curY=%.2f ys=%v",
						tc.name, f, expandYs[f-1], curY, expandYs)
				}
				if step := curY - expandYs[f-1]; step > totalTravel*0.30 {
					t.Fatalf("[%s] 展开第 %d 帧步长突跳过大：step=%.2f (%.1f%%) total=%.2f ys=%v",
						tc.name, f, step, step*100/totalTravel, totalTravel, expandYs)
				}
				if step1Rect, found := tt.Find("First step stays anchored"); found {
					if diff := step1Rect.Y - openStep1Rect.Y; diff > 0.5 || diff < -0.5 {
						t.Fatalf("[%s] 展开第 %d 帧步骤 1 纵向位移异常：openY=%.2f curY=%.2f",
							tc.name, f, openStep1Rect.Y, step1Rect.Y)
					}
				}
			}
			if diff := expandYs[len(expandYs)-1] - openSentinelY; diff > 0.5 || diff < -0.5 {
				t.Fatalf("[%s] 展开终态未回到原高：got=%.2f want=%.2f", tc.name, expandYs[len(expandYs)-1], openSentinelY)
			}

			// 3. 减弱动效单帧瞬切，热切回正常动效后已展开内容保持原位不回弹。
			reducedSig.Set(true)
			openSig.Set(false)
			tt.Frame()
			if diff := sentinelEl.Bounds().Y - closedSentinelY; diff > 0.5 || diff < -0.5 {
				t.Fatalf("[%s] ReduceMotion=true 折叠首帧应直达收起高度：got=%.2f want=%.2f",
					tc.name, sentinelEl.Bounds().Y, closedSentinelY)
			}
			openSig.Set(true)
			tt.Frame()
			if diff := sentinelEl.Bounds().Y - openSentinelY; diff > 0.5 || diff < -0.5 {
				t.Fatalf("[%s] ReduceMotion=true 展开首帧应直达满高：got=%.2f want=%.2f",
					tc.name, sentinelEl.Bounds().Y, openSentinelY)
			}
			reducedSig.Set(false)
			for range 4 {
				tt.Frame()
			}
			if diff := sentinelEl.Bounds().Y - openSentinelY; diff > 0.5 || diff < -0.5 {
				t.Fatalf("[%s] 热切回开启动效后展开态不应回缩：got=%.2f want=%.2f",
					tc.name, sentinelEl.Bounds().Y, openSentinelY)
			}

			assertCleanReactive(t, tt)
		})
	}
}
