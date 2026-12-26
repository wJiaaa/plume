// settings_about.go 渲染设置页「关于 Plume」主页面壳层（品牌信息、更新渠道/频率偏好、版本发布与数据目录）。
package storage

import (
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var (
	aboutBrandLogoOnce sync.Once
	aboutBrandLogo     *ui.Bitmap
)

// AboutBrandLogoBitmap 返回已解码缓存的 Plume 应用品牌 Logo 位图。
func AboutBrandLogoBitmap() *ui.Bitmap {
	aboutBrandLogoOnce.Do(func() {
		if bmp, err := ui.DecodeBitmap(assets.BrandLogoPNG()); err == nil {
			aboutBrandLogo = bmp
		}
	})
	return aboutBrandLogo
}

func aboutUpdateFreqLabel(hours int) string {
	if hours == 0 {
		return locales.SettingsAboutUpdateFreqManual()
	}
	return locales.SettingsAboutUpdateFreqHours(hours)
}

func aboutUpdateChannelLabel(ch string) string {
	if ch == state.UpdateChannelBeta {
		return locales.UpdaterChannelBeta()
	}
	return locales.UpdaterChannelStable()
}

func (a *view) buildAboutPage() {
	curVersion := ""
	if a.host.AppVersionString != nil {
		curVersion = a.host.AppVersionString()
	}

	freqHours := []int{0, 1, 4, 6, 8, 12, 24}
	currentFreqIdx := func() int {
		curHours := a.app.Prefs.ResolvedUpdateCheckHours()
		for i, h := range freqHours {
			if h == curHours {
				return i
			}
		}
		return 3
	}

	channelValues := []string{state.UpdateChannelStable, state.UpdateChannelBeta}
	currentChannelIdx := func() int {
		if a.app.Prefs.ResolvedUpdateChannel() == state.UpdateChannelBeta {
			return 1
		}
		return 0
	}

	r := theme.Reader()
	kit.SettingsPageHeader(table.PageHeaderSpec{
		Key:      "about-header",
		Icon:     icons.Info,
		Title:    locales.SettingsNavAbout,
		Subtitle: locales.SettingsAboutSubtitle,
	})
	table.SectionBlock(func() string { return "Plume" }, nil, func() {
		ui.Row().Key("about-brand-row").Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
			if logo := AboutBrandLogoBitmap(); logo != nil {
				ui.Image(logo).Fit(ui.Contain).Key("about-brand-logo").Style(
					s.Width(36), s.Height(36), s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Radius(cur.RBtn) }),
				)
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				primitive.Text(primitive.TextSpec{
					FontSize: 14.5,
					Weight:   theme.WeightSemibold,
					Tone:     primitive.TextInk,
					Value:    func() string { return "Plume" },
				})
				primitive.Text(primitive.TextSpec{
					Size:  primitive.SizeCaption,
					Tone:  primitive.TextFaint,
					Value: locales.SettingsAboutBrandTagline,
				})
			})
		})

		a.buildAboutUpdateRows(curVersion)

		table.SettingRow(icons.GitBranch, locales.UpdaterChannelTitle, locales.UpdaterChannelDetail, func() {
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key: "set-update-channel",
					Value: func() string {
						return aboutUpdateChannelLabel(channelValues[currentChannelIdx()])
					},
					Width: 148,
				},
				Options: func() []form.SelectOption {
					idx := ui.Untrack(currentChannelIdx)
					opts := make([]form.SelectOption, 0, len(channelValues))
					for i, ch := range channelValues {
						channel := ch
						opts = append(opts, form.SelectOption{
							Key:      "ch-" + channel,
							Title:    aboutUpdateChannelLabel(channel),
							Selected: i == idx,
							OnClick: func() {
								if a.host.SetUpdateChannel != nil {
									a.host.SetUpdateChannel(channel)
									return
								}
								a.app.Prefs.SetUpdateChannel(channel)
								a.app.HostRuntime.Upd.Channel = channel
								a.app.SavePreferences()
								a.app.BumpUpd()
							},
						})
					}
					return opts
				},
			}).Label(locales.UpdaterChannelTitle)
		})

		table.SettingRow(icons.Clock, locales.SettingsAboutUpdateFreqTitle, locales.SettingsAboutUpdateFreqDetail, func() {
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key: "set-update-freq",
					Value: func() string {
						return aboutUpdateFreqLabel(freqHours[currentFreqIdx()])
					},
					Width: 148,
				},
				Options: func() []form.SelectOption {
					idx := ui.Untrack(currentFreqIdx)
					opts := make([]form.SelectOption, 0, len(freqHours))
					for i, h := range freqHours {
						hours := h
						opts = append(opts, form.SelectOption{
							Title:    aboutUpdateFreqLabel(hours),
							Selected: i == idx,
							OnClick: func() {
								a.app.Prefs.SetUpdateCheckHours(state.IntPtr(hours))
								a.app.SavePreferences()
							},
						})
					}
					return opts
				},
			}).Label(locales.SettingsAboutUpdateFreqTitle)
		})

		table.SettingRow(icons.ExternalLink, locales.SettingsAboutReleasesTitle, locales.SettingsAboutReleasesDetail, func() {
			action.Button(action.ButtonSpec{
				Key:   "open-releases",
				Label: locales.SettingsAboutReleasesButton,
				Tone:  action.ToneOutline,
				Size:  action.SizeMD,
				OnClick: func() {
					if err := mygo.Shell.OpenExternal("https://github.com/wJiaaa/plume/releases"); err != nil {
						a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					}
				},
			})
		})

		var dataDirFn func() string
		if a.app.DataDir != "" {
			dataDirFn = func() string { return a.app.DataDir }
		}
		table.SettingRow(icons.FolderOpen, locales.SettingsAboutDataDirTitle, dataDirFn, func() {
			action.Button(action.ButtonSpec{
				Key:     "show-data-dir",
				Label:   locales.SettingsRevealInFinder,
				Tone:    action.ToneOutline,
				Size:    action.SizeMD,
				OnClick: func() { mygo.Shell.ShowItemInFolder(a.app.DataDir) },
			})
		})
	})

	a.buildCurrentVersionNotesSection(curVersion)
}
