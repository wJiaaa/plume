// theme_key_test.go 验证 ui.ThemeKey[ui.Reader[...]] 架构核心不变量：
// 1. 调节 motion / markdownstyle / pointerCursor 信号时窗口 c.SetThemes 调用次数严格为 0；
// 2. 明暗切换、190ms Oklab 过渡中帧与落定帧以及 UIFont 切换后，所有附着的 ThemeKey 读取器完整保留；
// 3. ThemedBox 局部作用域与附加 ThemeKey 自动向延迟 Show/List/MenuBase/Popover/PreviewCardBase 透传；
// 4. BuildUITheme 统一默认焦点环（FocusRingOffset=1.5、Focus=Accent.Alpha(Lerp(0.45, 0.58, DarkMix))）且严禁开启 DisableAutoDimming。
package theme_test

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func TestMotionMarkdownPointerSignalChangesZeroSetThemesAndSurviveTransition(t *testing.T) {
	darkSig := ui.NewSignal(false)
	fontSig := ui.NewSignal("")
	motionPresetSig := ui.NewSignal(motion.PresetClear)
	mdPresetSig := ui.NewSignal(markdownstyle.PresetAiry)
	pointerSig := ui.NewSignal(true)

	clearProf := motion.Resolve(motion.Preset(motion.PresetClear), false)
	breatheProf := motion.Resolve(motion.Preset(motion.PresetBreathe), false)
	instantProf := motion.Resolve(motion.Preset(motion.PresetInstant), false)

	themeChanges := 0
	var gotMotion motion.Profile
	var gotMDPreset markdownstyle.PresetID
	var gotCursor s.CursorShape
	var rootCtx *ui.Context

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		rootCtx = c

		// 在窗口挂载前注册计数 Watch，精确捕获挂载期与后续全部 c.SetThemes 触发次数：
		// 整个 NewResolver + theme.Bind 完整挂载链路必须严格只调用 1 次 c.SetThemes。
		firstWatch := true
		ui.Watch(c.Theme, func(_, _ *ui.Theme) {
			if firstWatch {
				firstWatch = false
				return
			}
			themeChanges++
		})

		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				UIFont:   fontSig.Get(),
			}
		})
		theme.Bind(
			res,
			motion.Attach(ui.NewMemo(func() motion.Profile {
				return motion.Resolve(motion.Preset(motionPresetSig.Get()), false)
			})),
			markdownstyle.Attach(ui.NewMemo(func() markdownstyle.Profile {
				return markdownstyle.Resolve(markdownstyle.Preset(mdPresetSig.Get()))
			})),
			theme.AttachPointerCursor(pointerSig),
		)

		mr := motion.Reader()
		mdr := markdownstyle.Reader()
		curFn := theme.ControlCursor()
		ui.Effect(func() {
			gotMotion = mr.Get()
			gotMDPreset = mdr.Get().Params.Base
			gotCursor = curFn()
		})

		ui.Box().Style(s.Width(100), s.Height(40), s.Background(s.Palette.Background))
	}, 200, 100, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
	defer tt.Close()

	tt.Frame()
	if themeChanges != 1 {
		t.Fatalf("窗口完整挂载链路（Resolver + Bind + motion/markdownstyle/pointer）必须严格触发 1 次 SetThemes，got=%d", themeChanges)
	}
	if gotMotion != clearProf || gotMDPreset != markdownstyle.PresetAiry || gotCursor != s.CursorPointer {
		t.Fatalf("初始 ThemeKey 绑定异常：motion=%+v md=%s cursor=%v", gotMotion.Content, gotMDPreset, gotCursor)
	}

	// 1. 连续修改 motion / markdownstyle / pointer 信号：必须实时生效，且窗口 SetThemes 次数严格保持 1（零新增）。
	themeBefore := ui.Untrack(rootCtx.Theme)
	motionPresetSig.Set(motion.PresetFocus)
	mdPresetSig.Set(markdownstyle.PresetCompact)
	pointerSig.Set(false)
	tt.Frame()

	motionPresetSig.Set(motion.PresetBreathe)
	mdPresetSig.Set(markdownstyle.PresetCodex)
	pointerSig.Set(true)
	tt.Frame()

	if themeChanges != 1 {
		t.Fatalf("修改 motion/markdownstyle/pointer 信号严禁新增窗口 SetThemes，实际累计 %d 次", themeChanges)
	}
	if ui.Untrack(rootCtx.Theme) != themeBefore {
		t.Fatal("修改 motion/markdownstyle/pointer 信号不得替换窗口 *ui.Theme 指针")
	}
	if gotMotion != breatheProf || gotMDPreset != markdownstyle.PresetCodex || gotCursor != s.CursorPointer {
		t.Fatalf("信号变更未实时送达读取器：motion=%+v md=%s cursor=%v", gotMotion.Content, gotMDPreset, gotCursor)
	}

	// 2. 触发明暗 190ms Oklab 过渡与 UIFont 切换：确认 ThemeKey 扩展在每一帧与落定后均完整保留不丢失。
	darkSig.Set(true)
	for _, dt := range []time.Duration{48 * time.Millisecond, 64 * time.Millisecond, 200 * time.Millisecond} {
		tt.Advance(dt)
		tt.Frame()
	}
	fontSig.Set("Helvetica")
	tt.Frame()

	if themeChanges <= 1 {
		t.Fatal("明暗过渡与字体切换应正常触发窗口 SetThemes 计数")
	}
	countAfterTransition := themeChanges
	if ui.Untrack(rootCtx.Theme).Font != "Helvetica" {
		t.Fatalf("字体切换后窗口 ui.Theme.Font 未更新：got=%q", ui.Untrack(rootCtx.Theme).Font)
	}

	// 3. 在 190ms 过渡与字体切换完成后，再次修改 motion/markdownstyle/pointer，仍须 0 次 SetThemes 且读取器保持绑定。
	motionPresetSig.Set(motion.PresetInstant)
	mdPresetSig.Set(markdownstyle.PresetMinimal)
	pointerSig.Set(false)
	tt.Frame()

	if themeChanges != countAfterTransition {
		t.Fatalf("过渡后修改 motion/markdownstyle/pointer 仍应触发 0 次 SetThemes：before=%d after=%d",
			countAfterTransition, themeChanges)
	}
	if gotMotion != instantProf || gotMDPreset != markdownstyle.PresetMinimal || gotCursor != s.CursorDefault {
		t.Fatalf("过渡后读取器失联：motion=%+v md=%s cursor=%v", gotMotion.Content, gotMDPreset, gotCursor)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}

// TestExtensionsPreservedForNewlyMountedNodesAfterTransition 验证 190ms 主题过渡与切肤后，
// 延迟挂载的新组件通过 motion.Reader()/markdownstyle.Reader()/theme.ControlCursor()/theme.Reader() 仍能直接读到窗口绑定。
func TestExtensionsPreservedForNewlyMountedNodesAfterTransition(t *testing.T) {
	darkSig := ui.NewSignal(false)
	showLate := ui.NewSignal(false)
	focusProf := motion.Resolve(motion.Preset(motion.PresetFocus), false)
	motionSig := ui.NewSignal(focusProf)
	mdSig := ui.NewSignal(markdownstyle.Resolve(markdownstyle.Preset(markdownstyle.PresetCompact)))
	pointerSig := ui.NewSignal(false)

	var lateMotion motion.Profile
	var lateMD markdownstyle.PresetID
	var lateMDBound bool
	var lateCursor s.CursorShape
	var latePalDarkMix float32

	tt := ui.NewTesterWith(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentViolet, Contrast: 0.5}
		})
		theme.Bind(
			res,
			motion.Attach(motionSig),
			markdownstyle.Attach(mdSig),
			theme.AttachPointerCursor(pointerSig),
		)

		ui.Show(showLate, func() {
			lateMotion = motion.Peek()
			lateMDBound = markdownstyle.IsBound()
			lateMD = markdownstyle.Peek().Params.Base
			lateCursor = ui.Untrack(theme.ControlCursor())
			latePalDarkMix = theme.Peek().DarkMix
		})
	}, 160, 100, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
	defer tt.Close()

	tt.Frame()
	darkSig.Set(true)
	tt.Advance(80 * time.Millisecond)
	tt.Advance(240 * time.Millisecond)
	tt.Frame()

	showLate.Set(true)
	tt.Frame()

	if lateMotion != focusProf || !lateMDBound || lateMD != markdownstyle.PresetCompact || lateCursor != s.CursorDefault || latePalDarkMix < 0.99 {
		t.Fatalf("过渡后延迟挂载节点丢失 ThemeKey 扩展：motion=%+v mdBound=%v md=%s cursor=%v darkMix=%.2f",
			lateMotion.Content, lateMDBound, lateMD, lateCursor, latePalDarkMix)
	}
}

// TestThemedBoxPropagatesThemeKeysIntoMenuPopoverAndPreviewCard 验证 ThemedBox + 附加 ThemeKey
// 无需手工捕获或覆写全局栈，即可自动向下透传到延迟打开的 MenuBase、PopoverBase 与 PreviewCardBase 浮层。
func TestThemedBoxPropagatesThemeKeysIntoMenuPopoverAndPreviewCard(t *testing.T) {
	darkSig := ui.NewSignal(false)
	menuOpen := ui.NewSignal(false)
	popOpen := ui.NewSignal(false)
	cardOpen := ui.NewSignal(false)

	previewPal := theme.Compute(true, theme.AccentRose, 0.5)
	previewMD := ui.NewSignal(markdownstyle.Resolve(markdownstyle.Preset(markdownstyle.PresetCompact)))
	windowMD := markdownstyle.StaticReader(markdownstyle.Resolve(markdownstyle.Preset(markdownstyle.PresetAiry)))

	var menuAccent, popAccent, cardAccent s.Color
	var menuMDPreset, popMDPreset, cardMDPreset markdownstyle.PresetID

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res, markdownstyle.Attach(windowMD))

		theme.ThemedBox(previewPal, func() {
			btn := ui.Box().Style(s.Width(60), s.Height(24))
			m := btn.MenuBase(menuOpen)
			m.Popup(func(panel ui.Element) {
				menuAccent = theme.Peek().Accent
				menuMDPreset = markdownstyle.Peek().Params.Base
				panel.Children(func() { ui.Text("menu") })
			})

			ui.PopoverBase(btn, popOpen, func(panel ui.Element) {
				popAccent = theme.Peek().Accent
				popMDPreset = markdownstyle.Peek().Params.Base
				panel.Children(func() { ui.Text("pop") })
			})

			ui.PreviewCardBase(btn, func(panel ui.Element) {
				cardAccent = theme.Peek().Accent
				cardMDPreset = markdownstyle.Peek().Params.Base
				panel.Children(func() { ui.Text("card") })
			}, ui.PreviewCardOptions{Open: cardOpen, Delay: -1})
		}, markdownstyle.Attach(previewMD)).Style(s.Width(s.Fill), s.Background(s.Transparent))
	}, 260, 180)
	defer tt.Close()

	tt.Frame()
	menuOpen.Set(true)
	popOpen.Set(true)
	cardOpen.Set(true)
	tt.Frame()

	if menuAccent != previewPal.Accent || popAccent != previewPal.Accent || cardAccent != previewPal.Accent {
		t.Fatalf("ThemedBox 浮层未继承局部色板：menu=%v pop=%v card=%v want=%v", menuAccent, popAccent, cardAccent, previewPal.Accent)
	}
	if menuMDPreset != markdownstyle.PresetCompact || popMDPreset != markdownstyle.PresetCompact || cardMDPreset != markdownstyle.PresetCompact {
		t.Fatalf("ThemedBox 浮层未继承局部 markdownstyle：menu=%s pop=%s card=%s want=%s",
			menuMDPreset, popMDPreset, cardMDPreset, markdownstyle.PresetCompact)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}

// TestBuildUIThemeUnifiedDefaultFocusRingAndAutoDimmingGuard 验证 BuildUITheme 统一默认焦点环
// （FocusRingOffset=1.5、Focus 透明度 0.45→0.58）且严禁开启 DisableAutoDimming。
func TestBuildUIThemeUnifiedDefaultFocusRingAndAutoDimmingGuard(t *testing.T) {
	light := theme.Compute(false, theme.AccentBlue, 0.5)
	dark := theme.Compute(true, theme.AccentEmerald, 0.5)
	mid := theme.Mix(light, dark, 0.5)

	for _, tc := range []struct {
		name string
		p    theme.Palette
		dark bool
	}{
		{"light", light, false},
		{"dark", dark, true},
		{"mid", mid, false},
	} {
		th := theme.BuildUITheme(tc.p, tc.dark, "")
		if th.FocusRingOffset != 1.5 {
			t.Fatalf("%s: BuildUITheme FocusRingOffset=%v, want 1.5", tc.name, th.FocusRingOffset)
		}
		wantFocus := tc.p.Accent.Alpha(theme.Lerp(0.45, 0.58, tc.p.DarkMix))
		if th.Focus != wantFocus {
			t.Fatalf("%s: BuildUITheme Focus=%+v, want %+v", tc.name, th.Focus, wantFocus)
		}
		if th.DisableAutoDimming {
			t.Fatalf("%s: 严禁开启 DisableAutoDimming", tc.name)
		}
		if th.Dark != tc.dark {
			t.Fatalf("%s: BuildUITheme Dark=%v, want %v", tc.name, th.Dark, tc.dark)
		}
	}
}

// TestBindNativeSingleSetThemesAndPreservesSystemLightDark 验证原生轻量窗经 theme.BindNative 一次挂载扩展：
// 1. 挂载期严格只触发 1 次 c.SetThemes；
// 2. 完整保留 MyGo 原生浅/深主题色彩与系统明暗切换；
// 3. 挂载的 motion / pointerCursor 读取器在浅深切换后持续生效且零额外 SetThemes。
func TestBindNativeSingleSetThemesAndPreservesSystemLightDark(t *testing.T) {
	focusProf := motion.Resolve(motion.Preset(motion.PresetFocus), false)
	breatheProf := motion.Resolve(motion.Preset(motion.PresetBreathe), false)
	motionSig := ui.NewSignal(focusProf)
	pointerSig := ui.NewSignal(false)
	showAfterDark := ui.NewSignal(false)

	themeChanges := 0
	var rootCtx *ui.Context
	var gotMotion, lateMotion motion.Profile
	var gotCursor, lateCursor s.CursorShape

	tt := ui.NewTester(func() {
		c := ui.Current()
		rootCtx = c
		firstWatch := true
		ui.Watch(c.Theme, func(_, _ *ui.Theme) {
			if firstWatch {
				firstWatch = false
				return
			}
			themeChanges++
		})

		theme.BindNative(
			motion.Attach(motionSig),
			theme.AttachPointerCursor(pointerSig),
		)

		mr := motion.Reader()
		curFn := theme.ControlCursor()
		ui.Effect(func() {
			gotMotion = mr.Get()
			gotCursor = curFn()
		})
		ui.Show(showAfterDark, func() {
			lateMotion = motion.Peek()
			lateCursor = ui.Untrack(theme.ControlCursor())
		})
	}, 160, 80)
	defer tt.Close()

	tt.Frame()
	if themeChanges != 1 {
		t.Fatalf("BindNative 挂载期必须严格触发 1 次 SetThemes，got=%d", themeChanges)
	}
	lightTh := ui.Untrack(rootCtx.Theme)
	if lightTh.Dark || lightTh.Background != ui.LightTheme().Background {
		t.Fatalf("BindNative 浅色窗口应保持 MyGo 原生浅色：dark=%v bg=%+v", lightTh.Dark, lightTh.Background)
	}
	if gotMotion != focusProf || gotCursor != s.CursorDefault {
		t.Fatalf("BindNative 初始扩展读取异常：motion=%+v cursor=%v", gotMotion.Content, gotCursor)
	}

	// 修改扩展信号不触发 SetThemes。
	motionSig.Set(breatheProf)
	pointerSig.Set(true)
	tt.Frame()
	if themeChanges != 1 {
		t.Fatalf("BindNative 后修改扩展信号严禁触发 SetThemes，got=%d", themeChanges)
	}
	if gotMotion != breatheProf || gotCursor != s.CursorPointer {
		t.Fatalf("BindNative 扩展更新失败：motion=%+v cursor=%v", gotMotion.Content, gotCursor)
	}

	// 系统外观切深色：保留原生深色且延迟挂载节点仍继承扩展。
	tt.SetDark(true)
	showAfterDark.Set(true)
	tt.Frame()
	darkTh := ui.Untrack(rootCtx.Theme)
	if !darkTh.Dark || darkTh.Background != ui.DarkTheme().Background {
		t.Fatalf("BindNative 切系统深色应保持 MyGo 原生深色：dark=%v bg=%+v", darkTh.Dark, darkTh.Background)
	}
	if lateMotion != breatheProf || lateCursor != s.CursorPointer {
		t.Fatalf("BindNative 切深色后丢失扩展：motion=%+v cursor=%v", lateMotion.Content, lateCursor)
	}
}
