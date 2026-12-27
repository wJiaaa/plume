// bots_inline_confirm_frames_test.go 逐帧验收群配置里移出成员的就地确认：点 × 后确认条从右端展开盖住这一行（可见宽度只增不减、
// 有中间帧），点「取消」后逐帧收回、焦点回到 ×；点「移出」后这一行收起（下面的「工作项目」逐帧上移、只升不降）；
// 打开「减少动效」时确认条一步出现、一步撤下，行也不做收起动画。
// 设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时把展开、取消、收起各存几帧截图（深色整轮按 PLUME_DUMP_BOTS_DARK=1 跑）。
package shell

import (
	"fmt"
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/form"
)

func TestBotsGroupRemoveMemberInlineConfirmFrames(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		name := map[bool]string{false: "motion", true: "reduced"}[reduced]
		t.Run(name, func(t *testing.T) {
			g := openApprovalGroup(t)
			h, m := g.h, g.m
			if reduced {
				h.app.Prefs.SetReduceMotion("on")
			}
			// 第三位成员小熊：群里有 3 个成员时才能移出一位。
			var res struct {
				Bot struct {
					ID string `json:"id"`
				} `json:"bot"`
			}
			g.call("bots.create", map[string]any{"name": "小熊", "avatar": "bear", "model": g.modelID, "memoryOff": true}, &res)
			g.call("bots.groups.update", map[string]any{"id": g.gid, "members": []string{g.foxID, g.catID, res.Bot.ID}}, nil)
			h.notifyAll()
			var gear ui.AccessInfo
			h.applyUntil("群页头部有配置按钮", func() bool {
				h.tester.Frame()
				var ok bool
				gear, ok = h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
				return ok
			})
			h.tester.ClickAt(gear.Bounds.Center())
			h.applyUntil("群配置列出小熊及移出按钮", func() bool {
				h.tester.Frame()
				_, hasRemove := h.tester.AccessByRole(ui.RoleButton, m.BotsGroupRemoveMember("小熊"))
				return hasRemove && h.tester.HasText(m.CommonDone())
			})
			h.tester.MoveTo(ui.Point{X: 20, Y: 700})
			h.tester.Advance(time.Second)
			h.settle()

			// 逐帧推进 n 帧，每帧量一次；shot 非空时把第 0、2、4、8、16 帧和最后一帧另存截图，名字带帧号。
			frames := func(n int, shot string, measure func() float32) []float32 {
				t.Helper()
				var out []float32
				for i := range n {
					h.tester.Frame()
					out = append(out, measure())
					if dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS")); dir != "" && shot != "" && slices.Contains([]int{0, 2, 4, 8, 16, n - 1}, i) {
						dumpMenuShot(t, dir, fmt.Sprintf("%s-%s-f%02d-%s", shot, name, i, dumpTheme()), h.tester)
					}
					h.tester.Advance(16 * time.Millisecond)
				}
				return out
			}
			// 无障碍框按裁剪算：确认条展开到哪，问话就露出多宽。
			ask := m.BotsGroupRemoveAsk("小熊", "审批群")
			askWidth := func() float32 {
				if info, ok := h.tester.AccessByRole(ui.RoleText, ask); ok {
					return info.Bounds.W
				}
				return 0
			}
			xBounds := func() ui.Rect {
				t.Helper()
				x, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsGroupRemoveMember("小熊"))
				if !ok {
					t.Fatal("小熊这一行应有移出按钮")
				}
				return x.Bounds
			}
			clickX := func() { h.tester.ClickAt(xBounds().Center()) }

			// 点 ×：确认条从右端逐帧展开，停在整行宽。
			xb := xBounds()
			clickX()
			assertGrowsTo(t, frames(30, "bots-inline-confirm-open", askWidth), reduced)
			// 点「取消」：确认条收回右端后撤下，这一行复原，焦点回到 ×。撤下途中它已不在无障碍树里，按画面量这一行。
			cancel, ok := h.tester.AccessByRole(ui.RoleButton, m.CommonCancel())
			if !ok {
				t.Fatalf("确认条上应有「取消」：%v", h.tester.Texts())
			}
			h.tester.ClickAt(cancel.Bounds.Center())
			row := image.Rect(int(xb.X)-560, int(xb.Y)-16, int(xb.X+xb.W)+12, int(xb.Y+xb.H)+16)
			var crops [][]uint8
			frames(30, "bots-inline-confirm-cancel", func() float32 {
				crops = append(crops, cropPixels(h.tester.Image(), row))
				return 0
			})
			assertRestores(t, crops, reduced)
			if !h.tester.Focused(m.BotsGroupRemoveMember("小熊")) {
				t.Fatal("取消后焦点应回到小熊这一行的 ×")
			}

			// 再点 ×，过了防误触的一小会儿点「移出」：这一行收起，下面的「工作项目」逐帧上移。
			clickX()
			frames(30, "", askWidth)
			h.tester.Advance(form.InlineConfirmGuard)
			ok2, okFound := h.tester.AccessByRole(ui.RoleButton, m.BotsGroupRemoveConfirm())
			if !okFound {
				t.Fatalf("确认条上应有「移出」：%v", h.tester.Texts())
			}
			below := func() float32 {
				box, ok := h.tester.Find(m.BotsGroupProject())
				if !ok {
					t.Fatalf("群配置里应有「工作项目」分组：%v", h.tester.Texts())
				}
				return box.Y
			}
			start := below()
			h.tester.ClickAt(ok2.Bounds.Center())
			ys := frames(40, "bots-inline-confirm-collapse", below)
			assertMovesUp(t, start, ys, reduced)
			if _, still := h.tester.AccessByRole(ui.RoleButton, m.BotsGroupRemoveMember("小熊")); still {
				t.Fatalf("移出后小熊不该还在成员列表里：%v", h.tester.Texts())
			}
		})
	}
}

// assertGrowsTo 断言确认条的可见宽度只增不减、最后停住；有动效时要有中间帧，减少动效时一出现就是整宽。
func assertGrowsTo(t *testing.T, widths []float32, reduced bool) {
	t.Helper()
	final := widths[len(widths)-1]
	if final <= 0 {
		t.Fatalf("确认条应出现：%v", widths)
	}
	mid := 0
	for i, w := range widths {
		if i > 0 && w+0.5 < widths[i-1] {
			t.Fatalf("确认条应只展开不回缩：%v", widths)
		}
		if w > 0 && w < final-1 {
			mid++
		}
	}
	switch {
	case !reduced && mid < 3:
		t.Fatalf("确认条应从右端逐帧展开，而不是一步到位：%v", widths)
	case reduced && mid > 0:
		t.Fatalf("减少动效时确认条应一步出现：%v", widths)
	}
}

// assertRestores 断言取消后这一行逐帧回到原样：和最后一帧比，不同的像素只减不增，最后一样；有动效时有中间帧。
func assertRestores(t *testing.T, crops [][]uint8, reduced bool) {
	t.Helper()
	final := crops[len(crops)-1]
	diffs := make([]int, len(crops))
	for i, c := range crops {
		for j := range c {
			if c[j] != final[j] {
				diffs[i]++
			}
		}
	}
	mid, settled := 0, -1
	for i, d := range diffs {
		if i > 0 && d > diffs[i-1]+diffs[0]/50 {
			t.Fatalf("取消后这一行应一路复原，不该回头：%v", diffs)
		}
		if d > 0 && d < diffs[0] {
			mid++
		}
		if d == 0 && settled < 0 {
			settled = i
		}
	}
	switch {
	case diffs[0] == 0:
		t.Fatalf("点了取消，确认条应还在收回途中：%v", diffs)
	case settled < 0 || settled > 20:
		t.Fatalf("取消后这一行应在 20 帧内复原：%v", diffs)
	case !reduced && mid < 2:
		t.Fatalf("确认条应逐帧收回右端，而不是一下消失：%v", diffs)
	}
}

// cropPixels 取图里 r 这块的 RGB，用来逐帧比画面。
func cropPixels(img image.Image, r image.Rectangle) []uint8 {
	r = r.Intersect(img.Bounds())
	out := make([]uint8, 0, r.Dx()*r.Dy()*3)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			out = append(out, uint8(cr>>8), uint8(cg>>8), uint8(cb>>8))
		}
	}
	return out
}

// assertMovesUp 断言下面的分组逐帧上移、只升不降，移动了约一行高；有动效时有中间帧，减少动效时一步到位。
func assertMovesUp(t *testing.T, start float32, ys []float32, reduced bool) {
	t.Helper()
	final := ys[len(ys)-1]
	if start-final < 30 {
		t.Fatalf("行收起后下面的分组应上移约一行：start=%v %v", start, ys)
	}
	mid := 0
	for i, y := range ys {
		prev := start
		if i > 0 {
			prev = ys[i-1]
		}
		if y > prev+0.5 {
			t.Fatalf("行收起时下面的分组应只升不降：%v", ys)
		}
		if y < start-1 && y > final+1 {
			mid++
		}
	}
	if !reduced && mid < 3 {
		t.Fatalf("行应逐帧收起，而不是一步消失：start=%v %v", start, ys)
	}
	if reduced && mid > 0 {
		t.Fatalf("减少动效时行应一步收起：%v", fmt.Sprint(ys))
	}
}
