// panel_state.go 管理原生内置浏览器面板的单挂载实例状态、宿主直连快照采样、
// 多 Agent 非抢焦视角、地址栏保焦策略、访问历史去重与休眠标签唤醒去重（纯 UI 线程零锁）。
package browser

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/extensions/browserdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/tokens/theme"
)

type panelHistoryEntry struct {
	Title string
	URL   string
}

type browserPanelSnap struct {
	tabs                []WebTab
	activeTab           *WebTab
	curURL              string
	curTitle            string
	curVP               browserdata.ViewportSpec
	agentLock           browserdata.AgentLockState
	activeTabLock       browserdata.AgentLockState
	activeAgentCount    int
	approvals           []Approval
	wall                *browserdata.WallResult
	inspectActive       bool
	inspect             *InspectCard
	canBack             bool
	canFwd              bool
	loading             bool
	loaded              bool
	sleeping            bool
	creating            bool
	crashed             bool
	loadErr             string
	loadErrURL          string
	redirectLoopBlocked bool
	hasLiveWebView      bool
	certErr             *CertError
	authPrompt          *AuthPrompt
	permPrompt          *PermissionPrompt
	notice              string
	lastErr             string
	mountSeq            uint64
}

type browserPanelState struct {
	app         *state.App
	host        *Host
	ref         statewf.PanelTabRef
	tab         *TabState
	ctx         *ui.Context
	r           ui.Reader[theme.Palette]
	kp          string
	shownReader ui.Reader[bool]
	widthReader ui.Reader[float32]
	heightRead  ui.Reader[float32]
	disposed    bool

	// 细粒度响应式信号：拆分面板/宿主局部/检视/弹层/聚焦更新域，防止收藏或网页加载重建地址栏。
	panelRev   *ui.Signal[uint64]
	localRev   *ui.Signal[uint64]
	inspectRev *ui.Signal[uint64]
	overlayRev *ui.Signal[uint64]
	focusRev   *ui.Signal[uint64]

	addrDraftSig *ui.Signal[string]
	addrDirtySig *ui.Signal[bool]
	vpCustomWSig *ui.Signal[string]
	vpCustomHSig *ui.Signal[string]
	authUserSig  *ui.Signal[string]
	authPassSig  *ui.Signal[string]

	addrEl         *ui.Element
	emptyAddrEl    *ui.Element
	viewportAnchor ui.Element
	moreAnchor     ui.Element

	startPage *startPageController

	addrFocused     bool
	pendingNewTab   bool
	addrDirty       bool
	awaitingNavSync bool
	userPinnedLocal bool
	lastSyncedTabID string
	lastSyncedURL   string

	viewportMenuOpen bool
	moreMenuOpen     bool
	lastErr          string
	cwd              string
	wakingTabs       map[string]bool
	history          []panelHistoryEntry
	localSnap        PanelSnapshot
}

func newBrowserPanelState(
	a *state.App,
	h *Host,
	ref statewf.PanelTabRef,
	opts PaneOptions,
	ctx *ui.Context,
	r ui.Reader[theme.Palette],
) *browserPanelState {
	host := h.orEmpty()
	tab := host.ensureTab(ref)

	st := &browserPanelState{
		app:           a,
		host:          host,
		ref:           ref,
		tab:           tab,
		ctx:           ctx,
		r:             r,
		kp:            panelScopedKey(ref),
		shownReader:   opts.Shown,
		widthReader:   opts.Width,
		heightRead:    opts.Height,
		panelRev:      ui.NewSignal[uint64](0),
		localRev:      ui.NewSignal[uint64](0),
		inspectRev:    ui.NewSignal[uint64](0),
		overlayRev:    ui.NewSignal[uint64](0),
		focusRev:      ui.NewSignal[uint64](0),
		addrDraftSig:  ui.NewSignal(""),
		addrDirtySig:  ui.NewSignal(false),
		vpCustomWSig:  ui.NewSignal("1280"),
		vpCustomHSig:  ui.NewSignal("800"),
		authUserSig:   ui.NewSignal(""),
		authPassSig:   ui.NewSignal(""),
		addrEl:        new(ui.Element),
		emptyAddrEl:   new(ui.Element),
		addrFocused:   tab.AutoFocusAddr,
		pendingNewTab: tab.PendingNewTab,
		wakingTabs:    make(map[string]bool),
	}
	tab.AutoFocusAddr = false
	tab.PendingNewTab = false

	st.startPage = newStartPageController(host.StartPage, func(raw string) {
		st.consumePendingNewTab()
		st.navigateFromOmnibox(raw, true)
	})
	st.pullHostSnapshot()
	if active := st.resolveActiveTab(); active != nil {
		if !st.pendingNewTab {
			st.addrDraftSig = ui.NewSignal(active.URL)
			st.lastSyncedTabID = active.ID
			st.lastSyncedURL = active.URL
			vp := browserdata.NormalizeViewport(active.Viewport)
			if vp.Width > 0 {
				st.vpCustomWSig = ui.NewSignal(strconv.Itoa(vp.Width))
			}
			if vp.Height > 0 {
				st.vpCustomHSig = ui.NewSignal(strconv.Itoa(vp.Height))
			}
		}
	}
	return st
}

func (st *browserPanelState) sessionID() string {
	if sid := strings.TrimSpace(st.tab.Owner.SessionID); sid != "" {
		return sid
	}
	if sid := strings.TrimSpace(st.ref.Owner.SessionID); sid != "" {
		return sid
	}
	if st.app != nil {
		return strings.TrimSpace(st.app.PanelSessionID())
	}
	return ""
}

func (st *browserPanelState) postUI(fn func()) {
	if st.disposed || fn == nil {
		return
	}
	if st.ctx != nil {
		st.ctx.Post(func() {
			if !st.disposed {
				fn()
			}
		})
		return
	}
	fn()
}

func (st *browserPanelState) bumpSig(sig *ui.Signal[uint64]) {
	if st != nil && !st.disposed && sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

func (st *browserPanelState) bumpPanel()   { st.bumpSig(st.panelRev) }
func (st *browserPanelState) bumpLocal()   { st.bumpSig(st.localRev) }
func (st *browserPanelState) bumpInspect() { st.bumpSig(st.inspectRev) }
func (st *browserPanelState) bumpOverlay() { st.bumpSig(st.overlayRev) }
func (st *browserPanelState) bumpFocus()   { st.bumpSig(st.focusRev) }

func (st *browserPanelState) readShown() bool {
	if st.shownReader != nil {
		return st.shownReader.Get()
	}
	return st.tab.Visible
}

func (st *browserPanelState) peekShown() bool {
	if st.shownReader != nil {
		return ui.Untrack(st.shownReader.Get)
	}
	return st.tab.Visible
}

func (st *browserPanelState) readWidth() float32 {
	if st.widthReader != nil {
		return st.widthReader.Get()
	}
	if st.ctx != nil {
		return st.ctx.Size().Get().Width
	}
	return 0
}

func (st *browserPanelState) peekWidth() int {
	v := ui.Untrack(st.readWidth)
	if v <= 0 {
		return 0
	}
	return int(v)
}

func (st *browserPanelState) peekHeight() int {
	var v float32
	if st.heightRead != nil {
		v = ui.Untrack(st.heightRead.Get)
	} else if st.ctx != nil {
		v = ui.Untrack(func() float32 { return st.ctx.Size().Get().Height })
	}
	if v <= 0 {
		return 0
	}
	return int(v)
}

func (st *browserPanelState) isUserPinned() bool {
	if st.host.UserPinnedTab != nil {
		return st.host.UserPinnedTab(st.tab.ID, st.sessionID())
	}
	return st.userPinnedLocal
}

func (st *browserPanelState) setUserPinned(pinned bool) {
	st.userPinnedLocal = pinned
	if st.host.SetUserPinnedTab != nil {
		st.host.SetUserPinnedTab(st.tab.ID, st.sessionID(), pinned)
	}
}

func (st *browserPanelState) isFocused() bool {
	if st.host.Focused != nil {
		return st.host.Focused(st.tab.ID)
	}
	return !st.localSnap.Blurred
}

func (st *browserPanelState) isLocked() bool {
	snap := st.samplePanelSnap()
	return snap.activeTabLock.Locked || (snap.activeTab == nil && snap.agentLock.Locked)
}

func (st *browserPanelState) setAddrDirty(dirty bool) {
	if st == nil {
		return
	}
	st.addrDirty = dirty
	if !st.disposed && st.addrDirtySig != nil && st.addrDirtySig.Peek() != dirty {
		st.addrDirtySig.Set(dirty)
	}
}

func (st *browserPanelState) blurAddrInput() {
	if st == nil || st.disposed || st.ctx == nil {
		return
	}
	if st.addrEl != nil && st.addrEl.Valid() && ui.Untrack(st.addrEl.Focused) {
		st.ctx.Blur()
	}
}

func (st *browserPanelState) isAddrEditing() bool {
	if st.addrDirty || st.pendingNewTab {
		return true
	}
	if st.addrEl != nil && st.addrEl.Valid() && ui.Untrack(st.addrEl.Focused) {
		return true
	}
	if st.emptyAddrEl != nil && st.emptyAddrEl.Valid() && ui.Untrack(st.emptyAddrEl.Focused) {
		return true
	}
	return false
}

func (st *browserPanelState) pullHostSnapshot() {
	if st.host.Snapshot == nil {
		return
	}
	ls := st.host.Snapshot(st.tab.ID, st.sessionID())
	st.localSnap = ls
	if ls.CWD != "" {
		st.cwd = strings.TrimSpace(ls.CWD)
	}
	for _, t := range ls.Tabs {
		if t.Loaded && !t.Sleeping {
			delete(st.wakingTabs, t.ID)
		}
		st.recordHistory(t.Title, t.URL)
	}
	if active := st.resolveActiveTabFrom(ls.Tabs, ls.ActiveTabID, ls.AgentLock, ls.ActiveAgentCount); active != nil {
		st.tab.ActiveWebID = active.ID
		st.tab.Title = panelTabTitle(*active)
	} else {
		st.tab.ActiveWebID = ""
	}
}

func (st *browserPanelState) refreshFromHost() {
	if st.disposed {
		return
	}
	prevInspectActive := st.localSnap.InspectActive
	prevInspect := st.localSnap.Inspect
	st.pullHostSnapshot()
	if prevInspectActive != st.localSnap.InspectActive || !panelInspectEqual(prevInspect, st.localSnap.Inspect) {
		st.bumpInspect()
	}
	st.bumpLocal()
	st.ensureDormantActiveTabWakeup()
}

func (st *browserPanelState) resolveTabLock(active *WebTab, agg browserdata.AgentLockState) browserdata.AgentLockState {
	if active == nil {
		if agg.Locked && strings.TrimSpace(agg.TabID) == "" {
			return agg
		}
		return browserdata.AgentLockState{}
	}
	if len(active.ActiveAgents) > 0 {
		lead := active.ActiveAgents[0]
		queued := 0
		for _, ag := range active.ActiveAgents {
			if ag.Phase == browserdata.LockPhaseQueued {
				queued++
			}
		}
		return browserdata.AgentLockState{
			Locked:      true,
			Phase:       lead.Phase,
			TabID:       active.ID,
			AgentID:     lead.AgentID,
			AgentLabel:  lead.AgentLabel,
			ColorIndex:  lead.ColorIndex,
			ActionLabel: lead.ActionLabel,
			StepIndex:   lead.StepIndex,
			StepTotal:   lead.StepTotal,
			ActiveCount: len(active.ActiveAgents),
			QueuedCount: queued,
		}
	}
	if agg.Locked && (strings.TrimSpace(agg.TabID) == "" || agg.TabID == active.ID) {
		return agg
	}
	return browserdata.AgentLockState{}
}

func countActiveAgents(tabs []WebTab, agg browserdata.AgentLockState) int {
	seen := map[string]struct{}{}
	for _, t := range tabs {
		for _, ag := range t.ActiveAgents {
			if id := strings.TrimSpace(ag.AgentID); id != "" {
				seen[id] = struct{}{}
			}
		}
	}
	n := max(len(seen), agg.ActiveCount)
	if n > 0 {
		return n
	}
	if agg.Locked {
		return 1
	}
	return 0
}

func (st *browserPanelState) resolveActiveTabFrom(
	tabs []WebTab,
	preferredID string,
	lock browserdata.AgentLockState,
	activeAgentCount int,
) *WebTab {
	if len(tabs) == 0 {
		return nil
	}
	if !lock.Locked && activeAgentCount == 0 {
		st.setUserPinned(false)
	}
	// 仅在用户未手动切页且单 Agent 独占时跟随 Agent 正在操作的标签，多 Agent 并发或用户手动切页时绝不抢焦。
	if lock.Locked && strings.TrimSpace(lock.TabID) != "" && !st.isUserPinned() && activeAgentCount <= 1 {
		for i := range tabs {
			if tabs[i].ID == lock.TabID {
				cp := tabs[i]
				return &cp
			}
		}
	}
	if want := strings.TrimSpace(preferredID); want != "" {
		for i := range tabs {
			if tabs[i].ID == want {
				cp := tabs[i]
				return &cp
			}
		}
	}
	for i := range tabs {
		if tabs[i].ActiveForUser {
			cp := tabs[i]
			return &cp
		}
	}
	cp := tabs[0]
	return &cp
}

func (st *browserPanelState) resolveActiveTab() *WebTab {
	ls := st.localSnap
	agCount := ls.ActiveAgentCount
	if agCount == 0 {
		agCount = countActiveAgents(ls.Tabs, ls.AgentLock)
	}
	return st.resolveActiveTabFrom(ls.Tabs, ls.ActiveTabID, ls.AgentLock, agCount)
}

func (st *browserPanelState) activeWebTabID() string {
	if t := st.resolveActiveTab(); t != nil {
		return t.ID
	}
	return strings.TrimSpace(st.localSnap.ActiveTabID)
}

func (st *browserPanelState) samplePanelSnap() *browserPanelSnap {
	ls := st.localSnap
	agCount := ls.ActiveAgentCount
	if agCount == 0 {
		agCount = countActiveAgents(ls.Tabs, ls.AgentLock)
	}
	active := st.resolveActiveTabFrom(ls.Tabs, ls.ActiveTabID, ls.AgentLock, agCount)
	activeLock := ls.ActiveTabLock
	if active != nil && activeLock.TabID != active.ID {
		activeLock = st.resolveTabLock(active, ls.AgentLock)
	}
	snap := &browserPanelSnap{
		tabs:                append([]WebTab(nil), ls.Tabs...),
		activeTab:           active,
		agentLock:           ls.AgentLock,
		activeTabLock:       activeLock,
		activeAgentCount:    agCount,
		approvals:           append([]Approval(nil), ls.Approvals...),
		wall:                ls.Wall,
		inspectActive:       ls.InspectActive,
		inspect:             ls.Inspect,
		crashed:             ls.Crashed,
		loadErr:             ls.LoadErr,
		loadErrURL:          ls.LoadErrURL,
		redirectLoopBlocked: ls.RedirectLoopBlocked,
		hasLiveWebView:      ls.HasLiveWebView,
		certErr:             ls.CertErr,
		authPrompt:          ls.AuthPrompt,
		permPrompt:          ls.PermPrompt,
		notice:              strings.TrimSpace(ls.Notice),
		lastErr:             strings.TrimSpace(st.lastErr),
		mountSeq:            st.tab.MountSeq,
	}
	if active != nil {
		snap.curURL = active.URL
		snap.curTitle = active.Title
		snap.curVP = browserdata.NormalizeViewport(active.Viewport)
		snap.canBack = active.CanGoBack
		snap.canFwd = active.CanGoForward
		snap.loading = active.Loading
		snap.loaded = active.Loaded
		snap.sleeping = active.Sleeping
		snap.creating = active.Creating
		if active.IsCrashed {
			snap.crashed = true
		}
		if !snap.hasLiveWebView && st.host.BuildViewportStack == nil && st.host.BuildViewport != nil {
			wvAvail := st.host.WebViewAvailable == nil || st.host.WebViewAvailable()
			snap.hasLiveWebView = wvAvail && snap.loaded && !snap.crashed && snap.loadErr == ""
		}
	} else {
		snap.curVP = browserdata.NormalizeViewport(browserdata.ViewportSpec{})
	}
	return snap
}

func (st *browserPanelState) syncCustomViewportDraft(vp browserdata.ViewportSpec) {
	norm := browserdata.NormalizeViewport(vp)
	w, h := norm.Width, norm.Height
	if w <= 0 {
		w = 1280
	}
	if h <= 0 {
		h = 800
	}
	st.vpCustomWSig.Set(strconv.Itoa(w))
	st.vpCustomHSig.Set(strconv.Itoa(h))
}

func (st *browserPanelState) startNewBlankTab() {
	if st.disposed || st.isLocked() {
		return
	}
	st.pendingNewTab = true
	st.setAddrDirty(true)
	st.addrFocused = true
	st.setUserPinned(true)
	if st.addrDraftSig.Peek() != "" {
		st.addrDraftSig.Set("")
	}
	st.bumpFocus()
}

func (st *browserPanelState) consumePendingNewTab() bool {
	openNew := st.pendingNewTab
	st.pendingNewTab = false
	return openNew
}

func panelInspectEqual(a, b *InspectCard) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.TabID == b.TabID &&
		a.URL == b.URL &&
		a.Selector == b.Selector &&
		a.Tag == b.Tag &&
		panelFormatInspectDimensions(a.Styles) == panelFormatInspectDimensions(b.Styles)
}
