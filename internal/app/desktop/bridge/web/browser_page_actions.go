// browser_page_actions.go 承载内置浏览器页面 Agent 模式、锁态遮罩推送、
// 快照读取、交互动作执行、截图、稳定等待（QuickProbe/快照轮询）与导航收敛辅助。
package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"runtime"
	"strings"
	"time"

	webpage "plume/internal/app/desktop/bridge/web/page"
)

func (p *browserPage) SetAgentMode(agentActive bool) {
	prev := p.loadState()
	if prev.agentMode == agentActive && prev.agentModeSynced {
		return
	}
	p.updateState(func(s *browserPageState) { s.agentMode = agentActive })
	pg := p.activePage()
	if pg == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	code := fmt.Sprintf("window.__plumeBrowserSetMode && window.__plumeBrowserSetMode(%t)", agentActive)
	if _, err := pg.EvalContext(ctx, code); err == nil {
		p.updateState(func(s *browserPageState) {
			if s.agentMode == agentActive {
				s.agentModeSynced = true
			}
		})
	}
}

func (p *browserPage) SyncAgentLock(st AgentLockState) {
	if p == nil {
		return
	}
	p.updateState(func(s *browserPageState) { s.lockState = st })
	p.pushLockOverlayAsync(st)
}

func (p *browserPage) pushLockOverlayAsync(st AgentLockState) {
	if p.IsClosed() {
		return
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return
	}
	code := "window.__plumeBrowserSetLock && window.__plumeBrowserSetLock(" + string(raw) + ")"
	p.lockPushPending.Store(&code)
	p.pumpLockPush()
}

func (p *browserPage) ReadSnapshot(ctx context.Context, req PageReadRequest) (PageSnapshot, error) {
	selJSON, _ := json.Marshal(req.Selector)
	code := fmt.Sprintf("window.__plumeReadSnapshot ? window.__plumeReadSnapshot(%s, %d, %d) : ''", string(selJSON), req.Offset, req.MaxChars)
	var parsed struct {
		PageSnapshot
		WallSignals WallSignals `json:"wallSignals"`
	}
	ok, err := p.evalJSON(ctx, code, &parsed)
	if err != nil {
		return PageSnapshot{}, err
	}
	if !ok {
		return PageSnapshot{URL: p.URL()}, nil
	}
	snap := parsed.PageSnapshot
	snap.WallSignals = parsed.WallSignals
	if strings.HasPrefix(snap.URL, webpage.LocalScheme+"://") || webpage.IsBlankOrUncommittedURL(snap.URL) {
		snap.URL = p.URL()
		return snap, nil
	}
	p.handleRouteUpdate(snap.URL, snap.Title, nil, nil)
	return snap, nil
}

func (p *browserPage) Act(ctx context.Context, req ActRequest) (ActOutcome, error) {
	pg := p.wv.Page()
	if pg == nil {
		return ActOutcome{}, webpage.ErrDriverUnavailable
	}
	switch req.Action {
	case "back", "forward":
		forward := req.Action == "forward"
		if (forward && pg.CanGoForward()) || (!forward && pg.CanGoBack()) {
			p.updateState(func(s *browserPageState) { s.loading = true })
		}
		if forward {
			pg.GoForward()
		} else {
			pg.GoBack()
		}
		return ActOutcome{OK: true, Message: "navigated " + req.Action, Dialogs: p.drainDialogs(ctx)}, nil
	case "reload":
		if p.IsCrashed() {
			p.RecoverCrash()
			return ActOutcome{OK: true, Message: "recovered", Dialogs: p.drainDialogs(ctx)}, nil
		}
		p.updateState(func(s *browserPageState) { s.loading = true })
		pg.Reload()
		return ActOutcome{OK: true, Message: "reloaded", Dialogs: p.drainDialogs(ctx)}, nil
	case "wait":
		d := time.Duration(req.WaitMs) * time.Millisecond
		if d <= 0 {
			d = 300 * time.Millisecond
		}
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ActOutcome{}, ctx.Err()
		case <-t.C:
			return ActOutcome{OK: true, Message: "waited", Dialogs: p.drainDialogs(ctx)}, nil
		}
	}
	argJSON, _ := json.Marshal(req)
	var out ActOutcome
	ok, err := p.evalJSON(ctx, "window.__plumeAct ? window.__plumeAct("+string(argJSON)+") : ''", &out)
	if err != nil {
		return ActOutcome{}, err
	}
	if !ok {
		return ActOutcome{OK: false, Message: "preload bridge unavailable"}, nil
	}
	if blocked := p.popBlockedNavigation(); blocked != "" {
		return ActOutcome{OK: false, Message: blocked}, nil
	}
	p.syncPageRoute(pg, "")
	p.wakeRouteSync()
	return out, nil
}

func (p *browserPage) Screenshot(ctx context.Context) (ScreenshotResult, error) {
	captureFn := p.captureFn
	if captureFn == nil {
		if p.wv == nil || p.wv.IsDestroyed() {
			return ScreenshotResult{}, errors.New("browser: webview destroyed")
		}
		captureFn = p.wv.CapturePage
	}
	timeout, hiddenWin := p.screenshotTimeout(runtime.GOOS)
	var raw []byte
	var err error
	for attempt := 0; attempt <= emptyScreenshotMaxRetries; attempt++ {
		raw, err = p.captureGate.Run(ctx, timeout, captureFn)
		if err != nil {
			if hiddenWin && (errors.Is(err, webpage.ErrCaptureTimeout) || errors.Is(err, webpage.ErrCaptureBusy)) {
				return ScreenshotResult{}, errors.New("browser screenshot timed out: tab is hidden on Windows")
			}
			return ScreenshotResult{}, err
		}
		if len(raw) > 0 {
			break
		}
		if attempt == emptyScreenshotMaxRetries {
			return ScreenshotResult{}, errors.New("browser screenshot returned empty image (0 bytes): target tab surface has not finished painting")
		}
		p.notifyUI()
		ticker := time.NewTicker(emptyScreenshotRetryStep)
		select {
		case <-ctx.Done():
			ticker.Stop()
			return ScreenshotResult{}, ctx.Err()
		case <-ticker.C:
			ticker.Stop()
		}
	}
	w, h := 0, 0
	if cfg, cErr := png.DecodeConfig(bytes.NewReader(raw)); cErr == nil {
		w, h = cfg.Width, cfg.Height
	}
	return ScreenshotResult{PNG: raw, Width: w, Height: h, URL: p.URL(), Title: p.Title()}, nil
}

// pumpLockPush 以纯无锁 latest-wins 单通道泵向 WebView 推送锁态，防止多 Agent 高频更新堆积后台协程与 IPC 队列。
func (p *browserPage) pumpLockPush() {
	if !p.lockPushBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		for {
			next := p.lockPushPending.Swap(nil)
			if next == nil {
				// 先释放再复查，接住最后一次取空后因忙碌而未能启动推送的写入。
				p.lockPushBusy.Store(false)
				if p.lockPushPending.Load() == nil || !p.lockPushBusy.CompareAndSwap(false, true) {
					return
				}
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			// 页面关闭或导航可打断本次推送，加载完成会重新同步当前锁态。
			_, _ = p.eval(ctx, *next)
			cancel()
		}
	}()
}

func (p *browserPage) screenshotTimeout(goos string) (time.Duration, bool) {
	if goos == "windows" && !p.mounted.Load() && !p.offscreenMount.Load() {
		return hiddenWinScreenshotTimeout, true
	}
	return visibleScreenshotTimeout, false
}

func (p *browserPage) evalAsyncWithTimeout(code string, timeout time.Duration) {
	pg := p.activePage()
	if pg == nil {
		return
	}
	go func() {
		if p.activePage() == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_, _ = pg.EvalContext(ctx, code)
	}()
}

func (p *browserPage) eval(ctx context.Context, code string) (any, error) {
	if p.IsClosed() {
		return nil, webpage.ErrDriverUnavailable
	}
	fn := p.evalFn
	if fn == nil {
		pg := p.activePage()
		if pg == nil {
			return nil, webpage.ErrDriverUnavailable
		}
		fn = pg.EvalContext
	}
	return fn(ctx, code)
}

func (p *browserPage) evalJSON(ctx context.Context, code string, dst any) (bool, error) {
	val, err := p.eval(ctx, code)
	if err != nil {
		return false, err
	}
	raw, _ := val.(string)
	if strings.TrimSpace(raw) == "" {
		return false, nil
	}
	return true, json.Unmarshal([]byte(raw), dst)
}

func (p *browserPage) drainDialogs(ctx context.Context) []DialogRecord {
	var out []DialogRecord
	if ok, err := p.evalJSON(ctx, "window.__plumeDrainDialogs ? window.__plumeDrainDialogs() : ''", &out); err != nil || !ok {
		return nil
	}
	return out
}

func waitStableWithQuickProbe(ctx context.Context, h BrowserPageHandle, qp QuickProbePage, maxWait time.Duration) (PageSnapshot, error) {
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	// 自适应轮询节拍（80ms -> 100ms -> 140ms -> 180ms），兼顾快速加载响应与多 Agent 并发低负载。
	intervals := []time.Duration{80 * time.Millisecond, 100 * time.Millisecond, 140 * time.Millisecond, 180 * time.Millisecond}
	step := 0
	var lastSig string
	stableHits := 0
	checkProbe := func() bool {
		probe, ok := qp.ProbeStable(ctx)
		if !ok {
			lastSig = ""
			stableHits = 0
			return false
		}
		sig := fmt.Sprintf("%s|%s|%d|%d", probe.Title, probe.ReadyState, probe.BodyKids, probe.TextLen)
		hasContent := probe.TextLen > 0 || probe.BodyKids > 0 || hasRealPageTitle(probe.Title, probe.URL)
		ready := !h.IsLoading() && (probe.ReadyState == "complete" || probe.ReadyState == "interactive")
		if ready && sig == lastSig && hasContent {
			stableHits++
			return stableHits >= 2
		}
		lastSig = sig
		stableHits = 0
		return false
	}
	if checkProbe() {
		return h.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
	}
	for {
		delay := intervals[min(step, len(intervals)-1)]
		step++
		waitTimer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			waitTimer.Stop()
			return PageSnapshot{}, ctx.Err()
		case <-deadline.C:
			waitTimer.Stop()
			return h.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
		case <-waitTimer.C:
			if checkProbe() {
				return h.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
			}
		}
	}
}

func waitStableBySnapshot(ctx context.Context, h BrowserPageHandle, maxWait time.Duration) (PageSnapshot, error) {
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()

	var (
		lastSnap         PageSnapshot
		collectedDialogs []DialogRecord
		lastSig          string
		stableHits       int
	)
	attachDialogs := func(snap PageSnapshot) PageSnapshot {
		if len(collectedDialogs) > 0 {
			snap.Dialogs = append([]DialogRecord(nil), collectedDialogs...)
		}
		return snap
	}
	sample := func() (PageSnapshot, bool, error) {
		snap, err := h.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
		if err != nil {
			return PageSnapshot{}, false, err
		}
		if len(snap.Dialogs) > 0 {
			collectedDialogs = append(collectedDialogs, snap.Dialogs...)
		}
		lastSnap = attachDialogs(snap)
		sig := fmt.Sprintf("%s|%d|%d", snap.Title, snap.TotalChars, len(snap.Elements))
		hasRealContent := snap.TotalChars > 0 || len(snap.Elements) > 0 || hasRealPageTitle(snap.Title, snap.URL)
		if !h.IsLoading() && sig == lastSig && hasRealContent {
			stableHits++
			if stableHits >= 2 {
				return lastSnap, true, nil
			}
		} else {
			lastSig = sig
			stableHits = 0
		}
		return lastSnap, false, nil
	}
	if snap, done, err := sample(); err != nil {
		return PageSnapshot{}, err
	} else if done {
		return snap, nil
	}
	for {
		select {
		case <-ctx.Done():
			return attachDialogs(lastSnap), ctx.Err()
		case <-deadline.C:
			return attachDialogs(lastSnap), nil
		case <-ticker.C:
			if snap, done, err := sample(); err != nil {
				return attachDialogs(lastSnap), err
			} else if done {
				return snap, nil
			}
		}
	}
}

func hasRealPageTitle(title, rawURL string) bool {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return false
	}
	_, origin, host, ok := webpage.NormalizeOrigin(rawURL)
	if !ok {
		return true
	}
	return !strings.EqualFold(trimmed, origin) && !strings.EqualFold(trimmed, host) && !strings.EqualFold(trimmed, rawURL)
}

// RunWaitForCondition 按 50ms 周期轮询条件是否就绪（支持 ctx 随时取消）。
func RunWaitForCondition(ctx context.Context, h BrowserPageHandle, req ActRequest) (ActOutcome, error) {
	if req.Selector == "" && req.Ref == "" && strings.TrimSpace(req.Text) == "" {
		return ActOutcome{OK: false, Message: "wait_for requires ref, selector, or text"}, nil
	}
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = time.Duration(DefaultWaitForTimeoutMs) * time.Millisecond
	}
	if timeout > time.Duration(MaxWaitForTimeoutMs)*time.Millisecond {
		timeout = time.Duration(MaxWaitForTimeoutMs) * time.Millisecond
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	lastOut, err := h.Act(ctx, req)
	if err != nil || lastOut.OK {
		return lastOut, err
	}
	for {
		select {
		case <-ctx.Done():
			return ActOutcome{}, ctx.Err()
		case <-deadline.C:
			msg := lastOut.Message
			if msg == "" {
				msg = fmt.Sprintf("wait_for timed out after %dms", timeout.Milliseconds())
			}
			return ActOutcome{OK: false, Message: msg, Dialogs: lastOut.Dialogs}, nil
		case <-ticker.C:
			out, pollErr := h.Act(ctx, req)
			if pollErr != nil {
				return ActOutcome{}, pollErr
			}
			lastOut = out
			if out.OK {
				return out, nil
			}
		}
	}
}

// SettleNavigationAfterAct 在导航类动作或触发换页的交互后等待页面稳定。
func SettleNavigationAfterAct(
	ctx context.Context, mgr *BrowserManager, h BrowserPageHandle,
	action, beforeURL string, mayNavigate bool,
) (PageSnapshot, bool, error) {
	if mgr == nil || h == nil {
		return PageSnapshot{}, false, nil
	}
	needsSettle := action == "back" || action == "forward" || action == "reload"
	if !needsSettle && (action == "click" || action == "press") {
		needsSettle = h.IsLoading() || strings.TrimSpace(h.URL()) != strings.TrimSpace(beforeURL)
		if !needsSettle && mayNavigate {
			needsSettle = probeAsyncNavigationStart(ctx, h, beforeURL)
		}
	}
	if !needsSettle {
		return PageSnapshot{}, false, nil
	}
	snap, err := mgr.WaitStable(ctx, h, time.Duration(DefaultStableWaitMs)*time.Millisecond)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return snap, true, err
	}
	return snap, true, nil
}

func probeAsyncNavigationStart(ctx context.Context, h BrowserPageHandle, beforeURL string) bool {
	if _, isVisual := h.(AgentLockSyncPage); !isVisual {
		return false
	}
	trimmedBefore := strings.TrimSpace(beforeURL)
	deadline := time.NewTimer(45 * time.Millisecond)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return h.IsLoading() || strings.TrimSpace(h.URL()) != trimmedBefore
		case <-ticker.C:
			if h.IsLoading() || strings.TrimSpace(h.URL()) != trimmedBefore {
				return true
			}
		}
	}
}

// PaceBatchVisualStep 在真实 WebView 的多步动作间插入可取消的视觉节拍，不拖慢无头测试。
func PaceBatchVisualStep(ctx context.Context, h BrowserPageHandle, curAction, nextAction string) error {
	if _, isVisual := h.(AgentLockSyncPage); !isVisual {
		return nil
	}
	if curAction == "read" || curAction == "wait" || curAction == "wait_for" || nextAction == "read" {
		return nil
	}
	t := time.NewTimer(210 * time.Millisecond)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
