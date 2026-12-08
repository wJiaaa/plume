// flow_rows.go 实现对齐 Electron FlowRow 的 24px 无框过程行（Writing 写参扫光、Started/HandOff 跳转、Noted 终态记录）。
package spawnsession

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type spawnBtnSpec struct {
	key      string
	label    string
	tooltip  string
	icon     *ui.SVG
	iconSize float32
	height   float32
	fontSize float32
	primary  bool
	disabled bool
	onClick  func()
}

// buildSpawnActionBtn 按 Electron button.size.md(32px) / sm(26px) 与 primary / subtle 语义渲染按钮。
func buildSpawnActionBtn(pal theme.Palette, spec spawnBtnSpec) {
	h := spec.height
	if h <= 0 {
		h = 32
	}
	fs := spec.fontSize
	if fs <= 0 {
		fs = 13.5
	}
	weight := theme.WeightRegular
	var bg, fg, hoverBg, pressBg, hoverFg, pressFg s.Color
	if spec.primary {
		weight = theme.WeightMedium
		bg, fg = pal.Ink, pal.Shell
		hoverBg, pressBg = pal.Ink.Mix(pal.Shell, 0.14), pal.Ink.Mix(pal.Shell, 0.24)
		hoverFg, pressFg = pal.Shell, pal.Shell
	} else {
		bg, fg = s.Transparent, pal.InkMuted
		hoverBg, pressBg = pal.CardHover, pal.Elevated
		hoverFg, pressFg = pal.Ink, pal.Ink
	}

	attrs := []s.Attr{
		s.Height(h), s.Padding(0, 12), s.Radius(pal.RBtn),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Background(bg), s.TextColor(fg),
	}
	if !spec.disabled {
		attrs = append(attrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
			s.Focused(s.Background(hoverBg), s.TextColor(hoverFg)),
			s.Pressed(s.Background(pressBg), s.TextColor(pressFg)),
		)
	}
	btn := ui.ButtonBase().Key(spec.key).Group().Style(attrs...).Label(spec.label).Disabled(spec.disabled)
	if spec.tooltip != "" {
		btn.Tooltip(spec.tooltip)
	}
	fgAttrs := []s.Attr{s.TextColor(fg)}
	if !spec.disabled && !spec.primary {
		fgAttrs = append(fgAttrs,
			s.GroupHover(s.TextColor(hoverFg)),
			s.GroupFocusWithin(s.TextColor(hoverFg)),
			s.GroupPressed(s.TextColor(pressFg)),
		)
	}
	pal.Hover(btn).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			if spec.icon != nil {
				sz := spec.iconSize
				if sz <= 0 {
					sz = 14
				}
				icAttrs := append([]s.Attr{s.Width(sz), s.Height(sz), s.NoShrink(true)}, fgAttrs...)
				ui.Icon(spec.icon).Style(icAttrs...)
			}
			txtAttrs := append([]s.Attr{s.FontSize(fs), s.FontWeight(weight), s.SingleLine(true)}, fgAttrs...)
			ui.Text(spec.label).Style(txtAttrs...)
		})
	})
	if !spec.disabled && spec.onClick != nil {
		btn.OnClick(spec.onClick)
	}
}

type spawnFlowRowSpec struct {
	key            string
	verb           string
	summary        string
	trailing       string
	trailingDanger bool
	running        bool
	showChevron    bool
	label          string
	reduced        bool
	onClick        func()
}

// buildSpawnFlowRow 渲染无边框、无底色、按内容自适应宽度且固定 24px 高的过程行（对齐 Electron FlowRow + flow.css）。
func buildSpawnFlowRow(pal theme.Palette, spec spawnFlowRowSpec) {
	renderInner := func(interactive bool) {
		fgAttr := func(base, hover s.Color) s.Attr {
			if !interactive {
				return s.TextColor(base)
			}
			return s.Of(
				s.TextColor(base),
				s.GroupHover(s.TextColor(hover)),
				s.GroupFocusWithin(s.TextColor(hover)),
				theme.HoverAttr(pal.Animating),
			)
		}
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MaxWidth(s.Percent(100))).Children(func() {
			ui.Icon(icons.SquarePen).Style(s.Width(13), s.Height(13), fgAttr(pal.InkFaint, pal.InkMuted), s.NoShrink(true))
			if spec.verb != "" {
				ui.Text(spec.verb).Style(s.FontSize(13), fgAttr(pal.InkFaint, pal.InkMuted), s.SingleLine(true), s.NoShrink(true))
			}
			if spec.verb != "" && spec.summary != "" {
				dotStyle := []s.Attr{s.Width(2), s.Height(2), s.Radius(1), s.Background(pal.InkFaint.Alpha(0.45)), s.NoShrink(true)}
				if interactive {
					dotStyle = append(dotStyle, s.GroupHover(s.Background(pal.InkMuted.Alpha(0.45))))
				}
				ui.Box().Style(dotStyle...)
			}
			if spec.summary != "" {
				if spec.running {
					ui.Box().Style(s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip)).Children(func() {
						anim.PlumeGlideText(spec.summary, 13, pal.InkFaint, pal.Ink, spec.reduced)
					})
				} else {
					ui.Text(spec.summary).Style(
						s.FontSize(13), fgAttr(pal.InkFaint, pal.InkMuted),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
				}
			}
			if spec.trailing != "" {
				trailAttr := fgAttr(pal.InkFaint, pal.InkMuted)
				if spec.trailingDanger {
					trailAttr = s.TextColor(pal.Danger)
				}
				ui.Text(spec.trailing).Style(
					s.FontSize(13), trailAttr, s.Margin(0, 0, 0, 2), s.SingleLine(true), s.NoShrink(true),
				)
			}
			if spec.showChevron {
				ui.Icon(icons.Chevron).Style(
					s.Width(12), s.Height(12),
					fgAttr(pal.InkFaint.Alpha(0.80), pal.InkMuted.Alpha(0.80)),
					s.NoShrink(true),
				)
			}
		})
	}

	if spec.onClick == nil {
		ui.Row().Key(spec.key).Style(
			s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24), s.Align(s.Center),
		).Role(ui.RoleStatus).Children(func() {
			renderInner(false)
		})
		return
	}

	ariaLabel := strings.TrimSpace(spec.label)
	if ariaLabel == "" {
		ariaLabel = strings.TrimSpace(spec.summary)
	}
	if ariaLabel == "" {
		ariaLabel = strings.TrimSpace(spec.verb)
	}
	btn := ui.ButtonBase().Key(spec.key).Group().Style(
		s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24),
		s.Padding(0), s.Radius(pal.RSM), s.Align(s.Center), s.Cursor(s.CursorPointer),
	).Label(ariaLabel)
	pal.Hover(btn).Children(func() {
		renderInner(true)
	})
	btn.OnClick(spec.onClick)
}

func (p *Plugin) buildWritingSpawnRow(pal theme.Palette, txt uiStrings, cardKey, title string) {
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
	buildSpawnFlowRow(pal, spawnFlowRowSpec{
		key:     cardKey + "-writing",
		verb:    txt.cardWritingPrefix,
		summary: strings.TrimSpace(title),
		running: true,
		reduced: reduced,
	})
}

func (p *Plugin) buildStartedFlowRow(pal theme.Palette, txt uiStrings, cardKey, verb, title, targetID string) {
	targetID = strings.TrimSpace(targetID)
	st := p.inspectStartedRowStatus(targetID)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())

	trailing := ""
	label := title
	if st.failed {
		trailing = txt.statusFailed
		if label != "" {
			label = label + " · " + txt.statusFailed
		} else {
			label = txt.statusFailed
		}
	}
	var onClick func()
	if targetID != "" {
		sid := targetID
		onClick = func() { p.openSession(sid) }
	}
	buildSpawnFlowRow(pal, spawnFlowRowSpec{
		key:            cardKey + "-started",
		verb:           verb,
		summary:        strings.TrimSpace(title),
		trailing:       trailing,
		trailingDanger: st.failed,
		running:        st.running,
		showChevron:    targetID != "",
		label:          label,
		reduced:        reduced,
		onClick:        onClick,
	})
}

func (p *Plugin) buildNotedFlowRow(pal theme.Palette, cardKey, verb, title, trailing string) {
	buildSpawnFlowRow(pal, spawnFlowRowSpec{
		key:      cardKey + "-noted",
		verb:     verb,
		summary:  strings.TrimSpace(title),
		trailing: trailing,
	})
}
