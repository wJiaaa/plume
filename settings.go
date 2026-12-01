package main

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/agent"
	"plume/internal/assets"
	"plume/internal/llm"
	"plume/internal/magpie"
	"plume/internal/session"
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
		tintAlpha := float32(0.60)
		if p.dark {
			tintAlpha = 0.64
		}
		tint := p.shell.Alpha(tintAlpha)
		ui.Box(c.Key("settings-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Transition(motion.BackdropFade()).
			Draw(func(painter *ui.Painter, r ui.Rect) {
				drawFrostedSurface(painter, r, 4, tint, tint, 0)
			})

		card := ui.Row(c.Key("settings-card")).Absolute().Left((windowWidth-dialogWidth)/2).Top((windowHeight-dialogHeight)/2).
			Size(dialogWidth, dialogHeight).AlignItems(ui.Stretch).
			Radius(p.rDialog).Background(p.shell).Border(1, p.lineSoft).Clip().
			Cache().Modal().Transition(motion.Dialog()).
			Role(ui.RoleDialog).Label("设置")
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
						ui.Column(c.Key("settings-page-" + string(a.settingsSection))).Grow(1).MaxWidth(720).Gap(24).
							Transition(pageEnter).Children(func() {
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
							button.Background(background).Transition(motion.HoverColors())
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

func (a *app) buildAppearancePage(c *ui.Context, p palette) {
	reduced := a.reduceMotion(c)
	a.settingsSectionBlock(c, "主题与配色", p, func() {
		a.settingsRow(c, "界面主题", "跟随系统，或固定浅色、深色", p, func() {
			selected := 0
			for i, source := range themeSources {
				if string(source) == a.prefs.Theme {
					selected = i
				}
			}
			if plumeSegmented(c, "set-theme", &selected, themeLabels, false, reduced, p) {
				a.prefs.Theme = string(themeSources[selected])
				mygo.Theme.SetSource(themeSources[selected])
				a.savePreferences()
			}
		})
		a.settingsRow(c, "强调色", "按钮、选中和运行中的呼吸点都用这个颜色", p, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				for i, preset := range accentPresets {
					dot := ui.ButtonBase(c.Key(fmt.Sprintf("accent-%d", i))).Size(24, 24).Radius(p.rSM).Center().
						Cursor(ui.CursorPointer).Label(preset.name).Tooltip(preset.name)
					if a.prefs.Accent == i {
						dot.Border(2, p.ink)
					}
					dot.Children(func() {
						ui.Box(c).Size(15, 15).Radius(p.rXS).Background(preset.color)
					})
					index := i
					dot.OnClick(func() {
						a.prefs.Accent = index
						a.savePreferences()
					})
				}
			})
		})
		a.settingsRow(c, "界面对比度", "调整侧栏、分隔线与浮层的层级反差", p, func() {
			val := a.prefs.contrastValue()
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				s := ui.SliderBase(c.Key("set-contrast"), &val, 0, 1).Width(132).Height(22).Padding(0, 8).
					Cursor(ui.CursorPointer).Label("界面对比度")
				s.Draw(func(painter *ui.Painter, r ui.Rect) {
					trackX := r.X + 8
					trackW := max(float32(1), r.W-16)
					cy := r.Y + r.H/2
					ratio := float32(min(max(val, 0), 1))
					painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW, H: 4}, p.line, 2)
					painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW * ratio, H: 4}, p.accent, 2)
					cx := trackX + trackW*ratio
					drawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, p.dark)
				})
				if s.Changed() {
					rounded := math.Round(val*20) / 20
					a.prefs.Contrast = &rounded
					a.savePreferences()
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(val*100)))).FontSize(12).TextColor(p.inkMuted).FontFeatures("tnum").Width(34)
			})
		})
		if runtime.GOOS == "darwin" {
			a.settingsRow(c, "窗口毛玻璃", "主窗口的侧栏和四周透出 macOS 的窗口材质，关掉后用不透明的主题色", p, func() {
				a.settingsSwitch(c, "set-vibrancy", "窗口毛玻璃", a.prefs.vibrancyEnabled(), p, a.setWindowVibrancy)
			})
		}
	})

	a.settingsSectionBlock(c, "排版与代码", p, func() {
		a.settingsRow(c, "界面字号", "对话正文和输入框基准字号（px）", p, func() {
			selected := 1
			cur := int(a.prefs.fontSizeValue())
			for i, v := range fontSizeOptions {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-fontsize", &selected, fontSizeLabels, false, reduced, p) {
				a.prefs.FontSize = fontSizeOptions[selected]
				a.savePreferences()
			}
		})
		a.settingsRow(c, "对话宽度", "宽屏下减少正文两侧留白", p, func() {
			selected := 0
			if a.prefs.WideChat {
				selected = 1
			}
			if plumeSegmented(c, "set-chatwidth", &selected, widthLabels, false, reduced, p) {
				a.prefs.WideChat = selected == 1
				a.savePreferences()
			}
		})
		a.settingsRow(c, "代码高亮主题", "作用于回复里的代码块语法着色", p, func() {
			cur := a.prefs.codeThemeID()
			ui.Row(c).Wrap().Gap(6).Justify(ui.End).MaxWidth(340).Children(func() {
				for _, preset := range codeThemePresets {
					pr := preset
					selected := pr.id == cur
					btn := ui.ButtonBase(c.Key("codetheme-"+pr.id)).Height(26).Padding(0, 9).Radius(p.rSM).
						Center().Cursor(ui.CursorPointer).Label(pr.name)
					bg := ui.Transparent
					border := p.line
					fg := p.inkMuted
					if selected {
						bg = p.accentDim
						border = p.accent.Alpha(0.55)
						fg = p.accent
					} else if btn.Hovered() {
						bg = p.cardHover
						fg = p.ink
					}
					btn.Background(bg).Border(1, border).Transition(motion.HoverColors()).Children(func() {
						ui.Text(c, pr.name).FontSize(12).TextColor(fg).SingleLine()
					})
					btn.OnClick(func() {
						a.prefs.CodeTheme = pr.id
						a.savePreferences()
					})
				}
			})
		})
		a.settingsRow(c, "代码字号", "代码块与行内代码参考字号（px）", p, func() {
			selected := 1
			cur := int(a.prefs.codeFontSizeValue())
			for i, v := range codeFontSizeOptions {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-codefontsize", &selected, codeFontSizeLabels, false, reduced, p) {
				a.prefs.CodeFontSize = codeFontSizeOptions[selected]
				a.savePreferences()
			}
		})
	})

	a.settingsSectionBlock(c, "动效与指示", p, func() {
		a.settingsRow(c, "运行指示", "侧栏行首表示正在执行的图标样式", p, func() {
			selected := 0
			if a.prefs.runningIndicatorStyle() == "spinner" {
				selected = 1
			}
			if plumeSegmented(c, "set-runstyle", &selected, runStyleLabels, false, reduced, p) {
				a.prefs.RunningIndicator = runStyleValues[selected]
				a.savePreferences()
			}
		})
		a.settingsRow(c, "减少动态效果", "关闭滑入和弹性过渡，直接切换到位", p, func() {
			selected := 0
			cur := a.prefs.reduceMotionMode()
			for i, v := range reduceMotionValues {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-reducemotion", &selected, reduceMotionLabels, false, reduced, p) {
				a.prefs.ReduceMotion = reduceMotionValues[selected]
				a.savePreferences()
			}
		})
		a.settingsRow(c, "恢复外观默认", "重置配色、对比度、字号、代码主题与动效偏好", p, func() {
			a.settingsButton(c, "reset-appearance", "恢复默认", p, func() {
				a.prefs.Theme = string(mygo.ThemeSystem)
				a.prefs.Accent = 0
				a.prefs.Contrast = nil
				a.prefs.FontSize = 0
				a.prefs.WideChat = false
				a.prefs.CodeTheme = ""
				a.prefs.CodeFontSize = 0
				a.prefs.RunningIndicator = ""
				a.prefs.ReduceMotion = ""
				a.prefs.Vibrancy = nil
				mygo.Theme.SetSource(mygo.ThemeSystem)
				if a.setVibrancy != nil {
					a.setVibrancy(true)
				}
				a.savePreferences()
				a.pushToast(ui.Toast{Title: "已恢复默认外观", Type: "success"})
			})
		})
	})
}

func (a *app) buildGeneralPage(c *ui.Context, p palette) {
	reduced := a.reduceMotion(c)
	a.settingsSectionBlock(c, "对话与模型行为", p, func() {
		a.settingsRow(c, "智能标题总结", "首条长消息发出后，后台自动概括简短会话标题（不覆盖手动改过的名）", p, func() {
			a.settingsSwitch(c, "set-autotitle", "智能标题总结", a.prefs.autoTitleEnabled(), p, func(on bool) {
				a.prefs.AutoTitle = boolPtr(on)
				a.savePreferences()
			})
		})
		a.settingsRow(c, "默认推理强度", "发送请求时使用的思考预算，也可在输入框右侧随时调整", p, func() {
			selected := 0
			cur := a.prefs.thinkingEffort()
			for i, v := range thinkingValues {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-thinking", &selected, thinkingLabels, false, reduced, p) {
				a.prefs.ThinkingEffort = string(thinkingValues[selected])
				a.savePreferences()
			}
		})
		a.settingsRow(c, "显示思考过程", "在对话里显示模型的推理，点开能看全文。关闭时只在底部看到它正在思考。", p, func() {
			a.settingsSwitch(c, "set-show-thinking", "显示思考过程", a.prefs.ShowThinking, p, func(on bool) {
				a.prefs.ShowThinking = on
				a.savePreferences()
			})
		})
		a.settingsRow(c, "默认权限模式", "控制编程 Agent 读写文件与执行命令的审批与沙箱级别（项目 .plume/config.json 只可收紧）", p, func() {
			selected := 1
			cur := a.prefs.permissionMode()
			for i, v := range permissionValues {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-permission", &selected, permissionLabels, false, reduced, p) {
				a.requestPermissionModeChange(permissionValues[selected])
			}
		})
	})

	a.settingsSectionBlock(c, "请求重试", p, func() {
		pol := a.prefs.retryPolicy()
		a.settingsRow(c, "自动重试", "遇到网络断连、限流（429）或 5xx 上游故障时按退避策略自动重发", p, func() {
			a.settingsSwitch(c, "set-retry-en", "自动重试", pol.Enabled, p, func(on bool) {
				a.prefs.RetryEnabled = boolPtr(on)
				a.savePreferences()
			})
		})
		if pol.Enabled {
			a.settingsRow(c, "最大重试次数", "同一轮请求在输出正文前最多自动重发的次数", p, func() {
				selected := 2
				for i, n := range retryAttemptOptions {
					if n == pol.MaxRetries {
						selected = i
					}
				}
				if plumeSegmented(c, "set-retry-max", &selected, retryAttemptLabels, false, reduced, p) {
					a.prefs.RetryMaxAttempts = retryAttemptOptions[selected]
					a.savePreferences()
				}
			})
		}
	})

	a.settingsSectionBlock(c, "桌面与电源", p, func() {
		a.settingsRow(c, "系统通知", "窗口不在前台时，会话跑完或出错发系统桌面通知", p, func() {
			a.settingsSwitch(c, "set-notify", "系统通知", a.prefs.notificationsEnabled(), p, func(on bool) {
				a.prefs.SystemNotifications = boolPtr(on)
				a.savePreferences()
			})
		})
		a.settingsRow(c, "运行时防止休眠", "有会话正在生成回复期间保持系统唤醒，全部结束后自动释放", p, func() {
			a.settingsSwitch(c, "set-keepawake", "运行时防止休眠", a.prefs.keepAwakeEnabled(), p, func(on bool) {
				a.prefs.KeepAwake = boolPtr(on)
				a.savePreferences()
				a.syncKeepAwake()
			})
		})
		if a.setOpenAtLogin != nil {
			a.settingsRow(c, "开机时启动", "登录系统后自动启动 Plume", p, func() {
				a.settingsSwitch(c, "set-open-at-login", "开机时启动", a.isOpenAtLogin(), p, func(on bool) {
					a.toggleOpenAtLogin(on)
				})
			})
		}
	})
}

func (a *app) buildModelsPage(c *ui.Context, p palette) {
	agentDir := magpie.AgentDir(a.dataDir)
	a.settingsSectionBlock(c, "Magpie", p, func() {
		a.settingsRow(c, "连接状态", "模型都来自 Magpie 的网关：Magpie 在 Agent 页换了模型或改了网关，Plume 当场跟上", p, func() {
			text, color := "未连接", p.inkFaint
			switch {
			case a.gatewayError != "":
				text, color = "读不了网关配置", p.danger
			case a.gateway.Connected:
				text, color = fmt.Sprintf("已连接 · %d 个模型", len(a.gateway.Models)), p.ok
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				statusDot(c, 7, color, false)
				ui.Text(c, text).FontSize(12.5).TextColor(color).SingleLine()
			})
		})
		if a.gatewayError != "" {
			ui.Row(c).FillWidth().Padding(0, 16, 14, 16).Children(func() {
				ui.Text(c, a.gatewayError).FontSize(12).TextColor(p.danger).Selectable()
			})
		}
		a.settingsRow(c, "Agent 插件文件夹", agentDir, p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsButton(c, "copy-agent-dir", "复制路径", p, func() {
					mygo.Clipboard.WriteText(agentDir)
					a.pushToast(ui.Toast{Title: "已复制路径", Type: "success"})
				})
				a.settingsButton(c, "show-agent-dir", "在访达中显示", p, func() { mygo.Shell.ShowItemInFolder(agentDir) })
			})
		})
		ui.Column(c).FillWidth().Padding(14, 16).Gap(4).Children(func() {
			ui.Text(c, "怎么连接").FontSize(13.5).FontWeight(500).TextColor(p.ink)
			ui.Text(c, "1. 打开 Magpie 的「设置 → 插件」，添加上面这个文件夹。").FontSize(12.5).TextColor(p.inkMuted)
			ui.Text(c, "2. 在 Magpie 的 Agent 页给「Plume (mygo)」选一个模型。").FontSize(12.5).TextColor(p.inkMuted)
		})
	})
	if _, ok := a.activeModel(); !ok {
		return
	}
	a.settingsSectionBlock(c, "模型", p, func() {
		a.settingsRow(c, "当前模型", "新对话和输入框用这个；和输入框共用一份模型菜单", p, func() {
			a.buildSettingsModelSelect(c, p)
		})
		for _, model := range a.models {
			detail := model.modelID
			if model.window != "" {
				detail += " · " + model.window + " 上下文"
			}
			if model.id == "magpie/"+a.gateway.DefaultModel {
				detail += " · Magpie 给 Plume 选的"
			}
			a.settingsRow(c, model.name, detail, p, func() {})
		}
	})
}

func formatBytes(n int64) string {
	switch {
	case n >= 1024*1024*1024:
		return fmt.Sprintf("%.2f GB", float64(n)/(1024*1024*1024))
	case n >= 1024*1024:
		return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (a *app) buildStoragePage(c *ui.Context, p palette) {
	stats := a.storageStats
	summary := "读取中…"
	if a.storageLoaded {
		summary = fmt.Sprintf("%s · %d 个会话（其中 %d 个已归档）· %d 条消息",
			formatBytes(stats.SizeBytes), stats.SessionCount, stats.ArchivedCount, stats.MessageCount)
	}
	a.settingsSectionBlock(c, "会话记录", p, func() {
		a.settingsRow(c, "本地数据库", stats.Path, p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsButton(c, "storage-refresh", "刷新", p, a.refreshStorageInfo)
				if stats.Path != "" {
					a.settingsButton(c, "storage-reveal", "在访达中显示", p, func() { mygo.Shell.ShowItemInFolder(stats.Path) })
				}
			})
		})
		a.settingsRow(c, "当前占用", summary, p, func() {
			a.settingsButton(c, "storage-export-all", "导出全部 (SQLite)", p, a.exportAllSQLite)
		})
	})

	a.settingsSectionBlock(c, "清理旧会话", p, func() {
		a.settingsRow(c, "按最后更新时间清理", "永久删除早于所选时间段的会话及其消息，操作不可撤销", p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsDangerButton(c, "purge-90d", "清理 90 天前", p, func() { a.purgeSessionsOlderThan(90) })
				a.settingsDangerButton(c, "purge-30d", "清理 30 天前", p, func() { a.purgeSessionsOlderThan(30) })
				a.settingsDangerButton(c, "purge-7d", "清理 7 天前", p, func() { a.purgeSessionsOlderThan(7) })
			})
		})
	})
}

var (
	aboutBrandLogoOnce sync.Once
	aboutBrandLogo     *ui.Bitmap
)

func aboutBrandLogoBitmap() *ui.Bitmap {
	aboutBrandLogoOnce.Do(func() {
		if bmp, err := ui.DecodeBitmap(assets.BrandLogoPNG()); err == nil {
			aboutBrandLogo = bmp
		}
	})
	return aboutBrandLogo
}

func (a *app) buildAboutPage(c *ui.Context, p palette) {
	statusDesc := fmt.Sprintf("v%s (mygo 原生版)", a.appVersionString())
	switch a.upd.status {
	case updateChecking:
		statusDesc += " · 正在检查更新…"
	case updateUpToDate:
		statusDesc += " · 已是最新版本"
	case updateAvailable:
		statusDesc += fmt.Sprintf(" · 发现新版本 v%s", a.upd.version)
	case updateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		statusDesc += fmt.Sprintf(" · 正在下载 v%s（%d%%）", a.upd.version, pct)
	case updateReady:
		statusDesc += fmt.Sprintf(" · v%s 已下载就绪，重启后生效", a.upd.version)
	case updateUnsupported:
		statusDesc += " · 当前构建未启用自动更新"
	case updateError:
		statusDesc += " · 检查或下载失败"
	}

	a.settingsSectionBlock(c, "Plume", p, func() {
		ui.Row(c.Key("about-brand-row")).FillWidth().Padding(14, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			if logo := aboutBrandLogoBitmap(); logo != nil {
				ui.Image(c.Key("about-brand-logo"), logo).Size(36, 36).Radius(p.rBtn).Fit(ui.Contain).Shrink(0)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "Plume").FontSize(14.5).FontWeight(600).TextColor(p.ink)
				ui.Text(c, "原生 AI 工作台 · MyGo").FontSize(12).TextColor(p.inkFaint)
			})
		})
		a.settingsRow(c, "版本与更新", statusDesc, p, func() {
			switch a.upd.status {
			case updateChecking:
				a.settingsButton(c, "update-checking", "检查中…", p, func() {})
			case updateAvailable:
				a.settingsButton(c, "update-install", "下载并安装", p, a.installPendingUpdate)
			case updateDownloading:
				a.settingsButton(c, "update-cancel", "取消下载", p, func() {
					if a.upd.cancel != nil {
						a.upd.cancel()
					}
				})
			case updateReady:
				a.settingsButton(c, "update-relaunch", "立即重启", p, a.relaunchForUpdate)
			default:
				a.settingsButton(c, "update-check", "检查更新", p, func() { a.checkForUpdates(true) })
			}
		})

		if a.upd.status == updateDownloading {
			ratio := a.updateProgressRatio()
			ui.Box(c.Key("update-progress-track")).FillWidth().Height(4).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, p.lineSoft, 2)
				if ratio > 0 {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, p.accent, 2)
				}
			})
		}
		if a.upd.status == updateError && a.upd.errText != "" {
			ui.Text(c, a.upd.errText).FontSize(12).TextColor(p.danger)
		}
		if a.upd.notes != "" && (a.upd.status == updateAvailable || a.upd.status == updateDownloading || a.upd.status == updateReady) {
			ui.Column(c.Key("update-notes")).FillWidth().Padding(10, 12).Gap(4).Radius(p.rBtn).
				Background(p.card).Border(1, p.lineSoft).Children(func() {
				ui.Text(c, fmt.Sprintf("v%s 更新内容", a.upd.version)).FontSize(12.5).FontWeight(600).TextColor(p.ink)
				ui.Text(c, a.upd.notes).FontSize(12).LineHeight(1.5).TextColor(p.inkMuted)
			})
		}

		freqHours := []int{0, 1, 6, 12, 24}
		freqLabels := []string{"仅手动", "1 小时", "6 小时", "12 小时", "24 小时"}
		curHours := a.prefs.updateCheckHours()
		freqIdx := 2
		for i, h := range freqHours {
			if h == curHours {
				freqIdx = i
				break
			}
		}
		a.settingsRow(c, "自动检查更新频率", "后台定期检查新版本并在活动栏底部提示", p, func() {
			if plumeSegmented(c, "set-update-freq", &freqIdx, freqLabels, false, a.reduceMotion(c), p) {
				a.prefs.UpdateCheckHours = intPtr(freqHours[freqIdx])
				a.savePreferences()
			}
		})

		a.settingsRow(c, "运行环境", fmt.Sprintf("%s · %s/%s · MyGo v0.10.0", runtime.Version(), runtime.GOOS, runtime.GOARCH), p, func() {})
		a.settingsRow(c, "数据目录", a.dataDir, p, func() {
			a.settingsButton(c, "show-data-dir", "在访达中显示", p, func() { mygo.Shell.ShowItemInFolder(a.dataDir) })
		})
	})
}

func (a *app) buildArchivedPage(c *ui.Context, p palette) {
	allArchived := make([]session.Summary, 0)
	for _, s := range a.sessions {
		if s.Archived {
			allArchived = append(allArchived, s)
		}
	}
	sort.SliceStable(allArchived, func(i, j int) bool { return allArchived[i].UpdatedAt > allArchived[j].UpdatedAt })

	query := strings.ToLower(strings.TrimSpace(a.archivedQuery))
	archived := make([]session.Summary, 0, len(allArchived))
	for _, s := range allArchived {
		if query == "" || strings.Contains(strings.ToLower(s.Title), query) {
			archived = append(archived, s)
		}
	}

	// 顶部搜索与批量工具栏
	if len(allArchived) > 0 {
		ui.Row(c.Key("arch-toolbar")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			searchInputBox(c, p, searchInputSpec{
				boxKey:      "arch-search-box",
				inputKey:    "arch-search-input",
				clearKey:    "arch-search-clear",
				query:       &a.archivedQuery,
				label:       "搜索已归档聊天",
				placeholder: "按标题筛选已归档聊天…",
				clearLabel:  "清空搜索",
				height:      32,
				fontSize:    13,
				iconSize:    13.5,
				padX:        10,
			})
			if len(allArchived) > 1 {
				selLabel := "批量选择"
				if a.archivedSelectMode {
					selLabel = "完成选择"
				}
				a.settingsButton(c, "arch-toggle-select", selLabel, p, func() {
					a.archivedSelectMode = !a.archivedSelectMode
					if !a.archivedSelectMode {
						clear(a.archivedSelected)
					}
				})
			}
			a.settingsDangerButton(c, "arch-clear-all", "清空全部", p, func() {
				a.archivedClearConfirm = true
			})
		})
	}

	// 批量操作条
	if a.archivedSelectMode && len(archived) > 0 {
		selectedIDs := make([]string, 0)
		for _, s := range archived {
			if a.archivedSelected[s.ID] {
				selectedIDs = append(selectedIDs, s.ID)
			}
		}
		allChecked := len(selectedIDs) == len(archived)
		ui.Row(c.Key("arch-batch-bar")).FillWidth().Padding(8, 12).Radius(p.rCard).
			Background(p.card).Border(1, p.lineSoft).Gap(8).AlignItems(ui.Center).Children(func() {
			toggleAllLabel := "全选"
			if allChecked {
				toggleAllLabel = "取消全选"
			}
			a.settingsButton(c, "arch-sel-all", toggleAllLabel, p, func() {
				if allChecked {
					clear(a.archivedSelected)
					return
				}
				for _, s := range archived {
					a.archivedSelected[s.ID] = true
				}
			})
			ui.Text(c, fmt.Sprintf("已选 %d 项", len(selectedIDs))).FontSize(12.5).TextColor(p.inkMuted)
			ui.Spacer(c)
			if len(selectedIDs) > 0 {
				a.settingsButton(c, "arch-batch-restore", "批量取消归档", p, func() {
					for _, id := range selectedIDs {
						a.setSessionArchived(id, false)
					}
					clear(a.archivedSelected)
					a.archivedSelectMode = false
				})
				a.settingsDangerButton(c, "arch-batch-delete", "批量删除", p, func() {
					for _, id := range selectedIDs {
						a.deleteSession(id)
					}
					clear(a.archivedSelected)
					a.archivedSelectMode = false
				})
			}
		})
	}

	a.settingsSectionBlock(c, fmt.Sprintf("已归档的聊天（%d）", len(archived)), p, func() {
		if len(archived) == 0 {
			emptyMsg := "没有已归档的聊天"
			if query != "" {
				emptyMsg = "没有匹配的已归档聊天"
			}
			ui.Box(c).FillWidth().Padding(28, 16).Center().Children(func() {
				ui.Text(c, emptyMsg).FontSize(13).TextColor(p.inkFaint)
			})
			return
		}
		now := c.Now()
		for _, item := range archived {
			s := item
			title := s.Title
			if title == "" {
				title = "新会话"
			}
			detail := fmt.Sprintf("%d 条消息 · %s", s.MessageCount, sessionAge(time.UnixMilli(s.UpdatedAt), now))
			ui.Row(c.Key("arch-"+s.ID)).FillWidth().Padding(12, 16).Gap(12).AlignItems(ui.Center).Children(func() {
				if a.archivedSelectMode {
					checked := a.archivedSelected[s.ID]
					cb := ui.ButtonBase(c.Key("arch-cb-"+s.ID)).Size(22, 22).Radius(p.rSM).Center().
						Cursor(ui.CursorPointer).Label("选择 " + title)
					icon, col := iconSquare, p.inkFaint
					if checked {
						icon, col = iconCheckSquare, p.accent
					}
					cb.Children(func() { ui.Icon(c, icon).Size(15, 15).TextColor(col) })
					cb.OnClick(func() {
						if a.archivedSelected[s.ID] {
							delete(a.archivedSelected, s.ID)
						} else {
							a.archivedSelected[s.ID] = true
						}
					})
				}

				openBtn := ui.ButtonBase(c.Key("arch-open-"+s.ID)).Grow(1).MinWidth(0).Radius(p.rSM).Padding(4, 6).
					Cursor(ui.CursorPointer).Label("打开归档会话「" + title + "」")
				if openBtn.Hovered() {
					openBtn.Background(p.cardHover)
				}
				openBtn.Transition(motion.HoverColors()).Children(func() {
					ui.Column(c).FillWidth().Gap(3).Children(func() {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							if s.Pinned {
								ui.Icon(c, iconPin).Size(12, 12).TextColor(p.inkFaint).Shrink(0)
							}
							ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
						})
						ui.Text(c, detail).FontSize(12).TextColor(p.inkFaint).SingleLine()
					})
				})
				openBtn.OnClick(func() {
					if a.archivedSelectMode {
						if a.archivedSelected[s.ID] {
							delete(a.archivedSelected, s.ID)
						} else {
							a.archivedSelected[s.ID] = true
						}
						return
					}
					a.settingsOpen = false
					a.openSession(s.ID)
				})

				if !a.archivedSelectMode {
					ui.Row(c).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
						a.settingsButton(c, "arch-restore-"+s.ID, "取消归档", p, func() {
							a.setSessionArchived(s.ID, false)
						})
						a.settingsDangerButton(c, "arch-del-"+s.ID, "删除", p, func() {
							a.openSessionDeleteConfirm(s)
						})
					})
				}
			})
		}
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
