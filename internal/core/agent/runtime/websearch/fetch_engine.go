// fetch_engine.go 实现安全受控的 web_fetch 引擎：逐跳同站 3 跳重定向、2MB 流式解压上限、智能内容转换、scratch 溢出落盘与不可信标注。
package websearch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/redact"
)

const truncatedMarker = "\n\n… [truncated]"

// FetchFormat 指定 web_fetch 返回的内容格式（默认 "text" 智能转换，"raw" 返回解码后原文）。
type FetchFormat string

// FetchFormatText 与 FetchFormatRaw 指定网页抓取返回提取后的纯文本还是原始正文。
const (
	FetchFormatText FetchFormat = "text"
	FetchFormatRaw  FetchFormat = "raw"
)

// FetchRequest 描述单次 web_fetch 抓取请求参数。
type FetchRequest struct {
	URL        string
	Format     FetchFormat
	SessionID  string
	ReaderTool string // 可选：用于截断提示中指明读文件工具名（默认 "read"）
}

// SpillInfo 记录超长正文落盘到 scratch/spill 后的安全指针信息。
type SpillInfo struct {
	Address    string `json:"address"`
	Path       string `json:"path"`
	Characters int    `json:"characters"`
}

// FetchOutput 封装一次 web_fetch 的结构化结果与带安全标注的模型可读文本。
type FetchOutput struct {
	URL         string     `json:"url"`
	Status      int        `json:"status"`
	ContentType string     `json:"contentType"`
	Bytes       int        `json:"bytes"`
	Text        string     `json:"text"`
	Truncated   bool       `json:"truncated"`
	Spill       *SpillInfo `json:"spill,omitempty"`
	SpillError  string     `json:"spillError,omitempty"`
	Formatted   string     `json:"formatted"`
}

// FetcherConfig 配置 web_fetch 抓取器依赖与安全边界。
type FetcherConfig struct {
	// Client 可注入自定义 HTTP 客户端；引擎内部会复制一份浅拷贝并强制关闭自动重定向以自行校验每跳。
	Client *http.Client
	// Scratch 可选的会话临时目录管理器，正文超长截断时将全文原子落盘至 spill/ 并返回安全指针。
	Scratch *scratch.Manager
	// MaxBytes 单响应解压后字节上限，<=0 时采用 MaxFetchBytes(2MB)。
	MaxBytes int
	// MaxRedirects 允许跟随的最大同站重定向次数，<=0 时采用 MaxRedirects(3)。
	MaxRedirects int
	// HopTimeout 每一跳超时时长，<=0 时采用 DefaultHopTimeout(30s)。
	HopTimeout time.Duration
	// ResultMaxChars 整体输出字符上限，<=0 时采用 ResultMaxChars(37400)。
	ResultMaxChars int
	// BlockPrivateNetworks 默认 false（对齐原版允许公网/内网/本机调试地址）；设为 true 时拦截本机/私网字面量。
	BlockPrivateNetworks bool
	// CharsetDecoders 可选附加字符集解码表（键为小写字符集名）。
	CharsetDecoders map[string]func([]byte) (string, error)
	// BrowserRenderer 可选注入内置浏览器页面渲染器，供 403/429/空壳 SPA 与代理连接受阻时自动降级。
	BrowserRenderer BrowserPageRenderer
}

// Fetcher 实现安全的单页抓取、内容转换与超长溢出落盘。
type Fetcher struct {
	client          *http.Client
	clientErr       error // 客户端换不上安全拨号，所有抓取都拒绝
	scratch         *scratch.Manager
	maxBytes        int
	maxRedirects    int
	hopTimeout      time.Duration
	resultMaxChars  int
	blockPrivate    bool
	extraCharsets   map[string]func([]byte) (string, error)
	rendererMu      sync.RWMutex
	browserRenderer BrowserPageRenderer
}

// NewFetcher 创建 web_fetch 执行引擎。
func NewFetcher(cfg FetcherConfig) *Fetcher {
	var clientCopy http.Client
	var clientErr error
	if cfg.Client != nil {
		clientCopy = *cfg.Client
	}
	if cfg.BlockPrivateNetworks {
		// 自定义客户端也要换：只查 URL 挡不住域名解析到内网地址。
		switch custom := clientCopy.Transport.(type) {
		case nil:
			clientCopy.Transport = newSafeTransport()
		case *http.Transport:
			clientCopy.Transport = withSafeDial(custom.Clone())
		default:
			clientErr = errUnsafeTransport
		}
	}
	// 严禁 net/http 自动跟随跳转，确保每跳都经过同站与次数校验。
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	// 由逐跳 context 控制超时，避免外层 Client.Timeout 干扰单跳诊断信息。
	clientCopy.Timeout = 0

	maxBytes := cfg.MaxBytes
	if maxBytes <= 0 {
		maxBytes = MaxFetchBytes
	}
	maxRedirects := cfg.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = MaxRedirects
	}
	hopTimeout := cfg.HopTimeout
	if hopTimeout <= 0 {
		hopTimeout = DefaultHopTimeout
	}
	resultMaxChars := cfg.ResultMaxChars
	if resultMaxChars <= 0 {
		resultMaxChars = ResultMaxChars
	}
	return &Fetcher{
		client:          &clientCopy,
		clientErr:       clientErr,
		scratch:         cfg.Scratch,
		maxBytes:        maxBytes,
		maxRedirects:    maxRedirects,
		hopTimeout:      hopTimeout,
		resultMaxChars:  resultMaxChars,
		blockPrivate:    cfg.BlockPrivateNetworks,
		extraCharsets:   cfg.CharsetDecoders,
		browserRenderer: cfg.BrowserRenderer,
	}
}

// SetBrowserRenderer 线程安全地注入或卸载内置浏览器页面渲染兜底器。
func (f *Fetcher) SetBrowserRenderer(r BrowserPageRenderer) {
	if f == nil {
		return
	}
	f.rendererMu.Lock()
	f.browserRenderer = r
	f.rendererMu.Unlock()
}

func (f *Fetcher) getBrowserRenderer() BrowserPageRenderer {
	f.rendererMu.RLock()
	r := f.browserRenderer
	f.rendererMu.RUnlock()
	if r == nil || !r.Available() {
		return nil
	}
	return r
}

// Fetch 执行受控网页抓取并返回包裹不可信安全提示的转换正文。
func (f *Fetcher) Fetch(ctx context.Context, req FetchRequest) (FetchOutput, error) {
	if f.clientErr != nil {
		return FetchOutput{}, f.clientErr
	}
	start, err := ValidateFetchURL(req.URL, f.blockPrivate)
	if err != nil {
		return FetchOutput{}, errors.New(redact.Text(err.Error()))
	}

	current := start
	for hop := 0; ; hop++ {
		out, nextURL, done, err := f.fetchHop(ctx, start, current, hop, req)
		if err != nil {
			return FetchOutput{}, err
		}
		if done {
			return out, nil
		}
		current = nextURL
	}
}

func (f *Fetcher) fetchHop(
	ctx context.Context,
	start, current *url.URL,
	hop int,
	req FetchRequest,
) (out FetchOutput, nextURL *url.URL, done bool, err error) {
	hopCtx, hopCancel := context.WithTimeout(ctx, f.hopTimeout)
	defer hopCancel()

	httpReq, rerr := http.NewRequestWithContext(hopCtx, http.MethodGet, current.String(), nil)
	if rerr != nil {
		return FetchOutput{}, nil, false, fmt.Errorf("Request failed: %s", redact.Text(rerr.Error()))
	}
	httpReq.Header.Set("User-Agent", FetchUserAgent)
	httpReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/json,application/xml,text/plain,*/*")
	httpReq.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	// 仅声明纯 Go 标准库稳定支持的解压格式，避免响应返回不支持的编码。
	httpReq.Header.Set("Accept-Encoding", "gzip, deflate")

	resp, derr := f.client.Do(httpReq)
	if derr != nil {
		// 严禁把 SSRF Refused 拦截降级到浏览器，仅在网络连通/代理受阻时尝试内置浏览器渲染。
		if ctx.Err() == nil && !isSSRFRefusal(derr) {
			if rendered, handled, ferr := f.tryBrowserFallback(ctx, current.String(), req); handled {
				return rendered, nil, ferr == nil, ferr
			}
		}
		return FetchOutput{}, nil, false, fmt.Errorf("Request failed: %s", formatHopError(ctx, hopCtx, f.hopTimeout, current, derr))
	}
	defer func() { _ = resp.Body.Close() }()

	if isRedirectStatus(resp.StatusCode) {
		if loc := strings.TrimSpace(resp.Header.Get("Location")); loc != "" {
			if hop >= f.maxRedirects {
				return FetchOutput{}, nil, false, fmt.Errorf("Too many redirects (more than %d).", f.maxRedirects)
			}
			parsedNext, perr := current.Parse(loc)
			if perr != nil {
				return FetchOutput{}, nil, false, fmt.Errorf("Redirected to an address that cannot be parsed: %s", redact.Text(loc))
			}
			if !SameSite(start, parsedNext) || !SameSite(current, parsedNext) {
				fromOrigin := originOf(start)
				if SameSite(start, parsedNext) {
					fromOrigin = originOf(current)
				}
				return FetchOutput{}, nil, false, fmt.Errorf(
					"Refused a redirect that leaves the original site (%s → %s). Fetch %s explicitly if that is what you want.",
					redact.Text(fromOrigin), redact.Text(originOf(parsedNext)), sanitizeURLForError(parsedNext),
				)
			}
			checked, verr := ValidateFetchURL(parsedNext.String(), f.blockPrivate)
			if verr != nil {
				return FetchOutput{}, nil, false, errors.New(redact.Text(verr.Error()))
			}
			return FetchOutput{}, checked, false, nil
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if req.Format != FetchFormatRaw && isBrowserRecoverableStatus(resp.StatusCode) {
			if rendered, handled, ferr := f.tryBrowserFallback(ctx, current.String(), req); handled {
				return rendered, nil, ferr == nil, ferr
			}
		}
		return FetchOutput{}, nil, false, fmt.Errorf("HTTP %d %s for %s", resp.StatusCode, http.StatusText(resp.StatusCode), sanitizeURLForError(current))
	}

	contentType := resp.Header.Get("Content-Type")
	kind := classifyContentType(contentType)
	if kind == "" {
		shown := contentType
		if shown == "" {
			shown = "(none)"
		}
		return FetchOutput{}, nil, false, fmt.Errorf("Unsupported content type %q — this tool reads text.", shown)
	}

	bodyBytes, berr := readDecompressedBody(resp, f.maxBytes)
	if berr != nil {
		return FetchOutput{}, nil, false, errors.New(formatHopError(ctx, hopCtx, f.hopTimeout, current, berr))
	}

	rawText, decodeErr := DecodeBodyText(bodyBytes, contentType, kind == contentKindHTML, f.extraCharsets)
	if decodeErr != nil {
		return FetchOutput{}, nil, false, decodeErr
	}

	converted := convertFetchedContent(rawText, kind, req.Format)
	if kind == contentKindHTML && req.Format != FetchFormatRaw && looksLikeEmptySPAShell(rawText, converted) {
		if rendered, handled, ferr := f.tryBrowserFallback(ctx, current.String(), req); handled {
			return rendered, nil, ferr == nil, ferr
		}
	}
	return f.packageOutput(current.String(), resp.StatusCode, contentType, len(bodyBytes), converted, req), nil, true, nil
}

// tryBrowserFallback 用内置浏览器渲染页面；handled 为 false 表示没渲染成，由调用方按原来的结果处理。
// 只有需要登录这一种失败会带着错误返回，让模型改用 browser_open。
func (f *Fetcher) tryBrowserFallback(ctx context.Context, targetURL string, req FetchRequest) (out FetchOutput, handled bool, err error) {
	renderer := f.getBrowserRenderer()
	if renderer == nil || ctx.Err() != nil {
		return FetchOutput{}, false, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, f.hopTimeout)
	defer cancel()
	page, rerr := renderer.RenderPage(rCtx, targetURL)
	if errors.Is(rerr, ErrSignInRequired) {
		return FetchOutput{}, true, ErrSignInRequired
	}
	if rerr != nil || strings.TrimSpace(page.Text) == "" {
		return FetchOutput{}, false, nil
	}
	text := page.Text
	ct := page.ContentType
	if page.IsHTML {
		if ct == "" {
			ct = "text/html; charset=utf-8"
		}
		text = HTMLToMarkdown(page.Text)
	} else if ct == "" {
		ct = "text/plain; charset=utf-8"
	}
	if strings.TrimSpace(text) == "" {
		return FetchOutput{}, false, nil
	}
	finalURL := strings.TrimSpace(page.URL)
	if finalURL == "" {
		finalURL = targetURL
	}
	return f.packageOutput(finalURL, http.StatusOK, ct, len(page.Text), text, req), true, nil
}

// DescribeFetch 生成会话导出与转录使用的简洁描述（对齐原版 describe）。
func DescribeFetch(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "Fetch"
	}
	return "Fetch " + u
}

func (f *Fetcher) packageOutput(finalURL string, status int, contentType string, rawBytes int, text string, req FetchRequest) FetchOutput {
	open := fmt.Sprintf("%s\n<fetched url=%q content-type=%q untrusted=\"true\">\n", UntrustedContentNotice, finalURL, contentType)
	closeTag := "\n</fetched>"

	maxTextBudget := f.resultMaxChars - 2000
	if maxTextBudget < 256 {
		maxTextBudget = f.resultMaxChars / 2
	}
	overhead := utf8.RuneCountInString(open) + utf8.RuneCountInString(closeTag) + utf8.RuneCountInString(truncatedMarker)
	room := f.resultMaxChars - overhead
	if room > maxTextBudget {
		room = maxTextBudget
	}
	if room < 64 {
		room = 64
	}

	totalChars := utf8.RuneCountInString(text)
	var spill *SpillInfo
	spillErr := ""
	hint := ""
	if totalChars > room {
		spill, spillErr = f.spillFullText(req.SessionID, text)
		if spill != nil {
			reader := strings.TrimSpace(req.ReaderTool)
			how := "read it for"
			if reader != "" {
				how = reader + " it with offset for"
			}
			hint = fmt.Sprintf("\n\n[full text: %s (%d characters, path: %s) — %s the part after the cut]",
				spill.Address, spill.Characters, spill.Path, how)
		}
	}

	limit := room - utf8.RuneCountInString(hint)
	if limit < 32 {
		limit = 32
	}
	truncated := totalChars > limit
	clipped := text
	if truncated {
		clipped = truncateRunes(text, limit) + truncatedMarker
	}

	return FetchOutput{
		URL:         finalURL,
		Status:      status,
		ContentType: contentType,
		Bytes:       rawBytes,
		Text:        clipped,
		Truncated:   truncated,
		Spill:       spill,
		SpillError:  spillErr,
		Formatted:   open + clipped + closeTag + hint,
	}
}

func (f *Fetcher) spillFullText(sessionID, text string) (*SpillInfo, string) {
	if f.scratch == nil || strings.TrimSpace(sessionID) == "" {
		return nil, ""
	}
	meta, err := f.scratch.Artifacts().Keep(sessionID, "web_fetch", text)
	if err != nil {
		return nil, redact.Text(err.Error())
	}
	safePath, err := f.scratch.ResolveSafePath(sessionID, filepath.ToSlash(filepath.Join(scratch.SubdirSpill, meta.ID+".txt")))
	if err != nil {
		return nil, redact.Text(err.Error())
	}
	return &SpillInfo{
		Address:    "artifact://" + meta.ID,
		Path:       safePath,
		Characters: meta.Characters,
	}, ""
}

func isRedirectStatus(code int) bool {
	return code >= 300 && code < 400
}
