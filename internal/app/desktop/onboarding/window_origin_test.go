// window_origin_test.go 验证启动位置的读取、默认多屏居中计算，以及只纠正系统推移、不干涉用户摆放。
package onboarding

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo"
)

func TestParseSavedWindowOrigin(t *testing.T) {
	raw := []byte(`{"main":{"x":115,"y":114,"width":1240,"height":760},"max":{"x":0,"y":33,"width":1470,"height":923,"maximized":true},"bad":{"x":5,"y":5}}`)
	if got, ok := parseSavedWindowOrigin(raw, "main"); !ok || got != (mygo.Point{X: 115, Y: 114}) {
		t.Fatalf("读取保存位置 = %v %v", got, ok)
	}
	for _, key := range []string{"max", "bad", "none"} {
		if got, ok := parseSavedWindowOrigin(raw, key); ok {
			t.Fatalf("%s 不应给出位置，得到 %v", key, got)
		}
	}
	if _, ok := parseSavedWindowOrigin([]byte("{"), "main"); ok {
		t.Fatal("损坏的状态文件不应给出位置")
	}
}

func TestPushedAsideOnlyMatchesHorizontalShift(t *testing.T) {
	want := mygo.Point{X: 115, Y: 114}
	for _, c := range []struct {
		cur  mygo.Point
		want bool
	}{
		{mygo.Point{X: 209, Y: 114}, true},
		{want, false},
		{mygo.Point{X: 40, Y: 114}, false},
		{mygo.Point{X: 209, Y: 200}, false},
	} {
		if got := pushedAside(c.cur, want); got != c.want {
			t.Fatalf("%v 判定为 %v", c.cur, got)
		}
	}
}

func TestComputeDefaultMainWindowBounds(t *testing.T) {
	// 1. 1470x956 菜单栏 33pt、Dock 自动隐藏（无论台前调度开/关，均按整屏水平居中、可用区竖直居中）。
	mac14 := DisplaySpec{
		Bounds:    image.Rect(0, 0, 1470, 956),
		WorkArea:  image.Rect(0, 33, 1470, 956),
		Scale:     2,
		IsPrimary: true,
	}
	got := ComputeDefaultMainWindowBounds(DefaultMainWindowWidth, DefaultMainWindowHeight, []DisplaySpec{mac14})
	want := image.Rect(115, 114, 115+1240, 114+760)
	if got != want {
		t.Fatalf("1470x956 居中结果=%v, want=%v", got, want)
	}
	winCX := float64(got.Min.X+got.Max.X) * 0.5
	scrCX := float64(mac14.Bounds.Min.X+mac14.Bounds.Max.X) * 0.5
	winCY := float64(got.Min.Y+got.Max.Y) * 0.5
	waCY := float64(mac14.WorkArea.Min.Y+mac14.WorkArea.Max.Y) * 0.5
	if math.Abs(winCX-scrCX) > 1.0 || math.Abs(winCY-waCY) > 1.0 {
		t.Fatalf("居中偏差超 1pt: winCenter=(%.1f,%.1f) targetCenter=(%.1f,%.1f)", winCX, winCY, scrCX, waCY)
	}

	// 2. 底部常驻 Dock 70pt：水平仍整屏正中，竖直在菜单栏与 Dock 之间正中。
	bottomDock := DisplaySpec{
		Bounds:    image.Rect(0, 0, 1470, 956),
		WorkArea:  image.Rect(0, 33, 1470, 886),
		Scale:     2,
		IsPrimary: true,
	}
	gotBottom := ComputeDefaultMainWindowBounds(1240, 760, []DisplaySpec{bottomDock})
	wantBottom := image.Rect(115, 79, 115+1240, 79+760)
	if gotBottom != wantBottom {
		t.Fatalf("底部 Dock 居中=%v, want=%v", gotBottom, wantBottom)
	}

	// 3. 左侧 Dock 70pt（未挡住 X=115 的窗口）→ 不偏移，仍整屏正中 X=115。
	leftDockSmall := DisplaySpec{
		Bounds:    image.Rect(0, 0, 1470, 956),
		WorkArea:  image.Rect(70, 33, 1470, 956),
		Scale:     2,
		IsPrimary: true,
	}
	if gotL1 := ComputeDefaultMainWindowBounds(1240, 760, []DisplaySpec{leftDockSmall}); gotL1.Min.X != 115 {
		t.Fatalf("不挡窗口的左侧 Dock 不应推偏窗口: got=%v wantX=115", gotL1)
	}

	// 4. 左侧 Dock 150pt（挡住 X=115 的窗口）→ 往右让到 X=150。
	leftDockWide := DisplaySpec{
		Bounds:    image.Rect(0, 0, 1470, 956),
		WorkArea:  image.Rect(150, 33, 1470, 956),
		Scale:     2,
		IsPrimary: true,
	}
	if gotL2 := ComputeDefaultMainWindowBounds(1240, 760, []DisplaySpec{leftDockWide}); gotL2.Min.X != 150 {
		t.Fatalf("挡住窗口的左侧 Dock 应往右让到 150: got=%v", gotL2)
	}

	// 5. 右侧 Dock 150pt（挡住 X+W=1355 的窗口）→ 往左让到 X=1320-1240=80。
	rightDockWide := DisplaySpec{
		Bounds:    image.Rect(0, 0, 1470, 956),
		WorkArea:  image.Rect(0, 33, 1320, 956),
		Scale:     2,
		IsPrimary: true,
	}
	if gotR := ComputeDefaultMainWindowBounds(1240, 760, []DisplaySpec{rightDockWide}); gotR.Min.X != 80 {
		t.Fatalf("挡住窗口的右侧 Dock 应往左让到 80: got=%v", gotR)
	}

	// 6. 小屏窗口超过可用区时先缩小再居中。
	smallScr := DisplaySpec{
		Bounds:    image.Rect(0, 0, 1280, 800),
		WorkArea:  image.Rect(0, 25, 1280, 740),
		Scale:     2,
		IsPrimary: true,
	}
	gotSmall := ComputeDefaultMainWindowBounds(1240, 760, []DisplaySpec{smallScr})
	wantSmall := image.Rect(20, 25, 1260, 740)
	if gotSmall != wantSmall {
		t.Fatalf("小屏缩小后居中=%v, want=%v", gotSmall, wantSmall)
	}

	// 7. 多显示器（副屏在左，主屏在右带非零原点）：选主屏并按主屏整屏正中计算。
	leftSec := DisplaySpec{
		Bounds:    image.Rect(0, 0, 1920, 1080),
		WorkArea:  image.Rect(0, 25, 1920, 1080),
		Scale:     1,
		IsPrimary: false,
	}
	rightPrim := DisplaySpec{
		Bounds:    image.Rect(1920, 0, 3390, 956),
		WorkArea:  image.Rect(1920, 33, 3390, 956),
		Scale:     2,
		IsPrimary: true,
	}
	gotMulti := ComputeDefaultMainWindowBounds(1240, 760, []DisplaySpec{leftSec, rightPrim})
	wantMulti := image.Rect(1920+115, 114, 1920+115+1240, 114+760)
	if gotMulti != wantMulti {
		t.Fatalf("多显示器主屏居中=%v, want=%v", gotMulti, wantMulti)
	}

	// 8. 空屏幕列表不 panic。
	if !ComputeDefaultMainWindowBounds(1240, 760, nil).Empty() {
		t.Fatal("空屏幕列表应返回空矩形")
	}
}
