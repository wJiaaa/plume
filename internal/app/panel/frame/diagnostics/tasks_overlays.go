// tasks_overlays.go 挂载后台任务面板的模态浮层：停止中红 X 强停二次确认弹窗与 ≤2MiB 完整日志抽屉。
package diagnostics

import (
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildTasksOverlays 挂载后台任务面板的强停二次确认弹窗与完整日志预览弹窗。
func BuildTasksOverlays(st *statediag.JobsPanelState, host TasksHost) {
	if st == nil {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	initNow := host.Now
	if initNow.IsZero() {
		if c := ui.Current(); c != nil {
			initNow = c.Now()
		} else {
			initNow = time.Now()
		}
	}
	bridge, _ := acquireTasksBridge(st, initNow)
	watchExternalRevision(host.Revision, bridge.syncFromState)

	ui.Show(bridge.forceKillOpen, func() {
		buildForceKillDialog(st, host, bridge, lbl, ic)
	})
	ui.Show(bridge.fullLogOpen, func() {
		buildFullLogModal(st, host, bridge, lbl, ic)
	})
}

func buildForceKillDialog(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, lbl Labels, ic Icons) {
	confirm := st.ConfirmForceKill
	if confirm == nil {
		return
	}
	jobID := confirm.JobID
	cmd := confirm.Command
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey:  "diag-kill-backdrop",
		DialogKey:    "diag-kill-dialog",
		Icon:         ic.Alert,
		Title:        lbl.KillConfirmTitle,
		Detail:       cmd,
		CancelKey:    "diag-kill-cancel",
		CancelLabel:  lbl.Cancel,
		ConfirmKey:   "diag-kill-confirm",
		ConfirmLabel: lbl.ForceKill,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.CancelForceKill()
			bridge.syncFromState()
		},
		OnConfirm: func() {
			st.CancelForceKill()
			if host.OnStopJob != nil {
				st.BusyJobID = jobID
				st.ActionError = ""
				err := host.OnStopJob(host.currentSessionID(), jobID, true)
				st.BusyJobID = ""
				if err != nil {
					st.ActionError = err.Error()
				}
			}
			bridge.syncFromState()
		},
	})
}

func buildFullLogModal(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, lbl Labels, ic Icons) {
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	closeModal := func() {
		st.CloseFullLog()
		bridge.syncFromState()
	}

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "diag-fulllog-backdrop",
		DialogKey:   "diag-fulllog-dialog",
		Label:       lbl.FullLogTitle,
		Width:       680,
		OnClose:     closeModal,
		Body: func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space16), s.Gap(theme.Space10),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Icon(ic.Terminal).Style(s.Width(15), s.Height(15), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.NoShrink(true))
					ui.Text(lbl.FullLogTitle).Style(
						s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })), s.Grow(1), s.MinWidth(0),
					)
					ui.Show(func() bool {
						_ = bridge.rev.Get()
						return st.FullLogPath != "" || st.FullLogText != ""
					}, func() {
						action.Button(action.ButtonSpec{
							Key:   "diag-fulllog-open-editor",
							Label: "用编辑器打开",
							Icon:  ic.OpenSystem,
							Tone:  action.ToneOutline,
							Size:  action.SizeSM,
							OnClick: func() {
								openFullLogInEditor(st, host)
								bridge.syncFromState()
							},
						})
					})
					ui.Show(func() bool {
						_ = bridge.rev.Get()
						return st.FullLogText != ""
					}, func() {
						action.Button(action.ButtonSpec{
							Key:   "diag-fulllog-copy",
							Label: lbl.Copy,
							Icon:  ic.Copy,
							Tone:  action.ToneOutline,
							Size:  action.SizeSM,
							OnClick: func() {
								copyText(host.OnCopyText, st.FullLogText)
							},
						})
					})
					action.IconButton(action.IconSpec{
						Key:      "diag-fulllog-close",
						Icon:     ic.ForceKill,
						Label:    lbl.CloseDetail,
						Size:     theme.HeightSM,
						IconSize: 13,
						OnClick:  closeModal,
					})
				})

				ui.Show(func() bool {
					_ = bridge.rev.Get()
					return st.FullLogCommand != ""
				}, func() {
					ui.Text(func() string {
						_ = bridge.rev.Get()
						return "$ " + st.FullLogCommand
					}).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint))
				})

				ui.Show(func() bool {
					_ = bridge.rev.Get()
					return st.FullLogTruncated
				}, func() {
					feedback.Banner(feedback.BannerSpec{
						Key:    "diag-fulllog-trunc-banner",
						Tone:   feedback.BannerWarning,
						Icon:   ic.Alert,
						Detail: lbl.FullLogTruncated,
					})
				})

				ui.Show(func() bool {
					_ = bridge.rev.Get()
					return st.FullLogError != ""
				}, func() {
					ui.Dynamic(func() {
						_ = bridge.rev.Get()
						if st.FullLogError != "" {
							feedback.Banner(feedback.BannerSpec{
								Key:    "diag-fulllog-err-banner",
								Tone:   feedback.BannerDanger,
								Icon:   ic.Alert,
								Detail: st.FullLogError,
							})
						}
					})
				})

				box := ui.Box().Key("diag-fulllog-box").Style(
					s.Width(s.Fill), s.Grow(1), s.MinHeight(240), s.MaxHeight(460),
					s.BorderWidth(1), s.Padding(theme.Space10), s.Overflow(s.Clip),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RBtn), s.Background(cur.CodeBg), s.BorderColor(cur.LineSoft))
					}),
				)
				box.Children(func() {
					layout.NativeScroll("diag-fulllog-scroll", st.FullLogScrollState(), layout.NativeScrollOptions{
						AlwaysShowBar: true,
						ReducedFn:     func() bool { return host.Reduced || reducedFn() },
						TopInset:      2,
						BottomInset:   2,
					}, func() {
						logState := ui.NewMemo(func() int {
							_ = bridge.rev.Get()
							switch {
							case st.FullLogLoading:
								return 1
							case st.FullLogText != "":
								return 2
							default:
								return 0
							}
						})
						ui.DynamicOn(logState.Get, func(kind int) {
							switch kind {
							case 1:
								ui.Text(lbl.Loading).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
							case 2:
								ui.Text(func() string {
									_ = bridge.rev.Get()
									return st.FullLogText
								}).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.CodeFg })))
							default:
								ui.Text(lbl.NoOutput).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
							}
						})
					}).Style(s.Width(s.Fill), s.Height(s.Fill))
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
