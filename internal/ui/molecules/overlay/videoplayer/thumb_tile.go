// thumb_tile.go 提供与 80×80 / 76×76 图片缩略图视觉完全同构的正方形视频缩略图原语，供用户气泡与工具媒体条共用。
package videoplayer

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// ThumbTileSpec 描述正方形视频缩略图格的尺寸、封面来源、时长与点击交互。
type ThumbTileSpec struct {
	Key      string
	Size     float32
	Label    func() string
	Tooltip  func() string
	Bitmap   func() *ui.Bitmap
	Duration func() time.Duration
	Ref      *ui.Element
	OnClick  func()
}

// ThumbTile 渲染与 Plume 图片缩略图齐平的极简正方形视频缩略图（居中克制播放小圆 + 右下角短时长）。
func ThumbTile(spec ThumbTileSpec) ui.Element {
	pal := theme.Reader()
	dim := spec.Size
	if dim <= 0 {
		dim = 80
	}
	playDim := float32(28)
	playIcon := float32(12)
	durInset := float32(5)
	if dim < 78 {
		playDim = 26
		playIcon = 11
		durInset = 4
	}
	hovered := ui.NewSignal(false)
	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:     spec.Key,
		Label:   spec.Label,
		Tooltip: spec.Tooltip,
		Tone:    primitive.ToneBare,
		Radius:  primitive.RadiusBtn,
		Width:   dim,
		Height:  dim,
		Justify: s.Center,
		Ref:     spec.Ref,
		OnHover: hovered.Set,
		ExtraStyle: []s.Attr{
			s.BorderWidth(1), s.Overflow(s.Clip),
			s.Opacity(func() float32 {
				if hovered.Get() {
					return 0.92
				}
				return 1
			}),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				if hovered.Get() {
					return s.Of(s.Background(cur.Card), s.BorderColor(cur.LineFloat))
				}
				return s.Of(s.Background(cur.Card), s.BorderColor(cur.Line))
			}),
		},
		OnClick: spec.OnClick,
		Children: func(_ primitive.InteractiveState) {
			ui.DynamicOn(func() *ui.Bitmap {
				if spec.Bitmap == nil {
					return nil
				}
				return spec.Bitmap()
			}, func(bmp *ui.Bitmap) {
				if bmp != nil {
					ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
					return
				}
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(icons.Film).Style(
						s.Width(18), s.Height(18),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
				})
			})
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Align(s.Center), s.Justify(s.Center),
			).IgnoreInput(true).Children(func() {
				ui.Box().Style(
					s.Width(playDim), s.Height(playDim), s.Radius(playDim/2),
					s.Align(s.Center), s.Justify(s.Center),
					s.Background(s.RGBA(16, 16, 20, 0.58)),
					s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.22)),
				).Children(func() {
					ui.Icon(icons.Play).Style(s.Width(playIcon), s.Height(playIcon), s.X(1), s.TextColor(s.RGBA(255, 255, 255, 0.96)))
				})
			})
			ui.Show(func() bool { return spec.Duration != nil && spec.Duration() > 0 }, func() {
				ui.Box().Style(
					s.Position(s.Absolute), s.Right(durInset), s.Bottom(durInset),
					s.Padding(1, 4), s.Radius(4),
					s.Background(s.RGBA(14, 14, 18, 0.62)),
				).IgnoreInput(true).Children(func() {
					ui.Text(func() string { return FormatDuration(spec.Duration()) }).Style(
						s.FontSize(10), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"),
						s.TextColor(s.RGBA(255, 255, 255, 0.94)),
					)
				})
			})
		},
	})
}
