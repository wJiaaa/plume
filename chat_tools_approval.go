// 排队式工具审批横幅、三档权限选择器触发/菜单与完全访问确认弹窗。
package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/agent"
)

func approvalKindLabel(toolName string) string {
	switch toolName {
	case "bash":
		return "执行命令"
	case "write":
		return "写入文件"
	case "edit":
		return "修改文件"
	case "read", "ls", "glob", "grep":
		return "读取文件"
	default:
		return ""
	}
}

// buildApprovalBanner 对齐旧 Plume ApprovalFrame.tsx + ApprovalOverlay.tsx：
// 92% 毛玻璃 + 浅色顶边 1px 内高光 + 整条可折叠标题栏 + 失效倒计时 + 类型标签与 +N + 「拒绝推左 / 克制黑底允许一次推右」。
func (a *app) buildApprovalBanner(c *ui.Context, p palette) {
	if len(a.approvals) == 0 {
		return
	}
	var current []*pendingApproval
	var other *pendingApproval
	for _, pa := range a.approvals {
		if pa.req.SessionID == "" || pa.req.SessionID == a.currentID {
			current = append(current, pa)
		} else if other == nil {
			other = pa
		}
	}

	if len(current) == 0 && other != nil {
		sid := other.req.SessionID
		title := a.sessionTitleByID(sid)
		p.motion(
			ui.Row(c.Key("approval-other-banner")).FillWidth().Padding(8, 12).Gap(8).Radius(p.rCard).
				Background(p.float).Border(1, p.line).AlignItems(ui.Center),
			plumeCollapseTransition(),
		).Children(func() {
			ui.Icon(c, iconTriangleAlert).Size(15, 15).TextColor(p.accent).Shrink(0)
			ui.Text(c, fmt.Sprintf("来自「%s」的请求：%s", title, other.req.Title)).
				FontSize(13).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			a.gitSmallPillButton(c, "approval-jump", "前往审批", p, false, func() {
				a.openSession(sid)
			})
		})
		return
	}
	if len(current) == 0 {
		return
	}

	pa := current[0]
	req := pa.req
	extraCount := len(current) - 1
	collapsed := a.collapsedApprovalID == req.ID
	kindLabel := approvalKindLabel(req.ToolName)

	var expiryText string
	if !pa.expiresAt.IsZero() {
		rem := pa.expiresAt.Sub(c.Now())
		if rem > 0 {
			secs := int(rem.Seconds())
			expiryText = fmt.Sprintf("%d:%02d 后失效", secs/60, secs%60)
			c.After(time.Second - rem%time.Second)
		}
	}

	card := ui.Column(c.Key("approval-card-"+req.ID)).FillWidth().Radius(p.rCard).
		Border(1, p.line).Clip().
		Role(ui.RoleDialog).Label("操作审批：" + req.Title)
	p.motion(card, plumeCollapseTransition())
	d := p.darkMix
	card.Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, lerpFloat32(0.14, 0.50, d))).
		Shadow(0, 1, 6, -2, ui.RGBA(0, 0, 0, lerpFloat32(0.08, 0.38, d)))
	reduced := a.reduceMotion(c)
	glassTint := p.float.Alpha(0.92)
	card.Draw(func(painter *ui.Painter, r ui.Rect) {
		drawFrostedSurface(painter, r, 12, glassTint, p.float.Alpha(0.96), p.rCard)
		if topGlow := 0.45 * (1 - d); topGlow > 0.005 {
			// 浅色玻璃卡片顶部 1px 内高光（对齐 --plume-shadow-glass inset highlight），深色下柔和隐去。
			painter.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(0, r.W-2), H: 1}, ui.RGBA(255, 255, 255, topGlow), 0)
		}
	})

	card.Children(func() {
		toggleLabel := "收起确认卡片"
		if collapsed {
			toggleLabel = "展开确认卡片"
		}
		hdr := ui.ButtonBase(c.Key("approval-head-"+req.ID)).FillWidth().Padding(10, 16).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(toggleLabel).Tooltip(req.Title)
		hdr.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconTriangleAlert).Size(15, 15).TextColor(p.accent).Shrink(0)
				ui.Text(c, req.Title).FontSize(14).FontWeight(500).TextColor(p.ink).MaxLines(2).Grow(1).MinWidth(0)
				if kindLabel != "" {
					ui.Text(c, kindLabel).FontSize(12).TextColor(p.inkFaint).SingleLine().Shrink(0)
				}
				if expiryText != "" {
					ui.Text(c, expiryText).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				if extraCount > 0 {
					ui.Text(c, fmt.Sprintf("+%d", extraCount)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				caretCol := p.inkFaint
				if hdr.Hovered() {
					caretCol = p.ink
				}
				ui.Box(c).Size(24, 24).Center().Shrink(0).Children(func() {
					rotatingChevron(c, !collapsed, 14, caretCol, 0, reduced)
				})
			})
		})
		hdr.OnClick(func() {
			if a.collapsedApprovalID == req.ID {
				a.collapsedApprovalID = ""
			} else {
				a.collapsedApprovalID = req.ID
			}
		})

		plumeCollapsibleBlock(c, "approval-collapse-"+req.ID, !collapsed, reduced, func() {
			ui.Scroll(c.Key("approval-body-scroll-" + req.ID)).FillWidth().MaxHeight(260).Children(func() {
				ui.Column(c).FillWidth().Padding(4, 16, 10, 16).Gap(8).Children(func() {
					if req.Reason != "" && strings.TrimSpace(req.Reason) != strings.TrimSpace(req.Detail) {
						ui.Text(c, req.Reason).FontSize(13.5).LineHeight(1.5).TextColor(p.ink)
					}
					if pa.diffState != nil {
						pa.diffState.Theme = a.plumeEditorTheme(p, p.shell)
						pa.diffState.Font = ui.Font{Size: max(float32(11.5), a.prefs.codeFontSizeValue()-1)}
						diffBox := ui.Box(c.Key("approval-diffbox-"+req.ID)).FillWidth().Radius(p.rBtn).
							Border(1, p.lineSoft).Background(p.shell).Clip()
						if !pa.diffFits {
							diffBox.Height(220)
						} else {
							diffBox.MaxHeight(240)
						}
						diffBox.Children(func() {
							dv := editor.DiffView(c.Key("approval-diff-"+req.ID), pa.diffState).FillWidth()
							if !pa.diffFits {
								dv.FillHeight()
							}
						})
					} else if req.Detail != "" {
						if req.ToolName == "bash" {
							a.buildCommandCodeBox(c, "approval-cmd-"+req.ID, req.Detail, &pa.copiedUntil, p)
						} else {
							ui.Box(c).FillWidth().Padding(8, 10).Radius(p.rBtn).Border(1, p.lineSoft).Children(func() {
								ui.Text(c, req.Detail).Font("monospace").FontSize(12).LineHeight(1.5).TextColor(p.inkMuted).Selectable()
							})
						}
					}
				})
			})

			// 按钮栏：「拒绝」推到最左，「允许一次」采用原版克制 bg-ink text-shell 实底。
			reqID := req.ID
			ui.Row(c).FillWidth().Padding(4, 16, 12, 16).Gap(6).AlignItems(ui.Center).Children(func() {
				a.approvalButton(c, "approve-deny-"+reqID, iconClose, "拒绝", "", false, pa.answering, p, func() {
					a.resolveApproval(reqID, agent.DecisionDeny)
					if len(a.approvals) == 0 {
						a.inputHandle.Focus(c)
					}
				})
				ui.Spacer(c)
				if req.AllowAlways {
					alwaysTip := "以后不再询问此类操作"
					if req.Subject != "" {
						alwaysTip = "本次会话不再询问：" + req.Subject
					}
					a.approvalButton(c, "approve-always-"+reqID, iconShieldCheck, "以后不再问", alwaysTip, false, pa.answering, p, func() {
						a.resolveApproval(reqID, agent.DecisionAlwaysAllow)
						if len(a.approvals) == 0 {
							a.inputHandle.Focus(c)
						}
					})
				}
				a.approvalButton(c, "approve-once-"+reqID, iconCheck, "允许一次", "", true, pa.answering, p, func() {
					a.resolveApproval(reqID, agent.DecisionAllowOnce)
					if len(a.approvals) == 0 {
						a.inputHandle.Focus(c)
					}
				})
			})
		})
	})
}

func (a *app) approvalButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, primary, disabled bool, p palette, onClick func()) {
	tone := actionToneGhost
	if primary {
		tone = actionTonePrimary
	}
	actionButton(c, p, actionButtonSpec{
		key:        key,
		label:      label,
		tooltip:    tip,
		icon:       icon,
		iconSize:   14,
		tone:       tone,
		size:       actionSizeLG,
		fontWeight: 500,
		disabled:   disabled,
		onClick:    onClick,
	})
}

// buildPermissionTrigger 对齐旧 Plume PermissionChip（PermissionPicker.tsx）：
// 14px 字号 + 下拉箭头；项目收紧用 FolderLock，其余用 CircleAlert；完全访问用红色 danger。
func (a *app) buildPermissionTrigger(c *ui.Context, p palette) {
	eff, tightened, _ := a.effectivePermission()
	label := permissionModeLabel(eff)
	tip := label
	icon := iconCircleAlert
	if tightened {
		icon = iconFolderLock
		tip = fmt.Sprintf("%s（由项目配置限定）", label)
	}
	btn := ui.ButtonBase(c.Key("composer-perm-btn")).Height(28).Padding(0, 8).Radius(p.rBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Label("权限模式：" + label).Tooltip(tip).
		Bind(&a.permBtnHandle)
	p.hover(btn)
	fg := p.inkMuted
	if a.permMenuOpen || btn.Hovered() {
		fg = p.ink
	}
	if eff == agent.PermissionFull {
		fg = p.danger
		if a.permMenuOpen || btn.Hovered() {
			btn.Background(p.danger.Alpha(0.10))
		}
	} else if a.permMenuOpen || btn.Hovered() {
		btn.Background(p.cardHover)
	}
	btn.Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(fg).Shrink(0)
		ui.Text(c, label).FontSize(14).TextColor(fg).SingleLine()
		chevronCol := p.inkMuted
		if eff == agent.PermissionFull {
			chevronCol = p.danger
		}
		ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(chevronCol).Shrink(0)
	})
	btn.OnClick(func() {
		open := !a.permMenuOpen
		a.closeTransientPopovers()
		a.permMenuOpen = open
	})
}

// buildPermissionMenu 对齐旧 Plume PermissionPicker 弹出菜单。
func (a *app) buildPermissionMenu(c *ui.Context, p palette) {
	if !a.permMenuOpen {
		return
	}
	eff, tightened, warnings := a.effectivePermission()
	globalMode := a.prefs.permissionMode()
	opts := []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}
	rowRadius := popoverRowRadius(p)

	a.buildPopover(c, p, popoverSpec{
		key:          "permission-menu",
		anchorHandle: a.permBtnHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popoverWidthWide,
		role:         ui.RoleMenu,
		label:        "选择权限模式",
		onClose:      func() { a.permMenuOpen = false },
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				popoverMenuSectionLabel(c, "", "权限模式", 4, p)
				if tightened {
					ui.Row(c).FillWidth().Padding(6, 10).Gap(6).Radius(rowRadius).Background(p.card).AlignItems(ui.Start).Children(func() {
						ui.Icon(c, iconFolderLock).Size(13, 13).TextColor(p.inkMuted).Shrink(0)
						ui.Text(c, fmt.Sprintf("这个项目的 .plume/config.json 要求「%s」，这里的对话都按它来。", permissionModeLabel(eff))).
							FontSize(12).LineHeight(1.4).TextColor(p.inkMuted).Grow(1).MinWidth(0)
					})
				}
				for _, m := range opts {
					mode := m
					popoverMenuItem(c, p, popoverMenuItemSpec{
						key:               "perm-opt-" + string(mode),
						icon:              permissionMenuIcon(mode),
						iconSize:          14,
						iconSlotWidth:     -1,
						title:             permissionModeLabel(mode),
						subtitle:          permissionModeDesc(mode),
						multilineSubtitle: true,
						titleSize:         13.5,
						selected:          mode == globalMode,
						danger:            mode == agent.PermissionFull,
						onClick: func() {
							a.permMenuOpen = false
							a.requestPermissionModeChange(mode)
						},
					})
				}
				if len(warnings) > 0 {
					ui.Column(c).FillWidth().Padding(6, 10, 4, 10).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
						ui.Text(c, warnings[0]).FontSize(11.5).TextColor(p.warning)
					})
				}
			})
		},
	})
}

// buildFullAccessConfirmDialog 对齐旧 Plume PermissionPicker.tsx 的「开启完全访问？」确认框（480px、bg-card 三项说明）。
func (a *app) buildFullAccessConfirmDialog(c *ui.Context, p palette) {
	if !a.fullAccessConfirm {
		return
	}
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey: "fullaccess-backdrop",
		dialogKey:   "fullaccess-dialog",
		width:       480,
		minWidth:    320,
		estHeight:   340,
		icon:        iconTriangleAlert,
		iconSize:    17,
		iconColor:   p.danger,
		title:       "开启完全访问？",
		titleSize:   15,
		detail:      "Plume 将直接执行操作，不再逐项请求批准。",
		detailSize:  13.5,
		body: func() {
			scopeRow := func(ic *ui.SVG, icCol ui.Color, title, detail string) {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Padding(1, 0, 0, 0).Shrink(0).Children(func() {
						ui.Icon(c, ic).Size(20, 20).TextColor(icCol)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink)
						ui.Text(c, detail).FontSize(12).LineHeight(1.45).TextColor(p.inkFaint)
					})
				})
			}
			ui.Column(c).FillWidth().Gap(12).Padding(14, 16).Radius(p.rCard).Background(p.card).Children(func() {
				scopeRow(iconFolder, p.accent, "文件和文件夹", "读写、上传或删除此电脑上的文件，不限于当前项目。")
				scopeRow(iconTerminal, p.inkMuted, "终端与 Git", "运行命令、安装软件、更改系统设置与 Git 历史。")
				scopeRow(iconGlobe, p.accent, "网络与插件", "访问网络、发送数据及调用已连接的工具。")
			})
			ui.Text(c, "可能造成数据丢失或泄露。可随时切回「帮我批准」。").FontSize(12).LineHeight(1.45).TextColor(p.inkFaint)
		},
		cancelKey:    "fullaccess-cancel",
		confirmKey:   "fullaccess-ok",
		confirmLabel: "确认开启",
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.fullAccessConfirm = false },
		onConfirm:    a.confirmEnableFullAccess,
	})
}
