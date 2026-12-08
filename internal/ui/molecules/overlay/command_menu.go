// command_menu.go 提供面向 `/` 等前缀命令补全的 L2 原生命令菜单分子组件（零业务与 *app 依赖）。
package overlay

import (
	"cmp"
	"strconv"
	"strings"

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
	AnchorHandle ui.Handle
	ColumnHandle ui.Handle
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
	HandleEscape bool
	OnClose      func()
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

// CommandMenu 渲染锚定于输入框上方的原生命令补全菜单。
func CommandMenu(c *ui.Context, p theme.Palette, spec CommandMenuSpec) {
	winW, _ := c.Size()
	availW := max(float32(160), winW-PopoverEdgeMargin*2)
	width := min(cmp.Or(spec.Width, CommandMenuDefaultWidth), availW)
	maxH := cmp.Or(spec.MaxHeight, CommandMenuMaxHeight)
	label := cmp.Or(spec.Label, spec.HeaderTitle)
	compactTwoLine := width < CommandMenuCompactBreakpoint

	var footerFn func()
	if spec.FooterHints != "" {
		footerFn = func() { renderCommandMenuFooter(c, p, spec.Key, spec.FooterHints, width) }
	}
	Popover(c, p, PopoverSpec{
		Key:            spec.Key,
		AnchorHandle:   spec.AnchorHandle,
		ColumnHandle:   spec.ColumnHandle,
		Placement:      PlacementTop,
		Align:          AlignStart,
		Surface:        SurfaceMenu,
		Width:          width,
		MaxHeight:      maxH,
		Role:           ui.RoleMenu,
		Label:          label,
		ScrollState:    spec.ScrollState,
		ScrollEdgeFade: true,
		NoExit:         true,
		HandleEscape:   spec.HandleEscape,
		OnClose:        spec.OnClose,
		Header:         func() { renderCommandMenuHeader(c, p, spec) },
		Footer:         footerFn,
		Body:           func(card ui.Element) { renderCommandMenuBody(c, p, card, spec, width, compactTwoLine) },
	})
}

func renderCommandMenuHeader(c *ui.Context, p theme.Palette, spec CommandMenuSpec) {
	ui.Row(c.Key(spec.Key+"-hdr")).FillWidth().Padding(7, 14, 7, 14).AlignItems(ui.Center).Gap(8).Children(func() {
		if spec.HeaderTitle != "" {
			ui.Text(c, spec.HeaderTitle).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
				TextColor(p.InkMuted).SingleLine()
		}
		if spec.Query != "" {
			ui.Box(c.Key(spec.Key+"-query")).Padding(1, 6).Radius(p.RXS).Background(p.AccentDim).Shrink(0).Children(func() {
				ui.Text(c, "/"+spec.Query).Font("monospace").FontSize(theme.FontMicro).FontWeight(theme.WeightMedium).
					TextColor(p.Accent).SingleLine()
			})
		}
		ui.Spacer(c)
		if len(spec.Items) > 0 {
			ui.Text(c, strconv.Itoa(len(spec.Items))).Font("monospace").FontFeatures("tnum").
				FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Shrink(0)
		}
	})
}

func renderCommandMenuFooter(c *ui.Context, p theme.Palette, key, hints string, width float32) {
	bg := p.Ink.Alpha(theme.Lerp(0.02, 0.03, p.DarkMix))
	ui.Row(c.Key(key+"-ftr")).FillWidth().Height(28).Padding(0, 14).Background(bg).
		AlignItems(ui.Center).Gap(12).Children(func() {
		for _, raw := range strings.Split(hints, " · ") {
			seg := strings.TrimSpace(raw)
			if seg == "" {
				continue
			}
			keys, action, ok := strings.Cut(seg, " ")
			action = strings.TrimSpace(action)
			if !ok || keys == "" || action == "" {
				ui.Text(c, seg).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Shrink(0)
				continue
			}
			ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(0).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Children(func() {
					for _, k := range strings.Split(keys, "/") {
						k = strings.TrimSpace(k)
						if k == "" {
							continue
						}
						if k == "Enter" {
							k = "↵"
						}
						renderCommandMenuKeycap(c, p, k)
					}
				})
				ui.Text(c, action).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Shrink(0)
			})
		}
		ui.Spacer(c)
		if width >= commandMenuEscMinW {
			renderCommandMenuKeycap(c, p, "Esc")
		}
	})
}

func renderCommandMenuKeycap(c *ui.Context, p theme.Palette, label string) {
	ui.Box(c).Height(17).Padding(0, 5).Radius(4).Background(p.Float).Border(1, p.LineFloat).
		Center().Shrink(0).Children(func() {
		ui.Text(c, label).Font("monospace").FontSize(10).TextColor(p.InkMuted).SingleLine()
	})
}

func renderCommandMenuBody(c *ui.Context, p theme.Palette, card ui.Element, spec CommandMenuSpec, width float32, compactTwoLine bool) {
	if len(spec.Items) == 0 {
		MenuEmpty(c, p, spec.EmptyText)
		return
	}
	type cmdMenuPtrState struct {
		init  bool
		query string
		count int
		last  ui.Point
	}
	ptrSt := ui.Local(card, "cmd-menu-ptr", func() cmdMenuPtrState { return cmdMenuPtrState{} })
	if ptrSt.query != spec.Query || ptrSt.count != len(spec.Items) {
		ptrSt.init, ptrSt.query, ptrSt.count = false, spec.Query, len(spec.Items)
	}
	pointerMoved := false
	if px, py, over := card.PointerPosition(); over {
		if !ptrSt.init {
			ptrSt.last, ptrSt.init = ui.Point{X: px, Y: py}, true
		} else if dx, dy := px-ptrSt.last.X, py-ptrSt.last.Y; dx > 0.5 || dx < -0.5 || dy > 0.5 || dy < -0.5 {
			ptrSt.last, pointerMoved = ui.Point{X: px, Y: py}, true
		}
	}

	var cmdColW float32
	if !compactTwoLine {
		cmdColW = measureCommandMenuColW(c, spec.Items, width)
	}
	lastGroupKey := ""
	for i, item := range spec.Items {
		var showDiv, showLbl bool
		lastGroupKey, showDiv, showLbl = commandMenuGroupHeader(spec.ShowGroups, i, item, lastGroupKey, spec.HeaderTitle)
		if showDiv {
			ui.Box(c).FillWidth().Height(1).Margin(5, 8, 3, 8).Background(p.LineSoft)
		}
		if showLbl {
			ui.Row(c.Key(spec.Key+"-grp-"+lastGroupKey)).FillWidth().Height(commandMenuGroupRowH).Padding(0, 10).
				AlignItems(ui.Center).Children(func() {
				ui.Text(c, item.Group).FontSize(theme.FontMicro).FontWeight(theme.WeightMedium).
					TextColor(p.InkFaint).SingleLine()
			})
		}
		renderCommandMenuRow(c, p, spec, i, item, cmdColW, compactTwoLine, pointerMoved)
	}
}

func measureCommandMenuColW(c *ui.Context, items []CommandMenuItem, width float32) float32 {
	maxCol := max(commandMenuMinColW, min(commandMenuMaxColW, width*commandMenuColMaxFrac))
	var widest float32
	for _, it := range items {
		spans := []ui.Span{{Text: it.Prefix + it.Name, Font: "monospace", Size: theme.FontControl, Weight: theme.WeightMedium}}
		if it.ArgHint != "" {
			spans = append(spans, ui.Span{Text: " " + it.ArgHint, Font: "monospace", Size: theme.FontLabel})
		}
		if w, _ := c.MeasureText(0, spans...); w > widest {
			widest = w
		}
	}
	return min(max(widest+8, commandMenuMinColW), maxCol)
}

func commandMenuSpans(p theme.Palette, item CommandMenuItem, active bool) []ui.Span {
	mono := func(text string, col ui.Color) ui.Span {
		return ui.Span{Text: text, Font: "monospace", Size: theme.FontControl, Weight: theme.WeightMedium, Color: col}
	}
	prefixCol := p.InkFaint
	if active {
		prefixCol = p.Accent
	}
	spans := make([]ui.Span, 0, 4)
	if item.Prefix != "" {
		spans = append(spans, mono(item.Prefix, prefixCol))
	}
	if colon := strings.LastIndexByte(item.Name, ':'); colon >= 0 {
		spans = append(spans, mono(item.Name[:colon+1], p.InkMuted))
		if tail := item.Name[colon+1:]; tail != "" {
			spans = append(spans, mono(tail, p.Ink))
		}
	} else if item.Name != "" {
		spans = append(spans, mono(item.Name, p.Ink))
	}
	if item.ArgHint != "" {
		spans = append(spans, ui.Span{Text: " " + item.ArgHint, Font: "monospace", Size: theme.FontLabel, Color: p.InkFaint})
	}
	return spans
}

func renderCommandMenuRow(c *ui.Context, p theme.Palette, spec CommandMenuSpec, idx int, item CommandMenuItem, cmdColW float32, compactTwoLine, pointerMoved bool) {
	rowKey := cmp.Or(item.Key, spec.Key+"-item-"+strconv.Itoa(idx))
	label := cmp.Or(item.Title, item.Prefix+item.Name)
	rowH := CommandMenuSingleRowH
	if compactTwoLine {
		rowH = CommandMenuTwoLineRowH
	}
	row := ui.ButtonBase(c.Key(rowKey)).FillWidth().Height(rowH).Padding(0, 10).
		Radius(PopoverRowRadius(p)).Role(ui.RoleMenuItem).Label(label).Cursor(ui.CursorPointer)

	active := idx == spec.Active
	if row.Hovered() && pointerMoved && !active && spec.OnHover != nil {
		spec.OnHover(idx)
	}
	bg := ui.Transparent
	if row.Pressed() {
		bg = p.Elevated
	} else if active {
		bg = p.CardHover
	}
	// 键盘上下切项不加背景色过渡，保证焦点高亮零延迟跟手。
	row.Background(bg)

	ic := cmp.Or(item.Icon, icons.Terminal)
	iconCol, descCol := p.IconMuted, p.InkFaint
	if active {
		iconCol, descCol = p.Accent, p.InkMuted
	}
	spans := commandMenuSpans(p, item, active)

	row.Children(func() {
		if !compactTwoLine {
			ui.Row(c).FillWidth().FillHeight().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c).Width(16).Shrink(0).Center().Children(func() {
					ui.Icon(c, ic).Size(14, 14).TextColor(iconCol)
				})
				ui.Box(c).Width(cmdColW).Shrink(0).Clip().AlignItems(ui.Start).Children(func() {
					ui.RichText(c, spans...).SingleLine().Ellipsis("…").FillWidth()
				})
				if item.Description != "" {
					ui.Text(c, item.Description).FontSize(theme.FontCaption).TextColor(descCol).
						SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				} else {
					ui.Spacer(c)
				}
				if item.Source != "" {
					ui.Text(c, item.Source).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Shrink(0)
				}
			})
			return
		}
		ui.Column(c).FillWidth().FillHeight().Justify(ui.Center).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Box(c).Width(16).Shrink(0).Center().Children(func() {
					ui.Icon(c, ic).Size(14, 14).TextColor(iconCol)
				})
				ui.RichText(c, spans...).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				if item.Source != "" {
					ui.Text(c, item.Source).FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Shrink(0)
				}
			})
			if item.Description != "" {
				ui.Box(c).FillWidth().Padding(0, 0, 0, 24).Children(func() {
					ui.Text(c, item.Description).FontSize(theme.FontLabel).TextColor(descCol).
						SingleLine().Ellipsis("…").FillWidth()
				})
			}
		})
	})

	if spec.OnSelect != nil {
		selectIdx := idx
		row.OnClick(func() { spec.OnSelect(selectIdx) })
	}
}
