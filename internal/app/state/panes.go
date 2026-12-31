// panes.go 定义 ComposerUIState、主/子/独立窗格协调、焦点与锚点解析以及 PaneScope 窗格级交互方法。
package state

import (
	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
)

// ComposerUIState 封装窗口级跨窗格共享缓存、主窗格唯一输入框状态容器与多窗格管理器 Panes。
type ComposerUIState struct {
	pane.SharedComposerCaches
	pane.ComposerUIState

	// LastChosenServiceTier 记录用户最近一次在输入框显式选择的速度档位，供空白新会话继承。
	LastChosenServiceTier string
	Panes                 pane.Manager
	VisibleChildPanes     []*pane.ChatPane
	panePlans             map[string]*pane.PlanCardState
}

// DraftPanes 返回持有活输入的舞台、子会话和独立窗格，供附件回填和媒体回收使用。
func (a *App) DraftPanes() []*pane.ChatPane {
	panes := append(a.VisiblePanes(), a.Composer.VisibleChildPanes...)
	for _, sw := range a.SessionWindows {
		if sw != nil && !sw.Closing && sw.Pane != nil {
			panes = append(panes, sw.Pane)
		}
	}
	return panes
}

// EnsurePanes 惰性初始化窗格管理器，将主槽（PanePrimary）永久绑定到 App 唯一输入框容器并在单屏下同步 CurrentID/Stage 尺寸。
func (a *App) EnsurePanes() *pane.Manager {
	if a == nil {
		return nil
	}
	a.Composer.Panes.BindPrimaryComposer(&a.Composer.ComposerUIState)
	a.Composer.Panes.EnsureInit()
	if !a.Composer.Panes.IsSplit() && a.Composer.Panes.Primary != nil {
		a.Composer.Panes.Primary.SessionID = a.CurrentID
		a.Composer.Panes.Primary.StageW = a.ChatSplit.StageW()
		a.Composer.Panes.Primary.StageH = a.ChatSplit.StageH()
	}
	return &a.Composer.Panes
}

// PrimaryPane 返回主窗口主会话槽对应的非空 ChatPane（仅 a == nil 时返回 nil）。
func (a *App) PrimaryPane() *pane.ChatPane {
	if m := a.EnsurePanes(); m != nil {
		return m.Primary
	}
	return nil
}

// ActivePane 返回当前获得焦点的聊天窗格。
func (a *App) ActivePane() *pane.ChatPane {
	if m := a.EnsurePanes(); m != nil {
		return m.Active()
	}
	return nil
}

// Pane 按窗格 ID 返回对应的聊天窗格，不存在时返回 nil。
func (a *App) Pane(id string) *pane.ChatPane {
	if m := a.EnsurePanes(); m != nil {
		return m.PaneByID(id)
	}
	return nil
}

// ActiveSessionID 返回当前激活窗格的会话 ID；单屏模式等价于 CurrentID。
func (a *App) ActiveSessionID() string {
	if p := a.ActivePane(); p != nil {
		return p.SessionID
	}
	if a == nil {
		return ""
	}
	return a.CurrentID
}

// ResetVisibleChildPanes 在主窗口每帧渲染开始时清空可见可写子窗格登记表，避免隐藏或只读面板残留旧坐标。
func (a *App) ResetVisibleChildPanes() {
	if a == nil {
		return
	}
	a.Composer.VisibleChildPanes = a.Composer.VisibleChildPanes[:0]
}

// RegisterVisibleChildPane 登记当前帧停靠在主窗口内可见且可写的 ModeChild 窗格，供窗口级文件拖放命中检测。
func (a *App) RegisterVisibleChildPane(cp *pane.ChatPane) {
	if a == nil || cp == nil || !cp.IsChild() {
		return
	}
	for _, existing := range a.Composer.VisibleChildPanes {
		if existing == cp || (cp.ID != "" && existing.ID == cp.ID) {
			return
		}
	}
	a.Composer.VisibleChildPanes = append(a.Composer.VisibleChildPanes, cp)
}

// ChildPaneAtPoint 返回主窗口中包含坐标 (x, y) 的可见可写子窗格；未命中时返回 nil。
func (a *App) ChildPaneAtPoint(x, y float32) *pane.ChatPane {
	if a == nil {
		return nil
	}
	for i := len(a.Composer.VisibleChildPanes) - 1; i >= 0; i-- {
		cp := a.Composer.VisibleChildPanes[i]
		if cp == nil {
			continue
		}
		r := cp.PaneRect
		if r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return cp
		}
	}
	return nil
}

// ChildPaneWithinRect 返回中心点落在给定面板容器矩形内的首个可见可写子窗格，未命中返回 nil。
func (a *App) ChildPaneWithinRect(container ui.Rect) *pane.ChatPane {
	if a == nil || container.W <= 0 || container.H <= 0 {
		return nil
	}
	for i := len(a.Composer.VisibleChildPanes) - 1; i >= 0; i-- {
		cp := a.Composer.VisibleChildPanes[i]
		if cp == nil {
			continue
		}
		r := cp.PaneRect
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		if cx >= container.X && cx <= container.X+container.W && cy >= container.Y && cy <= container.Y+container.H {
			return cp
		}
	}
	return nil
}

// ViewForPane 返回目标窗格绑定的 SessionView；非空 SessionID 严格查 Views 防双屏串会话，空 ID 返回 Draft。
func (a *App) ViewForPane(cp *pane.ChatPane) *SessionView {
	if a == nil {
		return nil
	}
	if cp == nil {
		return a.CurrentView()
	}
	if cp.SessionID != "" {
		return a.Views[cp.SessionID]
	}
	return a.draft
}

// EnsurePane 惰性初始化并返回独立会话窗口绑定的 ModePopout / PanePopout 聊天窗格。
func (sw *SessionPopoutWindow) EnsurePane() *pane.ChatPane {
	if sw == nil {
		return nil
	}
	wantID := pane.PopoutPrefix + sw.SessionID
	if sw.Pane == nil {
		sw.Pane = pane.NewChatPaneWithComposer(wantID, pane.ModePopout, pane.PanePopout, pane.NewComposerUIState())
	}
	if sw.Pane.ID == "" || (sw.SessionID != "" && sw.Pane.ID == pane.PopoutPrefix) {
		sw.Pane.ID = wantID
	}
	sw.Pane.Kind = pane.PanePopout
	sw.Pane.Mode = pane.ModePopout
	sw.Pane.SessionID = sw.SessionID
	sw.Pane.EnsureComposer()
	return sw.Pane
}

// IsPopoutPaneID 判断窗格 ID 是否归属任意独立会话弹出窗口。
func (a *App) IsPopoutPaneID(id string) bool {
	if pane.IsPopoutID(id) {
		return true
	}
	if a == nil || id == "" {
		return false
	}
	for _, sw := range a.SessionWindows {
		if sw != nil && sw.Pane != nil && sw.Pane.ID == id {
			return true
		}
	}
	return false
}

// PopoutWindowForPane 按窗格 ID 查找对应的独立会话窗口，未命中返回 nil。
func (a *App) PopoutWindowForPane(paneID string) *SessionPopoutWindow {
	if a == nil || paneID == "" {
		return nil
	}
	for _, sw := range a.SessionWindows {
		if sw != nil && sw.Pane != nil && sw.Pane.ID == paneID {
			return sw
		}
	}
	return nil
}

// EnvCardStateFor 返回目标窗格所属窗口的环境卡片状态（主窗与独立会话窗均由各自 WindowScope 独占）。
func (a *App) EnvCardStateFor(cp *pane.ChatPane) *envview.State {
	if a == nil {
		return nil
	}
	return &a.WindowForPane(cp).EnvCard
}

// PlanCardStateFor 返回目标窗格独占的计划卡停靠与挂载互斥状态，避免双分屏共用 WindowScope.EnvCard 互相抑制。
func (a *App) PlanCardStateFor(cp *pane.ChatPane) *pane.PlanCardState {
	if a == nil || cp == nil {
		return nil
	}
	id := cp.ID
	if id == "" {
		id = pane.PrimaryID
	}
	if a.Composer.panePlans == nil {
		a.Composer.panePlans = map[string]*pane.PlanCardState{}
	}
	st := a.Composer.panePlans[id]
	if st == nil {
		st = &pane.PlanCardState{}
		a.Composer.panePlans[id] = st
	}
	return st
}

// ForgetPlanCardState 在独立副窗关闭或双分屏收拢时回收已销毁窗格的计划卡互斥状态，避免表项残留。
func (a *App) ForgetPlanCardState(paneID string) {
	if a == nil || paneID == "" || a.Composer.panePlans == nil {
		return
	}
	delete(a.Composer.panePlans, paneID)
}

// EnvRuntimeStateFor 返回目标窗格所属窗口的环境卡片分节瞬态（脚本菜单开关与锚点句柄），确保多窗口互不串扰。
func (a *App) EnvRuntimeStateFor(cp *pane.ChatPane) *envview.RuntimeState {
	if a == nil {
		return nil
	}
	return &a.WindowForPane(cp).EnvRuntime
}

// VisiblePanes 返回主窗口当前所有可见聊天窗格（单屏 1 个，双分屏 2 个）。
func (a *App) VisiblePanes() []*pane.ChatPane {
	if a == nil {
		return nil
	}
	m := a.EnsurePanes()
	if m == nil {
		return nil
	}
	var out []*pane.ChatPane
	if m.Primary != nil {
		out = append(out, m.Primary)
	}
	if m.Secondary != nil {
		out = append(out, m.Secondary)
	}
	return out
}

// PaneAtPoint 返回包含窗口坐标 (x, y) 的可见聊天窗格；未命中时返回 nil。
func (a *App) PaneAtPoint(x, y float32) *pane.ChatPane {
	for _, cp := range a.VisiblePanes() {
		r := cp.PaneRect
		if r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return cp
		}
	}
	return nil
}

// IsActivePane 报告目标窗格当前是否为获得焦点的主舞台窗格（双分屏快捷键与横幅门控）。
func (a *App) IsActivePane(cp *pane.ChatPane) bool {
	if a == nil || cp == nil {
		return true
	}
	if cp.IsChild() || cp.IsPopout() {
		return false
	}
	if !a.Composer.Panes.IsSplit() {
		return a.Composer.Panes.Primary == nil || cp == a.Composer.Panes.Primary || cp.ID == a.Composer.Panes.ActiveID
	}
	active := a.Composer.Panes.Active()
	return active != nil && (cp == active || cp.ID == active.ID)
}

// SetAnchorPane 记录主窗口打开锚定弹层的来源窗格（独立窗口请直接调用对应 WindowScope.SetAnchorPane）。
func (a *App) SetAnchorPane(cp *pane.ChatPane) {
	if a == nil {
		return
	}
	a.WindowForPane(cp).SetAnchorPane(cp)
}

// ClearAnchorPane 清空当前渲染窗口（无头时回退主窗口）的锚定弹层来源窗格记录。
func (a *App) ClearAnchorPane() {
	if a != nil {
		a.CurrentWindow().ClearAnchorPane()
	}
}

// AnchorPane 返回当前渲染窗口（无头时回退主窗口）的锚定弹层来源窗格。
func AnchorPane(a *App) *pane.ChatPane {
	if a == nil {
		return nil
	}
	return a.CurrentWindow().AnchorPane()
}

// AnchorPaneHandle 返回当前渲染窗口锚定弹层所在窗格的列容器元素。
func AnchorPaneHandle(a *App) ui.Element {
	if a == nil {
		return ui.Element{}
	}
	return a.CurrentWindow().AnchorPaneHandle()
}

// AnchorButtonHandle 返回当前渲染窗口锚定弹层来源窗格上的触发按钮元素，未绑定时平滑回落备用句柄。
func AnchorButtonHandle(a *App, pick func(*pane.ChatPane) ui.Element, fallback ui.Element) ui.Element {
	if a == nil {
		return fallback
	}
	return a.CurrentWindow().AnchorButtonHandle(pick, fallback)
}

// AnchorSessionID 返回当前渲染窗口锚定弹层所属窗格的会话 ID；无目标窗格时回落 ActiveSessionID。
func AnchorSessionID(a *App) string {
	if a == nil {
		return ""
	}
	return a.CurrentWindow().AnchorSessionID()
}

// Window 返回本窗格所属的 WindowScope。
func (ps *PaneScope) Window() *WindowScope {
	if ps == nil {
		return nil
	}
	return ps.win
}

// ScopedOverlayKey 为窗格级浮层生成唯一键：主窗默认主槽沿用原基准键名以兼容测试，副分屏/副窗/子窗格自动加窗格前缀。
func (ps *PaneScope) ScopedOverlayKey(base string) string {
	if ps == nil || ps.PaneID == "" || ps.PaneID == pane.PrimaryID {
		return base
	}
	if ps.Pane != nil {
		return ps.Pane.ScopedKey(base)
	}
	return "pane:" + ps.PaneID + ":" + base
}

// PaneHandle 返回本窗格列容器元素，未绑定时在主窗平滑回退至 App.ChatPaneHandle。
func (ps *PaneScope) PaneHandle() ui.Element {
	if ps == nil {
		return ui.Element{}
	}
	if ps.Pane != nil && ps.Pane.PaneHandle != (ui.Element{}) {
		return ps.Pane.PaneHandle
	}
	if ps.win != nil && !ps.win.Popout && ps.win.app != nil {
		return ps.win.app.ChatPaneHandle
	}
	return ui.Element{}
}

// AnchorButtonHandle 返回本窗格触发按钮句柄（唯一真实所有者为持久 ChatPane）；
// 主窗内未渲染独立触发器的合成子窗格兜底回落至主窗格同类按钮句柄，独立副窗绝不跨窗回落。
func (ps *PaneScope) AnchorButtonHandle(pick func(*pane.ChatPane) ui.Element) ui.Element {
	if ps != nil && ps.Pane != nil && pick != nil {
		if h := pick(ps.Pane); h.Valid() {
			return h
		}
	}
	if ps != nil && ps.win != nil && !ps.win.Popout && ps.win.app != nil && pick != nil {
		if primary := ps.win.app.PrimaryPane(); primary != nil && primary != ps.Pane {
			if h := pick(primary); h.Valid() {
				return h
			}
		}
	}
	return ui.Element{}
}

// HasTransientPopoverOpen 报告本窗格是否有任意窗格级瞬态弹层处于打开状态。
func (ps *PaneScope) HasTransientPopoverOpen() bool {
	if ps == nil {
		return false
	}
	if ps.ModelMenu.IsOpen() || ps.PermOpen || ps.ContextOpen {
		return true
	}
	if ps.Pane != nil && ps.Pane.Composer != nil {
		return ps.Pane.Composer.Ac.Open || ps.Pane.Composer.QuotePreviewID != "" || ps.Pane.Composer.PastePreviewID != ""
	}
	return false
}

// CloseTransientPopovers 仅关闭本窗格自身的全部窗格级瞬态弹层与补全，不干扰同窗兄弟分屏或其他窗口。
func (ps *PaneScope) CloseTransientPopovers() {
	if ps == nil {
		return
	}
	ps.ModelMenu.SetOpen(false)
	ps.SetPermOpen(false)
	ps.SetContextOpen(false)
	if ps.Pane != nil && ps.Pane.Composer != nil {
		hadAc := ps.Pane.Composer.Ac.Open
		hadPreview := ps.Pane.Composer.QuotePreviewID != "" || ps.Pane.Composer.PastePreviewID != ""
		ps.Pane.Composer.Ac.Open = false
		ps.Pane.Composer.QuotePreviewID = ""
		ps.Pane.Composer.PastePreviewID = ""
		if hadAc {
			ps.Pane.Composer.ComposerSignals().BumpAutocomplete()
		}
		if hadPreview {
			ps.Pane.Composer.ComposerSignals().BumpDraft()
		}
	}
	if ps.win != nil && ps.win.app != nil && ps.Pane != nil {
		if ps.Pane.IsPopout() {
			if sw := ps.win.app.PopoutWindowForPane(ps.Pane.ID); sw != nil {
				sw.Viewport.SelQuote.Dismiss()
			}
		} else if v := ps.win.app.ViewForPane(ps.Pane); v != nil {
			v.SelQuote.Dismiss()
		}
	}
	if ps.win != nil && ps.win.AnchorPaneID == ps.PaneID {
		ps.win.ClearAnchorPane()
	}
	ps.SyncTransientComposerPopovers()
}

// WatchContextOpen 响应式订阅本窗格上下文用量弹层开关状态。
func (ps *PaneScope) WatchContextOpen() bool {
	if ps == nil {
		return false
	}
	return kit.WatchLazySignal(&ps.contextOpenSig, ps.ContextOpen)
}

// SetContextOpen 在主线程更新本窗格上下文用量弹层开关并联动所属窗口聚合遮挡信号。
func (ps *PaneScope) SetContextOpen(open bool) {
	if ps == nil {
		return
	}
	kit.SetLazySignal(&ps.ContextOpen, &ps.contextOpenSig, open)
	if ps.win != nil {
		ps.win.RefreshPanePopoverState()
	}
}

// WatchPermOpen 响应式订阅本窗格权限菜单开关状态。
func (ps *PaneScope) WatchPermOpen() bool {
	if ps == nil {
		return false
	}
	return kit.WatchLazySignal(&ps.permOpenSig, ps.PermOpen)
}

// SetPermOpen 在主线程更新本窗格权限菜单开关并联动所属窗口聚合遮挡信号。
func (ps *PaneScope) SetPermOpen(open bool) {
	if ps == nil {
		return
	}
	kit.SetLazySignal(&ps.PermOpen, &ps.permOpenSig, open)
	if ps.win != nil {
		ps.win.RefreshPanePopoverState()
	}
}

func (ps *PaneScope) hasTransientComposerPopover() bool {
	return ps != nil && ps.Pane != nil && ps.Pane.Composer != nil &&
		(ps.Pane.Composer.Ac.Open || ps.Pane.Composer.QuotePreviewID != "" || ps.Pane.Composer.PastePreviewID != "")
}

// WatchTransientComposerPopoverOpen 响应式订阅本窗格自动补全与引文预览瞬态浮层的开关态。
func (ps *PaneScope) WatchTransientComposerPopoverOpen() bool {
	if ps == nil {
		return false
	}
	return kit.WatchLazySignal(&ps.transientPopoverSig, ps.hasTransientComposerPopover())
}

// SyncTransientComposerPopovers 同步本窗格自动补全/引文预览开关信号并联动所属窗口聚合遮挡信号。
func (ps *PaneScope) SyncTransientComposerPopovers() {
	if ps == nil {
		return
	}
	open := ps.hasTransientComposerPopover()
	if ps.transientPopoverSig != nil && ps.transientPopoverSig.Peek() != open {
		ps.transientPopoverSig.Set(open)
	}
	if ps.win != nil {
		ps.win.RefreshPanePopoverState()
	}
}
