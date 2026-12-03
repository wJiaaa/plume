// panel_preview_view.go 渲染文本/Markdown/图片/PDF 预览窗格及文件图标、体积格式化辅助。
package preview

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildPreviewPane 渲染右侧「文件预览」标签页。
func (a *view) buildPreviewPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	m := locales.In(c.Locale())
	st := tab.Preview
	if st == nil {
		return
	}
	ui.Column(c.Key(fmt.Sprintf("preview-pane-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 预览头部信息条
		ui.Row(c.Key(fmt.Sprintf("preview-hdr-%d", tab.Id))).Shrink(0).FillWidth().Height(36).Padding(0, 10).Gap(6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
			ui.Text(c, st.RelPath).FontSize(12).TextColor(p.InkMuted).Tooltip(st.Path).SingleLine().Grow(1).MinWidth(0)
			if st.SizeBytes > 0 {
				ui.Text(c, kit.FormatByteSize(st.SizeBytes)).FontSize(11).TextColor(p.InkFaint).FontFeatures("tnum").Shrink(0)
			}
			if st.Mode == state.PreviewMarkdown {
				toggleLabel, toggleIcon := m.PreviewMarkdownSource(), icons.Code
				if st.ShowSource {
					toggleLabel, toggleIcon = m.PreviewMarkdownRendered(), icons.Eye
				}
				kit.PanelHeaderIconButton(c, fmt.Sprintf("prev-md-mode-%d", tab.Id), m.PreviewMarkdownToggleLabel(toggleLabel), m.PreviewMarkdownToggleTooltip(toggleLabel), toggleIcon, p, func() {
					st.ShowSource = !st.ShowSource
					a.Bus.SyncCurrentSessionPanelPersistence()
				})
			}
			if st.Mode == state.PreviewCode || (st.Mode == state.PreviewMarkdown && st.ShowSource) {
				kit.PanelHeaderIconButton(c, fmt.Sprintf("prev-wrap-%d", tab.Id), m.PreviewWrapLabel(), m.PreviewWrapTooltip(), icons.WrapText, p, func() {
					st.Wrap = !st.Wrap
					if st.Ed != nil {
						st.Ed.SoftWrap = st.Wrap
					}
					a.Bus.SyncCurrentSessionPanelPersistence()
				})
			}
			kit.PanelHeaderIconButton(c, fmt.Sprintf("prev-open-%d", tab.Id), m.PreviewOpenDefault(), m.PreviewOpenDefault(), icons.ExternalLink, p, func() {
				if err := mygo.Shell.OpenPath(st.Path); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
			})
			kit.PanelHeaderIconButton(c, fmt.Sprintf("prev-reload-%d", tab.Id), m.PreviewReloadLabel(), m.PreviewReloadTooltip(), icons.RefreshCw, p, func() {
				a.loadFilePreview(st)
			})
		})

		// 主体渲染区
		switch st.Mode {
		case state.PreviewLoading:
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
				ui.Text(c, m.PreviewLoading()).FontSize(13).TextColor(p.InkFaint)
			})
		case state.PreviewError:
			kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
				Key:       fmt.Sprintf("prev-err-%d", tab.Id),
				Icon:      icons.TriangleAlert,
				IconSize:  24,
				IconColor: p.Danger,
				Title:     m.PreviewOpenFailedTitle(),
				Subtitle:  st.ErrText,
				Actions: func() {
					kit.PanelActionButton(c, fmt.Sprintf("prev-err-retry-%d", tab.Id), m.CommonRetry(), p, func() { a.loadFilePreview(st) })
				},
			})
		case state.PreviewCode:
			if st.Ed != nil {
				st.Ed.Theme = a.Bus.PlumeEditorTheme(p, p.Shell)
				st.Ed.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()}
				st.Ed.LineHeight = a.Prefs.CodeLineHeightValue()
				st.Ed.SoftWrap = st.Wrap
				editor.View(c.Key(fmt.Sprintf("prev-ed-%d-%d", tab.Id, st.LoadGen)), st.Ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.Handle)
			}
		case state.PreviewMarkdown:
			if st.ShowSource && st.Ed != nil {
				st.Ed.Theme = a.Bus.PlumeEditorTheme(p, p.Shell)
				st.Ed.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()}
				st.Ed.LineHeight = a.Prefs.CodeLineHeightValue()
				st.Ed.SoftWrap = st.Wrap
				editor.View(c.Key(fmt.Sprintf("prev-md-ed-%d-%d", tab.Id, st.LoadGen)), st.Ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.Handle)
			} else {
				// 复用标签页持久持有的 st.md，使用文档专用配置（不把对话文件签画进普通 Markdown 文件预览）。
				st.Md.Theme = a.Bus.ReplyMarkdownTheme(p)
				st.Md.WrapCode = true
				st.Md.ShareSelection = true
				st.Md.Reveal = nil
				a.Bus.ConfigureDocumentMarkdownOptions(c, &st.Md, p, filepath.Dir(st.Path))
				ui.Scroll(c.Key(fmt.Sprintf("prev-md-scroll-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().
					TrackScroll(&st.ScrollState).Children(func() {
					ui.Box(c).FillWidth().Padding(16, 20, 32, 20).Children(func() {
						markdown.View(c.Key(fmt.Sprintf("prev-md-view-%d-%d", tab.Id, st.LoadGen)), st.Text, &st.Md)
					})
				})
			}
		case state.PreviewImage:
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Padding(16).Gap(8).Children(func() {
				if st.Bitmap != nil {
					ui.Box(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
						ui.Image(c, st.Bitmap).MaxWidthPercent(100).MaxHeightPercent(100).Fit(ui.Contain)
					})
					if st.ImgW > 0 && st.ImgH > 0 {
						ui.Text(c, fmt.Sprintf("%d × %d", st.ImgW, st.ImgH)).FontSize(11.5).TextColor(p.InkFaint).FontFeatures("tnum")
					}
				}
			})
		case state.PreviewVideo:
			a.buildVideoPreviewPane(c, tab, st, p)
		case state.PreviewAudio:
			a.buildAudioPreviewPane(c, tab, st, p)
		case state.PreviewPDF:
			a.buildPDFPreviewPane(c, tab, st, p)
		default: // previewBinary
			kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
				Key:      fmt.Sprintf("prev-bin-%d", tab.Id),
				Icon:     icons.File,
				Title:    filepath.Base(st.Path),
				Subtitle: m.PreviewBinarySubtitle(kit.FormatByteSize(st.SizeBytes)),
				Actions: func() {
					ui.Row(c).Gap(8).Children(func() {
						kit.PanelActionButton(c, fmt.Sprintf("prev-bin-open-%d", tab.Id), m.PreviewOpenDefault(), p, func() {
							if err := mygo.Shell.OpenPath(st.Path); err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
						})
						kit.PanelActionButton(c, fmt.Sprintf("prev-bin-show-%d", tab.Id), m.SettingsRevealInFinder(), p, func() {
							mygo.Shell.ShowItemInFolder(st.Path)
						})
					})
				},
			})
		}
	})
}
