// widgets_inputs.go 提供复制反馈按钮、搜索输入框、面板空态占位、Diff 统计标签与状态圆点组件。
package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

type copyButtonSpec struct {
	key      string
	label    string
	tooltip  string
	text     string
	until    *time.Time // 可选外部截止时间（供父行保持悬停显示）；为 nil 时使用 ui.Local
	size     float32
	iconSize float32
	radius   float32
	idleBg   ui.Color
	hoverBg  ui.Color
	idleFg   ui.Color
	hoverFg  ui.Color
}

// copyIconButton 画带 1.5s 对勾反馈的复制图标按钮，自动写入剪贴板并安排反馈到期重绘。
func copyIconButton(c *ui.Context, p palette, spec copyButtonSpec) (ui.Element, bool) {
	size := spec.size
	if size <= 0 {
		size = 24
	}
	iconSize := spec.iconSize
	if iconSize <= 0 {
		if size >= 26 {
			iconSize = 12.5
		} else if size >= 24 {
			iconSize = 13.5
		} else {
			iconSize = 12
		}
	}
	radius := spec.radius
	if radius <= 0 {
		if size >= 26 {
			radius = p.rBtn
		} else {
			radius = p.rSM
		}
	}
	label := spec.label
	if label == "" {
		label = locales.In(c.Locale()).CommonCopy()
	}
	tip := spec.tooltip
	if tip == "" {
		tip = label
	}

	btn := applyHoverColors(ui.ButtonBase(c.Key(spec.key)).Size(size, size).Radius(radius).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(tip), p)

	untilPtr := spec.until
	if untilPtr == nil {
		untilPtr = ui.Local(btn, "copy-until", func() time.Time { return time.Time{} })
	}
	if btn.Clicked() {
		mygo.Clipboard.WriteText(spec.text)
		*untilPtr = c.Now().Add(copyFeedbackDuration)
	}

	copied := c.Now().Before(*untilPtr)
	if copied {
		c.After(untilPtr.Sub(c.Now()))
	}

	bg := spec.idleBg
	if bg == (ui.Color{}) {
		bg = ui.Transparent
	}
	hoverBg := spec.hoverBg
	if hoverBg == (ui.Color{}) {
		hoverBg = p.cardHover
	}
	fg := spec.idleFg
	if fg == (ui.Color{}) {
		fg = p.inkFaint
	}
	hoverFg := spec.hoverFg
	if hoverFg == (ui.Color{}) {
		hoverFg = p.ink
	}

	if btn.Hovered() {
		bg = hoverBg
		fg = hoverFg
	}
	ic := iconCopy
	if copied {
		ic = iconCheck
		fg = p.ok
	}

	btn.Background(bg).Children(func() {
		ui.Icon(c, ic).Size(iconSize, iconSize).TextColor(fg).ContentTransition(ui.ContentTransition{})
	})
	return btn, copied
}

type searchInputSpec struct {
	boxKey      string
	inputKey    string
	clearKey    string
	query       *string
	label       string
	placeholder string
	clearLabel  string
	height      float32
	fontSize    float32
	iconSize    float32
	padX        float32
	handle      *ui.Handle
}

// searchInputBox 画带搜索图标与条件清除钮的卡片式搜索输入框，供设置页与文件面板共用。
func searchInputBox(c *ui.Context, p palette, spec searchInputSpec) ui.Element {
	h := spec.height
	if h <= 0 {
		h = 28
	}
	fontSize := spec.fontSize
	if fontSize <= 0 {
		fontSize = 12.5
	}
	iconSize := spec.iconSize
	if iconSize <= 0 {
		iconSize = 13
	}
	padX := spec.padX
	if padX <= 0 {
		padX = 8
	}
	clearLabel := spec.clearLabel
	if clearLabel == "" {
		clearLabel = locales.In(c.Locale()).CommonClearSearch()
	}

	field := ui.Row(c.Key(spec.boxKey)).Grow(1).MinWidth(0).Height(h).Padding(0, padX).Gap(6).
		Radius(p.rBtn).Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center)
	field.Children(func() {
		ui.Icon(c, iconSearch).Size(iconSize, iconSize).TextColor(p.inkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key(spec.inputKey), spec.query).
			Label(spec.label).Placeholder(spec.placeholder).PlaceholderColor(p.inkFaint).
			FontSize(fontSize).TextColor(p.ink).Grow(1).MinWidth(0)
		if spec.handle != nil {
			in.Bind(spec.handle)
		}
		if *spec.query != "" {
			iconButton(c, p, iconButtonSpec{
				key:      spec.clearKey,
				icon:     iconClose,
				label:    clearLabel,
				size:     18,
				iconSize: 11,
				radius:   p.rSM,
				onClick:  func() { *spec.query = "" },
			})
		}
	})
	return field
}

type placeholderSpec struct {
	key       string
	icon      *ui.SVG
	iconSize  float32
	iconColor ui.Color
	title     string
	subtitle  string
	subColor  ui.Color
	subSize   float32
	gap       float32
	padBottom float32
	actions   func()
}

// panelPlaceholder 画居中图标 + 标题 + 副标题 + 可选操作按钮的空态或错误态占位视图。
func panelPlaceholder(c *ui.Context, p palette, spec placeholderSpec) {
	iconSize := spec.iconSize
	if iconSize <= 0 {
		iconSize = 28
	}
	iconColor := spec.iconColor
	if iconColor == (ui.Color{}) {
		iconColor = p.inkFaint
	}
	subColor := spec.subColor
	if subColor == (ui.Color{}) {
		subColor = p.inkMuted
	}
	subSize := spec.subSize
	if subSize <= 0 {
		subSize = 12.5
	}
	gap := spec.gap
	if gap <= 0 {
		gap = 10
	}

	col := ui.Column(c.Key(spec.key)).Grow(1).MinHeight(0).FillWidth().Center().Gap(gap).
		Padding(0, 24, spec.padBottom, 24)
	col.Children(func() {
		if spec.icon != nil {
			ui.Icon(c, spec.icon).Size(iconSize, iconSize).TextColor(iconColor)
		}
		if spec.title != "" {
			ui.Text(c, spec.title).FontSize(14).FontWeight(500).TextColor(p.ink)
		}
		if spec.subtitle != "" {
			ui.Text(c, spec.subtitle).FontSize(subSize).TextColor(subColor).TextAlign(ui.Center)
		}
		if spec.actions != nil {
			spec.actions()
		}
	})
}

// diffStat 画统一风格的绿 +N / 红 −M 改动行数统计（等宽数字 tnum + Unicode 负号 −）。
func diffStat(c *ui.Context, p palette, added, removed int, fontSize, gap float32, grouped, showZero bool) {
	if !showZero && added <= 0 && removed <= 0 {
		return
	}
	if fontSize <= 0 {
		fontSize = 12
	}
	if gap <= 0 {
		gap = 4
	}
	fmtNum := func(n int) string {
		if grouped {
			return formatGroupedInt(n)
		}
		return fmt.Sprintf("%d", n)
	}
	ui.Row(c).Gap(gap).AlignItems(ui.Center).Shrink(0).Children(func() {
		if showZero || added > 0 {
			ui.Text(c, "+"+fmtNum(added)).Font("monospace").FontSize(fontSize).TextColor(p.ok).FontFeatures("tnum").SingleLine()
		}
		if showZero || removed > 0 {
			ui.Text(c, "−"+fmtNum(removed)).Font("monospace").FontSize(fontSize).TextColor(p.danger).FontFeatures("tnum").SingleLine()
		}
	})
}

// statusDot 画实心或空心状态圆点（常用于侧栏状态、通知项、Magpie 连接状态与未读角标）。
func statusDot(c *ui.Context, size float32, col ui.Color, hollow bool) ui.Element {
	if size <= 0 {
		size = 7
	}
	r := size / 2
	el := ui.Box(c).Size(size, size).Radius(r).Shrink(0)
	if hollow {
		el.Border(1.2, col)
	} else {
		el.Background(col)
	}
	return el
}
