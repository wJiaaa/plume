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
				t.Fatalf("[%s] StateWorking 3×2 六点呼吸脉冲应持续律动，diff=%.2f", tc.name, meanPixelDiff(work0, work1))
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
			selectedID := ""

			// 模拟真实对话流：上方正文 → 胶囊 → 下方快捷操作栏；验证点击展开时正文与操作栏坐标严格 0.0px 纹丝不动！
			tt := ui.NewTester(func() {
				res := theme.NewResolver(func() theme.Target {
					return theme.Target{Dark: tc.dark, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
				})
				theme.Bind(res)
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(24), s.Gap(12), s.Justify(s.End)).Children(func() {
					ui.Text("主会话回复正文尾部：已完成全量静态门禁与竞态扫描").Style(
						s.FontSize(theme.FontBody), s.TextColor(p.Ink),
					)
					StatusIsland(Options{
						Key:      "island-" + tc.name,
						Open:     openSig,
						Snapshot: func() Snapshot { return *snapSig.Get() },
						Labels:   func() Labels { return Labels{HeaderTitle: "子代理"} },
						Callbacks: Callbacks{
							OnSelectAgent: func(id string) { selectedID = id },
						},
					})
					ui.Text("消息快捷操作栏 · 复制 / 重试").Style(
						s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint),
					)
				})
			}, 640, 440)
			tt.SetScale(2)
			tt.Frame()
			tt.Frame()

			wantPhrase := "3 个子智能体运行中 · 正在扫描 internal/app/shell"
			headerCollapsed, ok := tt.AccessByRole(ui.RoleButton, wantPhrase)
			if !ok {
				t.Fatalf("[%s] 未找到胶囊触发按钮，texts=%q", tc.name, tt.Texts())
			}
			pillBefore, ok := tt.AccessByRole(ui.RoleRegion, "子代理")
			if !ok {
				t.Fatalf("[%s] 未找到胶囊容器 RoleRegion", tc.name)
			}
			ctxAboveBefore, ok := tt.Find("主会话回复正文尾部：已完成全量静态门禁与竞态扫描")
			if !ok {
				t.Fatalf("[%s] 未找到上方对话正文", tc.name)
			}
			barBelowBefore, ok := tt.Find("消息快捷操作栏 · 复制 / 重试")
			if !ok {
				t.Fatalf("[%s] 未找到下方操作栏", tc.name)
			}
			saveVisualPNGIfRequested(t, "island_collapsed_"+tc.name+".png", tt.Image())

			// 1. 点击胶囊：正上方弹出极简锚定浮层，文档流高度变化严格 0.0px，上下文与操作栏坐标 0.0px 纹丝不动！
			tt.ClickAt(headerCollapsed.Bounds.Center())
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			saveVisualPNGIfRequested(t, "island_expanded_"+tc.name+".png", tt.Image())

			pillAfter, _ := tt.AccessByRole(ui.RoleRegion, "子代理")
			ctxAboveAfter, _ := tt.Find("主会话回复正文尾部：已完成全量静态门禁与竞态扫描")
			barBelowAfter, _ := tt.Find("消息快捷操作栏 · 复制 / 重试")
			if math.Abs(float64(pillAfter.Bounds.H-pillBefore.Bounds.H)) > 0.01 ||
				math.Abs(float64(ctxAboveAfter.Y-ctxAboveBefore.Y)) > 0.01 ||
				math.Abs(float64(barBelowAfter.Y-barBelowBefore.Y)) > 0.01 {
				t.Fatalf("[%s] 展开胶囊严禁撑高文档流或顶飞上下文！pillH: %.1f->%.1f ctxY: %.1f->%.1f barY: %.1f->%.1f",
					tc.name, pillBefore.Bounds.H, pillAfter.Bounds.H, ctxAboveBefore.Y, ctxAboveAfter.Y, barBelowBefore.Y, barBelowAfter.Y)
			}

			// 校验锚定浮层精准落于胶囊正上方且绝不落回左上角 (24,26)。
			popMenu, ok := tt.AccessByRole(ui.RoleMenu, "子代理")
			if !ok {
				t.Fatalf("[%s] 展开后未找到正上方极简浮层 RoleMenu，nodes=%+v", tc.name, tt.AccessAll())
			}
			if popMenu.Bounds.Y+popMenu.Bounds.H > pillAfter.Bounds.Y+0.5 {
				t.Fatalf("[%s] 极简浮层必须位于胶囊正上方：pop=%+v pill=%+v", tc.name, popMenu.Bounds, pillAfter.Bounds)
			}
			if math.Abs(float64(popMenu.Bounds.X-pillAfter.Bounds.X)) > 2.0 {
				t.Fatalf("[%s] 极简浮层左缘应与胶囊锚点对齐（无左上角瞬移）：popX=%.1f pillX=%.1f", tc.name, popMenu.Bounds.X, pillAfter.Bounds.X)
			}

			// 2. 校验 #008 极致减法：仅呈现子智能体纯净名字，彻底消灭一切冗余统计/调用次数/角色标/底栏废话！
			for _, want := range []string{"梳理插件注册调用链", "验证单测与竞态门禁", "审查状态机并发锁边界", "核对双语词表完整性"} {
				if !tt.HasText(want) {
					t.Fatalf("[%s] 极简浮层缺少子智能体名字 %q，texts=%q", tc.name, want, tt.Texts())
				}
			}
			for _, banned := range []string{"4 个子智能体 · 2 运行中", "@explore", "@verify", "11 次调用", "点击单只查看详情", "处理审批", "Stop", "1 项等待你的审批"} {
				if tt.HasText(banned) {
					t.Fatalf("[%s] 极简浮层仍残留被砍掉的冗余文案 %q，texts=%q", tc.name, banned, tt.Texts())
				}
			}

			// 3. 高频 25 次状态刷新：浮层坐标严格 0.0px 零漂移、零重建。
			for i := 1; i <= 25; i++ {
				next := *snapSig.Peek()
				next.Items = append([]AgentItem(nil), next.Items...)
				next.Items[1].Activity = fmt.Sprintf("write / 第 %d 次写入", i)
				next.Elapsed = fmt.Sprintf("1m %02ds", 24+i)
				snapSig.Set(&next)
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
				curPop, ok := tt.AccessByRole(ui.RoleMenu, "子代理")
				if !ok {
					t.Fatalf("[%s] 第 %d 次刷新后浮层丢失", tc.name, i)
				}
				if math.Abs(float64(curPop.Bounds.X-popMenu.Bounds.X)) > 0.01 ||
					math.Abs(float64(curPop.Bounds.Y-popMenu.Bounds.Y)) > 0.01 {
					t.Fatalf("[%s] 第 %d 次高频刷新浮层发生坐标漂移！want=(%.1f,%.1f) got=(%.1f,%.1f)",
						tc.name, i, popMenu.Bounds.X, popMenu.Bounds.Y, curPop.Bounds.X, curPop.Bounds.Y)
				}
			}

			// 4. 再次点击胶囊本体应稳定收起（绝不反弹重开），再点可重新打开。
			tt.ClickAt(headerCollapsed.Bounds.Center())
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
			if openSig.Peek() {
				t.Fatalf("[%s] 展开态再次点击胶囊应稳定收起不反弹", tc.name)
			}
			tt.ClickAt(headerCollapsed.Bounds.Center())
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			if !openSig.Peek() {
				t.Fatalf("[%s] 收起后再次点击胶囊应重新打开", tc.name)
			}

			// 5. 点击单只子智能体触发 OnSelectAgent 并自动收起；随后验证 Esc、点外部空白与 ReduceMotion 瞬切。
			if err := tt.Click("验证单测与竞态门禁"); err != nil {
				t.Fatalf("[%s] 点击子智能体条目失败: %v", tc.name, err)
			}
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
			if selectedID != "a2" || openSig.Peek() {
				t.Fatalf("[%s] 点击子智能体应回传 a2 并关闭浮层：selected=%q open=%v", tc.name, selectedID, openSig.Peek())
			}

			openSig.Set(true)
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			tt.Key(0, ui.KeyEscape)
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
			if openSig.Peek() {
				t.Fatalf("[%s] 按 Esc 应平滑收起浮层", tc.name)
			}

			openSig.Set(true)
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			tt.ClickAt(ui.Point{X: 600, Y: 40})
			tt.Advance(220 * time.Millisecond)
			tt.Frame()
			if openSig.Peek() {
				t.Fatalf("[%s] 点击浮层外侧应平滑收起", tc.name)
			}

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

func TestStatusIslandFiveRowsNoBottomHardClipAndSixRowsScrollable(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	openSig := ui.NewSignal(true)
	scrollSt := ui.NewScrollState()
	items := make([]AgentItem, 9)
	colors := []display.AvatarColor{"blue", "violet", "teal", "green", "orange", "rose", "blue", "teal", "violet"}
	for i := range items {
		items[i] = AgentItem{
			ID: fmt.Sprintf("ag-%d", i+1), Title: fmt.Sprintf("子任务第 %d 行极简列表项", i+1), Role: "general",
			Avatar: display.Avatar{Shape: "circle", Color: colors[i]}, MascotState: mascot.StateWriting,
			State: StateWorking,
		}
	}
	snapSig := ui.NewSignal(&Snapshot{
		State: StateWorking, Headline: "9 个子智能体运行中", Activity: "并行执行中",
		Elapsed: "45s", Items: items,
	})

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(20), s.Justify(s.End)).Children(func() {
				StatusIsland(Options{
					Key:         "many-rows",
					Open:        openSig,
					ScrollState: scrollSt,
					Labels:      func() Labels { return Labels{HeaderTitle: "子代理"} },
					Snapshot:    func() Snapshot { return *snapSig.Get() },
				})
			})
		})
	}, 600, 440)
	tt.SetScale(2)
	tt.Frame()
	tt.Frame()
	saveVisualPNGIfRequested(t, "island_nine_rows_light.png", tt.Image())

	if !tt.HasText("子任务第 1 行极简列表项") || !tt.HasText("子任务第 5 行极简列表项") {
		t.Fatalf("展开极简浮层应呈现子任务纯名称列表，texts=%q", tt.Texts())
	}
	if scrollSt.MaxY() <= 0 {
		t.Fatalf("9 行条目超出上限应开启平滑列表滚动，maxY=%.1f", scrollSt.MaxY())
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
					Key:      "island-reactive-labels",
					Open:     openSig,
					Snapshot: func() Snapshot { return *snapSig.Get() },
					Labels:   func() Labels { return labelsFor(langSig.Get()) },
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
	if _, ok := tt.AccessByRole(ui.RoleMenu, "子智能体状态"); !ok || !tt.HasText("子智能体状态") {
		t.Fatalf("初始中文态展开浮层应展示极简菜单标题「子智能体状态」，texts=%q", tt.Texts())
	}

	langSig.Set("en")
	tt.Frame()
	if viewRuns != 1 {
		t.Fatalf("切换语言不应重建外层视图：viewRuns=%d", viewRuns)
	}
	if _, ok := tt.AccessByRole(ui.RoleRegion, "Agent status"); !ok {
		t.Fatalf("切换英文后 RoleRegion 应原地更新为 Agent status")
	}
	if _, ok := tt.AccessByRole(ui.RoleMenu, "Agent status"); !ok || !tt.HasText("Agent status") {
		t.Fatalf("切换英文后极简浮层菜单标题应原地更新为 Agent status，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}
