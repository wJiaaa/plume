// 设置弹窗「外观」与「常规」页面。
package main

import (
	"fmt"
	"math"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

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
				a.setThemeSource(themeSources[selected])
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
						a.notifyPopoutWindows()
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
					drawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, p.darkMix)
				})
				if s.Changed() {
					rounded := math.Round(val*20) / 20
					a.prefs.Contrast = &rounded
					a.savePreferences()
					a.notifyPopoutWindows()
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
					applyHoverColors(btn.Background(bg).Border(1, border), p).Children(func() {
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
				if a.setVibrancy != nil {
					a.setVibrancy(true)
				}
				a.setThemeSource(mygo.ThemeSystem)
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
