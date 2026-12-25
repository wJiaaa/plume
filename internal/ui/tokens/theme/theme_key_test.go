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

	themeChangesAfterMount := 0
	var gotMotion motion.Profile
	var gotMDPreset markdownstyle.PresetID
	var gotCursor s.CursorShape
	var rootCtx *ui.Context

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		rootCtx = c

		// 模拟主窗与副窗的混合挂载顺序：先挂载 pointer，再挂载 Resolver，再挂载 theme/motion/markdownstyle。
		theme.BindPointerCursor(pointerSig)
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				UIFont:   fontSig.Get(),
			}
		})
		theme.Bind(res)
		motion.Bind(ui.NewMemo(func() motion.Profile {
			return motion.Resolve(motion.Preset(motionPresetSig.Get()), false)
		}))
		markdownstyle.Bind(ui.NewMemo(func() markdownstyle.Profile {
			return markdownstyle.Resolve(markdownstyle.Preset(mdPresetSig.Get()))
		}))

		// 跳过首帧挂载后计数，精确捕获后续每一次窗口 *ui.Theme 指针切换（即 c.SetThemes 触发次数）。
		firstTheme := true
		ui.Watch(c.Theme, func(_, _ *ui.Theme) {
			if firstTheme {
				firstTheme = false
				return
			}
			themeChangesAfterMount++
		})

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
	if themeChangesAfterMount != 0 {
		t.Fatalf("初始挂载后不应有额外 SetThemes，got=%d", themeChangesAfterMount)
	}
	if gotMotion != clearProf || gotMDPreset != markdownstyle.PresetAiry || gotCursor != s.CursorPointer {
		t.Fatalf("初始 ThemeKey 绑定异常：motion=%+v md=%s cursor=%v", gotMotion.Content, gotMDPreset, gotCursor)
	}

	// 1. 连续修改 motion / markdownstyle / pointer 信号：必须实时生效，且窗口 SetThemes 次数严格为 0。
	themeBefore := ui.Untrack(rootCtx.Theme)
	motionPresetSig.Set(motion.PresetFocus)
	mdPresetSig.Set(markdownstyle.PresetCompact)
	pointerSig.Set(false)
	tt.Frame()

	motionPresetSig.Set(motion.PresetBreathe)
	mdPresetSig.Set(markdownstyle.PresetCodex)
	pointerSig.Set(true)
	tt.Frame()

	if themeChangesAfterMount != 0 {
		t.Fatalf("修改 motion/markdownstyle/pointer 信号严禁触发窗口 SetThemes，实际触发 %d 次", themeChangesAfterMount)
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

	if themeChangesAfterMount == 0 {
		t.Fatal("明暗过渡与字体切换应正常触发窗口 SetThemes 计数")
	}
	countAfterTransition := themeChangesAfterMount
	if ui.Untrack(rootCtx.Theme).Font != "Helvetica" {
		t.Fatalf("字体切换后窗口 ui.Theme.Font 未更新：got=%q", ui.Untrack(rootCtx.Theme).Font)
	}

	// 3. 在 190ms 过渡与字体切换完成后，再次修改 motion/markdownstyle/pointer，仍须 0 次 SetThemes 且读取器保持绑定。
	motionPresetSig.Set(motion.PresetInstant)
	mdPresetSig.Set(markdownstyle.PresetMinimal)
	pointerSig.Set(false)
	tt.Frame()

	if themeChangesAfterMount != countAfterTransition {
		t.Fatalf("过渡后修改 motion/markdownstyle/pointer 仍应触发 0 次 SetThemes：before=%d after=%d",
			countAfterTransition, themeChangesAfterMount)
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
		theme.Bind(res)
		motion.Bind(motionSig)
		markdownstyle.Bind(mdSig)
		theme.BindPointerCursor(pointerSig)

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
		theme.Bind(res)
		markdownstyle.Bind(windowMD)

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
		}, func(th *ui.Theme) *ui.Theme {
			return markdownstyle.Attach(th, previewMD)
		}).Style(s.Width(s.Fill), s.Background(s.Transparent))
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
