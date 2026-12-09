// inspect_card.go 实现浏览器元素检查提示条、已捕获元素摘要卡以及「交给 Agent」草稿回填
// （将页面地址、CSS 选择器、关键计算样式、HTML 片段及可选页面截图写入当前会话草稿，绝不自动发送）。
package browser

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type browserPanelSnap struct {
	tabs                              []domain.TabInfo
	activeTab                         *domain.TabInfo
	handle                            domain.PageHandle
	curURL, curTitle                  string
	curVP                             domain.ViewportSpec
	canBack, canFwd, loading, crashed bool
	wv                                *mygo.WebView
}

func locFn(c *ui.Context, fn func(locales.Messages) string) func() string {
	return func() string { return fn(locales.In(c.Locale())) }
}

func locNow(c *ui.Context) locales.Messages { return locales.In(ui.Untrack(c.Locale)) }

func (p *Plugin) samplePanelSnap(c *ui.Context, sid string, shown bool) *browserPanelSnap {
	tabs := p.mgr.ListTabs(sid)
	var activeTab *domain.TabInfo
	for i := range tabs {
		if tabs[i].ActiveForUser {
			t := tabs[i]
			activeTab = &t
			break
		}
	}
	if activeTab == nil && len(tabs) > 0 {
		t := tabs[0]
		activeTab = &t
	}
	var handle domain.PageHandle
	if activeTab != nil {
		if activeTab.Loaded {
			handle = p.mgr.HandleByID(sid, activeTab.ID)
		} else if shown {
			if updated, h, err := p.mgr.ResolveHandle(p.lifeCtx(), sid, activeTab.ID, false); err == nil {
				activeTab = &updated
				handle = h
			}
		}
	}
	if handle != nil {
		p.pollInspectCaptureDeferred(c, sid, handle)
	}
	snap := &browserPanelSnap{tabs: tabs, activeTab: activeTab, handle: handle}
	if activeTab != nil {
		snap.curURL, snap.curTitle, snap.curVP, snap.loading = activeTab.URL, activeTab.Title, activeTab.Viewport, activeTab.Loading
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

// FormatInspectPrompt 把元素检查捕获结果格式化为清晰紧凑的 Markdown 上下文块。
func FormatInspectPrompt(cap *InspectCapture) string {
	if cap == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("请参考我在内置浏览器中选中的页面元素：\n")
	if cap.URL != "" {
		fmt.Fprintf(&b, "- 页面地址：%s\n", cap.URL)
	}
	if cap.Selector != "" {
		fmt.Fprintf(&b, "- CSS 选择器：`%s`\n", cap.Selector)
	}
	if len(cap.Styles) > 0 {
		keys := make([]string, 0, len(cap.Styles))
		for k := range cap.Styles {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		var pairs []string
		for _, k := range keys {
			if v := strings.TrimSpace(cap.Styles[k]); v != "" {
				pairs = append(pairs, fmt.Sprintf("%s: %s", k, v))
			}
		}
		if len(pairs) > 0 {
			fmt.Fprintf(&b, "- 计算样式：`%s`\n", strings.Join(pairs, "; "))
		}
	}
	if strings.TrimSpace(cap.OuterHTML) != "" {
		fmt.Fprintf(&b, "\n```html\n%s\n```\n", strings.TrimSpace(cap.OuterHTML))
	}
	return b.String()
}

// SetInspectCapture 注入一次捕获结果（供元素检查回调与无头 UI 回归单测共用）。
func (p *Plugin) SetInspectCapture(sessionID string, cap *InspectCapture) {
	p.inspectSession = sessionID
	p.inspectCard = cap
	p.inspectActive = false
	p.bumpInspect()
	p.requestRepaint()
}

func (p *Plugin) pollInspectCaptureDeferred(c *ui.Context, sessionID string, handle domain.PageHandle) {
	active := p.inspectActive && (p.inspectSession == "" || p.inspectSession == sessionID)
	if !active {
		return
	}
	mp, ok := handle.(*mygoPage)
	if !ok {
		return
	}
	if capData, found := mp.PopInspectCapture(p.lifeCtx()); found && capData != nil {
		if c != nil {
			c.Post(func() { p.SetInspectCapture(sessionID, capData) })
		} else {
			p.SetInspectCapture(sessionID, capData)
		}
	}
}

func (p *Plugin) buildInspectBar(
	r ui.Reader[theme.Palette],
	c *ui.Context,
	sessionID string,
	stateMemo *ui.Memo[*browserPanelSnap],
	notifVer *ui.Signal[uint64],
) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	barStyle := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.Background(cur.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(cur.LineSoft))
	})

	ui.DynamicOn(func() [2]uint64 {
		return [2]uint64{p.inspectRev.Get(), notifVer.Get()}
	}, func([2]uint64) {
		active := p.inspectActive
		card := p.inspectCard

		if active {
			ui.Row().Key("browser-inspect-banner-"+sessionID).Style(
				s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space8), s.Align(s.Center),
				barStyle,
			).Children(func() {
				ui.Icon(icons.Telescope).Style(s.Width(13.5), s.Height(13.5), s.TextColor(accent), s.NoShrink(true))
				ui.Text(func() string { return locales.In(c.Locale()).BrowserInspectActive() }).Style(
					s.FontSize(theme.FontCaption), s.TextColor(ink), s.Grow(1), s.MinWidth(0),
				)
				action.Button(action.ButtonSpec{
					Key:       "browser-inspect-cancel",
					LabelFunc: func() string { return locales.In(c.Locale()).BrowserInspectCancel() },
					Tone:      action.ToneGhost,
					Size:      action.SizeXS,
					OnClick:   func() { p.toggleInspectMode(sessionID, stateMemo.Peek().handle) },
				})
			})
			return
		}
		if card == nil {
			return
		}
		ui.Column().Key("browser-inspect-card-"+sessionID).Style(
			s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space6),
			barStyle,
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				display.Badge(display.BadgeSpec{
					Key: "browser-inspect-tag", Text: locales.In(ui.Untrack(c.Locale)).BrowserInspectTitle(), Tone: display.BadgeInfo,
				})
				ui.Text(card.Selector).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
					s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				action.Button(action.ButtonSpec{
					Key:       "browser-inspect-send",
					LabelFunc: func() string { return locales.In(c.Locale()).BrowserInspectSendToAgent() },
					Icon:      icons.Send,
					Tone:      action.TonePrimary,
					Size:      action.SizeXS,
					OnClick: func() {
						toast := locales.In(ui.Untrack(c.Locale)).BrowserInspectSentToast()
						p.SendInspectToDraft(sessionID, card, stateMemo.Peek().handle, toast)
					},
				})
				action.IconButton(action.IconSpec{
					Key:       "browser-inspect-dismiss",
					Icon:      icons.Close,
					LabelFunc: func() string { return locales.In(c.Locale()).BrowserInspectCancel() },
					Size:      theme.HeightXS,
					IconSize:  12,
					OnClick: func() {
						p.inspectCard = nil
						p.bumpInspect()
					},
				})
			})
			if snippet := strings.TrimSpace(card.OuterHTML); snippet != "" {
				if len(snippet) > 160 {
					snippet = snippet[:160] + "…"
				}
				ui.Text(snippet).Style(s.FontSize(theme.FontLabel), s.TextColor(inkMuted), s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	})
}

// SendInspectToDraft 将元素地址+选择器+样式+HTML 以及可选页面截图填入当前会话输入框草稿（绝不自动发送）。
func (p *Plugin) SendInspectToDraft(sessionID string, cap *InspectCapture, handle domain.PageHandle, toast string) {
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
	if handle != nil {
		if shot, err := handle.Screenshot(p.lifeCtx()); err == nil && len(shot.PNG) > 0 {
			if saved, sErr := saveInspectScreenshot(a.DataDir, shot.PNG); sErr == nil {
				att = &saved
			}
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
	entry := a.SessionUIEntryFor(sid)
	entry.Draft = d

	if mgr := a.EnsurePanes(); mgr != nil {
		if pane := mgr.PaneForSession(sid); pane != nil {
			pane.Composer.Input = d.Text
			pane.Composer.PendingDraft = d.Text
			pane.Composer.PendingDraftSet = true
			pane.Composer.PendingFocus = true
			pane.Composer.PendingFocusEnd = true
			if att != nil {
				pane.Composer.Attachments = append(pane.Composer.Attachments, *att)
			}
		}
	}
	if a.CurrentID == sid || sid == "" {
		a.Composer.Input = d.Text
		a.Composer.PendingDraft = d.Text
		a.Composer.PendingDraftSet = true
		a.Composer.PendingFocus = true
		a.Composer.PendingFocusEnd = true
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

// OpenOmniboxInPanel 将开始页搜索/网址输入解析为 URL 或搜索引擎查询，并在右侧内置浏览器面板打开。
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
	info, _, err := p.mgr.OpenTab(p.lifeCtx(), sid, target, true, false)
	if err != nil {
		return err
	}
	p.setAddrDraft(sid, info.URL)
	p.ensurePanelOpen(sid)
	p.bumpPanel()
	p.requestRepaint()
	return nil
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
		if wErr := os.WriteFile(full, pngBytes, 0o600); wErr != nil {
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
