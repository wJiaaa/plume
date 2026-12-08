// handed_off_strip.go 实现主输入框上方的已交出关联会话进度条（对齐 Electron HandedOffStrip）与工具卡片底行「由 X 代答」。
package cards

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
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
func BuildHandedOffStripForSession(a *state.App, h *Host, p theme.Palette, m locales.Messages, paneID, sessionID string) {
	if a == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	oid := strings.TrimSpace(sessionID)
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainChat)
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		items := collectHandedOffItems(a, oid, p.Reduced)
		if len(items) == 0 {
			return
		}
		BuildHandedOffStripScoped(p, m, paneID, items, h.orEmpty().OpenSession)
	})
}

func collectHandedOffItems(a *state.App, oid string, paletteReduced bool) []HandedOffItem {
	var children []session.Summary
	for _, sum := range a.Sessions {
		if sum.Archived || sum.IsChild() || sum.IsSubsession() {
			continue
		}
		if sum.SpawnOriginID() == oid {
			children = append(children, sum)
		}
	}
	if len(children) == 0 {
		return nil
	}
	slices.SortStableFunc(children, func(x, y session.Summary) int {
		if d := cmp.Compare(x.CreatedAt, y.CreatedAt); d != 0 {
			return d
		}
		return cmp.Compare(x.ID, y.ID)
	})
	reduced := paletteReduced || a.ReduceMotion()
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
	return items
}

// BuildHandedOffStrip 在主输入框上方渲染在跑或等审批的关联会话进度条与当前步，点击可跳转对应会话。
func BuildHandedOffStrip(p theme.Palette, m locales.Messages, items []HandedOffItem, onOpen func(sessionID string)) {
	BuildHandedOffStripScoped(p, m, "", items, onOpen)
}

// BuildHandedOffStripScoped 按 keyPrefix 隔离多窗格键命名渲染已交出关联会话进度条（36px 行高、步骤扫光、Chevron 箭头）。
func BuildHandedOffStripScoped(p theme.Palette, m locales.Messages, keyPrefix string, items []HandedOffItem, onOpen func(sessionID string)) {
	if len(items) == 0 {
		return
	}
	pfx := ""
	if trimmed := strings.TrimSpace(keyPrefix); trimmed != "" {
		pfx = trimmed + "-"
	}
	en := isEnglishUI()
	ui.Column().Key(pfx+"handed-off-strip").Style(
		s.Width(s.Fill), s.Radius(p.RCard),
		s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
	).Children(func() {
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
			attrs := []s.Attr{
				s.Width(s.Fill), s.Height(36), s.Padding(0, 12), s.Align(s.Center),
				s.Background(s.Transparent), theme.HoverAttr(p.Animating),
			}
			if idx > 0 {
				attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
			}
			if clickable {
				attrs = append(attrs,
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(p.CardHover)),
					s.Focused(s.Background(p.CardHover)),
					s.Pressed(s.Background(p.Elevated)),
				)
			}
			row := ui.ButtonBase().Key(rowKey).Style(attrs...).
				Label(ariaLabel).Disabled(!clickable).DimDisabled(false)

			reduced := it.Reduced || p.Reduced
			stepCol := p.InkFaint
			if it.Status == HandedOffWaiting {
				stepCol = p.Warning
			} else if it.Status == HandedOffFailed {
				stepCol = p.Danger
			}

			row.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					buildHandedOffStatusSlot(it.Status, it.UseSpinner, reduced, p)
					ui.Text(title).Style(
						s.FontSize(13), s.TextColor(p.InkMuted),
						s.MaxWidth(s.Percent(45)), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(0),
					)
					if step != "" {
						if it.Status == HandedOffRunning {
							ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
								anim.PlumeGlideText(step, 13, p.InkFaint, p.Ink, reduced)
							})
						} else {
							ui.Text(step).Style(
								s.FontSize(13), s.TextColor(stepCol),
								s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
							)
						}
					} else {
						ui.Spacer().Style(s.MinWidth(4))
					}
					if clickable {
						ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint), s.Shrink(0))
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

func buildHandedOffStatusSlot(status HandedOffStatus, useSpinner, reduced bool, p theme.Palette) {
	ui.Box().Style(s.Width(14), s.Height(14), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		switch status {
		case HandedOffWaiting:
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Background(p.Warning))
		case HandedOffFailed:
			ui.Icon(icons.TriangleAlert).Style(s.Width(12), s.Height(12), s.TextColor(p.Danger))
		case HandedOffDone:
			ui.Icon(icons.Check).Style(s.Width(12), s.Height(12), s.TextColor(p.Ok))
		default:
			if useSpinner {
				anim.DrawActionSpinner(12, p.Accent, reduced)
				return
			}
			anim.DrawPlumeBreathe(12, p.Accent, p.Violet, reduced)
		}
	})
}

// BuildAnsweredBy 在工具卡片底部渲染轻量的「由 X 代答」归属注脚行。
func BuildAnsweredBy(p theme.Palette, _ locales.Messages, byLabel string) {
	who := strings.TrimSpace(byLabel)
	if who == "" {
		return
	}
	text := "由 " + who + " 代答"
	if isEnglishUI() {
		text = "Answered by " + who
	}
	ui.Row().Key("answered-by-"+who).Style(
		s.Width(s.Fill), s.Padding(5, 10), s.Gap(5), s.Align(s.Center),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft),
	).Children(func() {
		ui.Icon(icons.CornerDownLeft).Style(s.Width(11), s.Height(11), s.TextColor(p.InkFaint), s.Shrink(0))
		ui.Text(text).Style(s.FontSize(11.5), s.TextColor(p.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
	})
}
