// market_signals.go 提供与 *stateext.HubState 绑定的 MyGo 1.0 信号协调器，
// 使顶栏面包屑、扩展中心主页面、筛选条与顶层 Overlay 弹窗共享响应式信号并随组件卸载自动回收。
package market

import (
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// HubSignals 维护与单个 *stateext.HubState 对应的全部 1.0 响应式信号（主线程读写）。
type HubSignals struct {
	st   *stateext.HubState
	refs int

	Rev               *ui.Signal[uint64]
	ActiveTab         *ui.Signal[stateext.HubTab]
	DrillCollectionID *ui.Signal[string]
	SelectedServerID  *ui.Signal[string]

	SkillsQuery     *ui.Signal[string]
	ConnectorsQuery *ui.Signal[string]
	PluginsQuery    *ui.Signal[string]

	SkillsFocus     *ui.Signal[string]
	ConnectorsFocus *ui.Signal[string]
	PluginsFocus    *ui.Signal[string]

	SkillsFilter     *ui.Signal[string]
	ConnectorsFilter *ui.Signal[string]
	PluginsFilter    *ui.Signal[string]

	SelectedProjectPath  *ui.Signal[string]
	SelectedSourceID     *ui.Signal[string]
	FocusedEntryID       *ui.Signal[string]
	OpenMenu             *ui.Signal[string]
	SourcesModalOpen     *ui.Signal[bool]
	CommunityConfirmOpen *ui.Signal[bool]

	DiagFailedOpen *ui.Signal[bool]
	DiagWarnOpen   *ui.Signal[bool]
	ConflictsOpen  *ui.Signal[bool]

	LocalUploadOpen        *ui.Signal[bool]
	SessionManageConfirmID *ui.Signal[string]
	ExternalMCPConfirmID   *ui.Signal[string]

	TrashOpen          *ui.Signal[bool]
	SkillEditorOpen    *ui.Signal[bool]
	ServerEditorOpen   *ui.Signal[bool]
	DeleteServerOpen   *ui.Signal[bool]
	ToolsModalServerID *ui.Signal[string]

	SkillEditorContent *ui.Signal[string]
	SkillEditorFocus   *ui.Signal[string]
	SkillEditorError   *ui.Signal[string]
	SkillEditorSaving  *ui.Signal[bool]

	ServerEditorFocus  *ui.Signal[string]
	ServerEditorError  *ui.Signal[string]
	ServerEditorSaving *ui.Signal[bool]

	ActionError *ui.Signal[string]

	ViewWidth          *ui.Signal[float32]
	LiveWidth          func() float32
	LiveWidthGen       uint64
	ScrollViewH        *ui.Signal[float32]
	ScrollContentTop   *ui.Signal[float32]
	ScrollContentReady *ui.Signal[bool]
}

type hubSigKey struct {
	ctx *ui.Context
	st  *stateext.HubState
}

var hubSigMap sync.Map // map[hubSigKey]*HubSignals（零互斥锁，按 ui.Context 与 HubState 共享主线程信号）

// AcquireHubSignals 获取或创建与当前 ui.Context 及 st 关联的 1.0 信号协调器，并在当前组件卸载时自动递减引用计数回收。
func AcquireHubSignals(st *stateext.HubState) (*HubSignals, bool) {
	if st == nil {
		return nil, false
	}
	key := hubSigKey{ctx: ui.Current(), st: st}
	var sig *HubSignals
	created := false
	if raw, ok := hubSigMap.Load(key); ok {
		sig = raw.(*HubSignals)
	} else {
		st.EnsureInit()
		cand := &HubSignals{
			st:                     st,
			Rev:                    ui.NewSignal[uint64](0),
			ActiveTab:              ui.NewSignal(st.ActiveTab),
			DrillCollectionID:      ui.NewSignal(st.DrillCollectionID),
			SelectedServerID:       ui.NewSignal(st.SelectedServerID),
			SkillsQuery:            ui.NewSignal(st.SkillsQuery),
			ConnectorsQuery:        ui.NewSignal(st.ConnectorsQuery),
			PluginsQuery:           ui.NewSignal(st.PluginsQuery),
			SkillsFocus:            ui.NewSignal(st.SkillsFocusField),
			ConnectorsFocus:        ui.NewSignal(st.ConnectorsFocusField),
			PluginsFocus:           ui.NewSignal(st.PluginsFocusField),
			SkillsFilter:           ui.NewSignal(st.Market.FilterFor(stateext.TabSkills)),
			ConnectorsFilter:       ui.NewSignal(st.Market.FilterFor(stateext.TabConnectors)),
			PluginsFilter:          ui.NewSignal(st.Market.FilterFor(stateext.TabPlugins)),
			SelectedProjectPath:    ui.NewSignal(st.Market.SelectedProjectPath),
			SelectedSourceID:       ui.NewSignal(st.Market.SelectedSourceID),
			FocusedEntryID:         ui.NewSignal(st.Market.FocusedEntryID),
			OpenMenu:               ui.NewSignal(st.Market.OpenMenu),
			SourcesModalOpen:       ui.NewSignal(st.Market.SourcesModal.Open),
			CommunityConfirmOpen:   ui.NewSignal(st.Market.CommunityConfirm.Open),
			DiagFailedOpen:         ui.NewSignal(st.Market.DiagFailedOpen),
			DiagWarnOpen:           ui.NewSignal(st.Market.DiagWarnOpen),
			ConflictsOpen:          ui.NewSignal(st.Market.ConflictsOpen || st.DiffConflict != nil),
			LocalUploadOpen:        ui.NewSignal(st.LocalUpload.Open),
			SessionManageConfirmID: ui.NewSignal(strings.TrimSpace(st.SessionManageConfirmPluginID)),
			ExternalMCPConfirmID:   ui.NewSignal(strings.TrimSpace(st.ExternalMCPConfirmPluginID)),
			TrashOpen:              ui.NewSignal(st.TrashTarget != nil),
			SkillEditorOpen:        ui.NewSignal(st.SkillEditor.Open),
			ServerEditorOpen:       ui.NewSignal(st.ServerEditor.Open),
			DeleteServerOpen:       ui.NewSignal(st.DeleteServerTarget != nil),
			ToolsModalServerID:     ui.NewSignal(strings.TrimSpace(st.ToolsModalServerID)),
			SkillEditorContent:     ui.NewSignal(st.SkillEditor.Content),
			SkillEditorFocus:       ui.NewSignal(st.SkillEditor.FocusField),
			SkillEditorError:       ui.NewSignal(st.SkillEditor.Error),
			SkillEditorSaving:      ui.NewSignal(st.SkillEditor.Saving),
			ServerEditorFocus:      ui.NewSignal(st.ServerEditor.FocusField),
			ServerEditorError:      ui.NewSignal(st.ServerEditor.Error),
			ServerEditorSaving:     ui.NewSignal(st.ServerEditor.Saving),
			ActionError:            ui.NewSignal(st.ActionError),
			ViewWidth:              ui.NewSignal(st.Market.LastWidth),
			ScrollViewH:            ui.NewSignal(st.Market.ScrollViewH),
			ScrollContentTop:       ui.NewSignal(st.Market.ScrollContentTop),
			ScrollContentReady:     ui.NewSignal(st.Market.ScrollContentReady),
		}
		if actual, loaded := hubSigMap.LoadOrStore(key, cand); loaded {
			sig = actual.(*HubSignals)
		} else {
			sig = cand
			created = true
		}
	}
	sig.refs++

	ui.OnCleanup(func() {
		sig.refs--
		if sig.refs <= 0 {
			hubSigMap.CompareAndDelete(key, sig)
		}
	})
	return sig, created
}

// QuerySignal 返回指定分类页签对应的独立搜索词信号。
func (s *HubSignals) QuerySignal(tab stateext.HubTab) *ui.Signal[string] {
	switch stateext.NormalizeHubTab(tab) {
	case stateext.TabConnectors:
		return s.ConnectorsQuery
	case stateext.TabPlugins:
		return s.PluginsQuery
	default:
		return s.SkillsQuery
	}
}

// FocusSignal 返回指定分类页签搜索框对应的 FocusBind 焦点信号。
func (s *HubSignals) FocusSignal(tab stateext.HubTab) *ui.Signal[string] {
	switch stateext.NormalizeHubTab(tab) {
	case stateext.TabConnectors:
		return s.ConnectorsFocus
	case stateext.TabPlugins:
		return s.PluginsFocus
	default:
		return s.SkillsFocus
	}
}

// FilterSignal 返回指定分类页签对应的货架筛选信号。
func (s *HubSignals) FilterSignal(tab stateext.HubTab) *ui.Signal[string] {
	switch stateext.NormalizeHubTab(tab) {
	case stateext.TabConnectors:
		return s.ConnectorsFilter
	case stateext.TabPlugins:
		return s.PluginsFilter
	default:
		return s.SkillsFilter
	}
}

// Bump 递增通用修订号，驱动订阅动态列表或状态快照的 Memo 与视图分支刷新。
func (s *HubSignals) Bump() {
	if s == nil {
		return
	}
	s.Rev.Update(func(v uint64) uint64 { return v + 1 })
}

// SyncFromState 将普通 *stateext.HubState 字段合批同步至全部 1.0 信号并递增修订号。
func (s *HubSignals) SyncFromState() {
	if s == nil || s.st == nil {
		return
	}
	st := s.st
	st.EnsureInit()
	s.ActiveTab.Set(st.ActiveTab)
	s.DrillCollectionID.Set(st.DrillCollectionID)
	s.SelectedServerID.Set(st.SelectedServerID)
	s.SkillsQuery.Set(st.SkillsQuery)
	s.ConnectorsQuery.Set(st.ConnectorsQuery)
	s.PluginsQuery.Set(st.PluginsQuery)
	s.SkillsFocus.Set(st.SkillsFocusField)
	s.ConnectorsFocus.Set(st.ConnectorsFocusField)
	s.PluginsFocus.Set(st.PluginsFocusField)
	s.SkillsFilter.Set(st.Market.FilterFor(stateext.TabSkills))
	s.ConnectorsFilter.Set(st.Market.FilterFor(stateext.TabConnectors))
	s.PluginsFilter.Set(st.Market.FilterFor(stateext.TabPlugins))
	s.SelectedProjectPath.Set(st.Market.SelectedProjectPath)
	s.SelectedSourceID.Set(st.Market.SelectedSourceID)
	s.FocusedEntryID.Set(st.Market.FocusedEntryID)
	s.OpenMenu.Set(st.Market.OpenMenu)
	s.SourcesModalOpen.Set(st.Market.SourcesModal.Open)
	s.CommunityConfirmOpen.Set(st.Market.CommunityConfirm.Open)
	s.DiagFailedOpen.Set(st.Market.DiagFailedOpen)
	s.DiagWarnOpen.Set(st.Market.DiagWarnOpen)
	s.ConflictsOpen.Set(st.Market.ConflictsOpen || st.DiffConflict != nil)
	s.LocalUploadOpen.Set(st.LocalUpload.Open)
	s.SessionManageConfirmID.Set(strings.TrimSpace(st.SessionManageConfirmPluginID))
	s.ExternalMCPConfirmID.Set(strings.TrimSpace(st.ExternalMCPConfirmPluginID))
	s.TrashOpen.Set(st.TrashTarget != nil)
	s.SkillEditorOpen.Set(st.SkillEditor.Open)
	s.ServerEditorOpen.Set(st.ServerEditor.Open)
	s.DeleteServerOpen.Set(st.DeleteServerTarget != nil)
	s.ToolsModalServerID.Set(strings.TrimSpace(st.ToolsModalServerID))
	s.SkillEditorContent.Set(st.SkillEditor.Content)
	s.SkillEditorFocus.Set(st.SkillEditor.FocusField)
	s.SkillEditorError.Set(st.SkillEditor.Error)
	s.SkillEditorSaving.Set(st.SkillEditor.Saving)
	s.ServerEditorFocus.Set(st.ServerEditor.FocusField)
	s.ServerEditorError.Set(st.ServerEditor.Error)
	s.ServerEditorSaving.Set(st.ServerEditor.Saving)
	s.ActionError.Set(st.ActionError)
	if st.Market.LastWidth > 0 {
		s.ViewWidth.Set(st.Market.LastWidth)
	}
	if st.Market.ScrollViewH > 0 {
		s.ScrollViewH.Set(st.Market.ScrollViewH)
	}
	s.ScrollContentTop.Set(st.Market.ScrollContentTop)
	s.ScrollContentReady.Set(st.Market.ScrollContentReady)
	s.Rev.Update(func(v uint64) uint64 { return v + 1 })
}

// BindLiveWidth 将宿主同帧容器宽度读取器绑定到信号图，并在当前组件卸载时按世代号安全恢复旧绑定。
func (s *HubSignals) BindLiveWidth(liveWidth func() float32) {
	if s == nil || liveWidth == nil {
		return
	}
	// 因为 page.Size() 在画完后才更新，所以绑定宿主同帧内宽读取器，配合世代号防止重挂载时旧清理覆盖。
	s.LiveWidthGen++
	gen := s.LiveWidthGen
	prev := s.LiveWidth
	s.LiveWidth = liveWidth
	ui.OnCleanup(func() {
		if s.LiveWidthGen == gen {
			s.LiveWidth = prev
		}
	})
}

// PeekViewWidth 无订阅读取当前可用宽度，供滑轨过渡动画初始化使用。
func (s *HubSignals) PeekViewWidth() float32 {
	if s == nil {
		return 0
	}
	if s.LiveWidth != nil {
		if w := ui.Untrack(s.LiveWidth); w > 0 {
			return w
		}
	}
	if s.ViewWidth != nil {
		if w := s.ViewWidth.Peek(); w > 0 {
			return w
		}
	}
	if s.st != nil {
		return s.st.Market.LastWidth
	}
	return 0
}

// ReadViewWidth 返回扩展中心当前帧可用宽：优先调用宿主绑定的响应式读取器，避免跨断点拖窗时滞后一帧读 page.Size()。
func (s *HubSignals) ReadViewWidth() float32 {
	if s == nil {
		return 0
	}
	if s.LiveWidth != nil {
		if w := s.LiveWidth(); w > 0 {
			return w
		}
	}
	if s.ViewWidth != nil {
		if w := s.ViewWidth.Get(); w > 0 {
			return w
		}
	}
	if s.st != nil {
		return s.st.Market.LastWidth
	}
	return 0
}

// SyncHubState 在外部宿主、异步回调或单测直接修改 HubState 后，将状态推送至全部已挂载的 1.0 信号图。
func SyncHubState(st *stateext.HubState) {
	if st == nil {
		return
	}
	var list []*HubSignals
	hubSigMap.Range(func(k, v any) bool {
		if k.(hubSigKey).st == st {
			list = append(list, v.(*HubSignals))
		}
		return true
	})
	for _, sig := range list {
		sig.SyncFromState()
	}
}

// WatchExternalRevision 监听外部修订号信号变更并触发 syncFn（跳过挂载期首次同步触发，避免构建期产生 OwnedWrites）。
func WatchExternalRevision(rev *ui.Signal[uint64], syncFn func()) {
	if rev == nil || syncFn == nil {
		return
	}
	WatchAfterInit(rev.Get, func(uint64) { syncFn() })
}

// WatchAfterInit 监听响应式读源，仅在首次初始化后的真实变更时执行 fn，免疫 MyGo 1.0 挂载期首次同步触发。
func WatchAfterInit[T comparable](read func() T, fn func(cur T)) {
	if read == nil || fn == nil {
		return
	}
	first := true
	ui.Watch(read, func(cur, _ T) {
		if first {
			first = false
			return
		}
		fn(cur)
	})
}

// SyncSignalOnRev 在修订号信号变更后（跳过首帧）从 read 同步更新目标信号，消除重复 Watch 样板。
func SyncSignalOnRev[T comparable](rev *ui.Signal[uint64], dst *ui.Signal[T], read func() T) {
	if rev == nil || dst == nil || read == nil {
		return
	}
	WatchAfterInit(rev.Get, func(uint64) { dst.Set(read()) })
}

// OnRev 将状态读取绑定到修订信号，返回在每次修订递增时重新求值的响应式读函数。
func OnRev[T any](rev *ui.Signal[uint64], read func() T) func() T {
	return func() T {
		_ = rev.Get()
		return read()
	}
}

// WithSync 将状态修改回调与信号图同步打包为无参动作回调，消除重复的闭包样板。
func WithSync(action, syncFn func()) func() {
	return func() {
		if action != nil {
			action()
		}
		if syncFn != nil {
			syncFn()
		}
	}
}

// BumpRev 递增目标修订号信号，触发订阅方刷新。
func BumpRev(rev *ui.Signal[uint64]) {
	if rev == nil {
		return
	}
	rev.Update(func(v uint64) uint64 { return v + 1 })
}

// LiveColors 聚合扩展中心与市场通用的响应式主题色闭包与表面样式，避免在每个组件内重复定义 ColorOf/StyleOf。
type LiveColors struct {
	R        ui.Reader[theme.Palette]
	Ink      func() s.Color
	InkMuted func() s.Color
	InkFaint func() s.Color
	Accent   func() s.Color
	Danger   func() s.Color
	Warning  func() s.Color
}

// NewLiveColors 基于 p 构造跟随窗口响应式主题绑定的常用色闭包集合。
func NewLiveColors() LiveColors {
	r := theme.Reader()
	return LiveColors{
		R:        r,
		Ink:      theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink }),
		InkMuted: theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted }),
		InkFaint: theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint }),
		Accent:   theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent }),
		Danger:   theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger }),
		Warning:  theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning }),
	}
}

// CardBox 返回标准 SettingsCard 底 + SettingsCardBorder 边框 + RBtn 圆角的响应式样式。
func (c LiveColors) CardBox() s.Attr {
	return theme.StyleOf(c.R, func(cur theme.Palette) s.Attr {
		return s.Of(s.Radius(cur.RBtn), s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder))
	})
}

// InputPanel 返回标准 Input 浅底 + LineSoft 上分隔线的响应式面板样式。
func (c LiveColors) InputPanel() s.Attr {
	return theme.StyleOf(c.R, func(cur theme.Palette) s.Attr {
		return s.Of(s.Background(cur.Input), s.BorderColor(cur.LineSoft))
	})
}

// FieldBox 返回标准输入框外壳（Input 底、悬停 Line、聚焦 Accent 描边与 FieldFocusSpec 过渡）响应式样式。
func (c LiveColors) FieldBox() s.Attr {
	return theme.StyleOf(c.R, func(cur theme.Palette) s.Attr {
		return s.Of(
			s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
			s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
			s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.55))),
			motion.SanitizeSpec(motion.FieldFocusSpec(), cur.Animating),
		)
	})
}
