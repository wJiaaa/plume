package theme_test

import (
	"fmt"
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

type paletteTokenCase struct {
	plumeName  string
	nativeName string
	plumeColor func(theme.Palette) s.Color
	nativeCol  s.Color
	kind       string // "fill", "text", "border"
}

var t2CandidateMappings = []paletteTokenCase{
	{plumeName: "Ink", nativeName: "Text", plumeColor: func(p theme.Palette) s.Color { return p.Ink }, nativeCol: s.Palette.Text, kind: "text"},
	{plumeName: "InkMuted", nativeName: "TextMuted", plumeColor: func(p theme.Palette) s.Color { return p.InkMuted }, nativeCol: s.Palette.TextMuted, kind: "text"},
	{plumeName: "Shell", nativeName: "Background", plumeColor: func(p theme.Palette) s.Color { return p.Shell }, nativeCol: s.Palette.Background, kind: "fill"},
	{plumeName: "Card", nativeName: "Surface", plumeColor: func(p theme.Palette) s.Color { return p.Card }, nativeCol: s.Palette.Surface, kind: "fill"},
	{plumeName: "CardHover", nativeName: "SurfaceHover", plumeColor: func(p theme.Palette) s.Color { return p.CardHover }, nativeCol: s.Palette.SurfaceHover, kind: "fill"},
	{plumeName: "Elevated", nativeName: "SurfacePressed", plumeColor: func(p theme.Palette) s.Color { return p.Elevated }, nativeCol: s.Palette.SurfacePressed, kind: "fill"},
	{plumeName: "Line", nativeName: "Border", plumeColor: func(p theme.Palette) s.Color { return p.Line }, nativeCol: s.Palette.Border, kind: "border"},
	{plumeName: "LineFloat", nativeName: "BorderStrong", plumeColor: func(p theme.Palette) s.Color { return p.LineFloat }, nativeCol: s.Palette.BorderStrong, kind: "border"},
	{plumeName: "Accent", nativeName: "Accent", plumeColor: func(p theme.Palette) s.Color { return p.Accent }, nativeCol: s.Palette.Accent, kind: "fill"},
	{plumeName: "OnAccent", nativeName: "AccentText", plumeColor: func(p theme.Palette) s.Color { return p.OnAccent }, nativeCol: s.Palette.AccentText, kind: "text"},
	{plumeName: "Danger", nativeName: "Danger", plumeColor: func(p theme.Palette) s.Color { return p.Danger }, nativeCol: s.Palette.Danger, kind: "fill"},
	{plumeName: "Warning", nativeName: "Warning", plumeColor: func(p theme.Palette) s.Color { return p.Warning }, nativeCol: s.Palette.Warning, kind: "fill"},
	{plumeName: "Ok", nativeName: "Success", plumeColor: func(p theme.Palette) s.Color { return p.Ok }, nativeCol: s.Palette.Success, kind: "fill"},
}

type parityHarnessState struct {
	dark    *ui.Signal[bool]
	accent  *ui.Signal[s.Color]
	reduced *ui.Signal[bool]
	uiFont  *ui.Signal[string]
	rows    *ui.Signal[[]string]
}

type swatchRefs struct {
	boxes [13]ui.Element
}

type windowPair struct {
	tester   *ui.Tester
	mounts   *int
	mainRefs *swatchRefs
	nestOut  *swatchRefs
	nestIn   *swatchRefs
	second   *swatchRefs
	delayed  *swatchRefs
}

func mountSwatchGrid(useNative, withLiveHover bool, refs *swatchRefs) {
	hoverAttr := s.Attr{}
	if withLiveHover {
		hoverAttr = theme.LiveHover()
	}
	// 底板固定用 theme.Color(Shell)，确保每个候选色块独立反映自身映射差异，不被外层底色串联污染。
	ui.Row().Style(s.Gap(2), s.Padding(2), s.Background(theme.Color(func(p theme.Palette) s.Color { return p.Shell }))).Children(func() {
		for i, tc := range t2CandidateMappings {
			idx := i
			c := tc
			var el ui.Element
			switch c.kind {
			case "text":
				el = ui.Box().Style(
					s.Width(36), s.Height(18),
					s.Background(s.Hex("#3a3a40")),
					s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					if useNative {
						ui.Text("Ab").Style(s.FontSize(11), s.TextColor(c.nativeCol), hoverAttr)
					} else {
						ui.Text("Ab").Style(s.FontSize(11), s.TextColor(theme.Color(c.plumeColor)), hoverAttr)
					}
				})
			case "border":
				// 边框测试底色固定用 theme.Color(Shell)，仅 BorderColor 切换基准/候选，避免 Shell 差异干扰 Line/LineFloat 归因。
				if useNative {
					el = ui.Box().Style(
						s.Width(36), s.Height(18),
						s.Background(theme.Color(func(p theme.Palette) s.Color { return p.Shell })),
						s.BorderWidth(2), s.BorderColor(c.nativeCol),
						hoverAttr,
					)
				} else {
					el = ui.Box().Style(
						s.Width(36), s.Height(18),
						s.Background(theme.Color(func(p theme.Palette) s.Color { return p.Shell })),
						s.BorderWidth(2), s.BorderColor(theme.Color(c.plumeColor)),
						hoverAttr,
					)
				}
			default:
				if useNative {
					el = ui.Box().Style(
						s.Width(36), s.Height(18),
						s.Background(c.nativeCol),
						hoverAttr,
					)
				} else {
					el = ui.Box().Style(
						s.Width(36), s.Height(18),
						s.Background(theme.Color(c.plumeColor)),
						hoverAttr,
					)
				}
			}
			refs.boxes[idx] = el
		}
	})
}

func newParityWindow(st parityHarnessState, useNative, withLiveHover, includePreviews bool) windowPair {
	mounts := 0
	mainRefs := &swatchRefs{}
	nestOut := &swatchRefs{}
	nestIn := &swatchRefs{}
	second := &swatchRefs{}
	delayed := &swatchRefs{}

	darkPreview := theme.Compute(true, theme.AccentViolet, 0.5)
	// 内层浅色预览对 OnAccent 与 Ok 也赋予区别于默认深色的自定义皮肤值，避免同色巧合掩盖跨作用域动画缺陷。
	nestedLightPreview := theme.ApplySkin(
		theme.Compute(false, theme.AccentAmber, 0.5),
		theme.SkinOverride{
			Key:      "t2-nested-light",
			Dark:     false,
			Accent:   theme.AccentAmber,
			OnAccent: s.Hex("#18181b"),
			Ok:       s.Hex("#15803d"),
		},
	)
	secondAccentPreview := theme.Compute(true, theme.AccentRose, 0.5)

	tt := ui.NewTesterWith(func() {
		mounts++
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     st.dark.Get(),
				Accent:   st.accent.Get(),
				Contrast: 0.5,
				Reduced:  st.reduced.Get(),
				UIFont:   st.uiFont.Get(),
			}
		})
		theme.Bind(res)

		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(4), s.Gap(4),
			s.Background(theme.Color(func(p theme.Palette) s.Color { return p.Shell })),
		).Children(func() {
			// 1. 窗口根作用域
			mountSwatchGrid(useNative, withLiveHover, mainRefs)

			if includePreviews {
				// 2. 明暗相反的局部 ThemedBox 嵌套预览（外层深色 Violet，内层浅色自定义皮肤 Amber）
				theme.ThemedBox(darkPreview, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						mountSwatchGrid(useNative, withLiveHover, nestOut)
						theme.ThemedBox(nestedLightPreview, func() {
							mountSwatchGrid(useNative, withLiveHover, nestIn)
						}).Style(s.Width(s.Fill))
						// 4. 预览内延迟生成的列表行（刻意不调用 CaptureScope，验证 ThemedBox 节点作用域透传）
						ui.List(st.rows, func(v string) string { return v }, func(_ string, _ ui.ListRow) {
							mountSwatchGrid(useNative, withLiveHover, delayed)
						}).RowHeight(24).Style(s.Width(s.Fill), s.Height(28))
					})
				}).Style(s.Width(s.Fill))

				// 3. 第二张使用不同强调色的预览（深色 Rose）
				theme.ThemedBox(secondAccentPreview, func() {
					mountSwatchGrid(useNative, withLiveHover, second)
				}).Style(s.Width(s.Fill))
			}
		})
	}, 540, 220, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})

	return windowPair{
		tester:   tt,
		mounts:   &mounts,
		mainRefs: mainRefs,
		nestOut:  nestOut,
		nestIn:   nestIn,
		second:   second,
		delayed:  delayed,
	}
}

func absDiffU8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func rectMaxChannelDiff(imgA, imgB *image.RGBA, r ui.Rect) (maxDiff int, pxA, pxB color.RGBA) {
	bA, bB := imgA.Bounds(), imgB.Bounds()
	x0 := max(bA.Min.X, int(r.X))
	y0 := max(bA.Min.Y, int(r.Y))
	x1 := min(min(bA.Max.X, bB.Max.X), int(r.X+r.W))
	y1 := min(min(bA.Max.Y, bB.Max.Y), int(r.Y+r.H))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			a := imgA.RGBAAt(x, y)
			b := imgB.RGBAAt(x, y)
			d := max(max(absDiffU8(a.R, b.R), absDiffU8(a.G, b.G)), max(absDiffU8(a.B, b.B), absDiffU8(a.A, b.A)))
			if d > maxDiff {
				maxDiff = d
				pxA, pxB = a, b
			}
		}
	}
	return maxDiff, pxA, pxB
}

type fieldFailure struct {
	scope   string
	moment  string
	maxDiff int
	pxA     color.RGBA
	pxB     color.RGBA
}

type fieldParityReport struct {
	plumeName  string
	nativeName string
	maxDiff    int
	firstFail  *fieldFailure
	byMoment   map[string]int
}

func runThirteenMappingParitySuite(t *testing.T, withLiveHover bool) []fieldParityReport {
	t.Helper()
	stA := parityHarnessState{
		dark:    ui.NewSignal(false),
		accent:  ui.NewSignal(theme.AccentBlue),
		reduced: ui.NewSignal(false),
		uiFont:  ui.NewSignal(""),
		rows:    ui.NewSignalFunc([]string{}, func(a, b []string) bool { return len(a) == len(b) }),
	}
	stB := parityHarnessState{
		dark:    ui.NewSignal(false),
		accent:  ui.NewSignal(theme.AccentBlue),
		reduced: ui.NewSignal(false),
		uiFont:  ui.NewSignal(""),
		rows:    ui.NewSignalFunc([]string{}, func(a, b []string) bool { return len(a) == len(b) }),
	}

	mainA := newParityWindow(stA, false, withLiveHover, true)
	defer mainA.tester.Close()
	mainB := newParityWindow(stB, true, withLiveHover, true)
	defer mainB.tester.Close()

	popA := newParityWindow(stA, false, withLiveHover, false)
	defer popA.tester.Close()
	popB := newParityWindow(stB, true, withLiveHover, false)
	defer popB.tester.Close()
	popA.tester.SetWindowActive(false)
	popB.tester.SetWindowActive(false)

	// 延迟生成列表行：先首帧挂载，再动态写入列表行，验证 ThemedBox 延迟行作用域。
	mainA.tester.Frame()
	mainB.tester.Frame()
	popA.tester.Frame()
	popB.tester.Frame()
	stA.rows.Set([]string{"lazy-row-1"})
	stB.rows.Set([]string{"lazy-row-1"})
	mainA.tester.Frame()
	mainB.tester.Frame()

	reports := make([]fieldParityReport, len(t2CandidateMappings))
	for i, tc := range t2CandidateMappings {
		reports[i] = fieldParityReport{
			plumeName:  tc.plumeName,
			nativeName: tc.nativeName,
			byMoment:   map[string]int{},
		}
	}

	sampleAll := func(moment string) {
		t.Helper()
		if *mainA.mounts != 1 || *mainB.mounts != 1 || *popA.mounts != 1 || *popB.mounts != 1 {
			t.Fatalf("%s: 发生根重建 mainA=%d mainB=%d popA=%d popB=%d",
				moment, *mainA.mounts, *mainB.mounts, *popA.mounts, *popB.mounts)
		}
		imgMainA, imgMainB := mainA.tester.Image(), mainB.tester.Image()
		imgPopA, imgPopB := popA.tester.Image(), popB.tester.Image()

		type scopeCheck struct {
			name string
			imgA *image.RGBA
			imgB *image.RGBA
			refA *swatchRefs
			refB *swatchRefs
		}
		scopes := []scopeCheck{
			{"main-window", imgMainA, imgMainB, mainA.mainRefs, mainB.mainRefs},
			{"inactive-popout", imgPopA, imgPopB, popA.mainRefs, popB.mainRefs},
			{"nested-dark-preview", imgMainA, imgMainB, mainA.nestOut, mainB.nestOut},
			{"nested-inner-light-preview", imgMainA, imgMainB, mainA.nestIn, mainB.nestIn},
			{"second-accent-preview", imgMainA, imgMainB, mainA.second, mainB.second},
			{"delayed-list-row", imgMainA, imgMainB, mainA.delayed, mainB.delayed},
		}

		for _, sc := range scopes {
			for i := range t2CandidateMappings {
				elA, elB := sc.refA.boxes[i], sc.refB.boxes[i]
				if !elA.Valid() || !elB.Valid() {
					t.Fatalf("%s/%s/%s: 采样元素未挂载 validA=%v validB=%v",
						moment, sc.name, t2CandidateMappings[i].plumeName, elA.Valid(), elB.Valid())
				}
				rA, rB := elA.Bounds(), elB.Bounds()
				if rA != rB || rA.W <= 0 || rA.H <= 0 {
					t.Fatalf("%s/%s/%s: 对照元素几何不一致 rA=%+v rB=%+v",
						moment, sc.name, t2CandidateMappings[i].plumeName, rA, rB)
				}
				diff, pxA, pxB := rectMaxChannelDiff(sc.imgA, sc.imgB, rA)
				if diff > reports[i].byMoment[moment] {
					reports[i].byMoment[moment] = diff
				}
				if diff > reports[i].maxDiff {
					reports[i].maxDiff = diff
				}
				if diff > 0 && reports[i].firstFail == nil {
					reports[i].firstFail = &fieldFailure{
						scope:   sc.name,
						moment:  moment,
						maxDiff: diff,
						pxA:     pxA,
						pxB:     pxB,
					}
				}
			}
		}
	}

	stepBoth := func(d time.Duration) {
		mainA.tester.Advance(d)
		mainB.tester.Advance(d)
		popA.tester.Advance(d)
		popB.tester.Advance(d)
	}
	frameBoth := func() {
		mainA.tester.Frame()
		mainB.tester.Frame()
		popA.tester.Frame()
		popB.tester.Frame()
	}

	sampleAll("t0_first_frame")

	stA.dark.Set(true)
	stB.dark.Set(true)
	stepBoth(96 * time.Millisecond)
	sampleAll("t1_mid_190ms")

	stA.dark.Set(false)
	stB.dark.Set(false)
	stepBoth(64 * time.Millisecond)
	sampleAll("t2_reversal_64ms")

	stA.dark.Set(true)
	stB.dark.Set(true)
	stepBoth(240 * time.Millisecond)
	frameBoth()
	sampleAll("t3_settled_end")

	mainA.tester.SetWindowActive(false)
	mainB.tester.SetWindowActive(false)
	frameBoth()
	sampleAll("t4_window_inactive")

	mainA.tester.SetWindowActive(true)
	mainB.tester.SetWindowActive(true)
	frameBoth()

	stA.accent.Set(theme.AccentEmerald)
	stB.accent.Set(theme.AccentEmerald)
	stepBoth(64 * time.Millisecond)
	sampleAll("t5_accent_mid")
	stepBoth(180 * time.Millisecond)
	frameBoth()
	sampleAll("t5_accent_end")

	stA.uiFont.Set("Helvetica")
	stB.uiFont.Set("Helvetica")
	frameBoth()
	sampleAll("t6_font_switch")

	stA.reduced.Set(true)
	stB.reduced.Set(true)
	frameBoth()
	stA.dark.Set(false)
	stB.dark.Set(false)
	frameBoth()
	sampleAll("t7_reduced_instant")

	moments := []string{
		"t0_first_frame", "t1_mid_190ms", "t2_reversal_64ms", "t3_settled_end",
		"t4_window_inactive", "t5_accent_mid", "t5_accent_end", "t6_font_switch", "t7_reduced_instant",
	}
	for _, rep := range reports {
		status := "PASS(maxDiff=0)"
		detail := ""
		if rep.firstFail != nil {
			status = fmt.Sprintf("FAIL(maxDiff=%d)", rep.maxDiff)
			detail = fmt.Sprintf(" firstFail=(scope=%s moment=%s diff=%d A=%v B=%v)",
				rep.firstFail.scope, rep.firstFail.moment, rep.firstFail.maxDiff, rep.firstFail.pxA, rep.firstFail.pxB)
		}
		var perMoment string
		for _, m := range moments {
			perMoment += fmt.Sprintf(" %s=%d", m, rep.byMoment[m])
		}
		t.Logf("[liveHover=%v] %-10s -> %-14s | %-16s |%s%s", withLiveHover, rep.plumeName, rep.nativeName, status, perMoment, detail)
	}

	for name, tt := range map[string]*ui.Tester{
		"mainA": mainA.tester, "mainB": mainB.tester, "popA": popA.tester, "popB": popB.tester,
	} {
		if u := tt.Untracked(); len(u) > 0 {
			t.Fatalf("%s Untracked=%v", name, u)
		}
		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Fatalf("%s OwnedWrites=%v", name, w)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Fatalf("%s StaticEffects=%v", name, se)
		}
	}
	return reports
}

func TestT2ThirteenPaletteMappingsPixelParity(t *testing.T) {
	t.Run("static_controls_without_color_transition", func(t *testing.T) {
		reports := runThirteenMappingParitySuite(t, false)
		for _, rep := range reports {
			if rep.plumeName == "Accent" {
				if rep.firstFail == nil {
					t.Fatalf("静态控件下 Accent 预期在失焦窗口因 InactiveAccent 出现色差，但 maxDiff=0")
				}
				continue
			}
			if rep.maxDiff != 0 {
				t.Fatalf("静态控件映射 %s -> %s 未达到逐通道 maxDiff==0: maxDiff=%d firstFail=%+v",
					rep.plumeName, rep.nativeName, rep.maxDiff, rep.firstFail)
			}
		}
	})

	t.Run("interactive_controls_with_live_hover", func(t *testing.T) {
		reports := runThirteenMappingParitySuite(t, true)
		// 记录 MyGo v1.0.0-beta.8 themeTransition 在失焦时用窗口外层主题解析 ThemedBox 节点色板的实测行为：
		// 所有带 Colors 过渡的候选字段在明暗相反的 ThemedBox 失焦帧均会产生跨作用域闪色。
		for _, rep := range reports {
			if rep.firstFail == nil {
				t.Fatalf("带 LiveHover 的交互控件下，%s -> %s 预期捕获 MyGo themeTransition/InactiveAccent 色差，却意外为 0",
					rep.plumeName, rep.nativeName)
			}
		}
	})
}
