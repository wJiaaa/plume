// skin_test.go 覆盖启用皮肤时对比度/强调色响应与 contextThemeSyncer 全部语义色通道缓存更新。
package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestResolveWithSkinRespondsToContrastAndFallbackAccent(t *testing.T) {
	skin := &SkinOverride{
		Key:   "workshop-demo",
		Dark:  false,
		Shell: s.Hex("#f5f5f5"),
	}
	accent := ui.NewSignal(s.Hex("#339cff"))
	contrast := ui.NewSignal(1.0)
	var pal *Resolver
	tester := ui.NewTester(func() {
		pal = NewResolver(func() Target {
			return Target{
				Dark:     false,
				Accent:   accent.Get(),
				Contrast: contrast.Get(),
				Skin:     skin,
				Reduced:  true,
			}
		})
	}, 400, 300)

	tester.Frame()
	p1 := pal.Peek()

	// 1. 提高对比度后，未由皮肤硬写的衍生前景/边线色必须随 contrast 改变，不得命中旧缓存。
	contrast.Set(1.6)
	tester.Frame()
	p2 := pal.Peek()
	if p2.InkMuted == p1.InkMuted && p2.Line == p1.Line {
		t.Fatalf("启用皮肤后调整对比度应重算色板，却命中旧缓存：p1=%+v p2=%+v", p1, p2)
	}

	// 2. 皮肤未覆写 Accent（Alpha==0）时，调整用户强调色应实时反映到 Accent。
	accent.Set(s.Hex("#e04f5f"))
	tester.Frame()
	p3 := pal.Peek()
	if p3.Accent == p2.Accent {
		t.Fatalf("皮肤未覆写 Accent 时调整用户强调色应生效：p2.Accent=%+v p3.Accent=%+v", p2.Accent, p3.Accent)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}

func TestContextThemeSyncerUpdatesAllCustomChannels(t *testing.T) {
	base := Compute(false, s.Hex("#339cff"), 1.0)
	base.HasSkin = true
	cur := ui.NewSignal(base)
	var applied ui.Theme
	tester := ui.NewTester(func() {
		c := ui.Current()
		var syncer contextThemeSyncer
		ui.Effect(func() {
			p := cur.Get()
			ui.Untrack(func() struct{} {
				syncer.apply(c, p, "Inter", nil)
				applied = *c.Theme()
				return struct{}{}
			})
		})
	}, 400, 300)

	tester.Frame()

	// 仅改变此前缓存键漏检的 5 个通道，验证原生 ui.Theme 必须同步更新。
	next := base
	next.CardHover = s.Hex("#e1e4ea")
	next.Elevated = s.Hex("#d5d9e2")
	next.Line = s.Hex("#b8beca")
	next.InkMuted = s.Hex("#4b5563")
	next.OnAccent = s.Hex("#111111")
	cur.Set(next)
	tester.Frame()

	if applied.SurfaceHover != next.CardHover ||
		applied.SurfacePressed != next.Elevated ||
		applied.Border != next.Line ||
		applied.TextMuted != next.InkMuted ||
		applied.AccentText != next.OnAccent {
		t.Fatalf("contextThemeSyncer 缓存未检测到次级语义色通道变更：got=%+v want=(%v,%v,%v,%v,%v)",
			applied, next.CardHover, next.Elevated, next.Line, next.InkMuted, next.OnAccent)
	}
}

func TestSettingsSurfaceTokensFollowLightSkinAndCustomColors(t *testing.T) {
	// 1. 默认浅色保持 Airy Light 像素基线（#fafbfc / #f3f4f7 / #ffffff）。
	defLight := Compute(false, AccentBlue, 0.6)
	if defLight.SettingsBg != s.RGB(250, 251, 252) ||
		defLight.SettingsNav != s.RGB(243, 244, 247) ||
		defLight.SettingsCard != s.RGB(255, 255, 255) {
		t.Fatalf("默认浅色设置表面色偏离基线：bg=%+v nav=%+v card=%+v", defLight.SettingsBg, defLight.SettingsNav, defLight.SettingsCard)
	}

	// 2. 浅色皮肤（如 Mint Morning）必须将设置页画布、左导航与卡片跟随皮肤色值，不能停留在默认浅色。
	mint := SkinOverride{
		Key:      "light-mint",
		Dark:     false,
		Shell:    s.Hex("#F6FBF8"),
		Sidebar:  s.Hex("#EEF7F1"),
		Card:     s.Hex("#EDF6F0"),
		Float:    s.Hex("#FFFFFF"),
		LineSoft: s.Hex("#DCECE2"),
		Accent:   s.Hex("#0C875D"),
	}
	mintPal := ApplySkin(Compute(false, mint.Accent, 0.6), mint)
	if mintPal.SettingsBg != mint.Shell ||
		mintPal.SettingsNav != mint.Sidebar ||
		mintPal.SettingsCard != mint.Card ||
		mintPal.SettingsBorder != mint.LineSoft ||
		mintPal.SettingsCardBorder != mint.LineSoft ||
		mintPal.SettingsNavActive != mint.Shell {
		t.Fatalf("浅色皮肤设置表面未跟随皮肤色板：got=(bg=%+v nav=%+v active=%+v card=%+v border=%+v)",
			mintPal.SettingsBg, mintPal.SettingsNav, mintPal.SettingsNavActive, mintPal.SettingsCard, mintPal.SettingsBorder)
	}

	// 3. 当浅色皮肤的 Shell 与 Sidebar 同色时，导航选中态应回退到 Float 或 CardHover 保持可区分。
	flat := mint
	flat.Sidebar = flat.Shell
	flatPal := ApplySkin(Compute(false, flat.Accent, 0.6), flat)
	if flatPal.SettingsNavActive == flatPal.SettingsNav {
		t.Fatalf("同底浅色皮肤的导航选中态应与导航栏区分：active=%+v nav=%+v", flatPal.SettingsNavActive, flatPal.SettingsNav)
	}

	// 4. Oklab 过渡中段应连续插值，不在过渡末帧突变。
	mid := Mix(defLight, mintPal, 0.5)
	if mid.SettingsBg == defLight.SettingsBg || mid.SettingsBg == mintPal.SettingsBg {
		t.Fatalf("默认浅色到浅色皮肤过渡中段 SettingsBg 应连续插值：mid=%+v", mid.SettingsBg)
	}

	// 5. 自定义浅色基底色应同步更新设置表面；仅自定义深色基底时浅色模式仍保持默认浅色表面。
	customLight := ComputeWithColors(false, AccentBlue, 0.6, BaseColors{LightBg: s.Hex("#F8F4EC"), LightFg: s.Hex("#2C2A29")})
	if customLight.SettingsBg != s.Hex("#F8F4EC") || customLight.SettingsNav != customLight.Sidebar || customLight.SettingsCard != customLight.Card {
		t.Fatalf("自定义浅色基底未应用到设置表面：bg=%+v nav=%+v card=%+v", customLight.SettingsBg, customLight.SettingsNav, customLight.SettingsCard)
	}
	darkOnlyCustom := ComputeWithColors(false, AccentBlue, 0.6, BaseColors{DarkBg: s.Hex("#121614")})
	if darkOnlyCustom.SettingsBg != defLight.SettingsBg || darkOnlyCustom.SettingsCard != defLight.SettingsCard {
		t.Fatalf("仅自定义深色基底不应改动浅色模式默认设置表面：got=(%+v,%+v) want=(%+v,%+v)",
			darkOnlyCustom.SettingsBg, darkOnlyCustom.SettingsCard, defLight.SettingsBg, defLight.SettingsCard)
	}
}

func TestSkinWindowTintFallbackAndPlatformOuterOpacity(t *testing.T) {
	// 1. 浅色与深色皮肤省略 window-tint 时，不得回退为不透明 WindowBg（A==255），必须生成半透明 WindowTint。
	lightSkin := SkinOverride{
		Key:      "light-no-tint",
		Dark:     false,
		WindowBg: s.Hex("#F3F6FA"),
		Shell:    s.Hex("#FFFFFF"),
	}
	lightPal := ApplySkin(Compute(false, AccentBlue, 0.6), lightSkin)
	if lightPal.WindowTint != lightSkin.WindowBg.Alpha(lightWindowTintAlpha) {
		t.Fatalf("浅色皮肤无 window-tint 应派生半透明 WindowTint：got=%+v want=%+v",
			lightPal.WindowTint, lightSkin.WindowBg.Alpha(lightWindowTintAlpha))
	}
	if lightPal.WindowOuterColorFor("darwin", true) != lightPal.WindowTint {
		t.Fatalf("macOS 浅色皮肤外圈色应等于 WindowTint：got=%+v want=%+v",
			lightPal.WindowOuterColorFor("darwin", true), lightPal.WindowTint)
	}
	winLightSkinOuter := lightPal.WindowOuterColorFor("windows", true)
	if winLightSkinOuter.A == 0 || winLightSkinOuter.A >= lightPal.WindowTint.A {
		t.Fatalf("Windows 浅色皮肤外圈应按 Mica Alt 比例压低不透明度：winA=%d darwinA=%d",
			winLightSkinOuter.A, lightPal.WindowTint.A)
	}

	darkSkin := SkinOverride{
		Key:      "dark-no-tint",
		Dark:     true,
		WindowBg: s.Hex("#151922"),
		Shell:    s.Hex("#10131A"),
	}
	darkPal := ApplySkin(Compute(true, AccentBlue, 0.6), darkSkin)
	if darkPal.WindowTint != darkSkin.WindowBg.Alpha(darkWindowTintAlpha) {
		t.Fatalf("深色皮肤无 window-tint 应派生半透明 WindowTint：got=%+v want=%+v",
			darkPal.WindowTint, darkSkin.WindowBg.Alpha(darkWindowTintAlpha))
	}
	winDarkSkinOuter := darkPal.WindowOuterColorFor("windows", true)
	if winDarkSkinOuter.A == 0 || winDarkSkinOuter.A >= darkPal.WindowTint.A {
		t.Fatalf("Windows 深色皮肤外圈应按 Mica Alt 比例压低不透明度：winA=%d darwinA=%d",
			winDarkSkinOuter.A, darkPal.WindowTint.A)
	}

	// 2. 皮肤显式提供 window-tint 时，macOS 精确保留，Windows 按同一比例映射且在关闭材质时回到不透明 WindowBg。
	explicitTint := s.RGBA(0x11, 0x22, 0x33, 0.5)
	explicitSkin := darkSkin
	explicitSkin.WindowTint = explicitTint
	explicitPal := ApplySkin(Compute(true, AccentBlue, 0.6), explicitSkin)
	if explicitPal.WindowOuterColorFor("darwin", true) != explicitTint {
		t.Fatalf("macOS 应保留皮肤显式 window-tint：got=%+v want=%+v",
			explicitPal.WindowOuterColorFor("darwin", true), explicitTint)
	}
	winExplicit := explicitPal.WindowOuterColorFor("windows", true)
	if winExplicit.R != explicitTint.R || winExplicit.G != explicitTint.G || winExplicit.B != explicitTint.B ||
		winExplicit.A == 0 || winExplicit.A >= explicitTint.A {
		t.Fatalf("Windows 应保留显式色相并应用平台透明度：got=%+v explicit=%+v", winExplicit, explicitTint)
	}
	if got := explicitPal.WindowOuterColorFor("windows", false); got != explicitPal.WindowBg || got.A != 255 {
		t.Fatalf("Windows 关闭材质时应回退不透明 WindowBg：got=%+v want=%+v", got, explicitPal.WindowBg)
	}

	// 3. 自定义基底色与明暗过渡中段在 Windows 平台同样统一走平台不透明度与钟形缓冲包络。
	customLight := ComputeWithColors(false, AccentBlue, 0.6, BaseColors{LightBg: s.Hex("#F8F4EC"), LightFg: s.Hex("#2C2A29")})
	customDark := ComputeWithColors(true, AccentBlue, 0.6, BaseColors{DarkBg: s.Hex("#121614"), DarkFg: s.Hex("#EDF2EE")})
	winCustomLight := customLight.WindowOuterColorFor("windows", true)
	winCustomDark := customDark.WindowOuterColorFor("windows", true)
	if winCustomLight.A >= customLight.WindowTint.A || winCustomDark.A >= customDark.WindowTint.A {
		t.Fatalf("Windows 自定义色板外圈应保持低不透明度透出 Mica Alt：lightA=%d/%d darkA=%d/%d",
			winCustomLight.A, customLight.WindowTint.A, winCustomDark.A, customDark.WindowTint.A)
	}
	mid := Mix(customLight, customDark, 0.5)
	winMid := mid.WindowOuterColorFor("windows", true)
	if winMid.A <= winCustomLight.A || winMid.A <= winCustomDark.A {
		t.Fatalf("Windows 明暗过渡中段应经钟形包络抬高不透明度缓冲系统切换：midA=%d lightA=%d darkA=%d",
			winMid.A, winCustomLight.A, winCustomDark.A)
	}
}

func TestDrawWindowBackdropVibrancyScalingAcrossPlatformsAndTransitions(t *testing.T) {
	renderCenterR := func(p Palette, goos string, vibrancy bool) uint8 {
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(32), s.Height(32), s.Background(s.RGB(0, 0, 0))).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(painter *ui.Painter, r ui.Rect) {
					p.DrawWindowBackdropFor(painter, r, goos, vibrancy)
				})
			})
		}, 32, 32)
		defer tt.Close()
		tt.Frame()
		return tt.Image().RGBAAt(16, 16).R
	}
	nearByte := func(got, want uint8) bool {
		diff := int(got) - int(want)
		if diff < 0 {
			diff = -diff
		}
		return diff <= 2
	}

	lightSkin := SkinOverride{
		Key:          "grad-light",
		Dark:         false,
		HasBackdrop:  true,
		BackdropFrom: s.RGB(255, 255, 255),
		BackdropTo:   s.RGB(255, 255, 255),
		WindowBg:     s.Hex("#EEF2F8"),
		Shell:        s.Hex("#FFFFFF"),
	}
	darkSkin := SkinOverride{
		Key:          "grad-dark",
		Dark:         true,
		HasBackdrop:  true,
		BackdropFrom: s.RGB(255, 255, 255),
		BackdropTo:   s.RGB(255, 255, 255),
		WindowBg:     s.Hex("#141821"),
		Shell:        s.Hex("#0E1117"),
	}
	lightPal := ApplySkin(Compute(false, AccentBlue, 0.5), lightSkin)
	darkPal := ApplySkin(Compute(true, AccentBlue, 0.5), darkSkin)
	midPal := Mix(lightPal, darkPal, 0.5)

	// 1. vibrancy=false 时两端点均按 BackdropAlpha 全不透明绘制（255）。
	for _, goos := range []string{"darwin", "windows"} {
		if got := renderCenterR(lightPal, goos, false); got != 255 {
			t.Fatalf("%s vibrancy=false 浅色底纹应全不透明 255，got=%d", goos, got)
		}
		if got := renderCenterR(darkPal, goos, false); got != 255 {
			t.Fatalf("%s vibrancy=false 深色底纹应全不透明 255，got=%d", goos, got)
		}
	}

	// 2. vibrancy=true 时按与 WindowOuterColorFor 一致的平台不透明度与明暗过渡钟形包络缩放渐变端点。
	for _, goos := range []string{"darwin", "windows"} {
		lightR := renderCenterR(lightPal, goos, true)
		darkR := renderCenterR(darkPal, goos, true)
		midR := renderCenterR(midPal, goos, true)

		wantLight := lightPal.WindowOuterColorFor(goos, true).A
		wantDark := darkPal.WindowOuterColorFor(goos, true).A
		wantMid := midPal.WindowOuterColorFor(goos, true).A

		if !nearByte(lightR, wantLight) || lightR >= 255 {
			t.Fatalf("%s vibrancy=true 浅色底纹透明度不匹配 WindowOuterColorFor：got=%d want=%d", goos, lightR, wantLight)
		}
		if !nearByte(darkR, wantDark) || darkR >= 255 {
			t.Fatalf("%s vibrancy=true 深色底纹透明度不匹配 WindowOuterColorFor：got=%d want=%d", goos, darkR, wantDark)
		}
		if !nearByte(midR, wantMid) || midR <= lightR || midR <= darkR || midR >= 255 {
			t.Fatalf("%s vibrancy=true 明暗过渡中段应沿钟形包络平滑抬升并保持半透明：mid=%d light=%d dark=%d wantMid=%d",
				goos, midR, lightR, darkR, wantMid)
		}

		// BackdropAlpha 过渡中段（0.5）须与平台材质透明因子叠乘。
		halfPal := lightPal
		halfPal.BackdropAlpha = 0.5
		halfR := renderCenterR(halfPal, goos, true)
		wantHalf := uint8(int(wantLight) / 2)
		if !nearByte(halfR, wantHalf) || halfR >= lightR {
			t.Fatalf("%s vibrancy=true BackdropAlpha=0.5 应与外圈材质透明叠加：got=%d want~=%d full=%d",
				goos, halfR, wantHalf, lightR)
		}
	}

	// 3. Windows Mica Alt 下底纹不透明度必须严格低于 darwin，确保系统材质可透出。
	if winR, macR := renderCenterR(lightPal, "windows", true), renderCenterR(lightPal, "darwin", true); winR >= macR {
		t.Fatalf("Windows vibrancy 底纹不透明度应严格低于 darwin：win=%d darwin=%d", winR, macR)
	}
}
