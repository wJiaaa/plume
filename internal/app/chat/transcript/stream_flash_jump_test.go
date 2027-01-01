// stream_flash_jump_test.go 验证流式收尾零白闪、ui.List 全周期行身份 0 重建、
// 思考态响应式收口、新工具组首帧平滑高度接入以及 \uXXXX 流式工具路径正确解码。
package transcript

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/theme"
)

func countInkPixelsInRect(tt *ui.Tester, rect ui.Rect) int {
	img := tt.Image()
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(rect.X))))
	y0 := max(b.Min.Y, int(math.Floor(float64(rect.Y))))
	x1 := min(b.Max.X, int(math.Ceil(float64(rect.X+rect.W))))
	y1 := min(b.Max.Y, int(math.Ceil(float64(rect.Y+rect.H))))
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			off := img.PixOffset(x, y)
			if img.Pix[off] < 240 || img.Pix[off+1] < 240 || img.Pix[off+2] < 240 {
				n++
			}
		}
	}
	return n
}

func findAccessRectContaining(tt *ui.Tester, substr string) (ui.Rect, bool) {
	for _, acc := range tt.AccessAll() {
		if strings.Contains(acc.Name, substr) && acc.Bounds.W > 0 && acc.Bounds.H > 0 {
			return acc.Bounds, true
		}
	}
	return ui.Rect{}, false
}

func findLeafAccessRectContaining(tt *ui.Tester, substr string) (ui.Rect, bool) {
	var best ui.Rect
	found := false
	for _, acc := range tt.AccessAll() {
		if !strings.Contains(acc.Name, substr) || acc.Bounds.W <= 0 || acc.Bounds.H <= 0 {
			continue
		}
		if !found || acc.Bounds.W*acc.Bounds.H < best.W*best.H {
			best = acc.Bounds
			found = true
		}
	}
	return best, found
}

func findListItemByKey(items []statetranscript.TranscriptItem, key string) (statetranscript.TranscriptItem, bool) {
	for _, it := range items {
		if it.Key == key {
			return it, true
		}
	}
	return statetranscript.TranscriptItem{}, false
}

func assertTranscriptCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在非法 OwnedWrite: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态无效 Effect/Watch: %v", got)
	}
}

func TestStreamFinishWithPendingPaceNoWhiteFlashAndZeroRowRebuild(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{}
	user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Text: "请总结本次流式渲染修复要点。", Done: true, CreatedAt: now}
	reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false, CreatedAt: now, StartedAt: now}
	sv := &state.SessionView{Id: "sess-4a", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
	p := theme.Compute(false, s.Hex("#339cff"), 0)

	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildTranscript(a, &Host{}, sv)
		})
	}, 720, 420)
	tt.SetLocale("zh-Hans")

	// 分批灌流，使前段稳定清晰呈现在屏幕上，同时保持 StreamPace 存在尾部缓冲滞后。
	chunks := []string{
		"流式输出期间必须保持列表行身份彻底稳定，",
		"任何易变元数据都不应触发虚拟列表重建，",
		"从而确保正文像素在收尾帧永不归零白闪。",
	}
	for _, ch := range chunks {
		reply.Text += ch
		reply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Frame()
		tt.Advance(240 * time.Millisecond)
	}
	// 追加最后一批并立刻收尾：此时 m.Pace != nil 且 shown < len(raw)。
	reply.Text += "这是收尾前刚到达的最后二十个汉字尾巴缓冲内容。"
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()

	proseRect, ok := findAccessRectContaining(tt, "流式输出期间")
	if !ok {
		t.Fatalf("流式正文未渲染，当前文本=%q", tt.Texts())
	}
	inkBefore := countInkPixelsInRect(tt, proseRect)
	if inkBefore < 120 {
		t.Fatalf("收尾前正文墨水像素过少：inkBefore=%d rect=%+v", inkBefore, proseRect)
	}
	if reply.Pace == nil {
		t.Fatal("预期收尾瞬间 m.Pace 仍非空（存在尾部滞后缓冲）")
	}

	cp := a.ActivePane()
	vp := a.TranscriptViewportFor(cp, sv)
	scrollSt := kit.EnsureScroll(&vp.ScrollState)
	v := newView(a, &Host{})
	snapBefore := v.computeTranscriptSnapWithCache(sv, cp, vp, scrollSt, sv.Id, sv.UiKey(), false, c.Now(), 0, nil, viewport.TurnAnchorInputs{})
	rowBefore, ok := findListItemByKey(snapBefore.listItems, "reply-2")
	if !ok {
		t.Fatal("收尾前 listItems 未找到 reply-2")
	}

	// 模拟流式收尾瞬间（同时改变 Done / FinishedAt / OutputTokens / Cancel=nil，引发 ShowActions / TurnStats / HasTail 变化）。
	reply.Done = true
	reply.FinishedAt = c.Now()
	reply.OutputTokens = 128
	sv.Cancel = nil
	a.ViewSignal(sv.Id, sv).BumpRunning()
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()

	snapAfter := v.computeTranscriptSnapWithCache(sv, cp, vp, scrollSt, sv.Id, sv.UiKey(), false, c.Now(), 0, nil, viewport.TurnAnchorInputs{})
	rowAfter, ok := findListItemByKey(snapAfter.listItems, "reply-2")
	if !ok {
		t.Fatal("收尾后 listItems 未找到 reply-2")
	}
	if !reflect.DeepEqual(rowBefore, rowAfter) {
		t.Fatalf("流式收尾触发了 listItems[reply-2] 变化（将导致 ui.List 销毁重建）：\nbefore=%+v\nafter=%+v", rowBefore, rowAfter)
	}

	// 收尾帧及后续连续 15 帧，已显示正文区域的墨水像素绝不允许骤降白闪。
	for step := 0; step < 15; step++ {
		if step == 0 {
			tt.Frame()
		} else {
			tt.Advance(16 * time.Millisecond)
		}
		rNow, ok := findAccessRectContaining(tt, "流式输出期间")
		if !ok {
			t.Fatalf("收尾后第 %d 帧正文消失", step)
		}
		if inkNow := countInkPixelsInRect(tt, rNow); inkNow < inkBefore*7/10 {
			t.Fatalf("收尾后第 %d 帧发生整段白闪归零：inkBefore=%d inkNow=%d", step, inkBefore, inkNow)
		}
	}

	tt.Advance(700 * time.Millisecond)
	if !tt.HasText("这是收尾前刚到达的最后二十个汉字尾巴缓冲内容。") {
		t.Fatalf("收尾缓冲放完后应完整呈现尾句，texts=%q", tt.Texts())
	}
	assertTranscriptCleanReactive(t, tt)
}

func TestStreamProseToToolCallKeepsReplyIdentityThinkingLiveAndSmoothEntrance(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{}
	a.Prefs.SetShowThinking(true)
	user := &statetranscript.ChatMessage{Id: 1, Seq: -1, Mine: true, Text: "帮我生成 2026 年 12 月分析报告并落盘。", Done: true, CreatedAt: now}
	reply := &statetranscript.ChatMessage{
		Id: 2, Seq: 1, Mine: false, Done: false, CreatedAt: now, StartedAt: now,
		Thinking: "先整理排障报告结构，准备写入目标文件。", ThinkingStartedAt: now, ThinkingOpen: true,
	}
	sv := &state.SessionView{Id: "sess-4b", Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
	p := theme.Compute(false, s.Hex("#339cff"), 0)

	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildTranscript(a, &Host{}, sv)
		})
	}, 720, 360)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(100 * time.Millisecond)

	cp := a.ActivePane()
	vp := a.TranscriptViewportFor(cp, sv)
	scrollSt := kit.EnsureScroll(&vp.ScrollState)
	v := newView(a, &Host{})
	snapThinkLive := v.computeTranscriptSnapWithCache(sv, cp, vp, scrollSt, sv.Id, sv.UiKey(), false, c.Now(), 0, nil, viewport.TurnAnchorInputs{})
	thinkRowLive, ok := findListItemByKey(snapThinkLive.listItems, "think-2")
	if !ok {
		t.Fatal("思考阶段未找到 think-2")
	}

	// 1. 思考结束转入流式正文输出 + 乐观用户消息落盘回填 Seq=0（改变 ThinkingLive）。
	user.Seq = 0
	reply.ThinkingDurationMs = 1800
	reply.Text = "下面我立即为你写入 2026 年 12 月 09 日的排障分析文档，请稍候。"
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	tt.Advance(320 * time.Millisecond)

	snapProse := v.computeTranscriptSnapWithCache(sv, cp, vp, scrollSt, sv.Id, sv.UiKey(), false, c.Now(), 0, nil, viewport.TurnAnchorInputs{})
	thinkRowDone, ok := findListItemByKey(snapProse.listItems, "think-2")
	if !ok || !reflect.DeepEqual(thinkRowLive, thinkRowDone) {
		t.Fatalf("思考结束触发了 think-2 重建：live=%+v done=%+v", thinkRowLive, thinkRowDone)
	}
	replyRowBeforeTool, ok := findListItemByKey(snapProse.listItems, "reply-2")
	if !ok {
		t.Fatal("正文阶段未找到 reply-2")
	}
	userRectBefore, ok := tt.Find("帮我生成 2026 年 12 月分析报告并落盘。")
	if !ok {
		t.Fatalf("未找到上方用户气泡，texts=%q", tt.Texts())
	}

	// 2. 流式正文紧接发起带 \uXXXX 编码路径的 write 工具调用（同时改变 reply-2 的 HasTail / IsTurnTail）。
	tc := &statetranscript.ToolCallEntry{Id: "tc-write-1", Name: "write", Pending: true}
	tc.AppendPartialInput(`{"path":"2026\u5e7412\u670809\u65e5.md","content":"第一行\n第二行\n`)
	reply.ToolCalls = []*statetranscript.ToolCallEntry{tc}
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()

	snapWithTool := v.computeTranscriptSnapWithCache(sv, cp, vp, scrollSt, sv.Id, sv.UiKey(), false, c.Now(), 0, nil, viewport.TurnAnchorInputs{})
	replyRowAfterTool, ok := findListItemByKey(snapWithTool.listItems, "reply-2")
	if !ok || !reflect.DeepEqual(replyRowBeforeTool, replyRowAfterTool) {
		t.Fatalf("发起工具调用触发了 reply-2 重建（将重置 buildGrowingReply 弹簧）：\nbefore=%+v\nafter=%+v", replyRowBeforeTool, replyRowAfterTool)
	}

	// 工具新挂出首帧：用户气泡不应单帧突跳 12px，且工具标题正确解码中文文件名而不露 u5e74。
	tt.Frame()
	userRectF0, ok := tt.Find("帮我生成 2026 年 12 月分析报告并落盘。")
	if !ok {
		t.Fatal("工具挂载首帧用户气泡丢失")
	}
	if jump := math.Abs(float64(userRectF0.Y - userRectBefore.Y)); jump >= 6.0 {
		t.Fatalf("新工具组首帧插入导致上方用户气泡突跳 %.1fpx（期望 < 6px）：before=%.1f after=%.1f", jump, userRectBefore.Y, userRectF0.Y)
	}
	joined := strings.Join(tt.Texts(), " ")
	if strings.Contains(joined, "u5e74") {
		t.Fatalf("工具标题泄露了未反转义 unicode 片段 u5e74：%q", joined)
	}
	if !strings.Contains(joined, "2026年12月09日.md") {
		t.Fatalf("工具标题未正确解码中文路径 2026年12月09日.md：%q", joined)
	}

	// 3. 推进至工具组平滑落定并追加新一轮用户消息，验证历史 user-1 / reply-2 的 listItems 依然 0 变化。
	tt.Advance(450 * time.Millisecond)
	userRowBeforeNext, _ := findListItemByKey(snapWithTool.listItems, "user-1")
	sv.Messages = append(sv.Messages, &statetranscript.ChatMessage{Id: 3, Seq: 2, Mine: true, Text: "继续下一轮", Done: true, CreatedAt: c.Now()})
	sv.Cancel = nil
	a.ViewSignal(sv.Id, sv).BumpRunning()
	reply.Done = true
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()

	snapNextRound := v.computeTranscriptSnapWithCache(sv, cp, vp, scrollSt, sv.Id, sv.UiKey(), false, c.Now(), 0, nil, viewport.TurnAnchorInputs{})
	userRowAfterNext, _ := findListItemByKey(snapNextRound.listItems, "user-1")
	if !reflect.DeepEqual(userRowBeforeNext, userRowAfterNext) {
		t.Fatalf("新回合触发了历史 user-1 重建（IsLastUser 漏剥离）：before=%+v after=%+v", userRowBeforeNext, userRowAfterNext)
	}
	assertTranscriptCleanReactive(t, tt)
}

func TestStreamReplyRemountWithPendingPaceNeverFlashesZero(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := &state.App{}
	prefix := "这是一段已经通过流式节奏放出的稳定正文，哪怕极端重挂也绝不允许白闪归零。"
	reply := &statetranscript.ChatMessage{
		Id: 9, Seq: 1, Mine: false, Done: true, Streamed: true,
		Text: prefix + "收尾新字。", CreatedAt: now, StartedAt: now, FinishedAt: now.Add(time.Second),
	}
	// 先模拟 Pace 已放出 prefix 但仍滞后于全文的真实状态。
	anim.AdvanceReplyPrefixFor(&reply.Pace, prefix, false, now, false, "word", 0)
	anim.AdvanceReplyPrefixFor(&reply.Pace, prefix, false, now.Add(time.Second), false, "word", 0)
	reply.RevealedPrefix = len(prefix)
	sv := &state.SessionView{Id: "sess-remount", Messages: []*statetranscript.ChatMessage{reply}}
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	p := theme.Compute(false, s.Hex("#339cff"), 0)

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			BuildTranscriptFor(a, &Host{}, sv, cp)
		})
	}, 640, 220)
	tt.Frame()

	r, ok := findAccessRectContaining(tt, "这是一段已经通过流式节奏放出的稳定正文")
	if !ok {
		t.Fatalf("重挂首帧未渲染前缀，texts=%q", tt.Texts())
	}
	if ink := countInkPixelsInRect(tt, r); ink < 120 {
		t.Fatalf("m.Done=true && m.Pace!=nil 重挂首帧出现正文白闪归零：ink=%d", ink)
	}
	assertTranscriptCleanReactive(t, tt)
}

func TestStreamReplyNoReplayWhenToolCapsuleAppearsOrFastTailActivates(t *testing.T) {
	setupSettledReply := func(t *testing.T, id, intro string, firstTool *statetranscript.ToolCallEntry) (*state.App, *state.SessionView, *statetranscript.ChatMessage, *ui.Tester) {
		t.Helper()
		now := time.Unix(1_700_000_000, 0)
		a := newWiringTestApp()
		a.Prefs.SetReduceMotion("off")
		user := &statetranscript.ChatMessage{Id: 1, Seq: 0, Mine: true, Done: true, Text: "检查一下页面交互并定位原因。", CreatedAt: now}
		reply := &statetranscript.ChatMessage{Id: 2, Seq: 1, Mine: false, Done: false, CreatedAt: now, StartedAt: now}
		sv := &state.SessionView{Id: id, Messages: []*statetranscript.ChatMessage{user, reply}, Cancel: func() {}}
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
		t.Cleanup(tt.Close)
		tt.SetLocale("zh-Hans")
		tt.Frame()

		// 先按流式方式放出引导正文并推进至稳定态，再接入首个工具调用使 StreamPace 放完尾字并清回 nil。
		reply.Text = intro
		reply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		for range 80 {
			tt.Advance(32 * time.Millisecond)
			tt.Frame()
		}
		reply.ToolCalls = []*statetranscript.ToolCallEntry{firstTool}
		reply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		for range 30 {
			tt.Advance(32 * time.Millisecond)
			tt.Frame()
		}
		if reply.Pace != nil {
			t.Fatalf("首个工具到达并播完尾字后 m.Pace 应已清空：revealed=%d/%d", reply.RevealedPrefix, len(reply.Text))
		}
		if reply.Done {
			t.Fatal("工具执行期间消息 m.Done 应保持 false")
		}
		return a, sv, reply, tt
	}

	t.Run("并发追加第二个工具时已播完正文不得重置白闪", func(t *testing.T) {
		intro := "我会把初始化和无子会话提示分开处理，先补回归测试再修复并验证。"
		first := &statetranscript.ToolCallEntry{Id: "tc-read-1", Name: "read", Input: json.RawMessage(`{"path":"README.md"}`), Pending: true}
		a, sv, reply, tt := setupSettledReply(t, "sess-parallel-tool-no-replay", intro, first)

		proseRect, ok := findLeafAccessRectContaining(tt, "分开处理")
		if !ok {
			t.Fatalf("触发前未找到已渲染正文，texts=%q", tt.Texts())
		}
		inkBefore := countInkPixelsInRect(tt, proseRect)
		if inkBefore < 120 {
			t.Fatalf("触发前正文墨水像素过少：inkBefore=%d", inkBefore)
		}

		reply.ToolCalls = append(reply.ToolCalls, &statetranscript.ToolCallEntry{Id: "tc-bash-2", Name: "bash", Input: json.RawMessage(`{"command":"go test ./..."}`), Pending: true})
		reply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()

		for step := range 5 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			rNow, ok := findLeafAccessRectContaining(tt, "分开处理")
			if !ok {
				t.Fatalf("第 %d 帧正文被清空消失", step)
			}
			if inkNow := countInkPixelsInRect(tt, rNow); inkNow < inkBefore*8/10 {
				t.Fatalf("第 %d 帧正文发生白闪重播：inkBefore=%d inkNow=%d", step, inkBefore, inkNow)
			}
			if reply.Pace != nil {
				t.Fatalf("第 %d 帧并发工具触发了已播完正文的空 StreamPace 重建", step)
			}
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("未分类bash后收到第二个工具使胶囊首次显身时正文不闪", func(t *testing.T) {
		intro := "先执行命令确认当前状态，再读取相关文件核对调用链。"
		first := &statetranscript.ToolCallEntry{Id: "tc-bash-unclassified", Name: "bash", Pending: true}
		a, sv, reply, tt := setupSettledReply(t, "sess-capsule-first-appear-no-replay", intro, first)

		proseRect, ok := findLeafAccessRectContaining(tt, "确认当前状态")
		if !ok {
			t.Fatalf("触发前未找到已渲染正文，texts=%q", tt.Texts())
		}
		inkBefore := countInkPixelsInRect(tt, proseRect)

		if strings.Contains(strings.Join(tt.Texts(), " "), "查看") {
			t.Fatalf("仅未分类 pending bash 时工具胶囊不应提前显现，texts=%q", tt.Texts())
		}

		reply.ToolCalls = append(reply.ToolCalls, &statetranscript.ToolCallEntry{Id: "tc-read-2", Name: "read", Input: json.RawMessage(`{"path":"main.go"}`), Pending: true})
		reply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()

		for step := range 5 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			rNow, ok := findLeafAccessRectContaining(tt, "确认当前状态")
			if !ok {
				t.Fatalf("胶囊首次显身第 %d 帧正文消失", step)
			}
			if inkNow := countInkPixelsInRect(tt, rNow); inkNow < inkBefore*8/10 {
				t.Fatalf("胶囊首次显身第 %d 帧正文骤降白闪：inkBefore=%d(rect=%+v) inkNow=%d(rect=%+v)", step, inkBefore, proseRect, inkNow, rNow)
			}
			if reply.Pace != nil {
				t.Fatalf("胶囊首次显身第 %d 帧误重建了 StreamPace", step)
			}
		}
		if !strings.Contains(strings.Join(tt.Texts(), " "), "查看") {
			t.Fatalf("追加 read 工具后胶囊应已显身，texts=%q", tt.Texts())
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("长回复播完后工具期间开启FastTail不塌缩回跳", func(t *testing.T) {
		var paras []string
		for i := range 10 {
			paras = append(paras, strings.Repeat("这是第 "+string(rune('0'+i))+" 段用于撑满视口并验证长回复停底滚动稳定性的说明文本。", 3))
		}
		longIntro := strings.Join(paras, "\n\n")
		first := &statetranscript.ToolCallEntry{Id: "tc-read-long", Name: "read", Input: json.RawMessage(`{"path":"go.mod"}`), Pending: true}
		a, sv, reply, tt := setupSettledReply(t, "sess-long-fasttail-no-collapse", longIntro, first)

		vp := a.TranscriptViewportFor(a.ActivePane(), sv)
		scrollSt := kit.EnsureScroll(&vp.ScrollState)
		scrollBefore := ui.Untrack(scrollSt.Y)
		if scrollBefore < 100 {
			t.Fatalf("长回复停底后 scrollY 应明显大于 100，got=%.2f", scrollBefore)
		}
		upperRect := ui.Rect{X: 0, Y: 0, W: 720, H: 260}
		inkBefore := countInkPixelsInRect(tt, upperRect)

		reply.ArmFastTailReveal()
		a.ViewSignal(sv.Id, sv).BumpMessages()

		for step := range 5 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			if reply.Pace != nil {
				t.Fatalf("FastTail 开启后第 %d 帧误重建了 StreamPace", step)
			}
			scrollNow := ui.Untrack(scrollSt.Y)
			if scrollBefore-scrollNow > 8 {
				t.Fatalf("FastTail 触发长回复塌缩回跳：before=%.2f after=%.2f", scrollBefore, scrollNow)
			}
			if inkNow := countInkPixelsInRect(tt, upperRect); inkNow < inkBefore*8/10 {
				t.Fatalf("FastTail 第 %d 帧视口上半区正文白闪：inkBefore=%d inkNow=%d", step, inkBefore, inkNow)
			}
		}
		assertTranscriptCleanReactive(t, tt)
	})
}
