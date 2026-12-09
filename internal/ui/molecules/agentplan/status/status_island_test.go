// status_island_test.go 无头真渲染验证 L2 StatusIsland 文档流原地单容器弹簧舒展组件（#016 根治回归）：
// 覆盖 5 态活体状态环与严格停钟、共享 Header 0.0px 位移与零文案硬切、高频刷新 0 瞬移、
// 展开/收起逐帧检测 0 惨白空壳、6 行整行不硬裁、中途折返、Esc/点击外侧收起、无圆币脏圈小精灵与双主题 2x PNG 核验。
package status

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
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

// nonBgPixelRatio 统计指定区域（设备像素坐标）中与背景色 bg 差异超过阈值的有效内容像素比例，用于逐帧检测「惨白空壳」。
func nonBgPixelRatio(img *image.RGBA, r ui.Rect, bg s.Color, tol int) float64 {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(r.X))))
	y0 := max(b.Min.Y, int(math.Floor(float64(r.Y))))
	x1 := min(b.Max.X, int(math.Ceil(float64(r.X+r.W))))
	y1 := min(b.Max.Y, int(math.Ceil(float64(r.Y+r.H))))
	total, nonBg := 0, 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			px := img.RGBAAt(x, y)
			dr := int(px.R) - int(bg.R)
			dg := int(px.G) - int(bg.G)
			db := int(px.B) - int(bg.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr+dg+db > tol {
				nonBg++
			}
			total++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(nonBg) / float64(total)
}

func saveVisualPNGIfRequested(t *testing.T, name string, img image.Image) {
	t.Helper()
	outDir := os.Getenv("PLUME_STATUS_ISLAND_VISUAL_DIR")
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
				ID: "a1", Title: "梳理插件注册调用链", Role: "explore", Variant: "circle",
				Avatar: display.Avatar{Shape: "circle", Color: "blue"}, MascotState: mascot.StateWriting,
				State: StateWorking, Activity: "正在扫描 internal/app/shell", ActivityKind: ActivitySearch,
				StatusBadge: "进行中", Elapsed: "42s", CallsText: "11 次调用", CanStop: true, Selected: true,
			},
			{
				ID: "a2", Title: "验证单测与竞态门禁", Role: "verify", Variant: "squircle",
				Avatar: display.Avatar{Shape: "squircle", Color: "violet"}, MascotState: mascot.StateListening,
				State: StateNeedsInput, Activity: "等待审批 · go test -race", ActivityKind: ActivityWait,
				StatusBadge: "等待审批", Elapsed: "1m 10s", CallsText: "8 次调用", CanStop: true, NeedsInput: true,
			},
			{
				ID: "a3", Title: "审查状态机并发锁边界", Role: "review", Variant: "blob",
				Avatar: display.Avatar{Shape: "blob", Color: "teal"}, MascotState: mascot.StateThinking,
				State: StateWorking, Activity: "读取 registry.go", ActivityKind: ActivityRead,
				StatusBadge: "进行中", Elapsed: "28s", CallsText: "4 次调用", CanStop: true,
			},
			{
				ID: "a4", Title: "核对双语词表完整性", Role: "general", Variant: "drop",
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

			ringRect := ui.Rect{X: 30, Y: 30, W: 36, H: 36}
			work0 := samplePixels(tt.Image(), ringRect)
			tt.Advance(240 * time.Millisecond)
			tt.Frame()
			work1 := samplePixels(tt.Image(), ringRect)
			if meanPixelDiff(work0, work1) < 0.8 {
				t.Fatalf("[%s] StateWorking 活体环应持续旋转，diff=%.2f", tc.name, meanPixelDiff(work0, work1))
			}

			stateSig.Set(StatePaused)
			tt.Frame()
			paused0 := samplePixels(tt.Image(), ringRect)
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			paused1 := samplePixels(tt.Image(), ringRect)
			if meanPixelDiff(paused0, paused1) > 0.05 {
				t.Fatalf("[%s] StatePaused 应严格停钟静止，diff=%.2f", tc.name, meanPixelDiff(paused0, paused1))
			}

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

			stateSig.Set(StateFailed)
			tt.Frame()
			fail0 := samplePixels(tt.Image(), ringRect)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			fail1 := samplePixels(tt.Image(), ringRect)
			if meanPixelDiff(doneSettled0, fail0) < 4.0 || meanPixelDiff(fail0, fail1) > 0.05 {
				t.Fatalf("[%s] StateFailed 视觉强区分与严格停钟校验失败", tc.name)
			}

			saveVisualPNGIfRequested(t, "rings_"+tc.name+".png", tt.Image())
			assertCleanReactive(t, tt)
		})
	}
}

func TestStatusIslandInlineMorphZeroTeleportZeroBlankShellAndVisualCapture(t *testing.T) {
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
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(24, 24, 24, 24), s.Gap(10)).Children(func() {
					ui.Text("主会话流式输出上下文尾部 · Wrestling with it...").Style(
						s.FontSize(theme.FontBody), s.TextColor(p.InkMuted),
					)
					StatusIsland(Options{
						Key:      "island-" + tc.name,
						Open:     openSig,
						Snapshot: func() Snapshot { return *snapSig.Get() },
						Callbacks: Callbacks{
							OnSelectAgent: func(id string) { selectedID = id; openSig.Set(false) },
							OnStopAgent:   func(id string) { stoppedID = id },
						},
					})
				})
			}, 640, 520)
			scale := float32(1)
			if os.Getenv("PLUME_STATUS_ISLAND_VISUAL_DIR") != "" {
				scale = 2
				tt.SetScale(2)
			}
			tt.Frame()
			tt.Frame()

			wantPhrase := "3 个子智能体运行中 · 正在扫描 internal/app/shell"
			headerCollapsed, ok := tt.AccessByRole(ui.RoleButton, wantPhrase)
			if !ok {
				t.Fatalf("[%s] 未找到共享 Header 触发按钮，texts=%q", tc.name, tt.Texts())
			}
			cardCollapsed, ok := tt.AccessByRole(ui.RoleRegion, "Agent status")
			if !ok {
				t.Fatalf("[%s] 未找到单一容器 RoleRegion(Agent status)", tc.name)
			}
			if _, hasLegacyDialog := tt.AccessByRole(ui.RoleDialog, "Agent status"); hasLegacyDialog {
				t.Fatalf("[%s] 新架构严禁使用 ui.Overlay RoleDialog 弹出层", tc.name)
			}
			saveVisualPNGIfRequested(t, "island_collapsed_"+tc.name+".png", tt.Image())

			// 1. 点击共享 Header 触发文档流原地单容器弹簧舒展：逐帧验证 Header 0.0px 位移、零文案硬切、零惨白空壳。
			tt.ClickAt(headerCollapsed.Bounds.Center())
			for step := 1; step <= 8; step++ {
				tt.Advance(25 * time.Millisecond)
				tt.Frame()
				hdrNow, ok := tt.AccessByRole(ui.RoleButton, wantPhrase)
				if !ok {
					t.Fatalf("[%s] 展开第 %d 帧共享 Header 文案发生硬切丢失", tc.name, step)
				}
				if math.Abs(float64(hdrNow.Bounds.X-headerCollapsed.Bounds.X)) > 0.01 ||
					math.Abs(float64(hdrNow.Bounds.Y-headerCollapsed.Bounds.Y)) > 0.01 {
					t.Fatalf("[%s] 展开第 %d 帧共享 Header 坐标漂移！before=%+v now=%+v", tc.name, step, headerCollapsed.Bounds, hdrNow.Bounds)
				}
				cardNow, _ := tt.AccessByRole(ui.RoleRegion, "Agent status")
				if step == 3 {
					saveVisualPNGIfRequested(t, "island_expanding_mid_"+tc.name+".png", tt.Image())
				}
				// 展开高度超出 Header + 48px 时检测内容区有效非底色像素占比，杜绝 67ms 惨白空壳。
				bodyH := cardNow.Bounds.H - PillHeight
				if bodyH >= 48 {
					bodyRect2x := ui.Rect{
						X: (cardNow.Bounds.X + 8) * scale,
						Y: (cardNow.Bounds.Y + PillHeight + 4) * scale,
						W: (cardNow.Bounds.W - 16) * scale,
						H: (bodyH - 8) * scale,
					}
					ratio := nonBgPixelRatio(tt.Image(), bodyRect2x, p.Float, 14)
					if ratio < 0.025 {
						t.Fatalf("[%s] 展开第 %d 帧（bodyH=%.1f）检测到惨白空壳！非底色内容像素仅 %.4f", tc.name, step, bodyH, ratio)
					}
				}
			}
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			saveVisualPNGIfRequested(t, "island_expanded_"+tc.name+".png", tt.Image())

			cardExpanded, _ := tt.AccessByRole(ui.RoleRegion, "Agent status")
			if cardExpanded.Bounds.W < DefaultExpandedMinWidth-1 {
				t.Fatalf("[%s] 展开态卡片宽度应 ≥ %.0fpx，实际=%.1f", tc.name, DefaultExpandedMinWidth, cardExpanded.Bounds.W)
			}
			if cardExpanded.Bounds.X != cardCollapsed.Bounds.X || cardExpanded.Bounds.Y != cardCollapsed.Bounds.Y {
				t.Fatalf("[%s] 单一容器左上角坐标必须 0.0px 漂移：before=%+v after=%+v", tc.name, cardCollapsed.Bounds, cardExpanded.Bounds)
			}
			for _, want := range []string{"4 个子智能体 · 2 运行中 · 1 等待审批 · 1 已完成", "梳理插件注册调用链", "@explore", "验证单测与竞态门禁", "@verify", "核对双语词表完整性", "11 次调用"} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] 展开卡片缺少子智能体详情 %q，texts=%q", tc.name, want, tt.Texts())
				}
			}

			// 2. 展开态连续 25 次高频刷新子智能体工具与调用计数：坐标漂移严格 0.0px，绝不瞬移 (12,12)/(24,24)。
			for i := 1; i <= 25; i++ {
				next := *snapSig.Peek()
				next.Items = append([]AgentItem(nil), next.Items...)
				next.Items[1].Activity = fmt.Sprintf("write / 第 %d 次写入", i)
				next.Items[1].CallsText = fmt.Sprintf("%d 次调用", 8+i)
				next.Elapsed = fmt.Sprintf("1m %02ds", 24+i)
				snapSig.Set(&next)
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
				curCard, ok := tt.AccessByRole(ui.RoleRegion, "Agent status")
				if !ok {
					t.Fatalf("[%s] 第 %d 次刷新后容器丢失", tc.name, i)
				}
				if math.Abs(float64(curCard.Bounds.X-cardExpanded.Bounds.X)) > 0.01 ||
					math.Abs(float64(curCard.Bounds.Y-cardExpanded.Bounds.Y)) > 0.01 {
					t.Fatalf("[%s] 第 %d 次高频状态刷新触发坐标瞬移！want=(%.1f,%.1f) got=(%.1f,%.1f)",
						tc.name, i, cardExpanded.Bounds.X, cardExpanded.Bounds.Y, curCard.Bounds.X, curCard.Bounds.Y)
				}
			}

			// 3. 逐帧收起检测：点击共享 Header 收起，中段绝不出现 83-100ms 惨白空盒，且收起中途随时可点击无缝折返。
			tt.ClickAt(headerCollapsed.Bounds.Center())
			for step := 1; step <= 4; step++ {
				tt.Advance(25 * time.Millisecond)
				tt.Frame()
				curCard, _ := tt.AccessByRole(ui.RoleRegion, "Agent status")
				if step == 3 {
					saveVisualPNGIfRequested(t, "island_collapsing_mid_"+tc.name+".png", tt.Image())
				}
				bodyH := curCard.Bounds.H - PillHeight
				if bodyH >= 52 {
					bodyRect2x := ui.Rect{
						X: (curCard.Bounds.X + 8) * scale,
						Y: (curCard.Bounds.Y + PillHeight + 4) * scale,
						W: (curCard.Bounds.W - 16) * scale,
						H: (bodyH - 8) * scale,
					}
					ratio := nonBgPixelRatio(tt.Image(), bodyRect2x, p.Float, 12)
					if ratio < 0.02 {
						t.Fatalf("[%s] 收起第 %d 帧（bodyH=%.1f）检测到惨白空壳！非底色内容像素仅 %.4f", tc.name, step, bodyH, ratio)
					}
				}
			}
			// 收起动画中途再次点击共享 Header → 无缝折返重新展开！
			tt.ClickAt(headerCollapsed.Bounds.Center())
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			if !openSig.Peek() || !tt.HasText("梳理插件注册调用链") {
				t.Fatalf("[%s] 收起中途点击共享 Header 必须无缝折返至展开态", tc.name)
			}

			// 4. 点击单只智能体触发 OnSelectAgent 并收起，再测停止按钮、Esc 与点击外侧空白收起。
			if err := tt.Click("@verify 验证单测与竞态门禁"); err != nil {
				t.Fatalf("[%s] 点击子智能体条目失败: %v", tc.name, err)
			}
			tt.Advance(340 * time.Millisecond)
			tt.Frame()
			if selectedID != "a2" || openSig.Peek() {
				t.Fatalf("[%s] 点击子智能体应回传 a2 并关闭：selected=%q open=%v", tc.name, selectedID, openSig.Peek())
			}

			openSig.Set(true)
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			tt.Key(0, ui.KeyEscape)
			tt.Advance(340 * time.Millisecond)
			tt.Frame()
			if openSig.Peek() {
				t.Fatalf("[%s] 按 Esc 应平滑收起", tc.name)
			}

			openSig.Set(true)
			tt.Advance(320 * time.Millisecond)
			tt.Frame()
			if err := tt.Click("Stop"); err != nil {
				t.Fatalf("[%s] 点击单步停止按钮失败: %v", tc.name, err)
			}
			if stoppedID == "" {
				t.Fatalf("[%s] 点击行尾停止钮应触发 OnStopAgent", tc.name)
			}
			tt.ClickAt(ui.Point{X: 600, Y: 480})
			tt.Advance(340 * time.Millisecond)
			tt.Frame()
			if openSig.Peek() {
				t.Fatalf("[%s] 点击卡片外侧应平滑收起", tc.name)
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
				t.Fatalf("[%s] ReduceMotion=true 收起应单帧卸载内容", tc.name)
			}

			assertCleanReactive(t, tt)
		})
	}
}

func TestStatusIslandFiveRowsNoBottomHardClipAndSixRowsScrollable(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	openSig := ui.NewSignal(true)
	scrollSt := ui.NewScrollState()
	items := make([]AgentItem, 6)
	colors := []display.AvatarColor{"blue", "violet", "teal", "green", "orange", "rose"}
	for i := range items {
		items[i] = AgentItem{
			ID: fmt.Sprintf("ag-%d", i+1), Title: fmt.Sprintf("子任务第 %d 行完整显示核验", i+1), Role: "general",
			Avatar: display.Avatar{Shape: "circle", Color: colors[i]}, MascotState: mascot.StateWriting,
			State: StateWorking, Activity: fmt.Sprintf("执行步骤 %d", i+1), ActivityKind: ActivityRun,
			StatusBadge: "进行中", Elapsed: "12s", CallsText: fmt.Sprintf("%d 次调用", i+3), CanStop: true,
		}
	}
	snapSig := ui.NewSignal(&Snapshot{
		State: StateWorking, Headline: "6 个子智能体运行中", Activity: "执行步骤 1",
		HeaderSummary: "6 个子智能体 · 6 运行中", Elapsed: "45s", Progress: 0.4,
		FooterText: "点击单只查看详情", Items: items,
	})

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(20)).Children(func() {
				StatusIsland(Options{
					Key: "six-rows", Open: openSig, ScrollState: scrollSt,
					Snapshot: func() Snapshot { return *snapSig.Get() },
				})
			})
		})
	}, 600, 520)
	tt.SetScale(2)
	tt.Frame()
	tt.Frame()
	saveVisualPNGIfRequested(t, "island_six_rows_light.png", tt.Image())

	// 第 5 行整行（高度 50px）必须完整落于底栏之上，绝不被劈成半截！
	row5, ok := tt.AccessByRole(ui.RoleButton, "@general 子任务第 5 行完整显示核验")
	if !ok {
		t.Fatalf("未找到第 5 行按钮，texts=%q", tt.Texts())
	}
	footerRect, ok := tt.Find("点击单只查看详情")
	if !ok {
		t.Fatalf("未找到底栏文案")
	}
	if row5.Bounds.H < agentRowHeight-1 || row5.Bounds.Y+row5.Bounds.H > footerRect.Y-2 {
		t.Fatalf("第 5 行被底栏硬裁！row5=%+v footer=%+v", row5.Bounds, footerRect)
	}
	// 超过 5 行时可平滑滚至底端看到完整第 6 行。
	if scrollSt.MaxY() <= 0 {
		t.Fatalf("6 行条目应开启平滑列表滚动，maxY=%.1f", scrollSt.MaxY())
	}
	assertCleanReactive(t, tt)
}

func TestStatusIslandRollingPhraseWidthSpringOverflowFadeAndNarrowQuickAction(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	snapSig := ui.NewSignal(&Snapshot{
		State: StateNeedsInput, Headline: "2 running", Activity: "Reading main.go", Elapsed: "1m 12s",
		QuickAction: &QuickAction{ID: "approve", Label: "Review", Icon: icons.ShieldAlert, Tone: QuickToneAccent},
		Items:       []AgentItem{{ID: "1", Title: "Read", Role: "explore", Avatar: display.Avatar{Color: "blue"}, MascotState: mascot.StateWriting, State: StateWorking}},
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

	if !tt.HasText("Review") || !tt.HasText("1m 12s") {
		t.Fatalf("宽屏下应同时展示快捷钮文字 Review 与计时 1m 12s，texts=%q", tt.Texts())
	}
	pillShort, ok := tt.AccessByRole(ui.RoleButton, "2 running · Reading main.go")
	if !ok {
		t.Fatalf("未找到初始胶囊按钮，texts=%q", tt.Texts())
	}
	wShort := pillShort.Bounds.W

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

	tt.Resize(340, 220)
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if tt.HasText("1m 12s") {
		t.Fatalf("窄宽（340px < 400px）且带内联快捷钮时计时应礼让隐藏，texts=%q", tt.Texts())
	}
	qaBtn, ok := tt.AccessByRole(ui.RoleButton, "Review")
	if !ok || qaBtn.Bounds.W > 26 {
		t.Fatalf("窄宽（<400px）内联快捷钮应自动缩为 22px 图标钮，ok=%v bounds=%+v", ok, qaBtn.Bounds)
	}
	tt.ClickAt(qaBtn.Bounds.Center())
	if quickClicked != "approve" {
		t.Fatalf("点击缩窄图标钮应触发 OnQuickAction(approve)，实际=%q", quickClicked)
	}
	assertCleanReactive(t, tt)
}

func TestStatusIslandReactiveLabelsFuncZeroRebuild(t *testing.T) {
	langSig := ui.NewSignal("zh-Hans")
	openSig := ui.NewSignal(true)
	snapSig := ui.NewSignal(&Snapshot{
		State:    StateWorking,
		Headline: "1 个子智能体运行中",
		Activity: "正在核对词表",
		Items: []AgentItem{
			{
				ID:          "ag-1",
				Title:       "词表排查",
				Role:        "audit",
				Variant:     "pixel",
				State:       StateWorking,
				MascotState: mascot.StateWriting,
				Activity:    "grep locales",
				CanStop:     true,
			},
		},
	})
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	viewRuns := 0

	labelsFor := func(lang string) Labels {
		if lang == "en" {
			return Labels{
				HeaderTitle: "Agent status",
				ExpandTip:   "Expand agent status",
				CollapseTip: "Collapse agent status",
				StopTip:     "Stop agent",
				InspectTip:  "Inspect in side panel",
			}
		}
		return Labels{
			HeaderTitle: "子智能体状态",
			ExpandTip:   "展开子智能体详情",
			CollapseTip: "收起子智能体详情",
			StopTip:     "停止子智能体",
			InspectTip:  "在右侧边栏查看详情",
		}
	}

	tt := ui.NewTester(func() {
		viewRuns++
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Background(p.Shell)).Children(func() {
				StatusIsland(Options{
					Key:        "island-reactive-labels",
					Open:       openSig,
					Snapshot:   func() Snapshot { return *snapSig.Get() },
					LabelsFunc: func() Labels { return labelsFor(langSig.Get()) },
					Callbacks: Callbacks{
						OnStopAgent: func(string) {},
					},
				})
			})
		})
	}, 520, 320)
	tt.Frame()
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleRegion, "子智能体状态"); !ok {
		t.Fatalf("初始中文态应展示 RoleRegion(子智能体状态)")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "停止子智能体"); !ok {
		t.Fatalf("初始中文态应展示停止按钮无障碍标签「停止子智能体」")
	}

	langSig.Set("en")
	tt.Frame()
	if viewRuns != 1 {
		t.Fatalf("切换语言不应重建外层视图：viewRuns=%d", viewRuns)
	}
	if _, ok := tt.AccessByRole(ui.RoleRegion, "Agent status"); !ok {
		t.Fatalf("切换英文后 RoleRegion 应原地更新为 Agent status")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Stop agent"); !ok {
		t.Fatalf("切换英文后停止按钮无障碍标签应原地更新为 Stop agent")
	}
	assertCleanReactive(t, tt)
}
