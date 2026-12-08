// Package diffstream 提供零业务依赖的通用 Diff 流分子组件（固定工具栏 + 吸顶文件手风琴行），
// 供 Git 面板与文件交付审核面板共同复用。
package diffstream

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	// SplitMinWidth 容器宽小于 540px 时隐藏并禁用分栏切换，强制统一视图。
	SplitMinWidth float32 = 540
	// WideRowMinWidth 行宽小于 380px 且悬停展示操作钮时临时隐藏统计，避免挤压文件名。
	WideRowMinWidth float32 = 380
)

// ToolbarSpec 描述 34px 固定 Diff 工具栏的参数与回调。
type ToolbarSpec struct {
	Key            string
	FileCountText  string
	TotalAdded     int
	TotalRemoved   int
	AnyExpanded    bool
	CanSplit       bool
	Split          bool
	Wrap           bool
	Reduced        bool
	ExpandAllTip   string
	CollapseAllTip string
	UnifiedLabel   string
	SplitLabel     string
	WrapTip        string
	OnToggleAll    func()
	OnSplitChange  func(split bool)
	OnWrapToggle   func()
	TailSlot       func()
}

// FileItemSpec 描述单个 32px 吸顶文件手风琴行的展示数据与插槽。
type FileItemSpec struct {
	Key          string
	Path         string
	Icon         *ui.SVG
	IconColor    s.Color
	Added        int
	Removed      int
	StatusBadge  string
	StatusColor  s.Color
	Deleted      bool
	Open         bool
	Indent       float32
	ShowDir      bool
	CopyTip      string
	CopiedTip    string
	OnToggle     func()
	OnCopy       func(path string)
	OnRightClick func(x, y float32)
	ExtraActions func()
	Body         func()
}

// FormatStatCount 格式化增删行数：小于 10000 显示原数字，否则紧凑显示为 12.3k / 1.2m。
func FormatStatCount(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fm", float64(n)/1_000_000)
	case n >= 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// StatRow 渲染等宽数字对齐的 +Added / −Removed 统计。
func StatRow(p theme.Palette, added, removed int, alignEnd bool) {
	if added <= 0 && removed <= 0 {
		if alignEnd {
			ui.Box().Style(s.MinWidth(44), s.NoShrink(true))
		}
		return
	}
	attrs := []s.Attr{s.NoShrink(true), s.Align(s.Center), s.Gap(5)}
	if alignEnd {
		attrs = append(attrs, s.MinWidth(44), s.Justify(s.End), s.Gap(6))
	}
	ui.Row().Style(attrs...).Children(func() {
		if added > 0 {
			ui.Text("+"+FormatStatCount(added)).Style(s.Font("monospace"), s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.Ok), s.SingleLine(true))
		}
		if removed > 0 {
			ui.Text("−"+FormatStatCount(removed)).Style(s.Font("monospace"), s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.Danger), s.SingleLine(true))
		}
	})
}

// Toolbar 渲染 34px 固定工具栏：文件数、总增删统计、全展/全折、统一/分栏切换（<540px 自动隐藏）、自动换行与尾部扩展槽。
func Toolbar(p theme.Palette, spec ToolbarSpec) {
	ui.Row().Key(spec.Key).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Height(34),
		s.Padding(0, 10, 0, 12), s.Gap(8), s.Align(s.Center),
		s.Background(p.Shell), s.BorderColor(p.LineSoft), s.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Text(spec.FileCountText).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
		StatRow(p, spec.TotalAdded, spec.TotalRemoved, false)

		ui.Spacer().Style(s.MinWidth(4))

		ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(4)).Children(func() {
			toggleTip := spec.ExpandAllTip
			toggleIcon := icons.ChevronsUpDown
			if spec.AnyExpanded {
				toggleTip = spec.CollapseAllTip
				toggleIcon = icons.ChevronsDownUp
			}
			action.IconButton(p, action.IconSpec{
				Key:        spec.Key + "-toggle-all",
				Icon:       toggleIcon,
				Label:      toggleTip,
				Tooltip:    toggleTip,
				Size:       22,
				IconSize:   13,
				Radius:     p.RBtn,
				ShrinkZero: true,
				OnClick:    spec.OnToggleAll,
			})

			if spec.CanSplit {
				initSel := 0
				if spec.Split {
					initSel = 1
				}
				selSig := ui.NewSignal(initSel)
				opts := []form.SegmentedOption{
					{Label: spec.UnifiedLabel, Tooltip: spec.UnifiedLabel, Icon: icons.Rows3, IconSize: 12.5, IconOnly: true},
					{Label: spec.SplitLabel, Tooltip: spec.SplitLabel, Icon: icons.Columns, IconSize: 12.5, IconOnly: true},
				}
				form.SegmentedOptions(p, spec.Key+"-layout", selSig, opts, true, spec.Reduced, func(idx int) {
					if spec.OnSplitChange != nil {
						spec.OnSplitChange(idx == 1)
					}
				})
			}

			action.IconButton(p, action.IconSpec{
				Key:        spec.Key + "-wrap",
				Icon:       icons.WrapText,
				Label:      spec.WrapTip,
				Tooltip:    spec.WrapTip,
				Size:       22,
				IconSize:   13,
				Radius:     p.RBtn,
				Active:     spec.Wrap,
				ShrinkZero: true,
				OnClick:    spec.OnWrapToggle,
			})

			if spec.TailSlot != nil {
				spec.TailSlot()
			}
		})
	})
}

// FileItem 渲染 32px 吸顶手风琴文件行：展开时贴顶、不透明底、左缘 2px 状态边、悬停复制与扩展动作、右键菜单及正文槽。
func FileItem(p theme.Palette, spec FileItemSpec) {
	dir, name := splitDisplayPath(spec.Path)
	indent := spec.Indent
	if indent <= 0 {
		indent = 12
	}
	borderCol := p.LineSoft
	if spec.Open {
		borderCol = p.Line
	}
	section := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.BorderColor(borderCol), s.BorderWidth(0, 0, 1, 0))
	section.Children(func() {
		baseBg := p.Shell
		if spec.Open {
			baseBg = p.CodeBg
		}
		pinAttrs := []s.Attr{s.Width(s.Fill), s.NoShrink(true), s.Background(baseBg)}
		if spec.Open {
			pinAttrs = append(pinAttrs, s.Position(s.Sticky), s.Top(0), s.ZIndex(10), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft))
		}
		pin := ui.Box().Key(spec.Key + "-pin").Style(pinAttrs...)
		pin.Children(func() {
			hovered := ui.NewSignal(false)
			copied := ui.NewSignal(false)

			head := ui.Row().Key(spec.Key+"-hd").Style(
				s.Width(s.Fill), s.Height(32), s.NoShrink(true),
				s.Padding(0, 12, 0, indent), s.Gap(6), s.Align(s.Center),
				s.Background(baseBg),
				s.Hover(s.Background(baseBg.MixOklab(p.Ink, 0.055))),
				theme.HoverAttr(p.Animating),
			)
			head.OnHover(hovered.Set)

			if spec.Open {
				head.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, p.Accent, 0)
				})
			} else {
				ui.Effect(func() {
					_ = hovered.Get()
					head.Repaint()
				})
				head.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					if hovered.Peek() {
						painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, p.Ink.Alpha(0.26), 0)
					}
				})
			}

			onRightPress := func(ev ui.PointerEvent) {
				if spec.OnRightClick != nil && ev.Kind == ui.PointerPress && ev.Button == 1 {
					spec.OnRightClick(ev.Window.X, ev.Window.Y)
				}
			}
			if spec.OnRightClick != nil {
				head.OnPointer(onRightPress)
			}

			headSize := head.Size()
			showActions := func() bool { return hovered.Get() || copied.Get() }
			showMeta := func() bool {
				w := headSize.Get().Width
				return w == 0 || w >= WideRowMinWidth || !showActions()
			}

			head.Children(func() {
				chev := icons.Chevron
				if spec.Open {
					chev = icons.ChevronDown
				}
				toggle := ui.ButtonBase().Key(spec.Key+"-tg").Style(
					s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Cursor(s.CursorPointer),
				).Expanded(spec.Open).Label(spec.Path).Tooltip(spec.Path)
				if spec.OnRightClick != nil {
					toggle.OnPointer(onRightPress)
				}
				toggle.Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						chevAttrs := []s.Attr{s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(p.InkFaint)}
						if spec.Open {
							chevAttrs = append(chevAttrs, s.TextColor(p.InkMuted))
						} else {
							chevAttrs = append(chevAttrs, s.When(hovered, s.TextColor(p.InkMuted)))
						}
						ui.Icon(chev).Style(chevAttrs...)
						if spec.Icon != nil {
							icCol := spec.IconColor
							if !icCol.IsSet() || icCol.A == 0 {
								icCol = p.InkMuted
							}
							ui.Icon(spec.Icon).Style(s.Width(13), s.Height(13), s.TextColor(icCol), s.NoShrink(true))
						}
						nameAttrs := []s.Attr{s.FontSize(13), s.FontWeight(500), s.TextColor(p.Ink), s.SingleLine(true), s.NoShrink(true)}
						if spec.Deleted {
							nameAttrs = append(nameAttrs, s.TextColor(p.InkMuted), s.Strikethrough(true))
						}
						ui.Text(name).Style(nameAttrs...)
						if spec.ShowDir && dir != "" {
							ui.Text(dir).Style(s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						} else {
							ui.Spacer()
						}
					})
				})
				if spec.OnToggle != nil {
					toggle.OnClick(spec.OnToggle)
				}

				ui.Show(showActions, func() {
					ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
						if spec.OnCopy != nil {
							action.CopyButton(p, action.CopySpec{
								Key:      spec.Key + "-cp",
								Label:    spec.CopyTip,
								Tooltip:  spec.CopyTip,
								Text:     spec.Path,
								Copied:   copied,
								Size:     22,
								IconSize: 12,
								Radius:   p.RBtn,
								OnWrite:  spec.OnCopy,
							})
						}
						if spec.ExtraActions != nil {
							spec.ExtraActions()
						}
					})
				})

				ui.Show(showMeta, func() {
					ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(func() {
						StatRow(p, spec.Added, spec.Removed, true)
						if spec.StatusBadge != "" {
							col := spec.StatusColor
							if !col.IsSet() || col.A == 0 {
								col = p.InkMuted
							}
							ui.Box().Style(s.MinWidth(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
								ui.Text(spec.StatusBadge).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(600), s.TextColor(col), s.SingleLine(true))
							})
						}
					})
				})
			})
		})

		if spec.Open && spec.Body != nil {
			spec.Body()
		}
	})
}

func splitDisplayPath(raw string) (dir, name string) {
	slash := filepath.ToSlash(strings.TrimSuffix(raw, "/"))
	idx := strings.LastIndexByte(slash, '/')
	if idx < 0 {
		return "", slash
	}
	return slash[:idx+1], slash[idx+1:]
}
