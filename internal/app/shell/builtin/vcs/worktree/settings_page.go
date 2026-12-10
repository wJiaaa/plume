// settings_page.go 实现 SettingsContributor，在「设置 › 工作树」中渲染目录、先获取、自动清理与保留上限配置卡片。
package worktree

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) settingsBool(read func() bool) func() bool {
	return func() bool {
		_ = p.watchSettings()
		return read()
	}
}

// BuildSettingsBody 渲染「设置 › 工作树」原生配置表单与各项目工作树管理列表。
func (p *Plugin) BuildSettingsBody(_ locales.Messages) {
	if p.engine == nil {
		return
	}
	c, r := ui.Current(), theme.Reader()
	cfg := p.currentConfig()
	if !p.settings.initialized {
		p.settings.initialized = true
		p.settings.rootDraft = cfg.RootDir
		p.settings.keepDraft = strconv.Itoa(cfg.KeepLimit)
		p.refreshManagedListAsync()
	}

	rootSig := ui.NewSignal(p.settings.rootDraft)
	keepSig := ui.NewSignal(p.settings.keepDraft)
	fetchSig := ui.NewSignal(cfg.FetchFirst)
	autoCleanSig := ui.NewSignal(cfg.AutoClean)

	ui.Watch(p.watchSettings, func(_, _ uint64) {
		cur := p.currentConfig()
		if !p.settings.rootFocused {
			p.settings.rootDraft = cur.RootDir
			if rootSig.Peek() != cur.RootDir {
				rootSig.Set(cur.RootDir)
			}
		}
		keepText := strconv.Itoa(cur.KeepLimit)
		if !p.settings.keepFocused {
			p.settings.keepDraft = keepText
			if keepSig.Peek() != keepText {
				keepSig.Set(keepText)
			}
		}
		if fetchSig.Peek() != cur.FetchFirst {
			fetchSig.Set(cur.FetchFirst)
		}
		if autoCleanSig.Peek() != cur.AutoClean {
			autoCleanSig.Set(cur.AutoClean)
		}
	})

	ui.Column().Key("wt-settings-root").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		p.buildSettingsConfigCard(r, c, rootSig, keepSig, fetchSig, autoCleanSig)
		p.buildSettingsManagedList(r, c)
	})
}

func (p *Plugin) buildSettingsConfigCard(
	r ui.Reader[theme.Palette], c *ui.Context,
	rootSig, keepSig *ui.Signal[string],
	fetchSig, autoCleanSig *ui.Signal[bool],
) {
	initM := wtLocNow(c)
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	inputShellAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line))
	})
	inputTextAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.TextColor(cur.Ink), s.PlaceholderColor(cur.InkFaint))
	})

	ui.Column().Key("wt-settings-card").Style(
		s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space16), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		// 1. 存放目录（支持相对家目录解析 + 选择目录按钮）
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(wtLocFn(c, locales.Messages.WtSettingsRootLabel)).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
			ui.Text(wtLocFn(c, locales.Messages.WtSettingsRootDesc)).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(inkMuted))
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 10), s.BorderWidth(1), s.Align(s.Center), inputShellAttr).Children(func() {
					in := ui.TextInputBase(rootSig).Placeholder(locales.WtSettingsRootPlaceholder)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							p.saveConfigRootDir(k.Text())
							return true
						}
						return false
					})
					in.Key("wt-cfg-root-in").
						Label(wtLocFn(c, locales.Messages.WtSettingsRootLabel)).
						Style(s.FontSize(12.5), inputTextAttr, s.Grow(1), s.MinWidth(0)).
						Ref(&p.settings.rootInput).
						OnFocus(func(focused bool) {
							p.settings.rootFocused = focused
							if !focused {
								raw := rootSig.Peek()
								p.settings.rootDraft = raw
								if strings.TrimSpace(raw) != p.currentConfig().RootDir {
									p.saveConfigRootDir(raw)
								}
							}
						})
				})
				action.Button(action.ButtonSpec{
					Key:     "wt-cfg-root-choose",
					Label:   wtLocFn(c, locales.Messages.WtSettingsRootChoose),
					Icon:    icons.FolderOpen,
					Tone:    action.ToneOutline,
					Size:    action.SizeSM,
					OnClick: func() { p.pickRootDirFromDialog() },
				})
			})
			ui.Text(func() string {
				_ = p.watchSettings()
				return locales.WtSettingsRootResolved(p.engine.ResolvedRootDir(p.currentConfig()))
			}).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(inkFaint), s.SingleLine(true))
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoft))

		// 2. 创建前先获取远端更新（默认关）
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(wtLocFn(c, locales.Messages.WtSettingsFetchLabel)).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
				ui.Text(wtLocFn(c, locales.Messages.WtSettingsFetchDesc)).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(inkMuted))
			})
			form.Switch("wt-cfg-fetch-switch", initM.WtSettingsFetchLabel(), fetchSig, func(next bool) {
				updated := p.currentConfig()
				updated.FetchFirst = next
				p.saveConfig(updated)
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoft))

		// 3. 自动清理已归档工作树（默认关）
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(wtLocFn(c, locales.Messages.WtSettingsAutoCleanLabel)).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
				ui.Text(wtLocFn(c, locales.Messages.WtSettingsAutoCleanDesc)).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(inkMuted))
			})
			form.Switch("wt-cfg-autoclean-switch", initM.WtSettingsAutoCleanLabel(), autoCleanSig, func(next bool) {
				updated := p.currentConfig()
				updated.AutoClean = next
				p.saveConfig(updated)
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoft))

		// 4. 保留上限 1..100 + 立即清理（全常驻控件 + DisabledFunc，零 ui.Dynamic）
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(wtLocFn(c, locales.Messages.WtSettingsKeepLimitLabel)).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
				ui.Text(wtLocFn(c, locales.Messages.WtSettingsKeepLimitDesc)).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(inkMuted))
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
				action.IconButton(action.IconSpec{
					Key:        "wt-cfg-keep-dec",
					Icon:       icons.Minus,
					Label:      func() string { return "-" },
					Size:       26,
					IconSize:   12,
					ShrinkZero: true,
					Disabled:   p.settingsBool(func() bool { return p.currentConfig().KeepLimit <= wt.MinKeepLimit }),
					OnClick:    func() { p.saveConfigKeepLimit(p.currentConfig().KeepLimit - 1) },
				})
				ui.Row().Style(s.Width(54), s.Height(28), s.Padding(0, 8), s.BorderWidth(1), s.Align(s.Center), inputShellAttr).Children(func() {
					in := ui.TextInputBase(keepSig)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							p.commitKeepDraft(k.Text())
							return true
						}
						return false
					})
					in.Key("wt-cfg-keep-in").
						Label(wtLocFn(c, locales.Messages.WtSettingsKeepLimitLabel)).
						Style(s.Font("monospace"), s.FontSize(12.5), s.TextColor(ink), s.Grow(1), s.MinWidth(0)).
						Ref(&p.settings.keepInput).
						OnFocus(func(focused bool) {
							p.settings.keepFocused = focused
							if !focused {
								raw := keepSig.Peek()
								p.settings.keepDraft = raw
								if strings.TrimSpace(raw) != strconv.Itoa(p.currentConfig().KeepLimit) {
									p.commitKeepDraft(raw)
								}
							}
						})
				})
				action.IconButton(action.IconSpec{
					Key:        "wt-cfg-keep-inc",
					Icon:       icons.Plus,
					Label:      func() string { return "+" },
					Size:       26,
					IconSize:   12,
					ShrinkZero: true,
					Disabled:   p.settingsBool(func() bool { return p.currentConfig().KeepLimit >= wt.MaxKeepLimit }),
					OnClick:    func() { p.saveConfigKeepLimit(p.currentConfig().KeepLimit + 1) },
				})
				action.Button(action.ButtonSpec{
					Key:      "wt-cfg-clean-now",
					Label:    wtLocFn(c, locales.Messages.WtSettingsCleanNow),
					Tone:     action.ToneOutline,
					Size:     action.SizeSM,
					Disabled: p.settingsBool(func() bool { return p.cleaning.Load() }),
					OnClick:  func() { p.runManualClean() },
				})
			})
		})
	})
}
