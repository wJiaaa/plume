// panel_preview.go 负责打开文件预览、定位代码行号、异步内容加载与 PDF 首页光栅化。
package main

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/locales"
)

const (
	maxPreviewPDFBytes   = 32 * 1024 * 1024 // PDF 首屏光栅化上限 32 MiB
	maxPreviewImagePixel = 64 * 1000 * 1000 // 图片解码像素上限 64M（防高压缩比解压炸弹 OOM）
)

func (a *app) previewRelPath(clean string) string {
	if cwd := a.currentSessionCWD(); cwd != "" {
		if r, err := filepath.Rel(cwd, clean); err == nil && !strings.HasPrefix(r, "..") {
			return filepath.ToSlash(r)
		}
	}
	return shortenHomePath(clean)
}

func (a *app) currentWorkspaceRoots() []string {
	var roots []string
	if cwd := a.currentSessionCWD(); cwd != "" {
		roots = append(roots, cwd)
	}
	if proj := a.currentProject(); proj != nil {
		roots = append(roots, proj.ExtraFolders()...)
	}
	return roots
}

// openFilePreview 打开或复用指定路径的「文件预览」标签页。
func (a *app) openFilePreview(c *ui.Context, filePath string) {
	a.openFilePreviewAtLine(c, filePath, 0)
}

// openFilePreviewAtLine 打开或复用文件预览标签页，并在 line > 0 时选中并滚动到目标行。
func (a *app) openFilePreviewAtLine(c *ui.Context, filePath string, line int) {
	if strings.TrimSpace(filePath) == "" {
		return
	}
	clean := filepath.Clean(filePath)
	a.closePanelAddMenu()
	a.panelOpen = true
	for _, tab := range a.panelTabs {
		if tab.kind == panelPreview && tab.preview != nil && filepath.Clean(tab.preview.path) == clean {
			a.dropActiveStartTab()
			a.activePanelTabID = tab.id
			tab.preview.targetLine = line
			if line > 0 && tab.preview.mode == previewMarkdown {
				tab.preview.showSource = true
			}
			if tab.preview.ed != nil && line > 0 {
				jumpEditorToLine(tab.preview.ed, tab.preview.text, line)
				tab.preview.targetLine = 0
			} else {
				a.loadFilePreview(tab.preview)
			}
			a.syncCurrentSessionPanelPersistence()
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	rel := a.previewRelPath(clean)
	a.nextPanelTabID++
	st := &previewPanelState{
		path:       clean,
		relPath:    rel,
		mode:       previewLoading,
		wrap:       true,
		targetLine: line,
		showSource: line > 0,
	}
	tab := &panelTab{
		id:      a.nextPanelTabID,
		kind:    panelPreview,
		preview: st,
	}
	a.insertPanelTab(tab)
	a.loadFilePreview(st)
	a.syncCurrentSessionPanelPersistence()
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
	end := start
	for end < len(text) && text[end] != '\n' {
		end++
	}
	ed.Select(start, end)
}

// focusPreviewPanel 聚焦最近打开的文件预览标签（⌥⌘P）。
func (a *app) focusPreviewPanel(c *ui.Context) {
	a.closePanelAddMenu()
	for i := len(a.panelTabs) - 1; i >= 0; i-- {
		if a.panelTabs[i].kind == panelPreview {
			target := a.panelTabs[i]
			a.dropActiveStartTab()
			a.panelOpen = true
			a.activePanelTabID = target.id
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	a.openFilesPanel(c)
}

func (a *app) loadFilePreview(st *previewPanelState) {
	if st == nil || st.path == "" {
		return
	}
	st.stopLoad()
	st.cleanupMedia()
	ctx, cancel := context.WithCancel(context.Background())
	st.loadCancel = cancel
	st.loadGen++
	gen := st.loadGen
	st.mode = previewLoading
	st.errText = ""
	st.pdfWebViewFailed = false
	st.md.ClearImages()
	filePath := st.path
	wsRoots := a.currentWorkspaceRoots()
	if err := isSafeLocalPreviewPath(filePath, wsRoots); err != nil {
		st.mode = previewError
		st.errText = err.Error()
		return
	}
	update := func(fn func()) {
		if a.update == nil {
			return
		}
		a.update(func() {
			fn()
			a.notifyPopoutWindows()
		})
	}

	go func() {
		info, err := os.Stat(filePath)
		if err != nil {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.mode = previewError
				st.errText = err.Error()
			})
			return
		}
		if info.IsDir() {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.mode = previewError
				st.errText = locales.FilesIsDirectoryError()
			})
			return
		}
		if !info.Mode().IsRegular() {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.mode = previewError
				st.errText = locales.PreviewUnsafePathError()
			})
			return
		}
		size := info.Size()
		ext := strings.ToLower(filepath.Ext(filePath))

		// 视频预览（mygo/ui/video 硬件解码；失败则回落系统打开提示卡）
		if isPreviewVideoExt(ext) {
			vp, vpErr := openVideoPreview(filePath)
			if ctx.Err() != nil {
				if vp != nil {
					vp.Close()
				}
				return
			}
			update(func() {
				if st.loadGen != gen {
					if vp != nil {
						vp.Close()
					}
					return
				}
				st.sizeBytes = size
				if vpErr == nil && vp != nil {
					st.videoPlayer = vp
				}
				st.mode = previewVideo
			})
			return
		}

		// 纯音频预览（mygo/audio 流式解码 + 原生播控条，避免 ui/video 纯音永不 Ready）
		if isPreviewAudioExt(ext) {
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
				if st.loadGen != gen {
					if ap != nil {
						ap.Close()
					}
					if af != nil {
						_ = af.Close() // 过期加载结果丢弃前释放文件句柄
					}
					return
				}
				st.sizeBytes = size
				if apErr == nil && ap != nil {
					st.audioPlayer = ap
					st.audioFile = af
				}
				st.mode = previewAudio
			})
			return
		}

		// 图片预览
		if isPreviewImageExt(ext) {
			if size > 16*1024*1024 {
				update(func() {
					if st.loadGen != gen {
						return
					}
					st.sizeBytes = size
					st.mode = previewBinary
				})
				return
			}
			raw, readErr := os.ReadFile(filePath)
			var bmp *ui.Bitmap
			if readErr == nil && isImageDimensionsSafe(raw) {
				bmp, readErr = ui.DecodeBitmap(raw)
			}
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				if readErr != nil || bmp == nil {
					st.mode = previewBinary
					return
				}
				st.bitmap = bmp
				st.imgW, st.imgH = bmp.Size()
				st.mode = previewImage
			})
			return
		}

		// PDF 预览：macOS 下用系统 sips 渲染首页位图（受体积与取消控制），失败或非 macOS 回落到 PDF 摘要卡。
		if ext == ".pdf" {
			var bmp *ui.Bitmap
			if runtime.GOOS == "darwin" && size <= maxPreviewPDFBytes {
				bmp = rasterizePDFFirstPage(ctx, filePath)
			}
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				st.bitmap = bmp
				if bmp != nil {
					st.imgW, st.imgH = bmp.Size()
				}
				st.mode = previewPDF
			})
			return
		}

		// 大文件直接给出二进制/摘要提示卡，避免撑爆内存。
		if size > maxPreviewFileBytes {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				st.mode = previewBinary
			})
			return
		}

		raw, readErr := os.ReadFile(filePath)
		if readErr != nil {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				st.mode = previewError
				st.errText = readErr.Error()
			})
			return
		}

		if bytes.IndexByte(raw[:min(len(raw), 8192)], 0) >= 0 || !utf8.Valid(raw) {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				st.mode = previewBinary
			})
			return
		}

		text := string(raw)
		buf := editor.NewBuffer(text)
		if lang := editor.LanguageFor(filepath.Base(filePath)); lang != nil {
			buf.SetLanguage(lang)
		}
		isMD := ext == ".md" || ext == ".markdown" || ext == ".mdx"

		update(func() {
			if st.loadGen != gen {
				return
			}
			st.sizeBytes = size
			st.text = text
			st.ed = &editor.State{
				Buffer:          buf,
				ReadOnly:        true,
				SoftWrap:        st.wrap,
				NoScrollPastEnd: true,
			}
			if st.targetLine > 0 {
				jumpEditorToLine(st.ed, text, st.targetLine)
				st.targetLine = 0
				st.pendingScrollY = 0
			} else if st.pendingScrollY > 0 {
				st.ed.SetScrollY(float64(st.pendingScrollY))
				st.scrollState.Y = st.pendingScrollY
				st.pendingScrollY = 0
			}
			if isMD {
				st.mode = previewMarkdown
			} else {
				st.mode = previewCode
			}
		})
	}()
}

func isImageDimensionsSafe(raw []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		// 仅拦截标准解码器可识别但尺寸超限的解压炸弹；WebP/BMP 等交由下游安全解码。
		return true
	}
	return cfg.Width > 0 && cfg.Height > 0 && int64(cfg.Width)*int64(cfg.Height) <= maxPreviewImagePixel
}
