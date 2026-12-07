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

func resolveDialogPalette(h *Host, p theme.Palette) theme.Palette {
	if p.Card.IsSet() && p.Card.A > 0 {
		return p
	}
	if h != nil && h.ResolvedThemePalette != nil {
		return h.ResolvedThemePalette()
	}
	return theme.Compute(false, theme.AccentBlue, 0.5)
}

func (a *view) targetVersion(curVer string) string {
	if v := strings.TrimSpace(a.Host.Upd.Version); v != "" {
		return v
	}
	return curVer
}

func (a *view) buildUpdateDialog(p theme.Palette) {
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
		a.buildUpdateDialogContent(c, p)
	})
}

func (a *view) buildUpdateDialogContent(c *ui.Context, p theme.Palette) {
	p = resolveDialogPalette(a.host, p)
	p.Reduced = p.Reduced || a.ReduceMotion()
	m := locales.In(c.Locale())
	isZH := NormalizeReleaseLocale(c.Locale()) == LocaleZhHans
	curVer := a.appVersionString()
	closeModal := func() { a.closeUpdateDialog() }

	winH := c.Size().Peek().Height
	maxNotesH := float32(260)
	if winH > 0 && winH*0.36 < maxNotesH {
		maxNotesH = max(120, winH*0.36)
	}

	dlgLabel := dlgPickText(isZH, "软件更新", "Software Update")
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

	overlay.ModalDialog(p, overlay.ModalDialogSpec{
		BackdropKey: "upd-dialog-backdrop",
		DialogKey:   "upd-dialog-card",
		Label:       dlgLabel,
		Width:       480,
		MinWidth:    300,
		OnClose:     closeModal,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(14)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(func() string {
						st := statusMemo.Get()
						if st == state.UpdateAvailable || st == state.UpdateDownloading || st == state.UpdatePaused || st == state.UpdateReady {
							ver := a.targetVersion(curVer)
							if isZH {
								return fmt.Sprintf("发现新版本 v%s", ver)
							}
							return fmt.Sprintf("Update Available v%s", ver)
						}
						return dlgLabel
					}).Style(
						s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold),
						s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0),
					)
					ui.Box().Style(
						s.Padding(2, 8), s.Radius(p.RSM),
						s.Background(p.Shell), s.BorderWidth(1), s.BorderColor(p.LineSoft),
					).Children(func() {
						ui.Text(func() string {
							a.Signals.Watch(kit.DomainOverlays)
							return "v" + a.targetVersion(curVer)
						}).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted))
					})
				})

				ui.Text(func() string {
					a.Signals.Watch(kit.DomainOverlays)
					return a.updateDialogStatusLine(m, curVer, isZH)
				}).Style(s.FontSize(theme.FontSmall), s.TextColor(p.InkMuted))

				ui.Show(func() bool {
					st := statusMemo.Get()
					return st == state.UpdateDownloading || st == state.UpdatePaused
				}, func() {
					a.buildUpdateProgressBlock(p, isZH)
				})

				ui.Show(func() bool {
					a.Signals.Watch(kit.DomainOverlays)
					return a.Host.Upd.Status == state.UpdateError && strings.TrimSpace(a.Host.Upd.ErrText) != ""
				}, func() {
					ui.Box().Key("upd-dialog-error").Style(
						s.Width(s.Fill), s.Padding(10, 12), s.Radius(p.RBtn),
						s.Background(p.Danger.Alpha(0.08)), s.BorderWidth(1), s.BorderColor(p.Danger.Alpha(0.32)),
					).Children(func() {
						ui.Text(func() string {
							a.Signals.Watch(kit.DomainOverlays)
							return a.Host.Upd.ErrText
						}).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.Danger))
					})
				})

				ui.Show(func() bool { return notesMemo.Get() != "" }, func() {
					notesHeading := dlgPickText(isZH, "更新内容", "What's New")
					ui.Column().Key("upd-dialog-notes-wrap").Style(
						s.Width(s.Fill), s.Radius(p.RCard),
						s.Background(p.Shell), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
					).Children(func() {
						layout.NativeScroll(p, "upd-dialog-notes-scroll", kit.EnsureScroll(&a.Host.Upd.NotesScroll), layout.NativeScrollOptions{
							Reduced:     p.Reduced,
							MaxHeight:   maxNotesH,
							Shrink:      true,
							TopInset:    4,
							BottomInset: 4,
						}, func() {
							ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(6)).Children(func() {
								ui.Text(notesHeading).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
								ui.Text(notesMemo).Style(s.FontSize(theme.FontSmall), s.LineHeight(1.55), s.TextColor(p.InkMuted))
							})
						})
					})
				})

				ui.Row().Key("upd-dialog-footer").Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					ui.Dynamic(func() {
						a.buildUpdateDialogButtons(p, statusMemo.Get(), isZH, closeModal)
					})
				})
			})
		},
	})
}

func (a *view) buildUpdateProgressBlock(p theme.Palette, isZH bool) {
	ui.Column().Key("upd-dialog-progress").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		var track ui.Element
		track = ui.Box().Key("upd-dialog-progress-track").Style(s.Width(s.Fill), s.Height(6)).Ref(&track).Draw(func(painter *ui.Painter, r ui.Rect) {
			ratio := a.updateProgressRatio()
			barCol := p.Accent
			if a.Host.Upd.Status == state.UpdatePaused {
				barCol = p.Warning
			}
			painter.Fill(r, p.LineSoft, 3)
			if ratio > 0 {
				painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, barCol, 3)
			}
		})
		ui.Effect(func() {
			a.Signals.Watch(kit.DomainOverlays)
			track.Repaint()
		})
		ui.Text(func() string {
			a.Signals.Watch(kit.DomainOverlays)
			pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
			return a.updateProgressMeta(pct, isZH)
		}).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(p.InkFaint))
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

func (a *view) buildUpdateDialogButtons(p theme.Palette, status state.UpdateStatus, isZH bool, closeModal func()) {
	switch status {
	case state.UpdateAvailable:
		buildUpdateDlgBtn(p, "upd-dlg-later", dlgPickText(isZH, "稍后", "Later"), false, false, closeModal)
		buildUpdateDlgBtn(p, "upd-dlg-install", dlgPickText(isZH, "下载并安装", "Download & Install"), true, false, a.installPendingUpdate)
	case state.UpdateDownloading:
		buildUpdateDlgBtn(p, "upd-dlg-pause", dlgPickText(isZH, "暂停", "Pause"), false, false, a.pausePendingUpdate)
		buildUpdateDlgBtn(p, "upd-dlg-cancel", dlgPickText(isZH, "取消", "Cancel"), false, false, a.cancelPendingUpdate)
	case state.UpdatePaused:
		buildUpdateDlgBtn(p, "upd-dlg-cancel", dlgPickText(isZH, "取消", "Cancel"), false, false, a.cancelPendingUpdate)
		buildUpdateDlgBtn(p, "upd-dlg-resume", dlgPickText(isZH, "继续", "Resume"), true, false, a.resumePendingUpdate)
	case state.UpdateError:
		buildUpdateDlgBtn(p, "upd-dlg-close", dlgPickText(isZH, "关闭", "Close"), false, false, closeModal)
		buildUpdateDlgBtn(p, "upd-dlg-retry", dlgPickText(isZH, "重试", "Retry"), true, false, func() {
			if a.Host.Upd.Release != nil {
				a.installPendingUpdate()
				return
			}
			a.checkForUpdates(true)
		})
	case state.UpdateReady:
		buildUpdateDlgBtn(p, "upd-dlg-later", dlgPickText(isZH, "稍后重启", "Restart Later"), false, false, closeModal)
		buildUpdateDlgBtn(p, "upd-dlg-relaunch", dlgPickText(isZH, "立即重启", "Restart Now"), true, false, a.relaunchForUpdate)
	default:
		buildUpdateDlgBtn(p, "upd-dlg-close", dlgPickText(isZH, "关闭", "Close"), false, false, closeModal)
		checking := status == state.UpdateChecking
		lbl := dlgPickText(isZH, "检查更新", "Check for Updates")
		if checking {
			lbl = dlgPickText(isZH, "正在检查…", "Checking…")
		}
		buildUpdateDlgBtn(p, "upd-dlg-check", lbl, true, checking, func() { a.checkForUpdates(true) })
	}
}

func buildUpdateDlgBtn(p theme.Palette, key, label string, primary, disabled bool, onClick func()) {
	tone := action.ToneOutline
	if primary {
		tone = action.ToneAccent
	}
	action.Button(p, action.ButtonSpec{
		Key:      key,
		Label:    label,
		Tone:     tone,
		Size:     action.SizeLG,
		Disabled: disabled,
		OnClick:  onClick,
	})
}
