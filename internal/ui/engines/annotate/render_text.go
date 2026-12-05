// render_text.go 实现标注导出期的纯 Go（零 cgo）CJK 中文、全量 ASCII 与常见符号文本光栅化渲染及智能换行。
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
			// 命中首个可用 CJK 字体即返回，避免重复持有多个大型字体句柄。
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
	lines := wrapTextLines(text, fontSize, max(60.0, it.TextWidth))
	lh := int(math.Round(max(14.0, fontSize*1.35)))
	x0 := int(math.Round(it.Start.X))
	y0 := int(math.Round(it.Start.Y))
	for idx, line := range lines {
		drawRichTextLine(dst, line, x0, y0+idx*lh, fontSize, it.Color)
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
		// 无系统字体命中时的纯 Go 矢量/点阵兜底（支持 ASCII 全符号及非实心方块 CJK 笔画回落）。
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
	// 纯 Go 无系统字体兜底：用与码点绑定的细笔画矢量组合替代固定实心方块 □□。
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
	// 依据码点位特征绘制差异化横竖撇捺笔画，绝不渲染空白实心方块。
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

// font5x7 覆盖数字、英文字母与全部常见 ASCII 标点符号，作为无系统字体时的兜底点阵字库。
var font5x7 = map[rune][7]uint8{
	'0':  {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1':  {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2':  {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3':  {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4':  {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5':  {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6':  {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7':  {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8':  {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9':  {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A':  {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B':  {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C':  {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D':  {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E':  {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F':  {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G':  {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H':  {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I':  {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J':  {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K':  {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L':  {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M':  {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N':  {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O':  {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P':  {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q':  {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R':  {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S':  {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T':  {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U':  {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V':  {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W':  {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X':  {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y':  {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z':  {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	' ':  {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'-':  {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'+':  {0x00, 0x04, 0x04, 0x1F, 0x04, 0x04, 0x00},
	'=':  {0x00, 0x00, 0x1F, 0x00, 0x1F, 0x00, 0x00},
	'_':  {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'.':  {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	',':  {0x00, 0x00, 0x00, 0x00, 0x06, 0x04, 0x08},
	':':  {0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00},
	';':  {0x00, 0x06, 0x06, 0x00, 0x06, 0x04, 0x08},
	'!':  {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
	'?':  {0x0E, 0x11, 0x01, 0x02, 0x04, 0x00, 0x04},
	'/':  {0x01, 0x02, 0x02, 0x04, 0x08, 0x08, 0x10},
	'\\': {0x10, 0x08, 0x08, 0x04, 0x02, 0x02, 0x01},
	'(':  {0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02},
	')':  {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08},
	'[':  {0x0E, 0x08, 0x08, 0x08, 0x08, 0x08, 0x0E},
	']':  {0x0E, 0x02, 0x02, 0x02, 0x02, 0x02, 0x0E},
	'#':  {0x0A, 0x0A, 0x1F, 0x0A, 0x1F, 0x0A, 0x0A},
	'%':  {0x19, 0x1A, 0x02, 0x04, 0x08, 0x0B, 0x13},
	'@':  {0x0E, 0x11, 0x17, 0x15, 0x17, 0x10, 0x0E},
	'*':  {0x00, 0x0A, 0x04, 0x1F, 0x04, 0x0A, 0x00},
	'<':  {0x02, 0x04, 0x08, 0x10, 0x08, 0x04, 0x02},
	'>':  {0x08, 0x04, 0x02, 0x01, 0x02, 0x04, 0x08},
	'"':  {0x0A, 0x0A, 0x00, 0x00, 0x00, 0x00, 0x00},
	'\'': {0x04, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00},
}
