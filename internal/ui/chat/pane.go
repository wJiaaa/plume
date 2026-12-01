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

// buildWelcome 画新对话的欢迎页：三轨垂直网格将输入框卡片严格锚定在主画布几何垂直中心，
// 标志与问候语排布在输入框正上方；窗口较矮或输入多行撑高时顶轨按内容保底、底轨自然让步，
// 保证头部不超出主画布顶边且输入框不超出底边。每次回到新对话按 satin 的错峰节奏依次浮入。
func (s *State) buildWelcome(c *ui.Context, p design.Palette, props PaneProps) {
	enterFrom := ui.Pose{Y: 8, Fade: 1}

	screenKey := fmt.Sprintf("welcome-screen-%d", s.WelcomeShown)
	ui.Grid(c.Key(screenKey)).Grow(1).FillWidth().
		Columns(1).
		RowTracks(ui.Fr(1).MinContent(), ui.FitContent(), ui.Fr(1)).
		JustifyItems(ui.Center).
		Padding(16, 28, 16, 28).
		Children(func() {
			ui.Column(c).AlignItems(ui.Center).AlignSelf(ui.End).Padding(0, 0, 32, 0).Gap(16).Children(func() {
				logo := design.BrandLogo(c, "welcome-logo", props.BrandLogo, 56)
				design.AnimateFrom(c, logo, enterFrom, ui.Pose{}, design.StaggerAnimation(0))
				title := ui.Text(c, Greeting(c.Now())).FontSize(30).FontWeight(500).TextColor(p.Ink)
				design.AnimateFrom(c, title, enterFrom, ui.Pose{}, design.StaggerAnimation(1))
			})
			composer := ui.Box(c).FillWidth().MaxWidth(720).AlignSelf(ui.Center)
			design.AnimateFrom(c, composer, enterFrom, ui.Pose{}, design.StaggerAnimation(2))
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
