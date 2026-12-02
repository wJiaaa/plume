// chat_markdown_options.go 装配本地 Markdown 渲染选项并解析渲染可折叠 HTML <details> 卡片。
package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/locales"
	"plume/internal/markdown"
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
	msgs := locales.In(c.Locale())
	svc := c.Services()
	opts.FileActionBar = func(c *ui.Context, link ui.Element, actions []markdown.FileLinkAction, start int) {
		markdownFileActionBar(c, link, actions, start, p, a.reduceMotion(c))
	}
	opts.StripEmoji = opts == &a.md || opts == &a.thinkingMD
	anim := hoverFadeAnimation(a.reduceMotion(c))
	opts.AnimateColor = func(el ui.Element, key any, target ui.Color) ui.Color {
		return p.animateColor(el, key, target, anim)
	}
	opts.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		a.buildCodeBlock(c, b, p, msgID)
	}
	opts.CodeLink = func(code string) (string, bool) {
		if !isPlausibleFileCode(code) {
			return "", false
		}
		ref := a.resolveWorkspaceFileRef(cwd, code, svc)
		if !ref.ok {
			return "", false
		}
		return encodeWorkspaceFileQuery(code), true
	}
	opts.LinkIconRevision = markdownWorkspaceIndexes.revision.Load()
	opts.ResolveRevision = a.workspaceResolveRevision()
	opts.ResolveScope = cwd
	opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
		ref := a.resolveWorkspaceFileRef(cwd, dest, svc)
		if !ref.ok {
			return markdown.InlineObject{}, false
		}
		iconPath := ref.absPath
		if iconPath == "" {
			iconPath, _, _ = splitFilePathAndLine(ref.written)
		}
		ic, col := fileKindSVGAndColor(filepath.Ext(iconPath), p)
		if ref.isDir {
			// 旧 Plume 文件签里文件夹的配色（fileIcon.tsx 的 DIRECTORY）。
			ic, col = iconFolder, ui.Hex("#6f8ab0").MixOklab(ui.Hex("#93aed6"), p.darkMix)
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
	opts.FileLink = func(c *ui.Context, dest, label string) (markdown.FileLink, bool) {
		ref := a.resolveWorkspaceFileRef(cwd, dest, svc)
		if !ref.ok {
			return markdown.FileLink{}, false
		}
		caption, line := markdownFileLinkCaption(ref, label)
		file := markdown.FileLink{Label: caption, Line: line, Tooltip: markdownFileRefTooltip(ref)}
		if len(ref.choices) > 1 {
			file.Choices = make([]markdown.FileLinkChoice, 0, len(ref.choices))
			for _, choice := range ref.choices {
				choice := choice
				file.Choices = append(file.Choices, markdown.FileLinkChoice{
					Label:   markdownChoiceLabel(ref, choice),
					OnClick: func() { a.openMarkdownFile(c, ref.withChoice(choice)) },
				})
			}
			return file, true
		}
		file.OnClick = func() { a.openMarkdownFile(c, ref) }
		if isAppBundlePath(ref.absPath) {
			file.Actions = []markdown.FileLinkAction{
				{Label: msgs.SettingsRevealInFinder(), Icon: iconCornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.absPath) }},
			}
		} else {
			file.Actions = []markdown.FileLinkAction{
				{Label: msgs.MdContextOpenDefault(), Icon: iconExternalLink, OnClick: func() { a.openMarkdownPathDefault(ref.absPath) }},
				{Label: msgs.SettingsRevealInFinder(), Icon: iconCornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.absPath) }},
			}
		}
		return file, true
	}
	opts.OnLink = func(dest string) {
		if ref := a.resolveWorkspaceFileRef(cwd, dest, svc); ref.ok {
			if len(ref.choices) > 1 {
				a.pushToast(ui.Toast{Title: fmt.Sprintf("%s（%d）", msgs.MdContextOpenInFiles(), len(ref.choices)), Type: "warning"})
				return
			}
			a.openMarkdownFile(c, ref)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			svc.OpenURL(dest)
		}
	}
	// 文件签悬停时显示相对路径（对齐旧 Plume MarkdownLink 的 FileLink 路径提示）。
	opts.Preview = func(c *ui.Context, dest string) func(tip ui.Element) {
		ref := a.resolveWorkspaceFileRef(cwd, dest, svc)
		if !ref.ok {
			return nil
		}
		shown := markdownFileRefTooltip(ref)
		return func(tip ui.Element) {
			applyTooltipLook(c, tip)
			tip.Children(func() { ui.Text(c, shown) })
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if ref := a.resolveWorkspaceFileRef(cwd, dest, svc); ref.ok {
			a.buildMarkdownFileMenu(c, m, ref, msgs, svc)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			browserLabel := msgs.MdContextOpenBrowser()
			if name := markdownDefaultAppName(dest, svc); name != "" {
				browserLabel = fmt.Sprintf("%s（%s）", browserLabel, name)
			}
			if m.Item(browserLabel).Chosen() {
				svc.OpenURL(dest)
			}
			if m.Item(msgs.MdContextCopyLink()).Chosen() {
				a.copyMarkdownText(svc, dest, msgs)
			}
			m.Separator()
		}
		m.EditItems()
	}
	opts.ImageScope = ""
	// 统一复用加固后的 markdown.FileImages：禁止绝对路径/file://穿越与越界软链，且受常规文件与 20 MiB 上限保护。
	if cwd != "" {
		opts.ImageScope = filepath.Clean(cwd)
		opts.LoadImage = markdown.FileImages(cwd)
	} else {
		opts.LoadImage = nil
	}
	opts.OpenImage = func(info markdown.ImageInfo) {
		if cwd == "" {
			return
		}
		resolved, err := markdown.FileImagePath(cwd, info.URL)
		if err != nil {
			return
		}
		a.openMarkdownImageLightbox(cwd, resolved, info.Title)
	}
	opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		switch d.Block(i).Kind {
		case parser.Table:
			a.buildMarkdownTable(c, d, i, p, msgID)
			return true
		case parser.HTMLBlock:
			if a.buildMarkdownDetails(c, d, i, opts, p, msgID) {
				return true
			}
			return a.buildMarkdownHTMLContainer(c, d, i, opts)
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
		if strings.HasPrefix(strings.ToLower(c.Locale()), "en") {
			summary = "Details"
		} else {
			summary = "详情"
		}
	}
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
		if hdr.Hovered() {
			arrowCol = p.inkMuted
		}
		hdr.Children(func() {
			rotatingChevron(c, *open, 13, arrowCol, 0, reduced)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				markdown.View(c.Key("mddetails-summary-md-"+detailsKey), summary, opts)
			})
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

// buildMarkdownHTMLContainer renders a safe block-level HTML container as nested Markdown.
func (a *app) buildMarkdownHTMLContainer(c *ui.Context, d *parser.Document, blockIdx int, opts *markdown.Options) bool {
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
func parseDetailsHTML(raw string) (summary, body string, defaultOpen, ok bool) {
	parsed, ok := markdown.ParseHTMLDetails(raw)
	if !ok {
		return "", "", false, false
	}
	return parsed.Summary, strings.Trim(parsed.Body, "\r\n"), parsed.Open, true
}
