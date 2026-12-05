// market_remote.go 负责从远端（或测试本机回环）安全拉取 marketplace.json 目录索引、README 与 PNG 图标，
// 提供 5 分钟 TTL 缓存、大小上限与断网保旧降级能力。
package market

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultCatalogURL 是官方 plume-plugins GitHub Pages 市场索引地址。
	DefaultCatalogURL = "https://wjiaaa.github.io/plume-plugins/marketplace.json"
	// CacheTTL 是市场索引内存缓存有效期（对齐 Electron 5 分钟策略）。
	CacheTTL = 5 * time.Minute

	maxIndexBytes   int64 = 8 * 1024 * 1024
	maxReadmeBytes  int64 = 1 * 1024 * 1024
	maxIconBytes    int64 = 1 * 1024 * 1024
	maxPackageBytes int64 = 64 * 1024 * 1024
	maxCacheEntries       = 256
	indexTimeout          = 15 * time.Second
	packageTimeout        = 90 * time.Second
)

var (
	sha256HexRe  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	pngSignature = []byte{137, 80, 78, 71, 13, 10, 26, 10}
)

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// AllowedURL 校验市场请求地址仅允许 https:// 或本机回环（127.0.0.1 / localhost / ::1）的 http://。
func AllowedURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("market: invalid url %q", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return u, nil
	}
	if scheme == "http" && isLoopbackHost(u.Hostname()) {
		return u, nil
	}
	return nil, fmt.Errorf("market: disallowed scheme/host %s://%s", u.Scheme, u.Host)
}

// AllowedURLForBase 按目录来源实施信任域隔离：公网 HTTPS 目录禁止解析或重定向到本机回环（防 SSRF）。
func AllowedURLForBase(raw string, allowLoopback bool) (*url.URL, error) {
	u, err := AllowedURL(raw)
	if err != nil {
		return nil, err
	}
	if !allowLoopback && (strings.ToLower(u.Scheme) == "http" || isLoopbackHost(u.Hostname())) {
		return nil, fmt.Errorf("market: public catalog cannot target loopback host %s", u.Host)
	}
	return u, nil
}

// ClientOptions 配置市场远程客户端的可选地址、HTTP 客户端、目标平台与时钟。
type ClientOptions struct {
	CatalogURL string
	HTTPClient *http.Client
	Target     string
	Clock      func() time.Time
}

type iconFlight struct {
	done chan struct{}
	raw  []byte
	err  error
}

// Client 提供带 5 分钟缓存的在线市场目录、README、图标与受检安装包拉取能力。
type Client struct {
	catalogURL    string
	allowLoopback bool
	httpClient    *http.Client
	target        string
	now           func() time.Time

	mu          sync.RWMutex
	entries     []Entry
	fetchedAt   time.Time
	loaded      bool
	lastErr     string
	readmeCache map[string]string
	iconCache   map[string][]byte
	iconFlights map[string]*iconFlight
}

// NewClient 构造市场客户端；未显式传入 CatalogURL 时读取 PLUME_MARKET_URL 或回退 DefaultCatalogURL。
func NewClient(opts ClientOptions) *Client {
	rawURL := strings.TrimSpace(opts.CatalogURL)
	if rawURL == "" {
		if env := strings.TrimSpace(os.Getenv("PLUME_MARKET_URL")); env != "" {
			rawURL = env
		} else {
			rawURL = DefaultCatalogURL
		}
	}
	allowLoopback := false
	if parsed, err := url.Parse(rawURL); err == nil {
		allowLoopback = isLoopbackHost(parsed.Hostname())
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("market: too many redirects")
				}
				_, err := AllowedURLForBase(req.URL.String(), allowLoopback)
				return err
			},
		}
	}
	target := strings.TrimSpace(opts.Target)
	if target == "" {
		target = TargetPlatform()
	}
	clock := opts.Clock
	if clock == nil {
		clock = time.Now
	}
	return &Client{
		catalogURL:    rawURL,
		allowLoopback: allowLoopback,
		httpClient:    hc,
		target:        target,
		now:           clock,
		readmeCache:   map[string]string{},
		iconCache:     map[string][]byte{},
		iconFlights:   map[string]*iconFlight{},
	}
}

// Cached 返回当前已缓存的市场条目与状态快照（零网络 I/O）。
func (c *Client) Cached() CatalogSnapshot {
	if c == nil {
		return CatalogSnapshot{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	copied := make([]Entry, len(c.entries))
	copy(copied, c.entries)
	return CatalogSnapshot{
		Entries:      copied,
		FetchedAt:    c.fetchedAt,
		Loaded:       c.loaded,
		CatalogError: c.lastErr,
	}
}

// NeedsRefresh 报告缓存是否为空或已超出 5 分钟有效期。
func (c *Client) NeedsRefresh() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !c.loaded || c.now().Sub(c.fetchedAt) >= CacheTTL
}

// FetchCatalog 拉取并解析远端 marketplace.json；失败时保留上次已加载条目并记录错误。
func (c *Client) FetchCatalog(ctx context.Context, force bool) (CatalogSnapshot, error) {
	if c == nil {
		return CatalogSnapshot{}, errors.New("market: nil client")
	}
	if !force && !c.NeedsRefresh() {
		return c.Cached(), nil
	}
	base, err := AllowedURL(c.catalogURL)
	if err != nil {
		c.setError(err.Error())
		return c.Cached(), err
	}
	body, err := c.fetchBytes(ctx, base, maxIndexBytes, indexTimeout)
	if err != nil {
		c.setError(err.Error())
		return c.Cached(), err
	}
	entries, err := parseCatalogJSON(body, base, c.target)
	if err != nil {
		c.setError(err.Error())
		return c.Cached(), err
	}
	c.mu.Lock()
	c.entries = entries
	c.fetchedAt = c.now()
	c.loaded = true
	c.lastErr = ""
	c.mu.Unlock()
	return c.Cached(), nil
}

// FetchReadme 按条目 ID 与版本拉取并缓存 README.md 文本。
func (c *Client) FetchReadme(ctx context.Context, e Entry) (string, error) {
	if c == nil {
		return "", errors.New("market: nil client")
	}
	if strings.TrimSpace(e.ReadmeURL) == "" {
		return "", nil
	}
	key := e.ID + "@" + e.Version
	c.mu.RLock()
	if cached, ok := c.readmeCache[key]; ok {
		c.mu.RUnlock()
		return cached, nil
	}
	c.mu.RUnlock()

	u, err := AllowedURLForBase(e.ReadmeURL, c.allowLoopback)
	if err != nil {
		return "", err
	}
	raw, err := c.fetchBytes(ctx, u, maxReadmeBytes, indexTimeout)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(string(raw))
	c.mu.Lock()
	if len(c.readmeCache) >= maxCacheEntries {
		clear(c.readmeCache)
	}
	c.readmeCache[key] = text
	c.mu.Unlock()
	return text, nil
}

// FetchIcon 拉取并验证条目 PNG 图标字节（带容量有界缓存与 in-flight 去重防并发风暴）。
func (c *Client) FetchIcon(ctx context.Context, e Entry) ([]byte, error) {
	if c == nil || strings.TrimSpace(e.IconURL) == "" {
		return nil, nil
	}
	c.mu.Lock()
	if cached, ok := c.iconCache[e.IconURL]; ok {
		c.mu.Unlock()
		return cached, nil
	}
	if fl, inFlight := c.iconFlights[e.IconURL]; inFlight {
		c.mu.Unlock()
		select {
		case <-fl.done:
			return fl.raw, fl.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	fl := &iconFlight{done: make(chan struct{})}
	c.iconFlights[e.IconURL] = fl
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.iconFlights, e.IconURL)
		c.mu.Unlock()
		close(fl.done)
	}()

	u, err := AllowedURLForBase(e.IconURL, c.allowLoopback)
	if err != nil {
		fl.err = err
		return nil, err
	}
	raw, err := c.fetchBytes(ctx, u, maxIconBytes, indexTimeout)
	if err != nil {
		fl.err = err
		return nil, err
	}
	if len(raw) <= len(pngSignature) || !bytes.Equal(raw[:len(pngSignature)], pngSignature) {
		fl.err = errors.New("market: icon is not a valid PNG")
		return nil, fl.err
	}
	c.mu.Lock()
	if len(c.iconCache) >= maxCacheEntries {
		clear(c.iconCache)
	}
	c.iconCache[e.IconURL] = raw
	c.mu.Unlock()
	fl.raw = raw
	return raw, nil
}

// FetchIcons 并发（上限 8 路）预取一批市场条目的有效 PNG 图标字节，单条失败静默跳过不影响其余条目。
func (c *Client) FetchIcons(ctx context.Context, entries []Entry) map[string][]byte {
	if c == nil || len(entries) == 0 {
		return nil
	}
	unique := make([]Entry, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		u := strings.TrimSpace(e.IconURL)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		unique = append(unique, e)
	}
	if len(unique) == 0 {
		return nil
	}
	out := make(map[string][]byte, len(unique))
	var mu sync.Mutex
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, entry := range unique {
		e := entry
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			if raw, err := c.FetchIcon(ctx, e); err == nil && len(raw) > 0 {
				mu.Lock()
				out[e.IconURL] = raw
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}

func (c *Client) setError(msg string) {
	c.mu.Lock()
	c.lastErr = msg
	c.mu.Unlock()
}

func (c *Client) fetchBytes(ctx context.Context, target *url.URL, limit int64, timeout time.Duration) ([]byte, error) {
	if _, err := AllowedURL(target.String()); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("market: %s HTTP %d", target.Path, resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return nil, fmt.Errorf("market: %s exceeds limit (%d > %d)", target.Path, resp.ContentLength, limit)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("market: %s exceeds limit (%d bytes)", target.Path, limit)
	}
	return raw, nil
}
