// Package diffstream 提供零业务依赖的通用 Diff 流分子组件（固定工具栏 + 吸顶文件手风琴行），
// 供 Git 面板与文件交付审核面板共同复用。
package diffstream

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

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
	IconColor    ui.Color
	Added        int
	Removed      int
	StatusBadge  string
	StatusColor  ui.Color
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
func StatRow(c *ui.Context, p theme.Palette, added, removed int, alignEnd bool) {
	if added <= 0 && removed <= 0 {
		if alignEnd {
			ui.Box(c).MinWidth(44).Shrink(0)
		}
		return
	}
	row := ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(5)
	if alignEnd {
		row.MinWidth(44).Justify(ui.End).Gap(6)
	}
	row.Children(func() {
		if added > 0 {
			ui.Text(c, "+"+FormatStatCount(added)).Font("monospace").FontSize(12).
				FontFeatures("tnum").TextColor(p.Ok).SingleLine()
		}
		if removed > 0 {
			ui.Text(c, "−"+FormatStatCount(removed)).Font("monospace").FontSize(12).
				FontFeatures("tnum").TextColor(p.Danger).SingleLine()
		}
	})
}

// Toolbar 渲染 34px 固定工具栏：文件数、总增删统计、全展/全折、统一/分栏切换（<540px 自动隐藏）、自动换行与尾部扩展槽。
func Toolbar(c *ui.Context, p theme.Palette, spec ToolbarSpec) {
	ui.Row(c.Key(spec.Key)).Shrink(0).FillWidth().Height(34).
		Padding(0, 10, 0, 12).Gap(8).AlignItems(ui.Center).Background(p.Shell).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Text(c, spec.FileCountText).FontSize(12).FontFeatures("tnum").
			TextColor(p.InkMuted).SingleLine().Shrink(0)
		StatRow(c, p, spec.TotalAdded, spec.TotalRemoved, false)

		ui.Spacer(c).MinWidth(4)

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
			toggleTip := spec.ExpandAllTip
			toggleIcon := icons.ChevronsUpDown
			if spec.AnyExpanded {
				toggleTip = spec.CollapseAllTip
				toggleIcon = icons.ChevronsDownUp
			}
			action.IconButton(c, p, action.IconSpec{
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
				sel := 0
				if spec.Split {
					sel = 1
				}
				opts := []form.SegmentedOption{
					{Label: spec.UnifiedLabel, Tooltip: spec.UnifiedLabel, Icon: icons.Rows3, IconSize: 12.5, IconOnly: true},
					{Label: spec.SplitLabel, Tooltip: spec.SplitLabel, Icon: icons.Columns, IconSize: 12.5, IconOnly: true},
				}
				if form.SegmentedOptions(c, p, spec.Key+"-layout", &sel, opts, true, spec.Reduced) {
					if spec.OnSplitChange != nil {
						spec.OnSplitChange(sel == 1)
					}
				}
			}

			action.IconButton(c, p, action.IconSpec{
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
func FileItem(c *ui.Context, p theme.Palette, spec FileItemSpec) {
	dir, name := splitDisplayPath(spec.Path)
	indent := spec.Indent
	if indent <= 0 {
		indent = 12
	}
	borderCol := p.LineSoft
	if spec.Open {
		borderCol = p.Line
	}
	section := ui.Column(c.Key(spec.Key)).FillWidth().BorderWidth(0, 0, 1, 0).BorderColor(borderCol)
	section.Children(func() {
		baseBg := p.Shell
		if spec.Open {
			baseBg = p.CodeBg
		}
		pin := ui.Box(c.Key(spec.Key + "-pin")).FillWidth().Shrink(0).Background(baseBg)
		if spec.Open {
			pin.Sticky().Top(0).ZIndex(10).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft)
		}
		pin.Children(func() {
			head := ui.Row(c.Key(spec.Key+"-hd")).FillWidth().Height(32).Shrink(0).
				Padding(0, 12, 0, indent).Gap(6).AlignItems(ui.Center)
			copiedUntil := ui.Local(head, "copy-until", func() time.Time { return time.Time{} })
			now := c.Now()
			copied := now.Before(*copiedUntil)
			if copied {
				c.After((*copiedUntil).Sub(now))
			}
			hovered := head.Hovered()
			bg := baseBg
			if hovered {
				bg = baseBg.MixOklab(p.Ink, 0.055)
			}
			p.Hover(head.Background(bg))

			var leftBar ui.Color
			if spec.Open {
				leftBar = p.Accent
			} else if hovered {
				leftBar = p.Ink.Alpha(0.26)
			}
			if leftBar.A > 0 {
				head.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, leftBar, 0)
				})
			}
			if spec.OnRightClick != nil && head.RightClicked() {
				if px, py, ok := head.PointerPosition(); ok {
					spec.OnRightClick(px, py)
				} else {
					b := head.Bounds()
					spec.OnRightClick(b.X+16, b.Y+b.H)
				}
			}

			wide := head.Bounds().W == 0 || head.Bounds().W >= WideRowMinWidth
			showActions := hovered || copied
			showMeta := wide || !showActions

			head.Children(func() {
				chev := icons.Chevron
				if spec.Open {
					chev = icons.ChevronDown
				}
				chevCol := p.InkFaint
				if hovered || spec.Open {
					chevCol = p.InkMuted
				}
				toggle := ui.ButtonBase(c.Key(spec.Key + "-tg")).Grow(1).MinWidth(0).
					FillHeight().AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Expanded(spec.Open).Label(spec.Path).Tooltip(spec.Path)
				if spec.OnRightClick != nil && !head.RightClicked() && toggle.RightClicked() {
					if px, py, ok := toggle.PointerPosition(); ok {
						spec.OnRightClick(px, py)
					} else {
						b := toggle.Bounds()
						spec.OnRightClick(b.X+16, b.Y+b.H)
					}
				}
				toggle.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Icon(c, chev).Size(12, 12).TextColor(chevCol).Shrink(0)
						if spec.Icon != nil {
							icCol := spec.IconColor
							if icCol == (ui.Color{}) {
								icCol = p.InkMuted
							}
							ui.Icon(c, spec.Icon).Size(13, 13).TextColor(icCol).Shrink(0)
						}
						nameCol := p.Ink
						if spec.Deleted {
							nameCol = p.InkMuted
						}
						nameEl := ui.Text(c, name).FontSize(13).FontWeight(500).TextColor(nameCol).SingleLine().Shrink(0)
						if spec.Deleted {
							nameEl.Strikethrough()
						}
						if spec.ShowDir && dir != "" {
							ui.Text(c, dir).FontSize(12).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
						} else {
							ui.Spacer(c)
						}
					})
				})
				toggle.OnClick(spec.OnToggle)

				if showActions {
					ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
						if spec.OnCopy != nil {
							tip, ic := spec.CopyTip, icons.Copy
							if copied {
								tip, ic = spec.CopiedTip, icons.Check
							}
							action.IconButton(c, p, action.IconSpec{
								Key:        spec.Key + "-cp",
								Icon:       ic,
								Label:      tip,
								Tooltip:    tip,
								Size:       22,
								IconSize:   12,
								Radius:     p.RBtn,
								ShrinkZero: true,
								OnClick: func() {
									*copiedUntil = c.Now().Add(1500 * time.Millisecond)
									spec.OnCopy(spec.Path)
								},
							})
						}
						if spec.ExtraActions != nil {
							spec.ExtraActions()
						}
					})
				}

				if showMeta {
					ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
						StatRow(c, p, spec.Added, spec.Removed, true)
						if spec.StatusBadge != "" {
							col := spec.StatusColor
							if col == (ui.Color{}) {
								col = p.InkMuted
							}
							ui.Box(c).MinWidth(16).Center().Shrink(0).Children(func() {
								ui.Text(c, spec.StatusBadge).Font("monospace").FontSize(11).FontWeight(600).
									TextColor(col).SingleLine()
							})
						}
					})
				}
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
