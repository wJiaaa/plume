// command_menu_rows.go 承载 CommandMenu 列表项、分组标题与单双行排版渲染（响应主题与高亮状态，零重建跟手）。
package overlay

import (
	"cmp"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func renderCommandMenuBody(r ui.Reader[theme.Palette], spec CommandMenuSpec, gate *PointerHoverGate, widthMemo *ui.Memo[float32], compactTwoLine bool) {
	if len(spec.Items) == 0 {
		MenuEmpty(spec.EmptyText)
		return
	}
	var cmdColW *ui.Memo[float32]
	if !compactTwoLine {
		widest := measureCommandMenuWidest(spec.Items)
		cmdColW = ui.NewMemo(func() float32 {
			maxCol := max(commandMenuMinColW, min(commandMenuMaxColW, widthMemo.Get()*commandMenuColMaxFrac))
			return min(max(widest+8, commandMenuMinColW), maxCol)
		})
	}
	lastNotified := spec.Active
	notifyHover := func(hoverIdx int) {
		if spec.OnHover == nil {
			return
		}
		curActive := lastNotified
		if spec.ActiveFunc != nil {
			curActive = ui.Untrack(spec.ActiveFunc)
		}
		if hoverIdx == curActive {
			return
		}
		lastNotified = hoverIdx
		spec.OnHover(hoverIdx)
	}
	lastGroupKey := ""
	for i, item := range spec.Items {
		var showDiv, showLbl bool
		lastGroupKey, showDiv, showLbl = commandMenuGroupHeader(spec.ShowGroups, i, item, lastGroupKey, spec.HeaderTitle)
		if showDiv {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(5, 8, 3, 8), s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })))
		}
		if showLbl {
			ui.Row().Key(spec.Key+"-grp-"+lastGroupKey).Style(s.Width(s.Fill), s.Height(commandMenuGroupRowH), s.Padding(0, 10), s.Align(s.Center)).Children(func() {
				ui.Text(item.Group).Style(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.SingleLine(true))
			})
		}
		renderCommandMenuRow(r, spec, i, item, cmdColW, compactTwoLine, gate, notifyHover)
	}
}

func measureCommandMenuWidest(items []CommandMenuItem) float32 {
	cmdStyle := s.Of(s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium))
	argStyle := s.Of(s.Font("monospace"), s.FontSize(theme.FontLabel))
	var widest float32
	for _, it := range items {
		w := ui.ShapeText(it.Prefix+it.Name, cmdStyle, 0).Width
		if it.ArgHint != "" {
			w += ui.ShapeText(" "+it.ArgHint, argStyle, 0).Width
		}
		widest = max(widest, w)
	}
	return widest
}

func renderCommandMenuSpans(r ui.Reader[theme.Palette], item CommandMenuItem, isActive func() bool, extra ...s.Attr) {
	mono := func(text string, colFn func() s.Color) {
		ui.Text(text).Style(s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(colFn))
	}
	ui.RichText(func() {
		if item.Prefix != "" {
			mono(item.Prefix, func() s.Color {
				cur := r.Get()
				if isActive() {
					return cur.Accent
				}
				return cur.InkFaint
			})
		}
		if colon := strings.LastIndexByte(item.Name, ':'); colon >= 0 {
			mono(item.Name[:colon+1], theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted }))
			if tail := item.Name[colon+1:]; tail != "" {
				mono(tail, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink }))
			}
		} else if item.Name != "" {
			mono(item.Name, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink }))
		}
		if item.ArgHint != "" {
			ui.Text(" "+item.ArgHint).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
		}
	}).Style(append([]s.Attr{s.SingleLine(true), s.Ellipsis("…")}, extra...)...)
}

func renderCommandMenuRow(r ui.Reader[theme.Palette], spec CommandMenuSpec, idx int, item CommandMenuItem, cmdColW *ui.Memo[float32], compactTwoLine bool, gate *PointerHoverGate, notifyHover func(int)) {
	rowKey := cmp.Or(item.Key, spec.Key+"-item-"+strconv.Itoa(idx))
	label := cmp.Or(item.Title, item.Prefix+item.Name)
	rowH := CommandMenuSingleRowH
	if compactTwoLine {
		rowH = CommandMenuTwoLineRowH
	}
	isActive := func() bool {
		if spec.ActiveFunc != nil {
			return spec.ActiveFunc() == idx
		}
		return idx == spec.Active
	}
	// 键盘上下切项不加背景色过渡，保证焦点高亮零延迟跟手。
	row := ui.ButtonBase().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(rowH), s.Padding(0, 10), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			cur := r.Get()
			bg := s.Transparent
			if isActive() {
				bg = cur.CardHover
			}
			return s.Of(s.Radius(PopoverRowRadius(cur)), s.Background(bg), s.Pressed(s.Background(cur.Elevated)))
		}),
	).Role(ui.RoleMenuItem).Label(label)
	if spec.OnHover != nil {
		hoverIdx := idx
		row.OnHover(func(in bool) {
			if in && gate.CanHoverSelect() {
				notifyHover(hoverIdx)
			}
		})
		row.OnPointerMove(func(lx, ly float32) {
			if gate.OnPointerMove(row, lx, ly) {
				notifyHover(hoverIdx)
			}
		})
	}
	ic := cmp.Or(item.Icon, icons.Terminal)
	iconCol := func() s.Color {
		cur := r.Get()
		if isActive() {
			return cur.Accent
		}
		return cur.IconMuted
	}
	descCol := func() s.Color {
		cur := r.Get()
		if isActive() {
			return cur.InkMuted
		}
		return cur.InkFaint
	}
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	row.Children(func() {
		if !compactTwoLine {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Box().Style(s.Width(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(iconCol))
				})
				ui.Box().Style(s.Width(func() s.Length { return s.Px(cmdColW.Get()) }), s.NoShrink(true), s.Overflow(s.Clip), s.Align(s.Start)).Children(func() {
					renderCommandMenuSpans(r, item, isActive, s.Width(s.Fill))
				})
				if item.Description != "" {
					ui.Text(item.Description).Style(s.FontSize(theme.FontCaption), s.TextColor(descCol), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				} else {
					ui.Spacer()
				}
				if item.Source != "" {
					ui.Text(item.Source).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
				}
			})
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.Center), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Box().Style(s.Width(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(iconCol))
				})
				renderCommandMenuSpans(r, item, isActive, s.Grow(1), s.MinWidth(0))
				if item.Source != "" {
					ui.Text(item.Source).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
				}
			})
			if item.Description != "" {
				ui.Box().Style(s.Width(s.Fill), s.Padding(0, 0, 0, 24)).Children(func() {
					ui.Text(item.Description).Style(s.FontSize(theme.FontLabel), s.TextColor(descCol), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
				})
			}
		})
	})
	if spec.OnSelect != nil {
		selectIdx := idx
		row.OnClick(func() { spec.OnSelect(selectIdx) })
	}
}
