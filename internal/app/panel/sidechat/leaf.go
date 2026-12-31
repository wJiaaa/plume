// leaf.go 实现原生侧边聊天叶子面板的 statewf.LeafPanel 四方法生命周期、
// 跨窗移交、子会话绑定与引文投递、关闭前确认守卫（兼容主窗与独立副窗）及顶栏元信息。
package sidechat

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var _ statewf.LeafPanel = (*Leaf)(nil)

type restoreBlobV1 struct {
	ChildSessionID string `json:"childSessionId,omitempty"`
	Title          string `json:"title,omitempty"`
	TabIndex       int    `json:"tabIndex,omitempty"`
}

// Leaf 实现原生侧边聊天面板的 statewf.LeafPanel 四方法生命周期契约（主线程独占，零互斥锁）。
type Leaf struct {
	app  *state.App
	host *Host
}

// NewLeaf 创建绑定到当前应用与侧聊 Host 的叶子面板生命周期适配器。
func NewLeaf(a *state.App, h *Host) *Leaf {
	return &Leaf{
		app:  a,
		host: h.orEmpty(),
	}
}

// Restore 校验身份引用与 v1 恢复版本，解码 RestoreBlob 并建立或刷新标签私有运行态。
func (l *Leaf) Restore(ref statewf.PanelTabRef, version int, blob json.RawMessage) error {
	var payload restoreBlobV1
	if err := statewf.ValidateRestoreV1(ref, PanelKind, version, blob, &payload); err != nil {
		return err
	}
	st := l.host.ensureTab(ref)
	st.Owner = ref.Owner.Normalized()
	st.ChildSessionID = strings.TrimSpace(payload.ChildSessionID)
	st.Title = strings.TrimSpace(payload.Title)
	if payload.TabIndex > 0 {
		st.TabIndex = payload.TabIndex
	}
	st.Visible = true
	st.MountSeq++
	l.host.notifyTabState(st)
	return nil
}

// Snapshot 在持久化边界导出指定侧聊标签的纯值 v1 快照；未找到该标签时返回 false。
func (l *Leaf) Snapshot(tabID int) (statewf.PanelLeafSnapshot, bool) {
	st := l.host.tab(tabID)
	if st == nil {
		return statewf.PanelLeafSnapshot{}, false
	}
	title := strings.TrimSpace(st.Title)
	if l.host.Snapshot != nil && st.ChildSessionID != "" {
		parentID := l.resolveSessionID(st)
		snap := l.host.Snapshot(tabID, parentID, st.ChildSessionID)
		if t := strings.TrimSpace(snap.Title); t != "" {
			title = t
		}
	}
	return statewf.MarshalLeafSnapshotV1(title, restoreBlobV1{
		ChildSessionID: strings.TrimSpace(st.ChildSessionID),
		Title:          title,
		TabIndex:       st.TabIndex,
	})
}

// SetVisible 同步标签显隐态并在真实翻转时通知宿主（同时用于清除未读圆点）。
func (l *Leaf) SetVisible(tabID int, visible bool) {
	st := l.host.tab(tabID)
	if st == nil {
		return
	}
	prev := st.Visible
	st.Visible = visible
	if prev != visible && l.host.OnVisibilityChange != nil {
		l.host.OnVisibilityChange(tabID, st.ChildSessionID, visible)
	}
}

// Dispose 彻底释放指定侧聊标签的私有运行态并通知宿主解除关联（幂等）。
func (l *Leaf) Dispose(tabID int) {
	if tabID <= 0 {
		return
	}
	st := l.host.tab(tabID)
	if st == nil {
		return
	}
	wasVisible := st.Visible
	hadOverlay := st.CloseConfirm.Open
	childID := st.ChildSessionID
	st.Visible = false
	st.CloseConfirm = CloseConfirmState{}
	st.PendingQuotes = nil
	st.onStateChange = nil
	st.onStateOwner = 0
	if wasVisible && l.host.OnVisibilityChange != nil {
		l.host.OnVisibilityChange(tabID, childID, false)
	}
	if hadOverlay && l.host.NotifyOverlayOpen != nil {
		l.host.NotifyOverlayOpen(tabID, false)
	}
	delete(l.host.tabs, tabID)
	if l.app != nil {
		l.app.PanelSignals().BumpTabMeta()
	}
}

func (l *Leaf) resolveSessionID(st *TabState) string {
	fallback := ""
	if l.app != nil {
		fallback = l.app.PanelSessionID()
	}
	if st != nil {
		return st.Owner.ResolveSessionID(fallback)
	}
	return strings.TrimSpace(fallback)
}

// UpdateTabOwner 在草稿过户或跨窗 Detach/Dock 移交时原地更新标签归属键。
func UpdateTabOwner(h *Host, tabID int, owner statewf.PanelOwnerKey) {
	if st := h.tab(tabID); st != nil {
		st.Owner = owner.Normalized()
		h.notifyTabState(st)
	}
}

// ResetPopoutState 在侧聊标签弹出为独立副窗或收回停靠时更新窗口 ID 并递增 MountSeq。
func ResetPopoutState(h *Host, tabID int, windowID string) {
	if st := h.tab(tabID); st != nil {
		st.Owner = st.Owner.WithWindow(windowID)
		st.MountSeq++
		h.notifyTabState(st)
	}
}

// IsPopoutTab 报告指定侧聊标签当前是否停靠于独立副窗。
func IsPopoutTab(h *Host, tabID int) bool {
	st := h.tab(tabID)
	return st != nil && statewf.IsPopoutWindow(st.Owner.WindowID)
}

// MountGeneration 返回指定侧聊标签当前的窗口 ID 与挂载代际序号，供宿主隔离释放跨窗移交的旧窗格。
func MountGeneration(h *Host, tabID int) (string, uint64) {
	st := h.tab(tabID)
	if st == nil {
		return "", 0
	}
	return strings.TrimSpace(st.Owner.WindowID), st.MountSeq
}

// BindChildSession 将创建好的侧聊子会话绑定至指定顶层面板标签，同步上报可见性并触发视图与持久化刷新。
func BindChildSession(h *Host, tabID int, childSessionID, title string) {
	st := h.tab(tabID)
	if st == nil {
		return
	}
	prevChild := strings.TrimSpace(st.ChildSessionID)
	cid := strings.TrimSpace(childSessionID)
	changed := prevChild != cid
	st.ChildSessionID = cid
	if t := strings.TrimSpace(title); t != "" && t != st.Title {
		st.Title = t
		changed = true
	}
	if changed && h.OnPersistNeeded != nil {
		h.OnPersistNeeded(tabID)
	}
	if st.Visible && h.OnVisibilityChange != nil {
		if prevChild != "" && prevChild != cid {
			h.OnVisibilityChange(tabID, prevChild, false)
		}
		if cid != "" {
			h.OnVisibilityChange(tabID, cid, true)
		}
	}
	h.notifyTabState(st)
}

// BoundChildSessionID 返回指定侧聊标签当前绑定的子会话 ID（未绑定时返回空串）。
func BoundChildSessionID(h *Host, tabID int) string {
	st := h.tab(tabID)
	if st == nil {
		return ""
	}
	return strings.TrimSpace(st.ChildSessionID)
}

// DeliverQuote 将划选文本引文排入指定侧聊标签的待投递队列，并唤醒已挂载视图经 Post 异步送入子输入框。
func DeliverQuote(h *Host, tabID int, quote collabdata.SideChatQuote) {
	st := h.tab(tabID)
	if st == nil || strings.TrimSpace(quote.Text) == "" {
		return
	}
	quote.QuoteID = strings.TrimSpace(quote.QuoteID)
	quote.Text = strings.TrimSpace(quote.Text)
	quote.FromRole = strings.TrimSpace(quote.FromRole)
	quote.SessionID = cmp.Or(strings.TrimSpace(quote.SessionID), st.ChildSessionID)
	for _, existing := range st.PendingQuotes {
		if quote.QuoteID != "" && existing.QuoteID == quote.QuoteID {
			return
		}
	}
	st.PendingQuotes = append(st.PendingQuotes, quote)
	h.notifyTabState(st)
}

// NeedsCloseConfirm 判断关闭指定侧聊标签或独立副窗前是否需要弹出删除确认对话框。
func NeedsCloseConfirm(h *Host, tabID int) bool {
	if h == nil || !h.confirmCloseEnabled() {
		return false
	}
	st := h.tab(tabID)
	if st == nil || strings.TrimSpace(st.ChildSessionID) == "" {
		return false
	}
	if h.SideSessionHasMessages == nil {
		return false
	}
	return h.SideSessionHasMessages(st.ChildSessionID)
}

// RequestCloseTab 执行统一关闭守卫：免确认或空会话直接删库关闭并返回 true；非空且启用确认时弹出弹窗并返回 false。
func RequestCloseTab(h *Host, tabID int) bool {
	if h == nil {
		return true
	}
	st := h.tab(tabID)
	if st == nil {
		if h.ForceClosePanelTab != nil {
			h.ForceClosePanelTab(tabID)
		}
		return true
	}
	if !NeedsCloseConfirm(h, tabID) {
		closeAndDeleteTab(h, tabID, st.ChildSessionID)
		return true
	}
	st.CloseConfirm = CloseConfirmState{
		Open:      true,
		TabID:     tabID,
		SessionID: st.ChildSessionID,
	}
	if h.NotifyOverlayOpen != nil {
		h.NotifyOverlayOpen(tabID, true)
	}
	h.notifyTabState(st)
	return false
}

// HasOpenCloseConfirm 报告指定侧聊标签是否正在展示关闭确认弹窗。
func HasOpenCloseConfirm(h *Host, tabID int) bool {
	st := h.tab(tabID)
	return st != nil && st.CloseConfirm.Open
}

// CancelCloseTab 关闭指定标签的删除确认弹窗并保留该侧聊会话。
func CancelCloseTab(h *Host, tabID int) {
	st := h.tab(tabID)
	if st == nil || !st.CloseConfirm.Open {
		return
	}
	st.CloseConfirm = CloseConfirmState{}
	if h.NotifyOverlayOpen != nil {
		h.NotifyOverlayOpen(tabID, false)
	}
	h.notifyTabState(st)
}

// ConfirmCloseTab 确认关闭并永久删除侧聊子会话；勾选 dontAskAgain 时直写宿主 Prefs 关闭后续确认。
func ConfirmCloseTab(h *Host, tabID int, dontAskAgain bool) {
	if h == nil {
		return
	}
	st := h.tab(tabID)
	childID := ""
	if st != nil {
		childID = cmp.Or(strings.TrimSpace(st.CloseConfirm.SessionID), strings.TrimSpace(st.ChildSessionID))
		st.CloseConfirm = CloseConfirmState{}
		if h.NotifyOverlayOpen != nil {
			h.NotifyOverlayOpen(tabID, false)
		}
		h.notifyTabState(st)
	}
	if dontAskAgain && h.SetConfirmCloseEnabled != nil {
		_ = h.SetConfirmCloseEnabled(false)
	}
	closeAndDeleteTab(h, tabID, childID)
}

func closeAndDeleteTab(h *Host, tabID int, childID string) {
	cid := strings.TrimSpace(childID)
	if cid != "" && h.DeleteSideChat != nil {
		h.DeleteSideChat(cid, func(err error) {
			if err != nil {
				if st := h.tab(tabID); st != nil {
					st.LastError = strings.TrimSpace(err.Error())
					h.notifyTabState(st)
				}
				return
			}
			if st := h.tab(tabID); st != nil {
				st.LastError = ""
			}
			if h.ForceClosePanelTab != nil {
				h.ForceClosePanelTab(tabID)
			}
		})
		return
	}
	if h.ForceClosePanelTab != nil {
		h.ForceClosePanelTab(tabID)
	}
}

// TabLabel 返回侧边聊天顶层标签的显示标题（依次优先实时快照标题、持久标题、序号默认标题、通用面板标题）。
func TabLabel(h *Host, ref statewf.PanelTabRef, m locales.Messages) string {
	st := h.tab(ref.ID)
	if st != nil {
		if h != nil && h.Snapshot != nil && st.ChildSessionID != "" {
			snap := h.Snapshot(ref.ID, st.Owner.SessionID, st.ChildSessionID)
			if t := strings.TrimSpace(snap.Title); t != "" {
				return t
			}
		}
		if t := strings.TrimSpace(st.Title); t != "" {
			return t
		}
		if st.TabIndex > 0 {
			return m.SideChatDefaultTabTitle(st.TabIndex)
		}
	}
	return m.SideChatPanelTitle()
}

// TabIcon 返回侧边聊天标签的矢量图标。
func TabIcon() *ui.SVG {
	return icons.MessagesSquare
}

// TabUnread 报告指定侧边聊天标签当前是否存在未读新回复圆点。
func TabUnread(h *Host, ref statewf.PanelTabRef) bool {
	if h == nil || h.Snapshot == nil {
		return false
	}
	st := h.tab(ref.ID)
	if st == nil || strings.TrimSpace(st.ChildSessionID) == "" {
		return false
	}
	return h.Snapshot(ref.ID, st.Owner.SessionID, st.ChildSessionID).Unread
}

// BuildEmptyState 绘制居中侧边聊天空态，供未绑定占位态及宿主 ChildPane EmptySlot 复用。
func BuildEmptyState(key string) {
	feedback.EmptyState(feedback.EmptySpec{
		Key:       key,
		Icon:      icons.MessagesSquare,
		IconSize:  30,
		Title:     locales.SideChatPanelTitle,
		Subtitle:  locales.SideChatEmptySubtitle,
		SubSize:   theme.FontLabel,
		Gap:       theme.Space8,
		PadBottom: 24,
	})
}
