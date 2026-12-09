// toolbar.go 实现对齐旧版 @plume/ui AnnotateToolbar 的固定深色毛玻璃浮动工具条：
// 36px 纯图标 8 工具按钮、撤销/重做/条件显示删除选中/清空、可选置顶与下载、退出与唯一实心白确认钮，
// 全控件 KeepFocus 防止打字时失焦，并支持空白处拖动工具条。
package annotate

import (
	"image/color"

	s "github.com/egoist/mygo/style"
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
	Labels              ToolbarLabels
	BubbleSide          BubbleSide
	BubbleSideFunc      func() BubbleSide // 可选动态气泡方向（优先于 BubbleSide）
	HideBubble          bool
	ViewportW           float32        // 视口宽度，用于属性气泡左右防溢出钳制（0 表示不钳制）
	ViewportWFunc       func() float32 // 可选动态视口宽度（优先于 ViewportW）
	BarLeft             float32        // 主条在视口中的 X 坐标（配合 ViewportW 钳制气泡）
	BarLeftFunc         func() float32 // 可选动态主条 X 坐标（优先于 BarLeft）
	OnPin               func()
	OnDownload          func()
	OnCancel            func()
	OnConfirm           func()
	ConfirmDisabled     bool
	ConfirmDisabledFunc func() bool // 可选动态确认禁用态（优先于 ConfirmDisabled）
	ConfirmDownload     bool        // 为 true 时确认按钮显示下载图标而非对勾（看图器另存场景）
	OnBarDrag           func(dx, dy float32, held, canceled bool)
	Grabbing            bool
	GrabbingFunc        func() bool // 可选动态拖拽手势态（优先于 Grabbing）
	OnSelectMutated     func()      // 撤销/重做/删除/清空/切工具后回调，供外部同步文本编辑态
}

func resolveOr[T any](fn func() T, fallback T) T {
	if fn != nil {
		return fn()
	}
	return fallback
}

func (cfg ToolbarConfig) bubbleSide() BubbleSide {
	return resolveOr(cfg.BubbleSideFunc, cfg.BubbleSide)
}
func (cfg ToolbarConfig) viewportW() float32 { return resolveOr(cfg.ViewportWFunc, cfg.ViewportW) }
func (cfg ToolbarConfig) barLeft() float32   { return resolveOr(cfg.BarLeftFunc, cfg.BarLeft) }
func (cfg ToolbarConfig) grabbing() bool     { return resolveOr(cfg.GrabbingFunc, cfg.Grabbing) }
func (cfg ToolbarConfig) confirmDisabled() bool {
	return resolveOr(cfg.ConfirmDisabledFunc, cfg.ConfirmDisabled)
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
	barGlassBg      = s.RGBA(28, 28, 30, 0.92)
	bubbleGlassBg   = s.RGBA(28, 28, 30, 0.95)
	glassBorder     = s.RGBA(255, 255, 255, 0.12)
	glassShadow     = s.RGBA(0, 0, 0, 0.45)
	glassDivider    = s.RGBA(255, 255, 255, 0.15)
	glassIconIdle   = s.RGBA(255, 255, 255, 0.65)
	glassIconHover  = s.RGB(255, 255, 255)
	glassHoverBg    = s.RGBA(255, 255, 255, 0.12)
	glassActiveBg   = s.RGB(255, 255, 255)
	glassActiveFg   = s.RGB(28, 28, 30)
	bubbleDotIdle   = s.RGBA(255, 255, 255, 0.55)
	bubbleBtnHover  = s.RGBA(255, 255, 255, 0.10)
	bubbleBtnActive = s.RGBA(255, 255, 255, 0.20)
)

// EstimateToolbarWidth 按当前显示按钮数精确估算主工具条宽度（供定位算法首次挂载前计算）。
func EstimateToolbarWidth(hasSelected, hasPin, hasDownload, hasCancel, hasConfirm bool) float32 {
	btnCount := 8 + 3
	dividers := 1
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
func BuildToolbar(key string, doc *Document, labels ToolbarLabels) {
	BuildFloatingToolbar(key, doc, ToolbarConfig{
		Labels:     labels,
		BubbleSide: BubbleAbove,
	})
}

// BuildFloatingToolbar 渲染完整的旧版对齐浮动标注工具条及其指向性属性气泡。
func BuildFloatingToolbar(key string, doc *Document, cfg ToolbarConfig) {
	if doc == nil {
		return
	}
	pal := theme.Reader()
	doc.ensureRev()
	wrap := ui.Box().Key(key + "-wrap").KeepFocus()
	wrap.Children(func() {
		if !cfg.HideBubble {
			buildPropertiesBubble(key+"-bubble", doc, pal, cfg)
		}
		bar := ui.Row().Key(key).Style(
			s.Padding(toolbarPadY, toolbarPadX), s.Gap(toolbarGap), s.Radius(16),
			s.Background(barGlassBg), s.BorderWidth(1), s.BorderColor(glassBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 32, Spread: 0, Color: glassShadow}),
			s.Align(s.Center),
			s.Cursor(func() s.CursorShape {
				if cfg.grabbing() {
					return s.CursorGrabbing
				}
				if cfg.OnBarDrag != nil {
					return s.CursorGrab
				}
				return 0
			}),
		).KeepFocus()
		if cfg.OnBarDrag != nil {
			bindToolbarDrag(bar, cfg.OnBarDrag)
		}
		bar.Children(func() {
			docFlag := func(fn func() bool) func() bool {
				return func() bool {
					_ = doc.Rev()
					return fn()
				}
			}
			for _, tool := range AllTools {
				t := tool
				lbl := cfg.Labels.toolLabel(t)
				buildGlassIconBtn(pal, key+"-tool-"+string(t), toolIcon(t), 18, lbl,
					docFlag(func() bool { return doc.ActiveTool == t }),
					nil, cfg.grabbing,
					func() {
						doc.SetActiveTool(t)
						if cfg.OnSelectMutated != nil {
							cfg.OnSelectMutated()
						}
					},
				)
			}

			buildBarDivider()

			buildGlassIconBtn(pal, key+"-undo", icons.Undo2, 18, nonEmpty(cfg.Labels.Undo, "Undo"),
				nil, docFlag(func() bool { return !doc.CanUndo() }), cfg.grabbing,
				func() {
					if doc.Undo() && cfg.OnSelectMutated != nil {
						cfg.OnSelectMutated()
					}
				},
			)
			buildGlassIconBtn(pal, key+"-redo", icons.Redo2, 18, nonEmpty(cfg.Labels.Redo, "Redo"),
				nil, docFlag(func() bool { return !doc.CanRedo() }), cfg.grabbing,
				func() {
					if doc.Redo() && cfg.OnSelectMutated != nil {
						cfg.OnSelectMutated()
					}
				},
			)
			ui.Show(docFlag(func() bool { return doc.SelectedID != 0 }), func() {
				buildGlassIconBtn(pal, key+"-del", icons.Delete, 18, nonEmpty(cfg.Labels.DeleteSelected, "Delete"),
					nil, nil, cfg.grabbing,
					func() {
						if doc.DeleteSelected() && cfg.OnSelectMutated != nil {
							cfg.OnSelectMutated()
						}
					},
				)
			})
			buildGlassIconBtn(pal, key+"-clear", icons.Trash2, 18, nonEmpty(cfg.Labels.Clear, "Clear"),
				nil, docFlag(func() bool { return !doc.Dirty() }), cfg.grabbing,
				func() {
					doc.Clear()
					if cfg.OnSelectMutated != nil {
						cfg.OnSelectMutated()
					}
				},
			)

			if cfg.OnPin != nil || cfg.OnDownload != nil {
				buildBarDivider()
				if cfg.OnPin != nil {
					buildGlassIconBtn(pal, key+"-pin", icons.Pin, 18, nonEmpty(cfg.Labels.Pin, "Pin"), nil, nil, cfg.grabbing, cfg.OnPin)
				}
				if cfg.OnDownload != nil {
					buildGlassIconBtn(pal, key+"-dl", icons.Download, 18, nonEmpty(cfg.Labels.Download, "Download"), nil, nil, cfg.grabbing, cfg.OnDownload)
				}
			}

			if cfg.OnCancel != nil || cfg.OnConfirm != nil {
				buildBarDivider()
				if cfg.OnCancel != nil {
					buildCancelBtn(pal, key+"-cancel", nonEmpty(cfg.Labels.Cancel, "Cancel"), cfg.grabbing, cfg.OnCancel)
				}
				if cfg.OnConfirm != nil {
					ic := icons.CheckBold
					if cfg.ConfirmDownload {
						ic = icons.Download
					}
					buildConfirmBtn(pal, key+"-confirm", ic, nonEmpty(cfg.Labels.Confirm, "Done"), cfg.confirmDisabled, cfg.grabbing, cfg.OnConfirm)
				}
			}
		})
	})
}

func bindToolbarDrag(bar ui.Element, onDrag func(dx, dy float32, held, canceled bool)) {
	dragging := false
	var lastWin ui.Point
	bar.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			dragging = true
			lastWin = ev.Window
			onDrag(0, 0, true, false)
		case ui.PointerMove:
			if !dragging {
				return
			}
			dx, dy := ev.Window.X-lastWin.X, ev.Window.Y-lastWin.Y
			lastWin = ev.Window
			onDrag(dx, dy, true, false)
		case ui.PointerRelease:
			if !dragging {
				return
			}
			dragging = false
			onDrag(0, 0, false, false)
		case ui.PointerCancel:
			if !dragging {
				return
			}
			dragging = false
			onDrag(0, 0, false, true)
		}
	})
}

// ColorEquals 比较两个 NRGBA 颜色是否完全一致（辅助测试与状态对比）。
func ColorEquals(a, b color.NRGBA) bool { return a == b }
