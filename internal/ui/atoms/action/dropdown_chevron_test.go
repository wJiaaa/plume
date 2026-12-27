// dropdown_chevron_test.go 验证全站统一 DropdownChevron 的 0°↔180° 对称平滑旋转、ReduceMotion 瞬切与静态入参零 StaticEffects。
package action

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestDropdownChevronSymmetricRotationAndReduceMotion(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	openSig := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
			DropdownChevron("test-chev-live", openSig, 16, p.Ink)
			// 静态 bool 不应触发任何 StaticEffects。
			DropdownChevron("test-chev-static", false, 16, p.InkMuted)
		})
	}, 120, 80)

	tt.Frame()
	closedPix := bytes.Clone(tt.Image().Pix)

	// 1. 展开：75ms 处于 0°→180° 旋转途中，180ms 落定在 180°。
	openSig.Set(true)
	tt.Advance(75 * time.Millisecond)
	midOpenPix := bytes.Clone(tt.Image().Pix)
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	openPix := bytes.Clone(tt.Image().Pix)

	if bytes.Equal(closedPix, openPix) {
		t.Fatal("DropdownChevron 展开至 180° 后渲染像素应与闭合 0° 明显不同")
	}
	if bytes.Equal(closedPix, midOpenPix) || bytes.Equal(openPix, midOpenPix) {
		t.Fatal("DropdownChevron 展开 75ms 应处于 0°→180° 连续过渡中间帧")
	}

	// 2. 关闭：75ms 处于 180°→0° 对称旋回途中，180ms 完全还原 0°。
	openSig.Set(false)
	tt.Advance(75 * time.Millisecond)
	midClosePix := bytes.Clone(tt.Image().Pix)
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	restoredPix := bytes.Clone(tt.Image().Pix)

	if bytes.Equal(openPix, midClosePix) || bytes.Equal(closedPix, midClosePix) {
		t.Fatal("DropdownChevron 关闭 75ms 应处于 180°→0° 对称旋回中间帧")
	}
	if !bytes.Equal(closedPix, restoredPix) {
		t.Fatal("DropdownChevron 关闭落定后应 100% 还原至初始 0° 像素")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects: %v", se)
	}

	// 3. ReduceMotion=true 时 0°↔180° 单帧瞬切。
	pRed := p
	pRed.Reduced = true
	openRed := ui.NewSignal(false)
	ttRed := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(pRed))
		c.Root().Style(s.Background(pRed.Shell))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			DropdownChevron("test-chev-red", openRed, 16, pRed.Ink)
		})
	}, 80, 80)
	ttRed.Frame()
	redClosed := bytes.Clone(ttRed.Image().Pix)
	openRed.Set(true)
	ttRed.Frame()
	redOpen := bytes.Clone(ttRed.Image().Pix)
	if bytes.Equal(redClosed, redOpen) {
		t.Fatal("ReduceMotion=true 展开当帧即应直接旋至 180°")
	}
	openRed.Set(false)
	ttRed.Frame()
	if !bytes.Equal(redClosed, ttRed.Image().Pix) {
		t.Fatal("ReduceMotion=true 关闭当帧即应直接还原至 0°")
	}
}

func TestDropdownChevronNamedBoolAndNilReaders(t *testing.T) {
	type customBool bool

	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	renderOne := func(build func()) []byte {
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(build)
		}, 64, 64)
		defer tt.Close()
		tt.Frame()
		if u := tt.Untracked(); len(u) > 0 {
			t.Fatalf("Untracked: %v", u)
		}
		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Fatalf("OwnedWrites: %v", w)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Fatalf("StaticEffects: %v", se)
		}
		return bytes.Clone(tt.Image().Pix)
	}

	plainOpen := renderOne(func() { DropdownChevron("chev-plain-open", true, 16, p.Ink) })
	plainClosed := renderOne(func() { DropdownChevron("chev-plain-closed", false, 16, p.Ink) })
	namedOpen := renderOne(func() { DropdownChevron("chev-named-open", customBool(true), 16, p.Ink) })
	namedClosed := renderOne(func() { DropdownChevron("chev-named-closed", customBool(false), 16, p.Ink) })

	if bytes.Equal(namedOpen, namedClosed) {
		t.Fatal("DropdownChevron 传入具名 customBool(true) 不应退化为闭合 0°")
	}
	if !bytes.Equal(namedOpen, plainOpen) {
		t.Fatal("DropdownChevron 传入具名 customBool(true) 渲染像素应与 bool(true) 完全一致")
	}
	if !bytes.Equal(namedClosed, plainClosed) {
		t.Fatal("DropdownChevron 传入具名 customBool(false) 渲染像素应与 bool(false) 完全一致")
	}

	var (
		nilFn    func() bool
		nilSig   *ui.Signal[bool]
		nilAsync *ui.Async[bool]
	)
	if !bytes.Equal(renderOne(func() { DropdownChevron("chev-nil-fn", nilFn, 16, p.Ink) }), plainClosed) {
		t.Fatal("DropdownChevron 传入 nil func() bool 应安全退化为闭合态")
	}
	if !bytes.Equal(renderOne(func() { DropdownChevron("chev-nil-sig", nilSig, 16, p.Ink) }), plainClosed) {
		t.Fatal("DropdownChevron 传入 nil *ui.Signal[bool] 应安全退化为闭合态")
	}
	if !bytes.Equal(renderOne(func() { DropdownChevron("chev-nil-async", nilAsync, 16, p.Ink) }), plainClosed) {
		t.Fatal("DropdownChevron 传入 nil *ui.Async[bool] 应安全退化为闭合态")
	}
}
