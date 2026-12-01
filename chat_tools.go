package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/agent"
)

// chat_tools.go 承载编程 Agent 的对话区组件：
// - 可折叠工具调用组卡片（运行态微光进度、完成态分类摘要、展开查看参数/输出与内嵌 editor.DiffView）
// - 输入框上方排队式审批卡（风险原因、命令/路径详情、edit/write 实时 Diff、拒绝/以后不再问/允许一次）
// - 权限三档选择器（请求批准 / 帮我批准 / 完全访问）、项目 .plume/config.json 收紧锁与「完全访问」确认弹窗

type toolCallEntry struct {
	id         string
	name       string
	input      json.RawMessage
	summary    string
	result     string
	isError    bool
	done       bool
	expanded   bool
	durationMs int64
	diffPath   string
	diffOld    string
	diffNew    string
	diffState  *editor.DiffState
	diffFits   bool
}

type pendingApproval struct {
	req       agent.ApprovalRequest
	respCh    chan agent.ApprovalDecision
	diffState *editor.DiffState
	diffFits  bool
}

func permissionModeLabel(mode agent.PermissionMode) string {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return "请求批准"
	case agent.PermissionFull:
		return "完全访问"
	default:
		return "帮我批准"
	}
}

func permissionModeDesc(mode agent.PermissionMode) string {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return "改文件与非只读命令均需确认，命令跑在只读沙箱中"
	case agent.PermissionFull:
		return "命令不进沙箱直接执行，仅保护 Plume 数据目录与密钥文件"
	default:
		return "工作区常规读写自动放行，风险操作与越界需确认，命令跑工作区写沙箱"
	}
}

func permissionModeIcon(mode agent.PermissionMode) *ui.SVG {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return iconShield
	case agent.PermissionFull:
		return iconShieldAlert
	default:
		return iconShieldCheck
	}
}

// buildInlineDiffState 为工具调用结果或审批卡构造高亮 DiffState；超过 120 行改用定高滚动视图避免卡片过长。
func buildInlineDiffState(path, oldText, newText string) (ds *editor.DiffState, fitContent bool) {
	oldBuf := editor.NewBuffer(oldText)
	newBuf := editor.NewBuffer(newText)
	if lang := editor.LanguageFor(filepath.Base(path)); lang != nil {
		oldBuf.SetLanguage(lang)
		newBuf.SetLanguage(lang)
	}
	lines := max(strings.Count(oldText, "\n"), strings.Count(newText, "\n")) + 1
	fit := lines <= 120
	return &editor.DiffState{
		Old:          oldBuf,
		New:          newBuf,
		Layout:       editor.DiffUnified,
		Indicators:   editor.DiffClassic,
		ContextLines: 3,
		Wrap:         true,
		FitContent:   fit,
	}, fit
}

func (a *app) enqueueApproval(req agent.ApprovalRequest, respCh chan agent.ApprovalDecision) {
	pa := &pendingApproval{
		req:    req,
		respCh: respCh,
	}
	if req.DiffPath != "" && (req.DiffOld != "" || req.DiffNew != "") {
		pa.diffState, pa.diffFits = buildInlineDiffState(req.DiffPath, req.DiffOld, req.DiffNew)
	}
	a.approvals = append(a.approvals, pa)
}

func (a *app) cancelApproval(id string) {
	for i, pa := range a.approvals {
		if pa.req.ID == id {
			a.approvals = append(a.approvals[:i], a.approvals[i+1:]...)
			return
		}
	}
}

func (a *app) resolveApproval(id string, dec agent.ApprovalDecision) {
	for i, pa := range a.approvals {
		if pa.req.ID == id {
			a.approvals = append(a.approvals[:i], a.approvals[i+1:]...)
			select {
			case pa.respCh <- dec:
			default:
			}
			return
		}
	}
}

func (a *app) requestPermissionModeChange(mode agent.PermissionMode) {
	mode = agent.NormalizePermissionMode(mode)
	if mode == a.prefs.permissionMode() {
		return
	}
	if mode == agent.PermissionFull {
		a.fullAccessConfirm = true
		return
	}
	a.prefs.PermissionMode = string(mode)
	a.savePreferences()
	if cwd := a.currentSessionCWD(); cwd != "" {
		a.refreshProjectConfigFor(cwd)
	}
}

func (a *app) confirmEnableFullAccess() {
	a.fullAccessConfirm = false
	a.prefs.PermissionMode = string(agent.PermissionFull)
	a.savePreferences()
	if cwd := a.currentSessionCWD(); cwd != "" {
		a.refreshProjectConfigFor(cwd)
	}
	a.pushToast(ui.Toast{Title: "已切换为「完全访问」权限模式"})
}

// buildToolGroupCard 在回复消息内渲染可折叠工具调用组卡片。
func (a *app) buildToolGroupCard(c *ui.Context, m *chatMessage, p palette) {
	if len(m.toolCalls) == 0 {
		return
	}
	runningCount, failedCount := 0, 0
	var totalMs int64
	for _, tc := range m.toolCalls {
		if !tc.done {
			runningCount++
		}
		if tc.isError {
			failedCount++
		}
		totalMs += tc.durationMs
	}
	headline := toolGroupHeadline(m.toolCalls, runningCount > 0)

	card := ui.Column(c.Key(fmt.Sprintf("toolgrp-%d", m.id))).FillWidth().Radius(p.rBtn).
		Background(p.card).Border(1, p.lineSoft).Clip()
	card.Children(func() {
		hdr := ui.ButtonBase(c.Key(fmt.Sprintf("toolgrp-hdr-%d", m.id))).FillWidth().Height(32).Padding(0, 10).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(headline).Transition(motion.HoverColors())
		if hdr.Hovered() {
			hdr.Background(p.cardHover)
		}
		hdr.Children(func() {
			ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
				switch {
				case runningCount > 0:
					drawActionSpinner(c, 13, p.accent, a.reduceMotion(c))
				case failedCount > 0:
					ui.Icon(c, iconXCircle).Size(13.5, 13.5).TextColor(p.danger).Shrink(0)
				default:
					ui.Icon(c, iconCheckCircle).Size(13.5, 13.5).TextColor(p.ok).Shrink(0)
				}

				if runningCount > 0 {
					plumeGlideText(c, headline, 12.5, p.inkMuted, p.ink, a.reduceMotion(c))
				} else {
					ui.Text(c, headline).FontSize(12.5).FontWeight(500).TextColor(p.inkMuted).SingleLine()
				}
				ui.Spacer(c)
				if runningCount == 0 && totalMs > 0 {
					ui.Text(c, formatDurationMs(totalMs)).FontSize(11).TextColor(p.inkFaint).FontFeatures("tnum").Shrink(0)
				}
				pose := ui.Pose{}
				if m.toolsExpanded {
					pose.Rotate = 90
				}
				ui.Icon(c, iconChevron).Size(12, 12).TextColor(p.inkFaint).Shrink(0).
					AnimatePose(pose, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
			})
		})
		hdr.OnClick(func() { m.toolsExpanded = !m.toolsExpanded })

		if m.toolsExpanded {
			ui.Column(c.Key(fmt.Sprintf("toolgrp-list-%d", m.id))).FillWidth().
				BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Padding(4, 6).Gap(2).Children(func() {
				for idx, tc := range m.toolCalls {
					a.buildToolCallItem(c, m.id, idx, tc, p)
				}
			})
		}
	})
}

func (a *app) buildToolCallItem(c *ui.Context, msgID, idx int, tc *toolCallEntry, p palette) {
	itemKey := fmt.Sprintf("tcall-%d-%d-%s", msgID, idx, tc.id)
	title := toolDisplayName(tc.name)
	sub := tc.summary
	if sub == "" {
		sub = summarizeToolInput(tc.name, tc.input)
	}

	ui.Column(c.Key(itemKey)).FillWidth().Radius(p.rSM).Clip().Children(func() {
		row := ui.ButtonBase(c.Key(itemKey+"-row")).FillWidth().Height(28).Padding(0, 8).Radius(p.rSM).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(title + " " + sub).Transition(motion.HoverColors())
		if row.Hovered() || tc.expanded {
			row.Background(p.cardHover.Alpha(0.75))
		}
		row.Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				switch {
				case !tc.done:
					drawActionSpinner(c, 12, p.accent, a.reduceMotion(c))
				case tc.isError:
					ui.Icon(c, iconXCircle).Size(12.5, 12.5).TextColor(p.danger).Shrink(0)
				default:
					ui.Icon(c, iconCheck).Size(12.5, 12.5).TextColor(p.ok).Shrink(0)
				}
				ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(p.ink).Shrink(0)
				if sub != "" {
					ui.Text(c, sub).FontSize(12).TextColor(p.inkMuted).SingleLine().Grow(1).MinWidth(0)
				} else {
					ui.Spacer(c)
				}
				if tc.done && tc.durationMs > 0 {
					ui.Text(c, formatDurationMs(tc.durationMs)).FontSize(11).TextColor(p.inkFaint).FontFeatures("tnum").Shrink(0)
				}
				pose := ui.Pose{}
				if tc.expanded {
					pose.Rotate = 90
				}
				ui.Icon(c, iconChevron).Size(11, 11).TextColor(p.inkFaint).Shrink(0).
					AnimatePose(pose, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
			})
		})
		row.OnClick(func() { tc.expanded = !tc.expanded })

		if tc.expanded {
			a.buildToolCallDetail(c, itemKey, tc, p)
		}
	})
}

func (a *app) buildToolCallDetail(c *ui.Context, itemKey string, tc *toolCallEntry, p palette) {
	ui.Column(c.Key(itemKey+"-detail")).FillWidth().Padding(6, 10, 8, 22).Gap(6).Children(func() {
		// edit / write 带前后文本：内嵌 MyGo 原生 editor.DiffView。
		if tc.diffPath != "" && (tc.diffOld != "" || tc.diffNew != "") {
			if tc.diffState == nil {
				tc.diffState, tc.diffFits = buildInlineDiffState(tc.diffPath, tc.diffOld, tc.diffNew)
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, shortenHomePath(tc.diffPath)).FontSize(11.5).TextColor(p.inkMuted).SingleLine().Grow(1).MinWidth(0)
				diffPath := tc.diffPath
				a.gitSmallPillButton(c, itemKey+"-open-file", "打开文件", p, false, func() {
					a.openFilePreview(c, diffPath)
				})
			})
			tc.diffState.Theme = a.plumeEditorTheme(p, p.shell)
			tc.diffState.Font = ui.Font{Size: max(float32(11.5), a.prefs.codeFontSizeValue()-1)}
			box := ui.Box(c.Key(itemKey+"-diffbox")).FillWidth().Radius(p.rSM).Border(1, p.lineSoft).Background(p.shell).Clip()
			if !tc.diffFits {
				box.Height(260)
			}
			box.Children(func() {
				dv := editor.DiffView(c.Key(itemKey+"-diff"), tc.diffState).FillWidth()
				if !tc.diffFits {
					dv.FillHeight()
				}
			})
		}

		// bash 展示执行命令
		if tc.name == "bash" {
			if cmd := extractToolJSONString(tc.input, "command"); cmd != "" {
				ui.Box(c).FillWidth().Padding(6, 8).Radius(p.rSM).Background(p.shell).Border(1, p.lineSoft).Children(func() {
					ui.Text(c, "$ "+cmd).FontSize(12).TextColor(p.ink).Selectable()
				})
			}
		} else if len(tc.input) > 0 && tc.diffPath == "" {
			// 只读工具若带 path 参数，提供一键在右侧预览打开。
			if fp := extractToolJSONString(tc.input, "path"); fp != "" && tc.name == "read" {
				resolved := fp
				if !filepath.IsAbs(resolved) {
					if cwd := a.currentSessionCWD(); cwd != "" {
						resolved = filepath.Join(cwd, resolved)
					}
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, fp).FontSize(11.5).TextColor(p.inkMuted).SingleLine().Grow(1).MinWidth(0)
					a.gitSmallPillButton(c, itemKey+"-prev-file", "预览文件", p, false, func() {
						a.openFilePreview(c, resolved)
					})
				})
			}
		}

		if tc.result != "" {
			out := tc.result
			if len(out) > 4000 {
				out = out[:4000] + "\n…（输出过长，已截断显示）"
			}
			col := p.inkMuted
			bg := p.shell
			if tc.isError {
				col = p.danger
				bg = p.danger.Alpha(0.08)
			}
			ui.Scroll(c.Key(itemKey+"-out-scroll")).FillWidth().MaxHeight(220).Radius(p.rSM).
				Background(bg).Border(1, p.lineSoft).Children(func() {
				ui.Box(c).FillWidth().Padding(6, 8).Children(func() {
					ui.Text(c, out).FontSize(11.5).LineHeight(1.45).TextColor(col).Selectable()
				})
			})
		} else if !tc.done {
			ui.Text(c, "正在执行…").FontSize(11.5).TextColor(p.inkFaint)
		}
	})
}

// buildApprovalBanner 在输入框上方渲染排队中的审批卡（当前会话优先展示，后台会话提示跳转）。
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
		ui.Row(c.Key("approval-other-banner")).FillWidth().Padding(8, 12).Gap(8).Radius(p.rCard).
			Background(p.warning.Alpha(0.10)).Border(1, p.warning.Alpha(0.32)).AlignItems(ui.Center).
			Transition(motion.Collapse()).Children(func() {
			ui.Icon(c, iconShieldAlert).Size(15, 15).TextColor(p.warning).Shrink(0)
			ui.Text(c, fmt.Sprintf("会话「%s」正在等待审批：%s", title, other.req.Title)).
				FontSize(12.5).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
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

	card := ui.Column(c.Key("approval-card-"+req.ID)).FillWidth().Radius(p.rCard).
		Background(p.float).Border(1, p.warning.Alpha(0.45)).Clip().
		Transition(motion.Collapse()).Role(ui.RoleDialog).Label("操作审批：" + req.Title)
	a.applyDialogShadow(card, p)

	card.Children(func() {
		// 标题栏
		ui.Row(c).FillWidth().Padding(10, 12).Gap(8).AlignItems(ui.Center).
			Background(p.warning.Alpha(0.08)).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			ui.Icon(c, iconShieldAlert).Size(15, 15).TextColor(p.warning).Shrink(0)
			ui.Text(c, req.Title).FontSize(13).FontWeight(600).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			if extraCount > 0 {
				ui.Text(c, fmt.Sprintf("+%d 待审批", extraCount)).FontSize(11).FontWeight(500).TextColor(p.warning).
					Padding(1, 6).Radius(p.rXS).Background(p.warning.Alpha(0.16)).FontFeatures("tnum").Shrink(0)
			}
		})

		// 原因、详情与 edit/write 实时 Diff
		ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Children(func() {
			if req.Reason != "" {
				ui.Text(c, req.Reason).FontSize(12.5).LineHeight(1.45).TextColor(p.inkMuted)
			}
			if req.Detail != "" {
				ui.Scroll(c.Key("approval-detail-"+req.ID)).FillWidth().MaxHeight(110).Radius(p.rSM).
					Background(p.card).Border(1, p.lineSoft).Children(func() {
					ui.Box(c).FillWidth().Padding(6, 8).Children(func() {
						ui.Text(c, req.Detail).FontSize(12).LineHeight(1.45).TextColor(p.ink).Selectable()
					})
				})
			}
			if pa.diffState != nil {
				pa.diffState.Theme = a.plumeEditorTheme(p, p.shell)
				pa.diffState.Font = ui.Font{Size: max(float32(11.5), a.prefs.codeFontSizeValue()-1)}
				diffBox := ui.Box(c.Key("approval-diffbox-"+req.ID)).FillWidth().Radius(p.rSM).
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
			}
		})

		// 按钮栏
		reqID := req.ID
		ui.Row(c).FillWidth().Padding(8, 12, 10, 12).Gap(8).AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
			if !req.AllowAlways {
				ui.Text(c, "敏感操作每次都需要确认").FontSize(11.5).TextColor(p.inkFaint)
			}
			ui.Spacer(c)
			a.dialogActionButton(c, "approve-deny-"+reqID, "拒绝", dialogToneSecondary, false, p, func() {
				a.resolveApproval(reqID, agent.DecisionDeny)
				if len(a.approvals) == 0 {
					a.inputHandle.Focus(c)
				}
			})
			if req.AllowAlways {
				a.dialogActionButton(c, "approve-always-"+reqID, "以后不再问", dialogToneSecondary, false, p, func() {
					a.resolveApproval(reqID, agent.DecisionAlwaysAllow)
					if len(a.approvals) == 0 {
						a.inputHandle.Focus(c)
					}
				})
			}
			a.dialogActionButton(c, "approve-once-"+reqID, "允许一次", dialogTonePrimary, false, p, func() {
				a.resolveApproval(reqID, agent.DecisionAllowOnce)
				if len(a.approvals) == 0 {
					a.inputHandle.Focus(c)
				}
			})
		})
	})
}

// buildPermissionTrigger 画输入框左下角的权限档位触发按钮（支持显示 .plume/config.json 收紧锁）。
func (a *app) buildPermissionTrigger(c *ui.Context, p palette) {
	eff, tightened, _ := a.effectivePermission()
	label := permissionModeLabel(eff)
	tip := fmt.Sprintf("权限模式：%s — %s", label, permissionModeDesc(eff))
	if tightened {
		tip = fmt.Sprintf("权限模式：%s（已由项目 .plume/config.json 从「%s」收紧）", label, permissionModeLabel(a.prefs.permissionMode()))
	}

	btn := ui.ButtonBase(c.Key("permission-btn")).Height(28).Padding(0, 8).Radius(p.rBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("权限模式：" + label).Tooltip(tip).
		Transition(motion.HoverColors()).Bind(&a.permBtnHandle)
	fg := p.inkMuted
	if eff == agent.PermissionFull {
		fg = p.warning
	}
	if a.permMenuOpen || btn.Hovered() {
		btn.Background(p.cardHover)
		if eff != agent.PermissionFull {
			fg = p.ink
		}
	}
	btn.Children(func() {
		ui.Icon(c, permissionModeIcon(eff)).Size(13, 13).TextColor(fg).Shrink(0)
		ui.Text(c, label).FontSize(12).TextColor(fg).SingleLine()
		if tightened {
			ui.Icon(c, iconLock).Size(11, 11).TextColor(p.inkFaint).Shrink(0)
		}
	})
	btn.OnClick(func() {
		open := !a.permMenuOpen
		a.closeTransientPopovers()
		a.permMenuOpen = open
	})
}

// buildPermissionMenu 画点击权限档位触发按钮后的三档弹出菜单。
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
				if tightened {
					ui.Row(c).FillWidth().Padding(6, 8).Gap(6).Radius(rowRadius).Background(p.card).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, iconLock).Size(12.5, 12.5).TextColor(p.inkMuted).Shrink(0)
						ui.Text(c, fmt.Sprintf("当前项目 .plume/config.json 已收紧为「%s」", permissionModeLabel(eff))).
							FontSize(11.5).TextColor(p.inkMuted).Grow(1).MinWidth(0)
					})
				}
				for _, m := range opts {
					mode := m
					selected := mode == globalMode
					btn := ui.ButtonBase(c.Key("perm-opt-"+string(mode))).FillWidth().Padding(7, 10).Radius(rowRadius).
						Cursor(ui.CursorPointer).Role(ui.RoleMenuItem).Label(permissionModeLabel(mode))
					if btn.Hovered() {
						btn.Background(p.cardHover)
					}
					iconCol := p.inkMuted
					if mode == agent.PermissionFull {
						iconCol = p.warning
					}
					btn.Transition(motion.HoverColors()).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
							ui.Box(c).Padding(2, 0, 0, 0).Shrink(0).Children(func() {
								ui.Icon(c, permissionModeIcon(mode)).Size(14, 14).TextColor(iconCol)
							})
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, permissionModeLabel(mode)).FontSize(13).FontWeight(500).TextColor(p.ink)
								ui.Text(c, permissionModeDesc(mode)).FontSize(11.5).LineHeight(1.35).TextColor(p.inkFaint)
							})
							if selected {
								ui.Box(c).Padding(2, 0, 0, 0).Shrink(0).Children(func() {
									ui.Icon(c, iconCheck).Size(14, 14).TextColor(p.accent)
								})
							}
						})
					})
					btn.OnClick(func() {
						a.permMenuOpen = false
						a.requestPermissionModeChange(mode)
					})
				}
				if len(warnings) > 0 {
					ui.Column(c).FillWidth().Padding(6, 8, 4, 8).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
						ui.Text(c, warnings[0]).FontSize(11).TextColor(p.warning)
					})
				}
			})
		},
	})
}

// buildFullAccessConfirmDialog 切到「完全访问」前弹风险确认对话框。
func (a *app) buildFullAccessConfirmDialog(c *ui.Context, p palette) {
	if !a.fullAccessConfirm {
		return
	}
	winW, winH := c.Size()
	dialogW := min(float32(420), max(float32(300), winW-32))
	scrimAlpha := float32(0.40)
	if p.dark {
		scrimAlpha = 0.50
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key("fullaccess-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())
		card := ui.Column(c.Key("fullaccess-dialog")).Absolute().Width(dialogW).
			Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Cache().Modal().Transition(motion.Dialog()).
			Role(ui.RoleDialog).Label("切换到「完全访问」模式？")
		a.applyDialogShadow(card, p)
		estH := float32(196)
		if h := card.Bounds().H; h > 40 {
			estH = h
		}
		card.Left((winW - dialogW) / 2).Top(max(float32(24), (winH-estH)/2))
		if card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) {
			a.fullAccessConfirm = false
		}
		card.Children(func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Gap(10).Children(func() {
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconShieldAlert).Size(18, 18).TextColor(p.warning).Shrink(0)
					ui.Text(c, "切换到「完全访问」模式？").FontSize(14).FontWeight(500).TextColor(p.ink)
				})
				ui.Text(c, "开启后，Agent 执行命令将不再经过操作系统沙箱隔离，仅保留 Plume 数据目录与常见密钥文件的保护。请仅在信任的本地项目中使用。").
					FontSize(13).LineHeight(1.5).TextColor(p.inkMuted)
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "fullaccess-cancel", "取消", dialogToneSecondary, false, p, func() {
					a.fullAccessConfirm = false
				})
				a.dialogActionButton(c, "fullaccess-ok", "确认切换", dialogToneDanger, false, p, func() {
					a.confirmEnableFullAccess()
				})
			})
		})
	})
}

func toolDisplayName(name string) string {
	switch name {
	case "read":
		return "读取文件"
	case "write":
		return "写入文件"
	case "edit":
		return "编辑文件"
	case "ls":
		return "列出目录"
	case "glob":
		return "查找文件"
	case "grep":
		return "搜索内容"
	case "bash":
		return "运行命令"
	default:
		return name
	}
}

func toolGroupHeadline(calls []*toolCallEntry, running bool) string {
	var reads, edits, cmds, others int
	for _, tc := range calls {
		switch tc.name {
		case "read", "ls", "glob", "grep":
			reads++
		case "write", "edit":
			edits++
		case "bash":
			cmds++
		default:
			others++
		}
	}
	var parts []string
	if running {
		if edits > 0 {
			parts = append(parts, fmt.Sprintf("修改 %d 个文件", edits))
		}
		if cmds > 0 {
			parts = append(parts, fmt.Sprintf("执行 %d 条命令", cmds))
		}
		if reads > 0 {
			parts = append(parts, fmt.Sprintf("查看 %d 处", reads))
		}
		if others > 0 {
			parts = append(parts, fmt.Sprintf("调用 %d 个工具", others))
		}
		return "正在" + strings.Join(parts, "、") + "…"
	}
	if reads > 0 {
		parts = append(parts, fmt.Sprintf("查看 %d 处", reads))
	}
	if edits > 0 {
		parts = append(parts, fmt.Sprintf("修改 %d 个文件", edits))
	}
	if cmds > 0 {
		parts = append(parts, fmt.Sprintf("执行 %d 条命令", cmds))
	}
	if others > 0 {
		parts = append(parts, fmt.Sprintf("调用 %d 个工具", others))
	}
	return "已" + strings.Join(parts, "，")
}

func extractToolJSONString(raw json.RawMessage, key string) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func summarizeToolInput(name string, raw json.RawMessage) string {
	switch name {
	case "read", "write", "edit", "ls":
		return extractToolJSONString(raw, "path")
	case "glob", "grep":
		return extractToolJSONString(raw, "pattern")
	case "bash":
		cmd := strings.TrimSpace(extractToolJSONString(raw, "command"))
		if idx := strings.IndexByte(cmd, '\n'); idx >= 0 {
			cmd = cmd[:idx] + " …"
		}
		if r := []rune(cmd); len(r) > 60 {
			cmd = string(r[:60]) + "…"
		}
		return cmd
	default:
		return ""
	}
}

func formatDurationMs(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
}
