// flight_test.go 验证 PlumeImageFlight 矩形字符串解析覆盖 JSON、短键 JSON、CSV 简写及非法值防御。
package media

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestParseFlightRectStringFormats(t *testing.T) {
	r, rad, ok := parseFlightRectString(`{"x":12,"y":34,"width":120,"height":90,"radius":10}`)
	if !ok || r != (ui.Rect{X: 12, Y: 34, W: 120, H: 90}) || rad != 10 {
		t.Fatalf("解析 el.bounds() JSON 失败：rect=%+v rad=%.1f ok=%v", r, rad, ok)
	}

	r, rad, ok = parseFlightRectString(`{"x":5,"y":6,"w":80,"h":60}`)
	if !ok || r != (ui.Rect{X: 5, Y: 6, W: 80, H: 60}) || rad != 0 {
		t.Fatalf("解析短键 JSON 失败：rect=%+v rad=%.1f ok=%v", r, rad, ok)
	}

	r, rad, ok = parseFlightRectString("20, 40, 160, 120, 14")
	if !ok || r != (ui.Rect{X: 20, Y: 40, W: 160, H: 120}) || rad != 14 {
		t.Fatalf("解析 CSV 矩形失败：rect=%+v rad=%.1f ok=%v", r, rad, ok)
	}

	for _, bad := range []string{"", "   ", "[object Object]", "{bad", "1,2,3", "1,2,x,4"} {
		if _, _, ok := parseFlightRectString(bad); ok {
			t.Fatalf("非法矩形字符串 %q 不应解析成功", bad)
		}
	}
}
