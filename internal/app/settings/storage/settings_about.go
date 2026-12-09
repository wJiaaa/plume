// settings_about.go 渲染设置页「关于 Plume」页面（品牌信息、更新下载/暂停/恢复/重启、版本说明与运行环境）。
package storage

import (
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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
	mygoVersionOnce    sync.Once
	mygoVersionLabel   string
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

func resolvedMyGoVersion() string {
	mygoVersionOnce.Do(func() {
		mygoVersionLabel = "v1.0.0-beta.8"
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, dep := range info.Deps {
				if dep.Path == "github.com/egoist/mygo" && dep.Version != "" {
					mygoVersionLabel = dep.Version
					break
				}
			}
		}
	})
	return mygoVersionLabel
}

func (a *view) updateProgressRatio() float32 {
	if a.host.UpdateProgressRatio == nil {
		return 0
	}
	return a.host.UpdateProgressRatio()
}

func (a *view) buildAboutPage(p theme.Palette, m locales.Messages) {
	curVersion := ""
	if a.host.AppVersionString != nil {
		curVersion = a.host.AppVersionString()
	}
	locale := ui.Current().Locale()
	loc := strings.ToLower(strings.TrimSpace(locale))
	isZH := loc == "" || strings.HasPrefix(loc, "zh")

	freqHours := []int{0, 1, 4, 6, 8, 12, 24}
	freqLabels := []string{
		m.SettingsAboutUpdateFreqManual(), m.SettingsAboutUpdateFreqHours(1),
		m.SettingsAboutUpdateFreqHours(4), m.SettingsAboutUpdateFreqHours(6),
		m.SettingsAboutUpdateFreqHours(8), m.SettingsAboutUpdateFreqHours(12),
		m.SettingsAboutUpdateFreqHours(24),
	}
	currentFreqIdx := func() int {
		curHours := a.Prefs.ResolvedUpdateCheckHours()
		for i, h := range freqHours {
			if h == curHours {
				return i
			}
		}
		return 3
	}

	kit.SettingsSectionBlock("Plume", p, func() {
		ui.Row().Key("about-brand-row").Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
			if logo := AboutBrandLogoBitmap(); logo != nil {
				ui.Image(logo).Fit(ui.Contain).Key("about-brand-logo").Style(s.Width(36), s.Height(36), s.Radius(p.RBtn), s.NoShrink(true))
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text("Plume").Style(s.FontSize(14.5), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
				ui.Text(m.SettingsAboutBrandTagline()).Style(s.FontSize(12), s.TextColor(p.InkFaint))
			})
		})

		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			a.buildAboutUpdateRows(p, m, curVersion, locale, isZH)
		})

		kit.SettingsRow(m.SettingsAboutUpdateFreqTitle(), m.SettingsAboutUpdateFreqDetail(), p, func() {
			sel := form.Select(p, form.SelectSpec{
				Key:   "set-update-freq",
				Label: m.SettingsAboutUpdateFreqTitle(),
				ValueFunc: func() string {
					_ = a.Signals.Watch(kit.DomainSettings)
					return freqLabels[currentFreqIdx()]
				},
				Width: 148,
			})
			sel.Menu(func(menu *ui.Menu) {
				idx := currentFreqIdx()
				for i, lbl := range freqLabels {
					hours := freqHours[i]
					menu.Item(lbl).Checked(i == idx).OnClick(func() {
						a.Prefs.UpdateCheckHours = state.IntPtr(hours)
						a.SavePreferences()
						a.Signals.Notify(kit.DomainSettings)
					})
				}
			})
		})

		kit.SettingsRow(m.SettingsAboutReleasesTitle(), m.SettingsAboutReleasesDetail(), p, func() {
			kit.SettingsButton("open-releases", m.SettingsAboutReleasesButton(), p, func() {
				if err := mygo.Shell.OpenExternal("https://github.com/wJiaaa/plume/releases"); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			})
		})

		kit.SettingsRow(m.SettingsAboutRuntimeTitle(), fmt.Sprintf("%s · %s/%s · MyGo %s", runtime.Version(), runtime.GOOS, runtime.GOARCH, resolvedMyGoVersion()), p, nil)
		kit.SettingsRow(m.SettingsAboutDataDirTitle(), a.DataDir, p, func() {
			kit.SettingsButton("show-data-dir", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(a.DataDir) })
		})
	})

	a.buildCurrentVersionNotesSection(curVersion, p, m)
}

func (a *view) buildAboutUpdateRows(p theme.Palette, m locales.Messages, curVersion, locale string, isZH bool) {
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

	cancelUpdate := func() {
		if a.host.CancelPendingUpdate != nil {
			a.host.CancelPendingUpdate()
		} else if a.Host.Upd.Cancel != nil {
			a.Host.Upd.Cancel()
		}
	}

	kit.SettingsRow(m.SettingsAboutVersionTitle(), statusDesc, p, func() {
		switch a.Host.Upd.Status {
		case state.UpdateChecking:
			kit.SettingsButton("update-checking", m.SettingsAboutButtonChecking(), p, func() {})
		case state.UpdateAvailable:
			kit.SettingsButton("update-install", m.SettingsAboutButtonInstall(), p, func() {
				if a.host.InstallPendingUpdate != nil {
					a.host.InstallPendingUpdate()
				}
			})
		case state.UpdateDownloading:
			pauseLbl := "Pause"
			if isZH {
				pauseLbl = "暂停"
			}
			ui.Row().Style(s.Gap(6)).Children(func() {
				if a.host.PausePendingUpdate != nil {
					kit.SettingsButton("update-pause", pauseLbl, p, a.host.PausePendingUpdate)
				}
				kit.SettingsButton("update-cancel", m.SettingsAboutButtonCancel(), p, cancelUpdate)
			})
		case state.UpdatePaused:
			resumeLbl := "Resume"
			if isZH {
				resumeLbl = "继续"
			}
			ui.Row().Style(s.Gap(6)).Children(func() {
				if a.host.ResumePendingUpdate != nil {
					kit.SettingsButton("update-resume", resumeLbl, p, a.host.ResumePendingUpdate)
				}
				kit.SettingsButton("update-cancel-paused", m.SettingsAboutButtonCancel(), p, cancelUpdate)
			})
		case state.UpdateReady:
			kit.SettingsButton("update-relaunch", m.SettingsAboutButtonRelaunch(), p, func() {
				if a.host.RelaunchForUpdate != nil {
					a.host.RelaunchForUpdate()
				}
			})
		default:
			kit.SettingsButton("update-check", m.SettingsAboutButtonCheck(), p, func() {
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
		ui.Box().Key("update-progress-track").Style(s.Width(s.Fill), s.Height(4)).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(r, p.LineSoft, 2)
			if ratio > 0 {
				painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, barCol, 2)
			}
		})
	}
	if a.Host.Upd.Status == state.UpdateError && a.Host.Upd.ErrText != "" {
		ui.Text(a.Host.Upd.ErrText).Style(s.FontSize(12), s.TextColor(p.Danger))
	}
	if a.Host.Upd.Notes != "" && (a.Host.Upd.Status == state.UpdateAvailable || a.Host.Upd.Status == state.UpdateDownloading || a.Host.Upd.Status == state.UpdatePaused || a.Host.Upd.Status == state.UpdateReady) {
		notesText := SelectAboutReleaseNotes(a.Host.Upd.Notes, locale)
		if a.host.LocalizedUpdateNotes != nil {
			if localized := strings.TrimSpace(a.host.LocalizedUpdateNotes(a.Host.Upd.Notes, locale)); localized != "" {
				notesText = localized
			}
		}
		ui.Column().Key("update-notes").Style(
			s.Width(s.Fill), s.Padding(10, 12), s.Gap(4), s.Radius(p.RBtn),
			s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft),
		).Children(func() {
			ui.Text(m.SettingsAboutNotesTitle(a.Host.Upd.Version)).Style(s.FontSize(12.5), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			ui.Text(notesText).Style(s.FontSize(12), s.LineHeight(1.5), s.TextColor(p.InkMuted))
		})
	}
}
