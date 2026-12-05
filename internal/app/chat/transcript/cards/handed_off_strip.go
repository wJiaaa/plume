// handed_off_strip.go 实现主输入框上方的已交出关联会话进度条与工具卡片底行「由 X 代答」。
package cards

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// HandedOffStatus 描述关联会话在主输入框上方进度条中的当前执行态。
type HandedOffStatus string

const (
	HandedOffRunning HandedOffStatus = "running"
	HandedOffWaiting HandedOffStatus = "waiting"
	HandedOffDone    HandedOffStatus = "done"
	HandedOffFailed  HandedOffStatus = "failed"
)

// HandedOffItem 描述单条正在运行或等待审批的已交出关联会话快照。
type HandedOffItem struct {
	SessionID   string
	Title       string
	Status      HandedOffStatus
	CurrentStep string
	Role        string
	WaitingText string
	Reduced     bool
}

// BuildHandedOffStrip 在主输入框上方渲染在跑或等审批的关联会话进度条与当前步，点击可跳转对应会话。
func BuildHandedOffStrip(c *ui.Context, p theme.Palette, m locales.Messages, items []HandedOffItem, onOpen func(sessionID string)) {
	BuildHandedOffStripScoped(c, p, m, "", items, onOpen)
}

// BuildHandedOffStripScoped 按 keyPrefix 隔离多窗格键命名渲染已交出关联会话进度条。
func BuildHandedOffStripScoped(c *ui.Context, p theme.Palette, m locales.Messages, keyPrefix string, items []HandedOffItem, onOpen func(sessionID string)) {
	if c == nil || len(items) == 0 {
		return
	}
	pfx := ""
	if trimmed := strings.TrimSpace(keyPrefix); trimmed != "" {
		pfx = trimmed + "-"
	}
	en := isEnglishUI(c)
	ui.Column(c.Key(pfx+"handed-off-strip")).FillWidth().Radius(p.RCard).
		Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
		for idx, item := range items {
			it := item
			sid := strings.TrimSpace(it.SessionID)
			title := strings.TrimSpace(it.Title)
			if title == "" {
				title = sid
			}
			if title == "" {
				title = m.TrayNewSessionFallback()
			}
			step := strings.TrimSpace(it.CurrentStep)
			if it.Status == HandedOffWaiting {
				if wt := strings.TrimSpace(it.WaitingText); wt != "" {
					step = wt
				} else if step == "" {
					step = m.SidebarStatusApproval()
				}
			} else if step == "" && it.Status == HandedOffRunning {
				step = m.SidebarStatusRunning()
			}
			if step == "" && it.Status == HandedOffFailed {
				if en {
					step = "Failed"
				} else {
					step = m.NotifyStatusFailed()
				}
			}

			rowKey := fmt.Sprintf("%shanded-off-row-%d-%s", pfx, idx, sid)
			clickable := onOpen != nil && sid != ""
			row := ui.ButtonBase(c.Key(rowKey)).FillWidth().MinHeight(30).Padding(5, 10).
				AlignItems(ui.Center).Label(title).Disabled(!clickable).DimDisabled(false)
			if idx > 0 {
				row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
			}
			if clickable {
				row.Cursor(ui.CursorPointer)
			}
			hovered := clickable && (row.Hovered() || row.Focused())
			bg := ui.Transparent
			if clickable && row.Pressed() {
				bg = p.Elevated
			} else if hovered {
				bg = p.CardHover
			}
			p.Hover(row.Background(bg))

			reduced := it.Reduced || p.Reduced
			stepCol := p.InkMuted
			if it.Status == HandedOffWaiting {
				stepCol = p.Warning
			} else if it.Status == HandedOffFailed {
				stepCol = p.Danger
			}
			arrowCol := p.InkFaint
			if hovered {
				arrowCol = p.Ink
			}

			row.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
					buildHandedOffStatusSlot(c, it.Status, reduced, p)
					ui.Text(c, title).FontSize(12.5).FontWeight(500).TextColor(p.Ink).SingleLine().Shrink(0)
					if role := strings.TrimSpace(it.Role); role != "" {
						ui.Box(c).Height(16).Padding(0, 5).Radius(4).Shrink(0).Center().
							Background(p.Ink.Alpha(0.08)).Children(func() {
							ui.Text(c, role).FontSize(10.5).TextColor(p.InkMuted).SingleLine()
						})
					}
					if step != "" {
						ui.Text(c, step).FontSize(12).TextColor(stepCol).SingleLine().Grow(1).MinWidth(0)
					} else {
						ui.Spacer(c).MinWidth(4)
					}
					if clickable {
						ui.Icon(c, icons.ArrowUpRight).Size(12.5, 12.5).TextColor(arrowCol).Shrink(0)
					}
				})
			})
			if clickable {
				targetID := sid
				row.OnClick(func() { onOpen(targetID) })
			}
		}
	})
}

func buildHandedOffStatusSlot(c *ui.Context, status HandedOffStatus, reduced bool, p theme.Palette) {
	ui.Box(c).Size(14, 14).Shrink(0).Center().Children(func() {
		switch status {
		case HandedOffWaiting:
			ui.Box(c).Size(7, 7).Radius(3.5).Background(p.Warning)
		case HandedOffFailed:
			ui.Icon(c, icons.TriangleAlert).Size(12, 12).TextColor(p.Danger)
		case HandedOffDone:
			ui.Icon(c, icons.Check).Size(12, 12).TextColor(p.Ok)
		default:
			anim.DrawStatusSpinner(c, 12, p.Accent, reduced)
		}
	})
}

// BuildAnsweredBy 在工具卡片底部渲染轻量的「由 X 代答」归属注脚行。
func BuildAnsweredBy(c *ui.Context, p theme.Palette, _ locales.Messages, byLabel string) {
	if c == nil {
		return
	}
	who := strings.TrimSpace(byLabel)
	if who == "" {
		return
	}
	text := "由 " + who + " 代答"
	if isEnglishUI(c) {
		text = "Answered by " + who
	}
	ui.Row(c.Key("answered-by-"+who)).FillWidth().Padding(5, 10).Gap(5).
		AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Icon(c, icons.CornerDownLeft).Size(11, 11).TextColor(p.InkFaint).Shrink(0)
		ui.Text(c, text).FontSize(11.5).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
	})
}
