// leaf.go 实现交互网页预览叶子面板的 statewf.LeafPanel 四方法生命周期及面向面板框架的只读元信息与跨窗交接入口。
package webpreview

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

var _ statewf.LeafPanel = (*Leaf)(nil)

type restoreBlobV1 struct {
	SnapshotID string `json:"snapshotId,omitempty"`
	Title      string `json:"title,omitempty"`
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
	var payload restoreBlobV1
	if err := statewf.ValidateRestoreV1(ref, PanelKind, version, blob, &payload); err != nil {
		return err
	}
	st := l.host.ensureTab(ref)
	st.Owner = ref.Owner.Normalized()
	st.ActiveSnapshotID = strings.TrimSpace(payload.SnapshotID)
	st.Title = strings.TrimSpace(payload.Title)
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
	return statewf.MarshalLeafSnapshotV1(title, restoreBlobV1{SnapshotID: strings.TrimSpace(st.ActiveSnapshotID), Title: title})
}

// SetVisible 记下标签显隐；网页视口由视图自己按显隐让出。
func (l *Leaf) SetVisible(tabID int, visible bool) {
	if st := l.host.tab(tabID); st != nil {
		st.Visible = visible
	}
}

// Dispose 释放指定标签（幂等）；关掉侧栏页等于放回对话，对话里的内容当场接着显示。
func (l *Leaf) Dispose(tabID int) {
	st := l.host.tab(tabID)
	if st == nil {
		return
	}
	delete(l.host.tabs, tabID)
	if l.host.ReturnToChat != nil && st.ActiveSnapshotID != "" {
		l.host.ReturnToChat(st.ActiveSnapshotID)
	}
	if l.app != nil {
		l.app.PanelSignals().BumpTabMeta()
	}
}

// OpenSnapshot 让指定标签显式激活目标网页并递增激活序号，返回它原先显示的另一个网页（没有时为空），由宿主放回对话。
func OpenSnapshot(h *Host, ref statewf.PanelTabRef, snapshotID, title string) (previous string) {
	if h == nil || !ref.Valid() {
		return ""
	}
	st := h.ensureTab(ref)
	next := strings.TrimSpace(snapshotID)
	if st.ActiveSnapshotID != next {
		previous = st.ActiveSnapshotID
	}
	st.ActiveSnapshotID = next
	if t := strings.TrimSpace(title); t != "" {
		st.Title = t
	}
	st.Visible = true
	st.MountSeq++
	st.ActivateSeq++
	h.notifyPersist(ref.ID)
	return previous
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
