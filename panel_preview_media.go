// panel_preview_media.go 定义文件预览状态及视频（mygo/ui/video）、纯音频（mygo/audio）、多页 PDF WebView 的打开与生命周期清理。
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp3"
	_ "github.com/egoist/mygo/audio/mp4"
	_ "github.com/egoist/mygo/audio/vorbis"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/video"

	"plume/internal/markdown"
)

type previewMode int

const (
	previewLoading previewMode = iota
	previewCode
	previewMarkdown
	previewImage
	previewVideo
	previewAudio
	previewPDF
	previewBinary
	previewError
)

type previewPanelState struct {
	path             string
	relPath          string
	mode             previewMode
	showSource       bool // Markdown 预览模式下切换渲染/源码
	wrap             bool
	sizeBytes        int64
	text             string
	ed               *editor.State
	bitmap           *ui.Bitmap
	imgW, imgH       int
	videoPlayer      *ui.VideoPlayer
	audioPlayer      *audio.Player
	audioFile        *os.File
	pdfWebView       *mygo.WebView
	pdfWebViewFailed bool
	pdfFallbackTried bool
	newWebView       func(mygo.WebViewOptions) (*mygo.WebView, error)
	errText          string
	loadGen          int
	loadCtx          context.Context
	loadCancel       context.CancelFunc
	targetLine       int
	pendingScrollY   float32
	scrollState      ui.ScrollState
	// md 按预览标签页持久保留 Markdown 选项与图片缓存，避免每帧新建触发重复读盘重绘死循环。
	md markdown.Options
}

func (st *previewPanelState) stopLoad() {
	if st == nil {
		return
	}
	st.loadGen++
	if st.loadCancel != nil {
		st.loadCancel()
		st.loadCancel = nil
	}
}

func isPreviewVideoExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".mp4", ".mov", ".m4v", ".webm", ".mkv":
		return true
	default:
		return false
	}
}

func isPreviewAudioExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".wav", ".mp3", ".ogg", ".flac", ".aac", ".m4a":
		return true
	default:
		return false
	}
}

func (st *previewPanelState) cleanupMedia() {
	if st == nil {
		return
	}
	if st.videoPlayer != nil {
		st.videoPlayer.Close()
		st.videoPlayer = nil
	}
	if st.audioPlayer != nil {
		st.audioPlayer.Close()
		st.audioPlayer = nil
	}
	if st.audioFile != nil {
		_ = st.audioFile.Close()
		st.audioFile = nil
	}
	if st.pdfWebView != nil {
		if !st.pdfWebView.IsDestroyed() {
			st.pdfWebView.Destroy()
		}
		st.pdfWebView = nil
	}
}

func formatMediaDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func openVideoPreview(path string) (*ui.VideoPlayer, error) {
	vp, err := video.Open(path)
	if err != nil {
		return nil, err
	}
	vp.Pause()
	return vp, nil
}

func openAudioPreview(path string) (*audio.Player, *os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	p, err := audio.OpenStream(f)
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return p, f, nil
}

func (a *app) ensurePDFWebView(st *previewPanelState) {
	if st == nil || st.pdfWebView != nil || st.pdfWebViewFailed {
		return
	}
	factory := st.newWebView
	if factory == nil {
		factory = a.newWebView
	}
	if factory == nil {
		st.pdfWebViewFailed = true
		a.maybeStartPDFFallbackBitmap(st)
		return
	}
	wv, err := factory(mygo.WebViewOptions{})
	if err != nil || wv == nil {
		st.pdfWebViewFailed = true
		a.maybeStartPDFFallbackBitmap(st)
		return
	}
	if err := wv.Page().LoadFile(st.path); err != nil {
		wv.Destroy()
		st.pdfWebViewFailed = true
		a.maybeStartPDFFallbackBitmap(st)
		return
	}
	st.pdfWebView = wv
}

func (a *app) maybeStartPDFFallbackBitmap(st *previewPanelState) {
	if st == nil || st.pdfFallbackTried || st.bitmap != nil || runtime.GOOS != "darwin" || st.sizeBytes > maxPreviewPDFBytes || st.path == "" {
		return
	}
	st.pdfFallbackTried = true
	gen, filePath, update := st.loadGen, st.path, a.update
	parentCtx := st.loadCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	go func() {
		bmp := rasterizePDFFirstPage(parentCtx, filePath)
		if bmp == nil || update == nil {
			return
		}
		update(func() {
			if st.loadGen != gen || st.bitmap != nil {
				return
			}
			st.bitmap = bmp
			st.imgW, st.imgH = bmp.Size()
			a.notifyPopoutWindows()
		})
	}()
}

func rasterizePDFFirstPage(parent context.Context, pdfPath string) *ui.Bitmap {
	absPDF, err := filepath.Abs(pdfPath)
	if err != nil || absPDF == "" {
		return nil
	}
	tmpDir, err := os.MkdirTemp("", "plume-pdf-*")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmpDir)
	outPNG := filepath.Join(tmpDir, "page1.png")
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sips", "-s", "format", "png", "-Z", "1400", absPDF, "--out", outPNG)
	if err := cmd.Run(); err != nil {
		return nil
	}
	raw, err := os.ReadFile(outPNG)
	if err != nil || !isImageDimensionsSafe(raw) {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil
	}
	return bmp
}
