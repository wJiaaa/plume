// agentplan_lifecycle_test.go 无头真渲染验证 Agent Plan 全生命周期闭环与 2x 逐帧胶片自审：
// Draft → Running/Paused 同实例原地无缝变形（16ms 逐帧采样零重建、手柄↔状态环错峰交叉、
// 模型名↔X of N 交叉、2px 进度条非线性展开、双按钮↔Pause 原地切换）、全生命周期节点选中高亮、
// Done 结构化完成报告区（收敛/260ms 弹簧展开/OnOpenReport/空报告向后兼容）与 ReduceMotion 单帧瞬切。
package agentplan

import (
	"fmt"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestAgentPlanSameInstanceMorphDraftToRunningToDoneReport(t *testing.T) {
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
			reportOpenSig := ui.NewSignal(false)
			reducedSig := ui.NewSignal(false)
			selectedLog := []string{}
			openReportCount := 0

			snapSig := ui.NewSignal(&Snapshot{
				Goal:          "Ship unified Arc Agent Plan lifecycle",
				Status:        StatusDraft,
				ModelName:     "Claude Sonnet 4.6",
				HasHeadAction: true,
				Steps: []Step{
					{ID: "1", Title: "Audit core plan schema", HasDetail: true},
					{ID: "2", Title: "Implement draft edit and morph transitions", HasDetail: true},
					{ID: "3", Title: "Verify 2x filmstrip renders"},
				},
			})

			tt := ui.NewTester(func() {
				res := theme.NewResolver(func() theme.Target {
					return theme.Target{Dark: tc.dark, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
				})
				theme.Bind(res)
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
					Card(Options{
						Key:        "morph-card-" + tc.name,
						Open:       openSig,
						ReportOpen: reportOpenSig,
						Snapshot:   func() Snapshot { return *snapSig.Get() },
						Callbacks: Callbacks{
							OnSelectStep: func(id string) {
								selectedLog = append(selectedLog, id)
								cur := *snapSig.Peek()
								cur.SelectedStepID = id
								snapSig.Set(&cur)
							},
							OnOpenReport: func() { openReportCount++ },
						},
					})
				})
			}, 560, 680)
			tt.Frame()
			tt.Frame()

			planBefore, ok := tt.Find("Plan")
			if !ok {
				t.Fatalf("[%s] Draft 态未找到 Plan 标题", tc.name)
			}
			if !tt.HasText("Claude Sonnet 4.6") || !tt.HasText("Approve plan") {
				t.Fatalf("[%s] Draft 态缺少模型名或 Approve plan，画面=%q", tc.name, tt.Texts())
			}

			// 1. 同一实例原地从 Draft 变形为 Running，16ms 逐帧采样验证连续平滑与 0 重建。
			runSnap := *snapSig.Peek()
			runSnap.Status = StatusRunning
			runSnap.Steps = []Step{
				{
					ID: "1", Title: "Audit core plan schema", State: StepDone, DurationSec: 18, HasDetail: true,
					Substeps: []Substep{
						{ID: "sub-1", Kind: SubstepRead, Text: "Read plan_types.go", State: SubstepDone, Meta: "2s"},
					},
				},
				{
					ID: "2", Title: "Implement draft edit and morph transitions", State: StepActive, CanAct: true, HasDetail: true,
					Substeps: []Substep{
						{ID: "sub-2", Kind: SubstepEdit, Text: "Edited plan_step_row.go", State: SubstepDone, Meta: "4s"},
						{ID: "sub-3", Kind: SubstepTest, Text: "Running headless morph assertions", State: SubstepRunning},
					},
				},
				{ID: "3", Title: "Verify 2x filmstrip renders", State: StepPending},
			}
			snapSig.Set(&runSnap)

			sawCrossFadeMid := false
			for f := 0; f < 22; f++ {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
				if f >= 1 && f <= 9 && tt.HasText("Claude Sonnet 4.6") && tt.HasText("1 of 3") {
					sawCrossFadeMid = true
				}
			}
			if !sawCrossFadeMid {
				t.Fatalf("[%s] Draft→Running 变形中段应出现模型名与 1 of 3 平滑交叉淡变帧", tc.name)
			}

			planAfter, ok := tt.Find("Plan")
			if !ok || planAfter.X != planBefore.X || planAfter.Y != planBefore.Y {
				t.Fatalf("[%s] 原地变形后卡片顶栏位置应严格稳定：before=%+v after=%+v", tc.name, planBefore, planAfter)
			}
			if !openSig.Peek() {
				t.Fatalf("[%s] 原地变形不应重置展开态 openSig", tc.name)
			}
			for _, stale := range []string{"Claude Sonnet 4.6", "Approve plan", "Keep planning", "Add step"} {
				if tt.HasText(stale) {
					t.Fatalf("[%s] Running 稳态不应残留 Draft 文案 %q，画面=%q", tc.name, stale, tt.Texts())
				}
			}
			for _, want := range []string{"1 of 3", "Running step 2", "Pause", "2 actions"} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] Running 稳态缺少预期文案 %q，画面=%q", tc.name, want, tt.Texts())
				}
			}
			if tt.HasText("Edited plan_step_row.go") {
				t.Fatalf("[%s] Running 稳态进行中步骤子项默认应保持收起，画面=%q", tc.name, tt.Texts())
			}

			// 2. Running 态点击步骤节点：选中高亮迁移 + 同步平滑展开该步子项轨迹。
			step2Btn, ok := tt.AccessByRole(ui.RoleButton, "Implement draft edit and morph transitions · 2 actions")
			if !ok {
				t.Fatalf("[%s] 未找到进行中步骤 2 点击热区，画面=%q", tc.name, tt.Texts())
			}
			tt.ClickAt(ui.Point{X: step2Btn.Bounds.X + 40, Y: step2Btn.Bounds.Y + step2Btn.Bounds.H/2})
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if snapSig.Peek().SelectedStepID != "2" || !tt.HasText("Edited plan_step_row.go") {
				t.Fatalf("[%s] 点击步骤 2 应选中 2 并展开子项，selected=%q texts=%q", tc.name, snapSig.Peek().SelectedStepID, tt.Texts())
			}
			histBtn, ok := tt.AccessByRole(ui.RoleButton, "Audit core plan schema · 1 actions")
			if !ok {
				t.Fatalf("[%s] 未找到已完成步骤 1 历史轨迹热区", tc.name)
			}
			tt.ClickAt(ui.Point{X: histBtn.Bounds.X + 40, Y: histBtn.Bounds.Y + histBtn.Bounds.H/2})
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if snapSig.Peek().SelectedStepID != "1" || !tt.HasText("Read plan_types.go") {
				t.Fatalf("[%s] 点击已完成步骤 1 应同步选中并展开历史 Substeps，selected=%q texts=%q",
					tc.name, snapSig.Peek().SelectedStepID, tt.Texts())
			}

			// 3. 推进至 Done 完成态 + 结构化 ReportData：校验收敛摘要、260ms 弹簧展开要点与 OnOpenReport。
			doneSnap := *snapSig.Peek()
			doneSnap.Status = StatusCompleted
			doneSnap.HasHeadAction = false
			doneSnap.TotalDoneSec = 134
			doneSnap.Steps = []Step{
				{ID: "1", Title: "Audit core plan schema", State: StepDone, DurationSec: 18},
				{ID: "2", Title: "Implement draft edit and morph transitions", State: StepDone, DurationSec: 74},
				{ID: "3", Title: "Verify 2x filmstrip renders", State: StepDone, DurationSec: 42},
			}
			doneSnap.Report = &ReportData{
				Summary:        "Unified plan draft editing, seamless morphing, and structured completion report.",
				Highlights:     []string{"Added pointer + keyboard drag reorder with 260ms critical-damping shift", "Implemented 34ms/chunk suggested reveal with 1.8s accent wash"},
				FilesChanged:   []string{"plan_card.go", "plan_step_row.go", "plan_draft_drag.go", "plan_report.go"},
				Verification:   "All headless animation and race tests green (0 Untracked/OwnedWrites)",
				TotalDuration:  "2m 14s",
				CompletedCount: 3,
				SkippedCount:   0,
			}
			snapSig.Set(&doneSnap)
			tt.Advance(320 * time.Millisecond)
			tt.Frame()

			for _, want := range []string{
				"3 of 3", "Done in 2m 14s", "3 done",
				"Unified plan draft editing, seamless morphing, and structured completion report.",
				"Details", "Full report",
			} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] Done 完成报告收敛态缺少文案 %q，画面=%q", tc.name, want, tt.Texts())
				}
			}
			if tt.HasText("Highlights") {
				t.Fatalf("[%s] 报告默认收拢时不应提前露出 Highlights 要点", tc.name)
			}

			if err := tt.Click("Details"); err != nil {
				t.Fatalf("[%s] 点击 Details 展开完成报告失败: %v", tc.name, err)
			}
			for f := 0; f < 20; f++ {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			for _, want := range []string{
				"Highlights", "Files changed", "plan_report.go",
				"Verification", "All headless animation and race tests green (0 Untracked/OwnedWrites)", "Hide",
			} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] 展开完成报告后缺少文案 %q，画面=%q", tc.name, want, tt.Texts())
				}
			}

			if err := tt.Click("Full report"); err != nil {
				t.Fatalf("[%s] 点击 Full report 失败: %v", tc.name, err)
			}
			if openReportCount != 1 {
				t.Fatalf("[%s] openReportCount=%d want 1", tc.name, openReportCount)
			}

			// 4. ReduceMotion=true 单帧瞬切验证（报告收起 + 切回 Draft 单帧瞬切）。
			reducedSig.Set(true)
			tt.Frame()
			if err := tt.Click("Hide"); err != nil {
				t.Fatalf("[%s] ReduceMotion 下点击 Hide 失败: %v", tc.name, err)
			}
			tt.Frame()
			if tt.HasText("Highlights") {
				t.Fatalf("[%s] ReduceMotion=true 收起报告要点应单帧卸载", tc.name)
			}

			backDraft := *snapSig.Peek()
			backDraft.Status = StatusDraft
			backDraft.Report = nil
			snapSig.Set(&backDraft)
			tt.Frame()
			if !tt.HasText("Claude Sonnet 4.6") || !tt.HasText("Approve plan") || tt.HasText("3 of 3") {
				t.Fatalf("[%s] ReduceMotion=true 切回 Draft 应单帧瞬切完成，画面=%q", tc.name, tt.Texts())
			}

			// 5. 未传 ReportData 时退回简洁 Done 收口，验证 100% 向后兼容。
			plainDone := *snapSig.Peek()
			plainDone.Status = StatusCompleted
			plainDone.Report = nil
			plainDone.TotalDoneSec = 95
			snapSig.Set(&plainDone)
			tt.Frame()
			if !tt.HasText("Completed · 1m 35s") || tt.HasText("Full report") {
				t.Fatalf("[%s] Report=nil 完成态应退回简洁 Completed 收口，画面=%q", tc.name, tt.Texts())
			}
			if len(selectedLog) < 2 {
				t.Fatalf("[%s] OnSelectStep 应记录至少 2 次选中回调，实际=%v", tc.name, selectedLog)
			}
			assertCleanReactive(t, tt)
		})
	}
}

// TestAgentPlanExport2xFilmstrips 在设置 PLUME_AGENTPLAN_FILMSTRIP_DIR 时输出浅/深双主题 2x 连续逐帧胶片拼图，
// 覆盖 Draft 态、+ Add step 滑入、Suggested 流现洗入、Draft→Running 变形中帧、Running 选中高亮与 Done 完成报告展开。
func TestAgentPlanExport2xFilmstrips(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_AGENTPLAN_FILMSTRIP_DIR"))
	if outDir == "" {
		t.Skip("未设置 PLUME_AGENTPLAN_FILMSTRIP_DIR，跳过 2x 胶片导出")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			reportOpen := ui.NewSignal(false)
			snapSig := ui.NewSignal(&Snapshot{
				Goal:           "Unify Plan Mode & Arc Agent Plan lifecycle",
				Status:         StatusDraft,
				ModelName:      "Claude Sonnet 4.6",
				SelectedStepID: "s2",
				HasHeadAction:  true,
				Steps: []Step{
					{ID: "s1", Title: "Map public routes under api/v1", HasDetail: true},
					{ID: "s2", Title: "Add sliding-window rate limiter middleware", HasDetail: true},
					{ID: "s3", Title: "Write burst & reset verification suite"},
				},
			})

			tt := ui.NewTester(func() {
				theme.With(p, func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(18)).Children(func() {
						Card(Options{
							Key:        "film-" + tc.name,
							Floating:   false,
							ReportOpen: reportOpen,
							Snapshot:   func() Snapshot { return *snapSig.Get() },
							Callbacks: Callbacks{
								OnSelectStep:   func(string) {},
								OnEditStep:     func(string, string) {},
								OnAddStep:      func(string) {},
								OnDeleteStep:   func(string) {},
								OnReorderStep:  func(int, int) {},
								OnKeepPlanning: func() {},
								OnApprove:      func() {},
								OnOpenReport:   func() {},
							},
						})
					})
				})
			}, 540, 620)
			tt.SetScale(2)
			tt.Frame()
			tt.Frame()

			var draftFrames []*image.RGBA
			draftFrames = append(draftFrames, cloneRGBA(tt.Image()))

			_ = tt.Click("Add step")
			tt.Advance(96 * time.Millisecond)
			tt.Frame()
			draftFrames = append(draftFrames, cloneRGBA(tt.Image()))
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
			tt.Type("Document quota headers in OpenAPI")
			tt.Frame()
			draftFrames = append(draftFrames, cloneRGBA(tt.Image()))

			tt.Key(0, ui.KeyEscape)
			tt.MoveTo(ui.Point{X: 2, Y: 2})
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			snSug := *snapSig.Peek()
			snSug.Steps = append(append([]Step(nil), snSug.Steps...), Step{
				ID: "s4", Title: "Add fallback in-memory counter for Redis outage", Suggested: true, HasDetail: true,
			})
			snapSig.Set(&snSug)
			tt.Advance(136 * time.Millisecond)
			tt.Frame()
			draftFrames = append(draftFrames, cloneRGBA(tt.Image()))

			tt.Advance(280 * time.Millisecond)
			tt.Frame()
			draftFrames = append(draftFrames, cloneRGBA(tt.Image()))

			savePNG(filepath.Join(outDir, fmt.Sprintf("film_draft_%s_2x.png", tc.name)), stitchHorizontal(draftFrames, 24))

			var morphFrames []*image.RGBA
			snRun := *snapSig.Peek()
			snRun.Status = StatusRunning
			snRun.SelectedStepID = "s2"
			snRun.Steps = []Step{
				{
					ID: "s1", Title: "Map public routes under api/v1", State: StepDone, DurationSec: 21, HasDetail: true,
					Substeps: []Substep{
						{ID: "r1", Kind: SubstepRead, Text: "Read 4 route handlers", State: SubstepDone, Meta: "2s"},
						{ID: "r2", Kind: SubstepSearch, Text: "Found 23 public endpoints", State: SubstepDone},
					},
				},
				{
					ID: "s2", Title: "Add sliding-window rate limiter middleware", State: StepActive, CanAct: true, HasDetail: true,
					Substeps: []Substep{
						{ID: "e1", Kind: SubstepCreate, Text: "Created internal/api/limiter.go", State: SubstepDone, Meta: "5s"},
						{ID: "e2", Kind: SubstepEdit, Text: "Wired middleware into router.go", State: SubstepDone, Meta: "3s"},
						{ID: "e3", Kind: SubstepTest, Text: "Running sliding-window burst tests", State: SubstepRunning},
					},
				},
				{ID: "s3", Title: "Write burst & reset verification suite", State: StepPending},
				{ID: "s4", Title: "Add fallback in-memory counter for Redis outage", State: StepPending, AddedByAgent: true},
			}
			snapSig.Set(&snRun)
			tt.Advance(64 * time.Millisecond)
			tt.Frame()
			morphFrames = append(morphFrames, cloneRGBA(tt.Image()))

			tt.Advance(80 * time.Millisecond)
			tt.Frame()
			morphFrames = append(morphFrames, cloneRGBA(tt.Image()))

			tt.Advance(240 * time.Millisecond)
			tt.Frame()
			morphFrames = append(morphFrames, cloneRGBA(tt.Image()))

			snDone := *snapSig.Peek()
			snDone.Status = StatusCompleted
			snDone.HasHeadAction = false
			snDone.TotalDoneSec = 148
			snDone.SelectedStepID = ""
			snDone.Steps = []Step{
				{ID: "s1", Title: "Map public routes under api/v1", State: StepDone, DurationSec: 21},
				{ID: "s2", Title: "Add sliding-window rate limiter middleware", State: StepDone, DurationSec: 58},
				{ID: "s3", Title: "Write burst & reset verification suite", State: StepDone, DurationSec: 41},
				{ID: "s4", Title: "Add fallback in-memory counter for Redis outage", State: StepDone, DurationSec: 28, AddedByAgent: true},
			}
			snDone.Report = &ReportData{
				Summary:        "Shipped sliding-window limiter with Redis fallback across all 23 public routes.",
				Highlights:     []string{"Added per-tenant sliding window middleware with X-RateLimit headers", "Implemented automatic in-memory fallback on Redis timeout"},
				FilesChanged:   []string{"internal/api/limiter.go", "internal/api/router.go", "limiter_test.go"},
				Verification:   "go test -race ./internal/api/... passed (24/24 green)",
				TotalDuration:  "2m 28s",
				CompletedCount: 4,
			}
			snapSig.Set(&snDone)
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			morphFrames = append(morphFrames, cloneRGBA(tt.Image()))

			_ = tt.Click("Details")
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			morphFrames = append(morphFrames, cloneRGBA(tt.Image()))

			savePNG(filepath.Join(outDir, fmt.Sprintf("film_lifecycle_%s_2x.png", tc.name)), stitchHorizontal(morphFrames, 24))
		})
	}
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
	return dst
}

func stitchHorizontal(frames []*image.RGBA, gap int) *image.RGBA {
	if len(frames) == 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	totalW := gap * (len(frames) - 1)
	maxH := 0
	for _, f := range frames {
		totalW += f.Bounds().Dx()
		if f.Bounds().Dy() > maxH {
			maxH = f.Bounds().Dy()
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, totalW, maxH))
	x := 0
	for _, f := range frames {
		w, h := f.Bounds().Dx(), f.Bounds().Dy()
		draw.Draw(out, image.Rect(x, 0, x+w, h), f, f.Bounds().Min, draw.Src)
		x += w + gap
	}
	return out
}

func TestAgentPlanReactiveLabelsFuncZeroRebuild(t *testing.T) {
	langSig := ui.NewSignal("zh-Hans")
	snapSig := ui.NewSignal(&Snapshot{
		Goal:      "Refactor i18n labels",
		ModelName: "Claude Sonnet 4.6",
		Status:    StatusDraft,
		Steps: []Step{
			{ID: "s1", Title: "Audit static labels", State: StepPending, Suggested: true, HasDetail: true},
		},
	})
	openSig := ui.NewSignal(true)
	reportOpenSig := ui.NewSignal(true)
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	viewRuns := 0

	labelsFor := func(lang string) Labels {
		if lang == "en" {
			return Labels{
				PlanTitle:          "Plan",
				StepCount:          func(n int) string { return fmt.Sprintf("%d steps", n) },
				ProgressCount:      func(done, total int) string { return fmt.Sprintf("%d of %d", done, total) },
				AddStep:            "Add step",
				KeepPlanning:       "Keep planning",
				ApprovePlan:        "Approve plan",
				SuggestedBadge:     "Suggested",
				DraftFooterHint:    "Draft hint EN",
				FailedBadge:        "Failed",
				SkippedBadge:       "Skipped",
				Retry:              "Retry",
				RetryTip:           "Retry step",
				Skip:               "Skip",
				Pause:              "Pause",
				Resume:             "Resume",
				PausedAtStep:       func(step int) string { return fmt.Sprintf("Paused at step %d", step) },
				FailedAtStep:       func(step int) string { return fmt.Sprintf("Step %d failed", step) },
				DoneIn:             func(dur string) string { return "Done in " + dur },
				ReportHighlights:   "Highlights",
				ReportFiles:        "Files changed",
				ReportVerification: "Verification",
				ReportCollapse:     "Hide details",
				OpenFullReport:     "Full report",
				ReportCounts:       func(done, skipped, failed int) string { return fmt.Sprintf("%d done", done) },
			}
		}
		return Labels{
			PlanTitle:          "执行计划",
			StepCount:          func(n int) string { return fmt.Sprintf("%d 步", n) },
			ProgressCount:      func(done, total int) string { return fmt.Sprintf("%d/%d", done, total) },
			AddStep:            "添加步骤",
			KeepPlanning:       "继续规划",
			ApprovePlan:        "批准并执行",
			SuggestedBadge:     "AI 建议",
			DraftFooterHint:    "草案提示 ZH",
			FailedBadge:        "失败",
			SkippedBadge:       "已跳过",
			Retry:              "重试",
			RetryTip:           "重试该步骤",
			Skip:               "跳过",
			Pause:              "暂停",
			Resume:             "继续",
			PausedAtStep:       func(step int) string { return fmt.Sprintf("已暂停在第 %d 步", step) },
			FailedAtStep:       func(step int) string { return fmt.Sprintf("第 %d 步失败", step) },
			DoneIn:             func(dur string) string { return "总耗时 " + dur },
			ReportHighlights:   "核心产出",
			ReportFiles:        "改动文件",
			ReportVerification: "验证结论",
			ReportCollapse:     "收起详情",
			OpenFullReport:     "完整报告",
			ReportCounts:       func(done, skipped, failed int) string { return fmt.Sprintf("已完成 %d", done) },
		}
	}

	tt := ui.NewTester(func() {
		viewRuns++
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
				Card(Options{
					Key:        "plan-reactive-labels",
					Open:       openSig,
					ReportOpen: reportOpenSig,
					Snapshot:   func() Snapshot { return *snapSig.Get() },
					LabelsFunc: func() Labels { return labelsFor(langSig.Get()) },
					Callbacks: Callbacks{
						OnAddStep:      func(string) {},
						OnKeepPlanning: func() {},
						OnApprove:      func() {},
						OnRetryStep:    func(string) {},
						OnSkipStep:     func(string) {},
						OnOpenReport:   func() {},
					},
				})
			})
		})
	}, 520, 640)
	tt.Frame()
	tt.Frame()

	for _, want := range []string{"执行计划", "添加步骤", "继续规划", "批准并执行", "AI 建议", "草案提示 ZH"} {
		if !tt.HasText(want) {
			t.Fatalf("Draft 中文态缺少 %q，texts=%q", want, tt.Texts())
		}
	}

	langSig.Set("en")
	tt.Frame()
	if viewRuns != 1 {
		t.Fatalf("切换语言不应重建外层视图：viewRuns=%d", viewRuns)
	}
	for _, want := range []string{"Plan", "Add step", "Keep planning", "Approve plan", "Suggested", "Draft hint EN"} {
		if !tt.HasText(want) {
			t.Fatalf("Draft 切换英文后应原地更新为 %q，texts=%q", want, tt.Texts())
		}
	}

	// 切换至失败+跳过执行态，再切回中文，验证徽标与内联操作按钮原地更新。
	snapSig.Set(&Snapshot{
		Goal:          "Refactor i18n labels",
		Status:        StatusFailed,
		HasHeadAction: true,
		Steps: []Step{
			{ID: "s1", Title: "Audit static labels", State: StepFailed, Error: "boom"},
			{ID: "s2", Title: "Optional cleanup", State: StepSkipped},
		},
	})
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	langSig.Set("zh-Hans")
	tt.Frame()
	if viewRuns != 1 {
		t.Fatalf("失败态切换语言不应重建外层视图：viewRuns=%d", viewRuns)
	}
	for _, want := range []string{"执行计划", "失败", "已跳过", "重试", "跳过", "第 1 步失败"} {
		if !tt.HasText(want) {
			t.Fatalf("Exec 切回中文后应原地更新为 %q，texts=%q", want, tt.Texts())
		}
	}

	// 切换至暂停态，验证底栏 Resume 按钮与状态文案原地切回英文。
	snapSig.Set(&Snapshot{
		Goal:          "Refactor i18n labels",
		Status:        StatusPaused,
		HasHeadAction: true,
		Steps: []Step{
			{ID: "s1", Title: "Audit static labels", State: StepPaused},
		},
	})
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("继续") || !tt.HasText("已暂停在第 1 步") {
		t.Fatalf("Paused 中文态缺少继续按钮或状态文案，texts=%q", tt.Texts())
	}
	langSig.Set("en")
	tt.Frame()
	if viewRuns != 1 {
		t.Fatalf("暂停态切换语言不应重建外层视图：viewRuns=%d", viewRuns)
	}
	if !tt.HasText("Resume") || !tt.HasText("Paused at step 1") {
		t.Fatalf("Paused 切换英文后应原地更新 Resume 与状态文案，texts=%q", tt.Texts())
	}

	// 切换至 Done 完成报告态，再切英文，验证报告区所有静态/动态文案原地更新。
	snapSig.Set(&Snapshot{
		Goal:         "Refactor i18n labels",
		Status:       StatusCompleted,
		TotalDoneSec: 65,
		Steps: []Step{
			{ID: "s1", Title: "Audit static labels", State: StepDone, DurationSec: 65},
		},
		Report: &ReportData{
			Summary:        "All reactive labels wired.",
			Highlights:     []string{"Zero rebuild on locale switch"},
			FilesChanged:   []string{"plan_card.go"},
			Verification:   "go test green",
			TotalDuration:  "1m 05s",
			CompletedCount: 1,
		},
	})
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	langSig.Set("en")
	tt.Frame()
	if viewRuns != 1 {
		t.Fatalf("完成报告态切换语言不应重建外层视图：viewRuns=%d", viewRuns)
	}
	for _, want := range []string{"Done in 1m 05s", "1 done", "Highlights", "Files changed", "Verification", "Hide details", "Full report"} {
		if !tt.HasText(want) {
			t.Fatalf("Done 切换英文后应原地更新为 %q，texts=%q", want, tt.Texts())
		}
	}

	assertCleanReactive(t, tt)
}
