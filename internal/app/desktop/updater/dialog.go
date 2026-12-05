// dialog.go 实现独立的应用内更新模态对话框：展示新版本号、对应语言更新日志、
// 「下载并安装」、下载进度条、「取消」、失败重试与「立即重启」，供活动栏更新圆钮与全局 Overlay 渲染接入。
package updater

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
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

type hoverStylist interface {
	Hover(el ui.Element) ui.Element
}

type dialogPalette struct {
	card      ui.Color
	shell     ui.Color
	cardHover ui.Color
	ink       ui.Color
	inkMuted  ui.Color
	inkFaint  ui.Color
	accent    ui.Color
	onAccent  ui.Color
	danger    ui.Color
	ok        ui.Color
	line      ui.Color
	lineSoft  ui.Color
	rDialog   float32
	rCard     float32
	rBtn      float32
	rSM       float32
	stylist   hoverStylist
}

func resolveDialogPalette(a *state.App, c *ui.Context, raw any) dialogPalette {
	if raw == nil && a != nil && a.Bus.ResolvedThemePalette != nil && c != nil {
		raw = a.Bus.ResolvedThemePalette(c)
	}
	dp := dialogPalette{
		card:      ui.Hex("#FFFFFF"),
		shell:     ui.Hex("#F5F5F5"),
		cardHover: ui.Hex("#EFEFEF"),
		ink:       ui.Hex("#262626"),
		inkMuted:  ui.Hex("#666666"),
		inkFaint:  ui.Hex("#8E8E93"),
		accent:    ui.Hex("#339CFF"),
		onAccent:  ui.Hex("#FFFFFF"),
		danger:    ui.Hex("#E5484D"),
		ok:        ui.Hex("#30A46C"),
		line:      ui.Hex("#D9D9D9"),
		lineSoft:  ui.Hex("#E6E6E6"),
		rDialog:   14,
		rCard:     12,
		rBtn:      8,
		rSM:       6,
	}
	if raw == nil {
		return dp
	}
	if hs, ok := raw.(hoverStylist); ok {
		dp.stylist = hs
	}
	v := reflect.ValueOf(raw)
	if v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return dp
	}
	readColor := func(name string, dst *ui.Color) {
		f := v.FieldByName(name)
		if f.IsValid() && f.CanInterface() {
			if col, ok := f.Interface().(ui.Color); ok && col.A > 0 {
				*dst = col
			}
		}
	}
	readFloat := func(name string, dst *float32) {
		f := v.FieldByName(name)
		if f.IsValid() && f.Kind() == reflect.Float32 {
			if fv := float32(f.Float()); fv > 0 {
				*dst = fv
			}
		}
	}
	readColor("Card", &dp.card)
	readColor("Shell", &dp.shell)
	readColor("CardHover", &dp.cardHover)
	readColor("Ink", &dp.ink)
	readColor("InkMuted", &dp.inkMuted)
	readColor("InkFaint", &dp.inkFaint)
	readColor("Accent", &dp.accent)
	readColor("OnAccent", &dp.onAccent)
	readColor("Danger", &dp.danger)
	readColor("Ok", &dp.ok)
	readColor("Line", &dp.line)
	readColor("LineSoft", &dp.lineSoft)
	readFloat("RDialog", &dp.rDialog)
	readFloat("RCard", &dp.rCard)
	readFloat("RBtn", &dp.rBtn)
	readFloat("RSM", &dp.rSM)
	return dp
}

func (dp dialogPalette) applyHover(el ui.Element) ui.Element {
	if dp.stylist != nil {
		return dp.stylist.Hover(el)
	}
	return el
}

func (a *view) buildUpdateDialog(c *ui.Context, rawPalette any) {
	if a.App == nil || c == nil {
		return
	}
	st := getDialogState(a.App, false)
	if st == nil || !st.open {
		return
	}

	dp := resolveDialogPalette(a.App, c, rawPalette)
	m := locales.In(c.Locale())
	curVer := a.appVersionString()
	targetVer := strings.TrimSpace(a.Upd.Version)
	if targetVer == "" {
		targetVer = curVer
	}

	closeModal := func() {
		a.closeUpdateDialog()
	}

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

	backdropClose := false
	escapeClose := false
	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("upd-dialog-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.45))
		backdropClose = backdrop.Pressed()

		host := ui.Box(c.Key("upd-dialog-host")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Center().PassThrough()
		var card ui.Element
		host.Children(func() {
			card = ui.Column(c.Key("upd-dialog-card")).Width(dlgW).Radius(dp.rDialog).
				Background(dp.card).Border(1, dp.line).Padding(20).Gap(14).
				Modal().Role(ui.RoleDialog).Label("软件更新")
			card.Children(func() {
				// 标题行 + 版本号标签
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					title := "软件更新"
					if a.Upd.Status == state.UpdateAvailable || a.Upd.Status == state.UpdateDownloading || a.Upd.Status == state.UpdateReady {
						title = fmt.Sprintf("发现新版本 v%s", targetVer)
					}
					ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(dp.ink).Grow(1).MinWidth(0)
					ui.Box(c).Padding(2, 8).Radius(dp.rSM).Background(dp.shell).Border(1, dp.lineSoft).Children(func() {
						ui.Text(c, "v"+targetVer).Font("monospace").FontSize(11.5).TextColor(dp.inkMuted)
					})
				})

				// 状态摘要
				ui.Text(c, a.updateDialogStatusLine(m, curVer)).FontSize(12.5).TextColor(dp.inkMuted)

				// 进度条（下载中）
				if a.Upd.Status == state.UpdateDownloading {
					ratio := a.updateProgressRatio()
					pct := int(math.Round(float64(ratio * 100)))
					ui.Column(c.Key("upd-dialog-progress")).FillWidth().Gap(6).Children(func() {
						ui.Box(c.Key("upd-dialog-progress-track")).FillWidth().Height(6).Draw(func(painter *ui.Painter, r ui.Rect) {
							painter.Fill(r, dp.lineSoft, 3)
							if ratio > 0 {
								painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, dp.accent, 3)
							}
						})
						progressMeta := fmt.Sprintf("正在下载… %d%%", pct)
						if a.Upd.Total > 0 {
							progressMeta = fmt.Sprintf("正在下载… %d%%（%.1f / %.1f MB）", pct, float64(a.Upd.Downloaded)/(1024*1024), float64(a.Upd.Total)/(1024*1024))
						}
						ui.Text(c, progressMeta).FontSize(11.5).FontFeatures("tnum").TextColor(dp.inkFaint)
					})
				}

				// 错误提示
				if a.Upd.Status == state.UpdateError && strings.TrimSpace(a.Upd.ErrText) != "" {
					ui.Box(c.Key("upd-dialog-error")).FillWidth().Padding(10, 12).Radius(dp.rBtn).
						Background(dp.danger.Alpha(0.08)).Border(1, dp.danger.Alpha(0.32)).Children(func() {
						ui.Text(c, a.Upd.ErrText).FontSize(12).LineHeight(1.45).TextColor(dp.danger)
					})
				}

				// 更新日志滚动区
				if notesText != "" {
					ui.Column(c.Key("upd-dialog-notes-wrap")).FillWidth().Radius(dp.rCard).
						Background(dp.shell).Border(1, dp.lineSoft).Clip().Children(func() {
						ui.Scroll(c.Key("upd-dialog-notes-scroll")).FillWidth().MaxHeight(maxNotesH).
							TrackScroll(&st.notesScroll).Children(func() {
							ui.Column(c).FillWidth().Padding(12, 14).Gap(6).Children(func() {
								ui.Text(c, "更新内容").FontSize(12).FontWeight(600).TextColor(dp.ink)
								ui.Text(c, notesText).FontSize(12.5).LineHeight(1.55).TextColor(dp.inkMuted)
							})
						})
					})
				}

				// 底部操作按钮区
				ui.Row(c.Key("upd-dialog-footer")).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					a.buildUpdateDialogButtons(c, dp, closeModal)
				})
			})
		})
		escapeClose = card.OverlayShortcut(0, ui.KeyEscape)
	})
	if backdropClose || escapeClose {
		closeModal()
	}
}

func (a *view) updateDialogStatusLine(m locales.Messages, curVer string) string {
	switch a.Upd.Status {
	case state.UpdateChecking:
		return m.SettingsAboutVersionBase(curVer) + " · " + m.SettingsAboutStatusChecking()
	case state.UpdateUpToDate:
		return m.SettingsAboutVersionBase(curVer) + " · " + m.SettingsAboutStatusUpToDate()
	case state.UpdateAvailable:
		return fmt.Sprintf("当前版本 v%s，可更新至 v%s。", curVer, a.Upd.Version)
	case state.UpdateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		return m.SettingsAboutStatusDownloading(a.Upd.Version, pct)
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

func (a *view) buildUpdateDialogButtons(c *ui.Context, dp dialogPalette, closeModal func()) {
	switch a.Upd.Status {
	case state.UpdateAvailable:
		buildUpdateDlgBtn(c, dp, "upd-dlg-later", "稍后", false, false, closeModal)
		buildUpdateDlgBtn(c, dp, "upd-dlg-install", "下载并安装", true, false, a.installPendingUpdate)
	case state.UpdateDownloading:
		buildUpdateDlgBtn(c, dp, "upd-dlg-cancel", "取消", false, false, func() {
			if a.Upd.Cancel != nil {
				a.Upd.Cancel()
			}
		})
	case state.UpdateError:
		buildUpdateDlgBtn(c, dp, "upd-dlg-close", "关闭", false, false, closeModal)
		buildUpdateDlgBtn(c, dp, "upd-dlg-retry", "重试", true, false, func() {
			if a.Upd.Release != nil {
				a.installPendingUpdate()
				return
			}
			a.checkForUpdates(true)
		})
	case state.UpdateReady:
		buildUpdateDlgBtn(c, dp, "upd-dlg-later", "稍后重启", false, false, closeModal)
		buildUpdateDlgBtn(c, dp, "upd-dlg-relaunch", "立即重启", true, false, a.relaunchForUpdate)
	default:
		buildUpdateDlgBtn(c, dp, "upd-dlg-close", "关闭", false, false, closeModal)
		checking := a.Upd.Status == state.UpdateChecking
		lbl := "检查更新"
		if checking {
			lbl = "正在检查…"
		}
		buildUpdateDlgBtn(c, dp, "upd-dlg-check", lbl, true, checking, func() {
			a.checkForUpdates(true)
		})
	}
}

func buildUpdateDlgBtn(c *ui.Context, dp dialogPalette, key, label string, primary, disabled bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(32).Padding(0, 14).Radius(dp.rBtn).Center().
		Label(label).Disabled(disabled)
	if !disabled {
		btn.Cursor(ui.CursorPointer)
	}
	bg, fg, borderCol := dp.shell, dp.ink, dp.line
	if primary {
		bg, fg, borderCol = dp.accent, dp.onAccent, dp.accent
		if !disabled && btn.Hovered() {
			bg = dp.accent.Alpha(0.88)
		}
	} else if !disabled && btn.Hovered() {
		bg = dp.cardHover
	}
	if disabled {
		btn.Opacity(0.55)
	}
	dp.applyHover(btn.Background(bg).Border(1, borderCol)).Children(func() {
		ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(fg).SingleLine()
	})
	if !disabled && onClick != nil {
		btn.OnClick(onClick)
	}
}
