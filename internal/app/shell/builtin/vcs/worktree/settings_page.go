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

// BuildSettingsBody 渲染「设置 › 工作树」原生配置表单与各项目工作树管理列表。
func (p *Plugin) BuildSettingsBody(pal theme.Palette, m locales.Messages) {
	if p.engine == nil {
		return
	}
	cfg := p.currentConfig()
	if !p.settings.initialized {
		p.settings.initialized = true
		p.settings.rootDraft = cfg.RootDir
		p.settings.keepDraft = strconv.Itoa(cfg.KeepLimit)
		p.refreshManagedListAsync()
	}

	reduced := pal.Reduced
	if p.app != nil {
		reduced = reduced || p.app.ReduceMotion()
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
		p.buildSettingsConfigCard(pal, m, rootSig, keepSig, fetchSig, autoCleanSig, reduced)
		p.buildSettingsManagedList(pal, m)
	})
}

func (p *Plugin) buildSettingsConfigCard(
	pal theme.Palette,
	m locales.Messages,
	rootSig, keepSig *ui.Signal[string],
	fetchSig, autoCleanSig *ui.Signal[bool],
	reduced bool,
) {
	ui.Column().Key("wt-settings-card").Style(
		s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space16),
		s.Radius(pal.RCard), s.Background(pal.Card),
		s.BorderWidth(1), s.BorderColor(pal.LineSoft),
	).Children(func() {
		// 1. 存放目录（支持相对家目录解析 + 选择目录按钮）
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(m.WtSettingsRootLabel()).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
			ui.Text(m.WtSettingsRootDesc()).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(pal.InkMuted))
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Row().Style(
					s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 10), s.Radius(pal.RBtn),
					s.Background(pal.Input), s.BorderWidth(1), s.BorderColor(pal.Line), s.Align(s.Center),
				).Children(func() {
					in := ui.TextInputBase(rootSig).Placeholder(m.WtSettingsRootPlaceholder())
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							p.saveConfigRootDir(k.Text())
							return true
						}
						return false
					})
					in.Key("wt-cfg-root-in").
						Label(m.WtSettingsRootLabel()).
						Style(
							s.FontSize(12.5), s.TextColor(pal.Ink), s.PlaceholderColor(pal.InkFaint),
							s.Grow(1), s.MinWidth(0),
						).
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
				action.Button(pal, action.ButtonSpec{
					Key:     "wt-cfg-root-choose",
					Label:   m.WtSettingsRootChoose(),
					Icon:    icons.FolderOpen,
					Tone:    action.ToneOutline,
					Size:    action.SizeSM,
					OnClick: func() { p.pickRootDirFromDialog() },
				})
			})
			ui.Text(func() string {
				_ = p.watchSettings()
				return m.WtSettingsRootResolved(p.engine.ResolvedRootDir(p.currentConfig()))
			}).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.InkFaint), s.SingleLine(true))
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.LineSoft))

		// 2. 创建前先获取远端更新（默认关）
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(m.WtSettingsFetchLabel()).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
				ui.Text(m.WtSettingsFetchDesc()).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(pal.InkMuted))
			})
			form.Switch(pal, "wt-cfg-fetch-switch", m.WtSettingsFetchLabel(), fetchSig, reduced, func(next bool) {
				updated := p.currentConfig()
				updated.FetchFirst = next
				p.saveConfig(updated)
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.LineSoft))

		// 3. 自动清理已归档工作树（默认关）
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(m.WtSettingsAutoCleanLabel()).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
				ui.Text(m.WtSettingsAutoCleanDesc()).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(pal.InkMuted))
			})
			form.Switch(pal, "wt-cfg-autoclean-switch", m.WtSettingsAutoCleanLabel(), autoCleanSig, reduced, func(next bool) {
				updated := p.currentConfig()
				updated.AutoClean = next
				p.saveConfig(updated)
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(pal.LineSoft))

		// 4. 保留上限 1..100 + 立即清理
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(m.WtSettingsKeepLimitLabel()).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
				ui.Text(m.WtSettingsKeepLimitDesc()).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(pal.InkMuted))
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
				ui.Dynamic(func() {
					_ = p.watchSettings()
					cur := p.currentConfig()
					action.IconButton(pal, action.IconSpec{
						Key:        "wt-cfg-keep-dec",
						Icon:       icons.Minus,
						Label:      "-",
						Size:       26,
						IconSize:   12,
						Radius:     pal.RBtn,
						Disabled:   cur.KeepLimit <= wt.MinKeepLimit,
						ShrinkZero: true,
						OnClick:    func() { p.saveConfigKeepLimit(cur.KeepLimit - 1) },
					})
				})
				ui.Row().Style(
					s.Width(54), s.Height(28), s.Padding(0, 8), s.Radius(pal.RBtn),
					s.Background(pal.Input), s.BorderWidth(1), s.BorderColor(pal.Line), s.Align(s.Center),
				).Children(func() {
					in := ui.TextInputBase(keepSig)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							p.commitKeepDraft(k.Text())
							return true
						}
						return false
					})
					in.Key("wt-cfg-keep-in").
						Label(m.WtSettingsKeepLimitLabel()).
						Style(s.Font("monospace"), s.FontSize(12.5), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0)).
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
				ui.Dynamic(func() {
					_ = p.watchSettings()
					cur := p.currentConfig()
					cleaning := p.cleaning.Load()
					action.IconButton(pal, action.IconSpec{
						Key:        "wt-cfg-keep-inc",
						Icon:       icons.Plus,
						Label:      "+",
						Size:       26,
						IconSize:   12,
						Radius:     pal.RBtn,
						Disabled:   cur.KeepLimit >= wt.MaxKeepLimit,
						ShrinkZero: true,
						OnClick:    func() { p.saveConfigKeepLimit(cur.KeepLimit + 1) },
					})
					action.Button(pal, action.ButtonSpec{
						Key:      "wt-cfg-clean-now",
						Label:    m.WtSettingsCleanNow(),
						Tone:     action.ToneOutline,
						Size:     action.SizeSM,
						Disabled: cleaning,
						OnClick:  func() { p.runManualClean() },
					})
				})
			})
		})
	})
}
