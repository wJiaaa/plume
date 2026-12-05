// mygo_page.go 实现单页 WebView 句柄 mygoPage：权限全拒、window.open 分流（后台标签 vs 挂主窗真弹窗）、
// 15s 崩溃自动重载 1 次、Windows 安全打开 DevTools、元素检查、DOM 快照、动作执行与截图。
package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	domain "plume/internal/plugin/builtin/web/browser"
)

const crashAutoReloadWindow = 15 * time.Second

type mygoPage struct {
	driver         *MyGoDriver
	sessionID      string
	tabID          string
	wv             *mygo.WebView
	policyOpts     domain.PolicyOptions
	mu             sync.Mutex
	lastURL        string
	lastTitle      string
	localToken     string
	agentMode      bool
	lastBlockedNav string
	crashed        bool
	lastCrashAt    time.Time
	inspectOn      bool
	offs           []func()
}

func (p *mygoPage) wireEvents() {
	pg := p.wv.Page()
	if pg == nil {
		return
	}
	// 所有 Web 权限一律拒绝（摄像头、麦克风、定位、通知等）。
	pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })

	// window.open 分流：无尺寸或 target=_blank 开后台标签；带尺寸开挂于主窗的受控真弹窗（Untrusted:true + 全拒权限 + 导航拦截）。
	pg.SetWindowOpenHandler(p.handleWindowOpen)

	p.offs = append(p.offs,
		pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
			if e == nil {
				return
			}
			allowed, reason := p.shouldAllowNavigation(e.URL)
			if !allowed {
				e.PreventDefault()
				if reason != "" {
					p.mu.Lock()
					p.lastBlockedNav = reason
					p.mu.Unlock()
					p.notifyUI()
				}
			}
		}),
		pg.OnDidNavigate(func(u string) {
			p.mu.Lock()
			if !strings.HasPrefix(u, domain.LocalScheme+"://") && u != "" {
				p.lastURL = u
			}
			p.crashed = false
			p.mu.Unlock()
			p.notifyUI()
		}),
		pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
			p.mu.Lock()
			if strings.TrimSpace(e.Title) != "" {
				p.lastTitle = strings.TrimSpace(e.Title)
			}
			p.mu.Unlock()
			p.notifyUI()
		}),
		pg.OnDidFinishLoad(func() { p.notifyUI() }),
		pg.OnRenderProcessGone(func(_ string) {
			now := time.Now()
			p.mu.Lock()
			canAutoReload := p.lastCrashAt.IsZero() || now.Sub(p.lastCrashAt) > crashAutoReloadWindow
			p.lastCrashAt = now
			if !canAutoReload {
				p.crashed = true
			}
			p.mu.Unlock()
			if canAutoReload {
				pg.Reload()
			}
			p.notifyUI()
		}),
	)
}

func (p *mygoPage) WebView() *mygo.WebView { return p.wv }

func (p *mygoPage) IsCrashed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.crashed
}

func (p *mygoPage) RecoverCrash() {
	p.mu.Lock()
	p.crashed = false
	p.mu.Unlock()
	if pg := p.wv.Page(); pg != nil {
		pg.Reload()
	}
	p.notifyUI()
}

func (p *mygoPage) ToggleDevTools() {
	pg := p.wv.Page()
	if pg == nil {
		return
	}
	// Windows WebView2 仅支持打开开发者工具，避免误调空关。
	if runtime.GOOS == "windows" {
		pg.OpenDevTools()
		return
	}
	pg.ToggleDevTools()
}

func (p *mygoPage) SetInspectMode(on bool) {
	p.mu.Lock()
	p.inspectOn = on
	p.mu.Unlock()
	if pg := p.wv.Page(); pg != nil {
		_, _ = pg.Eval(fmt.Sprintf("window.__plumeSetInspect && window.__plumeSetInspect(%t)", on))
	}
}

func (p *mygoPage) PopInspectCapture(ctx context.Context) (*InspectCapture, bool) {
	pg := p.wv.Page()
	if pg == nil {
		return nil, false
	}
	val, err := pg.EvalContext(ctx, "window.__plumePopInspect ? window.__plumePopInspect() : ''")
	if err != nil {
		return nil, false
	}
	raw, _ := val.(string)
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var capData InspectCapture
	if json.Unmarshal([]byte(raw), &capData) != nil {
		return nil, false
	}
	p.mu.Lock()
	p.inspectOn = false
	p.mu.Unlock()
	return &capData, true
}

func (p *mygoPage) popBlockedNavigation() string {
	p.mu.Lock()
	reason := p.lastBlockedNav
	p.lastBlockedNav = ""
	p.mu.Unlock()
	return reason
}

func (p *mygoPage) Load(_ context.Context, target domain.ResolvedTarget) error {
	pg := p.wv.Page()
	if pg == nil {
		return domain.ErrDriverUnavailable
	}
	p.mu.Lock()
	oldTok := p.localToken
	p.localToken = ""
	p.lastURL = target.URL
	p.lastBlockedNav = ""
	p.crashed = false
	var polOpts domain.PolicyOptions
	if p.driver != nil {
		polOpts = p.driver.policyOptionsFor(p.sessionID, target.AllowedRoots)
	} else {
		polOpts = p.policyOpts
		polOpts.ExtraRoots = append([]string(nil), target.AllowedRoots...)
	}
	p.policyOpts = polOpts
	p.mu.Unlock()
	if oldTok != "" {
		RevokeLocalHTMLToken(oldTok)
	}
	navURL := target.URL
	if target.Kind == domain.TargetLocalHTML && target.LocalPath != "" {
		tok, localURL := RegisterLocalHTMLForPage(target.LocalPath, p.sessionID, p.tabID, pg, polOpts)
		if tok == "" || localURL == "" {
			return domain.ErrInvalidLocalHTML
		}
		p.mu.Lock()
		p.localToken = tok
		p.mu.Unlock()
		navURL = localURL
	}
	return pg.LoadURL(navURL)
}

func (p *mygoPage) URL() string {
	p.mu.Lock()
	u := p.lastURL
	p.mu.Unlock()
	if pg := p.wv.Page(); pg != nil {
		if cur := pg.URL(); cur != "" && !strings.HasPrefix(cur, domain.LocalScheme+"://") {
			return cur
		}
	}
	return u
}

func (p *mygoPage) Title() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastTitle
}

func (p *mygoPage) IsLoading() bool {
	if pg := p.wv.Page(); pg != nil {
		return pg.IsLoading()
	}
	return false
}

func (p *mygoPage) CanGoBack() bool {
	if pg := p.wv.Page(); pg != nil {
		return pg.CanGoBack()
	}
	return false
}

func (p *mygoPage) CanGoForward() bool {
	if pg := p.wv.Page(); pg != nil {
		return pg.CanGoForward()
	}
	return false
}

func (p *mygoPage) SetAgentMode(agentActive bool) {
	p.mu.Lock()
	p.agentMode = agentActive
	p.mu.Unlock()
	if pg := p.wv.Page(); pg != nil {
		_, _ = pg.Eval(fmt.Sprintf("window.__plumeBrowserSetMode && window.__plumeBrowserSetMode(%t)", agentActive))
	}
}

func (p *mygoPage) ReadSnapshot(ctx context.Context, req domain.PageReadRequest) (domain.PageSnapshot, error) {
	pg := p.wv.Page()
	if pg == nil {
		return domain.PageSnapshot{}, domain.ErrDriverUnavailable
	}
	selJSON, _ := json.Marshal(req.Selector)
	code := fmt.Sprintf("window.__plumeReadSnapshot ? window.__plumeReadSnapshot(%s, %d, %d) : ''", string(selJSON), req.Offset, req.MaxChars)
	val, err := pg.EvalContext(ctx, code)
	if err != nil {
		return domain.PageSnapshot{}, err
	}
	raw, _ := val.(string)
	if strings.TrimSpace(raw) == "" {
		return domain.PageSnapshot{URL: p.URL(), Title: p.Title()}, nil
	}
	var parsed struct {
		domain.PageSnapshot
		WallSignals domain.WallSignals `json:"wallSignals"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return domain.PageSnapshot{}, err
	}
	snap := parsed.PageSnapshot
	snap.WallSignals = parsed.WallSignals
	if strings.HasPrefix(snap.URL, domain.LocalScheme+"://") {
		snap.URL = p.URL()
	}
	return snap, nil
}

func (p *mygoPage) Act(ctx context.Context, req domain.ActRequest) (domain.ActOutcome, error) {
	pg := p.wv.Page()
	if pg == nil {
		return domain.ActOutcome{}, domain.ErrDriverUnavailable
	}
	switch req.Action {
	case "back":
		pg.GoBack()
		return domain.ActOutcome{OK: true, Message: "navigated back"}, nil
	case "forward":
		pg.GoForward()
		return domain.ActOutcome{OK: true, Message: "navigated forward"}, nil
	case "reload":
		pg.Reload()
		return domain.ActOutcome{OK: true, Message: "reloaded"}, nil
	case "wait":
		d := time.Duration(req.WaitMs) * time.Millisecond
		if d <= 0 {
			d = 300 * time.Millisecond
		}
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return domain.ActOutcome{}, ctx.Err()
		case <-t.C:
			return domain.ActOutcome{OK: true, Message: "waited"}, nil
		}
	}
	argJSON, _ := json.Marshal(req)
	val, err := pg.EvalContext(ctx, "window.__plumeAct ? window.__plumeAct("+string(argJSON)+") : ''")
	if err != nil {
		return domain.ActOutcome{}, err
	}
	raw, _ := val.(string)
	if strings.TrimSpace(raw) == "" {
		return domain.ActOutcome{OK: false, Message: "preload bridge unavailable"}, nil
	}
	var out domain.ActOutcome
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return domain.ActOutcome{}, err
	}
	if blocked := p.popBlockedNavigation(); blocked != "" {
		return domain.ActOutcome{OK: false, Message: blocked}, nil
	}
	return out, nil
}

func (p *mygoPage) SetViewport(_ context.Context, vp domain.ViewportSpec) error {
	if pg := p.wv.Page(); pg != nil {
		pg.SetZoomFactor(vp.Zoom)
	}
	return nil
}

func (p *mygoPage) Screenshot(_ context.Context) (domain.ScreenshotResult, error) {
	if p.wv == nil || p.wv.IsDestroyed() {
		return domain.ScreenshotResult{}, errors.New("browser: webview destroyed")
	}
	raw, err := p.wv.CapturePage()
	if err != nil {
		return domain.ScreenshotResult{}, err
	}
	w, h := 0, 0
	if cfg, cErr := png.DecodeConfig(bytes.NewReader(raw)); cErr == nil {
		w, h = cfg.Width, cfg.Height
	}
	return domain.ScreenshotResult{PNG: raw, Width: w, Height: h, URL: p.URL(), Title: p.Title()}, nil
}

func (p *mygoPage) Close() {
	p.mu.Lock()
	tok := p.localToken
	p.localToken = ""
	p.mu.Unlock()
	if tok != "" {
		RevokeLocalHTMLToken(tok)
	}
	for _, off := range p.offs {
		if off != nil {
			off()
		}
	}
	p.offs = nil
	if p.wv != nil && !p.wv.IsDestroyed() {
		p.wv.Destroy()
	}
}

func (p *mygoPage) notifyUI() {
	if p.driver != nil && p.driver.onPageNote != nil {
		p.driver.onPageNote()
	}
}
