// welcome_logo.go 将内嵌 Plume 双瓣羽毛品牌 Logo 拆分为上下独立羽瓣位图，并以单通 Kage 着色器渲染落羽入场与悬停偏光微动效；
// 平时是柔灰渐变，首次启动被狐狸染色后换成柔和的原色。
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
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/assets"
	"plume/internal/ui/tokens/theme"
)

type welcomeBladeBitmaps struct {
	light *ui.Bitmap
	dark  *ui.Bitmap
	color *ui.Bitmap
}

type welcomeLogoAssets struct {
	upper welcomeBladeBitmaps
	lower welcomeBladeBitmaps
}

var (
	welcomeLogoOnce   sync.Once
	welcomeLogoCached welcomeLogoAssets
)

// welcomeBladeShader 在单次 GPU/软件片段着色内完成单瓣羽毛的羽根旋转缩放、明暗哑光连续插值（DarkMix）、
// 光标偏光虹彩珠光及斜向高光掠过，避免每帧离屏光栅化并保持轮廓外零光晕溢色。
var welcomeBladeShader = shader.MustCompile(`package main

var LogoRect vec4
var Pivot vec2
var Pose vec4
var Light vec4
var Effects vec4

func Fragment(dst vec4, pos vec2) vec4 {
	logoW := max(LogoRect.z, 1.0)
	logoH := max(LogoRect.w, 1.0)
	uv := vec2((pos.x-LogoRect.x)/logoW, (pos.y-LogoRect.y)/logoH)

	q := (uv - Pivot - Pose.xy) * Pose.w
	c := cos(-Pose.z)
	sn := sin(-Pose.z)
	srcUV := vec2(c*q.x-sn*q.y, sn*q.x+c*q.y) + Pivot
	if srcUV.x <= 0.0 || srcUV.x >= 1.0 || srcUV.y <= 0.0 || srcUV.y >= 1.0 {
		return vec4(0.0)
	}

	light := image0Sample(srcUV * image0Size())
	dark := image1Sample(srcUV * image1Size())
	matte := mix(light, dark, Light.z)
	if matte.a <= 0.001 {
		return vec4(0.0)
	}

	rgb := matte.rgb
	dist := length(srcUV - Light.xy)

	if Effects.x > 0.001 {
		irid := image2Sample(srcUV * image2Size())
		if irid.a > 0.001 {
			iridMatched := (irid.rgb / irid.a) * matte.a
			spot := mix(0.16, 1.0, 1.0-smoothstep(0.05, 0.72, dist))
			tintW := clamp(Effects.x*spot, 0.0, 0.85)
			rgb = mix(rgb, iridMatched, tintW)
		}
	}

	if Effects.w > 0.001 {
		liftTarget := mix(vec3(0.16, 0.20, 0.28)*matte.a, vec3(matte.a), Light.z)
		liftW := clamp(Effects.w*mix(0.55, 1.0, Light.z), 0.0, 0.35)
		rgb = mix(rgb, liftTarget, liftW)

		gleam := (1.0 - smoothstep(0.02, 0.55, dist)) * Effects.w * mix(2.2, 1.35, Light.z)
		rgb = mix(rgb, vec3(matte.a), clamp(gleam, 0.0, 0.35))
	}

	if Effects.z > 0.001 {
		diag := (srcUV.x + (1.0 - srcUV.y)) * 0.5
		band := 1.0 - smoothstep(0.0, 0.24, abs(diag-Effects.y))
		band = band * band
		sheenW := clamp(band*Effects.z*mix(0.46, 0.24, Light.z), 0.0, 0.65)
		rgb = mix(rgb, vec3(0.95, 0.97, 1.0)*matte.a, sheenW)
	}

	return vec4(rgb, matte.a) * Light.w
}
`)

var (
	welcomeLogoRectVar = welcomeBladeShader.Uniform("LogoRect")
	welcomePivotVar    = welcomeBladeShader.Uniform("Pivot")
	welcomePoseVar     = welcomeBladeShader.Uniform("Pose")
	welcomeLightVar    = welcomeBladeShader.Uniform("Light")
	welcomeEffectsVar  = welcomeBladeShader.Uniform("Effects")
)

func welcomeLogoBitmaps() welcomeLogoAssets {
	welcomeLogoOnce.Do(func() {
		src, err := png.Decode(bytes.NewReader(assets.BrandLogoPNG()))
		if err != nil {
			return
		}
		welcomeLogoCached = buildWelcomeLogoAssets(src)
	})
	return welcomeLogoCached
}

// buildWelcomeLogoAssets 按不透明主体连通域将双瓣羽毛无损拆为上/下两瓣（1=上瓣，2=下瓣），
// 并为每瓣生成浅色哑光、深色哑光与原彩珠光三张 2× 下采样高分位图。
func buildWelcomeLogoAssets(src image.Image) welcomeLogoAssets {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return welcomeLogoAssets{}
	}

	minY, maxY := b.Max.Y, b.Min.Y
	alpha8 := make([]uint8, w*h)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := (y - b.Min.Y) * w
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := src.At(x, y).RGBA()
			alpha8[row+(x-b.Min.X)] = uint8(a >> 8)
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

	labels := segmentFeatherBlades(alpha8, w, h)
	makeBlade := func(want uint8) welcomeBladeBitmaps {
		return welcomeBladeBitmaps{
			light: ui.NewBitmap(encodeMatteBladeImage(src, labels, want, minY, spanY, false)),
			dark:  ui.NewBitmap(encodeMatteBladeImage(src, labels, want, minY, spanY, true)),
			color: ui.NewBitmap(encodeColorBladeImage(src, labels, want, minY, spanY)),
		}
	}
	return welcomeLogoAssets{
		upper: makeBlade(1),
		lower: makeBlade(2),
	}
}

type featherComponent struct {
	id   uint8
	sumY float64
	cnt  int
}

// segmentFeatherBlades 先对 alpha > 48 的主体像素做连通域提取出上下两瓣，再以多源 BFS 将抗锯齿与柔影边缘
// 就近归属至对应羽瓣；若未来资产不再分离为双瓣，则安全回退将全部像素归入上瓣，确保永不丢图。
func segmentFeatherBlades(alpha8 []uint8, w, h int) []uint8 {
	label, infos := extractFeatherComponents(alpha8, w, h)
	if len(infos) < 2 {
		for i, a := range alpha8 {
			if a > 0 {
				label[i] = 1
			}
		}
		return label
	}

	upperID, lowerID := pickUpperAndLowerComponents(infos)
	expandFeatherEdges(label, alpha8, w, h, upperID, lowerID)
	return label
}

func extractFeatherComponents(alpha8 []uint8, w, h int) ([]uint8, []featherComponent) {
	label := make([]uint8, w*h)
	queue := make([]int, 0, w*h/2)
	var infos []featherComponent
	var compID uint8

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := y*w + x
			if alpha8[idx] <= 48 || label[idx] != 0 {
				continue
			}
			compID++
			info := floodFeatherComponent(alpha8, label, &queue, w, h, idx, compID)
			if info.cnt > 500 {
				infos = append(infos, info)
			} else {
				for _, cur := range queue {
					label[cur] = 0
				}
			}
		}
	}
	return label, infos
}

func floodFeatherComponent(
	alpha8, label []uint8,
	queue *[]int,
	w, h, start int,
	compID uint8,
) featherComponent {
	label[start] = compID
	q := append((*queue)[:0], start)
	info := featherComponent{id: compID}
	for head := 0; head < len(q); head++ {
		cur := q[head]
		cy, cx := cur/w, cur%w
		info.sumY += float64(cy)
		info.cnt++
		for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			ny, nx := cy+d[0], cx+d[1]
			if ny < 0 || ny >= h || nx < 0 || nx >= w {
				continue
			}
			nidx := ny*w + nx
			if alpha8[nidx] > 48 && label[nidx] == 0 {
				label[nidx] = compID
				q = append(q, nidx)
			}
		}
	}
	*queue = q
	return info
}

func pickUpperAndLowerComponents(infos []featherComponent) (upperID, lowerID uint8) {
	first, second := infos[0], infos[1]
	for _, info := range infos[2:] {
		if info.cnt > first.cnt {
			second, first = first, info
		} else if info.cnt > second.cnt {
			second = info
		}
	}
	if first.sumY/float64(first.cnt) > second.sumY/float64(second.cnt) {
		return second.id, first.id
	}
	return first.id, second.id
}

func expandFeatherEdges(label, alpha8 []uint8, w, h int, upperID, lowerID uint8) {
	queue := make([]int, 0, w*h/2)
	for i, lbl := range label {
		switch lbl {
		case upperID:
			label[i] = 1
			queue = append(queue, i)
		case lowerID:
			label[i] = 2
			queue = append(queue, i)
		default:
			label[i] = 0
		}
	}
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		cy, cx := cur/w, cur%w
		lbl := label[cur]
		for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			ny, nx := cy+d[0], cx+d[1]
			if ny < 0 || ny >= h || nx < 0 || nx >= w {
				continue
			}
			nidx := ny*w + nx
			if label[nidx] == 0 && alpha8[nidx] > 0 {
				label[nidx] = lbl
				queue = append(queue, nidx)
			}
		}
	}
}

func encodeMatteBladeImage(src image.Image, labels []uint8, want uint8, minY int, spanY float64, dark bool) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()

	// 顶部清晰柔灰、底部轻盈渐隐，保持欢迎页哑光压印质感。
	topR, topG, topB := 172.0, 176.0, 184.0
	botR, botG, botB := 228.0, 231.0, 236.0
	alphaTop, alphaBot, lumaWeight := 0.94, 0.38, 20.0
	if dark {
		topR, topG, topB = 176.0, 182.0, 194.0
		botR, botG, botB = 92.0, 98.0, 108.0
		alphaTop, alphaBot, lumaWeight = 0.94, 0.40, 20.0
	}

	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		ty := math.Min(1, math.Max(0, float64(y-minY)/spanY))
		gradT := math.Pow(ty, 1.05)
		baseR := topR + (botR-topR)*gradT
		baseG := topG + (botG-topG)*gradT
		baseB := topB + (botB-topB)*gradT
		alphaMul := alphaTop + (alphaBot-alphaTop)*math.Pow(ty, 1.2)
		row := (y - b.Min.Y) * w

		for x := b.Min.X; x < b.Max.X; x++ {
			if labels[row+(x-b.Min.X)] != want {
				continue
			}
			r16, g16, b16, a16 := src.At(x, y).RGBA()
			if a16 == 0 {
				continue
			}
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
	return downsampleLogo2x(dst)
}

func encodeColorBladeImage(src image.Image, labels []uint8, want uint8, minY int, spanY float64) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		ty := math.Min(1, math.Max(0, float64(y-minY)/spanY))
		alphaMul := 0.96 + (0.62-0.96)*math.Pow(ty, 1.2)
		row := (y - b.Min.Y) * w
		for x := b.Min.X; x < b.Max.X; x++ {
			if labels[row+(x-b.Min.X)] != want {
				continue
			}
			r16, g16, b16, a16 := src.At(x, y).RGBA()
			if a16 == 0 {
				continue
			}
			fa := float64(a16)
			outA := clampByte((fa / 65535.0) * alphaMul * 255.0)
			if outA == 0 {
				continue
			}
			dst.SetNRGBA(x-b.Min.X, y-b.Min.Y, color.NRGBA{
				R: clampByte((float64(r16) / fa) * 255.0),
				G: clampByte((float64(g16) / fa) * 255.0),
				B: clampByte((float64(b16) / fa) * 255.0),
				A: outA,
			})
		}
	}
	return downsampleLogo2x(dst)
}

func downsampleLogo2x(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	if b.Dx() < 4 || b.Dy() < 4 {
		return src
	}
	nw, nh := b.Dx()/2, b.Dy()/2
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		for x := 0; x < nw; x++ {
			var sr, sg, sb, sa float64
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					px := src.NRGBAAt(x*2+dx, y*2+dy)
					fa := float64(px.A) / 255.0
					sr += float64(px.R) * fa
					sg += float64(px.G) * fa
					sb += float64(px.B) * fa
					sa += fa
				}
			}
			if sa <= 0.0001 {
				continue
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: clampByte(sr / sa),
				G: clampByte(sg / sa),
				B: clampByte(sb / sa),
				A: clampByte((sa / 4.0) * 255.0),
			})
		}
	}
	return dst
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

type welcomeBrandMarkSpec struct {
	Pane         *pane.ChatPane
	Size         func() s.Length
	PlayEntrance bool
	ReadReduced  func() bool
	// Painted 响应式读取羽毛是否已被首次启动的狐狸染回颜色，为空时始终是柔灰。
	Painted func() bool
}

func buildWelcomeBrandMark(spec welcomeBrandMarkSpec) ui.Element {
	c := ui.Current()
	pal := theme.Reader()
	blades := welcomeLogoBitmaps()

	isReduced := func() bool {
		return (spec.ReadReduced != nil && ui.Untrack(spec.ReadReduced)) || theme.Peek().Reduced
	}

	mot := newWelcomeLogoMotion(welcomeLogoInitSpec{
		Now:          c.Now(),
		PlayEntrance: spec.PlayEntrance,
		Reduced:      isReduced(),
	})

	box := ui.Box().Key(paneScopedKey(spec.Pane, "welcome-brand-logo")).Style(
		s.Width(spec.Size), s.Height(spec.Size), s.NoShrink(true),
	).Label("Plume Logo")
	theme.RepaintOn(box, pal)

	boxSize := box.Size()
	lastFrame, needStart := mot.step(c.Now(), welcomeLogoRefSize, isReduced())

	// 因为 MyGo ui.OnFrame 在回调返回 false 后会停钟回 0fps，所以仅在入场、悬停或点击轻弹期间
	// 启动帧循环，并在弹簧与偏光包络收敛后自然停帧，保持静息态零 GPU 重绘。
	loop := ui.OnFrame(func(f ui.Frame) bool {
		w := ui.Untrack(boxSize.Get).Width
		if w <= 0 {
			w = welcomeLogoRefSize
		}
		frame, active := mot.step(f.Now, w, isReduced())
		lastFrame = frame
		box.Repaint()
		return active
	})
	if !needStart {
		loop.Stop()
	}
	ui.OnCleanup(loop.Stop)

	wake := func() {
		if !loop.Running() {
			loop.Start()
		}
		box.Repaint()
	}

	box.OnHover(func(in bool) {
		red := isReduced()
		if mot.setHovered(in, red) {
			wake()
			return
		}
		if red {
			lastFrame, _ = mot.step(c.Now(), welcomeLogoRefSize, true)
			box.Repaint()
		}
	})

	box.OnPointerMove(func(x, y float32) {
		sz := ui.Untrack(boxSize.Get)
		if mot.setPointer(x, y, sz.Width, sz.Height, isReduced()) {
			wake()
		}
	})

	box.OnClick(func() {
		if mot.triggerClickFlick(c.Now(), isReduced()) {
			wake()
		}
	})

	if spec.Painted != nil {
		ui.Watch(spec.Painted, func(painted, _ bool) {
			blades = welcomeLogoBitmaps()
			if painted {
				blades = welcomePaintedLogoBitmaps()
			}
			box.Repaint()
		})
	}

	lowerVals := welcomeBladeShader.NewValues()
	upperVals := welcomeBladeShader.NewValues()

	// Draw 回调严格禁止订阅信号，仅读取 pal.Peek() 与主线程帧循环缓存的 lastFrame。
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 || blades.upper.dark == nil {
			return
		}
		darkMix := pal.Peek().DarkMix
		pad := max(float32(10), r.W*0.30)
		quad := ui.Rect{X: r.X - pad, Y: r.Y - pad, W: r.W + pad*2, H: r.H + pad*2}

		if blades.lower.dark != nil {
			paintWelcomeBlade(p, welcomeBladeDrawArgs{
				quad:        quad,
				pad:         pad,
				logoW:       r.W,
				logoH:       r.H,
				bitmaps:     blades.lower,
				values:      lowerVals,
				pivotX:      welcomePivotLowerX,
				pivotY:      welcomePivotLowerY,
				pose:        lastFrame.lower,
				lightX:      lastFrame.lightX,
				lightY:      lastFrame.lightY,
				darkMix:     darkMix,
				lusterAlpha: lastFrame.lusterAlpha * 0.95,
				sheenPos:    lastFrame.sheenPos + 0.06,
				sheenAlpha:  lastFrame.sheenAlpha * 0.85,
				hoverGlow:   lastFrame.hoverGlow * 0.75,
			})
		}
		paintWelcomeBlade(p, welcomeBladeDrawArgs{
			quad:        quad,
			pad:         pad,
			logoW:       r.W,
			logoH:       r.H,
			bitmaps:     blades.upper,
			values:      upperVals,
			pivotX:      welcomePivotUpperX,
			pivotY:      welcomePivotUpperY,
			pose:        lastFrame.upper,
			lightX:      lastFrame.lightX,
			lightY:      lastFrame.lightY,
			darkMix:     darkMix,
			lusterAlpha: lastFrame.lusterAlpha,
			sheenPos:    lastFrame.sheenPos,
			sheenAlpha:  lastFrame.sheenAlpha,
			hoverGlow:   lastFrame.hoverGlow,
		})
	})
	return box
}

type welcomeBladeDrawArgs struct {
	quad        ui.Rect
	pad         float32
	logoW       float32
	logoH       float32
	bitmaps     welcomeBladeBitmaps
	values      *shader.Values
	pivotX      float32
	pivotY      float32
	pose        welcomeBladePose
	lightX      float32
	lightY      float32
	darkMix     float32
	lusterAlpha float32
	sheenPos    float32
	sheenAlpha  float32
	hoverGlow   float32
}

func paintWelcomeBlade(p *ui.Painter, args welcomeBladeDrawArgs) {
	if args.pose.alpha <= 0.004 || args.bitmaps.light == nil || args.bitmaps.dark == nil {
		return
	}
	args.values.Vec4(welcomeLogoRectVar, args.pad, args.pad, args.logoW, args.logoH).
		Vec2(welcomePivotVar, args.pivotX, args.pivotY).
		Vec4(welcomePoseVar, args.pose.dxNorm, args.pose.dyNorm, args.pose.rotRad, args.pose.invScale).
		Vec4(welcomeLightVar, args.lightX, args.lightY, args.darkMix, args.pose.alpha).
		Vec4(welcomeEffectsVar, args.lusterAlpha, args.sheenPos, args.sheenAlpha, args.hoverGlow)

	welcomeBladeShader.Draw(p, args.quad, shader.Options{
		Values: args.values,
		Images: [4]*ui.Bitmap{args.bitmaps.light, args.bitmaps.dark, args.bitmaps.color},
	})
}
