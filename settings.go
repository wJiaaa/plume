package main

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/magpie"
)

// 设置弹窗，取自 go-motion 验证 demo 的 settings.go（对齐旧 Plume 的 SettingsDialog.tsx、overlay.css）。
// demo 里的 satin 控件换成了这里自己的；只留下现在有实际作用的几页。

// settingsFrostShader 复刻旧 Plume 的 .plume-scrim-frost：原生画布上 4px 实时毛玻璃，混上窗口底色（深色 64%、浅色 60%）。
// 淡入淡出由遮罩元素的过渡管，着色器只画到位时的样子。
var settingsFrostShader = shader.MustCompile(`package main

var Tint vec4

func Fragment(dst vec4, pos vec2) vec4 {
	b := backdropSample(pos)
	srcRGB := b.rgb / max(b.a, 0.001)
	blurLayer := vec4(mix(srcRGB, Tint.rgb, Tint.a), 1.0)
	holeLayer := vec4(Tint.rgb*Tint.a, Tint.a)
	return mix(holeLayer, blurLayer, b.a)
}
`)

type settingsSectionID string

const (
	secAppearance settingsSectionID = "appearance"
	secModels     settingsSectionID = "models"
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
		{id: secModels, label: "模型", icon: iconLayers},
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
	themeSources = []mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}
	themeLabels  = []string{"跟随系统", "浅色", "深色"}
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

// buildSettingsOverlay 对齐旧 Plume 的 SettingsDialog：磨砂遮罩上一张卡片。点卡片外、Esc、⌘, 关掉。
// 遮罩和卡片是浮层里并列的两个元素，各带 satin 的过渡（遮罩 BackdropFade，卡片 Dialog）：
// 打开时它们刚出现、播 Enter；关上时不再构建，副本自己播完 Exit，退场途中不拦点击，整个过程只重绘。
func (a *app) buildSettingsOverlay(c *ui.Context, p palette) {
	if !a.settingsOpen {
		return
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
				if painter.Accelerated() {
					settingsFrostShader.Draw(painter, r, shader.Options{
						BackdropBlur: 4,
						Uniforms:     map[string]any{"Tint": tint},
					})
					return
				}
				painter.Fill(r, tint, 0)
			})

		// 卡片自己是模态的：焦点关在里面，点到外面（遮罩上）就关。整张缓存成一张位图合成，过渡淡入时里面的控件不互相透底。
		card := ui.Row(c.Key("settings-card")).Absolute().Left((windowWidth-dialogWidth)/2).Top((windowHeight-dialogHeight)/2).
			Size(dialogWidth, dialogHeight).AlignItems(ui.Stretch).
			Radius(p.rDialog).Background(p.shell).Border(1, p.lineSoft).Clip().
			Cache().Modal().Transition(motion.Dialog()).
			Role(ui.RoleDialog).Label("设置")
		if p.dark {
			card.Shadow(0, 4, 8, 0, ui.RGBA(0, 0, 0, 0.24)).Shadow(0, 12, 28, -2, ui.RGBA(0, 0, 0, 0.24))
		} else {
			card.Shadow(0, 4, 8, 0, ui.RGBA(11, 11, 11, 0.08)).Shadow(0, 12, 28, -2, ui.RGBA(11, 11, 11, 0.08))
		}
		if !a.modelMenuOpen && (card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) || card.OverlayShortcut(ui.Cmd, ui.KeyComma)) {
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
					closeButton := ui.ButtonBase(c.Key("settings-close")).Size(30, 30).Radius(p.rBtn).Center().
						Cursor(ui.CursorPointer).Label("关闭设置").Tooltip("关闭 (Esc)")
					background := ui.Transparent
					foreground := p.inkMuted
					if closeButton.Hovered() {
						background = p.cardHover
						foreground = p.ink
					}
					closeButton.Background(background).Transition(motion.HoverColors())
					closeButton.Children(func() {
						ui.Icon(c, iconClose).Size(15, 15).TextColor(foreground)
					})
					closeButton.OnClick(func() {
						a.modelMenuOpen = false
						a.settingsOpen = false
					})
				})
				ui.Scroll(c.Key("settings-scroll")).Grow(1).MinHeight(0).TrackScroll(&a.settingsScroll).Children(func() {
					ui.Row(c).FillWidth().Justify(ui.Center).Padding(24, 28, 40, 28).Children(func() {
						// 换页时新页轻轻浮入；旧页不留副本，直接换下，免得两页叠在一起。
						pageEnter := motion.SmallFade()
						pageEnter.Exit = nil
						ui.Column(c.Key("settings-page-" + string(a.settingsSection))).Grow(1).MaxWidth(720).Gap(24).
							Transition(pageEnter).Children(func() {
							switch a.settingsSection {
							case secAppearance:
								a.buildAppearancePage(c, p)
							case secModels:
								a.buildModelsPage(c, p)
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
									// 选中不加粗，底色已经说明了是哪一章（对齐旧 Plume 的 pages.tsx）。
									ui.Text(c, item.label).FontSize(13.5).TextColor(p.ink).SingleLine()
								})
							})
							id := item.id
							button.OnClick(func() {
								if a.settingsSection != id {
									a.settingsSection = id
									a.settingsScroll = ui.ScrollState{}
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
	a.settingsSectionBlock(c, "主题与配色", p, func() {
		a.settingsRow(c, "界面主题", "跟随系统，或固定浅色、深色", p, func() {
			selected := 0
			for i, source := range themeSources {
				if string(source) == a.prefs.Theme {
					selected = i
				}
			}
			if plumeSegmented(c, "set-theme", &selected, themeLabels, false, p) {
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
				ui.Box(c).Size(7, 7).Radius(3.5).Background(color)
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
				a.settingsButton(c, "copy-agent-dir", "复制路径", p, func() { mygo.Clipboard.WriteText(agentDir) })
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

func (a *app) buildAboutPage(c *ui.Context, p palette) {
	ui.Row(c.Key("about-brand")).FillWidth().Padding(4, 2).Gap(16).AlignItems(ui.Center).Children(func() {
		plumeBrandLogo(c, "about-logo", 56)
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, appName).FontSize(20).FontWeight(600).TextColor(p.ink).SingleLine()
				ui.Text(c, "v"+appVersion).FontSize(12.5).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine()
			})
			ui.Text(c, "原生桌面对话客户端").FontSize(13).TextColor(p.inkMuted)
		})
	})
	a.settingsSectionBlock(c, "存储", p, func() {
		a.settingsRow(c, "数据目录", a.dataDir, p, func() {
			a.settingsButton(c, "show-data-dir", "在访达中显示", p, func() { mygo.Shell.ShowItemInFolder(a.dataDir) })
		})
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

// settingsButton 是设置页里的次要按钮：描边、悬停时填底。
func (a *app) settingsButton(c *ui.Context, key, label string, p palette, onClick func()) {
	button := ui.ButtonBase(c.Key(key)).Height(28).Padding(0, 10).Radius(p.rBtn).Center().
		Border(1, p.line).Cursor(ui.CursorPointer).Label(label)
	background := ui.Transparent
	if button.Hovered() {
		background = p.cardHover
	}
	button.Background(background).Transition(motion.HoverColors())
	button.Children(func() {
		ui.Text(c, label).FontSize(12.5).TextColor(p.ink).SingleLine()
	})
	button.OnClick(onClick)
}
