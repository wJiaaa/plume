// 声明式 UI 区块、表单字段、选项与动作按钮的节点解码器与文案/色调校验。
package uischema

import (
	"fmt"
	"unicode/utf8"
)

func decodeBlockNode(n *jsonNode) (Block, error) {
	if n.kind != jObject {
		return Block{}, fmt.Errorf("block must be an object")
	}
	allowed := map[string]bool{"kind": false, "text": false, "tone": false}
	for _, f := range n.fields {
		if _, ok := allowed[f.key]; !ok {
			return Block{}, fmt.Errorf("unknown block field %q", f.key)
		}
		if f.val.kind == jNull {
			return Block{}, fmt.Errorf("block field %q must not be null", f.key)
		}
		allowed[f.key] = true
	}
	if !allowed["kind"] || !allowed["text"] {
		return Block{}, fmt.Errorf("block requires kind and text")
	}
	kindStr, err := n.get("kind").asString()
	if err != nil {
		return Block{}, fmt.Errorf("block kind must be string")
	}
	textStr, err := n.get("text").asString()
	if err != nil {
		return Block{}, fmt.Errorf("block text must be string")
	}
	blk := Block{Kind: BlockKind(kindStr), Text: textStr}
	if allowed["tone"] {
		if blk.Kind == BlockText {
			return Block{}, fmt.Errorf("text block must not contain tone")
		}
		toneStr, err := n.get("tone").asString()
		if err != nil {
			return Block{}, fmt.Errorf("block tone must be string")
		}
		blk.Tone = Tone(toneStr)
	} else if blk.Kind == BlockBadge {
		blk.Tone = ToneNeutral
	}
	return blk, nil
}

func decodeFieldNode(n *jsonNode) (Field, error) {
	if n.kind != jObject {
		return Field{}, fmt.Errorf("field must be an object")
	}
	allowed := map[string]bool{
		"kind": false, "id": false, "label": false,
		"required": false, "value": false, "options": false,
	}
	for _, f := range n.fields {
		if _, ok := allowed[f.key]; !ok {
			return Field{}, fmt.Errorf("unknown field property %q", f.key)
		}
		if f.val.kind == jNull {
			return Field{}, fmt.Errorf("field property %q must not be null", f.key)
		}
		allowed[f.key] = true
	}
	for _, k := range []string{"kind", "id", "label", "value"} {
		if !allowed[k] {
			return Field{}, fmt.Errorf("field missing required property %q", k)
		}
	}
	kindStr, err := n.get("kind").asString()
	if err != nil {
		return Field{}, fmt.Errorf("field kind must be string")
	}
	idStr, err := n.get("id").asString()
	if err != nil {
		return Field{}, fmt.Errorf("field id must be string")
	}
	labelStr, err := n.get("label").asString()
	if err != nil {
		return Field{}, fmt.Errorf("field label must be string")
	}
	fld := Field{
		Kind:  FieldKind(kindStr),
		ID:    idStr,
		Label: labelStr,
	}
	if rn := n.get("required"); rn != nil {
		reqVal, err := rn.asBool()
		if err != nil {
			return Field{}, fmt.Errorf("field required must be boolean")
		}
		fld.Required = reqVal
	}

	valNode := n.get("value")
	switch fld.Kind {
	case FieldText:
		if allowed["options"] {
			return Field{}, fmt.Errorf("text field must not specify options")
		}
		s, err := valNode.asString()
		if err != nil {
			return Field{}, fmt.Errorf("text field value must be string")
		}
		fld.Value = s
	case FieldToggle:
		if allowed["options"] {
			return Field{}, fmt.Errorf("toggle field must not specify options")
		}
		b, err := valNode.asBool()
		if err != nil {
			return Field{}, fmt.Errorf("toggle field value must be boolean")
		}
		fld.Value = b
	case FieldSelect:
		if !allowed["options"] {
			return Field{}, fmt.Errorf("select field requires options")
		}
		s, err := valNode.asString()
		if err != nil {
			return Field{}, fmt.Errorf("select field value must be string")
		}
		fld.Value = s
		optNode := n.get("options")
		if optNode.kind != jArray {
			return Field{}, fmt.Errorf("select options must be an array")
		}
		if len(optNode.elems) < 1 || len(optNode.elems) > MaxOptions {
			return Field{}, fmt.Errorf("select options must contain 1..%d items", MaxOptions)
		}
		fld.Options = make([]Option, len(optNode.elems))
		for i, oe := range optNode.elems {
			opt, err := decodeOptionNode(oe)
			if err != nil {
				return Field{}, fmt.Errorf("options[%d]: %w", i, err)
			}
			fld.Options[i] = opt
		}
	default:
		return Field{}, fmt.Errorf("unsupported field kind %q", fld.Kind)
	}
	return fld, nil
}

func decodeOptionNode(n *jsonNode) (Option, error) {
	if n.kind != jObject {
		return Option{}, fmt.Errorf("option must be an object")
	}
	req := map[string]bool{"id": false, "label": false}
	for _, f := range n.fields {
		if _, ok := req[f.key]; !ok {
			return Option{}, fmt.Errorf("unknown option field %q", f.key)
		}
		if f.val.kind == jNull {
			return Option{}, fmt.Errorf("option field %q must not be null", f.key)
		}
		req[f.key] = true
	}
	if !req["id"] || !req["label"] {
		return Option{}, fmt.Errorf("option requires id and label")
	}
	idStr, err := n.get("id").asString()
	if err != nil {
		return Option{}, fmt.Errorf("option id must be string")
	}
	labelStr, err := n.get("label").asString()
	if err != nil {
		return Option{}, fmt.Errorf("option label must be string")
	}
	return Option{ID: idStr, Label: labelStr}, nil
}

func decodeActionNode(n *jsonNode) (Action, error) {
	if n.kind != jObject {
		return Action{}, fmt.Errorf("action must be an object")
	}
	allowed := map[string]bool{"id": false, "label": false, "style": false}
	for _, f := range n.fields {
		if _, ok := allowed[f.key]; !ok {
			return Action{}, fmt.Errorf("unknown action field %q", f.key)
		}
		if f.val.kind == jNull {
			return Action{}, fmt.Errorf("action field %q must not be null", f.key)
		}
		allowed[f.key] = true
	}
	if !allowed["id"] || !allowed["label"] {
		return Action{}, fmt.Errorf("action requires id and label")
	}
	idStr, err := n.get("id").asString()
	if err != nil {
		return Action{}, fmt.Errorf("action id must be string")
	}
	labelStr, err := n.get("label").asString()
	if err != nil {
		return Action{}, fmt.Errorf("action label must be string")
	}
	act := Action{ID: idStr, Label: labelStr, Style: StyleSecondary}
	if sn := n.get("style"); sn != nil {
		styleStr, err := sn.asString()
		if err != nil {
			return Action{}, fmt.Errorf("action style must be string")
		}
		act.Style = ActionStyle(styleStr)
	}
	return act, nil
}

func isValidID(s string) bool {
	if len(s) == 0 || len(s) > MaxIDLen {
		return false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func isValidLabel(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	n := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
		n++
	}
	return n >= 1 && n <= MaxLabelRunes
}

func isValidText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	n := 0
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return false
		}
		n++
	}
	return n <= MaxTextRunes
}

func isValidTone(t Tone) bool {
	switch t {
	case ToneNeutral, ToneInfo, ToneSuccess, ToneWarning:
		return true
	default:
		return false
	}
}
