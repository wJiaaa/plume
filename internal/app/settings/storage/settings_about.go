// settings_about.go 渲染设置页「关于 Plume」页面（品牌信息、更新下载/暂停/恢复/重启、版本说明与运行环境）。
package storage

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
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

func (a *view) updateProgressRatio() float32 {
	if a.host.UpdateProgressRatio == nil {
		return 0
	}
	return a.host.UpdateProgressRatio()
}

func (a *view) buildAboutPage(c *ui.Context, p theme.Palette, m locales.Messages) {
	curVersion := ""
	if a.host.AppVersionString != nil {
		curVersion = a.host.AppVersionString()
	}
	loc := strings.ToLower(strings.TrimSpace(c.Locale()))
	isZH := loc == "" || strings.HasPrefix(loc, "zh")
	statusDesc := m.SettingsAboutVersionBase(curVersion)
	switch a.Host.Upd.Status {
	case state.UpdateChecking:
		statusDesc += " · " + m.SettingsAboutStatusChecking()
	case state.UpdateUpToDate:
		statusDesc += " · " + m.SettingsAboutStatusUpToDate()
	case state.UpdateAvailable:
		statusDesc += " · " + m.SettingsAboutStatusAvailable(a.Host.Upd.Version)
	case state.UpdateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		statusDesc += " · " + m.SettingsAboutStatusDownloading(a.Host.Upd.Version, pct)
	case state.UpdatePaused:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		if isZH {
			statusDesc += fmt.Sprintf(" · 已暂停下载 v%s（%d%%）", a.Host.Upd.Version, pct)
		} else {
			statusDesc += fmt.Sprintf(" · Paused v%s (%d%%)", a.Host.Upd.Version, pct)
		}
	case state.UpdateReady:
		statusDesc += " · " + m.SettingsAboutStatusReady(a.Host.Upd.Version)
	case state.UpdateUnsupported:
		statusDesc += " · " + m.SettingsAboutStatusUnsupported()
	case state.UpdateError:
		statusDesc += " · " + m.SettingsAboutStatusError()
	}

	kit.SettingsSectionBlock(c, "Plume", p, func() {
		ui.Row(c.Key("about-brand-row")).FillWidth().Padding(14, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			if logo := AboutBrandLogoBitmap(); logo != nil {
				ui.Image(c.Key("about-brand-logo"), logo).Size(36, 36).Radius(p.RBtn).Fit(ui.Contain).Shrink(0)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "Plume").FontSize(14.5).FontWeight(600).TextColor(p.Ink)
				ui.Text(c, m.SettingsAboutBrandTagline()).FontSize(12).TextColor(p.InkFaint)
			})
		})
		kit.SettingsRow(c, m.SettingsAboutVersionTitle(), statusDesc, p, func() {
			switch a.Host.Upd.Status {
			case state.UpdateChecking:
				kit.SettingsButton(c, "update-checking", m.SettingsAboutButtonChecking(), p, func() {})
			case state.UpdateAvailable:
				kit.SettingsButton(c, "update-install", m.SettingsAboutButtonInstall(), p, func() {
					if a.host.InstallPendingUpdate != nil {
						a.host.InstallPendingUpdate()
					}
				})
			case state.UpdateDownloading:
				pauseLbl := "Pause"
				if isZH {
					pauseLbl = "暂停"
				}
				ui.Row(c).Gap(6).Children(func() {
					if a.host.PausePendingUpdate != nil {
						kit.SettingsButton(c, "update-pause", pauseLbl, p, a.host.PausePendingUpdate)
					}
					kit.SettingsButton(c, "update-cancel", m.SettingsAboutButtonCancel(), p, func() {
						if a.host.CancelPendingUpdate != nil {
							a.host.CancelPendingUpdate()
						} else if a.Host.Upd.Cancel != nil {
							a.Host.Upd.Cancel()
						}
					})
				})
			case state.UpdatePaused:
				resumeLbl := "Resume"
				if isZH {
					resumeLbl = "继续"
				}
				ui.Row(c).Gap(6).Children(func() {
					if a.host.ResumePendingUpdate != nil {
						kit.SettingsButton(c, "update-resume", resumeLbl, p, a.host.ResumePendingUpdate)
					}
					kit.SettingsButton(c, "update-cancel-paused", m.SettingsAboutButtonCancel(), p, func() {
						if a.host.CancelPendingUpdate != nil {
							a.host.CancelPendingUpdate()
						} else if a.Host.Upd.Cancel != nil {
							a.Host.Upd.Cancel()
						}
					})
				})
			case state.UpdateReady:
				kit.SettingsButton(c, "update-relaunch", m.SettingsAboutButtonRelaunch(), p, func() {
					if a.host.RelaunchForUpdate != nil {
						a.host.RelaunchForUpdate()
					}
				})
			default:
				kit.SettingsButton(c, "update-check", m.SettingsAboutButtonCheck(), p, func() {
					if a.host.CheckForUpdates != nil {
						a.host.CheckForUpdates(true)
					}
				})
			}
		})

		if a.Host.Upd.Status == state.UpdateDownloading || a.Host.Upd.Status == state.UpdatePaused {
			ratio := a.updateProgressRatio()
			barCol := p.Accent
			if a.Host.Upd.Status == state.UpdatePaused {
				barCol = p.Warning
			}
			ui.Box(c.Key("update-progress-track")).FillWidth().Height(4).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, p.LineSoft, 2)
				if ratio > 0 {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, barCol, 2)
				}
			})
		}
		if a.Host.Upd.Status == state.UpdateError && a.Host.Upd.ErrText != "" {
			ui.Text(c, a.Host.Upd.ErrText).FontSize(12).TextColor(p.Danger)
		}
		if a.Host.Upd.Notes != "" && (a.Host.Upd.Status == state.UpdateAvailable || a.Host.Upd.Status == state.UpdateDownloading || a.Host.Upd.Status == state.UpdatePaused || a.Host.Upd.Status == state.UpdateReady) {
			notesText := SelectAboutReleaseNotes(a.Host.Upd.Notes, c.Locale())
			if a.host.LocalizedUpdateNotes != nil {
				if localized := strings.TrimSpace(a.host.LocalizedUpdateNotes(a.Host.Upd.Notes, c.Locale())); localized != "" {
					notesText = localized
				}
			}
			ui.Column(c.Key("update-notes")).FillWidth().Padding(10, 12).Gap(4).Radius(p.RBtn).
				Background(p.Card).Border(1, p.LineSoft).Children(func() {
				ui.Text(c, m.SettingsAboutNotesTitle(a.Host.Upd.Version)).FontSize(12.5).FontWeight(600).TextColor(p.Ink)
				ui.Text(c, notesText).FontSize(12).LineHeight(1.5).TextColor(p.InkMuted)
			})
		}

		freqHours := []int{0, 1, 4, 6, 8, 12, 24}
		freqLabels := []string{
			m.SettingsAboutUpdateFreqManual(), m.SettingsAboutUpdateFreqHours(1),
			m.SettingsAboutUpdateFreqHours(4), m.SettingsAboutUpdateFreqHours(6),
			m.SettingsAboutUpdateFreqHours(8), m.SettingsAboutUpdateFreqHours(12),
			m.SettingsAboutUpdateFreqHours(24),
		}
		curHours, freqIdx := a.Prefs.ResolvedUpdateCheckHours(), 3
		for i, h := range freqHours {
			if h == curHours {
				freqIdx = i
				break
			}
		}
		kit.SettingsRow(c, m.SettingsAboutUpdateFreqTitle(), m.SettingsAboutUpdateFreqDetail(), p, func() {
			sel := form.Select(c, p, form.SelectSpec{
				Key:   "set-update-freq",
				Label: m.SettingsAboutUpdateFreqTitle(),
				Value: freqLabels[freqIdx],
				Width: 148,
			})
			sel.Menu(func(menu *ui.Menu) {
				for i, lbl := range freqLabels {
					hours := freqHours[i]
					if menu.Item(lbl).Checked(i == freqIdx).Chosen() {
						a.Prefs.UpdateCheckHours = state.IntPtr(hours)
						a.SavePreferences()
					}
				}
			})
		})

		kit.SettingsRow(c, m.SettingsAboutReleasesTitle(), m.SettingsAboutReleasesDetail(), p, func() {
			kit.SettingsButton(c, "open-releases", m.SettingsAboutReleasesButton(), p, func() {
				if err := mygo.Shell.OpenExternal("https://github.com/wJiaaa/plume/releases"); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			})
		})

		kit.SettingsRow(c, m.SettingsAboutRuntimeTitle(), fmt.Sprintf("%s · %s/%s · MyGo v0.10.0", runtime.Version(), runtime.GOOS, runtime.GOARCH), p, nil)
		kit.SettingsRow(c, m.SettingsAboutDataDirTitle(), a.DataDir, p, func() {
			kit.SettingsButton(c, "show-data-dir", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(a.DataDir) })
		})
	})

	a.buildCurrentVersionNotesSection(c, curVersion, p, m)
}
