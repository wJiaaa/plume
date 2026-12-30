// panel_task_strip.go 实现侧边聊天面板的无边框派单任务条（TaskStrip，直接消费 []collabdata.SideChatDispatchItem）、
// 无 AddChildQuote 时的本地引文回退条与无 BuildChild 时的最小无头回退子窗格。
package sidechat

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const taskStripMaxWidth float32 = 760

// buildTaskStrip 渲染位于侧聊子会话输入框上方的无边框任务条，直接消费 collabdata.SideChatDispatchItem 纯值切片。
func (c *paneController) buildTaskStrip() {
	idsMemo := ui.NewMemoFunc(func() []string {
		list := c.snapSig.Get().Dispatches
		if len(list) == 0 {
			return nil
		}
		ids := make([]string, len(list))
		for i, item := range list {
			ids[i] = dispatchRowID(item)
		}
		return ids
	}, slices.Equal)

	ui.Show(func() bool { return len(idsMemo.Get()) > 0 }, func() {
		ui.Row().Key(c.viewKey+"-taskstrip-wrap").Style(
			s.Width(s.Fill), s.NoShrink(true), s.Justify(s.Center),
		).Children(func() {
			ui.Column().Key(c.viewKey+"-taskstrip").Style(
				s.Grow(1), s.MinWidth(0), s.MaxWidth(taskStripMaxWidth),
				s.Padding(0, theme.Space8, theme.Space4, theme.Space8), s.Gap(1),
			).Children(func() {
				ui.For(idsMemo, func(id string) string { return id }, func(rowID string) {
					c.buildTaskStripRow(rowID)
				})
			})
		})
	})
}

func (c *paneController) buildTaskStripRow(rowID string) {
	rowKey := c.viewKey + "-task-" + collabdata.SanitizeKey(rowID)
	itemMemo := ui.NewMemoFunc(func() collabdata.SideChatDispatchItem {
		for _, item := range c.snapSig.Get().Dispatches {
			if dispatchRowID(item) == rowID {
				return item
			}
		}
		return collabdata.SideChatDispatchItem{}
	}, collabdata.SideChatDispatchItem.Equal)

	titleFn := func() string {
		it := itemMemo.Get()
		return cmp.Or(strings.TrimSpace(it.Title), strings.TrimSpace(it.Instruction), it.TaskID)
	}
	tipFn := func() string {
		it := itemMemo.Get()
		t := cmp.Or(strings.TrimSpace(it.Title), it.TaskID)
		if inst := strings.TrimSpace(it.Instruction); inst != "" && inst != t {
			return t + "\n\n" + inst
		}
		return t
	}

	row := ui.Row().Key(rowKey).Group().Style(
		s.Width(s.Fill), s.Align(s.Center),
		s.Padding(theme.Space4, theme.Space6), s.Gap(theme.Space6),
		s.Background(s.Transparent),
		theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RSM), s.Hover(s.Background(cur.CardHover)))
		}),
		theme.HoverOf(c.r),
	).Tooltip(tipFn)

	row.Children(func() {
		ui.DynamicOn(func() collabdata.SideChatDispatchStatus { return itemMemo.Get().Status }, func(st collabdata.SideChatDispatchStatus) {
			ui.Icon(dispatchStateIcon(st)).Style(
				s.Width(12), s.Height(12), s.NoShrink(true),
				s.TextColor(theme.ColorOf(c.r, func(cur theme.Palette) s.Color {
					return dispatchStateColor(cur, st)
				})),
			)
		})
		ui.Text(titleFn).Style(
			s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)

		ui.DynamicOn(func() collabdata.SideChatDispatchStatus { return itemMemo.Get().Status }, func(st collabdata.SideChatDispatchStatus) {
			c.buildTaskRowActions(rowKey, itemMemo.Peek, st)
		})
	})
}

func (c *paneController) buildTaskRowActions(
	rowKey string,
	peekItem func() collabdata.SideChatDispatchItem,
	st collabdata.SideChatDispatchStatus,
) {
	switch st {
	case collabdata.DispatchQueued:
		c.buildTaskHoverIconBtn(rowKey+"-run", icons.Play, locales.SideChatTaskRunNowTip, func() {
			c.triggerDispatchAction(peekItem(), "run_now")
		})
		c.buildTaskHoverIconBtn(rowKey+"-withdraw", icons.Undo, locales.SideChatTaskWithdrawTip, func() {
			c.triggerDispatchAction(peekItem(), "withdraw")
		})
		c.buildTaskHoverIconBtn(rowKey+"-cancel", icons.Close, locales.SideChatTaskRemoveTip, func() {
			c.triggerDispatchAction(peekItem(), "cancel")
		})
	case collabdata.DispatchFailed:
		c.buildTaskHoverIconBtn(rowKey+"-retry", icons.RotateCcw, locales.SideChatTaskRetryTip, func() {
			c.triggerDispatchAction(peekItem(), "retry")
		})
		c.buildTaskHoverIconBtn(rowKey+"-dismiss", icons.Close, locales.SideChatTaskRemoveTip, func() {
			c.triggerDispatchAction(peekItem(), "dismiss")
		})
	case collabdata.DispatchDone, collabdata.DispatchStopped:
		c.buildTaskHoverIconBtn(rowKey+"-dismiss", icons.Close, locales.SideChatTaskRemoveTip, func() {
			c.triggerDispatchAction(peekItem(), "dismiss")
		})
	}
}

func (c *paneController) buildTaskHoverIconBtn(key string, icon *ui.SVG, labelFn func() string, onClick func()) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      labelFn,
		Tooltip:    labelFn,
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusXS,
		Width:      18,
		Height:     18,
		Justify:    s.Center,
		ShrinkZero: true,
		ExtraStyle: []s.Attr{
			s.Opacity(0),
			s.GroupHover(s.Opacity(1)),
			s.GroupFocusWithin(s.Opacity(1)),
			theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Hover(s.Background(cur.Elevated), s.Opacity(1)),
					s.Focused(s.Background(cur.Elevated), s.Opacity(1)),
				)
			}),
			theme.HoverOf(c.r),
		},
		OnClick: onClick,
		Children: func(_ primitive.InteractiveState) {
			ui.Icon(icon).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.TextMuted))
		},
	})
}

func (c *paneController) triggerDispatchAction(item collabdata.SideChatDispatchItem, act string) {
	if !c.mounted || c.host.DispatchAction == nil {
		return
	}
	c.errTextSig.Set("")
	req := collabdata.SideChatDispatchActionRequest{
		Action:          act,
		TaskID:          item.TaskID,
		CallID:          item.CallID,
		ParentSessionID: cmp.Or(item.ParentSessionID, c.resolveParentID()),
		ChildSessionID:  cmp.Or(item.ChildSessionID, c.boundChildSig.Peek()),
		Title:           item.Title,
		Instruction:     item.Instruction,
		Target:          item.TargetSessionID,
	}
	c.host.DispatchAction(req, func(res collabdata.SideChatDispatchActionResult, err error) {
		if !c.mounted {
			return
		}
		if err != nil {
			c.errTextSig.Set(err.Error())
			return
		}
		if act == "withdraw" {
			refill := cmp.Or(strings.TrimSpace(res.Draft), strings.TrimSpace(item.Instruction), strings.TrimSpace(item.Title))
			if refill != "" {
				cid := cmp.Or(req.ChildSessionID, c.boundChildSig.Peek())
				if c.host.RefillChildDraft == nil || !c.host.RefillChildDraft(c.ref.ID, cid, refill) {
					c.localDraftSig.Set(refill)
				}
			}
		}
		if act == "dismiss" || act == "cancel" || act == "withdraw" {
			c.removeDispatchLocal(dispatchRowID(item))
		}
		c.refreshFromHost()
	})
}

func (c *paneController) removeDispatchLocal(rowID string) {
	snap := c.snapSig.Peek()
	kept := make([]collabdata.SideChatDispatchItem, 0, len(snap.Dispatches))
	for _, it := range snap.Dispatches {
		if dispatchRowID(it) != rowID {
			kept = append(kept, it)
		}
	}
	snap.Dispatches = kept
	c.snapSig.Set(snap)
}

func (c *paneController) buildLocalQuoteBar() {
	faintCol := theme.ColorOf(c.r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Show(func() bool { return len(c.localQuotesSig.Get()) > 0 }, func() {
		ui.Column().Key(c.viewKey+"-local-quotes").Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Padding(theme.Space4, theme.Space8), s.Gap(theme.Space4),
		).Children(func() {
			ui.For(c.localQuotesSig, func(q collabdata.SideChatQuote) string {
				return cmp.Or(q.QuoteID, q.Text)
			}, func(q collabdata.SideChatQuote) {
				quote := q
				qKey := fmt.Sprintf("%s-quote-%s", c.viewKey, collabdata.SanitizeKey(cmp.Or(quote.QuoteID, quote.Text)))
				ui.Row().Key(qKey).Style(
					s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space4, theme.Space8), s.Gap(theme.Space6),
					s.BorderWidth(1),
					theme.StyleOf(c.r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
					}),
				).Children(func() {
					ui.Icon(icons.Quote).Style(s.Width(12), s.Height(12), s.TextColor(faintCol), s.NoShrink(true))
					ui.Text(quote.Text).Style(
						s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
					)
					action.IconButton(action.IconSpec{
						Key:        qKey + "-rm",
						Icon:       icons.Close,
						Label:      locales.CommonDismissToast,
						Size:       18,
						IconSize:   10,
						ShrinkZero: true,
						OnClick: func() {
							cur := c.localQuotesSig.Peek()
							next := make([]collabdata.SideChatQuote, 0, len(cur))
							for _, item := range cur {
								if item != quote {
									next = append(next, item)
								}
							}
							c.localQuotesSig.Set(next)
						},
					})
				})
			})
		})
	})
}

func (c *paneController) buildFallbackChildPane(childID string) {
	ui.Column().Key(c.viewKey+"-fallback-"+collabdata.SanitizeKey(childID)).Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
	).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			BuildEmptyState(c.viewKey + "-fallback-empty")
		})
		c.buildLocalQuoteBar()
		c.buildTaskStrip()
		ui.Show(func() bool { return strings.TrimSpace(c.localDraftSig.Get()) != "" }, func() {
			ui.Box().Key(c.viewKey+"-fallback-draft").Style(
				s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.NoShrink(true),
			).Children(func() {
				ui.Text(c.localDraftSig.Get).Style(
					s.FontSize(theme.FontSmall), s.TextColor(s.Palette.Text),
				)
			})
		})
	})
}

func dispatchRowID(item collabdata.SideChatDispatchItem) string {
	return cmp.Or(strings.TrimSpace(item.TaskID), strings.TrimSpace(item.CallID), strings.TrimSpace(item.Title))
}

func dispatchStateIcon(st collabdata.SideChatDispatchStatus) *ui.SVG {
	switch st {
	case collabdata.DispatchQueued:
		return icons.Clock
	case collabdata.DispatchRunning:
		return icons.RefreshCw
	case collabdata.DispatchDone:
		return icons.CheckCircle
	case collabdata.DispatchFailed:
		return icons.TriangleAlert
	case collabdata.DispatchStopped:
		return icons.Square
	default:
		return icons.Forward
	}
}

func dispatchStateColor(cur theme.Palette, st collabdata.SideChatDispatchStatus) s.Color {
	switch st {
	case collabdata.DispatchRunning:
		return cur.InkMuted
	case collabdata.DispatchDone:
		return cur.Ok
	case collabdata.DispatchFailed:
		return cur.Danger
	default:
		return cur.InkFaint
	}
}
