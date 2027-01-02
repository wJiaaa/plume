// validate.go 实现 v2 原生轻槽位文档的严格 JSON 解码（DecodeDocument）与顶层元信息校验（Document.Validate）。
package uischema

import (
	"fmt"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// DecodeDocument 严格解析并校验一份 v2 原生轻槽位声明式 UI 文档。
// 分配前即按全局 64 KiB 字节上限与 24 层深度拦截，拒绝无效 UTF-8、重复键、尾随值、未知字段、null 字段与非 v2 版本号。
func DecodeDocument(raw []byte) (Document, error) {
	if len(raw) == 0 {
		return Document{}, fmt.Errorf("ui document is empty")
	}
	if len(raw) > MaxDocumentBytes {
		return Document{}, fmt.Errorf("ui document exceeds %d byte limit", MaxDocumentBytes)
	}
	root, err := strictjson.Parse(raw, MaxJSONDepth)
	if err != nil {
		return Document{}, err
	}
	if root.Kind != strictjson.KindObject {
		return Document{}, fmt.Errorf("ui document root must be a JSON object")
	}

	allowed := map[string]bool{
		"schemaVersion":   false,
		"slot":            false,
		"id":              false,
		"title":           false,
		"subtitle":        false,
		"priority":        false,
		"position":        false,
		"badge":           false,
		"icon":            false,
		"tooltip":         false,
		"disabled":        false,
		"nodes":           false,
		"sessionMark":     false,
		"startPaneItem":   false,
		"footer":          false,
		"homeBackdrop":    false,
		"replyAction":     false,
		"composerControl": false,
	}
	for _, f := range root.Fields {
		if _, ok := allowed[f.Key]; !ok {
			return Document{}, fmt.Errorf("unknown ui document field %q", f.Key)
		}
		if f.Value.Kind == strictjson.KindNull {
			return Document{}, fmt.Errorf("ui document field %q must not be null", f.Key)
		}
		allowed[f.Key] = true
	}
	for _, k := range []string{"schemaVersion", "slot", "id"} {
		if !allowed[k] {
			return Document{}, fmt.Errorf("missing required ui document field %q", k)
		}
	}

	sv, err := root.Get("schemaVersion").AsInt64()
	if err != nil || sv != SchemaVersion {
		return Document{}, fmt.Errorf("schemaVersion must be integer %d", SchemaVersion)
	}
	slotStr, err := root.Get("slot").AsString()
	if err != nil {
		return Document{}, fmt.Errorf("slot must be a string")
	}
	idStr, err := root.Get("id").AsString()
	if err != nil {
		return Document{}, fmt.Errorf("id must be a string")
	}

	doc := Document{
		SchemaVersion: int(sv),
		Slot:          SlotKind(slotStr),
		ID:            idStr,
	}
	if err := decodeDocumentMeta(root, &doc); err != nil {
		return Document{}, err
	}
	nodeSt := &nodeDecodeState{}
	if nn := root.Get("nodes"); nn != nil {
		nodes, err := decodeNodeList(nn, 1, nodeSt)
		if err != nil {
			return Document{}, fmt.Errorf("nodes: %w", err)
		}
		doc.Nodes = nodes
	}
	if smn := root.Get("sessionMark"); smn != nil {
		sm, err := decodeSessionMark(smn)
		if err != nil {
			return Document{}, fmt.Errorf("sessionMark: %w", err)
		}
		doc.SessionMark = sm
	}
	if spn := root.Get("startPaneItem"); spn != nil {
		sp, err := decodeStartPaneItem(spn)
		if err != nil {
			return Document{}, fmt.Errorf("startPaneItem: %w", err)
		}
		doc.StartPaneItem = sp
	}
	if fn := root.Get("footer"); fn != nil {
		f, err := decodeFooterSpec(fn)
		if err != nil {
			return Document{}, fmt.Errorf("footer: %w", err)
		}
		doc.Footer = f
	}
	if err := decodeDocumentExtensionSpecs(root, &doc); err != nil {
		return Document{}, err
	}
	if err := doc.Validate(); err != nil {
		return Document{}, err
	}
	return doc, nil
}

func decodeDocumentExtensionSpecs(root *strictjson.Node, doc *Document) error {
	var err error
	if doc.HomeBackdrop, err = decodeHomeBackdrop(root.Get("homeBackdrop")); err != nil {
		return fmt.Errorf("homeBackdrop: %w", err)
	}
	if ran := root.Get("replyAction"); ran != nil {
		ra, err := decodeReplyActionSpec(ran)
		if err != nil {
			return fmt.Errorf("replyAction: %w", err)
		}
		doc.ReplyAction = ra
	}
	if ccn := root.Get("composerControl"); ccn != nil {
		cc, err := decodeComposerControlSpec(ccn)
		if err != nil {
			return fmt.Errorf("composerControl: %w", err)
		}
		doc.ComposerControl = cc
	}
	return nil
}

func decodeDocumentMeta(root *strictjson.Node, doc *Document) error {
	strFields := []struct {
		key string
		dst *string
	}{
		{"title", &doc.Title},
		{"subtitle", &doc.Subtitle},
		{"badge", &doc.Badge},
		{"icon", &doc.Icon},
		{"tooltip", &doc.Tooltip},
	}
	for _, sf := range strFields {
		if f := root.Get(sf.key); f != nil {
			s, err := f.AsString()
			if err != nil {
				return fmt.Errorf("%s must be a string", sf.key)
			}
			*sf.dst = s
		}
	}
	if pn := root.Get("position"); pn != nil {
		s, err := pn.AsString()
		if err != nil {
			return fmt.Errorf("position must be a string")
		}
		doc.Position = EnvPosition(s)
	}
	if prn := root.Get("priority"); prn != nil {
		pv, err := prn.AsInt64()
		if err != nil || pv < MinPriority || pv > MaxPriority {
			return fmt.Errorf("priority must be integer in [%d..%d]", MinPriority, MaxPriority)
		}
		doc.Priority = int(pv)
	}
	if dn := root.Get("disabled"); dn != nil {
		dv, err := dn.AsBool()
		if err != nil {
			return fmt.Errorf("disabled must be a boolean")
		}
		doc.Disabled = dv
	}
	return nil
}

func decodeSessionMark(node *strictjson.Node) (*SessionMarkSpec, error) {
	if node.Kind != strictjson.KindObject {
		return nil, fmt.Errorf("must be a JSON object")
	}
	allowed := map[string]struct{}{
		"tone":              {},
		"pillText":          {},
		"pillIcon":          {},
		"pillTooltip":       {},
		"pillMono":          {},
		"trailingIcon":      {},
		"trailingTooltip":   {},
		"hideLeadingStatus": {},
		"hideUpdatedAt":     {},
		"hideDefaultBadges": {},
	}
	for _, f := range node.Fields {
		if _, ok := allowed[f.Key]; !ok {
			return nil, fmt.Errorf("unknown field %q", f.Key)
		}
		if f.Value.Kind == strictjson.KindNull {
			return nil, fmt.Errorf("field %q must not be null", f.Key)
		}
	}
	sm := &SessionMarkSpec{}
	if tn := node.Get("tone"); tn != nil {
		s, err := tn.AsString()
		if err != nil {
			return nil, fmt.Errorf("tone must be a string")
		}
		sm.Tone = Tone(s)
	}
	strFields := []struct {
		key string
		dst *string
	}{
		{"pillText", &sm.PillText},
		{"pillIcon", &sm.PillIcon},
		{"pillTooltip", &sm.PillTooltip},
		{"trailingIcon", &sm.TrailingIcon},
		{"trailingTooltip", &sm.TrailingTooltip},
	}
	for _, sf := range strFields {
		if f := node.Get(sf.key); f != nil {
			s, err := f.AsString()
			if err != nil {
				return nil, fmt.Errorf("%s must be a string", sf.key)
			}
			*sf.dst = s
		}
	}
	boolFields := []struct {
		key string
		dst *bool
	}{
		{"pillMono", &sm.PillMono},
		{"hideLeadingStatus", &sm.HideLeadingStatus},
		{"hideUpdatedAt", &sm.HideUpdatedAt},
		{"hideDefaultBadges", &sm.HideDefaultBadges},
	}
	for _, bf := range boolFields {
		if f := node.Get(bf.key); f != nil {
			b, err := f.AsBool()
			if err != nil {
				return nil, fmt.Errorf("%s must be a boolean", bf.key)
			}
			*bf.dst = b
		}
	}
	return sm, nil
}

// Validate 校验 SessionMarkSpec 的语义色枚举与标签/图标/提示长度边界。
func (m SessionMarkSpec) Validate() error {
	if m.Tone != "" && !m.Tone.Valid() {
		return fmt.Errorf("unsupported sessionMark tone %q", m.Tone)
	}
	if m.PillText != "" && !isValidLabel(m.PillText) {
		return fmt.Errorf("invalid sessionMark pillText")
	}
	if m.PillIcon != "" && !isValidIcon(m.PillIcon) {
		return fmt.Errorf("invalid sessionMark pillIcon %q", m.PillIcon)
	}
	if m.PillTooltip != "" && !isValidTooltip(m.PillTooltip) {
		return fmt.Errorf("invalid sessionMark pillTooltip")
	}
	if m.TrailingIcon != "" && !isValidIcon(m.TrailingIcon) {
		return fmt.Errorf("invalid sessionMark trailingIcon %q", m.TrailingIcon)
	}
	if m.TrailingTooltip != "" && !isValidTooltip(m.TrailingTooltip) {
		return fmt.Errorf("invalid sessionMark trailingTooltip")
	}
	return nil
}

// Validate 校验 Document 的版本号、原生轻槽位约束、元信息、递归节点树与全局控件 ID 唯一性。
func (d Document) Validate() error {
	if d.SchemaVersion != SchemaVersion {
		return fmt.Errorf("schemaVersion must be %d", SchemaVersion)
	}
	if !d.Slot.IsNativeSlot() {
		return fmt.Errorf("document slot %q must be a supported native light slot", d.Slot)
	}
	if !isValidDocumentID(d.Slot, d.ID) {
		return fmt.Errorf("invalid document id %q", d.ID)
	}
	if d.Title != "" && !isValidLabel(d.Title) {
		return fmt.Errorf("invalid document title")
	}
	if d.Subtitle != "" && !isValidTooltip(d.Subtitle) {
		return fmt.Errorf("invalid document subtitle")
	}
	if d.Priority < MinPriority || d.Priority > MaxPriority {
		return fmt.Errorf("document priority %d out of range [%d..%d]", d.Priority, MinPriority, MaxPriority)
	}
	if d.Position != "" {
		if d.Slot != SlotEnvSection {
			return fmt.Errorf("position is only valid for environment_section slot, got %q", d.Slot)
		}
		if !d.Position.Valid() {
			return fmt.Errorf("unsupported env position %q", d.Position)
		}
	}
	if d.Badge != "" && !isValidLabel(d.Badge) {
		return fmt.Errorf("invalid document badge")
	}
	if d.Icon != "" && !isValidIcon(d.Icon) {
		return fmt.Errorf("invalid document icon %q", d.Icon)
	}
	if d.Tooltip != "" && !isValidTooltip(d.Tooltip) {
		return fmt.Errorf("invalid document tooltip")
	}
	if d.SessionMark != nil {
		if d.Slot != SlotSessionMark {
			return fmt.Errorf("sessionMark is only valid for session_mark slot, got %q", d.Slot)
		}
		if err := d.SessionMark.Validate(); err != nil {
			return err
		}
	} else if d.Slot == SlotSessionMark {
		return fmt.Errorf("session_mark document requires sessionMark")
	}
	if d.StartPaneItem != nil {
		if d.Slot != SlotStartPaneItem {
			return fmt.Errorf("startPaneItem is only valid for start_pane_item slot, got %q", d.Slot)
		}
		if err := d.StartPaneItem.Validate(); err != nil {
			return err
		}
	} else if d.Slot == SlotStartPaneItem {
		return fmt.Errorf("start_pane_item document requires startPaneItem")
	}
	if d.Footer != nil && d.Slot != SlotSidebarFooter {
		return fmt.Errorf("footer is only valid for sidebar_footer_item slot, got %q", d.Slot)
	}
	if err := d.validateExtensionSpecs(); err != nil {
		return err
	}
	if d.Slot == SlotNativeSettings {
		if d.Title == "" {
			return fmt.Errorf("native_settings document requires title")
		}
		if len(d.Nodes) == 0 {
			return fmt.Errorf("native_settings document requires at least one node")
		}
	}
	if d.Title == "" && d.Badge == "" && d.Icon == "" && len(d.Nodes) == 0 &&
		d.SessionMark == nil && d.StartPaneItem == nil && d.Footer == nil && d.HomeBackdrop == nil &&
		d.ComposerControl == nil {
		return fmt.Errorf("document must provide at least title, badge, icon, nodes, sessionMark, startPaneItem, footer, or homeBackdrop")
	}

	st := &docValidateState{
		controlIDs: make(map[string]struct{}),
	}
	if err := validateNodeSlice(d.Nodes, 1, "nodes", st); err != nil {
		return err
	}
	if d.Footer != nil {
		if err := validateFooterSpec(d.Footer, st); err != nil {
			return err
		}
	}
	return d.validateHomeBackdrop()
}

func (d Document) validateExtensionSpecs() error {
	if d.ReplyAction != nil {
		if d.Slot != SlotReplyAction {
			return fmt.Errorf("replyAction is only valid for reply_action slot, got %q", d.Slot)
		}
		if err := d.ReplyAction.Validate(); err != nil {
			return err
		}
	}
	if d.ComposerControl != nil {
		if d.Slot != SlotComposerItem {
			return fmt.Errorf("composerControl is only valid for composer_item slot, got %q", d.Slot)
		}
		if err := d.ComposerControl.Validate(); err != nil {
			return err
		}
	}
	return nil
}
