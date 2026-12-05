// actions.go 实现双会话分屏的开启、切焦、关闭、开关动作以及与 a.Panes / SessionPanelState 的同步联动。
package splitview

import (
	"errors"
	"sort"

	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	splitdomain "plume/internal/plugin/builtin/splitview"
)

// OpenSplit 在另一侧打开目标会话并同步更新 a.Panes 与右侧面板态；窗口宽 < 760px 时弹警告 Toast 拒绝分屏。
func (p *Plugin) OpenSplit(c *ui.Context, sessionID string) bool {
	if !p.enabled.Load() || p.app == nil || sessionID == "" {
		return false
	}
	a := p.app
	winW := p.windowWidth(c)
	if winW <= 0 {
		// 非渲染测试尚未记录窗口宽度时，默认按宽屏基线执行；若显式传入或记录窄宽则严格触发 < 760px 拦截。
		winW = splitdomain.MinSplitStageWidth
	}

	res := p.ctrl.OpenSplit(a.CurrentID, sessionID, winW)
	if errors.Is(res.Err, splitdomain.ErrTooNarrow) {
		a.PushToast(ui.Toast{Title: p.messages(c).SplitTooNarrow(), Type: "warning"})
		return false
	}
	if res.Err != nil {
		return false
	}

	a.CloseTransientPopovers()
	switch res.Action {
	case splitdomain.ActionFocus:
		p.syncPanesFromController()
		return true
	case splitdomain.ActionSwapFocus:
		p.switchFocusedSession(res.NextCurrentID, res.State.FocusedSide, false, "")
		return true
	case splitdomain.ActionCollapse:
		closedPane := pane.SecondaryID
		if res.State.FocusedSide == splitdomain.SideRight {
			closedPane = pane.PrimaryID
		}
		p.switchFocusedSession(res.NextCurrentID, res.State.FocusedSide, true, closedPane)
		return true
	case splitdomain.ActionOpen:
		if a.Bus.ShowSession != nil {
			a.Bus.ShowSession(sessionID)
		}
		if a.Bus.SetSessionActivity != nil {
			a.Bus.SetSessionActivity(sessionID, state.ActivityNone)
		}
		if res.NextCurrentID != a.CurrentID {
			p.switchFocusedSession(res.NextCurrentID, res.State.FocusedSide, false, "")
		} else {
			snap := p.captureDraftSnapshot()
			p.syncPanesFromController()
			p.restoreDraftsAfterTransition(snap)
		}
		return true
	default:
		return false
	}
}

// FocusPane 将焦点同步切换至目标窗格（接受 "left"/"right" 或 "primary"/"secondary"），
// 按「保存旧面板态 → 切换 CurrentID 与 ActivePane → 恢复新面板态 → 刷新工作区与广播 pane.focus_changed」顺序执行，绝不销毁后台终端 PTY。
func (p *Plugin) FocusPane(_ *ui.Context, paneID string) bool {
	if !p.enabled.Load() || p.app == nil || !p.ctrl.Active() {
		return false
	}
	targetSide, ok := parseSideFromPaneID(paneID)
	if !ok {
		return false
	}
	st := p.ctrl.State()
	if targetSide == st.FocusedSide {
		p.syncPanesFromController()
		return false
	}

	a := p.app
	res := p.ctrl.SelectSession(a.CurrentID, st.OtherSessionID)
	switch res.Action {
	case splitdomain.ActionSwapFocus:
		a.CloseTransientPopovers()
		p.switchFocusedSession(res.NextCurrentID, res.State.FocusedSide, false, "")
		return true
	case splitdomain.ActionCollapse:
		a.CloseTransientPopovers()
		closedPane := pane.SecondaryID
		if res.State.FocusedSide == splitdomain.SideRight {
			closedPane = pane.PrimaryID
		}
		p.switchFocusedSession(res.NextCurrentID, res.State.FocusedSide, true, closedPane)
		return true
	default:
		return false
	}
}

// CloseScreen 关闭包含 sessionID 的分屏并退回单屏：关非焦点屏保留焦点屏，关焦点屏将另一屏扶正。
func (p *Plugin) CloseScreen(_ *ui.Context, sessionID string) bool {
	if !p.enabled.Load() || p.app == nil || !p.ctrl.Active() {
		return false
	}
	a := p.app
	res := p.ctrl.CloseScreen(a.CurrentID, sessionID)
	if res.Action != splitdomain.ActionClose {
		return false
	}

	a.CloseTransientPopovers()
	p.drag.reset()
	closedPane := pane.SecondaryID
	if res.SurvivingPaneID == splitdomain.PaneRightID {
		closedPane = pane.PrimaryID
	}

	if res.ClosedFocused && res.NextCurrentID != a.CurrentID {
		p.switchFocusedSession(res.NextCurrentID, splitdomain.SideLeft, true, closedPane)
		return true
	}

	snap := p.captureDraftSnapshot()
	mgr := a.EnsurePanes()
	if mgr != nil && mgr.IsSplit() {
		mgr.ClosePane(closedPane)
	}
	if mgr != nil && mgr.Primary != nil {
		mgr.Primary.SessionID = a.CurrentID
		mgr.ActiveID = mgr.Primary.ID
	}
	p.restoreDraftsAfterTransition(snap)
	return true
}

// ToggleSplit 开关分屏：已分屏时关闭非焦点屏；未分屏时自动挑选最近活跃的另一未归档会话打开分屏。
func (p *Plugin) ToggleSplit(c *ui.Context) bool {
	if !p.enabled.Load() || p.app == nil {
		return false
	}
	if p.ctrl.Active() {
		return p.CloseScreen(c, p.ctrl.State().OtherSessionID)
	}
	fallback := p.pickFallbackSessionID()
	if fallback == "" {
		p.app.PushToast(ui.Toast{Title: p.messages(c).SplitNoOtherSession(), Type: "warning"})
		return false
	}
	return p.OpenSplit(c, fallback)
}

// FocusOther 在左右分屏之间互切焦点。
func (p *Plugin) FocusOther(c *ui.Context) bool {
	if !p.enabled.Load() || !p.ctrl.Active() {
		return false
	}
	return p.FocusPane(c, p.ctrl.State().OtherSide.PaneID())
}

// switchFocusedSession 执行焦点切换并完整保留双屏各自的常驻会话面板态（不销毁任何后台终端 PTY）。
func (p *Plugin) switchFocusedSession(nextSessionID string, focusedSide splitdomain.Side, collapse bool, closedPaneID string) {
	a := p.app
	if a == nil {
		return
	}
	snap := p.captureDraftSnapshot()
	deskwin.SaveCurrentSessionPanelState(a)

	a.CurrentID = nextSessionID
	if collapse {
		mgr := a.EnsurePanes()
		if mgr != nil && mgr.IsSplit() && closedPaneID != "" {
			mgr.ClosePane(closedPaneID)
		}
		if mgr != nil && mgr.Primary != nil {
			mgr.Primary.SessionID = nextSessionID
			mgr.ActiveID = mgr.Primary.ID
		}
	} else {
		p.syncPanesFromController()
	}

	if a.Bus.ShowSession != nil {
		a.Bus.ShowSession(nextSessionID)
	}
	p.restoreDraftsAfterTransition(snap)
	deskwin.RestoreSessionPanelState(a, nextSessionID)
	if nextSessionID != "" && a.Bus.SetSessionActivity != nil {
		a.Bus.SetSessionActivity(nextSessionID, state.ActivityNone)
	}
	if a.Bus.SyncSessionModelAndEffortOnSwitch != nil {
		a.Bus.SyncSessionModelAndEffortOnSwitch()
	}
	if a.Bus.OnWorkspaceChanged != nil {
		a.Bus.OnWorkspaceChanged()
	}
	if a.Bus.SyncOpenPanelsWorkspace != nil {
		a.Bus.SyncOpenPanelsWorkspace(false)
	}

	activePaneID := pane.PrimaryID
	if !collapse {
		activePaneID = sideToPaneID(focusedSide)
	}
	p.emitEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventPaneFocusChanged,
		SessionID: nextSessionID,
		PaneID:    activePaneID,
		CWD:       a.SessionCWD(nextSessionID),
	})
}

func (p *Plugin) syncPanesFromController() {
	a := p.app
	if a == nil {
		return
	}
	mgr := a.EnsurePanes()
	if mgr == nil {
		return
	}
	st := p.ctrl.State()
	if !st.Active {
		if mgr.IsSplit() {
			if mgr.ActiveID == pane.SecondaryID {
				mgr.ClosePane(pane.PrimaryID)
			} else {
				mgr.ClosePane(pane.SecondaryID)
			}
		}
		if mgr.Primary != nil {
			mgr.Primary.SessionID = a.CurrentID
			mgr.ActiveID = mgr.Primary.ID
		}
		return
	}

	if mgr.Secondary == nil {
		mgr.Secondary = pane.NewChatPane(pane.SecondaryID, pane.ModeFull)
	}
	if st.OtherSide == splitdomain.SideLeft {
		mgr.Primary.SessionID = st.OtherSessionID
		mgr.Secondary.SessionID = a.CurrentID
		mgr.SetActive(pane.SecondaryID)
	} else {
		mgr.Primary.SessionID = a.CurrentID
		mgr.Secondary.SessionID = st.OtherSessionID
		mgr.SetActive(pane.PrimaryID)
	}
}

func (p *Plugin) pickFallbackSessionID() string {
	a := p.app
	if a == nil || len(a.Sessions) == 0 {
		return ""
	}
	candidates := make([]session.Summary, 0, len(a.Sessions))
	for _, s := range a.Sessions {
		if s.Archived || s.ID == "" || s.ID == a.CurrentID {
			continue
		}
		candidates = append(candidates, s)
	}
	if len(candidates) == 0 {
		return ""
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].UpdatedAt > candidates[j].UpdatedAt
	})
	return candidates[0].ID
}

type splitDraftSnapshot struct {
	wasSplit        bool
	prevCurrentID   string
	prevPrimaryID   string
	prevSecondaryID string
}

// captureDraftSnapshot 在单/双屏形态切换前把当前可见窗格草稿落入 a.Drafts，防止形态转换丢草稿或串回旧草稿。
func (p *Plugin) captureDraftSnapshot() splitDraftSnapshot {
	a := p.app
	if a == nil {
		return splitDraftSnapshot{}
	}
	snap := splitDraftSnapshot{
		wasSplit:      a.Panes.IsSplit(),
		prevCurrentID: a.CurrentID,
	}
	if !snap.wasSplit {
		saveDraftState(a, a.CurrentID, &a.ComposerDraftState)
		return snap
	}
	if a.Panes.Primary != nil {
		snap.prevPrimaryID = a.Panes.Primary.SessionID
		saveDraftState(a, a.Panes.Primary.SessionID, &a.Panes.Primary.Composer.ComposerDraftState)
	}
	if a.Panes.Secondary != nil {
		snap.prevSecondaryID = a.Panes.Secondary.SessionID
		saveDraftState(a, a.Panes.Secondary.SessionID, &a.Panes.Secondary.Composer.ComposerDraftState)
	}
	return snap
}

// restoreDraftsAfterTransition 按形态切换结果将草稿精确迁入目标窗格，同会话原地切焦不覆盖活输入框状态。
func (p *Plugin) restoreDraftsAfterTransition(snap splitDraftSnapshot) {
	a := p.app
	if a == nil {
		return
	}
	if !a.Panes.IsSplit() {
		if snap.wasSplit || a.CurrentID != snap.prevCurrentID {
			if a.Bus.RestoreDraft != nil {
				a.Bus.RestoreDraft(a.CurrentID)
			} else {
				loadDraftState(a, a.CurrentID, &a.ComposerDraftState, &a.InputHistoryCursor)
			}
		}
		return
	}
	if a.Panes.Primary != nil && (!snap.wasSplit || a.Panes.Primary.SessionID != snap.prevPrimaryID) {
		loadDraftState(a, a.Panes.Primary.SessionID, &a.Panes.Primary.Composer.ComposerDraftState, &a.Panes.Primary.Composer.InputHistoryCursor)
	}
	if a.Panes.Secondary != nil && (!snap.wasSplit || a.Panes.Secondary.SessionID != snap.prevSecondaryID) {
		loadDraftState(a, a.Panes.Secondary.SessionID, &a.Panes.Secondary.Composer.ComposerDraftState, &a.Panes.Secondary.Composer.InputHistoryCursor)
	}
}

func saveDraftState(a *state.App, sid string, src *pane.ComposerDraftState) {
	if a == nil || src == nil {
		return
	}
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	if src.Input == "" && len(src.Attachments) == 0 && len(src.Quotes) == 0 {
		delete(a.Drafts, sid)
		if entry := a.SessionUIStore[sid]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
		return
	}
	draft := state.SessionDraft{
		Text:        src.Input,
		Attachments: append([]state.PendingAttachment(nil), src.Attachments...),
		Quotes:      append([]state.DraftQuote(nil), src.Quotes...),
	}
	a.Drafts[sid] = draft
	a.SessionUIEntryFor(sid).Draft = draft
}

func loadDraftState(a *state.App, sid string, dst *pane.ComposerDraftState, histCursor *int) {
	if a == nil || dst == nil {
		return
	}
	if histCursor != nil {
		*histCursor = -1
	}
	dst.InputHistoryBackup = ""
	dst.QuotePreviewID = ""
	dst.AttachmentChips.Reset()
	d, ok := a.Drafts[sid]
	if !ok && a.SessionUIStore != nil {
		if entry := a.SessionUIStore[sid]; entry != nil &&
			(entry.Draft.Text != "" || len(entry.Draft.Attachments) > 0 || len(entry.Draft.Quotes) > 0) {
			d = entry.Draft
			ok = true
		}
	}
	if ok {
		dst.Input = d.Text
		dst.Attachments = append([]state.PendingAttachment(nil), d.Attachments...)
		dst.Quotes = append([]state.DraftQuote(nil), d.Quotes...)
		return
	}
	dst.Input, dst.Attachments, dst.Quotes = "", nil, nil
}
