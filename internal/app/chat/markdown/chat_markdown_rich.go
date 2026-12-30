// chat_markdown_rich.go 装配对话与文档预览的离线数学公式（KaTeX/LaTeX）、Mermaid 图表与 ```ui 原生界面块渲染。
package markdown

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/markdown/diagram"
	"plume/internal/ui/tokens/theme"
)

// bindRichMarkdownOptions 启用 ExtDollarMath 并注册行内/块级公式、Mermaid 图表与 ```ui 原生界面块渲染回调。
// 全部按值捕获上下文参数，杜绝同窗格多条消息共享可变绑定导致的串号。
func (a *view) bindRichMarkdownOptions(
	opts *markdown.Options,
	pal ui.Reader[theme.Palette],
	cwd, sessionID, paneID string,
	childMode bool,
	msgID int,
	kind OptionKind,
	allowNativeUI bool,
) {
	_ = cwd
	if pal == nil {
		pal = theme.Reader()
	}
	opts.Extensions = parser.Default | parser.ExtDollarMath
	opts.InlineMath = func(tex string, size float32) (markdown.InlineObject, bool) {
		// 对齐 Electron markdown.css .markdown .katex { font-size: 1.06em }，行内与块级公式统一 1.06 倍。
		scaled := size * 1.06
		res, err := diagram.RenderMath(tex, false, scaled)
		if err != nil || res.SVG == nil {
			return markdown.InlineObject{}, false
		}
		rawSVG, fallbackSVG := res.RawSVG, res.SVG
		_ = coloredInlineMathSVG(tex, rawSVG, fallbackSVG, scaled, inlineMathTargetColor(pal.Peek(), kind))
		return markdown.InlineObject{
			Width:  res.Width,
			Height: res.Ascent,
			Depth:  res.Descent,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				// 必须走 Painter.Image（drawSVG 管线）而非 Painter.Icon：
				// MyGo 的 drawIcon 经 text.System.Mask 持锁后再调 svgFonts.Shape 会死锁含 <text> 的 SVG；
				// 绘制前按当前 Palette（含 DarkMix 插值）替换 currentColor 并走量化 LRU 缓存，确保深色与过渡态可读。
				svg := coloredInlineMathSVG(tex, rawSVG, fallbackSVG, scaled, inlineMathTargetColor(pal.Peek(), kind))
				painter.Image(svg, r, ui.Contain)
			},
		}, true
	}
	opts.Math = func(tex string) { a.buildDisplayMathBlock(tex, pal, kind) }
	if opts.Code == nil {
		opts.Code = map[string]func(cb *markdown.CodeBlockView){}
	}
	opts.Code["mermaid"] = func(cb *markdown.CodeBlockView) {
		a.buildMermaidBlock(cb, pal, msgID, sessionID, paneID)
	}
	if allowNativeUI {
		opts.Code["ui"] = func(cb *markdown.CodeBlockView) {
			a.buildNativeUIBlock(cb, msgID, sessionID, paneID, childMode, kind)
		}
	} else {
		delete(opts.Code, "ui")
	}
}

type mermaidBlockKey struct {
	code      string
	pluginRev uint64
	animating bool
	darkMixQ  uint8
	card      s.Color
	ink       s.Color
	accent    s.Color
	line      s.Color
}

func (a *view) buildMermaidBlock(cb *markdown.CodeBlockView, pal ui.Reader[theme.Palette], msgID int, sessionID, paneID string) {
	if pal == nil {
		pal = theme.Reader()
	}
	srcLine := cb.SourceLine()
	ui.DynamicOn(cb.Open, func(open bool) {
		if open {
			// 流式未闭合时保持普通代码块，不读 cb.Code() 避免每 token 销毁重建。
			a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
			return
		}
		keyMemo := ui.NewMemo(func() mermaidBlockKey {
			cur := pal.Get()
			mk := mermaidBlockKey{
				code:      cb.Code(),
				pluginRev: a.app.PluginsSignals().WatchCatalog(),
				animating: cur.Animating,
				darkMixQ:  uint8(theme.QuantizedDarkMix(cur.DarkMix)*4 + 0.5),
			}
			// 主题明暗渐变期省略逐帧插值色，仅按 4 阶 darkMixQ 重建；落定后恢复精确色板，避免 60fps 重复渲染 SVG。
			if !cur.Animating {
				mk.card = cur.Card
				mk.ink = cur.Ink
				mk.accent = cur.Accent
				mk.line = cur.Line
			}
			return mk
		})
		ui.DynamicOn(keyMemo.Get, func(mk mermaidBlockKey) {
			curP := pal.Peek()
			if mk.animating {
				curP = ui.Untrack(func() theme.Palette { return a.quantizedAnimPalette(curP) })
			}
			if a.renderPluginCodeBlock(cb, msgID, sessionID, paneID, strings.TrimSuffix(mk.code, "\n")) {
				return
			}
			res, err := diagram.RenderMermaid(mk.code, curP)
			if err != nil || res.SVG == nil {
				a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
				return
			}
			boxKey := fmt.Sprintf("mermaid-%s-%d-%d", paneID, msgID, srcLine)
			ui.Column().Key(boxKey).Style(s.Width(s.Fill), s.Margin(theme.Space12, 0)).Children(func() {
				buildCenteredHScroll(boxKey+"-sc", 0, 0, 0, func() {
					buildMermaidImage(res)
				})
			})
		})
	})
}

// buildMermaidImage 按原始逻辑尺寸画出整张图；超大图由 diagram 预先切片，这里只负责无缝拼接。
func buildMermaidImage(res diagram.MermaidResult) {
	if len(res.Tiles) == 0 {
		ui.Image(res.SVG).Fit(ui.Contain).Style(s.Width(res.Width), s.Height(res.Height), s.NoShrink(true))
		return
	}
	ui.Column().Style(s.Width(res.Width), s.Height(res.Height), s.NoShrink(true)).Children(func() {
		for i, row := range res.Tiles {
			ui.Row().Key(i).Style(s.NoShrink(true)).Children(func() {
				for j, tile := range row {
					// 因为像素框取整后各片宽高比会有细微差别，等比缩放会让接缝错位，所以这里填满像素框。
					ui.Image(tile.SVG).Fit(ui.FillBox).Style(
						s.Width(tile.Width), s.Height(tile.Height), s.NoShrink(true),
					).Key(j)
				}
			})
		}
	})
}
