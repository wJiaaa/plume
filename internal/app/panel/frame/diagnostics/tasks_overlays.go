// tasks_overlays.go 挂载后台任务面板的模态浮层：停止中红 X 强停二次确认弹窗与 ≤2MiB 完整日志抽屉。
package diagnostics

import (
	"os"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/infra/locales"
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
	ic := host.Icons.Resolve()
	initNow := host.Now
	if initNow.IsZero() {
		initNow = ui.Current().Now()
	}
	bridge, _ := acquireTasksBridge(st, initNow)
	bridge.syncSession(host.currentSessionID())
	bridge.watchExternalRevision(host.Revision)

	ui.Show(bridge.forceKillOpen, func() {
		buildForceKillDialog(st, host, bridge, ic)
	})
	ui.Show(bridge.fullLogOpen, func() {
		buildFullLogModal(st, host, bridge, ic)
	})
}

func buildForceKillDialog(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, ic Icons) {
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
		Title:        locales.DiagKillConfirmTitle,
		Detail:       func() string { return cmd },
		CancelKey:    "diag-kill-cancel",
		CancelLabel:  locales.DiagCancel,
		ConfirmKey:   "diag-kill-confirm",
		ConfirmLabel: locales.DiagForceKill,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.CancelForceKill()
			bridge.syncFromState()
		},
		OnConfirm: func() {
			st.CancelForceKill()
			if host.OnStopJob != nil {
				stopJobAsync(st, host, bridge, jobID, true)
				return
			}
			bridge.syncFromState()
		},
	})
}

func buildFullLogModal(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, ic Icons) {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	closeModal := func() {
		bridge.cleanupTempLogFiles()
		st.CloseFullLog()
		bridge.syncFromState()
	}

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "diag-fulllog-backdrop",
		DialogKey:   "diag-fulllog-dialog",
		Label:       locales.DiagFullLogTitle,
		Width:       680,
		OnClose:     closeModal,
		Body: func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space16), s.Gap(theme.Space10),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Icon(ic.Terminal).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
					ui.Text(locales.DiagFullLogTitle).Style(
						s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold),
						s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
					)
					ui.Show(func() bool {
						_ = bridge.rev.Get()
						return st.FullLogPath != "" || st.FullLogText != ""
					}, func() {
						action.Button(action.ButtonSpec{
							Key:   "diag-fulllog-open-editor",
							Label: locales.DiagOpenInEditor,
							Icon:  ic.OpenSystem,
							Tone:  action.ToneOutline,
							Size:  action.SizeSM,
							OnClick: func() {
								openFullLogInEditor(st, host, bridge)
							},
						})
					})
					ui.Show(func() bool {
						_ = bridge.rev.Get()
						return st.FullLogText != ""
					}, func() {
						action.Button(action.ButtonSpec{
							Key:   "diag-fulllog-copy",
							Label: locales.DiagCopy,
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
						Label:    locales.DiagCloseDetail,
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
						Detail: locales.DiagFullLogTruncated,
					})
				})

				ui.Show(func() bool {
					_ = bridge.rev.Get()
					return st.FullLogError != ""
				}, func() {
					feedback.Banner(feedback.BannerSpec{
						Key:  "diag-fulllog-err-banner",
						Tone: feedback.BannerDanger,
						Icon: ic.Alert,
						Detail: func() string {
							_ = bridge.rev.Get()
							return st.FullLogError
						},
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
						TopInset:      2,
						BottomInset:   func() float32 { return 2 },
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
								ui.Text(locales.DiagLoading).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
							case 2:
								ui.Text(func() string {
									_ = bridge.rev.Get()
									return st.FullLogText
								}).Selectable().Style(
									s.Font("monospace"),
									s.FontSize(theme.FontLabel),
									s.LineHeight(1.45),
									s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.CodeFg })),
								)
							default:
								ui.Text(locales.DiagNoOutput).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
							}
						})
					}).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			})
		},
	})
}

func prepareFullLogTargetFile(existingPath, fullText string) (target string, isTemp bool, err error) {
	if existingPath != "" {
		if info, statErr := os.Stat(existingPath); statErr == nil && !info.IsDir() {
			return existingPath, false, nil
		}
	}
	if fullText == "" {
		return "", false, nil
	}
	tmp, err := os.CreateTemp("", "plume-job-log-*.log")
	if err != nil {
		return "", false, err
	}
	tmpPath := tmp.Name()
	if _, werr := tmp.WriteString(fullText); werr != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", false, werr
	}
	if cerr := tmp.Close(); cerr != nil {
		_ = os.Remove(tmpPath)
		return "", false, cerr
	}
	return tmpPath, true, nil
}

func openFullLogInEditor(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge) {
	if st == nil {
		return
	}
	existingPath := strings.TrimSpace(st.FullLogPath)
	fullText := st.FullLogText
	jobID := st.FullLogJobID
	openFn := host.OnOpenFile
	if openFn == nil {
		openFn = mygo.Shell.OpenPath
	}

	applyPrepared := func(target string, isTemp bool, err error) {
		if err != nil {
			if st.FullLogDrawerOpen && st.FullLogJobID == jobID {
				st.FullLogError = err.Error()
				bridge.syncFromState()
			}
			return
		}
		if target == "" {
			return
		}
		if isTemp {
			if !st.FullLogDrawerOpen || st.FullLogJobID != jobID {
				_ = os.Remove(target) // 抽屉已关闭或切换任务，立即回收过期临时日志
				return
			}
			bridge.trackTempLog(target)
			st.FullLogPath = target
		}
		if openErr := openFn(target); openErr != nil {
			st.FullLogError = openErr.Error()
		} else {
			st.FullLogError = ""
		}
		bridge.syncFromState()
	}

	dispatch := host.Dispatch
	if dispatch == nil {
		target, isTemp, err := prepareFullLogTargetFile(existingPath, fullText)
		applyPrepared(target, isTemp, err)
		return
	}
	var sessGen uint64
	if bridge != nil {
		sessGen = bridge.sessionGen
	}
	go func() {
		target, isTemp, err := prepareFullLogTargetFile(existingPath, fullText)
		dispatch(func() {
			if bridge != nil && (bridge.disposed || bridge.sessionGen != sessGen) {
				if isTemp && target != "" {
					_ = os.Remove(target) // 会话已切走或面板已销毁，立即回收临时日志
				}
				return
			}
			applyPrepared(target, isTemp, err)
		})
	}()
}
