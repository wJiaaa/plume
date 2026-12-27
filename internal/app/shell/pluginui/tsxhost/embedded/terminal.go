// terminal.go 实现流式原生终端 <PlumeTerminal> 的挂载与字号/配色热更新。
package embedded

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type plumeTerminalProps struct {
	Key      string  `json:"key,omitempty"`
	StreamID string  `json:"streamId"`
	FontSize float64 `json:"fontSize,omitempty"`
	Theme    string  `json:"theme,omitempty"`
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
