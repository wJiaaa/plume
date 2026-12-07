// panel_skin_studio_backdrop.go 在换肤工坊顶部渲染「首页背景与质感」卡片：
// 支持全局背景图上传/清除、铺满/平铺、5 档浓度、7 滤镜、新对话/对话中位置开关与无偏色磨砂开关。
package skinstudio

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio/background"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSkinStudioBackdropCard(p theme.Palette, m locales.Messages) {
	reduced := a.ReduceMotion() || p.Reduced
	bg := a.Prefs.ChatBackground
	hasGlobal := bg != nil && background.IsValidFileName(bg.File)
	_, skinBG := a.activeSkinBackground()
	hasSkinBG := skinBG != nil

	grainSig := ui.NewSignal(a.Prefs.GrainEnabled())
	toggleGrain := func(on bool) {
		if on {
			a.Prefs.Grain = "grain"
		} else {
			a.Prefs.Grain = ""
		}
		a.SavePreferences()
		a.notifyPopout()
		a.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
	}

	ui.Column().Key("skin-backdrop-card").Style(
		s.Width(s.Fill), s.Padding(8, 12), s.Gap(8),
		s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Line),
	).Children(func() {
		// 卡片顶行：无全局图时与磨砂开关紧凑同排，有背景图时展开完整调节项，保持配色画廊首屏可见
		ui.Row().Key("skin-backdrop-head").Style(
			s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8),
		).Children(func() {
			ui.Icon(icons.FileImage).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted), s.NoShrink(true))
			ui.Text(m.BackdropCardTitle()).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink), s.NoShrink(true),
			)
			ui.Spacer()
			if hasGlobal {
				ui.Text(filepath.Base(bg.File)).Style(
					s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.MaxWidth(110),
				)
			}
			kit.PanelActionButton("skin-bg-upload", m.BackdropUpload(), p, func() {
				a.pickGlobalBackgroundImage(m)
			})
			if hasGlobal {
				kit.PanelActionButton("skin-bg-clear", m.BackdropClear(), p, func() {
					a.clearGlobalBackground()
					a.PushToast(ui.Toast{Title: m.BackdropClearedToast(), Type: "success"})
				})
			} else {
				ui.Row().Key("skin-backdrop-grain-inline").Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Text(m.BackdropGrainLabel()).Style(
						s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.NoShrink(true),
					).Tooltip(m.BackdropGrainDetail())
					kit.SettingsSwitch("skin-bg-grain", m.BackdropGrainLabel(), grainSig, reduced, p, toggleGrain)
				})
			}
		})

		if hasSkinBG {
			ui.Row().Key("skin-backdrop-override-hint").Style(
				s.Width(s.Fill), s.Padding(6, 10), s.Gap(8), s.Align(s.Center),
				s.Radius(p.RBtn), s.Background(p.AccentDim), s.BorderWidth(1), s.BorderColor(p.Accent.Alpha(0.28)),
			).Children(func() {
				ui.Icon(icons.Info).Style(s.Width(14), s.Height(14), s.TextColor(p.Accent), s.NoShrink(true))
				ui.Text(m.BackdropSkinOverrideHint()).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.35), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0),
				)
			})
		}

		// 存在全局背景图时展开详细调节项与独立磨砂行。
		if hasGlobal {
			a.buildBackdropFitAndStrength(p, m, bg, reduced)
			a.buildBackdropEffectChips(p, m, bg)
			a.buildBackdropPlacementRow(p, m, reduced)
			ui.Row().Key("skin-backdrop-grain-row").Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(8),
				s.Padding(6, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft),
			).Children(func() {
				ui.Text(m.BackdropGrainLabel()).Style(
					s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0),
				).Tooltip(m.BackdropGrainDetail())
				kit.SettingsSwitch("skin-bg-grain", m.BackdropGrainLabel(), grainSig, reduced, p, toggleGrain)
			})
		}
	})
}

func (a *view) buildBackdropFitAndStrength(p theme.Palette, m locales.Messages, bg *state.ChatBackgroundPrefs, reduced bool) {
	// 铺放方式：铺满 | 平铺
	ui.Row().Key("skin-bg-fit-row").Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(m.BackdropFitLabel()).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
		ui.Spacer()
		fitIdx := 0
		if background.NormalizeFit(background.FitMode(bg.Fit)) == background.FitTile {
			fitIdx = 1
		}
		fitSig := ui.NewSignal(fitIdx)
		fitLabels := []string{m.BackdropFitCover(), m.BackdropFitTile()}
		anim.PlumeSegmented(p, "skin-bg-fit-seg", fitSig, fitLabels, false, reduced, func(idx int) {
			cfg := a.ensureGlobalBackgroundPrefs()
			if idx == 1 {
				cfg.Fit = string(background.FitTile)
			} else {
				cfg.Fit = string(background.FitCover)
			}
			a.SavePreferences()
			a.notifyPopout()
			a.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
		})
	})

	// 5 档浓度刻度：[0.08, 0.16, 0.24, 0.38, 0.52]
	ui.Row().Key("skin-bg-strength-row").Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(m.BackdropStrengthLabel()).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
		ui.Spacer()
		curIdx := background.NearestStrengthPresetIndex(bg.Strength)
		ui.Row().Key("skin-bg-strength-pills").Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			for i, val := range background.StrengthPresets {
				preset := val
				active := i == curIdx
				label := fmt.Sprintf("%d%%", int(preset*100+0.5))
				a.buildBackdropOptionPill(fmt.Sprintf("skin-bg-str-%d", i), label, active, p, func() {
					cfg := a.ensureGlobalBackgroundPrefs()
					cfg.Strength = preset
					a.SavePreferences()
					a.notifyPopout()
					a.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
				})
			}
		})
	})
}

func (a *view) buildBackdropEffectChips(p theme.Palette, m locales.Messages, bg *state.ChatBackgroundPrefs) {
	curEff := background.NormalizeEffect(background.EffectMode(bg.Effect))
	ui.Column().Key("skin-bg-effects").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Text(m.BackdropEffectLabel()).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkMuted))
		ui.Row().Key("skin-bg-effect-pills").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
			for _, eff := range background.AllEffects {
				target := eff
				a.buildBackdropOptionPill("skin-bg-eff-"+string(eff), backdropEffectLabel(m, eff), curEff == eff, p, func() {
					cfg := a.ensureGlobalBackgroundPrefs()
					cfg.Effect = string(target)
					a.SavePreferences()
					a.notifyPopout()
					a.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
				})
			}
		})
	})
}

func (a *view) buildBackdropPlacementRow(p theme.Palette, m locales.Messages, reduced bool) {
	onNewSig := ui.NewSignal(a.Prefs.ChatBackgroundShowOnNewChat())
	inChatSig := ui.NewSignal(a.Prefs.ChatBackgroundShowInChat())
	ui.Row().Key("skin-bg-place-row").Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(12)).Children(func() {
		ui.Text(m.BackdropPlacementLabel()).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
		ui.Spacer()
		ui.Row().Key("skin-bg-place-new").Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(m.BackdropShowNewChat()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Ink))
			kit.SettingsSwitch("skin-bg-on-new", m.BackdropShowNewChat(), onNewSig, reduced, p, func(on bool) {
				cfg := a.ensureGlobalBackgroundPrefs()
				cfg.OnNewChat = state.BoolPtr(on)
				a.SavePreferences()
				a.notifyPopout()
				a.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
			})
		})
		ui.Row().Key("skin-bg-place-in").Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(m.BackdropShowInChat()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Ink))
			kit.SettingsSwitch("skin-bg-in-chat", m.BackdropShowInChat(), inChatSig, reduced, p, func(on bool) {
				cfg := a.ensureGlobalBackgroundPrefs()
				cfg.InChat = state.BoolPtr(on)
				a.SavePreferences()
				a.notifyPopout()
				a.Signals.Notify(kit.DomainTheme, kit.DomainOverlays)
			})
		})
	})
}

func (a *view) buildBackdropOptionPill(key, label string, active bool, p theme.Palette, onClick func()) {
	attrs := []s.Attr{
		s.Height(26), s.Padding(0, 9), s.Radius(p.RBtn),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.BorderWidth(1), theme.HoverAttr(p.Animating),
	}
	fgCol := p.InkMuted
	weight := theme.WeightRegular
	if active {
		fgCol = p.Accent
		weight = theme.WeightSemibold
		attrs = append(attrs, s.Background(p.AccentDim), s.BorderColor(p.Accent))
	} else {
		attrs = append(attrs,
			s.Background(s.Transparent), s.BorderColor(p.Line),
			s.Hover(s.Background(p.CardHover)),
		)
	}
	btn := ui.ButtonBase().Key(key).Group().Style(attrs...).Label(label)
	btn.Children(func() {
		textAttrs := []s.Attr{s.FontSize(theme.FontCaption), s.FontWeight(weight), s.TextColor(fgCol), s.SingleLine(true)}
		if !active {
			textAttrs = append(textAttrs, s.GroupHover(s.TextColor(p.Ink)))
		}
		ui.Text(label).Style(textAttrs...)
	})
	btn.OnClick(onClick)
}

func backdropEffectLabel(m locales.Messages, eff background.EffectMode) string {
	switch eff {
	case background.EffectDither:
		return m.BackdropEffectDither()
	case background.EffectASCII:
		return m.BackdropEffectAscii()
	case background.EffectHalftone:
		return m.BackdropEffectHalftone()
	case background.EffectScanlines:
		return m.BackdropEffectScanlines()
	case background.EffectGrid:
		return m.BackdropEffectGrid()
	case background.EffectHaze:
		return m.BackdropEffectHaze()
	default:
		return m.BackdropEffectNone()
	}
}

func (a *view) pickGlobalBackgroundImage(m locales.Messages) {
	openDlg := a.Host.OpenFileDialog
	if openDlg == nil {
		openDlg = mygo.Dialog.Open
	}
	update := a.RT.DispatchFn()
	if update == nil {
		return
	}
	dataDir := a.DataDir
	go func() {
		paths, err := openDlg(mygo.OpenDialogOptions{
			Title: m.BackdropDialogTitle(),
			Filters: []mygo.FileFilter{{
				Name:       "Images",
				Extensions: []string{"png", "jpg", "jpeg", "gif", "webp"},
			}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		savedName, saveErr := background.SaveGlobalImageFromFile(dataDir, paths[0])
		update(func() {
			if saveErr != nil {
				a.PushToast(ui.Toast{Title: m.BackdropUploadFailed(saveErr.Error()), Type: "error"})
				return
			}
			a.applyGlobalBackgroundFile(savedName)
			a.PushToast(ui.Toast{Title: m.BackdropSavedToast(), Type: "success"})
		})
	}()
}
