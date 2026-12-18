// avatar.go 渲染圆形动物头像与 4×4 头像选择浮层。头像图本身已是透明底圆形，不再做裁剪。
package bots

import (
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

// buildAvatarPicker 在 open 为真时弹出 4×4 小动物选择；被其他智能体用了的也能选，只是显示得淡一些。
func buildAvatarPicker(spec avatarPickerSpec) {
	r := theme.Reader()
	keys := spec.deps.AvatarKeys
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
