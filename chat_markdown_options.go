// chat_markdown_options.go 装配本地 Markdown 渲染选项并解析渲染可折叠 HTML <details> 卡片。
package main

import (
	"fmt"
	"html"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/locales"
	"plume/internal/markdown"
	"plume/internal/ui/theme"
)

// isAppBundlePath 识别 macOS 应用包或可执行脚本包，避免通过普通目录/链接点击直接启动外部程序。
func isAppBundlePath(p string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimRight(p, `/\`))) {
	case ".app", ".pkg", ".dmg", ".command", ".workflow", ".prefpane", ".action":
		return true
	default:
		return false
	}
}

// configureMarkdownOptions 为回复/气泡 Markdown 接通文件芯片、内嵌图片、右键菜单、悬停预览与极简表格钩子。
func (a *app) configureMarkdownOptions(c *ui.Context, opts *markdown.Options, p palette, cwd string, msgID int) {
	allowFuzzy, fuzzyWait := a.fuzzyFileRefWindow(msgID, c.Now())
	fuzzyWakeScheduled := false
	opts.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		a.buildCodeBlock(c, b, p, msgID)
	}
	opts.CodeLink = func(code string) (string, bool) {
		if !isPlausibleFileCode(code) {
			return "", false
		}
		ref := a.parseWorkspaceFileRefFor(cwd, code, allowFuzzy)
		if !ref.ok {
			if !allowFuzzy && !fuzzyWakeScheduled && fuzzyWait > 0 {
				fuzzyWakeScheduled = true
				c.After(fuzzyWait)
			}
			return "", false
		}
		if len(ref.candidates) > 1 {
			return encodeCandidatesLinkDest(cwd, ref.relPath, ref.line, ref.candidates), true
		}
		return encodeLocalFileLinkDest(ref), true
	}
	opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
		var ic *ui.SVG
		var col ui.Color
		if _, _, cands, ok := decodeCandidatesLinkDest(dest); ok && len(cands) > 0 {
			ic, col = fileKindSVGAndColor(filepath.Ext(cands[0]), p)
		} else {
			ref := a.parseWorkspaceFileRef(cwd, dest)
			if !ref.ok {
				return markdown.InlineObject{}, false
			}
			ic, col = fileKindSVGAndColor(filepath.Ext(ref.absPath), p)
			if ref.isDir {
				ic, col = iconFolder, theme.FolderIconColor(p.darkMix)
			}
		}
		iconDim := max(float32(11), size*0.92)
		return markdown.InlineObject{
			Width:  iconDim + 3,
			Height: iconDim * 0.84,
			Depth:  iconDim * 0.16,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				box := ui.Rect{
					X: r.X,
					Y: r.Y + (r.H-iconDim)/2,
					W: iconDim,
					H: iconDim,
				}
				painter.Icon(ic, box, col)
			},
		}, true
	}
	opts.OnLink = func(dest string) {
		a.handleMarkdownLinkClick(c, dest, cwd)
	}
	opts.Preview = func(c *ui.Context, dest string) func(tip ui.Element) {
		return a.buildFileRefPreviewTooltip(c, p, dest, cwd)
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		a.buildMarkdownLinkContextMenu(c, m, dest, cwd)
	}
	// 统一复用加固后的 markdown.FileImages：禁止绝对路径/file://穿越与越界软链，且受常规文件与 20 MiB 上限保护。
	if cwd != "" {
		opts.LoadImage = markdown.FileImages(cwd)
		opts.OnImageClick = func(dest, alt string) {
			a.openMarkdownImageLightbox(cwd, msgID, dest, alt)
		}
	} else {
		opts.LoadImage = nil
		opts.OnImageClick = nil
	}
	opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		switch d.Block(i).Kind {
		case parser.Table:
			a.buildMarkdownTable(c, d, i, p, msgID)
			return true
		case parser.HTMLBlock:
			return a.buildMarkdownDetails(c, d, i, opts, p, msgID)
		default:
			return false
		}
	}
}

// configureDocumentMarkdownOptions 专供文件面板 Markdown 预览使用：保留代码块、表格、折叠块与相对图片，
// 但刻意不注册 CodeLink / LinkIcon（避免把对话行内代码文件签画进普通 Markdown 文件里）。
func (a *app) configureDocumentMarkdownOptions(c *ui.Context, opts *markdown.Options, p palette, docDir string) {
	msgs := locales.In(c.Locale())
	svc := c.Services()
	opts.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		a.buildCodeBlock(c, b, p, 0)
	}
	opts.CodeLink = nil
	opts.LinkIcon = nil
	opts.Preview = nil
	opts.OnLink = func(dest string) {
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			svc.OpenURL(dest)
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			if m.Item(msgs.MdContextOpenBrowser()).Chosen() {
				svc.OpenURL(dest)
			}
			if m.Item(msgs.MdContextCopyLink()).Chosen() {
				svc.WriteClipboard(dest)
			}
			m.Separator()
		}
		m.EditItems()
	}
	if docDir != "" {
		opts.LoadImage = markdown.FileImages(docDir)
	} else {
		opts.LoadImage = nil
	}
	opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		switch d.Block(i).Kind {
		case parser.Table:
			a.buildMarkdownTable(c, d, i, p, 0)
			return true
		case parser.HTMLBlock:
			return a.buildMarkdownDetails(c, d, i, opts, p, 0)
		default:
			return false
		}
	}
}

// buildMarkdownDetails 对单块完整闭合的 <details>...</details> HTMLBlock 渲染轻量折叠卡片
// （对齐旧 Plume Disclosure variant="framed"）。被空行拆分成多块的片段返回 false 交由默认渲染。
func (a *app) buildMarkdownDetails(c *ui.Context, d *parser.Document, blockIdx int, opts *markdown.Options, p palette, msgID int) bool {
	b := d.Block(blockIdx)
	raw := strings.TrimRight(d.Lines(blockIdx), "\n")
	summary, body, defaultOpen, ok := parseDetailsHTML(raw)
	if !ok {
		return false
	}
	if summary == "" {
		summary = locales.In(c.Locale()).MarkdownDetailsDefaultSummary()
	}
	th := a.replyMarkdownTheme(p)
	reduced := a.reduceMotion(c)
	now := c.Now()
	detailsKey := fmt.Sprintf("%d:%d:%d", msgID, b.Start, len(raw))

	card := ui.Column(c.Key("mddetails-"+detailsKey)).FillWidth().Margin(2, 0).
		Radius(p.rBtn).Border(1, p.lineSoft).Clip()
	open := ui.Local(card, "details-open", func() bool { return defaultOpen })
	card.Children(func() {
		hdr := ui.ButtonBase(c.Key("mddetails-hdr-"+detailsKey)).FillWidth().
			Padding(8, 12).Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(summary)
		arrowCol := p.inkFaint
		titleCol := p.inkMuted
		if hdr.Hovered() {
			arrowCol = p.inkMuted
			titleCol = p.ink
		}
		hdr.Children(func() {
			rotatingChevron(c, *open, 13, arrowCol, 0, reduced)
			ui.Text(c, summary).FontSize(th.FontSize).TextColor(titleCol).Grow(1).MinWidth(0)
		})
		var bodyShown float32
		hdr.OnClick(func() {
			next := !*open
			shrinking := float32(0)
			if !next {
				shrinking = bodyShown
			}
			if msgID > 0 {
				if view := a.currentView(); view != nil {
					view.holdTranscript(now, shrinking)
				}
			}
			*open = next
		})
		bodyShown = plumeCollapse(c, "mddetails-body-"+detailsKey, *open, reduced, func() {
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

// parseDetailsHTML 仅解析完整闭合在同一 HTMLBlock 内的单个 <details>...</details> 块。
// 按 CommonMark Type 6 规则，中间含空行的 <details> 会被解析器拆成多个块，此类片段返回 ok=false。
func parseDetailsHTML(raw string) (summary, body string, defaultOpen, ok bool) {
	s := strings.TrimSpace(raw)
	if len(s) < len("<details></details>") {
		return "", "", false, false
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "<details") || !isDetailsTagBoundary(lower, len("<details")) {
		return "", "", false, false
	}
	openEnd := strings.IndexByte(s, '>')
	if openEnd < 0 || !strings.HasSuffix(lower, "</details>") {
		return "", "", false, false
	}
	depth := 0
	for i := 0; i < len(lower); {
		lt := strings.IndexByte(lower[i:], '<')
		if lt < 0 {
			break
		}
		i += lt
		switch {
		case strings.HasPrefix(lower[i:], "<details") && isDetailsTagBoundary(lower, i+len("<details")):
			depth++
			i += len("<details")
		case strings.HasPrefix(lower[i:], "</details>"):
			depth--
			endPos := i + len("</details>")
			if depth < 0 {
				return "", "", false, false
			}
			if depth == 0 && endPos < len(lower) {
				return "", "", false, false
			}
			i = endPos
		default:
			i++
		}
	}
	if depth != 0 {
		return "", "", false, false
	}

	openAttrs := lower[len("<details"):openEnd]
	defaultOpen = hasHTMLBoolAttr(openAttrs, "open")

	inner := s[openEnd+1 : len(s)-len("</details>")]
	innerLower := strings.ToLower(inner)
	trimmedStart := len(inner) - len(strings.TrimLeft(inner, " \t\r\n"))
	if strings.HasPrefix(innerLower[trimmedStart:], "<summary") && isDetailsTagBoundary(innerLower, trimmedStart+len("<summary")) {
		if sumOpenEnd := strings.IndexByte(inner[trimmedStart:], '>'); sumOpenEnd >= 0 {
			sumContentStart := trimmedStart + sumOpenEnd + 1
			if sumClose := strings.Index(innerLower[sumContentStart:], "</summary>"); sumClose >= 0 {
				rawSummary := inner[sumContentStart : sumContentStart+sumClose]
				summary = strings.TrimSpace(html.UnescapeString(stripInlineHTMLTags(rawSummary)))
				body = inner[sumContentStart+sumClose+len("</summary>"):]
			} else {
				body = inner
			}
		} else {
			body = inner
		}
	} else {
		body = inner
	}
	body = strings.Trim(body, "\r\n")
	return summary, body, defaultOpen, true
}

func isDetailsTagBoundary(s string, pos int) bool {
	if pos >= len(s) {
		return false
	}
	switch s[pos] {
	case '>', ' ', '\t', '\n', '\r', '/':
		return true
	}
	return false
}

func hasHTMLBoolAttr(attrs, name string) bool {
	for _, tok := range strings.Fields(attrs) {
		if tok == name || strings.HasPrefix(tok, name+"=") {
			return true
		}
	}
	return false
}

func stripInlineHTMLTags(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inTag := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			inTag = true
		case '>':
			if inTag {
				inTag = false
				continue
			}
			b.WriteByte(s[i])
		default:
			if !inTag {
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
}
