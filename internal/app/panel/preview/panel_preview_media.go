// panel_preview_media.go 定义文件预览状态及视频（mygo/ui/video）、纯音频（mygo/audio）、多页 PDF WebView 的打开与生命周期清理。
package preview

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp3"
	_ "github.com/egoist/mygo/audio/mp4"
	_ "github.com/egoist/mygo/audio/vorbis"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"plume/internal/app/state"
)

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

func (a *view) ensurePDFWebView(st *state.PreviewPanelState) {
	if st == nil || st.PdfWebView != nil || st.PdfWebViewFailed {
		return
	}
	factory := st.NewWebView
	if factory == nil {
		factory = a.Host.NewWebView
	}
	if factory == nil {
		st.PdfWebViewFailed = true
		a.maybeStartPDFFallbackBitmap(st)
		return
	}
	wv, err := factory(mygo.WebViewOptions{})
	if err != nil || wv == nil {
		st.PdfWebViewFailed = true
		a.maybeStartPDFFallbackBitmap(st)
		return
	}
	if err := wv.Page().LoadFile(st.Path); err != nil {
		wv.Destroy()
		st.PdfWebViewFailed = true
		a.maybeStartPDFFallbackBitmap(st)
		return
	}
	st.PdfWebView = wv
}

func (a *view) maybeStartPDFFallbackBitmap(st *state.PreviewPanelState) {
	if st == nil || st.PdfFallbackTried || st.Bitmap != nil || runtime.GOOS != "darwin" || st.SizeBytes > maxPreviewPDFBytes || st.Path == "" {
		return
	}
	st.PdfFallbackTried = true
	gen, filePath, update := st.LoadGen, st.Path, a.RT.DispatchFn()
	parentCtx := st.LoadCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	go func() {
		bmp := rasterizePDFFirstPage(parentCtx, filePath)
		if bmp == nil || update == nil {
			return
		}
		update(func() {
			if st.LoadGen != gen || st.Bitmap != nil {
				return
			}
			st.Bitmap = bmp
			st.ImgW, st.ImgH = bmp.Size()
			a.host.NotifyPopoutWindows()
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
	if err != nil || !IsImageDimensionsSafe(raw) {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil
	}
	return bmp
}
