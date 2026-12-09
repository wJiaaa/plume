// ext_chat_pending_hooks.go 渲染对话输入框上方的待审核项目钩子警示横幅（BuildPendingHooksBanner）
// 以及按当前工作树独立逐条展示命令/事件/SHA-256 指纹并批准信任或拒绝的审查弹窗（BuildPendingHooksDialog）。
package extensions

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// PendingHooksHost 向待审核项目钩子横幅与逐条审查弹窗注入工作树独立批准/拒绝回调（零 *state.App 耦合）。
type PendingHooksHost struct {
	Revision  *ui.Signal[uint64]
	Labels    Labels
	Icons     Icons
	OnApprove func(workspaceDir, fingerprint string) error
	OnReject  func(workspaceDir, fingerprint string) error
}

type pendingHooksSignals struct {
	st    *stateext.PendingHooksState
	open  *ui.Signal[bool]
	count *ui.Signal[int]
	busy  *ui.Signal[bool]
	rev   *ui.Signal[uint64]
}

var pendingHooksBridge stateBridge[*stateext.PendingHooksState, *pendingHooksSignals]

func acquirePendingHooksSignals(st *stateext.PendingHooksState) *pendingHooksSignals {
	return pendingHooksBridge.acquire(st, func() *pendingHooksSignals {
		st.EnsureInit()
		return &pendingHooksSignals{
			st: st, open: ui.NewSignal(st.DialogOpen), count: ui.NewSignal(st.PendingCount()),
			busy: ui.NewSignal(st.Busy), rev: ui.NewSignal[uint64](0),
		}
	})
}

func (p *pendingHooksSignals) sync() {
	if p == nil || p.st == nil {
		return
	}
	p.open.Set(p.st.DialogOpen)
	p.count.Set(p.st.PendingCount())
	p.busy.Set(p.st.Busy)
	p.rev.Update(func(v uint64) uint64 { return v + 1 })
}

// SyncPendingHooksState 在外部宿主同步待审核项目钩子列表后推送更新至横幅与审查弹窗。
func SyncPendingHooksState(st *stateext.PendingHooksState) {
	if st != nil {
		pendingHooksBridge.forEach(st, func(sig *pendingHooksSignals) { sig.sync() })
	}
}

// BuildPendingHooksBanner 在对话输入框上方渲染「该项目有 N 条待审核钩子」警示横幅；无待审核项时零渲染。
func BuildPendingHooksBanner(st *stateext.PendingHooksState, host PendingHooksHost) {
	if st == nil {
		return
	}
	sig := acquirePendingHooksSignals(st)
	extmarket.WatchExternalRevision(host.Revision, sig.sync)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	type bannerKey struct {
		cnt int
		dir string
	}
	ui.Show(func() bool { return sig.count.Get() > 0 }, func() {
		ui.DynamicOn(func() bannerKey {
			_ = sig.rev.Get()
			return bannerKey{cnt: sig.count.Get(), dir: st.WorkspaceDir}
		}, func(bk bannerKey) {
			if bk.cnt <= 0 {
				return
			}
			detail := "项目配置中的钩子需按当前工作树独立批准后才会执行，未批准前将自动跳过。"
			if bk.dir != "" {
				detail = fmt.Sprintf("工作树 %s · 需逐条核对命令与指纹后独立信任，不跨工作树共享。", shortPath(bk.dir))
			}
			feedback.Banner(feedback.BannerSpec{
				Key:    "ext-pending-hooks-banner",
				Tone:   feedback.BannerWarning,
				Icon:   ic.ShieldAlert,
				Title:  fmt.Sprintf("该项目有 %d 条待审核钩子", bk.cnt),
				Detail: detail,
				Actions: func() {
					action.Button(action.ButtonSpec{
						Key: "ext-pending-hooks-open", Label: lbl.PendingHooksBtn, Tone: action.TonePrimary, Size: action.SizeSM,
						OnClick: func() { st.OpenDialog(); sig.sync() },
					})
				},
			})
		})
	})
}

// BuildPendingHooksDialog 渲染逐条审查当前工作树待审核项目钩子的模态弹窗（零 PressedOutside 冲突）。
func BuildPendingHooksDialog(st *stateext.PendingHooksState, host PendingHooksHost) {
	if st == nil {
		return
	}
	st.EnsureInit()
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	reducedFn := theme.ReducedOf(r)
	sig := acquirePendingHooksSignals(st)
	extmarket.WatchExternalRevision(host.Revision, sig.sync)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	ui.Show(func() bool { return sig.open.Get() && sig.count.Get() > 0 }, func() {
		fpsMemo := ui.NewMemoFunc(func() []string {
			_ = sig.rev.Get()
			out := make([]string, len(st.Pending))
			for i, item := range st.Pending {
				out[i] = item.Fingerprint
			}
			return out
		}, slices.Equal)
		busyFn := func() bool { _ = sig.rev.Get(); return st.Busy }
		noSelFn := func() bool { _ = sig.rev.Get(); return st.Busy || len(st.SelectedFingerprints()) == 0 }

		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey:    "ext-pending-hooks-backdrop",
			DialogKey:      "ext-pending-hooks-dialog",
			Label:          lbl.PendingHooksTitle,
			Width:          stateext.PendingHooksDialogWidth,
			BlockCloseFunc: sig.busy.Peek,
			ReducedFn:      reducedFn,
			OnClose:        func() { st.CloseDialog(); sig.sync() },
			Body: func() {
				ui.Column().Key("ext-pending-hooks-shell").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Icon(ic.ShieldAlert).Style(s.Width(17), s.Height(17), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })), s.NoShrink(true))
						ui.Text(lbl.PendingHooksTitle).Style(s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(ink))
						ui.Spacer()
						ui.DynamicOn(func() int { _ = sig.rev.Get(); return st.PendingCount() }, func(cnt int) {
							display.Badge(display.BadgeSpec{Text: fmt.Sprintf("待审核 %d 条", cnt), Tone: display.BadgeWarning})
						})
					})

					ui.Column().Style(
						s.Width(s.Fill), s.NoShrink(true), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space2), s.BorderWidth(1),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.LineSoft))
						}),
					).Children(func() {
						ui.Text("信任记录按当前工作树独立保存（绝不跨 git worktree 自动共享）。").
							Style(s.FontSize(theme.FontCaption), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(inkMuted))
						ui.Show(func() bool { _ = sig.rev.Get(); return st.WorkspaceDir != "" }, func() {
							ui.Text(func() string { _ = sig.rev.Get(); return "工作树路径：" + st.WorkspaceDir }).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint))
						})
						ui.Show(func() bool { _ = sig.rev.Get(); return st.ConfigPath != "" }, func() {
							ui.Text(func() string { _ = sig.rev.Get(); return "配置文件：" + st.ConfigPath }).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint))
						})
					})

					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Text(func() string {
							_ = sig.rev.Get()
							return fmt.Sprintf("已勾选 %d / %d 条", len(st.SelectedFingerprints()), st.PendingCount())
						}).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(inkMuted))
						ui.Spacer()
						action.Button(action.ButtonSpec{
							Key: "ext-ph-select-all", Label: "全选", Tone: action.ToneGhost, Size: action.SizeXS,
							OnClick: func() { st.SelectAll(); sig.sync() },
						})
						action.Button(action.ButtonSpec{
							Key: "ext-ph-clear-sel", Label: "取消全选", Tone: action.ToneGhost, Size: action.SizeXS,
							OnClick: func() { st.ClearSelection(); sig.sync() },
						})
					})

					layout.NativeScroll("ext-pending-hooks-scroll", st.ScrollState(), layout.NativeScrollOptions{
						MinHeight: 120, MaxHeight: 360, Grow: true, TopInset: 4, BottomInset: 4, ReducedFn: reducedFn,
					}, func() {
						ui.Column().Key("ext-pending-hooks-list").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
							ui.For(fpsMemo, func(fp string) string { return fp }, func(fp string) {
								for _, item := range st.Pending {
									if item.Fingerprint == fp {
										buildPendingHookCard(r, st, sig, host, item, lbl, ic)
										break
									}
								}
							})
						})
					})

					ui.Show(func() bool { _ = sig.rev.Get(); return st.Error != "" }, func() {
						ui.Text(func() string { _ = sig.rev.Get(); return st.Error }).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })))
					})

					ui.Row().Key("ext-pending-hooks-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						action.Button(action.ButtonSpec{
							Key: "ext-ph-close", Label: lbl.Close, Tone: action.ToneSecondary, Size: action.SizeXL,
							DisabledFunc: busyFn, OnClick: func() { st.CloseDialog(); sig.sync() },
						})
						ui.Spacer()
						action.Button(action.ButtonSpec{
							Key: "ext-ph-reject-sel", Label: lbl.PendingRejectSel, Tone: action.ToneDanger, Size: action.SizeXL,
							DisabledFunc: noSelFn, OnClick: func() { applyPendingBatch(st, sig, host, st.SelectedFingerprints(), false) },
						})
						action.Button(action.ButtonSpec{
							Key: "ext-ph-approve-sel", Label: lbl.PendingApproveSel, Tone: action.TonePrimary, Size: action.SizeXL,
							DisabledFunc: noSelFn, OnClick: func() { applyPendingBatch(st, sig, host, st.SelectedFingerprints(), true) },
						})
					})
				})
			},
		})
	})
}

func buildPendingHookCard(
	r ui.Reader[theme.Palette], st *stateext.PendingHooksState, sig *pendingHooksSignals,
	host PendingHooksHost, item hooks.ResolvedHook, lbl Labels, ic Icons,
) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	fp := item.Fingerprint
	def := item.Definition
	modeText := "Shell"
	if def.EffectiveMode() == hooks.ModeProcess {
		modeText = "进程"
	}
	checkedFn := func() bool { _ = sig.rev.Get(); return st.Selected[fp] }
	busyFn := func() bool { _ = sig.rev.Get(); return st.Busy }

	ui.Column().Key("ext-ph-item-"+fp).Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space6), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			chkBtn := ui.ButtonBase().Key("ext-ph-chk-"+fp).Style(
				s.Width(22), s.Height(22), s.Radius(func() float32 { return r.Get().RXS }),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			).Label("勾选钩子 " + fp)
			chkBtn.OnClick(func() { st.ToggleSelected(fp); sig.sync() })
			chkBtn.Children(func() {
				ui.DynamicOn(checkedFn, func(checked bool) {
					if checked {
						ui.Icon(ic.CheckSquare).Style(s.Width(15), s.Height(15), s.TextColor(accent))
						return
					}
					ui.Icon(ic.Square).Style(s.Width(15), s.Height(15), s.TextColor(inkMuted))
				})
			})

			display.Badge(display.BadgeSpec{Text: string(item.Event), Tone: display.BadgeInfo})
			display.Badge(display.BadgeSpec{Text: modeText, Tone: display.BadgeNeutral})
			if strings.TrimSpace(item.Matcher) != "" {
				display.Badge(display.BadgeSpec{Text: "匹配：" + item.Matcher, Tone: display.BadgeNeutral, Outlined: true})
			}
			if def.IsAsync() {
				display.Badge(display.BadgeSpec{Text: "后台", Tone: display.BadgeWarning})
			}
			ui.Spacer()

			action.Button(action.ButtonSpec{
				Key: "ext-ph-reject-" + fp, Label: lbl.PendingReject, Tone: action.ToneDangerOutline, Size: action.SizeXS, DisabledFunc: busyFn,
				OnClick: func() { applyPendingSingle(st, sig, host, fp, false) },
			})
			action.Button(action.ButtonSpec{
				Key: "ext-ph-approve-" + fp, Label: lbl.PendingApprove, Tone: action.TonePrimary, Size: action.SizeXS, DisabledFunc: busyFn,
				OnClick: func() { applyPendingSingle(st, sig, host, fp, true) },
			})
		})

		if name := strings.TrimSpace(def.Name); name != "" {
			ui.Text(name).Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(ink))
		}

		cmdLine := def.Command
		if len(def.Args) > 0 {
			cmdLine = strings.TrimSpace(cmdLine + " " + strings.Join(def.Args, " "))
		}
		ui.Box().Style(
			s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RSM), s.Background(cur.CodeBg), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			ui.Text(cmdLine).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.CodeFg })))
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Textf("超时：%ds", int(def.EffectiveTimeout().Seconds())).Style(s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(inkFaint))
			ui.Text("SHA-256 指纹："+fp).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(inkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		})
	})
}

func applyPendingSingle(st *stateext.PendingHooksState, sig *pendingHooksSignals, host PendingHooksHost, fp string, approve bool) {
	st.Busy = true
	var err error
	if approve {
		if host.OnApprove != nil {
			err = host.OnApprove(st.WorkspaceDir, fp)
		}
	} else if host.OnReject != nil {
		err = host.OnReject(st.WorkspaceDir, fp)
	}
	st.Busy = false
	if err != nil {
		st.Error = err.Error()
		sig.sync()
		return
	}
	st.Error = ""
	st.RemoveFingerprint(fp)
	sig.sync()
}

func applyPendingBatch(st *stateext.PendingHooksState, sig *pendingHooksSignals, host PendingHooksHost, fps []string, approve bool) {
	st.Busy = true
	defer func() {
		st.Busy = false
		sig.sync()
	}()
	for _, fp := range fps {
		var err error
		if approve {
			if host.OnApprove != nil {
				err = host.OnApprove(st.WorkspaceDir, fp)
			}
		} else if host.OnReject != nil {
			err = host.OnReject(st.WorkspaceDir, fp)
		}
		if err != nil {
			st.Error = err.Error()
			return
		}
		st.RemoveFingerprint(fp)
	}
	st.Error = ""
}

func applyHubErr(st *stateext.HubState, err error) bool {
	if err != nil {
		st.ActionError = err.Error()
		return false
	}
	st.ActionError = ""
	return true
}

func buildMagpieSummaryCard(mag stateext.MagpieSummary, lbl Labels, ic Icons) {
	lc := extmarket.NewLiveColors()
	ui.Column().Key("ext-magpie-card").Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space8), s.BorderWidth(1),
		theme.StyleOf(lc.R, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card.Alpha(theme.Lerp(0.55, 0.45, cur.DarkMix))), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Icon(ic.Globe).Style(s.Width(15), s.Height(15), s.TextColor(lc.Accent), s.NoShrink(true))
			ui.Text(lbl.MagpieTitle).Style(s.FontSize(theme.FontBody), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(lc.Ink))
			display.Badge(display.BadgeSpec{Text: "只读接管", Tone: display.BadgeInfo, Dot: true})
			ui.Spacer()
			if mag.RootDir != "" {
				ui.Text(shortPath(mag.RootDir)).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(lc.InkFaint), s.SingleLine(true))
			}
		})
		instStatus := "未配置全局指令"
		if mag.GlobalInstructionPresent {
			instStatus = "全局指令已加载"
			if mag.GlobalInstructionTrunc {
				instStatus += "（已按 100KiB 截断）"
			}
		}
		syncStatus := firstNonEmpty(mag.MCPSyncStatus, fmt.Sprintf("已同步 %d 台连接器", mag.MCPServerCount))
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
			display.Badge(display.BadgeSpec{Text: fmt.Sprintf("技能 %d 项", mag.SkillCount), Tone: display.BadgeNeutral})
			display.Badge(display.BadgeSpec{Text: instStatus, Tone: display.BadgeNeutral})
			display.Badge(display.BadgeSpec{Text: syncStatus, Tone: display.BadgeSuccess})
		})
	})
}
