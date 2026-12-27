// welcome_logo.go 从内嵌 Plume 双瓣羽毛品牌 Logo 生成明/暗双主题位图：平时是柔灰渐变，首次启动被狐狸染色后是柔和的原色。
package running

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/assets"
	"plume/internal/ui/tokens/theme"
)

var (
	welcomeLogoOnce  sync.Once
	welcomeLogoLight *ui.Bitmap
	welcomeLogoDark  *ui.Bitmap

	welcomeColorLogoOnce  sync.Once
	welcomeColorLogoLight *ui.Bitmap
	welcomeColorLogoDark  *ui.Bitmap
)

// WelcomeColorLogo 返回染回颜色后的首页羽毛位图，供开场动画与首页使用同一张图；首次调用才生成。
func WelcomeColorLogo(dark bool) *ui.Bitmap {
	welcomeColorLogoOnce.Do(func() {
		src, err := png.Decode(bytes.NewReader(assets.BrandLogoPNG()))
		if err != nil {
			return
		}
		welcomeColorLogoLight = softenColorLogo(src, false)
		welcomeColorLogoDark = softenColorLogo(src, true)
	})
	if dark {
		return welcomeColorLogoDark
	}
	return welcomeColorLogoLight
}

// softenColorLogo 保留标志原来的蓝紫配色，但降低饱和度并向柔和的灰紫靠拢，让它不比问候语更抢眼。
func softenColorLogo(src image.Image, dark bool) *ui.Bitmap {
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
	return encodeLogoBitmap(dst)
}

func welcomeLogoBitmaps() (light, dark *ui.Bitmap) {
	welcomeLogoOnce.Do(func() {
		src, err := png.Decode(bytes.NewReader(assets.BrandLogoPNG()))
		if err != nil {
			return
		}
		welcomeLogoLight = decodeTintedLogo(src, false)
		welcomeLogoDark = decodeTintedLogo(src, true)
	})
	return welcomeLogoLight, welcomeLogoDark
}

// decodeTintedLogo 保留 Plume 双瓣羽毛抗锯齿轮廓与双瓣明暗层次，渲染为顶部柔和清晰、底部轻盈渐隐的哑光灰阶渐变。
func decodeTintedLogo(src image.Image, dark bool) *ui.Bitmap {
	b := src.Bounds()
	minY, maxY := b.Max.Y, b.Min.Y
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := src.At(x, y).RGBA()
			if a > 0x0400 {
				minY = min(minY, y)
				maxY = max(maxY, y)
			}
		}
	}
	if minY >= maxY {
		minY, maxY = b.Min.Y, b.Max.Y-1
	}
	spanY := float64(max(1, maxY-minY))

	// 顶部清晰柔灰、底部轻盈渐隐，复刻极简高阶工作台欢迎页的哑光压印质感。
	topR, topG, topB := 172.0, 176.0, 184.0
	botR, botG, botB := 228.0, 231.0, 236.0
	alphaTop, alphaBot, lumaWeight := 0.94, 0.38, 20.0
	if dark {
		topR, topG, topB = 176.0, 182.0, 194.0
		botR, botG, botB = 92.0, 98.0, 108.0
		alphaTop, alphaBot, lumaWeight = 0.94, 0.40, 20.0
	}

	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		ty := math.Min(1, math.Max(0, float64(y-minY)/spanY))
		gradT := math.Pow(ty, 1.05)
		baseR := topR + (botR-topR)*gradT
		baseG := topG + (botG-topG)*gradT
		baseB := topB + (botB-topB)*gradT
		alphaMul := alphaTop + (alphaBot-alphaTop)*math.Pow(ty, 1.2)

		for x := b.Min.X; x < b.Max.X; x++ {
			r16, g16, b16, a16 := src.At(x, y).RGBA()
			if a16 == 0 {
				continue
			}
			// 还原非预乘亮度，保留双瓣羽毛上下片之间细微的立体层次。
			fa := float64(a16)
			luma := 0.299*(float64(r16)/fa) + 0.587*(float64(g16)/fa) + 0.114*(float64(b16)/fa)
			shade := (luma - 0.55) * lumaWeight
			outA := clampByte((fa / 65535.0) * alphaMul * 255.0)
			if outA == 0 {
				continue
			}
			dst.SetNRGBA(x-b.Min.X, y-b.Min.Y, color.NRGBA{
				R: clampByte(baseR + shade),
				G: clampByte(baseG + shade),
				B: clampByte(baseB + shade),
				A: outA,
			})
		}
	}

	return encodeLogoBitmap(dst)
}

func encodeLogoBitmap(img image.Image) *ui.Bitmap {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	bmp, err := ui.DecodeBitmap(buf.Bytes())
	if err != nil {
		return nil
	}
	return bmp
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func (a *view) buildWelcomeBrandMark(cp *state.ChatPane, size func() s.Length) {
	lightBmp, darkBmp := welcomeLogoBitmaps()
	target := cp
	if target == nil {
		target = a.app.ActivePane()
	}
	painted := ui.NewMemo(func() bool {
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		win := a.app.WindowForPane(target)
		return win != nil && win.IntroLogoPainted
	})
	source := func(gray *ui.Bitmap, dark bool) func() ui.ImageSource {
		return func() ui.ImageSource {
			if painted.Get() {
				if bmp := WelcomeColorLogo(dark); bmp != nil {
					return bmp
				}
			}
			return gray
		}
	}
	pal := theme.Reader()
	mark := ui.Box().Key(paneScopedKey(cp, "welcome-brand-logo")).Style(
		s.Width(size), s.Height(size), s.NoShrink(true),
	).Label("Plume Logo")
	mark.Children(func() {
		if lightBmp == nil || darkBmp == nil {
			return
		}
		layer := func(name string, src func() ui.ImageSource, alpha func() float32) {
			ui.Image(src).Key(paneScopedKey(cp, name)).Style(
				s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), ui.LiveOpacity(alpha),
			)
		}
		layer("welcome-logo-light", source(lightBmp, false), func() float32 { return 1 - pal.Get().DarkMix })
		layer("welcome-logo-dark", source(darkBmp, true), func() float32 { return pal.Get().DarkMix })
	})
	if ps := a.app.PaneScopeFor(target); ps != nil {
		ps.WelcomeLogoEl = mark
		ui.OnCleanup(func() {
			if ps.WelcomeLogoEl == mark {
				ps.WelcomeLogoEl = ui.Element{}
			}
		})
	}
}
