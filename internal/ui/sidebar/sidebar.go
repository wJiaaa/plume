package sidebar

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/design"
)

// Item 是侧栏列表展示所需的一条会话摘要，解耦持久化模型。
type Item struct {
	ID        string
	Title     string
	UpdatedAt time.Time
	Running   bool
}

// State 保管侧栏跨帧持久交互态（展开开关、拖拽中状态、分组折叠与滚动位置）。
type State struct {
	Open            bool
	dragging        bool
	dragDirty       bool
	dragOvershoot   float32
	recentCollapsed bool
	scroll          ui.ScrollState
}

// NewState 返回默认展开的侧栏状态。
func NewState() State {
	return State{Open: true}
}

// Props 汇总绘制通高侧栏所需的数据与动作回调。
type Props struct {
	TopBarHeight     float32
	Width            float32
	OpenProgress     float32
	CurrentID        string
	SettingsOpen     bool
	Items            []Item
	OnNewChat        func()
	OnSelectSession  func(id string)
	OnToggleSettings func()
}

// WidthFor 给出当前窗口宽度下侧栏实际显示的宽度与拖拽上限；窗口变窄时只临时收窄，不改写偏好。
func WidthFor(preferred, windowWidth float32) (width, maxWidth float32) {
	maxWidth = design.SidebarMaxWidth
	if windowWidth > 0 {
		maxWidth = max(design.SidebarMinWidth, min(design.SidebarMaxWidth, windowWidth-design.ContentMinWidth))
	}
	norm := design.NormalizeSidebarWidth(preferred)
	return min(max(norm, design.SidebarMinWidth), maxWidth), maxWidth
}

func (s *State) finishDrag(onCommit func()) {
	if !s.dragging && !s.dragDirty {
		return
	}
	dirty := s.dragDirty
	s.dragging = false
	s.dragDirty = false
	s.dragOvershoot = 0
	if dirty && onCommit != nil {
		onCommit()
	}
}

// BuildResizer 在侧栏与对话卡片交界处放一条无可见外观的拖拽热区：悬停切左右调宽光标，拖动即时改宽，双击回默认。
func (s *State) BuildResizer(
	c *ui.Context,
	winW, preferredW, sidebarW, maxSidebarW, openProgress float32,
	onChangeWidth func(float32),
	onCommitWidth func(),
) (width float32, active bool) {
	if !s.Open || openProgress < 0.99 {
		s.finishDrag(onCommitWidth)
		return sidebarW, false
	}
	handle := ui.Box(c.Key("sidebar-resizer")).Absolute().Top(design.CardInset).Bottom(design.CardInset).Width(8).ZIndex(25).
		Cursor(ui.CursorResizeColumn).Role(ui.RoleSplitter).Label("调整侧边栏宽度")
	hovered := handle.Hovered()
	doubleClicked := handle.DoubleClicked()
	dx, _, held := handle.Dragged()

	if doubleClicked {
		s.dragging = false
		s.dragDirty = false
		s.dragOvershoot = 0
		if preferredW != design.SidebarDefaultWidth {
			preferredW = design.SidebarDefaultWidth
			if onChangeWidth != nil {
				onChangeWidth(preferredW)
			}
			if onCommitWidth != nil {
				onCommitWidth()
			}
		}
		sidebarW, _ = WidthFor(preferredW, winW)
	} else if held {
		if !s.dragging {
			s.dragging = true
			s.dragOvershoot = 0
		}
		if dx != 0 {
			want := sidebarW + dx + s.dragOvershoot
			clamped := min(max(want, design.SidebarMinWidth), maxSidebarW)
			s.dragOvershoot = want - clamped
			if clamped != preferredW {
				preferredW = clamped
				if onChangeWidth != nil {
					onChangeWidth(clamped)
				}
				s.dragDirty = true
			}
			sidebarW, _ = WidthFor(preferredW, winW)
		}
	} else if s.dragging {
		s.finishDrag(onCommitWidth)
	}

	handle.Left(sidebarW - 3)
	return sidebarW, held || hovered
}

// BuildToggle 画浮在顶行的侧栏开关：展开时在侧栏顶行右端，收起时退到后退/前进按钮右侧。
func (s *State) BuildToggle(c *ui.Context, p design.Palette, collapsedX, topBarH, sidebarW, openProgress float32, onToggle func()) {
	openX := sidebarW - 10 - 28
	x := collapsedX + (openX-collapsedX)*openProgress
	tip := "收起侧边栏 (" + design.ShortcutLabel("B") + ")"
	if !s.Open {
		tip = "展开侧边栏 (" + design.ShortcutLabel("B") + ")"
	}
	toggle := ui.ButtonBase(c.Key("sidebar-toggle")).Absolute().Left(x).Top((topBarH-28)/2).Size(28, 28).ZIndex(30).
		Radius(p.RBtn).Center().Cursor(ui.CursorPointer).Label(tip).Tooltip(tip)
	background := ui.Transparent
	foreground := p.InkFaint
	if toggle.Hovered() {
		background = p.CardHover
		foreground = p.Ink
	}
	toggle.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	// 图标左侧那格随侧栏开合淡入淡出（对齐 window-controls.tsx 的 SidebarIcon）。
	fillTarget := float32(0)
	if s.Open {
		fillTarget = 0.55
	}
	fillAlpha := toggle.AnimateTo("fill", fillTarget, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseInOut})
	iconColor := foreground
	toggle.Draw(func(painter *ui.Painter, r ui.Rect) {
		iconWidth, iconHeight := float32(15), float32(12.5)
		iconX := r.X + (r.W-iconWidth)/2
		iconY := r.Y + (r.H-iconHeight)/2
		if fillAlpha > 0.01 {
			painter.Fill(ui.Rect{X: iconX + 0.8, Y: iconY + 0.8, W: 4.8, H: iconHeight - 1.6}, iconColor.Alpha(fillAlpha), 1.5)
		}
		painter.Stroke(ui.Rect{X: iconX, Y: iconY, W: iconWidth, H: iconHeight}, iconColor, 2.4, 1.4)
		painter.Line(iconX+5.4, iconY+0.7, iconX+5.4, iconY+iconHeight-0.7, 1.3, iconColor)
	})
	toggle.OnClick(func() {
		if onToggle != nil {
			onToggle()
		}
	})
}

// BuildNavButtons 画浮在顶行红绿灯右侧的后退和前进。
func BuildNavButtons(c *ui.Context, p design.Palette, left, topBarH float32, canBack, canForward bool, onBack, onForward func()) {
	ui.Row(c.Key("nav-buttons")).Absolute().Left(left).Top((topBarH - 28) / 2).Height(28).ZIndex(30).
		AlignItems(ui.Center).Gap(4).Children(func() {
		toolbarIconButton(c, "nav-back", "后退", design.IconArrowLeft, !canBack, p, onBack)
		toolbarIconButton(c, "nav-forward", "前进", design.IconArrowRight, !canForward, p, onForward)
	})
}

func toolbarIconButton(c *ui.Context, key, tip string, icon *ui.SVG, disabled bool, p design.Palette, onClick func()) {
	button := ui.ButtonBase(c.Key(key)).Size(28, 28).Radius(p.RBtn).Center().Label(tip).Tooltip(tip).Disabled(disabled)
	if !disabled {
		button.Cursor(ui.CursorPointer)
	}
	background := ui.Transparent
	foreground := p.InkFaint
	if disabled {
		foreground = p.InkFaint.Alpha(0.50)
	} else if button.Hovered() {
		background = p.CardHover
		foreground = p.Ink
	}
	button.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	button.Children(func() {
		ui.Icon(c, icon).Size(15, 15)
	})
	button.OnClick(func() {
		if onClick != nil {
			onClick()
		}
	})
}

// BuildSidebar 画能开合的通高侧栏：外壳按动画进度裁宽度，里面定宽，字不会被挤得重排（对齐旧 Plume 的 app.tsx）。
// 侧栏没有自己的底色和描边，直接透出窗口底色，和右边的对话卡片靠卡片描边分开。
func (s *State) BuildSidebar(c *ui.Context, p design.Palette, props Props) {
	width := props.Width * props.OpenProgress
	if width < 0.5 && !s.Open {
		// 收起时不占位，留一个 0 宽的节点，里面的状态不丢。
		ui.Box(c.Key("sidebar-shell")).Width(0).Shrink(0).FillHeight().Clip()
		return
	}
	ui.Row(c.Key("sidebar-shell")).Width(width).Shrink(0).FillHeight().AlignItems(ui.Stretch).Clip().Children(func() {
		ui.Column(c.Key("sidebar-body")).Width(props.Width).Shrink(0).FillHeight().Children(func() {
			// 红绿灯和侧栏开关那一行，能拖窗口。
			ui.Box(c.Key("sidebar-top")).FillWidth().Height(props.TopBarHeight).Shrink(0).DragWindow()

			// 内容随宽度淡入淡出，并向左挪 12px（对齐 app.tsx 的 -translate-x-3 opacity-0）。
			content := ui.Column(c.Key("sidebar-content")).Grow(1).FillWidth().MinHeight(0).
				Opacity(props.OpenProgress).Translate(-12*(1-props.OpenProgress), 0)
			if !s.Open {
				content.IgnoreInput(true)
			}
			content.Children(func() {
				ui.Box(c).Shrink(0).Padding(4, 10, 4, 10).Children(func() {
					newChatRow(c, p, props.CurrentID == "", props.OnNewChat)
				})
				ui.Scroll(c.Key("sidebar-scroll")).Grow(1).MinHeight(0).TrackScroll(&s.scroll).Children(func() {
					ui.Column(c).Padding(10, 10, 14, 10).Gap(2).Children(func() {
						sectionHeader(c, "sec-recent", "聊天", !s.recentCollapsed, p, func() {
							s.recentCollapsed = !s.recentCollapsed
						})
						collapsibleBlock(c, "col-recent", !s.recentCollapsed, func() {
							ui.Column(c).Gap(2).Children(func() {
								if len(props.Items) == 0 {
									ui.Text(c, "还没有对话").FontSize(12).TextColor(p.InkFaint).Padding(4, 10)
								}
								now := c.Now()
								for _, item := range props.Items {
									sessionRow(c, item, props.CurrentID == item.ID, now, p, props.OnSelectSession)
								}
							})
						})
					})
				})
				ui.Box(c).Shrink(0).Padding(6, 10, 10, 10).Children(func() {
					openSettingsRow(c, p, props.SettingsOpen, props.OnToggleSettings)
				})
			})
		})
	})
}

// openSettingsRow 是侧栏底部打开设置的那一行。
func openSettingsRow(c *ui.Context, p design.Palette, settingsOpen bool, onToggle func()) {
	tip := "设置 (" + design.ShortcutLabel(",") + ")"
	row := ui.ButtonBase(c.Key("btn-settings")).FillWidth().Height(32).Padding(0, 8).Radius(p.RBtn).
		Cursor(ui.CursorPointer).Label("设置").Tooltip(tip)
	background := ui.Transparent
	foreground := p.InkMuted
	if settingsOpen || row.Hovered() {
		background = p.CardHover
		foreground = p.Ink
	}
	row.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, design.IconSettings).Size(15, 15).TextColor(foreground)
			ui.Text(c, "设置").FontSize(13.5).TextColor(foreground).SingleLine()
		})
	})
	row.OnClick(func() {
		if onToggle != nil {
			onToggle()
		}
	})
}

func newChatRow(c *ui.Context, p design.Palette, active bool, onNewChat func()) {
	row := ui.ButtonBase(c.Key("btn-new-chat")).FillWidth().Height(32).Padding(0, 8).Radius(p.RBtn).
		Cursor(ui.CursorPointer).Label("新对话").Tooltip("新对话 (" + design.ShortcutLabel("N") + ")")
	background := ui.Transparent
	foreground := p.InkMuted
	if active || row.Hovered() {
		background = p.CardHover
		foreground = p.Ink
	}
	row.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, design.IconSquarePen).Size(15, 15).TextColor(foreground)
			ui.Text(c, "新对话").FontSize(13.5).FontWeight(500).TextColor(foreground).SingleLine()
		})
	})
	row.OnClick(func() {
		if onNewChat != nil {
			onNewChat()
		}
	})
}

func sectionHeader(c *ui.Context, key, title string, open bool, p design.Palette, onToggle func()) {
	header := ui.ButtonBase(c.Key(key)).FillWidth().Height(26).Padding(0, 8).Radius(p.RSM).Cursor(ui.CursorPointer).Label(title)
	foreground := p.InkFaint
	if header.Hovered() {
		foreground = p.InkMuted
	}
	header.Children(func() {
		ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(12).FontWeight(500).TextColor(foreground).SingleLine()
			ui.Spacer(c)
			// 悬停或收起时显示小箭头，展开时转 90°。用姿态做，转动和淡入只重绘。
			pose := ui.Pose{Fade: 1}
			if open {
				pose.Rotate = 90
			}
			if header.Hovered() || !open {
				pose.Fade = 0.15
			}
			ui.Icon(c, design.IconChevron).Size(12, 12).TextColor(foreground).
				AnimatePose(pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong})
		})
	})
	header.OnClick(onToggle)
}

func sessionRow(c *ui.Context, item Item, selected bool, now time.Time, p design.Palette, onSelect func(string)) {
	title := item.Title
	if title == "" {
		title = "新对话"
	}
	row := ui.ButtonBase(c.Key("sess-"+item.ID)).FillWidth().Height(32).Padding(0, 8).Radius(p.RBtn).
		Cursor(ui.CursorPointer).Label(title)
	hovered := row.Hovered()
	background := ui.Transparent
	foreground := p.InkMuted
	if selected || hovered {
		background = p.CardHover
		foreground = p.Ink
	}
	row.Background(background).Transition(motion.HoverColors())
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			// 左边的圆点：在跑时是 .plume-breathe 的呼吸波纹，闲着时是细空心圆。
			if item.Running {
				design.DrawPlumeBreathe(c, 13, p.Accent, p.Violet)
			} else {
				dotColor := p.InkFaint.Alpha(0.55)
				if selected {
					dotColor = p.InkMuted
				}
				ui.Box(c).Size(12, 12).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					painter.Stroke(ui.Rect{X: cx - 3.2, Y: cy - 3.2, W: 6.4, H: 6.4}, dotColor, 3.2, 1.15)
				})
			}
			weight := 400
			if selected {
				weight = 500
			}
			design.PlumeScrollText(c, "smq-"+item.ID, title, 13.5, weight, foreground, hovered)
			ui.Text(c, SessionAge(item.UpdatedAt, now)).FontSize(11.5).TextColor(p.InkFaint).Shrink(0)
		})
	})
	sessionID := item.ID
	row.OnClick(func() {
		if onSelect != nil {
			onSelect(sessionID)
		}
	})
}

// SessionAge 是侧栏上会话旁边那个多久以前。
func SessionAge(at, now time.Time) string {
	elapsed := now.Sub(at)
	switch {
	case elapsed < time.Minute:
		return "刚刚"
	case elapsed < time.Hour:
		return fmt.Sprintf("%d 分钟", int(elapsed.Minutes()))
	case elapsed < 24*time.Hour:
		return fmt.Sprintf("%d 小时", int(elapsed.Hours()))
	case elapsed < 7*24*time.Hour:
		return fmt.Sprintf("%d 天", int(elapsed.Hours()/24))
	case at.Year() == now.Year():
		return fmt.Sprintf("%d月%d日", at.Month(), at.Day())
	}
	return fmt.Sprintf("%d年%d月", at.Year(), at.Month())
}

// collapsibleBlock 用 satin 的折叠过渡做分组的展开收起；里面增删会话时高度也跟着过渡。
func collapsibleBlock(c *ui.Context, key string, open bool, body func()) {
	transition := motion.Collapse()
	transition.Height = true
	ui.Column(c.Key(key)).Clip().Children(func() {
		if open {
			ui.Column(c.Key(key + "-inner")).Transition(transition).Children(body)
		}
	})
}
