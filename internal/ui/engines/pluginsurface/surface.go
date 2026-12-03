// Package pluginsurface 承载编译期隔离的声明式插件 UI 表面投影状态与校验逻辑。
// 本包仅依赖 mygo/ui、internal/ui/tokens/theme 与 pkg/uischema，严禁引用 plugin/host 或 pluginsdk；
// 原生组件渲染见 render.go。
package pluginsurface

import (
	"encoding/json"
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/tokens/theme"
)

// Surface 是宿主按帧合批器投递给 UI 层的不可变声明式快照。
type Surface struct {
	Owner      string
	OwnerName  string
	Generation string
	Revision   uint64
	Document   uischema.Document
}

// ActionCallback 是宿主注入的纯值动作派发回调，携带点击时屏幕快照的实例代际。
type ActionCallback func(owner, generation string, ev uischema.ActionEvent) error

// Palette 直接复用全站统一的 theme.Palette，确保插件声明式表面与主窗口色板及明暗动效完全同频。
type Palette = theme.Palette

type draftState struct {
	generation      string
	revision        uint64
	textValues      map[string]*string
	boolValues      map[string]bool
	selectValues    map[string]string
	validationError string
}

// State 持有主窗口上的插件声明式表面快照及本地表单草稿态（仅在主 UI 线程读写，绝不写入 preferences.json）。
type State struct {
	surfaces []Surface
	drafts   map[string]*draftState
	scroll   ui.ScrollState
	onAction ActionCallback
}

// NewState 创建声明式插件表面渲染状态。
func NewState(onAction ActionCallback) *State {
	return &State{onAction: onAction}
}

// SetActionCallback 更新动作提交回调。
func (st *State) SetActionCallback(fn ActionCallback) {
	if st == nil {
		return
	}
	st.onAction = fn
}

func draftKey(owner, docID string) string {
	return owner + "\x00" + docID
}

// HasSurfaces 返回当前是否存在已投影的声明式插件文档。
func (st *State) HasSurfaces() bool {
	return st != nil && len(st.surfaces) > 0
}

// SetSurfaces 在主线程整体替换来自合批器的不可变 UI 快照列表，
// 同步维护本地表单草稿态（不写入 preferences.json），并丢弃已退出/换代文档的旧草稿。
func (st *State) SetSurfaces(surfaces []Surface) {
	if st == nil {
		return
	}
	if len(surfaces) == 0 {
		st.surfaces = nil
		st.drafts = nil
		return
	}
	next := make([]Surface, len(surfaces))
	alive := make(map[string]struct{}, len(surfaces))
	if st.drafts == nil {
		st.drafts = make(map[string]*draftState, len(surfaces))
	}
	for i, s := range surfaces {
		cp := Surface{
			Owner:      s.Owner,
			OwnerName:  s.OwnerName,
			Generation: s.Generation,
			Revision:   s.Revision,
			Document:   s.Document.Clone(),
		}
		next[i] = cp
		key := draftKey(cp.Owner, cp.Document.ID)
		alive[key] = struct{}{}
		st.syncDraft(key, cp)
	}
	for k := range st.drafts {
		if _, ok := alive[k]; !ok {
			delete(st.drafts, k)
		}
	}
	st.surfaces = next
}

// Surfaces 返回当前已投影的声明式 UI 快照副本（纯读）。
func (st *State) Surfaces() []Surface {
	if st == nil || len(st.surfaces) == 0 {
		return nil
	}
	out := make([]Surface, len(st.surfaces))
	for i, s := range st.surfaces {
		out[i] = Surface{
			Owner:      s.Owner,
			OwnerName:  s.OwnerName,
			Generation: s.Generation,
			Revision:   s.Revision,
			Document:   s.Document.Clone(),
		}
	}
	return out
}

func (st *State) syncDraft(key string, s Surface) {
	if s.Document.Kind != uischema.KindForm && s.Document.Kind != uischema.KindSettings {
		delete(st.drafts, key)
		return
	}
	draft := st.drafts[key]
	if draft == nil || draft.generation != s.Generation || draft.revision != s.Revision {
		draft = &draftState{
			generation:   s.Generation,
			revision:     s.Revision,
			textValues:   make(map[string]*string),
			boolValues:   make(map[string]bool),
			selectValues: make(map[string]string),
		}
		for _, fld := range s.Document.Fields {
			switch fld.Kind {
			case uischema.FieldText:
				v, _ := fld.StringValue()
				val := v
				draft.textValues[fld.ID] = &val
			case uischema.FieldToggle:
				v, _ := fld.BoolValue()
				draft.boolValues[fld.ID] = v
			case uischema.FieldSelect:
				v, _ := fld.StringValue()
				draft.selectValues[fld.ID] = v
			}
		}
		st.drafts[key] = draft
	}
}

// SubmitAction 根据当前最新快照与本地表单草稿构造 ActionEvent，
// 先经 uischema.ValidateAction 校验，全部合法后携带绘制时的实例代际调用注入的动作回调；绝不改写 preferences.json。
func (st *State) SubmitAction(owner, docID, actionID string) error {
	return st.submitAction(owner, "", 0, docID, actionID)
}

// SubmitActionForGeneration 按点击发生时屏幕快照的实例代际 expectedGeneration 提交动作；
// 若当前已换代或已移除则拒绝，绝不把旧代点击串投给新代进程。
func (st *State) SubmitActionForGeneration(owner, expectedGeneration, docID, actionID string) error {
	if expectedGeneration == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	return st.submitAction(owner, expectedGeneration, 0, docID, actionID)
}

// SubmitActionForRevision 按按钮绘制时屏幕快照的实例代际 expectedGeneration 与文档修订 expectedRevision 提交动作；
// 若后台已更新到更新修订或换代则直接拒绝，绝不让旧绘制按钮提交未曾展示给用户的后台新修订。
func (st *State) SubmitActionForRevision(owner, expectedGeneration, docID string, expectedRevision uint64, actionID string) error {
	if expectedGeneration == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	if expectedRevision == 0 {
		return fmt.Errorf("plugin surface revision must be positive")
	}
	return st.submitAction(owner, expectedGeneration, expectedRevision, docID, actionID)
}

func (st *State) submitAction(owner, expectedGeneration string, expectedRevision uint64, docID, actionID string) error {
	if st == nil {
		return fmt.Errorf("plugin surface state is nil")
	}
	var (
		target Surface
		found  bool
	)
	for _, s := range st.surfaces {
		if s.Owner == owner && s.Document.ID == docID {
			if expectedGeneration != "" && s.Generation != expectedGeneration {
				return fmt.Errorf("plugin surface %s/%s generation mismatch: displayed=%s current=%s", owner, docID, expectedGeneration, s.Generation)
			}
			if expectedRevision != 0 && s.Revision != expectedRevision {
				return fmt.Errorf("plugin surface %s/%s revision mismatch: displayed=%d current=%d", owner, docID, expectedRevision, s.Revision)
			}
			target = s
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("plugin surface %s/%s not found", owner, docID)
	}

	key := draftKey(owner, docID)
	draft := st.drafts[key]
	values := make(map[string]json.RawMessage)

	if target.Document.Kind == uischema.KindForm || target.Document.Kind == uischema.KindSettings {
		for _, fld := range target.Document.Fields {
			switch fld.Kind {
			case uischema.FieldText:
				val := ""
				if draft != nil && draft.textValues[fld.ID] != nil {
					val = *draft.textValues[fld.ID]
				} else if sv, ok := fld.StringValue(); ok {
					val = sv
				}
				raw, err := json.Marshal(val)
				if err != nil {
					return err
				}
				values[fld.ID] = raw
			case uischema.FieldToggle:
				val := false
				if draft != nil {
					val = draft.boolValues[fld.ID]
				} else if bv, ok := fld.BoolValue(); ok {
					val = bv
				}
				raw, err := json.Marshal(val)
				if err != nil {
					return err
				}
				values[fld.ID] = raw
			case uischema.FieldSelect:
				val := ""
				if draft != nil {
					val = draft.selectValues[fld.ID]
				} else if sv, ok := fld.StringValue(); ok {
					val = sv
				}
				raw, err := json.Marshal(val)
				if err != nil {
					return err
				}
				values[fld.ID] = raw
			}
		}
	}

	ev := uischema.ActionEvent{
		DocumentID: target.Document.ID,
		Revision:   target.Revision,
		ActionID:   actionID,
		Values:     values,
	}
	if err := uischema.ValidateAction(target.Document, ev); err != nil {
		if draft != nil {
			draft.validationError = "请检查必填字段与有效选项"
		}
		return err
	}
	if draft != nil {
		draft.validationError = ""
	}
	if st.onAction != nil {
		return st.onAction(owner, target.Generation, ev)
	}
	return nil
}
