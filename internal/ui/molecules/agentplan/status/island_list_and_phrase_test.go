// island_list_and_phrase_test.go 验证灵动胶囊超长短语裁剪隔离、运行中条目置顶排序与展开选中行无左侧蓝条。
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

func TestStatusIslandLongPhraseZeroCollisionWithElapsed(t *testing.T) {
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
				theme.Bind(theme.StaticReader(p))
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(20)).Children(func() {
					StatusIsland(Options{
						Key:      "island-021-" + tc.name,
						Open:     openSig,
						Paused:   !tc.shimmer,
						Snapshot: func() Snapshot { return snap },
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

func TestStatusIslandActiveAgentsPinnedTopWithRunningIndicator(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	openSig := ui.NewSignal(true)
	snap := Snapshot{
		State:    StateWorking,
		Headline: "2 个子智能体正在并行运行",
		Elapsed:  "42s",
		Items: []AgentItem{
			{ID: "done-1", Title: "已完结基线核查", State: StateDone, MascotState: mascot.StateDone, Elapsed: "12s"},
			{ID: "run-1", Title: "正在扫描接口边界", State: StateWorking, MascotState: mascot.StateWriting, Elapsed: "28s"},
			{ID: "done-2", Title: "已完结文档检查", State: StateDone, MascotState: mascot.StateDone, Elapsed: "9s"},
			{ID: "run-2", Title: "正在执行竞态校验", State: StateWorking, MascotState: mascot.StateThinking},
		},
	}

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(280, 16, 16, 16)).Children(func() {
			StatusIsland(Options{
				Key:      "active-pinned-status",
				Open:     openSig,
				Snapshot: func() Snapshot { return snap },
				Labels: func() Labels {
					return Labels{
						HeaderTitle:  "子智能体状态",
						RunningLabel: "运行中",
					}
				},
			})
		})
	}, 480, 420)
	defer tt.Close()
	tt.Frame()
	tt.Advance(220 * time.Millisecond)
	tt.Frame()

	// 1. 运行中条目（run-1、run-2）必须稳定排在已完结条目（done-1、done-2）上方。
	rRun1, ok1 := tt.Find("正在扫描接口边界")
	rRun2, ok2 := tt.Find("正在执行竞态校验")
	rDone1, ok3 := tt.Find("已完结基线核查")
	rDone2, ok4 := tt.Find("已完结文档检查")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatalf("子智能体列表缺少条目：ok=%v/%v/%v/%v texts=%q", ok1, ok2, ok3, ok4, tt.Texts())
	}
	if !(rRun1.Y < rRun2.Y && rRun2.Y < rDone1.Y && rDone1.Y < rDone2.Y) {
		t.Fatalf("运行中子智能体未稳定置顶于已完成条目上方：run1Y=%.1f run2Y=%.1f done1Y=%.1f done2Y=%.1f",
			rRun1.Y, rRun2.Y, rDone1.Y, rDone2.Y)
	}

	// 2. 运行中行右侧呈现紧凑耗时（28s）或运行标识（运行中），已完成行不冗长重复展示 12s/9s 抢焦点。
	if !tt.HasText("28s") || !tt.HasText("运行中") {
		t.Fatalf("运行中子智能体右侧应展示耗时或运行标识：texts=%q", tt.Texts())
	}
	if tt.HasText("12s") || tt.HasText("9s") {
		t.Fatalf("已完结行应仅以弱态对勾区分，不应冗余展示已完结耗时抢运行中项焦点：texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestStatusIslandSelectedRowHasNoBlueLeftSelbar(t *testing.T) {
	snap := Snapshot{
		State:    StateDone,
		Headline: "2 个子智能体已完成",
		Elapsed:  "04s",
		Items: []AgentItem{
			{
				ID:          "t-sel-1",
				Title:       "审查左侧选中样式",
				Role:        "explore",
				Variant:     "circle",
				Avatar:      display.Avatar{Shape: "circle", Color: "blue"},
				MascotState: mascot.StateDone,
				State:       StateDone,
				Elapsed:     "04s",
				Selected:    true,
			},
			{
				ID:          "t-sel-2",
				Title:       "核验列表对齐",
				Role:        "verify",
				Variant:     "squircle",
				Avatar:      display.Avatar{Shape: "squircle", Color: "violet"},
				MascotState: mascot.StateDone,
				State:       StateDone,
				Elapsed:     "03s",
				Selected:    false,
			},
		},
	}

	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.RGB(37, 99, 235), 0.5)
		p.Reduced = true
		openSig := ui.NewSignal(true)
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
				StatusIsland(Options{
					Key:      "subagents-status-island-selbar",
					Open:     openSig,
					Snapshot: func() Snapshot { return snap },
				})
			})
		}, 620, 400)
		tt.SetScale(2)
		tt.Frame()
		tt.Frame()

		// 核验选中行左边缘无 p.Accent 蓝色激活竖条像素（极简列表行仅呈现纯任务名，无 selbar）。
		rowBtn, ok := tt.AccessByRole(ui.RoleButton, "审查左侧选中样式")
		if !ok {
			t.Fatalf("[dark=%v] 未找到展开态选中子智能体行，texts=%q", dark, tt.Texts())
		}
		img := tt.Image()
		b := img.Bounds()
		// 扫描选中行左侧 [-8, +4) 逻辑像素（2x 下 [-16, +8) 设备像素）区域，确保无高饱和蓝色竖条（B-R > 60）。
		blueCols := 0
		x0 := max(b.Min.X, int((rowBtn.Bounds.X-8)*2))
		x1 := min(b.Max.X, int((rowBtn.Bounds.X+4)*2))
		y0 := max(b.Min.Y, int((rowBtn.Bounds.Y+6)*2))
		y1 := min(b.Max.Y, int((rowBtn.Bounds.Y+rowBtn.Bounds.H-6)*2))
		for x := x0; x < x1; x++ {
			blueInCol := 0
			for y := y0; y < y1; y++ {
				off := img.PixOffset(x, y)
				r, g, bl := int(img.Pix[off]), int(img.Pix[off+1]), int(img.Pix[off+2])
				if bl-r > 60 && bl > g+20 {
					blueInCol++
				}
			}
			if blueInCol >= 12 {
				blueCols++
			}
		}
		if blueCols > 0 {
			t.Fatalf("[dark=%v] 选中行左侧检测到 %d 列蓝色激活竖条像素，必须彻底移除 selbar", dark, blueCols)
		}
		assertCleanReactive(t, tt)
		tt.Close()
	}
}

func TestAgentItemEqualSatisfiesForStoreFastPath(t *testing.T) {
	var _ interface{ Equal(AgentItem) bool } = AgentItem{}

	base := AgentItem{
		ID:           "a1",
		Title:        "分析代码",
		Role:         "explore",
		Variant:      "pebble",
		Avatar:       display.Avatar{Shape: "pebble", Color: "blue"},
		MascotState:  mascot.StateWriting,
		State:        StateWorking,
		Activity:     "读取文件",
		ActivityKind: ActivityRead,
		StatusBadge:  "wait",
		Elapsed:      "12s",
		CallsText:    "3 calls",
		CanStop:      true,
		Stopping:     false,
		Selected:     true,
		NeedsInput:   false,
	}
	if !base.Equal(base) {
		t.Fatal("相同 AgentItem 应判定等值")
	}
	diffCases := []struct {
		name   string
		mutate func(*AgentItem)
	}{
		{"ID", func(it *AgentItem) { it.ID = "a2" }},
		{"Title", func(it *AgentItem) { it.Title = "其他任务" }},
		{"Role", func(it *AgentItem) { it.Role = "audit" }},
		{"Variant", func(it *AgentItem) { it.Variant = "ghost" }},
		{"Avatar", func(it *AgentItem) { it.Avatar.Color = "teal" }},
		{"MascotState", func(it *AgentItem) { it.MascotState = mascot.StateThinking }},
		{"State", func(it *AgentItem) { it.State = StateDone }},
		{"Activity", func(it *AgentItem) { it.Activity = "运行单测" }},
		{"ActivityKind", func(it *AgentItem) { it.ActivityKind = ActivityRun }},
		{"StatusBadge", func(it *AgentItem) { it.StatusBadge = "done" }},
		{"Elapsed", func(it *AgentItem) { it.Elapsed = "13s" }},
		{"CallsText", func(it *AgentItem) { it.CallsText = "4 calls" }},
		{"CanStop", func(it *AgentItem) { it.CanStop = false }},
		{"Stopping", func(it *AgentItem) { it.Stopping = true }},
		{"Selected", func(it *AgentItem) { it.Selected = false }},
		{"NeedsInput", func(it *AgentItem) { it.NeedsInput = true }},
	}
	for _, tc := range diffCases {
		mut := base
		tc.mutate(&mut)
		if base.Equal(mut) {
			t.Fatalf("字段 %s 变更后 AgentItem.Equal 必须返回 false", tc.name)
		}
	}

	// 验证在 ui.ForStore 中仅变更单项时，未变更行不重跑 Select。
	other := base
	other.ID = "a2"
	other.Title = "运行校验"
	st := ui.NewStore([]AgentItem{base, other})
	selectRuns := 0
	tt := ui.NewTester(func() {
		ui.ForStore(st, func(it AgentItem) string { return it.ID }, func(item *ui.Store[AgentItem]) {
			title := item.Select(func(it *AgentItem) string {
				selectRuns++
				return it.Title
			})
			ui.Text(title)
		})
	}, 240, 120)
	defer tt.Close()
	tt.Frame()
	if selectRuns != 2 {
		t.Fatalf("首帧 2 行应各执行 1 次 Select，got=%d", selectRuns)
	}

	selectRuns = 0
	st.Update(func(l *[]AgentItem) { (*l)[0].Title = "分析完成" })
	tt.Frame()
	if selectRuns != 1 || !tt.HasText("分析完成") {
		t.Fatalf("仅更新第 0 项时只应重跑 1 次 Select，got=%d", selectRuns)
	}

	selectRuns = 0
	st.Update(func(l *[]AgentItem) { (*l)[1] = other })
	tt.Frame()
	if selectRuns != 0 {
		t.Fatalf("写入等值副本时不应触发任何 Select，got=%d", selectRuns)
	}
	assertCleanReactive(t, tt)
}
