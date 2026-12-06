// toolbar.go 实现对齐旧版 @plume/ui AnnotateToolbar 的固定深色毛玻璃浮动工具条：
// 36px 纯图标 8 工具按钮、撤销/重做/条件显示删除选中/清空、可选置顶与下载、退出与唯一实心白确认钮，
// 全控件 KeepFocus 防止打字时失焦，并支持空白处拖动工具条。
package annotate

import (
	"image/color"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BubbleSide 指定属性气泡相对主工具条的展开方向（截屏时背离选区，看图器默认向上）。
type BubbleSide uint8

const (
	BubbleAbove BubbleSide = iota
	BubbleBelow
)

// ToolbarLabels 允许调用方注入多语言工具栏与属性气泡文案，保持本引擎零 locales 业务耦合。
type ToolbarLabels struct {
	Pen            string
	Arrow          string
	Line           string
	Rect           string
	Ellipse        string
	Step           string
	Text           string
	Mosaic         string
	Undo           string
	Redo           string
	DeleteSelected string
	Clear          string
	Pin            string
	Download       string
	Cancel         string
	Confirm        string
	Thin           string
	Medium         string
	Thick          string
	ColorRed       string
	ColorBlue      string
	ColorGreen     string
	ColorYellow    string
	ColorBlack     string
	BgTransparent  string
	BgWhite        string
	BgBlack        string
	BgPaleYellow   string
}

// ToolbarConfig 配置浮动标注工具条的可选动作、气泡方向与拖拽回调。
type ToolbarConfig struct {
	Labels          ToolbarLabels
	BubbleSide      BubbleSide
	HideBubble      bool
	ViewportW       float32 // 视口宽度，用于属性气泡左右防溢出钳制（0 表示不钳制）
	BarLeft         float32 // 主条在视口中的 X 坐标（配合 ViewportW 钳制气泡）
	OnPin           func()
	OnDownload      func()
	OnCancel        func()
	OnConfirm       func()
	ConfirmDisabled bool
	ConfirmDownload bool // 为 true 时确认按钮显示下载图标而非对勾（看图器另存场景）
	OnBarDrag       func(dx, dy float32, held, canceled bool)
	Grabbing        bool
	OnSelectMutated func() // 撤销/重做/删除/清空/切工具后回调，供外部同步文本编辑态
}

const (
	toolbarBtnSize  float32 = 36
	toolbarGap      float32 = 4
	toolbarPadX     float32 = 8
	toolbarPadY     float32 = 6
	toolbarHeight   float32 = 48
	toolbarDividerW float32 = 13 // 1px 线 + 左右 6px 外距
	bubbleGap       float32 = 8
	bubbleHeight    float32 = 40
	BubbleReservePx float32 = 48 // 与旧版 PROPERTIES_HEIGHT = 48 一致
	ToolbarHeightPx float32 = 48
)

var (
	barGlassBg      = ui.RGBA(28, 28, 30, 0.92)
	bubbleGlassBg   = ui.RGBA(28, 28, 30, 0.95)
	glassBorder     = ui.RGBA(255, 255, 255, 0.12)
	glassShadow     = ui.RGBA(0, 0, 0, 0.45)
	glassDivider    = ui.RGBA(255, 255, 255, 0.15)
	glassIconIdle   = ui.RGBA(255, 255, 255, 0.65)
	glassIconHover  = ui.RGB(255, 255, 255)
	glassHoverBg    = ui.RGBA(255, 255, 255, 0.12)
	glassActiveBg   = ui.RGB(255, 255, 255)
	glassActiveFg   = ui.RGB(28, 28, 30)
	bubbleDotIdle   = ui.RGBA(255, 255, 255, 0.55)
	bubbleBtnHover  = ui.RGBA(255, 255, 255, 0.10)
	bubbleBtnActive = ui.RGBA(255, 255, 255, 0.20)
)

// EstimateToolbarWidth 按当前显示按钮数精确估算主工具条宽度（供定位算法首次挂载前计算）。
func EstimateToolbarWidth(hasSelected, hasPin, hasDownload, hasCancel, hasConfirm bool) float32 {
	// 8 个绘图工具 + 3 个历史按钮（撤销/重做/清空）
	btnCount := 8 + 3
	dividers := 1 // 工具区与历史区之间
	if hasSelected {
		btnCount++
	}
	if hasPin || hasDownload {
		dividers++
		if hasPin {
			btnCount++
		}
		if hasDownload {
			btnCount++
		}
	}
	if hasCancel || hasConfirm {
		dividers++
		if hasCancel {
			btnCount++
		}
		if hasConfirm {
			btnCount++
		}
	}
	items := btnCount + dividers
	return toolbarPadX*2 + float32(btnCount)*toolbarBtnSize + float32(dividers)*toolbarDividerW + float32(max(0, items-1))*toolbarGap
}

// BuildToolbar 渲染默认配置的深色玻璃浮动标注工具条（兼容已有无头测试与简短调用）。
func BuildToolbar(c *ui.Context, key string, doc *Document, p theme.Palette, labels ToolbarLabels) {
	BuildFloatingToolbar(c, key, doc, p, ToolbarConfig{
		Labels:     labels,
		BubbleSide: BubbleAbove,
	})
}

// BuildFloatingToolbar 渲染完整的旧版对齐浮动标注工具条及其指向性属性气泡。
func BuildFloatingToolbar(c *ui.Context, key string, doc *Document, p theme.Palette, cfg ToolbarConfig) {
	if doc == nil {
		return
	}
	wrap := ui.Box(c.Key(key + "-wrap")).KeepFocus()
	wrap.Children(func() {
		if !cfg.HideBubble {
			buildPropertiesBubble(c, key+"-bubble", doc, p, cfg)
		}
		bar := ui.Row(c.Key(key)).Padding(toolbarPadY, toolbarPadX).Gap(toolbarGap).Radius(16).
			Background(barGlassBg).Border(1, glassBorder).Shadow(0, 8, 32, 0, glassShadow).
			AlignItems(ui.Center).KeepFocus()
		if cfg.Grabbing {
			bar.Cursor(ui.CursorGrabbing)
		} else if cfg.OnBarDrag != nil {
			bar.Cursor(ui.CursorGrab)
		}
		if cfg.OnBarDrag != nil {
			dx, dy, held := bar.Dragged()
			cfg.OnBarDrag(dx, dy, held, bar.PressCanceled())
		}
		bar.Children(func() {
			// 1. 8 个绘图工具按钮
			for _, tool := range AllTools {
				t := tool
				active := doc.ActiveTool == t
				lbl := cfg.Labels.toolLabel(t)
				buildGlassIconBtn(c, p, key+"-tool-"+string(t), toolIcon(t), 18, lbl, active, false, cfg.Grabbing, func() {
					doc.SetActiveTool(t)
					if cfg.OnSelectMutated != nil {
						cfg.OnSelectMutated()
					}
				})
			}

			buildBarDivider(c)

			// 2. 撤销 / 重做 / 条件删除选中 / 清空
			buildGlassIconBtn(c, p, key+"-undo", icons.Undo2, 18, nonEmpty(cfg.Labels.Undo, "Undo"), false, !doc.CanUndo(), cfg.Grabbing, func() {
				if doc.Undo() && cfg.OnSelectMutated != nil {
					cfg.OnSelectMutated()
				}
			})
			buildGlassIconBtn(c, p, key+"-redo", icons.Redo2, 18, nonEmpty(cfg.Labels.Redo, "Redo"), false, !doc.CanRedo(), cfg.Grabbing, func() {
				if doc.Redo() && cfg.OnSelectMutated != nil {
					cfg.OnSelectMutated()
				}
			})
			if doc.SelectedID != 0 {
				buildGlassIconBtn(c, p, key+"-del", icons.Delete, 18, nonEmpty(cfg.Labels.DeleteSelected, "Delete"), false, false, cfg.Grabbing, func() {
					if doc.DeleteSelected() && cfg.OnSelectMutated != nil {
						cfg.OnSelectMutated()
					}
				})
			}
			buildGlassIconBtn(c, p, key+"-clear", icons.Trash2, 18, nonEmpty(cfg.Labels.Clear, "Clear"), false, !doc.Dirty(), cfg.Grabbing, func() {
				doc.Clear()
				if cfg.OnSelectMutated != nil {
					cfg.OnSelectMutated()
				}
			})

			// 3. 截屏专属输出组（置顶 / 下载）
			if cfg.OnPin != nil || cfg.OnDownload != nil {
				buildBarDivider(c)
				if cfg.OnPin != nil {
					buildGlassIconBtn(c, p, key+"-pin", icons.Pin, 18, nonEmpty(cfg.Labels.Pin, "Pin"), false, false, cfg.Grabbing, cfg.OnPin)
				}
				if cfg.OnDownload != nil {
					buildGlassIconBtn(c, p, key+"-dl", icons.Download, 18, nonEmpty(cfg.Labels.Download, "Download"), false, false, cfg.Grabbing, cfg.OnDownload)
				}
			}

			// 4. 退出取消 + 唯一实心白块确认钮
			if cfg.OnCancel != nil || cfg.OnConfirm != nil {
				buildBarDivider(c)
				if cfg.OnCancel != nil {
					buildCancelBtn(c, p, key+"-cancel", nonEmpty(cfg.Labels.Cancel, "Cancel"), cfg.Grabbing, cfg.OnCancel)
				}
				if cfg.OnConfirm != nil {
					ic := icons.CheckBold
					if cfg.ConfirmDownload {
						ic = icons.Download
					}
					buildConfirmBtn(c, p, key+"-confirm", ic, nonEmpty(cfg.Labels.Confirm, "Done"), cfg.ConfirmDisabled, cfg.Grabbing, cfg.OnConfirm)
				}
			}
		})
	})
}

func buildBarDivider(c *ui.Context) {
	ui.Box(c).Width(1).Height(20).Margin(0, 6).Background(glassDivider)
}

func buildGlassIconBtn(c *ui.Context, p theme.Palette, key string, ic *ui.SVG, iconSz float32, label string, active, disabled, grabbing bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(toolbarBtnSize, toolbarBtnSize).Radius(8).Center().
		KeepFocus().Label(label).Tooltip(label).Disabled(disabled)
	if grabbing {
		btn.Cursor(ui.CursorGrabbing)
	} else if !disabled {
		btn.Cursor(ui.CursorPointer)
	}
	bg, fg := ui.Transparent, glassIconIdle
	switch {
	case active:
		bg, fg = glassActiveBg, glassActiveFg
	case !disabled && btn.Hovered():
		bg, fg = glassHoverBg, glassIconHover
	}
	if disabled {
		btn.Opacity(0.30)
	}
	p.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Icon(c, ic).Size(iconSz, iconSz).TextColor(fg)
	})
	btn.OnClick(onClick)
}

func buildCancelBtn(c *ui.Context, p theme.Palette, key, label string, grabbing bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(toolbarBtnSize).Padding(0, 10).Radius(8).Center().
		KeepFocus().Label(label).Tooltip(label)
	if grabbing {
		btn.Cursor(ui.CursorGrabbing)
	} else {
		btn.Cursor(ui.CursorPointer)
	}
	fg := glassIconIdle
	if btn.Hovered() {
		fg = glassIconHover
	}
	p.Hover(btn)
	btn.Children(func() {
		ui.Icon(c, icons.Close).Size(17, 17).TextColor(fg)
	})
	btn.OnClick(onClick)
}

func buildConfirmBtn(c *ui.Context, p theme.Palette, key string, ic *ui.SVG, label string, disabled, grabbing bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(toolbarBtnSize, toolbarBtnSize).Radius(8).Center().
		KeepFocus().Label(label).Tooltip(label).Disabled(disabled)
	if grabbing {
		btn.Cursor(ui.CursorGrabbing)
	} else if !disabled {
		btn.Cursor(ui.CursorPointer)
	}
	bg := glassActiveBg
	if disabled {
		btn.Opacity(0.35)
	} else if btn.Hovered() {
		btn.Opacity(0.90)
	}
	p.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Icon(c, ic).Size(17, 17).TextColor(glassActiveFg)
	})
	btn.OnClick(onClick)
}

func toolIcon(k ToolKind) *ui.SVG {
	switch k {
	case ToolPen:
		return icons.Pencil
	case ToolArrow:
		return icons.ArrowUpRight
	case ToolLine:
		return icons.Minus
	case ToolRect:
		return icons.Square
	case ToolEllipse:
		return icons.Circle
	case ToolStep:
		return icons.ListOrdered
	case ToolText:
		return icons.Type
	case ToolMosaic:
		return icons.Grid2x2
	default:
		return icons.Pencil
	}
}

func (l ToolbarLabels) toolLabel(k ToolKind) string {
	switch k {
	case ToolPen:
		return nonEmpty(l.Pen, "Pen")
	case ToolArrow:
		return nonEmpty(l.Arrow, "Arrow")
	case ToolLine:
		return nonEmpty(l.Line, "Line")
	case ToolRect:
		return nonEmpty(l.Rect, "Rect")
	case ToolEllipse:
		return nonEmpty(l.Ellipse, "Ellipse")
	case ToolStep:
		return nonEmpty(l.Step, "Step")
	case ToolText:
		return nonEmpty(l.Text, "Text")
	case ToolMosaic:
		return nonEmpty(l.Mosaic, "Mosaic")
	default:
		return string(k)
	}
}

func nonEmpty(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

// ColorEquals 比较两个 NRGBA 颜色是否完全一致（辅助测试与状态对比）。
func ColorEquals(a, b color.NRGBA) bool { return a == b }
