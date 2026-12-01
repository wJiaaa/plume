// 插件声明式 UI 动作事件解码与表单值合法性校验（ValidateAction / DecodeActionEvent）。
package uischema

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ValidateAction 校验用户提交的动作事件是否严格匹配当前已验证文档。
// 要求 documentId、revision、actionId 合法，且 values 有且仅有全部已显示字段、标量类型严格一致、必填文本非全空白。
func ValidateAction(doc Document, event ActionEvent) error {
	if err := doc.Validate(); err != nil {
		return fmt.Errorf("invalid target document: %w", err)
	}
	if event.DocumentID != doc.ID {
		return fmt.Errorf("action documentId %q does not match document %q", event.DocumentID, doc.ID)
	}
	if event.Revision < 1 || event.Revision > MaxRevision {
		return fmt.Errorf("action revision must be in 1..%d", MaxRevision)
	}
	actionFound := false
	for _, act := range doc.Actions {
		if act.ID == event.ActionID {
			actionFound = true
			break
		}
	}
	if !actionFound {
		return fmt.Errorf("unknown actionId %q", event.ActionID)
	}

	switch doc.Kind {
	case KindCard, KindPanel:
		if len(event.Values) != 0 {
			return fmt.Errorf("%s action values must be empty", doc.Kind)
		}
		return nil
	case KindForm, KindSettings:
		if len(event.Values) != len(doc.Fields) {
			return fmt.Errorf("action values count %d does not match %d displayed fields", len(event.Values), len(doc.Fields))
		}
		for _, fld := range doc.Fields {
			raw, ok := event.Values[fld.ID]
			if !ok {
				return fmt.Errorf("missing value for field %q", fld.ID)
			}
			if len(raw) == 0 || len(raw) > MaxDocumentBytes {
				return fmt.Errorf("field %q value has invalid length", fld.ID)
			}
			valNode, err := parseStrictJSON(raw, MaxJSONDepth)
			if err != nil {
				return fmt.Errorf("field %q value invalid JSON: %w", fld.ID, err)
			}
			switch fld.Kind {
			case FieldText:
				s, err := valNode.asString()
				if err != nil {
					return fmt.Errorf("text field %q requires string value", fld.ID)
				}
				if !isValidText(s) {
					return fmt.Errorf("text field %q value invalid or exceeds %d runes", fld.ID, MaxTextRunes)
				}
				if fld.Required && strings.TrimSpace(s) == "" {
					return fmt.Errorf("required text field %q must not be blank", fld.ID)
				}
			case FieldToggle:
				if valNode.kind != jBool {
					return fmt.Errorf("toggle field %q requires boolean value", fld.ID)
				}
			case FieldSelect:
				s, err := valNode.asString()
				if err != nil {
					return fmt.Errorf("select field %q requires string option id", fld.ID)
				}
				validOpt := false
				for _, opt := range fld.Options {
					if opt.ID == s {
						validOpt = true
						break
					}
				}
				if !validOpt {
					return fmt.Errorf("select field %q value %q is not a declared option", fld.ID, s)
				}
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported surface kind %q", doc.Kind)
	}
}

// DecodeActionEvent 严格解码线协议中的 ui.action 请求体为 ActionEvent。
func DecodeActionEvent(raw []byte) (ActionEvent, error) {
	if len(raw) == 0 {
		return ActionEvent{}, fmt.Errorf("action event is empty")
	}
	if len(raw) > MaxDocumentBytes {
		return ActionEvent{}, fmt.Errorf("action event exceeds 64 KiB limit")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil {
		return ActionEvent{}, err
	}
	if root.kind != jObject {
		return ActionEvent{}, fmt.Errorf("action event must be a JSON object")
	}
	req := map[string]bool{
		"documentId": false,
		"revision":   false,
		"actionId":   false,
		"values":     false,
	}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok {
			return ActionEvent{}, fmt.Errorf("unknown action event field %q", f.key)
		}
		if f.val.kind == jNull {
			return ActionEvent{}, fmt.Errorf("action event field %q must not be null", f.key)
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return ActionEvent{}, fmt.Errorf("missing action event field %q", k)
		}
	}
	docID, err := root.get("documentId").asString()
	if err != nil || !isValidID(docID) {
		return ActionEvent{}, fmt.Errorf("invalid action documentId")
	}
	rev, err := root.get("revision").asExactUint64()
	if err != nil || rev < 1 || rev > MaxRevision {
		return ActionEvent{}, fmt.Errorf("invalid action revision")
	}
	actID, err := root.get("actionId").asString()
	if err != nil || !isValidID(actID) {
		return ActionEvent{}, fmt.Errorf("invalid action actionId")
	}
	valsNode := root.get("values")
	if valsNode.kind != jObject {
		return ActionEvent{}, fmt.Errorf("action values must be an object")
	}
	if len(valsNode.fields) > MaxFields {
		return ActionEvent{}, fmt.Errorf("action values exceeds %d fields", MaxFields)
	}
	vals := make(map[string]json.RawMessage, len(valsNode.fields))
	for _, vf := range valsNode.fields {
		if !isValidID(vf.key) {
			return ActionEvent{}, fmt.Errorf("invalid action value field id %q", vf.key)
		}
		if vf.val.kind != jString && vf.val.kind != jBool {
			return ActionEvent{}, fmt.Errorf("action value %q must be string or boolean", vf.key)
		}
		cp := make([]byte, len(vf.val.raw))
		copy(cp, vf.val.raw)
		vals[vf.key] = cp
	}
	return ActionEvent{
		DocumentID: docID,
		Revision:   rev,
		ActionID:   actID,
		Values:     vals,
	}, nil
}
