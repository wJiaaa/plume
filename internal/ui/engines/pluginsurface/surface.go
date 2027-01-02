// Package pluginsurface 承载编译期隔离的原生轻槽位插件 UI 投影状态、最终态原生视图输入契约 View 与渲染引擎。
// 本包仅依赖 mygo/ui、internal/ui/{tokens,atoms,molecules} 与 pkg/uischema，严禁引用 *app、业务领域包、plugin/host、pluginapi 或 pluginsdk；
// 原生视图契约见 view.go，草稿状态机见 draft.go，动作校验与手势提交见 action.go，
// 原生槽位与节点渲染见 render.go、render_nodes.go、render_controls.go，设置页模型与渲染见 settings_model.go、render_settings.go、render_settings_controls.go。
package pluginsurface

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
)

// Surface 是宿主按帧合批器投递给 UI 层的不可变原生轻槽位声明式快照。
type Surface struct {
	Owner      string
	OwnerName  string
	Generation string
	SurfaceID  string
	SlotID     string
	SessionID  string
	Revision   uint64
	Document   uischema.Document
}

// ActionCallback 是宿主注入的纯值动作派发回调，携带点击时屏幕快照的实例代际、表面标识与会话作用域。
type ActionCallback func(owner, generation, surfaceID, sessionID string, ev uischema.ActionEvent) error

// HostGestureIssuer 为要求手势确认的轻槽位动作向宿主申请一次性手势令牌。
// 参数依次对应点击快照的插件 ID、实例代际、表面标识、动作 ID 与目标文档 ID；未注入或返回错误时拒绝提交。
type HostGestureIssuer func(owner, generation, surfaceID, actionID, targetID string) (string, error)

// State 持有主窗口上的原生轻槽位快照索引与本地表单草稿态。
// 仅在主 UI 线程读写，草稿态绝不写入全局 preferences.json。
type State struct {
	rev               *ui.Signal[uint64]
	replyHighlightRev *ui.Signal[uint64]
	scopeRevs         map[string]*scopeWatch
	mounted           []*mountedSurface
	mountSeq          uint64
	surfaces          []Surface
	bySlot            map[uischema.SlotKind][]Surface
	drafts            map[draftIdentity]*draftState
	localStates       map[localStateKey]*ui.Signal[string]
	settingsUI        map[surfaceIdentity]*nativeSettingsUIState
	onAction          ActionCallback
	gestureIssuer     HostGestureIssuer
	textResolver      TextResolver
}

// NewState 创建原生轻槽位插件渲染状态。
func NewState(onAction ActionCallback) *State {
	return &State{
		rev:               ui.NewSignal(uint64(0)),
		replyHighlightRev: ui.NewSignal(uint64(0)),
		onAction:          onAction,
	}
}

// ReplyHighlightRev 返回回复实时高亮专用响应式版本号，避免高频跟读进度刷新惊动无关槽位或全量消息流重建。
func (st *State) ReplyHighlightRev() uint64 {
	if st == nil || st.replyHighlightRev == nil {
		return 0
	}
	return st.replyHighlightRev.Get()
}

func (st *State) bumpReplyHighlightRev() {
	if st != nil && st.replyHighlightRev != nil {
		st.replyHighlightRev.Set(st.replyHighlightRev.Peek() + 1)
	}
}

// Rev 返回当前快照版本的响应式读值，在绑定、Effect 或 ui.DynamicOn 中读取时自动订阅 SetSurfaces 更新。
func (st *State) Rev() uint64 {
	if st == nil || st.rev == nil {
		return 0
	}
	return st.rev.Get()
}

// RevPeek 无订阅地读取当前快照版本号。
func (st *State) RevPeek() uint64 {
	if st == nil || st.rev == nil {
		return 0
	}
	return st.rev.Peek()
}

func (st *State) bumpRev() {
	if st != nil && st.rev != nil {
		st.rev.Set(st.rev.Peek() + 1)
	}
}

// SetActionCallback 更新动作提交回调。
func (st *State) SetActionCallback(fn ActionCallback) {
	if st == nil {
		return
	}
	st.onAction = fn
}

// SetGestureIssuer 注入宿主一次性手势签发回调，供 RequiresGesture 按钮、纯图标入口与开始页动作获取真实手势令牌。
func (st *State) SetGestureIssuer(fn HostGestureIssuer) {
	if st == nil {
		return
	}
	st.gestureIssuer = fn
}

type localStateKey struct {
	surface surfaceIdentity
	name    string
}

func (st *State) localStateSignal(ms *mountedSurface, name, initial string) *ui.Signal[string] {
	if st == nil || ms == nil || name == "" {
		return ui.NewSignal(initial)
	}
	if st.localStates == nil {
		st.localStates = make(map[localStateKey]*ui.Signal[string])
	}
	k := localStateKey{surface: surfaceIdentityOf(ms.surfPeek()), name: name}
	if sig := st.localStates[k]; sig != nil {
		return sig
	}
	sig := ui.NewSignal(initial)
	st.localStates[k] = sig
	return sig
}

func cloneSurface(s Surface) Surface {
	cp := s
	cp.Document = s.Document.Clone()
	return cp
}

func cloneSurfaces(src []Surface) []Surface {
	if len(src) == 0 {
		return nil
	}
	out := make([]Surface, len(src))
	for i, s := range src {
		out[i] = cloneSurface(s)
	}
	return out
}

func compareSurfaces(a, b Surface) int {
	return cmp.Or(
		cmp.Compare(a.Document.Priority, b.Document.Priority),
		cmp.Compare(a.Owner, b.Owner),
		cmp.Compare(a.SessionID, b.SessionID),
		cmp.Compare(a.SurfaceID, b.SurfaceID),
		cmp.Compare(a.Document.ID, b.Document.ID),
		cmp.Compare(a.Generation, b.Generation),
	)
}

// HasSurfaces 返回当前是否存在已投影的原生轻槽位文档。
func (st *State) HasSurfaces() bool {
	return st != nil && len(st.surfaces) > 0
}

// HasSlot 返回指定原生轻槽位当前是否存在已投影文档。
func (st *State) HasSlot(slot uischema.SlotKind) bool {
	return st != nil && len(st.bySlot[slot]) > 0
}

// SetSurfaces 在主线程整体替换来自合批器的不可变 UI 快照列表，
// 按 Document.Priority、Owner、SessionID、SurfaceID 与 Document.ID 重建槽位索引并协调本地草稿态，
// 丢弃已退出、切换对象或换代文档的旧草稿（同时立即清空安全输入值），并递增响应式版本号驱动 Retained 视图增量更新。
func (st *State) SetSurfaces(surfaces []Surface) {
	if st == nil {
		return
	}
	if len(surfaces) == 0 {
		for _, draft := range st.drafts {
			draft.wipeSecrets()
		}
		st.surfaces = nil
		st.bySlot = nil
		st.drafts = nil
		st.localStates = nil
		st.settingsUI = nil
		st.bumpRev()
		st.bumpReplyHighlightRev()
		st.syncScopeRevs()
		st.syncMountedSurfaces()
		return
	}
	next := make([]Surface, len(surfaces))
	for i, s := range surfaces {
		next[i] = cloneSurface(s)
	}
	slices.SortStableFunc(next, compareSurfaces)

	bySlot := make(map[uischema.SlotKind][]Surface)
	aliveByID := make(map[surfaceIdentity]Surface, len(next))
	for _, cp := range next {
		bySlot[cp.Document.Slot] = append(bySlot[cp.Document.Slot], cp)
		aliveByID[surfaceIdentityOf(cp)] = cp
	}
	for dk, draft := range st.drafts {
		if surf, ok := aliveByID[dk.surface()]; ok {
			draft.syncFromSurface(surf)
			continue
		}
		// 文档移除、对象切换或实例换代时立即清空安全字段并销毁旧草稿。
		draft.wipeSecrets()
		delete(st.drafts, dk)
	}
	for sid := range st.settingsUI {
		if _, ok := aliveByID[sid]; !ok {
			delete(st.settingsUI, sid)
		}
	}
	for lk := range st.localStates {
		if _, ok := aliveByID[lk.surface]; !ok {
			delete(st.localStates, lk)
		}
	}
	st.surfaces = next
	st.bySlot = bySlot
	st.bumpRev()
	st.bumpReplyHighlightRev()
	st.syncScopeRevs()
	st.syncMountedSurfaces()
}

func (st *State) settingsUIState(surf Surface) *nativeSettingsUIState {
	if st == nil {
		return newNativeSettingsUIState()
	}
	sid := surfaceIdentityOf(surf)
	if st.settingsUI == nil {
		st.settingsUI = make(map[surfaceIdentity]*nativeSettingsUIState)
	}
	uiSt := st.settingsUI[sid]
	if uiSt == nil {
		uiSt = newNativeSettingsUIState()
		st.settingsUI[sid] = uiSt
	}
	return uiSt
}

// Surfaces 返回当前已投影的全部原生轻槽位快照副本（按 Priority 升序 + Owner + Document.ID 排序）。
func (st *State) Surfaces() []Surface {
	if st == nil {
		return nil
	}
	return cloneSurfaces(st.surfaces)
}

// SurfacesForSlot 返回指定原生轻槽位的快照副本（按 Priority 升序 + Owner + Document.ID 排序）。
func (st *State) SurfacesForSlot(slot uischema.SlotKind) []Surface {
	if st == nil {
		return nil
	}
	return cloneSurfaces(st.bySlot[slot])
}

// HomeBackdrop 返回优先级最高的已启用首页背景，没有时为空；返回值只读，调用方不得修改。
func (st *State) HomeBackdrop() *uischema.HomeBackdropSpec {
	if st == nil {
		return nil
	}
	for _, surf := range st.bySlot[uischema.SlotHomeBackdrop] {
		if !surf.Document.Disabled && surf.Document.HomeBackdrop != nil {
			return surf.Document.HomeBackdrop
		}
	}
	return nil
}

// EnvSectionsForPosition 返回挂载在指定会话环境卡片位置（EnvPosition）的 environment_section 快照副本。
// 文档未显式指定 Position 时按 EffectivePosition() 归入 EnvPositionAfterTools。
func (st *State) EnvSectionsForPosition(pos uischema.EnvPosition) []Surface {
	if st == nil || !pos.Valid() {
		return nil
	}
	return cloneSurfaces(st.envSectionSurfaces(pos))
}

// EnvSectionScopes 返回 environment_section 槽位的全局快照以及按会话作用域合并排好序的私有快照映射。
// 每个会话切片均包含全部全局快照与该会话私有快照，并保持 compareSurfaces 稳定排序。
func (st *State) EnvSectionScopes() ([]Surface, map[string][]Surface) {
	if st == nil {
		return nil, nil
	}
	src := st.bySlot[uischema.SlotEnvSection]
	if len(src) == 0 {
		return nil, nil
	}
	var globals []Surface
	var sessionIDs []string
	seenSID := make(map[string]struct{})
	for _, surf := range src {
		if surf.SessionID == "" {
			globals = append(globals, cloneSurface(surf))
			continue
		}
		if _, dup := seenSID[surf.SessionID]; !dup {
			seenSID[surf.SessionID] = struct{}{}
			sessionIDs = append(sessionIDs, surf.SessionID)
		}
	}
	if len(sessionIDs) == 0 {
		return globals, nil
	}
	bySession := make(map[string][]Surface, len(sessionIDs))
	for _, sid := range sessionIDs {
		var scoped []Surface
		for _, surf := range src {
			if surf.SessionID == "" || surf.SessionID == sid {
				scoped = append(scoped, cloneSurface(surf))
			}
		}
		bySession[sid] = scoped
	}
	return globals, bySession
}

// NativeSettingsFor 返回指定插件声明的 native_settings 原生配置表单快照副本。
func (st *State) NativeSettingsFor(owner string) []Surface {
	if st == nil || owner == "" {
		return nil
	}
	return cloneSurfaces(st.nativeSettingsSurfaces(owner))
}

// FooterSurface 查找指定插件已发布的 sidebar_footer_item 悬停浮层快照。
func (st *State) FooterSurface(owner, slotID string) (Surface, bool) {
	return st.findOwnedSlotSurface(uischema.SlotSidebarFooter, owner, slotID)
}

func (st *State) findOwnedSlotSurface(slot uischema.SlotKind, owner, targetID string) (Surface, bool) {
	if st == nil || owner == "" {
		return Surface{}, false
	}
	src := st.bySlot[slot]
	if len(src) == 0 {
		return Surface{}, false
	}
	var docMatch *Surface
	var fallback *Surface
	count := 0
	for i := range src {
		surf := src[i]
		if surf.Owner != owner {
			continue
		}
		if targetID != "" && (surf.SlotID == targetID || surf.SurfaceID == targetID) {
			return cloneSurface(surf), true
		}
		if targetID != "" && surf.Document.ID == targetID && docMatch == nil {
			cp := surf
			docMatch = &cp
		}
		if fallback == nil {
			cp := surf
			fallback = &cp
		}
		count++
	}
	if docMatch != nil {
		return cloneSurface(*docMatch), true
	}
	if fallback != nil && (targetID == "" || count == 1) {
		return cloneSurface(*fallback), true
	}
	return Surface{}, false
}

// SurfacesForSlotForSession 返回指定原生轻槽位在 sessionID 作用域下可见的快照副本：
// 全局快照（SessionID == ""）始终可见，会话私有快照仅在匹配 sessionID 时返回。
func (st *State) SurfacesForSlotForSession(slot uischema.SlotKind, sessionID string) []Surface {
	if st == nil {
		return nil
	}
	return cloneSurfaces(st.slotSurfacesForSession(slot, sessionID))
}

func (st *State) slotSurfacesForSession(slot uischema.SlotKind, sessionID string) []Surface {
	if st == nil {
		return nil
	}
	src := st.bySlot[slot]
	if len(src) == 0 {
		return nil
	}
	var out []Surface
	for _, s := range src {
		if s.SessionID == "" || (sessionID != "" && s.SessionID == sessionID) {
			out = append(out, s)
		}
	}
	return out
}

func (st *State) envSectionSurfaces(pos uischema.EnvPosition) []Surface {
	if st == nil || !pos.Valid() {
		return nil
	}
	src := st.bySlot[uischema.SlotEnvSection]
	if len(src) == 0 {
		return nil
	}
	var out []Surface
	for _, surf := range src {
		if surf.Document.EffectivePosition() == pos {
			out = append(out, surf)
		}
	}
	return out
}

func (st *State) nativeSettingsSurfaces(owner string) []Surface {
	if st == nil || owner == "" {
		return nil
	}
	src := st.bySlot[uischema.SlotNativeSettings]
	if len(src) == 0 {
		return nil
	}
	var out []Surface
	for _, surf := range src {
		if surf.Owner == owner {
			out = append(out, surf)
		}
	}
	return out
}
