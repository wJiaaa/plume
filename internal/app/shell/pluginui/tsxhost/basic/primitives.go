// primitives.go 实现 PlumeIcon 通用图标与 PlumeEmptyState 空状态占位组件。
package basic

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeIconProps struct {
	Key  string  `json:"key,omitempty"`
	Name string  `json:"name"`
	Size float64 `json:"size,omitempty"`
	Tone string  `json:"tone,omitempty"`
}

type plumeEmptyStateProps struct {
	Key         string  `json:"key,omitempty"`
	Icon        string  `json:"icon,omitempty"`
	IconSize    float64 `json:"iconSize,omitempty"`
	Title       string  `json:"title,omitempty"`
	Subtitle    string  `json:"subtitle,omitempty"`
	ActionLabel string  `json:"actionLabel,omitempty"`
	ActionTone  string  `json:"actionTone,omitempty"`
}

func mountPlumeIcon(p tsx.Props) {
	pal := theme.Reader()
	nameFn := p.StringFunc("name")
	sizeFn := p.FloatFunc("size", 14)
	toneFn := p.StringFunc("tone")
	key := strings.TrimSpace(p.String("key"))

	box := ui.Box().Style(s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
	if key != "" {
		box.Key(key)
	}
	p.ApplyCommon(box)
	box.Children(func() {
		ui.DynamicOn(nameFn, func(name string) {
			svg := icons.ByName(strings.TrimSpace(name))
			ui.Icon(svg).Style(
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					sz := float32(sizeFn())
					if sz <= 0 {
						sz = 14
					}
					return s.Of(s.Width(sz), s.Height(sz))
				}),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
					return parseIconTintColor(cur, toneFn())
				})),
			)
		})
	})
}

func parseIconTintColor(cur theme.Palette, tone string) s.Color {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "muted":
		return cur.InkMuted
	case "faint":
		return cur.InkFaint
	case "accent":
		return cur.Accent
	case "danger":
		return cur.Danger
	case "warning":
		return cur.Warning
	case "success":
		return cur.Ok
	default:
		return cur.Ink
	}
}

func mountPlumeEmptyState(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-empty")
	}
	iconFn := p.StringFunc("icon")
	titleFn := p.StringFunc("title")
	subFn := p.StringFunc("subtitle")
	actionLabelFn := p.StringFunc("actionLabel")
	actionToneFn := p.StringFunc("actionTone")
	iconSize := float32(p.Float("iconSize", 28))
	onAction := p.Callback("onAction")

	box := ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(iconFn, func(iconName string) {
			var svg *ui.SVG
			if trimmed := strings.TrimSpace(iconName); trimmed != "" {
				svg = icons.ByName(trimmed)
			}
			var actionsFn func()
			if onAction != nil || p.Has("actionLabel") {
				actionsFn = func() {
					ui.Show(func() bool { return strings.TrimSpace(actionLabelFn()) != "" }, func() {
						ui.DynamicOn(func() action.ButtonTone {
							return parseButtonTone(actionToneFn())
						}, func(tone action.ButtonTone) {
							action.Button(action.ButtonSpec{
								Key:   key + "-act",
								Label: actionLabelFn,
								Tone:  tone,
								Size:  action.SizeSM,
								OnClick: func() {
									h.markTrustedInput()
									if onAction != nil {
										onAction()
									}
								},
							})
						})
					})
				}
			}
			feedback.EmptyState(feedback.EmptySpec{
				Key:      key,
				Icon:     svg,
				IconSize: iconSize,
				Title:    titleFn,
				Subtitle: subFn,
				Actions:  actionsFn,
			})
		})
	})
}
