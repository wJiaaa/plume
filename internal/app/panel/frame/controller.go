// controller.go 定义面板容器唯一运行态编排器 Controller、纯值快照模型、构造装配以及只读状态查询入口。
package frame

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	panelbrowser "plume/internal/app/panel/browser"
	"plume/internal/app/panel/files"
	"plume/internal/app/panel/frame/startpane"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/plan"
	"plume/internal/app/panel/preview"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	"plume/internal/app/panel/terminal"
	panelwebpreview "plume/internal/app/panel/webpreview"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/atoms/layout"
)

const externalPluginPanelPrefix = "ext:"

// PanelHeaderState 维护右侧面板顶栏全屏态、激活标签显露、滚轮横滑惯性与中键延迟关闭瞬态（主线程独占，零锁）。
type PanelHeaderState struct {
	Maximized       bool
	RevealActiveTab bool
	LastActiveTabID int
	LastTabCount    int
	LastActiveLabel string
	LastPanelOpen   bool
	LastMaximized   bool
	LastMaxMoving   bool
	LastScrollMaxX  float32
	LastScrollViewW float32
	LastWheelAt     time.Time
	NativeSideways  bool
	WheelTargetX    float32
	WheelActive     bool
	MiddleDownTabID int
}

// PluginPanelMeta 缓存动态插件面板在停用或重连前的最后展示元信息（主线程独占，零锁）。
type PluginPanelMeta struct {
	Title string
	Icon  *ui.SVG
}

// OpenRequest 描述向 Controller.Open 提交的面板标签打开或单实例复用请求。
type OpenRequest struct {
	Kind           statewf.PanelTabKind
	Scope          statewf.PanelOwnerKey
	Key            string
	Title          string
	Icon           *ui.SVG
	RestoreVersion int
	InitialBlob    json.RawMessage
	// Init 在分配或复用权威 TabRef 后、挂载入布局及执行 SetVisible/聚焦/单点落盘/通知前同步执行。
	// 非 nil 时替代 leaf.Restore；若返回非 nil 错误则中止打开且不留空壳标签。
	Init       func(ref statewf.PanelTabRef, created, poppedOut bool) error
	Multiple   bool
	OpenPanel  bool
	Background bool
}

// LayoutSnapshot 是指定会话面板布局的不可变纯值快照，所有切片均为独立副本，绝不泄露内部可变状态。
type LayoutSnapshot struct {
	Scope         statewf.PanelOwnerKey
	Open          bool
	Maximized     bool
	Width         float32
	VerticalShare float32
	ActiveTabID   int
	ActiveKey     string
	Tabs          []statewf.PanelTabRef
	Detached      []statewf.PanelTabRef
	DeferredCount int
}

type scopeLayout struct {
	Open              bool
	Maximized         bool
	Width             float32
	VerticalShare     float32
	VertDragActive    bool
	VertDragStartH    float32
	VertDragDeltaY    float32
	Tabs              []statewf.PanelTabRef
	ActiveTabID       int
	DeferredTabs      []stateprefs.SavedPanelTab
	DeferredOpen      bool
	DeferredActiveKey string
	Hydrated          bool
}

type detachedTab struct {
	Ref         statewf.PanelTabRef
	OriginOwner statewf.PanelOwnerKey
	Title       string
	Icon        *ui.SVG
	MountSeq    uint64
	NewWebView  func(mygo.WebViewOptions) (*mygo.WebView, error)
}

type tabShellMeta struct {
	Title       string
	Icon        *ui.SVG
	StartScroll *ui.ScrollState
	MountSeq    uint64
}

// panelClosingGhost 暂存关闭最后一个停靠标签页后、面板收起动画期间用于平滑退场的展示快照，
// 防止第 1 帧蒸发变白与顶栏标签/+ 号闪灭瞬移；待折叠完成、重开、切会话或兜底定时器触发时幂等释放。
type panelClosingGhost struct {
	sessionID   string
	tab         statewf.PanelTabRef
	slots       []panelHeaderSlot
	activeKey   panelHeaderSlotKey
	showPopout  bool
	cancelFlush func()
}

// Controller 是右侧多标签面板容器的唯一运行态编排器（主线程独占，零锁）。
type Controller struct {
	app  *state.App
	host *Host

	activeScope        statewf.PanelOwnerKey
	layouts            map[string]*scopeLayout
	detached           map[int]*detachedTab
	tabShell           map[int]*tabShellMeta
	leaves             map[statewf.PanelTabKind]statewf.LeafPanel
	panelHandle        ui.Element
	panelUICtx         *ui.Context
	panelUICtxRefs     int
	panelLastBodyW     float32
	closingGhost       *panelClosingGhost
	resizer            layout.EdgeResizerState
	tabScroll          *ui.ScrollState
	header             PanelHeaderState
	addBtnHandle       ui.Element
	startPane          statewf.StartPaneState
	pluginMeta         map[string]PluginPanelMeta
	pendingTermFocusID int
	reconcileScheduled bool
	startHarvest       startpane.HarvestCache
	nextTabID          int
	nextMountSeq       uint64
}

// NewController 创建并初始化右侧面板容器唯一运行态编排器，自动装配内置叶子面板实现并接线默认宿主回调。
func NewController(a *state.App, h *Host) *Controller {
	host := h.orEmpty()
	ensureLeafHosts(host)
	ctrl := &Controller{
		app:         a,
		host:        host,
		activeScope: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: strings.TrimSpace(a.PanelSessionID())},
		layouts:     map[string]*scopeLayout{},
		detached:    map[int]*detachedTab{},
		tabShell:    map[int]*tabShellMeta{},
		leaves:      map[statewf.PanelTabKind]statewf.LeafPanel{},
		pluginMeta:  map[string]PluginPanelMeta{},
	}
	if h != nil {
		h.Ctrl = ctrl
	}
	ctrl.registerBuiltinLeaves(a)
	ctrl.wireLeafHosts(a)
	return ctrl
}

// bindPanelUICtx 以引用计数绑定主窗口 UI 上下文，避免同窗并存的 BuildMainStageLayout 与
// buildPanelLive 在单一子树卸载时把仍在存活宿主的 panelUICtx 误清为 nil。
func (c *Controller) bindPanelUICtx() {
	if c == nil {
		return
	}
	uiCtx := ui.Current()
	if c.panelUICtx == uiCtx {
		c.panelUICtxRefs++
	} else {
		c.panelUICtx = uiCtx
		c.panelUICtxRefs = 1
	}
	ui.OnCleanup(func() {
		if c.panelUICtx != uiCtx {
			return
		}
		c.panelUICtxRefs--
		if c.panelUICtxRefs <= 0 {
			c.panelUICtx = nil
			c.panelUICtxRefs = 0
		}
	})
}

// activePanelUICtx 返回当前已挂载面板宿主绑定的 *ui.Context，优先返回面板自身挂载上下文，
// 回退主窗口已绑定的 UICtx；纯逻辑无头单测未挂载窗口时返回 nil。
func (c *Controller) activePanelUICtx() *ui.Context {
	if c == nil {
		return nil
	}
	if c.panelUICtx != nil {
		return c.panelUICtx
	}
	if c.app != nil {
		if mw := c.app.MainWindow(); mw != nil {
			return mw.UICtx
		}
	}
	return nil
}

func ensureLeafHosts(h *Host) {
	if h == nil {
		return
	}
	if h.Browser == nil {
		h.Browser = &panelbrowser.Host{}
	}
	if h.Files == nil {
		h.Files = &files.Host{}
	}
	if h.Git == nil {
		h.Git = &git.Host{}
	}
	if h.Plan == nil {
		h.Plan = &plan.Host{}
	}
	if h.Preview == nil {
		h.Preview = &preview.Host{}
	}
	if h.SideChat == nil {
		h.SideChat = &panelsidechat.Host{}
	}
	if h.Subagents == nil {
		h.Subagents = &panelsubagents.Host{}
	}
	if h.Terminal == nil {
		h.Terminal = &terminal.Host{}
	}
	if h.WebPreview == nil {
		h.WebPreview = &panelwebpreview.Host{}
	}
}

func (c *Controller) registerBuiltinLeaves(a *state.App) {
	c.leaves[statewf.PanelBrowser] = panelbrowser.NewLeaf(a, c.host.Browser)
	c.leaves[statewf.PanelFiles] = files.NewLeaf(a, c.host.Files)
	c.leaves[statewf.PanelGit] = git.NewLeaf(a, c.host.Git)
	prevLeaf := preview.NewLeaf(a, c.host.Preview)
	c.leaves[statewf.PanelPreview] = prevLeaf
	c.leaves[statewf.PanelReview] = prevLeaf
	c.leaves[statewf.PanelSideChat] = panelsidechat.NewLeaf(a, c.host.SideChat)
	c.leaves[statewf.PanelSubagents] = panelsubagents.NewLeaf(a, c.host.Subagents)
	c.leaves[statewf.PanelTerminal] = terminal.NewLeaf(a, c.host.Terminal)
	c.leaves[statewf.PanelPlan] = plan.NewLeaf(a, c.host.Plan)
	c.leaves[statewf.PanelWebPreview] = panelwebpreview.NewLeaf(a, c.host.WebPreview)
}

func (c *Controller) wireNativeCollabLeafHosts(h *Host) {
	if sch := h.SideChat; sch != nil {
		if sch.ForceClosePanelTab == nil {
			sch.ForceClosePanelTab = func(tabID int) { c.Close(tabID, true) }
		}
		if sch.RequestClosePanelTab == nil {
			sch.RequestClosePanelTab = func(tabID int) { c.Close(tabID, false) }
		}
		if sch.OnPersistNeeded == nil {
			sch.OnPersistNeeded = c.persistForTabID
		}
	}
	if sah := h.Subagents; sah != nil {
		if sah.OnPersistNeeded == nil {
			sah.OnPersistNeeded = c.persistForTabID
		}
	}
}

// RegisterLeaf 注册或替换指定面板种类的 statewf.LeafPanel 实现（传 nil 表示取消注册），便于扩展或测试注入替身。
func (c *Controller) RegisterLeaf(kind statewf.PanelTabKind, leaf statewf.LeafPanel) {
	if c == nil || kind == "" {
		return
	}
	if c.leaves == nil {
		c.leaves = map[statewf.PanelTabKind]statewf.LeafPanel{}
	}
	if leaf == nil {
		delete(c.leaves, kind)
		return
	}
	c.leaves[kind] = leaf
}

// LayoutSnapshot 返回指定会话面板布局的不可变纯值快照（切片独立复制），绝不泄露内部可变引用。
func (c *Controller) LayoutSnapshot(sessionID string) LayoutSnapshot {
	if c == nil {
		return LayoutSnapshot{}
	}
	sid := strings.TrimSpace(sessionID)
	scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}
	if sid == c.activeScope.SessionID {
		scope = c.activeScope
	}
	snap := LayoutSnapshot{Scope: scope}
	if layout := c.layouts[sid]; layout != nil {
		snap.Open = layout.Open
		snap.Maximized = layout.Maximized
		snap.Width = layout.Width
		snap.VerticalShare = layout.VerticalShare
		snap.ActiveTabID = layout.ActiveTabID
		snap.Tabs = slices.Clone(layout.Tabs)
		snap.DeferredCount = len(layout.DeferredTabs)
		for _, ref := range layout.Tabs {
			if ref.ID == layout.ActiveTabID {
				snap.ActiveKey = ref.Key
				break
			}
		}
	}
	for _, id := range c.sortedDetachedIDs() {
		dt := c.detached[id]
		if dt != nil && dt.OriginOwner.SessionID == sid {
			snap.Detached = append(snap.Detached, dt.Ref)
		}
	}
	return snap
}

// CurrentScope 返回当前主窗口激活的面板归属键。
func (c *Controller) CurrentScope() statewf.PanelOwnerKey {
	if c == nil {
		return statewf.PanelOwnerKey{WindowID: state.MainWindowID}
	}
	return c.activeScope
}

// IsPanelOpen 报告当前激活作用域的右侧面板是否处于展开状态。
func (c *Controller) IsPanelOpen() bool {
	if c == nil {
		return false
	}
	if layout := c.layouts[c.activeScope.SessionID]; layout != nil {
		return layout.Open
	}
	return false
}

// IsMaximized 报告当前激活作用域的右侧面板是否处于全屏最大化状态。
func (c *Controller) IsMaximized() bool {
	if c == nil {
		return false
	}
	return c.IsPanelOpen() && c.header.Maximized
}

// IsDraggingResizer 报告右侧面板水平调宽分隔条当前是否正在拖拽。
func (c *Controller) IsDraggingResizer() bool {
	return c != nil && c.resizer.IsDragging()
}

// LastPanelBodyWidth 返回上一次非拖拽/非动画稳态测量到的面板正文宽度。
func (c *Controller) LastPanelBodyWidth() float32 {
	if c == nil {
		return 0
	}
	return c.panelLastBodyW
}

// ActiveTab 返回当前激活作用域的激活停靠标签引用；无标签时返回 false。
func (c *Controller) ActiveTab() (statewf.PanelTabRef, bool) {
	if c == nil {
		return statewf.PanelTabRef{}, false
	}
	return c.activeTabInLayout(c.layouts[c.activeScope.SessionID])
}

// TabByID 在停靠布局与已弹出表中按 tabID 查找对应标签引用。
func (c *Controller) TabByID(tabID int) (statewf.PanelTabRef, bool) {
	if c == nil || tabID <= 0 {
		return statewf.PanelTabRef{}, false
	}
	if dt := c.detached[tabID]; dt != nil {
		return dt.Ref, true
	}
	for _, layout := range c.layouts {
		if layout == nil {
			continue
		}
		for _, ref := range layout.Tabs {
			if ref.ID == tabID {
				return ref, true
			}
		}
	}
	return statewf.PanelTabRef{}, false
}

// HasPopoutTab 报告指定 tabID 当前是否处于已弹出至独立窗口状态。
func (c *Controller) HasPopoutTab(tabID int) bool {
	return c != nil && tabID > 0 && c.detached[tabID] != nil
}

func (c *Controller) isContractPluginKind(kind statewf.PanelTabKind) bool {
	return kind != "" && !isBuiltinPanelKind(kind) && c.leafForKind(kind) == nil
}

// TabMountSeq 返回指定契约插件标签当前的单调挂载世代号（非插件或未知标签返回 0）。
func (c *Controller) TabMountSeq(tabID int) uint64 {
	if c == nil || tabID <= 0 {
		return 0
	}
	if dt := c.detached[tabID]; dt != nil && dt.MountSeq > 0 {
		return dt.MountSeq
	}
	if meta := c.tabShell[tabID]; meta != nil {
		return meta.MountSeq
	}
	return 0
}

// StartPane 返回容器独占持有的「开始」页瞬态状态指针。
func (c *Controller) StartPane() *statewf.StartPaneState {
	if c == nil {
		return nil
	}
	return &c.startPane
}

// HasStartPaneMenuOpen 报告开始页自定义分区或插件子菜单是否处于展开态。
func (c *Controller) HasStartPaneMenuOpen() bool {
	return c != nil && c.startPane.HasOpenMenu()
}

// PanelHandle 返回右侧面板主壳元素句柄（供焦点与布局测试查询）。
func (c *Controller) PanelHandle() ui.Element {
	if c == nil {
		return ui.Element{}
	}
	return c.panelHandle
}

// AddBtnHandle 返回顶栏新建面板按钮元素句柄（供稳定性测试查询）。
func (c *Controller) AddBtnHandle() ui.Element {
	if c == nil {
		return ui.Element{}
	}
	return c.addBtnHandle
}

// TabScroll 返回顶栏标签条横向滚动状态指针。
func (c *Controller) TabScroll() *ui.ScrollState {
	if c == nil {
		return nil
	}
	return kit.EnsureScroll(&c.tabScroll)
}

// HeaderState 返回面板顶栏瞬态状态指针。
func (c *Controller) HeaderState() *PanelHeaderState {
	if c == nil {
		return nil
	}
	return &c.header
}

// MainTabIDsByKind 返回主窗口当前作用域中指定种类的全部停靠标签 ID。
func (c *Controller) MainTabIDsByKind(kind statewf.PanelTabKind) []int {
	if c == nil {
		return nil
	}
	layout := c.layouts[c.activeScope.SessionID]
	if layout == nil || len(layout.Tabs) == 0 {
		return nil
	}
	var ids []int
	for _, ref := range layout.Tabs {
		if ref.Kind == string(kind) {
			ids = append(ids, ref.ID)
		}
	}
	return ids
}

// VisibleTabIDsByKind 返回当前可见（主窗展开激活 + 全部已弹出）的指定种类标签 ID（升序）。
func (c *Controller) VisibleTabIDsByKind(kind statewf.PanelTabKind) []int {
	if c == nil {
		return nil
	}
	var ids []int
	if layout := c.layouts[c.activeScope.SessionID]; layout != nil && layout.Open {
		if act, ok := c.activeTabInLayout(layout); ok && act.Kind == string(kind) {
			ids = append(ids, act.ID)
		}
	}
	for _, id := range c.sortedDetachedIDs() {
		if dt := c.detached[id]; dt != nil && dt.Ref.Kind == string(kind) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (c *Controller) allocateUniqueTabKey(
	layout *scopeLayout,
	kindStr, explicitKey string,
	blob json.RawMessage,
) string {
	used := map[string]struct{}{}
	if layout != nil {
		for _, ref := range layout.Tabs {
			if ref.Key != "" {
				used[ref.Key] = struct{}{}
			}
		}
		for _, def := range layout.DeferredTabs {
			if def.Key != "" {
				used[def.Key] = struct{}{}
			}
		}
	}
	for _, dt := range c.detached {
		if dt != nil && dt.Ref.Key != "" {
			used[dt.Ref.Key] = struct{}{}
		}
	}
	return allocateKeyWithUsed(kindStr, explicitKey, blob, used)
}

func allocateKeyWithUsed(kindStr, explicitKey string, blob json.RawMessage, used map[string]struct{}) string {
	if explicitKey != "" {
		if _, exists := used[explicitKey]; !exists {
			return explicitKey
		}
	}
	switch kindStr {
	case string(statewf.PanelTerminal):
		for n := 1; ; n++ {
			cand := fmt.Sprintf("terminal:%d", n)
			if _, exists := used[cand]; !exists {
				return cand
			}
		}
	case string(statewf.PanelPreview):
		if fp := extractPreviewBlobPath(blob); fp != "" {
			base := "preview:" + fp
			if _, exists := used[base]; !exists {
				return base
			}
			for n := 2; ; n++ {
				cand := fmt.Sprintf("%s#%d", base, n)
				if _, exists := used[cand]; !exists {
					return cand
				}
			}
		}
		for n := 1; ; n++ {
			cand := fmt.Sprintf("preview:%d", n)
			if _, exists := used[cand]; !exists {
				return cand
			}
		}
	default:
		base := kindStr
		if base == "" {
			base = "tab"
		}
		if _, exists := used[base]; !exists {
			return base
		}
		for n := 2; ; n++ {
			cand := fmt.Sprintf("%s:%d", base, n)
			if _, exists := used[cand]; !exists {
				return cand
			}
		}
	}
}

func extractPreviewBlobPath(blob json.RawMessage) string {
	if len(blob) == 0 {
		return ""
	}
	var payload struct {
		FilePath string `json:"filePath"`
	}
	if err := stateprefs.DecodePanelRestoreBlob(blob, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.FilePath)
}

// RebindTabKey 将指定停靠或弹出标签的稳定 Key 原地更新为 newKey（若不与同作用域已有标签冲突），
// 供子智能体等按任务键复用的多实例标签原位重绑 Key 而不克隆重复标签。
func (c *Controller) RebindTabKey(tabID int, newKey string) bool {
	trimmed := strings.TrimSpace(newKey)
	if c == nil || tabID <= 0 || trimmed == "" {
		return false
	}
	if sid, layout, idx := c.findDockedTab(tabID); layout != nil && idx >= 0 {
		for i, ref := range layout.Tabs {
			if i != idx && ref.Key == trimmed {
				return false
			}
		}
		if layout.Tabs[idx].Key == trimmed {
			return true
		}
		layout.Tabs[idx].Key = trimmed
		c.PersistScope(sid)
		return true
	}
	if dt := c.detached[tabID]; dt != nil {
		for id, other := range c.detached {
			if id != tabID && other != nil && other.Ref.Key == trimmed {
				return false
			}
		}
		dt.Ref.Key = trimmed
		return true
	}
	return false
}
