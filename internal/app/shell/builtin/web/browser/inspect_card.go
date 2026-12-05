// inspect_card.go 实现浏览器元素检查提示条、已捕获元素摘要卡以及「交给 Agent」草稿回填
// （将页面地址、CSS 选择器、关键计算样式、HTML 片段及可选页面截图写入当前会话草稿，绝不自动发送）。
package browser

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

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

// SetInspectCapture 注入一次捕获结果（供元素检查回调与无头 UI 回归单测共用）。
func (p *Plugin) SetInspectCapture(sessionID string, cap *InspectCapture) {
	p.uiMu.Lock()
	p.inspectSession = sessionID
	p.inspectCard = cap
	p.inspectActive = false
	p.uiMu.Unlock()
	p.requestRepaint()
}

func (p *Plugin) pollInspectCapture(sessionID string, handle domain.PageHandle) {
	p.uiMu.Lock()
	active := p.inspectActive && (p.inspectSession == "" || p.inspectSession == sessionID)
	p.uiMu.Unlock()
	if !active {
		return
	}
	mp, ok := handle.(*mygoPage)
	if !ok {
		return
	}
	if capData, found := mp.PopInspectCapture(p.lifeCtx()); found && capData != nil {
		p.SetInspectCapture(sessionID, capData)
	}
}

func (p *Plugin) buildInspectBar(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	sessionID string,
	handle domain.PageHandle,
) {
	p.uiMu.Lock()
	active := p.inspectActive
	card := p.inspectCard
	p.uiMu.Unlock()

	if active {
		ui.Row(c.Key("browser-inspect-banner-"+sessionID)).FillWidth().
			Padding(theme.Space6, theme.Space10).Gap(theme.Space8).AlignItems(ui.Center).
			Background(pal.Card).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Icon(c, icons.Telescope).Size(13.5, 13.5).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, m.BrowserInspectActive()).FontSize(theme.FontCaption).TextColor(pal.Ink).Grow(1).MinWidth(0)
			action.Button(c, pal, action.ButtonSpec{
				Key: "browser-inspect-cancel", Label: m.BrowserInspectCancel(),
				Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() { p.toggleInspectMode(c, sessionID, handle) },
			})
		})
		return
	}
	if card == nil {
		return
	}
	ui.Column(c.Key("browser-inspect-card-"+sessionID)).FillWidth().
		Padding(theme.Space8, theme.Space10).Gap(theme.Space6).
		Background(pal.Card).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			display.Badge(c, pal, display.BadgeSpec{Key: "browser-inspect-tag", Text: m.BrowserInspectTitle(), Tone: display.BadgeInfo})
			ui.Text(c, card.Selector).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			action.Button(c, pal, action.ButtonSpec{
				Key: "browser-inspect-send", Label: m.BrowserInspectSendToAgent(),
				Icon: icons.Send, Tone: action.TonePrimary, Size: action.SizeXS,
				OnClick: func() {
					p.SendInspectToDraft(c, sessionID, card, handle, m.BrowserInspectSentToast())
				},
			})
			action.IconButton(c, pal, action.IconSpec{
				Key: "browser-inspect-dismiss", Icon: icons.Close, Label: m.BrowserInspectCancel(),
				Size: theme.HeightXS, IconSize: 12,
				OnClick: func() {
					p.uiMu.Lock()
					p.inspectCard = nil
					p.uiMu.Unlock()
					c.Invalidate()
				},
			})
		})
		if snippet := strings.TrimSpace(card.OuterHTML); snippet != "" {
			if len(snippet) > 160 {
				snippet = snippet[:160] + "…"
			}
			ui.Text(c, snippet).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().Ellipsis("…")
		}
	})
}

// SendInspectToDraft 将元素地址+选择器+样式+HTML 以及可选页面截图填入当前会话输入框草稿（绝不自动发送）。
func (p *Plugin) SendInspectToDraft(c *ui.Context, sessionID string, cap *InspectCapture, handle domain.PageHandle, toast string) {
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
		a.Input = d.Text
		a.PendingDraft = d.Text
		a.PendingDraftSet = true
		a.PendingFocus = true
		a.PendingFocusEnd = true
		if att != nil {
			a.Attachments = append(a.Attachments, *att)
		}
	}
	if a.Bus.PushDraftToSessionWindow != nil && sid != "" {
		a.Bus.PushDraftToSessionWindow(sid, d.Text)
	}

	p.uiMu.Lock()
	p.inspectCard = nil
	p.inspectActive = false
	p.uiMu.Unlock()

	if toast != "" {
		p.notifyToast(toast, false)
	}
	if c != nil {
		c.Invalidate()
	}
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
