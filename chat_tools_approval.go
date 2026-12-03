// chat_tools_approval.go 管理待审批工具队列状态并渲染审批请求横幅与交互按钮。
package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/agent"
	"plume/internal/locales"
)

func (a *app) enqueueApproval(req agent.ApprovalRequest, respCh chan agent.ApprovalDecision, expiresAt time.Time) {
	pa := &pendingApproval{
		req:       req,
		respCh:    respCh,
		expiresAt: expiresAt,
	}
	if req.DiffPath != "" && (req.DiffOld != "" || req.DiffNew != "") {
		pa.diffState, pa.diffFits = buildInlineDiffState(req.DiffPath, req.DiffOld, req.DiffNew)
	}
	a.approvals = append(a.approvals, pa)
	if a.notifyDesktop != nil {
		body := strings.TrimSpace(req.Title)
		if body == "" {
			body = strings.TrimSpace(req.Summary)
		}
		a.notifyDesktop(req.SessionID, locales.NotifyDesktopApprovalTitle(), body)
	}
}

func (a *app) cancelApproval(id string) {
	for i, pa := range a.approvals {
		if pa.req.ID == id {
			pa.settleOnce.Do(func() { pa.answering = true })
			a.approvals = append(a.approvals[:i], a.approvals[i+1:]...)
			if a.collapsedApprovalID == id {
				a.collapsedApprovalID = ""
			}
			return
		}
	}
}

func (a *app) resolveApproval(id string, dec agent.ApprovalDecision) {
	for i, pa := range a.approvals {
		if pa.req.ID == id {
			settled := false
			pa.settleOnce.Do(func() {
				pa.answering = true
				settled = true
			})
			if !settled {
				return
			}
			a.approvals = append(a.approvals[:i], a.approvals[i+1:]...)
			if a.collapsedApprovalID == id {
				a.collapsedApprovalID = ""
			}
			select {
			case pa.respCh <- dec:
			default:
			}
			return
		}
	}
}

func (a *app) hasPendingApprovalForSession(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	for _, pa := range a.approvals {
		if pa.req.SessionID == sessionID {
			return true
		}
	}
	return false
}

func (a *app) hasPendingApprovalForCall(callID string) bool {
	if callID == "" {
		return false
	}
	for _, pa := range a.approvals {
		if pa.req.CallID == callID {
			return true
		}
	}
	return false
}

func (a *app) hasPendingApprovalForCurrent() bool {
	for _, pa := range a.approvals {
		if pa.req.SessionID == "" || pa.req.SessionID == a.currentID {
			return true
		}
	}
	return false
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
	a.pushToast(ui.Toast{Title: locales.PermFullEnabledToast()})
}

func approvalKindLabel(toolName string) string {
	return approvalKindLabelFor(locales.In(i18n.Locale()), toolName)
}

func approvalKindLabelFor(m locales.Messages, toolName string) string {
	switch toolName {
	case "bash":
		return m.ApprovalKindCommand()
	case "write":
		return m.ApprovalKindWrite()
	case "edit":
		return m.ApprovalKindEdit()
	case "read", "ls", "glob", "grep":
		return m.ApprovalKindRead()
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
	m := locales.In(c.Locale())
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
			ui.Text(c, m.ApprovalOtherSessionBanner(title, other.req.Title)).
				FontSize(13).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			a.gitSmallPillButton(c, "approval-jump", m.ApprovalJumpButton(), p, false, func() {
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
	kindLabel := approvalKindLabelFor(m, req.ToolName)

	var expiryText string
	if !pa.expiresAt.IsZero() {
		rem := pa.expiresAt.Sub(c.Now())
		if rem > 0 {
			secs := int(rem.Seconds())
			expiryText = m.ApprovalExpiresIn(fmt.Sprintf("%d:%02d", secs/60, secs%60))
			wait := rem % time.Second
			if wait <= 0 {
				wait = time.Second
			}
			c.After(wait)
		}
	}

	card := ui.Column(c.Key("approval-card-"+req.ID)).FillWidth().Radius(p.rCard).
		Border(1, p.line).Clip().
		Role(ui.RoleDialog).Label(m.ApprovalDialogLabel(req.Title))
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
		toggleLabel := m.ApprovalCollapseCard()
		if collapsed {
			toggleLabel = m.ApprovalExpandCard()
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
						pa.diffState.Indicators = a.prefs.diffIndicators()
						pa.diffState.Theme = a.plumeEditorTheme(p, p.shell)
						pa.diffState.Font = ui.Font{Family: a.resolvedCodeFont(), Size: max(float32(11.5), a.prefs.codeFontSizeValue()-1)}
						pa.diffState.LineHeight = a.prefs.codeLineHeightValue()
						diffBox := ui.Box(c.Key("approval-diffbox-"+req.ID)).FillWidth().Radius(p.rBtn).
							Border(1, p.lineSoft).Background(pa.diffState.Theme.Background).Clip()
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
								ui.Text(c, req.Detail).Font(a.resolvedCodeFont()).FontSize(12).LineHeight(1.5).TextColor(p.inkMuted).Selectable()
							})
						}
					}
				})
			})

			// 按钮栏：「拒绝」推到最左，「允许一次」采用原版克制 bg-ink text-shell 实底。
			reqID := req.ID
			ui.Row(c).FillWidth().Padding(4, 16, 12, 16).Gap(6).AlignItems(ui.Center).Children(func() {
				a.approvalButton(c, "approve-deny-"+reqID, iconClose, m.ApprovalDeny(), "", false, pa.answering, p, func() {
					a.resolveApproval(reqID, agent.DecisionDeny)
					if len(a.approvals) == 0 {
						a.inputHandle.Focus(c)
					}
				})
				ui.Spacer(c)
				if req.AllowAlways {
					alwaysTip := m.ApprovalAllowAlwaysTooltip()
					if req.Subject != "" {
						alwaysTip = m.ApprovalAllowAlwaysSubjectTooltip(req.Subject)
					}
					a.approvalButton(c, "approve-always-"+reqID, iconShieldCheck, m.ApprovalAllowAlways(), alwaysTip, false, pa.answering, p, func() {
						a.resolveApproval(reqID, agent.DecisionAlwaysAllow)
						if len(a.approvals) == 0 {
							a.inputHandle.Focus(c)
						}
					})
				}
				a.approvalButton(c, "approve-once-"+reqID, iconCheck, m.ApprovalAllowOnce(), "", true, pa.answering, p, func() {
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
