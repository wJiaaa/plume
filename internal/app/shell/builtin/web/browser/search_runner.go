// search_runner.go 实现后台常驻 WebView 搜索池（WebViewSearchRunner），
// 同时满足 websearch.BrowserSearchBackend（免配置默认必应搜索）与 websearch.BrowserPageRenderer（web_fetch 403/SPA 渲染兜底）。
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/core/agent/runtime/websearch"
	domain "plume/internal/plugin/builtin/web/browser"
)

const (
	maxSearchSlots        = 2
	searchSlotIdleTTL     = 3 * time.Minute
	searchPollInterval    = 150 * time.Millisecond
	searchExtractMaxWait  = 12 * time.Second
	articleExtractMaxWait = 12 * time.Second
)

// WebViewSearchRunner 管理最多 2 个后台隐藏 WebView 槽位，执行免配置真实浏览器搜索与动态页渲染降级。
// 内部采用纯无锁有界通道池与原子状态，零 sync.Mutex 满足 internal/app 并发架构红线。
type WebViewSearchRunner struct {
	plugin     *Plugin
	sem        chan struct{}
	pool       chan *searchSlot
	closed     atomic.Bool
	reapCancel atomic.Pointer[context.CancelFunc]
	reapOnce   sync.Once
}

// NewWebViewSearchRunner 创建绑定到指定内置浏览器插件的后台搜索执行器。
func NewWebViewSearchRunner(p *Plugin) *WebViewSearchRunner {
	return &WebViewSearchRunner{
		plugin: p,
		sem:    make(chan struct{}, maxSearchSlots),
		pool:   make(chan *searchSlot, maxSearchSlots),
	}
}

// Available 报告原生 WebView 与主窗口工厂是否可用（无头单测环境自动返回 false，回落纯 Go 后端）。
func (r *WebViewSearchRunner) Available() bool {
	if r == nil || r.plugin == nil || !r.plugin.enabled.Load() || !mygo.WebViewAvailable() || r.closed.Load() {
		return false
	}
	return r.plugin.driver != nil && r.plugin.driver.resolveFactory("") != nil
}

// EngineName 返回当前内置浏览器配置生效的搜索引擎显示名称（默认 "Bing"）。
func (r *WebViewSearchRunner) EngineName() string {
	if r == nil || r.plugin == nil || r.plugin.settings == nil {
		return "Bing"
	}
	return searchEngineLabel(r.plugin.settings.Get().SearchEngine)
}

// Close 停止空闲清理协程并销毁全部后台搜索 WebView 槽位。
func (r *WebViewSearchRunner) Close() {
	if r == nil {
		return
	}
	r.closed.Store(true)
	if ptr := r.reapCancel.Swap(nil); ptr != nil && *ptr != nil {
		(*ptr)()
	}
	for {
		select {
		case sl := <-r.pool:
			sl.destroy()
		default:
			return
		}
	}
}

// Search 通过后台原生 WebView 打开搜索引擎结果页（默认必应）并结构化提取即时卡片与自然结果。
func (r *WebViewSearchRunner) Search(ctx context.Context, req websearch.SearchRequest) (websearch.SearchResult, error) {
	if !r.Available() {
		return websearch.SearchResult{}, &websearch.SearchError{
			Code:    websearch.ErrCodeProviderUnavailable,
			Message: "内置浏览器搜索在当前环境不可用",
		}
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return websearch.SearchResult{}, &websearch.SearchError{Code: websearch.ErrCodeProviderError, Message: "`query` is required."}
	}

	st := r.plugin.settings.Get()
	engineID := st.SearchEngine
	searchURL := buildAgentSearchURL(st, query, req.Topic)

	slot, err := r.acquireAndLoad(ctx, searchURL, &slotNavPolicy{allowAnyPublic: false, engineID: engineID})
	if err != nil {
		return websearch.SearchResult{}, err
	}
	defer r.releaseSlot(slot)

	maxRes := req.MaxResults
	if maxRes <= 0 {
		maxRes = websearch.DefaultMaxResults
	}
	engJSON, _ := json.Marshal(engineID)
	evalCode := fmt.Sprintf("window.__plumeExtractSERP ? window.__plumeExtractSERP(%s, %d) : ''", string(engJSON), maxRes)

	var last serpEvalPayload
	emptyComplete := 0
	return pollSlotEval(ctx, slot, searchExtractMaxWait, evalCode, func(raw string, finishedOnce, loading bool) (websearch.SearchResult, bool, error) {
		var parsed serpEvalPayload
		if json.Unmarshal([]byte(raw), &parsed) != nil {
			return websearch.SearchResult{}, false, nil
		}
		last = parsed
		if parsed.Stale || isBlankOrUncommittedURL(parsed.URL) {
			return websearch.SearchResult{}, false, nil
		}
		if wall := domain.DetectWall(parsed.WallSignals); wall.Wall != domain.WallNone {
			r.handoffVerificationToPanel(firstNonEmptyString(parsed.URL, searchURL))
			return websearch.SearchResult{}, true, &websearch.SearchError{
				Code:    websearch.ErrCodeRateLimited,
				Message: fmt.Sprintf("搜索引擎触发了人机验证（%s），已在右侧内置浏览器为你打开验证页，请完成验证后重试。", firstNonEmptyString(wall.Provider, "Verification")),
			}
		}
		if len(parsed.Sources) > 0 || strings.TrimSpace(parsed.Answer) != "" {
			return websearch.SearchResult{Content: strings.TrimSpace(parsed.Answer), Sources: parsed.Sources}, true, nil
		}
		if finishedOnce && parsed.ReadyState == "complete" && !loading {
			emptyComplete++
			if emptyComplete >= 4 {
				return websearch.SearchResult{}, true, nil
			}
		}
		return websearch.SearchResult{}, false, nil
	}, func() (websearch.SearchResult, bool) {
		if !last.Stale && (len(last.Sources) > 0 || strings.TrimSpace(last.Answer) != "") {
			return websearch.SearchResult{Content: strings.TrimSpace(last.Answer), Sources: last.Sources}, true
		}
		return websearch.SearchResult{}, false
	})
}

// RenderPage 通过后台原生 WebView 渲染单个公网页面并提取主文档 HTML，供 web_fetch 遇 403/SPA 时降级使用。
func (r *WebViewSearchRunner) RenderPage(ctx context.Context, targetURL string) (websearch.RenderedPage, error) {
	if !r.Available() {
		return websearch.RenderedPage{}, errors.New("browser renderer unavailable")
	}
	scheme, _, host, ok := domain.NormalizeOrigin(targetURL)
	if !ok || (scheme != "http" && scheme != "https") || domain.IsPrivateOrLoopbackHost(host) {
		return websearch.RenderedPage{}, errors.New("Refused: browser renderer only allows public http/https URLs")
	}

	slot, err := r.acquireAndLoad(ctx, targetURL, &slotNavPolicy{allowAnyPublic: true})
	if err != nil {
		return websearch.RenderedPage{}, err
	}
	defer r.releaseSlot(slot)

	var last articleEvalPayload
	completeEmpty := 0
	return pollSlotEval(ctx, slot, articleExtractMaxWait, "window.__plumeExtractArticle ? window.__plumeExtractArticle(160000) : ''", func(raw string, finishedOnce, loading bool) (websearch.RenderedPage, bool, error) {
		var parsed articleEvalPayload
		if json.Unmarshal([]byte(raw), &parsed) != nil || parsed.Stale || isBlankOrUncommittedURL(parsed.URL) {
			return websearch.RenderedPage{}, false, nil
		}
		last = parsed
		if wall := domain.DetectWall(parsed.WallSignals); wall.Wall != domain.WallNone {
			return websearch.RenderedPage{}, true, fmt.Errorf("target page requires %s (%s)", wall.Wall, wall.Reason)
		}
		if parsed.Ready && len(strings.TrimSpace(parsed.Text)) >= 80 {
			return buildRenderedPage(parsed, targetURL), true, nil
		}
		if finishedOnce && parsed.ReadyState == "complete" && !loading {
			completeEmpty++
			if completeEmpty >= 5 {
				return buildRenderedPage(parsed, targetURL), true, nil
			}
		}
		return websearch.RenderedPage{}, false, nil
	}, func() (websearch.RenderedPage, bool) {
		if strings.TrimSpace(last.Text) != "" {
			return buildRenderedPage(last, targetURL), true
		}
		return websearch.RenderedPage{}, false
	})
}

func (r *WebViewSearchRunner) acquireAndLoad(ctx context.Context, targetURL string, pol *slotNavPolicy) (*searchSlot, error) {
	slot, err := r.acquireSlot(ctx)
	if err != nil {
		return nil, err
	}
	if pol != nil && pol.origin == "" {
		_, pol.origin, _, _ = domain.NormalizeOrigin(targetURL)
	}
	slot.navPol.Store(pol)
	drainNotify(slot.finishCh)
	pg := slot.wv.Page()
	if pg == nil {
		slot.broken.Store(true)
		r.releaseSlot(slot)
		return nil, errors.New("browser search page unavailable")
	}
	// 递增目标导航世代号；OnDidNavigate 仅在本次导航真正提交非空白文档后同步 committedSeq，彻底隔离跨页旧 DOM。
	slot.targetSeq.Add(1)
	if lerr := pg.LoadURL(targetURL); lerr != nil {
		slot.broken.Store(true)
		r.releaseSlot(slot)
		return nil, lerr
	}
	return slot, nil
}

func (r *WebViewSearchRunner) acquireSlot(ctx context.Context) (*searchSlot, error) {
	select {
	case r.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	r.ensureReaper()

	if r.closed.Load() {
		<-r.sem
		return nil, errors.New("browser search runner closed")
	}
	for {
		select {
		case cand := <-r.pool:
			if cand != nil && !cand.broken.Load() && cand.wv != nil && !cand.wv.IsDestroyed() {
				return cand, nil
			}
			cand.destroy()
		default:
			created, err := r.createSlot()
			if err != nil {
				<-r.sem
				return nil, err
			}
			return created, nil
		}
	}
}

func (r *WebViewSearchRunner) releaseSlot(slot *searchSlot) {
	defer func() { <-r.sem }()
	if slot == nil {
		return
	}
	slot.lastUsed = time.Now()
	if r.closed.Load() || slot.broken.Load() || slot.wv == nil || slot.wv.IsDestroyed() {
		slot.destroy()
		return
	}
	select {
	case r.pool <- slot:
		// 并发 Close 可能恰好刚置位，回查避免槽位泄漏。
		if r.closed.Load() {
			for {
				select {
				case sl := <-r.pool:
					sl.destroy()
				default:
					return
				}
			}
		}
	default:
		slot.destroy()
	}
}

func (r *WebViewSearchRunner) createSlot() (*searchSlot, error) {
	factory := r.plugin.driver.resolveFactory("")
	if factory == nil {
		return nil, domain.ErrDriverUnavailable
	}
	wv, err := factory(mygo.WebViewOptions{
		URL: "about:blank",
		Page: mygo.PageOptions{
			Session:          r.plugin.driver.Session(),
			Untrusted:        true,
			DevTools:         mygo.DevToolsDisabled,
			PreloadScript:    SearchPreloadScript(),
			PreloadAllFrames: true,
		},
	})
	if err != nil || wv == nil {
		return nil, domain.ErrDriverUnavailable
	}
	slot := &searchSlot{
		wv:       wv,
		finishCh: make(chan struct{}, 1),
		lastUsed: time.Now(),
	}
	if pg := wv.Page(); pg != nil {
		pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
		pg.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
		slot.offs = append(slot.offs,
			pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
				if e != nil && !allowSearchSlotNavigation(slot.navPol.Load(), e.URL) {
					e.PreventDefault()
				}
			}),
			pg.OnDidNavigate(func(u string) {
				if !isBlankOrUncommittedURL(u) {
					slot.committedSeq.Store(slot.targetSeq.Load())
				}
			}),
			pg.OnDidFinishLoad(func() {
				if cur := pg.URL(); !isBlankOrUncommittedURL(cur) {
					slot.committedSeq.Store(slot.targetSeq.Load())
				}
				select {
				case slot.finishCh <- struct{}{}:
				default:
				}
			}),
			pg.OnRenderProcessGone(func(_ string) {
				slot.broken.Store(true)
			}),
		)
	}
	return slot, nil
}

func (r *WebViewSearchRunner) ensureReaper() {
	r.reapOnce.Do(func() {
		ctx, cancel := context.WithCancel(r.plugin.lifeCtx())
		if r.closed.Load() {
			cancel()
			return
		}
		r.reapCancel.Store(&cancel)
		if r.closed.Load() {
			if ptr := r.reapCancel.Swap(nil); ptr != nil && *ptr != nil {
				(*ptr)()
			}
			return
		}

		go func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case now := <-ticker.C:
					r.evictIdleSlots(now)
				}
			}
		}()
	})
}

func (r *WebViewSearchRunner) evictIdleSlots(now time.Time) {
	n := len(r.pool)
	for range n {
		select {
		case sl := <-r.pool:
			if sl == nil || r.closed.Load() || sl.broken.Load() || now.Sub(sl.lastUsed) >= searchSlotIdleTTL {
				sl.destroy()
				continue
			}
			select {
			case r.pool <- sl:
			default:
				sl.destroy()
			}
		default:
			return
		}
	}
}

func (r *WebViewSearchRunner) handoffVerificationToPanel(rawURL string) {
	if r.plugin == nil || r.plugin.app == nil || r.plugin.app.RT == nil || !r.plugin.app.RT.HasDispatch() || strings.TrimSpace(rawURL) == "" {
		return
	}
	r.plugin.app.RT.PostUI(func() {
		sid := r.plugin.app.ActiveSessionID()
		_ = r.plugin.OpenURLInPanel(sid, rawURL, false)
	})
}
