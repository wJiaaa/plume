// render_text.go 实现标注导出期的纯 Go（零 cgo）CJK 中文与 ASCII 文本光栅化、
// 胶囊圆角背景填充、透明底细白描边与智能换行。
package annotate

import (
	"image"
	"image/color"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

type systemFontSet struct {
	once  sync.Once
	mu    sync.Mutex
	fonts []*opentype.Font
}

var globalSystemFonts systemFontSet

func candidateSystemFontPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/System/Library/Fonts/Hiragino Sans GB.ttc",
			"/System/Library/Fonts/STHeiti Medium.ttc",
			"/System/Library/Fonts/STHeiti Light.ttc",
			"/System/Library/Fonts/PingFang.ttc",
			"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
			"/System/Library/Fonts/Helvetica.ttc",
		}
	case "windows":
		return []string{
			`C:\Windows\Fonts\msyh.ttc`,
			`C:\Windows\Fonts\simhei.ttf`,
			`C:\Windows\Fonts\simsun.ttc`,
			`C:\Windows\Fonts\segoeui.ttf`,
		}
	default:
		return []string{
			"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
			"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc",
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
		}
	}
}

func (s *systemFontSet) load() []*opentype.Font {
	s.once.Do(func() {
		var buf sfnt.Buffer
		for _, p := range candidateSystemFontPaths() {
			f, err := os.Open(p)
			if err != nil {
				continue
			}
			col, err := opentype.ParseCollectionReaderAt(f)
			if err != nil {
				_ = f.Close() // 打开失败或非有效字体集合时关闭句柄
				continue
			}
			picked := false
			for i := 0; i < col.NumFonts(); i++ {
				ft, err := col.Font(i)
				if err != nil {
					continue
				}
				if gid, err := ft.GlyphIndex(&buf, '中'); err == nil && gid != 0 {
					s.fonts = append(s.fonts, ft)
					picked = true
					break
				}
			}
			if !picked && col.NumFonts() > 0 {
				if ft, err := col.Font(0); err == nil {
					s.fonts = append(s.fonts, ft)
					picked = true
				}
			}
			if !picked {
				_ = f.Close()
				continue
			}
			if gid, err := s.fonts[len(s.fonts)-1].GlyphIndex(&buf, '中'); err == nil && gid != 0 {
				break
			}
		}
	})
	return s.fonts
}

func (s *systemFontSet) pickFontForRune(r rune) *opentype.Font {
	fonts := s.load()
	if len(fonts) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var buf sfnt.Buffer
	for _, ft := range fonts {
		if gid, err := ft.GlyphIndex(&buf, r); err == nil && gid != 0 {
			return ft
		}
	}
	return nil
}

func drawTextBox(dst *image.NRGBA, it Item) {
	text := strings.TrimSpace(it.Text)
	if text == "" {
		return
	}
	fontSize := max(10.0, it.FontSize)
	pad := it.TextPadding()
	box := it.Bounds()
	if it.TextBg.A > 0 {
		fillRoundedRect(dst, box, fontSize*0.2, it.TextBg)
	}
	lines := wrapTextLines(text, fontSize, max(24.0, box.W-pad*2))
	lh := int(math.Round(max(14.0, fontSize*1.35)))
	x0 := int(math.Round(box.X + pad))
	y0 := int(math.Round(box.Y + pad))
	halo := color.NRGBA{R: 255, G: 255, B: 255, A: 217}
	haloR := max(1, int(math.Round(fontSize/18.0)))
	for idx, line := range lines {
		ly := y0 + idx*lh
		if it.TextBg.A == 0 {
			// 透明底色画细白描边，避免深色字落在深色桌面上不可读。
			for _, off := range [][2]int{{-haloR, 0}, {haloR, 0}, {0, -haloR}, {0, haloR}} {
				drawRichTextLine(dst, line, x0+off[0], ly+off[1], fontSize, halo)
			}
		}
		drawRichTextLine(dst, line, x0, ly, fontSize, it.Color)
	}
}

func fillRoundedRect(dst *image.NRGBA, r RectF, radius float64, col color.NRGBA) {
	if r.W <= 0 || r.H <= 0 || col.A == 0 {
		return
	}
	rad := min(radius, min(r.W, r.H)/2)
	minX := int(math.Floor(r.X))
	maxX := int(math.Ceil(r.X + r.W))
	minY := int(math.Floor(r.Y))
	maxY := int(math.Ceil(r.Y + r.H))
	for y := minY; y < maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x < maxX; x++ {
			px := float64(x) + 0.5
			cx := min(max(px, r.X+rad), r.X+r.W-rad)
			cy := min(max(py, r.Y+rad), r.Y+r.H-rad)
			d := math.Hypot(px-cx, py-cy)
			if cov := rad + 0.5 - d; cov > 0 {
				blendPixel(dst, x, y, col, cov)
			}
		}
	}
}

func drawCenteredStepLabel(dst *image.NRGBA, label string, cx, cy, fontSize float64, col color.NRGBA) {
	if drawTextCenteredWithOpenType(dst, label, cx, cy, fontSize, col) {
		return
	}
	scale := max(1, int(math.Round(fontSize/9.0)))
	tw := len(label)*6*scale - scale
	th := 7 * scale
	drawFallbackTextLine(dst, label, int(math.Round(cx))-tw/2, int(math.Round(cy))-th/2, scale, col)
}

func drawTextCenteredWithOpenType(dst *image.NRGBA, text string, cx, cy, fontSize float64, col color.NRGBA) bool {
	if text == "" {
		return true
	}
	ft := globalSystemFonts.pickFontForRune([]rune(text)[0])
	if ft == nil {
		return false
	}
	globalSystemFonts.mu.Lock()
	defer globalSystemFonts.mu.Unlock()
	face, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: fontSize, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return false
	}
	defer func() { _ = face.Close() }() // 释放字形渲染 face 资源
	adv := font.MeasureString(face, text)
	met := face.Metrics()
	ascent := float64(met.Ascent) / 64.0
	descent := float64(met.Descent) / 64.0
	w := float64(adv) / 64.0
	x := int(math.Round(cx - w/2))
	baselineY := int(math.Round(cy + (ascent-descent)/2))
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(col),
		Face: face,
		Dot:  fixed.P(x, baselineY),
	}
	d.DrawString(text)
	return true
}

func drawRichTextLine(dst *image.NRGBA, line string, x, y int, fontSize float64, col color.NRGBA) {
	if line == "" {
		return
	}
	scale := max(1, int(math.Round(fontSize/8.0)))
	faces := map[*opentype.Font]font.Face{}
	defer func() {
		for _, fc := range faces {
			_ = fc.Close() // 统一释放本行创建的临时 face
		}
	}()

	globalSystemFonts.mu.Lock()
	defer globalSystemFonts.mu.Unlock()
	var buf sfnt.Buffer
	fonts := globalSystemFonts.load()
	curX := fixed.I(x)
	baselineY := fixed.I(y + int(math.Round(fontSize*0.88)))
	srcUniform := image.NewUniform(col)

	for _, r := range line {
		if r == ' ' {
			curX += fixed.Int26_6(math.Round(fontSize * 0.34 * 64))
			continue
		}
		var matched *opentype.Font
		for _, ft := range fonts {
			if gid, err := ft.GlyphIndex(&buf, r); err == nil && gid != 0 {
				matched = ft
				break
			}
		}
		if matched != nil {
			fc, ok := faces[matched]
			if !ok {
				var err error
				fc, err = opentype.NewFace(matched, &opentype.FaceOptions{Size: fontSize, DPI: 72, Hinting: font.HintingNone})
				if err == nil {
					faces[matched] = fc
				}
			}
			if fc != nil {
				d := &font.Drawer{Dst: dst, Src: srcUniform, Face: fc, Dot: fixed.Point26_6{X: curX, Y: baselineY}}
				d.DrawString(string(r))
				curX = d.Dot.X
				continue
			}
		}
		advPx := drawFallbackRune(dst, r, curX.Round(), y, scale, fontSize, col)
		curX += fixed.I(advPx)
	}
}

func wrapTextLines(text string, fontSize, width float64) []string {
	if text == "" {
		return []string{""}
	}
	narrowW := max(5.0, fontSize*0.58)
	wideW := max(10.0, fontSize*1.02)
	maxW := max(wideW, width)
	var out []string
	for _, para := range strings.Split(text, "\n") {
		runes := []rune(para)
		if len(runes) == 0 {
			out = append(out, "")
			continue
		}
		var line []rune
		curW := 0.0
		for _, r := range runes {
			rw := narrowW
			if isWideRune(r) {
				rw = wideW
			}
			if len(line) > 0 && curW+rw > maxW {
				out = append(out, string(line))
				line = line[:0]
				curW = 0
			}
			line = append(line, r)
			curW += rw
		}
		if len(line) > 0 {
			out = append(out, string(line))
		}
	}
	return out
}

func isWideRune(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) || r >= 0x3000
}

func drawFallbackTextLine(dst *image.NRGBA, text string, x, y, scale int, col color.NRGBA) {
	cx := x
	fs := float64(scale) * 8.0
	for _, r := range text {
		cx += drawFallbackRune(dst, r, cx, y, scale, fs, col)
	}
}

func drawFallbackRune(dst *image.NRGBA, r rune, x, y, scale int, fontSize float64, col color.NRGBA) int {
	if glyph, ok := font5x7[unicode.ToUpper(r)]; ok {
		for row := range 7 {
			bits := glyph[row]
			for colIdx := range 5 {
				if bits&(1<<uint(4-colIdx)) == 0 {
					continue
				}
				for sy := range scale {
					for sx := range scale {
						blendPixel(dst, x+colIdx*scale+sx, y+row*scale+sy, col, 1.0)
					}
				}
			}
		}
		return 6 * scale
	}
	cell := max(8.0, fontSize*0.85)
	sw := max(1.0, cell/10.0)
	drawVectorFallbackGlyph(dst, r, float64(x), float64(y), cell, sw, col)
	return int(math.Ceil(cell + max(2.0, fontSize*0.14)))
}

func drawVectorFallbackGlyph(dst *image.NRGBA, r rune, x, y, cell, sw float64, col color.NRGBA) {
	h := uint32(r) * 2654435761
	pad := cell * 0.12
	x0, x1 := x+pad, x+cell-pad
	y0, y1 := y+pad, y+cell-pad
	xm, ym := (x0+x1)/2, (y0+y1)/2
	drawCapsule(dst, Point{x0, y0 + cell*0.18}, Point{x1, y0 + cell*0.18}, sw/2, col)
	if h&1 != 0 {
		drawCapsule(dst, Point{xm, y0}, Point{xm, y1}, sw/2, col)
	} else {
		drawCapsule(dst, Point{x0 + cell*0.18, y0}, Point{x0 + cell*0.18, y1}, sw/2, col)
	}
	if h&2 != 0 {
		drawCapsule(dst, Point{x0, ym}, Point{x1, ym}, sw/2, col)
	}
	if h&4 != 0 {
		drawCapsule(dst, Point{xm, ym}, Point{x0, y1}, sw/2, col)
	} else {
		drawCapsule(dst, Point{xm, ym}, Point{x1, y1}, sw/2, col)
	}
	if h&8 != 0 {
		drawCapsule(dst, Point{x0, y1 - cell*0.12}, Point{x1, y1 - cell*0.12}, sw/2, col)
	}
}
