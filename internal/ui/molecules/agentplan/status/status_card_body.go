// status_card_body.go 渲染正上方锚定极简子智能体列表浮层（严格遵循终稿需求 #008）：
// 零统计汇总行、零分段进度条、零 @role/调用次数/耗时/箭头、零左侧竖条、零底栏废话、零横分隔线；
// 仅保留极轻小标题 + 纯净列表行「[对应子智能体小精灵 Logo]  子智能体名字」，点击直达右侧子 Agent 详情并收起。
package status

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/theme"
)

const (
	minimalPopoverRowH     float32 = 34
	minimalPopoverListMaxH float32 = 252
)

func buildMinimalPopoverBody(
	key string,
	pal ui.Reader[theme.Palette],
	snapMemo *ui.Memo[Snapshot],
	scrollSt *ui.ScrollState,
	paused bool,
	labels labelSource,
	onSelect func(id string),
) {
	itemIDsMemo := ui.NewMemoFunc(func() []string {
		items := snapMemo.Get().Items
		ids := make([]string, len(items))
		for i, it := range items {
			ids[i] = it.ID
		}
		return ids
	}, slices.Equal)

	maxHAttr := func() s.Attr {
		mh := snapMemo.Get().ListMaxHeight
		if mh <= 0 || mh > minimalPopoverListMaxH {
			mh = minimalPopoverListMaxH
		}
		return s.MaxHeight(mh)
	}
	scopedPal, hasScoped := theme.Scoped()
	showBottomFade := ui.NewMemo(func() bool {
		maxY := scrollSt.MaxY()
		return maxY > 2 && maxY-scrollSt.Y() > 2
	})

	ui.Column().Key(key).Style(s.Width(s.Fill), s.Padding(6, 5, 5, 5), s.Gap(2)).Children(func() {
		titleStyle := s.Of(
			s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium),
			s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			s.Padding(2, 8, 3, 8), s.SingleLine(true),
		)
		if labels.dynamic != nil {
			ui.Show(func() bool { return labels.read().HeaderTitle != "" }, func() {
				ui.Text(func() string { return labels.read().HeaderTitle }).Key(key + "-title").Style(titleStyle)
			})
		} else if labels.static.HeaderTitle != "" {
			ui.Text(labels.static.HeaderTitle).Key(key + "-title").Style(titleStyle)
		}

		ui.Box().Key(key+"-box").Style(s.Width(s.Fill), s.Dynamic(maxHAttr)).Children(func() {
			wrap := layout.NativeScroll(key+"-scroll", scrollSt, layout.NativeScrollOptions{
				FitContent: true, GuardNested: true, TopInset: 2, BottomInset: 2,
				OnScrollElement: func(sc ui.Element) { sc.Style(s.Dynamic(maxHAttr)) },
			}, func() {
				ui.Column().Key(key+"-items").Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
					ui.For(itemIDsMemo, func(id string) string { return id }, func(itemID string) {
						itemMemo := ui.NewMemoFunc(func() AgentItem {
							for _, it := range snapMemo.Get().Items {
								if it.ID == itemID {
									return it
								}
							}
							return AgentItem{ID: itemID}
						}, agentItemEqual)
						renderRow := func() {
							buildMinimalAgentRow(key+"-row-"+itemID, itemID, pal, itemMemo, paused, onSelect)
						}
						if hasScoped {
							theme.With(scopedPal, renderRow)
							return
						}
						renderRow()
					})
				})
			})
			wrap.Style(s.Dynamic(maxHAttr))

			// 仅当超出上限可滚动且未触底时叠加 18px 纯 GPU 柔和底渐隐（零 Element.Mask）。
			ui.Show(showBottomFade, func() {
				fadeBox := ui.Box().Key(key+"-fade-bot").Style(
					s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(18), s.ZIndex(8),
				).IgnoreInput(true)
				fadeBox.Draw(func(painter *ui.Painter, r ui.Rect) {
					painter.FillGradient(r, layout.EdgeFadeGradient(pal.Peek().Float, 0), 0)
				})
				theme.RepaintOn(fadeBox, pal)
			})
		})
	})
}

func buildMinimalAgentRow(
	rowKey, itemID string,
	pal ui.Reader[theme.Palette],
	itemMemo *ui.Memo[AgentItem],
	paused bool,
	onSelect func(id string),
) {
	scopedPal, hasScoped := theme.Scoped()
	rowHover := ui.NewSignal(false)
	rowR := func() float32 { return max(float32(6), pal.Get().RSM) }
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })

	btn := ui.ButtonBase().Key(rowKey).Style(
		s.Width(s.Fill), s.Height(minimalPopoverRowH), s.Padding(0, 8),
		s.Radius(rowR), s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true),
		s.Background(func() s.Color {
			cur := pal.Get()
			if rowHover.Get() || itemMemo.Get().Selected {
				return cur.CardHover
			}
			return s.Transparent
		}),
		theme.HoverOf(pal),
	).Label(func() string {
		it := itemMemo.Get()
		if it.Title != "" {
			return it.Title
		}
		return it.ID
	})
	btn.OnHover(rowHover.Set)
	btn.OnClick(func() {
		if onSelect != nil {
			onSelect(itemID)
		}
	})
	btn.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.DynamicOn(func() [2]string {
				it := itemMemo.Get()
				col := string(it.Avatar.Color)
				if col == "" {
					col = "blue"
				}
				return [2]string{col, string(resolveMascotVariant(it.Variant, it.Avatar))}
			}, func(mk [2]string) {
				render := func() {
					buildAvatarMascotRow(rowKey+"-mascot-"+mk[1]+"-"+mk[0], display.Avatar{Color: display.AvatarColor(mk[0])}, mk[1], func() mascot.State {
						return mascot.NormalizeState(itemMemo.Get().MascotState)
					}, rowHover, paused)
				}
				if hasScoped {
					theme.With(scopedPal, render)
					return
				}
				render()
			})

			ui.Text(func() string {
				it := itemMemo.Get()
				if it.Title != "" {
					return it.Title
				}
				return it.ID
			}).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
				s.TextColor(inkCol), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		})
	})
}
