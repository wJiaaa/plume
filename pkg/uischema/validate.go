// 声明式插件 UI 文档的严格 JSON 解码（Decode）与结构/边界校验（Document.Validate）。
package uischema

import (
	"fmt"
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
