// panel_preview_view.go 渲染文本/Markdown/图片/PDF 预览窗格及文件图标、体积格式化辅助。
package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/locales"
	"plume/internal/markdown"
)

// buildPreviewPane 渲染右侧「文件预览」标签页。
func (a *app) buildPreviewPane(c *ui.Context, tab *panelTab, p palette) {
	m := locales.In(c.Locale())
	st := tab.preview
	if st == nil {
		return
	}
	ui.Column(c.Key(fmt.Sprintf("preview-pane-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 预览头部信息条
		ui.Row(c.Key(fmt.Sprintf("preview-hdr-%d", tab.id))).Shrink(0).FillWidth().Height(36).Padding(0, 10).Gap(6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			ui.Text(c, st.relPath).FontSize(12).TextColor(p.inkMuted).Tooltip(st.path).SingleLine().Grow(1).MinWidth(0)
			if st.sizeBytes > 0 {
				ui.Text(c, formatByteSize(st.sizeBytes)).FontSize(11).TextColor(p.inkFaint).FontFeatures("tnum").Shrink(0)
			}
			if st.mode == previewMarkdown {
				toggleLabel, toggleIcon := m.PreviewMarkdownSource(), iconCode
				if st.showSource {
					toggleLabel, toggleIcon = m.PreviewMarkdownRendered(), iconEye
				}
				a.panelHeaderIconButton(c, fmt.Sprintf("prev-md-mode-%d", tab.id), m.PreviewMarkdownToggleLabel(toggleLabel), m.PreviewMarkdownToggleTooltip(toggleLabel), toggleIcon, p, func() {
					st.showSource = !st.showSource
					a.syncCurrentSessionPanelPersistence()
				})
			}
			if st.mode == previewCode || (st.mode == previewMarkdown && st.showSource) {
				a.panelHeaderIconButton(c, fmt.Sprintf("prev-wrap-%d", tab.id), m.PreviewWrapLabel(), m.PreviewWrapTooltip(), iconWrapText, p, func() {
					st.wrap = !st.wrap
					if st.ed != nil {
						st.ed.SoftWrap = st.wrap
					}
					a.syncCurrentSessionPanelPersistence()
				})
			}
			a.panelHeaderIconButton(c, fmt.Sprintf("prev-open-%d", tab.id), m.PreviewOpenDefault(), m.PreviewOpenDefault(), iconExternalLink, p, func() {
				if err := mygo.Shell.OpenPath(st.path); err != nil {
					a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			})
			a.panelHeaderIconButton(c, fmt.Sprintf("prev-reload-%d", tab.id), m.PreviewReloadLabel(), m.PreviewReloadTooltip(), iconRefreshCw, p, func() {
				a.loadFilePreview(st)
			})
		})

		// 主体渲染区
		switch st.mode {
		case previewLoading:
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
				ui.Text(c, m.PreviewLoading()).FontSize(13).TextColor(p.inkFaint)
			})
		case previewError:
			panelPlaceholder(c, p, placeholderSpec{
				key:       fmt.Sprintf("prev-err-%d", tab.id),
				icon:      iconTriangleAlert,
				iconSize:  24,
				iconColor: p.danger,
				title:     m.PreviewOpenFailedTitle(),
				subtitle:  st.errText,
				actions: func() {
					a.panelActionButton(c, fmt.Sprintf("prev-err-retry-%d", tab.id), m.CommonRetry(), p, func() { a.loadFilePreview(st) })
				},
			})
		case previewCode:
			if st.ed != nil {
				st.ed.Theme = a.plumeEditorTheme(p, p.shell)
				st.ed.Font = ui.Font{Family: a.resolvedCodeFont(), Size: a.prefs.codeFontSizeValue()}
				st.ed.LineHeight = a.prefs.codeLineHeightValue()
				st.ed.SoftWrap = st.wrap
				editor.View(c.Key(fmt.Sprintf("prev-ed-%d-%d", tab.id, st.loadGen)), st.ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.handle)
			}
		case previewMarkdown:
			if st.showSource && st.ed != nil {
				st.ed.Theme = a.plumeEditorTheme(p, p.shell)
				st.ed.Font = ui.Font{Family: a.resolvedCodeFont(), Size: a.prefs.codeFontSizeValue()}
				st.ed.LineHeight = a.prefs.codeLineHeightValue()
				st.ed.SoftWrap = st.wrap
				editor.View(c.Key(fmt.Sprintf("prev-md-ed-%d-%d", tab.id, st.loadGen)), st.ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.handle)
			} else {
				// 复用标签页持久持有的 st.md，使用文档专用配置（不把对话文件签画进普通 Markdown 文件预览）。
				st.md.Theme = a.replyMarkdownTheme(p)
				st.md.WrapCode = true
				st.md.ShareSelection = true
				st.md.Reveal = nil
				a.configureDocumentMarkdownOptions(c, &st.md, p, filepath.Dir(st.path))
				ui.Scroll(c.Key(fmt.Sprintf("prev-md-scroll-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().
					TrackScroll(&st.scrollState).Children(func() {
					ui.Box(c).FillWidth().Padding(16, 20, 32, 20).Children(func() {
						markdown.View(c.Key(fmt.Sprintf("prev-md-view-%d-%d", tab.id, st.loadGen)), st.text, &st.md)
					})
				})
			}
		case previewImage:
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Padding(16).Gap(8).Children(func() {
				if st.bitmap != nil {
					ui.Box(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
						ui.Image(c, st.bitmap).MaxWidthPercent(100).MaxHeightPercent(100).Fit(ui.Contain)
					})
					if st.imgW > 0 && st.imgH > 0 {
						ui.Text(c, fmt.Sprintf("%d × %d", st.imgW, st.imgH)).FontSize(11.5).TextColor(p.inkFaint).FontFeatures("tnum")
					}
				}
			})
		case previewVideo:
			a.buildVideoPreviewPane(c, tab, st, p)
		case previewAudio:
			a.buildAudioPreviewPane(c, tab, st, p)
		case previewPDF:
			a.buildPDFPreviewPane(c, tab, st, p)
		default: // previewBinary
			panelPlaceholder(c, p, placeholderSpec{
				key:      fmt.Sprintf("prev-bin-%d", tab.id),
				icon:     iconFile,
				title:    filepath.Base(st.path),
				subtitle: m.PreviewBinarySubtitle(formatByteSize(st.sizeBytes)),
				actions: func() {
					ui.Row(c).Gap(8).Children(func() {
						a.panelActionButton(c, fmt.Sprintf("prev-bin-open-%d", tab.id), m.PreviewOpenDefault(), p, func() {
							if err := mygo.Shell.OpenPath(st.path); err != nil {
								a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
						})
						a.panelActionButton(c, fmt.Sprintf("prev-bin-show-%d", tab.id), m.SettingsRevealInFinder(), p, func() {
							mygo.Shell.ShowItemInFolder(st.path)
						})
					})
				},
			})
		}
	})
}

func isPreviewImageExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	default:
		return false
	}
}

func fileIconForName(name string) *ui.SVG {
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case isPreviewImageExt(ext):
		return iconImage
	case isPreviewVideoExt(ext):
		return iconFilm
	case isPreviewAudioExt(ext):
		return iconMusic
	case ext == ".md" || ext == ".markdown" || ext == ".txt" || ext == ".pdf":
		return iconFileText
	case editor.LanguageFor(filepath.Base(name)) != nil:
		return iconFileCode
	default:
		return iconFile
	}
}

func formatByteSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
