// tasks_overlays.go 挂载后台任务面板的模态浮层：停止中红 X 强停二次确认弹窗与 ≤2MiB 完整日志抽屉。
package diagnostics

import (
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildTasksOverlays 挂载后台任务面板的强停二次确认弹窗与完整日志预览弹窗。
func BuildTasksOverlays(c *ui.Context, p theme.Palette, st *statediag.JobsPanelState, host TasksHost) {
	if st == nil {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	if st.ConfirmForceKill != nil {
		buildForceKillDialog(c, p, st, host, lbl, ic)
	}
	if st.FullLogDrawerOpen {
		buildFullLogModal(c, p, st, host, lbl, ic)
	}
}

func buildForceKillDialog(c *ui.Context, p theme.Palette, st *statediag.JobsPanelState, host TasksHost, lbl Labels, ic Icons) {
	confirm := st.ConfirmForceKill
	if confirm == nil {
		return
	}
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "diag-kill-backdrop",
		DialogKey:    "diag-kill-dialog",
		Icon:         ic.Alert,
		IconColor:    p.Danger,
		Title:        lbl.KillConfirmTitle,
		Detail:       confirm.Command,
		CancelKey:    "diag-kill-cancel",
		CancelLabel:  lbl.Cancel,
		ConfirmKey:   "diag-kill-confirm",
		ConfirmLabel: lbl.ForceKill,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.CancelForceKill()
		},
		OnConfirm: func() {
			jobID := confirm.JobID
			st.CancelForceKill()
			if host.OnStopJob == nil {
				return
			}
			st.BusyJobID = jobID
			st.ActionError = ""
			err := host.OnStopJob(host.SessionID, jobID, true)
			st.BusyJobID = ""
			if err != nil {
				st.ActionError = err.Error()
			}
		},
	})
}

func buildFullLogModal(c *ui.Context, p theme.Palette, st *statediag.JobsPanelState, host TasksHost, lbl Labels, ic Icons) {
	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "diag-fulllog-backdrop",
		DialogKey:   "diag-fulllog-dialog",
		Label:       lbl.FullLogTitle,
		Width:       680,
		OnClose:     st.CloseFullLog,
		Body: func() {
			ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(theme.Space16).Gap(theme.Space10).Children(func() {
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, ic.Terminal).Size(15, 15).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, lbl.FullLogTitle).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).
						TextColor(p.Ink).Grow(1).MinWidth(0)
					if st.FullLogPath != "" || st.FullLogText != "" {
						action.Button(c, p, action.ButtonSpec{
							Key:   "diag-fulllog-open-editor",
							Label: "用编辑器打开",
							Icon:  ic.OpenSystem,
							Tone:  action.ToneOutline,
							Size:  action.SizeSM,
							OnClick: func() {
								openFullLogInEditor(st, host)
							},
						})
					}
					if st.FullLogText != "" {
						action.Button(c, p, action.ButtonSpec{
							Key:   "diag-fulllog-copy",
							Label: lbl.Copy,
							Icon:  ic.Copy,
							Tone:  action.ToneOutline,
							Size:  action.SizeSM,
							OnClick: func() {
								copyText(c, host.OnCopyText, st.FullLogText)
							},
						})
					}
					action.IconButton(c, p, action.IconSpec{
						Key:      "diag-fulllog-close",
						Icon:     ic.ForceKill,
						Label:    lbl.CloseDetail,
						Size:     theme.HeightSM,
						IconSize: 13,
						Radius:   p.RSM,
						OnClick:  st.CloseFullLog,
					})
				})

				if st.FullLogCommand != "" {
					ui.Text(c, "$ "+st.FullLogCommand).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint)
				}
				if st.FullLogTruncated {
					feedback.Banner(c, p, feedback.BannerSpec{
						Key:    "diag-fulllog-trunc-banner",
						Tone:   feedback.BannerWarning,
						Icon:   ic.Alert,
						Detail: lbl.FullLogTruncated,
					})
				}
				if st.FullLogError != "" {
					feedback.Banner(c, p, feedback.BannerSpec{
						Key:    "diag-fulllog-err-banner",
						Tone:   feedback.BannerDanger,
						Icon:   ic.Alert,
						Detail: st.FullLogError,
					})
				}

				box := ui.Box(c.Key("diag-fulllog-box")).FillWidth().Grow(1).MinHeight(240).MaxHeight(460).
					Radius(p.RBtn).Background(p.CodeBg).Border(1, p.LineSoft).Padding(theme.Space10).Clip()
				box.Children(func() {
					layout.NativeScroll(c, p, "diag-fulllog-scroll", &st.FullLogScroll, layout.NativeScrollOptions{
						AlwaysShowBar: true,
						Reduced:       host.Reduced || p.Reduced,
						TopInset:      2,
						BottomInset:   2,
					}, func() {
						switch {
						case st.FullLogLoading:
							ui.Text(c, lbl.Loading).FontSize(theme.FontCaption).TextColor(p.InkFaint)
						case st.FullLogText != "":
							ui.Text(c, st.FullLogText).Font("monospace").FontSize(theme.FontLabel).LineHeight(1.45).TextColor(p.CodeFg)
						default:
							ui.Text(c, lbl.NoOutput).FontSize(theme.FontCaption).TextColor(p.InkFaint)
						}
					}).Fill()
				})
			})
		},
	})
}

func openFullLogInEditor(st *statediag.JobsPanelState, host TasksHost) {
	if st == nil {
		return
	}
	target := strings.TrimSpace(st.FullLogPath)
	if target != "" {
		if info, err := os.Stat(target); err != nil || info.IsDir() {
			target = ""
		}
	}
	if target == "" {
		if st.FullLogText == "" {
			return
		}
		tmp, err := os.CreateTemp("", "plume-job-log-*.log")
		if err != nil {
			st.FullLogError = err.Error()
			return
		}
		tmpPath := tmp.Name()
		if _, werr := tmp.WriteString(st.FullLogText); werr != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			st.FullLogError = werr.Error()
			return
		}
		if cerr := tmp.Close(); cerr != nil {
			st.FullLogError = cerr.Error()
			return
		}
		st.FullLogPath = tmpPath
		target = tmpPath
	}
	openFn := host.OnOpenFile
	if openFn == nil {
		openFn = mygo.Shell.OpenPath
	}
	if err := openFn(target); err != nil {
		st.FullLogError = err.Error()
		return
	}
	st.FullLogError = ""
}
