// 设置弹窗主容器、侧导航、预设常量、存储清理操作与通用设置行/按钮/开关原语。
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/agent"
	"plume/internal/llm"
)

type settingsSectionID string

const (
	secAppearance settingsSectionID = "appearance"
	secGeneral    settingsSectionID = "general"
	secModels     settingsSectionID = "models"
	secStorage    settingsSectionID = "storage"
	secArchived   settingsSectionID = "archived"
	secAbout      settingsSectionID = "about"
)

type settingsNavItem struct {
	id    settingsSectionID
	label string
	icon  *ui.SVG
}

type settingsNavGroup struct {
	title string
	items []settingsNavItem
}

var settingsNavGroups = []settingsNavGroup{
	{title: "基础设置", items: []settingsNavItem{
		{id: secAppearance, label: "外观", icon: iconPalette},
		{id: secGeneral, label: "常规", icon: iconSliders},
		{id: secModels, label: "模型", icon: iconLayers},
	}},
	{title: "数据与会话", items: []settingsNavItem{
		{id: secStorage, label: "存储", icon: iconDatabase},
		{id: secArchived, label: "已归档的聊天", icon: iconArchive},
	}},
	{title: "关于", items: []settingsNavItem{
		{id: secAbout, label: "关于", icon: iconInfo},
	}},
}

type accentPreset struct {
	name  string
	color ui.Color
}

var accentPresets = []accentPreset{
	{name: "Plume 蓝", color: ui.Hex("#339cff")},
	{name: "紫罗兰", color: ui.Hex("#8b5cf6")},
	{name: "翡翠绿", color: ui.Hex("#10b981")},
	{name: "琥珀橙", color: ui.Hex("#f59e0b")},
	{name: "玫瑰红", color: ui.Hex("#f43f5e")},
}

var (
	themeSources        = []mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}
	themeLabels         = []string{"跟随系统", "浅色", "深色"}
	fontSizeOptions     = []int{13, 14, 15, 16}
	fontSizeLabels      = []string{"13", "14", "15", "16"}
	codeFontSizeOptions = []int{12, 13, 14, 15}
	codeFontSizeLabels  = []string{"12", "13", "14", "15"}
	widthLabels         = []string{"标准", "宽"}
	runStyleValues      = []string{"breathe", "spinner"}
	runStyleLabels      = []string{"呼吸点", "转圈"}
	reduceMotionValues  = []string{"system", "on", "off"}
	reduceMotionLabels  = []string{"跟随系统", "开启", "关闭"}
	thinkingValues      = []llm.ThinkingEffort{llm.ThinkingOff, llm.ThinkingLow, llm.ThinkingMedium, llm.ThinkingHigh}
	thinkingLabels      = []string{"关", "低", "中", "高"}
	permissionValues    = []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}
	permissionLabels    = []string{"请求批准", "帮我批准", "完全访问"}
	retryAttemptOptions = []int{1, 2, 3, 5}
	retryAttemptLabels  = []string{"1 次", "2 次", "3 次", "5 次"}
)

func settingsSectionName(id settingsSectionID) string {
	for _, group := range settingsNavGroups {
		for _, item := range group.items {
			if item.id == id {
				return item.label
			}
		}
	}
	return ""
}

func (a *app) refreshStorageInfo() {
	if a.store == nil || a.storageLoading {
		return
	}
	a.storageLoading = true
	store, update := a.store, a.update
	go func() {
		stats, err := store.StorageInfo(context.Background())
		update(func() {
			a.storageLoading = false
			if err != nil {
				a.pushToast(ui.Toast{Title: "读取存储信息失败：" + err.Error(), Type: "error"})
				return
			}
			a.storageStats = stats
			a.storageLoaded = true
		})
	}()
}

func (a *app) purgeSessionsOlderThan(days int) {
	if a.store == nil || a.storagePurgeBusy {
		return
	}
	a.storagePurgeBusy = true
	cutoff := time.Now().AddDate(0, 0, -days).UnixMilli()
	store, update := a.store, a.update
	go func() {
		deleted, err := store.PurgeBefore(context.Background(), cutoff)
		update(func() {
			a.storagePurgeBusy = false
			if err != nil {
				a.pushToast(ui.Toast{Title: "清理旧会话失败：" + err.Error(), Type: "error"})
				return
			}
			a.reloadSessions()
			a.refreshStorageInfo()
			if deleted == 0 {
				a.pushToast(ui.Toast{Title: fmt.Sprintf("没有 %d 天前的会话需要清理", days)})
				return
			}
			a.pushToast(ui.Toast{Title: fmt.Sprintf("已清理 %d 个会话", deleted), Type: "success"})
		})
	}()
}

func (a *app) deleteAllArchivedSessions() {
	if a.store == nil {
		return
	}
	for _, s := range a.sessions {
		if s.Archived {
			if view := a.views[s.ID]; view != nil && view.cancel != nil {
				view.cancel()
			}
		}
	}
	store, update := a.store, a.update
	go func() {
		ids, err := store.DeleteAllArchived(context.Background())
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: "清空已归档失败：" + err.Error(), Type: "error"})
				return
			}
			idSet := make(map[string]bool, len(ids))
			for _, id := range ids {
				idSet[id] = true
				delete(a.views, id)
				delete(a.drafts, id)
				a.pruneHistorySession(id)
				if a.currentID == id {
					a.currentID = ""
					a.welcomeShown++
				}
			}
			kept := a.sessions[:0]
			for _, s := range a.sessions {
				if !idSet[s.ID] {
					kept = append(kept, s)
				}
			}
			a.sessions = kept
			a.archivedSelectMode = false
			clear(a.archivedSelected)
			a.syncKeepAwake()
			a.refreshStorageInfo()
			a.pushToast(ui.Toast{Title: fmt.Sprintf("已永久删除 %d 个归档会话", len(ids)), Type: "success"})
		})
	}()
}

func (a *app) buildSettingsOverlay(c *ui.Context, p palette) {
	if !a.settingsOpen {
		return
	}
	if a.settingsSection == secStorage && !a.storageLoaded && !a.storageLoading {
		a.refreshStorageInfo()
	}

	windowWidth, windowHeight := c.Size()
	margin := float32(64)
	if windowWidth < 640 {
		margin = 32
	}
	dialogWidth := min(windowWidth-margin, float32(1280))
	if dialogWidth < 560 {
		dialogWidth = max(windowWidth-24, 360)
	}
	dialogHeight := min(windowHeight*0.85, float32(872))
	if dialogHeight < 400 {
		dialogHeight = max(windowHeight-32, 320)
	}
	compactNav := dialogWidth < 720

	ui.Overlay(c, func() {
		tintAlpha := lerpFloat32(0.60, 0.64, p.darkMix)
		tint := p.shell.Alpha(tintAlpha)
		p.motion(
			ui.Box(c.Key("settings-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0),
			motion.BackdropFade(),
		).Draw(func(painter *ui.Painter, r ui.Rect) {
			drawFrostedSurface(painter, r, 4, tint, tint, 0)
		})

		card := ui.Row(c.Key("settings-card")).Absolute().Left((windowWidth-dialogWidth)/2).Top((windowHeight-dialogHeight)/2).
			Size(dialogWidth, dialogHeight).AlignItems(ui.Stretch).
			Radius(p.rDialog).Background(p.shell).Border(1, p.lineSoft).Clip().
			Modal().
			Role(ui.RoleDialog).Label("设置")
		p.motion(card, motion.Dialog())
		p.cacheLayer(card)
		a.applyDialogShadow(card, p)
		if !a.modelMenuOpen && !a.hasSessionDialog() && !a.archivedClearConfirm && !a.fullAccessConfirm &&
			(card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) || card.OverlayShortcut(ui.Cmd, ui.KeyComma)) {
			a.settingsOpen = false
			c.Invalidate()
		}

		card.Children(func() {
			a.buildSettingsNav(c, p, compactNav)
			ui.Column(c.Key("settings-right")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				ui.Row(c.Key("settings-header")).Height(48).Shrink(0).AlignItems(ui.Center).
					Padding(0, 10, 0, 20).Gap(10).DragWindow().
					BorderWidth(0, 0, 1, 0).BorderColor(p.line).Children(func() {
					ui.Text(c, "设置").FontSize(14).FontWeight(500).TextColor(p.inkMuted)
					ui.Text(c, "/").FontSize(14).TextColor(p.inkFaint)
					ui.Text(c, settingsSectionName(a.settingsSection)).FontSize(14).FontWeight(500).TextColor(p.ink).SingleLine()
					ui.Spacer(c)
					iconButton(c, p, iconButtonSpec{
						key:      "settings-close",
						icon:     iconClose,
						label:    "关闭设置",
						tooltip:  "关闭 (Esc)",
						size:     30,
						iconSize: 15,
						radius:   p.rBtn,
						tone:     iconToneMuted,
						onClick: func() {
							a.modelMenuOpen = false
							a.settingsOpen = false
						},
					})
				})
				ui.Scroll(c.Key("settings-scroll")).Grow(1).MinHeight(0).TrackScroll(&a.settingsScroll).Children(func() {
					ui.Row(c).FillWidth().Justify(ui.Center).Padding(24, 28, 40, 28).Children(func() {
						pageEnter := motion.SmallFade()
						pageEnter.Exit = nil
						p.motion(
							ui.Column(c.Key("settings-page-"+string(a.settingsSection))).Grow(1).MaxWidth(720).Gap(24),
							pageEnter,
						).Children(func() {
							switch a.settingsSection {
							case secAppearance:
								a.buildAppearancePage(c, p)
							case secGeneral:
								a.buildGeneralPage(c, p)
							case secModels:
								a.buildModelsPage(c, p)
							case secStorage:
								a.buildStoragePage(c, p)
							case secArchived:
								a.buildArchivedPage(c, p)
							case secAbout:
								a.buildAboutPage(c, p)
							}
						})
					})
				})
			})
		})
	})
}

func (a *app) buildSettingsNav(c *ui.Context, p palette, compact bool) {
	navWidth := float32(236)
	padX := float32(14)
	if compact {
		navWidth = 56
		padX = 8
	}
	ui.Column(c.Key("settings-nav")).Width(navWidth).Shrink(0).FillHeight().
		Background(p.sidebar).BorderWidth(0, 1, 0, 0).BorderColor(p.line).Children(func() {
		ui.Scroll(c.Key("settings-nav-scroll")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(10, padX, 16, padX).Gap(10).Children(func() {
				for _, group := range settingsNavGroups {
					ui.Column(c.Key("sgrp-" + group.title)).Gap(2).Children(func() {
						if !compact {
							ui.Text(c, group.title).FontSize(12).TextColor(p.inkMuted).Padding(8, 8, 4, 8)
						}
						for _, item := range group.items {
							selected := a.settingsSection == item.id
							button := ui.ButtonBase(c.Key("snav-" + string(item.id))).Height(32).FillWidth().Radius(p.rBtn).
								Cursor(ui.CursorPointer).Label(item.label)
							if compact {
								button.Center().Tooltip(item.label)
							} else {
								button.Padding(0, 10)
							}
							background := ui.Transparent
							if selected || button.Hovered() {
								background = p.cardHover
							}
							applyHoverColors(button.Background(background), p)
							button.Children(func() {
								if compact {
									ui.Icon(c, item.icon).Size(16, 16).TextColor(p.inkMuted)
									return
								}
								ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(9).Children(func() {
									ui.Icon(c, item.icon).Size(15.5, 15.5).TextColor(p.inkMuted)
									ui.Text(c, item.label).FontSize(13.5).TextColor(p.ink).SingleLine()
								})
							})
							id := item.id
							button.OnClick(func() {
								if a.settingsSection != id {
									a.settingsSection = id
									a.settingsScroll = ui.ScrollState{}
									if id == secStorage {
										a.refreshStorageInfo()
									}
								}
							})
						}
					})
				}
			})
		})
	})
}

func (a *app) settingsDangerButton(c *ui.Context, key, label string, p palette, onClick func()) {
	actionButton(c, p, actionButtonSpec{
		key:     key,
		label:   label,
		tone:    actionToneDangerOutline,
		size:    actionSizeMD,
		onClick: onClick,
	})
}

func (a *app) settingsSectionBlock(c *ui.Context, title string, p palette, rows func()) {
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, title).FontSize(12.5).FontWeight(500).TextColor(p.inkMuted).Padding(0, 2)
		ui.Column(c).FillWidth().Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).
			Dividers(1, p.lineSoft).Gap(1).Children(rows)
	})
}

func (a *app) settingsRow(c *ui.Context, title, detail string, p palette, control func()) {
	ui.Row(c).FillWidth().Padding(14, 16).Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink)
			if detail != "" {
				ui.Text(c, detail).FontSize(12).TextColor(p.inkFaint).Selectable()
			}
		})
		ui.Box(c).Shrink(0).Children(control)
	})
}

func (a *app) settingsButton(c *ui.Context, key, label string, p palette, onClick func()) {
	actionButton(c, p, actionButtonSpec{
		key:     key,
		label:   label,
		tone:    actionToneOutline,
		size:    actionSizeMD,
		onClick: onClick,
	})
}

func (a *app) settingsSwitch(c *ui.Context, key, label string, checked bool, p palette, onChange func(bool)) {
	plumeSwitch(c, key, label, checked, a.reduceMotion(c), p, onChange)
}
