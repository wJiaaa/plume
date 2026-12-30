// settings_about_update.go 渲染「设置 › 关于」中的版本更新行、增量体积对比徽标、下载进度速率与新版本说明卡片。
package storage

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

type aboutUpdateNotesKey struct {
	show    bool
	version string
	notes   string
	locale  string
}

type aboutUpdateActionKey struct {
	status        stateupd.UpdateStatus
	preDownloaded bool
}

func (a *view) updateProgressRatio() float32 {
	if a.host.UpdateProgressRatio != nil {
		return a.host.UpdateProgressRatio()
	}
	total := a.app.HostRuntime.Upd.EffectiveTotalBytes()
	if total <= 0 {
		return 0
	}
	r := float32(a.app.HostRuntime.Upd.Downloaded) / float32(total)
	return min(max(r, 0), 1)
}

func (a *view) buildAboutUpdateRows(curVersion string) {
	r := theme.Reader()
	statusDescFn := func() string {
		_ = a.app.UpdRev()
		return a.aboutUpdateStatusText(curVersion)
	}

	cancelUpdate := func() {
		if a.host.CancelPendingUpdate != nil {
			a.host.CancelPendingUpdate()
		} else if a.app.HostRuntime.Upd.Cancel != nil {
			a.app.HostRuntime.Upd.Cancel()
		}
	}

	ui.Row().Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(14, theme.Space16),
		s.GapX(theme.Space16), s.GapY(theme.Space10), s.Align(s.Center),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(3)).Children(func() {
			primitive.Text(primitive.TextSpec{
				Size:   primitive.SizeBody,
				Weight: theme.WeightMedium,
				Tone:   primitive.TextInk,
				Value:  locales.SettingsAboutVersionTitle,
			})
			primitive.Text(primitive.TextSpec{
				Key:         "about-update-status-desc",
				Size:        primitive.SizeCaption,
				Tone:        primitive.TextFaint,
				TabularNums: true,
				Value:       statusDescFn,
			}).Selectable()
		})
		ui.Box().Style(s.NoShrink(true), s.MaxWidth(s.Percent(100))).Children(func() {
			ui.DynamicOn(func() aboutUpdateActionKey {
				_ = a.app.UpdRev()
				return aboutUpdateActionKey{
					status:        a.app.HostRuntime.Upd.Status,
					preDownloaded: a.app.HostRuntime.Upd.PreDownloaded,
				}
			}, func(ak aboutUpdateActionKey) {
				a.buildAboutUpdateActionButtons(ak, cancelUpdate)
			})
		})
	})

	a.buildAboutDeltaBadgeBlock()
	a.buildAboutProgressBlock(r)
	a.buildAboutErrorBlock()
	a.buildAboutPendingNotesBlock()
}

func (a *view) buildAboutUpdateActionButtons(ak aboutUpdateActionKey, cancelUpdate func()) {
	switch ak.status {
	case stateupd.UpdateChecking:
		action.Button(action.ButtonSpec{
			Key:      "update-checking",
			Label:    locales.SettingsAboutButtonChecking,
			Tone:     action.ToneOutline,
			Size:     action.SizeMD,
			Disabled: func() bool { return true },
		})
	case stateupd.UpdateAvailable:
		action.Button(action.ButtonSpec{
			Key:   "update-install",
			Label: locales.SettingsAboutButtonInstall,
			Tone:  action.TonePrimary,
			Size:  action.SizeMD,
			OnClick: func() {
				if a.host.InstallPendingUpdate != nil {
					a.host.InstallPendingUpdate()
				}
			},
		})
	case stateupd.UpdateDownloading:
		ui.Row().Style(s.Gap(6)).Children(func() {
			if a.host.PausePendingUpdate != nil {
				action.Button(action.ButtonSpec{
					Key:     "update-pause",
					Label:   locales.UpdaterButtonPause,
					Tone:    action.ToneOutline,
					Size:    action.SizeMD,
					OnClick: a.host.PausePendingUpdate,
				})
			}
			action.Button(action.ButtonSpec{
				Key:     "update-cancel",
				Label:   locales.SettingsAboutButtonCancel,
				Tone:    action.ToneOutline,
				Size:    action.SizeMD,
				OnClick: cancelUpdate,
			})
		})
	case stateupd.UpdatePaused:
		ui.Row().Style(s.Gap(6)).Children(func() {
			if a.host.ResumePendingUpdate != nil {
				action.Button(action.ButtonSpec{
					Key:     "update-resume",
					Label:   locales.UpdaterButtonResume,
					Tone:    action.TonePrimary,
					Size:    action.SizeMD,
					OnClick: a.host.ResumePendingUpdate,
				})
			}
			action.Button(action.ButtonSpec{
				Key:     "update-cancel-paused",
				Label:   locales.SettingsAboutButtonCancel,
				Tone:    action.ToneOutline,
				Size:    action.SizeMD,
				OnClick: cancelUpdate,
			})
		})
	case stateupd.UpdateReady:
		lblFn := locales.SettingsAboutButtonRelaunch
		if ak.preDownloaded {
			lblFn = locales.UpdaterButtonRelaunchApply
		}
		action.Button(action.ButtonSpec{
			Key:   "update-relaunch",
			Label: lblFn,
			Tone:  action.TonePrimary,
			Size:  action.SizeMD,
			Disabled: func() bool {
				_ = a.app.UpdRev()
				return a.app.HostRuntime.Upd.Phase == stateupd.UpdatePhaseInstalling
			},
			OnClick: func() {
				if a.host.RelaunchForUpdate != nil {
					a.host.RelaunchForUpdate()
				}
			},
		})
	default:
		action.Button(action.ButtonSpec{
			Key:   "update-check",
			Label: locales.SettingsAboutButtonCheck,
			Tone:  action.ToneOutline,
			Size:  action.SizeMD,
			OnClick: func() {
				if a.host.CheckForUpdates != nil {
					a.host.CheckForUpdates(true)
				}
			},
		})
	}
}

func (a *view) buildAboutDeltaBadgeBlock() {
	modeMemo := ui.NewMemo(func() string {
		_ = a.app.UpdRev()
		u := a.app.HostRuntime.Upd
		active := u.Status == stateupd.UpdateAvailable ||
			u.Status == stateupd.UpdateDownloading ||
			u.Status == stateupd.UpdatePaused ||
			u.Status == stateupd.UpdateReady
		if !active {
			return ""
		}
		if u.FallbackUsed {
			return "fallback"
		}
		if u.IsDelta && u.DeltaSize > 0 && u.FullSize > 0 {
			return "delta"
		}
		if u.FullSize > 0 {
			return "full"
		}
		return ""
	})

	ui.DynamicOn(modeMemo.Get, func(mode string) {
		if mode == "" {
			return
		}
		ui.Box().Style(s.Width(s.Fill), s.Padding(0, theme.Space16, 10, theme.Space16)).Children(func() {
			switch mode {
			case "delta":
				primitive.Surface(primitive.SurfaceSpec{
					Key:        "about-update-delta-badge",
					Tone:       primitive.SurfaceNotice,
					Border:     primitive.BorderAccent,
					Radius:     primitive.RadiusBtn,
					Row:        true,
					FillWidth:  true,
					Gap:        theme.Space8,
					Padding:    s.Padding(7, 10),
					ExtraStyle: []s.Attr{s.Align(s.Center), s.Wrap(true)},
					Children: func() {
						ui.Box().Style(
							s.Padding(2, 6), s.Radius(4), s.BorderWidth(1),
							theme.StyleOf(theme.Reader(), func(cur theme.Palette) s.Attr {
								return s.Of(
									s.Background(cur.Accent.Alpha(theme.Lerp(0.11, 0.20, cur.DarkMix))),
									s.BorderColor(cur.Accent.Alpha(theme.Lerp(0.32, 0.42, cur.DarkMix))),
									s.TextColor(cur.Accent.MixOklab(cur.Ink, theme.Lerp(0.42, 0.08, cur.DarkMix))),
								)
							}),
						).Children(func() {
							ui.Text(locales.UpdaterDeltaBadge).Style(
								s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
							)
						})
						primitive.Text(primitive.TextSpec{
							Key:         "about-update-delta-savings",
							Size:        primitive.SizeCaption,
							Tone:        primitive.TextInk,
							TabularNums: true,
							Grow:        true,
							Value: func() string {
								_ = a.app.UpdRev()
								u := a.app.HostRuntime.Upd
								return locales.UpdaterDeltaSavings(
									stateupd.FormatByteSize(u.DeltaSize),
									stateupd.FormatByteSize(u.FullSize),
									stateupd.FormatSavedPercent(u.SavedPercent),
								)
							},
						})
					},
				})
			case "fallback":
				primitive.Surface(primitive.SurfaceSpec{
					Key:       "about-update-fallback-notice",
					Tone:      primitive.SurfaceNotice,
					Border:    primitive.BorderWarning,
					Radius:    primitive.RadiusBtn,
					FillWidth: true,
					Padding:   s.Padding(7, 10),
					Children: func() {
						primitive.Text(primitive.TextSpec{
							Size:   primitive.SizeCaption,
							Weight: theme.WeightMedium,
							Tone:   primitive.TextWarning,
							Value:  locales.UpdaterPhaseFallbackFull,
						})
					},
				})
			case "full":
				primitive.Surface(primitive.SurfaceSpec{
					Key:       "about-update-full-size",
					Tone:      primitive.SurfaceNotice,
					Border:    primitive.BorderSoft,
					Radius:    primitive.RadiusBtn,
					FillWidth: true,
					Padding:   s.Padding(6, 10),
					Children: func() {
						primitive.Text(primitive.TextSpec{
							Size:        primitive.SizeLabel,
							Tone:        primitive.TextMuted,
							TabularNums: true,
							Value: func() string {
								_ = a.app.UpdRev()
								return locales.UpdaterFullSizeLabel(stateupd.FormatByteSize(a.app.HostRuntime.Upd.FullSize))
							},
						})
					},
				})
			}
		})
	})
}

func (a *view) buildAboutProgressBlock(r ui.Reader[theme.Palette]) {
	ui.Show(func() bool {
		_ = a.app.UpdRev()
		return a.app.HostRuntime.Upd.Status == stateupd.UpdateDownloading || a.app.HostRuntime.Upd.Status == stateupd.UpdatePaused
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, theme.Space16, 12, theme.Space16), s.Gap(6)).Children(func() {
			ui.ProgressBar(func() float64 {
				_ = a.app.UpdRev()
				return max(0, min(1, float64(a.updateProgressRatio())))
			}).Key("update-progress-track").Style(
				s.Width(s.Fill), s.MinWidth(0), s.Height(4), s.Radius(2),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
					_ = a.app.UpdRev()
					if a.app.HostRuntime.Upd.Status == stateupd.UpdatePaused {
						return cur.Warning
					}
					return cur.Accent
				})),
			)
			primitive.Text(primitive.TextSpec{
				Key:         "about-update-progress-meta",
				Size:        primitive.SizeLabel,
				Tone:        primitive.TextFaint,
				TabularNums: true,
				Value: func() string {
					_ = a.app.UpdRev()
					pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
					return a.aboutProgressMetaText(pct)
				},
			})
		})
	})
}

func (a *view) buildAboutErrorBlock() {
	ui.DynamicOn(func() string {
		_ = a.app.UpdRev()
		if a.app.HostRuntime.Upd.Status == stateupd.UpdateError {
			return a.app.HostRuntime.Upd.ErrText
		}
		return ""
	}, func(errText string) {
		if errText == "" {
			return
		}
		ui.Box().Style(s.Width(s.Fill), s.Padding(0, theme.Space16, 12, theme.Space16)).Children(func() {
			primitive.Surface(primitive.SurfaceSpec{
				Key:       "about-update-error",
				Tone:      primitive.SurfaceNotice,
				Border:    primitive.BorderDanger,
				Radius:    primitive.RadiusBtn,
				FillWidth: true,
				Padding:   s.Padding(8, 12),
				Children: func() {
					primitive.Text(primitive.TextSpec{
						Size:       primitive.SizeCaption,
						Tone:       primitive.TextDanger,
						LineHeight: 1.45,
						Value:      func() string { return errText },
					})
				},
			})
		})
	})
}

func (a *view) buildAboutPendingNotesBlock() {
	c := ui.Current()
	ui.DynamicOn(func() aboutUpdateNotesKey {
		_ = a.app.UpdRev()
		st := a.app.HostRuntime.Upd.Status
		show := a.app.HostRuntime.Upd.Notes != "" && (st == stateupd.UpdateAvailable || st == stateupd.UpdateDownloading || st == stateupd.UpdatePaused || st == stateupd.UpdateReady)
		if !show {
			return aboutUpdateNotesKey{}
		}
		return aboutUpdateNotesKey{
			show:    true,
			version: a.app.HostRuntime.Upd.Version,
			notes:   a.app.HostRuntime.Upd.Notes,
			locale:  c.Locale(),
		}
	}, func(nk aboutUpdateNotesKey) {
		if !nk.show {
			return
		}
		notesText := SelectAboutReleaseNotes(nk.notes, nk.locale)
		if a.host.LocalizedUpdateNotes != nil {
			if localized := strings.TrimSpace(a.host.LocalizedUpdateNotes(nk.notes, nk.locale)); localized != "" {
				notesText = localized
			}
		}
		ui.Box().Style(s.Width(s.Fill), s.Padding(0, theme.Space16, 12, theme.Space16)).Children(func() {
			primitive.Surface(primitive.SurfaceSpec{
				Key:       "update-notes",
				Tone:      primitive.SurfaceNotice,
				Border:    primitive.BorderSoft,
				Radius:    primitive.RadiusBtn,
				FillWidth: true,
				Gap:       6,
				Padding:   s.Padding(10, 12),
				Children: func() {
					primitive.Text(primitive.TextSpec{
						Size:   primitive.SizeSmall,
						Weight: theme.WeightSemibold,
						Tone:   primitive.TextInk,
						Value:  func() string { return locales.SettingsAboutNotesTitle(nk.version) },
					})
					a.buildAboutNotesMarkdown("update-notes-md", notesText)
				},
			})
		})
	})
}

func (a *view) aboutUpdateStatusText(curVersion string) string {
	u := a.app.HostRuntime.Upd
	statusDesc := locales.SettingsAboutVersionBase(curVersion)
	switch u.Status {
	case stateupd.UpdateChecking:
		return statusDesc
	case stateupd.UpdateUpToDate:
		return statusDesc + " · " + locales.SettingsAboutStatusUpToDate()
	case stateupd.UpdateAvailable:
		return statusDesc + " · " + locales.SettingsAboutStatusAvailable(u.Version)
	case stateupd.UpdateDownloading:
		if phaseTxt := aboutPhaseText(u.Phase); phaseTxt != "" {
			return statusDesc + " · " + phaseTxt
		}
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		return statusDesc + " · " + locales.SettingsAboutStatusDownloading(u.Version, pct)
	case stateupd.UpdatePaused:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		return statusDesc + " · " + locales.UpdaterStatusPausedVersion(u.Version, pct)
	case stateupd.UpdateReady:
		if u.Phase == stateupd.UpdatePhaseInstalling {
			return statusDesc + " · " + locales.UpdaterPhaseInstalling()
		}
		if u.PreDownloaded {
			return statusDesc + " · " + locales.UpdaterStatusPreDownloadedReady(u.Version)
		}
		return statusDesc + " · " + locales.SettingsAboutStatusReady(u.Version)
	case stateupd.UpdateUnsupported:
		return statusDesc + " · " + locales.SettingsAboutStatusUnsupported()
	case stateupd.UpdateError:
		return statusDesc + " · " + locales.SettingsAboutStatusError()
	default:
		return statusDesc
	}
}

func (a *view) aboutProgressMetaText(pct int) string {
	u := a.app.HostRuntime.Upd
	total := u.EffectiveTotalBytes()
	if u.Status == stateupd.UpdatePaused {
		if total > 0 {
			return locales.UpdaterProgressPausedBytes(pct, stateupd.FormatByteSize(u.Downloaded), stateupd.FormatByteSize(total))
		}
		return locales.UpdaterProgressPaused(pct)
	}
	switch u.Phase {
	case stateupd.UpdatePhasePreparingBaseline:
		return locales.UpdaterPhasePreparingBaseline()
	case stateupd.UpdatePhaseVerifyingPatch, stateupd.UpdatePhaseVerifyingFull:
		return locales.UpdaterPhaseVerifyingSignature()
	case stateupd.UpdatePhaseApplyingPatch:
		return locales.UpdaterPhaseApplyingPatch()
	case stateupd.UpdatePhaseFallbackFull:
		return locales.UpdaterPhaseFallbackFull()
	}
	if total > 0 {
		dlStr := stateupd.FormatByteSize(u.Downloaded)
		totStr := stateupd.FormatByteSize(total)
		if speed := stateupd.FormatByteSpeed(u.SpeedBytesPerSec); speed != "" {
			return locales.UpdaterProgressDownloadingSpeed(pct, dlStr, totStr, speed)
		}
		return locales.UpdaterProgressDownloadingBytes(pct, dlStr, totStr)
	}
	return locales.UpdaterProgressDownloading(pct)
}

func aboutPhaseText(phase stateupd.UpdatePhase) string {
	switch phase {
	case stateupd.UpdatePhasePreparingBaseline:
		return locales.UpdaterPhasePreparingBaseline()
	case stateupd.UpdatePhaseDownloadingPatch:
		return locales.UpdaterPhaseDownloadingPatch()
	case stateupd.UpdatePhaseVerifyingPatch, stateupd.UpdatePhaseVerifyingFull:
		return locales.UpdaterPhaseVerifyingSignature()
	case stateupd.UpdatePhaseApplyingPatch:
		return locales.UpdaterPhaseApplyingPatch()
	case stateupd.UpdatePhaseFallbackFull:
		return locales.UpdaterPhaseFallbackFull()
	case stateupd.UpdatePhaseDownloadingFull:
		return locales.UpdaterPhaseDownloadingFull()
	case stateupd.UpdatePhaseInstalling:
		return locales.UpdaterPhaseInstalling()
	default:
		return ""
	}
}
