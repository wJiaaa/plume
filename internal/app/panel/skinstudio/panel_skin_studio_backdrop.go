// panel_skin_studio_backdrop.go 在换肤工坊顶部渲染「首页背景与质感」卡片：
// 支持全局背景图上传/清除、铺满/平铺、5 档浓度、7 滤镜、新对话/对话中位置开关与无偏色磨砂开关。
package skinstudio

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio/background"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSkinStudioBackdropCard(c *ui.Context, p theme.Palette, m locales.Messages) {
	reduced := a.ReduceMotion(c)
	bg := a.Prefs.ChatBackground
	hasGlobal := bg != nil && background.IsValidFileName(bg.File)
	_, skinBG := a.activeSkinBackground()
	hasSkinBG := skinBG != nil

	ui.Column(c.Key("skin-backdrop-card")).FillWidth().Padding(8, 12).Gap(8).
		Radius(p.RCard).Background(p.Card).Border(1, p.Line).Children(func() {
		// 卡片顶行：无全局图时与磨砂开关紧凑同排，有背景图时展开完整调节项，保持配色画廊首屏可见
		ui.Row(c.Key("skin-backdrop-head")).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Icon(c, icons.FileImage).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
			ui.Text(c, m.BackdropCardTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).TextColor(p.Ink).Shrink(0)
			ui.Spacer(c)
			if hasGlobal {
				ui.Text(c, filepath.Base(bg.File)).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine().MaxWidth(110)
			}
			kit.PanelActionButton(c, "skin-bg-upload", m.BackdropUpload(), p, func() {
				a.pickGlobalBackgroundImage(m)
			})
			if hasGlobal {
				kit.PanelActionButton(c, "skin-bg-clear", m.BackdropClear(), p, func() {
					a.clearGlobalBackground()
					a.PushToast(ui.Toast{Title: m.BackdropClearedToast(), Type: "success"})
				})
			} else {
				ui.Row(c.Key("skin-backdrop-grain-inline")).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, m.BackdropGrainLabel()).FontSize(theme.FontCaption).TextColor(p.InkMuted).Tooltip(m.BackdropGrainDetail()).Shrink(0)
					kit.SettingsSwitch(c, "skin-bg-grain", m.BackdropGrainLabel(), a.Prefs.GrainEnabled(), reduced, p, func(on bool) {
						if on {
							a.Prefs.Grain = "grain"
						} else {
							a.Prefs.Grain = ""
						}
						a.SavePreferences()
						a.Bus.NotifyPopoutWindows()
					})
				})
			}
		})

		if hasSkinBG {
			ui.Row(c.Key("skin-backdrop-override-hint")).FillWidth().Padding(6, 10).Gap(8).AlignItems(ui.Center).
				Radius(p.RBtn).Background(p.AccentDim).Border(1, p.Accent.Alpha(0.28)).Children(func() {
				ui.Icon(c, icons.Info).Size(14, 14).TextColor(p.Accent).Shrink(0)
				ui.Text(c, m.BackdropSkinOverrideHint()).FontSize(theme.FontCaption).LineHeight(1.35).TextColor(p.Ink).Grow(1).MinWidth(0)
			})
		}

		// 存在全局背景图时展开详细调节项与独立磨砂行。
		if hasGlobal {
			a.buildBackdropFitAndStrength(c, p, m, bg, reduced)
			a.buildBackdropEffectChips(c, p, m, bg)
			a.buildBackdropPlacementRow(c, p, m, reduced)
			ui.Row(c.Key("skin-backdrop-grain-row")).FillWidth().AlignItems(ui.Center).Gap(8).
				Padding(6, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Text(c, m.BackdropGrainLabel()).FontSize(theme.FontControl).TextColor(p.Ink).Tooltip(m.BackdropGrainDetail()).Grow(1).MinWidth(0)
				kit.SettingsSwitch(c, "skin-bg-grain", m.BackdropGrainLabel(), a.Prefs.GrainEnabled(), reduced, p, func(on bool) {
					if on {
						a.Prefs.Grain = "grain"
					} else {
						a.Prefs.Grain = ""
					}
					a.SavePreferences()
					a.Bus.NotifyPopoutWindows()
				})
			})
		}
	})
}

func (a *view) buildBackdropFitAndStrength(c *ui.Context, p theme.Palette, m locales.Messages, bg *state.ChatBackgroundPrefs, reduced bool) {
	// 铺放方式：铺满 | 平铺
	ui.Row(c.Key("skin-bg-fit-row")).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, m.BackdropFitLabel()).FontSize(theme.FontControl).TextColor(p.InkMuted).SingleLine().Shrink(0)
		ui.Spacer(c)
		fitIdx := 0
		if background.NormalizeFit(background.FitMode(bg.Fit)) == background.FitTile {
			fitIdx = 1
		}
		fitLabels := []string{m.BackdropFitCover(), m.BackdropFitTile()}
		if anim.PlumeSegmented(c, "skin-bg-fit-seg", &fitIdx, fitLabels, false, reduced, p) {
			cfg := a.ensureGlobalBackgroundPrefs()
			if fitIdx == 1 {
				cfg.Fit = string(background.FitTile)
			} else {
				cfg.Fit = string(background.FitCover)
			}
			a.SavePreferences()
			a.Bus.NotifyPopoutWindows()
		}
	})

	// 5 档浓度刻度：[0.08, 0.16, 0.24, 0.38, 0.52]
	ui.Row(c.Key("skin-bg-strength-row")).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, m.BackdropStrengthLabel()).FontSize(theme.FontControl).TextColor(p.InkMuted).SingleLine().Shrink(0)
		ui.Spacer(c)
		curIdx := background.NearestStrengthPresetIndex(bg.Strength)
		ui.Row(c.Key("skin-bg-strength-pills")).Gap(4).AlignItems(ui.Center).Children(func() {
			for i, val := range background.StrengthPresets {
				preset := val
				active := i == curIdx
				label := fmt.Sprintf("%d%%", int(preset*100+0.5))
				a.buildBackdropOptionPill(c, fmt.Sprintf("skin-bg-str-%d", i), label, active, p, func() {
					cfg := a.ensureGlobalBackgroundPrefs()
					cfg.Strength = preset
					a.SavePreferences()
					a.Bus.NotifyPopoutWindows()
				})
			}
		})
	})
}

func (a *view) buildBackdropEffectChips(c *ui.Context, p theme.Palette, m locales.Messages, bg *state.ChatBackgroundPrefs) {
	curEff := background.NormalizeEffect(background.EffectMode(bg.Effect))
	ui.Column(c.Key("skin-bg-effects")).FillWidth().Gap(6).Children(func() {
		ui.Text(c, m.BackdropEffectLabel()).FontSize(theme.FontControl).TextColor(p.InkMuted)
		ui.Row(c.Key("skin-bg-effect-pills")).FillWidth().Wrap().Gap(6).Children(func() {
			for _, eff := range background.AllEffects {
				target := eff
				a.buildBackdropOptionPill(c, "skin-bg-eff-"+string(eff), backdropEffectLabel(m, eff), curEff == eff, p, func() {
					cfg := a.ensureGlobalBackgroundPrefs()
					cfg.Effect = string(target)
					a.SavePreferences()
					a.Bus.NotifyPopoutWindows()
				})
			}
		})
	})
}

func (a *view) buildBackdropPlacementRow(c *ui.Context, p theme.Palette, m locales.Messages, reduced bool) {
	ui.Row(c.Key("skin-bg-place-row")).FillWidth().Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, m.BackdropPlacementLabel()).FontSize(theme.FontControl).TextColor(p.InkMuted).SingleLine().Shrink(0)
		ui.Spacer(c)
		ui.Row(c.Key("skin-bg-place-new")).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, m.BackdropShowNewChat()).FontSize(theme.FontCaption).TextColor(p.Ink)
			kit.SettingsSwitch(c, "skin-bg-on-new", m.BackdropShowNewChat(), a.Prefs.ChatBackgroundShowOnNewChat(), reduced, p, func(on bool) {
				cfg := a.ensureGlobalBackgroundPrefs()
				cfg.OnNewChat = state.BoolPtr(on)
				a.SavePreferences()
				a.Bus.NotifyPopoutWindows()
			})
		})
		ui.Row(c.Key("skin-bg-place-in")).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, m.BackdropShowInChat()).FontSize(theme.FontCaption).TextColor(p.Ink)
			kit.SettingsSwitch(c, "skin-bg-in-chat", m.BackdropShowInChat(), a.Prefs.ChatBackgroundShowInChat(), reduced, p, func(on bool) {
				cfg := a.ensureGlobalBackgroundPrefs()
				cfg.InChat = state.BoolPtr(on)
				a.SavePreferences()
				a.Bus.NotifyPopoutWindows()
			})
		})
	})
}

func (a *view) buildBackdropOptionPill(c *ui.Context, key, label string, active bool, p theme.Palette, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(26).Padding(0, 9).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(label)
	bgCol := ui.Transparent
	borderCol := p.Line
	fgCol := p.InkMuted
	weight := theme.WeightRegular
	switch {
	case active:
		bgCol = p.AccentDim
		borderCol = p.Accent
		fgCol = p.Accent
		weight = theme.WeightSemibold
	case btn.Hovered():
		bgCol = p.CardHover
		fgCol = p.Ink
	}
	p.Hover(btn.Background(bgCol).Border(1, borderCol))
	btn.Children(func() {
		ui.Text(c, label).FontSize(theme.FontCaption).FontWeight(weight).TextColor(fgCol).SingleLine()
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
	openDlg := a.OpenFileDialog
	if openDlg == nil {
		openDlg = mygo.Dialog.Open
	}
	update := a.Update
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
		apply := func() {
			if saveErr != nil {
				a.PushToast(ui.Toast{Title: m.BackdropUploadFailed(saveErr.Error()), Type: "error"})
				return
			}
			a.applyGlobalBackgroundFile(savedName)
			a.PushToast(ui.Toast{Title: m.BackdropSavedToast(), Type: "success"})
		}
		if update != nil {
			update(apply)
			return
		}
		apply()
	}()
}
