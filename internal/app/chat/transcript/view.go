// view.go 定义 transcript 包的内部视图上下文与入口构造，以及对话区顶部的提示条。
package transcript

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	app  *state.App
	host *Host
}

func (a *view) matchToolCard(req stateplugins.ToolCardReq) bool {
	if a == nil {
		return false
	}
	if ch := a.host.Cards; ch != nil && ch.MatchToolCard != nil {
		return ch.MatchToolCard(req)
	}
	return false
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) watchDomains(domains ...kit.UIDomain) {
	if a == nil {
		return
	}
	for _, d := range domains {
		_ = a.app.Signals.Watch(d)
	}
}

func (a *view) paneCWD(cp *pane.ChatPane, sv *state.SessionView) string {
	if sid := paneSessionID(cp, sv); sid != "" {
		return a.app.SessionCWD(sid)
	}
	return a.app.CurrentSessionCWD()
}

func (a *view) reducedReader(r ui.Reader[theme.Palette]) func() bool {
	pr := theme.ReducedOf(r)
	return func() bool { return (a != nil && a.app.ReduceMotion()) || pr() }
}

func (a *view) getErrorText() string {
	if a == nil {
		return ""
	}
	return a.app.ErrorText
}

func (a *view) clearErrorText() {
	if a != nil {
		a.app.ErrorText = ""
	}
}

// paneNotice 是对话区顶部提示条这一帧要显示的内容：text 为空时不显示，warning 时用黄色警示样式。
type paneNotice struct {
	text    string
	warning bool
}

// currentNotice 读主窗提示：宿主说先不显示时（同一件事的说明弹窗正开着）返回空；说是警示时用黄色样式，否则照旧用红色报错样式。
func (a *view) currentNotice() paneNotice {
	text := a.getErrorText()
	if text == "" || a.host.NoticeTone == nil {
		return paneNotice{text: text}
	}
	held, warning := a.host.NoticeTone(text)
	if held {
		return paneNotice{}
	}
	return paneNotice{text: text, warning: warning}
}

// buildPaneNotices 渲染对话区顶部提示条。红色报错与黄色警示各挂一条，提示从一种换成另一种时整条换掉，不会停在旧的颜色上。
func (a *view) buildPaneNotices(cp *pane.ChatPane, readMsgs func() locales.Messages, pal ui.Reader[theme.Palette]) {
	notice := ui.NewMemo(func() paneNotice {
		a.watchDomains(kit.DomainChat, kit.DomainOverlays)
		return a.currentNotice()
	})
	text := func() string { return notice.Get().text }
	for _, warning := range []bool{false, true} {
		ui.Show(func() bool {
			n := notice.Get()
			return n.text != "" && n.warning == warning
		}, func() {
			a.buildNoticeBar(cp, text, warning, readMsgs, pal)
		})
	}
}

// noticeLook 是一种提示条的键名与配色。
type noticeLook struct {
	key, dismissKey string
	ink, mark       func() s.Color
	attrs           []s.Attr
}

// noticeLookOf 返回提示条的样子：报错用红色；警示与「设置 › 模型」的横幅同一套配色（浅黄底、细描边、警示图标），正文用常规字色。
func noticeLookOf(warning bool, pal ui.Reader[theme.Palette]) noticeLook {
	if !warning {
		return noticeLook{
			key:        "error-banner",
			dismissKey: "error-dismiss",
			ink:        palDanger(pal),
			mark:       palDanger(pal),
			attrs:      []s.Attr{s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger.Alpha(0.10) }))},
		}
	}
	return noticeLook{
		key:        "warning-banner",
		dismissKey: "warning-dismiss",
		ink:        palInk(pal),
		mark:       palMuted(pal),
		attrs: []s.Attr{s.BorderWidth(0, 0, 1, 0), theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Background(cur.Warning.Alpha(theme.Lerp(0.08, 0.14, cur.DarkMix))),
				s.BorderColor(cur.Warning.Alpha(theme.Lerp(0.24, 0.34, cur.DarkMix))),
			)
		})},
	}
}

// buildNoticeBar 渲染一条提示，样子见 noticeLookOf；点关闭撤掉这条主窗提示。
func (a *view) buildNoticeBar(cp *pane.ChatPane, text func() string, warning bool, readMsgs func() locales.Messages, pal ui.Reader[theme.Palette]) {
	look := noticeLookOf(warning, pal)
	attrs := append([]s.Attr{s.Width(s.Fill), s.Padding(8, 16), s.Gap(8), s.Align(s.Center), theme.MotionAttr(motion.CollapseSpec())}, look.attrs...)
	ui.Row().Key(paneScopedKey(cp, look.key)).Style(attrs...).Children(func() {
		if warning {
			ui.Icon(icons.CircleAlert).Style(s.Width(14), s.Height(14), s.NoShrink(true),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Warning })))
		}
		ui.Text(text).Style(s.FontSize(12.5), s.TextColor(look.ink), s.Grow(1), s.MinWidth(0)).Selectable()
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: paneScopedKey(cp, look.dismissKey), Tone: primitive.ToneBare,
			Radius: primitive.RadiusSM, Width: 22, Height: 22, Justify: s.Center,
			Label: func() string { return readMsgs().CommonDismissToast() },
			OnClick: func() {
				a.clearErrorText()
				a.app.Signals.Notify(kit.DomainChat, kit.DomainOverlays)
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Icon(icons.Close).Style(s.Width(12), s.Height(12), s.TextColor(look.mark))
			},
		})
	})
}

func (a *view) setChatPaneHandle(el ui.Element) {
	if a != nil {
		a.app.ChatPaneHandle = el
	}
}

func (a *view) getPluginSurfaces() *pluginsurface.State {
	if a == nil {
		return nil
	}
	return a.app.PluginSurfaces
}

func (a *view) addQuoteForPane(cp *pane.ChatPane, rawText, from string) {
	if cp == nil {
		cp = a.app.ActivePane()
	}
	if cp == nil || (cp.IsPrimary() && !a.app.Composer.Panes.IsSplit()) {
		if a.host.AddQuote != nil {
			a.host.AddQuote(rawText, from)
			return
		}
		if cp == nil {
			return
		}
	}
	text := strings.TrimSpace(rawText)
	if text == "" {
		return
	}
	comp := cp.EnsureComposer()
	comp.NextQuoteID++
	comp.Quotes = append(comp.Quotes, state.DraftQuote{Id: fmt.Sprintf("%s-q-%d", cp.ID, comp.NextQuoteID), Text: text, From: from, PendingInsert: true})
	if comp.InputHandle.Valid() {
		comp.InputHandle.Focus()
	}
	a.app.Signals.Notify(kit.DomainComposer)
	if cp.IsPopout() && cp.SessionID != "" && a.host.SyncSessionWindowDraft != nil {
		a.host.SyncSessionWindowDraft(cp.SessionID)
	}
}
