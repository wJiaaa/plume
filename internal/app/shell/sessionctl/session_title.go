// session_title.go 负责单屏、双分屏与独立会话窗的顶栏项目面包屑、对话标题与「更多」会话菜单控件渲染。
package sessionctl

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	chatTitleProjectMaxWidth float32 = 220
	chatTitleProjectHeight   float32 = 26
)

type chatTitleDisplay struct {
	project     *project.Project
	title       string
	hasSession  bool
	canPickProj bool
}

func (s *Controller) resolveChatTitleDisplay(sessionID string, cp *state.ChatPane, m locales.Messages) chatTitleDisplay {
	a := s.App
	proj := a.ProjectForSession(sessionID)
	hasSession := sessionID != ""
	isPopout := cp != nil && cp.IsPopout()
	title := m.MenuNewChat()
	if hasSession {
		title = s.SessionTitleOrFallback(sessionID, m)
	}
	return chatTitleDisplay{
		project:     proj,
		title:       title,
		hasSession:  hasSession,
		canPickProj: !hasSession && proj != nil && !isPopout,
	}
}

func formatProjectBreadcrumbTooltip(proj *project.Project) string {
	if proj == nil {
		return ""
	}
	path := strings.TrimSpace(kit.ShortenHomePath(proj.Path))
	if path == "" || path == proj.Name {
		return proj.Name
	}
	return proj.Name + " · " + path
}

// BuildChatTitleControl 画主窗顶行项目面包屑、对话标题与「更多」菜单按钮。
func (c *Controller) BuildChatTitleControl(p theme.Palette) {
	c.BuildChatTitleControlForPane(p, c.App.CurrentID, nil)
}

// BuildChatTitleControlForPane 为指定会话与窗格画顶行项目面包屑、对话标题与「更多」会话菜单（单屏、双分屏与独立窗共用）。
func (c *Controller) BuildChatTitleControlForPane(p theme.Palette, sessionID string, cp *state.ChatPane) {
	a := c.App
	m := locales.In(ui.Current().Locale())
	disp := c.resolveChatTitleDisplay(sessionID, cp, m)
	fontSize := a.Prefs.FontSizeValue()

	keyPrefix := "chat-title"
	if cp != nil && cp.ID != "" {
		keyPrefix = "chat-title-" + cp.ID
	}

	if disp.project != nil {
		c.buildChatProjectBreadcrumb(p, m, cp, keyPrefix, disp, fontSize)
	}
	ui.Text(disp.title).Style(
		s.FontSize(fontSize), s.FontWeight(theme.WeightRegular),
		s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
	)

	if !disp.hasSession {
		return
	}
	isPopout := cp != nil && cp.IsPopout()
	handle := &a.ChatTitleMenuHandle
	btnKey := "chat-title-menu"
	if cp != nil {
		handle = &cp.TitleMenuHandle
		if cp.ID != "" {
			btnKey = "chat-title-menu-" + cp.ID
		}
	}
	isMenuOpen := func() bool {
		return a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == sessionID && a.SessionList.Menu.BelowAnchor &&
			(!isPopout || a.Overlays.AnchorPaneID == cp.ID) && (isPopout || !a.IsPopoutPaneID(a.Overlays.AnchorPaneID))
	}
	menuOpen := isMenuOpen()
	kit.IconButton(p, kit.IconButtonSpec{
		Key: btnKey, Icon: icons.MoreHorizontal,
		Label: m.SidebarSessionActions(), Tooltip: m.SidebarSessionActions(), NoTooltip: menuOpen,
		Size: 28, IconSize: 15, Radius: p.RBtn,
		Active: menuOpen, Expanded: menuOpen, HasExpanded: true, Ref: handle,
		OnClick: func() {
			if isMenuOpen() {
				a.CloseSessionMenu()
				a.ClearAnchorPane()
				a.Signals.Notify(kit.DomainOverlays)
				return
			}
			sidebarsess.OpenSessionMenuBelowAnchor(a, sessionID)
			if isPopout {
				a.SetAnchorPane(cp)
			} else {
				a.ClearAnchorPane()
			}
			a.Signals.Notify(kit.DomainOverlays)
		},
	})
}

func (c *Controller) buildChatProjectBreadcrumb(
	p theme.Palette,
	m locales.Messages,
	cp *state.ChatPane,
	keyPrefix string,
	disp chatTitleDisplay,
	fontSize float32,
) {
	a := c.App
	proj := disp.project
	tip := formatProjectBreadcrumbTooltip(proj)

	// 外层紧贴包裹「项目名」与「/」，统一左右视觉留白，并在新建项目对话时支持点击切换/退出项目。
	ui.Row().Key(keyPrefix+"-project-crumb").Style(s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {
		if disp.canPickProj {
			pickerOpen := a.Workspace.ProjectPickerOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)
			hovered := ui.NewSignal(false)
			bgAttr := s.Background(s.Transparent)
			if pickerOpen {
				bgAttr = s.Background(p.CardHover)
			}
			btn := ui.ButtonBase().Key(keyPrefix+"-project-btn").Style(
				s.Height(chatTitleProjectHeight), s.Padding(0, 5), s.Radius(p.RBtn), s.Align(s.Center),
				s.MinWidth(0), s.Shrink(1), s.MaxWidth(chatTitleProjectMaxWidth),
				s.Cursor(s.CursorPointer), bgAttr,
				s.Hover(s.Background(p.CardHover)), s.Pressed(s.Background(p.Elevated)),
				theme.HoverAttr(p.Animating),
			).Label(m.WorkspaceProjectLabel(proj.Name)).Expanded(pickerOpen)
			if !pickerOpen {
				theme.AttachTooltipWithHover(btn, tip, theme.TooltipBottom, hovered.Set)
			} else {
				btn.OnHover(hovered.Set)
			}
			if cp != nil {
				btn.Ref(&cp.ProjectPickerHandle)
			}
			if cp == nil || a.IsLegacyPrimaryPane(cp) {
				btn.Ref(&a.Workspace.ProjectPickerHandle)
			}
			btn.Children(func() {
				ui.Text(proj.Name).Style(
					s.FontSize(fontSize), s.FontWeight(theme.WeightRegular),
					s.TextColor(func() s.Color {
						if pickerOpen || hovered.Get() {
							return p.Ink
						}
						return p.InkMuted
					}), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			})
			btn.OnClick(func() {
				sidebarproj.ToggleProjectPickerFor(a, cp)
			})
		} else {
			tag := ui.Row().Key(keyPrefix+"-project-tag").Style(
				s.Height(chatTitleProjectHeight), s.Padding(0, 5), s.Align(s.Center),
				s.MinWidth(0), s.Shrink(1), s.MaxWidth(chatTitleProjectMaxWidth),
			)
			theme.AttachTooltip(tag, tip, theme.TooltipBottom)
			tag.Children(func() {
				ui.Text(proj.Name).Style(
					s.FontSize(fontSize), s.FontWeight(theme.WeightRegular),
					s.TextColor(p.InkMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
				)
			})
		}
		// 项目名项自带右 5px 内距，斜杠左留 1px（合 6px）以与右侧父 Row Gap(6) 保持左右完全对称。
		ui.Text("/").Style(
			s.FontSize(fontSize), s.FontWeight(theme.WeightRegular),
			s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true), s.Margin(0, 0, 0, 1),
		)
	})
}
