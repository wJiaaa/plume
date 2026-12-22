// terminal.go 实现流式原生终端 <PlumeTerminal> 及其自定义 JSON 配色叠加函数 ApplyTerminalThemeJSON。
package embedded

import (
	"encoding/json"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/ui/tokens/theme"
)

const maxTerminalThemeJSONBytes = 4096

type plumeTerminalProps struct {
	Key      string  `json:"key,omitempty"`
	StreamID string  `json:"streamId"`
	FontSize float64 `json:"fontSize,omitempty"`
	Theme    string  `json:"theme,omitempty"`
}

// TerminalThemePayload 描述外部 TSX 插件可选传入 <PlumeTerminal> 的自定义终端配色 JSON 载荷。
type TerminalThemePayload struct {
	Background string   `json:"background,omitempty"`
	Foreground string   `json:"foreground,omitempty"`
	Cursor     string   `json:"cursor,omitempty"`
	CursorText string   `json:"cursorText,omitempty"`
	Selection  string   `json:"selection,omitempty"`
	Palette    []string `json:"palette,omitempty"`
}

// ApplyTerminalThemeJSON 将可选 JSON 终端配色叠加到宿主默认终端色板；空串、超长或非法 JSON 时原样返回基线色板。
func ApplyTerminalThemeJSON(base theme.TerminalColors, raw string) theme.TerminalColors {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxTerminalThemeJSONBytes {
		return base
	}
	var in TerminalThemePayload
	if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
		return base
	}
	out := base
	bgChanged := false
	fgChanged := false
	if c, ok := theme.ParseHex(in.Background); ok {
		out.Background = c
		bgChanged = true
	}
	if c, ok := theme.ParseHex(in.Foreground); ok {
		out.Foreground = c
		fgChanged = true
	}
	if c, ok := theme.ParseHex(in.Cursor); ok {
		out.Cursor = c
	} else if fgChanged {
		out.Cursor = out.Foreground
	}
	if c, ok := theme.ParseHex(in.CursorText); ok {
		out.CursorText = c
	} else if bgChanged {
		out.CursorText = out.Background
	}
	if c, ok := theme.ParseHex(in.Selection); ok {
		out.Selection = c
	} else if fgChanged {
		out.Selection = out.Foreground.Alpha(0.22)
	}
	for i := 0; i < len(in.Palette) && i < len(out.Palette); i++ {
		if c, ok := theme.ParseHex(in.Palette[i]); ok {
			out.Palette[i] = c
		}
	}
	return out
}

func mountPlumeTerminal(p tsx.Props, h Hooks) {
	if h.isClosed() {
		return
	}
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-term")
	}
	streamFn := p.StringFunc("streamId")
	fontFn := p.FloatFunc("fontSize", 0)
	themeFn := p.StringFunc("theme")
	pluginID := h.PluginID
	surfaceID := h.SurfaceID

	box := ui.Column().Key(baseKey).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(streamFn, func(rawStreamID string) {
			sid := strings.TrimSpace(rawStreamID)
			if !pluginapi.IsValidTerminalStreamID(sid) || h.BuildTerminal == nil {
				return
			}
			// 在建终端前先同步当前流配色，确保首帧即以目标配色创建而不先闪现默认底色。
			if h.SetTerminalTheme != nil {
				h.SetTerminalTheme(pluginID, sid, strings.TrimSpace(ui.Untrack(themeFn)))
			}
			h.BuildTerminal(pluginID, surfaceID, sid, float32(ui.Untrack(fontFn)))
			// 因为字号与配色变更只应更新既有终端实例而非重建子树与 PTY 读泵，所以通过 ui.Watch 热更新。
			firstFont := true
			ui.Watch(fontFn, func(next, _ float64) {
				if firstFont {
					firstFont = false
					return
				}
				if h.SetTerminalFont != nil {
					h.SetTerminalFont(pluginID, sid, float32(next))
				}
			})
			firstTheme := true
			ui.Watch(themeFn, func(next, _ string) {
				if firstTheme {
					firstTheme = false
					return
				}
				if h.SetTerminalTheme != nil {
					h.SetTerminalTheme(pluginID, sid, strings.TrimSpace(next))
				}
			})
		})
	})
}
