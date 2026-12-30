// approval_card_swap_test.go 逐帧验收批准卡、提问卡换下一条：外框一直留着；旧内容 100ms 淡出、高度不动；
// 淡完换成新内容，200ms 从下方 3 像素淡入，裁切高度用不回弹弹簧同步变化（含系统减弱但应用强制关闭的三态场景）；
// 覆盖同高/增高/减高、连续中断、热切减少动效、来源文字变化不重播、切会话瞬切、交接帧按键防误触及群聊点击换卡。
package shell

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

const swapQuestion = "换下一条时这张卡怎么过渡？"

func makeSwapApproval(id, sid, title, cmd string) *state.PendingApproval {
	return &state.PendingApproval{
		Kind: statewf.RequestKindApproval,
		Req: agent.ApprovalRequest{
			ID: id, SessionID: sid, ToolName: "bash",
			Title: title, Summary: cmd, Detail: cmd,
		},
		RespCh: make(chan agent.ApprovalDecision, 1),
	}
}

func makeSwapQuestion(id, sid, q string) *state.PendingApproval {
	return &state.PendingApproval{
		Kind:        statewf.RequestKindQuestion,
		Req:         agent.ApprovalRequest{ID: id, SessionID: sid, Title: q, ToolName: "ask_user"},
		HumanRespCh: make(chan workflow.HumanResponse, 1),
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				Question: q, SelectionMode: "single",
				Options: []workflow.AskOption{
					{Label: "旧内容先淡出", Description: "100ms，原地变淡"},
					{Label: "新内容随后淡入", Description: "200ms，从下方 3 像素升上来"},
					{Label: "高度跟着弹簧走", Description: "不回弹"},
					{Label: "外框一直留着"},
				},
			}},
		},
	}
}

func setupSwapSession(t *testing.T, withMessages bool) (*harness, session.Summary, locales.Messages) {
	t.Helper()
	h := newHarness(t)
	m := locales.In("zh-Hans")
	if dumpTheme() == "dark" {
		h.app.Prefs.SetTheme("dark")
		h.tester.SetDark(true)
	}
	sess, err := h.app.RT.Data.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	v := &state.SessionView{Id: sess.ID}
	if withMessages {
		v.Messages = []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请帮我看下换卡动效", Done: true},
			{Id: 2, Seq: 1, Mine: false, Text: "好的，我先执行一条检查命令。", Done: true},
		}
	}
	h.app.ReplaceSessionList([]session.Summary{sess})
	attachTestSessionView(&h.app.App, sess.ID, v)
	h.app.CommitActiveSession(sess.ID)
	h.app.SyncStageNav()
	return h, sess, m
}

func TestApprovalCardSwapToQueuedQuestion(t *testing.T) {
	skipVisualRasterTestUnderRace(t, "批准卡换卡逐帧像素断言")
	for _, mode := range []string{"motion", "reduced", "sys_reduced_app_off"} {
		reduced := mode == "reduced"
		withMsgs := false
		t.Run(mode, func(t *testing.T) {
			h, sess, m := setupSwapSession(t, withMsgs)
			if reduced {
				h.app.Prefs.SetReduceMotion("on")
			}
			if mode == "sys_reduced_app_off" {
				h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})
				h.app.Prefs.SetReduceMotion("off")
			}
			h.app.AgentRuntime.ClearApprovals()
			h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("swap-approve", sess.ID, m.ToolAskBashTitle(), "echo swap"))
			h.app.AgentRuntime.EnqueueApproval(makeSwapQuestion("swap-ask", sess.ID, swapQuestion))
			h.app.BumpApprovals()
			notifyTestChatSignals(&h.app.App)
			h.notifyAll()
			h.settle()
			dlg, ok := h.tester.AccessByRole(ui.RoleDialog, m.ApprovalDialogLabel(m.ToolAskBashTitle()))
			if !ok {
				t.Fatalf("应先显示批准卡：%q", h.tester.Texts())
			}
			x, y0 := int(dlg.Bounds.X)+5, int(dlg.Bounds.Y+dlg.Bounds.H)-14
			pre := h.tester.Image()
			surface := pre.At(x, y0)
			oldTop, oldBottom := swapFrameEdges(pre, x, y0)
			oldH := oldBottom - oldTop
			oldRect := image.Rect(int(dlg.Bounds.X)+16, oldTop+4, int(dlg.Bounds.X+dlg.Bounds.W)-16, oldBottom-6)
			oldFull := swapInk(pre, oldRect, surface)
			if oldFull == 0 {
				t.Fatal("批准卡里应有内容")
			}
			oldTitle, okOldTitle := h.tester.Find("echo swap")
			if !okOldTitle {
				t.Fatal("批准卡命令应可见")
			}
			dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_SHOTS"))
			shot := func(i int) {
				if dir != "" && (mode == "motion" || mode == "reduced") {
					dumpMenuShot(t, dir, fmt.Sprintf("card-swap-%s-f%02d-%s", mode, i, dumpTheme()), h.tester)
				}
			}
			shot(0)

			// 批准卡处理掉，排着的提问卡接上。
			h.app.AgentRuntime.RemoveApprovalAt(0)
			h.app.BumpApprovals()
			notifyTestChatSignals(&h.app.App)
			h.notifyAll()
			type frameRec struct {
				img      *image.RGBA
				top      int
				bottom   int
				height   int
				header   ui.Rect
				hasTitle bool
				oldPos   ui.Rect
				hasOld   bool
			}
			var recs []frameRec
			for i := range 45 {
				h.tester.Frame()
				img := h.tester.Image()
				curY := y0
				if img.At(x, curY) != surface {
					curY = oldTop + 14
				}
				top, bot := swapFrameEdges(img, x, curY)
				if img.At(x, curY) != surface {
					t.Fatalf("第 %d 帧外框应一直在、不跟着淡：底色 %v→%v", i+1, surface, img.At(x, curY))
				}
				hdr, okHdr := h.tester.Find(swapQuestion)
				oldPos, hasOld := h.tester.Find("echo swap")
				recs = append(recs, frameRec{img: img, top: top, bottom: bot, height: bot - top, header: hdr, hasTitle: okHdr, oldPos: oldPos, hasOld: hasOld})
				if !reduced && slices.Contains([]int{1, 3, 6, 7, 10, 13, 18, 26, 40}, i+1) {
					shot(i + 1)
				}
			}
			final := recs[len(recs)-1]
			if !final.hasTitle {
				t.Fatalf("最后应显示提问卡：%q", h.tester.Texts())
			}
			if h.tester.HasText("echo swap") {
				t.Fatal("旧的批准卡应撤掉")
			}
			newH := final.height
			if newH <= oldH {
				t.Fatalf("提问卡应比批准卡高：%d → %d", oldH, newH)
			}
			if withMsgs && final.bottom != oldBottom {
				t.Fatalf("对话页外框底边应固定不动：%d → %d", oldBottom, final.bottom)
			}
			headerPx := func(r ui.Rect) image.Rectangle {
				return image.Rect(int(r.X)-1, int(r.Y)-1, int(r.X+r.W)+2, int(r.Y+r.H)+2)
			}
			headerFull := swapInk(final.img, headerPx(final.header), surface)
			if headerFull == 0 {
				t.Fatal("提问卡的问题应画出来")
			}

			if reduced {
				first := recs[0]
				if first.height != newH || first.top != final.top || swapInk(first.img, headerPx(first.header), surface) != headerFull {
					t.Fatalf("减少动效时第一帧就该是最后的样子：高 %d（应 %d）", first.height, newH)
				}
				if d := slotDiff(first.img, final.img, image.Rect(x-5, final.top-1, int(dlg.Bounds.X+dlg.Bounds.W), final.bottom+1)); d != 0 {
					t.Fatalf("减少动效时第一帧和最后一帧应一模一样：差 %d 像素", d)
				}
				shot(1)
				return
			}

			// 旧内容淡出阶段：外框上下边与旧命令坐标不动，像素单调变淡，中间帧 >= 4，淡完交接帧内空白。
			blank := -1
			prevOld := oldFull
			partial := 0
			for i, r := range recs {
				if r.hasTitle {
					// 避开外框底部 5px 内毛玻璃（alpha=0.96）透出的背景微差（{255,255,255}→{254,254,254}，与 pre 帧一致）。
					inner := image.Rect(oldRect.Min.X, r.top+4, oldRect.Max.X, r.bottom-6)
					if d := swapInnerInk(r.img, x, inner); d != 0 {
						t.Fatalf("第 %d 帧刚换上新卡时内部应为空白：ink=%d (top=%d bot=%d)", i+1, d, r.top, r.bottom)
					}
					if r.top != oldTop || r.bottom != oldBottom {
						t.Fatalf("第 %d 帧交接帧外框上下边不应先动：(%d,%d)→(%d,%d)", i+1, oldTop, oldBottom, r.top, r.bottom)
					}
					blank = i
					break
				}
				if r.top != oldTop || r.bottom != oldBottom {
					t.Fatalf("第 %d 帧旧内容淡出期间外框上下边不应挪动：(%d,%d)→(%d,%d)", i+1, oldTop, oldBottom, r.top, r.bottom)
				}
				if r.hasOld && (r.oldPos.Y != oldTitle.Y || r.oldPos.X != oldTitle.X) {
					t.Fatalf("第 %d 帧旧内容淡出期间坐标不应挪动：(%.2f,%.2f)→(%.2f,%.2f)", i+1, oldTitle.X, oldTitle.Y, r.oldPos.X, r.oldPos.Y)
				}
				ink := swapInk(r.img, oldRect, surface)
				if ink > prevOld {
					t.Fatalf("第 %d 帧旧内容应越来越淡：%d → %d", i+1, prevOld, ink)
				}
				if ink > 0 && ink < oldFull {
					partial++
				}
				prevOld = ink
			}
			if blank < 0 {
				t.Fatal("未进入新卡交接帧")
			}
			if ms := (blank + 1) * 16; ms < 100 || ms > 132 {
				t.Fatalf("旧内容应淡 100ms 左右，实际 %dms", ms)
			}
			if partial < 4 {
				t.Fatalf("旧内容应一帧帧变淡：中间帧仅 %d", partial)
			}

			// 新内容淡入阶段：标题相对外框从 +3px 回到 0，浓度单调增加，中段半透明，200ms 后归位。
			relFinal := final.header.Y - float32(final.top)
			prevNew := -1
			for j, r := range recs[blank:] {
				ink := swapInk(r.img, headerPx(r.header), surface)
				if ink < prevNew {
					t.Fatalf("空白后第 %d 帧新内容应越来越清楚：%d → %d", j, prevNew, ink)
				}
				prevNew = ink
				rel := r.header.Y - float32(r.top)
				if rel < relFinal-1.01 || rel > relFinal+4.01 {
					t.Fatalf("空白后第 %d 帧问题离外框上边 %.2f，应在 %.2f 附近（+3→0）", j, rel, relFinal)
				}
				switch {
				case j == 0 && (ink != 0 || rel < relFinal+2.0):
					t.Fatalf("新内容应从看不见、低 3 像素开始：ink=%d rel=%.2f final=%.2f", ink, rel, relFinal)
				case j == 6 && (ink*10 < headerFull*3 || ink*20 > headerFull*19):
					t.Fatalf("淡入到一半左右应半透明：%d / %d", ink, headerFull)
				case j >= 14 && (ink != headerFull || absDiffF(rel, relFinal) > 1.0):
					t.Fatalf("200ms 后新内容应完全显出、回到原位：ink=%d/%d rel=%.2f final=%.2f", ink, headerFull, rel, relFinal)
				}
			}

			// 高度单调增高、不冲过头，至少 8 个不同高度；对话页底边全程不变。
			seen := map[int]bool{}
			for i, r := range recs {
				if withMsgs && r.bottom != oldBottom {
					t.Fatalf("第 %d 帧对话页底边挪动：%d → %d", i+1, oldBottom, r.bottom)
				}
				if i > 0 && r.height < recs[i-1].height {
					t.Fatalf("第 %d 帧外框高度回缩：%d → %d", i+1, recs[i-1].height, r.height)
				}
				if r.height > newH {
					t.Fatalf("第 %d 帧外框高度冲过头：%d（终值 %d）", i+1, r.height, newH)
				}
				seen[r.height] = true
			}
			if len(seen) < 8 {
				t.Fatalf("外框高度应连续随弹簧变化：只有 %d 个不同高度", len(seen))
			}
		})
	}
}

func TestApprovalCardSwapShrinkAndInterrupted(t *testing.T) {
	skipVisualRasterTestUnderRace(t, "批准卡缩高与中断逐帧像素断言")
	t.Run("shrink_question_to_approval", func(t *testing.T) {
		h, sess, m := setupSwapSession(t, false)
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeSwapQuestion("q-1", sess.ID, swapQuestion))
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("a-2", sess.ID, m.ToolAskBashTitle(), "echo smaller"))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		dlg, ok := h.tester.AccessByRole(ui.RoleDialog, locales.AskUserCardTitle())
		if !ok {
			t.Fatal("应先显示提问卡")
		}
		x, y0 := int(dlg.Bounds.X)+5, int(dlg.Bounds.Y+dlg.Bounds.H)-14
		pre := h.tester.Image()
		oldTop, oldBottom := swapFrameEdges(pre, x, y0)
		oldH := oldBottom - oldTop

		h.app.AgentRuntime.RemoveApprovalAt(0)
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		seen := map[int]bool{}
		prevH := oldH
		var finalH int
		midY := (oldTop + oldBottom) / 2
		for i := range 45 {
			h.tester.Frame()
			img := h.tester.Image()
			top, bot := swapFrameEdges(img, x, midY)
			ht := bot - top
			if ht > prevH {
				t.Fatalf("第 %d 帧减高过程中高度回弹：%d → %d", i+1, prevH, ht)
			}
			prevH, finalH = ht, ht
			seen[ht] = true
		}
		if finalH >= oldH {
			t.Fatalf("批准卡应比提问卡矮：%d → %d", oldH, finalH)
		}
		if len(seen) < 8 {
			t.Fatalf("减高应有至少 8 个不同高度，实际 %d", len(seen))
		}
	})

	t.Run("same_height_approval_to_approval", func(t *testing.T) {
		h, sess, m := setupSwapSession(t, true)
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("a-1", sess.ID, m.ToolAskBashTitle(), "echo first"))
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("a-2", sess.ID, m.ToolAskBashTitle(), "echo second"))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		h.app.AgentRuntime.RemoveApprovalAt(0)
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		for range 30 {
			h.tester.Frame()
		}
		if h.tester.HasText("echo first") || !h.tester.HasText("echo second") {
			t.Fatalf("同高批准卡换卡后应只显示第二条：%q", h.tester.Texts())
		}
	})

	t.Run("continuous_interrupt_A_B_C", func(t *testing.T) {
		h, sess, m := setupSwapSession(t, true)
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("a-1", sess.ID, m.ToolAskBashTitle(), "echo aaa"))
		h.app.AgentRuntime.EnqueueApproval(makeSwapQuestion("q-2", sess.ID, "中间问题 B"))
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("a-3", sess.ID, m.ToolAskBashTitle(), "echo ccc"))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		// A→B 淡出 3 帧（48ms）时中断切 C。
		h.app.AgentRuntime.RemoveApprovalAt(0)
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		for range 3 {
			h.tester.Frame()
		}
		h.app.AgentRuntime.RemoveApprovalAt(0)
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		for range 35 {
			h.tester.Frame()
		}
		if h.tester.HasText("echo aaa") || h.tester.HasText("中间问题 B") || !h.tester.HasText("echo ccc") {
			t.Fatalf("连续中断后应只挂载最后一条 C：%q", h.tester.Texts())
		}
		// 再测淡入中途（A→B 刚进入 2 帧）中断切 C。
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("a-4", sess.ID, m.ToolAskBashTitle(), "echo ddd"))
		h.app.AgentRuntime.EnqueueApproval(makeSwapQuestion("q-5", sess.ID, "中间问题 E"))
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("a-6", sess.ID, m.ToolAskBashTitle(), "echo fff"))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		h.app.AgentRuntime.RemoveApprovalAt(0)
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		for range 9 {
			h.tester.Frame()
		}
		h.app.AgentRuntime.RemoveApprovalAt(0)
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		for range 40 {
			h.tester.Frame()
		}
		if h.tester.HasText("echo ddd") || h.tester.HasText("中间问题 E") || !h.tester.HasText("echo fff") {
			t.Fatalf("淡入中途连续中断后应只挂载最后一条 F：%q", h.tester.Texts())
		}
	})

	t.Run("hot_toggle_reduce_motion", func(t *testing.T) {
		h, sess, m := setupSwapSession(t, true)
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("a-1", sess.ID, m.ToolAskBashTitle(), "echo before"))
		h.app.AgentRuntime.EnqueueApproval(makeSwapQuestion("q-2", sess.ID, swapQuestion))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		h.app.AgentRuntime.RemoveApprovalAt(0)
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		for range 3 {
			h.tester.Frame()
		}
		// 动画中途开启减少动效，应立刻取消计时器并在当帧完成换树与终态显示。
		h.app.Prefs.SetReduceMotion("on")
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.tester.Frame()
		if !h.tester.HasText(swapQuestion) || h.tester.HasText("echo before") {
			t.Fatalf("热切减少动效后当帧应立即完成换卡：%q", h.tester.Texts())
		}
		first := h.tester.Image()
		h.tester.Advance(400 * time.Millisecond)
		h.tester.Frame()
		second := h.tester.Image()
		if d := slotDiff(first, second, first.Bounds()); d != 0 {
			t.Fatalf("热切减少动效后画面应立即静止，不应继续变化：差 %d 像素", d)
		}
	})

	t.Run("handoff_blocks_key_accident", func(t *testing.T) {
		h, sess, m := setupSwapSession(t, true)
		a1 := makeSwapApproval("a-1", sess.ID, m.ToolAskBashTitle(), "echo guard1")
		a2 := makeSwapApproval("a-2", sess.ID, m.ToolAskBashTitle(), "echo guard2")
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(a1)
		h.app.AgentRuntime.EnqueueApproval(a2)
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		// 第一次 Enter（内部含 1 帧 16ms）处理掉 a1。
		h.tester.Key(0, ui.KeyEnter)
		select {
		case dec := <-a1.RespCh:
			if dec.Verdict != agent.VerdictAllowOnce {
				t.Fatalf("第一条应被允许一次，实际 %+v", dec)
			}
		default:
			t.Fatal("第一次 Enter 应处理第一条")
		}
		// 淡出期（100ms）和刚挂上且 alpha=0 的交接帧（~112ms）连按 Enter，不得误触 a2。
		// 注：tester.Key 自带一帧 16ms，6 次覆盖 32..112ms。
		for i := range 6 {
			h.tester.Key(0, ui.KeyEnter)
			select {
			case dec := <-a2.RespCh:
				t.Fatalf("交接期第 %d 次连按 Enter 不得误触第二条：%v", i+1, dec)
			default:
			}
		}
		if !h.tester.HasText("echo guard2") {
			t.Fatalf("112ms 后应已挂上第二条：%q", h.tester.Texts())
		}
		// 推进至 600ms 弹出防误触冷却期之后并完成显出，Enter 应正常处理 a2。
		h.tester.Advance(650 * time.Millisecond)
		for range 2 {
			h.tester.Frame()
		}
		h.tester.Key(0, ui.KeyEnter)
		select {
		case dec := <-a2.RespCh:
			if dec.Verdict != agent.VerdictAllowOnce {
				t.Fatalf("显出后 Enter 应允许第二条，实际 %+v", dec)
			}
		default:
			t.Fatal("显出后 Enter 应处理第二条")
		}
	})

	t.Run("switch_session_and_source_change", func(t *testing.T) {
		h, s1, m := setupSwapSession(t, true)
		s2, err := h.app.RT.Data.Store.Create(context.Background())
		if err != nil {
			t.Fatalf("create s2: %v", err)
		}
		h.app.ReplaceSessionList(append(h.app.Sessions, s2))
		attachTestSessionView(&h.app.App, s2.ID, &state.SessionView{
			Id: s2.ID,
			Messages: []*statetranscript.ChatMessage{
				{Id: 11, Seq: 0, Mine: true, Text: "第二个会话", Done: true},
				{Id: 12, Seq: 1, Mine: false, Text: "切会话后应立即切换请求卡", Done: true},
			},
		})
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("req-s1", s1.ID, m.ToolAskBashTitle(), "echo session1"))
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("req-s2", s2.ID, m.ToolAskBashTitle(), "echo session2"))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		// 切会话应立即撤下旧请求、展示新会话请求，不播放 100ms 旧卡淡出。
		h.app.CommitActiveSession(s2.ID)
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.tester.Frame()
		if h.tester.HasText("echo session1") || !h.tester.HasText("echo session2") {
			t.Fatalf("切会话应立即切换请求卡，不保留旧会话卡片：%q", h.tester.Texts())
		}
		// 同一 reqID 下来源文字变化不得触发重新入场或隐藏。
		child, err := h.app.RT.Data.Store.Create(context.Background())
		if err != nil {
			t.Fatalf("create child: %v", err)
		}
		child.Title = "旧来源"
		child.ParentSessionID = s2.ID
		child.Owner = "test-child"
		h.app.ReplaceSessionList(append(h.app.Sessions, child))
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeSwapApproval("req-child", child.ID, m.ToolAskBashTitle(), "echo childsrc"))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		child.Title = "新来源"
		h.app.PatchSessionSummary(child.ID, func(s *session.Summary) {
			*s = child
		})
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.tester.Frame()
		if !h.tester.HasText("echo childsrc") || !h.tester.HasText(m.ApprovalFromSource("新来源")) {
			t.Fatalf("来源文案变更后应原地更新来源且保持卡片可见：%q", h.tester.Texts())
		}
	})
}

func absDiffF(a, b float32) float32 {
	if a < b {
		return b - a
	}
	return a - b
}

// swapFrameEdges 在 x 这一列从外框里面的 y0 往上往下找外框的上下边线（兼容两段式审批卡顶部微亮头带及换卡 +3px 滑入间隙）。
func swapFrameEdges(img image.Image, x, y0 int) (top, bottom int) {
	surface := img.At(x, y0)
	same := func(y int, ref color.Color) bool { return swapColorDiff(img.At(x, y), ref) == 0 }
	top, bottom = y0, y0
	for top > img.Bounds().Min.Y && same(top-1, surface) {
		top--
	}
	if top-3 > img.Bounds().Min.Y {
		hdr := img.At(x, top-3)
		if swapColorDiff(hdr, surface) <= 18 && same(top-4, hdr) && same(top-5, hdr) && same(top-6, hdr) {
			t := top - 3
			for t > img.Bounds().Min.Y && same(t-1, hdr) {
				t--
			}
			if span := top - t; span >= 20 && span <= 68 {
				top = t
				// 换卡淡入初帧头带向下偏移 1..3px，上方有 1px 亚像素抗锯齿边及原外框 surface 像素，继续扫回真实顶边。
				if top >= 2 && !same(top-1, surface) && same(top-2, surface) {
					top -= 2
				}
				for top > img.Bounds().Min.Y && same(top-1, surface) {
					top--
				}
			}
		}
	}
	for bottom < img.Bounds().Max.Y-1 && same(bottom+1, surface) {
		bottom++
	}
	return top - 1, bottom + 1
}

// swapInnerInk 按每行左侧空白列 refX 处的毛玻璃底色为基准，消除欢迎页微弱渐变导致的 1 色阶误报，严格断言 == 0。
func swapInnerInk(img image.Image, refX int, r image.Rectangle) int {
	r = r.Intersect(img.Bounds())
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		bg := img.At(refX, y)
		for px := r.Min.X; px < r.Max.X; px++ {
			n += swapColorDiff(img.At(px, y), bg)
		}
	}
	return n
}

// swapInk 是 r 里和外框底色不一样的量。
func swapInk(img image.Image, r image.Rectangle, surface color.Color) int {
	r = r.Intersect(img.Bounds())
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			n += swapColorDiff(img.At(x, y), surface)
		}
	}
	return n
}

func swapColorDiff(a, b color.Color) int {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	return max(absDiff8(ar, br), absDiff8(ag, bg), absDiff8(ab, bb))
}
