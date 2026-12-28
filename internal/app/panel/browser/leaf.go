// leaf.go 实现内置浏览器叶子面板的 statewf.LeafPanel 四方法生命周期及面向面板框架的只读元信息与跨窗交接入口。
package browser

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
	ActiveWebID string `json:"activeWebId,omitempty"`
	Title       string `json:"title,omitempty"`
}

// Leaf 实现内置浏览器面板的 statewf.LeafPanel 四方法生命周期契约（主线程独占，零互斥锁）。
type Leaf struct {
	app  *state.App
	host *Host
}

// NewLeaf 创建绑定到当前应用与浏览器 Host 的叶子面板生命周期适配器。
func NewLeaf(a *state.App, h *Host) *Leaf {
	return &Leaf{
		app:  a,
		host: h.orEmpty(),
	}
}

// Restore 校验身份引用与恢复版本，解码 v1 RestoreBlob 并建立或刷新标签私有运行态。
func (l *Leaf) Restore(ref statewf.PanelTabRef, version int, blob json.RawMessage) error {
	if !ref.Valid() {
		return fmt.Errorf("browser: invalid panel tab ref (id=%d kind=%q)", ref.ID, ref.Kind)
	}
	if ref.Kind != PanelKind {
		return fmt.Errorf("browser: unsupported panel kind %q", ref.Kind)
	}
	if version != 0 && version != statewf.PanelRestoreVersionV1 {
		return fmt.Errorf("browser: unsupported restore version %d", version)
	}
	var payload restoreBlobV1
	if err := stateprefs.DecodePanelRestoreBlob(blob, &payload); err != nil {
		return fmt.Errorf("browser: decode restore blob: %w", err)
	}
	st := l.host.ensureTab(ref)
	st.Owner = ref.Owner.Normalized()
	st.ActiveWebID = strings.TrimSpace(payload.ActiveWebID)
	st.Title = strings.TrimSpace(payload.Title)
	st.Visible = true
	st.MountSeq++
	return nil
}

// Snapshot 在持久化边界导出指定内置浏览器面板标签的纯值 v1 快照；未找到该标签时返回 false。
func (l *Leaf) Snapshot(tabID int) (statewf.PanelLeafSnapshot, bool) {
	st := l.host.tab(tabID)
	if st == nil {
		return statewf.PanelLeafSnapshot{}, false
	}
	title := strings.TrimSpace(st.Title)
	raw, err := json.Marshal(restoreBlobV1{
		ActiveWebID: strings.TrimSpace(st.ActiveWebID),
		Title:       title,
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

// SetVisible 同步标签显隐态并通知宿主执行媒体静音与挂起/唤醒。
func (l *Leaf) SetVisible(tabID int, visible bool) {
	st := l.host.tab(tabID)
	if st == nil {
		return
	}
	prev := st.Visible
	st.Visible = visible
	if prev != visible {
		if l.host.OnVisibilityChange != nil {
			l.host.OnVisibilityChange(tabID, visible)
		}
		if l.host.SyncMount != nil {
			foc := visible
			if l.host.Focused != nil {
				foc = visible && l.host.Focused(tabID)
			}
			_, _ = l.host.SyncMount(MountInfo{
				TabID:     st.ID,
				SessionID: l.resolveSessionID(st),
				WebTabID:  st.ActiveWebID,
				WindowID:  st.Owner.WindowID,
				Popout:    isPopoutWindow(st.Owner.WindowID),
				Visible:   visible,
				Focused:   foc,
				MountSeq:  st.MountSeq,
			})
		}
	}
}

// Dispose 彻底释放指定浏览器面板标签的私有运行态并通知宿主解除挂载（幂等）。
func (l *Leaf) Dispose(tabID int) {
	if tabID <= 0 {
		return
	}
	st := l.host.tab(tabID)
	if st == nil {
		return
	}
	st.Visible = false
	st.onStartNewBlank = nil
	if l.host.OnVisibilityChange != nil {
		l.host.OnVisibilityChange(tabID, false)
	}
	if l.host.SyncMount != nil {
		_, _ = l.host.SyncMount(MountInfo{
			TabID:     st.ID,
			SessionID: l.resolveSessionID(st),
			WebTabID:  st.ActiveWebID,
			WindowID:  st.Owner.WindowID,
			Popout:    isPopoutWindow(st.Owner.WindowID),
			Visible:   false,
			Focused:   false,
			MountSeq:  st.MountSeq,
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

// OpenNewBlankTab 聚焦指定浏览器面板标签的地址栏进入新建空白页草稿态。
func OpenNewBlankTab(h *Host, tabID int) {
	st := h.tab(tabID)
	if st == nil {
		return
	}
	if st.onStartNewBlank != nil {
		st.onStartNewBlank()
		return
	}
	st.AutoFocusAddr = true
	st.PendingNewTab = true
}

// UpdateTabOwner 在草稿过户或跨窗 Detach/Dock 移交时原地更新标签归属键。
func UpdateTabOwner(h *Host, tabID int, owner statewf.PanelOwnerKey) {
	if st := h.tab(tabID); st != nil {
		st.Owner = owner.Normalized()
	}
}

// ResetPopoutState 在面板标签跨窗弹出或收回停靠时更新窗口 ID 并递增 MountSeq，保障 WebView 安全交接。
func ResetPopoutState(h *Host, tabID int, windowID string) {
	if st := h.tab(tabID); st != nil {
		st.Owner = st.Owner.WithWindow(windowID)
		st.MountSeq++
	}
}

// TabLabel 返回内置浏览器标签的顶栏显示标题。
func TabLabel(h *Host, ref statewf.PanelTabRef, m locales.Messages) string {
	if st := h.tab(ref.ID); st != nil {
		if title := strings.TrimSpace(st.Title); title != "" {
			return title
		}
	}
	return m.BrowserPanelTitle()
}

// TabIcon 返回内置浏览器标签的矢量图标。
func TabIcon() *ui.SVG {
	return icons.Compass
}

// TabTooltip 返回内置浏览器标签的悬停提示文本。
func TabTooltip(h *Host, ref statewf.PanelTabRef, m locales.Messages) string {
	return TabLabel(h, ref, m)
}
