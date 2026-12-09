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

func (a *view) buildAboutPage(m locales.Messages) {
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

	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	kit.SettingsSectionBlock("Plume", func() {
		ui.Row().Key("about-brand-row").Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
			if logo := AboutBrandLogoBitmap(); logo != nil {
				ui.Image(logo).Fit(ui.Contain).Key("about-brand-logo").Style(
					s.Width(36), s.Height(36), s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Radius(cur.RBtn) }),
				)
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text("Plume").Style(s.FontSize(14.5), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
				ui.Text(m.SettingsAboutBrandTagline()).Style(s.FontSize(12), s.TextColor(inkFaint))
			})
		})

		a.buildAboutUpdateRows(m, curVersion, locale, isZH)

		kit.SettingsRow(m.SettingsAboutUpdateFreqTitle(), m.SettingsAboutUpdateFreqDetail(), func() {
			sel := form.Select(form.SelectSpec{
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

		kit.SettingsRow(m.SettingsAboutReleasesTitle(), m.SettingsAboutReleasesDetail(), func() {
			kit.SettingsButton("open-releases", m.SettingsAboutReleasesButton(), func() {
				if err := mygo.Shell.OpenExternal("https://github.com/wJiaaa/plume/releases"); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			})
		})

		kit.SettingsRow(m.SettingsAboutRuntimeTitle(), fmt.Sprintf("%s · %s/%s · MyGo %s", runtime.Version(), runtime.GOOS, runtime.GOARCH, resolvedMyGoVersion()), nil)
		kit.SettingsRow(m.SettingsAboutDataDirTitle(), a.DataDir, func() {
			kit.SettingsButton("show-data-dir", m.SettingsRevealInFinder(), func() { mygo.Shell.ShowItemInFolder(a.DataDir) })
		})
	})

	a.buildCurrentVersionNotesSection(curVersion, m)
}

type aboutUpdateNotesKey struct {
	show    bool
	version string
	notes   string
}

func (a *view) buildAboutUpdateRows(m locales.Messages, curVersion, locale string, isZH bool) {
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })

	statusDescFn := func() string {
		_ = a.Signals.Watch(kit.DomainSettings)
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
		return statusDesc
	}

	cancelUpdate := func() {
		if a.host.CancelPendingUpdate != nil {
			a.host.CancelPendingUpdate()
		} else if a.Host.Upd.Cancel != nil {
			a.Host.Upd.Cancel()
		}
	}

	ui.Row().Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(14, theme.Space16),
		s.GapX(theme.Space16), s.GapY(theme.Space10), s.Align(s.Center),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(3)).Children(func() {
			ui.Text(m.SettingsAboutVersionTitle()).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
			ui.Text(statusDescFn).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint)).Selectable()
		})
		ui.Box().Style(s.NoShrink(true), s.MaxWidth(s.Percent(100))).Children(func() {
			ui.DynamicOn(func() state.UpdateStatus {
				_ = a.Signals.Watch(kit.DomainSettings)
				return a.Host.Upd.Status
			}, func(status state.UpdateStatus) {
				switch status {
				case state.UpdateChecking:
					kit.SettingsButton("update-checking", m.SettingsAboutButtonChecking(), func() {})
				case state.UpdateAvailable:
					kit.SettingsButton("update-install", m.SettingsAboutButtonInstall(), func() {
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
							kit.SettingsButton("update-pause", pauseLbl, a.host.PausePendingUpdate)
						}
						kit.SettingsButton("update-cancel", m.SettingsAboutButtonCancel(), cancelUpdate)
					})
				case state.UpdatePaused:
					resumeLbl := "Resume"
					if isZH {
						resumeLbl = "继续"
					}
					ui.Row().Style(s.Gap(6)).Children(func() {
						if a.host.ResumePendingUpdate != nil {
							kit.SettingsButton("update-resume", resumeLbl, a.host.ResumePendingUpdate)
						}
						kit.SettingsButton("update-cancel-paused", m.SettingsAboutButtonCancel(), cancelUpdate)
					})
				case state.UpdateReady:
					kit.SettingsButton("update-relaunch", m.SettingsAboutButtonRelaunch(), func() {
						if a.host.RelaunchForUpdate != nil {
							a.host.RelaunchForUpdate()
						}
					})
				default:
					kit.SettingsButton("update-check", m.SettingsAboutButtonCheck(), func() {
						if a.host.CheckForUpdates != nil {
							a.host.CheckForUpdates(true)
						}
					})
				}
			})
		})
	})

	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		return a.Host.Upd.Status == state.UpdateDownloading || a.Host.Upd.Status == state.UpdatePaused
	}, func() {
		track := ui.Box().Key("update-progress-track").Style(s.Width(s.Fill), s.Height(4))
		track.Draw(func(painter *ui.Painter, rect ui.Rect) {
			cur := r.Peek()
			ratio := a.updateProgressRatio()
			barCol := cur.Accent
			if a.Host.Upd.Status == state.UpdatePaused {
				barCol = cur.Warning
			}
			painter.Fill(rect, cur.LineSoft, 2)
			if ratio > 0 {
				painter.Fill(ui.Rect{X: rect.X, Y: rect.Y, W: rect.W * ratio, H: rect.H}, barCol, 2)
			}
		})
		theme.RepaintOn(track, r)
		firstSync := true
		ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
			if firstSync {
				firstSync = false
				return
			}
			track.Repaint()
		})
	})

	ui.DynamicOn(func() string {
		_ = a.Signals.Watch(kit.DomainSettings)
		if a.Host.Upd.Status == state.UpdateError {
			return a.Host.Upd.ErrText
		}
		return ""
	}, func(errText string) {
		if errText == "" {
			return
		}
		ui.Text(errText).Style(s.FontSize(12), s.TextColor(danger))
	})

	ui.DynamicOn(func() aboutUpdateNotesKey {
		_ = a.Signals.Watch(kit.DomainSettings)
		st := a.Host.Upd.Status
		show := a.Host.Upd.Notes != "" && (st == state.UpdateAvailable || st == state.UpdateDownloading || st == state.UpdatePaused || st == state.UpdateReady)
		if !show {
			return aboutUpdateNotesKey{}
		}
		return aboutUpdateNotesKey{show: true, version: a.Host.Upd.Version, notes: a.Host.Upd.Notes}
	}, func(nk aboutUpdateNotesKey) {
		if !nk.show {
			return
		}
		notesText := SelectAboutReleaseNotes(nk.notes, locale)
		if a.host.LocalizedUpdateNotes != nil {
			if localized := strings.TrimSpace(a.host.LocalizedUpdateNotes(nk.notes, locale)); localized != "" {
				notesText = localized
			}
		}
		ui.Column().Key("update-notes").Style(
			s.Width(s.Fill), s.Padding(10, 12), s.Gap(4), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			ui.Text(m.SettingsAboutNotesTitle(nk.version)).Style(s.FontSize(12.5), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
			ui.Text(notesText).Style(s.FontSize(12), s.LineHeight(1.5), s.TextColor(inkMuted))
		})
	})
}
