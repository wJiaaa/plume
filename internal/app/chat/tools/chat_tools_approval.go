// chat_tools_approval.go 管理待审批工具队列状态并渲染审批请求横幅与交互按钮。
package tools

import (
	"encoding/json"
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
	pa := &state.PendingApproval{Req: req, RespCh: respCh, ExpiresAt: expiresAt}
	if req.DiffPath != "" && (req.DiffOld != "" || req.DiffNew != "") {
		pa.DiffState, pa.DiffFits = buildInlineDiffState(req.DiffPath, req.DiffOld, req.DiffNew)
	}
	a.Overlays.Approvals = append(a.Overlays.Approvals, pa)
	if a.Host.NotifyDesktop != nil {
		if targetID, ok := a.ResolveDesktopNotifySessionID(req.SessionID); ok {
			body := strings.TrimSpace(req.Title)
			if body == "" {
				body = strings.TrimSpace(req.Summary)
			}
			a.Host.NotifyDesktop(targetID, locales.NotifyDesktopApprovalTitle(), body)
		}
	}
}

func (a *view) cancelApproval(id string) {
	for i, pa := range a.Overlays.Approvals {
		if pa.Req.ID == id {
			pa.SettleOnce.Do(func() {
				pa.Answering = true
				if pa.OnDismiss != nil {
					pa.OnDismiss()
				}
			})
			a.Overlays.Approvals = append(a.Overlays.Approvals[:i], a.Overlays.Approvals[i+1:]...)
			clearPaneCollapsedApproval(a.App, id)
			if a.RT != nil && a.RT.Plugins != nil {
				a.RT.Plugins.CleanupRequestCard(id)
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
	for i, pa := range a.Overlays.Approvals {
		if pa.Req.ID == id {
			settled := false
			pa.SettleOnce.Do(func() {
				pa.Answering = true
				settled = true
			})
			if !settled {
				return
			}
			a.Overlays.Approvals = append(a.Overlays.Approvals[:i], a.Overlays.Approvals[i+1:]...)
			clearPaneCollapsedApproval(a.App, id)
			if a.RT != nil && a.RT.Plugins != nil {
				a.RT.Plugins.CleanupRequestCard(id)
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
	for _, pa := range a.Overlays.Approvals {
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
	for _, pa := range a.Overlays.Approvals {
		if pa.Req.CallID == callID {
			return true
		}
	}
	return false
}

func (a *view) hasPendingApprovalForCurrent() bool {
	for _, pa := range a.Overlays.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == a.CurrentID {
			return true
		}
	}
	return false
}

// pendingPlanApprovalForSession 仅在指定会话待处理队首即为计划审批卡时返回该卡片及后续排队数。
func (a *view) pendingPlanApprovalForSession(sessionID string) (*state.PendingApproval, int) {
	if a == nil || len(a.Overlays.Approvals) == 0 {
		return nil, 0
	}
	var head *state.PendingApproval
	count := 0
	for _, pa := range a.Overlays.Approvals {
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

// buildApprovalBannerFor 按目标窗格会话隔离渲染审批/问答卡，并排除全部可见窗格会话防双屏误报「其他会话待审批」。
func (a *view) buildApprovalBannerFor(c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	if len(a.Overlays.Approvals) == 0 {
		return
	}
	m := locales.In(c.Locale())
	sid := paneSessionID(a.App, cp)
	isActive := a.IsActivePane(cp)
	current, other := collectPaneApprovals(a.App, cp, sid, isActive)

	if len(current) == 0 && other != nil && isActive && (cp == nil || !cp.IsChild()) {
		jumpSID := approvalJumpTarget(a.App, other.Req.SessionID)
		title := ""
		if a.host.SessionTitleByID != nil {
			title = a.host.SessionTitleByID(jumpSID)
		}
		p.Motion(
			ui.Row(paneKey(cp, c, "approval-other-banner")).FillWidth().Padding(8, 12).Gap(8).Radius(p.RCard).
				Background(p.Float).Border(1, p.Line).AlignItems(ui.Center),
			anim.PlumeCollapseTransition(),
		).Children(func() {
			ui.Icon(c, icons.TriangleAlert).Size(15, 15).TextColor(p.Accent).Shrink(0)
			ui.Text(c, m.ApprovalOtherSessionBanner(title, other.Req.Title)).
				FontSize(13).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			kit.SmallPillButton(c, paneScopedKey(cp, "approval-jump"), m.ApprovalJumpButton(), p, false, func() {
				if a.host.OpenSession != nil {
					a.host.OpenSession(jumpSID)
				}
			})
		})
		return
	}
	if len(current) == 0 {
		return
	}

	pa := current[0]
	extraCount := len(current) - 1
	srcLabel := approvalSourceLabel(a.App, sid, pa.Req.SessionID)
	if pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil {
		// 对齐 Electron（place: "transcript"）：当前会话已有消息流时由 buildTranscript 在末尾左对齐渲染，不压在输入框上方。
		if v := a.ViewForPane(cp); v != nil && len(v.Messages) > 0 {
			return
		}
	}
	if a.tryBuildPluginRequestCard(c, cp, pa, srcLabel, extraCount, p) {
		return
	}
	if pa.Kind == statewf.RequestKindQuestion && pa.AskPayload != nil {
		if srcLabel != "" {
			ui.Column(paneKey(cp, c, "approval-ask-bubbled-"+pa.Req.ID)).FillWidth().Gap(4).Children(func() {
				buildApprovalSourceBadge(c, paneScopedKey(cp, "approval-src-"+pa.Req.ID), srcLabel, p)
				a.buildAskUserCardFor(c, cp, pa, extraCount, p)
			})
			return
		}
		a.buildAskUserCardFor(c, cp, pa, extraCount, p)
		return
	}
	if pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil {
		a.buildPlanApprovalCardFor(c, cp, pa, extraCount, p)
		return
	}
	req := pa.Req
	collapsedPtr := paneCollapsedApprovalPtr(a.App, cp)
	collapsed := *collapsedPtr == req.ID
	kindLabel := approvalKindLabelFor(m, req.ToolName)

	expiryText := approvalExpiryText(c, m, pa.ExpiresAt)

	card := ui.Column(paneKey(cp, c, "approval-card-"+req.ID))
	styleComposerFloatCard(card, p, m.ApprovalDialogLabel(req.Title))
	reduced := a.ReduceMotion(c)

	card.Children(func() {
		toggleLabel := m.ApprovalCollapseCard()
		if collapsed {
			toggleLabel = m.ApprovalExpandCard()
		}
		hdr := ui.ButtonBase(paneKey(cp, c, "approval-head-"+req.ID)).FillWidth().
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(toggleLabel).Tooltip(req.Title).Expanded(!collapsed)
		if collapsed {
			hdr.Padding(9, 16)
		} else {
			hdr.Padding(10, 14, 4, 16)
		}
		caretCol := anim.ChevronHoverColor(p, hdr, "approval-chev-col", hdr.Hovered(), p.InkFaint, p.Ink)
		hdr.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if badge := approvalLeadingBadge(req); badge != nil {
					renderColoredBadge(c, badge, 16, p.DarkMix)
				} else {
					ui.Icon(c, icons.ShieldAlert).Size(15, 15).TextColor(p.Icon).Shrink(0)
				}
				ui.Text(c, req.Title).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).LineHeight(1.35).
					TextColor(p.Ink).MaxLines(2).Grow(1).MinWidth(0)
				if srcLabel != "" {
					buildApprovalSourceBadge(c, paneScopedKey(cp, "approval-src-"+req.ID), srcLabel, p)
				}
				if kindLabel != "" {
					ui.Text(c, kindLabel).FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine().Shrink(0)
				}
				if expiryText != "" {
					ui.Text(c, expiryText).FontSize(theme.FontLabel).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				if extraCount > 0 {
					ui.Text(c, fmt.Sprintf("+%d", extraCount)).FontSize(theme.FontLabel).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				ui.Box(c).Size(22, 22).Center().Shrink(0).Children(func() {
					anim.RotatingChevron(c, !collapsed, 13, caretCol, 0, reduced)
				})
			})
		})
		hdr.OnClick(func() {
			if *collapsedPtr == req.ID {
				*collapsedPtr = ""
			} else {
				*collapsedPtr = req.ID
			}
		})

		anim.PlumeCollapsibleBlock(c, paneScopedKey(cp, "approval-collapse-"+req.ID), !collapsed, reduced, func() {
			anim.NativeScroll(c, p, paneScopedKey(cp, "approval-body-scroll-"+req.ID), nil, anim.NativeScrollOptions{MaxHeight: 220, GuardNested: true, Reduced: reduced, TopInset: 2, BottomInset: 2}, func() {
				ui.Column(c).FillWidth().Padding(2, 16, 6, 16).Gap(6).Children(func() {
					if sum := strings.TrimSpace(req.Summary); sum != "" && sum != strings.TrimSpace(req.Title) && sum != strings.TrimSpace(req.Reason) && !strings.Contains(req.Reason, sum) {
						ui.Text(c, sum).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
					}
					if req.Reason != "" && strings.TrimSpace(req.Reason) != strings.TrimSpace(req.Detail) {
						ui.Text(c, req.Reason).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
					}
					if pa.DiffState != nil {
						pa.DiffState.Indicators = a.Prefs.DiffIndicators()
						pa.DiffState.Theme = chatmd.PlumeEditorTheme(a.App, p, p.Shell)
						pa.DiffState.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)}
						pa.DiffState.LineHeight = a.Prefs.CodeLineHeightValue()
						diffBox := ui.Box(paneKey(cp, c, "approval-diffbox-"+req.ID)).FillWidth().Radius(p.RBtn).
							Background(pa.DiffState.Theme.Background).Clip()
						if !pa.DiffFits {
							diffBox.Height(200)
						} else {
							diffBox.MaxHeight(210)
						}
						diffBox.Children(func() {
							dv := editor.DiffView(paneKey(cp, c, "approval-diff-"+req.ID), pa.DiffState).FillWidth()
							if !pa.DiffFits {
								dv.FillHeight()
							}
						})
					} else if req.Detail != "" {
						if req.ToolName == "bash" {
							a.buildCommandCodeBox(c, paneScopedKey(cp, "approval-cmd-"+req.ID), req.Detail, &pa.CopiedUntil, true, p)
						} else if strings.HasPrefix(strings.TrimSpace(req.Detail), "{") || strings.HasPrefix(strings.TrimSpace(req.Detail), "[") {
							a.buildJSONCodeBox(c, paneScopedKey(cp, "approval-json-"+req.ID), json.RawMessage(req.Detail), true, p)
						} else {
							ui.Box(paneKey(cp, c, "approval-detail-"+req.ID)).FillWidth().Padding(7, 10).
								Radius(p.RBtn).Background(p.Card).Children(func() {
								ui.Text(c, strings.TrimSpace(req.Detail)).Font(a.ResolvedCodeFont()).
									FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted).Selectable()
							})
						}
					}
				})
			})

			// 零顶分隔线，底部按钮与下方输入框 28px 工具栏保持一致紧凑比例。
			reqID := req.ID
			refocus := func() {
				if !a.hasPendingApprovalForSession(sid) && len(a.Overlays.Approvals) == 0 {
					focusPaneComposerInput(a.App, c, cp)
				} else if sid != "" && !a.hasPendingApprovalForSession(sid) {
					focusPaneComposerInput(a.App, c, cp)
				}
			}
			ui.Row(c).FillWidth().Padding(4, 16, 10, 16).Gap(6).AlignItems(ui.Center).Children(func() {
				a.approvalButton(c, paneScopedKey(cp, "approve-deny-"+reqID), icons.Close, nil, m.ApprovalDeny(), "", kit.ActionToneSoft, pa.Answering, p, func() {
					a.resolveApproval(reqID, agent.DecisionDeny)
					refocus()
				})
				ui.Spacer(c)
				// 插件代管会话（Steward）期间严禁沉淀永久白名单（「以后不再问」）。
				if req.AllowAlways && !a.IsStewardActiveNow() {
					alwaysTip := m.ApprovalAllowAlwaysTooltip()
					if req.Subject != "" {
						alwaysTip = m.ApprovalAllowAlwaysSubjectTooltip(req.Subject)
					}
					a.approvalButton(c, paneScopedKey(cp, "approve-always-"+reqID), icons.ShieldCheck, nil, m.ApprovalAllowAlways(), alwaysTip, kit.ActionToneOutline, pa.Answering, p, func() {
						a.resolveApproval(reqID, agent.DecisionAlwaysAllow)
						refocus()
					})
				}
				a.approvalButton(c, paneScopedKey(cp, "approve-once-"+reqID), icons.Check, nil, m.ApprovalAllowOnce(), "", kit.ActionTonePrimary, pa.Answering, p, func() {
					a.resolveApproval(reqID, agent.DecisionAllowOnce)
					refocus()
				})
			})
		})
	})
}

// styleComposerFloatCard 统一输入框上方悬浮审批/问答卡的圆角、柔和描边、轻投影与毛玻璃材质。
func styleComposerFloatCard(card ui.Element, p theme.Palette, label string) {
	d := p.DarkMix
	borderCol := p.Ink.Alpha(theme.Lerp(0.11, 0.15, d))
	card.FillWidth().Radius(p.RDialog).Border(1, borderCol).Clip().
		Role(ui.RoleDialog).Label(label).
		Shadow(0, 2, 8, -2, ui.RGBA(0, 0, 0, theme.Lerp(0.06, 0.28, d))).
		Shadow(0, 8, 24, -8, ui.RGBA(0, 0, 0, theme.Lerp(0.09, 0.40, d)))
	p.Motion(card, anim.PlumeCollapseTransition())
	glassTint := p.Float.Alpha(0.96)
	card.Draw(func(painter *ui.Painter, r ui.Rect) {
		kit.DrawFrostedSurface(painter, r, 14, glassTint, p.Float, p.RDialog)
	})
}

func approvalLeadingBadge(req agent.ApprovalRequest) *icons.BrandBadge {
	for _, raw := range []string{req.Detail, req.Title, req.Subject} {
		for _, u := range extractURLsFromText(raw, 2) {
			if b := icons.ResolveBrandBadgeForHost(u); b != nil {
				return b
			}
		}
	}
	if req.ToolName != "" {
		return icons.ResolveColoredToolBadge(req.ToolName, req.Detail, req.Subject, req.Title)
	}
	return nil
}

func (a *view) approvalButton(c *ui.Context, key string, icon, trailing *ui.SVG, label, tip string, tone kit.ActionButtonTone, disabled bool, p theme.Palette, onClick func()) {
	kit.ActionButton(c, p, kit.ActionButtonSpec{
		Key: key, Label: label, Tooltip: tip, Icon: icon, TrailingIcon: trailing,
		IconSize: 12.5, Tone: tone, Size: kit.ActionSizeMD, Pill: true,
		FontWeight: theme.WeightMedium, Disabled: disabled, OnClick: onClick,
	})
}
