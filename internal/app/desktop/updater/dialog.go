// dialog.go 实现独立的应用内更新模态对话框：展示新版本号、对应语言更新日志、
// 「下载并安装」、下载进度条、「暂停/继续/取消」、失败重试与「立即重启」，供活动栏更新圆钮与全局 Overlay 渲染接入。
package updater

import (
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

type updateDialogState struct {
	open        bool
	notesScroll ui.ScrollState
}

var (
	dialogStateMu sync.Mutex
	dialogStates  = map[*state.App]*updateDialogState{}
)

func getDialogState(a *state.App, create bool) *updateDialogState {
	if a == nil {
		return nil
	}
	dialogStateMu.Lock()
	defer dialogStateMu.Unlock()
	st := dialogStates[a]
	if st == nil && create {
		st = &updateDialogState{}
		dialogStates[a] = st
	}
	return st
}

func (a *view) openUpdateDialog() {
	if a.App == nil {
		return
	}
	st := getDialogState(a.App, true)
	st.open = true
	st.notesScroll.Y = 0
	if a.Upd.Status == state.UpdateIdle {
		a.checkForUpdates(false)
	}
	if a.Update != nil {
		a.Update(func() {})
	}
}

func (a *view) closeUpdateDialog() {
	if a.App == nil {
		return
	}
	dialogStateMu.Lock()
	delete(dialogStates, a.App)
	dialogStateMu.Unlock()
	if a.Update != nil {
		a.Update(func() {})
	}
}

func (a *view) isUpdateDialogOpen() bool {
	st := getDialogState(a.App, false)
	return st != nil && st.open
}

func resolveDialogPalette(a *state.App, c *ui.Context, raw any) theme.Palette {
	if p, ok := raw.(theme.Palette); ok && p.Card.A > 0 {
		return p
	}
	if p, ok := raw.(*theme.Palette); ok && p != nil && p.Card.A > 0 {
		return *p
	}
	if a != nil && a.Bus.ResolvedThemePalette != nil && c != nil {
		return a.Bus.ResolvedThemePalette(c)
	}
	return theme.Compute(false, theme.AccentBlue, 0.5)
}

func (a *view) buildUpdateDialog(c *ui.Context, rawPalette any) {
	if a.App == nil || c == nil {
		return
	}
	st := getDialogState(a.App, false)
	if st == nil || !st.open {
		return
	}

	p := resolveDialogPalette(a.App, c, rawPalette)
	m := locales.In(c.Locale())
	isZH := NormalizeReleaseLocale(c.Locale()) == LocaleZhHans
	curVer := a.appVersionString()
	targetVer := strings.TrimSpace(a.Upd.Version)
	if targetVer == "" {
		targetVer = curVer
	}
	closeModal := func() { a.closeUpdateDialog() }

	winW, winH := c.Size()
	dlgW := float32(480)
	if winW > 0 && winW-48 < dlgW {
		dlgW = max(300, winW-48)
	}
	maxNotesH := float32(260)
	if winH > 0 && winH*0.36 < maxNotesH {
		maxNotesH = max(120, winH*0.36)
	}

	notesText := ""
	if strings.TrimSpace(a.Upd.Notes) != "" {
		notesText = SelectReleaseNotesForLocale(a.Upd.Notes, c.Locale())
	} else {
		notesText = CurrentVersionReleaseNotes(targetVer, c.Locale())
	}

	dlgLabel := "Software Update"
	if isZH {
		dlgLabel = "软件更新"
	}
	backdropClose, escapeClose := false, false
	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("upd-dialog-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.45))
		backdropClose = backdrop.Pressed()

		host := ui.Box(c.Key("upd-dialog-host")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().PassThrough()
		var card ui.Element
		host.Children(func() {
			card = ui.Column(c.Key("upd-dialog-card")).Width(dlgW).Radius(p.RDialog).
				Background(p.Card).Border(1, p.Line).Padding(20).Gap(14).
				Modal().Role(ui.RoleDialog).Label(dlgLabel)
			card.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					title := dlgLabel
					if a.Upd.Status == state.UpdateAvailable || a.Upd.Status == state.UpdateDownloading || a.Upd.Status == state.UpdatePaused || a.Upd.Status == state.UpdateReady {
						if isZH {
							title = fmt.Sprintf("发现新版本 v%s", targetVer)
						} else {
							title = fmt.Sprintf("Update Available v%s", targetVer)
						}
					}
					ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(p.Ink).Grow(1).MinWidth(0)
					ui.Box(c).Padding(2, 8).Radius(p.RSM).Background(p.Shell).Border(1, p.LineSoft).Children(func() {
						ui.Text(c, "v"+targetVer).Font("monospace").FontSize(11.5).TextColor(p.InkMuted)
					})
				})

				ui.Text(c, a.updateDialogStatusLine(m, curVer, isZH)).FontSize(12.5).TextColor(p.InkMuted)

				if a.Upd.Status == state.UpdateDownloading || a.Upd.Status == state.UpdatePaused {
					ratio := a.updateProgressRatio()
					pct := int(math.Round(float64(ratio * 100)))
					barCol := p.Accent
					if a.Upd.Status == state.UpdatePaused {
						barCol = p.Warning
					}
					ui.Column(c.Key("upd-dialog-progress")).FillWidth().Gap(6).Children(func() {
						ui.Box(c.Key("upd-dialog-progress-track")).FillWidth().Height(6).Draw(func(painter *ui.Painter, r ui.Rect) {
							painter.Fill(r, p.LineSoft, 3)
							if ratio > 0 {
								painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, barCol, 3)
							}
						})
						ui.Text(c, a.updateProgressMeta(pct, isZH)).FontSize(11.5).FontFeatures("tnum").TextColor(p.InkFaint)
					})
				}

				if a.Upd.Status == state.UpdateError && strings.TrimSpace(a.Upd.ErrText) != "" {
					ui.Box(c.Key("upd-dialog-error")).FillWidth().Padding(10, 12).Radius(p.RBtn).
						Background(p.Danger.Alpha(0.08)).Border(1, p.Danger.Alpha(0.32)).Children(func() {
						ui.Text(c, a.Upd.ErrText).FontSize(12).LineHeight(1.45).TextColor(p.Danger)
					})
				}

				if notesText != "" {
					notesHeading := "What's New"
					if isZH {
						notesHeading = "更新内容"
					}
					ui.Column(c.Key("upd-dialog-notes-wrap")).FillWidth().Radius(p.RCard).
						Background(p.Shell).Border(1, p.LineSoft).Clip().Children(func() {
						layout.NativeScroll(c, p, "upd-dialog-notes-scroll", &st.notesScroll, layout.NativeScrollOptions{
							Reduced:     a.ReduceMotion(c),
							MaxHeight:   maxNotesH,
							TopInset:    4,
							BottomInset: 4,
						}, func() {
							ui.Column(c).FillWidth().Padding(12, 14).Gap(6).Children(func() {
								ui.Text(c, notesHeading).FontSize(12).FontWeight(600).TextColor(p.Ink)
								ui.Text(c, notesText).FontSize(12.5).LineHeight(1.55).TextColor(p.InkMuted)
							})
						})
					})
				}

				ui.Row(c.Key("upd-dialog-footer")).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					a.buildUpdateDialogButtons(c, p, isZH, closeModal)
				})
			})
		})
		escapeClose = card.OverlayShortcut(0, ui.KeyEscape)
	})
	if backdropClose || escapeClose {
		closeModal()
	}
}

func (a *view) updateProgressMeta(pct int, isZH bool) string {
	paused := a.Upd.Status == state.UpdatePaused
	if a.Upd.Total > 0 {
		dl, tot := float64(a.Upd.Downloaded)/(1024*1024), float64(a.Upd.Total)/(1024*1024)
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
	switch a.Upd.Status {
	case state.UpdateChecking:
		return m.SettingsAboutVersionBase(curVer) + " · " + m.SettingsAboutStatusChecking()
	case state.UpdateUpToDate:
		return m.SettingsAboutVersionBase(curVer) + " · " + m.SettingsAboutStatusUpToDate()
	case state.UpdateAvailable:
		if isZH {
			return fmt.Sprintf("当前版本 v%s，可更新至 v%s。", curVer, a.Upd.Version)
		}
		return fmt.Sprintf("Current v%s, update v%s available.", curVer, a.Upd.Version)
	case state.UpdateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		return m.SettingsAboutStatusDownloading(a.Upd.Version, pct)
	case state.UpdatePaused:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		if isZH {
			return fmt.Sprintf("已暂停下载 v%s（%d%%）", a.Upd.Version, pct)
		}
		return fmt.Sprintf("Download paused v%s (%d%%)", a.Upd.Version, pct)
	case state.UpdateReady:
		return m.SettingsAboutStatusReady(a.Upd.Version)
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

func (a *view) buildUpdateDialogButtons(c *ui.Context, p theme.Palette, isZH bool, closeModal func()) {
	switch a.Upd.Status {
	case state.UpdateAvailable:
		buildUpdateDlgBtn(c, p, "upd-dlg-later", dlgPickText(isZH, "稍后", "Later"), false, false, closeModal)
		buildUpdateDlgBtn(c, p, "upd-dlg-install", dlgPickText(isZH, "下载并安装", "Download & Install"), true, false, a.installPendingUpdate)
	case state.UpdateDownloading:
		buildUpdateDlgBtn(c, p, "upd-dlg-pause", dlgPickText(isZH, "暂停", "Pause"), false, false, a.pausePendingUpdate)
		buildUpdateDlgBtn(c, p, "upd-dlg-cancel", dlgPickText(isZH, "取消", "Cancel"), false, false, a.cancelPendingUpdate)
	case state.UpdatePaused:
		buildUpdateDlgBtn(c, p, "upd-dlg-cancel", dlgPickText(isZH, "取消", "Cancel"), false, false, a.cancelPendingUpdate)
		buildUpdateDlgBtn(c, p, "upd-dlg-resume", dlgPickText(isZH, "继续", "Resume"), true, false, a.resumePendingUpdate)
	case state.UpdateError:
		buildUpdateDlgBtn(c, p, "upd-dlg-close", dlgPickText(isZH, "关闭", "Close"), false, false, closeModal)
		buildUpdateDlgBtn(c, p, "upd-dlg-retry", dlgPickText(isZH, "重试", "Retry"), true, false, func() {
			if a.Upd.Release != nil {
				a.installPendingUpdate()
				return
			}
			a.checkForUpdates(true)
		})
	case state.UpdateReady:
		buildUpdateDlgBtn(c, p, "upd-dlg-later", dlgPickText(isZH, "稍后重启", "Restart Later"), false, false, closeModal)
		buildUpdateDlgBtn(c, p, "upd-dlg-relaunch", dlgPickText(isZH, "立即重启", "Restart Now"), true, false, a.relaunchForUpdate)
	default:
		buildUpdateDlgBtn(c, p, "upd-dlg-close", dlgPickText(isZH, "关闭", "Close"), false, false, closeModal)
		checking := a.Upd.Status == state.UpdateChecking
		lbl := dlgPickText(isZH, "检查更新", "Check for Updates")
		if checking {
			lbl = dlgPickText(isZH, "正在检查…", "Checking…")
		}
		buildUpdateDlgBtn(c, p, "upd-dlg-check", lbl, true, checking, func() { a.checkForUpdates(true) })
	}
}

func buildUpdateDlgBtn(c *ui.Context, p theme.Palette, key, label string, primary, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(32).Padding(0, 14).Radius(p.RBtn).Center().
		Label(label).Disabled(disabled)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
	}
	bg, fg, borderCol := p.Shell, p.Ink, p.Line
	if primary {
		bg, fg, borderCol = p.Accent, p.OnAccent, p.Accent
		if !disabled && btn.Hovered() {
			bg = p.Accent.Alpha(0.88)
		}
	} else if !disabled && btn.Hovered() {
		bg = p.CardHover
	}
	if disabled {
		btn.Opacity(0.55)
	}
	p.Hover(btn.Background(bg).Border(1, borderCol)).Children(func() {
		ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(fg).SingleLine()
	})
	if !disabled && onClick != nil {
		btn.OnClick(onClick)
	}
}
