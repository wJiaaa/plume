package chat

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/design"
)

// freshWindow 内发生的变化才播入场：消息流是 List，行滚出再滚回来会重新构建，不能每次都重播。
const freshWindow = 400 * time.Millisecond

// 对话区：欢迎页、消息流和输入框，取自 go-motion 验证 demo 的 chat.go（对齐旧 Plume 的 Transcript.tsx、composer.css）。

// BuildPane 画右边的对话卡片：没有消息时是欢迎页，有了是消息流加底部输入框。
func (s *State) BuildPane(c *ui.Context, p design.Palette, props PaneProps) {
	view := props.Session
	ui.Column(c.Key("chat-pane")).Grow(1).MinWidth(0).FillHeight().Background(p.Shell).Children(func() {
		if props.ErrorText != "" {
			ui.Row(c.Key("error-banner")).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.Danger.Alpha(0.10)).
				Transition(motion.Collapse()).Children(func() {
				ui.Text(c, props.ErrorText).FontSize(12.5).TextColor(p.Danger).Selectable().Grow(1).MinWidth(0)
				dismiss := ui.ButtonBase(c.Key("error-dismiss")).Size(22, 22).Radius(p.RSM).Center().Cursor(ui.CursorPointer).Label("关闭提示")
				dismiss.Children(func() {
					ui.Icon(c, design.IconClose).Size(12, 12).TextColor(p.Danger)
				})
				dismiss.OnClick(func() {
					if props.OnDismissError != nil {
						props.OnDismissError()
					}
				})
			})
		}
		switch {
		case view != nil && view.Loading:
			ui.Box(c).Grow(1)
		case view == nil || len(view.Messages) == 0:
			s.buildWelcome(c, p, props)
		default:
			s.buildTranscript(c, view, p)
			s.buildComposer(c, p, props, false)
		}
	})
}

// buildWelcome 画新对话的欢迎页：问候、副标题和居中的输入框，每次回到新对话按 satin 的错峰节奏依次浮入。
func (s *State) buildWelcome(c *ui.Context, p design.Palette, props PaneProps) {
	subtitle := "今天想做点什么？"
	if !props.HasModel {
		subtitle = "先在设置 › 模型里把 Plume 接到 Magpie"
	}
	enterFrom := ui.Pose{Y: 8, Fade: 1}

	screenKey := fmt.Sprintf("welcome-screen-%d", s.WelcomeShown)
	ui.Column(c.Key(screenKey)).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Padding(0, 28, 48, 28).Gap(24).Children(func() {
		ui.Column(c).AlignItems(ui.Center).Gap(12).Children(func() {
			brand := ui.Column(c.Key("welcome-brand")).AlignItems(ui.Center).Gap(8)
			design.AnimateFrom(c, brand, enterFrom, ui.Pose{}, design.StaggerAnimation(0))
			brand.Children(func() {
				design.BrandLogo(c, "welcome-logo", props.BrandLogo, 56)
				ui.Text(c, design.AppName).FontSize(13).FontWeight(500).TextColor(p.InkMuted).SingleLine()
			})
			ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
				title := ui.Text(c, Greeting(c.Now())).FontSize(30).FontWeight(500).TextColor(p.Ink)
				design.AnimateFrom(c, title, enterFrom, ui.Pose{}, design.StaggerAnimation(1))
				line := ui.Text(c, subtitle).FontSize(13.5).TextColor(p.InkFaint)
				design.AnimateFrom(c, line, enterFrom, ui.Pose{}, design.StaggerAnimation(2))
			})
		})
		composer := ui.Box(c).FillWidth().MaxWidth(720)
		design.AnimateFrom(c, composer, enterFrom, ui.Pose{}, design.StaggerAnimation(3))
		composer.Children(func() {
			s.buildComposer(c, p, props, true)
		})
	})
}

// Greeting 按当前本地小时返回欢迎页时段问候语。
func Greeting(now time.Time) string {
	switch hour := now.Hour(); {
	case hour >= 5 && hour < 12:
		return "早上好"
	case hour >= 12 && hour < 18:
		return "下午好"
	}
	return "晚上好"
}
