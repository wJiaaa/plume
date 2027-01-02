// composer_control.go 定义原生轻槽位 reply_action（按消息激活态切换）与 composer_item（发送栏前后停靠、电平圆钮与收尾态）的通用声明式契约。
package uischema

import (
	"fmt"
	"math"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// ComposerPlacement 表示 composer_item 图标控件在输入框工具栏中的停靠位置。
type ComposerPlacement string

// ComposerPlacementLeading 与 ComposerPlacementTrailing 定义输入框左区与发送键左侧停靠枚举。
const (
	ComposerPlacementLeading  ComposerPlacement = "leading"
	ComposerPlacementTrailing ComposerPlacement = "trailing"
)

// ComposerControlMode 表示 composer_item 控件的原生视觉形态。
type ComposerControlMode string

// ComposerModeIcon 等常量定义图标按钮、实心语义色动态电平圆钮与旋转加载圆环三种原生形态。
const (
	ComposerModeIcon        ComposerControlMode = "icon"
	ComposerModeMeterCircle ComposerControlMode = "meter_circle"
	ComposerModeSpinner     ComposerControlMode = "spinner"
)

const (
	// MaxReplyHighlightAnchors 限制单次回复高亮可声明的可拖拽定位锚点上限，兼顾超长多工具回合与 64 KiB 预算。
	MaxReplyHighlightAnchors = 320
)

// ReplyHighlightAnchor 描述单条回复内一个可被拖拽跳转定位的朗读/审查锚点（普通正文句或非正文概括块）。
type ReplyHighlightAnchor struct {
	ID         string `json:"id"`
	MessageSeq int    `json:"messageSeq,omitempty"`
	Sentence   string `json:"sentence,omitempty"`
	Occurrence int    `json:"occurrence,omitempty"`
	BlockKind  string `json:"blockKind,omitempty"`
	BlockIndex int    `json:"blockIndex,omitempty"`
	Summary    bool   `json:"summary,omitempty"`
	Badge      string `json:"badge,omitempty"`
}

// ReplyHighlightSpec 描述 reply_action 激活态在目标回复正文上的通用实时定位高亮与可拖拽跳转契约，
// 供语音跟读、校对审校与引用溯源等外部插件复用。
type ReplyHighlightSpec struct {
	SessionID          string                 `json:"sessionId,omitempty"`
	MessageSeq         int                    `json:"messageSeq,omitempty"`
	Sentence           string                 `json:"sentence,omitempty"`
	SentenceOccurrence int                    `json:"sentenceOccurrence,omitempty"`
	Focus              string                 `json:"focus,omitempty"`
	FocusOccurrence    int                    `json:"focusOccurrence,omitempty"`
	BlockKind          string                 `json:"blockKind,omitempty"`
	BlockIndex         int                    `json:"blockIndex,omitempty"`
	BlockBadge         string                 `json:"blockBadge,omitempty"`
	Summary            bool                   `json:"summary,omitempty"`
	Energy             float64                `json:"energy,omitempty"`
	Dimmed             bool                   `json:"dimmed,omitempty"`
	Seekable           bool                   `json:"seekable,omitempty"`
	DragTip            string                 `json:"dragTip,omitempty"`
	Anchors            []ReplyHighlightAnchor `json:"anchors,omitempty"`
}

// Clone 返回 ReplyHighlightSpec 的深拷贝副本。
func (h *ReplyHighlightSpec) Clone() *ReplyHighlightSpec {
	if h == nil {
		return nil
	}
	cp := *h
	if len(h.Anchors) > 0 {
		cp.Anchors = make([]ReplyHighlightAnchor, len(h.Anchors))
		copy(cp.Anchors, h.Anchors)
	}
	return &cp
}

func isValidReplyHighlightBlockKind(kind string) bool {
	switch kind {
	case "", "table", "code", "chart", "card", "image", "math":
		return true
	default:
		return false
	}
}

// Validate 校验 ReplyHighlightSpec 的字段范围、文本长度、能量值与锚点列表安全边界。
func (h ReplyHighlightSpec) Validate() error {
	if h.SessionID != "" && !isValidGestureToken(h.SessionID) {
		return fmt.Errorf("invalid replyAction highlight sessionId")
	}
	if h.MessageSeq < 0 || h.SentenceOccurrence < 0 || h.FocusOccurrence < 0 || h.BlockIndex < 0 {
		return fmt.Errorf("replyAction highlight indices must be non-negative")
	}
	if h.Sentence != "" && !isValidText(h.Sentence) {
		return fmt.Errorf("invalid replyAction highlight sentence")
	}
	if h.Focus != "" && !isValidTooltip(h.Focus) {
		return fmt.Errorf("invalid replyAction highlight focus")
	}
	if !isValidReplyHighlightBlockKind(h.BlockKind) {
		return fmt.Errorf("unsupported replyAction highlight blockKind %q", h.BlockKind)
	}
	if h.BlockBadge != "" && !isValidLabel(h.BlockBadge) {
		return fmt.Errorf("invalid replyAction highlight blockBadge")
	}
	if h.DragTip != "" && !isValidTooltip(h.DragTip) {
		return fmt.Errorf("invalid replyAction highlight dragTip")
	}
	if math.IsNaN(h.Energy) || math.IsInf(h.Energy, 0) || h.Energy < 0 || h.Energy > 1 {
		return fmt.Errorf("replyAction highlight energy must be finite in [0..1]")
	}
	if len(h.Anchors) > MaxReplyHighlightAnchors {
		return fmt.Errorf("replyAction highlight anchors exceeds %d limit", MaxReplyHighlightAnchors)
	}
	for i, a := range h.Anchors {
		if err := a.Validate(); err != nil {
			return fmt.Errorf("replyAction highlight anchors[%d]: %w", i, err)
		}
	}
	return nil
}

// Validate 校验单个可跳转锚点的标识、序号、块类型与文本长度。
func (a ReplyHighlightAnchor) Validate() error {
	if !isValidGestureToken(a.ID) {
		return fmt.Errorf("invalid anchor id %q", a.ID)
	}
	if a.MessageSeq < 0 || a.Occurrence < 0 || a.BlockIndex < 0 {
		return fmt.Errorf("anchor indices must be non-negative")
	}
	if a.Sentence != "" && !isValidText(a.Sentence) {
		return fmt.Errorf("invalid anchor sentence")
	}
	if !isValidReplyHighlightBlockKind(a.BlockKind) {
		return fmt.Errorf("unsupported anchor blockKind %q", a.BlockKind)
	}
	if a.Badge != "" && !isValidLabel(a.Badge) {
		return fmt.Errorf("invalid anchor badge")
	}
	return nil
}

// ReplyActionSpec 描述 reply_action 槽位按单条消息目标切换激活态图标、提示语、常驻可见性与实时定位高亮的通用契约。
type ReplyActionSpec struct {
	ActiveTarget          string              `json:"activeTarget,omitempty"`
	ActiveIcon            string              `json:"activeIcon,omitempty"`
	ActiveTooltip         string              `json:"activeTooltip,omitempty"`
	KeepVisibleWhenActive bool                `json:"keepVisibleWhenActive,omitempty"`
	Highlight             *ReplyHighlightSpec `json:"highlight,omitempty"`
}

// Clone 返回 ReplyActionSpec 的值拷贝副本。
func (r *ReplyActionSpec) Clone() *ReplyActionSpec {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Highlight = r.Highlight.Clone()
	return &cp
}

// Validate 校验 ReplyActionSpec 的目标 ID、激活图标、提示语与实时定位高亮安全边界。
func (r ReplyActionSpec) Validate() error {
	if r.ActiveTarget != "" && !isValidGestureToken(r.ActiveTarget) {
		return fmt.Errorf("invalid replyAction activeTarget %q", r.ActiveTarget)
	}
	if r.ActiveIcon != "" && !isValidIcon(r.ActiveIcon) {
		return fmt.Errorf("invalid replyAction activeIcon %q", r.ActiveIcon)
	}
	if r.ActiveTooltip != "" && !isValidTooltip(r.ActiveTooltip) {
		return fmt.Errorf("invalid replyAction activeTooltip")
	}
	if r.Highlight != nil {
		if err := r.Highlight.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// ComposerControlSpec 描述 composer_item 槽位的高级原生控件形态（左右停靠、电平动画圆钮、收尾加载环与状态气泡）。
type ComposerControlSpec struct {
	Placement  ComposerPlacement   `json:"placement,omitempty"`
	Mode       ComposerControlMode `json:"mode,omitempty"`
	Tone       Tone                `json:"tone,omitempty"`
	Level      float64             `json:"level,omitempty"`
	StatusHint string              `json:"statusHint,omitempty"`
	Shortcut   string              `json:"shortcut,omitempty"`
}

// Clone 返回 ComposerControlSpec 的值拷贝副本。
func (c *ComposerControlSpec) Clone() *ComposerControlSpec {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

// EffectivePlacement 返回 composer_item 的生效停靠区（缺省为 leading）。
func (c ComposerControlSpec) EffectivePlacement() ComposerPlacement {
	if c.Placement == "" {
		return ComposerPlacementLeading
	}
	return c.Placement
}

// EffectiveMode 返回 composer_item 的生效视觉形态（缺省为 icon）。
func (c ComposerControlSpec) EffectiveMode() ComposerControlMode {
	if c.Mode == "" {
		return ComposerModeIcon
	}
	return c.Mode
}

// Validate 校验 ComposerControlSpec 的停靠区、形态、语义色、电平范围及气泡/快捷键文案。
func (c ComposerControlSpec) Validate() error {
	switch c.Placement {
	case "", ComposerPlacementLeading, ComposerPlacementTrailing:
	default:
		return fmt.Errorf("unsupported composerControl placement %q", c.Placement)
	}
	switch c.Mode {
	case "", ComposerModeIcon, ComposerModeMeterCircle, ComposerModeSpinner:
	default:
		return fmt.Errorf("unsupported composerControl mode %q", c.Mode)
	}
	if c.Tone != "" && !c.Tone.Valid() {
		return fmt.Errorf("unsupported composerControl tone %q", c.Tone)
	}
	if math.IsNaN(c.Level) || math.IsInf(c.Level, 0) || c.Level < 0 || c.Level > 1 {
		return fmt.Errorf("composerControl level must be finite in [0..1]")
	}
	if c.StatusHint != "" && !isValidLabel(c.StatusHint) {
		return fmt.Errorf("invalid composerControl statusHint")
	}
	if c.Shortcut != "" && !isValidLabel(c.Shortcut) {
		return fmt.Errorf("invalid composerControl shortcut")
	}
	return nil
}

func decodeReplyActionSpec(node *strictjson.Node) (*ReplyActionSpec, error) {
	if node.Kind != strictjson.KindObject {
		return nil, fmt.Errorf("must be a JSON object")
	}
	allowed := map[string]struct{}{
		"activeTarget":          {},
		"activeIcon":            {},
		"activeTooltip":         {},
		"keepVisibleWhenActive": {},
		"highlight":             {},
	}
	for _, f := range node.Fields {
		if _, ok := allowed[f.Key]; !ok {
			return nil, fmt.Errorf("unknown field %q", f.Key)
		}
		if f.Value.Kind == strictjson.KindNull {
			return nil, fmt.Errorf("field %q must not be null", f.Key)
		}
	}
	spec := &ReplyActionSpec{}
	for _, sf := range []struct {
		key string
		dst *string
	}{
		{"activeTarget", &spec.ActiveTarget},
		{"activeIcon", &spec.ActiveIcon},
		{"activeTooltip", &spec.ActiveTooltip},
	} {
		if f := node.Get(sf.key); f != nil {
			s, err := f.AsString()
			if err != nil {
				return nil, fmt.Errorf("%s must be a string", sf.key)
			}
			*sf.dst = s
		}
	}
	if f := node.Get("keepVisibleWhenActive"); f != nil {
		b, err := f.AsBool()
		if err != nil {
			return nil, fmt.Errorf("keepVisibleWhenActive must be a boolean")
		}
		spec.KeepVisibleWhenActive = b
	}
	if f := node.Get("highlight"); f != nil {
		hl, err := decodeReplyHighlightSpec(f)
		if err != nil {
			return nil, fmt.Errorf("highlight: %w", err)
		}
		spec.Highlight = hl
	}
	return spec, nil
}

func decodeOptionalStrictInt(node *strictjson.Node, key string, dst *int) error {
	f := node.Get(key)
	if f == nil {
		return nil
	}
	v, err := f.AsInt64()
	if err != nil {
		return fmt.Errorf("%s must be an integer", key)
	}
	if v < 0 || v > 1<<30 {
		return fmt.Errorf("%s out of range", key)
	}
	*dst = int(v)
	return nil
}

func decodeOptionalStrictStrings(node *strictjson.Node, pairs []struct {
	key string
	dst *string
}) error {
	for _, sf := range pairs {
		if f := node.Get(sf.key); f != nil {
			s, err := f.AsString()
			if err != nil {
				return fmt.Errorf("%s must be a string", sf.key)
			}
			*sf.dst = s
		}
	}
	return nil
}

func decodeOptionalStrictBools(node *strictjson.Node, pairs []struct {
	key string
	dst *bool
}) error {
	for _, bf := range pairs {
		if f := node.Get(bf.key); f != nil {
			b, err := f.AsBool()
			if err != nil {
				return fmt.Errorf("%s must be a boolean", bf.key)
			}
			*bf.dst = b
		}
	}
	return nil
}

func checkStrictObjectFields(node *strictjson.Node, allowed map[string]struct{}) error {
	if node.Kind != strictjson.KindObject {
		return fmt.Errorf("must be a JSON object")
	}
	for _, f := range node.Fields {
		if _, ok := allowed[f.Key]; !ok {
			return fmt.Errorf("unknown field %q", f.Key)
		}
		if f.Value.Kind == strictjson.KindNull {
			return fmt.Errorf("field %q must not be null", f.Key)
		}
	}
	return nil
}

func decodeReplyHighlightSpec(node *strictjson.Node) (*ReplyHighlightSpec, error) {
	allowed := map[string]struct{}{
		"sessionId": {}, "messageSeq": {}, "sentence": {}, "sentenceOccurrence": {},
		"focus": {}, "focusOccurrence": {}, "blockKind": {}, "blockIndex": {},
		"blockBadge": {}, "summary": {}, "energy": {}, "dimmed": {}, "seekable": {}, "dragTip": {}, "anchors": {},
	}
	if err := checkStrictObjectFields(node, allowed); err != nil {
		return nil, err
	}
	hl := &ReplyHighlightSpec{}
	if err := decodeOptionalStrictStrings(node, []struct {
		key string
		dst *string
	}{
		{"sessionId", &hl.SessionID},
		{"sentence", &hl.Sentence},
		{"focus", &hl.Focus},
		{"blockKind", &hl.BlockKind},
		{"blockBadge", &hl.BlockBadge},
		{"dragTip", &hl.DragTip},
	}); err != nil {
		return nil, err
	}
	for _, ip := range []struct {
		key string
		dst *int
	}{
		{"messageSeq", &hl.MessageSeq},
		{"sentenceOccurrence", &hl.SentenceOccurrence},
		{"focusOccurrence", &hl.FocusOccurrence},
		{"blockIndex", &hl.BlockIndex},
	} {
		if err := decodeOptionalStrictInt(node, ip.key, ip.dst); err != nil {
			return nil, err
		}
	}
	if err := decodeOptionalStrictBools(node, []struct {
		key string
		dst *bool
	}{
		{"summary", &hl.Summary},
		{"dimmed", &hl.Dimmed},
		{"seekable", &hl.Seekable},
	}); err != nil {
		return nil, err
	}
	if f := node.Get("energy"); f != nil {
		v, err := f.AsFloat64()
		if err != nil {
			return nil, fmt.Errorf("energy must be a number")
		}
		hl.Energy = v
	}
	if f := node.Get("anchors"); f != nil {
		anchors, err := decodeReplyHighlightAnchors(f)
		if err != nil {
			return nil, err
		}
		hl.Anchors = anchors
	}
	return hl, nil
}

func decodeReplyHighlightAnchors(node *strictjson.Node) ([]ReplyHighlightAnchor, error) {
	if node.Kind != strictjson.KindArray {
		return nil, fmt.Errorf("anchors must be an array")
	}
	if len(node.Elems) > MaxReplyHighlightAnchors {
		return nil, fmt.Errorf("anchors exceeds %d limit", MaxReplyHighlightAnchors)
	}
	allowed := map[string]struct{}{
		"id": {}, "messageSeq": {}, "sentence": {}, "occurrence": {},
		"blockKind": {}, "blockIndex": {}, "summary": {}, "badge": {},
	}
	out := make([]ReplyHighlightAnchor, 0, len(node.Elems))
	for i, el := range node.Elems {
		if err := checkStrictObjectFields(el, allowed); err != nil {
			return nil, fmt.Errorf("anchors[%d]: %w", i, err)
		}
		var a ReplyHighlightAnchor
		if err := decodeOptionalStrictStrings(el, []struct {
			key string
			dst *string
		}{
			{"id", &a.ID}, {"sentence", &a.Sentence}, {"blockKind", &a.BlockKind}, {"badge", &a.Badge},
		}); err != nil {
			return nil, fmt.Errorf("anchors[%d]: %w", i, err)
		}
		for _, ip := range []struct {
			key string
			dst *int
		}{
			{"messageSeq", &a.MessageSeq}, {"occurrence", &a.Occurrence}, {"blockIndex", &a.BlockIndex},
		} {
			if err := decodeOptionalStrictInt(el, ip.key, ip.dst); err != nil {
				return nil, fmt.Errorf("anchors[%d]: %w", i, err)
			}
		}
		if err := decodeOptionalStrictBools(el, []struct {
			key string
			dst *bool
		}{{"summary", &a.Summary}}); err != nil {
			return nil, fmt.Errorf("anchors[%d]: %w", i, err)
		}
		out = append(out, a)
	}
	return out, nil
}

func decodeComposerControlSpec(node *strictjson.Node) (*ComposerControlSpec, error) {
	if node.Kind != strictjson.KindObject {
		return nil, fmt.Errorf("must be a JSON object")
	}
	allowed := map[string]struct{}{
		"placement":  {},
		"mode":       {},
		"tone":       {},
		"level":      {},
		"statusHint": {},
		"shortcut":   {},
	}
	for _, f := range node.Fields {
		if _, ok := allowed[f.Key]; !ok {
			return nil, fmt.Errorf("unknown field %q", f.Key)
		}
		if f.Value.Kind == strictjson.KindNull {
			return nil, fmt.Errorf("field %q must not be null", f.Key)
		}
	}
	spec := &ComposerControlSpec{}
	if f := node.Get("placement"); f != nil {
		s, err := f.AsString()
		if err != nil {
			return nil, fmt.Errorf("placement must be a string")
		}
		spec.Placement = ComposerPlacement(s)
	}
	if f := node.Get("mode"); f != nil {
		s, err := f.AsString()
		if err != nil {
			return nil, fmt.Errorf("mode must be a string")
		}
		spec.Mode = ComposerControlMode(s)
	}
	if f := node.Get("tone"); f != nil {
		s, err := f.AsString()
		if err != nil {
			return nil, fmt.Errorf("tone must be a string")
		}
		spec.Tone = Tone(s)
	}
	if f := node.Get("level"); f != nil {
		v, err := f.AsFloat64()
		if err != nil {
			return nil, fmt.Errorf("level must be a number")
		}
		spec.Level = v
	}
	if f := node.Get("statusHint"); f != nil {
		s, err := f.AsString()
		if err != nil {
			return nil, fmt.Errorf("statusHint must be a string")
		}
		spec.StatusHint = s
	}
	if f := node.Get("shortcut"); f != nil {
		s, err := f.AsString()
		if err != nil {
			return nil, fmt.Errorf("shortcut must be a string")
		}
		spec.Shortcut = s
	}
	return spec, nil
}
