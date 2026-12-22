// avatar.go 渲染圆形动物头像与 4×4 头像选择浮层。头像图本身已是透明底圆形，不再做裁剪。
package bots

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

const (
	avatarGridCols   = 4
	avatarCellSize   = 44
	avatarCellImage  = 36
	avatarGridGap    = 6
	avatarGridPad    = 10
	avatarUsedOpaque = 0.4
)

// buildAvatar 渲染一个跟随 avatarKey 变化的头像。
func buildAvatar(key string, deps hostKit, avatarKey func() string, size float32) {
	ui.Image(func() ui.ImageSource { return deps.avatar(avatarKey()) }).
		Fit(ui.Contain).
		Key(key).
		Style(s.Width(size), s.Height(size), s.NoShrink(true))
}

// avatarPickerSpec 描述一次头像选择浮层。
type avatarPickerSpec struct {
	key      string
	deps     hostKit
	open     *ui.Signal[bool]
	anchor   *ui.Element
	selected func() string
	used     func() map[string]bool
	onPick   func(key string)
}

// buildAvatarPicker 在 open 为真时弹出 4×4 小动物选择；被其他拍档用了的也能选，只是显示得淡一些。
func buildAvatarPicker(spec avatarPickerSpec) {
	r := theme.Reader()
	keys := spec.deps.Avatar.Keys
	overlay.PopoverHost(spec.open.Get, overlay.PopoverHostOptions{}, func() {
		used := spec.used()
		overlay.Popover(overlay.PopoverSpec{
			Key:       spec.key + "-pop",
			Anchor:    *spec.anchor,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignStart,
			Width:     avatarGridCols*avatarCellSize + (avatarGridCols-1)*avatarGridGap + 2*avatarGridPad,
			Surface:   overlay.SurfaceMenu,
			Role:      ui.RoleMenu,
			Label:     locales.BotsChooseAvatar,
			OnClose:   func() { spec.open.Set(false) },
			Body: func(_ ui.Element) {
				ui.Column().Key(spec.key+"-grid").Style(s.Padding(avatarGridPad), s.Gap(avatarGridGap)).Children(func() {
					for row := 0; row*avatarGridCols < len(keys); row++ {
						end := min(len(keys), (row+1)*avatarGridCols)
						rowKeys := keys[row*avatarGridCols : end]
						ui.Row().Style(s.Gap(avatarGridGap)).Children(func() {
							for _, k := range rowKeys {
								buildAvatarChoice(spec, r, k, used[k])
							}
						})
					}
				})
			},
		})
	})
}

func buildAvatarChoice(spec avatarPickerSpec, r ui.Reader[theme.Palette], k string, used bool) {
	opacity := float32(1)
	if used {
		opacity = avatarUsedOpaque
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      spec.key + "-opt-" + k,
		Label:    func() string { return k },
		Tone:     primitive.ToneGhost,
		Radius:   primitive.RadiusBtn,
		Width:    avatarCellSize,
		Height:   avatarCellSize,
		Align:    s.Center,
		Justify:  s.Center,
		Role:     ui.RoleMenuItem,
		Selected: func() bool { return spec.selected() == k },
		ExtraStyle: []s.Attr{
			s.BorderWidth(1.5),
			s.Dynamic(func() s.Attr {
				cur := r.Get()
				if spec.selected() == k {
					return s.BorderColor(cur.Accent)
				}
				return s.BorderColor(s.Transparent)
			}),
		},
		OnClick: func() {
			spec.onPick(k)
			spec.open.Set(false)
		},
		Children: func(primitive.InteractiveState) {
			ui.Box().Style(s.Opacity(opacity)).Children(func() {
				buildAvatar(spec.key+"-img-"+k, spec.deps, func() string { return k }, avatarCellImage)
			})
		},
	})
}

// buildAvatarPileWithCount 在 size×size 内叠放最多 3 个头像；超过 3 个时在右下角叠放 +N 数字角标，不撑宽头像列。
func buildAvatarPileWithCount(key string, deps hostKit, keys func() []string, size float32, ring func(theme.Palette) s.Color) {
	r := theme.Reader()
	ui.Box().Key(key+"-wrap").Style(s.Width(size), s.Height(size), s.NoShrink(true)).Children(func() {
		buildAvatarPile(key, deps, keys, size, ring)
		ui.Show(func() bool { return len(keys()) > 3 }, func() {
			ui.Box().Key(key+"-more").Style(
				s.Position(s.Absolute), s.Right(0), s.Bottom(0),
				s.Height(13), s.Padding(0, 3), s.Radius(6.5), s.BorderWidth(1),
				s.Align(s.Center), s.Justify(s.Center),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Card })),
				s.BorderColor(theme.ColorOf(r, ring)),
			).Children(func() {
				ui.Text(func() string {
					if extra := len(keys()) - 3; extra > 0 {
						return "+" + strconv.Itoa(extra)
					}
					return ""
				}).Style(
					s.FontSize(9), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				)
			})
		})
	})
}
