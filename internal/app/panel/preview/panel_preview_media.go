// panel_preview_media.go 定义文件预览状态及视频（mygo/ui/video）、纯音频（mygo/audio）、多页 PDF 与受限 HTML WebView 的打开与生命周期清理。
package preview

import (
	"context"
	"fmt"
	"net/url"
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
	"github.com/egoist/mygo/ui/video"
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

func (a *view) ownerSessionForPreviewState(st *TabState) string {
	if sid := st.ownerSession(); sid != "" {
		return sid
	}
	return a.app.PanelSessionID()
}

// newRestrictedPreviewWebView 统一构造 HTML / Doc / PDF 预览使用的受限只读 WebView：
// 三者无条件强制零落盘临时会话（NewEphemeralSession）与 Untrusted 沙箱；
// HTML 与 Doc 强制禁用 DevTools，PDF 按方案 A 显式保留 DevTools 默认值以保全内置查找快捷键。
func (a *view) newRestrictedPreviewWebView(st *TabState, allowPDFDevTools bool) (*mygo.WebView, *mygo.Page, error) {
	if st == nil {
		return nil, nil, fmt.Errorf("preview: nil tab state")
	}
	factory := st.NewWebView
	if factory == nil {
		factory = a.app.Host.NewWebView
	}
	if factory == nil {
		return nil, nil, fmt.Errorf("preview: webview factory unavailable")
	}
	pageOpts := mygo.PageOptions{
		Session:         mygo.NewEphemeralSession(),
		Untrusted:       true,
		HighRefreshRate: true,
	}
	if !allowPDFDevTools {
		pageOpts.DevTools = mygo.DevToolsDisabled
	}
	// PDF 预览按方案 A 豁免 DevToolsDisabled：因为 Windows WebView2 的 AreBrowserAcceleratorKeysEnabled 与 DevTools 强耦合，
	// 禁用 DevTools 会一并瘫痪 PDF 查看器内置 Ctrl+F，所以仅在 PDF 路径显式不设 DevToolsDisabled。
	wv, err := factory(mygo.WebViewOptions{Page: pageOpts})
	if err != nil || wv == nil {
		return nil, nil, fmt.Errorf("preview: create webview: %w", err)
	}
	page := wv.Page()
	if page == nil {
		wv.Destroy()
		return nil, nil, fmt.Errorf("preview: webview page unavailable")
	}
	page.SetWindowOpenHandler(nil)
	page.OnFileChooser(func(fc *mygo.FileChooser) { fc.Cancel() })
	return wv, page, nil
}

func (a *view) previewExternalOpener(sid string) func(string) error {
	return func(rawURL string) error {
		if a.host != nil && a.host.OpenURL != nil {
			win := a.app.CurrentWindow()
			return a.host.OpenURL(rawURL, sid, win != nil && win.ShiftHeld)
		}
		return mygo.Shell.OpenExternal(rawURL)
	}
}

func (a *view) ensurePDFWebView(st *TabState) {
	if st == nil || st.PdfWebView != nil || st.PdfWebViewFailed {
		return
	}
	wv, page, err := a.newRestrictedPreviewWebView(st, true)
	if err != nil {
		st.PdfWebViewFailed = true
		a.maybeStartPDFFallbackBitmap(st)
		return
	}
	openExternal := a.previewExternalOpener(a.ownerSessionForPreviewState(st))
	pdfPath := st.Path
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		handlePDFWebViewNavigate(e, pdfPath, openExternal)
	})
	if err := page.LoadFile(pdfPath); err != nil {
		wv.Destroy()
		st.PdfWebViewFailed = true
		a.maybeStartPDFFallbackBitmap(st)
		return
	}
	st.PdfWebView = wv
}

// handlePDFWebViewNavigate 对齐受限文档 WebView 安全策略：
// 仅放行 about:blank 与当前目标本地 PDF 文件自身加载/页内锚点跳转；
// 拦截一切其他导航，并仅在用户主动点击合法 http/https 外链时经 Host.OpenURL 路由打开。
func handlePDFWebViewNavigate(e *mygo.NavigateEvent, targetPDFPath string, openURL func(string) error) {
	handleLocalFileWebViewNavigate(e, targetPDFPath, openURL)
}

// handleHTMLWebViewNavigate 对齐受限只读本地文件 WebView 安全策略：
// 仅放行 about:blank 与当前目标本地 HTML 文件自身及页内 #anchor 跳转；
// 拦截一切跨文件与非用户触发导航，并仅在用户主动点击合法 http/https 外链时经 Host.OpenURL 路由打开。
func handleHTMLWebViewNavigate(e *mygo.NavigateEvent, targetHTMLPath string, openURL func(string) error) {
	handleLocalFileWebViewNavigate(e, targetHTMLPath, openURL)
}

// handleHTMLWebViewWindowOpen 禁止 HTML 预览页弹出新 WebView 窗口；
// 用户主动点击 target="_blank" 指向合法 http/https 外链时交由 Host.OpenURL 路由打开。
func handleHTMLWebViewWindowOpen(req mygo.WindowOpenRequest, openURL func(string) error) *mygo.WindowOptions {
	if req.UserInitiated {
		openAllowedExternalHTTPURL(req.URL, openURL)
	}
	return nil
}

func handleLocalFileWebViewNavigate(e *mygo.NavigateEvent, targetPath string, openURL func(string) error) {
	if e == nil {
		return
	}
	raw := strings.TrimSpace(e.URL)
	if raw == "" || strings.EqualFold(raw, "about:blank") {
		return
	}
	u, err := url.Parse(raw)
	if err == nil && strings.EqualFold(u.Scheme, "file") && u.Opaque == "" &&
		(u.Host == "" || strings.EqualFold(u.Host, "localhost")) &&
		sameLocalPDFPath(fileURLToLocalPath(u), targetPath) {
		return
	}
	e.PreventDefault()
	if !e.UserInitiated {
		return
	}
	openAllowedExternalHTTPURL(raw, openURL)
}

func openAllowedExternalHTTPURL(raw string, openURL func(string) error) {
	if openURL == nil {
		return
	}
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || u.Opaque != "" {
		return
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return
	}
	_ = openURL(trimmed) // 外链打开失败由 Host.OpenURL 或系统处理，不影响只读文件预览态
}

func (a *view) ensureHTMLWebView(st *TabState) {
	if st == nil || st.HTMLWebView != nil || st.HTMLWebViewFailed || st.Path == "" {
		return
	}
	wv, page, err := a.newRestrictedPreviewWebView(st, false)
	if err != nil {
		st.HTMLWebViewFailed = true
		return
	}
	htmlPath := st.Path
	openExternal := a.previewExternalOpener(a.ownerSessionForPreviewState(st))
	page.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		return handleHTMLWebViewWindowOpen(req, openExternal)
	})
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		handleHTMLWebViewNavigate(e, htmlPath, openExternal)
	})
	if err := page.LoadFile(htmlPath); err != nil {
		wv.Destroy()
		st.HTMLWebViewFailed = true
		return
	}
	st.HTMLWebView = wv
}

func fileURLToLocalPath(u *url.URL) string {
	if u == nil || u.Opaque != "" || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) {
		return ""
	}
	p := u.Path
	if unescaped, err := url.PathUnescape(p); err == nil {
		p = unescaped
	}
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func sameLocalPDFPath(aPath, bPath string) bool {
	if strings.TrimSpace(aPath) == "" || strings.TrimSpace(bPath) == "" {
		return false
	}
	absA, errA := filepath.Abs(aPath)
	absB, errB := filepath.Abs(bPath)
	if errA != nil || errB != nil {
		return false
	}
	cleanA, cleanB := filepath.Clean(absA), filepath.Clean(absB)
	if cleanA == cleanB {
		return true
	}
	realA, errRA := filepath.EvalSymlinks(cleanA)
	realB, errRB := filepath.EvalSymlinks(cleanB)
	return errRA == nil && errRB == nil && filepath.Clean(realA) == filepath.Clean(realB)
}

func (a *view) ensureDocWebView(st *TabState, rt *docPreviewRuntimeState) {
	if st == nil || rt == nil || rt.Preview == nil || st.DocWebView != nil || st.DocWebViewFailed {
		return
	}
	wv, page, err := a.newRestrictedPreviewWebView(st, false)
	if err != nil {
		st.DocWebViewFailed = true
		return
	}
	openExternal := a.previewExternalOpener(rt.SessionID)
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		handleDocWebViewNavigate(e, openExternal)
	})
	page.LoadHTML(rt.Preview.HTML, "about:blank")
	st.DocWebView = wv
}

// handleDocWebViewNavigate 强制拦截受限静态文档 WebView 中的一切非 about:blank 导航；
// 仅在用户主动点击合法 http / https 外链时经统一 openAllowedExternalHTTPURL 校验并路由打开。
func handleDocWebViewNavigate(e *mygo.NavigateEvent, openURL func(string) error) {
	if e == nil {
		return
	}
	raw := strings.TrimSpace(e.URL)
	if raw == "" || strings.EqualFold(raw, "about:blank") {
		return
	}
	e.PreventDefault()
	if !e.UserInitiated {
		return
	}
	openAllowedExternalHTTPURL(raw, openURL)
}

func (a *view) maybeStartPDFFallbackBitmap(st *TabState) {
	if st == nil || st.PdfFallbackTried || st.Bitmap != nil || runtime.GOOS != "darwin" || st.SizeBytes > maxPreviewPDFBytes || st.Path == "" {
		return
	}
	st.PdfFallbackTried = true
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	gen, filePath := st.LoadGen, st.Path
	parentCtx := st.LoadCtx
	if parentCtx == nil {
		parentCtx = a.app.RT.LifeContext()
	}
	go func() {
		if parentCtx.Err() != nil {
			return
		}
		bmp := rasterizePDFFirstPage(parentCtx, filePath)
		if bmp == nil || parentCtx.Err() != nil {
			return
		}
		update(func() {
			if st.LoadGen != gen || st.Bitmap != nil {
				return
			}
			st.Bitmap = bmp
			st.ImgW, st.ImgH = bmp.Size()
			a.app.PanelSignals().BumpPreview()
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
	if err != nil || !IsImageDimensionsSafe(raw) {
		return nil
	}
	// 使用 DecodeBitmapScaled 避免 MyGo 在 remake 闭包中常驻原始 PNG 字节。
	bmp, err := ui.DecodeBitmapScaled(raw, 1400)
	if err != nil {
		return nil
	}
	return bmp
}
