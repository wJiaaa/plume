// trigger.go 渲染共享模型选择器的触发按钮（支持可选内联 4 格推理强度信号柱与档位标签）。
package modelpicker

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type triggerEffortSnap struct {
	adjustable bool
	label      string
	litCount   int
	isMax      bool
}

func newTriggerEffortMemo(eff *EffortSpec) *ui.Memo[triggerEffortSnap] {
	if eff == nil {
		return nil
	}
	return ui.NewMemo(func() triggerEffortSnap {
		opts, idx, ok := resolveActiveEffort(eff)
		if !ok {
			return triggerEffortSnap{}
		}
		opt := opts[idx]
		lbl := opt.ID
		if opt.Label != nil {
			if resolved := opt.Label(); resolved != "" {
				lbl = resolved
			}
		}
		return triggerEffortSnap{
			adjustable: true,
			label:      lbl,
			litCount:   overlay.EffortInlineBarLitCount(idx, len(opts), opt.IsOff),
			isMax:      len(opts) > 1 && idx == len(opts)-1,
		}
	})
}

func buildTriggerEffortSuffix(pal ui.Reader[theme.Palette], effortMemo *ui.Memo[triggerEffortSnap]) {
	if effortMemo == nil {
		return
	}
	dotCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint.Alpha(0.65) })
	ui.Show(func() bool { return effortMemo.Get().adjustable }, func() {
		ui.Text("·").Style(s.FontSize(11), s.TextColor(dotCol), s.SingleLine(true), s.NoShrink(true))
		ui.Row().Style(s.Gap(3.5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			overlay.InlineEffortBars(
				pal,
				func() int { return effortMemo.Get().litCount },
				func() bool { return effortMemo.Get().isMax },
			)
			ui.Text(func() string { return effortMemo.Get().label }).Style(
				s.FontSize(theme.FontCaption),
				s.SingleLine(true),
				s.FontWeight(func() s.Weight {
					if effortMemo.Get().isMax {
						return theme.WeightMedium
					}
					return theme.WeightRegular
				}),
				s.TextColor(func() s.Color {
					cur := pal.Get()
					if effortMemo.Get().isMax {
						return cur.Violet
					}
					return cur.InkMuted
				}),
			)
		})
	})
}

func buildTriggerTooltipMemo(c *ui.Context, displayMemo *ui.Memo[string], effortMemo *ui.Memo[triggerEffortSnap]) *ui.Memo[string] {
	return ui.NewMemo(func() string {
		base := displayMemo.Get()
		if effortMemo == nil {
			return base
		}
		ef := effortMemo.Get()
		if !ef.adjustable || ef.label == "" {
			return base
		}
		tip := locales.In(c.Locale()).EffortTriggerTooltip(ef.label)
		if base == "" {
			return tip
		}
		return base + " · " + tip
	})
}

// BuildTrigger 渲染标准设置行模型选择触发按钮：选中具体模型时附带对应品牌图标，配置 Effort 时内联显示推理强度。
func BuildTrigger(st *State, spec TriggerSpec) ui.Element {
	if st == nil {
		return ui.Element{}
	}
	st.ensureSignals()
	c := ui.Current()
	maxW := spec.Width
	if maxW <= 0 {
		maxW = 280
	}
	readSelected := func() string {
		if spec.SelectedID != nil {
			return spec.SelectedID()
		}
		return ""
	}
	readOptions := func() []Option {
		if spec.Options != nil {
			return spec.Options()
		}
		return nil
	}
	readDisabled := func() bool {
		if spec.Disabled != nil {
			return spec.Disabled()
		}
		return false
	}

	r := theme.Reader()
	readFollowLabel := func() string {
		if spec.FollowDefaultLabel != nil {
			return spec.FollowDefaultLabel()
		}
		return ""
	}
	displayMemo := ui.NewMemo(func() string {
		return DisplayLabel(readSelected(), readOptions(), readFollowLabel())
	})
	effortMemo := newTriggerEffortMemo(spec.Effort)
	tipMemo := buildTriggerTooltipMemo(c, displayMemo, effortMemo)
	type brandSnap struct {
		brand kit.ModelBrand
		ok    bool
	}
	brandMemo := ui.NewMemo(func() brandSnap {
		b, ok := SelectedBrand(readSelected(), readOptions())
		return brandSnap{brand: b, ok: ok}
	})
	labelFn := func() string {
		if spec.Label != nil {
			if lbl := spec.Label(); lbl != "" {
				return lbl
			}
		}
		return displayMemo.Get()
	}

	openSig := st.openSig
	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      spec.Key,
		Label:    labelFn,
		Tooltip:  tipMemo.Get,
		Tone:     primitive.ToneBare,
		Radius:   primitive.RadiusBtn,
		Height:   theme.HeightDefault,
		MaxWidth: maxW,
		Padding:  s.Padding(0, theme.Space8, 0, theme.Space10),
		Align:    s.Center,
		Expanded: openSig.Get,
		Disabled: readDisabled,
		Ref:      &st.Anchor,
		ExtraStyle: []s.Attr{
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				darkBg := cur.Card.Mix(cur.Ink, 0.055)
				bg := cur.SettingsBg.Mix(darkBg, cur.DarkMix)
				darkBd := cur.Line.Mix(cur.Ink, 0.08)
				bd := cur.SettingsBorder.Mix(darkBd, cur.DarkMix)
				return s.Of(
					s.BorderWidth(1), s.Radius(cur.RBtn), s.BorderColor(bd), s.Background(bg),
					s.Hover(s.Background(cur.CardHover)),
					s.Pressed(s.Background(cur.Elevated)),
					s.When(openSig,
						s.Background(cur.CardHover),
						s.BorderColor(cur.Accent.Alpha(theme.Lerp(0.45, 0.55, cur.DarkMix))),
					),
					s.Disabled(s.Opacity(0.45), s.Background(bg), s.BorderColor(bd), s.Cursor(s.CursorDefault)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		},
		OnClick: func() {
			if spec.OnClick != nil {
				spec.OnClick()
				return
			}
			st.Toggle()
		},
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
				ui.DynamicOn(brandMemo.Get, func(bs brandSnap) {
					if bs.ok {
						ui.Box().Style(s.Width(15), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							kit.BuildModelBrandIcon(bs.brand, 13.5)
						})
					}
				})
				ui.Text(displayMemo).Style(
					s.FontSize(theme.FontControl), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				buildTriggerEffortSuffix(r, effortMemo)
				kit.DropdownChevron(spec.Key+"-chev", openSig, 14, theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted }))
			})
		},
	})
}

// BuildCompactTrigger 渲染 28px 紧凑透明底触发按钮（品牌标 + 模型名 + 可选内联推理强度 + 下拉箭头）。
func BuildCompactTrigger(st *State, spec TriggerSpec) {
	if st == nil {
		return
	}
	c := ui.Current()
	read := func(f func() string) string {
		if f != nil {
			return f()
		}
		return ""
	}
	readOptions := func() []Option {
		if spec.Options != nil {
			return spec.Options()
		}
		return nil
	}
	r, openSig := theme.Reader(), st.OpenSignal()
	displayMemo := ui.NewMemo(func() string {
		return DisplayLabel(read(spec.SelectedID), readOptions(), read(spec.FollowDefaultLabel))
	})
	effortMemo := newTriggerEffortMemo(spec.Effort)
	tipMemo := buildTriggerTooltipMemo(c, displayMemo, effortMemo)
	brandMemo := ui.NewMemo(func() kit.ModelBrand {
		b, _ := SelectedBrand(read(spec.SelectedID), readOptions())
		return b
	})
	labelFn := func() string {
		if lbl := read(spec.Label); lbl != "" {
			return lbl
		}
		return displayMemo.Get()
	}
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	extra := []s.Attr{s.Shrink(1), s.MinWidth(0), s.Disabled(s.Opacity(0.42))}
	if spec.Width > 0 {
		extra = append(extra, s.MaxWidth(spec.Width))
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: spec.Key, Label: labelFn, Tooltip: tipMemo.Get,
		Tone: primitive.ToneGhost, Radius: primitive.RadiusBtn, Height: theme.HeightMD,
		Padding: s.Padding(0, theme.Space6, 0, theme.Space8), Align: s.Center,
		Expanded: openSig.Get, Active: openSig.Get, Disabled: spec.Disabled, Ref: &st.Anchor,
		ExtraStyle: extra,
		OnClick: func() {
			if spec.OnClick != nil {
				spec.OnClick()
				return
			}
			st.Toggle()
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.MinWidth(0), s.Shrink(1)).Children(func() {
				ui.DynamicOn(brandMemo.Get, func(b kit.ModelBrand) {
					if b != "" {
						kit.BuildModelBrandIcon(b, 13)
					}
				})
				ui.Text(displayMemo).Style(
					s.FontSize(theme.FontControl), s.TextColor(inkCol),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				buildTriggerEffortSuffix(r, effortMemo)
				ui.Icon(icons.ChevronDown).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(mutedCol))
			})
		},
	})
}
