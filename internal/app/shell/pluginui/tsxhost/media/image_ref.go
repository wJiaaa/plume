// image_ref.go 实现受控缩略图预览组件 PlumeImageRef，全程仅消费不透明 ImageRef 而不暴露本地绝对路径。
package media

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeImageRefProps struct {
	Key          string  `json:"key,omitempty"`
	ImageRef     string  `json:"imageRef,omitempty"`
	Width        float64 `json:"width,omitempty"`
	Height       float64 `json:"height,omitempty"`
	Fit          string  `json:"fit,omitempty"`
	FallbackIcon string  `json:"fallbackIcon,omitempty"`
	Tooltip      string  `json:"tooltip,omitempty"`
}

type imageRefRenderKey struct {
	pluginID     string
	imageRef     string
	fit          string
	fallbackIcon string
	rev          uint64
}

func mountPlumeImageRef(p tsx.Props, h Hooks) {
	pal := theme.Reader()
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-imgref")
	}
	refFn := p.StringFunc("imageRef")
	fitFn := p.StringFunc("fit")
	fallbackFn := p.StringFunc("fallbackIcon")
	widthFn := p.FloatFunc("width", 44)
	heightFn := p.FloatFunc("height", 28)
	pluginID := h.PluginID

	keyMemo := ui.NewMemo(func() imageRefRenderKey {
		var rev uint64
		if h.ImageReadyRev != nil {
			rev = h.ImageReadyRev()
		}
		return imageRefRenderKey{
			pluginID:     pluginID,
			imageRef:     strings.TrimSpace(refFn()),
			fit:          strings.ToLower(strings.TrimSpace(fitFn())),
			fallbackIcon: strings.TrimSpace(fallbackFn()),
			rev:          rev,
		}
	})

	box := ui.Box().Key(baseKey).Style(
		s.Overflow(s.Clip), s.BorderWidth(1),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			w := float32(widthFn())
			hVal := float32(heightFn())
			if w <= 0 {
				w = 44
			}
			if hVal <= 0 {
				hVal = 28
			}
			return s.Of(s.Width(w), s.Height(hVal))
		}),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Elevated), s.BorderColor(cur.LineSoft))
		}),
	)
	if p.Has("tooltip") {
		box.Tooltip(p.StringFunc("tooltip"))
	}
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(keyMemo.Get, func(k imageRefRenderKey) {
			if h.ResolveImageRef != nil && k.imageRef != "" {
				if bmp, ready := h.ResolveImageRef(k.pluginID, k.imageRef); ready && bmp != nil {
					fitMode := ui.Cover
					if k.fit == "contain" {
						fitMode = ui.Contain
					}
					ui.Image(bmp).Fit(fitMode).
						Key(baseKey+"-bmp").
						Role(ui.RoleImage).
						Style(s.Width(s.Fill), s.Height(s.Fill))
					return
				}
			}
			fallback := icons.FileImage
			if k.fallbackIcon != "" {
				fallback = icons.ByName(k.fallbackIcon)
			}
			ui.Icon(fallback).Style(
				s.Width(13), s.Height(13),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
	})
}
