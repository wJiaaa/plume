// chat_tools_approval.go 管理待审批工具队列状态并渲染审批请求横幅与交互按钮。
package tools

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) enqueueApproval(req agent.ApprovalRequest, respCh chan agent.ApprovalDecision, expiresAt time.Time) {
	pa := &state.PendingApproval{
		Req:       req,
		RespCh:    respCh,
		ExpiresAt: expiresAt,
	}
	if req.DiffPath != "" && (req.DiffOld != "" || req.DiffNew != "") {
		pa.DiffState, pa.DiffFits = buildInlineDiffState(req.DiffPath, req.DiffOld, req.DiffNew)
	}
	a.Approvals = append(a.Approvals, pa)
	if a.NotifyDesktop != nil {
		body := strings.TrimSpace(req.Title)
		if body == "" {
			body = strings.TrimSpace(req.Summary)
		}
		a.NotifyDesktop(req.SessionID, locales.NotifyDesktopApprovalTitle(), body)
	}
}

func (a *view) cancelApproval(id string) {
	for i, pa := range a.Approvals {
		if pa.Req.ID == id {
			pa.SettleOnce.Do(func() { pa.Answering = true })
			a.Approvals = append(a.Approvals[:i], a.Approvals[i+1:]...)
			if a.CollapsedApprovalID == id {
				a.CollapsedApprovalID = ""
			}
			return
		}
	}
}

func (a *view) resolveApproval(id string, dec agent.ApprovalDecision) {
	// 后端硬门禁：Steward 代管期间严禁任何路径沉淀 DecisionAlwaysAllow 永久白名单。
	if dec == agent.DecisionAlwaysAllow && a.IsStewardActiveNow() {
		dec = agent.DecisionAllowOnce
	}
	for i, pa := range a.Approvals {
		if pa.Req.ID == id {
			settled := false
			pa.SettleOnce.Do(func() {
				pa.Answering = true
				settled = true
			})
			if !settled {
				return
			}
			a.Approvals = append(a.Approvals[:i], a.Approvals[i+1:]...)
			if a.CollapsedApprovalID == id {
				a.CollapsedApprovalID = ""
			}
			select {
			case pa.RespCh <- dec:
			default:
			}
			return
		}
	}
}

func (a *view) hasPendingApprovalForSession(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	for _, pa := range a.Approvals {
		if pa.Req.SessionID == sessionID {
			return true
		}
	}
	return false
}

func (a *view) hasPendingApprovalForCall(callID string) bool {
	if callID == "" {
		return false
	}
	for _, pa := range a.Approvals {
		if pa.Req.CallID == callID {
			return true
		}
	}
	return false
}

func (a *view) hasPendingApprovalForCurrent() bool {
	for _, pa := range a.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == a.CurrentID {
			return true
		}
	}
	return false
}

// pendingPlanApprovalForSession 仅在指定会话待处理队首即为计划审批卡时返回该卡片及后续排队数。
func (a *view) pendingPlanApprovalForSession(sessionID string) (*state.PendingApproval, int) {
	if a == nil || len(a.Approvals) == 0 {
		return nil, 0
	}
	var head *state.PendingApproval
	count := 0
	for _, pa := range a.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == sessionID {
			if head == nil {
				head = pa
			}
			count++
		}
	}
	if head == nil || head.Kind != statewf.RequestKindPlan || head.PlanPayload == nil {
		return nil, 0
	}
	return head, max(0, count-1)
}

func permissionModeRank(mode agent.PermissionMode) int {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionFull:
		return 2
	case agent.PermissionAuto:
		return 1
	default:
		return 0
	}
}

func (a *view) requestPermissionModeChange(mode agent.PermissionMode) {
	mode = agent.NormalizePermissionMode(mode)
	cur := a.Prefs.ResolvedPermissionMode()
	if mode == cur {
		return
	}
	if a.IsStewardActiveNow() && permissionModeRank(mode) > permissionModeRank(cur) {
		a.PushToast(ui.Toast{Title: "远程代管期间仅允许收紧权限，禁止提升为自动或完全访问", Type: "warning"})
		return
	}
	if mode == agent.PermissionFull {
		a.FullAccessConfirm = true
		return
	}
	a.Prefs.PermissionMode = string(mode)
	a.SavePreferences()
	if cwd := a.CurrentSessionCWD(); cwd != "" {
		a.Bus.RefreshProjectConfigFor(cwd)
	}
}

func (a *view) confirmEnableFullAccess() {
	a.FullAccessConfirm = false
	if a.IsStewardActiveNow() {
		a.PushToast(ui.Toast{Title: "远程代管期间禁止启用完全访问权限", Type: "warning"})
		return
	}
	a.Prefs.PermissionMode = string(agent.PermissionFull)
	a.SavePreferences()
	if cwd := a.CurrentSessionCWD(); cwd != "" {
		a.Bus.RefreshProjectConfigFor(cwd)
	}
	a.PushToast(ui.Toast{Title: locales.PermFullEnabledToast()})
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
func (a *view) buildApprovalBanner(c *ui.Context, p theme.Palette) {
	if len(a.Approvals) == 0 {
		return
	}
	m := locales.In(c.Locale())
	var current []*state.PendingApproval
	var other *state.PendingApproval
	for _, pa := range a.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == a.CurrentID {
			current = append(current, pa)
		} else if other == nil {
			other = pa
		}
	}

	if len(current) == 0 && other != nil {
		sid := other.Req.SessionID
		title := a.Bus.SessionTitleByID(sid)
		p.Motion(
			ui.Row(c.Key("approval-other-banner")).FillWidth().Padding(8, 12).Gap(8).Radius(p.RCard).
				Background(p.Float).Border(1, p.Line).AlignItems(ui.Center),
			anim.PlumeCollapseTransition(),
		).Children(func() {
			ui.Icon(c, icons.TriangleAlert).Size(15, 15).TextColor(p.Accent).Shrink(0)
			ui.Text(c, m.ApprovalOtherSessionBanner(title, other.Req.Title)).
				FontSize(13).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			kit.SmallPillButton(c, "approval-jump", m.ApprovalJumpButton(), p, false, func() {
				a.Bus.OpenSession(sid)
			})
		})
		return
	}
	if len(current) == 0 {
		return
	}

	pa := current[0]
	extraCount := len(current) - 1
	if pa.Kind == statewf.RequestKindQuestion && pa.AskPayload != nil {
		a.buildAskUserCard(c, pa, extraCount, p)
		return
	}
	if pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil {
		// 对齐 Electron（place: "transcript"）：当前会话已有消息流时由 buildTranscript 在末尾左对齐渲染，不压在输入框上方。
		if v := a.CurrentView(); v != nil && len(v.Messages) > 0 {
			return
		}
		a.buildPlanApprovalCard(c, pa, extraCount, p)
		return
	}
	req := pa.Req
	collapsed := a.CollapsedApprovalID == req.ID
	kindLabel := approvalKindLabelFor(m, req.ToolName)

	expiryText := approvalExpiryText(c, m, pa.ExpiresAt)

	card := ui.Column(c.Key("approval-card-"+req.ID)).FillWidth().Radius(p.RCard).
		Border(1, p.Line).Clip().
		Role(ui.RoleDialog).Label(m.ApprovalDialogLabel(req.Title))
	p.Motion(card, anim.PlumeCollapseTransition())
	d := p.DarkMix
	card.Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.14, 0.50, d))).
		Shadow(0, 1, 6, -2, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.08, 0.38, d)))
	reduced := a.ReduceMotion(c)
	glassTint := p.Float.Alpha(0.92)
	card.Draw(func(painter *ui.Painter, r ui.Rect) {
		kit.DrawFrostedSurface(painter, r, 12, glassTint, p.Float.Alpha(0.96), p.RCard)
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
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(toggleLabel).Tooltip(req.Title).Expanded(!collapsed)
		caretCol := anim.ChevronHoverColor(p, hdr, "approval-chev-col", hdr.Hovered(), p.InkFaint, p.Ink)
		hdr.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(15, 15).TextColor(p.Accent).Shrink(0)
				ui.Text(c, req.Title).FontSize(14).FontWeight(500).TextColor(p.Ink).MaxLines(2).Grow(1).MinWidth(0)
				if kindLabel != "" {
					ui.Text(c, kindLabel).FontSize(12).TextColor(p.InkFaint).SingleLine().Shrink(0)
				}
				if expiryText != "" {
					ui.Text(c, expiryText).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				if extraCount > 0 {
					ui.Text(c, fmt.Sprintf("+%d", extraCount)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				ui.Box(c).Size(24, 24).Center().Shrink(0).Children(func() {
					anim.RotatingChevron(c, !collapsed, 14, caretCol, 0, reduced)
				})
			})
		})
		hdr.OnClick(func() {
			if a.CollapsedApprovalID == req.ID {
				a.CollapsedApprovalID = ""
			} else {
				a.CollapsedApprovalID = req.ID
			}
		})

		anim.PlumeCollapsibleBlock(c, "approval-collapse-"+req.ID, !collapsed, reduced, func() {
			anim.NativeScroll(c, p, "approval-body-scroll-"+req.ID, nil, anim.NativeScrollOptions{MaxHeight: 260, GuardNested: true, Reduced: reduced, TopInset: 2, BottomInset: 2}, func() {
				ui.Column(c).FillWidth().Padding(4, 16, 10, 16).Gap(8).Children(func() {
					if req.Reason != "" && strings.TrimSpace(req.Reason) != strings.TrimSpace(req.Detail) {
						ui.Text(c, req.Reason).FontSize(13.5).LineHeight(1.5).TextColor(p.Ink)
					}
					if pa.DiffState != nil {
						pa.DiffState.Indicators = a.Prefs.DiffIndicators()
						pa.DiffState.Theme = chatmd.PlumeEditorTheme(a.App, p, p.Shell)
						pa.DiffState.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)}
						pa.DiffState.LineHeight = a.Prefs.CodeLineHeightValue()
						diffBox := ui.Box(c.Key("approval-diffbox-"+req.ID)).FillWidth().Radius(p.RBtn).
							Border(1, p.LineSoft).Background(pa.DiffState.Theme.Background).Clip()
						if !pa.DiffFits {
							diffBox.Height(220)
						} else {
							diffBox.MaxHeight(240)
						}
						diffBox.Children(func() {
							dv := editor.DiffView(c.Key("approval-diff-"+req.ID), pa.DiffState).FillWidth()
							if !pa.DiffFits {
								dv.FillHeight()
							}
						})
					} else if req.Detail != "" {
						if req.ToolName == "bash" {
							a.buildCommandCodeBox(c, "approval-cmd-"+req.ID, req.Detail, &pa.CopiedUntil, p)
						} else {
							ui.Box(c).FillWidth().Padding(8, 10).Radius(p.RBtn).Border(1, p.LineSoft).Children(func() {
								ui.Text(c, req.Detail).Font(a.ResolvedCodeFont()).FontSize(12).LineHeight(1.5).TextColor(p.InkMuted).Selectable()
							})
						}
					}
				})
			})

			// 按钮栏：「拒绝」推到最左，「允许一次」采用原版克制 bg-ink text-shell 实底。
			reqID := req.ID
			ui.Row(c).FillWidth().Padding(4, 16, 12, 16).Gap(6).AlignItems(ui.Center).Children(func() {
				a.approvalButton(c, "approve-deny-"+reqID, icons.Close, m.ApprovalDeny(), "", false, pa.Answering, p, func() {
					a.resolveApproval(reqID, agent.DecisionDeny)
					if len(a.Approvals) == 0 {
						a.InputHandle.Focus(c)
					}
				})
				ui.Spacer(c)
				// 插件代管会话（Steward）期间严禁沉淀永久白名单（「以后不再问」）。
				if req.AllowAlways && !a.IsStewardActiveNow() {
					alwaysTip := m.ApprovalAllowAlwaysTooltip()
					if req.Subject != "" {
						alwaysTip = m.ApprovalAllowAlwaysSubjectTooltip(req.Subject)
					}
					a.approvalButton(c, "approve-always-"+reqID, icons.ShieldCheck, m.ApprovalAllowAlways(), alwaysTip, false, pa.Answering, p, func() {
						a.resolveApproval(reqID, agent.DecisionAlwaysAllow)
						if len(a.Approvals) == 0 {
							a.InputHandle.Focus(c)
						}
					})
				}
				a.approvalButton(c, "approve-once-"+reqID, icons.Check, m.ApprovalAllowOnce(), "", true, pa.Answering, p, func() {
					a.resolveApproval(reqID, agent.DecisionAllowOnce)
					if len(a.Approvals) == 0 {
						a.InputHandle.Focus(c)
					}
				})
			})
		})
	})
}

func (a *view) approvalButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, primary, disabled bool, p theme.Palette, onClick func()) {
	tone := kit.ActionToneGhost
	if primary {
		tone = kit.ActionTonePrimary
	}
	kit.ActionButton(c, p, kit.ActionButtonSpec{
		Key:        key,
		Label:      label,
		Tooltip:    tip,
		Icon:       icon,
		IconSize:   14,
		Tone:       tone,
		Size:       kit.ActionSizeLG,
		FontWeight: 500,
		Disabled:   disabled,
		OnClick:    onClick,
	})
}
