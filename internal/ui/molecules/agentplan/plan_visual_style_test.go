// plan_visual_style_test.go 验证 Agent Plan 卡片极简双主题视觉、无蓝框/无行尾常显箭头与浮动卡片回调。
package agentplan

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func countButtonsNamed(tt *ui.Tester, name string) int {
	n := 0
	for _, nd := range tt.AccessAll() {
		if nd.Role == ui.RoleButton && nd.Name == name {
			n++
		}
	}
	return n
}

func TestFloatingPlanCardMinimalLayoutAndCallbacks(t *testing.T) {
	// 双主题无头真渲染 + 2x 视觉截图导出 + 全链路交互验收（#008 已移除头下黑粗进度条）。
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			reducedSig := ui.NewSignal(false)

			snapSig := ui.NewSignal(&Snapshot{
				Goal:   "Add distributed rate limiting to public API",
				Status: StatusRunning,
				Steps: []Step{
					{
						ID: "1", Title: "Map public routes under api/v1", State: StepDone, DurationSec: 21,
						Substeps: []Substep{
							{ID: "h1", Kind: SubstepRead, Text: "Read 4 route files", State: SubstepDone, Meta: "2s"},
							{ID: "h2", Kind: SubstepSearch, Text: "Searched for router.get and router.post", State: SubstepDone},
							{ID: "h3", Kind: SubstepSearch, Text: "Found 23 public routes", State: SubstepDone},
						},
					},
					{
						ID: "2", Title: "Dispatch 7 parallel agents to build limiter modules", State: StepActive, CanAct: true,
						Substeps: []Substep{
							{ID: "a1", Kind: SubstepAgent, Text: "Delegated @router · sliding window middleware", State: SubstepDone, Meta: "5s"},
							{ID: "a2", Kind: SubstepAgent, Text: "Delegated @storage · Redis token bucket store", State: SubstepDone, Meta: "4s"},
							{ID: "a3", Kind: SubstepAgent, Text: "Delegated @metrics · Prometheus rate counters", State: SubstepRunning},
							{ID: "a4", Kind: SubstepAgent, Text: "Delegated @config · per-tenant quota schema", State: SubstepRunning},
							{ID: "a5", Kind: SubstepAgent, Text: "Delegated @docs · OpenAPI 429 response specs", State: SubstepRunning},
							{ID: "a6", Kind: SubstepAgent, Text: "Delegated @bench · burst load benchmark suite", State: SubstepDone, Meta: "3s"},
							{ID: "a7", Kind: SubstepAgent, Text: "Delegated @audit · race & lock boundary review", State: SubstepRunning},
							{ID: "t1", Kind: SubstepTest, Text: "Tested internal/api/limiter (12/12 passed)", State: SubstepDone, Meta: "2s"},
							{ID: "w1", Kind: SubstepWeb, Text: "Browsed uiarc.dev/components/agent-plan", State: SubstepDone},
						},
					},
					{ID: "3", Title: "Run end-to-end verification and ship", State: StepPending},
				},
			})

			selectedLog := []string(nil)
			detailClicks := 0
			tt := ui.NewTester(func() {
				res := theme.NewResolver(func() theme.Target {
					return theme.Target{Dark: tc.dark, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
				})
				theme.Bind(res)
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(20)).Children(func() {
					Card(Options{
						Key:      "arc-polish-" + tc.name,
						Floating: true,
						Snapshot: func() Snapshot { return *snapSig.Get() },
						Callbacks: Callbacks{
							OnSelectStep: func(id string) {
								selectedLog = append(selectedLog, id)
								next := *snapSig.Peek()
								next.SelectedStepID = id
								snapSig.Set(&next)
							},
							OnOpenDetail: func() { detailClicks++ },
						},
					})
				})
			}, 560, 680)
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()

			// #010-C / #013 Q2：无折叠直呈 3 步，运行态零 Pause 按钮、零行内子步骤抽屉与计数芯片。
			if got := countButtonsNamed(tt, "Pause"); got != 0 {
				t.Fatalf("[%s] 卡片运行态不应再渲染任何 Pause 按钮，实际=%d", tc.name, got)
			}
			for _, want := range []string{
				"Plan", "1 of 3", "Details",
				"Map public routes under api/v1",
				"Dispatch 7 parallel agents to build limiter modules",
				"Run end-to-end verification and ship",
			} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] 极简无折叠计划卡缺少预期内容 %q，画面=%q", tc.name, want, tt.Texts())
				}
			}
			for _, banned := range []string{
				"9 actions", "3 actions", "Show all 9 actions",
				"Delegated @audit · race & lock boundary review",
				"Read 4 route files",
			} {
				if tt.HasText(banned) {
					t.Fatalf("[%s] 按 #013 Q2 卡片内不应再渲染行内子步骤抽屉或计数芯片 %q，画面=%q", tc.name, banned, tt.Texts())
				}
			}

			// 点击步骤 2 与步骤 1 精准触发 OnSelectStep，点击顶栏 Details 触发 OnOpenDetail。
			activeBtn, ok := tt.AccessByRole(ui.RoleButton, "Dispatch 7 parallel agents to build limiter modules")
			if !ok {
				t.Fatalf("[%s] 未找到进行中步骤 2 点击热区，画面=%q", tc.name, tt.Texts())
			}
			tt.ClickAt(ui.Point{X: activeBtn.Bounds.X + 40, Y: activeBtn.Bounds.Y + activeBtn.Bounds.H/2})
			tt.Frame()
			histBtn, ok := tt.AccessByRole(ui.RoleButton, "Map public routes under api/v1")
			if !ok {
				t.Fatalf("[%s] 未找到已完成步骤 1 点击热区，画面=%q", tc.name, tt.Texts())
			}
			tt.ClickAt(ui.Point{X: histBtn.Bounds.X + 40, Y: histBtn.Bounds.Y + histBtn.Bounds.H/2})
			tt.Frame()
			if err := tt.Click("Details"); err != nil {
				t.Fatalf("[%s] 点击顶栏 Details 失败: %v", tc.name, err)
			}
			tt.Frame()
			if len(selectedLog) < 2 || selectedLog[0] != "2" || selectedLog[1] != "1" || detailClicks != 1 {
				t.Fatalf("[%s] 点击步骤/Details 回调异常：selected=%v detailClicks=%d", tc.name, selectedLog, detailClicks)
			}

			if outDir := strings.TrimSpace(os.Getenv("PLUME_AGENTPLAN_VISUAL_DIR")); outDir != "" {
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					savePNG(filepath.Join(outDir, fmt.Sprintf("agentplan_004_%s_2x.png", tc.name)), tt.Image())
				}
			}

			// 校验 ReduceMotion=true 响应与暂停态零执行底栏。
			reducedSig.Set(true)
			snPaused := *snapSig.Peek()
			snPaused.Status = StatusPaused
			snapSig.Set(&snPaused)
			tt.Frame()
			if got := countButtonsNamed(tt, "Resume"); got != 0 {
				t.Fatalf("[%s] 暂停态不应渲染 Resume 按钮，实际=%d", tc.name, got)
			}
			assertCleanReactive(t, tt)
		})
	}
}

func savePNG(path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_ = png.Encode(f, img)
}

func hasAccentBlueTint(px color.RGBA, bg color.RGBA, accent s.Color) bool {
	// 强蓝色偏移判定：蓝色通道相对红色通道显著高于底色，且与底色存在明显色差（典型 Accent 蓝框/蓝底特征）。
	bgBR := int(bg.B) - int(bg.R)
	pxBR := int(px.B) - int(px.R)
	return (pxBR-bgBR) > 18 && colorDiffL1(px, bg) > 18 && int(accent.B) > int(accent.R)+40
}

func TestPlanMinimalRowNoBlueBoxNoTrailingChevronAndFlatList(t *testing.T) {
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
			snapSig := ui.NewSignal(&Snapshot{
				Goal:           "Minimal plan card aesthetics",
				Status:         StatusRunning,
				SelectedStepID: "s2",
				Steps: []Step{
					{
						ID: "s1", Title: "Audit core module boundaries", State: StepDone, DurationSec: 18, HasDetail: true,
						Substeps: []Substep{
							{ID: "d1", Kind: SubstepRead, Text: "Read plan_step_row.go", State: SubstepDone, Meta: "2s"},
							{ID: "d2", Kind: SubstepSearch, Text: "Verified zero legacy blue boxes", State: SubstepDone},
						},
					},
					{
						ID: "s2", Title: "Implement minimal row styling and default collapse", State: StepActive, CanAct: true, HasDetail: true,
						Substeps: []Substep{
							{ID: "a1", Kind: SubstepEdit, Text: "Removed blue accent border box in plan_step_row.go", State: SubstepDone, Meta: "4s"},
							{ID: "a2", Kind: SubstepEdit, Text: "Collapsed active step substeps by default", State: SubstepDone, Meta: "3s"},
							{ID: "a3", Kind: SubstepTest, Text: "Running 2x Retina pixel audits", State: SubstepRunning},
						},
					},
					{
						ID: "s3", Title: "Verify paused step substeps stay collapsed", State: StepPaused, HasDetail: true,
						Substeps: []Substep{
							{ID: "p1", Kind: SubstepRun, Text: "Paused background check", State: SubstepDone},
						},
					},
					{
						ID: "s4", Title: "Handle failed step substeps cleanly", State: StepFailed, HasDetail: true,
						Error: "Transient timeout on sandbox runner",
						Substeps: []Substep{
							{ID: "f1", Kind: SubstepRun, Text: "Ran failing command attempt", State: SubstepFailed},
						},
					},
					{ID: "s5", Title: "Ship verified changes", State: StepPending, HasDetail: true},
				},
			})

			selectedEvents := 0
			reducedSig := ui.NewSignal(false)
			tt := ui.NewTester(func() {
				res := theme.NewResolver(func() theme.Target {
					return theme.Target{Dark: tc.dark, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
				})
				theme.Bind(res)
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(20)).Children(func() {
					Card(Options{
						Key:      "minimal-row-" + tc.name,
						Open:     openSig,
						Snapshot: func() Snapshot { return *snapSig.Get() },
						Callbacks: Callbacks{
							OnSelectStep: func(id string) {
								selectedEvents++
								cur := *snapSig.Peek()
								cur.SelectedStepID = id
								snapSig.Set(&cur)
							},
						},
					})
				})
			}, 560, 620)
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(280 * time.Millisecond)
			tt.Frame()

			// 1. 极简无折叠校验：卡片内彻底不再渲染行内子步骤明细与计数芯片。
			for _, hidden := range []string{
				"Read plan_step_row.go",
				"Removed blue accent border box in plan_step_row.go",
				"Running 2x Retina pixel audits",
				"Paused background check",
				"Ran failing command attempt",
				"2 actions", "3 actions", "1 actions",
			} {
				if tt.HasText(hidden) {
					t.Fatalf("[%s] 极简无折叠卡片不应渲染行内子步骤或计数芯片 %q，texts=%q", tc.name, hidden, tt.Texts())
				}
			}

			// 2. 点击进行中步骤 s2 触发 OnSelectStep（用于打开右侧计划面板），且行外围零刺眼蓝色边框/蓝底盒。
			step2Btn, ok := tt.AccessByRole(ui.RoleButton, "Implement minimal row styling and default collapse")
			if !ok {
				t.Fatalf("[%s] 未找到进行中步骤 s2 按钮，texts=%q", tc.name, tt.Texts())
			}
			tt.ClickAt(ui.Point{X: step2Btn.Bounds.X + 48, Y: step2Btn.Bounds.Y + step2Btn.Bounds.H/2})
			tt.Frame()
			if selectedEvents < 1 {
				t.Fatalf("[%s] 点击步骤行应触发 OnSelectStep 右侧联动回调，got=%d", tc.name, selectedEvents)
			}
			img := tt.Image()
			cardBg := cardSurfaceColor(p, false)
			bgRGBA := asRGBA(cardBg)
			b := step2Btn.Bounds
			bluePixels := 0
			topY := int((b.Y - 1) * 2)
			for x := int(b.X * 2); x < int((b.X+b.W)*2); x++ {
				if hasAccentBlueTint(img.RGBAAt(x, topY), bgRGBA, p.Accent) {
					bluePixels++
				}
			}
			if bluePixels > 0 {
				t.Fatalf("[%s] 选中步骤外围检出 %d 处刺眼蓝色边框/蓝底盒像素（必须为 0）", tc.name, bluePixels)
			}

			// 3. 非悬停未选中步骤 s5 行尾透明隐藏引导箭头，且 Header 下方无 2px 黑粗进度条。
			s5Title, ok := tt.Find("Ship verified changes")
			if !ok {
				t.Fatalf("[%s] 未找到步骤 s5 标题", tc.name)
			}
			trailX0 := int((b.X + b.W - 22) * 2)
			trailX1 := int((b.X + b.W - 4) * 2)
			trailY0 := int(s5Title.Y * 2)
			trailY1 := int((s5Title.Y + s5Title.H) * 2)
			_, _, _, trailCount := scanVerticalBounds2x(img, trailX0, trailY0, trailX1, trailY1, cardBg, 18)
			if trailCount > 0 {
				t.Fatalf("[%s] 非悬停未选中步骤 s5 行尾应保持隐形（悬停才柔和淡入），实际检出 %d 像素", tc.name, trailCount)
			}
			assertCleanReactive(t, tt)
		})
	}
}
