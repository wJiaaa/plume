// preload.go 嵌入内置浏览器的全帧 Preload JS 垫片与 SERP/文章提取脚本，
// 并提供后台搜索槽的 URL 构造、安全导航校验与文章载荷归一化纯辅助函数。
package browser

import (
	"context"
	_ "embed"
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/core/agent/runtime/websearch"
	domain "plume/internal/plugin/builtin/web/browser"
)

//go:embed preload_overlay.js
var browserPreloadOverlayJS string

//go:embed preload.js
var browserPreloadJS string

//go:embed serp_extract.js
var browserSERPExtractJS string

// PreloadScript 返回注入 PageOptions.PreloadScript（配合 PreloadAllFrames: true）的脚本文本。
func PreloadScript() string {
	return browserPreloadOverlayJS + "\n" + browserPreloadJS
}

// SearchPreloadScript 返回后台搜索与渲染兜底 WebView 专用的 Preload 脚本文本（含 SERP 与正文提取器）。
func SearchPreloadScript() string {
	return browserPreloadOverlayJS + "\n" + browserPreloadJS + "\n" + browserSERPExtractJS
}

type slotNavPolicy struct {
	allowAnyPublic bool
	engineID       string
	origin         string
}

type searchSlot struct {
	wv           *mygo.WebView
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

func isBlankOrUncommittedURL(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	return low == "" || low == "about:blank" || low == "about:srcdoc"
}

type serpEvalPayload struct {
	Stale       bool                     `json:"stale"`
	Ready       bool                     `json:"ready"`
	ReadyState  string                   `json:"readyState"`
	Engine      string                   `json:"engine"`
	URL         string                   `json:"url"`
	Title       string                   `json:"title"`
	Answer      string                   `json:"answer"`
	Sources     []websearch.SearchSource `json:"sources"`
	WallSignals domain.WallSignals       `json:"wallSignals"`
}

type articleEvalPayload struct {
	Stale       bool               `json:"stale"`
	Ready       bool               `json:"ready"`
	ReadyState  string             `json:"readyState"`
	URL         string             `json:"url"`
	Title       string             `json:"title"`
	HTML        string             `json:"html"`
	Text        string             `json:"text"`
	WallSignals domain.WallSignals `json:"wallSignals"`
}

func buildAgentSearchURL(st domain.Settings, query, topic string) string {
	norm := st.Normalize()
	if norm.SearchEngine == "bing" && websearch.NormalizeSearchTopic(topic) == websearch.TopicNews {
		return "https://www.bing.com/news/search?q=" + url.QueryEscape(strings.TrimSpace(query))
	}
	return norm.SearchURL(query)
}

func allowSearchSlotNavigation(pol *slotNavPolicy, rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	lower := strings.ToLower(trimmed)
	if trimmed == "" || lower == "about:blank" || lower == "about:srcdoc" {
		return true
	}
	scheme, _, host, ok := domain.NormalizeOrigin(trimmed)
	if !ok || (scheme != "http" && scheme != "https") || domain.IsPrivateOrLoopbackHost(host) {
		return false
	}
	if pol == nil || pol.allowAnyPublic {
		return true
	}
	return isAllowedEngineHost(pol.engineID, pol.origin, host)
}

func isAllowedEngineHost(engineID, configuredOrigin, host string) bool {
	switch strings.ToLower(strings.TrimSpace(engineID)) {
	case "bing":
		return host == "bing.com" || strings.HasSuffix(host, ".bing.com") || strings.HasSuffix(host, ".microsoft.com")
	case "google":
		return strings.Contains(host, ".google.") || strings.HasPrefix(host, "google.") || strings.HasSuffix(host, ".gstatic.com")
	case "duckduckgo":
		return host == "duckduckgo.com" || strings.HasSuffix(host, ".duckduckgo.com")
	case "baidu":
		return host == "baidu.com" || strings.HasSuffix(host, ".baidu.com")
	default:
		_, _, cfgHost, ok := domain.NormalizeOrigin(configuredOrigin)
		return ok && strings.TrimPrefix(host, "www.") == strings.TrimPrefix(cfgHost, "www.")
	}
}

func buildRenderedPage(p articleEvalPayload, fallbackURL string) websearch.RenderedPage {
	finalURL := firstNonEmptyString(p.URL, fallbackURL)
	if strings.TrimSpace(p.HTML) != "" {
		return websearch.RenderedPage{
			URL:         finalURL,
			Title:       strings.TrimSpace(p.Title),
			Text:        p.HTML,
			IsHTML:      true,
			ContentType: "text/html; charset=utf-8",
		}
	}
	return websearch.RenderedPage{
		URL:         finalURL,
		Title:       strings.TrimSpace(p.Title),
		Text:        strings.TrimSpace(p.Text),
		IsHTML:      false,
		ContentType: "text/plain; charset=utf-8",
	}
}

func drainNotify(ch chan struct{}) {
	select {
	case <-ch:
	default:
	}
}

func firstNonEmptyString(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}

func pollSlotEval[T any](
	ctx context.Context,
	slot *searchSlot,
	maxWait time.Duration,
	evalCode string,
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
		// 严格等待本次目标导航真正 commit（OnDidNavigate），物理杜绝复用槽读取上一页残留 DOM。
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
