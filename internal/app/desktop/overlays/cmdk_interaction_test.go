// cmdk_interaction_test.go 验证 Cmd+K 命令面板遮罩平滑开合与半途折返、悬停跟随与键盘防抢焦，以及退场期立即卸除 .Modal() 放行底层输入。
package overlays

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func cmdKPixelDiffL1(a, b color.RGBA) float64 {
	return math.Abs(float64(a.R)-float64(b.R)) +
		math.Abs(float64(a.G)-float64(b.G)) +
		math.Abs(float64(a.B)-float64(b.B))
}

func formatCmdKRatios(xs []float64) string {
	out := ""
	for i, v := range xs {
		if i > 0 {
			out += " -> "
		}
		out += fmt.Sprintf("%.3f", v)
	}
	return out
}

func assertCmdKSmoothExit(t *testing.T, label string, ratios []float64) {
	t.Helper()
	frozenHigh := 0
	for _, r := range ratios {
		if r >= 0.98 {
			frozenHigh++
		} else {
			break
		}
	}
	if frozenHigh > 1 {
		t.Fatalf("%s 退场前段连续 %d 帧死锁在 >=0.98（存在遮罩冻结）：%s", label, frozenHigh, formatCmdKRatios(ratios))
	}
	midDistinct := 0
	prevMid := 2.0
	lastNonZero := 0.0
	for i, r := range ratios {
		if i > 0 && r > ratios[i-1]+0.015 {
			t.Fatalf("%s 第 %d 帧出现反向回跳：prev=%.3f cur=%.3f (%s)", label, i, ratios[i-1], r, formatCmdKRatios(ratios))
		}
		if r > 0.005 {
			lastNonZero = r
		}
		if r > 0.02 && r < 0.95 && prevMid-r >= 0.03 {
			midDistinct++
			prevMid = r
		}
	}
	if midDistinct < 4 {
		t.Fatalf("%s 缺少平滑中间过渡帧（仅 %d 个递减中间帧）：%s", label, midDistinct, formatCmdKRatios(ratios))
	}
	if lastNonZero > 0.12 {
		t.Fatalf("%s 末帧断崖蒸发：倒数最后非零帧残留=%.3f (>0.12)：%s", label, lastNonZero, formatCmdKRatios(ratios))
	}
	if final := ratios[len(ratios)-1]; final > 0.005 {
		t.Fatalf("%s 退场结束后未归零：final=%.3f (%s)", label, final, formatCmdKRatios(ratios))
	}
}

func assertCmdKSmoothOpen(t *testing.T, label string, ratios []float64) {
	t.Helper()
	if len(ratios) < 14 {
		t.Fatalf("%s 打开采样帧数不足: %d", label, len(ratios))
	}
	if ratios[0] <= 0.04 || ratios[0] >= 0.28 {
		t.Fatalf("%s 打开首帧应轻柔起步于 (0.04, 0.28) 告别 cur=0 白顿：first=%.3f (%s)", label, ratios[0], formatCmdKRatios(ratios))
	}
	midDistinct := 0
	prevMid := -1.0
	for i, r := range ratios {
		if i > 0 {
			if r < ratios[i-1]-0.015 {
				t.Fatalf("%s 打开第 %d 帧反向回退：prev=%.3f cur=%.3f (%s)", label, i, ratios[i-1], r, formatCmdKRatios(ratios))
			}
			if step := r - ratios[i-1]; step > 0.28 {
				t.Fatalf("%s 打开第 %d 帧单步硬跳过大（%.3f > 0.28）：%s", label, i, step, formatCmdKRatios(ratios))
			}
		}
		if r > 0.05 && r < 0.97 && r-prevMid >= 0.03 {
			midDistinct++
			prevMid = r
		}
	}
	if midDistinct < 6 {
		t.Fatalf("%s 打开缺少平滑中间帧（仅 %d 帧）：%s", label, midDistinct, formatCmdKRatios(ratios))
	}
	if final := ratios[len(ratios)-1]; final < 0.99 {
		t.Fatalf("%s 打开 14 帧后未平稳落定：final=%.3f (%s)", label, final, formatCmdKRatios(ratios))
	}
}

func TestCmdKBackdropExitSmoothDecayReopenAndReduced(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &state.App{}
			a.Prefs.SetReduceMotion("off")
			h := &Host{
				SessionActionsHost: SessionActionsHost{
					ProjectNameForSession: func(session.Summary) string { return "" },
				},
			}
			v := newView(a, h)
			p := theme.Compute(tc.dark, state.AccentPresets[0].Color, 0.5)
			baseBG := s.RGB(230, 236, 244)

			tt := ui.NewTesterWith(func() {
				c := ui.Current()
				a.BindWindowMotion(c)
				c.Root().Style(s.Background(baseBG))
				theme.Bind(theme.StaticReader(p))
				v.buildCmdKOverlay(a.MainWindow())
			}, 900, 660, ui.TesterOptions{Now: time.Unix(2000, 0)})
			tt.SetLocale("zh-Hans")
			tt.SetDark(tc.dark)
			tt.Frame()

			const backdropX, backdropY = 12, 12
			baseBackdrop := tt.Image().RGBAAt(backdropX, backdropY)

			// 1. 打开 Cmd+K 并逐帧采样打开 14 帧暗幕平滑曲线（无首帧 0 白顿、无硬跳、停稳零空转）。
			a.MainWindow().CmdK.Open = true
			a.Signals.Notify(kit.DomainOverlays)
			var openRaw []float64
			for range 14 {
				tt.Frame()
				openRaw = append(openRaw, cmdKPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)))
			}
			tt.Frame()

			fullBackdrop := tt.Image().RGBAAt(backdropX, backdropY)
			fullDiff := cmdKPixelDiffL1(baseBackdrop, fullBackdrop)
			if fullDiff < 150 {
				t.Fatalf("[%s] 稳态全开 Cmd+K 暗幕对比度不足：base=%v full=%v diff=%.1f", tc.name, baseBackdrop, fullBackdrop, fullDiff)
			}
			openRatios := make([]float64, len(openRaw))
			for i, v := range openRaw {
				openRatios[i] = v / fullDiff
			}
			t.Logf("[%s] cmdk open 14f backdrop ratios: %s", tc.name, formatCmdKRatios(openRatios))
			assertCmdKSmoothOpen(t, tc.name+" cmdk backdrop", openRatios)
			if tt.FrameRequested() {
				t.Fatalf("[%s] Cmd+K 打开停稳后不应继续请求帧", tc.name)
			}

			// 2. 触发关闭并逐帧采样纯遮罩区像素衰减 14 帧。
			a.MainWindow().CmdK.Open = false
			a.Signals.Notify(kit.DomainOverlays)

			var ratios []float64
			for range 14 {
				tt.Frame()
				ratios = append(ratios, cmdKPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY))/fullDiff)
			}
			t.Logf("[%s] cmdk exit 14f backdrop ratios: %s", tc.name, formatCmdKRatios(ratios))
			assertCmdKSmoothExit(t, tc.name+" cmdk backdrop", ratios)
			if tt.FrameRequested() {
				t.Fatalf("[%s] Cmd+K 退场停稳后不应继续请求帧", tc.name)
			}

			// 3. 退场半途折返重新打开：平滑回升无断崖。
			a.MainWindow().CmdK.Open = true
			a.Signals.Notify(kit.DomainOverlays)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()

			a.MainWindow().CmdK.Open = false
			a.Signals.Notify(kit.DomainOverlays)
			for range 4 {
				tt.Frame()
			}
			midRatio := cmdKPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)) / fullDiff
			if midRatio <= 0.10 || midRatio >= 0.90 {
				t.Fatalf("[%s] Cmd+K 退场中段遮罩进度应在 (0.10, 0.90)，got=%.3f", tc.name, midRatio)
			}
			a.MainWindow().CmdK.Open = true
			a.Signals.Notify(kit.DomainOverlays)
			tt.Frame()
			reopenFirst := cmdKPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)) / fullDiff
			if reopenFirst < midRatio-0.02 {
				t.Fatalf("[%s] Cmd+K 半途折返首帧不应倒跌跳零：mid=%.3f first=%.3f", tc.name, midRatio, reopenFirst)
			}
			tt.Frame()
			tt.Frame()
			reopenRising := cmdKPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)) / fullDiff
			if reopenRising <= midRatio+0.05 {
				t.Fatalf("[%s] Cmd+K 半途折返后遮罩应平滑回升：mid=%.3f rising=%.3f", tc.name, midRatio, reopenRising)
			}
			tt.Advance(260 * time.Millisecond)
			tt.Frame()
			if settled := cmdKPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)) / fullDiff; settled < 0.98 {
				t.Fatalf("[%s] Cmd+K 折返落定后遮罩应回到满浓度：got=%.3f", tc.name, settled)
			}
			if tt.FrameRequested() {
				t.Fatalf("[%s] Cmd+K 折返落定后不应继续请求帧", tc.name)
			}

			// 4. ReduceMotion="on" 单帧瞬切并停稳零空转。
			a.Prefs.SetReduceMotion("on")
			a.MainWindow().CmdK.Open = false
			a.Signals.Notify(kit.DomainOverlays)
			tt.Frame()
			if got := tt.Image().RGBAAt(backdropX, backdropY); got != baseBackdrop {
				t.Fatalf("[%s] ReduceMotion=on 关闭 Cmd+K 应单帧清除暗幕：got=%v want=%v", tc.name, got, baseBackdrop)
			}
			if tt.FrameRequested() {
				t.Fatalf("[%s] ReduceMotion=on 关闭 Cmd+K 后不应继续请求帧", tc.name)
			}

			assertReactiveClean(t, tt)
		})
	}
}

func sampleCmdKStripe(img *image.RGBA, r ui.Rect) color.RGBA {
	y := min(img.Bounds().Max.Y-1, max(img.Bounds().Min.Y, int(r.Y)+3))
	x0 := max(img.Bounds().Min.X, int(r.X)+14)
	x1 := min(img.Bounds().Max.X-1, int(r.X+r.W)-14)
	counts := map[color.RGBA]int{}
	var best color.RGBA
	bestN := 0
	for x := x0; x <= x1; x++ {
		c := img.RGBAAt(x, y)
		counts[c]++
		if counts[c] > bestN {
			bestN = counts[c]
			best = c
		}
	}
	return best
}

func cmdKColorDiff(a, b color.RGBA) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
}

func TestCmdKHoverFollowAndKeyboardLock(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	win := a.MainWindow()
	win.CmdK.Open = true
	win.CmdK.Active = 0
	h := &Host{
		SessionActionsHost: SessionActionsHost{
			ProjectNameForSession: func(session.Summary) string { return "" },
		},
	}
	v := newView(a, h)
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		v.buildCmdKOverlay(win)
	}, 760, 620)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	entries := CmdKEntries(a, h, locales.In("zh-Hans"), "")
	if len(entries) < 4 {
		t.Fatalf("Cmd+K 至少应有 4 条入口供测试，got=%d", len(entries))
	}

	rowRect := func(title string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(title)
		if !ok {
			t.Fatalf("找不到 Cmd+K 行 %q，texts=%q", title, tt.Texts())
		}
		return r
	}
	r0 := rowRect(entries[0].Title)
	r1 := rowRect(entries[1].Title)
	r2 := rowRect(entries[2].Title)

	img0 := tt.Image()
	bgActiveRef := sampleCmdKStripe(img0, r0)
	bgIdleRef := sampleCmdKStripe(img0, r1)
	if cmdKColorDiff(bgActiveRef, bgIdleRef) < 8 {
		t.Fatalf("初始第 0 行高亮色(%v)应明显区别于非高亮第 1 行(%v)", bgActiveRef, bgIdleRef)
	}

	// 1. 打开后光标直接落入列表区域并滑过第 1、2、0 行（无需移回顶部搜索栏）：active 与背景色实时跟手。
	for _, tc := range []struct {
		wantIdx int
		rect    ui.Rect
		other   ui.Rect
	}{
		{1, r1, r0},
		{2, r2, r1},
		{0, r0, r2},
	} {
		tt.MoveTo(tc.rect.Center())
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		if win.CmdK.Active != tc.wantIdx {
			t.Fatalf("鼠标移至 Cmd+K 第 %d 行后 CmdKActive 应为 %d，got=%d", tc.wantIdx, tc.wantIdx, win.CmdK.Active)
		}
		img := tt.Image()
		if got := sampleCmdKStripe(img, tc.rect); cmdKColorDiff(got, bgActiveRef) > 4 {
			t.Fatalf("Cmd+K 第 %d 行悬停后背景色应为 %v，got=%v", tc.wantIdx, bgActiveRef, got)
		}
		if got := sampleCmdKStripe(img, tc.other); cmdKColorDiff(got, bgIdleRef) > 4 {
			t.Fatalf("离开行后背景色应恢复 %v，got=%v", bgIdleRef, got)
		}
	}

	// 2. 停在第 1 行后按键盘 ↓ 切至第 2 行：静止鼠标、修饰键、滚屏 rehover 与 1px 微抖均不抢焦。
	pt1 := r1.Center()
	tt.MoveTo(pt1)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if win.CmdK.Active != 1 {
		t.Fatalf("移至第 1 行后 CmdKActive 应为 1，got=%d", win.CmdK.Active)
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if win.CmdK.Active != 2 {
		t.Fatalf("按 ↓ 后 CmdKActive 应为 2，got=%d", win.CmdK.Active)
	}
	win.CmdK.Scroll.ScrollTo(0, 34)
	tt.Frame()
	win.CmdK.Scroll.ScrollTo(0, 0)
	tt.Frame()
	tt.HoldModifiers(ui.Cmd)
	tt.HoldModifiers(0)
	tt.MoveTo(ui.Point{X: pt1.X + 1, Y: pt1.Y})
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if win.CmdK.Active != 2 {
		t.Fatalf("键盘锁定时静止/微抖鼠标不应抢焦，CmdKActive 应保持 2，got=%d", win.CmdK.Active)
	}
	imgLocked := tt.Image()
	if got := sampleCmdKStripe(imgLocked, r2); cmdKColorDiff(got, bgActiveRef) > 4 {
		t.Fatalf("键盘锁定时第 2 行应保持高亮背景 %v，got=%v", bgActiveRef, got)
	}
	if got := sampleCmdKStripe(imgLocked, r1); cmdKColorDiff(got, bgIdleRef) > 4 {
		t.Fatalf("键盘锁定时静止鼠标所在第 1 行不应双亮，应为 %v，got=%v", bgIdleRef, got)
	}

	// 3. 鼠标真实移动 >= 2px 后立刻解锁切回鼠标跟随（绝不因 NativeScroll 截断而永久死锁）。
	tt.MoveTo(ui.Point{X: pt1.X + 4, Y: pt1.Y})
	tt.Frame()
	if win.CmdK.Active != 1 {
		t.Fatalf("鼠标真实移动 >= 2px 后应立即切回第 1 行，got=%d", win.CmdK.Active)
	}
	tt.MoveTo(r0.Center())
	tt.Frame()
	if win.CmdK.Active != 0 {
		t.Fatalf("解锁后移至第 0 行应实时跟随，got=%d", win.CmdK.Active)
	}

	assertReactiveClean(t, tt)
}

func TestCmdKLeavingUnblocksUnderlyingAndAutoFocus(t *testing.T) {
	a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences())}
	a.Prefs.SetReduceMotion("off")
	win := a.MainWindow()
	win.CmdK.Open = true
	win.CmdK.Active = 0

	h := &Host{
		SessionActionsHost: SessionActionsHost{
			ProjectNameForSession: func(session.Summary) string { return "" },
		},
	}
	palSig := ui.NewSignal(kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5))

	bgClicks := 0
	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
			bgBtn := ui.ButtonBase().Key("bg-under-cmdk").Style(
				s.Position(s.Absolute), s.Left(8), s.Top(8), s.Width(100), s.Height(32),
			).Label("底层测试钮")
			bgBtn.OnClick(func() { bgClicks++ })
			newView(a, h).buildCmdKOverlay(win)
		})
	}, 900, 640)
	tester.SetLocale("zh-Hans")
	tester.SetPreferences(ui.Preferences{ReduceMotion: false})
	tester.Advance(240 * time.Millisecond)
	tester.Frame()

	// 1. 打开态 AutoFocus 应已聚焦搜索框，方向键与键盘输入立即可用，且底层按钮被 .Modal() 屏蔽。
	for _, info := range tester.AccessAll() {
		if info.Name == "底层测试钮" {
			t.Fatalf("Cmd+K 开启期间 .Modal() 应屏蔽底层按钮无障碍节点：%#v", info)
		}
	}
	if !win.CmdK.InputHandle.Valid() || !ui.Untrack(win.CmdK.InputHandle.Focused) {
		t.Fatalf("Cmd+K 打开后搜索框应自动获焦：valid=%v", win.CmdK.InputHandle.Valid())
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if win.CmdK.Active != 1 {
		t.Fatalf("Cmd+K 按 ↓ 应移动选中项至 1，got=%d", win.CmdK.Active)
	}

	// 2. 按 Esc 触发关闭进入 120ms 退场淡出期：仅推进 32ms，.Modal() 须已立即卸除，底层按钮立刻可点。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if win.CmdK.Open {
		t.Fatal("按 Esc 应立即关闭 CmdKOpen")
	}
	tester.Advance(32 * time.Millisecond)
	tester.Frame()
	tester.ClickAt(ui.Point{X: 40, Y: 20})
	tester.Frame()
	if bgClicks != 1 {
		t.Fatalf("Cmd+K 退场淡出期内应立即卸除 .Modal()，预期底层点击生效 bgClicks=1，实际=%d", bgClicks)
	}

	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	assertReactiveClean(t, tester)
}
