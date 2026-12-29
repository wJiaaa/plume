// chat_running_narrow_test.go 验证 UI-06：运行态元信息行与交接浮层严格锁死单行 28px、不换行不跳动，
// 在窄宽屏下均保持短语可读，次要读数按优先级平滑收起，且动画全过程零信号泄漏。
package running

import (
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/ui/tokens/theme"
)

func TestNarrowRunningRowSingleLine28pxAndPriorityCollapse(t *testing.T) {
	now := time.Now()
	reply := &statetranscript.ChatMessage{
		Id: 1, Seq: 2, Mine: false, Done: false, ModelID: "claude-sonnet-4-5",
		StartedAt: now.Add(-28 * time.Second),
		Thinking:  "正在梳理章节结构与数据核验要点，确保关键指标全部对齐。",
		ToolCalls: []*statetranscript.ToolCallEntry{{
			Id:        "tc-long",
			Name:      "read_file",
			Input:     json.RawMessage(`{"path":"internal/app/chat/running/chat_running_view.go"}`),
			StartedAt: now.Add(-4 * time.Second),
			Done:      false,
		}},
	}
	sv := &state.SessionView{
		Id:       "sess-ui06",
		Messages: []*statetranscript.ChatMessage{reply},
		TurnRun: statetranscript.TurnRunMetrics{
			StartedAt:    now.Add(-28 * time.Second),
			ProgressAt:   now.Add(-1 * time.Second),
			SeenProgress: true,
			LiveRate:     35.2,
			Arrivals:     anim.AppendTextArrival(nil, now, 42),
		},
	}
	a := &state.App{
		CurrentID: sv.Id,
		Views:     map[string]*state.SessionView{sv.Id: sv},
	}
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeChild)
	cp.SessionID = sv.Id

	for _, width := range []float32{220, 280, 360, 640} {
		w := width
		var wrapSize ui.Reader[ui.Size]
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(w), s.Padding(8)).Children(func() {
				wrap := ui.Box().Style(s.Width(s.Fill))
				wrapSize = wrap.Size()
				wrap.Children(func() {
					BuildRunningIndicatorFor(a, sv, cp, []*statetranscript.ChatMessage{reply}, reply)
				})
			})
		}, w, 120)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		tt.Frame()
		tt.Frame()
		if dir := strings.TrimSpace(os.Getenv("PLUME_VISUAL_AUDIT_DIR")); dir != "" && (w == 280 || w == 640) {
			_ = os.MkdirAll(dir, 0o755)
			if f, err := os.Create(filepath.Join(dir, fmt.Sprintf("running_row_w%.0f.png", w))); err == nil {
				_ = png.Encode(f, tt.Image())
				_ = f.Close()
			}
		}

		sz := wrapSize.Peek()
		if sz.Height != runningRowHeight {
			t.Fatalf("width=%.0f: 运行指示行必须严格恒为 %.0fpx 单行禁止折行，实际高度 %.1f", w, runningRowHeight, sz.Height)
		}

		// 短语必须真实可见且宽度 > 20px，所有文本严格位于 28px 单行且不超宽。
		foundPhrase := false
		for _, acc := range tt.AccessAll() {
			if acc.Role != ui.RoleText || strings.TrimSpace(acc.Name) == "" {
				continue
			}
			r := acc.Bounds
			if r.W <= 0 || r.H <= 0 {
				continue
			}
			if acc.Name != "·" && !strings.HasSuffix(acc.Name, "s") && !strings.Contains(acc.Name, "tokens") && !strings.Contains(acc.Name, "tok/s") && r.W > 20 {
				foundPhrase = true
			}
			if r.Y < 8-1 || r.Y+r.H > 8+runningRowHeight+1 {
				t.Fatalf("width=%.0f: 文本 %q 发生折行或越出行高范围：text=%v", w, acc.Name, r)
			}
			if r.X+r.W > w+1 {
				t.Fatalf("width=%.0f: 文本 %q 超出宽度边界：text=%v", w, acc.Name, r)
			}
		}
		if !foundPhrase {
			t.Fatalf("width=%.0f: 运行短语不应被压扁或消失，texts=%q", w, tt.Texts())
		}

		// 窄屏（280px）应保留耗时但收起低优先级 tok/s，避免挤爆行尾；宽屏（640px）应全部展开。
		joined := strings.Join(tt.Texts(), " ")
		if w == 280 && strings.Contains(joined, "tok/s") {
			t.Fatalf("width=280 窄屏应优先收起低优先级 tok/s 读数，实际 texts=%q", tt.Texts())
		}
		if w == 640 && !strings.Contains(joined, "tokens") {
			t.Fatalf("width=640 宽屏应完整展示 tokens 读数，实际 texts=%q", tt.Texts())
		}
		if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
			t.Fatalf("width=%.0f: 信号图异常 untracked=%v staticEffects=%v", w, tt.Untracked(), tt.StaticEffects())
		}
	}
}

func TestRunningHandoffOverlayStaysSingleLine28pxInNarrowPane(t *testing.T) {
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = false
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeChild)
	cp.SessionID = "sess-handoff-narrow"
	snap := HandoffSnapshot{
		TurnKey:     7,
		ModelID:     "claude-sonnet-4-5",
		Phrase:      "正在读取一个非常非常长的文件路径并核对全部样式和交互状态",
		ElapsedText: "18m 21s",
		TokensText:  "↓ 87.1k tokens",
		RateText:    "35.2 tok/s",
		ShowTrace:   true,
		Arrivals:    anim.AppendTextArrival(nil, time.Now(), 60),
		StatusText:  "响应较慢",
		StatusWarn:  true,
	}

	const narrowW float32 = 260
	visibleSig := ui.NewSignal(false)
	var motion HandoffMotion
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Box().Style(s.Width(narrowW), s.Height(80), s.Padding(8)).Children(func() {
			motion = BuildHandoffOverlay(cp, 99, snap, visibleSig.Get, func() bool { return false })
		})
	}, narrowW, 80)
	tt.Frame()
	tt.Frame()

	// 交接浮层虽无障碍隐藏，但文本节点仍由 tt.Texts()/tt.Find 可查，验证不折行压盖第二行正文区域（Y < 28）。
	for _, tx := range tt.Texts() {
		if strings.TrimSpace(tx) == "" {
			continue
		}
		if r, ok := tt.Find(tx); ok && r.W > 0 && r.H > 0 {
			if r.Y+r.H > runningRowHeight+2 {
				t.Fatalf("交接浮层文本 %q 发生折行越出 28px 单行压盖流式正文：rect=%v", tx, r)
			}
			if r.X+r.W > narrowW+1 {
				t.Fatalf("交接浮层文本 %q 超出窄屏右边界：rect=%v", tx, r)
			}
		}
	}
	// 触发首段正文到达并推进交接动画，确认旧浮层卸载、透明度先就位且零信号异常。
	visibleSig.Set(true)
	for range 10 {
		tt.Advance(24 * time.Millisecond)
		tt.Frame()
	}
	if motion.OverlayAlive.Peek() || motion.ReplyAlpha.Peek() < 0.99 {
		t.Fatalf("交接过渡 240ms 后应已卸载浮层且正文满亮：alive=%v replyAlpha=%.2f", motion.OverlayAlive.Peek(), motion.ReplyAlpha.Peek())
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("交接浮层信号异常 untracked=%v staticEffects=%v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestHandoffOverlayReplySpringAndReducedMotion(t *testing.T) {
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = false
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeChild)
	cp.SessionID = "sess-handoff-spring"
	snap := HandoffSnapshot{
		TurnKey: 11,
		ModelID: "claude-sonnet-4-5",
		Phrase:  "正在组织回复",
	}

	visibleSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(false)
	var hm HandoffMotion
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Box().Style(s.Width(420), s.Height(80)).Children(func() {
			hm = BuildHandoffOverlay(cp, 101, snap, visibleSig.Get, reducedSig.Get)
		})
	}, 420, 80)
	tt.Frame()

	if pose := hm.ReplyPose.Peek(); pose.Y != 10 {
		t.Fatalf("初始正文偏移应为 10px，got=%+v", pose)
	}

	visibleSig.Set(true)
	// Advance(d) 末尾会额外推进 1 帧(16ms)，单次 Advance(384ms) 精确抵达 400ms（40ms 错峰延迟 + 360ms 弹簧过冲峰附近）。
	tt.Advance(384 * time.Millisecond)
	if hm.OverlayAlive.Peek() || hm.ReplyAlpha.Peek() < 0.99 {
		t.Fatalf("400ms 时浮层应已退出且正文透明度拉满：alive=%v alpha=%.2f", hm.OverlayAlive.Peek(), hm.ReplyAlpha.Peek())
	}
	if y := hm.ReplyPose.Peek().Y; y >= -1.0 {
		t.Fatalf("400ms 时正文应处于弹簧向上过冲区间(y<-1.0)，got=%.2f", y)
	}

	// 再推进 800ms（累计 > 1140ms），弹簧精确归零停帧。
	tt.Advance(800 * time.Millisecond)
	if pose := hm.ReplyPose.Peek(); pose != (s.Transform{}) {
		t.Fatalf("1200ms 后弹簧应精确归零停帧，got=%+v", pose)
	}

	// 验证运行中途热切开启减弱动效立即归零。
	visibleSig2 := ui.NewSignal(false)
	reducedSig2 := ui.NewSignal(false)
	var hm2 HandoffMotion
	tt2 := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Box().Style(s.Width(420), s.Height(80)).Children(func() {
			hm2 = BuildHandoffOverlay(cp, 102, snap, visibleSig2.Get, reducedSig2.Get)
		})
	}, 420, 80)
	tt2.Frame()
	visibleSig2.Set(true)
	tt2.Frame()
	tt2.Advance(100 * time.Millisecond)
	reducedSig2.Set(true)
	tt2.Advance(20 * time.Millisecond)
	if hm2.OverlayAlive.Peek() || hm2.ReplyAlpha.Peek() != 1 || hm2.ReplyPose.Peek() != (s.Transform{}) {
		t.Fatalf("热切减弱动效后应立即归零：alive=%v alpha=%.2f pose=%+v", hm2.OverlayAlive.Peek(), hm2.ReplyAlpha.Peek(), hm2.ReplyPose.Peek())
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 || len(tt2.Untracked()) > 0 || len(tt2.StaticEffects()) > 0 {
		t.Fatalf("交接弹簧测试存在信号异常")
	}
}

func TestRunningRowMotionActiveHeightAndSignalsClean(t *testing.T) {
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = false
	now := time.Now()
	reply := &statetranscript.ChatMessage{
		Id: 2, Seq: 2, Mine: false, Done: false, ModelID: "gpt-5",
		StartedAt: now.Add(-12 * time.Second),
		Thinking:  "深入分析并发状态与渲染管线性能。",
	}
	sv := &state.SessionView{
		Id:       "sess-motion",
		Messages: []*statetranscript.ChatMessage{reply},
		TurnRun: statetranscript.TurnRunMetrics{
			StartedAt:    now.Add(-12 * time.Second),
			ProgressAt:   now,
			SeenProgress: true,
			LiveRate:     41.0,
		},
	}
	a := &state.App{
		CurrentID: sv.Id,
		Views:     map[string]*state.SessionView{sv.Id: sv},
	}
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeChild)
	cp.SessionID = sv.Id
	widthSig := ui.NewSignal(float32(520))
	var wrapSize ui.Reader[ui.Size]

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(func() s.Length { return s.Px(widthSig.Get()) }), s.Padding(8)).Children(func() {
			wrap := ui.Box().Style(s.Width(s.Fill))
			wrapSize = wrap.Size()
			wrap.Children(func() {
				BuildRunningIndicatorFor(a, sv, cp, []*statetranscript.ChatMessage{reply}, reply)
			})
		})
	}, 540, 100)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 从宽屏动态缩窄到 260px，再推进动画帧，验证高度恒为 28px 且零信号泄漏。
	widthSig.Set(260)
	for range 8 {
		tt.Advance(32 * time.Millisecond)
		tt.Frame()
		if h := wrapSize.Peek().Height; h != runningRowHeight {
			t.Fatalf("动态缩窄动画帧高度发生跳动：got=%.1f want=%.1f", h, runningRowHeight)
		}
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("运行行动画过程信号异常 untracked=%v staticEffects=%v", tt.Untracked(), tt.StaticEffects())
	}
}
