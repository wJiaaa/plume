// runner.go 实现零互斥锁、同时最多 2 个后台 WebView 的 Runner：搜索槽复用内置浏览器的共用会话，
// 归还时回到空白页；网页抓取用一次性的临时会话（见 page_render.go），用完即销毁。
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent/runtime/websearch"
)

const (
	maxSearchSlots        = 2
	searchSlotIdleTTL     = 3 * time.Minute
	searchPollInterval    = 150 * time.Millisecond
	searchExtractMaxWait  = 12 * time.Second
	articleExtractMaxWait = 12 * time.Second
)

// Deps 显式注入桌面 WebView 宿主能力，使后台搜索池与上层 Service 保持单向解耦。
type Deps struct {
	LifeCtx               context.Context
	IsClosed              func() bool
	GetSettings           func() browserdata.BrowserSettings
	ResolveWebViewFactory func() webpage.WebViewFactory
	BrowserSession        func() *mygo.Session
	EnsureProtocols       func()
	UserAgentSuffix       func() string
	PreloadScript         func() string
	PostUI                func(func())
	ActiveSessionID       func() string
	OnOpenVerificationTab func(sessionID string, target webpage.ResolvedTarget)
	// LookupIP 解析网页最终停留的主机，为空时用系统解析。
	LookupIP func(ctx context.Context, network, host string) ([]netip.Addr, error)
}

type searchSlot struct {
	wv           *mygo.WebView
	disposable   bool
	finishCh     chan struct{}
	offs         []func()
	broken       atomic.Bool
	navPol       atomic.Pointer[slotNavPolicy]
	targetSeq    atomic.Uint64
	committedSeq atomic.Uint64
	lastUsed     time.Time
}

func (s *searchSlot) destroy() {
	if s == nil {
		return
	}
	for _, off := range s.offs {
		if off != nil {
			off()
		}
	}
	s.offs = nil
	if s.wv != nil && !s.wv.IsDestroyed() {
		s.wv.Destroy()
	}
	s.wv = nil
}

// blank 让槽位回到空白页，上一页的脚本不再在后台跑，也不会被下一次搜索读到；页面已不可用时返回 false。
func (s *searchSlot) blank() bool {
	if s.wv == nil || s.wv.IsDestroyed() {
		return false
	}
	pg := s.wv.Page()
	return pg != nil && pg.LoadURL("about:blank") == nil
}

// Runner 管理同时最多 2 个后台隐藏 WebView，执行免配置真实浏览器搜索与动态页渲染降级。
type Runner struct {
	deps       Deps
	sem        chan struct{}
	pool       chan *searchSlot
	enabled    atomic.Bool
	closed     atomic.Bool
	reapCancel atomic.Pointer[context.CancelFunc]
	reapOnce   sync.Once
}

var (
	_ websearch.BrowserSearchBackend = (*Runner)(nil)
	_ websearch.BrowserPageRenderer  = (*Runner)(nil)
)

// NewRunner 创建绑定到桌面 WebView 宿主回调的后台搜索执行器。
func NewRunner(deps Deps) *Runner {
	r := &Runner{
		deps: deps,
		sem:  make(chan struct{}, maxSearchSlots),
		pool: make(chan *searchSlot, maxSearchSlots),
	}
	r.enabled.Store(true)
	return r
}

// SetEnabled 动态启停后台 WebView 搜索与渲染兜底能力。
func (r *Runner) SetEnabled(v bool) {
	if r != nil {
		r.enabled.Store(v)
	}
}

func (r *Runner) hostClosed() bool {
	return r == nil || r.closed.Load() || (r.deps.IsClosed != nil && r.deps.IsClosed())
}

func (r *Runner) settings() browserdata.BrowserSettings {
	if r == nil || r.deps.GetSettings == nil {
		return browserdata.DefaultBrowserSettings()
	}
	return r.deps.GetSettings()
}

// Available 报告原生 WebView 与主窗口工厂是否可用（无头单测环境自动返回 false）。
func (r *Runner) Available() bool {
	if r == nil || r.hostClosed() || !r.enabled.Load() || !mygo.WebViewAvailable() {
		return false
	}
	return r.resolveFactory() != nil
}

// EngineID 返回当前内置浏览器配置生效的稳定搜索引擎标识（默认 "bing"）。
func (r *Runner) EngineID() string {
	if r == nil || r.deps.GetSettings == nil {
		return browserdata.DefaultSearchEngineID
	}
	id := strings.TrimSpace(r.deps.GetSettings().SearchEngine)
	if id == "" {
		return browserdata.DefaultSearchEngineID
	}
	return id
}

// EngineName 返回当前内置浏览器配置生效的搜索引擎显示名称（优先匹配具名自定义引擎，默认 "Bing"）。
func (r *Runner) EngineName() string {
	if r == nil || r.deps.GetSettings == nil {
		return "Bing"
	}
	st := r.deps.GetSettings()
	for _, c := range st.CustomSearchEngines {
		if c.ID == st.SearchEngine {
			if name := strings.TrimSpace(c.Name); name != "" {
				return name
			}
			return "Custom URL"
		}
	}
	return browserdata.SearchEngineLabel(st.SearchEngine)
}

// Close 停止空闲清理协程并销毁全部后台搜索 WebView 槽位。
func (r *Runner) Close() {
	if r == nil {
		return
	}
	r.closed.Store(true)
	if ptr := r.reapCancel.Swap(nil); ptr != nil && *ptr != nil {
		(*ptr)()
	}
	r.drainPool()
}

func (r *Runner) drainPool() {
	for {
		select {
		case sl := <-r.pool:
			sl.destroy()
		default:
			return
		}
	}
}

// Search 通过后台原生 WebView 打开搜索引擎结果页并结构化提取即时卡片与自然结果。
func (r *Runner) Search(ctx context.Context, req websearch.SearchRequest) (websearch.SearchResult, error) {
	if !r.Available() {
		return websearch.SearchResult{}, &websearch.SearchError{
			Code:    websearch.ErrCodeProviderUnavailable,
			Message: "内置浏览器搜索在当前环境不可用",
		}
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return websearch.SearchResult{}, &websearch.SearchError{
			Code:    websearch.ErrCodeProviderError,
			Message: "`query` is required.",
		}
	}

	st := r.settings()
	engineID := st.SearchEngine
	searchURL := buildAgentSearchURL(st, query, req.Topic)

	pol := &slotNavPolicy{allowAnyPublic: false, engineID: engineID}
	slot, err := r.acquireAndLoad(ctx, searchURL, pol, false)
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

	sampler := &serpSampler{pol: pol, query: query, onWall: func(wallURL string) {
		if allowSearchSlotNavigation(pol, wallURL) {
			r.handoffVerificationToPanel(wallURL)
		}
	}}
	return pollSlotEval(ctx, slot, searchExtractMaxWait, evalCode, sampler.inspect, sampler.onTimeout)
}

func (r *Runner) resolveFactory() webpage.WebViewFactory {
	if r == nil || r.deps.ResolveWebViewFactory == nil {
		return nil
	}
	return r.deps.ResolveWebViewFactory()
}

func (r *Runner) acquireAndLoad(ctx context.Context, targetURL string, pol *slotNavPolicy, disposable bool) (*searchSlot, error) {
	slot, err := r.acquireSlot(ctx, disposable)
	if err != nil {
		return nil, err
	}
	if pol != nil && pol.origin == "" {
		_, pol.origin, _, _ = webpage.NormalizeOrigin(targetURL)
	}
	slot.navPol.Store(pol)
	drainNotify(slot.finishCh)
	pg := slot.wv.Page()
	if pg == nil {
		slot.broken.Store(true)
		r.releaseSlot(slot)
		return nil, errors.New("browser search page unavailable")
	}
	slot.targetSeq.Add(1)
	if lerr := pg.LoadURL(targetURL); lerr != nil {
		slot.broken.Store(true)
		r.releaseSlot(slot)
		return nil, lerr
	}
	return slot, nil
}

func (r *Runner) acquireSlot(ctx context.Context, disposable bool) (*searchSlot, error) {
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
	if disposable {
		r.evictForDisposable()
		return r.createAcquiredSlot(true)
	}
	for {
		select {
		case cand := <-r.pool:
			if cand != nil && !cand.broken.Load() && cand.wv != nil && !cand.wv.IsDestroyed() {
				return cand, nil
			}
			cand.destroy()
		default:
			return r.createAcquiredSlot(false)
		}
	}
}

// createAcquiredSlot 在已占到名额后建页，失败时让出名额。
func (r *Runner) createAcquiredSlot(disposable bool) (*searchSlot, error) {
	slot, err := r.createSlot(disposable)
	if err != nil {
		<-r.sem
		return nil, err
	}
	return slot, nil
}

// evictForDisposable 给一次性页面腾位置：它不复用空闲的搜索槽，不腾的话同时存活的后台页面会超过上限。
func (r *Runner) evictForDisposable() {
	for len(r.sem)+len(r.pool) > maxSearchSlots {
		select {
		case idle := <-r.pool:
			idle.destroy()
		default:
			return
		}
	}
}

func (r *Runner) releaseSlot(slot *searchSlot) {
	defer func() { <-r.sem }()
	if slot == nil {
		return
	}
	slot.lastUsed = time.Now()
	if slot.disposable || r.closed.Load() || slot.broken.Load() || !slot.blank() {
		slot.destroy()
		return
	}
	select {
	case r.pool <- slot:
		if r.closed.Load() {
			r.drainPool()
		}
	default:
		slot.destroy()
	}
}

func (r *Runner) createSlot(disposable bool) (*searchSlot, error) {
	if r.deps.EnsureProtocols != nil {
		r.deps.EnsureProtocols()
	}
	factory := r.resolveFactory()
	if factory == nil {
		return nil, webpage.ErrDriverUnavailable
	}
	var sess *mygo.Session
	switch {
	case disposable:
		// 抓取不经用户同意，所以绝不带上内置浏览器的登录状态；临时会话的数据随页面销毁一起清掉。
		sess = mygo.NewEphemeralSession()
	case r.deps.BrowserSession != nil:
		// 用户过完人机验证后，搜索要靠同一份 Cookie 才能继续。
		sess = r.deps.BrowserSession()
	}
	var uaSuffix, preload string
	if r.deps.UserAgentSuffix != nil {
		uaSuffix = r.deps.UserAgentSuffix()
	}
	if r.deps.PreloadScript != nil {
		preload = r.deps.PreloadScript()
	}
	wv, err := factory(mygo.WebViewOptions{
		URL: "about:blank",
		Page: mygo.PageOptions{
			Session:          sess,
			Untrusted:        true,
			DevTools:         mygo.DevToolsDisabled,
			UserAgentSuffix:  uaSuffix,
			PreloadScript:    preload,
			PreloadAllFrames: true,
		},
	})
	if err != nil || wv == nil {
		return nil, webpage.ErrDriverUnavailable
	}
	slot := &searchSlot{wv: wv, disposable: disposable, finishCh: make(chan struct{}, 1), lastUsed: time.Now()}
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
				if !webpage.IsBlankOrUncommittedURL(u) {
					slot.committedSeq.Store(slot.targetSeq.Load())
				}
			}),
			pg.OnDidFinishLoad(func() {
				if cur := pg.URL(); !webpage.IsBlankOrUncommittedURL(cur) {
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

func (r *Runner) ensureReaper() {
	r.reapOnce.Do(func() {
		baseCtx := context.Background()
		if r.deps.LifeCtx != nil {
			baseCtx = r.deps.LifeCtx
		}
		ctx, cancel := context.WithCancel(baseCtx)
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

func (r *Runner) evictIdleSlots(now time.Time) {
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

func (r *Runner) handoffVerificationToPanel(rawURL string) {
	if r == nil || r.deps.PostUI == nil || r.deps.OnOpenVerificationTab == nil || r.deps.ActiveSessionID == nil {
		return
	}
	target, err := webpage.ResolveTarget(rawURL, webpage.PolicyOptions{})
	if err != nil || target.Kind != webpage.TargetHTTP {
		return
	}
	r.deps.PostUI(func() {
		if r.hostClosed() || !r.enabled.Load() {
			return
		}
		// ActiveSessionID 须在主线程读 state.App；交由权威面板控制器确定租约与目标表面并在后台建页。
		sid := strings.TrimSpace(r.deps.ActiveSessionID())
		r.deps.OnOpenVerificationTab(sid, target)
	})
}

func buildAgentSearchURL(st browserdata.BrowserSettings, query, topic string) string {
	norm := st.Normalize()
	if norm.SearchEngine == "bing" && websearch.NormalizeSearchTopic(topic) == websearch.TopicNews {
		return "https://www.bing.com/news/search?q=" + url.QueryEscape(strings.TrimSpace(query))
	}
	return norm.SearchURL(query)
}

func drainNotify(ch chan struct{}) {
	select {
	case <-ch:
	default:
	}
}

func pollSlotEval[T any](
	ctx context.Context, slot *searchSlot, maxWait time.Duration, evalCode string,
	inspect func(raw string, finishedOnce, loading bool) (T, bool, error),
	onTimeout func() (T, bool),
) (T, error) {
	var zero T
	waitCtx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()
	ticker := time.NewTicker(searchPollInterval)
	defer ticker.Stop()

	finishedOnce := false
	sample := func() (T, bool, error) {
		if slot.committedSeq.Load() != slot.targetSeq.Load() {
			return zero, false, nil
		}
		pg := slot.wv.Page()
		if pg == nil {
			slot.broken.Store(true)
			return zero, true, errors.New("search webview closed")
		}
		val, err := pg.EvalContext(waitCtx, evalCode)
		if err != nil {
			return zero, false, nil
		}
		raw, _ := val.(string)
		if strings.TrimSpace(raw) == "" {
			return zero, false, nil
		}
		return inspect(raw, finishedOnce, pg.IsLoading())
	}
	for {
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return zero, ctx.Err()
			}
			if v, ok := onTimeout(); ok {
				return v, nil
			}
			return zero, context.DeadlineExceeded
		case <-slot.finishCh:
			finishedOnce = true
			if v, done, err := sample(); done {
				return v, err
			}
		case <-ticker.C:
			if v, done, err := sample(); done {
				return v, err
			}
		}
	}
}
