// inspect_card.go 实现浏览器元素检查提示条、已捕获元素摘要卡以及「交给 Agent」草稿回填
// （将页面地址、CSS 选择器、关键计算样式、HTML 片段及可选页面截图写入当前会话草稿，绝不自动发送）。
package browser

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/atomicfile"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type browserPanelSnap struct {
	tabs                              []domain.TabInfo
	activeTab                         *domain.TabInfo
	handle                            domain.PageHandle
	curURL, curTitle                  string
	curVP                             domain.ViewportSpec
	agentLock                         domain.AgentLockState
	canBack, canFwd, loading, crashed bool
	wv                                *mygo.WebView
}

func locFn(fn func(locales.Messages) string) func() string {
	return func() string { return fn(locales.In(locales.ActiveLocale())) }
}

func locNow() locales.Messages { return locales.In(ui.Untrack(locales.ActiveLocale)) }

func (p *Plugin) samplePanelSnap(sid string, shown bool) *browserPanelSnap {
	tabs := p.mgr.ListTabs(sid)
	lock := p.mgr.AgentLock(sid)
	var activeTab *domain.TabInfo
	// Agent 独占操作锁定期间优先跟随展示 Agent 正在操作的标签页，让用户实时看到虚拟光标轨迹。
	if lock.Locked && lock.TabID != "" {
		for i := range tabs {
			if tabs[i].ID == lock.TabID {
				t := tabs[i]
				activeTab = &t
				break
			}
		}
	}
	if activeTab == nil {
		for i := range tabs {
			if tabs[i].ActiveForUser {
				t := tabs[i]
				activeTab = &t
				break
			}
		}
	}
	if activeTab == nil && len(tabs) > 0 {
		t := tabs[0]
		activeTab = &t
	}
	// 主线程视图构建体严禁同步调 ResolveHandle / 等待 <-tab.createDone（防 macOS onMain AB-BA 死锁）：
	// 已就绪直接渲染，创建中展示加载占位，休眠卸载态派发去重后台协程异步重载。
	var handle domain.PageHandle
	if activeTab != nil {
		if info, h, needsReload, ok := p.mgr.TryResolveHandle(sid, activeTab.ID); ok {
			activeTab = &info
			handle = h
			if needsReload && shown {
				p.scheduleTabReload(sid, info.ID)
			}
		}
	}
	snap := &browserPanelSnap{tabs: tabs, activeTab: activeTab, handle: handle, agentLock: lock}
	if activeTab != nil {
		snap.curURL = activeTab.URL
		snap.curTitle = activeTab.Title
		snap.curVP = activeTab.Viewport
		snap.loading = activeTab.Loading
	}
	if handle != nil {
		snap.canBack, snap.canFwd, snap.loading = handle.CanGoBack(), handle.CanGoForward(), handle.IsLoading()
		if mp, ok := handle.(*mygoPage); ok {
			snap.crashed = mp.IsCrashed()
			if wv := mp.WebView(); wv != nil && !wv.IsDestroyed() {
				snap.wv = wv
			}
		}
	}
	return snap
}

type pendingInspectHit struct {
	sessionID string
	capture   *InspectCapture
}

// SetInspectCapture 注入一次捕获结果（供元素检查回调与无头 UI 回归单测共用）。
func (p *Plugin) SetInspectCapture(sessionID string, cap *InspectCapture) {
	p.stopInspectPoller()
	p.inspectSession = sessionID
	p.inspectCard = cap
	p.inspectActive = false
	p.bumpInspect()
	p.requestRepaint()
}

func (p *Plugin) stopInspectPoller() {
	if p == nil {
		return
	}
	if prev := p.inspectCancel.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
}

func (p *Plugin) drainPendingInspect() {
	if p != nil {
		if hit := p.inspectResult.Swap(nil); hit != nil && hit.capture != nil {
			p.SetInspectCapture(hit.sessionID, hit.capture)
		}
	}
}

// startInspectPoller 在后台协程轮询页面捕获结果（零视图构建期同步 pg.Eval 重入），捕获或退出即回收协程。
func (p *Plugin) startInspectPoller(sessionID string, mp *mygoPage) {
	if p == nil || mp == nil || !p.enabled.Load() {
		return
	}
	p.stopInspectPoller()
	ctx, cancel := context.WithCancel(p.lifeCtx())
	p.inspectCancel.Store(&cancel)
	go func() {
		defer cancel()
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !p.enabled.Load() || ctx.Err() != nil {
					return
				}
				stepCtx, stepCancel := context.WithTimeout(ctx, time.Second)
				capData, found := mp.PopInspectCapture(stepCtx)
				stepCancel()
				if !found || capData == nil {
					continue
				}
				if p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
					p.app.RT.PostUI(func() { p.SetInspectCapture(sessionID, capData) })
				} else {
					p.inspectResult.Store(&pendingInspectHit{sessionID: sessionID, capture: capData})
					p.requestRepaint()
				}
				return
			}
		}
	}()
}

// buildInspectDockPill 在浏览器底部居中渲染极简圆角选取胶囊（单行元素摘要与清爽动作，零杂乱 HTML 源码块）。
func (p *Plugin) buildInspectDockPill(
	r ui.Reader[theme.Palette], sessionID string,
	stateMemo *ui.Memo[*browserPanelSnap],
	active bool, card *InspectCapture,
) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	pillStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(
			s.Radius(cur.RPill), s.Background(cur.Elevated),
			s.BorderWidth(1), s.BorderColor(cur.Line),
			theme.DialogShadowAttr(cur.DarkMix),
		)
	})

	if active {
		pill := ui.Row().Key("browser-inspect-banner-"+sessionID).Style(
			s.Height(34), s.MaxWidth(s.Percent(92)),
			s.Padding(0, theme.Space6, 0, theme.Space12), s.Gap(theme.Space8), s.Align(s.Center), pillStyle,
		)
		theme.ApplyMotion(pill, motion.ToastSpec())
		pill.Children(func() {
			ui.Icon(icons.Telescope).Style(s.Width(13.5), s.Height(13.5), s.TextColor(accent), s.NoShrink(true))
			ui.Text(locFn(locales.Messages.BrowserInspectActive)).Style(
				s.FontSize(theme.FontCaption), s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			action.IconButton(action.IconSpec{
				Key:        "browser-inspect-cancel",
				Icon:       icons.Close,
				Label:      locFn(locales.Messages.BrowserInspectCancel),
				Tooltip:    locFn(locales.Messages.BrowserInspectCancel),
				Size:       24,
				IconSize:   13,
				ShrinkZero: true,
				OnClick:    func() { p.toggleInspectMode(sessionID, stateMemo.Peek().handle) },
			})
		})
		return
	}
	if card == nil {
		return
	}

	dimText := formatInspectDimensions(card.Styles)
	pill := ui.Row().Key("browser-inspect-card-"+sessionID).Style(
		s.Height(36), s.MaxWidth(s.Percent(94)),
		s.Padding(0, theme.Space8, 0, theme.Space12), s.Gap(theme.Space8), s.Align(s.Center), pillStyle,
	)
	theme.ApplyMotion(pill, motion.ToastSpec())
	pill.Children(func() {
		ui.Icon(icons.Telescope).Style(s.Width(13), s.Height(13), s.TextColor(accent), s.NoShrink(true))
		ui.Text(firstNonEmptyString(strings.TrimSpace(card.Selector), strings.TrimSpace(card.Tag))).Style(
			s.Font("monospace"), s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
			s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)
		if dimText != "" {
			ui.Text(dimText).Style(
				s.Font("monospace"), s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.NoShrink(true),
			)
		}
		action.Button(action.ButtonSpec{
			Key:      "browser-inspect-send",
			Label:    locFn(locales.Messages.BrowserInspectSendToAgent),
			Icon:     icons.Send,
			IconSize: 11.5,
			Tone:     action.ToneAccent,
			Size:     action.SizeSM,
			Pill:     true,
			OnClick: func() {
				p.sendInspectFromUI(sessionID, card, stateMemo.Peek().handle, locNow().BrowserInspectSentToast())
			},
		})
		action.IconButton(action.IconSpec{
			Key:        "browser-inspect-dismiss",
			Icon:       icons.Close,
			Label:      locFn(locales.Messages.BrowserInspectCancel),
			Tooltip:    locFn(locales.Messages.BrowserInspectCancel),
			Size:       24,
			IconSize:   13,
			ShrinkZero: true,
			OnClick: func() {
				p.inspectCard = nil
				p.bumpInspect()
			},
		})
	})
}

func formatInspectDimensions(styles map[string]string) string {
	if len(styles) == 0 {
		return ""
	}
	w := strings.TrimSuffix(strings.TrimSpace(styles["width"]), "px")
	h := strings.TrimSuffix(strings.TrimSpace(styles["height"]), "px")
	if w == "" || h == "" || w == "0" || h == "0" {
		return ""
	}
	return w + "×" + h
}

// sendInspectFromUI 在主线程按钮点击时安全回填元素上下文；真实 *mygoPage 截图移入后台防 await 重入。
func (p *Plugin) sendInspectFromUI(sessionID string, cap *InspectCapture, handle domain.PageHandle, toast string) {
	if mp, ok := handle.(*mygoPage); ok && p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
		baseCtx := p.lifeCtx()
		go func() {
			if !p.enabled.Load() || baseCtx.Err() != nil {
				return
			}
			ctx, cancel := context.WithTimeout(baseCtx, 5*time.Second)
			defer cancel()
			var pngBytes []byte
			if shot, err := mp.Screenshot(ctx); err == nil && len(shot.PNG) > 0 {
				pngBytes = shot.PNG
			}
			p.app.RT.PostUI(func() {
				p.applyInspectDraft(sessionID, cap, pngBytes, toast)
			})
		}()
		return
	}
	p.SendInspectToDraft(sessionID, cap, handle, toast)
}

// SendInspectToDraft 将元素地址+选择器+样式+HTML 以及可选页面截图填入当前会话输入框草稿（绝不自动发送）。
func (p *Plugin) SendInspectToDraft(sessionID string, cap *InspectCapture, handle domain.PageHandle, toast string) {
	if p == nil || p.app == nil || cap == nil {
		return
	}
	var pngBytes []byte
	if handle != nil {
		ctx, cancel := context.WithTimeout(p.lifeCtx(), 5*time.Second)
		defer cancel()
		if shot, err := handle.Screenshot(ctx); err == nil && len(shot.PNG) > 0 {
			pngBytes = shot.PNG
		}
	}
	p.applyInspectDraft(sessionID, cap, pngBytes, toast)
}

func (p *Plugin) applyInspectDraft(sessionID string, cap *InspectCapture, pngBytes []byte, toast string) {
	if p == nil || p.app == nil || cap == nil {
		return
	}
	a := p.app
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = a.ActiveSessionID()
	}
	promptText := FormatInspectPrompt(cap)
	var att *state.PendingAttachment
	if len(pngBytes) > 0 {
		if saved, sErr := saveInspectScreenshot(a.DataDir, pngBytes); sErr == nil {
			att = &saved
		}
	}
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	d := a.Drafts[sid]
	if strings.TrimSpace(d.Text) != "" {
		d.Text = strings.TrimRight(d.Text, "\n") + "\n\n" + promptText
	} else {
		d.Text = promptText
	}
	if att != nil {
		d.Attachments = append(d.Attachments, *att)
	}
	a.Drafts[sid] = d
	a.SessionUIEntryFor(sid).Draft = d
	if mgr := a.EnsurePanes(); mgr != nil {
		if pane := mgr.PaneForSession(sid); pane != nil {
			pane.Composer.Input, pane.Composer.PendingDraft, pane.Composer.PendingDraftSet = d.Text, d.Text, true
			pane.Composer.PendingFocus, pane.Composer.PendingFocusEnd = true, true
			if att != nil {
				pane.Composer.Attachments = append(pane.Composer.Attachments, *att)
			}
		}
	}
	if a.CurrentID == sid || sid == "" {
		a.Composer.Input, a.Composer.PendingDraft, a.Composer.PendingDraftSet = d.Text, d.Text, true
		a.Composer.PendingFocus, a.Composer.PendingFocusEnd = true, true
		if att != nil {
			a.Composer.Attachments = append(a.Composer.Attachments, *att)
		}
	}
	if p.shellHost.PushDraftToSessionWindow != nil && sid != "" {
		p.shellHost.PushDraftToSessionWindow(sid, d.Text)
	}
	p.inspectCard = nil
	p.inspectActive = false
	a.Signals.Notify(kit.DomainComposer, kit.DomainPanel, kit.DomainOverlays)
	p.bumpInspect()
	if toast != "" {
		p.notifyToast(toast, false)
	}
}

// OpenOmniboxInPanel 将开始页搜索/网址输入解析为 URL 或搜索引擎查询，并在右侧内置浏览器面板打开（主线程零阻塞）。
func (p *Plugin) OpenOmniboxInPanel(sessionID, cwd, raw string) error {
	if p == nil || !p.enabled.Load() {
		return errors.New("browser: plugin disabled")
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}
	dataDir := ""
	if p.app != nil {
		if strings.TrimSpace(cwd) == "" {
			cwd = p.app.SessionCWD(sid)
		}
		dataDir = p.app.DataDir
	}
	target, err := domain.ResolveOmniboxInput(raw, p.settings.Get(), domain.PolicyOptions{CWD: cwd, DataDir: dataDir})
	if err != nil {
		return err
	}
	_, err = p.openTargetFromUI(sid, target, true, true)
	return err
}

// SessionTabLinks 返回当前会话在内置浏览器中已打开的网页链接列表，供开始页「链接」分区聚合。
func (p *Plugin) SessionTabLinks(sessionID string) []state.StartPaneLinkItem {
	if p == nil || !p.enabled.Load() || p.mgr == nil {
		return nil
	}
	tabs := p.mgr.ListTabs(strings.TrimSpace(sessionID))
	if len(tabs) == 0 {
		return nil
	}
	out := make([]state.StartPaneLinkItem, 0, len(tabs))
	for _, t := range tabs {
		if u := strings.TrimSpace(t.URL); u != "" {
			out = append(out, state.StartPaneLinkItem{Title: strings.TrimSpace(t.Title), URL: u})
		}
	}
	return out
}

func saveInspectScreenshot(dataDir string, pngBytes []byte) (state.PendingAttachment, error) {
	if strings.TrimSpace(dataDir) == "" {
		return state.PendingAttachment{}, fmt.Errorf("browser: dataDir unavailable")
	}
	sum := sha256.Sum256(pngBytes)
	rel := hex.EncodeToString(sum[:16]) + ".png"
	mediaDir := filepath.Join(dataDir, "session-media")
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		return state.PendingAttachment{}, err
	}
	full := filepath.Join(mediaDir, rel)
	if _, err := os.Stat(full); err != nil {
		if wErr := atomicfile.WritePrivate(full, pngBytes); wErr != nil {
			return state.PendingAttachment{}, wErr
		}
	}
	return state.PendingAttachment{
		Id:        "browser-inspect-" + rel[:8],
		Name:      "browser-element.png",
		Kind:      kit.AttachmentKindImage,
		Label:     "browser-element.png",
		IsImage:   true,
		MediaType: "image/png",
		MediaPath: rel,
	}, nil
}
