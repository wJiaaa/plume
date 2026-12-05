// Package market 实现 Plume「插件市场」页的 Electron 1:1 视觉骨架：
// 响应式 1/2/3 列等宽卡片网格、6 色首字母圆角标记、清爽无边框分组头、
// 大标题字页头、单行货架筛选条、市场目录卡片以及详情页 README 视图。
//
// market_grid.go 提供响应式列数计算、等宽网格排版、6 色首字母标记与分组头组件。
package market

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// GridColsForWidth 按 Electron @container 断点（42rem=672px / 64rem=1024px）决定卡片网格列数。
func GridColsForWidth(width float32) int {
	if width <= 0 || width >= 980 {
		return 3
	}
	if width >= 640 {
		return 2
	}
	return 1
}

// BuildCardGrid 将 count 张卡片按 cols 列均匀排成等宽等高网格，末行自动补齐隐形占位格避免卡片被拉伸。
func BuildCardGrid(c *ui.Context, key string, cols, count int, render func(idx int)) {
	if count <= 0 || render == nil {
		return
	}
	if cols < 1 {
		cols = 1
	}
	ui.Column(c.Key(key)).FillWidth().Gap(theme.Space12).Children(func() {
		for start := 0; start < count; start += cols {
			rowIdx := start / cols
			ui.Row(c.Key(fmt.Sprintf("%s-r%d", key, rowIdx))).FillWidth().Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
				for col := 0; col < cols; col++ {
					idx := start + col
					if idx < count {
						ui.Box(c.Key(fmt.Sprintf("%s-c%d", key, idx))).Grow(1).MinWidth(0).Children(func() {
							render(idx)
						})
					} else {
						ui.Box(c.Key(fmt.Sprintf("%s-pad-%d-%d", key, rowIdx, col))).Grow(1).MinWidth(0)
					}
				}
			})
		}
	})
}

// TintForName 按名称 Unicode 码点哈希稳定分配 6 种语义色相之一（对齐 Electron skills.css TINTS=6）。
func TintForName(p theme.Palette, name string) ui.Color {
	sum := 0
	for _, r := range name {
		sum += int(r)
	}
	if sum < 0 {
		sum = -sum
	}
	palette := [6]ui.Color{p.Accent, p.Chart2, p.Chart3, p.Violet, p.Chart5, p.Ok}
	return palette[sum%len(palette)]
}

// FirstMarkLetter 提取名称首个字母或数字并转为大写，无匹配时返回 "?"。
func FirstMarkLetter(name string) string {
	for _, r := range strings.TrimSpace(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return "?"
}

// BuildEntryIcon 优先渲染已解码的真实 PNG Logo（圆角裁剪），无图时优雅回退 6 色首字母标记。
func BuildEntryIcon(c *ui.Context, p theme.Palette, name string, bmp *ui.Bitmap, size, radius float32, dimmed bool) {
	if bmp != nil {
		img := ui.Image(c, bmp).Size(size, size).Radius(radius).Fit(ui.Cover).Shrink(0)
		if dimmed {
			img.Opacity(0.55)
		}
		return
	}
	BuildTintMark(c, p, name, size, radius, dimmed)
}

// BuildTintMark 绘制 40×40（或指定尺寸）圆角首字母彩底标记，支持禁用态淡化。
func BuildTintMark(c *ui.Context, p theme.Palette, name string, size, radius float32, dimmed bool) {
	tint := TintForName(p, name)
	bgAlpha := float32(0.14)
	fgAlpha := float32(1.0)
	if dimmed {
		bgAlpha = 0.08
		fgAlpha = 0.55
	}
	fontSize := theme.FontH2
	if size >= 48 {
		fontSize = theme.FontH1
	}
	ui.Box(c).Size(size, size).Radius(radius).Background(tint.Alpha(bgAlpha)).Center().Shrink(0).Children(func() {
		ui.Text(c, FirstMarkLetter(name)).FontSize(fontSize).FontWeight(theme.WeightSemibold).TextColor(tint.Alpha(fgAlpha))
	})
}

// BuildShelfHeader 绘制 Electron 风格无外框分组头（语义标题 + 淡色数字 + 可选截断路径/说明 + 右侧轻动作）。
func BuildShelfHeader(c *ui.Context, p theme.Palette, key, title string, count int, meta string, monoMeta bool, actions func()) {
	ui.Row(c.Key(key)).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Padding(0, 0, theme.Space10, 0).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, title).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink).SingleLine().Shrink(0)
			ui.Text(c, fmt.Sprintf("%d", count)).FontSize(theme.FontSmall).TextColor(p.InkFaint).SingleLine().Shrink(0)
			if m := strings.TrimSpace(meta); m != "" {
				txt := ui.Text(c, m).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
				if monoMeta {
					txt.Font("monospace")
				}
			}
		})
		if actions != nil {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(theme.Space4).Children(actions)
		}
	})
}

// CardSurfaceColors 计算统一市场/技能/连接器卡片的常态与悬停底色和描边色（对齐 Electron .skl-card / .mcp-card）。
func CardSurfaceColors(p theme.Palette, hovered, selected bool) (bg, border ui.Color) {
	bg = p.Card.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))
	border = p.LineSoft.Alpha(0.82)
	if hovered {
		bg = p.CardHover.Alpha(theme.Lerp(0.75, 0.65, p.DarkMix))
		border = p.Line
	}
	if selected {
		border = p.Accent.Alpha(0.58)
	}
	return bg, border
}
