// leaf.go 实现交互网页预览叶子面板的 statewf.LeafPanel 四方法生命周期及面向面板框架的只读元信息与跨窗交接入口。
package webpreview

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

var _ statewf.LeafPanel = (*Leaf)(nil)

type restoreBlobV1 struct {
	SnapshotID string `json:"snapshotId,omitempty"`
	Title      string `json:"title,omitempty"`
	TweakOpen  bool   `json:"tweakOpen,omitempty"`
}

// Leaf 实现交互网页预览面板的 statewf.LeafPanel 四方法生命周期契约（主线程独占，零互斥锁）。
type Leaf struct {
	app  *state.App
	host *Host
}

// NewLeaf 创建绑定到当前应用与预览 Host 的叶子面板生命周期适配器。
func NewLeaf(a *state.App, h *Host) *Leaf {
	return &Leaf{
		app:  a,
		host: h.orEmpty(),
	}
}

// Restore 校验身份引用与恢复版本，解码 v1 RestoreBlob 并建立或刷新标签私有运行态。
func (l *Leaf) Restore(ref statewf.PanelTabRef, version int, blob json.RawMessage) error {
	if !ref.Valid() {
		return fmt.Errorf("webpreview: invalid panel tab ref (id=%d kind=%q)", ref.ID, ref.Kind)
	}
	if ref.Kind != PanelKind {
		return fmt.Errorf("webpreview: unsupported panel kind %q", ref.Kind)
	}
	if version != 0 && version != statewf.PanelRestoreVersionV1 {
		return fmt.Errorf("webpreview: unsupported restore version %d", version)
	}
	var payload restoreBlobV1
	if err := stateprefs.DecodePanelRestoreBlob(blob, &payload); err != nil {
		return fmt.Errorf("webpreview: decode restore blob: %w", err)
	}
	st := l.host.ensureTab(ref)
	st.Owner = ref.Owner.Normalized()
	st.ActiveSnapshotID = strings.TrimSpace(payload.SnapshotID)
	st.Title = strings.TrimSpace(payload.Title)
	st.TweakOpen = payload.TweakOpen
	st.ReturnedToChat = false
	st.ReturnedSnapshotID = ""
	st.Visible = true
	st.MountSeq++
	return nil
}

// Snapshot 在持久化边界导出指定交互网页预览标签的纯值 v1 快照；未找到该标签时返回 false。
func (l *Leaf) Snapshot(tabID int) (statewf.PanelLeafSnapshot, bool) {
	st := l.host.tab(tabID)
	if st == nil {
		return statewf.PanelLeafSnapshot{}, false
	}
	title := strings.TrimSpace(st.Title)
	snapID := strings.TrimSpace(st.ActiveSnapshotID)
	if st.ReturnedToChat {
		snapID = ""
	}
	raw, err := json.Marshal(restoreBlobV1{
		SnapshotID: snapID,
		Title:      title,
		TweakOpen:  st.TweakOpen,
	})
	if err != nil {
		return statewf.PanelLeafSnapshot{}, false
	}
	return statewf.PanelLeafSnapshot{
		Title:          title,
		RestoreVersion: statewf.PanelRestoreVersionV1,
		RestoreBlob:    raw,
	}, true
}

// SetVisible 同步标签显隐态并在隐藏时通知宿主暂停对应受控视口。
func (l *Leaf) SetVisible(tabID int, visible bool) {
	st := l.host.tab(tabID)
	if st == nil {
		return
	}
	prev := st.Visible
	st.Visible = visible
	if prev != visible && l.host.SyncMount != nil {
		foc := visible
		if l.host.Focused != nil {
			foc = visible && l.host.Focused()
		}
		_, _ = l.host.SyncMount(MountInfo{
			TabID:      st.ID,
			SessionID:  l.resolveSessionID(st),
			SnapshotID: st.ActiveSnapshotID,
			WindowID:   st.Owner.WindowID,
			Popout:     isPopoutWindow(st.Owner.WindowID),
			Visible:    visible,
			Focused:    foc,
		})
	}
}

// Dispose 彻底释放指定交互网页预览标签的私有运行态并通知宿主释放挂载（幂等）。
func (l *Leaf) Dispose(tabID int) {
	if tabID <= 0 {
		return
	}
	st := l.host.tab(tabID)
	if st == nil {
		return
	}
	st.Visible = false
	if l.host.SyncMount != nil {
		_, _ = l.host.SyncMount(MountInfo{
			TabID:      st.ID,
			SessionID:  l.resolveSessionID(st),
			SnapshotID: st.ActiveSnapshotID,
			WindowID:   st.Owner.WindowID,
			Popout:     isPopoutWindow(st.Owner.WindowID),
			Visible:    false,
			Focused:    false,
		})
	}
	delete(l.host.tabs, tabID)
	if l.app != nil {
		l.app.PanelSignals().BumpTabMeta()
	}
}

func (l *Leaf) resolveSessionID(st *TabState) string {
	if st != nil && strings.TrimSpace(st.Owner.SessionID) != "" {
		return strings.TrimSpace(st.Owner.SessionID)
	}
	if l.app != nil {
		return strings.TrimSpace(l.app.PanelSessionID())
	}
	return ""
}

// OpenSnapshot 在指定预览面板标签上激活目标快照并清除「已回到对话」标记，供宿主从对话流移入面板时调用。
func OpenSnapshot(h *Host, ref statewf.PanelTabRef, snapshotID, title string) {
	if h == nil || !ref.Valid() {
		return
	}
	st := h.ensureTab(ref)
	st.ActiveSnapshotID = strings.TrimSpace(snapshotID)
	if t := strings.TrimSpace(title); t != "" {
		st.Title = t
	}
	st.ReturnedToChat = false
	st.ReturnedSnapshotID = ""
	st.Visible = true
	st.MountSeq++
	h.notifyPersist(ref.ID)
}

// UpdateTabOwner 在草稿过户或跨窗 Detach/Dock 移交时原地更新标签逻辑归属键。
func UpdateTabOwner(h *Host, tabID int, owner statewf.PanelOwnerKey) {
	if st := h.tab(tabID); st != nil {
		st.Owner = owner.Normalized()
	}
}

// ResetPopoutState 在面板标签弹出到独立副窗或收回停靠时递增 MountSeq 以驱动视口安全重绑。
func ResetPopoutState(h *Host, tabID int, windowID string) {
	if st := h.tab(tabID); st != nil {
		st.Owner = st.Owner.WithWindow(windowID)
		st.MountSeq++
	}
}

// TabLabel 返回交互网页预览标签的顶栏显示标题。
func TabLabel(h *Host, ref statewf.PanelTabRef, m locales.Messages) string {
	if st := h.tab(ref.ID); st != nil {
		if title := strings.TrimSpace(st.Title); title != "" {
			return title
		}
	}
	return m.PreviewWebPanelTitle()
}

// TabIcon 返回交互网页预览标签的矢量图标。
func TabIcon() *ui.SVG {
	return icons.LayoutGrid
}

// TabTooltip 返回交互网页预览标签的悬停提示文本。
func TabTooltip(h *Host, ref statewf.PanelTabRef, m locales.Messages) string {
	return TabLabel(h, ref, m)
}
