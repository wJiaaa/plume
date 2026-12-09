// minimal_strip_010_test.go 回归验证需求 #010-B/C 在 L2 agentplan.Card 层的极简减法规格：
// 1. Draft 态完整保留 + Add step / Keep planning / Approve plan 操作底栏；
// 2. Running/Paused 执行态彻底取消底部 Footer（0 高度、无状态文案与暂停/继续钮，末步清爽收底）；
// 3. StatusCompleted 全完成态自动平滑退场消失为 0 高度，绝不渲染灰底总报告、绿框验证结论或查看完整报告；
// 4. OnSelectStep=nil 时点击步骤仅在卡片内展开/折叠子项明细，且 Draft 态不显示多余 Inspect 图标。
package agentplan

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestRequirement010PlanCardCompletedHidesAndExecHasZeroHeightFooter(t *testing.T) {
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

			// 点击带子项步骤仅原地展开/折叠子项明细。
			if err := tt.Click("Strip report block and exec footer · 1 actions"); err != nil {
				t.Fatalf("[%s] 点击步骤展开子项失败: %v", tc.name, err)
			}
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("Deleted plan_report.go") {
				t.Fatalf("[%s] 点击步骤后应原地展开子项明细，画面=%q", tc.name, tt.Texts())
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
