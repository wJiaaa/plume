// Package pluginsurface 承载编译期隔离的原生轻槽位插件 UI 投影状态、渲染引擎与零 IPC 工具行求值器。
// 本包仅依赖 mygo/ui、internal/ui/{tokens,atoms,molecules} 与 pkg/uischema，严禁引用 *app、业务领域包、plugin/host 或 pluginsdk；
// 动作草稿与校验见 action.go，原生槽位与节点渲染见 render.go、render_nodes.go、render_controls.go，原生设置页模型与渲染见 settings_model.go、render_settings.go、render_settings_controls.go，零 IPC 工具行求值见 toolline.go。
package pluginsurface

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/tokens/theme"
)

// Surface 是宿主按帧合批器投递给 UI 层的不可变原生轻槽位声明式快照。
type Surface struct {
	Owner      string
	OwnerName  string
	Generation string
	SessionID  string
	Revision   uint64
	Document   uischema.Document
}

// ActionCallback 是宿主注入的纯值动作派发回调，携带点击时屏幕快照的实例代际。
type ActionCallback func(owner, generation string, ev uischema.ActionEvent) error

// Palette 直接复用全站统一的 theme.Palette，确保插件轻槽位与主窗口色板及明暗动效完全同频。
// 注：internal/plugin/runtime/plugins_test.go 仍依赖此导出别名，待跨 L1/L3 统一收口后再移除。
type Palette = theme.Palette

// State 持有主窗口上的原生轻槽位快照索引、本地表单草稿态与零 IPC 工具行规则索引。
// 仅在主 UI 线程读写，草稿态绝不写入全局 preferences.json。
type State struct {
	rev               *ui.Signal[uint64]
	scopeRevs         map[string]*scopeWatch
	surfaces          []Surface
	bySlot            map[uischema.SlotKind][]Surface
	drafts            map[string]*draftState
	settingsUI        map[string]*nativeSettingsUIState
	toolRulesByOwner  map[string][]uischema.ToolLineRule
	toolRuleOwners    []string
	toolRuleIndex     map[string]uischema.ToolLineRule
	replyRulesByOwner map[string][]compiledReplyRule
	replyRuleOwners   []string
	replyRules        []compiledReplyRule
	replyRuleVersion  uint64
	gestureSeq        uint64
	onAction          ActionCallback
}

// NewState 创建原生轻槽位插件渲染状态。
func NewState(onAction ActionCallback) *State {
	return &State{
		rev:      ui.NewSignal(uint64(0)),
		onAction: onAction,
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

func cloneSurface(s Surface) Surface {
	return Surface{
		Owner:      s.Owner,
		OwnerName:  s.OwnerName,
		Generation: s.Generation,
		SessionID:  s.SessionID,
		Revision:   s.Revision,
		Document:   s.Document.Clone(),
	}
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
	if c := cmp.Compare(a.Document.Priority, b.Document.Priority); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Owner, b.Owner); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Document.ID, b.Document.ID); c != 0 {
		return c
	}
	return cmp.Compare(a.SessionID, b.SessionID)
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
// 按 Document.Priority 升序、Owner 与 Document.ID 重建槽位索引与本地草稿态，
// 丢弃已退出或换代文档的旧草稿，并递增响应式版本号驱动 Retained 视图增量重绘。
func (st *State) SetSurfaces(surfaces []Surface) {
	if st == nil {
		return
	}
	if len(surfaces) == 0 {
		st.surfaces = nil
		st.bySlot = nil
		st.drafts = nil
		st.settingsUI = nil
		st.bumpRev()
		st.syncScopeRevs()
		return
	}
	next := make([]Surface, len(surfaces))
	for i, s := range surfaces {
		next[i] = cloneSurface(s)
	}
	slices.SortStableFunc(next, compareSurfaces)

	bySlot := make(map[uischema.SlotKind][]Surface)
	alive := make(map[string]struct{}, len(next))
	if st.drafts == nil {
		st.drafts = make(map[string]*draftState, len(next))
	}
	for _, cp := range next {
		bySlot[cp.Document.Slot] = append(bySlot[cp.Document.Slot], cp)
		key := draftKey(cp.Owner, cp.Document.ID)
		alive[key] = struct{}{}
		st.syncDraft(key, cp)
	}
	for k := range st.drafts {
		if _, ok := alive[k]; !ok {
			delete(st.drafts, k)
		}
	}
	for k := range st.settingsUI {
		if _, ok := alive[k]; !ok {
			delete(st.settingsUI, k)
		}
	}
	st.surfaces = next
	st.bySlot = bySlot
	st.bumpRev()
	st.syncScopeRevs()
}

func (st *State) settingsUIState(key string) *nativeSettingsUIState {
	if st == nil {
		return newNativeSettingsUIState()
	}
	if st.settingsUI == nil {
		st.settingsUI = make(map[string]*nativeSettingsUIState)
	}
	uiSt := st.settingsUI[key]
	if uiSt == nil {
		uiSt = newNativeSettingsUIState()
		st.settingsUI[key] = uiSt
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

// EnvSectionsForPosition 返回挂载在指定会话环境卡片位置（EnvPosition）的 env_section 快照副本。
// 文档未显式指定 Position 时按 EffectivePosition() 归入 EnvPositionAfterTools。
func (st *State) EnvSectionsForPosition(pos uischema.EnvPosition) []Surface {
	if st == nil || !pos.Valid() {
		return nil
	}
	return cloneSurfaces(st.envSectionSurfaces(pos))
}

// NativeSettingsFor 返回指定插件声明的 native_settings 原生配置表单快照副本。
func (st *State) NativeSettingsFor(owner string) []Surface {
	if st == nil || owner == "" {
		return nil
	}
	return cloneSurfaces(st.nativeSettingsSurfaces(owner))
}

// PageSidebarSurface 查找指定插件已发布的 page_sidebar 原生侧栏快照；
// 优先精确匹配 docID（对应清单 uiSlot.id），未命中且该插件仅发布一份 page_sidebar 文档时回落命中该文档。
func (st *State) PageSidebarSurface(owner, docID string) (Surface, bool) {
	if st == nil || owner == "" {
		return Surface{}, false
	}
	src := st.bySlot[uischema.SlotPageSidebar]
	if len(src) == 0 {
		return Surface{}, false
	}
	var fallback *Surface
	count := 0
	for i := range src {
		surf := src[i]
		if surf.Owner != owner {
			continue
		}
		if docID != "" && surf.Document.ID == docID {
			return cloneSurface(surf), true
		}
		if fallback == nil {
			cp := surf
			fallback = &cp
		}
		count++
	}
	if fallback != nil && (docID == "" || count == 1) {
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

func (st *State) slotSurfaces(slot uischema.SlotKind) []Surface {
	return st.slotSurfacesForSession(slot, "")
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

// SetToolLineRules 注册或替换指定插件的零 IPC 工具行摘要规则集合。
// 后注册的插件覆盖同名工具或别名；传入空切片等价于清除该插件的规则。
func (st *State) SetToolLineRules(owner string, rules []uischema.ToolLineRule) {
	if st == nil || owner == "" {
		return
	}
	if len(rules) == 0 {
		st.RemoveToolLineRules(owner)
		return
	}
	valid := make([]uischema.ToolLineRule, 0, len(rules))
	for _, r := range rules {
		if r.Validate() != nil {
			continue
		}
		valid = append(valid, cloneToolLineRule(r))
	}
	if len(valid) == 0 {
		st.RemoveToolLineRules(owner)
		return
	}
	if st.toolRulesByOwner == nil {
		st.toolRulesByOwner = make(map[string][]uischema.ToolLineRule)
	}
	st.toolRulesByOwner[owner] = valid
	st.toolRuleOwners = moveOwnerToTail(st.toolRuleOwners, owner)
	st.rebuildToolRuleIndex()
}

// RemoveToolLineRules 移除指定插件注册的全部工具行摘要规则，并自动恢复被其遮蔽的前序插件规则。
func (st *State) RemoveToolLineRules(owner string) {
	if st == nil || owner == "" || st.toolRulesByOwner == nil {
		return
	}
	if _, exists := st.toolRulesByOwner[owner]; !exists {
		return
	}
	delete(st.toolRulesByOwner, owner)
	st.toolRuleOwners = removeOwner(st.toolRuleOwners, owner)
	st.rebuildToolRuleIndex()
}

// LookupToolLineRule 按主工具名或已声明别名查找当前生效的零 IPC 工具行规则副本。
func (st *State) LookupToolLineRule(toolName string) (uischema.ToolLineRule, bool) {
	if st == nil || toolName == "" || len(st.toolRuleIndex) == 0 {
		return uischema.ToolLineRule{}, false
	}
	rule, ok := st.toolRuleIndex[toolName]
	if !ok {
		return uischema.ToolLineRule{}, false
	}
	return cloneToolLineRule(rule), true
}
