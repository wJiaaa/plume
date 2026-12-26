// group_edge_fade_test.go 验证拍档单聊/群聊顶栏无下边框，群聊消息区上下渐隐随滚动平滑显隐且不挡「回到底部」浮钮。
package bots

import (
	"fmt"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func seedLongGroup(gid string) (*fakeBridge, *fakeHost) {
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "渐隐验证群", "b000000000001", "b000000000002"))
	at := testNow.Add(-20 * time.Minute).UnixMilli()
	for i := range 36 {
		seq := int64(i + 1)
		author := "b000000000001"
		if i%3 == 0 {
			author = authorUser
		}
		gf.msgs[gid] = append(gf.msgs[gid], groupMessage{
			Seq:     seq,
			Author:  author,
			Text:    fmt.Sprintf("第 %02d 条消息：用于验证顶栏无分隔线与上下边缘渐隐高度变化曲线。", seq),
			At:      at + seq*1000,
			Round:   int64(i/3 + 1),
			ReplyTo: seq,
			By:      authorUser,
		})
	}
	bridge.groups = gf
	return bridge, host
}

func mountEdgeFadeEnv(t *testing.T, bridge *fakeBridge, host *fakeHost, onBackClick func()) (*botsEnv, *hostedRender, *ui.Signal[theme.Palette]) {
	t.Helper()
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })
	rec := &hostedRender{md: map[string]pluginsurface.MarkdownSpec{}, tools: map[string]turnToolsCall{}, att: map[string][]string{}}
	e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(false)}
	palOut := ui.NewSignal(theme.Palette{})
	cache := pluginsurface.NewMemoryViewCache()
	sideView := e.view("bots-sidebar", "ext:plume.bots:bots-sidebar", cache)
	pageView := e.view("bots", "ext:plume.bots:bots", cache)
	native := host.native()
	native.Markdown = func(spec pluginsurface.MarkdownSpec) {
		rec.md[spec.Key] = spec
		// 用高对比度色块代替正文行，确保顶/底边缘渐隐遮罩可被像素级精确观测。
		ui.Row().Key(spec.Key+"-bar").Style(s.Width(s.Fill), s.Height(24), s.Background(s.RGB(24, 96, 220))).Children(func() {
			ui.Text("md:" + spec.Text).Key(spec.Key).Style(s.TextColor(s.RGB(255, 255, 255)))
		})
	}
	native.BackToBottom = func(spec pluginsurface.BackToBottomSpec) {
		rec.back = append(rec.back, spec)
		ui.Row().Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(theme.Space12), s.Height(32), s.Justify(s.Center), s.ZIndex(30),
		).PassThrough(true).Children(func() {
			ui.Show(func() bool { return spec.Scroll.MaxY()-spec.Scroll.Y() > 48 }, func() {
				ui.Button("回到底部").Key(spec.Key).Style(s.Width(80), s.Height(32)).OnClick(func() {
					spec.Scroll.ScrollTo(0, math.MaxFloat32)
					if spec.OnReturn != nil {
						spec.OnReturn()
					}
					if onBackClick != nil {
						onBackClick()
					}
				})
			})
		})
	}
	e.tt = ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: true}
		})
		theme.Bind(res)
		ui.Current().Post(func() {
			pal := res.Peek()
			if palOut.Peek() != pal {
				palOut.Set(pal)
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Shell }))).Children(func() {
			ui.Column().Style(s.Width(260), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
				BuildSidebar(sideView, native)
			})
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
				BuildPage(pageView, native)
			})
		})
	}, 1100, 620)
	e.tt.SetLocale("zh-Hans")
	t.Cleanup(e.tt.Close)
	e.settle()
	return e, rec, palOut
}

func sameColorTol(got color.RGBA, want s.Color, tol int) bool {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(got.R)-int(want.R)) <= tol && abs(int(got.G)-int(want.G)) <= tol && abs(int(got.B)-int(want.B)) <= tol
}

func TestBotsHeadersHaveNoBottomBorder(t *testing.T) {
	const gid = "g000000000010"
	bridge, host := seedLongGroup(gid)
	e, _, palSig := mountEdgeFadeEnv(t, bridge, host, nil)
	shell := palSig.Peek().Shell

	// 单聊页顶栏下沿（y = headerHeight - 1）应与 Shell 同色，无 LineSoft 分隔线。
	e.click("小猫")
	e.settle()
	img := e.tt.Image()
	for _, x := range []int{420, 680, 940} {
		if got := img.RGBAAt(x, headerHeight-1); !sameColorTol(got, shell, 2) {
			t.Fatalf("拍档单聊顶栏下沿 x=%d 应无分隔线（shell=%+v），实际 %+v", x, shell, got)
		}
	}

	// 群聊页顶栏下沿同样应无分隔线。
	e.click("渐隐验证群")
	e.settle()
	img = e.tt.Image()
	for _, x := range []int{420, 680, 940} {
		if got := img.RGBAAt(x, headerHeight-1); !sameColorTol(got, shell, 2) {
			t.Fatalf("拍档群聊顶栏下沿 x=%d 应无分隔线（shell=%+v），实际 %+v", x, shell, got)
		}
	}
	e.assertClean()
}

func TestGroupTimelineEdgeFadesScrollStatesAndBackButton(t *testing.T) {
	const gid = "g000000000011"
	bridge, host := seedLongGroup(gid)
	backClicks := 0
	e, rec, palSig := mountEdgeFadeEnv(t, bridge, host, func() { backClicks++ })
	e.click("渐隐验证群")
	e.settle()
	if len(rec.back) == 0 {
		t.Fatal("群消息流应挂出回到底部浮钮")
	}
	st := rec.back[len(rec.back)-1].Scroll
	if st.MaxY() < 240 {
		t.Fatalf("测试消息不足以撑出滚动，MaxY=%.1f", st.MaxY())
	}
	shell := palSig.Peek().Shell

	// 采样列 x=700（覆盖高对比度消息色块内部），避免受头像/空白干扰。
	sampleEdge := func(y int) color.RGBA { return e.tt.Image().RGBAAt(700, y) }

	// 1. 停在底端：顶部有渐隐（紧贴顶栏下沿），底部无渐隐（不遮挡最后一条操作行）。
	st.ScrollTo(0, st.MaxY())
	e.settle()
	if got := sampleEdge(headerHeight); !sameColorTol(got, shell, 8) {
		t.Fatalf("停在底端时顶栏下方应有顶部渐隐（shell=%+v），实际 %+v", shell, got)
	}
	// 顶栏本身最下沿仍保持纯 Shell。
	if got := sampleEdge(headerHeight - 1); !sameColorTol(got, shell, 2) {
		t.Fatalf("顶栏下沿不应被滚动内容或渐隐污染：got=%+v shell=%+v", got, shell)
	}

	// 2. 滚到中间：顶部与底部同时出现渐隐，且「回到底部」浮钮在渐隐之上可点。
	midY := st.MaxY() / 2
	st.ScrollTo(0, midY)
	e.settle()
	if got := sampleEdge(headerHeight); !sameColorTol(got, shell, 8) {
		t.Fatalf("滚到中间时顶部应出现渐隐：got=%+v shell=%+v", got, shell)
	}
	// 输入框顶部在窗口下部，先找到消息流下沿（按钮出现时按钮底边在 Bottom(12) 上方，即 frameBot - 12）。
	btn, ok := e.tt.AccessByRole(ui.RoleButton, "回到底部")
	if !ok {
		t.Fatal("滚到中间时应显示「回到底部」浮钮")
	}
	frameBot := int(math.Round(float64(btn.Bounds.Y + btn.Bounds.H + theme.Space12 - 1)))
	if got := sampleEdge(frameBot); !sameColorTol(got, shell, 8) {
		t.Fatalf("滚到中间时消息区下沿 y=%d 应出现底部渐隐：got=%+v shell=%+v", frameBot, got, shell)
	}

	// 3. 逐帧：从底端往上滚（12 帧），再回到底端（12 帧），每帧 16ms，渐隐高度平滑变化不闪。
	// 真虚拟列表在滚动经过未测行时会按实测高同步修正 Y 与 MaxY，因此每帧基于当前 st.Y() 相对位移 ±6px。
	st.ScrollTo(0, math.MaxFloat32)
	e.settle()
	var prevBot float32 = -1
	for i := 1; i <= 12; i++ {
		st.ScrollTo(0, max(0, st.Y()-6))
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
		m := layout.ComputeScrollEdgeFade(layout.ScrollEdgeFadeInput{
			ScrollOffset: st.Y(),
			ContentBelow: max(0, st.MaxY()-st.Y()),
			AtEnd:        st.MaxY()-st.Y() <= 1,
			Mode:         layout.BottomEdgeFadeDeep,
		})
		if m.BottomSolid != 0 {
			t.Fatalf("拍档底部渐隐不应补实底：got=%+v", m)
		}
		if prevBot >= 0 && m.BottomFade < prevBot {
			t.Fatalf("往上滚第 %d 帧底部渐隐应单调不减：prev=%.1f cur=%.1f", i, prevBot, m.BottomFade)
		}
		if m.BottomFade <= 0 {
			t.Fatalf("往上滚第 %d 帧（dist=%.1f）底部渐隐应大于 0", i, float32(i*6))
		}
		prevBot = m.BottomFade
	}
	for i := 11; i >= 0; i-- {
		st.ScrollTo(0, st.Y()+6)
		e.tt.Advance(16 * time.Millisecond)
		e.tt.Frame()
		m := layout.ComputeScrollEdgeFade(layout.ScrollEdgeFadeInput{
			ScrollOffset: st.Y(),
			ContentBelow: max(0, st.MaxY()-st.Y()),
			AtEnd:        st.MaxY()-st.Y() <= 1,
			Mode:         layout.BottomEdgeFadeDeep,
		})
		if m.BottomFade > prevBot {
			t.Fatalf("回到底端第 %d 帧底部渐隐应单调不增：prev=%.1f cur=%.1f", i, prevBot, m.BottomFade)
		}
		if i == 0 && m.BottomFade != 0 {
			t.Fatalf("回到最底端时底部渐隐应归零：got=%.1f", m.BottomFade)
		}
		prevBot = m.BottomFade
	}

	// 4. 滚到顶：顶部无渐隐，底部有渐隐。
	st.ScrollTo(0, 0)
	e.settle()
	mTop := layout.ComputeScrollEdgeFade(layout.ScrollEdgeFadeInput{
		ScrollOffset: st.Y(),
		ContentBelow: max(0, st.MaxY()-st.Y()),
		AtEnd:        st.MaxY()-st.Y() <= 1,
		Mode:         layout.BottomEdgeFadeDeep,
	})
	if mTop.Top != 0 || mTop.BottomFade != 72 {
		t.Fatalf("滚到顶时应无顶部渐隐且底部渐隐为 72：got=%+v", mTop)
	}
	if got := sampleEdge(frameBot); !sameColorTol(got, shell, 8) {
		t.Fatalf("滚到顶时消息区下沿 y=%d 应有底部渐隐：got=%+v shell=%+v", frameBot, got, shell)
	}

	// 5. 滚回中间后点击 ↓ 浮钮，验证按钮在渐隐之上可点并回到最底端。
	st.ScrollTo(0, midY)
	e.settle()
	btn, ok = e.tt.AccessByRole(ui.RoleButton, "回到底部")
	if !ok {
		t.Fatal("滚回中间后「回到底部」浮钮应可见")
	}
	e.tt.ClickAt(btn.Bounds.Center())
	e.settle()
	if backClicks != 1 || st.MaxY()-st.Y() > 1 {
		t.Fatalf("点击「回到底部」应生效并滚到最底端：clicks=%d y=%.1f maxY=%.1f", backClicks, st.Y(), st.MaxY())
	}
	e.assertClean()
}
