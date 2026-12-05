// ext_chat_pending_hooks.go 渲染对话输入框上方的待审核项目钩子警示横幅（BuildPendingHooksBanner）
// 以及按当前工作树独立逐条展示命令/事件/SHA-256 指纹并批准信任或拒绝的审查弹窗（BuildPendingHooksDialog）。
package extensions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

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
	Labels Labels
	Icons  Icons

	// OnApprove 按当前工作树 workspaceDir 独立批准指定内容指纹的项目钩子（写入 hook-trust.json）。
	OnApprove func(workspaceDir, fingerprint string) error
	// OnReject 按当前工作树 workspaceDir 独立拒绝指定内容指纹的项目钩子。
	OnReject func(workspaceDir, fingerprint string) error
}

// BuildPendingHooksBanner 在对话输入框上方渲染「该项目有 N 条待审核钩子」警示横幅；无待审核项时零渲染。
func BuildPendingHooksBanner(c *ui.Context, p theme.Palette, st *stateext.PendingHooksState, host PendingHooksHost) {
	if st == nil || st.PendingCount() == 0 {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	detail := "项目配置中的钩子需按当前工作树独立批准后才会执行，未批准前将自动跳过。"
	if st.WorkspaceDir != "" {
		detail = fmt.Sprintf("工作树 %s · 需逐条核对命令与指纹后独立信任，不跨工作树共享。", shortPath(st.WorkspaceDir))
	}

	feedback.Banner(c, p, feedback.BannerSpec{
		Key:    "ext-pending-hooks-banner",
		Tone:   feedback.BannerWarning,
		Icon:   ic.ShieldAlert,
		Title:  fmt.Sprintf("该项目有 %d 条待审核钩子", st.PendingCount()),
		Detail: detail,
		Actions: func() {
			action.Button(c, p, action.ButtonSpec{
				Key:   "ext-pending-hooks-open",
				Label: lbl.PendingHooksBtn,
				Tone:  action.TonePrimary,
				Size:  action.SizeSM,
				OnClick: func() {
					st.OpenDialog()
				},
			})
		},
	})
}

// BuildPendingHooksDialog 渲染逐条审查当前工作树待审核项目钩子的模态弹窗（零 PressedOutside 冲突）。
func BuildPendingHooksDialog(c *ui.Context, p theme.Palette, st *stateext.PendingHooksState, host PendingHooksHost) {
	if st == nil || !st.DialogOpen || st.PendingCount() == 0 {
		return
	}
	st.EnsureInit()
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	selectedFPs := st.SelectedFingerprints()

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "ext-pending-hooks-backdrop",
		DialogKey:   "ext-pending-hooks-dialog",
		Label:       lbl.PendingHooksTitle,
		Width:       stateext.PendingHooksDialogWidth,
		BlockClose:  st.Busy,
		OnClose:     st.CloseDialog,
		Body: func() {
			ui.Column(c.Key("ext-pending-hooks-shell")).FillWidth().Grow(1).MinHeight(0).
				Padding(theme.Space20).Gap(theme.Space12).Children(func() {
				// 标题与工作树独立信任提示
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, ic.ShieldAlert).Size(17, 17).TextColor(p.Warning).Shrink(0)
					ui.Text(c, lbl.PendingHooksTitle).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
					ui.Spacer(c)
					display.Badge(c, p, display.BadgeSpec{
						Text: fmt.Sprintf("待审核 %d 条", st.PendingCount()),
						Tone: display.BadgeWarning,
					})
				})

				ui.Column(c).FillWidth().Shrink(0).Padding(theme.Space8, theme.Space10).Gap(theme.Space2).
					Radius(p.RBtn).Background(p.Input).Border(1, p.LineSoft).Children(func() {
					ui.Text(c, "信任记录按当前工作树独立保存（绝不跨 git worktree 自动共享）。").
						FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
					if st.WorkspaceDir != "" {
						ui.Text(c, "工作树路径："+st.WorkspaceDir).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint)
					}
					if st.ConfigPath != "" {
						ui.Text(c, "配置文件："+st.ConfigPath).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint)
					}
				})

				// 批量勾选控制条
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Text(c, fmt.Sprintf("已勾选 %d / %d 条", len(selectedFPs), st.PendingCount())).
						FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkMuted)
					ui.Spacer(c)
					action.Button(c, p, action.ButtonSpec{
						Key:   "ext-ph-select-all",
						Label: "全选",
						Tone:  action.ToneGhost,
						Size:  action.SizeXS,
						OnClick: func() {
							st.SelectAll()
						},
					})
					action.Button(c, p, action.ButtonSpec{
						Key:   "ext-ph-clear-sel",
						Label: "取消全选",
						Tone:  action.ToneGhost,
						Size:  action.SizeXS,
						OnClick: func() {
							st.ClearSelection()
						},
					})
				})

				// 逐条待审核钩子列表
				layout.NativeScroll(c, p, "ext-pending-hooks-scroll", &st.Scroll, layout.NativeScrollOptions{
					MinHeight:   120,
					MaxHeight:   360,
					Grow:        true,
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					ui.Column(c.Key("ext-pending-hooks-list")).FillWidth().Gap(theme.Space8).Children(func() {
						for _, item := range st.Pending {
							buildPendingHookCard(c, p, st, host, item, lbl, ic)
						}
					})
				})

				if st.Error != "" {
					ui.Text(c, st.Error).FontSize(theme.FontCaption).TextColor(p.Danger)
				}

				// 底部批量操作与关闭按钮
				ui.Row(c.Key("ext-pending-hooks-footer")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					overlay.DialogActionButton(c, p, "ext-ph-close", lbl.Close, overlay.DialogToneSecondary, st.Busy, st.CloseDialog)
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "ext-ph-reject-sel", lbl.PendingRejectSel, overlay.DialogToneDanger, st.Busy || len(selectedFPs) == 0, func() {
						applyPendingBatch(st, host, selectedFPs, false)
					})
					overlay.DialogActionButton(c, p, "ext-ph-approve-sel", lbl.PendingApproveSel, overlay.DialogTonePrimary, st.Busy || len(selectedFPs) == 0, func() {
						applyPendingBatch(st, host, selectedFPs, true)
					})
				})
			})
		},
	})
}

func buildPendingHookCard(
	c *ui.Context,
	p theme.Palette,
	st *stateext.PendingHooksState,
	host PendingHooksHost,
	item hooks.ResolvedHook,
	lbl Labels,
	ic Icons,
) {
	fp := item.Fingerprint
	checked := st.Selected[fp]
	def := item.Definition
	modeText := "Shell"
	if def.EffectiveMode() == hooks.ModeProcess {
		modeText = "进程"
	}

	ui.Column(c.Key("ext-ph-item-"+fp)).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space6).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			checkIcon := ic.Square
			checkCol := p.InkMuted
			if checked {
				checkIcon = ic.CheckSquare
				checkCol = p.Accent
			}
			chkBtn := ui.ButtonBase(c.Key("ext-ph-chk-"+fp)).Size(22, 22).Radius(p.RXS).
				Center().Cursor(ui.CursorPointer).Label("勾选钩子 " + fp)
			chkBtn.OnClick(func() { st.ToggleSelected(fp) })
			chkBtn.Children(func() {
				ui.Icon(c, checkIcon).Size(15, 15).TextColor(checkCol)
			})

			display.Badge(c, p, display.BadgeSpec{Text: string(item.Event), Tone: display.BadgeInfo})
			display.Badge(c, p, display.BadgeSpec{Text: modeText, Tone: display.BadgeNeutral})
			if strings.TrimSpace(item.Matcher) != "" {
				display.Badge(c, p, display.BadgeSpec{Text: "匹配：" + item.Matcher, Tone: display.BadgeNeutral, Outlined: true})
			}
			if def.IsAsync() {
				display.Badge(c, p, display.BadgeSpec{Text: "后台", Tone: display.BadgeWarning})
			}
			ui.Spacer(c)

			action.Button(c, p, action.ButtonSpec{
				Key:      "ext-ph-reject-" + fp,
				Label:    lbl.PendingReject,
				Tone:     action.ToneDangerOutline,
				Size:     action.SizeXS,
				Disabled: st.Busy,
				OnClick: func() {
					applyPendingSingle(st, host, fp, false)
				},
			})
			action.Button(c, p, action.ButtonSpec{
				Key:      "ext-ph-approve-" + fp,
				Label:    lbl.PendingApprove,
				Tone:     action.TonePrimary,
				Size:     action.SizeXS,
				Disabled: st.Busy,
				OnClick: func() {
					applyPendingSingle(st, host, fp, true)
				},
			})
		})

		if name := strings.TrimSpace(def.Name); name != "" {
			ui.Text(c, name).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
		}

		cmdLine := def.Command
		if len(def.Args) > 0 {
			cmdLine = strings.TrimSpace(cmdLine + " " + strings.Join(def.Args, " "))
		}
		ui.Box(c).FillWidth().Padding(theme.Space6, theme.Space8).Radius(p.RSM).
			Background(p.CodeBg).Border(1, p.LineSoft).Children(func() {
			ui.Text(c, cmdLine).Font("monospace").FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.CodeFg)
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, fmt.Sprintf("超时：%ds", int(def.EffectiveTimeout().Seconds()))).
				FontSize(theme.FontLabel).FontFeatures("tnum").TextColor(p.InkFaint)
			ui.Text(c, "SHA-256 指纹："+fp).Font("monospace").FontSize(theme.FontLabel).
				TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
		})
	})
}

func applyPendingSingle(st *stateext.PendingHooksState, host PendingHooksHost, fp string, approve bool) {
	st.Busy = true
	var err error
	if approve {
		if host.OnApprove != nil {
			err = host.OnApprove(st.WorkspaceDir, fp)
		}
	} else {
		if host.OnReject != nil {
			err = host.OnReject(st.WorkspaceDir, fp)
		}
	}
	st.Busy = false
	if err != nil {
		st.Error = err.Error()
		return
	}
	st.Error = ""
	st.RemoveFingerprint(fp)
}

func applyPendingBatch(st *stateext.PendingHooksState, host PendingHooksHost, fps []string, approve bool) {
	st.Busy = true
	defer func() { st.Busy = false }()
	for _, fp := range fps {
		var err error
		if approve {
			if host.OnApprove != nil {
				err = host.OnApprove(st.WorkspaceDir, fp)
			}
		} else {
			if host.OnReject != nil {
				err = host.OnReject(st.WorkspaceDir, fp)
			}
		}
		if err != nil {
			st.Error = err.Error()
			return
		}
		st.RemoveFingerprint(fp)
	}
	st.Error = ""
}
