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
	"slices"
	"strings"
	"time"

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
	p.bumpPanel()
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

func (p *Plugin) buildInspectBar(
	pal theme.Palette,
	m locales.Messages,
	sessionID string,
	handle domain.PageHandle,
) {
	active := p.inspectActive
	card := p.inspectCard

	if active {
		ui.Row().Key("browser-inspect-banner-"+sessionID).Style(
			s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space8), s.Align(s.Center),
			s.Background(pal.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft),
		).Children(func() {
			ui.Icon(icons.Telescope).Style(s.Width(13.5), s.Height(13.5), s.TextColor(pal.Accent), s.NoShrink(true))
			ui.Text(m.BrowserInspectActive()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
			action.Button(pal, action.ButtonSpec{
				Key: "browser-inspect-cancel", Label: m.BrowserInspectCancel(),
				Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() { p.toggleInspectMode(sessionID, handle) },
			})
		})
		return
	}
	if card == nil {
		return
	}
	ui.Column().Key("browser-inspect-card-"+sessionID).Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space6),
		s.Background(pal.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			display.Badge(pal, display.BadgeSpec{Key: "browser-inspect-tag", Text: m.BrowserInspectTitle(), Tone: display.BadgeInfo})
			ui.Text(card.Selector).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
				s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
			action.Button(pal, action.ButtonSpec{
				Key: "browser-inspect-send", Label: m.BrowserInspectSendToAgent(),
				Icon: icons.Send, Tone: action.TonePrimary, Size: action.SizeXS,
				OnClick: func() {
					p.sendInspectFromUI(sessionID, card, handle, m.BrowserInspectSentToast())
				},
			})
			action.IconButton(pal, action.IconSpec{
				Key: "browser-inspect-dismiss", Icon: icons.Close, Label: m.BrowserInspectCancel(),
				Size: theme.HeightXS, IconSize: 12,
				OnClick: func() {
					p.inspectCard = nil
					p.bumpPanel()
				},
			})
		})
		if snippet := strings.TrimSpace(card.OuterHTML); snippet != "" {
			if len(snippet) > 160 {
				snippet = snippet[:160] + "…"
			}
			ui.Text(snippet).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkMuted), s.SingleLine(true), s.Ellipsis("…"))
		}
	})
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
	p.bumpPanel()
	if toast != "" {
		p.notifyToast(toast, false)
	}
}

func (p *Plugin) openTargetFromUI(sessionID string, target domain.ResolvedTarget, newTab bool, openPanel bool) (domain.TabInfo, error) {
	prep, err := p.mgr.PrepareOpenTab(sessionID, target, newTab, false)
	if err != nil {
		return domain.TabInfo{}, err
	}
	p.setAddrDraft(sessionID, prep.Info.URL)
	if openPanel {
		p.ensurePanelOpen(sessionID)
	}
	p.bumpPanel()
	p.requestRepaint()
	baseCtx := p.lifeCtx()
	go func() {
		if !p.enabled.Load() || baseCtx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(baseCtx, browserAsyncOpTimeout)
		defer cancel()
		if _, _, cErr := p.mgr.CompleteOpenTab(ctx, prep); cErr != nil && !errors.Is(cErr, context.Canceled) && !errors.Is(cErr, domain.ErrTabNotFound) && p.enabled.Load() && baseCtx.Err() == nil {
			p.notifyToast(cErr.Error(), true)
		}
		if p.enabled.Load() && baseCtx.Err() == nil {
			p.requestRepaint()
		}
	}()
	return prep.Info, nil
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
