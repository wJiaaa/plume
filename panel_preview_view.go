// 右侧「文件预览」视图渲染（代码高亮、Markdown、图片、PDF）与文件图标/大小格式化。
package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
)

// buildPreviewPane 渲染右侧「文件预览」标签页。
func (a *app) buildPreviewPane(c *ui.Context, tab *panelTab, p palette) {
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
				toggleLabel, toggleIcon := "源码", iconCode
				if st.showSource {
					toggleLabel, toggleIcon = "渲染", iconEye
				}
				a.panelHeaderIconButton(c, fmt.Sprintf("prev-md-mode-%d", tab.id), "切换 Markdown "+toggleLabel, "切换为"+toggleLabel, toggleIcon, p, func() {
					st.showSource = !st.showSource
				})
			}
			if st.mode == previewCode || (st.mode == previewMarkdown && st.showSource) {
				a.panelHeaderIconButton(c, fmt.Sprintf("prev-wrap-%d", tab.id), "切换自动换行", "自动换行", iconWrapText, p, func() {
					st.wrap = !st.wrap
					if st.ed != nil {
						st.ed.SoftWrap = st.wrap
					}
				})
			}
			a.panelHeaderIconButton(c, fmt.Sprintf("prev-open-%d", tab.id), "用默认应用打开", "用默认应用打开", iconExternalLink, p, func() {
				mygo.Shell.OpenPath(st.path)
			})
			a.panelHeaderIconButton(c, fmt.Sprintf("prev-reload-%d", tab.id), "刷新文件预览", "重新读取", iconRefreshCw, p, func() {
				a.loadFilePreview(st)
			})
		})

		// 主体渲染区
		switch st.mode {
		case previewLoading:
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
				ui.Text(c, "正在读取文件…").FontSize(13).TextColor(p.inkFaint)
			})
		case previewError:
			panelPlaceholder(c, p, placeholderSpec{
				key:       fmt.Sprintf("prev-err-%d", tab.id),
				icon:      iconTriangleAlert,
				iconSize:  24,
				iconColor: p.danger,
				title:     "无法打开文件",
				subtitle:  st.errText,
				actions: func() {
					a.panelActionButton(c, fmt.Sprintf("prev-err-retry-%d", tab.id), "重试", p, func() { a.loadFilePreview(st) })
				},
			})
		case previewCode:
			if st.ed != nil {
				st.ed.Theme = a.plumeEditorTheme(p, p.shell)
				st.ed.Font = ui.Font{Size: a.prefs.codeFontSizeValue()}
				st.ed.SoftWrap = st.wrap
				editor.View(c.Key(fmt.Sprintf("prev-ed-%d-%d", tab.id, st.loadGen)), st.ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.handle)
			}
		case previewMarkdown:
			if st.showSource && st.ed != nil {
				st.ed.Theme = a.plumeEditorTheme(p, p.shell)
				st.ed.Font = ui.Font{Size: a.prefs.codeFontSizeValue()}
				st.ed.SoftWrap = st.wrap
				editor.View(c.Key(fmt.Sprintf("prev-md-ed-%d-%d", tab.id, st.loadGen)), st.ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.handle)
			} else {
				a.md.Theme = a.replyMarkdownTheme(p)
				a.md.WrapCode = true
				a.md.ShareSelection = true
				a.md.Reveal = nil
				ui.Scroll(c.Key(fmt.Sprintf("prev-md-scroll-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().
					TrackScroll(&st.scrollState).Children(func() {
					ui.Box(c).FillWidth().Padding(16, 20, 32, 20).Children(func() {
						markdown.View(c.Key(fmt.Sprintf("prev-md-view-%d-%d", tab.id, st.loadGen)), st.text, &a.md)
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
		case previewPDF:
			ui.Scroll(c.Key(fmt.Sprintf("prev-pdf-scroll-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(16).Gap(12).Children(func() {
					if st.bitmap != nil {
						ui.Box(c).FillWidth().Radius(p.rBtn).Border(1, p.lineSoft).Background(p.card).Padding(8).Center().Children(func() {
							ui.Image(c, st.bitmap).MaxWidthPercent(100).Fit(ui.Contain)
						})
						ui.Text(c, "已渲染 PDF 首页预览；完整翻页与批注请用默认应用打开。").FontSize(12).TextColor(p.inkFaint)
					} else {
						ui.Icon(c, iconFileText).Size(32, 32).TextColor(p.inkFaint)
						ui.Text(c, filepath.Base(st.path)).FontSize(14).FontWeight(500).TextColor(p.ink)
						ui.Text(c, fmt.Sprintf("PDF 文档 · %s", formatByteSize(st.sizeBytes))).FontSize(12.5).TextColor(p.inkMuted)
					}
					ui.Row(c).Gap(8).Children(func() {
						a.panelActionButton(c, fmt.Sprintf("prev-pdf-open-%d", tab.id), "用默认应用打开", p, func() {
							mygo.Shell.OpenPath(st.path)
						})
						a.panelActionButton(c, fmt.Sprintf("prev-pdf-show-%d", tab.id), "在访达中显示", p, func() {
							mygo.Shell.ShowItemInFolder(st.path)
						})
					})
				})
			})
		default: // previewBinary
			panelPlaceholder(c, p, placeholderSpec{
				key:      fmt.Sprintf("prev-bin-%d", tab.id),
				icon:     iconFile,
				title:    filepath.Base(st.path),
				subtitle: fmt.Sprintf("二进制或大文件（%s），不支持文本内嵌预览。", formatByteSize(st.sizeBytes)),
				actions: func() {
					ui.Row(c).Gap(8).Children(func() {
						a.panelActionButton(c, fmt.Sprintf("prev-bin-open-%d", tab.id), "用默认应用打开", p, func() {
							mygo.Shell.OpenPath(st.path)
						})
						a.panelActionButton(c, fmt.Sprintf("prev-bin-show-%d", tab.id), "在访达中显示", p, func() {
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
