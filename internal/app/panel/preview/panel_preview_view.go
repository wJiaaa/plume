// panel_preview_view.go 渲染文本/Markdown/图片/PDF 预览窗格及文件图标、体积格式化辅助。
package preview

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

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
	previewRevealStep     = 16 * time.Millisecond   // 跳行淡出定时器步进周期
	previewRevealMaxAlpha = float32(0.18)           // 跳行强调底色透明度
)

// applyPreviewRevealHighlight 在只读编辑器上渲染跳行强调高亮（停留 1.4s 后平滑淡出，减弱动效时到期瞬清）。
func (a *view) applyPreviewRevealHighlight(st *state.PreviewPanelState, p theme.Palette) {
	if st == nil || st.Ed == nil {
		return
	}
	ed := st.Ed
	if st.RevealLine <= 0 || st.TextSlice == state.PreviewSliceTail {
		st.RevealLine = 0
		st.RevealAt = time.Time{}
		ed.LineBackgrounds = nil
		return
	}
	lineIdx := st.RevealLine - 1
	if ed.Buffer != nil && lineIdx >= ed.Buffer.LineCount() {
		st.RevealLine = 0
		st.RevealAt = time.Time{}
		ed.LineBackgrounds = nil
		return
	}
	cur := ui.Current()
	now := cur.Now()
	if st.RevealAt.IsZero() {
		st.RevealAt = now
	}
	reduced := a.ReduceMotion()
	computeAlpha := func(t time.Time) (alpha float32, wait time.Duration, done bool) {
		elapsed := max(time.Duration(0), t.Sub(st.RevealAt))
		if (reduced && elapsed >= previewRevealHold) || (!reduced && elapsed >= previewRevealHold+previewRevealFade) {
			return 0, 0, true
		}
		if elapsed < previewRevealHold {
			return previewRevealMaxAlpha, previewRevealHold - elapsed, false
		}
		progress := float32(elapsed-previewRevealHold) / float32(previewRevealFade)
		return previewRevealMaxAlpha * max(float32(0), 1-progress), previewRevealStep, false
	}

	alpha, wait, done := computeAlpha(now)
	if done {
		st.RevealLine = 0
		st.RevealAt = time.Time{}
		ed.LineBackgrounds = nil
		return
	}
	ed.LineBackgrounds = []editor.LineBackground{{First: lineIdx, Last: lineIdx, Color: p.Accent.Alpha(alpha)}}

	// 通过定时器异步推进淡出并 Refresh，不在渲染体内同步写入编辑器内部信号。
	var cancel func()
	alive := true
	ui.OnCleanup(func() {
		alive = false
		if cancel != nil {
			cancel()
		}
	})
	var step func(time.Duration)
	step = func(d time.Duration) {
		cancel = cur.After(d, func() {
			if !alive || st.Ed != ed {
				return
			}
			a2, nextWait, finished := computeAlpha(cur.Now())
			if finished {
				st.RevealLine = 0
				st.RevealAt = time.Time{}
				ed.LineBackgrounds = nil
				ed.Refresh()
				return
			}
			ed.LineBackgrounds = []editor.LineBackground{{First: lineIdx, Last: lineIdx, Color: p.Accent.Alpha(a2)}}
			ed.Refresh()
			step(nextWait)
		})
	}
	step(wait)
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

type previewBodyKey struct {
	mode          state.PreviewMode
	contentGen    int
	showSource    bool
	wrap          bool
	textTruncated bool
	textSlice     state.PreviewTextSlice
	hasEd         bool
	revealLine    int
	pdfFailed     bool
	docFailed     bool
	pluginViewer  bool
	textLen       int
}

const (
	previewLargeWrapMinLines = 300
	previewLargeWrapMinBytes = 16 * 1024
)

func isLargeSoftWrapPreview(st *state.PreviewPanelState) bool {
	if st == nil || !st.Wrap || st.Ed == nil || st.Ed.Buffer == nil {
		return false
	}
	return st.Ed.Buffer.LineCount() >= previewLargeWrapMinLines || len(st.Text) >= previewLargeWrapMinBytes
}

// buildPreviewPane 渲染右侧「文件预览」标签页：头部与正文隔离，正文仅在内容或视图模式变化时重建。
func (a *view) buildPreviewPane(tab *state.PanelTab, p theme.Palette) {
	st := tab.Preview
	if st == nil {
		return
	}
	ui.Column().Key(fmt.Sprintf("preview-pane-%d", tab.Id)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
	).Children(func() {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainPanel)
			a.buildPreviewHeader(tab, st, p)
		})
		ui.DynamicOn(func() previewBodyKey {
			_ = a.Signals.Watch(kit.DomainPanel)
			_ = a.Signals.Watch(kit.DomainPlugins)
			return previewBodyKey{
				mode: st.Mode, contentGen: st.ContentGen, showSource: st.ShowSource, wrap: st.Wrap,
				textTruncated: st.TextTruncated, textSlice: st.TextSlice, hasEd: st.Ed != nil,
				revealLine: st.RevealLine, pdfFailed: st.PdfWebViewFailed, docFailed: st.DocWebViewFailed,
				pluginViewer: st.Mode != state.PreviewLoading && st.Mode != state.PreviewError && a.hasPluginDocumentViewer(st),
				textLen:      len(st.Text),
			}
		}, func(_ previewBodyKey) {
			m := locales.In(ui.Current().Locale())
			if st.Mode != state.PreviewLoading && st.Mode != state.PreviewError && a.tryBuildPluginDocumentViewer(tab, st, p) {
				return
			}
			if st.PluginDocViewerMounted {
				a.cleanupPluginDocumentViewer(tab, st)
			}
			switch st.Mode {
			case state.PreviewLoading:
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(m.PreviewLoading()).Style(s.FontSize(13), s.TextColor(p.InkFaint))
				})
			case state.PreviewError:
				kit.PanelPlaceholder(p, kit.PlaceholderSpec{
					Key: fmt.Sprintf("prev-err-%d", tab.Id), Icon: icons.TriangleAlert, IconSize: 24, IconColor: p.Danger,
					Title: m.PreviewOpenFailedTitle(), Subtitle: st.ErrText,
					Actions: func() {
						kit.PanelActionButton(fmt.Sprintf("prev-err-retry-%d", tab.Id), m.CommonRetry(), p, func() { a.loadFilePreview(st) })
					},
				})
			case state.PreviewCode:
				if st.TextTruncated {
					a.buildLargeTextBanner(tab, st, p)
				}
				if st.Ed != nil {
					a.renderPreviewEditor(tab, st, fmt.Sprintf("prev-ed-%d-%d", tab.Id, st.ContentGen), p)
				}
			case state.PreviewMarkdown:
				if st.ShowSource && st.Ed != nil {
					a.renderPreviewEditor(tab, st, fmt.Sprintf("prev-md-ed-%d-%d", tab.Id, st.ContentGen), p)
				} else {
					a.renderPreviewMarkdown(tab, st, p)
				}
			case state.PreviewImage:
				a.buildImagePreviewPane(tab, st, p)
			case state.PreviewVideo:
				a.buildVideoPreviewPane(tab, st, p)
			case state.PreviewAudio:
				a.buildAudioPreviewPane(tab, st, p)
			case state.PreviewPDF:
				a.buildPDFPreviewPane(tab, st, p)
			case state.PreviewDocument:
				a.buildDocumentPreviewPane(tab, st, p)
			default: // previewBinary
				fallbackIcon, fallbackSubtitle := previewFallbackPresentation(m, st)
				kit.PanelPlaceholder(p, kit.PlaceholderSpec{
					Key: fmt.Sprintf("prev-bin-%d", tab.Id), Icon: fallbackIcon, Title: filepath.Base(st.Path), Subtitle: fallbackSubtitle,
					Actions: func() {
						ui.Row().Style(s.Gap(8)).Children(func() {
							kit.PanelActionButton(fmt.Sprintf("prev-bin-open-%d", tab.Id), m.PreviewOpenDefault(), p, func() {
								if err := mygo.Shell.OpenPath(st.Path); err != nil {
									a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
								}
							})
							kit.PanelActionButton(fmt.Sprintf("prev-bin-show-%d", tab.Id), m.SettingsRevealInFinder(), p, func() {
								mygo.Shell.ShowItemInFolder(st.Path)
							})
						})
					},
				})
			}
		})
	})
}

func (a *view) renderPreviewEditor(tab *state.PanelTab, st *state.PreviewPanelState, key string, p theme.Palette) {
	if a.host.PlumeEditorTheme != nil {
		st.Ed.Theme = a.host.PlumeEditorTheme(p, p.Shell)
	}
	st.Ed.Font = editor.Font{Family: a.ResolvedCodeFont(), Size: a.Prefs.CodeFontSizeValue()}
	st.Ed.LineHeight = a.Prefs.CodeLineHeightValue()
	st.Ed.SoftWrap = st.Wrap
	a.applyPreviewRevealHighlight(st, p)
	if !isLargeSoftWrapPreview(st) {
		editor.View(kit.PrepareEditorMount(st.Ed)).Key(key).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Ref(&tab.Handle)
		return
	}
	// 大软换行代码/文本文件在分屏拖拽期间冻结排版宽度并由外层实时裁切，避免每像素触发全缓冲重折行卡顿，松手后一次性重排。
	clip := ui.Row().Key(key+"-clip").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip))
	clipSize := clip.Size()
	var lastStableW float32
	ui.Effect(func() {
		w := clipSize.Get().Width
		if w > 0 && !a.Panels.PanelResizer.IsDragging() && !a.SidebarResizer.IsDragging() {
			lastStableW = w
		}
	})
	clip.Children(func() {
		editor.View(kit.PrepareEditorMount(st.Ed)).Key(key).Style(
			s.Height(s.Fill),
			s.Dynamic(func() s.Attr {
				if a.Panels.PanelResizer.IsDragging() || a.SidebarResizer.IsDragging() {
					w := lastStableW
					if w <= 0 {
						w = a.Panels.PanelLastBodyW
					}
					if w > 0 {
						return s.Of(s.Width(w), s.NoShrink(true))
					}
				}
				return s.Of(s.Grow(1), s.MinWidth(0))
			}),
		).Ref(&tab.Handle)
	})
}

func (a *view) buildLargeTextBanner(tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	totalStr, shownStr := kit.FormatByteSize(st.SizeBytes), kit.FormatByteSize(st.TextShownBytes)
	note, toggleLabel, nextSlice := m.PreviewLargeTextHeadNote(totalStr, shownStr), m.PreviewLargeTextShowTail(), state.PreviewSliceTail
	if st.TextSlice == state.PreviewSliceTail {
		note, toggleLabel, nextSlice = m.PreviewLargeTextTailNote(totalStr, shownStr), m.PreviewLargeTextShowHead(), state.PreviewSliceHead
	}
	ui.Row().Key(fmt.Sprintf("prev-large-banner-%d", tab.Id)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 10), s.Gap(8),
		s.Align(s.Center), s.Background(p.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
	).Children(func() {
		ui.Text(note).Style(s.FontSize(11.5), s.TextColor(p.InkMuted), s.FontFeatures("tnum"), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		kit.ActionButton(p, kit.ActionButtonSpec{
			Key: fmt.Sprintf("prev-large-slice-%d", tab.Id), Label: toggleLabel, Tone: kit.ActionToneCard, Size: kit.ActionSizeXS,
			OnClick: func() {
				st.TextSlice, st.TextForceFull = nextSlice, false
				st.RevealLine, st.RevealAt, st.PendingScrollY = 0, time.Time{}, 0
				kit.EnsureScroll(&st.ScrollState).ScrollTo(0, 0)
				a.loadFilePreviewWithOptions(st, previewLoadOpts{keepTextSlice: true})
			},
		})
		if st.SizeBytes <= state.MaxPreviewForceFullTextBytes {
			kit.ActionButton(p, kit.ActionButtonSpec{
				Key: fmt.Sprintf("prev-large-full-%d", tab.Id), Label: m.PreviewLargeTextLoadFull(), Tone: kit.ActionToneCard, Size: kit.ActionSizeXS,
				OnClick: func() {
					st.TextSlice, st.TextForceFull, st.PendingScrollY = state.PreviewSliceFull, true, 0
					kit.EnsureScroll(&st.ScrollState).ScrollTo(0, 0)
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
