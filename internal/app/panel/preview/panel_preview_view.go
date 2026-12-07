// panel_preview_view.go 渲染文本/Markdown/图片/PDF 预览窗格及文件图标、体积格式化辅助。
package preview

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func previewRelToRootLex(root, cleanPath string) (string, bool) {
	cleanRoot := filepath.Clean(strings.TrimSpace(root))
	if cleanRoot == "" || cleanRoot == "." {
		return "", false
	}
	if rel, err := filepath.Rel(cleanRoot, cleanPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return rel, true
	}
	return "", false
}

func previewRelToRoot(root, cleanPath, canonPath string) (string, bool) {
	if rel, ok := previewRelToRootLex(root, cleanPath); ok {
		return rel, true
	}
	cleanRoot := filepath.Clean(strings.TrimSpace(root))
	if cleanRoot == "" || cleanRoot == "." || canonPath == "" {
		return "", false
	}
	if canonRoot := workspace.Canonical(cleanRoot); canonRoot != "" {
		if rel, err := filepath.Rel(canonRoot, canonPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return rel, true
		}
	}
	return "", false
}

func (a *view) previewRelPath(clean string) string {
	return previewRelPathInRoots(clean, a.currentWorkspaceRoots())
}

func previewRelPathInRoots(clean string, roots []string) string {
	canonClean := workspace.Canonical(clean)
	for _, root := range roots {
		if r, ok := previewRelToRoot(root, clean, canonClean); ok && r != "." {
			return filepath.ToSlash(r)
		}
	}
	return kit.ShortenHomePath(clean)
}

func (a *view) workspaceForTab(tab *state.PanelTab) (cwd string, extra []string, roots []string) {
	sid := a.CurrentID
	if tab != nil {
		for _, pw := range a.Panels.PanelWindows {
			if pw != nil && pw.Tab == tab {
				sid = pw.OwnerSessionID
				break
			}
		}
	}
	cwd = a.SessionCWD(sid)
	if proj := a.ProjectForSession(sid); proj != nil {
		extra = proj.ExtraFolders()
	}
	if cwd != "" {
		roots = append(roots, cwd)
	}
	roots = append(roots, extra...)
	return cwd, extra, roots
}

func (a *view) currentWorkspaceRoots() []string {
	_, _, roots := a.workspaceForTab(nil)
	return roots
}

const (
	previewRevealHold     = 1400 * time.Millisecond // 跳行高亮停留时长（对齐 Electron .cm-file-reveal 1400ms）
	previewRevealFade     = 360 * time.Millisecond  // 跳行高亮淡出时长
	previewRevealMaxAlpha = float32(0.18)           // 跳行强调底色透明度
)

// applyPreviewRevealHighlight 在只读编辑器上渲染跳行强调高亮（停留 1.4s 后平滑淡出，减弱动效时到期瞬清）。
func (a *view) applyPreviewRevealHighlight(c *ui.Context, st *state.PreviewPanelState, p theme.Palette) {
	if st == nil || st.Ed == nil {
		return
	}
	if st.RevealLine <= 0 || st.TextSlice == state.PreviewSliceTail {
		st.RevealLine = 0
		st.RevealAt = time.Time{}
		if len(st.Ed.LineBackgrounds) > 0 {
			st.Ed.LineBackgrounds = nil
		}
		return
	}
	lineIdx := st.RevealLine - 1
	if st.Ed.Buffer != nil && lineIdx >= st.Ed.Buffer.LineCount() {
		st.RevealLine = 0
		st.RevealAt = time.Time{}
		st.Ed.LineBackgrounds = nil
		return
	}
	now := c.Now()
	if st.RevealAt.IsZero() {
		st.RevealAt = now
	}
	elapsed := now.Sub(st.RevealAt)
	if elapsed < 0 {
		elapsed = 0
	}
	reduced := a.ReduceMotion(c)
	if (reduced && elapsed >= previewRevealHold) || (!reduced && elapsed >= previewRevealHold+previewRevealFade) {
		st.RevealLine = 0
		st.RevealAt = time.Time{}
		st.Ed.LineBackgrounds = nil
		return
	}
	alpha := previewRevealMaxAlpha
	if elapsed < previewRevealHold {
		c.After(previewRevealHold - elapsed)
	} else {
		progress := float32(elapsed-previewRevealHold) / float32(previewRevealFade)
		alpha = previewRevealMaxAlpha * max(float32(0), 1-progress)
		c.AnimationFrame()
	}
	st.Ed.LineBackgrounds = []editor.LineBackground{{
		First: lineIdx,
		Last:  lineIdx,
		Color: p.Accent.Alpha(alpha),
	}}
}

// refreshPreviewIfChanged 通过单次轻量 os.Stat 比对磁盘 mtime/size，零常驻 FD 实现外部改动热刷新。
func (a *view) refreshPreviewIfChanged(st *state.PreviewPanelState) {
	a.refreshPreviewIfChangedAt(st, 0)
}

func (a *view) refreshPreviewIfChangedAt(st *state.PreviewPanelState, targetLine int) {
	if st == nil || st.Path == "" || !a.RT.HasDispatch() || st.Loading {
		return
	}
	prevMode := st.Mode
	switch prevMode {
	case state.PreviewCode, state.PreviewMarkdown, state.PreviewImage, state.PreviewBinary, state.PreviewError:
	default:
		// 加载中、音视频播放与多页 PDF WebView 不自动打断当前状态。
		return
	}
	gen := st.LoadGen
	filePath := st.Path
	prevMod := st.ModTime
	prevSize := st.SizeBytes
	update := a.RT.Dispatch
	go func() {
		info, err := os.Stat(filePath)
		if err != nil || !info.Mode().IsRegular() {
			return
		}
		changed := prevMode == state.PreviewError ||
			(!prevMod.IsZero() && !info.ModTime().Equal(prevMod)) ||
			info.Size() != prevSize
		if !changed {
			return
		}
		update(func() {
			if st.LoadGen != gen || st.Path != filePath || st.Loading || st.Mode == state.PreviewLoading {
				return
			}
			if targetLine > 0 {
				st.TargetLine = targetLine
				st.RevealLine = targetLine
				st.RevealAt = time.Time{}
				st.PendingScrollY = 0
			} else {
				capturePreviewScroll(st)
			}
			a.loadFilePreviewWithOptions(st, previewLoadOpts{
				keepTextSlice: true,
				keepContent:   st.Mode != state.PreviewError,
			})
		})
	}()
}

// buildPreviewPane 渲染右侧「文件预览」标签页。
func (a *view) buildPreviewPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	m := locales.In(c.Locale())
	st := tab.Preview
	if st == nil {
		return
	}
	ui.Column(c.Key(fmt.Sprintf("preview-pane-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		a.buildPreviewHeader(c, tab, st, p)

		// 主体渲染区
		if st.Mode != state.PreviewLoading && st.Mode != state.PreviewError && a.tryBuildPluginDocumentViewer(c, tab, st, p) {
			return
		}
		if st.PluginDocViewerMounted {
			a.cleanupPluginDocumentViewer(tab, st)
		}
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
			if st.TextTruncated {
				a.buildLargeTextBanner(c, tab, st, p)
			}
			if st.Ed != nil {
				st.Ed.Theme = a.host.PlumeEditorTheme(p, p.Shell)
				st.Ed.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()}
				st.Ed.LineHeight = a.Prefs.CodeLineHeightValue()
				st.Ed.SoftWrap = st.Wrap
				a.applyPreviewRevealHighlight(c, st, p)
				editor.View(c.Key(fmt.Sprintf("prev-ed-%d-%d", tab.Id, st.ContentGen)), st.Ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.Handle)
			}
		case state.PreviewMarkdown:
			if st.ShowSource && st.Ed != nil {
				st.Ed.Theme = a.host.PlumeEditorTheme(p, p.Shell)
				st.Ed.Font = ui.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()}
				st.Ed.LineHeight = a.Prefs.CodeLineHeightValue()
				st.Ed.SoftWrap = st.Wrap
				a.applyPreviewRevealHighlight(c, st, p)
				editor.View(c.Key(fmt.Sprintf("prev-md-ed-%d-%d", tab.Id, st.ContentGen)), st.Ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.Handle)
			} else {
				// 复用标签页持久持有的 st.md，使用文档专用配置（不把对话文件签画进普通 Markdown 文件预览）。
				st.Md.Theme = a.host.ReplyMarkdownTheme(p)
				st.Md.WrapCode = true
				st.Md.ShareSelection = true
				st.Md.Reveal = nil
				if a.host.ConfigureDocumentMarkdownOptions != nil {
					a.host.ConfigureDocumentMarkdownOptions(c, &st.Md, p, filepath.Dir(st.Path), st.Text)
				}
				layout.NativeScroll(c, p, fmt.Sprintf("prev-md-scroll-%d", tab.Id), &st.ScrollState, layout.NativeScrollOptions{
					Reduced:     a.ReduceMotion(c),
					TopInset:    6,
					BottomInset: 6,
				}, func() {
					ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
						ui.Box(c.Key(fmt.Sprintf("prev-md-wrap-%d", tab.Id))).Grow(1).MinWidth(0).MaxWidth(896).
							Padding(16, 20, 32, 20).Children(func() {
							markdown.View(c.Key(fmt.Sprintf("prev-md-view-%d-%d", tab.Id, st.ContentGen)), st.Text, &st.Md)
						})
					})
				})
			}
		case state.PreviewImage:
			a.buildImagePreviewPane(c, tab, st, p)
		case state.PreviewVideo:
			a.buildVideoPreviewPane(c, tab, st, p)
		case state.PreviewAudio:
			a.buildAudioPreviewPane(c, tab, st, p)
		case state.PreviewPDF:
			a.buildPDFPreviewPane(c, tab, st, p)
		case state.PreviewDocument:
			a.buildDocumentPreviewPane(c, tab, st, p)
		default: // previewBinary
			fallbackIcon, fallbackSubtitle := previewFallbackPresentation(m, st)
			kit.PanelPlaceholder(c, p, kit.PlaceholderSpec{
				Key:      fmt.Sprintf("prev-bin-%d", tab.Id),
				Icon:     fallbackIcon,
				Title:    filepath.Base(st.Path),
				Subtitle: fallbackSubtitle,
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

func (a *view) buildLargeTextBanner(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(c.Locale())
	totalStr := kit.FormatByteSize(st.SizeBytes)
	shownStr := kit.FormatByteSize(st.TextShownBytes)
	note := m.PreviewLargeTextHeadNote(totalStr, shownStr)
	toggleLabel := m.PreviewLargeTextShowTail()
	nextSlice := state.PreviewSliceTail
	if st.TextSlice == state.PreviewSliceTail {
		note = m.PreviewLargeTextTailNote(totalStr, shownStr)
		toggleLabel = m.PreviewLargeTextShowHead()
		nextSlice = state.PreviewSliceHead
	}
	ui.Row(c.Key(fmt.Sprintf("prev-large-banner-%d", tab.Id))).Shrink(0).FillWidth().Padding(6, 10).Gap(8).
		AlignItems(ui.Center).Background(p.Card).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Text(c, note).FontSize(11.5).TextColor(p.InkMuted).FontFeatures("tnum").SingleLine().Grow(1).MinWidth(0)
		kit.ActionButton(c, p, kit.ActionButtonSpec{
			Key:   fmt.Sprintf("prev-large-slice-%d", tab.Id),
			Label: toggleLabel,
			Tone:  kit.ActionToneCard,
			Size:  kit.ActionSizeXS,
			OnClick: func() {
				st.TextSlice = nextSlice
				st.TextForceFull = false
				st.RevealLine = 0
				st.RevealAt = time.Time{}
				st.PendingScrollY = 0
				st.ScrollState.Y = 0
				a.loadFilePreviewWithOptions(st, previewLoadOpts{keepTextSlice: true})
			},
		})
		if st.SizeBytes <= state.MaxPreviewForceFullTextBytes {
			kit.ActionButton(c, p, kit.ActionButtonSpec{
				Key:   fmt.Sprintf("prev-large-full-%d", tab.Id),
				Label: m.PreviewLargeTextLoadFull(),
				Tone:  kit.ActionToneCard,
				Size:  kit.ActionSizeXS,
				OnClick: func() {
					st.TextSlice = state.PreviewSliceFull
					st.TextForceFull = true
					st.PendingScrollY = 0
					st.ScrollState.Y = 0
					a.loadFilePreviewWithOptions(st, previewLoadOpts{keepTextSlice: true})
				},
			})
		}
	})
}

func previewFallbackPresentation(m locales.Messages, st *state.PreviewPanelState) (*ui.SVG, string) {
	sizeStr := kit.FormatByteSize(st.SizeBytes)
	switch st.FallbackReason {
	case state.PreviewFallbackImageTooLarge:
		meta := sizeStr
		if st.ImgW > 0 && st.ImgH > 0 {
			meta = fmt.Sprintf("%d × %d · %s", st.ImgW, st.ImgH, sizeStr)
		}
		return icons.Image, m.PreviewImageTooLargeSubtitle(meta)
	case state.PreviewFallbackImageDecodeFailed:
		return icons.Image, m.PreviewImageDecodeFailedSubtitle(sizeStr)
	default:
		return icons.File, m.PreviewBinarySubtitle(sizeStr)
	}
}
