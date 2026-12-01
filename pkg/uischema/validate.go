package uischema

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Decode 严格解析并校验一份 ui-v1 JSON 文档。
// 分配前校验长度（<=64 KiB），拒绝无效 UTF-8、重复键、尾随值、未知字段、null 字段与深度 > 16。
func Decode(raw []byte) (Document, error) {
	if len(raw) == 0 {
		return Document{}, fmt.Errorf("ui document is empty")
	}
	if len(raw) > MaxDocumentBytes {
		return Document{}, fmt.Errorf("ui document exceeds 64 KiB limit")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil {
		return Document{}, err
	}
	if root.kind != jObject {
		return Document{}, fmt.Errorf("ui document root must be a JSON object")
	}

	allowed := map[string]bool{
		"schemaVersion": false,
		"kind":          false,
		"id":            false,
		"title":         false,
		"body":          false,
		"fields":        false,
		"actions":       false,
	}
	for _, f := range root.fields {
		if _, ok := allowed[f.key]; !ok {
			return Document{}, fmt.Errorf("unknown ui document field %q", f.key)
		}
		if f.val.kind == jNull {
			return Document{}, fmt.Errorf("ui document field %q must not be null", f.key)
		}
		allowed[f.key] = true
	}
	for _, k := range []string{"schemaVersion", "kind", "id", "title"} {
		if !allowed[k] {
			return Document{}, fmt.Errorf("missing required ui document field %q", k)
		}
	}

	sv, err := root.get("schemaVersion").asExactInt64()
	if err != nil || sv != SchemaVersion {
		return Document{}, fmt.Errorf("schemaVersion must be integer 1")
	}
	kindStr, err := root.get("kind").asString()
	if err != nil {
		return Document{}, fmt.Errorf("kind must be a string")
	}
	idStr, err := root.get("id").asString()
	if err != nil {
		return Document{}, fmt.Errorf("id must be a string")
	}
	titleStr, err := root.get("title").asString()
	if err != nil {
		return Document{}, fmt.Errorf("title must be a string")
	}

	doc := Document{
		SchemaVersion: int(sv),
		Kind:          SurfaceKind(kindStr),
		ID:            idStr,
		Title:         titleStr,
	}

	// 严格按表面类型检查 body / fields / actions 的显式出现约束（即便空数组也要拒掉禁区字段）。
	switch doc.Kind {
	case KindCard, KindPanel:
		if allowed["fields"] {
			return Document{}, fmt.Errorf("%s document must not contain fields", doc.Kind)
		}
		if !allowed["body"] {
			return Document{}, fmt.Errorf("%s document requires body", doc.Kind)
		}
	case KindForm, KindSettings:
		if allowed["body"] {
			return Document{}, fmt.Errorf("%s document must not contain body", doc.Kind)
		}
		if !allowed["fields"] {
			return Document{}, fmt.Errorf("%s document requires fields", doc.Kind)
		}
		if !allowed["actions"] {
			return Document{}, fmt.Errorf("%s document requires actions", doc.Kind)
		}
	default:
		return Document{}, fmt.Errorf("unsupported surface kind %q", doc.Kind)
	}

	if bn := root.get("body"); bn != nil {
		if bn.kind != jArray {
			return Document{}, fmt.Errorf("body must be an array")
		}
		if len(bn.elems) < 1 || len(bn.elems) > MaxBlocks {
			return Document{}, fmt.Errorf("body must contain 1..%d blocks", MaxBlocks)
		}
		doc.Body = make([]Block, len(bn.elems))
		for i, elem := range bn.elems {
			blk, err := decodeBlockNode(elem)
			if err != nil {
				return Document{}, fmt.Errorf("body[%d]: %w", i, err)
			}
			doc.Body[i] = blk
		}
	}

	if fn := root.get("fields"); fn != nil {
		if fn.kind != jArray {
			return Document{}, fmt.Errorf("fields must be an array")
		}
		if len(fn.elems) < 1 || len(fn.elems) > MaxFields {
			return Document{}, fmt.Errorf("fields must contain 1..%d fields", MaxFields)
		}
		doc.Fields = make([]Field, len(fn.elems))
		for i, elem := range fn.elems {
			fld, err := decodeFieldNode(elem)
			if err != nil {
				return Document{}, fmt.Errorf("fields[%d]: %w", i, err)
			}
			doc.Fields[i] = fld
		}
	}

	if an := root.get("actions"); an != nil {
		if an.kind != jArray {
			return Document{}, fmt.Errorf("actions must be an array")
		}
		if len(an.elems) < 1 || len(an.elems) > MaxActions {
			return Document{}, fmt.Errorf("actions must contain 1..%d actions", MaxActions)
		}
		doc.Actions = make([]Action, len(an.elems))
		for i, elem := range an.elems {
			act, err := decodeActionNode(elem)
			if err != nil {
				return Document{}, fmt.Errorf("actions[%d]: %w", i, err)
			}
			doc.Actions[i] = act
		}
	}

	if err := doc.Validate(); err != nil {
		return Document{}, err
	}
	return doc, nil
}

// Validate 校验 Document 的全部结构、表面互斥与跨字段语义规则。
func (d Document) Validate() error {
	if d.SchemaVersion != SchemaVersion {
		return fmt.Errorf("schemaVersion must be 1")
	}
	if !isValidID(d.ID) {
		return fmt.Errorf("invalid document id %q", d.ID)
	}
	if !isValidLabel(d.Title) {
		return fmt.Errorf("invalid document title")
	}

	switch d.Kind {
	case KindCard, KindPanel:
		if len(d.Fields) > 0 {
			return fmt.Errorf("%s document must not contain fields", d.Kind)
		}
		if len(d.Body) < 1 || len(d.Body) > MaxBlocks {
			return fmt.Errorf("%s document requires 1..%d blocks", d.Kind, MaxBlocks)
		}
		if len(d.Actions) > MaxActions {
			return fmt.Errorf("actions must not exceed %d items", MaxActions)
		}
	case KindForm, KindSettings:
		if len(d.Body) > 0 {
			return fmt.Errorf("%s document must not contain body", d.Kind)
		}
		if len(d.Fields) < 1 || len(d.Fields) > MaxFields {
			return fmt.Errorf("%s document requires 1..%d fields", d.Kind, MaxFields)
		}
		if len(d.Actions) < 1 || len(d.Actions) > MaxActions {
			return fmt.Errorf("%s document requires 1..%d actions", d.Kind, MaxActions)
		}
	default:
		return fmt.Errorf("unsupported surface kind %q", d.Kind)
	}

	for i, blk := range d.Body {
		switch blk.Kind {
		case BlockText:
			if blk.Tone != "" {
				return fmt.Errorf("body[%d]: text block must not set tone", i)
			}
			if !isValidText(blk.Text) {
				return fmt.Errorf("body[%d]: invalid text content", i)
			}
		case BlockBadge:
			if !isValidLabel(blk.Text) {
				return fmt.Errorf("body[%d]: badge text must be valid label (1..128 runes)", i)
			}
			if blk.Tone != "" && !isValidTone(blk.Tone) {
				return fmt.Errorf("body[%d]: unsupported badge tone %q", i, blk.Tone)
			}
		default:
			return fmt.Errorf("body[%d]: unsupported block kind %q", i, blk.Kind)
		}
	}

	seenFields := make(map[string]struct{}, len(d.Fields))
	for i, fld := range d.Fields {
		if !isValidID(fld.ID) {
			return fmt.Errorf("fields[%d]: invalid field id %q", i, fld.ID)
		}
		if _, dup := seenFields[fld.ID]; dup {
			return fmt.Errorf("duplicate field id %q", fld.ID)
		}
		seenFields[fld.ID] = struct{}{}
		if !isValidLabel(fld.Label) {
			return fmt.Errorf("field %q: invalid label", fld.ID)
		}

		switch fld.Kind {
		case FieldText:
			if len(fld.Options) > 0 {
				return fmt.Errorf("text field %q must not specify options", fld.ID)
			}
			s, ok := fld.Value.(string)
			if !ok {
				return fmt.Errorf("text field %q value must be string", fld.ID)
			}
			if !isValidText(s) {
				return fmt.Errorf("text field %q value invalid or exceeds %d runes", fld.ID, MaxTextRunes)
			}
		case FieldToggle:
			if len(fld.Options) > 0 {
				return fmt.Errorf("toggle field %q must not specify options", fld.ID)
			}
			if _, ok := fld.Value.(bool); !ok {
				return fmt.Errorf("toggle field %q value must be boolean", fld.ID)
			}
		case FieldSelect:
			if len(fld.Options) < 1 || len(fld.Options) > MaxOptions {
				return fmt.Errorf("select field %q requires 1..%d options", fld.ID, MaxOptions)
			}
			seenOpts := make(map[string]struct{}, len(fld.Options))
			for j, opt := range fld.Options {
				if !isValidID(opt.ID) {
					return fmt.Errorf("select field %q options[%d]: invalid id %q", fld.ID, j, opt.ID)
				}
				if _, dup := seenOpts[opt.ID]; dup {
					return fmt.Errorf("select field %q: duplicate option id %q", fld.ID, opt.ID)
				}
				seenOpts[opt.ID] = struct{}{}
				if !isValidLabel(opt.Label) {
					return fmt.Errorf("select field %q option %q: invalid label", fld.ID, opt.ID)
				}
			}
			val, ok := fld.Value.(string)
			if !ok || !isValidID(val) {
				return fmt.Errorf("select field %q value must be a valid option id", fld.ID)
			}
			if _, exists := seenOpts[val]; !exists {
				return fmt.Errorf("select field %q value %q is not in declared options", fld.ID, val)
			}
		default:
			return fmt.Errorf("fields[%d]: unsupported field kind %q", i, fld.Kind)
		}
	}

	seenActions := make(map[string]struct{}, len(d.Actions))
	primaryCount := 0
	for i, act := range d.Actions {
		if !isValidID(act.ID) {
			return fmt.Errorf("actions[%d]: invalid action id %q", i, act.ID)
		}
		if _, dup := seenActions[act.ID]; dup {
			return fmt.Errorf("duplicate action id %q", act.ID)
		}
		seenActions[act.ID] = struct{}{}
		if !isValidLabel(act.Label) {
			return fmt.Errorf("action %q: invalid label", act.ID)
		}
		switch act.Style {
		case "", StyleSecondary:
		case StylePrimary:
			primaryCount++
			if primaryCount > 1 {
				return fmt.Errorf("document must not declare more than 1 primary action")
			}
		default:
			return fmt.Errorf("action %q: unsupported style %q", act.ID, act.Style)
		}
	}

	return nil
}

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

// --- 独立的严格 RFC 8259 JSON 解析器（uischema 严禁 import pluginapi） ---

type jKind uint8

const (
	jNull jKind = iota
	jBool
	jNumber
	jString
	jArray
	jObject
)

type jsonField struct {
	key string
	val *jsonNode
}

type jsonNode struct {
	kind   jKind
	boolV  bool
	strV   string
	numRaw string
	isInt  bool
	elems  []*jsonNode
	fields []jsonField
	index  map[string]int
	raw    []byte
}

func (n *jsonNode) get(key string) *jsonNode {
	if n == nil || n.kind != jObject {
		return nil
	}
	i, ok := n.index[key]
	if !ok {
		return nil
	}
	return n.fields[i].val
}

func (n *jsonNode) asString() (string, error) {
	if n == nil || n.kind != jString {
		return "", fmt.Errorf("expected string")
	}
	return n.strV, nil
}

func (n *jsonNode) asBool() (bool, error) {
	if n == nil || n.kind != jBool {
		return false, fmt.Errorf("expected boolean")
	}
	return n.boolV, nil
}

func (n *jsonNode) asExactInt64() (int64, error) {
	if n == nil || n.kind != jNumber || !n.isInt {
		return 0, fmt.Errorf("expected exact integer")
	}
	v, err := strconv.ParseInt(n.numRaw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("integer out of range")
	}
	return v, nil
}

func (n *jsonNode) asExactUint64() (uint64, error) {
	if n == nil || n.kind != jNumber || !n.isInt || strings.HasPrefix(n.numRaw, "-") {
		return 0, fmt.Errorf("expected non-negative exact integer")
	}
	v, err := strconv.ParseUint(n.numRaw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("uint64 out of range")
	}
	return v, nil
}

type strictJSONParser struct {
	src      []byte
	pos      int
	maxDepth int
}

func parseStrictJSON(src []byte, maxDepth int) (*jsonNode, error) {
	if !utf8.Valid(src) {
		return nil, fmt.Errorf("input is not valid UTF-8")
	}
	p := &strictJSONParser{src: src, maxDepth: maxDepth}
	p.skipWS()
	if p.pos >= len(p.src) {
		return nil, fmt.Errorf("empty JSON input")
	}
	node, err := p.parseValue(0)
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos != len(p.src) {
		return nil, fmt.Errorf("unexpected trailing data after JSON value")
	}
	return node, nil
}

func (p *strictJSONParser) skipWS() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *strictJSONParser) parseValue(depth int) (*jsonNode, error) {
	p.skipWS()
	if p.pos >= len(p.src) {
		return nil, fmt.Errorf("unexpected end of JSON input")
	}
	switch p.src[p.pos] {
	case '{':
		return p.parseObject(depth + 1)
	case '[':
		return p.parseArray(depth + 1)
	case '"':
		return p.parseStringNode()
	case 't':
		return p.parseLiteral("true", &jsonNode{kind: jBool, boolV: true})
	case 'f':
		return p.parseLiteral("false", &jsonNode{kind: jBool, boolV: false})
	case 'n':
		return p.parseLiteral("null", &jsonNode{kind: jNull})
	default:
		if p.src[p.pos] == '-' || (p.src[p.pos] >= '0' && p.src[p.pos] <= '9') {
			return p.parseNumber()
		}
		return nil, fmt.Errorf("invalid JSON token at offset %d", p.pos)
	}
}

func (p *strictJSONParser) parseLiteral(lit string, node *jsonNode) (*jsonNode, error) {
	start := p.pos
	if p.pos+len(lit) > len(p.src) || string(p.src[p.pos:p.pos+len(lit)]) != lit {
		return nil, fmt.Errorf("invalid literal at offset %d", p.pos)
	}
	p.pos += len(lit)
	node.raw = p.src[start:p.pos]
	return node, nil
}

func (p *strictJSONParser) parseObject(depth int) (*jsonNode, error) {
	if depth > p.maxDepth {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", p.maxDepth)
	}
	start := p.pos
	p.pos++
	p.skipWS()
	node := &jsonNode{kind: jObject, index: make(map[string]int)}
	if p.pos < len(p.src) && p.src[p.pos] == '}' {
		p.pos++
		node.raw = p.src[start:p.pos]
		return node, nil
	}
	for {
		p.skipWS()
		if p.pos >= len(p.src) || p.src[p.pos] != '"' {
			return nil, fmt.Errorf("expected object key string at offset %d", p.pos)
		}
		key, err := p.parseString()
		if err != nil {
			return nil, err
		}
		if _, dup := node.index[key]; dup {
			return nil, fmt.Errorf("duplicate JSON object key %q", key)
		}
		p.skipWS()
		if p.pos >= len(p.src) || p.src[p.pos] != ':' {
			return nil, fmt.Errorf("expected ':' after key at offset %d", p.pos)
		}
		p.pos++
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		node.index[key] = len(node.fields)
		node.fields = append(node.fields, jsonField{key: key, val: val})
		p.skipWS()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated JSON object")
		}
		if p.src[p.pos] == '}' {
			p.pos++
			node.raw = p.src[start:p.pos]
			return node, nil
		}
		if p.src[p.pos] != ',' {
			return nil, fmt.Errorf("expected ',' or '}' in object at offset %d", p.pos)
		}
		p.pos++
	}
}

func (p *strictJSONParser) parseArray(depth int) (*jsonNode, error) {
	if depth > p.maxDepth {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", p.maxDepth)
	}
	start := p.pos
	p.pos++
	p.skipWS()
	node := &jsonNode{kind: jArray}
	if p.pos < len(p.src) && p.src[p.pos] == ']' {
		p.pos++
		node.raw = p.src[start:p.pos]
		return node, nil
	}
	for {
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		node.elems = append(node.elems, val)
		p.skipWS()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated JSON array")
		}
		if p.src[p.pos] == ']' {
			p.pos++
			node.raw = p.src[start:p.pos]
			return node, nil
		}
		if p.src[p.pos] != ',' {
			return nil, fmt.Errorf("expected ',' or ']' in array at offset %d", p.pos)
		}
		p.pos++
	}
}

func (p *strictJSONParser) parseStringNode() (*jsonNode, error) {
	start := p.pos
	s, err := p.parseString()
	if err != nil {
		return nil, err
	}
	return &jsonNode{kind: jString, strV: s, raw: p.src[start:p.pos]}, nil
}

func (p *strictJSONParser) parseString() (string, error) {
	if p.pos >= len(p.src) || p.src[p.pos] != '"' {
		return "", fmt.Errorf("expected '\"' at offset %d", p.pos)
	}
	p.pos++
	var b strings.Builder
	segStart := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '"' {
			if b.Len() == 0 {
				s := string(p.src[segStart:p.pos])
				p.pos++
				return s, nil
			}
			b.Write(p.src[segStart:p.pos])
			p.pos++
			return b.String(), nil
		}
		if c < 0x20 {
			return "", fmt.Errorf("unescaped control character in JSON string at offset %d", p.pos)
		}
		if c == '\\' {
			b.Write(p.src[segStart:p.pos])
			p.pos++
			if p.pos >= len(p.src) {
				return "", fmt.Errorf("unterminated escape sequence in JSON string")
			}
			esc := p.src[p.pos]
			p.pos++
			switch esc {
			case '"', '\\', '/':
				b.WriteByte(esc)
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				u1, err := p.parseHex4()
				if err != nil {
					return "", err
				}
				if utf16.IsSurrogate(rune(u1)) {
					if u1 < 0xD800 || u1 > 0xDBFF {
						return "", fmt.Errorf("unexpected lone low UTF-16 surrogate")
					}
					if p.pos+2 > len(p.src) || p.src[p.pos] != '\\' || p.src[p.pos+1] != 'u' {
						return "", fmt.Errorf("unpaired high UTF-16 surrogate")
					}
					p.pos += 2
					u2, err := p.parseHex4()
					if err != nil {
						return "", err
					}
					if u2 < 0xDC00 || u2 > 0xDFFF {
						return "", fmt.Errorf("invalid low UTF-16 surrogate")
					}
					b.WriteRune(utf16.DecodeRune(rune(u1), rune(u2)))
				} else {
					b.WriteRune(rune(u1))
				}
			default:
				return "", fmt.Errorf("invalid escape sequence \\%c", esc)
			}
			segStart = p.pos
			continue
		}
		p.pos++
	}
	return "", fmt.Errorf("unterminated JSON string")
}

func (p *strictJSONParser) parseHex4() (uint16, error) {
	if p.pos+4 > len(p.src) {
		return 0, fmt.Errorf("truncated \\uXXXX escape")
	}
	var val uint16
	for i := 0; i < 4; i++ {
		c := p.src[p.pos+i]
		var d uint16
		switch {
		case c >= '0' && c <= '9':
			d = uint16(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint16(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			d = uint16(c - 'A' + 10)
		default:
			return 0, fmt.Errorf("invalid hex digit in \\uXXXX escape")
		}
		val = (val << 4) | d
	}
	p.pos += 4
	return val, nil
}

func (p *strictJSONParser) parseNumber() (*jsonNode, error) {
	start := p.pos
	if p.src[p.pos] == '-' {
		p.pos++
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("invalid number at offset %d", start)
		}
	}
	if p.src[p.pos] == '0' {
		p.pos++
		if p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			return nil, fmt.Errorf("leading zero in JSON number at offset %d", start)
		}
	} else if p.src[p.pos] >= '1' && p.src[p.pos] <= '9' {
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
	} else {
		return nil, fmt.Errorf("invalid number at offset %d", start)
	}
	isInt := true
	if p.pos < len(p.src) && p.src[p.pos] == '.' {
		isInt = false
		p.pos++
		if p.pos >= len(p.src) || p.src[p.pos] < '0' || p.src[p.pos] > '9' {
			return nil, fmt.Errorf("invalid fraction in JSON number at offset %d", start)
		}
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
	}
	if p.pos < len(p.src) && (p.src[p.pos] == 'e' || p.src[p.pos] == 'E') {
		isInt = false
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.src) || p.src[p.pos] < '0' || p.src[p.pos] > '9' {
			return nil, fmt.Errorf("invalid exponent in JSON number at offset %d", start)
		}
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
	}
	raw := p.src[start:p.pos]
	return &jsonNode{
		kind:   jNumber,
		numRaw: string(raw),
		isInt:  isInt,
		raw:    raw,
	}, nil
}
