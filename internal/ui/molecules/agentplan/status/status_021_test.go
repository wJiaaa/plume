// status_021_test.go 回归验证 Issue #021 模块 C（P1 第 6a 项）：
// 灵动胶囊超长中英文活动短语（含运行态扫光路径）在任意宽/窄容器下严格裁剪在短语容器内，
// 尾端纯 GPU 柔和渐隐收口，与右侧 29s / 1m 05s 耗时文本之间恒留清晰隔离留白，0 像素重叠撞字重影。
package status

import (
	"fmt"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/theme"
)

func TestIssue021StatusIslandLongPhraseZeroCollisionWithElapsed(t *testing.T) {
	cases := []struct {
		name     string
		dark     bool
		canvasW  int
		maxW     float32
		headline string
		activity string
		elapsed  string
		shimmer  bool
	}{
		{
			name: "light_long_cjk_29s", dark: false, canvasW: 560, maxW: 480,
			headline: "7 个子智能体运行中",
			activity: "正在并发核验 internal/app/chat/transcript 与子智能体状态表并定位高内存分配热点",
			elapsed:  "29s", shimmer: true,
		},
		{
			name: "dark_long_cjk_1m05s", dark: true, canvasW: 560, maxW: 480,
			headline: "7 个子智能体运行中",
			activity: "正在并发核验 internal/app/chat/transcript 与子智能体状态表并定位高内存分配热点",
			elapsed:  "1m 05s", shimmer: true,
		},
		{
			name: "light_narrow_long_en_05s", dark: false, canvasW: 420, maxW: 340,
			headline: "4 running",
			activity: "Running exhaustive end-to-end race and 2x Retina pixel collision checks across packages",
			elapsed:  "05s", shimmer: true,
		},
		{
			name: "dark_narrow_long_cjk_05s", dark: true, canvasW: 420, maxW: 340,
			headline: "3 个子智能体运行中",
			activity: "读取并分析超长中文活动短语确认尾端渐隐绝不越界撞进耗时数字区域",
			elapsed:  "05s", shimmer: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			p.RCard = 14
			openSig := ui.NewSignal(false)
			snap := Snapshot{
				State:    StateWorking,
				Headline: tc.headline,
				Activity: tc.activity,
				Elapsed:  tc.elapsed,
				MaxWidth: tc.maxW,
				Items: []AgentItem{
					{ID: "a1", Title: "子任务 1", Role: "explore", Variant: "pebble", Avatar: display.Avatar{Shape: "pebble", Color: "blue"}, MascotState: mascot.StateWriting, State: StateWorking},
					{ID: "a2", Title: "子任务 2", Role: "audit", Variant: "ghost", Avatar: display.Avatar{Shape: "ghost", Color: "violet"}, MascotState: mascot.StateThinking, State: StateWorking},
					{ID: "a3", Title: "子任务 3", Role: "verify", Variant: "pixel", Avatar: display.Avatar{Shape: "pixel", Color: "teal"}, MascotState: mascot.StateListening, State: StateWorking},
				},
			}

			tt := ui.NewTester(func() {
				theme.With(p, func() {
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(20)).Children(func() {
						StatusIsland(Options{
							Key:      "island-021-" + tc.name,
							Open:     openSig,
							Paused:   !tc.shimmer,
							Snapshot: func() Snapshot { return snap },
						})
					})
				})
			}, float32(tc.canvasW), 120)
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			if tc.shimmer {
				// 额外推进运行态 shimmer 扫光帧，确保扫光路径同样被严格裁剪不越界。
				tt.Advance(240 * time.Millisecond)
				tt.Frame()
			}

			if outDir := strings.TrimSpace(os.Getenv("PLUME_021_VISUAL_DIR")); outDir != "" {
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					saveVisualPNGToPath(t, filepath.Join(outDir, fmt.Sprintf("status_021_%s_2x.png", tc.name)), tt.Image())
				}
			}

			phraseStr := composePillPhrase(tc.headline, tc.activity)
			trigNode, ok := tt.AccessByRole(ui.RoleButton, phraseStr)
			if !ok {
				t.Fatalf("[%s] 未找到胶囊触发器节点，nodes=%+v", tc.name, tt.AccessAll())
			}
			elapsedRect, ok := tt.Find(tc.elapsed)
			if !ok {
				t.Fatalf("[%s] 未找到右侧耗时文本 %q，texts=%q", tc.name, tc.elapsed, tt.Texts())
			}

			// 1. 几何硬断言：胶囊宽严格受限于 MaxWidth，且短语槽位右缘与 elapsed 左缘保持清晰硬间距。
			//    Row Gap=7 + elapsed MarginLeft=islandElapsedGapExtra(3) => 隔离空白带宽度 = 10 DIP。
			phraseLeft := trigNode.Bounds.X + 10 + liveRingSize + 7 + pillMascotClusterWidth(snap.Items) + 7
			phraseRight := elapsedRect.X - 7 - islandElapsedGapExtra
			if phraseRight <= phraseLeft+40 {
				t.Fatalf("[%s] 活动短语可视宽度过窄：left=%.1f right=%.1f", tc.name, phraseLeft, phraseRight)
			}
			if trigNode.Bounds.W > tc.maxW {
				t.Fatalf("[%s] 胶囊宽度超过 MaxWidth：got=%.1f max=%.1f", tc.name, trigNode.Bounds.W, tc.maxW)
			}

			// 2. 2x 像素级硬断言：在短语裁剪右缘（phraseRight+1）与 elapsed 左缘（elapsedRect.X-1）之间的
			//    8 DIP（16 物理像素）隔离空白带内，0 个溢出文字像素！
			img := tt.Image()
			bgRGBA := color.RGBA{R: p.Float.R, G: p.Float.G, B: p.Float.B, A: p.Float.A}
			gutX0 := int(math.Ceil(float64((phraseRight + 1.0) * 2)))
			gutX1 := int(math.Floor(float64((elapsedRect.X - 1.0) * 2)))
			gutY0 := int(math.Floor(float64((trigNode.Bounds.Y + 4) * 2)))
			gutY1 := int(math.Ceil(float64((trigNode.Bounds.Y + trigNode.Bounds.H - 4) * 2)))
			if gutX1 <= gutX0+8 {
				t.Fatalf("[%s] 隔离空白带过窄：[%d..%d]", tc.name, gutX0, gutX1)
			}
			leaked := 0
			maxDiff := 0
			for y := gutY0; y < gutY1; y++ {
				for x := gutX0; x < gutX1; x++ {
					if d := statusColorDiffL1(img.RGBAAt(x, y), bgRGBA); d > 12 {
						leaked++
						if d > maxDiff {
							maxDiff = d
						}
					}
				}
			}
			t.Logf("[%s] phrase=[%.1f..%.1f] gutter2x=[%d..%d] elapsed=[%.1f..%.1f] leaked=%d",
				tc.name, phraseLeft, phraseRight, gutX0, gutX1, elapsedRect.X, elapsedRect.X+elapsedRect.W, leaked)
			if leaked > 0 {
				t.Fatalf("[%s] 隔离空白带 x=[%d..%d] 检出 %d 个溢出文字像素（maxDiff=%d），活动短语穿透右界撞向 elapsed！",
					tc.name, gutX0, gutX1, leaked, maxDiff)
			}

			// 3. 确认右侧耗时数字本身清晰渲染（非空白、未被挤压消失）。
			elX0 := int(math.Floor(float64(elapsedRect.X * 2)))
			elX1 := int(math.Ceil(float64((elapsedRect.X + elapsedRect.W) * 2)))
			_, _, _, elPixels := scanStatusVerticalBounds2x(img, elX0, gutY0, elX1, gutY1, p.Float, 18)
			if elPixels < 20 {
				t.Fatalf("[%s] 右侧耗时数字 %q 像素过少（疑被挤压裁切）：pixels=%d", tc.name, tc.elapsed, elPixels)
			}

			assertCleanReactive(t, tt)
		})
	}
}
