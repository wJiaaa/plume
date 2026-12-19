// bots_inline_confirm_frames_test.go 逐帧验收群配置里移出成员的就地确认：点 × 后确认条从右端展开盖住这一行（可见宽度只增不减、
// 有中间帧），点「移出」后这一行收起（下面的「工作项目」逐帧上移、只升不降）；打开「减少动效」时确认条一步出现，行也不做收起动画。
// 设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时存展开中、展开后与收起中的截图（深色整轮按 PLUME_DUMP_BOTS_DARK=1 跑）。
package shell

import (
	"fmt"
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
				h.app.Prefs.ReduceMotion = "on"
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
			h.applyUntil("群配置列出小熊", func() bool {
				h.tester.Frame()
				return h.tester.HasText("小熊") && h.tester.HasText(m.CommonDone())
			})
			h.tester.MoveTo(ui.Point{X: 20, Y: 700})
			h.tester.Advance(time.Second)
			h.settle()

			// 展开：问话的可见宽度逐帧变宽，停在整行宽。
			ask := m.BotsGroupRemoveAsk("小熊", "审批群")
			x, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsGroupRemoveMember("小熊"))
			if !ok {
				t.Fatal("小熊这一行应有移出按钮")
			}
			h.tester.ClickAt(x.Bounds.Center())
			var widths []float32
			for i := range 30 {
				h.tester.Frame()
				// 无障碍框按裁剪算：确认条展开到哪，问话就露出多宽。
				info, ok := h.tester.AccessByRole(ui.RoleText, ask)
				w := float32(0)
				if ok {
					w = info.Bounds.W
				}
				widths = append(widths, w)
				if i == 4 {
					g.dump("bots-inline-confirm-opening-" + name)
				}
				h.tester.Advance(16 * time.Millisecond)
			}
			assertGrowsTo(t, widths, reduced)
			g.dump("bots-inline-confirm-open-" + name)

			// 确认：过了防误触的一小会儿点「移出」，这一行收起，下面的「工作项目」逐帧上移。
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
			var ys []float32
			for i := range 40 {
				h.tester.Frame()
				ys = append(ys, below())
				if i == 6 {
					g.dump("bots-inline-confirm-collapsing-" + name)
				}
				h.tester.Advance(16 * time.Millisecond)
			}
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
