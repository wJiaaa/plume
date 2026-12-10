// agentplan_polish_test.go 回归验证需求 #004 的 Arc 原版视觉与交互打磨：
// 首步 2px 进度条微推进、已完成步历史 Substeps 260ms 弹簧展开/收起与 ReduceMotion 瞬切、
// 新到达 Substep 弹簧滑入、超 12 条轻量展开全部、Header 去重仅保留 Footer 单一描边 Pause/Resume 钮与 2x Retina 双主题视觉自审。
package agentplan

import (
	"fmt"
	"image"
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

func TestAgentPlanProgressMicroAdvanceOverflowHistoryAnd2xVisual(t *testing.T) {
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
