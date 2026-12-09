// agentplan_021_test.go 回归验证 Issue #021 模块 A（P0 第 3 项）：
//  1. 彻底删除步骤行与子项外围刺眼的蓝色大边框与淡蓝底矩形盒，回归 Arc 原版极简纯底无框行；
//  2. 彻底移除 Exec 态行尾多余 `>` 箭头；
//  3. 严格遵守所有非 Draft 步骤（含 StepActive/StepPaused/StepFailed/StepDone/StepSkipped）子项默认全部收起，
//     仅在用户主动点击步骤行时以 260ms 临界阻尼弹簧平滑展开、再次点击平滑收起；
//  4. 支持导出浅/深双主题 2x Retina PNG 供人工逐像素审查。
package agentplan

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func hasAccentBlueTint(px color.RGBA, bg color.RGBA, accent s.Color) bool {
	// 强蓝色偏移判定：蓝色通道相对红色通道显著高于底色，且与底色存在明显色差（典型 Accent 蓝框/蓝底特征）。
	bgBR := int(bg.B) - int(bg.R)
	pxBR := int(px.B) - int(px.R)
	return (pxBR-bgBR) > 18 && colorDiffL1(px, bg) > 18 && int(accent.B) > int(accent.R)+40
}

func TestIssue021ArcMinimalNoBlueBoxNoTrailingChevronAndDefaultCollapsedSubsteps(t *testing.T) {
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
				Goal:           "Regression check for Arc Agent Plan minimal aesthetics",
				Status:         StatusRunning,
				HasHeadAction:  true,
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
						Key:      "arc-021-" + tc.name,
						Open:     openSig,
						Snapshot: func() Snapshot { return *snapSig.Get() },
						Callbacks: Callbacks{
							OnSelectStep: func(id string) {
								selectedEvents++
								cur := *snapSig.Peek()
								cur.SelectedStepID = id
								snapSig.Set(&cur)
							},
							OnPause: func() {},
						},
					})
				})
			}, 560, 620)
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(280 * time.Millisecond)
			tt.Frame()

			// 1. 铁律校验：所有非 Draft 步骤（含进行中 s2、暂停 s3、失败 s4、已完成 s1）的子项默认全部收起！
			for _, hidden := range []string{
				"Read plan_step_row.go",
				"Removed blue accent border box in plan_step_row.go",
				"Running 2x Retina pixel audits",
				"Paused background check",
				"Ran failing command attempt",
			} {
				if tt.HasText(hidden) {
					t.Fatalf("[%s] 非 Draft 步骤子项默认必须收起，不应直接显示 %q，texts=%q", tc.name, hidden, tt.Texts())
				}
			}
			for _, badge := range []string{"2 actions", "3 actions", "1 actions"} {
				if !tt.HasText(badge) {
					t.Fatalf("[%s] 默认收起态应在步骤行右侧显示轻量计数提示 %q，texts=%q", tc.name, badge, tt.Texts())
				}
			}

			if outDir := strings.TrimSpace(os.Getenv("PLUME_021_VISUAL_DIR")); outDir != "" {
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					savePNG(filepath.Join(outDir, fmt.Sprintf("agentplan_021_collapsed_%s_2x.png", tc.name)), tt.Image())
				}
			}

			// 2. 点击选中且进行中的步骤 s2：260ms 临界阻尼弹簧平滑展开子项。
			step2Btn, ok := tt.AccessByRole(ui.RoleButton, "Implement minimal row styling and default collapse · 3 actions")
			if !ok {
				t.Fatalf("[%s] 未找到进行中步骤 s2 按钮，texts=%q", tc.name, tt.Texts())
			}
			tt.ClickAt(ui.Point{X: step2Btn.Bounds.X + 48, Y: step2Btn.Bounds.Y + step2Btn.Bounds.H/2})
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if !tt.HasText("Removed blue accent border box in plan_step_row.go") || !tt.HasText("Running 2x Retina pixel audits") {
				t.Fatalf("[%s] 点击进行中步骤 s2 后应平滑展开子项明细，texts=%q", tc.name, tt.Texts())
			}

			if outDir := strings.TrimSpace(os.Getenv("PLUME_021_VISUAL_DIR")); outDir != "" {
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					savePNG(filepath.Join(outDir, fmt.Sprintf("agentplan_021_expanded_%s_2x.png", tc.name)), tt.Image())
				}
			}

			// 3. 2x 逐像素硬断言：选中且展开的步骤 s2 外围左/右/底边及子项区域周围 0 蓝色边框、0 淡蓝底大盒子！
			img := tt.Image()
			bgRGBA := asRGBA(p.Float)
			b := step2Btn.Bounds
			subRect, ok := tt.Find("Removed blue accent border box in plan_step_row.go")
			if !ok {
				t.Fatalf("[%s] 未找到展开子项文本几何", tc.name)
			}
			// 检查标题行顶边、左缘以及子项左侧留白区（旧版蓝框与淡蓝底必在此处出现高饱和蓝色偏移）。
			bluePixels := 0
			// 扫描选中行顶边 2px（旧版蓝边框所在行）
			topY := int((b.Y - 1) * 2)
			for x := int(b.X * 2); x < int((b.X+b.W)*2); x++ {
				if hasAccentBlueTint(img.RGBAAt(x, topY), bgRGBA, p.Accent) {
					bluePixels++
				}
			}
			// 扫描展开子项区域左外缘（x = b.X + 4 DIP 处，旧版淡蓝大盒垂直包住子项的左侧空白带）
			subLeftX := int((b.X + 4) * 2)
			for y := int(subRect.Y * 2); y < int((subRect.Y+subRect.H+24)*2); y++ {
				if hasAccentBlueTint(img.RGBAAt(subLeftX, y), bgRGBA, p.Accent) {
					bluePixels++
				}
			}
			if bluePixels > 0 {
				t.Fatalf("[%s] 选中步骤与展开子项外围检出 %d 处刺眼蓝色边框/蓝底盒像素（必须为 0）", tc.name, bluePixels)
			}

			// 4. 校验无多余行尾 `>` 箭头与 0 卡片内部横分隔线/黑粗进度条。
			s5Title, ok := tt.Find("Ship verified changes")
			if !ok {
				t.Fatalf("[%s] 未找到步骤 s5 标题", tc.name)
			}
			trailX0 := int((b.X + b.W - 22) * 2)
			trailX1 := int((b.X + b.W - 4) * 2)
			trailY0 := int(s5Title.Y * 2)
			trailY1 := int((s5Title.Y + s5Title.H) * 2)
			_, _, _, trailCount := scanVerticalBounds2x(img, trailX0, trailY0, trailX1, trailY1, p.Float, 18)
			if trailCount > 0 {
				t.Fatalf("[%s] 无子项步骤 s5 行尾不应存在多余 > 箭头图标，实际检出 %d 像素", tc.name, trailCount)
			}
			// 校验 Header 下方至首行之间不存在 2px 黑粗进度条或贯穿整卡的横分隔线。
			headBtn, ok := tt.AccessByRole(ui.RoleButton, "Plan · 5 steps 1 of 5")
			if !ok {
				t.Fatalf("[%s] 未找到卡片头按钮", tc.name)
			}
			inkRGBA := asRGBA(p.Ink)
			for y := int((headBtn.Bounds.Y + headBtn.Bounds.H - 1) * 2); y <= int((headBtn.Bounds.Y+headBtn.Bounds.H+4)*2); y++ {
				darkRun := 0
				for x := int((headBtn.Bounds.X + 20) * 2); x < int((headBtn.Bounds.X+headBtn.Bounds.W-20)*2); x++ {
					if colorDiffL1(img.RGBAAt(x, y), inkRGBA) < 60 {
						darkRun++
					}
				}
				if darkRun > 16 {
					t.Fatalf("[%s] Header 下方 y=%d 检出疑似黑粗进度条残留（darkRun=%d）", tc.name, y, darkRun)
				}
			}

			// 5. 再次点击步骤 s2 应平滑收起子项明细。
			tt.ClickAt(ui.Point{X: step2Btn.Bounds.X + 48, Y: step2Btn.Bounds.Y + step2Btn.Bounds.H/2})
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			if tt.HasText("Removed blue accent border box in plan_step_row.go") {
				t.Fatalf("[%s] 再次点击步骤 s2 应平滑收起子项明细，texts=%q", tc.name, tt.Texts())
			}
			if selectedEvents < 2 {
				t.Fatalf("[%s] 点击步骤行应仍保持 OnSelectStep 右侧联动回调，got=%d", tc.name, selectedEvents)
			}
			assertCleanReactive(t, tt)
		})
	}
}
