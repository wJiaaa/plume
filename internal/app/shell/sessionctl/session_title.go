// session_title.go 负责单屏、双分屏与独立会话窗的顶栏项目面包屑、对话标题与「更多」会话菜单控件渲染。
package sessionctl

import (
	"strings"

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
func (s *Controller) BuildChatTitleControl(c *ui.Context, p theme.Palette) {
	s.BuildChatTitleControlForPane(c, p, s.App.CurrentID, nil)
}

// BuildChatTitleControlForPane 为指定会话与窗格画顶行项目面包屑、对话标题与「更多」会话菜单（单屏、双分屏与独立窗共用）。
func (s *Controller) BuildChatTitleControlForPane(c *ui.Context, p theme.Palette, sessionID string, cp *state.ChatPane) {
	a := s.App
	m := locales.In(c.Locale())
	disp := s.resolveChatTitleDisplay(sessionID, cp, m)
	fontSize := a.Prefs.FontSizeValue()

	keyPrefix := "chat-title"
	if cp != nil && cp.ID != "" {
		keyPrefix = "chat-title-" + cp.ID
	}

	if disp.project != nil {
		s.buildChatProjectBreadcrumb(c, p, m, cp, keyPrefix, disp, fontSize)
	}
	ui.Text(c, disp.title).FontSize(fontSize).FontWeight(theme.WeightRegular).
		TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)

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
	menuOpen := a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == sessionID && a.SessionList.Menu.BelowAnchor &&
		(!isPopout || a.Overlays.AnchorPaneID == cp.ID) && (isPopout || !a.IsPopoutPaneID(a.Overlays.AnchorPaneID))
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key: btnKey, Icon: icons.MoreHorizontal,
		Label: m.SidebarSessionActions(), Tooltip: m.SidebarSessionActions(), NoTooltip: menuOpen,
		Size: 28, IconSize: 15, Radius: p.RBtn,
		Active: menuOpen, Expanded: menuOpen, HasExpanded: true, Handle: handle,
		OnClick: func() {
			if menuOpen {
				a.CloseSessionMenu()
				a.ClearAnchorPane()
				return
			}
			sidebarsess.OpenSessionMenuBelowAnchor(a, sessionID)
			if isPopout {
				a.SetAnchorPane(cp)
			} else {
				a.ClearAnchorPane()
			}
		},
	})
}

func (s *Controller) buildChatProjectBreadcrumb(
	c *ui.Context,
	p theme.Palette,
	m locales.Messages,
	cp *state.ChatPane,
	keyPrefix string,
	disp chatTitleDisplay,
	fontSize float32,
) {
	a := s.App
	proj := disp.project
	tip := formatProjectBreadcrumbTooltip(proj)

	// 外层紧贴包裹「项目名」与「/」，统一左右视觉留白，并在新建项目对话时支持点击切换/退出项目。
	ui.Row(c.Key(keyPrefix + "-project-crumb")).AlignItems(ui.Center).MinWidth(0).Shrink(1).Children(func() {
		if disp.canPickProj {
			pickerOpen := a.Workspace.ProjectPickerOpen && (a.Overlays.AnchorPaneID == "" || cp == nil || a.Overlays.AnchorPaneID == cp.ID)
			btn := ui.ButtonBase(c.Key(keyPrefix+"-project-btn")).Height(chatTitleProjectHeight).
				Padding(0, 5).Radius(p.RBtn).AlignItems(ui.Center).
				MinWidth(0).Shrink(1).MaxWidth(chatTitleProjectMaxWidth).
				Cursor(ui.CursorPointer).Label(m.WorkspaceProjectLabel(proj.Name)).
				Expanded(pickerOpen)
			if !pickerOpen {
				theme.AttachTooltip(c, btn, tip, theme.TooltipBottom)
			}
			if cp != nil {
				btn.Bind(&cp.ProjectPickerHandle)
			}
			if cp == nil || a.IsLegacyPrimaryPane(cp) {
				btn.Bind(&a.Workspace.ProjectPickerHandle)
			}
			bg, fg := ui.Transparent, p.InkMuted
			if btn.Pressed() {
				bg, fg = p.Elevated, p.Ink
			} else if pickerOpen || btn.Hovered() {
				bg, fg = p.CardHover, p.Ink
			}
			p.Hover(btn.Background(bg))
			btn.Children(func() {
				ui.Text(c, proj.Name).FontSize(fontSize).FontWeight(theme.WeightRegular).
					TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
			})
			btn.OnClick(func() {
				sidebarproj.ToggleProjectPickerFor(a, c, cp)
			})
		} else {
			tag := ui.Row(c.Key(keyPrefix+"-project-tag")).Height(chatTitleProjectHeight).
				Padding(0, 5).AlignItems(ui.Center).
				MinWidth(0).Shrink(1).MaxWidth(chatTitleProjectMaxWidth)
			theme.AttachTooltip(c, tag, tip, theme.TooltipBottom)
			tag.Children(func() {
				ui.Text(c, proj.Name).FontSize(fontSize).FontWeight(theme.WeightRegular).
					TextColor(p.InkMuted).SingleLine().Shrink(1).MinWidth(0)
			})
		}
		// 项目名项自带右 5px 内距，斜杠左留 1px（合 6px）以与右侧父 Row Gap(6) 保持左右完全对称。
		ui.Text(c, "/").FontSize(fontSize).FontWeight(theme.WeightRegular).
			TextColor(p.InkFaint).SingleLine().Shrink(0).Margin(0, 0, 0, 1)
	})
}
