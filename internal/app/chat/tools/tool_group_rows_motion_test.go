// tool_group_rows_motion_test.go 逐帧验证工具组运行中追加新行的高度缓释（1→2、2→3、7→8、8→9、9→10、
// 8→9-tall、连续快加、一次多行）、正文连续移动/稳定、历史直接满高与减少动效首帧满高。
package tools_test

import (
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/prefs"
	"plume/internal/ui/tokens/theme"
)

func b3DumpTheme() string {
	if os.Getenv("PLUME_DUMP_BOTS_DARK") == "1" {
		return "dark"
	}
	return "light"
}

func b3SaveShot(t *testing.T, prefix, tag string, tt *ui.Tester) {
	t.Helper()
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir shot dir: %v", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%s-%s.png", prefix, tag, b3DumpTheme()))
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create shot %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode shot %s: %v", path, err)
	}
}

func b3MakeCall(id, name string, input map[string]any, done bool) statetranscript.ToolGroupMember {
	b, _ := json.Marshal(input)
	return statetranscript.ToolGroupMember{
		Call: &statetranscript.ToolCallEntry{Id: id, Name: name, Input: b, Done: done},
	}
}

func b3MakeCalls(n int) []statetranscript.ToolGroupMember {
	out := make([]statetranscript.ToolGroupMember, n)
	for i := range n {
		out[i] = b3MakeCall(
			fmt.Sprintf("c%d", i+1),
			"read",
			map[string]any{"path": fmt.Sprintf("file_%02d.go", i+1)},
			i < n-1,
		)
	}
	return out
}

func b3NewGroupTester(t *testing.T, groupKey string, initMembers []statetranscript.ToolGroupMember, live, reduced bool) (*ui.Tester, *ui.Signal[[]statetranscript.ToolGroupMember]) {
	t.Helper()
	dark := b3DumpTheme() == "dark"
	p := theme.Compute(dark, s.Hex("#339cff"), 0)
	if reduced {
		p.Reduced = true
	}
	a := &state.App{}
	if reduced {
		a.Prefs.Load(prefs.Preferences{ReduceMotion: "on"})
	}
	sv := &state.SessionView{GroupExpanded: map[string]bool{groupKey: true}}
	sig := ui.NewSignalFunc(initMembers, nil)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
			chattools.BuildToolGroupLive(a, &chattools.Host{}, sv, groupKey, sig.Get, func() bool { return live })
			ui.Box().Style(s.Width(s.Fill), s.Padding(8, 0, 0, 0)).Children(func() {
				ui.Text("SENTINEL").Style(s.FontSize(13), s.TextColor(p.Ink), s.SingleLine(true))
			})
		})
	}, 520, 440)
	t.Cleanup(tt.Close)
	tt.Advance(400 * time.Millisecond)
	return tt, sig
}

func assertMonotonicGrow(t *testing.T, name string, deltas []float32, wantMinFinal float32, minDistinct int) {
	t.Helper()
	final := deltas[len(deltas)-1]
	// Windows 字体行高折算成像素会带 1/512 的零头，12 实得 11.998；容差只抵消这点零头，肉眼可见的差距照样失败。
	const metricRounding = 1.0 / 128
	if final < wantMinFinal-metricRounding {
		t.Fatalf("[%s] 最终高度增量过小：final=%.4f（期望 >= %.2f）", name, final, wantMinFinal)
	}
	if deltas[0] > 0.5 {
		t.Fatalf("[%s] 首帧不应硬跳：delta0=%.2f（final=%.2f）", name, deltas[0], final)
	}
	seen := map[int]bool{}
	for i, d := range deltas {
		if i > 0 && d+0.1 < deltas[i-1] {
			t.Fatalf("[%s] 第 %d 帧高度回退：%.2f → %.2f", name, i+1, deltas[i-1], d)
		}
		if d > final+0.5 {
			t.Fatalf("[%s] 第 %d 帧高度冲过头：%.2f（final=%.2f）", name, i+1, d, final)
		}
		seen[int(math.Round(float64(d)))] = true
	}
	if len(seen) < minDistinct {
		t.Fatalf("[%s] 高度应连续过渡：仅 %d 个不同整数值 deltas=%v", name, len(seen), deltas)
	}
}

func TestToolGroupRowsMotionAllTransitions(t *testing.T) {
	runGrow := func(name string, initN, addN int, varyH, dump bool) {
		t.Run(name, func(t *testing.T) {
			initM := b3MakeCalls(initN)
			tt, sig := b3NewGroupTester(t, "b3-"+name, initM, true, false)
			base, ok := tt.Find("SENTINEL")
			if !ok {
				t.Fatal("未找到 SENTINEL")
			}
			if dump {
				b3SaveShot(t, "b3-after-"+name, "start", tt)
			}
			next := append([]statetranscript.ToolGroupMember(nil), initM...)
			for i := range addN {
				id := fmt.Sprintf("c%d", initN+i+1)
				if varyH && i == addN-1 {
					mb := b3MakeCall(id, "bash", map[string]any{"command": "rm -rf /outside/path"}, true)
					mb.Call.Status = "denied"
					mb.Call.Summary = "已拦下：命令尝试删除工作区之外的目录，为了避免误删文件已自动阻止本次操作。"
					next = append(next, mb)
				} else {
					next = append(next, b3MakeCall(id, "edit", map[string]any{"path": fmt.Sprintf("added_%02d.go", initN+i+1)}, false))
				}
			}
			sig.Set(next)
			var deltas []float32
			for i := range 36 {
				tt.Frame()
				cur, _ := tt.Find("SENTINEL")
				deltas = append(deltas, cur.Y-base.Y)
				if initN == 8 && i == 8 {
					prevLast, okPrev := tt.Find("正在查看 file_08.go")
					newQuery := fmt.Sprintf("正在修改 added_%02d.go", initN+1)
					if varyH {
						newQuery = "运行 rm -rf /outside/path"
					}
					newRect, okNew := tt.Find(newQuery)
					if !okPrev || !okNew {
						t.Fatalf("[%s] 第 %d 帧应同时存在正在查看 file_08.go 和 %s：%q", name, i+1, newQuery, tt.Texts())
					}
					if newRect.Y <= prevLast.Y+15 {
						t.Fatalf("[%s] 第 %d 帧新末行 %s 叠印/错位（应在 file_08.go 下方）：prevLastY=%.1f newY=%.1f", name, i+1, newQuery, prevLast.Y, newRect.Y)
					}
				}
				if dump {
					switch i {
					case 0:
						b3SaveShot(t, "b3-after-"+name, "f01", tt)
					case 8:
						b3SaveShot(t, "b3-after-"+name, "mid", tt)
					case 35:
						b3SaveShot(t, "b3-after-"+name, "end", tt)
					}
				}
			}
			minFinal := float32(12)
			if initN >= 2 && !varyH {
				minFinal = 28
			}
			if varyH {
				minFinal = 48
			}
			assertMonotonicGrow(t, name, deltas, minFinal, 8)
			if initN == 8 {
				if tt.HasText("file_01.go") {
					t.Fatalf("[%s] 收敛后旧首行 file_01.go 应已移出：%q", name, tt.Texts())
				}
				if !tt.HasText("展开全部（共 9 项）") {
					t.Fatalf("[%s] 应显示「展开全部（共 9 项）」：%q", name, tt.Texts())
				}
			}
			assertCleanReactiveExt(t, tt)
		})
	}

	runGrow("1to2", 1, 1, false, true)
	runGrow("2to3", 2, 1, false, false)
	runGrow("7to8", 7, 1, false, false)
	runGrow("8to9", 8, 1, false, true)
	runGrow("8to9-tall", 8, 1, true, true)
	runGrow("2to4", 2, 2, false, false)

	t.Run("9to10_equal_height_sentinel_stable", func(t *testing.T) {
		initM := b3MakeCalls(9)
		tt, sig := b3NewGroupTester(t, "b3-9to10", initM, true, false)
		base, _ := tt.Find("SENTINEL")
		if !tt.HasText("展开全部（共 9 项）") {
			t.Fatalf("初始 9 行应已显示展开全部栏：%q", tt.Texts())
		}
		b3SaveShot(t, "b3-after-9to10", "start", tt)
		next := append(append([]statetranscript.ToolGroupMember(nil), initM...), b3MakeCall("c10", "edit", map[string]any{"path": "added_10.go"}, false))
		sig.Set(next)
		var sawBoth bool
		for i := range 36 {
			tt.Frame()
			cur, _ := tt.Find("SENTINEL")
			if math.Abs(float64(cur.Y-base.Y)) > 1.0 {
				t.Fatalf("第 %d 帧等高满 8 行窗口替换时 SENTINEL.Y 应保持稳定：base=%.2f cur=%.2f", i+1, base.Y, cur.Y)
			}
			if i == 8 {
				oldTop, okOld := tt.Find("查看 file_02.go")
				prevLast, okPrev := tt.Find("正在查看 file_09.go")
				newRect, okNew := tt.Find("正在修改 added_10.go")
				if okOld && okPrev && okNew {
					sawBoth = true
					if newRect.Y <= prevLast.Y+15 || oldTop.Y >= prevLast.Y {
						t.Fatalf("9→10 中段旧首行/新末行错位叠印：oldTopY=%.1f prevLastY=%.1f newY=%.1f", oldTop.Y, prevLast.Y, newRect.Y)
					}
				}
				b3SaveShot(t, "b3-after-9to10", "mid", tt)
			}
			if i == 35 {
				b3SaveShot(t, "b3-after-9to10", "end", tt)
			}
		}
		if !sawBoth {
			t.Fatalf("滑动动画中段应同时存在收起中的旧首行 file_02.go 与展开中的新末行 added_10.go")
		}
		if tt.HasText("file_02.go") || !tt.HasText("added_10.go") {
			t.Fatalf("收敛后应移除 file_02.go 并保留 added_10.go：%q", tt.Texts())
		}
		assertCleanReactiveExt(t, tt)
	})

	t.Run("continuous_8_to_9_to_10", func(t *testing.T) {
		initM := b3MakeCalls(8)
		tt, sig := b3NewGroupTester(t, "b3-8-9-10", initM, true, false)
		base, _ := tt.Find("SENTINEL")
		m9 := append(append([]statetranscript.ToolGroupMember(nil), initM...), b3MakeCall("c9", "edit", map[string]any{"path": "added_09.go"}, false))
		sig.Set(m9)
		for range 3 {
			tt.Frame()
		}
		m10 := append(append([]statetranscript.ToolGroupMember(nil), m9...), b3MakeCall("c10", "edit", map[string]any{"path": "added_10.go"}, false))
		sig.Set(m10)
		var deltas []float32
		for range 45 {
			tt.Frame()
			cur, _ := tt.Find("SENTINEL")
			deltas = append(deltas, cur.Y-base.Y)
		}
		if deltas[len(deltas)-1] < 28 {
			t.Fatalf("连续快加后展开全部栏应正常撑开：final=%.2f", deltas[len(deltas)-1])
		}
		for i := 1; i < len(deltas); i++ {
			if deltas[i]+0.5 < deltas[i-1] {
				t.Fatalf("连续快加期间第 %d 帧高度回退：%.2f → %.2f", i+1, deltas[i-1], deltas[i])
			}
		}
		if tt.HasText("file_01.go") || tt.HasText("file_02.go") || !tt.HasText("added_10.go") {
			t.Fatalf("连续快加收敛后应只显示第 3..10 行：%q", tt.Texts())
		}
		assertCleanReactiveExt(t, tt)
	})

	t.Run("reduced_8to9_and_1to2_instant", func(t *testing.T) {
		// 1→2 减少动效首帧即满高。
		init1 := b3MakeCalls(1)
		tt1, sig1 := b3NewGroupTester(t, "b3-red-1to2", init1, true, true)
		base1, _ := tt1.Find("SENTINEL")
		sig1.Set(append(append([]statetranscript.ToolGroupMember(nil), init1...), b3MakeCall("c2", "edit", map[string]any{"path": "added_02.go"}, false)))
		tt1.Frame()
		f0, _ := tt1.Find("SENTINEL")
		tt1.Advance(400 * time.Millisecond)
		end1, _ := tt1.Find("SENTINEL")
		if f0.Y-base1.Y < 10 || math.Abs(float64(end1.Y-f0.Y)) > 0.5 {
			t.Fatalf("减少动效 1→2 应首帧即满高：delta0=%.2f end=%.2f", f0.Y-base1.Y, end1.Y-base1.Y)
		}
		assertCleanReactiveExt(t, tt1)

		// 8→9 减少动效首帧即终态（旧首行已移除，展开全部栏直接满高）。
		init8 := b3MakeCalls(8)
		tt8, sig8 := b3NewGroupTester(t, "b3-red-8to9", init8, true, true)
		base8, _ := tt8.Find("SENTINEL")
		sig8.Set(append(append([]statetranscript.ToolGroupMember(nil), init8...), b3MakeCall("c9", "edit", map[string]any{"path": "added_09.go"}, false)))
		tt8.Frame()
		b3SaveShot(t, "b3-after-8to9", "reduced-f01", tt8)
		f8, _ := tt8.Find("SENTINEL")
		if tt8.HasText("file_01.go") || !tt8.HasText("展开全部（共 9 项）") {
			t.Fatalf("减少动效 8→9 首帧应直接到达终态：%q", tt8.Texts())
		}
		tt8.Advance(400 * time.Millisecond)
		end8, _ := tt8.Find("SENTINEL")
		if f8.Y-base8.Y < 28 || math.Abs(float64(end8.Y-f8.Y)) > 0.5 {
			t.Fatalf("减少动效 8→9 首帧应直接满高：delta0=%.2f end=%.2f", f8.Y-base8.Y, end8.Y-base8.Y)
		}
		assertCleanReactiveExt(t, tt8)
	})
}
