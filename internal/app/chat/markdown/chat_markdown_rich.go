// chat_markdown_rich.go 装配对话与文档预览的离线数学公式（KaTeX/LaTeX）、Mermaid 图表与 ```ui 原生界面块渲染回调。
package markdown

import (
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
