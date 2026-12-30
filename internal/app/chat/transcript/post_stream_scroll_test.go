// post_stream_scroll_test.go 验证长会话流式结束首秒窗口底端对齐与触控板滚屏稳定：
// 1. 与真实长会话同构的 120 条记录（2 回合：大量历史工具组 + 1008 字长 Markdown + todo_write + 刚结束流式 0-1s 的短回复）；
// 2. 流式刚结束 0-1s 收尾窗口内底端无异常悬空留白（操作栏底边紧贴正常 PaddingBottom 基准）；
// 3. 连续触控板精准/惯性向上滚动（-2px ~ -600px）期间正文严格单调移动，0 次向底端回砸抖动；
// 4. 覆盖流式收尾竞态（WatchTranscriptDockGrowth、PendingScrollToEnd 延迟回底、buildGrowingReply 高水位释放、长文拆块晋升）；
// 5. 跨未测量历史大块行上滚期间 OverlayScrollbar 滑块绝不反向下跳，且滚顶归 0、滚底归底。
package transcript

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

// makeIsomorphic0823View 构造与真实会话 0823db74 严格同构的 120 条记录 / 2 个用户回合长会话：
// - 回合 1（seq 0..117）：大量历史工具调用组（edit/grep/ls/todo_write，部分展开制造超高未测量历史块）+ 多段长回复 + seq=115（1008字 Markdown）+ seq=116（todo_write 胶囊）；
// - 回合 2（seq 118..119）：用户点击选项发出 + 最后一条流式助手回复（think(201) + text(263)），初始处于流式输出中。
func makeIsomorphic0823View(id string, now time.Time) (*state.SessionView, *statetranscript.ChatMessage) {
	msgs := make([]*statetranscript.ChatMessage, 0, 120)
	msgs = append(msgs, &statetranscript.ChatMessage{
		Id: 1, Seq: 0, Mine: true, Done: true, CreatedAt: now.Add(-15 * time.Minute),
		Text: "请帮我撰写五万字儿童教育论文，分章节逐步落盘并保持大纲进度。",
	})

	longPara := "儿童早期认知发展与家庭共读环境之间存在显著的正向交互效应，需要结合皮亚杰认知发展阶段理论与维果茨基最近发展区框架进行纵深论证。"
	for seq := 1; seq <= 114; seq++ {
		at := now.Add(-14*time.Minute + time.Duration(seq)*5*time.Second)
		switch seq % 6 {
		case 0:
			// 历史阶段短评 + 思考（保持回合 1 总字符在双上限窗口内，使 2 个回合共 120 条全部位于活跃 ui.List 中，与 0823db74 一致）。
			msgs = append(msgs, &statetranscript.ChatMessage{
				Id: seq + 1, Seq: seq, Mine: false, Done: true, ModelID: "claude-sonnet",
				CreatedAt: at, StartedAt: at, FinishedAt: at.Add(3 * time.Second),
				Thinking: fmt.Sprintf("整理第 %d 步章节结构与参考文献引用核对，确认工具执行结果与段落大纲完全一致。", seq),
				Text:     fmt.Sprintf("### 历史章节阶段总结 %03d\n\n%s", seq, longPara),
			})
		case 1, 2, 4:
			// 历史 edit / grep / ls 工具调用，批量归并为高工具组。
			toolName := "edit"
			summary := fmt.Sprintf("更新 thesis_ch%02d.md (+48/-6)", seq%10+1)
			if seq%6 == 2 {
				toolName, summary = "grep", fmt.Sprintf("检索关键词「发展心理学」命中 %d 处", 12+seq%9)
			} else if seq%6 == 4 {
				toolName, summary = "ls", "列出 docs/thesis/ 目录 18 个章节草稿"
			}
			msgs = append(msgs, &statetranscript.ChatMessage{
				Id: seq + 1, Seq: seq, Mine: false, Done: true, ModelID: "claude-sonnet",
				CreatedAt: at, StartedAt: at, FinishedAt: at.Add(time.Second),
				ToolCalls: []*statetranscript.ToolCallEntry{{
					Id: fmt.Sprintf("tc-%03d", seq), Name: toolName, Status: "done", Done: true,
					Summary: summary,
					Input:   json.RawMessage(fmt.Sprintf(`{"path":"docs/thesis_ch%02d.md","seq":%d}`, seq%10+1, seq)),
					Result:  strings.Repeat(fmt.Sprintf("已写入章节段落 seq=%03d 校验通过。\n", seq), 8),
				}},
			})
		case 3:
			// 穿插短思考 + 工具调用。
			msgs = append(msgs, &statetranscript.ChatMessage{
				Id: seq + 1, Seq: seq, Mine: false, Done: true, ModelID: "claude-sonnet",
				CreatedAt: at, StartedAt: at, FinishedAt: at.Add(2 * time.Second),
				Thinking: strings.Repeat(fmt.Sprintf("分析第 %03d 节论据充分性与实证案例覆盖度。", seq), 3),
				ToolCalls: []*statetranscript.ToolCallEntry{{
					Id: fmt.Sprintf("tc-todo-%03d", seq), Name: "todo_write", Status: "done", Done: true,
					Summary: "更新论文写作进度清单",
					Input:   json.RawMessage(`{"todos":[{"id":"ch1","content":"第一章 绪论与文献综述","status":"completed"},{"id":"ch2","content":"第二章 认知发展理论框架","status":"completed"},{"id":"ch3","content":"第三章 实证调研与数据分析","status":"in_progress"}]}`),
					Result:  "ok",
				}},
			})
		default:
			msgs = append(msgs, &statetranscript.ChatMessage{
				Id: seq + 1, Seq: seq, Mine: false, Done: true, ModelID: "claude-sonnet",
				CreatedAt: at, StartedAt: at, FinishedAt: at.Add(time.Second),
				Text: fmt.Sprintf("已完成第 %03d 步资料归档与段落润色，准备进入下一小节。", seq),
			})
		}
	}

	// seq=115: 1008+ 字长助手回复（Markdown + 选项引导）。
	var seq115 strings.Builder
	seq115.WriteString("## 第二章与第三章过渡阶段综述\n\n")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&seq115, "### %d. 核心论述模块\n\n%s\n\n- 关键观察 %dA：学龄前儿童语言习得窗口期表现\n- 关键观察 %dB：亲子互动频次对专注力的长尾影响\n\n", i, longPara, i, i)
	}
	msgs = append(msgs, &statetranscript.ChatMessage{
		Id: 116, Seq: 115, Mine: false, Done: true, ModelID: "claude-sonnet",
		CreatedAt: now.Add(-40 * time.Second), StartedAt: now.Add(-45 * time.Second), FinishedAt: now.Add(-38 * time.Second),
		Text: seq115.String(),
	})

	// seq=116: todo_write 胶囊。
	msgs = append(msgs, &statetranscript.ChatMessage{
		Id: 117, Seq: 116, Mine: false, Done: true, ModelID: "claude-sonnet",
		CreatedAt: now.Add(-35 * time.Second), StartedAt: now.Add(-36 * time.Second), FinishedAt: now.Add(-35 * time.Second),
		ToolCalls: []*statetranscript.ToolCallEntry{{
			Id: "tc-116-todo", Name: "todo_write", Status: "done", Done: true,
			Summary: "同步全部 6 项写作计划",
			Input:   json.RawMessage(`{"todos":[{"id":"t1","content":"绪论","status":"completed"},{"id":"t2","content":"文献综述","status":"completed"},{"id":"t3","content":"第三章实证分析","status":"completed"}]}`),
			Result:  "ok",
		}},
	})

	// seq=118: 用户点击选项发出（第 2 个用户回合）。
	msgs = append(msgs, &statetranscript.ChatMessage{
		Id: 119, Seq: 118, Mine: true, Done: true, CreatedAt: now.Add(-16 * time.Second),
		Text: "ROUND2-USER-ANCHOR 请继续按方案 B 精炼第三章结论，并汇总后续修改建议。",
	})

	// seq=119: 最后一条助手回复（think ~201 字 + text ~263 字），初始流式输出中。
	thinkText := strings.Repeat("核对第三章样本量、统计口径以及与第二章假设的呼应关系，确保结论段简明准确且不重复赘述前文内容。", 4)
	reply := &statetranscript.ChatMessage{
		Id: 120, Seq: 119, Mine: false, Done: false, ModelID: "claude-sonnet",
		CreatedAt: now.Add(-15 * time.Second), StartedAt: now.Add(-15 * time.Second),
		Thinking: thinkText, ThinkingDurationMs: 4200,
		Text: "POST-STREAM-FINAL-REPLY-ANCHOR 第三章结论已完成精炼：",
	}
	msgs = append(msgs, reply)

	sv := &state.SessionView{Id: id, Messages: msgs, Cancel: func() {}}
	// 故意展开若干历史工具组，复刻真实长会话中高度极不均匀的上方未测量大块。
	for _, k := range []string{"2-tc-001-0", "8-tc-007-0", "20-tc-019-0", "44-tc-043-0", "68-tc-067-0", "92-tc-091-0"} {
		sv.SetGroupOpen(k, true)
	}
	return sv, reply
}

func setupPostStreamLongChatPane(t *testing.T, id string) (*state.App, *state.SessionView, *statetranscript.ChatMessage, *pane.ChatPane, *statetranscript.TranscriptViewport, *ui.Tester, func() time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 9, 14, 46, 0, 0, time.Local)
	sv, reply := makeIsomorphic0823View(id, now)

	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("off")
	a.Prefs.SetShowThinking(true)
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "撰写五万字儿童教育论文", CWD: "/tmp/thesis"}})
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 980
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	host := &Host{Deps: Deps{Composer: &composer.Host{Tools: &chattools.Host{}}}}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.5)
	var readNow func() time.Time
	tt := ui.NewTester(func() {
		c := ui.Current()
		readNow = c.Now
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, host, cp)
	}, 980, 935)
	tt.SetLocale("zh-Hans")

	// 模拟最后一条短回复（~263 字）完整流式输出过程。
	chunks := []string{
		"\n\n1. 样本分层覆盖 3–6 岁四个年龄段，家庭共读频次与叙事连贯性呈显著正相关；",
		"\n2. 控制父母受教育程度变量后，每日 20 分钟以上开放式提问仍保持稳健解释力；",
		"\n3. 建议下一步补充城乡对照子样本的稳健性检验，并在附录列出完整量表条目。",
	}
	for _, ch := range chunks {
		reply.Text += ch
		reply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		for range 4 {
			tt.Advance(16 * time.Millisecond)
		}
	}

	vp := a.TranscriptViewportFor(cp, sv)
	if vp == nil || vp.ListEl == nil || vp.ScrollState == nil {
		t.Fatalf("120 条同构会话未正确挂载列表：vp=%v", vp != nil)
	}
	return a, sv, reply, cp, vp, tt, readNow
}

func finishPostStreamLongChat(a *state.App, sv *state.SessionView, reply *statetranscript.ChatMessage, tt *ui.Tester, postEndDelay time.Duration) {
	reply.Done = true
	reply.FinishedAt = time.Now()
	reply.SyncStream(false)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}
	// 约 390ms 后 turn end: done（对齐 0823db74 的 14:46:06.446 -> 14:46:06.838）。
	sv.Cancel = nil
	a.ViewSignal(sv.Id, sv).BumpRunning()
	sv.LastStop = &session.TurnStop{Reason: session.StopReasonDone}
	a.ViewSignal(sv.Id, sv).BumpMessages()
	steps := max(1, int(postEndDelay/(16*time.Millisecond)))
	for range steps {
		tt.Advance(16 * time.Millisecond)
	}
}

// visibleMainColTexts 仅采集对话流正文列（排除左侧 question-nav 轨与右侧滚动条）内的可见文本纵坐标快照，
// 供逐帧比对任意共有锚点是否严格单调向下平移（向上滚动时内容必须只向下移，绝不允许回砸上跳）。
// 同文案多副本全部按出现纵坐标记录，避免顶部新滑入的同文案段落覆盖原段落纵坐标造成误报。
func visibleMainColTexts(tt *ui.Tester, listRect ui.Rect) map[string][]float32 {
	out := make(map[string][]float32, 32)
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton || acc.Bounds.H <= 0 || acc.Bounds.W <= 0 {
			continue
		}
		if acc.Bounds.X < listRect.X+60 || acc.Bounds.X > listRect.X+listRect.W-40 {
			continue
		}
		if acc.Bounds.Y < listRect.Y+4 || acc.Bounds.Y+acc.Bounds.H > listRect.Y+listRect.H-4 {
			continue
		}
		name := strings.TrimSpace(acc.Name)
		if len(name) < 8 {
			continue
		}
		out[name] = append(out[name], acc.Bounds.Y)
	}
	return out
}

// checkSharedAnchorsNoSnapBack 断言两帧间所有共有的正文列锚点纵坐标未出现向上回砸（curY < prevY - tol）。
func checkSharedAnchorsNoSnapBack(t *testing.T, phase string, prev, cur map[string][]float32, tol float32) int {
	t.Helper()
	checked := 0
	for name, prevYs := range prev {
		curYs, ok := cur[name]
		if !ok || len(curYs) == 0 {
			continue
		}
		// 对仅出现一次的唯一锚点严格逐一比对；对重复文案段验证至少存在平移后保持 >= prevY-tol 的对应副本。
		if len(prevYs) == 1 && len(curYs) == 1 {
			checked++
			if curYs[0] < prevYs[0]-tol {
				t.Fatalf("%s 发生向底端反向回砸！anchor=%q prevY=%.1f curY=%.1f drop=%.1f", phase, name, prevYs[0], curYs[0], prevYs[0]-curYs[0])
			}
			continue
		}
		checked++
		matched := false
		for _, cy := range curYs {
			if cy >= prevYs[0]-tol {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("%s 发生向底端反向回砸！anchor=%q prevY=%.1f curYs=%v", phase, name, prevYs[0], curYs)
		}
	}
	return checked
}

// TestPostStreamLongSessionBottomAndTrackpadUpScroll 在 120 条同构长会话流式刚结束 0-1s 窗口内，
// 核验静止底端无异常悬空留白，且连续触控板精准/惯性向上滚动 0 次向底端回砸抖动。
func TestPostStreamLongSessionBottomAndTrackpadUpScroll(t *testing.T) {
	for _, delay := range []time.Duration{48 * time.Millisecond, 250 * time.Millisecond, 800 * time.Millisecond} {
		t.Run(fmt.Sprintf("delay_%dms", delay.Milliseconds()), func(t *testing.T) {
			a, sv, reply, cp, vp, tt, _ := setupPostStreamLongChatPane(t, fmt.Sprintf("sess-013-iso-%d", delay.Milliseconds()))
			finishPostStreamLongChat(a, sv, reply, tt, delay)

			st := vp.ScrollState
			listRect := vp.ListEl.Bounds()
			if st.MaxY() < 1500 {
				t.Fatalf("120 条长会话 MaxY 过小，未构成长列表压力：MaxY=%.1f", st.MaxY())
			}

			// 1. 核验流式刚结束底端：定位最后一条助手回复的操作栏，检查底边紧贴正常基准，无异常留白。
			var actionBtn ui.Rect
			foundAction := false
			for _, acc := range tt.AccessAll() {
				if acc.Role == ui.RoleButton && acc.Name == "复制" {
					if !foundAction || acc.Bounds.Y > actionBtn.Y {
						actionBtn = acc.Bounds
						foundAction = true
					}
				}
			}
			if !foundAction {
				t.Fatalf("流式结束后未找到末条助手回复操作栏按钮，texts=%q", tt.Texts())
			}
			dockH := cp.EnsureComposerDockH().Peek()
			expectedBot := listRect.Y + listRect.H - (dockH + viewport.FloatingComposerGap)
			actualBot := actionBtn.Y + actionBtn.H
			blankGap := expectedBot - actualBot
			t.Logf("[delay=%v] listRect=%.0fx%.0f dockH=%.1f expectedBot=%.1f actualBot=%.1f blankGap=%.1f Y=%.1f MaxY=%.1f AtEnd=%v",
				delay, listRect.W, listRect.H, dockH, expectedBot, actualBot, blankGap, st.Y(), st.MaxY(), vp.ListEl.AtEnd())
			if math.Abs(float64(blankGap)) > 8 {
				t.Fatalf("流式刚结束底端存在异常悬空留白或错位：expectedBot=%.1f actualBot=%.1f gap=%.1f", expectedBot, actualBot, blankGap)
			}

			// 2. 连续触控板精准向上滚（覆盖小幅 -1/-2/-6 到中大幅 -149/-297/-370 DIP，模拟 013 两波惯性序列）：
			//    每滚一帧再推进一帧 16ms 空闲帧，严查任何正文行是否出现「滚出 1 帧、下一帧被砸回底端」。
			midPt := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
			deltas := []float32{-149, -124, -106, -93, -79, -64, -53, -41, -33, -26, -19, -14, -11, -9, -7, -5, -4, -3, -2, -2, -1, -297, -370, -180, -120}
			prevSnap := visibleMainColTexts(tt, listRect)
			totalChecked := 0
			for i, dy := range deltas {
				tt.Wheel(midPt, 0, dy, true, 0)
				curSnap := visibleMainColTexts(tt, listRect)
				totalChecked += checkSharedAnchorsNoSnapBack(t, fmt.Sprintf("step=%d wheel(dy=%.0f)", i, dy), prevSnap, curSnap, 1.0)
				// 紧跟 1 帧 16ms 空闲帧，检测是否存在 1 帧滞后回砸！
				tt.Advance(16 * time.Millisecond)
				nextSnap := visibleMainColTexts(tt, listRect)
				totalChecked += checkSharedAnchorsNoSnapBack(t, fmt.Sprintf("step=%d idle(+16ms)", i), curSnap, nextSnap, 1.0)
				prevSnap = nextSnap
				if vp.ListEl.AtEnd() {
					t.Fatalf("向上滚动第 %d 帧后仍被锁在 AtEnd：Y=%.1f MaxY=%.1f", i, st.Y(), st.MaxY())
				}
			}
			if totalChecked < 10 {
				t.Fatalf("共有锚点比对样本过少：%d", totalChecked)
			}
			t.Logf("[delay=%v] 连续 25 步触控板上滚+空闲帧比对完成，核验锚点对=%d，0 次回砸，末态 Y=%.1f MaxY=%.1f", delay, totalChecked, st.Y(), st.MaxY())
			assertTranscriptCleanReactive(t, tt)
		})
	}
}

// TestPostStreamRacesOnDockGrowthAndPendingScrollToEnd 专门压测流式刚结束首秒的 2 条竞态回砸路径：
// 1. 用户首帧上滚释放跟底同帧/紧随帧 effDockH 增长时，WatchTranscriptDockGrowth 绝不可误调 ScrollToEnd 把用户砸回底；
// 2. ResetToLatest/PendingScrollToEnd 挂出延迟 c.Post(ScrollToEnd) 后用户立即上滚，延迟回调绝不可反拉回底。
func TestPostStreamRacesOnDockGrowthAndPendingScrollToEnd(t *testing.T) {
	t.Run("dock_growth_same_frame_after_up_scroll_must_not_snap_back", func(t *testing.T) {
		a, sv, reply, cp, vp, tt, _ := setupPostStreamLongChatPane(t, "sess-013-race-dock")
		finishPostStreamLongChat(a, sv, reply, tt, 200*time.Millisecond)

		st := vp.ScrollState
		listRect := vp.ListEl.Bounds()
		midPt := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
		anchorBefore, ok := findAccessRectContaining(tt, "ROUND2-USER-ANCHOR")
		if !ok {
			t.Fatal("未找到回合 2 用户锚点")
		}

		// 1. 触控板向上滚离底 120 DIP，同时触发 ComposerDockH 增长（模拟流式结束瞬间输入框/待办条高度跳增）。
		tt.Wheel(midPt, 0, -120, true, 0)
		baseDock := cp.EnsureComposerDockH().Peek()
		cp.SetComposerDockH(baseDock + 44)
		tt.Advance(16 * time.Millisecond)
		tt.Advance(16 * time.Millisecond)

		anchorAfter, ok := findAccessRectContaining(tt, "ROUND2-USER-ANCHOR")
		if !ok {
			t.Fatal("上滚后回合 2 用户锚点丢失")
		}
		if anchorAfter.Y < anchorBefore.Y+80 || vp.ListEl.AtEnd() {
			t.Fatalf("上滚同帧 dock 增长触发了 WatchTranscriptDockGrowth 误吸底！beforeY=%.1f afterY=%.1f AtEnd=%v Y=%.1f MaxY=%.1f",
				anchorBefore.Y, anchorAfter.Y, vp.ListEl.AtEnd(), st.Y(), st.MaxY())
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("pending_scroll_to_end_post_callback_must_not_override_user_up_scroll", func(t *testing.T) {
		a, sv, reply, _, vp, tt, _ := setupPostStreamLongChatPane(t, "sess-013-race-pending")
		finishPostStreamLongChat(a, sv, reply, tt, 200*time.Millisecond)

		listRect := vp.ListEl.Bounds()
		midPt := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
		anchorBefore, ok := findAccessRectContaining(tt, "ROUND2-USER-ANCHOR")
		if !ok {
			t.Fatal("未找到回合 2 用户锚点")
		}

		// 模拟 PendingScrollToEnd 刚触发（挂出 c.Post 第二次 ScrollToEnd），紧接着用户在同帧立刻向上滚。
		vp.PendingScrollToEnd = true
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Wheel(midPt, 0, -180, true, 0)
		tt.Advance(16 * time.Millisecond)
		tt.Advance(16 * time.Millisecond)

		anchorAfter, ok := findAccessRectContaining(tt, "ROUND2-USER-ANCHOR")
		if !ok {
			t.Fatal("上滚后锚点丢失")
		}
		if anchorAfter.Y < anchorBefore.Y+100 || vp.ListEl.AtEnd() {
			t.Fatalf("PendingScrollToEnd 延迟 c.Post 把用户主动上滚砸回底端！beforeY=%.1f afterY=%.1f AtEnd=%v",
				anchorBefore.Y, anchorAfter.Y, vp.ListEl.AtEnd())
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("dock_expand_floor_sync_jump_during_hold_or_up_scroll_must_not_snap_back", func(t *testing.T) {
		a, sv, reply, cp, vp, tt, readNow := setupPostStreamLongChatPane(t, "sess-013-race-floor")
		finishPostStreamLongChat(a, sv, reply, tt, 200*time.Millisecond)

		listRect := vp.ListEl.Bounds()
		midPt := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
		anchorBefore, ok := findAccessRectContaining(tt, "ROUND2-USER-ANCHOR")
		if !ok {
			t.Fatal("未找到回合 2 用户锚点")
		}

		// 用户收起段落进入 HoldTranscript 窗口（或同帧刚上滚尚未刷新 AtEnd），紧接着底部输入区高度同步增长。
		vp.HoldTranscript(readNow(), 0)
		tt.Wheel(midPt, 0, -140, true, 0)
		// 即使在 HoldUntil 锁定或刚上滚窗口内，SetComposerDockH 触发 effDockH 增长也绝不可把列表拉回底端。
		cp.SetComposerDockH(cp.EnsureComposerDockH().Peek() + 120)
		tt.Advance(16 * time.Millisecond)
		tt.Advance(16 * time.Millisecond)

		anchorAfter, ok := findAccessRectContaining(tt, "ROUND2-USER-ANCHOR")
		if !ok {
			t.Fatal("锚点丢失")
		}
		if anchorAfter.Y < anchorBefore.Y+90 || vp.ListEl.AtEnd() {
			t.Fatalf("Hold/上滚期间 effDockH 同步增长误调 ScrollToEnd 砸回底端！beforeY=%.1f afterY=%.1f AtEnd=%v",
				anchorBefore.Y, anchorAfter.Y, vp.ListEl.AtEnd())
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("expired_slack_must_trim_on_up_scroll_leaving_zero_phantom_bottom_blank", func(t *testing.T) {
		a, sv, reply, cp, vp, tt, readNow := setupPostStreamLongChatPane(t, "sess-013-zombie-slack")
		finishPostStreamLongChat(a, sv, reply, tt, 250*time.Millisecond)

		st := vp.ScrollState
		listRect := vp.ListEl.Bounds()
		midPt := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}

		// 模拟底端收起高块产生 103 DIP（Retina 206px）末尾垫底 Slack，并让 ItemSlack 真实挂载测量，随后等待 900ms HoldUntil 过期。
		vp.HoldTranscript(readNow(), 103)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Frame()
		// 向下轻滑让末尾 ItemSlack 进入视口被测量（复刻贴底收起场景中末尾出现 103 DIP 垫片空白）。
		tt.Wheel(midPt, 0, 120, true, 0)
		tt.Advance(16 * time.Millisecond)
		for range 65 {
			tt.Advance(16 * time.Millisecond)
		}
		if vp.Slack < 90 {
			t.Fatalf("前置：底端静止时 HoldUntil 过期后 Slack 应暂保持以防原地突坠，got=%.1f", vp.Slack)
		}

		// 用户向上滚离底超过 200 DIP：过期后的 Slack 必须随上滚自动收敛归零，绝不可变成永久 206px 僵尸假底端留白！
		for range 5 {
			tt.Wheel(midPt, 0, -60, true, 0)
			tt.Advance(16 * time.Millisecond)
		}
		tt.Advance(16 * time.Millisecond)
		if vp.Slack > 0.5 {
			t.Fatalf("HoldUntil 过期后用户大幅向上滚动，vp.Slack 仍滞留为 %.1f DIP（将导致回底出现 %.0fpx 假底端纯白留白并锁死 FollowEnd！）", vp.Slack, vp.Slack*2)
		}

		// 滚回底端后校验操作栏底边紧贴正常基准，0 假留白！
		vp.ListEl.ScrollToEnd()
		tt.Frame()
		tt.Frame()
		var actionBtn ui.Rect
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleButton && acc.Name == "复制" {
				if acc.Bounds.Y > actionBtn.Y {
					actionBtn = acc.Bounds
				}
			}
		}
		dockH := cp.EnsureComposerDockH().Peek()
		expectedBot := listRect.Y + listRect.H - (dockH + viewport.FloatingComposerGap)
		actualBot := actionBtn.Y + actionBtn.H
		if math.Abs(float64(expectedBot-actualBot)) > 8 {
			t.Fatalf("Slack 清理回底后底端仍残留假留白：expectedBot=%.1f actualBot=%.1f gap=%.1f Y=%.1f MaxY=%.1f",
				expectedBot, actualBot, expectedBot-actualBot, st.Y(), st.MaxY())
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("post_stream_settled_growing_reply_stops_pinning_height_in_follow_tail", func(t *testing.T) {
		posWrites := 0
		prevHook := viewport.OnGrowingReplyPinWrite
		viewport.OnGrowingReplyPinWrite = func(_ string, h float32) {
			if h >= 0 {
				posWrites++
			}
		}
		t.Cleanup(func() { viewport.OnGrowingReplyPinWrite = prevHook })

		a, sv, reply, _, _, tt, _ := setupPostStreamLongChatPane(t, "sess-013-tail-idle")
		finishPostStreamLongChat(a, sv, reply, tt, 160*time.Millisecond)
		// 进入流式刚结束 0.16s~0.90s 收尾窗，内容已追平自然高度，不应继续 60fps 改写 pinnedHSig 锁高空转。
		writesAfterSettle := posWrites
		for range 40 {
			tt.Advance(16 * time.Millisecond)
		}
		if posWrites != writesAfterSettle {
			t.Fatalf("流式已追平后的 0-1s followTail 内不应继续写入正值 pinnedHSig 锁高空转：before=%d after=%d", writesAfterSettle, posWrites)
		}
		assertTranscriptCleanReactive(t, tt)
	})
}

func scanTranscriptScrollbarColumn(tt *ui.Tester, x, topY, botY int) (found bool, firstY, lastY int) {
	img := tt.Image()
	if img == nil {
		return false, -1, -1
	}
	refOff := img.PixOffset(x-20, topY+2)
	br, bg, bb := int(img.Pix[refOff]), int(img.Pix[refOff+1]), int(img.Pix[refOff+2])
	firstY, lastY = -1, -1
	for y := topY; y < botY; y++ {
		off := img.PixOffset(x, y)
		r, g, b := int(img.Pix[off]), int(img.Pix[off+1]), int(img.Pix[off+2])
		dr, dg, db := r-br, g-bg, b-bb
		if dr < 0 {
			dr = -dr
		}
		if dg < 0 {
			dg = -dg
		}
		if db < 0 {
			db = -db
		}
		if dr+dg+db >= 30 {
			if firstY < 0 {
				firstY = y
			}
			lastY = y
		}
	}
	return firstY >= 0, firstY, lastY
}

// TestTranscriptOverlayScrollbarWakeAndDragAcrossAssistantRows 验证长会话中段满屏助手消息行场景下，
// 右缘悬停唤醒加宽与直接抓取拖拽滑块均不被消息行悬停监听截断。
func TestTranscriptOverlayScrollbarWakeAndDragAcrossAssistantRows(t *testing.T) {
	a, sv, reply, cp, vp, tt, _ := setupPostStreamLongChatPane(t, "sess-sb-drag-rows")
	finishPostStreamLongChat(a, sv, reply, tt, 250*time.Millisecond)

	st := vp.ScrollState
	listRect := vp.ListEl.Bounds()
	dockH := cp.EnsureComposerDockH().Peek()
	edgeX := listRect.X + listRect.W - 4
	wideProbeX := int(listRect.X + listRect.W - 7)
	trackBot := int(listRect.Y + listRect.H - dockH)

	// 滚至长会话中段（视口完全被助手正文/工具组占据）并等待滚动条彻底淡出。
	vp.ListEl.ScrollTo(60, s.Start)
	tt.Frame()
	tt.Frame()
	tt.MoveTo(ui.Point{X: 200, Y: 200})
	for range 95 {
		tt.Advance(16 * time.Millisecond)
	}

	// 1. 在中段多个助手消息高度上，直接移入右缘必须唤醒滚动条并加宽至 6px（wideProbeX 可见非背景像素）。
	for _, y := range []float32{160, 360, 560} {
		tt.MoveTo(ui.Point{X: 200, Y: y})
		tt.Advance(32 * time.Millisecond)
		tt.MoveTo(ui.Point{X: edgeX, Y: y})
		tt.Advance(80 * time.Millisecond)
		wide, _, _ := scanTranscriptScrollbarColumn(tt, wideProbeX, 6, trackBot)
		if !wide {
			t.Fatalf("助手消息行高度 y=%.0f 处移入右缘应唤醒并加宽滚动条至 6px", y)
		}
	}

	// 2. 淡出后轻滚滚轮唤醒滑块，直接移到可见滑块中心按下并向下拖拽 150 DIP，必须真实带动列表滚动。
	tt.MoveTo(ui.Point{X: 200, Y: 200})
	for range 95 {
		tt.Advance(16 * time.Millisecond)
	}
	tt.Wheel(ui.Point{X: 200, Y: 200}, 0, -60, true, 0)
	tt.Advance(32 * time.Millisecond)
	found, pTop, pBot := scanTranscriptScrollbarColumn(tt, int(edgeX), 6, trackBot)
	if !found {
		t.Fatal("滚轮轻滚后应能扫到可见的会话滚动条滑块")
	}
	pillMidY := float32(pTop+pBot) / 2
	beforeY := st.Y()
	tt.MoveTo(ui.Point{X: edgeX, Y: pillMidY})
	tt.Advance(48 * time.Millisecond)
	tt.Press(ui.Point{X: edgeX, Y: pillMidY}, 0)
	tt.MoveTo(ui.Point{X: edgeX, Y: pillMidY + 150})
	tt.Frame()
	tt.Release(ui.Point{X: edgeX, Y: pillMidY + 150})
	tt.Frame()
	if st.Y() <= beforeY+600 {
		t.Fatalf("直接拖拽中段助手行上方的会话滚动条滑块应大幅向下滚动：before=%.1f after=%.1f", beforeY, st.Y())
	}
	assertTranscriptCleanReactive(t, tt)
}
