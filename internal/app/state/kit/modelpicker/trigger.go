// trigger.go 渲染共享模型选择器的触发按钮与独立厂商矢量图标。
package modelpicker

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildBrandIcon 按模型 ID 与展示名渲染对应的厂商矢量图标（彩色或单色），供外部紧凑触发器复用。
func BuildBrandIcon(p theme.Palette, modelID, name string, size float32) ui.Element {
	return kit.BuildModelBrandIcon(kit.BrandOfModel(modelID, name), size, p)
}

// BuildTrigger 渲染标准设置行模型选择触发按钮：选中具体模型时附带对应品牌图标，跟随默认时简洁展示文案。
func BuildTrigger(p theme.Palette, st *State, spec TriggerSpec) ui.Element {
	if st == nil {
		return ui.Element{}
	}
	st.ensureSignals()
	w := spec.Width
	if w <= 0 {
		w = 220
	}
	readSelected := func() string {
		if spec.SelectedFunc != nil {
			return spec.SelectedFunc()
		}
		return spec.SelectedID
	}
	readOptions := func() []Option {
		if spec.OptionsFunc != nil {
			return spec.OptionsFunc()
		}
		return spec.Options
	}
	readDisabled := func() bool {
		if spec.DisabledFunc != nil {
			return spec.DisabledFunc()
		}
		return spec.Disabled
	}

	displayMemo := ui.NewMemo(func() string {
		return DisplayLabel(readSelected(), readOptions(), spec.FollowDefaultLabel)
	})
	type brandSnap struct {
		brand kit.ModelBrand
		ok    bool
	}
	brandMemo := ui.NewMemo(func() brandSnap {
		b, ok := SelectedBrand(readSelected(), readOptions())
		return brandSnap{brand: b, ok: ok}
	})
	labelFn := func() string {
		if spec.Label != "" {
			return spec.Label
		}
		return displayMemo.Get()
	}

	openSig := st.openSig
	btn := ui.ButtonBase().Key(spec.Key).Style(
		s.Height(theme.HeightDefault), s.Width(w),
		s.Padding(0, theme.Space8, 0, theme.Space10), s.Radius(p.RBtn),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.BorderWidth(1), s.BorderColor(p.Line), s.Background(p.Card),
		s.Hover(s.Background(p.CardHover)),
		s.When(openSig,
			s.Background(p.CardHover),
			s.BorderColor(p.Accent.Alpha(theme.Lerp(0.45, 0.55, p.DarkMix))),
		),
		s.Disabled(s.Opacity(0.45), s.Background(p.Card), s.BorderColor(p.Line), s.Cursor(s.CursorDefault)),
		theme.HoverAttr(p.Animating),
	).Label(labelFn).Expanded(openSig).Disabled(readDisabled).Ref(&st.Anchor)

	btn.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
			ui.DynamicOn(brandMemo.Get, func(bs brandSnap) {
				if bs.ok {
					ui.Box().Style(s.Width(15), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						kit.BuildModelBrandIcon(bs.brand, 13.5, p)
					})
				}
			})
			ui.Text(displayMemo).Style(
				s.FontSize(theme.FontControl), s.TextColor(p.Ink),
				s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
			ui.Icon(icons.ChevronDown).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted), s.NoShrink(true))
		})
	})

	btn.OnClick(func() {
		if readDisabled() {
			return
		}
		if spec.OnClick != nil {
			spec.OnClick()
			return
		}
		st.Toggle()
	})
	return btn
}
