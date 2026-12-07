// handed_off_strip.go 实现主输入框上方的已交出关联会话进度条（对齐 Electron HandedOffStrip）与工具卡片底行「由 X 代答」。
package cards

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/session"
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
	UseSpinner  bool
	Reduced     bool
}

// BuildHandedOffStripForSession 统一扫描当前会话派生的全部活跃顶层会话（spawn-session / side-chat / plan handoff），
// 仅在存在运行中或等待审批会话时于待办卡片上方渲染 HandedOffStrip（对齐 Electron Composer.tsx）。
func BuildHandedOffStripForSession(a *state.App, h *Host, c *ui.Context, p theme.Palette, m locales.Messages, paneID, sessionID string) {
	if a == nil || c == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	oid := strings.TrimSpace(sessionID)
	var children []session.Summary
	for _, s := range a.Sessions {
		if s.Archived || s.IsChild() || s.IsSubsession() {
			continue
		}
		if s.SpawnOriginID() == oid {
			children = append(children, s)
		}
	}
	if len(children) == 0 {
		return
	}
	slices.SortStableFunc(children, func(x, y session.Summary) int {
		if d := cmp.Compare(x.CreatedAt, y.CreatedAt); d != 0 {
			return d
		}
		return cmp.Compare(x.ID, y.ID)
	})
	reduced := p.Reduced || a.ReduceMotion(c)
	useSpinner := a.Prefs.RunningIndicatorStyle() == "spinner"
	items := make([]HandedOffItem, 0, len(children))
	for _, ch := range children {
		waiting := false
		waitingTitle := ""
		for _, pa := range a.Overlays.Approvals {
			if pa != nil && pa.Req.SessionID == ch.ID {
				waiting = true
				waitingTitle = strings.TrimSpace(pa.Req.Title)
				break
			}
		}
		running := false
		step := ""
		if v := a.Views[ch.ID]; v != nil {
			if v.Cancel != nil {
				running = true
			}
			step = strings.TrimSpace(v.ActiveToolStep)
			if step == "" {
				step = strings.TrimSpace(v.LastToolSummary)
			}
		}
		if !running && HasBlockingBackgroundWork(a, ch.ID) {
			running = true
		}
		if !waiting && !running {
			continue
		}
		status := HandedOffRunning
		if waiting {
			status = HandedOffWaiting
		}
		items = append(items, HandedOffItem{
			SessionID:   ch.ID,
			Title:       ch.Title,
			Status:      status,
			CurrentStep: step,
			WaitingText: waitingTitle,
			UseSpinner:  useSpinner,
			Reduced:     reduced,
		})
	}
	if len(items) == 0 {
		return
	}
	BuildHandedOffStripScoped(c, p, m, paneID, items, h.orEmpty().OpenSession)
}

// BuildHandedOffStrip 在主输入框上方渲染在跑或等审批的关联会话进度条与当前步，点击可跳转对应会话。
func BuildHandedOffStrip(c *ui.Context, p theme.Palette, m locales.Messages, items []HandedOffItem, onOpen func(sessionID string)) {
	BuildHandedOffStripScoped(c, p, m, "", items, onOpen)
}

// BuildHandedOffStripScoped 按 keyPrefix 隔离多窗格键命名渲染已交出关联会话进度条（36px 行高、步骤扫光、Chevron 箭头）。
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
			}
			// 对齐 Electron HandedOffStrip.tsx:44：运行中尚未调用工具时右侧留空，不额外填充「运行中」。
			if step == "" && it.Status == HandedOffFailed {
				if en {
					step = "Stopped short"
				} else {
					step = m.NotifyStatusFailed()
				}
			}

			ariaLabel := title
			if step != "" {
				ariaLabel = title + " · " + step
			}
			rowKey := fmt.Sprintf("%shanded-off-row-%d-%s", pfx, idx, sid)
			clickable := onOpen != nil && sid != ""
			row := ui.ButtonBase(c.Key(rowKey)).FillWidth().Height(36).Padding(0, 12).
				AlignItems(ui.Center).Label(ariaLabel).Disabled(!clickable).DimDisabled(false)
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
			stepCol := p.InkFaint
			if it.Status == HandedOffWaiting {
				stepCol = p.Warning
			} else if it.Status == HandedOffFailed {
				stepCol = p.Danger
			}

			row.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					buildHandedOffStatusSlot(c, it.Status, it.UseSpinner, reduced, p)
					ui.Text(c, title).FontSize(13).TextColor(p.InkMuted).
						MaxWidthPercent(45).SingleLine().Ellipsis("…").Shrink(0)
					if step != "" {
						if it.Status == HandedOffRunning {
							ui.Box(c).Grow(1).MinWidth(0).Clip().Children(func() {
								anim.PlumeGlideText(c, step, 13, p.InkFaint, p.Ink, reduced)
							})
						} else {
							ui.Text(c, step).FontSize(13).TextColor(stepCol).
								SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						}
					} else {
						ui.Spacer(c).MinWidth(4)
					}
					if clickable {
						ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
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

func buildHandedOffStatusSlot(c *ui.Context, status HandedOffStatus, useSpinner, reduced bool, p theme.Palette) {
	ui.Box(c).Size(14, 14).Shrink(0).Center().Children(func() {
		switch status {
		case HandedOffWaiting:
			ui.Box(c).Size(7, 7).Radius(3.5).Background(p.Warning)
		case HandedOffFailed:
			ui.Icon(c, icons.TriangleAlert).Size(12, 12).TextColor(p.Danger)
		case HandedOffDone:
			ui.Icon(c, icons.Check).Size(12, 12).TextColor(p.Ok)
		default:
			if useSpinner {
				anim.DrawActionSpinner(c, 12, p.Accent, reduced)
				return
			}
			anim.DrawPlumeBreathe(c, 12, p.Accent, p.Violet, reduced)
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
