// welcome_logo_color.go 生成首次启动被狐狸染回颜色后的首页羽毛：保留标志原来的蓝紫配色，但比问候语更安静。
package running

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/assets"
)

type welcomePaintedLogo struct {
	whole  [2]*ui.Bitmap
	blades welcomeLogoAssets
}

// 只有播放过开场才会用到彩色羽毛，所以首次用到时才生成。
var loadWelcomePaintedLogo = sync.OnceValue(func() welcomePaintedLogo {
	src, err := png.Decode(bytes.NewReader(assets.BrandLogoPNG()))
	if err != nil {
		return welcomePaintedLogo{}
	}
	return buildWelcomePaintedLogo(src, welcomeLogoBitmaps())
})

// WelcomeColorLogo 返回染回颜色后的整片羽毛，供开场动画落地时与首页对齐。
func WelcomeColorLogo(dark bool) *ui.Bitmap {
	whole := loadWelcomePaintedLogo().whole
	if dark {
		return whole[1]
	}
	return whole[0]
}

func welcomePaintedLogoBitmaps() welcomeLogoAssets { return loadWelcomePaintedLogo().blades }

func buildWelcomePaintedLogo(src image.Image, gray welcomeLogoAssets) welcomePaintedLogo {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	alpha8 := make([]uint8, w*h)
	for y := range h {
		for x := range w {
			_, _, _, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			alpha8[y*w+x] = uint8(a >> 8)
		}
	}
	labels := segmentFeatherBlades(alpha8, w, h)
	light, dark := softenColorLogo(src, false), softenColorLogo(src, true)
	blade := func(want uint8, color *ui.Bitmap) welcomeBladeBitmaps {
		return welcomeBladeBitmaps{
			light: ui.NewBitmap(downsampleLogo2x(keepBlade(light, labels, want))),
			dark:  ui.NewBitmap(downsampleLogo2x(keepBlade(dark, labels, want))),
			color: color,
		}
	}
	return welcomePaintedLogo{
		whole:  [2]*ui.Bitmap{ui.NewBitmap(downsampleLogo2x(light)), ui.NewBitmap(downsampleLogo2x(dark))},
		blades: welcomeLogoAssets{upper: blade(1, gray.upper.color), lower: blade(2, gray.lower.color)},
	}
}

func keepBlade(src *image.NRGBA, labels []uint8, want uint8) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(b)
	for i, label := range labels {
		if label == want {
			copy(dst.Pix[i*4:i*4+4], src.Pix[i*4:i*4+4])
		}
	}
	return dst
}

// softenColorLogo 保留标志原来的蓝紫配色，但降低饱和度并向柔和的灰紫靠拢，让它不比问候语更抢眼。
func softenColorLogo(src image.Image, dark bool) *image.NRGBA {
	const saturation, blend, opacity = 0.88, 0.35, 0.86
	pivot := [3]float64{176, 170, 210}
	if dark {
		pivot = [3]float64{150, 144, 190}
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			if c.A == 0 {
				continue
			}
			luma := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
			soften := func(v uint8, target float64) uint8 {
				return clampByte((luma+(float64(v)-luma)*saturation)*(1-blend) + target*blend)
			}
			dst.SetNRGBA(x-b.Min.X, y-b.Min.Y, color.NRGBA{
				R: soften(c.R, pivot[0]),
				G: soften(c.G, pivot[1]),
				B: soften(c.B, pivot[2]),
				A: clampByte(float64(c.A) * opacity),
			})
		}
	}
	return dst
}
