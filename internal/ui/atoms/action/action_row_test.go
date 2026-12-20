// action_row_test.go 逐帧验证共享 ActionRow 的常显、悬停淡入淡出、行高恒定、聚焦、复制反馈及减少动效首帧切换。
package action

import (
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func inkDiffCount(img image.Image, r image.Rectangle, bg color.Color) int {
	r = r.Intersect(img.Bounds())
	br, bgc, bb, _ := bg.RGBA()
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			d := max(absI(int(cr>>8)-int(br>>8)), absI(int(cg>>8)-int(bgc>>8)), absI(int(cb>>8)-int(bb>>8)))
			n += d
		}
	}
	return n
}

func absI(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func TestActionRowHoverFadeAndReducedMotion(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		name := "motion"
		if reduced {
			name = "reduced"
		}
		t.Run(name, func(t *testing.T) {
			hovered := ui.NewSignal(false)
			always := ui.NewSignal(false)
			copied := ui.NewSignal(false)
			red := ui.NewSignal(reduced)
			var rowEl ui.Element
			tt := ui.NewTester(func() {
				p := theme.Compute(false, theme.AccentBlue, 0.5)
				theme.With(p, func() {
					ui.Column().Style(s.Width(300), s.Padding(16), s.Background(p.Shell)).Children(func() {
						rowEl = ActionRow(ActionRowSpec{
							Key:         "test-act-row",
							Gap:         ActionRowReplyGap,
							OffsetX:     ActionRowReplyOffsetX,
							AlwaysShown: always.Get,
							Hovered:     hovered.Get,
							Copied:      copied,
							Reduced:     red.Get,
							Children: func() {
								IconButton(IconSpec{
									Key: "act-copy", Icon: icons.Copy, Label: func() string { return "Copy" },
									Size: ActionRowButtonSize, IconSize: ActionRowIconSize, Radius: p.RBtn,
								})
							},
						})
						ui.Text("BELOW").Style(s.FontSize(14))
					})
				})
			}, 320, 120)
			defer tt.Close()
			tt.Frame()
			bg := tt.Image().At(2, 2)
			below0, ok := tt.Find("BELOW")
			if !ok {
				t.Fatal("missing BELOW")
			}
			rowRect := rowEl.Bounds()
			if rowRect.H != ActionRowHeight {
				t.Fatalf("操作行高度应为 %.0f，实际 %.2f", ActionRowHeight, rowRect.H)
			}
			box := image.Rect(int(rowRect.X), int(rowRect.Y), int(rowRect.X+rowRect.W), int(rowRect.Y+rowRect.H))
			if ink := inkDiffCount(tt.Image(), box, bg); ink != 0 {
				t.Fatalf("初始隐藏态不应绘制像素，ink=%d", ink)
			}

			// 悬停淡入：透明度单调上升且下方正文 Y 恒定。
			hovered.Set(true)
			var prev int
			for i := range 10 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
				ink := inkDiffCount(tt.Image(), box, bg)
				if below, _ := tt.Find("BELOW"); below.Y != below0.Y {
					t.Fatalf("悬停第 %d 帧下方正文 Y 挪动：%.2f→%.2f", i+1, below0.Y, below.Y)
				}
				if ink < prev {
					t.Fatalf("悬停第 %d 帧透明度回退：%d→%d", i+1, prev, ink)
				}
				if reduced && i == 0 && ink == 0 {
					t.Fatal("减少动效首帧应直接显示")
				}
				prev = ink
			}
			fullInk := prev
			if fullInk == 0 {
				t.Fatal("淡入完成后应有可见像素")
			}
			if reduced {
				hovered.Set(false)
				tt.Frame()
				if ink := inkDiffCount(tt.Image(), box, bg); ink != 0 {
					t.Fatalf("减少动效移出首帧应直接隐藏，ink=%d", ink)
				}
				return
			}

			// 复制反馈期内移出鼠标仍保持显示，复位后淡出。
			copied.Set(true)
			hovered.Set(false)
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			if ink := inkDiffCount(tt.Image(), box, bg); ink != fullInk {
				t.Fatalf("复制反馈期间移出鼠标仍应完全显示：%d / %d", ink, fullInk)
			}
			copied.Set(false)
			prev = fullInk
			for i := range 10 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
				ink := inkDiffCount(tt.Image(), box, bg)
				if ink > prev {
					t.Fatalf("移出第 %d 帧透明度应单调下降：%d→%d", i+1, prev, ink)
				}
				prev = ink
			}
			if prev != 0 {
				t.Fatalf("淡出完成后应完全透明，ink=%d", prev)
			}

			// 最新一条常显 -> 变成历史后平滑淡出。
			always.Set(true)
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			if ink := inkDiffCount(tt.Image(), box, bg); ink != fullInk {
				t.Fatalf("AlwaysShown=true 应完全显示：%d / %d", ink, fullInk)
			}
			always.Set(false)
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			if ink := inkDiffCount(tt.Image(), box, bg); ink != 0 {
				t.Fatalf("AlwaysShown 变 false 后应淡出隐藏，ink=%d", ink)
			}
		})
	}
}
