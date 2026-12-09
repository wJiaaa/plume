// render_sidebar.go 实现独立页插件自定义 page_sidebar 原生侧栏容器（含滚动态隔离）与文档渲染。
package pluginsurface

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// BuildPageSidebarPane 在宿主左侧主侧栏主体区内提供原生滚动容器并响应式渲染目标插件的 page_sidebar 文档；
// 当插件尚未推送文档时调用 fallback 展示极简占位，快照抵达后自动原地切换且保持滚动态隔离。
func (st *State) BuildPageSidebarPane(p Palette, scrollKey, keyPrefix, owner, slotID string, reduced bool, fallback func()) {
	host := ui.Column().Key(scrollKey+"-host").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	scroll := ui.NewScrollState()
	host.Children(func() {
		layout.NativeScroll(p, scrollKey, scroll, layout.NativeScrollOptions{
			Reduced:         reduced,
			TopInset:        4,
			BottomInset:     4,
			OnScrollElement: func(sc ui.Element) { edgefade.AttachVerticalScroll(sc, scroll, 14, 22) },
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 10, 8, 10), s.Gap(theme.Space8)).Children(func() {
				if st == nil || st.rev == nil {
					if fallback != nil {
						fallback()
					}
					return
				}
				ui.DynamicOn(st.Rev, func(_ uint64) {
					if surf, found := st.PageSidebarSurface(owner, slotID); found {
						st.BuildPageSidebar(p, keyPrefix, surf)
						return
					}
					if fallback != nil {
						fallback()
					}
				})
			})
		})
	})
}

// BuildPageSidebar 以与 Plume 左侧主侧栏一致的极简无框通透风格渲染独立页插件自定义的 page_sidebar 文档。
func (st *State) BuildPageSidebar(p Palette, keyPrefix string, surf Surface) {
	doc := surf.Document
	kp := keyPrefix + surfaceKeyPrefix(surf)
	attrs := []s.Attr{s.Width(s.Fill), s.Gap(theme.Space8)}
	if doc.Disabled {
		attrs = append(attrs, s.Opacity(0.55))
	}
	col := ui.Column().Key(kp + "-sidebar").Style(attrs...)
	if tip := strings.TrimSpace(doc.Tooltip); tip != "" {
		col.Tooltip(tip)
	}
	col.Children(func() {
		title := strings.TrimSpace(doc.Title)
		badge := strings.TrimSpace(doc.Badge)
		if title != "" || badge != "" {
			ui.Row().Key(kp+"-hd").Style(
				s.Width(s.Fill), s.Height(24), s.Padding(0, 4), s.Align(s.Center), s.Gap(theme.Space6),
			).Children(func() {
				if title != "" {
					ui.Text(title).Style(
						s.FontSize(13), s.FontWeight(theme.WeightMedium),
						s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
					)
				}
				if badge != "" {
					display.Badge(p, display.BadgeSpec{
						Key:      kp + "-badge",
						Text:     badge,
						Tone:     display.BadgeNeutral,
						FontSize: theme.FontMicro,
					})
				}
			})
		}
		if sub := strings.TrimSpace(doc.Subtitle); sub != "" {
			ui.Text(sub).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkFaint), s.Padding(0, 4))
		}
		st.buildNodes(p, kp, surf, doc.Nodes, false)
		st.buildValidationSummary(p, surf)
	})
}
