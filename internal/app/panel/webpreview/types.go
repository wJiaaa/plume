// types.go 定义网页内容侧栏的常量、标签私有运行态与窄 Host 契约。
package webpreview

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/webpage"
	statewf "plume/internal/app/state/workflow"
)

const (
	// PluginID 是交互网页预览原生内置模块在目录与偏好开关中的稳定标识。
	PluginID = "plume.preview"
	// PanelKind 标识右侧多标签面板中的交互网页预览叶子类型（与文件预览 preview 严格区分）。
	PanelKind = "web-preview"
)

// Snapshot 复用网页内容的公共定义。
type Snapshot = webpage.Snapshot

// MountInfo 描述侧栏标签挂在哪个窗口里。
type MountInfo struct {
	TabID    int
	WindowID string
	Popout   bool
}

// TabState 持有单个标签的私有主线程运行态（零互斥锁，严禁持有 ui.Memo）。
type TabState struct {
	ID               int
	Owner            statewf.PanelOwnerKey
	ActiveSnapshotID string
	Title            string
	Visible          bool
	MountSeq         uint64
	ActivateSeq      uint64
}

// PageAction 是一个要等网页截图或加载的动作：宿主在后台执行，结果确定后回到界面线程调用一次 done。
type PageAction func(sessionID, snapshotID string, done func(error))

// Deps 是网页内容侧栏向宿主申请的最小回调能力契约。
type Deps struct {
	ListSnapshots func(sessionID string) []Snapshot
	WatchLocal    func(c *ui.Context, fn func()) func()
	WatchTheme    func() // 让已打开的网页跟随主题，须在构建期调用

	BuildViewport    func(snapshotID string)
	WebViewAvailable func() bool
	HasLiveHandle    func(snapshotID string) bool
	Poster           func(snapshotID string) *ui.Bitmap
	MarkGesture      func(snapshotID string)
	SyncMount        func(info MountInfo)

	Activate     PageAction
	Reload       PageAction
	ReturnToChat func(snapshotID string) // 关掉标签时把网页放回对话

	OnPersistNeeded func(tabID int)
}

// Host 嵌入 Deps 依赖契约，并私有托管按 tabID 索引的网页预览运行态表（主线程独占、零锁）。
type Host struct {
	Deps

	tabs map[int]*TabState
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

func (h *Host) ensureTabs() {
	if h.tabs == nil {
		h.tabs = map[int]*TabState{}
	}
}

func (h *Host) tab(tabID int) *TabState {
	if h == nil || tabID <= 0 || h.tabs == nil {
		return nil
	}
	return h.tabs[tabID]
}

func (h *Host) ensureTab(ref statewf.PanelTabRef) *TabState {
	h.ensureTabs()
	if st := h.tabs[ref.ID]; st != nil {
		if owner := ref.Owner.Normalized(); owner != (statewf.PanelOwnerKey{}) {
			st.Owner = owner
		}
		return st
	}
	st := &TabState{
		ID:       ref.ID,
		Owner:    ref.Owner.Normalized(),
		Visible:  true,
		MountSeq: 1,
	}
	h.tabs[ref.ID] = st
	return st
}

func (h *Host) notifyPersist(tabID int) {
	if h != nil && h.OnPersistNeeded != nil && tabID > 0 {
		h.OnPersistNeeded(tabID)
	}
}

// TabShowing 返回正在显示指定网页的标签编号，没有时返回 0。
func (h *Host) TabShowing(snapshotID string) int {
	want := strings.TrimSpace(snapshotID)
	if h == nil || want == "" {
		return 0
	}
	for id, st := range h.tabs {
		if st.ActiveSnapshotID == want {
			return id
		}
	}
	return 0
}
