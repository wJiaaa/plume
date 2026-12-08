package markdown

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	uimd "plume/internal/ui/engines/markdown"
)

const testSampleSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16"/></svg>`

func TestReplyAndDocumentLocalImagesWithAbsolutePathAndSymlink(t *testing.T) {
	workDir := t.TempDir()
	extDir := t.TempDir()
	extImg := filepath.Join(extDir, "abs.svg")
	if err := os.WriteFile(extImg, []byte(testSampleSVG), 0o644); err != nil {
		t.Fatal(err)
	}
	symImg := filepath.Join(workDir, "link.svg")
	if err := os.Symlink(extImg, symImg); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	a := &state.App{}
	v := &view{App: a, host: &Host{}}
	loader := v.replyImageLoader(workDir)

	if src, err := loader(extImg); err != nil || src == nil {
		t.Fatalf("应放开受 IsSafeLocalPreviewPath 校验通过的本机绝对路径图片：src=%v err=%v", src, err)
	}
	if src, err := loader("link.svg"); err != nil || src == nil {
		t.Fatalf("应放开指向本机普通文件的软链图片：src=%v err=%v", src, err)
	}
	if _, err := loader("/dev/null"); err == nil {
		t.Fatalf("/dev/null 等非安全路径必须被拒绝")
	}
	secretDir := filepath.Join(extDir, ".ssh")
	if err := os.MkdirAll(secretDir, 0o700); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(secretDir, "id_rsa")
	if err := os.WriteFile(secretFile, []byte(testSampleSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loader(secretFile); err == nil {
		t.Fatalf("敏感凭据路径 %q 必须被正文图片加载器拒绝", secretFile)
	}
}

func TestReplyVsDocumentRemoteImagePolicyAndSafeHTTPSFetch(t *testing.T) {
	a := &state.App{}
	v := &view{App: a, host: &Host{}}
	p := kit.PlumePalette(false, s.Hex("#3b82f6"), 0)

	// 1. 对话回复选项禁止远程图自动拉取，文档预览选项开启远程 HTTPS 拉取。
	var replyOpts, docOpts uimd.Options
	tt := ui.NewTester(func() {
		v.configureMarkdownOptionsForSession(&replyOpts, p, t.TempDir(), "s1", 1, KindReply)
		v.configureDocumentMarkdownOptions(&docOpts, p, t.TempDir(), "")
	}, 400, 200)
	tt.Frame()
	if replyOpts.AllowsRemoteImages() {
		t.Fatalf("对话回复 Markdown 必须关闭自动远程图片拉取")
	}
	if !docOpts.AllowsRemoteImages() {
		t.Fatalf("文档预览 Markdown 应允许安全拉取 HTTPS 远程图片")
	}
	assertCleanReactive(t, tt)

	// 2. HTTPS 远程图安全拉取：不带 Cookie、阻止降级到 HTTP、限制大小。
	var gotCookie string
	httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(testSampleSVG))
	}))
	defer httpTarget.Close()

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		switch r.URL.Path {
		case "/ok.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(testSampleSVG))
		case "/downgrade":
			http.Redirect(w, r, httpTarget.URL+"/ok.svg", http.StatusFound)
		case "/huge":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(bytes.Repeat([]byte("A"), maxRemoteDocImageBytes+32))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer tlsSrv.Close()

	src, err := fetchSafeHTTPSImageWithClient(tlsSrv.Client(), tlsSrv.URL+"/ok.svg")
	if err != nil || src == nil {
		t.Fatalf("合法 HTTPS SVG 拉取失败：src=%v err=%v", src, err)
	}
	if gotCookie != "" {
		t.Fatalf("远程图片拉取不得携带 Cookie，got=%q", gotCookie)
	}
	if _, err := fetchSafeHTTPSImageWithClient(tlsSrv.Client(), tlsSrv.URL+"/downgrade"); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("HTTPS→HTTP 降级重定向必须被拦截，got err=%v", err)
	}
	if _, err := fetchSafeHTTPSImageWithClient(tlsSrv.Client(), tlsSrv.URL+"/huge"); err == nil {
		t.Fatalf("超过 10 MiB 的远程图片必须被拒绝")
	}
	if _, err := fetchSafeHTTPSImageWithClient(tlsSrv.Client(), httpTarget.URL+"/ok.svg"); err == nil {
		t.Fatalf("明文 HTTP 远程图片必须被拒绝")
	}
}

func TestFetchSafeHTTPSImageBlocksPrivateAndLoopbackSSRF(t *testing.T) {
	blocked := []string{
		"https://127.0.0.1/secret.png",
		"https://[::1]/secret.png",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.1/internal.png",
		"https://192.168.1.10/internal.png",
		"https://100.64.0.1/cgnat.png",
		"https://localhost/local.png",
	}
	for _, u := range blocked {
		if _, err := fetchSafeHTTPSImage(u); err == nil {
			t.Fatalf("默认远程图片加载器必须拦截私网/回环 SSRF 目标：%s", u)
		}
	}
}

func TestCodeStylePreferencesConsumedByMarkdownTheme(t *testing.T) {
	a := &state.App{}
	v := &view{App: a, host: &Host{}}
	p := kit.PlumePalette(false, s.Hex("#3b82f6"), 0)

	thOff := v.replyMarkdownTheme(p)
	bgOff := thOff.CodeBackground
	borderOff := thOff.CodeBlockBorder

	on := true
	a.Prefs.InlineCodeBorder = &on
	a.Prefs.CodeLetterSpacing = 0.08
	thOn := v.replyMarkdownTheme(p)

	if thOn == thOff {
		t.Fatalf("切换 InlineCodeBorder / CodeLetterSpacing 后应重建 Markdown 主题缓存")
	}
	if thOn.CodeBackground == bgOff && thOn.CodeBlockBorder == borderOff {
		t.Fatalf("开启 InlineCodeBorder 后行内代码/代码框边界视觉配置应生效")
	}
}

func TestDocumentMarkdownOptionsOpensMultiImageLightboxForLocalImages(t *testing.T) {
	dir := t.TempDir()
	docMd := "# 图集\n\n![图一](a.svg)\n\n正文混排 ![图二](b.svg) 说明\n\n![远程图](https://example.com/r.svg)\n"
	if err := os.WriteFile(filepath.Join(dir, "a.svg"), []byte(testSampleSVG), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.svg"), []byte(testSampleSVG), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotRoot, gotText, gotDest, gotAlt string
	var openedURL string
	v := &view{
		App: &state.App{},
		host: &Host{
			OpenDocumentMarkdownImageLightbox: func(root, text, dest, alt string) {
				gotRoot, gotText, gotDest, gotAlt = root, text, dest, alt
			},
			OpenURL: func(rawURL, _ string, _ bool) error {
				openedURL = rawURL
				return nil
			},
		},
	}
	p := kit.PlumePalette(false, s.Hex("#3b82f6"), 0)
	var docOpts uimd.Options
	tt := ui.NewTester(func() {
		v.configureDocumentMarkdownOptions(&docOpts, p, dir, docMd)
	}, 400, 200)
	tt.Frame()

	docOpts.OpenImage(uimd.ImageInfo{URL: "b.svg", Alt: "图二"})
	if gotRoot != dir || gotText != docMd || gotDest != "b.svg" || gotAlt != "图二" {
		t.Fatalf("文档预览点击本地图应携带完整文档正文走多图灯箱：root=%q dest=%q alt=%q textLen=%d", gotRoot, gotDest, gotAlt, len(gotText))
	}

	docOpts.OpenImage(uimd.ImageInfo{URL: "https://example.com/r.svg", Alt: "远程图"})
	if openedURL != "" && openedURL != "https://example.com/r.svg" {
		t.Fatalf("文档预览点击远程图不应走错 URL：got=%q", openedURL)
	}
}
