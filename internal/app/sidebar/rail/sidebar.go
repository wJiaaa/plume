// sidebar.go 负责无活动栏极简侧栏宽度计算、边界拖拽调宽，以及顶部「新对话」与左下角底栏（设置、通知、换肤工坊与更新）渲染。
package rail

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// TopToolbarWidth 是 [侧栏开关(28) + 2 + 后退(28) + 2 + 前进(28) + 2 + 搜索(28)] 的固定总宽。
const TopToolbarWidth float32 = 28*4 + 2*3

// sidebarWidthFor 给出当前窗口宽度下侧栏实际显示的宽度与拖拽上限；窗口变窄时只临时收窄，不改写偏好。
func (a *view) sidebarWidthFor(windowWidth float32) (width, maxWidth float32) {
	maxWidth = kit.SidebarMaxWidth
	if windowWidth > 0 {
		maxWidth = max(kit.SidebarMinWidth, min(kit.SidebarMaxWidth, windowWidth-kit.ContentMinWidth-kit.CardInset))
	}
	preferred := state.NormalizeSidebarWidth(a.Prefs.SidebarWidth)
	return min(max(preferred, kit.SidebarMinWidth), maxWidth), maxWidth
}

func (a *view) finishSidebarDrag() {
	a.SidebarResizer.Finish(a.SavePreferences)
}

// buildSidebarResizer 在外置侧栏与右侧独立主卡片交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (a *view) buildSidebarResizer(c *ui.Context, winW, sidebarW, maxSidebarW, openProgress, topInset float32) (width float32, active bool) {
	m := locales.In(c.Locale())
	return kit.BuildEdgeResizer(c, &a.SidebarResizer, kit.EdgeResizerSpec{
		Key:          "sidebar-resizer",
		Label:        m.SidebarResizeLabel(),
		Enabled:      a.SidebarOpen && openProgress >= 0.99,
		TopInset:     topInset,
		CurWidth:     sidebarW,
		MinWidth:     kit.SidebarMinWidth,
		MaxWidth:     maxSidebarW,
		DefaultWidth: kit.SidebarDefaultWidth,
		PrefWidth:    &a.Prefs.SidebarWidth,
		LeftX:        func(w float32) float32 { return w - 3 },
		Recompute: func() float32 {
			w, _ := a.sidebarWidthFor(winW)
			return w
		},
		OnReset:  a.SavePreferences,
		OnCommit: a.SavePreferences,
	})
}

// newChatRow 渲染侧栏顶部柔和轻底「新对话」主操作行，对齐极简工作台胶囊按钮风格。
func (a *view) newChatRow(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	row := ui.ButtonBase(c.Key("btn-new-chat")).FillWidth().Height(32).Padding(0, 10).Radius(p.RBtn).
		Cursor(ui.CursorPointer).Label(m.MenuNewChat())
	theme.AttachTooltip(c, row, m.SidebarNewChatTooltip(kit.ShortcutLabel("N")), theme.TooltipBottom)
	background := p.Ink.Alpha(theme.Lerp(0.045, 0.06, p.DarkMix))
	if row.Pressed() {
		background = p.Elevated
	} else if row.Hovered() {
		background = p.Ink.Alpha(theme.Lerp(0.08, 0.11, p.DarkMix))
	}
	p.Hover(row.Background(background).TextColor(p.Ink))
	// 长按满 420ms 触发编辑态瞬间立即释压回正全宽，与下方展开的编辑槽像素级齐平。
	theme.ApplyPressMotion(row, row.Pressed() && !a.SessionList.Shortcuts.LongPressFired, p.Reduced)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			kit.AnimatedIcon(c, "btn-new-chat-plus", icons.Plus, 15, p.Ink, row.Hovered(), p.Reduced)
			ui.Text(c, m.MenuNewChat()).FontSize(13.5).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
		})
	})
	if row.RightClicked() {
		a.openShortcutContextMenu(row, "", "")
	}
	lpProg, lpSuppressed := a.trackLongPressHold(c, row, shortcutLongPressNewChat)
	if lpProg > 0.01 {
		prog := lpProg
		row.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			drawLongPressChargeOverlay(painter, r, prog, p.Accent)
		})
	}
	if !lpSuppressed && row.Clicked() {
		a.SessionList.Shortcuts.ExitAllEditModes()
		a.LeavePluginRailPage()
		a.AgentRuntime.LeaveExtensions()
		a.openLooseNewChat()
		if winW, _ := c.Size(); winW > 0 && winW < kit.CompactWindowWidth {
			a.SidebarOpen = false
		}
	}
}

// openLooseNewChat 清空先前选中的项目并打开无项目自由新对话。
func (a *view) openLooseNewChat() {
	if a.Prefs.SelectedProjectID != "" && a.host.Projects != nil {
		projects.SelectWorkspaceProject(a.App, a.host.Projects, "")
		return
	}
	if a.Prefs.SelectedProjectID != "" {
		a.Prefs.SelectedProjectID = ""
		a.SavePreferences()
	}
	if a.host.OpenSession != nil {
		a.host.OpenSession("")
	}
}

// settingsFooterRow 渲染固定置底在侧栏左下角的「设置」主行与右侧轻量工具按钮（更新、换肤工坊悬停快切与通知中心）。
func (a *view) settingsFooterRow(c *ui.Context, p theme.Palette, keyPrefix string) {
	m := locales.In(c.Locale())
	active := a.Settings.SettingsOpen
	ui.Row(c.Key(keyPrefix + "sidebar-footer-row")).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
		row := ui.ButtonBase(c.Key(keyPrefix+"btn-settings")).Grow(1).MinWidth(0).Height(32).Padding(0, 10).Radius(p.RBtn).
			Cursor(ui.CursorPointer).Label(m.SettingsTitle())
		theme.AttachTooltip(c, row, m.RailSettingsTooltip(kit.ShortcutLabel(",")), theme.TooltipRight)
		bg := ui.Transparent
		iconFg := p.Icon
		textFg := p.InkMuted
		switch {
		case row.Pressed():
			bg = p.Elevated
			iconFg, textFg = p.Ink, p.Ink
		case active || row.Hovered():
			bg = p.CardHover
			iconFg, textFg = p.Ink, p.Ink
		}
		p.Hover(row.Background(bg).TextColor(textFg))
		theme.ApplyPressMotion(row, row.Pressed(), p.Reduced)
		row.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				kit.AnimatedIcon(c, keyPrefix+"btn-settings-cog", icons.Settings, 15.5, iconFg, row.Hovered(), p.Reduced)
				ui.Text(c, m.SettingsTitle()).FontSize(13.5).FontWeight(theme.WeightRegular).TextColor(textFg).SingleLine()
			})
		})
		row.OnClick(func() {
			a.CloseTransientPopovers()
			a.Overlays.CmdKOpen = false
			a.SkinStudio.DialogOpen = false
			a.Settings.SettingsOpen = true
		})

		if a.host.HasUpdateIndicator != nil && a.host.HasUpdateIndicator() {
			a.buildFooterUpdateButton(c, p, keyPrefix)
		}
		a.buildFooterNotifyButton(c, p, keyPrefix)
		a.buildFooterSkinButton(c, p, keyPrefix)
	})
}

func (a *view) buildFooterUpdateButton(c *ui.Context, p theme.Palette, keyPrefix string) {
	m := locales.In(c.Locale())
	col := p.Accent
	tip := m.SettingsAboutStatusAvailable(a.Host.Upd.Version)
	switch a.Host.Upd.Status {
	case state.UpdateDownloading:
		ratio := float32(0)
		if a.host.UpdateProgressRatio != nil {
			ratio = a.host.UpdateProgressRatio()
		}
		pct := int(math.Round(float64(ratio * 100)))
		tip = m.SettingsAboutStatusDownloading(a.Host.Upd.Version, pct)
	case state.UpdatePaused:
		col = p.Warning
		ratio := float32(0)
		if a.host.UpdateProgressRatio != nil {
			ratio = a.host.UpdateProgressRatio()
		}
		pct := int(math.Round(float64(ratio * 100)))
		tip = fmt.Sprintf("更新 v%s 已暂停（%d%%）", a.Host.Upd.Version, pct)
	case state.UpdateReady:
		col = p.Ok
		tip = m.RailUpdateReadyTooltip(a.Host.Upd.Version)
	}
	btn := ui.ButtonBase(c.Key(keyPrefix+"footer-update")).Size(28, 28).Radius(14).Center().Shrink(0).
		Cursor(ui.CursorPointer).Label(m.RailUpdateLabel())
	theme.AttachTooltip(c, btn, tip, theme.TooltipTop)
	hovered := btn.Hovered()
	bg := col.Alpha(0.14)
	if hovered {
		bg = col.Alpha(0.24)
	}
	p.Hover(btn.Background(bg).Border(1, col.Alpha(0.42)))
	theme.ApplyPressMotion(btn, btn.Pressed(), a.ReduceMotion(c))
	btn.Children(func() {
		kit.AnimatedIcon(c, keyPrefix+"footer-update-icon", icons.Download, 13.5, col, hovered, a.ReduceMotion(c))
	})
	btn.OnClick(func() {
		a.CloseTransientPopovers()
		a.Overlays.CmdKOpen = false
		if a.host.OpenUpdateDialog != nil {
			a.host.OpenUpdateDialog()
			return
		}
		a.Settings.SettingsSection = state.SecAbout
		a.Settings.SettingsOpen = true
	})
}

func (a *view) buildFooterSkinButton(c *ui.Context, p theme.Palette, keyPrefix string) {
	m := locales.In(c.Locale())
	skinBtn := kit.IconButton(c, p, kit.IconButtonSpec{
		Key:          keyPrefix + "footer-skin-studio",
		Icon:         icons.Palette,
		Label:        m.SkinStudioTitle(),
		NoTooltip:    true,
		AnimatedIcon: true,
		Size:         30,
		IconSize:     15.5,
		Radius:       p.RBtn,
		Tone:         kit.IconToneMuted,
		Active:       a.SkinStudio.DialogOpen || a.SkinStudio.QuickPopoverOpen,
		OnClick: func() {
			if a.host.OpenSkinStudio != nil {
				a.host.OpenSkinStudio(c)
			}
		},
	})
	skinBtn.Bind(&a.SkinStudio.RailBtnHandle)
	a.SkinStudio.RailHovered = skinBtn.Hovered() && !skinBtn.Pressed()
}

func (a *view) buildFooterNotifyButton(c *ui.Context, p theme.Palette, keyPrefix string) {
	m := locales.In(c.Locale())
	unread := 0
	if a.host.UnreadNotificationCount != nil {
		unread = a.host.UnreadNotificationCount()
	}
	tip := m.RailNotifications()
	if unread > 0 {
		tip = m.RailNotificationsUnread(unread)
	}
	button := ui.ButtonBase(c.Key(keyPrefix+"footer-notify")).Size(30, 30).Radius(p.RBtn).Center().Shrink(0).
		Cursor(ui.CursorPointer).Label(m.RailNotifications()).Bind(&a.Overlays.NotifyBtnHandle)
	theme.AttachTooltip(c, button, tip, theme.TooltipTop)
	hovered := button.Hovered()
	bg := ui.Transparent
	fg := p.Icon
	switch {
	case button.Pressed():
		bg = p.Elevated
		fg = p.Ink
	case a.Overlays.NotifyMenuOpen || hovered:
		bg = p.CardHover
		fg = p.Ink
	}
	p.Hover(button.Background(bg)).TextColor(fg)
	theme.ApplyPressMotion(button, button.Pressed(), a.ReduceMotion(c))
	button.Children(func() {
		kit.AnimatedIcon(c, keyPrefix+"footer-notify-icon", icons.Bell, 15.5, fg, hovered, a.ReduceMotion(c))
		if unread > 0 {
			kit.StatusDot(c, 7, p.Accent, false).Absolute().Right(4).Top(4)
		}
	})
	button.OnClick(func() {
		if a.Overlays.NotifyMenuOpen {
			a.Overlays.NotifyMenuOpen = false
			a.Overlays.NotifyClosedAt = c.Now()
			return
		}
		if !a.Overlays.NotifyClosedAt.IsZero() && c.Now().Sub(a.Overlays.NotifyClosedAt) < shortcutToggleDebounce {
			a.Overlays.NotifyClosedAt = time.Time{}
			return
		}
		a.CloseTransientPopovers()
		a.Overlays.NotifyMenuOpen = true
	})
}

// activePageSidebar 返回当前激活独立页对应的自定义左侧栏贡献者（扩展中心或默认对话态返回 nil）。
func (a *view) activePageSidebar(m locales.Messages) (state.RailPageSidebarContributor, string) {
	if a.AgentRuntime.SidebarNav.IsExtensions() || a.Overlays.ActivePluginRailPage == "" || a.RT == nil || a.RT.Plugins == nil {
		return nil, ""
	}
	pageID := a.Overlays.ActivePluginRailPage
	if sc := a.RT.Plugins.RailPageSidebarContributorFor(pageID, m); sc != nil {
		return sc, pageID
	}
	return nil, ""
}

// buildTopNavEditControls 在顶部横向胶囊栏末尾原地平滑滑出/收回专属虚线「+」与「完成」按钮，绝不牵动下方快捷列表。
func (a *view) buildTopNavEditControls(c *ui.Context, p theme.Palette, keyPrefix string, activeEdit bool, editP float32, reduced bool) {
	st := &a.SessionList.Shortcuts
	alpha := editP
	if !activeEdit {
		alpha = max(float32(0), min(float32(1), (editP-0.35)/0.65))
	}
	if alpha <= 0.01 {
		return
	}
	wrap := ui.Row(c.Key(keyPrefix + "topnav-edit-ctrl")).Width(78 * editP).Height(topNavItemHeight).
		Gap(topNavEditGap).AlignItems(ui.Center).Shrink(0).Clip().Opacity(alpha)
	if !activeEdit {
		wrap.IgnoreInput(true)
	}
	if editP < 0.995 {
		s := 0.92 + 0.08*editP
		wrap.Translate(-6*(1-editP), 0).Scale(s, s)
	}
	wrap.Children(func() {
		radius := topNavItemHeight / 2
		addBtn := ui.ButtonBase(c.Key(keyPrefix+"btn-topnav-add")).Size(topNavItemHeight, topNavItemHeight).Radius(radius).
			Center().Shrink(0).Cursor(ui.CursorPointer).Label("自定义顶部导航")
		theme.AttachTooltip(c, addBtn, "添加或管理顶部导航", theme.TooltipBottom)
		addHover, addPress := activeEdit && addBtn.Hovered(), activeEdit && addBtn.Pressed()
		fillBg, strokeCol, fg := ui.Transparent, p.Ink.Alpha(theme.Lerp(0.22, 0.30, p.DarkMix)), p.InkMuted
		switch {
		case addPress:
			fillBg, strokeCol, fg = p.Elevated, p.Ink.Alpha(theme.Lerp(0.40, 0.50, p.DarkMix)), p.Ink
		case activeEdit && st.TopNavPickerOpen:
			fillBg, strokeCol, fg = p.CardHover, p.Ink.Alpha(theme.Lerp(0.36, 0.46, p.DarkMix)), p.Ink
		case addHover:
			fillBg, strokeCol, fg = p.Ink.Alpha(theme.Lerp(0.05, 0.08, p.DarkMix)), p.Ink.Alpha(theme.Lerp(0.36, 0.46, p.DarkMix)), p.Ink
		}
		p.Hover(addBtn.Background(fillBg).TextColor(fg))
		theme.ApplyPressMotion(addBtn, addPress, reduced)
		addBtn.Draw(func(painter *ui.Painter, r ui.Rect) {
			if r.W > 2 && r.H > 2 {
				painter.StrokePath(dashedRoundedRectPath(r, radius), 1, strokeCol)
			}
		})
		addBtn.Children(func() {
			kit.AnimatedIcon(c, keyPrefix+"btn-topnav-plus", icons.Plus, 14, fg, addHover, reduced)
		})
		addBtn.OnClick(func() { a.toggleTopNavPicker(c) })

		doneBtn := ui.ButtonBase(c.Key(keyPrefix+"btn-topnav-done")).Height(26).Padding(0, 9).Radius(13).
			Center().Shrink(0).Cursor(ui.CursorPointer).Label("完成顶部导航自定义")
		doneHover, donePress := activeEdit && doneBtn.Hovered(), activeEdit && doneBtn.Pressed()
		doneBg, doneFg := p.Ink.Alpha(theme.Lerp(0.06, 0.10, p.DarkMix)), p.InkMuted
		if donePress {
			doneBg, doneFg = p.Elevated, p.Ink
		} else if doneHover {
			doneBg, doneFg = p.CardHover, p.Ink
		}
		p.Hover(doneBtn.Background(doneBg).TextColor(doneFg))
		theme.ApplyPressMotion(doneBtn, donePress, reduced)
		doneBtn.Children(func() {
			ui.Text(c, "完成").FontSize(12).FontWeight(theme.WeightMedium).TextColor(doneFg).SingleLine()
		})
		doneBtn.OnClick(func() { a.exitTopNavEditMode(c) })
	})
}
