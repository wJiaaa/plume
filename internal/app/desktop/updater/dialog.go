// dialog.go 实现独立的应用内更新模态对话框：展示新版本号、对应语言更新日志、
// 「下载并安装」、下载进度条、「暂停/继续/取消」、失败重试与「立即重启」，供活动栏更新圆钮与全局 Overlay 渲染接入。
package updater

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func (a *view) openUpdateDialog() {
	if a.App == nil {
		return
	}
	a.Host.Upd.DialogOpen = true
	kit.EnsureScroll(&a.Host.Upd.NotesScroll).ScrollTo(0, 0)
	if a.Host.Upd.Status == state.UpdateIdle {
		a.checkForUpdates(false)
	}
	a.Signals.Notify(kit.DomainOverlays)
	a.RT.Dispatch(func() {})
}

func (a *view) closeUpdateDialog() {
	if a.App == nil {
		return
	}
	a.Host.Upd.DialogOpen = false
	a.Signals.Notify(kit.DomainOverlays)
	a.RT.Dispatch(func() {})
}

func (a *view) isUpdateDialogOpen() bool {
	return a.App != nil && a.Host.Upd.DialogOpen
}

func (a *view) targetVersion(curVer string) string {
	if v := strings.TrimSpace(a.Host.Upd.Version); v != "" {
		return v
	}
	return curVer
}

func (a *view) buildUpdateDialog() {
	if a.App == nil {
		return
	}
	c := ui.Current()
	if c == nil {
		return
	}
	ui.Show(func() bool {
		a.Signals.Watch(kit.DomainOverlays)
		return a.Host.Upd.DialogOpen
	}, func() {
		a.buildUpdateDialogContent(c)
	})
}

func (a *view) buildUpdateDialogContent(c *ui.Context) {
	r := theme.Reader()
	reducedFn := func() bool {
		return theme.ReducedOf(r)() || a.WatchReduceMotion()
	}
	isZHFn := func() bool {
		return NormalizeReleaseLocale(c.Locale()) == LocaleZhHans
	}
	curVer := a.appVersionString()
	closeModal := func() { a.closeUpdateDialog() }

	winSize := c.Size()
	maxNotesHFn := func() s.Length {
		winH := winSize.Get().Height
		maxH := float32(260)
		if winH > 0 && winH*0.36 < maxH {
			maxH = max(120, winH*0.36)
		}
		return s.Px(maxH)
	}

	initLabel := dlgPickText(NormalizeReleaseLocale(ui.Untrack(c.Locale)) == LocaleZhHans, "软件更新", "Software Update")
	statusMemo := ui.NewMemo(func() state.UpdateStatus {
		a.Signals.Watch(kit.DomainOverlays)
		return a.Host.Upd.Status
	})
	notesMemo := ui.NewMemo(func() string {
		a.Signals.Watch(kit.DomainOverlays)
		loc := c.Locale()
		if strings.TrimSpace(a.Host.Upd.Notes) != "" {
			return SelectReleaseNotesForLocale(a.Host.Upd.Notes, loc)
		}
		return CurrentVersionReleaseNotes(a.targetVersion(curVer), loc)
	})
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	dangerCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "upd-dialog-backdrop",
		DialogKey:   "upd-dialog-card",
		Label:       initLabel,
		Width:       480,
		MinWidth:    300,
		ReducedFn:   reducedFn,
		OnClose:     closeModal,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(14)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(func() string {
						st := statusMemo.Get()
						isZH := isZHFn()
						if st == state.UpdateAvailable || st == state.UpdateDownloading || st == state.UpdatePaused || st == state.UpdateReady {
							ver := a.targetVersion(curVer)
							if isZH {
								return fmt.Sprintf("发现新版本 v%s", ver)
							}
							return fmt.Sprintf("Update Available v%s", ver)
						}
						return dlgPickText(isZH, "软件更新", "Software Update")
					}).Style(
						s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold),
						s.TextColor(inkCol), s.Grow(1), s.MinWidth(0),
					)
					ui.Box().Style(
						s.Padding(2, 8), s.BorderWidth(1),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RSM), s.Background(cur.Shell), s.BorderColor(cur.LineSoft))
						}),
					).Children(func() {
						ui.Text(func() string {
							a.Signals.Watch(kit.DomainOverlays)
							return "v" + a.targetVersion(curVer)
						}).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkMutedCol))
					})
				})

				ui.Text(func() string {
					a.Signals.Watch(kit.DomainOverlays)
					loc := c.Locale()
					return a.updateDialogStatusLine(locales.In(loc), curVer, NormalizeReleaseLocale(loc) == LocaleZhHans)
				}).Style(s.FontSize(theme.FontSmall), s.TextColor(inkMutedCol))

				ui.Show(func() bool {
					st := statusMemo.Get()
					return st == state.UpdateDownloading || st == state.UpdatePaused
				}, func() {
					a.buildUpdateProgressBlock(r, isZHFn)
				})

				ui.Show(func() bool {
					a.Signals.Watch(kit.DomainOverlays)
					return a.Host.Upd.Status == state.UpdateError && strings.TrimSpace(a.Host.Upd.ErrText) != ""
				}, func() {
					ui.Box().Key("upd-dialog-error").Style(
						s.Width(s.Fill), s.Padding(10, 12), s.BorderWidth(1),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RBtn), s.Background(cur.Danger.Alpha(0.08)), s.BorderColor(cur.Danger.Alpha(0.32)))
						}),
					).Children(func() {
						ui.Text(func() string {
							a.Signals.Watch(kit.DomainOverlays)
							return a.Host.Upd.ErrText
						}).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(dangerCol))
					})
				})

				ui.Show(func() bool { return notesMemo.Get() != "" }, func() {
					ui.Column().Key("upd-dialog-notes-wrap").Style(
						s.Width(s.Fill), s.MaxHeight(maxNotesHFn), s.BorderWidth(1), s.Overflow(s.Clip),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RCard), s.Background(cur.Shell), s.BorderColor(cur.LineSoft))
						}),
					).Children(func() {
						layout.NativeScroll("upd-dialog-notes-scroll", kit.EnsureScroll(&a.Host.Upd.NotesScroll), layout.NativeScrollOptions{
							ReducedFn:   reducedFn,
							FitContent:  true,
							TopInset:    4,
							BottomInset: 4,
						}, func() {
							ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(6)).Children(func() {
								ui.Text(func() string {
									return dlgPickText(isZHFn(), "更新内容", "What's New")
								}).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold), s.TextColor(inkCol))
								ui.Text(notesMemo).Style(s.FontSize(theme.FontSmall), s.LineHeight(1.55), s.TextColor(inkMutedCol))
							})
						})
					})
				})

				ui.Row().Key("upd-dialog-footer").Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					a.buildUpdateDialogButtons(statusMemo, isZHFn, closeModal)
				})
			})
		},
	})
}

func (a *view) buildUpdateProgressBlock(r ui.Reader[theme.Palette], isZHFn func() bool) {
	ui.Column().Key("upd-dialog-progress").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		var track ui.Element
		track = ui.Box().Key("upd-dialog-progress-track").Style(s.Width(s.Fill), s.Height(6)).Ref(&track).Draw(func(painter *ui.Painter, rect ui.Rect) {
			cur := r.Peek()
			ratio := a.updateProgressRatio()
			barCol := cur.Accent
			if a.Host.Upd.Status == state.UpdatePaused {
				barCol = cur.Warning
			}
			painter.Fill(rect, cur.LineSoft, 3)
			if ratio > 0 {
				painter.Fill(ui.Rect{X: rect.X, Y: rect.Y, W: rect.W * ratio, H: rect.H}, barCol, 3)
			}
		})
		theme.RepaintOn(track, r)
		ui.Effect(func() {
			a.Signals.Watch(kit.DomainOverlays)
			track.Repaint()
		})
		ui.Text(func() string {
			a.Signals.Watch(kit.DomainOverlays)
			pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
			return a.updateProgressMeta(pct, isZHFn())
		}).Style(
			s.FontSize(theme.FontLabel), s.FontFeatures("tnum"),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
	})
}

func (a *view) updateProgressMeta(pct int, isZH bool) string {
	paused := a.Host.Upd.Status == state.UpdatePaused
	if a.Host.Upd.Total > 0 {
		dl, tot := float64(a.Host.Upd.Downloaded)/(1024*1024), float64(a.Host.Upd.Total)/(1024*1024)
		if paused {
			if isZH {
				return fmt.Sprintf("已暂停下载 %d%%（%.1f / %.1f MB）", pct, dl, tot)
			}
			return fmt.Sprintf("Paused %d%% (%.1f / %.1f MB)", pct, dl, tot)
		}
		if isZH {
			return fmt.Sprintf("正在下载… %d%%（%.1f / %.1f MB）", pct, dl, tot)
		}
		return fmt.Sprintf("Downloading… %d%% (%.1f / %.1f MB)", pct, dl, tot)
	}
	if paused {
		if isZH {
			return fmt.Sprintf("已暂停下载 %d%%", pct)
		}
		return fmt.Sprintf("Paused %d%%", pct)
	}
	if isZH {
		return fmt.Sprintf("正在下载… %d%%", pct)
	}
	return fmt.Sprintf("Downloading… %d%%", pct)
}

func (a *view) updateDialogStatusLine(m locales.Messages, curVer string, isZH bool) string {
	switch a.Host.Upd.Status {
	case state.UpdateChecking:
		return m.SettingsAboutVersionBase(curVer) + " · " + m.SettingsAboutStatusChecking()
	case state.UpdateUpToDate:
		return m.SettingsAboutVersionBase(curVer) + " · " + m.SettingsAboutStatusUpToDate()
	case state.UpdateAvailable:
		if isZH {
			return fmt.Sprintf("当前版本 v%s，可更新至 v%s。", curVer, a.Host.Upd.Version)
		}
		return fmt.Sprintf("Current v%s, update v%s available.", curVer, a.Host.Upd.Version)
	case state.UpdateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		return m.SettingsAboutStatusDownloading(a.Host.Upd.Version, pct)
	case state.UpdatePaused:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		if isZH {
			return fmt.Sprintf("已暂停下载 v%s（%d%%）", a.Host.Upd.Version, pct)
		}
		return fmt.Sprintf("Download paused v%s (%d%%)", a.Host.Upd.Version, pct)
	case state.UpdateReady:
		return m.SettingsAboutStatusReady(a.Host.Upd.Version)
	case state.UpdateUnsupported:
		return m.SettingsAboutStatusUnsupported()
	case state.UpdateError:
		return m.SettingsAboutStatusError()
	default:
		return m.SettingsAboutVersionBase(curVer)
	}
}

func dlgPickText(isZH bool, zh, en string) string {
	if isZH {
		return zh
	}
	return en
}

func (a *view) buildUpdateDialogButtons(statusMemo ui.Reader[state.UpdateStatus], isZHFn func() bool, closeModal func()) {
	pickFn := func(zh, en string) func() string {
		return func() string { return dlgPickText(isZHFn(), zh, en) }
	}
	ui.Show(func() bool { return statusMemo.Get() == state.UpdateAvailable }, func() {
		buildUpdateDlgBtn("upd-dlg-later", pickFn("稍后", "Later"), false, nil, closeModal)
		buildUpdateDlgBtn("upd-dlg-install", pickFn("下载并安装", "Download & Install"), true, nil, a.installPendingUpdate)
	})
	ui.Show(func() bool { return statusMemo.Get() == state.UpdateDownloading }, func() {
		buildUpdateDlgBtn("upd-dlg-pause", pickFn("暂停", "Pause"), false, nil, a.pausePendingUpdate)
		buildUpdateDlgBtn("upd-dlg-cancel", pickFn("取消", "Cancel"), false, nil, a.cancelPendingUpdate)
	})
	ui.Show(func() bool { return statusMemo.Get() == state.UpdatePaused }, func() {
		buildUpdateDlgBtn("upd-dlg-cancel", pickFn("取消", "Cancel"), false, nil, a.cancelPendingUpdate)
		buildUpdateDlgBtn("upd-dlg-resume", pickFn("继续", "Resume"), true, nil, a.resumePendingUpdate)
	})
	ui.Show(func() bool { return statusMemo.Get() == state.UpdateError }, func() {
		buildUpdateDlgBtn("upd-dlg-close", pickFn("关闭", "Close"), false, nil, closeModal)
		buildUpdateDlgBtn("upd-dlg-retry", pickFn("重试", "Retry"), true, nil, func() {
			if a.Host.Upd.Release != nil {
				a.installPendingUpdate()
				return
			}
			a.checkForUpdates(true)
		})
	})
	ui.Show(func() bool { return statusMemo.Get() == state.UpdateReady }, func() {
		buildUpdateDlgBtn("upd-dlg-later", pickFn("稍后重启", "Restart Later"), false, nil, closeModal)
		buildUpdateDlgBtn("upd-dlg-relaunch", pickFn("立即重启", "Restart Now"), true, nil, a.relaunchForUpdate)
	})
	ui.Show(func() bool {
		switch statusMemo.Get() {
		case state.UpdateAvailable, state.UpdateDownloading, state.UpdatePaused, state.UpdateError, state.UpdateReady:
			return false
		default:
			return true
		}
	}, func() {
		buildUpdateDlgBtn("upd-dlg-close", pickFn("关闭", "Close"), false, nil, closeModal)
		buildUpdateDlgBtn("upd-dlg-check", func() string {
			if statusMemo.Get() == state.UpdateChecking {
				return dlgPickText(isZHFn(), "正在检查…", "Checking…")
			}
			return dlgPickText(isZHFn(), "检查更新", "Check for Updates")
		}, true, func() bool {
			return statusMemo.Get() == state.UpdateChecking
		}, func() { a.checkForUpdates(true) })
	})
}

func buildUpdateDlgBtn(key string, labelFn func() string, primary bool, disabledFn func() bool, onClick func()) {
	tone := action.ToneOutline
	if primary {
		tone = action.ToneAccent
	}
	action.Button(action.ButtonSpec{
		Key:          key,
		LabelFunc:    labelFn,
		Tone:         tone,
		Size:         action.SizeLG,
		DisabledFunc: disabledFn,
		OnClick:      onClick,
	})
}
