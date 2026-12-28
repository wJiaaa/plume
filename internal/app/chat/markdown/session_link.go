// session_link.go 解析并渲染助手正文中的极简内联 session://<id> 会话跳转链接。
package markdown

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

const (
	sessionLinkScheme   = "session://"
	sessionLinkMaxIDLen = 128
	sessionRevMixMul    = 0x9e3779b97f4a7c15
)

// parseSessionLinkID 解析 session://<id> 目标，过滤路径穿越、空白与非安全标识符字符。
func parseSessionLinkID(dest string) (string, bool) {
	clean := strings.TrimSpace(dest)
	if !strings.HasPrefix(clean, sessionLinkScheme) {
		return "", false
	}
	id := strings.TrimPrefix(clean, sessionLinkScheme)
	if id == "" || len(id) > sessionLinkMaxIDLen || strings.Contains(id, "..") {
		return "", false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == ':'
		if !ok {
			return "", false
		}
	}
	return id, true
}

// resolveSessionLink 校验目标会话是否存在、未归档且为允许正文跳转的顶层会话或已启用插件接管的独立会话，
// 返回实时真实标题与是否支持在主舞台右侧分屏打开。
func resolveSessionLink(a *state.App, sid, fallbackTitle string, handlesOwned func(string) bool) (title string, canSplit bool, ok bool) {
	if a == nil || sid == "" || a.SessionList.PendingDeletes[sid] {
		return "", false, false
	}
	sum, found := a.FindSession(sid)
	if !found || sum.Archived || strings.TrimSpace(sum.ParentID()) != "" {
		return "", false, false
	}
	switch sum.SessionKind() {
	case session.SessionKindTop:
		canSplit = true
	case session.SessionKindStandalone:
		owner := strings.TrimSpace(sum.Owner)
		if owner == "" || handlesOwned == nil || !handlesOwned(owner) {
			return "", false, false
		}
	default:
		return "", false, false
	}
	title = strings.TrimSpace(sum.Title)
	if title == "" {
		title = strings.TrimSpace(fallbackTitle)
	}
	if title == "" {
		title = sid
	}
	return title, canSplit, true
}

func (a *view) combineSessionRevision(baseRev uint64) uint64 {
	if a.app == nil {
		return baseRev
	}
	rev := baseRev ^ (a.app.SidebarSignals().WatchSessions() * sessionRevMixMul)
	return rev ^ (a.app.PluginsSignals().WatchCatalog() * (sessionRevMixMul ^ 0x517cc1b727220a95))
}

func (a *view) sessionLinkIconFor(dest string, pal ui.Reader[theme.Palette], size float32) (markdown.InlineObject, bool, bool) {
	sid, ok := parseSessionLinkID(dest)
	if !ok {
		return markdown.InlineObject{}, false, false
	}
	if _, _, valid := resolveSessionLink(a.app, sid, "", a.host.HandlesOwnedSessionLinks); !valid {
		return markdown.InlineObject{}, false, true
	}
	return a.buildSessionLinkIcon(pal, size), true, true
}

func (a *view) sessionFileLinkFor(dest, label string, c *ui.Context, fromPopout bool) (markdown.FileLink, bool, bool) {
	sid, ok := parseSessionLinkID(dest)
	if !ok {
		return markdown.FileLink{}, false, false
	}
	liveTitle, canSplit, valid := resolveSessionLink(a.app, sid, label, a.host.HandlesOwnedSessionLinks)
	if !valid {
		return markdown.FileLink{Inert: true, SuppressTooltip: true}, true, true
	}
	return markdown.FileLink{
		Label:           liveTitle,
		SuppressTooltip: true,
		OnClick: func() {
			split := canSplit && c != nil && c.Modifiers()&(ui.Cmd|ui.Ctrl) != 0
			a.openSessionLink(sid, split, fromPopout)
		},
	}, true, true
}

func (a *view) handleSessionLinkClick(dest string, ctx *ui.Context, fromPopout bool) bool {
	sid, ok := parseSessionLinkID(dest)
	if !ok {
		return false
	}
	if _, canSplit, valid := resolveSessionLink(a.app, sid, "", a.host.HandlesOwnedSessionLinks); valid {
		split := canSplit && ctx != nil && ctx.Modifiers()&(ui.Cmd|ui.Ctrl) != 0
		a.openSessionLink(sid, split, fromPopout)
	}
	return true
}

func (a *view) buildSessionLinkMenu(m *ui.Menu, dest string, msgs locales.Messages, fromPopout bool) bool {
	sid, ok := parseSessionLinkID(dest)
	if !ok {
		return false
	}
	if _, canSplit, valid := resolveSessionLink(a.app, sid, "", a.host.HandlesOwnedSessionLinks); valid {
		if a.host.OpenSession != nil {
			m.Item(msgs.MdContextOpenSession()).OnClick(func() {
				a.openSessionLink(sid, false, fromPopout)
			})
		}
		if canSplit && a.host.OpenSplitSession != nil {
			m.Item(msgs.MdContextOpenSessionSplit()).OnClick(func() {
				a.openSessionLink(sid, true, fromPopout)
			})
		}
		if a.host.OpenSession != nil || (canSplit && a.host.OpenSplitSession != nil) {
			m.Separator()
		}
	}
	m.EditItems()
	return true
}

func (a *view) buildSessionLinkIcon(pal ui.Reader[theme.Palette], size float32) markdown.InlineObject {
	iconDim := max(float32(10.5), size*0.84)
	const leftGap float32 = 2
	const rightGap float32 = 3.5
	opticalMid := size * 0.29
	objHeight := min(iconDim, iconDim/2+opticalMid)
	objDepth := max(float32(0), iconDim-objHeight)
	return markdown.InlineObject{
		Width:  leftGap + iconDim + rightGap,
		Height: objHeight,
		Depth:  objDepth,
		Draw: func(painter *ui.Painter, r ui.Rect) {
			cur := pal.Peek()
			box := ui.Rect{X: r.X + leftGap, Y: r.Y + (r.H-iconDim)/2, W: iconDim, H: iconDim}
			painter.Icon(icons.MessagesSquare, box, markdownstyle.LinkColor(cur).Alpha(0.86))
		},
	}
}

func (a *view) openSessionLink(sid string, split, fromPopout bool) {
	_, canSplit, ok := resolveSessionLink(a.app, sid, "", a.host.HandlesOwnedSessionLinks)
	if !ok {
		return
	}
	if split && canSplit && a.host.OpenSplitSession != nil {
		_ = a.host.OpenSplitSession(sid)
	} else if a.host.OpenSession != nil {
		a.host.OpenSession(sid)
	} else {
		return
	}
	if fromPopout {
		if a.app.RT != nil && a.app.RT.HasDispatch() {
			a.app.RT.Dispatch(func() {})
		}
		if a.app.Host.FocusMainWindow != nil {
			a.app.Host.FocusMainWindow()
		}
	}
}
