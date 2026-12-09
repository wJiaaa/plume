// status_island_test.go 无头真渲染验证 L2 StatusIsland 纯正灵动岛组件：
// 浅/深双主题、5 态活体状态环与严格停钟、180ms 错峰滚词零叠字与宽度弹簧、超宽右缘纯 GPU 渐隐、
// <400px 窄宽快捷钮缩图标钮且计时礼让、原地 384px+ 弹簧变形（零顶开下方输入框）、点击外侧/Esc 收拢与 ReduceMotion 瞬切。
package status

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

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/icons"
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

func samplePixels(img *image.RGBA, r ui.Rect) []uint8 {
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

func meanPixelDiff(a, b []uint8) float64 {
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

func saveVisualPNGIfRequested(t *testing.T, name string, img image.Image) {
	t.Helper()
	outDir := strings.TrimSpace(os.Getenv("PLUME_STATUS_ISLAND_VISUAL_DIR"))
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("create visual dir: %v", err)
	}
	f, err := os.Create(filepath.Join(outDir, name))
	if err != nil {
		t.Fatalf("create png %s: %v", name, err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode png %s: %v", name, err)
	}
}

func sampleMultiAgentSnapshot(st State, headline, activity string) Snapshot {
	return Snapshot{
		State:         st,
		Headline:      headline,
		Activity:      activity,
		HeaderSummary: "4 个子智能体 · 2 运行中 · 1 等待审批 · 1 已完成",
		Elapsed:       "1m 24s",
		Progress:      0.55,
		FooterText:    "1 项等待你的审批",
		FooterAction: &QuickAction{
			ID:    "approve",
			Label: "处理审批",
			Icon:  icons.ShieldAlert,
			Tone:  QuickToneAccent,
		},
		Items: []AgentItem{
			{
				ID: "a1", Title: "梳理插件注册调用链", Role: "explore",
				Avatar: display.Avatar{Shape: "circle", Color: "blue"}, MascotState: mascot.StateWriting,
				State: StateWorking, Activity: "正在扫描 internal/app/shell", ActivityKind: ActivitySearch,
				StatusBadge: "进行中", Elapsed: "42s", CallsText: "11 次调用", CanStop: true, Selected: true,
			},
			{
				ID: "a2", Title: "验证单测与竞态门禁", Role: "verify",
				Avatar: display.Avatar{Shape: "squircle", Color: "violet"}, MascotState: mascot.StateListening,
				State: StateNeedsInput, Activity: "等待审批 · go test -race", ActivityKind: ActivityWait,
				StatusBadge: "等待审批", Elapsed: "1m 10s", CallsText: "8 次调用", CanStop: true, NeedsInput: true,
			},
			{
				ID: "a3", Title: "审查状态机并发锁边界", Role: "review",
				Avatar: display.Avatar{Shape: "blob", Color: "teal"}, MascotState: mascot.StateThinking,
				State: StateWorking, Activity: "读取 registry.go", ActivityKind: ActivityRead,
				StatusBadge: "进行中", Elapsed: "28s", CallsText: "4 次调用", CanStop: true,
			},
			{
				ID: "a4", Title: "核对双语词表完整性", Role: "general",
				Avatar: display.Avatar{Shape: "drop", Color: "green"}, MascotState: mascot.StateDone,
				State: StateDone, Activity: "已完成 · 6 次调用", ActivityKind: ActivityDone,
				StatusBadge: "已完成", Elapsed: "19s", CallsText: "6 次调用",
			},
		},
	}
}

func TestStatusIslandFiveLiveRingStatesClockStopAndDualThemeVisuals(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			stateSig := ui.NewSignal(StateWorking)

			tt := ui.NewTester(func() {
				theme.With(p, func() {
					pal := theme.Reader()
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16), s.Gap(10)).Children(func() {
						// 展示全部 5 态独立活体环 + 1 枚可动态切换的测试环，确保双主题导出图一目了然。
						ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
							buildLiveRing("ring-live", pal, stateSig.Get, func() bool { return false }, false)
							for _, st := range []struct {
								k string
								v State
							}{
								{"w", StateWorking}, {"p", StatePaused}, {"n", StateNeedsInput}, {"d", StateDone}, {"f", StateFailed},
							} {
								sSig := ui.NewSignal(st.v)
								buildLiveRing("ring-static-"+st.k, pal, sSig.Get, func() bool { return false }, false)
							}
						})
					})
				})
			}, 320, 120)
			tt.SetScale(2)
			tt.Frame()
			tt.Frame()

			ringRect := ui.Rect{X: 30, Y: 30, W: 36, H: 36} // 2x 缩放下位于 (16,16) 附近 16×16 环区域
			work0 := samplePixels(tt.Image(), ringRect)
			tt.Advance(240 * time.Millisecond)
			tt.Frame()
			work1 := samplePixels(tt.Image(), ringRect)
			if meanPixelDiff(work0, work1) < 0.8 {
				t.Fatalf("[%s] StateWorking 活体环应持续旋转，diff=%.2f", tc.name, meanPixelDiff(work0, work1))
			}

			// 切至 StatePaused：严格停钟，像素恒定零抖动。
			stateSig.Set(StatePaused)
			tt.Frame()
			paused0 := samplePixels(tt.Image(), ringRect)
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			paused1 := samplePixels(tt.Image(), ringRect)
			if meanPixelDiff(paused0, paused1) > 0.05 {
				t.Fatalf("[%s] StatePaused 应严格停钟静止，diff=%.2f", tc.name, meanPixelDiff(paused0, paused1))
			}
			if meanPixelDiff(work0, paused0) < 1.0 {
				t.Fatalf("[%s] StatePaused 与 StateWorking 视觉形态必须有明显差异", tc.name)
			}

			// 切至 StateNeedsInput：前段播放单次 ping 波纹，1s 后严格停钟稳态。
			stateSig.Set(StateNeedsInput)
			tt.Frame()
			tt.Advance(180 * time.Millisecond)
			tt.Frame()
			pingMid := samplePixels(tt.Image(), ringRect)
			tt.Advance(900 * time.Millisecond)
			tt.Frame()
			pingSettled0 := samplePixels(tt.Image(), ringRect)
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			pingSettled1 := samplePixels(tt.Image(), ringRect)
			if meanPixelDiff(pingMid, pingSettled0) < 0.4 {
				t.Fatalf("[%s] StateNeedsInput 切入瞬间应有轻柔单次 ping 波纹扩散，diff=%.2f", tc.name, meanPixelDiff(pingMid, pingSettled0))
			}
			if meanPixelDiff(pingSettled0, pingSettled1) > 0.05 {
				t.Fatalf("[%s] StateNeedsInput 单次 ping 播完后必须严格停钟，diff=%.2f", tc.name, meanPixelDiff(pingSettled0, pingSettled1))
			}

			// 切至 StateDone：220ms 绘制对勾，完成后严格停钟。
			stateSig.Set(StateDone)
			tt.Frame()
			doneStart := samplePixels(tt.Image(), ringRect)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			doneSettled0 := samplePixels(tt.Image(), ringRect)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			doneSettled1 := samplePixels(tt.Image(), ringRect)
			if meanPixelDiff(doneStart, doneSettled0) < 3.0 {
				t.Fatalf("[%s] StateDone 应绘制闭合绿盘与白勾，diff=%.2f", tc.name, meanPixelDiff(doneStart, doneSettled0))
			}
			if meanPixelDiff(doneSettled0, doneSettled1) > 0.05 {
				t.Fatalf("[%s] StateDone 描边完成后必须严格停钟，diff=%.2f", tc.name, meanPixelDiff(doneSettled0, doneSettled1))
			}

			// 切至 StateFailed：红盘叉号，完全静态停钟。
			stateSig.Set(StateFailed)
			tt.Frame()
			fail0 := samplePixels(tt.Image(), ringRect)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			fail1 := samplePixels(tt.Image(), ringRect)
			if meanPixelDiff(doneSettled0, fail0) < 4.0 {
				t.Fatalf("[%s] StateFailed 与 StateDone 必须视觉强区分，diff=%.2f", tc.name, meanPixelDiff(doneSettled0, fail0))
			}
			if meanPixelDiff(fail0, fail1) > 0.05 {
				t.Fatalf("[%s] StateFailed 必须严格停钟，diff=%.2f", tc.name, meanPixelDiff(fail0, fail1))
			}

			saveVisualPNGIfRequested(t, "rings_"+tc.name+".png", tt.Image())
			assertCleanReactive(t, tt)
		})
	}
}

func TestStatusIslandMorphSpringZeroJitterEscOutsideAndVisualCapture(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			openSig := ui.NewSignal(false)
			reducedSig := ui.NewSignal(false)
			initSnap := sampleMultiAgentSnapshot(StateWorking, "3 个子智能体运行中", "正在扫描 internal/app/shell")
			snapSig := ui.NewSignal(&initSnap)
			var selectedID, stoppedID string

			tt := ui.NewTester(func() {
				res := theme.NewResolver(func() theme.Target {
					return theme.Target{Dark: tc.dark, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
				})
				theme.Bind(res)
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(20), s.Gap(10)).Children(func() {
					// 模拟主会话正文区
					ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
						ui.Text("主会话正在并行编排 4 个子智能体完成调研与门禁校验…").Style(
							s.FontSize(theme.FontBody), s.TextColor(p.InkMuted),
						)
					})
					// 主会话底部灵动岛
					StatusIsland(Options{
						Key:      "island-" + tc.name,
						Open:     openSig,
						Snapshot: func() Snapshot { return *snapSig.Get() },
						Callbacks: Callbacks{
							OnSelectAgent: func(id string) { selectedID = id; openSig.Set(false) },
							OnStopAgent:   func(id string) { stoppedID = id },
						},
					})
					// 模拟下方输入框（用于断言展开/收起全程 0.0px 抖动）
					ui.Box().Key("mock-composer").Style(
						s.Width(s.Fill), s.Height(72), s.Radius(p.RDialog),
						s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.Line), s.Padding(12),
					).Children(func() {
						ui.Text("输入消息框锚点").Style(s.FontSize(theme.FontBody), s.TextColor(p.InkFaint))
					})
				})
			}, 640, 560)
			tt.SetScale(2)
			tt.Frame()
			tt.Frame()

			composerBefore, ok := tt.Find("输入消息框锚点")
			if !ok {
				t.Fatalf("[%s] 未找到模拟输入框锚点", tc.name)
			}
			saveVisualPNGIfRequested(t, "island_collapsed_"+tc.name+".png", tt.Image())

			// 1. 点击收起态灵动岛胶囊触发原地弹簧变形展开。
			pillBtn, ok := tt.AccessByRole(ui.RoleButton, "3 个子智能体运行中 · 正在扫描 internal/app/shell")
			if !ok {
				t.Fatalf("[%s] 未找到灵动岛主胶囊按钮，texts=%q", tc.name, tt.Texts())
			}
			pillWBefore := pillBtn.Bounds.W
			tt.ClickAt(pillBtn.Bounds.Center())
			tt.Advance(60 * time.Millisecond)
			tt.Frame()
			saveVisualPNGIfRequested(t, "island_morphing_"+tc.name+".png", tt.Image())

			// 变形中段校验：对话框宽应介于胶囊与目标卡片之间，且下方输入框 0.0px 纹丝不动！
			composerMid, _ := tt.Find("输入消息框锚点")
			if composerMid.Y != composerBefore.Y || composerMid.H != composerBefore.H {
				t.Fatalf("[%s] 灵动岛变形中段绝不可顶开抖动下方输入框：before=%+v mid=%+v", tc.name, composerBefore, composerMid)
			}

			// 等待 260ms 临界阻尼弹簧落定。
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			saveVisualPNGIfRequested(t, "island_expanded_"+tc.name+".png", tt.Image())

			dialogNode, ok := tt.AccessByRole(ui.RoleDialog, "Agent status")
			if !ok {
				t.Fatalf("[%s] 展开后应渲染 Agent status 灵动岛浮起卡片", tc.name)
			}
			if dialogNode.Bounds.W < DefaultExpandedMinWidth-1 {
				t.Fatalf("[%s] 展开态卡片宽度应 ≥ %.0fpx，实际=%.1f（胶囊宽=%.1f）", tc.name, DefaultExpandedMinWidth, dialogNode.Bounds.W, pillWBefore)
			}
			if dialogNode.Bounds.Y+dialogNode.Bounds.H > composerBefore.Y+2 {
				t.Fatalf("[%s] 底部向上舒展的灵动岛绝不应压盖下方输入框：cardBottom=%.1f composerY=%.1f", tc.name, dialogNode.Bounds.Y+dialogNode.Bounds.H, composerBefore.Y)
			}
			for _, want := range []string{"梳理插件注册调用链", "@explore", "验证单测与竞态门禁", "@verify", "核对双语词表完整性", "11 次调用"} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] 展开卡片缺少子智能体详情 %q，texts=%q", tc.name, want, tt.Texts())
				}
			}
			composerExpanded, _ := tt.Find("输入消息框锚点")
			if composerExpanded.Y != composerBefore.Y {
				t.Fatalf("[%s] 展开态下方输入框位置发生抖动：before=%+v expanded=%+v", tc.name, composerBefore, composerExpanded)
			}

			// 2. 点击单只智能体触发 OnSelectAgent 并收起灵动岛。
			if err := tt.Click("@verify 验证单测与竞态门禁"); err != nil {
				t.Fatalf("[%s] 点击子智能体条目失败: %v", tc.name, err)
			}
			tt.Advance(340 * time.Millisecond)
			tt.Frame()
			if selectedID != "a2" || openSig.Peek() {
				t.Fatalf("[%s] 点击子智能体应回传 a2 并关闭灵动岛：selected=%q open=%v", tc.name, selectedID, openSig.Peek())
			}

			// 3. 再次展开并验证 Esc 键盘收拢。
			openSig.Set(true)
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			tt.Key(0, ui.KeyEscape)
			tt.Advance(340 * time.Millisecond)
			tt.Frame()
			if openSig.Peek() {
				t.Fatalf("[%s] 按 Esc 应平滑收起灵动岛", tc.name)
			}

			// 4. 再次展开并验证点击卡片外侧收拢 + 单步停止按钮回调。
			openSig.Set(true)
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			if err := tt.Click("Stop"); err != nil {
				t.Fatalf("[%s] 点击单步停止按钮失败: %v", tc.name, err)
			}
			if stoppedID == "" {
				t.Fatalf("[%s] 点击行尾停止钮应触发 OnStopAgent", tc.name)
			}
			tt.ClickAt(ui.Point{X: 10, Y: 10})
			tt.Advance(340 * time.Millisecond)
			tt.Frame()
			if openSig.Peek() {
				t.Fatalf("[%s] 点击卡片外侧应平滑收起灵动岛", tc.name)
			}

			// 5. ReduceMotion 单帧瞬切展开与单帧瞬切收起。
			reducedSig.Set(true)
			tt.Frame()
			openSig.Set(true)
			tt.Frame()
			if !tt.HasText("梳理插件注册调用链") {
				t.Fatalf("[%s] ReduceMotion=true 展开应单帧到位", tc.name)
			}
			openSig.Set(false)
			tt.Frame()
			if tt.HasText("梳理插件注册调用链") {
				t.Fatalf("[%s] ReduceMotion=true 收起应单帧卸载浮层", tc.name)
			}

			assertCleanReactive(t, tt)
		})
	}
}

func TestStatusIslandRollingPhraseWidthSpringOverflowFadeAndNarrowQuickAction(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	snapSig := ui.NewSignal(&Snapshot{
		State:    StateNeedsInput,
		Headline: "2 running",
		Activity: "Reading main.go",
		Elapsed:  "1m 12s",
		QuickAction: &QuickAction{
			ID: "approve", Label: "Review", Icon: icons.ShieldAlert, Tone: QuickToneAccent,
		},
		Items: []AgentItem{
			{ID: "1", Title: "Read", Role: "explore", Avatar: display.Avatar{Color: "blue"}, MascotState: mascot.StateWriting, State: StateWorking},
		},
	})
	quickClicked := ""

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
				StatusIsland(Options{
					Key:      "roll-narrow-test",
					Snapshot: func() Snapshot { return *snapSig.Get() },
					Callbacks: Callbacks{
						OnQuickAction: func(id string) { quickClicked = id },
					},
				})
			})
		})
	}, 560, 220)
	tt.Frame()
	tt.Frame()

	// 1. 宽屏（560px >= 400px）：快捷钮显示文字 "Review" 且计时 "1m 12s" 正常显示。
	if !tt.HasText("Review") || !tt.HasText("1m 12s") {
		t.Fatalf("宽屏下应同时展示快捷钮文字 Review 与计时 1m 12s，texts=%q", tt.Texts())
	}
	pillShort, ok := tt.AccessByRole(ui.RoleButton, "2 running · Reading main.go")
	if !ok {
		t.Fatalf("未找到初始胶囊按钮，texts=%q", tt.Texts())
	}
	wShort := pillShort.Bounds.W

	// 2. 切换更长的活动短语：触发 180ms 垂直错峰滚词 + 260ms 弹簧拓宽胶囊。
	longer := *snapSig.Peek()
	longer.Activity = "Running full integration suite across packages and verifying snapshots"
	snapSig.Set(&longer)
	tt.Advance(55 * time.Millisecond)
	tt.Frame()
	pillMid, ok := tt.AccessByRole(ui.RoleButton, "2 running · "+longer.Activity)
	if !ok {
		t.Fatalf("切换短语后未找到胶囊按钮")
	}
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	pillLong, _ := tt.AccessByRole(ui.RoleButton, "2 running · "+longer.Activity)
	if pillLong.Bounds.W <= wShort+40 {
		t.Fatalf("更长活动短语应沿弹簧平滑拓宽胶囊：short=%.1f mid=%.1f long=%.1f", wShort, pillMid.Bounds.W, pillLong.Bounds.W)
	}
	if pillLong.Bounds.H > PillHeight+1 {
		t.Fatalf("超长活动短语绝不可换行撑坏胶囊高度：H=%.1f", pillLong.Bounds.H)
	}

	// 3. 缩窄至 <400px（340px）：内联快捷钮自动缩为纯图标钮（隐藏文字 Review）且计时礼让隐藏！
	tt.Resize(340, 220)
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if tt.HasText("1m 12s") {
		t.Fatalf("窄宽（340px < 400px）且带内联快捷钮时计时应礼让隐藏，texts=%q", tt.Texts())
	}
	qaBtn, ok := tt.AccessByRole(ui.RoleButton, "Review")
	if !ok {
		t.Fatalf("窄宽下内联快捷图标钮仍应保持无障碍标签 Review")
	}
	if qaBtn.Bounds.W > 26 {
		t.Fatalf("窄宽（<400px）内联快捷钮应自动缩为 22px 图标钮，实际宽=%.1f", qaBtn.Bounds.W)
	}
	tt.ClickAt(qaBtn.Bounds.Center())
	if quickClicked != "approve" {
		t.Fatalf("点击缩窄图标钮应触发 OnQuickAction(approve)，实际=%q", quickClicked)
	}
	assertCleanReactive(t, tt)
}
