// composer.go 1:1 封装基座富文本输入框 internal/ui/engines/richinput/composer：
// 暴露 <PlumeComposer>、<PlumeComposerSlot> 与 <PlumeComposerToolButton>，完整复用主对话外观、
// @提及候选菜单与高亮、发送/停止键变形、附件头部槽、工具栏插槽及光标插词/聚焦句柄。
package form

import (
	"encoding/json"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/richinput/composer"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	composerSlotHeader   = "header"
	composerSlotLeading  = "leading"
	composerSlotTrailing = "trailing"
)

// composerSlotRouter 在单个 TSX 表面内同步路由 <PlumeComposerSlot name="header"|"leading"|"trailing">，
// 实例归属单表面且仅在 UI 主线程访问，零包级全局可变状态。
type composerSlotRouter struct {
	active string
}

func (cr *composerSlotRouter) withTarget(target string, fn func()) {
	if cr == nil {
		fn()
		return
	}
	prev := cr.active
	cr.active = target
	defer func() { cr.active = prev }()
	fn()
}

type plumeComposerProps struct {
	Key           string       `json:"key,omitempty"`
	Value         string       `json:"value,omitempty"`
	Label         string       `json:"label,omitempty"`
	Placeholder   string       `json:"placeholder,omitempty"`
	AutoFocus     bool         `json:"autoFocus,omitempty"`
	MeasureWidth  float64      `json:"measureWidth,omitempty"`
	FontSize      float64      `json:"fontSize,omitempty"`
	MaxLines      int          `json:"maxLines,omitempty"`
	MaxHeight     float64      `json:"maxHeight,omitempty"`
	HeaderSlot    bool         `json:"headerSlot,omitempty"`
	HeaderShown   bool         `json:"headerShown,omitempty"`
	LeadingSlot   bool         `json:"leadingSlot,omitempty"`
	TrailingSlot  bool         `json:"trailingSlot,omitempty"`
	Mentions      string       `json:"mentions,omitempty"`
	MentionsLabel string       `json:"mentionsLabel,omitempty"`
	CanSend       bool         `json:"canSend,omitempty"`
	Running       bool         `json:"running,omitempty"`
	SendLabel     string       `json:"sendLabel,omitempty"`
	SendTooltip   string       `json:"sendTooltip,omitempty"`
	StopLabel     string       `json:"stopLabel,omitempty"`
	StaticSurface bool         `json:"staticSurface,omitempty"`
	InsertText    string       `json:"insertText,omitempty"`
	InsertSeq     int          `json:"insertSeq,omitempty"`
	FocusSeq      int          `json:"focusSeq,omitempty"`
	OnChange      func(string) `json:"onChange,omitempty"`
	OnSend        func()       `json:"onSend,omitempty"`
	OnStop        func()       `json:"onStop,omitempty"`
	OnCancel      func()       `json:"onCancel,omitempty"`
}

type plumeComposerSlotProps struct {
	Name string `json:"name"`
}

type plumeComposerToolButtonProps struct {
	Key      string `json:"key,omitempty"`
	Icon     string `json:"icon"`
	Label    string `json:"label,omitempty"`
	Tooltip  string `json:"tooltip,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	OnClick  func() `json:"onClick,omitempty"`
}

type composerMentionSpec struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
	AvatarRef   string `json:"avatarRef,omitempty"`
}

func mountPlumeComposerSlot(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	want := strings.ToLower(strings.TrimSpace(p.String("name")))
	if h.composerSlots == nil || h.composerSlots.active == "" || want != h.composerSlots.active {
		return
	}
	p.MountChildren()
}

func parseComposerMentions(raw string) []composerMentionSpec {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var items []composerMentionSpec
	if json.Unmarshal([]byte(trimmed), &items) != nil {
		return nil
	}
	return items
}

func buildComposerMentionProvider(p tsx.Props, h Hooks, key string) func(query string) []composer.MentionItem {
	if !p.Has("mentions") {
		return nil
	}
	rawFn := p.StringFunc("mentions")
	return func(query string) []composer.MentionItem {
		specs := parseComposerMentions(ui.Untrack(rawFn))
		if len(specs) == 0 {
			return nil
		}
		q := strings.ToLower(strings.TrimSpace(query))
		var head, rest []composer.MentionItem
		for _, sp := range specs {
			name := strings.TrimSpace(sp.Name)
			if name == "" {
				continue
			}
			low := strings.ToLower(name)
			if q != "" && !strings.Contains(low, q) {
				continue
			}
			item := toComposerMentionItem(h, key, sp)
			if q == "" || strings.HasPrefix(low, q) {
				head = append(head, item)
			} else {
				rest = append(rest, item)
			}
		}
		return append(head, rest...)
	}
}

func toComposerMentionItem(h Hooks, key string, sp composerMentionSpec) composer.MentionItem {
	it := composer.MentionItem{
		Key:         strings.TrimSpace(sp.Key),
		Name:        strings.TrimSpace(sp.Name),
		Description: strings.TrimSpace(sp.Description),
		AvatarKey:   strings.TrimSpace(sp.AvatarRef),
	}
	if iconName := strings.TrimSpace(sp.Icon); iconName != "" {
		it.Icon = icons.ByName(iconName)
	}
	if ref := strings.TrimSpace(sp.AvatarRef); ref != "" && h.ResolveImageRef != nil {
		pluginID := h.PluginID
		it.RenderAvatar = func(size float32) {
			renderComposerMentionAvatar(h, key+"-av-"+it.Key, pluginID, ref, size)
		}
	}
	return it
}

func renderComposerMentionAvatar(h Hooks, key, pluginID, ref string, size float32) {
	pal := theme.Reader()
	side := int(size * 2)
	if side <= 0 {
		side = 32
	}
	ui.DynamicOn(func() uint64 {
		if h.ImageReadyRev != nil {
			return h.ImageReadyRev()
		}
		return 0
	}, func(_ uint64) {
		if bmp, ready := h.ResolveImageRef(pluginID, ref, side); ready && bmp != nil {
			ui.Image(bmp).Fit(ui.Cover).Key(key).Style(
				s.Width(size), s.Height(size), s.Radius(size/2), s.NoShrink(true),
			)
			return
		}
		ui.Box().Key(key+"-ph").Style(
			s.Width(size), s.Height(size), s.Radius(size/2), s.NoShrink(true),
			s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		)
	})
}

func mountPlumeComposer(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-composer")
	}
	val := p.StringSignal("value", "")
	onChange := p.Callback("onChange")
	onSend := p.Callback("onSend")
	onStop := p.Callback("onStop")
	onCancel := p.Callback("onCancel")

	spec := composer.Spec{
		Key:           key,
		Value:         val,
		AutoFocus:     p.Bool("autoFocus", false),
		MeasureWidth:  float32(p.Float("measureWidth", 0)),
		FontSize:      float32(p.Float("fontSize", 0)),
		MaxLines:      p.Int("maxLines", 0),
		StaticSurface: p.Bool("staticSurface", false),
		Mentions:      buildComposerMentionProvider(p, h, key),
		Reduced:       h.ReducedMotion,
	}
	applyComposerOptionalProps(p, h, &spec, onSend, onStop, onCancel)

	if onChange != nil {
		firstVal := true
		ui.Watch(val.Get, func(cur, _ string) {
			if firstVal {
				firstVal = false
				return
			}
			onChange(cur)
		})
	}

	wrap := ui.Column().Key(key + "-wrap").Style(s.Width(s.Fill))
	p.ApplyStyle(wrap)
	var handle *composer.Handle
	wrap.Children(func() {
		handle = composer.View(spec)
	})
	watchComposerHandleActions(p, handle)
}

func applyComposerOptionalProps(
	p tsx.Props,
	h Hooks,
	spec *composer.Spec,
	onSend, onStop, onCancel func(...any),
) {
	if p.Has("label") {
		spec.Label = p.StringFunc("label")
	}
	if p.Has("placeholder") {
		spec.Placeholder = p.StringFunc("placeholder")
	}
	if p.Has("maxHeight") {
		maxHFn := p.FloatFunc("maxHeight", 0)
		spec.MaxHeight = func() float32 { return float32(maxHFn()) }
	}
	if p.Has("mentionsLabel") {
		spec.MentionsLabel = p.StringFunc("mentionsLabel")
	}
	if p.Has("canSend") {
		spec.CanSend = p.BoolFunc("canSend", false)
	}
	if p.Has("running") {
		spec.Running = p.BoolFunc("running", false)
	}
	if p.Has("sendLabel") {
		spec.SendLabel = p.StringFunc("sendLabel")
	}
	if p.Has("sendTooltip") {
		spec.SendTooltip = p.StringFunc("sendTooltip")
	}
	if p.Has("stopLabel") {
		spec.StopLabel = p.StringFunc("stopLabel")
	}
	if p.Bool("headerSlot", false) || p.Has("headerShown") {
		spec.Header = func() { h.composerSlots.withTarget(composerSlotHeader, p.MountChildren) }
		if p.Has("headerShown") {
			spec.HeaderShown = p.BoolFunc("headerShown", true)
		}
	}
	if p.Bool("leadingSlot", false) {
		spec.Leading = func() { h.composerSlots.withTarget(composerSlotLeading, p.MountChildren) }
	}
	if p.Bool("trailingSlot", false) {
		spec.Trailing = func() { h.composerSlots.withTarget(composerSlotTrailing, p.MountChildren) }
	}
	if onSend != nil {
		spec.OnSend = func() {
			h.markTrustedInput()
			onSend()
		}
	}
	if onStop != nil {
		spec.OnStop = func() {
			h.markTrustedInput()
			onStop()
		}
	}
	if onCancel != nil {
		spec.OnCancel = func() {
			h.markTrustedInput()
			onCancel()
		}
	}
}

func watchComposerHandleActions(p tsx.Props, handle *composer.Handle) {
	if handle == nil {
		return
	}
	if p.Has("insertSeq") {
		seqFn := p.FloatFunc("insertSeq", 0)
		textFn := p.StringFunc("insertText")
		applied := 0
		ui.Watch(func() int { return int(seqFn()) }, func(seq, _ int) {
			if seq <= 0 || seq == applied {
				return
			}
			applied = seq
			if txt := ui.Untrack(textFn); txt != "" {
				handle.InsertAtCaret(txt)
			}
		})
	}
	if p.Has("focusSeq") {
		seqFn := p.FloatFunc("focusSeq", 0)
		applied := 0
		ui.Watch(func() int { return int(seqFn()) }, func(seq, _ int) {
			if seq <= 0 || seq == applied {
				return
			}
			applied = seq
			handle.Focus()
		})
	}
}

func mountPlumeComposerToolButton(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-comp-btn")
	}
	iconFn := p.StringFunc("icon")
	labelFn := p.StringFunc("label")
	var tipFn func() string
	if p.Has("tooltip") {
		tipFn = p.StringFunc("tooltip")
	}
	disabledFn := p.BoolFunc("disabled", false)
	onClick := p.Callback("onClick")

	type toolBtnKey struct {
		icon     string
		disabled bool
	}
	ui.DynamicOn(func() toolBtnKey {
		return toolBtnKey{icon: strings.TrimSpace(iconFn()), disabled: disabledFn()}
	}, func(st toolBtnKey) {
		el := composer.ToolButton(composer.ToolButtonSpec{
			Key:      key,
			Icon:     icons.ByName(st.icon),
			Label:    labelFn,
			Tooltip:  tipFn,
			Disabled: st.disabled,
			Reduced:  h.ReducedMotion,
			OnClick: func() {
				h.markTrustedInput()
				if onClick != nil {
					onClick()
				}
			},
		})
		p.ApplyStyle(el)
	})
}
