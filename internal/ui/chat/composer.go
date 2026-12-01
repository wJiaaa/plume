package chat

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/design"
)

// buildComposer 画输入框（对齐旧 Plume 的 composer-tray）：Enter 发送，Shift+Enter 换行；在跑时发送键换成停止键。
// 从欢迎页发出第一句时播 .plume-composer-arrive（200ms 上浮淡入）。
func (s *State) buildComposer(c *ui.Context, p design.Palette, props PaneProps, centered bool) {
	canSend := props.CanSend && !props.Running && strings.TrimSpace(s.Input) != ""
	submit := func() {
		text := strings.TrimSpace(s.Input)
		if !canSend {
			return
		}
		s.Input = ""
		if props.OnSend != nil {
			props.OnSend(text)
		}
	}

	outer := ui.Row(c.Key("composer-dock")).FillWidth().Justify(ui.Center)
	if !centered {
		outer.Padding(0, 24, 18, 24)
		// 从欢迎页发出第一句时，输入框落到底部：上浮淡入。
		if !s.ComposerArriveAt.IsZero() {
			from := ui.Pose{}
			if c.Now().Sub(s.ComposerArriveAt) < freshWindow {
				from = ui.Pose{Y: 16, Fade: 1}
			}
			design.AnimateFrom(c, outer, from, ui.Pose{}, ui.Animation{Duration: motion.DurationMedium, Ease: motion.EaseOutStrong})
		}
	}
	outer.Children(func() {
		tray := ui.Column(c.Key("composer-tray")).Grow(1).MaxWidth(design.ContentMaxWidth).Radius(p.RDialog).
			Background(p.Input).Border(1, p.LineFloat).
			Shadow(0, 10, 24, -6, ui.RGBA(0, 0, 0, 0.18))
		tray.Children(func() {
			input := ui.TextAreaBase(c.Key("composer-input"), &s.Input).
				Label("消息").Placeholder("输入消息…（Enter 发送，Shift+Enter 换行）").
				PlaceholderColor(p.InkFaint).
				FontSize(14).LineHeight(1.5).TextColor(p.Ink).
				Padding(12, 16, 8, 16).Lines(2, 8).AutoFocus().
				Bind(&s.inputHandle)
			input.OnTextKey(func(key ui.TextKey) bool {
				if key.Key != ui.KeyEnter || key.Mods != 0 {
					return false
				}
				submit()
				return true
			})

			ui.Row(c).Padding(0, 12, 10, 12).AlignItems(ui.Center).Gap(6).Children(func() {
				if props.HasModel {
					if props.ModelTrigger != nil {
						props.ModelTrigger(c, p)
					}
				} else {
					buildConnectMagpieButton(c, p, props.OnConnectMagpie)
				}
				ui.Spacer(c)
				// 发送和停止是同一颗按钮：底色随状态过渡，图标用内容过渡缩放互换，都只重绘。
				action := ui.ButtonBase(c.Key("send-stop")).Size(30, 30).Radius(p.RBtn).Center().
					Transition(motion.ButtonTransition())
				icon, iconSize, iconColor := design.IconSend, float32(15), p.InkFaint
				switch {
				case props.Running:
					action.Background(p.Ink).Cursor(ui.CursorPointer).Label("停止").Tooltip("停止生成 (Esc)")
					icon, iconSize, iconColor = design.IconStop, 13, p.Shell
					action.OnClick(func() {
						if props.OnStop != nil {
							props.OnStop()
						}
					})
				case canSend:
					action.Background(p.Accent).Cursor(ui.CursorPointer).Label("发送").Tooltip("发送 (Enter)")
					iconColor = ui.RGB(255, 255, 255)
					action.OnClick(submit)
				default:
					action.Background(p.CardHover).Disabled(true).Label("发送").Tooltip("发送 (Enter)")
				}
				action.Children(func() {
					ui.Icon(c, icon).Size(iconSize, iconSize).TextColor(iconColor).ContentTransition(ui.ContentTransition{})
				})
			})
		})
	})
}

// buildConnectMagpieButton 在还没有模型时占着模型按钮的位置，点开设置里的模型页。
func buildConnectMagpieButton(c *ui.Context, p design.Palette, onClick func()) {
	button := ui.ButtonBase(c.Key("connect-magpie")).Height(28).Padding(0, 8).Radius(p.RBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("连接 Magpie").Transition(motion.HoverColors())
	if button.Hovered() {
		button.Background(p.CardHover)
	}
	button.Children(func() {
		ui.Icon(c, design.IconLayers).Size(13, 13).TextColor(p.InkMuted)
		ui.Text(c, "连接 Magpie").FontSize(13).TextColor(p.InkMuted).SingleLine()
	})
	button.OnClick(func() {
		if onClick != nil {
			onClick()
		}
	})
}
