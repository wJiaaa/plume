// media_widgets.go 向外部 TSX 插件暴露受控缩略图预览（PlumeImageRef）与点击/拖放图片导入区（PlumeFileDrop），全程不暴露任何本地绝对路径。
package tsxhost

import (
	"fmt"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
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

type plumeFileDropProps struct {
	Key         string `json:"key,omitempty"`
	UploadLabel string `json:"uploadLabel,omitempty"`
	DropHint    string `json:"dropHint,omitempty"`
	Tooltip     string `json:"tooltip,omitempty"`
	Compact     bool   `json:"compact,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
}

func registerPlumeMediaWidgets(app *tsx.App, host *Host, rec *surfaceRecord) {
	tsx.TypedComponent[plumeImageRefProps](app, "PlumeImageRef", func(p tsx.Props) {
		mountPlumeImageRef(p, host, rec)
	})
	tsx.TypedComponent[plumeFileDropProps](app, "PlumeFileDrop", func(p tsx.Props) {
		mountPlumeFileDrop(p, host, rec)
	})
}

type imageRefRenderKey struct {
	pluginID     string
	imageRef     string
	fit          string
	fallbackIcon string
	rev          uint64
}

func mountPlumeImageRef(p tsx.Props, host *Host, rec *surfaceRecord) {
	pal := theme.Reader()
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = fmt.Sprintf("plume-imgref-%d", widgetKeySeq.Add(1))
	}
	refFn := p.StringFunc("imageRef")
	fitFn := p.StringFunc("fit")
	fallbackFn := p.StringFunc("fallbackIcon")
	widthFn := p.FloatFunc("width", 44)
	heightFn := p.FloatFunc("height", 28)

	pluginID := ""
	if rec != nil {
		pluginID = rec.spec.PluginID
	}

	keyMemo := ui.NewMemo(func() imageRefRenderKey {
		var rev uint64
		if host != nil && host.ImageReadyRev != nil {
			rev = host.ImageReadyRev()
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
			h := float32(heightFn())
			if w <= 0 {
				w = 44
			}
			if h <= 0 {
				h = 28
			}
			return s.Of(s.Width(w), s.Height(h))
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
			if host != nil && host.ResolveImageRef != nil && k.imageRef != "" {
				if bmp, ready := host.ResolveImageRef(k.pluginID, k.imageRef); ready && bmp != nil {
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

func mountPlumeFileDrop(p tsx.Props, host *Host, rec *surfaceRecord) {
	pal := theme.Reader()
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = fmt.Sprintf("plume-drop-%d", widgetKeySeq.Add(1))
	}
	dragOver := ui.NewSignal(false)
	disabledFn := p.BoolFunc("disabled", false)
	uploadFn := p.StringFunc("uploadLabel")
	hintFn := p.StringFunc("dropHint")
	compact := p.Bool("compact", false)
	onResult := p.Callback("onResult")

	trigger := func(paths []string) {
		if ui.Untrack(disabledFn) {
			return
		}
		rec.markTrustedInput()
		if host == nil || host.ImportImage == nil {
			if onResult != nil {
				onResult(FileImportResult{Status: "error", Error: "image import unavailable"})
			}
			return
		}
		pluginID, gen, surfID := "", "", ""
		if rec != nil {
			pluginID = rec.spec.PluginID
			gen = rec.spec.Generation
			surfID = rec.spec.SurfaceID
		}
		host.ImportImage(pluginID, gen, surfID, paths, func(res FileImportResult) {
			if onResult != nil {
				onResult(res)
			}
		})
	}

	if compact {
		var tipFn func() string
		if p.Has("tooltip") {
			tipFn = p.StringFunc("tooltip")
		} else {
			tipFn = hintFn
		}
		btn := action.Button(action.ButtonSpec{
			Key:      baseKey + "-btn",
			Label:    uploadFn,
			Tooltip:  tipFn,
			Icon:     icons.FileImage,
			Tone:     action.ToneCard,
			Size:     action.SizeSM,
			Disabled: disabledFn,
			OnClick:  func() { trigger(nil) },
		})
		btn.OnFileDrop(func(files []string) {
			if len(files) > 0 {
				trigger(files)
			}
		})
		p.ApplyStyle(btn)
		return
	}

	zone := ui.Column().Key(baseKey).Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space6),
		s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if dragOver.Get() {
				return s.Of(s.Radius(cur.RCard), s.BorderStyle(s.Dashed), s.Background(cur.AccentDim), s.BorderColor(cur.Accent))
			}
			attrs := []s.Attr{s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.Line)}
			if disabledFn() {
				attrs = append(attrs, s.Opacity(0.50))
			}
			return s.Of(attrs...)
		}),
	).OnFileDragOver(func(over bool) {
		if ui.Untrack(disabledFn) {
			dragOver.Set(false)
			return
		}
		dragOver.Set(over)
	}).OnFileDrop(func(files []string) {
		dragOver.Set(false)
		if len(files) > 0 {
			trigger(files)
		}
	})
	if p.Has("tooltip") {
		zone.Tooltip(p.StringFunc("tooltip"))
	}
	p.ApplyStyle(zone)
	zone.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Icon(icons.FileImage).Style(
					s.Width(14), s.Height(14), s.NoShrink(true),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
						if dragOver.Get() {
							return cur.Accent
						}
						return cur.InkMuted
					})),
				)
				ui.Text(hintFn).Style(
					s.FontSize(theme.FontCaption), s.Grow(1), s.MinWidth(0),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
						if dragOver.Get() {
							return cur.Accent
						}
						return cur.InkMuted
					})),
				)
			})
			action.Button(action.ButtonSpec{
				Key:      baseKey + "-upload",
				Label:    uploadFn,
				Tone:     action.ToneCard,
				Size:     action.SizeSM,
				Disabled: disabledFn,
				OnClick:  func() { trigger(nil) },
			})
		})
	})
}
