// hex.go 提供十六进制色值规范化、RGB 转 Hex 与亮度自适应对比前景色纯函数。
package theme

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
)

// 默认浅色/深色主题背景与前景色规范 Hex 常量（唯一事实源，供偏好设置、色板推导与外观预设复用）。
const (
	DefaultLightBgHex = "#FFFFFF"
	DefaultLightFgHex = "#262626"
	DefaultDarkBgHex  = "#191919"
	DefaultDarkFgHex  = "#EEEEEE"
)

// CanonicalHex 将 #RGB / #RRGGBB（可省前导 #）规范化为大写 #RRGGBB；无法解析时返回 false。
func CanonicalHex(text string) (string, bool) {
	raw := strings.TrimSpace(text)
	raw = strings.TrimPrefix(raw, "#")
	if len(raw) != 3 && len(raw) != 6 {
		return "", false
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return "", false
		}
	}
	if len(raw) == 3 {
		raw = string([]byte{raw[0], raw[0], raw[1], raw[1], raw[2], raw[2]})
	}
	return "#" + strings.ToUpper(raw), true
}

// ColorToHex 将不透明 style.Color 格式化为大写 #RRGGBB 字符串。
func ColorToHex(col s.Color) string {
	return fmt.Sprintf("#%02X%02X%02X", col.R, col.G, col.B)
}

// ParseHex 解析规范化后的十六进制颜色字符串；非法时返回零值与 false。
func ParseHex(raw string) (s.Color, bool) {
	norm, ok := CanonicalHex(raw)
	if !ok {
		return s.Color{}, false
	}
	return s.Hex(norm), true
}

// ParseHexOr 解析十六进制颜色字符串，若非法则回退为 fallback。
func ParseHexOr(raw string, fallback s.Color) s.Color {
	if col, ok := ParseHex(raw); ok {
		return col
	}
	return fallback
}

// ContrastingHexInk 根据色块相对亮度在深灰与纯白中择优返回可读前景色。
func ContrastingHexInk(hex string) s.Color {
	norm, ok := CanonicalHex(hex)
	if !ok {
		return s.Hex("#1a1c1f")
	}
	v, err := strconv.ParseUint(norm[1:], 16, 32)
	if err != nil {
		return s.Hex("#1a1c1f")
	}
	r := float64((v >> 16) & 0xff)
	g := float64((v >> 8) & 0xff)
	b := float64(v & 0xff)
	lum := (0.2126*r + 0.7152*g + 0.0722*b) / 255.0
	if lum > 0.60 {
		return s.Hex("#1a1c1f")
	}
	return s.Hex("#ffffff")
}
