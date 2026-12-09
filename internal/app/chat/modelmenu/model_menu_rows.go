// model_menu_rows.go 渲染模型菜单虚拟列表可见行、分组折叠头及可收藏单条模型行（MyGo 1.0 Retained Mode）。
package modelmenu

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type visibleMenuRow struct {
	key          string
	isHead       bool
	foldable     bool
	sectionKey   string
	sectionTitle string
	sectionCount int
	modelIndex   int
	modelID      string
	modelName    string
	displayLabel string
	window       string
	brand        kit.ModelBrand
	flatIdx      int
	topGap       float32
	shortcut     int
}

type visibleMenuWindow struct {
	topSpacer    float32
	bottomSpacer float32
	rows         []visibleMenuRow
}

func sameVisibleMenuWindow(a, b visibleMenuWindow) bool {
	if a.topSpacer != b.topSpacer || a.bottomSpacer != b.bottomSpacer || len(a.rows) != len(b.rows) {
		return false
	}
	for i := range a.rows {
		if a.rows[i] != b.rows[i] {
			return false
		}
	}
	return true
}

type menuSnapshot struct {
	sections    []modelMenuSection
	layout      modelMenuLayout
	selectedIdx int
	clashes     map[string]bool
	query       string
}

type menuRenderCtx struct {
	a           *view
	p           theme.Palette
	m           locales.Messages
	targetPane  *state.ChatPane
	rowRadius   float32
	searchable  bool
	reduced     bool
	querySig    *ui.Signal[string]
	keyedSig    *ui.Signal[bool]
	collapseRev *ui.Signal[int]
	snapMemo    *ui.Memo[menuSnapshot]
	activeSel   *ui.Selector[int]
	pointerGate *kit.PointerHoverGate
	onRowHover  func(flatIdx int)
	chooseModel func(modelIndex int)
}

func buildVisibleMenuWindow(a *view, snap menuSnapshot, searchable bool, scrollY, viewH float32) visibleMenuWindow {
	items := snap.layout.items
	if len(items) == 0 {
		return visibleMenuWindow{}
	}
	clampedY := min(max(float32(0), snap.layout.totalH-viewH), max(float32(0), scrollY))
	startIdx, endIdx := visibleModelMenuRange(items, clampedY, viewH, modelMenuOverscan)
	if startIdx >= endIdx {
		return visibleMenuWindow{topSpacer: snap.layout.totalH}
	}
	rows := make([]visibleMenuRow, 0, endIdx-startIdx)
	for i := startIdx; i < endIdx; i++ {
		item := items[i]
		sec := snap.sections[item.sectionIdx]
		if item.isHead {
			rows = append(rows, visibleMenuRow{
				key:          "model-section-" + sec.key,
				isHead:       true,
				foldable:     sec.foldable,
				sectionKey:   sec.key,
				sectionTitle: sec.title,
				sectionCount: len(sec.models),
			})
			continue
		}
		topGap := item.topGap
		if i == startIdx {
			topGap = 0
		}
		shortcut := 0
		if !searchable && snap.query == "" && item.flatIdx < modelMenuShortcuts {
			shortcut = item.flatIdx + 1
		}
		model := a.Models[item.modelIndex]
		displayLabel := model.Name
		if snap.clashes[modelLowerName(model)] {
			displayLabel = model.Name + " · " + model.Provider
		}
		rows = append(rows, visibleMenuRow{
			key:          fmt.Sprintf("model-row-%s-%d", sec.key, item.modelIndex),
			sectionKey:   sec.key,
			modelIndex:   item.modelIndex,
			modelID:      model.Id,
			modelName:    model.Name,
			displayLabel: displayLabel,
			window:       model.Window,
			brand:        modelBrandOf(model),
			flatIdx:      item.flatIdx,
			topGap:       topGap,
			shortcut:     shortcut,
		})
	}
	last := items[endIdx-1]
	return visibleMenuWindow{
		topSpacer:    items[startIdx].top,
		bottomSpacer: max(float32(0), snap.layout.totalH-(last.top+last.height)),
		rows:         rows,
	}
}

// buildModelSectionHead 渲染收藏列表小标题或可折叠供应商分组头。
func buildModelSectionHead(rc *menuRenderCtx, row visibleMenuRow) {
	p := rc.p
	count := fmt.Sprintf("%d", row.sectionCount)
	if !row.foldable {
		ui.Row().Key(row.key).Style(
			s.Width(s.Fill), s.Height(modelMenuFavHeadHeight),
			s.Padding(2, 8, 0, 8), s.Gap(6), s.Align(s.Center),
		).Children(func() {
			ui.Icon(icons.StarFilled).Style(s.Width(10), s.Height(10), s.TextColor(p.InkFaint), s.NoShrink(true))
			ui.Text(row.sectionTitle).Style(s.FontSize(12), s.TextColor(p.InkFaint))
			ui.Text(count).Style(s.FontSize(12), s.TextColor(p.InkFaint.Alpha(0.7)), s.FontFeatures("tnum"))
		})
		return
	}

	openFn := func() bool {
		_ = rc.collapseRev.Get()
		return rc.querySig.Get() != "" || !rc.a.Overlays.ModelMenuCollapsed[row.sectionKey]
	}
	head := ui.ButtonBase().Key(row.key).Group().Style(
		s.Width(s.Fill), s.Height(modelMenuSectionHeadHeight), s.Padding(0, 8), s.Gap(6),
		s.Radius(rc.rowRadius), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)),
		theme.HoverAttr(p.Animating),
	).Expanded(openFn)

	head.Children(func() {
		anim.RotatingChevron(openFn, 11, p.InkFaint, 0, rc.reduced).Style(
			s.GroupHover(s.TextColor(p.InkMuted)),
			theme.HoverAttr(p.Animating),
		)
		ui.Text(row.sectionTitle).Style(
			s.FontSize(12), s.TextColor(p.InkFaint), s.GroupHover(s.TextColor(p.InkMuted)),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			theme.HoverAttr(p.Animating),
		)
		ui.Text(count).Style(
			s.FontSize(12), s.TextColor(p.InkFaint), s.GroupHover(s.TextColor(p.InkMuted)),
			s.FontFeatures("tnum"), s.NoShrink(true),
			theme.HoverAttr(p.Animating),
		)
	})
	head.OnClick(func() {
		folded := rc.querySig.Peek() == "" && rc.a.Overlays.ModelMenuCollapsed[row.sectionKey]
		if rc.a.Overlays.ModelMenuCollapsed == nil {
			rc.a.Overlays.ModelMenuCollapsed = map[string]bool{}
		}
		rc.a.Overlays.ModelMenuCollapsed[row.sectionKey] = !folded
		rc.collapseRev.Set(rc.collapseRev.Peek() + 1)
	})
}

func modelRowBackground(p theme.Palette, selected, isActive, hovered, useActive bool) s.Color {
	if useActive {
		switch {
		case selected && isActive:
			return p.Accent.Alpha(0.20)
		case selected:
			return p.Accent.Alpha(0.12)
		case isActive:
			return p.CardHover
		}
		return s.Transparent
	}
	switch {
	case selected && hovered:
		return p.Accent.Alpha(0.20)
	case selected:
		return p.Accent.Alpha(0.12)
	case hovered:
		return p.CardHover
	}
	return s.Transparent
}

// buildModelMenuRow 渲染 28px 单条模型行（厂商标、滚读名、数字快捷键、悬停窗口↔收藏星交换）。
func buildModelMenuRow(rc *menuRenderCtx, row visibleMenuRow) {
	p := rc.p
	hovered := ui.NewSignal(false)
	isSelected := func() bool { return rc.snapMemo.Get().selectedIdx == row.modelIndex }
	attrs := []s.Attr{
		s.Width(s.Fill), s.Height(modelMenuRowHeight), s.Radius(rc.rowRadius),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			useAct := rc.searchable || rc.keyedSig.Get()
			return modelRowBackground(p, isSelected(), useAct && rc.activeSel.Is(row.flatIdx), hovered.Get(), useAct)
		}),
		theme.HoverAttr(p.Animating),
	}
	if row.topGap > 0 {
		attrs = append(attrs, s.Margin(row.topGap, 0, 0, 0))
	}

	rowEl := ui.Row().Key(row.key).Style(attrs...).Role(ui.RoleMenuItem).Label(row.displayLabel)
	rowEl.OnHover(func(in bool) {
		hovered.Set(in)
		if in && rc.pointerGate.CanHoverSelect() {
			rc.onRowHover(row.flatIdx)
		}
	})
	rowEl.OnPointerMove(func(lx, ly float32) {
		if rc.pointerGate.OnPointerMove(rowEl, lx, ly) {
			rc.onRowHover(row.flatIdx)
		}
	})
	rowEl.OnClick(func() {
		rc.chooseModel(row.modelIndex)
	})

	swapProg := anim.AnimateToOrJump(func() float32 {
		if hovered.Get() {
			return 1
		}
		return 0
	}, anim.HoverFadeAnimation(), func() bool { return rc.reduced })

	starredMemo := ui.NewMemo(func() bool {
		_ = rc.a.Signals.Watch(kit.DomainOverlays)
		return rc.a.IsModelStarred(row.modelID)
	})
	starTipMemo := ui.NewMemo(func() string {
		if starredMemo.Get() {
			return rc.m.ModelMenuUnfavoriteTooltip()
		}
		return rc.m.ModelMenuFavoriteTooltip()
	})

	rowEl.Children(func() {
		ui.Row().Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
			s.Padding(0, 4, 0, 8), s.Gap(8), s.Align(s.Center),
		).Children(func() {
			ui.Box().Style(s.Width(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				kit.BuildModelBrandIcon(row.brand, 14, p)
			})
			anim.PlumeScrollText(row.key+"-name", row.displayLabel, 14, 400, p.Ink, hovered, rc.reduced)
		})

		if !rc.searchable && rc.querySig.Peek() == "" {
			digit := ""
			if row.shortcut > 0 {
				digit = fmt.Sprintf("%d", row.shortcut)
			}
			ui.Box().Style(s.Width(13), s.Height(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				if digit != "" {
					ui.Text(digit).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.InkFaint))
				}
			})
		}

		// 一格两用：窗口宽度占位，收藏星叠放，悬停时原地错位淡换。
		ui.Box().Style(s.Height(s.Fill), s.NoShrink(true), s.Padding(0, 12, 0, 10), s.Justify(s.Center)).Children(func() {
			ui.Text(row.window).Style(
				s.Font("monospace"), s.FontSize(12), s.TextColor(p.InkFaint),
				ui.LivePose(func() s.Transform { return s.Transform{Y: -4 * swapProg.Get()} }),
				ui.LiveOpacity(func() float32 { return 1 - swapProg.Get() }),
			).IgnoreInput(true)

			starHovered := ui.NewSignal(false)
			star := ui.ButtonBase().Key(row.key+"-star").Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Radius(p.RSM), s.Padding(0, 12, 0, 0),
				s.Align(s.Center), s.Justify(s.End), s.Cursor(s.CursorPointer),
				ui.LivePose(func() s.Transform { return s.Transform{Y: 4 * (1 - swapProg.Get())} }),
				ui.LiveOpacity(swapProg),
			).Label(func() string { return starTipMemo.Get() + " " + row.modelName }).
				Tooltip(starTipMemo).IgnoreInput(func() bool { return !hovered.Get() })
			star.OnHover(starHovered.Set)
			star.Children(func() {
				ui.Icon(func() *ui.SVG {
					if starredMemo.Get() {
						return icons.StarFilled
					}
					return icons.Star
				}).Style(
					s.Width(12.5), s.Height(12.5),
					s.TextColor(func() s.Color {
						if starredMemo.Get() {
							return p.Accent
						}
						if starHovered.Get() {
							return p.Ink
						}
						return p.InkFaint
					}),
				)
			})
			star.OnClick(func() {
				rc.a.toggleModelStar(row.modelID)
			})
		})
	})
}
