// terminal.go 实现流式原生终端 <PlumeTerminal> 的挂载、字号/配色热更新与宿主终端视图装配辅助。
package embedded

import (
	"io"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// NativeTerminalSpec 描述宿主复用原生终端视图所需的窄回调集合。
type NativeTerminalSpec struct {
	PluginID     string
	StreamID     string
	Font         terminal.Font
	LoadTheme    func() string
	GetHosted    func() *terminal.Terminal
	OpenRelay    func() (io.ReadWriteCloser, bool)
	BindHosted   func(term *terminal.Terminal) bool
	ReleaseRelay func()
	TrackFocus   func(el ui.Element)
}

// BuildTerminalTheme 按当前主题色板与可选 JSON 覆写构造 MyGo 终端配色对象。
func BuildTerminalTheme(r ui.Reader[theme.Palette], customJSON string) *terminal.Theme {
	cur := theme.Compute(false, theme.AccentBlue, 0.5)
	if r != nil {
		cur = r.Peek()
	} else if theme.TryCurrentUI() != nil {
		cur = theme.Peek()
	}
	c := theme.ApplyTerminalThemeJSON(theme.ResolveTerminalColors(cur), customJSON)
	return &terminal.Theme{
		Background: c.Background,
		Foreground: c.Foreground,
		Cursor:     c.Cursor,
		CursorText: c.CursorText,
		Selection:  c.Selection,
		Palette:    c.Palette,
	}
}

// BuildNativeTerminalView 在 TSX 容器内挂载或复用常驻原生终端控件，并接入主题热更新与焦点跟踪。
func BuildNativeTerminalView(spec NativeTerminalSpec) {
	r := theme.Reader()
	loadTheme := func() string {
		if spec.LoadTheme != nil {
			return spec.LoadTheme()
		}
		return ""
	}
	th := BuildTerminalTheme(r, loadTheme())

	var curTerm *terminal.Terminal
	if spec.GetHosted != nil {
		curTerm = spec.GetHosted()
	}
	if curTerm == nil {
		if spec.OpenRelay == nil || spec.BindHosted == nil {
			return
		}
		relay, ok := spec.OpenRelay()
		if !ok || relay == nil {
			ui.Text(locales.TsxTerminalDisconnected).Key("tsx-term-disc-"+spec.StreamID).Style(
				s.Padding(theme.Space12),
				s.FontSize(theme.FontCaption),
				s.TextColor(s.Palette.TextMuted),
			)
			return
		}
		nextTerm, err := terminal.New(terminal.Options{
			Conn:          relay,
			Font:          spec.Font,
			Theme:         th,
			DarkTheme:     th,
			Padding:       terminal.Padding{X: 8, Y: 6},
			PaddingColor:  terminal.PaddingExtend,
			NoExitMessage: true,
			OnExit: func(_ int) {
				if spec.ReleaseRelay != nil {
					spec.ReleaseRelay()
				}
			},
		})
		if err != nil {
			_ = relay.Close() // 构造终端失败时关闭借用读端防止读泵阻塞
			ui.Text(err.Error()).Key("tsx-term-err-"+spec.StreamID).Style(
				s.Padding(theme.Space12),
				s.FontSize(theme.FontCaption),
				s.TextColor(s.Palette.Danger),
			)
			return
		}
		if !spec.BindHosted(nextTerm) {
			_ = nextTerm.Close()
			return
		}
		curTerm = nextTerm
	} else {
		curTerm.SetTheme(th, th)
		curTerm.SetFont(spec.Font)
	}

	firstTheme := true
	theme.WatchOn(r, func(_, _ theme.Palette) {
		if firstTheme {
			firstTheme = false
			return
		}
		nextTh := BuildTerminalTheme(r, loadTheme())
		curTerm.SetTheme(nextTh, nextTh)
	})
	termEl := terminal.View(curTerm).Key("tsx-term-native-"+spec.PluginID+"-"+spec.StreamID).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0),
	)
	if spec.TrackFocus != nil {
		spec.TrackFocus(termEl)
	}
}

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
