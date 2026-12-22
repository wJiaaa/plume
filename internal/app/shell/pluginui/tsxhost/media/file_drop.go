// file_drop.go 实现图片拖放导入组件 PlumeFileDrop 与通用受控文件拖放选择区 PlumeFileDropZone。
package media

import (
	"encoding/json"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeFileDropProps struct {
	Key         string `json:"key,omitempty"`
	UploadLabel string `json:"uploadLabel,omitempty"`
	DropHint    string `json:"dropHint,omitempty"`
	Tooltip     string `json:"tooltip,omitempty"`
	Compact     bool   `json:"compact,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
}

type plumeFileDropZoneProps struct {
	Key         string `json:"key,omitempty"`
	Title       string `json:"title,omitempty"`
	UploadLabel string `json:"uploadLabel,omitempty"`
	DropHint    string `json:"dropHint,omitempty"`
	Tooltip     string `json:"tooltip,omitempty"`
	Extensions  string `json:"extensions,omitempty"`
	FilterName  string `json:"filterName,omitempty"`
	Multiple    bool   `json:"multiple,omitempty"`
	Compact     bool   `json:"compact,omitempty"`
	WrapOnly    bool   `json:"wrapOnly,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
}

func mountPlumeFileDrop(p tsx.Props, h Hooks) {
	pal := theme.Reader()
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-drop")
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
		h.markTrustedInput()
		if h.ImportImage == nil {
			if onResult != nil {
				onResult(FileImportResult{Status: "error", Error: "image import unavailable"})
			}
			return
		}
		h.ImportImage(paths, func(res FileImportResult) {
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

func mountPlumeFileDropZone(p tsx.Props, h Hooks) {
	pal := theme.Reader()
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-dropzone")
	}
	dragOver := ui.NewSignal(false)
	disabledFn := p.BoolFunc("disabled", false)
	uploadFn := p.StringFunc("uploadLabel")
	hintFn := p.StringFunc("dropHint")
	compact := p.Bool("compact", false)
	wrapOnly := p.Bool("wrapOnly", false)
	onResult := p.Callback("onResult")
	if onResult == nil {
		onResult = p.Callback("onDrop")
	}

	pickOpts := PathPickOptions{
		Title:      strings.TrimSpace(p.String("title")),
		Multiple:   p.Bool("multiple", true),
		Extensions: parseExtensionList(p.String("extensions")),
		FilterName: strings.TrimSpace(p.String("filterName")),
	}
	deliver := func(res PathPickResult) {
		if onResult != nil {
			onResult(res)
		}
	}
	triggerPick := func() {
		if ui.Untrack(disabledFn) {
			return
		}
		h.markTrustedInput()
		if h.PickPaths == nil {
			deliver(PathPickResult{Status: "error", Error: "path picker unavailable"})
			return
		}
		h.PickPaths(pickOpts, deliver)
	}
	triggerDrop := func(paths []string) {
		if ui.Untrack(disabledFn) || len(paths) == 0 {
			return
		}
		h.markTrustedInput()
		if h.AuthorizeDroppedFiles == nil {
			deliver(PathPickResult{Status: "error", Error: "file drop authorization unavailable"})
			return
		}
		h.AuthorizeDroppedFiles(paths, deliver)
	}

	if compact {
		tipFn := hintFn
		if p.Has("tooltip") {
			tipFn = p.StringFunc("tooltip")
		}
		btn := action.Button(action.ButtonSpec{
			Key:      baseKey + "-btn",
			Label:    uploadFn,
			Tooltip:  tipFn,
			Icon:     icons.CloudUpload,
			Tone:     action.ToneCard,
			Size:     action.SizeSM,
			Disabled: disabledFn,
			OnClick:  triggerPick,
		})
		btn.OnFileDrop(func(files []string) {
			triggerDrop(files)
		})
		p.ApplyStyle(btn)
		return
	}

	zone := ui.Column().Key(baseKey).Style(
		s.Width(s.Fill),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if dragOver.Get() {
				return s.Of(s.BorderWidth(1), s.BorderStyle(s.Dashed), s.Radius(cur.RCard), s.Background(cur.AccentDim), s.BorderColor(cur.Accent))
			}
			if wrapOnly {
				return s.Of(s.BorderWidth(1), s.Radius(cur.RCard), s.BorderColor(cur.LineSoft))
			}
			attrs := []s.Attr{s.BorderWidth(1), s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.Line)}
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
		triggerDrop(files)
	})
	if !wrapOnly {
		zone.Style(s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space6))
	}
	if p.Has("tooltip") {
		zone.Tooltip(p.StringFunc("tooltip"))
	}
	p.ApplyStyle(zone)
	zone.Children(func() {
		if wrapOnly {
			p.MountChildren()
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Icon(icons.CloudUpload).Style(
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
				OnClick:  triggerPick,
			})
		})
		p.MountChildren()
	})
}

// parseExtensionList 解析文件扩展名白名单属性：支持 JSON 字符串数组或逗号分隔列表。
func parseExtensionList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var strs []string
		if json.Unmarshal([]byte(trimmed), &strs) == nil {
			out := make([]string, 0, len(strs))
			for _, item := range strs {
				if ext := strings.TrimSpace(item); ext != "" {
					out = append(out, ext)
				}
			}
			return out
		}
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if ext := strings.TrimSpace(part); ext != "" {
			out = append(out, ext)
		}
	}
	return out
}
