// page_render.go 实现 web_fetch 的浏览器渲染降级：每次用一次性的临时会话打开单个公网页面并提取正文，
// 遇到需要登录的页面返回 websearch.ErrSignInRequired，不去借用户的登录状态。
package search

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/kit/browserdata"
	"plume/internal/core/agent/runtime/websearch"
)

const (
	renderPageScript = "window.__plumeExtractArticle ? window.__plumeExtractArticle(160000) : ''"
	// signInTextMaxRunes 以内的正文加上可见的密码框才算登录页，避免误伤页头带登录框的普通网页。
	signInTextMaxRunes = 600
)

var (
	signInHostLabels = []string{"login", "signin", "accounts", "passport", "sso", "auth"}
	signInPathWords  = []string{"login", "signin", "sign-in", "sign_in", "logon", "sso", "authwall"}
)

type articleEvalPayload struct {
	Ready       bool                    `json:"ready"`
	ReadyState  string                  `json:"readyState"`
	URL         string                  `json:"url"`
	Title       string                  `json:"title"`
	HTML        string                  `json:"html"`
	Text        string                  `json:"text"`
	WallSignals browserdata.WallSignals `json:"wallSignals"`
}

// RenderPage 通过后台原生 WebView 渲染单个公网页面并提取主文档 HTML，供 web_fetch 降级使用。
// 页面不带任何登录状态，返回、取消或超时后随临时会话一起销毁。
func (r *Runner) RenderPage(ctx context.Context, targetURL string) (websearch.RenderedPage, error) {
	if !r.Available() {
		return websearch.RenderedPage{}, errors.New("browser renderer unavailable")
	}
	if _, ok := publicWebHost(targetURL); !ok {
		return websearch.RenderedPage{}, errors.New("Refused: browser renderer only allows public http/https URLs")
	}

	slot, err := r.acquireAndLoad(ctx, targetURL, &slotNavPolicy{allowAnyPublic: true}, true)
	if err != nil {
		return websearch.RenderedPage{}, err
	}
	defer r.releaseSlot(slot)

	sampler := &articleSampler{requestedURL: targetURL}
	page, err := pollSlotEval(ctx, slot, articleExtractMaxWait, renderPageScript, sampler.inspect, sampler.onTimeout)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && isSignInPage(sampler.last, targetURL) {
			return websearch.RenderedPage{}, websearch.ErrSignInRequired
		}
		return websearch.RenderedPage{}, err
	}
	if !r.landedOnPublicHost(ctx, page.URL) {
		return websearch.RenderedPage{}, errors.New("Refused: page ended up on a private network address")
	}
	return page, nil
}

// articleSampler 承载一次网页抓取的取样状态。
type articleSampler struct {
	requestedURL string
	last         articleEvalPayload
	stable       int
}

func (s *articleSampler) inspect(raw string, finishedOnce, loading bool) (websearch.RenderedPage, bool, error) {
	var parsed articleEvalPayload
	if json.Unmarshal([]byte(raw), &parsed) != nil || webpage.IsBlankOrUncommittedURL(parsed.URL) {
		return websearch.RenderedPage{}, false, nil
	}
	s.last = parsed
	wall := browserdata.DetectWall(parsed.WallSignals)
	if wall.Wall == browserdata.WallVerification {
		return websearch.RenderedPage{}, true, fmt.Errorf("target page requires %s (%s)", wall.Wall, wall.Reason)
	}
	signIn := isSignInPage(parsed, s.requestedURL)
	if !signIn && parsed.Ready && len(strings.TrimSpace(parsed.Text)) >= 80 {
		return buildRenderedPage(parsed, s.requestedURL), true, nil
	}
	// 正文可能还在加载，要等页面稳定后才断定它是空页面或登录页。
	if finishedOnce && parsed.ReadyState == "complete" && !loading {
		s.stable++
		if s.stable >= 5 {
			if signIn {
				return websearch.RenderedPage{}, true, websearch.ErrSignInRequired
			}
			return buildRenderedPage(parsed, s.requestedURL), true, nil
		}
	}
	return websearch.RenderedPage{}, false, nil
}

func (s *articleSampler) onTimeout() (websearch.RenderedPage, bool) {
	if strings.TrimSpace(s.last.Text) == "" || isSignInPage(s.last, s.requestedURL) {
		return websearch.RenderedPage{}, false
	}
	return buildRenderedPage(s.last, s.requestedURL), true
}

// isSignInPage 判断渲染出来的是不是登录页：要么被带到了登录地址，要么正文很短又有可见的密码框或验证码框。
func isSignInPage(p articleEvalPayload, requestedURL string) bool {
	if looksLikeSignInURL(p.URL) && !looksLikeSignInURL(requestedURL) {
		return true
	}
	return utf8.RuneCountInString(p.Text) < signInTextMaxRunes &&
		browserdata.DetectWall(p.WallSignals).Wall == browserdata.WallSignIn
}

func looksLikeSignInURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	label, _, _ := strings.Cut(strings.ToLower(u.Hostname()), ".")
	if slices.Contains(signInHostLabels, label) {
		return true
	}
	// 单页应用常把页面地址放在 # 后面，一并看。
	route, _, _ := strings.Cut(u.Fragment, "?")
	for seg := range strings.SplitSeq(strings.ToLower(u.Path+"/"+route), "/") {
		if slices.Contains(signInPathWords, strings.TrimSuffix(seg, path.Ext(seg))) {
			return true
		}
	}
	return false
}

func buildRenderedPage(p articleEvalPayload, fallbackURL string) websearch.RenderedPage {
	finalURL := cmp.Or(strings.TrimSpace(p.URL), strings.TrimSpace(fallbackURL))
	if strings.TrimSpace(p.HTML) != "" {
		return websearch.RenderedPage{
			URL: finalURL, Title: strings.TrimSpace(p.Title), Text: p.HTML,
			IsHTML: true, ContentType: "text/html; charset=utf-8",
		}
	}
	return websearch.RenderedPage{
		URL: finalURL, Title: strings.TrimSpace(p.Title), Text: strings.TrimSpace(p.Text),
		IsHTML: false, ContentType: "text/plain; charset=utf-8",
	}
}
