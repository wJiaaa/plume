// panel_view.go 渲染右侧面板外框、窗格路由、开始页入口卡片与面板内二级工具栏按钮。
package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

func (a *app) panelHeaderIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:        key,
		icon:       icon,
		label:      label,
		tooltip:    tip,
		size:       24,
		iconSize:   13,
		radius:     p.rSM,
		shrinkZero: true,
		onClick:    onClick,
	})
}

// buildPanel 画合体圆角卡片右半边的侧边面板：常规模式下按动画进度裁宽度并画左侧 1px 分隔线，
// 内部保持目标定宽以避免开合或拖拽期间终端反复重排；全屏模式下撑满工作区且隐藏左侧分隔线。
func (a *app) buildPanel(c *ui.Context, p palette, innerPanelW, panelProgress float32, inCardHeader, maximized, compact bool, toggleRightPad float32) {
	width := splitShellWidth(innerPanelW, panelProgress)
	if !maximized && width < 0.5 && !a.panelOpen {
		a.panelLastBodyW = 0
		ui.Box(c.Key("panel-shell")).Width(0).Shrink(0).FillHeight().Clip().Bind(&a.panelHandle)
		return
	}
	bodyW := max(float32(0), innerPanelW-1)
	frozenTermW := float32(0)
	if maximized {
		a.panelLastBodyW = 0
	} else if a.panelResizer.Dragging || a.sidebarResizer.Dragging {
		frozenTermW = a.panelLastBodyW
	} else {
		a.panelLastBodyW = bodyW
	}
	shell := ui.Row(c.Key("panel-shell")).FillHeight().AlignItems(ui.Stretch).
		Background(p.shell).Clip().Bind(&a.panelHandle)
	if maximized {
		shell.Grow(1).MinWidth(0)
	} else {
		shell.Width(width).Shrink(0).BorderWidth(0, 0, 0, 1).BorderColor(p.lineFloat)
	}
	a.panelRect = shell.Bounds()
	shell.Children(func() {
		body := ui.Column(c.Key("panel-body")).FillHeight().Background(p.shell)
		if maximized {
			body.Grow(1).MinWidth(0).FillWidth()
		} else {
			body.Width(bodyW).Shrink(0)
		}
		// 面板底色是不透明的 p.shell：用 DrawOver 盖同色半透明遮罩与整组 Opacity 视觉等价，
		// 同时彻底消除滑行期间每帧重建离屏 Canvas/Metal 纹理的显存与内存抖动。
		if !maximized && panelProgress < 0.999 {
			scrim := p.shell.Alpha(1 - panelProgress)
			body.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, scrim, 0)
			})
		}
		if !a.panelOpen {
			body.IgnoreInput(true)
		}
		body.Children(func() {
			if inCardHeader {
				ui.Row(c.Key("panel-top-row")).Height(mainToolbarHeight).Shrink(0).FillWidth().AlignItems(ui.Center).
					Padding(0, toggleRightPad, 0, 10).BorderWidth(0, 0, 1, 0).BorderColor(p.lineFloat).Children(func() {
					a.buildPanelHeaderControls(c, p, compact, p.shell)
				})
			}
			a.buildPanelPane(c, p, frozenTermW)
		})
	})
}

func (a *app) buildPanelPane(c *ui.Context, p palette, frozenTermW float32) {
	tab := a.activePanelTab()
	if tab == nil {
		if !a.panelOpen {
			ui.Box(c.Key("panel-empty")).Grow(1).MinHeight(0).FillWidth()
			return
		}
		a.buildPanelStartPane(c, nil, p)
		return
	}
	a.buildSinglePanelTabContent(c, tab, p, frozenTermW)
}

func (a *app) buildSinglePanelTabContent(c *ui.Context, tab *panelTab, p palette, frozenTermW float32) {
	switch tab.kind {
	case panelStart:
		a.buildPanelStartPane(c, tab, p)
	case panelFiles:
		a.buildFilesPane(c, tab, p)
	case panelPreview:
		a.buildPreviewPane(c, tab, p)
	case panelGit:
		a.buildGitPane(c, tab, p)
	case panelSkinStudio:
		a.buildSkinStudioPane(c, tab, p)
	default:
		a.buildTerminalPane(c, tab, p, frozenTermW)
	}
}

// buildPanelStartPane 画对齐旧 Plume PanelStart 的开始页：
// 居中展示所有可用面板卡片，含主题浅底图标块、标题与说明、右侧键帽式快捷键；点击一项即在当前标签启动该面板。
func (a *app) buildPanelStartPane(c *ui.Context, tab *panelTab, p palette) {
	m := locales.In(c.Locale())
	entries := listedPanelCatalog(m)
	key := "panel-start-scroll"
	if tab != nil {
		key = fmt.Sprintf("panel-start-scroll-%d", tab.id)
	}
	scroll := ui.Scroll(c.Key(key)).Grow(1).MinHeight(0).FillWidth()
	if tab != nil {
		scroll.TrackScroll(&tab.startScroll)
	}
	viewportH := scroll.Bounds().H
	if viewportH <= 0 {
		_, winH := c.Size()
		if winH > mainToolbarHeight+cardInset*2 {
			viewportH = winH - mainToolbarHeight - cardInset*2
		}
	}
	scroll.Children(func() {
		// 用 MinHeight(viewportH) + 上下 Spacer 复刻 CSS my-auto：放得下时上下居中，溢出时贴顶往下滚。
		ui.Column(c).FillWidth().MinHeight(viewportH).AlignItems(ui.Center).Padding(32, 20).Children(func() {
			ui.Spacer(c)
			ui.Column(c.Key("panel-start-inner")).FillWidth().MaxWidth(400).AlignItems(ui.Center).Gap(14).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, iconCompass).Size(14, 14).TextColor(p.inkFaint)
					ui.Text(c, m.PanelToggleOpen()).FontSize(13).TextColor(p.inkFaint).SingleLine()
				})
				ui.Column(c.Key("panel-start-card")).FillWidth().Radius(p.rCard).Border(1, p.line).Background(p.card).Clip().Children(func() {
					for i, item := range entries {
						entry := item
						row := ui.ButtonBase(c.Key("panel-start-item-"+string(entry.kind))).FillWidth().
							Padding(8, 12).Cursor(ui.CursorPointer).Label(entry.title)
						if entry.description != "" {
							row.Tooltip(entry.title + "\n" + entry.description)
						} else {
							row.Tooltip(entry.title)
						}
						if i > 0 {
							row.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
						}
						bg := ui.Transparent
						if row.Pressed() {
							bg = p.elevated
						} else if row.Hovered() {
							bg = p.cardHover
						}
						p.hover(row.Background(bg))
						row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
								ui.Box(c).Size(28, 28).Shrink(0).Radius(p.rBtn).Background(p.accentDim).Center().Children(func() {
									ui.Icon(c, entry.icon).Size(16, 16).TextColor(p.accent)
								})
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, entry.title).FontSize(14).TextColor(p.ink).SingleLine()
									if entry.description != "" {
										ui.Text(c, entry.description).FontSize(12).TextColor(p.inkMuted).SingleLine()
									}
								})
								if len(entry.shortcutKeys) > 0 {
									ui.Row(c).Shrink(0).Gap(2).AlignItems(ui.Center).Children(func() {
										for _, k := range entry.shortcutKeys {
											ui.Box(c).MinWidth(20).Height(20).Padding(0, 4).Radius(p.rSM).
												BorderWidth(1, 1, 2, 1).BorderColor(p.line).Center().Children(func() {
												ui.Text(c, k).FontSize(12).TextColor(p.inkMuted).SingleLine()
											})
										}
									})
								}
							})
						})
						row.OnClick(func() { a.launchPanelKind(c, entry.kind) })
					}
				})
			})
			ui.Spacer(c)
		})
	})
}

func (a *app) panelActionButton(c *ui.Context, key, label string, p palette, onClick func()) {
	actionButton(c, p, actionButtonSpec{
		key:     key,
		label:   label,
		tone:    actionToneCard,
		size:    actionSizeMD,
		onClick: onClick,
	})
}
