// reply_reveal_gate_test.go 验证真实转录挂载下前台流式回复的 LiveMounts、快收尾播完回调与卸载释放闭环。
package transcript

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

func TestTranscriptReplyRevealGateFastTailWaiterAndUnmountRelease(t *testing.T) {
	a := newWiringTestApp()
	cfg := markdown.DefaultStreamTextConfig()
	a.Prefs.SetStreamText(cfg)
	a.Prefs.SetReduceMotion("off")

	now := time.Date(2026, 12, 17, 23, 20, 0, 0, time.Local)
	longText := strings.Repeat("澳门气象局四日预报与实况读数对比说明，多云有微风。", 18)
	user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Done: true, Text: "12 月 13 号呢", CreatedAt: now}
	reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false, ModelID: "deepseek-v4.1-flash", CreatedAt: now, StartedAt: now}
	sv := &state.SessionView{Id: "sess-reveal-gate", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
	a.CurrentID = sv.Id
	a.Views = map[string]*state.SessionView{sv.Id: sv}

	p := theme.Compute(false, s.RGB(59, 130, 246), 0)
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildTranscript(a, &Host{}, sv)
		})
	}, 720, 420)
	defer tt.Close()
	tt.SetLocale("zh-Hans")

	tt.Frame()
	// 模拟高速模型瞬间写入大段文本并结束流，同时交接门控开启快收尾等待播完。
	reply.Text = longText
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Advance(32 * time.Millisecond)
	tt.Frame()

	if reply.RevealGate.LiveMounts != 1 {
		t.Fatalf("流式回复挂载后 LiveMounts 应为 1，got=%d", reply.RevealGate.LiveMounts)
	}
	if !reply.NeedsRevealHandoff(false, a.HasAtEndTranscript(sv)) {
		t.Fatalf("高速回复尚有大量未播字数时应要求交接等待：settled=%v pace=%v revealed=%d/%d", reply.RevealGate.Settled, reply.Pace != nil, reply.RevealedPrefix, len(reply.Text))
	}

	settledAt := time.Duration(-1)
	elapsed := time.Duration(0)
	reply.Done = true
	reply.FinishedAt = now.Add(time.Second)
	reply.ArmFastTailReveal()
	reply.SyncStream(true)
	reply.AddRevealWaiter(func() {
		settledAt = elapsed
	})
	sv.Cancel = nil
	a.ViewSignal(sv.Id, sv).BumpRunning()
	a.ViewSignal(sv.Id, sv).BumpMessages()

	// 前 160ms 内仍在快收尾扫字，回调不得提前触发。
	for range 5 {
		tt.Advance(32 * time.Millisecond)
		elapsed += 32 * time.Millisecond
		tt.Frame()
	}
	if settledAt >= 0 {
		t.Fatalf("回复尚未播完前交接回调不应提前触发：settledAt=%v revealed=%d/%d", settledAt, reply.RevealedPrefix, len(reply.Text))
	}

	// 推进到 1.2s 内（快收尾 ~420ms + 淡入 ~400ms）：应顺利触发播完回调，且远早于常规 3.5s 长尾。
	for elapsed < 1200*time.Millisecond && settledAt < 0 {
		tt.Advance(32 * time.Millisecond)
		elapsed += 32 * time.Millisecond
		tt.Frame()
	}
	if settledAt < 0 {
		t.Fatalf("快收尾应在 1.2s 内完成显影并触发交接回调：revealed=%d/%d pace=%v settled=%v", reply.RevealedPrefix, len(reply.Text), reply.Pace != nil, reply.RevealGate.Settled)
	}
	if reply.NeedsRevealHandoff(false, a.HasAtEndTranscript(sv)) {
		t.Fatal("播完后 NeedsRevealHandoff 应返回 false")
	}
	assertTranscriptCleanReactive(t, tt)
}

func TestTranscriptReplyRevealGateReleasesWaiterOnUnmount(t *testing.T) {
	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("off")

	now := time.Date(2026, 12, 17, 23, 21, 0, 0, time.Local)
	longText := strings.Repeat("切走会话时的未播完文本内容，", 24)
	user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Done: true, Text: "问", CreatedAt: now}
	reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false, Text: longText, ModelID: "deepseek-v4.1-flash", CreatedAt: now, StartedAt: now}
	sv := &state.SessionView{Id: "sess-reveal-unmount", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
	a.CurrentID = sv.Id
	a.Views = map[string]*state.SessionView{sv.Id: sv}

	mountedSig := ui.NewSignal(true)
	p := theme.Compute(false, s.RGB(59, 130, 246), 0)
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Show(mountedSig.Get, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				BuildTranscript(a, &Host{}, sv)
			})
		})
	}, 720, 420)
	defer tt.Close()

	tt.Frame()
	if reply.RevealGate.LiveMounts != 1 {
		t.Fatalf("挂载后 LiveMounts 应为 1，got=%d", reply.RevealGate.LiveMounts)
	}
	woke := false
	reply.AddRevealWaiter(func() { woke = true })
	if woke {
		t.Fatal("挂载播尾期间不应立即唤醒")
	}

	// 模拟用户切换会话导致转录树卸载：LiveMounts 归零并立即释放等待者，避免后台队列卡死。
	mountedSig.Set(false)
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if reply.RevealGate.LiveMounts != 0 {
		t.Fatalf("卸载后 LiveMounts 应归零，got=%d", reply.RevealGate.LiveMounts)
	}
	if !woke {
		t.Fatal("卸载后必须立即唤醒挂起的交接等待者")
	}
	assertTranscriptCleanReactive(t, tt)
}

func TestTranscriptReplyRevealGateFastTailSettlesWithoutDoneOrTools(t *testing.T) {
	a := newWiringTestApp()
	cfg := markdown.DefaultStreamTextConfig()
	a.Prefs.SetStreamText(cfg)
	a.Prefs.SetReduceMotion("off")

	now := time.Date(2026, 12, 22, 19, 30, 0, 0, time.Local)
	longText := strings.Repeat("先说明排查背景与备选方向，随后弹出提问卡等待确认。", 16)
	user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Done: true, Text: "帮我选个方案", CreatedAt: now}
	reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false, ModelID: "deepseek-v4.1-flash", CreatedAt: now, StartedAt: now}
	sv := &state.SessionView{Id: "sess-reveal-ask-gate", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
	a.CurrentID = sv.Id
	a.Views = map[string]*state.SessionView{sv.Id: sv}

	p := theme.Compute(false, s.RGB(59, 130, 246), 0)
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildTranscript(a, &Host{}, sv)
		})
	}, 720, 420)
	defer tt.Close()
	tt.SetLocale("zh-Hans")

	tt.Frame()
	reply.Text = longText
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Advance(32 * time.Millisecond)
	tt.Frame()

	// 工具尚未结束（Done=false）且尚未挂载 ToolCalls 的边界情形下，开启 FastTail 仍须触发快收尾并最终唤醒等待者。
	settledAt := time.Duration(-1)
	elapsed := time.Duration(0)
	reply.ArmFastTailReveal()
	reply.SyncStream(true)
	reply.AddRevealWaiter(func() {
		settledAt = elapsed
	})
	a.ViewSignal(sv.Id, sv).BumpMessages()

	for range 4 {
		tt.Advance(32 * time.Millisecond)
		elapsed += 32 * time.Millisecond
		tt.Frame()
	}
	if settledAt >= 0 {
		t.Fatalf("流式快收尾未完成前不应提前唤醒提问卡等待者：settledAt=%v revealed=%d/%d", settledAt, reply.RevealedPrefix, len(reply.Text))
	}

	for elapsed < 1200*time.Millisecond && settledAt < 0 {
		tt.Advance(32 * time.Millisecond)
		elapsed += 32 * time.Millisecond
		tt.Frame()
	}
	if settledAt < 0 {
		t.Fatalf("未置 Done 时开启 FastTail 应在 1.2s 内完成快收尾并唤醒等待者：revealed=%d/%d pace=%v settled=%v", reply.RevealedPrefix, len(reply.Text), reply.Pace != nil, reply.RevealGate.Settled)
	}
	if reply.Done {
		t.Fatal("仅触发 FastTail 交接不应篡改消息 Done 状态")
	}
	assertTranscriptCleanReactive(t, tt)
}

func TestTranscriptReplyRevealGateFirstFrameBeforeMountAndListUnmount(t *testing.T) {
	t.Run("首字写入后尚未渲染首帧时仍须等待挂载并播完快收尾", func(t *testing.T) {
		a := newWiringTestApp()
		cfg := markdown.DefaultStreamTextConfig()
		a.Prefs.SetStreamText(cfg)
		a.Prefs.SetReduceMotion("off")

		now := time.Date(2026, 12, 22, 19, 55, 0, 0, time.Local)
		user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Done: true, Text: "确认一下", CreatedAt: now}
		reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false, ModelID: "deepseek-v4.1-flash", CreatedAt: now, StartedAt: now}
		sv := &state.SessionView{Id: "sess-first-frame-gate", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
		a.CurrentID = sv.Id
		a.Views = map[string]*state.SessionView{sv.Id: sv}

		p := theme.Compute(false, s.RGB(59, 130, 246), 0)
		tt := ui.NewTester(func() {
			c := ui.Current()
			theme.Bind(theme.StaticReader(p))
			c.Root().Style(s.Background(p.Shell))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				BuildTranscript(a, &Host{}, sv)
			})
		}, 720, 420)
		defer tt.Close()
		tt.SetLocale("zh-Hans")

		// 首帧挂载对话流列表时 reply.Text 尚为空，ItemReply 还未挂载（LiveMounts==0）。
		tt.Frame()
		if !a.HasAtEndTranscript(sv) {
			t.Fatal("已挂载停底对话流列表时 HasAtEndTranscript 应返回 true")
		}
		if reply.RevealGate.LiveMounts != 0 || reply.RevealGate.EverMounted {
			t.Fatalf("空回复首帧不应挂载流式节点：mounts=%d ever=%v", reply.RevealGate.LiveMounts, reply.RevealGate.EverMounted)
		}

		// 模拟极快模型在下一帧渲染前写入短引导语并立即发起提问卡。
		reply.Text = strings.Repeat("在修改之前先跟你确认几个细节问题。", 10)
		reply.SyncStream(true)
		if !reply.NeedsRevealHandoff(false, a.HasAtEndTranscript(sv)) {
			t.Fatal("首字已写入且活跃停底对话流已挂载时，首帧前仍必须要求等待播尾")
		}
		wokeAt := time.Duration(-1)
		elapsed := time.Duration(0)
		reply.ArmFastTailReveal()
		reply.AddRevealWaiter(func() {
			wokeAt = elapsed
		})
		if wokeAt >= 0 {
			t.Fatal("等待首帧挂载期间 waiter 不得提前触发")
		}
		a.ViewSignal(sv.Id, sv).BumpMessages()

		// 首帧挂载后应先播放快收尾动画，不得在第 0 帧提前弹出。
		tt.Advance(16 * time.Millisecond)
		elapsed += 16 * time.Millisecond
		tt.Frame()
		if reply.RevealGate.LiveMounts != 1 || !reply.RevealGate.EverMounted {
			t.Fatalf("首帧渲染后流式回复应已挂载：mounts=%d ever=%v", reply.RevealGate.LiveMounts, reply.RevealGate.EverMounted)
		}
		if wokeAt >= 0 {
			t.Fatalf("首帧刚开始播放动画时不应提前唤醒 waiter：wokeAt=%v", wokeAt)
		}

		for elapsed < 1200*time.Millisecond && wokeAt < 0 {
			tt.Advance(32 * time.Millisecond)
			elapsed += 32 * time.Millisecond
			tt.Frame()
		}
		if wokeAt < 0 {
			t.Fatalf("首帧挂载后应在 1.2s 内完成快收尾并唤醒 waiter：revealed=%d/%d settled=%v", reply.RevealedPrefix, len(reply.Text), reply.RevealGate.Settled)
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("首帧挂载前卸载对话流列表时立即释放等待者不卡死", func(t *testing.T) {
		a := newWiringTestApp()
		a.Prefs.SetReduceMotion("off")
		now := time.Date(2026, 12, 22, 19, 56, 0, 0, time.Local)
		user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Done: true, Text: "问", CreatedAt: now}
		reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false, ModelID: "deepseek-v4.1-flash", CreatedAt: now, StartedAt: now}
		sv := &state.SessionView{Id: "sess-first-frame-unmount", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
		a.CurrentID = sv.Id
		a.Views = map[string]*state.SessionView{sv.Id: sv}

		mountedSig := ui.NewSignal(true)
		p := theme.Compute(false, s.RGB(59, 130, 246), 0)
		tt := ui.NewTester(func() {
			c := ui.Current()
			theme.Bind(theme.StaticReader(p))
			c.Root().Style(s.Background(p.Shell))
			ui.Show(mountedSig.Get, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					BuildTranscript(a, &Host{}, sv)
				})
			})
		}, 720, 420)
		defer tt.Close()

		tt.Frame()
		reply.Text = "还没渲染首帧就切走了会话"
		reply.ArmFastTailReveal()
		woke := false
		reply.AddRevealWaiter(func() { woke = true })
		if woke {
			t.Fatal("列表卸载前不应提前唤醒")
		}

		mountedSig.Set(false)
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if !woke {
			t.Fatal("卸载对话流列表后必须立即释放待首帧挂载的等待者")
		}
		assertTranscriptCleanReactive(t, tt)
	})
}
