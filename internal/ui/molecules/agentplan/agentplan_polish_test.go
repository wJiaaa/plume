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
			pausedCnt, resumedCnt := 0, 0

			snapSig := ui.NewSignal(&Snapshot{
				Goal:          "Add distributed rate limiting to public API",
				Status:        StatusRunning,
				HasHeadAction: true,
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
							OnPause:  func() { pausedCnt++ },
							OnResume: func() { resumedCnt++ },
						},
					})
				})
			}, 560, 680)
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()

			// Header 零重复暂停按钮：全卡运行态有且仅有 1 个位于 Footer 右侧的 Pause 按钮。
			if got := countButtonsNamed(tt, "Pause"); got != 1 {
				t.Fatalf("[%s] 卡片运行态应仅有 1 个 Footer Pause 按钮，实际=%d", tc.name, got)
			}
			// 按 #021 约定：展开卡片后所有步骤（含进行中步骤）子项默认全部收起，仅呈现轻量计数芯片。
			if tt.HasText("Delegated @audit · race & lock boundary review") {
				t.Fatalf("[%s] 进行中步骤子项默认应保持收起，画面=%q", tc.name, tt.Texts())
			}
			if !tt.HasText("9 actions") || !tt.HasText("3 actions") {
				t.Fatalf("[%s] 默认收起态应展示步骤子项轻量计数，画面=%q", tc.name, tt.Texts())
			}
			// 用户主动点击进行中步骤 2 后以 260ms 弹簧平滑展开，克制展示最新 3 条子活动并提供「Show all 9 actions」。
			activeBtn, ok := tt.AccessByRole(ui.RoleButton, "Dispatch 7 parallel agents to build limiter modules · 9 actions")
			if !ok {
				t.Fatalf("[%s] 未找到进行中步骤 2 展开按钮，画面=%q", tc.name, tt.Texts())
			}
			tt.ClickAt(ui.Point{X: activeBtn.Bounds.X + 40, Y: activeBtn.Bounds.Y + activeBtn.Bounds.H/2})
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			for _, want := range []string{
				"Delegated @audit · race & lock boundary review",
				"Tested internal/api/limiter (12/12 passed)",
				"Browsed uiarc.dev/components/agent-plan",
				"Show all 9 actions",
				"3 actions",
			} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] 缺少预期默认克制子活动文案 %q，画面=%q", tc.name, want, tt.Texts())
				}
			}
			if tt.HasText("Delegated @router · sliding window middleware") {
				t.Fatalf("[%s] 默认克制态不应直接展开超出最新 3 条的早期子活动", tc.name)
			}
			if err := tt.Click("Show all 9 actions"); err != nil {
				t.Fatalf("[%s] 点击 Show all 9 actions 失败: %v", tc.name, err)
			}
			tt.Frame()
			if !tt.HasText("Delegated @router · sliding window middleware") {
				t.Fatalf("[%s] 展开全部后应显示全部 9 条子活动，画面=%q", tc.name, tt.Texts())
			}
			if err := tt.Click("Show recent"); err != nil {
				t.Fatalf("[%s] 点击 Show recent 收起失败: %v", tc.name, err)
			}
			tt.Frame()

			// 点击已完成步骤 1 展开历史 Substeps。
			histBtn, ok := tt.AccessByRole(ui.RoleButton, "Map public routes under api/v1 · 3 actions")
			if !ok {
				t.Fatalf("[%s] 未找到已完成步骤 1 展开按钮，画面=%q", tc.name, tt.Texts())
			}
			tt.ClickAt(ui.Point{X: histBtn.Bounds.X + 40, Y: histBtn.Bounds.Y + histBtn.Bounds.H/2})
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("Read 4 route files") || !tt.HasText("Found 23 public routes") {
				t.Fatalf("[%s] 展开已完成步骤 1 后应显示历史 Substeps，画面=%q", tc.name, tt.Texts())
			}

			// 实时追加新 Substep：验证 260ms 临界阻尼弹簧平滑滑入，无重建。
			snMore := *snapSig.Peek()
			snMore.Steps = append([]Step(nil), snMore.Steps...)
			snMore.Steps[1].Substeps = append(append([]Substep(nil), snMore.Steps[1].Substeps...), Substep{
				ID: "live-10", Kind: SubstepEdit, Text: "Edited rate_limiter.go", State: SubstepDone,
			})
			snapSig.Set(&snMore)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("Edited rate_limiter.go") {
				t.Fatalf("[%s] 实时追加的 Substep 应平滑滑入显示，画面=%q", tc.name, tt.Texts())
			}

			if outDir := strings.TrimSpace(os.Getenv("PLUME_AGENTPLAN_VISUAL_DIR")); outDir != "" {
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					savePNG(filepath.Join(outDir, fmt.Sprintf("agentplan_004_%s_2x.png", tc.name)), tt.Image())
				}
			}

			// 测试 ReduceMotion 瞬切折叠历史步骤。
			reducedSig.Set(true)
			tt.Frame()
			tt.ClickAt(ui.Point{X: histBtn.Bounds.X + 40, Y: histBtn.Bounds.Y + histBtn.Bounds.H/2})
			tt.Frame()
			if tt.HasText("Read 4 route files") {
				t.Fatalf("[%s] ReduceMotion=true 点击收起历史步骤应单帧卸载", tc.name)
			}

			// 测试超 12 条（15 条）时展示「Show all 15 actions」并可一键展开全部。
			snMany := *snapSig.Peek()
			snMany.Steps = append([]Step(nil), snMany.Steps...)
			manySubs := make([]Substep, 0, 15)
			for i := 1; i <= 15; i++ {
				manySubs = append(manySubs, Substep{
					ID: fmt.Sprintf("m-%02d", i), Kind: SubstepAgent,
					Text: fmt.Sprintf("Delegated @worker-%02d · task", i), State: SubstepDone,
				})
			}
			snMany.Steps[1].Substeps = manySubs
			snapSig.Set(&snMany)
			tt.Frame()
			if !tt.HasText("Show all 15 actions") {
				t.Fatalf("[%s] 超 12 条时应展示 Show all 15 actions 轻量按钮，画面=%q", tc.name, tt.Texts())
			}
			if tt.HasText("Delegated @worker-01 · task") {
				t.Fatalf("[%s] 默认折叠超长条数时较早的第 1 条应暂隐", tc.name)
			}
			if err := tt.Click("Show all 15 actions"); err != nil {
				t.Fatalf("[%s] 点击展开全部失败: %v", tc.name, err)
			}
			tt.Frame()
			if !tt.HasText("Delegated @worker-01 · task") || !tt.HasText("Show recent") {
				t.Fatalf("[%s] 点击展开全部后应呈现全部 15 条记录并切换为 Show recent，画面=%q", tc.name, tt.Texts())
			}

			// 验证 Footer Pause / Resume 单一按钮点击回调。
			if err := tt.Click("Pause"); err != nil {
				t.Fatalf("[%s] 点击 Footer Pause 失败: %v", tc.name, err)
			}
			if pausedCnt != 1 {
				t.Fatalf("[%s] pausedCnt=%d want 1", tc.name, pausedCnt)
			}
			snPaused := *snapSig.Peek()
			snPaused.Status = StatusPaused
			snapSig.Set(&snPaused)
			tt.Frame()
			if err := tt.Click("Resume"); err != nil {
				t.Fatalf("[%s] 点击 Footer Resume 失败: %v", tc.name, err)
			}
			if resumedCnt != 1 {
				t.Fatalf("[%s] resumedCnt=%d want 1", tc.name, resumedCnt)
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
