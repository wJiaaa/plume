// action.go 维护原生轻槽位文档的信号化表单草稿态同步、必填校验错误收集与防旧代/旧修订动作提交。
package pluginsurface

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
)

type draftState struct {
	generation      string
	revision        uint64
	textValues      map[string]*ui.Signal[string]
	boolValues      map[string]*ui.Signal[bool]
	selectValues    map[string]*ui.Signal[string]
	fieldErrors     map[string]*ui.Signal[string]
	validationError *ui.Signal[string]
}

func draftKey(owner, docID string) string {
	return owner + "\x00" + docID
}

func (st *State) syncDraft(key string, surf Surface) {
	draft := st.drafts[key]
	if draft == nil || draft.generation != surf.Generation || draft.revision != surf.Revision {
		draft = &draftState{
			generation:      surf.Generation,
			revision:        surf.Revision,
			textValues:      make(map[string]*ui.Signal[string]),
			boolValues:      make(map[string]*ui.Signal[bool]),
			selectValues:    make(map[string]*ui.Signal[string]),
			fieldErrors:     make(map[string]*ui.Signal[string]),
			validationError: ui.NewSignal(""),
		}
		initDraftNodes(draft, surf.Document.Nodes)
		st.drafts[key] = draft
	}
}

func initDraftNodes(draft *draftState, nodes []uischema.Node) {
	for _, n := range nodes {
		switch n.Kind {
		case uischema.NodeInput, uischema.NodeShortcut:
			v, _ := n.StringValue()
			draft.textValues[n.ID] = ui.NewSignal(v)
			draft.fieldErrors[n.ID] = ui.NewSignal("")
		case uischema.NodeToggle:
			v, _ := n.BoolValue()
			draft.boolValues[n.ID] = ui.NewSignal(v)
			draft.fieldErrors[n.ID] = ui.NewSignal("")
		case uischema.NodeSelect:
			v, _ := n.StringValue()
			draft.selectValues[n.ID] = ui.NewSignal(v)
			draft.fieldErrors[n.ID] = ui.NewSignal("")
		}
		if len(n.Children) > 0 {
			initDraftNodes(draft, n.Children)
		}
	}
}

func (d *draftState) textSignal(n uischema.Node) *ui.Signal[string] {
	if d != nil {
		if sig := d.textValues[n.ID]; sig != nil {
			return sig
		}
	}
	v, _ := n.StringValue()
	return ui.NewSignal(v)
}

func (d *draftState) boolSignal(n uischema.Node) *ui.Signal[bool] {
	if d != nil {
		if sig := d.boolValues[n.ID]; sig != nil {
			return sig
		}
	}
	v, _ := n.BoolValue()
	return ui.NewSignal(v)
}

func (d *draftState) selectSignal(n uischema.Node) *ui.Signal[string] {
	if d != nil {
		if sig := d.selectValues[n.ID]; sig != nil {
			return sig
		}
	}
	v, _ := n.StringValue()
	return ui.NewSignal(v)
}

func (d *draftState) errorSignal(id string) *ui.Signal[string] {
	if d == nil {
		return nil
	}
	return d.fieldErrors[id]
}

func (d *draftState) clearFieldError(id string) {
	if d == nil {
		return
	}
	if sig := d.fieldErrors[id]; sig != nil {
		sig.Set("")
	}
	if d.validationError != nil {
		d.validationError.Set("")
	}
}

func (d *draftState) clearAllErrors() {
	if d == nil {
		return
	}
	for _, sig := range d.fieldErrors {
		if sig != nil {
			sig.Set("")
		}
	}
	if d.validationError != nil {
		d.validationError.Set("")
	}
}

func (d *draftState) setFieldError(id, msg string) {
	if d == nil {
		return
	}
	if sig := d.fieldErrors[id]; sig != nil {
		sig.Set(msg)
	}
}

// SubmitAction 根据当前最新快照与本地表单草稿构造 ActionEvent 并经 uischema.ValidateAction 校验后提交。
func (st *State) SubmitAction(owner, docID, actionID string) error {
	return st.submitAction(owner, "", 0, docID, actionID, "")
}

// SubmitActionForGeneration 按点击发生时屏幕快照的实例代际 expectedGeneration 提交动作。
func (st *State) SubmitActionForGeneration(owner, expectedGeneration, docID, actionID string) error {
	if expectedGeneration == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	return st.submitAction(owner, expectedGeneration, 0, docID, actionID, "")
}

// SubmitActionForRevision 按按钮绘制时屏幕快照的实例代际 expectedGeneration 与文档修订 expectedRevision 提交动作。
func (st *State) SubmitActionForRevision(owner, expectedGeneration, docID string, expectedRevision uint64, actionID string) error {
	if expectedGeneration == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	if expectedRevision == 0 {
		return fmt.Errorf("plugin surface revision must be positive")
	}
	return st.submitAction(owner, expectedGeneration, expectedRevision, docID, actionID, "")
}

func (st *State) submitUIAction(owner, expectedGeneration, docID string, expectedRevision uint64, actionID string, requiresGesture bool) error {
	if expectedGeneration == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	if expectedRevision == 0 {
		return fmt.Errorf("plugin surface revision must be positive")
	}
	gestureToken := ""
	if requiresGesture && st != nil {
		st.gestureSeq++
		gestureToken = fmt.Sprintf("ui:%d:%d", expectedRevision, st.gestureSeq)
	}
	return st.submitAction(owner, expectedGeneration, expectedRevision, docID, actionID, gestureToken)
}

func (st *State) submitAction(owner, expectedGeneration string, expectedRevision uint64, docID, actionID, gestureToken string) error {
	if st == nil {
		return fmt.Errorf("plugin surface state is nil")
	}
	var (
		target Surface
		found  bool
	)
	for _, surf := range st.surfaces {
		if surf.Owner == owner && surf.Document.ID == docID {
			if expectedGeneration != "" && surf.Generation != expectedGeneration {
				return fmt.Errorf("plugin surface %s/%s generation mismatch: displayed=%s current=%s", owner, docID, expectedGeneration, surf.Generation)
			}
			if expectedRevision != 0 && surf.Revision != expectedRevision {
				return fmt.Errorf("plugin surface %s/%s revision mismatch: displayed=%d current=%d", owner, docID, expectedRevision, surf.Revision)
			}
			target = surf
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("plugin surface %s/%s not found", owner, docID)
	}

	draft := st.drafts[draftKey(owner, docID)]
	values := make(map[string]json.RawMessage)
	if err := collectDraftValues(target.Document.Nodes, draft, values); err != nil {
		return err
	}

	ev := uischema.ActionEvent{
		DocumentID:   target.Document.ID,
		Slot:         target.Document.Slot,
		Revision:     target.Revision,
		ActionID:     actionID,
		Values:       values,
		GestureToken: gestureToken,
	}
	if err := uischema.ValidateAction(target.Document, ev); err != nil {
		if draft != nil {
			draft.clearAllErrors()
			populateFieldErrors(target.Document.Nodes, draft)
			if draft.validationError != nil {
				draft.validationError.Set("请检查必填字段与有效选项")
			}
		}
		return err
	}
	if draft != nil {
		draft.clearAllErrors()
	}
	if st.onAction != nil {
		return st.onAction(owner, target.Generation, ev)
	}
	return nil
}

func populateFieldErrors(nodes []uischema.Node, draft *draftState) {
	if draft == nil {
		return
	}
	for _, n := range nodes {
		switch n.Kind {
		case uischema.NodeInput, uischema.NodeShortcut:
			val := ""
			if sig := draft.textValues[n.ID]; sig != nil {
				val = sig.Peek()
			}
			if n.Required && strings.TrimSpace(val) == "" {
				draft.setFieldError(n.ID, "此项为必填")
			}
		case uischema.NodeSelect:
			cur := ""
			if sig := draft.selectValues[n.ID]; sig != nil {
				cur = sig.Peek()
			}
			valid := false
			for _, opt := range n.Options {
				if opt.ID == cur {
					valid = true
					break
				}
			}
			if !valid {
				draft.setFieldError(n.ID, "请选择有效选项")
			}
		}
		if len(n.Children) > 0 {
			populateFieldErrors(n.Children, draft)
		}
	}
}

func collectDraftValues(nodes []uischema.Node, draft *draftState, values map[string]json.RawMessage) error {
	for _, n := range nodes {
		switch n.Kind {
		case uischema.NodeInput, uischema.NodeShortcut:
			val := ""
			if draft != nil && draft.textValues[n.ID] != nil {
				val = draft.textValues[n.ID].Peek()
			} else if sv, ok := n.StringValue(); ok {
				val = sv
			}
			raw, err := json.Marshal(val)
			if err != nil {
				return err
			}
			values[n.ID] = raw
		case uischema.NodeToggle:
			val := false
			if draft != nil && draft.boolValues[n.ID] != nil {
				val = draft.boolValues[n.ID].Peek()
			} else if bv, ok := n.BoolValue(); ok {
				val = bv
			}
			raw, err := json.Marshal(val)
			if err != nil {
				return err
			}
			values[n.ID] = raw
		case uischema.NodeSelect:
			val := ""
			if draft != nil && draft.selectValues[n.ID] != nil {
				val = draft.selectValues[n.ID].Peek()
			} else if sv, ok := n.StringValue(); ok {
				val = sv
			}
			raw, err := json.Marshal(val)
			if err != nil {
				return err
			}
			values[n.ID] = raw
		}
		if len(n.Children) > 0 {
			if err := collectDraftValues(n.Children, draft, values); err != nil {
				return err
			}
		}
	}
	return nil
}
