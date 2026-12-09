// command_menu.go 提供面向 `/` 等前缀命令补全的 L2 原生命令菜单分子组件（零业务与 *app 依赖）。
package overlay

import (
	"cmp"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	ActiveFunc   func() int // 可选响应式当前高亮下标，避免键盘上下移动触发整表重建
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

// CommandMenu 渲染锚定于输入框上方的原生命令补全菜单（采用 MotionCrisp 极速动效预设；窗口缩放仅在断点切换布局，绝不随 1px 重建 Popover）。
func CommandMenu(spec CommandMenuSpec) {
	if spec.Open != nil {
		openFn := spec.Open
		spec.Open = nil
		PopoverHost(openFn, PopoverHostOptions{MotionPreset: MotionCrisp}, func() {
			renderCommandMenu(spec)
		})
		return
	}
	renderCommandMenu(spec)
}

func renderCommandMenu(spec CommandMenuSpec) {
	r := theme.Reader()
	winSize := ui.Current().Size()
	gate := spec.PointerGate
	if gate == nil {
		gate = NewPointerHoverGate()
	}
	wantW := cmp.Or(spec.Width, CommandMenuDefaultWidth)
	maxH := cmp.Or(spec.MaxHeight, CommandMenuMaxHeight)
	label := cmp.Or(spec.Label, spec.HeaderTitle)
	widthMemo := ui.NewMemo(func() float32 {
		availW := max(float32(160), winSize.Get().Width-PopoverEdgeMargin*2)
		return min(wantW, availW)
	})
	compactMemo := ui.NewMemo(func() bool { return widthMemo.Get() < CommandMenuCompactBreakpoint })
	showEscMemo := ui.NewMemo(func() bool { return widthMemo.Get() >= commandMenuEscMinW })

	var footerFn func()
	if spec.FooterHints != "" {
		footerFn = func() { renderCommandMenuFooter(r, spec.Key, spec.FooterHints, showEscMemo) }
	}
	Popover(PopoverSpec{
		Key:            spec.Key,
		Anchor:         spec.Anchor,
		Column:         spec.Column,
		Placement:      PlacementTop,
		Align:          AlignStart,
		Surface:        SurfaceMenu,
		Width:          wantW,
		MaxHeight:      maxH,
		Role:           ui.RoleMenu,
		Label:          label,
		MotionPreset:   MotionCrisp,
		ScrollState:    spec.ScrollState,
		ScrollEdgeFade: true,
		HandleEscape:   spec.HandleEscape,
		OnClose:        spec.OnClose,
		OnCard: func(card ui.Element) {
			card.OnPointerMove(func(lx, ly float32) { gate.ObserveMove(card, lx, ly) })
			if spec.OnCard != nil {
				spec.OnCard(card)
			}
		},
		Header: func() { renderCommandMenuHeader(r, spec) },
		Footer: footerFn,
		Body: func(ui.Element) {
			ui.DynamicOn(compactMemo.Get, func(compactTwoLine bool) {
				renderCommandMenuBody(r, spec, gate, widthMemo, compactTwoLine)
			})
		},
	})
}

func renderCommandMenuHeader(r ui.Reader[theme.Palette], spec CommandMenuSpec) {
	ui.Row().Key(spec.Key+"-hdr").Style(
		s.Width(s.Fill), s.Padding(7, 14, 7, 14), s.Align(s.Center), s.Gap(8),
	).Children(func() {
		if spec.HeaderTitle != "" {
			ui.Text(spec.HeaderTitle).Style(
				s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.SingleLine(true),
			)
		}
		if spec.Query != "" {
			ui.Box().Key(spec.Key+"-query").Style(
				s.Padding(1, 6), s.NoShrink(true),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RXS), s.Background(cur.AccentDim)) }),
			).Children(func() {
				ui.Text("/"+spec.Query).Style(
					s.Font("monospace"), s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })), s.SingleLine(true),
				)
			})
		}
		ui.Spacer()
		if len(spec.Items) > 0 {
			ui.Text(strconv.Itoa(len(spec.Items))).Style(
				s.Font("monospace"), s.FontFeatures("tnum"),
				s.FontSize(theme.FontMicro), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.SingleLine(true), s.NoShrink(true),
			)
		}
	})
}

func renderCommandMenuFooter(r ui.Reader[theme.Palette], key, hints string, showEsc *ui.Memo[bool]) {
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key(key+"-ftr").Style(
		s.Width(s.Fill), s.Height(28), s.Padding(0, 14),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink.Alpha(theme.Lerp(0.02, 0.03, cur.DarkMix)) })),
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
				ui.Text(seg).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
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
						renderCommandMenuKeycap(r, k)
					}
				})
				ui.Text(act).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
			})
		}
		ui.Spacer()
		ui.Show(showEsc, func() { renderCommandMenuKeycap(r, "Esc") })
	})
}

func renderCommandMenuKeycap(r ui.Reader[theme.Palette], label string) {
	ui.Box().Style(
		s.Height(17), s.Padding(0, 5), s.Radius(4), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Background(cur.Float), s.BorderColor(cur.LineFloat)) }),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(label).Style(s.Font("monospace"), s.FontSize(10), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.SingleLine(true))
	})
}
