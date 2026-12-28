// settings.go 导出工作树设置页入口 BuildPage 及配置表单卡片（根目录、先拉取、自动清理、保留数与立即清理）。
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

// BuildPage 渲染「设置 › 工作树」与「设置 › 插件 › 内置 › Worktree」共享的原生管理页，
// 包含全局配置表单、受管工作树清单与移除/清理阻塞确认弹窗。
func BuildPage(owner *State, host Host) {
	c := ui.Current()
	r := theme.Reader()
	st := newSettingsViewState(owner, host)
	if owner != nil {
		owner.active = st
	}

	ui.OnCleanup(func() {
		st.disposed = true
		if owner != nil && owner.active == st {
			owner.active = nil
			owner.bumpOverlay()
		}
	})

	// 延后到构建体之外拉取权威配置与列表，防止同步测试回调触发 MyGo OwnedWrites。
	c.Post(func() {
		if st.disposed {
			return
		}
		st.loadConfig()
		st.loadList(true)
	})

	if host.WatchWorkspaceRev != nil {
		first := true
		ui.Watch(host.WatchWorkspaceRev, func(_, _ uint64) {
			// 因为 ui.Watch 挂载期会同步触发一次初值，所以跳过首帧避免与首查重复触发。
			if first {
				first = false
				return
			}
			if st.disposed {
				return
			}
			if host.Shown != nil && !ui.Untrack(host.Shown) {
				return
			}
			st.loadConfig()
			st.loadList(true)
		})
	}

	ui.Column().Key("wt-settings-root").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		st.buildSettingsConfigCard(r)
		st.buildSettingsManagedList(r)
	})

	st.buildSettingsConfirmDialogs()
}

func (st *settingsViewState) buildSettingsConfigCard(r ui.Reader[theme.Palette]) {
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
			return s.Of(s.Radius(cur.RCard), s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder), theme.CardShadowAttr(cur.DarkMix))
		}),
	).Children(func() {
		st.buildSettingsRootDirSection(inputShellAttr, inputTextAttr, inkFaint)
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoft))
		st.buildSettingsToggleRow(
			"wt-cfg-fetch-switch",
			locales.WtSettingsFetchLabel,
			locales.WtSettingsFetchDesc,
			st.fetchSig,
			func(next bool) { st.mutateConfig(func(c *wt.Config) { c.FetchFirst = next }) },
		)
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoft))
		st.buildSettingsToggleRow(
			"wt-cfg-autoclean-switch",
			locales.WtSettingsAutoCleanLabel,
			locales.WtSettingsAutoCleanDesc,
			st.autoCleanSig,
			func(next bool) { st.mutateConfig(func(c *wt.Config) { c.AutoClean = next }) },
		)
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoft))
		st.buildSettingsKeepLimitRow(inputShellAttr)
	})
}

func (st *settingsViewState) buildSettingsRootDirSection(inputShellAttr, inputTextAttr s.Attr, inkFaint func() s.Color) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		ui.Text(locales.WtSettingsRootLabel).Style(
			s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
		)
		ui.Text(locales.WtSettingsRootDesc).Style(
			s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted),
		)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(
				s.Grow(1), s.MinWidth(0), s.Height(32), s.Padding(0, 10),
				s.BorderWidth(1), s.Align(s.Center), inputShellAttr,
			).Children(func() {
				in := ui.TextInputBase(st.rootSig).Placeholder(locales.WtSettingsRootPlaceholder)
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						st.saveConfigRootDir(k.Text())
						return true
					}
					return false
				})
				in.Key("wt-cfg-root-in").
					Label(locales.WtSettingsRootLabel).
					Style(s.FontSize(12.5), inputTextAttr, s.Grow(1), s.MinWidth(0)).
					Ref(&st.rootInput).
					OnFocus(func(focused bool) {
						st.rootFocused = focused
						if !focused {
							raw := st.rootSig.Peek()
							if strings.TrimSpace(raw) != st.cfg.RootDir {
								st.saveConfigRootDir(raw)
							}
						}
					})
			})
			action.Button(action.ButtonSpec{
				Key:   "wt-cfg-root-choose",
				Label: locales.WtSettingsRootChoose,
				Icon:  icons.FolderOpen,
				Tone:  action.ToneOutline,
				Size:  action.SizeSM,
				Disabled: func() bool {
					return st.savingSig.Get() || st.host.PickRootDir == nil
				},
				OnClick: st.pickRootDir,
			})
		})
		ui.Show(func() bool { return st.resolvedRootSig.Get() != "" }, func() {
			ui.Text(func() string {
				return locales.WtSettingsRootResolved(st.resolvedRootSig.Get())
			}).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(inkFaint), s.SingleLine(true))
		})
	})
}

func (st *settingsViewState) buildSettingsToggleRow(
	key string,
	label, desc func() string,
	sig *ui.Signal[bool],
	onToggle func(bool),
) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Text(label).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
			)
			ui.Text(desc).Style(
				s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted),
			)
		})
		form.Switch(key, label, sig, onToggle)
	})
}

func (st *settingsViewState) buildSettingsKeepLimitRow(inputShellAttr s.Attr) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Text(locales.WtSettingsKeepLimitLabel).Style(
				s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
			)
			ui.Text(locales.WtSettingsKeepLimitDesc).Style(
				s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
			action.IconButton(action.IconSpec{
				Key:        "wt-cfg-keep-dec",
				Icon:       icons.Minus,
				Label:      func() string { return "-" },
				Size:       26,
				IconSize:   12,
				ShrinkZero: true,
				Disabled: func() bool {
					_ = st.revSig.Get()
					return st.savingSig.Get() || st.cfg.KeepLimit <= minKeepLimit
				},
				OnClick: func() {
					st.saveConfigKeepLimit(st.cfg.KeepLimit - 1)
				},
			})
			ui.Row().Style(
				s.Width(54), s.Height(28), s.Padding(0, 8), s.BorderWidth(1), s.Align(s.Center), inputShellAttr,
			).Children(func() {
				in := ui.TextInputBase(st.keepSig)
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						st.commitKeepDraft(k.Text())
						return true
					}
					return false
				})
				in.Key("wt-cfg-keep-in").
					Label(locales.WtSettingsKeepLimitLabel).
					Style(s.Font("monospace"), s.FontSize(12.5), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0)).
					Ref(&st.keepInput).
					OnFocus(func(focused bool) {
						st.keepFocused = focused
						if !focused {
							raw := st.keepSig.Peek()
							if strings.TrimSpace(raw) != strconv.Itoa(st.cfg.KeepLimit) {
								st.commitKeepDraft(raw)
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
				Disabled: func() bool {
					_ = st.revSig.Get()
					return st.savingSig.Get() || st.cfg.KeepLimit >= maxKeepLimit
				},
				OnClick: func() {
					st.saveConfigKeepLimit(st.cfg.KeepLimit + 1)
				},
			})
			action.Button(action.ButtonSpec{
				Key:      "wt-cfg-clean-now",
				Label:    locales.WtSettingsCleanNow,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: st.cleaningSig.Get,
				OnClick:  st.openCleanConfirmDialog,
			})
		})
	})
}
