// image_ref.go 实现受控缩略图预览组件 PlumeImageRef，支持壁纸与 media:// CAS 缩略图、
// 按目标尺寸 2x Retina 或显式 maxSide 解析、渐进 fallback 回退与调用方样式覆盖，全程不暴露本地路径。
package media

import (
	"math"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	defaultImageRefWidth    = 44.0
	defaultImageRefHeight   = 28.0
	defaultFallbackIconSize = 13.0
)

type plumeImageRefProps struct {
	Key              string  `json:"key,omitempty"`
	ImageRef         string  `json:"imageRef,omitempty"`
	MediaRef         string  `json:"mediaRef,omitempty"`
	MaxSide          int     `json:"maxSide,omitempty"`
	FallbackRef      string  `json:"fallbackRef,omitempty"`
	FallbackMaxSide  int     `json:"fallbackMaxSide,omitempty"`
	Width            float64 `json:"width,omitempty"`
	Height           float64 `json:"height,omitempty"`
	Fit              string  `json:"fit,omitempty"`
	FallbackIcon     string  `json:"fallbackIcon,omitempty"`
	FallbackIconSize float64 `json:"fallbackIconSize,omitempty"`
	Tooltip          string  `json:"tooltip,omitempty"`
}

type imageRefRenderKey struct {
	pluginID         string
	imageRef         string
	maxSide          int
	fallbackRef      string
	fallbackMaxSide  int
	fit              string
	fallbackIcon     string
	fallbackIconSize float32
	rev              uint64
}

func resolveImageRefMaxSide(width, height, explicitMaxSide float64, hasExplicit bool) int {
	if hasExplicit {
		if explicitMaxSide <= 0 {
			return 0
		}
		return int(math.Ceil(explicitMaxSide))
	}
	w := width
	h := height
	if w <= 0 {
		w = defaultImageRefWidth
	}
	if h <= 0 {
		h = defaultImageRefHeight
	}
	side := max(w, h)
	return int(math.Ceil(side * 2))
}

func normalizeMaxSideValue(v float64) int {
	if v <= 0 {
		return 0
	}
	return int(math.Ceil(v))
}

func resolvePlumeImageRefBitmap(h Hooks, k imageRefRenderKey) *ui.Bitmap {
	if h.ResolveImageRef == nil || k.imageRef == "" {
		return nil
	}
	if bmp, ready := h.ResolveImageRef(k.pluginID, k.imageRef, k.maxSide); ready && bmp != nil {
		return bmp
	}
	if k.fallbackRef == "" && k.fallbackMaxSide <= 0 {
		return nil
	}
	fbRef := k.fallbackRef
	if fbRef == "" {
		fbRef = k.imageRef
	}
	// 与刚失败的主图查询参数完全相同时跳过冗余回调。
	if fbRef == k.imageRef && k.fallbackMaxSide == k.maxSide {
		return nil
	}
	if bmp, ready := h.ResolveImageRef(k.pluginID, fbRef, k.fallbackMaxSide); ready && bmp != nil {
		return bmp
	}
	return nil
}

func mountPlumeImageRef(p tsx.Props, h Hooks) {
	pal := theme.Reader()
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-imgref")
	}
	refFn := p.StringFunc("imageRef")
	mediaRefFn := p.StringFunc("mediaRef")
	fallbackRefFn := p.StringFunc("fallbackRef")
	fitFn := p.StringFunc("fit")
	fallbackFn := p.StringFunc("fallbackIcon")
	fallbackIconSizeFn := p.FloatFunc("fallbackIconSize", defaultFallbackIconSize)
	widthFn := p.FloatFunc("width", defaultImageRefWidth)
	heightFn := p.FloatFunc("height", defaultImageRefHeight)
	hasMaxSide := p.Has("maxSide")
	maxSideFn := p.FloatFunc("maxSide", 0)
	fallbackMaxSideFn := p.FloatFunc("fallbackMaxSide", 0)
	pluginID := h.PluginID

	keyMemo := ui.NewMemo(func() imageRefRenderKey {
		var rev uint64
		if h.ImageReadyRev != nil {
			rev = h.ImageReadyRev()
		}
		primaryRef := strings.TrimSpace(mediaRefFn())
		if primaryRef == "" {
			primaryRef = strings.TrimSpace(refFn())
		}
		iconSize := float32(fallbackIconSizeFn())
		if iconSize <= 0 {
			iconSize = float32(defaultFallbackIconSize)
		}
		return imageRefRenderKey{
			pluginID:         pluginID,
			imageRef:         primaryRef,
			maxSide:          resolveImageRefMaxSide(widthFn(), heightFn(), maxSideFn(), hasMaxSide),
			fallbackRef:      strings.TrimSpace(fallbackRefFn()),
			fallbackMaxSide:  normalizeMaxSideValue(fallbackMaxSideFn()),
			fit:              strings.ToLower(strings.TrimSpace(fitFn())),
			fallbackIcon:     strings.TrimSpace(fallbackFn()),
			fallbackIconSize: iconSize,
			rev:              rev,
		}
	})

	box := ui.Box().Key(baseKey).Style(
		// 因为 mygo-tsx 将 style.borderWidth 编译为四边 s.Edges 单元，而标量 s.BorderWidth(1) 会在
		// 四边均为 0（Edges.IsSet()==false）时回退生效，所以默认边框必须用 s.BorderWidth(s.Pad(1))，
		// 确保调用方显式传 borderWidth: 0 时能完整覆盖无边框。
		s.Overflow(s.Clip), s.BorderWidth(s.Pad(1)),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			w := float32(widthFn())
			hVal := float32(heightFn())
			if w <= 0 {
				w = float32(defaultImageRefWidth)
			}
			if hVal <= 0 {
				hVal = float32(defaultImageRefHeight)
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
	// p.ApplyStyle 位于默认尺寸与主题层之后，按 MyGo 图层合并顺序覆盖边框、背景、圆角与宽高。
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(keyMemo.Get, func(k imageRefRenderKey) {
			if bmp := resolvePlumeImageRefBitmap(h, k); bmp != nil {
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
			if strings.EqualFold(k.fallbackIcon, "none") {
				return
			}
			fallback := icons.FileImage
			if k.fallbackIcon != "" {
				fallback = icons.ByName(k.fallbackIcon)
			}
			iconSize := k.fallbackIconSize
			if iconSize <= 0 {
				iconSize = float32(defaultFallbackIconSize)
			}
			ui.Icon(fallback).Style(
				s.Width(iconSize), s.Height(iconSize),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
	})
}
