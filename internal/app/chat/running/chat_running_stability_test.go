// chat_running_stability_test.go 回归验证 #011：工具追加/汇总切态导致运行行迁移重挂时零单帧骤暗与零压盖。
package running_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func measureTextInk(tt *ui.Tester, r ui.Rect) (inkCount, minLuma int) {
	img := tt.Image()
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(r.X))))
	y0 := max(b.Min.Y, int(math.Floor(float64(r.Y))))
	x1 := min(b.Max.X, int(math.Ceil(float64(r.X+r.W))))
	y1 := min(b.Max.Y, int(math.Ceil(float64(r.Y+r.H))))
	minLuma = 255
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			off := img.PixOffset(x, y)
			luma := (int(img.Pix[off]) + int(img.Pix[off+1]) + int(img.Pix[off+2])) / 3
			if luma < minLuma {
				minLuma = luma
			}
			if luma < 235 {
				inkCount++
			}
		}
	}
	return inkCount, minLuma
}

func findRunningTextRect(tt *ui.Tester, match func(string) bool) (ui.Rect, bool) {
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleText && match(acc.Name) && acc.Bounds.W > 0 && acc.Bounds.H > 0 {
			return acc.Bounds, true
		}
	}
	return ui.Rect{}, false
}

// TestRunningRowRemountNoDimFlashAndStableGeometry 复现并验证 #011：
// 同一回合工具汇总行切态/新增工具胶囊触发 embedded-tail 迁移重挂 BuildRunningIndicatorForLive 时，
// 运行行首帧与后续帧必须保持满亮（不得重播 0->1 AnimateArrivalFade 造成单帧骤暗），且与上方胶囊零压盖。
func TestRunningRowRemountNoDimFlashAndStableGeometry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{CurrentID: "sess-run-mig"}
	cp := a.EnsurePanes().Primary
	cp.SessionID = "sess-run-mig"
	m1 := &statetranscript.ChatMessage{Id: 10, Seq: 1, Done: true, CreatedAt: now, StartedAt: now}
	m2 := &statetranscript.ChatMessage{Id: 11, Seq: 2, Done: false, CreatedAt: now, StartedAt: now, Thinking: "初始分析"}
	sv := &state.SessionView{
		Id:       "sess-run-mig",
		Messages: []*statetranscript.ChatMessage{m1, m2},
		Cancel:   func() {},
	}
	p := theme.Compute(false, s.Hex("#339cff"), 0)

	// hostSlot 模拟 embedded-tail 从工具汇总行（slot=0）迁移至新插入工具胶囊行（slot=1）。
	hostSlot := ui.NewSignal(0)
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
			ui.Box().Key("pill-1").Style(s.Height(26), s.Padding(0, 10), s.Align(s.Center), s.Background(p.Card)).Children(func() {
				ui.Text("查看 2 个文件").Style(s.FontSize(12.5), s.TextColor(p.Ink))
			})
			ui.DynamicOn(hostSlot.Get, func(slot int) {
				if slot == 1 {
					ui.Box().Key("pill-2").Style(s.Margin(10, 0, 0, 0), s.Height(26), s.Padding(0, 10), s.Align(s.Center), s.Background(p.Card)).Children(func() {
						ui.Text("正在更新待办").Style(s.FontSize(12.5), s.TextColor(p.Ink))
					})
				}
				ui.Column().Key("tail-wrap").Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0)).Children(func() {
					chatrun.BuildRunningIndicatorForLive(a, sv, cp, func() []*statetranscript.ChatMessage { return sv.Messages }, func() *statetranscript.ChatMessage { return sv.Messages[len(sv.Messages)-1] })
				})
			})
		})
	}, 680, 220)
	tt.SetLocale("zh-Hans")

	// 1. 推进流式思考攒稳 tok/s 并等待首次到达淡入完全落定。
	for range 5 {
		m2.Thinking += "持续分析代码与运行行状态，确保速率读数稳定显示。"
		m2.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Frame()
		tt.Advance(350 * time.Millisecond)
	}
	tokBefore, ok := findRunningTextRect(tt, func(s string) bool { return strings.Contains(s, "tok/s") })
	if !ok {
		t.Fatalf("迁移前应稳定显示 tok/s，实际 texts=%q", tt.Texts())
	}
	inkBefore, minBefore := measureTextInk(tt, tokBefore)
	if inkBefore < 40 || minBefore > 180 {
		t.Fatalf("迁移前 tok/s 应全亮可见：ink=%d minLuma=%d", inkBefore, minBefore)
	}

	// 2. 同一回合追加 todo_write 工具并迁移运行行宿主（slot 0 -> 1）。
	todoIn, _ := json.Marshal(map[string]any{"todos": []map[string]any{{"id": "1", "content": "核对状态", "status": "in_progress"}}})
	m2.ToolCalls = []*statetranscript.ToolCallEntry{{Id: "tc-todo-1", Name: "todo_write", Input: todoIn, StartedAt: c.Now()}}
	m2.SyncStream(true)
	hostSlot.Set(1)
	a.ViewSignal(sv.Id, sv).BumpMessages()

	// 3. 逐帧（F0_0ms..F5_80ms）核验：运行行亮度零骤暗且坐标严格位于新胶囊下方无压盖。
	for step := 0; step <= 5; step++ {
		if step == 0 {
			tt.Frame()
		} else {
			tt.Advance(16 * time.Millisecond)
		}
		pill2Rect, okPill := tt.Find("正在更新待办")
		if !okPill {
			t.Fatalf("第 %d 帧未找到新胶囊「正在更新待办」", step)
		}
		tokNow, okTok := findRunningTextRect(tt, func(s string) bool { return strings.Contains(s, "tok/s") })
		if !okTok {
			t.Fatalf("迁移后第 %d 帧丢失 tok/s，texts=%q", step, tt.Texts())
		}
		if pill2Rect.Y+pill2Rect.H > tokNow.Y+0.5 {
			t.Fatalf("第 %d 帧新工具胶囊与下方运行行压盖：pill2=%+v tok=%+v", step, pill2Rect, tokNow)
		}
		inkNow, minNow := measureTextInk(tt, tokNow)
		if inkNow < inkBefore*7/10 || minNow > minBefore+25 {
			t.Fatalf("迁移后第 %d 帧运行行发生骤暗闪隐：before(ink=%d,min=%d) now(ink=%d,min=%d)",
				step, inkBefore, minBefore, inkNow, minNow)
		}
	}
	assertCleanReactiveExt(t, tt)
}

// TestRunningRowReducedMotionInstantMount 验证 ReduceMotion 下首次挂载即满亮无淡入延迟。
func TestRunningRowReducedMotionInstantMount(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{CurrentID: "sess-run-red"}
	a.Prefs.SetReduceMotion("on")
	cp := a.EnsurePanes().Primary
	cp.SessionID = "sess-run-red"
	msg := &statetranscript.ChatMessage{Id: 20, Seq: 1, Done: false, CreatedAt: now, StartedAt: now, Thinking: "reduced motion"}
	sv := &state.SessionView{Id: "sess-run-red", Messages: []*statetranscript.ChatMessage{msg}, Cancel: func() {}}
	p := theme.Compute(false, s.Hex("#339cff"), 0)

	tt := ui.NewTester(func() {
		a.BindWindowMotion(ui.Current())
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
			chatrun.BuildRunningIndicatorForLive(a, sv, cp, func() []*statetranscript.ChatMessage { return sv.Messages }, func() *statetranscript.ChatMessage { return msg })
		})
	}, 480, 80)
	tt.Frame()
	elRect, ok := findRunningTextRect(tt, func(s string) bool { return strings.HasSuffix(s, "s") })
	if !ok {
		t.Fatalf("ReduceMotion 首帧应立即渲染计时，texts=%q", tt.Texts())
	}
	ink, minLuma := measureTextInk(tt, elRect)
	if ink < 10 || minLuma > 180 {
		t.Fatalf("ReduceMotion 首帧应满亮渲染：ink=%d minLuma=%d", ink, minLuma)
	}
	assertCleanReactiveExt(t, tt)
}

// TestRunningRowZeroBlankPhraseFramesOnRetryAndPhaseSwap 验证流式状态栏在重试态及多阶段切句逐帧过渡中，
// 星标右侧永远保持可见非空文案，绝不出现「星标在转但右侧彻底空白」的死区帧（#021-6c）。
func TestRunningRowZeroBlankPhraseFramesOnRetryAndPhaseSwap(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{CurrentID: "sess-run-blank"}
	a.Prefs.SetReduceMotion("off")
	cp := a.EnsurePanes().Primary
	cp.SessionID = "sess-run-blank"
	msg := &statetranscript.ChatMessage{Id: 30, Seq: 1, Done: false, CreatedAt: now, StartedAt: now, Thinking: "梳理上下文"}
	sv := &state.SessionView{Id: "sess-run-blank", Messages: []*statetranscript.ChatMessage{msg}, Cancel: func() {}}
	p := theme.Compute(false, s.Hex("#339cff"), 0)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(p.Shell)).Children(func() {
			chatrun.BuildRunningIndicatorForLive(a, sv, cp, func() []*statetranscript.ChatMessage { return sv.Messages }, func() *statetranscript.ChatMessage { return msg })
		})
	}, 520, 80)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	for range 16 {
		tt.Advance(16 * time.Millisecond)
	}

	assertPhraseVisible := func(stage string) {
		t.Helper()
		// 扫描状态文案区域（避开最左星标 0..38px，覆盖文案核心带 X=38..360）。
		ink, _ := measureTextInk(tt, ui.Rect{X: 38, Y: 10, W: 320, H: 40})
		if ink < 8 {
			t.Fatalf("%s 阶段星标右侧文案区域出现空白死区帧：ink=%d texts=%q", stage, ink, tt.Texts())
		}
	}

	// 1. 切到 retrying 态：星标后仍必须保持非空可读文案（旧实现返回空 phraseSnap{} 导致彻底空白）。
	msg.Thinking = ""
	msg.Retry = &llm.RetryNotice{Attempt: 2, MaxAttempts: 5}
	a.ViewSignal(sv.Id, sv).BumpMessages()
	for i := range 22 {
		tt.Advance(16 * time.Millisecond)
		assertPhraseVisible("retrying_frame_" + string(rune('a'+i%26)))
	}

	// 2. 从 retrying 切到工具执行中，再到流式输出正文：逐 16ms 核验交接帧绝不跌穿为 0 墨水空白死区。
	msg.Retry = nil
	msg.ToolCalls = []*statetranscript.ToolCallEntry{{Id: "tc-r1", Name: "read", Pending: true}}
	a.ViewSignal(sv.Id, sv).BumpMessages()
	for i := range 22 {
		tt.Advance(16 * time.Millisecond)
		assertPhraseVisible("tool_swap_frame_" + string(rune('a'+i%26)))
	}

	msg.ToolCalls[0].Pending = false
	msg.ToolCalls[0].Done = true
	msg.Text = "正在生成最终总结"
	a.ViewSignal(sv.Id, sv).BumpMessages()
	for i := range 22 {
		tt.Advance(16 * time.Millisecond)
		assertPhraseVisible("streaming_swap_frame_" + string(rune('a'+i%26)))
	}
	assertCleanReactiveExt(t, tt)
}
