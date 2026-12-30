// flatten.go 给透明底的网页截图垫上正文底色，贴到别处或交给模型看时文字才看得清。
package pagekit

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strconv"
	"strings"
)

// FlattenPNG 用给定底色铺满截图的透明部分；解码失败或底色无法识别时原样返回。
func FlattenPNG(raw []byte, page string) []byte {
	bg, ok := parseHex(page)
	if !ok {
		return raw
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return raw
	}
	if op, isOpaque := src.(interface{ Opaque() bool }); isOpaque && op.Opaque() {
		return raw
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	var out bytes.Buffer
	if png.Encode(&out, dst) != nil {
		return raw
	}
	return out.Bytes()
}

func parseHex(v string) (color.NRGBA, bool) {
	hex := strings.TrimPrefix(strings.TrimSpace(v), "#")
	if len(hex) != 6 {
		return color.NRGBA{}, false
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n), A: 255}, true
}
