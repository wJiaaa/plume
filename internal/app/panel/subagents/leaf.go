// leaf.go 实现原生子智能体叶子面板的 statewf.LeafPanel 四方法生命周期（Restore/Snapshot/SetVisible/Dispose）
// 及面向面板框架的只读顶栏元信息、跨窗交接与多轮自动展板评估入口。
package subagents

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

var _ statewf.LeafPanel = (*Leaf)(nil)

type restoreBlobV1 struct {
	TaskID string `json:"taskId,omitempty"`
	Title  string `json:"title,omitempty"`
}

// Leaf 实现子智能体面板的 statewf.LeafPanel 四方法生命周期契约（主线程独占，零互斥锁）。
type Leaf struct {
	app  *state.App
	host *Host
}

// NewLeaf 创建绑定到当前应用与子智能体 Host 的叶子面板生命周期适配器。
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
	st.BoundTaskID = strings.TrimSpace(payload.TaskID)
	st.Title = strings.TrimSpace(payload.Title)
	st.Visible = true
	st.MountSeq++
	l.host.bumpTabRev()
	return nil
}

// Snapshot 在持久化边界导出指定子智能体标签的纯值 v1 快照；未找到该标签时返回 false。
func (l *Leaf) Snapshot(tabID int) (statewf.PanelLeafSnapshot, bool) {
	st := l.host.tab(tabID)
	if st == nil {
		return statewf.PanelLeafSnapshot{}, false
	}
	title := strings.TrimSpace(st.Title)
	return statewf.MarshalLeafSnapshotV1(title, restoreBlobV1{
		TaskID: strings.TrimSpace(st.BoundTaskID),
		Title:  title,
	})
}

// SetVisible 同步标签显隐态；从可见切为隐藏时登记 AutoOpenTracker 手动关闭保护，避免活跃波次反复抢开。
func (l *Leaf) SetVisible(tabID int, visible bool) {
	st := l.host.tab(tabID)
	if st == nil || st.Visible == visible {
		return
	}
	prev := st.Visible
	st.Visible = visible
	if prev && !visible {
		fallbackSID := ""
		if l.app != nil {
			fallbackSID = l.app.PanelSessionID()
		}
		if pid := st.Owner.ResolveSessionID(fallbackSID); pid != "" {
			l.host.tracker().MarkManualClosed(pid)
		}
	}
}

// Dispose 彻底释放指定子智能体标签的私有运行态并通知顶栏刷新（幂等）。
func (l *Leaf) Dispose(tabID int) {
	st := l.host.tab(tabID)
	if st == nil {
		return
	}
	st.Visible = false
	delete(l.host.tabs, tabID)
	if l.app != nil {
		l.app.PanelSignals().BumpTabMeta()
	}
}

// OpenTask 在指定子智能体面板标签上绑定目标任务与标题并触发持久化通知，供宿主点击任务卡或胶囊时调用。
func OpenTask(h *Host, ref statewf.PanelTabRef, taskID, title string) {
	if h == nil || !ref.Valid() {
		return
	}
	st := h.ensureTab(ref)
	st.BoundTaskID = strings.TrimSpace(taskID)
	if t := strings.TrimSpace(title); t != "" {
		st.Title = t
	}
	st.Visible = true
	st.MountSeq++
	h.bumpTabRev()
	h.notifyPersist(ref.ID)
}

// UpdateTabOwner 在草稿过户或跨窗 Detach/Dock 移交时原地更新标签逻辑归属键。
func UpdateTabOwner(h *Host, tabID int, owner statewf.PanelOwnerKey) {
	if st := h.tab(tabID); st != nil {
		st.Owner = owner.Normalized()
		h.bumpTabRev()
	}
}

// ResetPopoutState 在面板标签弹出到独立副窗或收回停靠时更新窗口归属并递增 MountSeq。
func ResetPopoutState(h *Host, tabID int, windowID string) {
	if st := h.tab(tabID); st != nil {
		st.Owner = st.Owner.WithWindow(windowID)
		st.MountSeq++
	}
}

// EvaluateAutoOpen 通过宿主共享的 collabdata.AutoOpenTracker 判定是否应为父会话自动展开面板。
func EvaluateAutoOpen(h *Host, parentID string, tasks []collabdata.TaskSnapshot) (bool, string) {
	if h == nil {
		return false, ""
	}
	return h.tracker().Evaluate(parentID, tasks)
}

// TabLabel 返回子智能体标签的顶栏显示标题。
func TabLabel(h *Host, ref statewf.PanelTabRef, m locales.Messages) string {
	if st := h.tab(ref.ID); st != nil {
		if title := strings.TrimSpace(st.Title); title != "" {
			return title
		}
	}
	return m.SubagentsPanelTitle()
}

// TabIcon 返回子智能体标签的矢量图标。
func TabIcon() *ui.SVG {
	return icons.Bot
}
