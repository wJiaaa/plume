// chat_markdown_images.go 负责 Markdown 本机绝对路径/软链图片安全校验、文档预览 HTTPS 远程图片安全拉取与代码样式缓存追踪。
package markdown

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/infra/netguard"
	"plume/internal/ui/engines/markdown"
)

const (
	// maxRemoteDocImageBytes 限制文档预览拉取的远程图片体积上限（10 MiB）。
	maxRemoteDocImageBytes = 10 << 20
	// remoteDocImageTimeout 限制单张文档预览远程图片的请求与读取总超时。
	remoteDocImageTimeout = 10 * time.Second
	// maxRemoteDocImageRedirects 限制文档预览远程图片重定向跳转上限。
	maxRemoteDocImageRedirects = 5
)

func localPreviewRoots(a *state.App, baseDir string) []string {
	var roots []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" {
			roots = append(roots, p)
		}
	}
	add(baseDir)
	if a == nil {
		return roots
	}
	if cur := ui.Untrack(a.CurrentSessionCWD); cur != "" {
		add(cur)
	}
	for _, proj := range a.Projects() {
		add(proj.Path)
		for _, extra := range proj.ExtraFolders() {
			add(extra)
		}
	}
	return roots
}

func localImagePathValidator(a *state.App, baseDir string) func(string) error {
	roots := localPreviewRoots(a, baseDir)
	dataDir := ""
	if a != nil {
		dataDir = a.DataDir
	}
	return func(p string) error {
		if err := workspace.IsSafeLocalPreviewPath(p, roots); err != nil {
			return err
		}
		if workspace.IsSecretPath(p) || (dataDir != "" && workspace.IsDataDirSecretPath(dataDir, p)) {
			return errors.New(locales.PreviewUnsafePathError())
		}
		return nil
	}
}

// replyImageLoader 为对话回复提供本机图片加载器：支持工作区相对路径、本机绝对路径与本机软链（经 IsSafeLocalPreviewPath 校验），
// 不发起任何远程 HTTP/HTTPS 图片请求。
func (a *view) replyImageLoader(cwd string) func(context.Context, string) (ui.ImageSource, error) {
	return markdown.LocalFileImages(cwd, localImagePathValidator(a.app, cwd))
}

// documentImageLoader 为文档预览提供图片加载器：本机路径走 IsSafeLocalPreviewPath 校验，
// HTTPS 远程图片走无 Cookie、防 HTTP 降级重定向、带体积与超时上限的安全拉取。
func (a *view) documentImageLoader(docDir string) func(context.Context, string) (ui.ImageSource, error) {
	localLoader := markdown.LocalFileImages(docDir, localImagePathValidator(a.app, docDir))
	return func(ctx context.Context, rawURL string) (ui.ImageSource, error) {
		trimmed := strings.TrimSpace(rawURL)
		if strings.HasPrefix(strings.ToLower(trimmed), "https://") {
			return fetchSafeHTTPSImage(ctx, trimmed)
		}
		return localLoader(ctx, rawURL)
	}
}

func isHTTPSURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	return err == nil && strings.EqualFold(u.Scheme, "https") && u.Host != ""
}

// defaultSafeRemoteImageClient 复用统一的 L0 netguard 抗 SSRF 客户端与底层连接池，
// 避免每拉取一张远程图片都重建 Transport 与空闲连接。
var defaultSafeRemoteImageClient = newSafeRemoteImageClient(nil)

func newSafeRemoteImageClient(base *http.Client) *http.Client {
	if base != nil && base.Transport != nil {
		return &http.Client{
			Transport: base.Transport,
			Timeout:   remoteDocImageTimeout,
			Jar:       nil, // 禁止自动携带或保存任何 Cookie。
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= maxRemoteDocImageRedirects {
					return errors.New("too many redirects")
				}
				if !strings.EqualFold(req.URL.Scheme, "https") {
					return errors.New("refused insecure redirect downgrade")
				}
				req.Header.Del("Cookie")
				req.Header.Del("Authorization")
				return nil
			},
		}
	}
	client := netguard.NewClient(netguard.Options{
		Timeout:      remoteDocImageTimeout,
		MaxRedirects: maxRemoteDocImageRedirects,
		AllowHTTP:    false,
	})
	client.Jar = nil // 禁止自动携带或保存任何 Cookie。
	baseRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !strings.EqualFold(req.URL.Scheme, "https") {
			return errors.New("refused insecure redirect downgrade")
		}
		if baseRedirect != nil {
			if err := baseRedirect(req, via); err != nil {
				return err
			}
		}
		// 因为文档预览远程图片全程无认证，所以同源与跨源重定向一律剥离 Cookie 与 Authorization。
		req.Header.Del("Cookie")
		req.Header.Del("Authorization")
		return nil
	}
	return client
}

func fetchSafeHTTPSImage(ctx context.Context, rawURL string) (ui.ImageSource, error) {
	return fetchSafeHTTPSImageWithClient(ctx, nil, rawURL)
}

func fetchSafeHTTPSImageWithClient(ctx context.Context, baseClient *http.Client, rawURL string) (ui.ImageSource, error) {
	trimmed := strings.TrimSpace(rawURL)
	if !isHTTPSURL(trimmed) {
		return nil, errors.New("only https remote images are allowed")
	}
	useDefaultClient := baseClient == nil || baseClient.Transport == nil
	if useDefaultClient {
		if _, err := netguard.ValidateURL(trimmed, false, false); err != nil {
			return nil, err
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, remoteDocImageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, trimmed, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "image/*")
	req.Header.Del("Cookie")
	req.Header.Del("Authorization")

	client := defaultSafeRemoteImageClient
	if !useDefaultClient {
		client = newSafeRemoteImageClient(baseClient)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("remote image status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxRemoteDocImageBytes {
		return nil, errors.New("remote image exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteDocImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxRemoteDocImageBytes {
		return nil, errors.New("remote image size out of bounds")
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "image/svg+xml") || isSVGPayload(trimmed, data) {
		return ui.ParseSVG(data)
	}
	return markdown.DecodeScaledBitmap(data)
}

func isSVGPayload(rawURL string, data []byte) bool {
	if u, err := url.Parse(rawURL); err == nil && strings.EqualFold(filepath.Ext(u.Path), ".svg") {
		return true
	}
	head := bytes.TrimSpace(data)
	if len(head) > 256 {
		head = head[:256]
	}
	lower := bytes.ToLower(head)
	return bytes.HasPrefix(lower, []byte("<svg")) || (bytes.HasPrefix(lower, []byte("<?xml")) && bytes.Contains(lower, []byte("<svg")))
}
