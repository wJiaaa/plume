// chat_markdown_doc_options.go 专供文档预览与静态 Markdown 卡片装配受限渲染选项（不启用对话文件签）。
package markdown

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/chat/filelink"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

// configureDocumentMarkdownOptions 专供文件面板 Markdown 预览使用：保留代码块、表格、折叠块与相对图片，
// 但刻意不注册 CodeLink / LinkIcon / FileLink（避免把对话行内代码文件签画进普通 Markdown 文件里）。
func (a *view) configureDocumentMarkdownOptions(c *ui.Context, opts *markdown.Options, p theme.Palette, docDir, docText string) {
	msgs := locales.In(c.Locale())
	svc := c.Services()
	opts.StripEmoji = false
	opts.FileActionBar = nil
	opts.FileLink = nil
	opts.CodeLink = nil
	opts.LinkIcon = nil
	opts.Preview = nil
	hoverAnim := anim.HoverFadeAnimation()
	opts.AnimateColor = func(el ui.Element, key any, target ui.Color) ui.Color {
		return p.AnimateColor(el, key, target, hoverAnim)
	}
	opts.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		a.buildCodeBlock(c, b, p, 0, "", "")
	}
	a.bindRichMarkdownOptions(opts, &state.MdOptionBinding{P: p}, KindReply, false)
	opts.OnLink = func(dest string) {
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			if a.host.OpenURL != nil && !strings.HasPrefix(dest, "mailto:") && !a.Overlays.ShiftHeld &&
				((a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.IsEnabled("plume.browser")) || a.OpenExternalURL != nil) {
				if err := a.host.OpenURL(dest, a.ActiveSessionID(), a.Overlays.ShiftHeld); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			} else {
				svc.OpenURL(dest)
			}
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			browserLabel := msgs.MdContextOpenBrowser()
			if name := filelink.MarkdownDefaultAppName(dest, svc); name != "" {
				browserLabel = msgs.MdContextOpenInBrowserName(name)
			} else if bn := kit.DetectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
				browserLabel = msgs.MdContextOpenInBrowserName(bn)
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
	opts.SetAllowRemoteImages(true)
	opts.ImageScope = "doc-local"
	if docDir != "" {
		opts.ImageScope = "doc:" + filepath.Clean(docDir)
	}
	validate := localImagePathValidator(a.App, docDir)
	opts.LoadImage = a.documentImageLoader(docDir)
	openDocImg := func(rawURL, title string) {
		if isHTTPSURL(rawURL) {
			svc.OpenURL(rawURL)
			return
		}
		if a.host.OpenDocumentMarkdownImageLightbox != nil && strings.TrimSpace(docText) != "" {
			a.host.OpenDocumentMarkdownImageLightbox(c, docDir, docText, rawURL, title)
			return
		}
		resolved, err := markdown.LocalFileImagePath(docDir, rawURL, validate)
		if err != nil {
			return
		}
		if a.host.OpenSingleMarkdownImageLightbox != nil {
			a.host.OpenSingleMarkdownImageLightbox(c, docDir, resolved, title)
		}
	}
	opts.OpenImage = func(info markdown.ImageInfo) {
		title := info.Title
		if title == "" {
			title = info.Alt
		}
		openDocImg(info.URL, title)
	}
	opts.OnImageClick = func(dest, alt string) {
		openDocImg(dest, alt)
	}
	opts.BlockKinds = markdown.BlockKindMask(parser.Table, parser.HTMLBlock)
	opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		switch d.Block(i).Kind {
		case parser.Table:
			a.buildMarkdownTable(c, d, i, p, 0, docDir, "", "", opts.ImageRevision())
			return true
		case parser.HTMLBlock:
			if a.buildMarkdownDetails(c, d, i, opts, p, 0, "", "") {
				return true
			}
			return a.buildMarkdownHTMLContainer(c, d, i, opts)
		default:
			return false
		}
	}
}
