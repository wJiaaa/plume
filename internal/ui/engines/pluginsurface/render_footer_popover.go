// render_footer_popover.go 渲染 sidebar_footer_item 悬停浮层内容体（纯 L2 零 overlay 依赖）。
package pluginsurface

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildFooterPopoverBody 在宿主浮层内渲染 sidebar_footer_item 文档：
// 顶部为图标、标题与可选右侧动作链接（如「更多 >」），下方以零重建响应式渲染文档声明式节点。
func (st *State) BuildFooterPopoverBody(surf Surface, onDismiss func()) {
	ms := st.mountDirectSurface("footer-popover", surf)
	st.buildFooterPopoverBodyReactive(ms, onDismiss)
}

func (st *State) buildFooterPopoverBodyReactive(ms *mountedSurface, _ func()) {
	pal := theme.Reader()
	initSurf := ms.surfPeek()
	kp := surfaceKeyPrefix(initSurf)

	root := ui.Column().Key(kp+"-footer-pop").Style(
		s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			if ms.surf().Document.Disabled {
				return s.Opacity(0.55)
			}
			return s.Of()
		}),
	)
	root.Children(func() {
		st.buildFooterPopoverHeader(kp, pal, ms)
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border))
		ui.Column().Key(kp+"-footer-body").Style(s.Width(s.Fill), s.Padding(10), s.Gap(10)).Children(func() {
			st.buildNodesReactive(kp, ms, func() []uischema.Node { return ms.surf().Document.Nodes }, nodeRenderMode{popover: true})
			st.buildValidationSummary(ms)
		})
	})
	bindDisplayedSurface(root, ms)
}

func (st *State) buildFooterPopoverHeader(kp string, pal ui.Reader[theme.Palette], ms *mountedSurface) {
	iconMemo := ui.NewMemo(func() string {
		doc := ms.surf().Document
		if doc.Footer != nil && doc.Footer.Icon != "" {
			return doc.Footer.Icon
		}
		return doc.Icon
	})
	titleFn := func() string {
		surf := ms.surf()
		if surf.Document.Footer != nil && strings.TrimSpace(surf.Document.Footer.PopoverTitle) != "" {
			return strings.TrimSpace(surf.Document.Footer.PopoverTitle)
		}
		if t := strings.TrimSpace(surf.Document.Title); t != "" {
			return t
		}
		return surfaceOwnerLabel(surf)
	}
	hasHeaderAct := ui.NewMemo(func() bool {
		f := ms.surf().Document.Footer
		return f != nil && f.HeaderActionLabel != "" && f.HeaderActionID != ""
	})

	ui.Row().Key(kp+"-footer-hd").Style(
		s.Width(s.Fill), s.Padding(8, 8, 8, 12), s.Align(s.Center), s.Gap(6),
	).Children(func() {
		ui.Show(func() bool { return iconMemo.Get() != "" }, func() {
			ui.Icon(func() *ui.SVG {
				if name := iconMemo.Get(); name != "" {
					return icons.ByName(name)
				}
				return nil
			}).Style(
				s.Width(14), s.Height(14),
				s.TextColor(s.Palette.TextMuted),
				s.NoShrink(true),
			)
		})
		ui.Text(titleFn).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold),
			s.TextColor(s.Palette.Text),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		ui.Show(hasHeaderAct, func() {
			guard := newActionPressGuard()
			actIDFn := func() string {
				if f := ms.surfPeek().Document.Footer; f != nil {
					return f.HeaderActionID
				}
				return ""
			}
			lblFn := func() string {
				if f := ms.surf().Document.Footer; f != nil {
					return f.HeaderActionLabel
				}
				return ""
			}
			btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:      kp + "-footer-more",
				Label:    lblFn,
				Tone:     primitive.ToneGhost,
				Radius:   primitive.RadiusSM,
				Height:   24,
				Padding:  s.Padding(0, 6),
				Align:    s.Center,
				Justify:  s.Center,
				Disabled: func() bool { return ms.surf().Document.Disabled },
				OnClick:  func() { guard.submitClick(ms, actIDFn) },
				Children: func(primitive.InteractiveState) {
					ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
						fgDyn := theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(
								s.TextColor(cur.InkMuted),
								s.GroupHover(s.TextColor(cur.Ink)),
								s.GroupPressed(s.TextColor(cur.Ink)),
							)
						})
						ui.Text(lblFn).Style(s.FontSize(theme.FontCaption), s.SingleLine(true), fgDyn)
						ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.NoShrink(true), fgDyn)
					})
				},
			})
			guard.attachPress(btn, ms, actIDFn)
		})
	})
}
