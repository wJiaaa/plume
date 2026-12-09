// agentplan_test.go 无头真渲染验证 L2 Agent Plan 卡片：
// 6 态矢量绘制、220ms 对勾描边、260ms 弹簧进度条、动态新增 1.6s 底光、失败态 Retry/Skip、420px 响应式、双主题与 ReduceMotion。
package agentplan

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) != 0 {
		t.Fatalf("存在 %d 处 Untracked 响应式读取: %v", len(got), got)
	}
	if got := tt.OwnedWrites(); len(got) != 0 {
		t.Fatalf("存在 %d 处 OwnedWrites 渲染期写信号: %v", len(got), got)
	}
	if got := tt.StaticEffects(); len(got) != 0 {
		t.Fatalf("存在 %d 处 StaticEffects 静态副作用: %v", len(got), got)
	}
}

func sampleRegionHash(img *image.RGBA, r ui.Rect) []uint8 {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(r.X))))
	y0 := max(b.Min.Y, int(math.Floor(float64(r.Y))))
	x1 := min(b.Max.X, int(math.Ceil(float64(r.X+r.W))))
	y1 := min(b.Max.Y, int(math.Ceil(float64(r.Y+r.H))))
	var out []uint8
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			px := img.RGBAAt(x, y)
			out = append(out, px.R, px.G, px.B)
		}
	}
	return out
}

func avgDiff(a, b []uint8) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var sum float64
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		sum += float64(d)
	}
	return sum / float64(len(a))
}

func TestAgentPlanAllSixStatesDualThemeAndActions(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			var retriedID, skippedID string
			pausedCnt, resumedCnt := 0, 0

			snapSig := ui.NewSignal(&Snapshot{
				Goal:          "Add rate limiting to the public API",
				Status:        StatusFailed,
				HasHeadAction: true,
				Steps: []Step{
					{ID: "1", Title: "Map the public routes under api/v1", State: StepDone, DurationSec: 21},
					{ID: "2", Title: "Add a sliding window limiter", State: StepDone, DurationSec: 48},
					{ID: "3", Title: "Fall back to in-memory counters", State: StepDone, DurationSec: 29, AddedByAgent: true},
					{ID: "4", Title: "Skip legacy v0 shim", State: StepSkipped},
					{ID: "5", Title: "Verify burst behavior", State: StepPaused},
					{
						ID: "6", Title: "Write tests for limits, bursts and window resets",
						State:  StepFailed,
						CanAct: true,
						Substeps: []Substep{
							{Kind: SubstepCreate, Text: "Created rate-limit.test.ts"},
							{Kind: SubstepRun, Text: "Ran 12 tests"},
						},
						Error: "2 of 12 tests failed: the window resets one second late",
					},
					{ID: "7", Title: "Document the limits in the API reference", State: StepPending},
				},
			})

			tt := ui.NewTester(func() {
				theme.With(p, func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
						Card(Options{
							Key:      "arc-plan",
							Snapshot: func() Snapshot { return *snapSig.Get() },
							Callbacks: Callbacks{
								OnPause:     func() { pausedCnt++ },
								OnResume:    func() { resumedCnt++ },
								OnRetryStep: func(id string) { retriedID = id },
								OnSkipStep:  func(id string) { skippedID = id },
							},
						})
					})
				})
			}, 560, 560)
			tt.Frame()
			tt.Frame()

			for _, want := range []string{
				"Plan", "7 steps", "Add rate limiting to the public API", "3 of 7",
				"21s", "48s", "29s", "Added by agent", "Skipped", "2 actions",
				"Failed", "2 of 12 tests failed: the window resets one second late",
				"Retry", "Skip", "Step 6 failed",
			} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] 缺少预期文案 %q，画面=%q", tc.name, want, tt.Texts())
				}
			}
			// 所有非 Draft 步骤（含失败步）子项默认收起，点击步骤后才平滑展开。
			if tt.HasText("Created rate-limit.test.ts") || tt.HasText("Ran 12 tests") {
				t.Fatalf("[%s] 失败步子项默认应保持收起，画面=%q", tc.name, tt.Texts())
			}
			failStepBtn, ok := tt.AccessByRole(ui.RoleButton, "Write tests for limits, bursts and window resets · 2 actions")
			if !ok {
				t.Fatalf("[%s] 未找到步骤 6 展开热区", tc.name)
			}
			tt.ClickAt(ui.Point{X: failStepBtn.Bounds.X + 40, Y: failStepBtn.Bounds.Y + failStepBtn.Bounds.H/2})
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("Created rate-limit.test.ts") || !tt.HasText("Ran 12 tests") {
				t.Fatalf("[%s] 点击步骤 6 后应展开子项明细，画面=%q", tc.name, tt.Texts())
			}

			if outDir := strings.TrimSpace(os.Getenv("PLUME_AGENTPLAN_VISUAL_DIR")); outDir != "" {
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					if f, err := os.Create(filepath.Join(outDir, "agentplan_"+tc.name+".png")); err == nil {
						_ = png.Encode(f, tt.Image())
						_ = f.Close()
					}
				}
			}

			// 点击内联 Retry 与 Skip 按钮，校验精确 stepID 回调。
			if err := tt.Click("Retry"); err != nil {
				t.Fatalf("[%s] 点击 Retry 失败: %v", tc.name, err)
			}
			if retriedID != "6" {
				t.Fatalf("[%s] Retry 应回传 stepID=6，实际=%q", tc.name, retriedID)
			}
			if err := tt.Click("Skip"); err != nil {
				t.Fatalf("[%s] 点击 Skip 失败: %v", tc.name, err)
			}
			if skippedID != "6" {
				t.Fatalf("[%s] Skip 应回传 stepID=6，实际=%q", tc.name, skippedID)
			}

			// 切换至运行态：Footer 应显示 Running step 5 + Pause 按钮，点击触发 OnPause。
			next := *snapSig.Peek()
			next.Steps = append([]Step(nil), next.Steps...)
			next.Status = StatusRunning
			next.Steps[4].State = StepActive
			next.Steps[4].CanAct = true
			next.Steps[5].State = StepPending
			next.Steps[5].Error = ""
			next.Steps[5].Substeps = nil
			snapSig.Set(&next)
			tt.Advance(40 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("Running step 5") {
				t.Fatalf("[%s] 运行态 Footer 应显示 Running step 5，画面=%q", tc.name, tt.Texts())
			}
			if err := tt.Click("Pause"); err != nil {
				t.Fatalf("[%s] 点击 Pause 失败: %v", tc.name, err)
			}
			if pausedCnt != 1 {
				t.Fatalf("[%s] 点击 Pause 应触发 OnPause，实际=%d", tc.name, pausedCnt)
			}

			// 切换至暂停态：Footer 显示 Paused at step 5 + Resume，点击触发 OnResume。
			paused := *snapSig.Peek()
			paused.Steps = append([]Step(nil), paused.Steps...)
			paused.Status = StatusPaused
			paused.Steps[4].State = StepPaused
			snapSig.Set(&paused)
			tt.Frame()
			if !tt.HasText("Paused at step 5") {
				t.Fatalf("[%s] 暂停态 Footer 应显示 Paused at step 5，画面=%q", tc.name, tt.Texts())
			}
			if err := tt.Click("Resume"); err != nil {
				t.Fatalf("[%s] 点击 Resume 失败: %v", tc.name, err)
			}
			if resumedCnt != 1 {
				t.Fatalf("[%s] 点击 Resume 应触发 OnResume，实际=%d", tc.name, resumedCnt)
			}

			// 全部完成态：Footer 显示 Completed · 总耗时。
			doneSnap := *snapSig.Peek()
			doneSnap.Steps = append([]Step(nil), doneSnap.Steps...)
			doneSnap.Status = StatusCompleted
			doneSnap.HasHeadAction = false
			doneSnap.TotalDoneSec = 275
			for i := range doneSnap.Steps {
				if doneSnap.Steps[i].State != StepSkipped {
					doneSnap.Steps[i].State = StepDone
				}
			}
			snapSig.Set(&doneSnap)
			tt.Frame()
			if !tt.HasText("Completed · 4m 35s") {
				t.Fatalf("[%s] 全完成态 Footer 应显示 Completed · 4m 35s，画面=%q", tc.name, tt.Texts())
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestAgentPlanZeroRebuildCheckDrawProgressSpringAndAgentGlow(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	openSig := ui.NewSignal(true)
	snapSig := ui.NewSignal(&Snapshot{
		Goal:   "Refactor plan card",
		Status: StatusRunning,
		Steps: []Step{
			{ID: "s1", Title: "Read specification", State: StepDone, DurationSec: 12},
			{ID: "s2", Title: "Implement progress bar", State: StepActive},
			{ID: "s3", Title: "Write headless tests", State: StepPending},
		},
	})

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12)).Children(func() {
				Card(Options{
					Key:      "live-plan",
					Open:     openSig,
					Snapshot: func() Snapshot { return *snapSig.Get() },
				})
			})
		})
	}, 520, 420)
	tt.Frame()
	tt.Frame()

	// 找到第 2 步文本位置，据此定位左列 16×16 图形采样盒。
	step2Txt, ok := tt.Find("Implement progress bar")
	if !ok {
		t.Fatalf("未找到步骤 2 标题，画面=%q", tt.Texts())
	}
	glyphRect := ui.Rect{X: step2Txt.X - 28, Y: step2Txt.Y, W: 20, H: 20}

	// 将步骤 2 标记为完成，同时推进步骤 3 为进行中：验证 220ms 对勾描边与 260ms 进度条连续过渡。
	sn2 := *snapSig.Peek()
	sn2.Steps = append([]Step(nil), sn2.Steps...)
	sn2.Steps[1].State = StepDone
	sn2.Steps[1].DurationSec = 18
	sn2.Steps[2].State = StepActive
	snapSig.Set(&sn2)
	tt.Frame()
	pxStart := sampleRegionHash(tt.Image(), glyphRect)
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	pxMid := sampleRegionHash(tt.Image(), glyphRect)
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	pxSettled := sampleRegionHash(tt.Image(), glyphRect)

	if avgDiff(pxStart, pxSettled) < 5 {
		t.Fatalf("步骤完成 220ms 描边前后图形像素应发生明显变化（diff=%.2f）", avgDiff(pxStart, pxSettled))
	}
	if avgDiff(pxMid, pxSettled) < 0.5 && avgDiff(pxStart, pxMid) < 0.5 {
		t.Fatalf("完成对勾 80ms 中段应处于渐进绘制过渡态")
	}
	if !openSig.Peek() {
		t.Fatalf("状态刷新不应重置展开态 openSig")
	}

	// 动态中途插入 AddedByAgent 步骤 4：验证立即出现微标、平滑滑入且 1.6s 强调底光在 1.8s 后自然消散。
	sn3 := *snapSig.Peek()
	sn3.Steps = append([]Step(nil), sn3.Steps...)
	sn3.Steps = append(sn3.Steps, Step{
		ID:           "s4",
		Title:        "Verify dark mode contrast",
		State:        StepPending,
		AddedByAgent: true,
	})
	snapSig.Set(&sn3)
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("Verify dark mode contrast") || !tt.HasText("Added by agent") {
		t.Fatalf("动态新增步骤应渲染标题与 Added by agent 微标，画面=%q", tt.Texts())
	}
	s4Rect, ok := tt.Find("Verify dark mode contrast")
	if !ok {
		t.Fatal("未找到动态新增步骤几何")
	}
	bgStrip := ui.Rect{X: s4Rect.X + s4Rect.W - 44, Y: s4Rect.Y + 2, W: 36, H: 14}
	pxGlowEarly := sampleRegionHash(tt.Image(), bgStrip)
	tt.Advance(1650 * time.Millisecond)
	tt.Frame()
	pxGlowDone := sampleRegionHash(tt.Image(), bgStrip)
	if avgDiff(pxGlowEarly, pxGlowDone) < 1.0 {
		t.Fatalf("Agent 中途新增步骤应在前 1.6s 呈现强调色底光并自然淡出（diff=%.2f）", avgDiff(pxGlowEarly, pxGlowDone))
	}
	assertCleanReactive(t, tt)
}

func TestAgentPlanResponsive420pxCollapseReduceMotionAndHooks(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	openSig := ui.NewSignal(true)
	reducedSig := ui.NewSignal(false)
	chevronHookCalls := 0
	statusHookCalls := 0
	brandHookCalls := 0

	longStep := "Implement a comprehensive responsive layout that truncates cleanly when narrower than 420px without wrapping awkwardly"
	snapSig := ui.NewSignal(&Snapshot{
		Goal:          "Verify responsive breakpoints",
		Status:        StatusRunning,
		HasHeadAction: true,
		Steps: []Step{
			{ID: "1", Title: longStep, State: StepPending},
			{ID: "2", Title: "Check hooks", State: StepActive, CanAct: true},
		},
	})

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
		})
		theme.Bind(res)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			Card(Options{
				Key:      "resp-plan",
				Open:     openSig,
				Snapshot: func() Snapshot { return *snapSig.Get() },
				Hooks: Hooks{
					BrandMark: func(size float32, active func() bool, hovered *ui.Signal[bool]) {
						brandHookCalls++
						defaultBrandMark(size, res)
					},
					Chevron: func(open *ui.Signal[bool], size float32, col func() s.Color) {
						chevronHookCalls++
						defaultDropdownChevron("resp-chev", open, size, col)
					},
					StatusText: func(key string, text func() string, fontSize float32, col func() s.Color) {
						statusHookCalls++
						ui.Text(text).Key(key).Style(s.FontSize(fontSize), s.TextColor(col), s.SingleLine(true))
					},
				},
			})
		})
	}, 320, 420)
	tt.Frame()
	tt.Frame()

	if brandHookCalls == 0 || chevronHookCalls == 0 || statusHookCalls == 0 {
		t.Fatalf("可插拔钩子应全部被调用：brand=%d chevron=%d status=%d", brandHookCalls, chevronHookCalls, statusHookCalls)
	}

	// 紧凑态（320px < 420px）：长步骤应单行省略不折行（高度 ≤ 28px）。
	compactRect, ok := tt.Find(longStep)
	if !ok {
		t.Fatalf("紧凑态未找到步骤文本，画面=%q", tt.Texts())
	}
	if compactRect.H > 28 {
		t.Fatalf("窄于 420px 紧凑态长标题应单行省略（H ≤ 28），实际=%+v", compactRect)
	}

	// 扩宽至 520px（≥ 420px 舒展态）：Header 左侧内边距从 12px 切换至 16px。
	titleNarrow, _ := tt.Find("Plan")
	tt.Resize(520, 420)
	tt.Frame()
	tt.Frame()
	titleWide, _ := tt.Find("Plan")
	if titleWide.X <= titleNarrow.X+2 {
		t.Fatalf("宽于 420px 舒展态应扩大横向内边距：narrowX=%.1f wideX=%.1f", titleNarrow.X, titleWide.X)
	}

	// 正常动效点击顶栏收起：55ms 途中仍在，320ms 后卸载；ReduceMotion=true 时单帧瞬切。
	headBtn, ok := tt.AccessByRole(ui.RoleButton, "Plan · 2 steps 0 of 2")
	if !ok {
		t.Fatalf("未找到顶栏折叠按钮，画面=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: headBtn.Bounds.X + 40, Y: headBtn.Bounds.Y + 14})
	tt.Advance(55 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("Check hooks") {
		t.Fatal("正常动效收起 55ms 途中列表不应瞬间卸载")
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tt.HasText("Check hooks") || tt.HasText("Running step 2") {
		t.Fatal("收起 355ms 后列表与 Footer 应一并收口卸载，仅保留紧凑顶栏、进度底线与计数")
	}
	if !tt.HasText("Plan") || !tt.HasText("0 of 2") {
		t.Fatalf("收起后顶栏标题与计数应保留，画面=%q", tt.Texts())
	}

	// ReduceMotion=true 单帧展开与单帧收起。
	reducedSig.Set(true)
	tt.Frame()
	tt.ClickAt(ui.Point{X: headBtn.Bounds.X + 40, Y: headBtn.Bounds.Y + 14})
	tt.Frame()
	if !tt.HasText("Check hooks") || !tt.HasText("Running step 2") {
		t.Fatal("ReduceMotion=true 展开应单帧到位并恢复列表与 Footer")
	}
	tt.ClickAt(ui.Point{X: headBtn.Bounds.X + 40, Y: headBtn.Bounds.Y + 14})
	tt.Frame()
	if tt.HasText("Check hooks") || tt.HasText("Running step 2") {
		t.Fatal("ReduceMotion=true 收起应单帧卸载列表与 Footer")
	}
	assertCleanReactive(t, tt)
}

func TestFormatDuration(t *testing.T) {
	cases := map[int]string{
		0:    "",
		-5:   "",
		21:   "21s",
		60:   "1m",
		72:   "1m 12s",
		275:  "4m 35s",
		3720: "1h 02m",
	}
	for sec, want := range cases {
		if got := FormatDuration(sec); got != want {
			t.Errorf("FormatDuration(%d) = %q, want %q", sec, got, want)
		}
	}
}
