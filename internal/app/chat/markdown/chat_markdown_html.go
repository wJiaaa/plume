// chat_markdown_html.go 负责安全渲染 Markdown 内的 HTML <details> 折叠卡片与受控块级容器。
package markdown

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

// buildMarkdownDetails 对单块完整闭合的 <details>...</details> HTMLBlock 渲染轻量折叠卡片
// （对齐旧 Plume Disclosure variant="framed"）。被空行拆分成多块的片段返回 false 交由默认渲染。
func (a *view) buildMarkdownDetails(c *ui.Context, d *parser.Document, blockIdx int, opts *markdown.Options, p theme.Palette, msgID int, sessionID, paneID string) bool {
	b := d.Block(blockIdx)
	raw := strings.TrimRight(d.Lines(blockIdx), "\n")
	summary, body, defaultOpen, ok := ParseDetailsHTML(raw)
	if !ok {
		return false
	}
	if summary == "" {
		summary = locales.In(c.Locale()).MarkdownDetailsDefaultSummary()
	}
	reduced := a.ReduceMotion(c)
	now := c.Now()
	detailsKey := fmt.Sprintf("%d:%d", msgID, b.Start)
	if paneID != "" {
		detailsKey = fmt.Sprintf("%s:%d:%d", paneID, msgID, b.Start)
	}

	card := ui.Column(c.Key("mddetails-"+detailsKey)).FillWidth().Margin(2, 0).
		Radius(p.RBtn).Border(1, p.LineSoft).Clip()
	open := ui.Local(card, "details-open", func() bool { return defaultOpen })
	card.Children(func() {
		hdr := ui.ButtonBase(c.Key("mddetails-hdr-"+detailsKey)).FillWidth().
			Padding(8, 12).Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(summary).Expanded(*open)
		arrowCol := anim.ChevronHoverColor(p, hdr, "mddetails-chev-col", hdr.Hovered(), p.InkFaint, p.InkMuted)
		hdr.Children(func() {
			anim.RotatingChevron(c, *open, 13, arrowCol, 0, reduced)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				markdown.View(c.Key("mddetails-summary-md-"+detailsKey), summary, opts)
			})
		})
		var activePane *state.ChatPane
		if a.RenderPopout != nil {
			activePane = a.RenderPopout.EnsurePane()
		}
		var bodyShown float32
		hdr.OnClick(func() {
			next := !*open
			shrinking := float32(0)
			if !next {
				shrinking = bodyShown
			}
			if msgID > 0 {
				if view := a.resolveSessionView(sessionID); view != nil {
					a.HoldTranscriptFor(activePane, view, now, shrinking)
				}
			}
			*open = next
		})
		bodyShown = anim.PlumeCollapse(c, "mddetails-body-"+detailsKey, *open, reduced, func() {
			if body == "" {
				return
			}
			ui.Column(c).FillWidth().Padding(0, 12, 12, 12).Children(func() {
				markdown.View(c.Key("mddetails-md-"+detailsKey), body, opts)
			})
		})
	})
	return true
}

// buildMarkdownHTMLContainer renders a safe block-level HTML container as nested Markdown.
func (a *view) buildMarkdownHTMLContainer(c *ui.Context, d *parser.Document, blockIdx int, opts *markdown.Options) bool {
	raw := strings.TrimRight(d.Lines(blockIdx), "\n")
	container, ok := markdown.ParseHTMLContainer(raw)
	if !ok {
		return false
	}
	box := ui.Column(c).FillWidth()
	switch container.Align {
	case markdown.HTMLAlignCenter:
		box.TextAlign(ui.Center)
	case markdown.HTMLAlignRight:
		box.TextAlign(ui.End)
	case markdown.HTMLAlignLeft:
		box.TextAlign(ui.Start)
	}
	box.Children(func() {
		if strings.TrimSpace(container.Body) != "" {
			markdown.View(c.Key(fmt.Sprintf("mdhtml-%d", blockIdx)), container.Body, opts)
		}
	})
	return true
}

// parseDetailsHTML 仅解析完整闭合在同一 HTMLBlock 内的单个 <details>...</details> 块。
// 按 CommonMark Type 6 规则，中间含空行的 <details> 会被解析器拆成多个块，此类片段返回 ok=false。
func ParseDetailsHTML(raw string) (summary, body string, defaultOpen, ok bool) {
	parsed, ok := markdown.ParseHTMLDetails(raw)
	if !ok {
		return "", "", false, false
	}
	return parsed.Summary, strings.Trim(parsed.Body, "\r\n"), parsed.Open, true
}
