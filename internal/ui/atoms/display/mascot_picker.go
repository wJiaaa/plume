// mascot_picker.go 实现通用的 Arc 四大家族 Mascot 形象选择器（56px 实时多态预览舞台 + 4 大家族造型切换 + 16 精致色盘）。
// 严格零业务依赖、零外圈描边、兼容历史 AvatarShape 归一化展示，供设置页与插件表单复用。
package display

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// MascotPickerLabels 提供选择器所需的本地化文案（零 locales 直接依赖，保持 L2 原子纯洁）。
type MascotPickerLabels struct {
	ShapesTitle  string
	ColorsTitle  string
	PreviewTitle string
	TakenFmt     string // 例："@%s 正在使用"
	FamilyName   func(mascot.Variant) string
	ColorName    func(AvatarColor) string
	StateName    func(mascot.State) string
}

// MascotPickerSpec 配置 Mascot 形象选择器的当前值、预览态信号、占用表与选择回调。
type MascotPickerSpec struct {
	Key        string
	Current    Avatar
	PreviewSig *ui.Signal[mascot.State]
	CheckIcon  *ui.SVG           // 可选选中态对勾图标（由调用方注入，保持 atoms/display 零 tokens/icons 依赖）
	Owners     map[string]string // Key 为 "variant-color" 或 FormatAvatar 形式 -> 占用者名
	Labels     MascotPickerLabels
	OnSelect   func(Avatar)
}

var pickerPreviewStates = []mascot.State{
	mascot.StateIdle, mascot.StateListening, mascot.StateThinking,
	mascot.StateWriting, mascot.StateDone, mascot.StateError, mascot.StateStopped,
}

// MascotPicker 渲染「实时多态预览舞台 + 4 大家族造型卡片 + 16 精致色盘」组合选择器。
// 内部经 theme.Reader() 自动实时响应明暗主题、强调色与减弱动效。
func MascotPicker(spec MascotPickerSpec) {
	r := theme.Reader()
	key := spec.Key
	if key == "" {
		key = "mascot-picker"
	}
	curVariant := MascotVariantForShape(spec.Current.Shape)
	curColor := spec.Current.Color
	if _, ok := validAvatarColors[curColor]; !ok {
		curColor = "blue"
	}
	previewSig := spec.PreviewSig
	if previewSig == nil {
		previewSig = ui.NewSignal(mascot.StateIdle)
	}

	familyName := func(v mascot.Variant) string {
		if spec.Labels.FamilyName != nil {
			if t := spec.Labels.FamilyName(v); t != "" {
				return t
			}
		}
		return string(v)
	}
	colorName := func(c AvatarColor) string {
		if spec.Labels.ColorName != nil {
			if t := spec.Labels.ColorName(c); t != "" {
				return t
			}
		}
		return string(c)
	}
	stateName := func(st mascot.State) string {
		if spec.Labels.StateName != nil {
			if t := spec.Labels.StateName(st); t != "" {
				return t
			}
		}
		return string(st)
	}
	ownerOf := func(v mascot.Variant, c AvatarColor) (string, bool) {
		if len(spec.Owners) == 0 {
			return "", false
		}
		canon := string(CanonicalShapeForVariant(v)) + "-" + string(c)
		if owner, ok := spec.Owners[canon]; ok {
			return owner, true
		}
		// 兼容调用方按原始历史 shape-color 写入的 owners 索引。
		for raw, owner := range spec.Owners {
			if parsed, ok := ParseAvatar(raw); ok && MascotVariantForShape(parsed.Shape) == v && parsed.Color == c {
				return owner, true
			}
		}
		return "", false
	}

	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.Column().Key(key).Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space10)).Children(func() {
		// 1. 顶部实时多态预览舞台（56px 完整模式 Mascot + 7 态微胶囊即时试看）。
		ui.Row().Key(key+"-stage").Style(
			s.Width(s.Fill), s.Padding(theme.Space10), s.Gap(theme.Space12),
			s.BorderWidth(1), s.Align(s.Center),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			ui.Box().Style(s.Width(58), s.Height(58), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				mascot.View(previewSig, mascot.Options{
					Key:       fmt.Sprintf("%s-preview-%s-%s", key, curVariant, curColor),
					Variant:   curVariant,
					Size:      56,
					ColorName: string(curColor),
					Static:    false,
					Label:     func() string { return familyName(curVariant) + " · " + colorName(curColor) },
				})
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(theme.Space6)).Children(func() {
					ui.Text(familyName(curVariant)).Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.TextColor(inkCol), s.SingleLine(true),
					)
					ui.Text(colorName(curColor)).Style(
						s.FontSize(theme.FontLabel), s.TextColor(inkMutedCol), s.SingleLine(true),
					)
				})
				if spec.Labels.PreviewTitle != "" {
					ui.Text(spec.Labels.PreviewTitle).Style(
						s.FontSize(theme.FontMicro), s.TextColor(inkFaintCol), s.SingleLine(true),
					)
				}
				ui.Row().Key(key+"-states").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space4)).Children(func() {
					for _, st := range pickerPreviewStates {
						target := st
						name := stateName(target)
						active := func() bool { return previewSig.Get() == target }
						primitive.ClickableBox(primitive.ClickableBoxSpec{
							Key:          key + "-st-" + string(target),
							Label:        func() string { return name },
							Tone:         primitive.ToneOutline,
							CustomRadius: 10,
							Height:       20,
							Padding:      s.Padding(0, theme.Space6),
							Justify:      s.Center,
							ExtraStyle: []s.Attr{
								theme.StyleOf(r, func(cur theme.Palette) s.Attr {
									return s.Of(
										s.BorderColor(cur.LineSoft),
										s.When(active,
											s.Background(cur.Accent.Alpha(theme.Lerp(0.12, 0.22, cur.DarkMix))),
											s.BorderColor(cur.Accent.Alpha(0.55)),
										),
									)
								}),
							},
							OnClick: func() { previewSig.Set(target) },
							Children: func(primitive.InteractiveState) {
								ui.Text(name).Style(
									s.FontSize(theme.FontMicro), s.SingleLine(true),
									theme.StyleOf(r, func(cur theme.Palette) s.Attr {
										return s.Of(
											s.TextColor(cur.InkMuted),
											s.When(active, s.TextColor(cur.Ink), s.FontWeight(theme.WeightMedium)),
										)
									}),
								)
							},
						})
					}
				})
			})
		})

		// 2. 4 大家族造型切换（1 行 4 张宽卡，无外圈边框，一眼辨识 4 种精致形态）。
		ui.Text(spec.Labels.ShapesTitle).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(inkFaintCol))
		ui.Row().Key(key+"-families").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			for _, v := range mascot.Variants() {
				variant := v
				canonShape := CanonicalShapeForVariant(variant)
				selected := variant == curVariant
				owner, owned := ownerOf(variant, curColor)
				taken := owned && !selected
				label := familyName(variant)
				tip := label
				if owned && spec.Labels.TakenFmt != "" {
					tip = fmt.Sprintf(spec.Labels.TakenFmt, owner)
				}
				extra := []s.Attr{
					s.Grow(1), s.Basis(0),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						bg, border := cur.Card, cur.LineSoft
						if selected {
							bg, border = cur.CardHover, cur.Accent.Alpha(0.75)
						}
						parts := []s.Attr{s.Background(bg), s.BorderWidth(1), s.BorderColor(border)}
						if !taken && !selected {
							parts = append(parts, s.Hover(s.Background(cur.CardHover), s.BorderColor(border)))
						} else {
							parts = append(parts, s.Hover(s.Background(bg), s.BorderColor(border)))
						}
						return s.Of(parts...)
					}),
				}
				if taken {
					extra = append(extra, s.Opacity(0.36))
				}
				var onClick func()
				if !taken && spec.OnSelect != nil {
					cand := Avatar{Shape: canonShape, Color: curColor}
					onClick = func() { spec.OnSelect(cand) }
				}
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:        key + "-fam-" + string(variant),
					Label:      func() string { return label },
					Tooltip:    func() string { return tip },
					Tone:       primitive.ToneCard,
					Radius:     primitive.RadiusBtn,
					Padding:    s.Padding(theme.Space8, theme.Space4),
					Justify:    s.Center,
					Disabled:   func() bool { return taken },
					ExtraStyle: extra,
					OnClick:    onClick,
					Children: func(st primitive.InteractiveState) {
						hostHovered := func() bool { return !taken && st.Hovered() }
						ui.Column().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
							mascot.View(func() mascot.State {
								if hostHovered() {
									return mascot.StateListening
								}
								return mascot.StateIdle
							}, mascot.Options{
								Key: fmt.Sprintf("%s-fam-m-%s-%s", key, variant, curColor), Variant: variant,
								Size: 30, ColorName: string(curColor), Static: true, HostHovered: hostHovered, DisableHover: true,
							})
							ui.Text(label).Style(
								s.FontSize(theme.FontMicro), s.SingleLine(true),
								theme.StyleOf(r, func(cur theme.Palette) s.Attr {
									if selected {
										return s.Of(s.TextColor(cur.Ink), s.FontWeight(theme.WeightMedium))
									}
									return s.TextColor(cur.InkMuted)
								}),
							)
						})
					},
				})
			}
		})

		// 3. 16 精致色盘（2 行 × 8 列纯净色圆，无脏外框）。
		ui.Text(spec.Labels.ColorsTitle).Style(
			s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(inkFaintCol), s.Margin(theme.Space2, 0, 0, 0),
		)
		for row := 0; row < 2; row++ {
			ui.Row().Key(fmt.Sprintf("%s-colors-%d", key, row)).Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Gap(theme.Space4)).Children(func() {
				for col := 0; col < 8; col++ {
					colName := AvatarColors[row*8+col]
					selected := colName == curColor
					owner, owned := ownerOf(curVariant, colName)
					taken := owned && !selected
					label := colorName(colName)
					tip := label
					if owned && spec.Labels.TakenFmt != "" {
						tip = fmt.Sprintf(spec.Labels.TakenFmt, owner)
					}
					extra := []s.Attr{
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							bg, border := s.Transparent, s.Transparent
							if selected {
								bg, border = cur.CardHover, cur.Accent.Alpha(0.65)
							}
							parts := []s.Attr{s.Background(bg), s.BorderWidth(1), s.BorderColor(border)}
							if !taken && !selected {
								parts = append(parts, s.Hover(s.Background(cur.CardHover)))
							} else {
								parts = append(parts, s.Hover(s.Background(bg)))
							}
							return s.Of(parts...)
						}),
					}
					if taken {
						extra = append(extra, s.Opacity(0.32))
					}
					var onClick func()
					if !taken && spec.OnSelect != nil {
						cand := Avatar{Shape: CanonicalShapeForVariant(curVariant), Color: colName}
						onClick = func() { spec.OnSelect(cand) }
					}
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:        key + "-col-" + string(colName),
						Label:      func() string { return label },
						Tooltip:    func() string { return tip },
						Tone:       primitive.ToneGhost,
						Radius:     primitive.RadiusSM,
						Width:      34,
						Height:     34,
						Justify:    s.Center,
						Disabled:   func() bool { return taken },
						ExtraStyle: extra,
						OnClick:    onClick,
						Children: func(primitive.InteractiveState) {
							ui.Box().Style(
								s.Width(22), s.Height(22), s.Radius(11),
								s.Background(AvatarColorUI(colName)), s.Align(s.Center), s.Justify(s.Center),
							).Children(func() {
								if selected {
									if spec.CheckIcon != nil {
										ui.Icon(spec.CheckIcon).Style(s.Width(12), s.Height(12), s.TextColor(s.RGB(255, 255, 255)))
									} else {
										ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(s.RGB(255, 255, 255)))
									}
								}
							})
						},
					})
				}
			})
		}
	})
}
