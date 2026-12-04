// panel_preview.go 负责打开文件预览、定位代码行号、异步内容加载与 PDF 首页光栅化。
package preview

import (
	"context"
	"os"
	"path/filepath"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

const (
	maxPreviewPDFBytes = 32 * 1024 * 1024 // PDF 首屏光栅化上限 32 MiB
)

func (a *view) previewRelPath(clean string) string {
	if cwd := a.CurrentSessionCWD(); cwd != "" {
		if r, err := filepath.Rel(cwd, clean); err == nil && !strings.HasPrefix(r, "..") {
			return filepath.ToSlash(r)
		}
	}
	return kit.ShortenHomePath(clean)
}

func (a *view) currentWorkspaceRoots() []string {
	var roots []string
	if cwd := a.CurrentSessionCWD(); cwd != "" {
		roots = append(roots, cwd)
	}
	if proj := a.CurrentProject(); proj != nil {
		roots = append(roots, proj.ExtraFolders()...)
	}
	return roots
}

// openFilePreview 打开或复用指定路径的「文件预览」标签页。
func (a *view) openFilePreview(c *ui.Context, filePath string) {
	a.openFilePreviewAtLine(c, filePath, 0)
}

// openFilePreviewAtLine 打开或复用文件预览标签页，并在 line > 0 时选中并滚动到目标行。
func (a *view) openFilePreviewAtLine(c *ui.Context, filePath string, line int) {
	if strings.TrimSpace(filePath) == "" {
		return
	}
	clean := filepath.Clean(filePath)
	a.ClosePanelAddMenu()
	a.PanelOpen = true
	for _, tab := range a.PanelTabs {
		if tab.Kind == state.PanelPreview && tab.Preview != nil && filepath.Clean(tab.Preview.Path) == clean {
			a.DropActiveStartTab()
			a.ActivePanelTabID = tab.Id
			tab.Preview.TargetLine = line
			if line > 0 && tab.Preview.Mode == state.PreviewMarkdown {
				tab.Preview.ShowSource = true
			}
			if tab.Preview.Ed != nil && line > 0 && tab.Preview.TextSlice != state.PreviewSliceTail {
				jumpEditorToLine(tab.Preview.Ed, tab.Preview.Text, line)
				tab.Preview.TargetLine = 0
			} else {
				a.loadFilePreview(tab.Preview)
			}
			a.Bus.SyncCurrentSessionPanelPersistence()
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	rel := a.previewRelPath(clean)
	a.NextPanelTabID++
	st := &state.PreviewPanelState{
		Path:       clean,
		RelPath:    rel,
		Mode:       state.PreviewLoading,
		Wrap:       true,
		TargetLine: line,
		ShowSource: line > 0,
	}
	tab := &state.PanelTab{
		Id:      a.NextPanelTabID,
		Kind:    state.PanelPreview,
		Preview: st,
	}
	a.InsertPanelTab(tab)
	a.loadFilePreview(st)
	a.Bus.SyncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

func jumpEditorToLine(ed *editor.State, text string, line int) {
	if ed == nil || line <= 0 {
		return
	}
	cur := 1
	start := 0
	for i := 0; i < len(text) && cur < line; i++ {
		if text[i] == '\n' {
			cur++
			start = i + 1
		}
	}
	if cur < line {
		return
	}
	end := start
	for end < len(text) && text[end] != '\n' {
		end++
	}
	ed.Select(start, end)
}

// focusPreviewPanel 聚焦最近打开的文件预览标签（⌥⌘P）。
func (a *view) focusPreviewPanel(c *ui.Context) {
	a.ClosePanelAddMenu()
	for i := len(a.PanelTabs) - 1; i >= 0; i-- {
		if a.PanelTabs[i].Kind == state.PanelPreview {
			target := a.PanelTabs[i]
			a.DropActiveStartTab()
			a.PanelOpen = true
			a.ActivePanelTabID = target.Id
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	a.Bus.OpenFilesPanel(c)
}

func (a *view) loadFilePreview(st *state.PreviewPanelState) {
	a.loadFilePreviewWithOptions(st, false)
}

func (a *view) loadFilePreviewWithOptions(st *state.PreviewPanelState, keepTextSlice bool) {
	if st == nil || st.Path == "" {
		return
	}
	st.StopLoad()
	st.CleanupMedia()
	ctx, cancel := context.WithCancel(context.Background())
	st.LoadCtx, st.LoadCancel = ctx, cancel
	st.LoadGen++
	gen := st.LoadGen
	if !keepTextSlice {
		st.TextSlice = state.PreviewSliceFull
		st.TextForceFull = false
	}
	reqSlice := st.TextSlice
	reqForceFull := st.TextForceFull
	st.Mode, st.ErrText, st.PdfWebViewFailed = state.PreviewLoading, "", false
	st.Ed = nil
	st.Bitmap, st.ImgW, st.ImgH, st.ImgScaled = nil, 0, 0, false
	st.FallbackReason = state.PreviewFallbackBinary
	st.TextTruncated, st.TextShownBytes = false, 0
	st.Md.ClearImages()
	filePath := st.Path
	wsRoots := a.currentWorkspaceRoots()
	if err := workspace.IsSafeLocalPreviewPath(filePath, wsRoots); err != nil {
		st.Mode = state.PreviewError
		st.ErrText = err.Error()
		return
	}
	update := func(fn func()) {
		if a.Update == nil {
			return
		}
		a.Update(func() {
			fn()
			a.Bus.NotifyPopoutWindows()
		})
	}

	go func() {
		info, err := os.Stat(filePath)
		if err != nil {
			update(func() {
				if st.LoadGen != gen {
					return
				}
				st.Mode = state.PreviewError
				st.ErrText = err.Error()
			})
			return
		}
		if info.IsDir() {
			update(func() {
				if st.LoadGen != gen {
					return
				}
				st.Mode = state.PreviewError
				st.ErrText = locales.FilesIsDirectoryError()
			})
			return
		}
		if !info.Mode().IsRegular() {
			update(func() {
				if st.LoadGen != gen {
					return
				}
				st.Mode = state.PreviewError
				st.ErrText = locales.PreviewUnsafePathError()
			})
			return
		}
		size := info.Size()
		ext := strings.ToLower(filepath.Ext(filePath))

		// 视频预览（mygo/ui/video 硬件解码；失败则回落系统打开提示卡）
		if kit.IsPreviewVideoExt(ext) {
			vp, vpErr := openVideoPreview(filePath)
			if ctx.Err() != nil {
				if vp != nil {
					vp.Close()
				}
				return
			}
			update(func() {
				if st.LoadGen != gen {
					if vp != nil {
						vp.Close()
					}
					return
				}
				st.SizeBytes = size
				if vpErr == nil && vp != nil {
					st.VideoPlayer = vp
				}
				st.Mode = state.PreviewVideo
			})
			return
		}

		// 纯音频预览（mygo/audio 流式解码 + 原生播控条，避免 ui/video 纯音永不 Ready）
		if kit.IsPreviewAudioExt(ext) {
			ap, af, apErr := openAudioPreview(filePath)
			if ctx.Err() != nil {
				if ap != nil {
					ap.Close()
				}
				if af != nil {
					_ = af.Close() // 已取消加载时就地释放文件句柄
				}
				return
			}
			update(func() {
				if st.LoadGen != gen {
					if ap != nil {
						ap.Close()
					}
					if af != nil {
						_ = af.Close() // 过期加载结果丢弃前释放文件句柄
					}
					return
				}
				st.SizeBytes = size
				if apErr == nil && ap != nil {
					st.AudioPlayer = ap
					st.AudioFile = af
				}
				st.Mode = state.PreviewAudio
			})
			return
		}

		// 图片预览：统一降采样控制驻留内存，macOS 超大图走 sips 避免 Go 堆峰值。
		if kit.IsPreviewImageExt(ext) {
			res := loadImagePreview(ctx, filePath, size)
			if res.Canceled || ctx.Err() != nil {
				return
			}
			update(func() {
				if st.LoadGen != gen {
					return
				}
				st.SizeBytes = size
				st.ImgW, st.ImgH = res.ImgW, res.ImgH
				st.ImgScaled = res.ImgScaled
				if res.Bitmap == nil {
					st.FallbackReason = res.FallbackReason
					st.Mode = state.PreviewBinary
					return
				}
				st.Bitmap = res.Bitmap
				st.FallbackReason = state.PreviewFallbackBinary
				st.Mode = state.PreviewImage
			})
			return
		}

		// PDF 预览：优先走原生 WebView 多页展示，仅在 WebView 不可用时再按需懒降级为 macOS sips 首页位图。
		if ext == ".pdf" {
			update(func() {
				if st.LoadGen != gen {
					return
				}
				st.SizeBytes = size
				st.PdfFallbackTried = false
				st.Mode = state.PreviewPDF
			})
			return
		}

		// 文本/代码/Markdown：≤ 4 MiB 全量加载；大文件走 512 KiB 流式首尾窗口（≤ 16 MiB 允许显式全量加载）。
		res, readErr := readTextPreview(filePath, reqSlice, reqForceFull)
		if ctx.Err() != nil {
			return
		}
		if readErr != nil {
			update(func() {
				if st.LoadGen != gen {
					return
				}
				st.SizeBytes = size
				st.Mode = state.PreviewError
				st.ErrText = readErr.Error()
			})
			return
		}
		if res.Binary {
			update(func() {
				if st.LoadGen != gen {
					return
				}
				st.SizeBytes = res.ActualSize
				st.FallbackReason = state.PreviewFallbackBinary
				st.Mode = state.PreviewBinary
			})
			return
		}

		buf := buildPreviewEditorBuffer(filePath, res.Text)
		// 超过 4 MiB 的 Markdown 即便点击了「加载完整文件」，仍保持源码模式，避免 UI 线程全量富文本排版卡死。
		isMD := !res.Truncated && res.ActualSize <= state.MaxPreviewFileBytes && (ext == ".md" || ext == ".markdown" || ext == ".mdx")

		update(func() {
			if st.LoadGen != gen {
				return
			}
			st.SizeBytes = res.ActualSize
			st.Text = res.Text
			st.TextTruncated = res.Truncated
			st.TextSlice = res.Slice
			st.TextShownBytes = res.ShownBytes
			if res.Truncated {
				st.TextForceFull = false
			}
			st.Ed = &editor.State{
				Buffer:          buf,
				ReadOnly:        true,
				SoftWrap:        st.Wrap,
				NoScrollPastEnd: true,
			}
			if st.TargetLine > 0 {
				jumpEditorToLine(st.Ed, res.Text, st.TargetLine)
				st.TargetLine = 0
				st.PendingScrollY = 0
			} else if st.PendingScrollY > 0 {
				st.Ed.SetScrollY(float64(st.PendingScrollY))
				st.ScrollState.Y = st.PendingScrollY
				st.PendingScrollY = 0
			}
			if isMD {
				st.Mode = state.PreviewMarkdown
			} else {
				st.Mode = state.PreviewCode
			}
		})
	}()
}
