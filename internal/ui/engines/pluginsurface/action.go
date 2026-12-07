// action.go 维护原生轻槽位文档的本地表单草稿态同步、必填校验错误收集与防旧代/旧修订动作提交。
package pluginsurface

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/uischema"
)

type draftState struct {
	generation      string
	revision        uint64
	textValues      map[string]*string
	boolValues      map[string]bool
	selectValues    map[string]string
	fieldErrors     map[string]string
	validationError string
}

func draftKey(owner, docID string) string {
	return owner + "\x00" + docID
}

func (d *draftState) clearFieldError(id string) {
	if d == nil {
		return
	}
	delete(d.fieldErrors, id)
	d.validationError = ""
}

func (d *draftState) textPtr(n uischema.Node) *string {
	if d == nil {
		v, _ := n.StringValue()
		return &v
	}
	if d.textValues == nil {
		d.textValues = make(map[string]*string)
	}
	ptr := d.textValues[n.ID]
	if ptr == nil {
		v, _ := n.StringValue()
		ptr = &v
		d.textValues[n.ID] = ptr
	}
	return ptr
}

func (st *State) syncDraft(key string, s Surface) {
	draft := st.drafts[key]
	if draft == nil || draft.generation != s.Generation || draft.revision != s.Revision {
		draft = &draftState{
			generation:   s.Generation,
			revision:     s.Revision,
			textValues:   make(map[string]*string),
			boolValues:   make(map[string]bool),
			selectValues: make(map[string]string),
			fieldErrors:  make(map[string]string),
		}
		initDraftNodes(draft, s.Document.Nodes)
		st.drafts[key] = draft
	}
}

func initDraftNodes(draft *draftState, nodes []uischema.Node) {
	for _, n := range nodes {
		switch n.Kind {
		case uischema.NodeInput, uischema.NodeShortcut:
			v, _ := n.StringValue()
			val := v
			draft.textValues[n.ID] = &val
		case uischema.NodeToggle:
			v, _ := n.BoolValue()
			draft.boolValues[n.ID] = v
		case uischema.NodeSelect:
			v, _ := n.StringValue()
			draft.selectValues[n.ID] = v
		}
		if len(n.Children) > 0 {
			initDraftNodes(draft, n.Children)
		}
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
			clear(draft.fieldErrors)
			populateFieldErrors(target.Document.Nodes, draft)
			draft.validationError = "请检查必填字段与有效选项"
		}
		return err
	}
	if draft != nil {
		clear(draft.fieldErrors)
		draft.validationError = ""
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
	if draft.fieldErrors == nil {
		draft.fieldErrors = make(map[string]string)
	}
	for _, n := range nodes {
		switch n.Kind {
		case uischema.NodeInput, uischema.NodeShortcut:
			val := ""
			if ptr := draft.textValues[n.ID]; ptr != nil {
				val = *ptr
			}
			if n.Required && strings.TrimSpace(val) == "" {
				draft.fieldErrors[n.ID] = "此项为必填"
			}
		case uischema.NodeSelect:
			cur := draft.selectValues[n.ID]
			valid := false
			for _, opt := range n.Options {
				if opt.ID == cur {
					valid = true
					break
				}
			}
			if !valid {
				draft.fieldErrors[n.ID] = "请选择有效选项"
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
				val = *draft.textValues[n.ID]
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
			if draft != nil {
				val = draft.boolValues[n.ID]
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
			if draft != nil {
				val = draft.selectValues[n.ID]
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
