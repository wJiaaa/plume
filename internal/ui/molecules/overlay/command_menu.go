// command_menu.go 提供面向 `/` 等前缀命令补全的 L2 原生命令菜单分子组件（零业务与 *app 依赖）。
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

// 命令菜单布局与断点常量（桌面端单行对齐列，窄窗格自动退化为紧凑双行）。
const (
	CommandMenuMaxWidth          float32 = 580
	CommandMenuDefaultWidth      float32 = 540
	CommandMenuMaxHeight         float32 = 372
	CommandMenuCompactBreakpoint float32 = 460
	CommandMenuSingleRowH        float32 = 34
	CommandMenuTwoLineRowH       float32 = 48

	commandMenuDividerH   float32 = 9  // Height(1) + MarginTop(5) + MarginBottom(3)
	commandMenuGroupRowH  float32 = 22 // 分组标题行固定高度
	commandMenuMinColW    float32 = 104
	commandMenuMaxColW    float32 = 184
	commandMenuEscMinW    float32 = 360
	commandMenuColMaxFrac float32 = 0.34
)

// CommandMenuItem 描述命令菜单中的单条候选命令。
type CommandMenuItem struct {
	Key         string
	GroupKey    string
	Group       string
	Prefix      string // 例如 "/"
	Name        string // 例如 "git:commit"
	Title       string // 完整无障碍标签，例如 "/git:commit"
	ArgHint     string // 例如 "[scope]"
	Description string
	Source      string // 右对齐轻来源元信息（内置命令留空）
	Icon        *ui.SVG
}

// CommandMenuSpec 描述命令菜单浮层的定位、展示选项与交互回调。
type CommandMenuSpec struct {
	Key          string
	Open         func() bool
	Anchor       ui.Element
	Column       ui.Element
	Width        float32
	MaxHeight    float32
	Label        string
	HeaderTitle  string
	Query        string
	EmptyText    string
	FooterHints  string
	ShowGroups   bool
	Items        []CommandMenuItem
	Active       int
	ScrollState  *ui.ScrollState
	PointerGate  *PointerHoverGate // 可选持久键鼠防抢焦门控；未传时由组件挂载作用域自动创建
	HandleEscape bool
	OnClose      func()
	OnCard       func(ui.Element)
	OnHover      func(idx int)
	OnSelect     func(idx int)
}

func commandMenuGroupHeader(showGroups bool, idx int, item CommandMenuItem, lastGroupKey, headerTitle string) (nextGroupKey string, showDivider, showLabel bool) {
	if !showGroups || item.Group == "" {
		return lastGroupKey, false, false
	}
	gkey := cmp.Or(item.GroupKey, item.Group)
	if gkey == lastGroupKey {
		return lastGroupKey, false, false
	}
	if idx == 0 && item.Group == headerTitle {
		return gkey, false, false
	}
	return gkey, idx > 0, true
}

// CommandMenuActiveScrollY 按与 CommandMenu 完全一致的行高与分组高度规则，计算使 active 项完整落入视口的纵向滚动偏移。
func CommandMenuActiveScrollY(items []CommandMenuItem, active int, showGroups, compactTwoLine bool, headerTitle string, viewH, curY float32) float32 {
	curY = max(float32(0), curY)
	if len(items) == 0 || active < 0 || active >= len(items) || viewH <= 0 {
		return curY
	}
	rowH := CommandMenuSingleRowH
	if compactTwoLine {
		rowH = CommandMenuTwoLineRowH
	}
	var y float32
	lastGroupKey := ""
	for i := 0; i <= active; i++ {
		groupTop := y
		var showDiv, showLbl bool
		lastGroupKey, showDiv, showLbl = commandMenuGroupHeader(showGroups, i, items[i], lastGroupKey, headerTitle)
		if showDiv {
			y += commandMenuDividerH
		}
		if showLbl {
			y += commandMenuGroupRowH
		}
		itemTop := y
		itemBot := itemTop + rowH
		if i == active {
			top := itemTop
			if showDiv || showLbl {
				top = groupTop
			}
			if top < curY {
				return top
			}
			if itemBot > curY+viewH {
				return max(float32(0), itemBot-viewH)
			}
			return curY
		}
		y = itemBot
	}
	return curY
}

// CommandMenu 渲染锚定于输入框上方的原生命令补全菜单（采用 MotionCrisp 极速动效预设）。
func CommandMenu(p theme.Palette, spec CommandMenuSpec) {
	if spec.Open != nil {
		openFn := spec.Open
		spec.Open = nil
		PopoverHost(p, openFn, PopoverHostOptions{MotionPreset: MotionCrisp}, func() { renderCommandMenu(p, spec) })
		return
	}
	renderCommandMenu(p, spec)
}

func renderCommandMenu(p theme.Palette, spec CommandMenuSpec) {
	winSize, host, gate := ui.Current().Size(), currentPopoverHost(), spec.PointerGate
	if gate == nil {
		gate = NewPointerHoverGate()
	}
	ui.Dynamic(func() {
		availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
		width := min(cmp.Or(spec.Width, CommandMenuDefaultWidth), availW)
		maxH, label, compactTwoLine := cmp.Or(spec.MaxHeight, CommandMenuMaxHeight), cmp.Or(spec.Label, spec.HeaderTitle), width < CommandMenuCompactBreakpoint
		var footerFn func()
		if spec.FooterHints != "" {
			footerFn = func() { renderCommandMenuFooter(p, spec.Key, spec.FooterHints, width) }
		}
		withPopoverHost(host, func() {
			Popover(p, PopoverSpec{
				Key: spec.Key, Anchor: spec.Anchor, Column: spec.Column,
				Placement: PlacementTop, Align: AlignStart, Surface: SurfaceMenu,
				Width: width, MaxHeight: maxH, Role: ui.RoleMenu, Label: label,
				MotionPreset: MotionCrisp, ScrollState: spec.ScrollState, ScrollEdgeFade: true,
				HandleEscape: spec.HandleEscape, OnClose: spec.OnClose,
				OnCard: func(card ui.Element) {
					card.OnPointerMove(func(lx, ly float32) { gate.ObserveMove(card, lx, ly) })
					if spec.OnCard != nil {
						spec.OnCard(card)
					}
				},
				Header: func() { renderCommandMenuHeader(p, spec) },
				Footer: footerFn,
				Body:   func(ui.Element) { renderCommandMenuBody(p, spec, gate, width, compactTwoLine) },
			})
		})
	})
}

func renderCommandMenuHeader(p theme.Palette, spec CommandMenuSpec) {
	ui.Row().Key(spec.Key+"-hdr").Style(
		s.Width(s.Fill), s.Padding(7, 14, 7, 14), s.Align(s.Center), s.Gap(8),
	).Children(func() {
		if spec.HeaderTitle != "" {
			ui.Text(spec.HeaderTitle).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
				s.TextColor(p.InkMuted), s.SingleLine(true),
			)
		}
		if spec.Query != "" {
			ui.Box().Key(spec.Key+"-query").Style(
				s.Padding(1, 6), s.Radius(p.RXS), s.Background(p.AccentDim), s.NoShrink(true),
			).Children(func() {
				ui.Text("/"+spec.Query).Style(
					s.Font("monospace"), s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium),
					s.TextColor(p.Accent), s.SingleLine(true),
				)
			})
		}
		ui.Spacer()
		if len(spec.Items) > 0 {
			ui.Text(strconv.Itoa(len(spec.Items))).Style(
				s.Font("monospace"), s.FontFeatures("tnum"),
				s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true),
			)
		}
	})
}

func renderCommandMenuFooter(p theme.Palette, key, hints string, width float32) {
	bg := p.Ink.Alpha(theme.Lerp(0.02, 0.03, p.DarkMix))
	ui.Row().Key(key+"-ftr").Style(
		s.Width(s.Fill), s.Height(28), s.Padding(0, 14), s.Background(bg),
		s.Align(s.Center), s.Gap(12),
	).Children(func() {
		for _, raw := range strings.Split(hints, " · ") {
			seg := strings.TrimSpace(raw)
			if seg == "" {
				continue
			}
			keys, act, ok := strings.Cut(seg, " ")
			act = strings.TrimSpace(act)
			if !ok || keys == "" || act == "" {
				ui.Text(seg).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
				continue
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
					for _, k := range strings.Split(keys, "/") {
						k = strings.TrimSpace(k)
						if k == "" {
							continue
						}
						if k == "Enter" {
							k = "↵"
						}
						renderCommandMenuKeycap(p, k)
					}
				})
				ui.Text(act).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
			})
		}
		ui.Spacer()
		if width >= commandMenuEscMinW {
			renderCommandMenuKeycap(p, "Esc")
		}
	})
}

func renderCommandMenuKeycap(p theme.Palette, label string) {
	ui.Box().Style(
		s.Height(17), s.Padding(0, 5), s.Radius(4), s.Background(p.Float),
		s.BorderWidth(1), s.BorderColor(p.LineFloat),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(label).Style(s.Font("monospace"), s.FontSize(10), s.TextColor(p.InkMuted), s.SingleLine(true))
	})
}

func renderCommandMenuBody(p theme.Palette, spec CommandMenuSpec, gate *PointerHoverGate, width float32, compactTwoLine bool) {
	if len(spec.Items) == 0 {
		MenuEmpty(p, spec.EmptyText)
		return
	}
	var cmdColW float32
	if !compactTwoLine {
		cmdColW = measureCommandMenuColW(spec.Items, width)
	}
	lastNotified := spec.Active
	notifyHover := func(hoverIdx int) {
		if spec.OnHover == nil || hoverIdx == lastNotified {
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
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(5, 8, 3, 8), s.Background(p.LineSoft))
		}
		if showLbl {
			ui.Row().Key(spec.Key+"-grp-"+lastGroupKey).Style(s.Width(s.Fill), s.Height(commandMenuGroupRowH), s.Padding(0, 10), s.Align(s.Center)).Children(func() {
				ui.Text(item.Group).Style(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkFaint), s.SingleLine(true))
			})
		}
		renderCommandMenuRow(p, spec, i, item, cmdColW, compactTwoLine, gate, notifyHover)
	}
}
func measureCommandMenuColW(items []CommandMenuItem, width float32) float32 {
	maxCol := max(commandMenuMinColW, min(commandMenuMaxColW, width*commandMenuColMaxFrac))
	cmdStyle, argStyle := s.Of(s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium)), s.Of(s.Font("monospace"), s.FontSize(theme.FontLabel))
	var widest float32
	for _, it := range items {
		w := ui.ShapeText(it.Prefix+it.Name, cmdStyle, 0).Width
		if it.ArgHint != "" {
			w += ui.ShapeText(" "+it.ArgHint, argStyle, 0).Width
		}
		widest = max(widest, w)
	}
	return min(max(widest+8, commandMenuMinColW), maxCol)
}
func renderCommandMenuSpans(p theme.Palette, item CommandMenuItem, active bool, extra ...s.Attr) {
	prefixCol := p.InkFaint
	if active {
		prefixCol = p.Accent
	}
	mono := func(text string, col s.Color) {
		ui.Text(text).Style(s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(col))
	}
	ui.RichText(func() {
		if item.Prefix != "" {
			mono(item.Prefix, prefixCol)
		}
		if colon := strings.LastIndexByte(item.Name, ':'); colon >= 0 {
			mono(item.Name[:colon+1], p.InkMuted)
			if tail := item.Name[colon+1:]; tail != "" {
				mono(tail, p.Ink)
			}
		} else if item.Name != "" {
			mono(item.Name, p.Ink)
		}
		if item.ArgHint != "" {
			ui.Text(" "+item.ArgHint).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
		}
	}).Style(append([]s.Attr{s.SingleLine(true), s.Ellipsis("…")}, extra...)...)
}
func renderCommandMenuRow(p theme.Palette, spec CommandMenuSpec, idx int, item CommandMenuItem, cmdColW float32, compactTwoLine bool, gate *PointerHoverGate, notifyHover func(int)) {
	rowKey, label := cmp.Or(item.Key, spec.Key+"-item-"+strconv.Itoa(idx)), cmp.Or(item.Title, item.Prefix+item.Name)
	rowH, active, bg := CommandMenuSingleRowH, idx == spec.Active, s.Transparent
	if compactTwoLine {
		rowH = CommandMenuTwoLineRowH
	}
	if active {
		bg = p.CardHover
	}
	// 键盘上下切项不加背景色过渡，保证焦点高亮零延迟跟手。
	row := ui.ButtonBase().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(rowH), s.Padding(0, 10), s.Radius(PopoverRowRadius(p)),
		s.Cursor(s.CursorPointer), s.Background(bg), s.Pressed(s.Background(p.Elevated)),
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
	ic, iconCol, descCol := cmp.Or(item.Icon, icons.Terminal), p.IconMuted, p.InkFaint
	if active {
		iconCol, descCol = p.Accent, p.InkMuted
	}
	row.Children(func() {
		if !compactTwoLine {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Box().Style(s.Width(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(iconCol))
				})
				ui.Box().Style(s.Width(cmdColW), s.NoShrink(true), s.Overflow(s.Clip), s.Align(s.Start)).Children(func() {
					renderCommandMenuSpans(p, item, active, s.Width(s.Fill))
				})
				if item.Description != "" {
					ui.Text(item.Description).Style(s.FontSize(theme.FontCaption), s.TextColor(descCol), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				} else {
					ui.Spacer()
				}
				if item.Source != "" {
					ui.Text(item.Source).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
				}
			})
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.Center), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Box().Style(s.Width(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(iconCol))
				})
				renderCommandMenuSpans(p, item, active, s.Grow(1), s.MinWidth(0))
				if item.Source != "" {
					ui.Text(item.Source).Style(s.FontSize(theme.FontMicro), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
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
