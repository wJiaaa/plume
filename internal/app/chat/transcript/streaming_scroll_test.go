// streaming_scroll_test.go 验证对话流 4 种流式滚动交互与离底暂停 60fps 追高重排：
// 1. 滑块拖拽：流式持续输出期间按压即解绑 FollowEnd、零抓空、不反拉、不比例漂移、松手停稳、回底恢复跟随；
// 2. 轨道点击：流式期间点击上方轨道平滑翻页离底、不被吸回；
// 3. 触控板滚轮：流式期间精准向上滚动首帧挣脱 FollowEnd、顶部阅读锚点零漂移、回底恢复跟随；
// 4. 外接鼠标滚轮：流式期间 150ms 惯性滑行完整走完不被误杀、停稳不反拉；
// 5. 离底暂停 buildGrowingReply：滚离底部或拖拽滑块后零每帧 pinnedHSig 高度改写重排，回底无缝恢复。
package transcript

import (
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
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func setupStreamingScrollTranscript(t *testing.T, id string) (*state.App, *state.SessionView, *statetranscript.ChatMessage, *statetranscript.TranscriptViewport, *ui.Tester) {
	t.Helper()
	sv := makeMultiRoundView(id, 8, false)
	now := time.Unix(1_700_000_000, 0)
	for i, msg := range sv.Messages {
		if msg != nil && msg.Mine {
			msg.Text = fmt.Sprintf("HISTORY-ANCHOR-%02d 请详细分析架构并给出分步方案。", i)
		}
	}
	user := &statetranscript.ChatMessage{Id: 801, Seq: 801, Mine: true, Done: true, CreatedAt: now, Text: "请持续流式输出长篇分析报告。"}
	reply := &statetranscript.ChatMessage{
		Id: 802, Seq: 802, Mine: false, Done: false, CreatedAt: now, StartedAt: now, ModelID: "model-a",
		Text: "## 流式分析报告\n\n第一段初始化正文，确保回复行立即挂载并开始平滑长高。\n",
	}
	sv.Messages = append(sv.Messages, user, reply)
	sv.Cancel = func() {}

	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("off")
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "流式滚动回归", CWD: "/tmp/proj"}})
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 820
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	p := theme.Compute(false, s.RGB(59, 130, 246), 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			BuildTranscriptFor(a, &Host{}, sv, cp)
		})
	}, 820, 480)
	tt.SetLocale("zh-Hans")
	for i := 0; i < 6; i++ {
		reply.Text += fmt.Sprintf("\n- 初始段落条目 %02d：保证列表在测试开始时已经充分溢出并处于贴底跟随态。", i)
		reply.SyncStream(true)
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Advance(32 * time.Millisecond)
	}
	vp := a.TranscriptViewportFor(cp, sv)
	if vp == nil || vp.ListEl == nil || vp.ScrollState == nil || vp.ScrollState.MaxY() < 300 {
		t.Fatalf("对话流未正确溢出挂载：vp=%v MaxY=%.1f", vp != nil, kit.ScrollMaxY(vp.ScrollState))
	}
	return a, sv, reply, vp, tt
}

func appendStreamChunk(a *state.App, reply *statetranscript.ChatMessage, seq int) {
	reply.Text += fmt.Sprintf("\n%d. 流式增量输出行：持续拉高对话流内容，用于验证滚动稳定性与零反拉体验（chunk-%03d）。", seq, seq)
	reply.SyncStream(true)
	a.SessionSignal(a.CurrentID).BumpMessages()
}

func firstVisibleHistoryAnchor(tt *ui.Tester, listRect ui.Rect) (string, ui.Rect, bool) {
	for _, acc := range tt.AccessAll() {
		if strings.Contains(acc.Name, "HISTORY-ANCHOR-") && acc.Bounds.H > 0 &&
			acc.Bounds.Y >= listRect.Y+4 && acc.Bounds.Y+acc.Bounds.H <= listRect.Y+listRect.H-4 {
			if r, ok := tt.Find(acc.Name); ok {
				return acc.Name, r, true
			}
		}
	}
	return "", ui.Rect{}, false
}

// TestStreamingTranscriptScrollbarDragTrackClickTrackpadAndWheel 端到端覆盖对话流 4 种流式滚动交互。
func TestStreamingTranscriptScrollbarDragTrackClickTrackpadAndWheel(t *testing.T) {
	t.Run("scrollbar_drag_no_fight_no_drift_and_resume_at_bottom", func(t *testing.T) {
		a, _, reply, vp, tt := setupStreamingScrollTranscript(t, "sess-012-drag")
		st := vp.ScrollState
		listRect := vp.ListEl.Bounds()
		if !vp.ListEl.AtEnd() {
			t.Fatalf("前置应在底部跟随态：Y=%.1f MaxY=%.1f", st.Y(), st.MaxY())
		}

		// 先等滚动条彻底淡出隐藏，验证右缘移入即刻抓中（零抓空）。
		tt.MoveTo(ui.Point{X: 200, Y: 200})
		for range 70 {
			tt.Advance(16 * time.Millisecond)
		}

		// 移入右缘靠近底端滑块中心并立刻按下（不额外 Advance 等淡入）。
		edgeX := listRect.X + listRect.W - 4
		grabY := listRect.Y + listRect.H - 28
		tt.MoveTo(ui.Point{X: edgeX, Y: grabY})
		tt.Press(ui.Point{X: edgeX, Y: grabY}, 0)

		// 流式高速追加多行 Markdown，同时向上拖动滑块 108px，验证可视顶部行单调向上不反拉。
		prevFirst, _ := vp.ListEl.Visible()
		for step := 1; step <= 6; step++ {
			appendStreamChunk(a, reply, step)
			appendStreamChunk(a, reply, step+100)
			tt.MoveTo(ui.Point{X: edgeX, Y: grabY - float32(step*18)})
			tt.Advance(16 * time.Millisecond)
			curFirst, _ := vp.ListEl.Visible()
			if curFirst > prevFirst {
				t.Fatalf("拖拽滑块第 %d 步发生向下反拉：prevFirst=%d curFirst=%d", step, prevFirst, curFirst)
			}
			prevFirst = curFirst
		}

		// 松手后继续高速流式输出 25 帧：顶部可见历史锚点屏幕纵坐标与 scrollY 纹丝不动，绝不被拉回底。
		tt.Release(ui.Point{X: edgeX, Y: grabY - 108})
		tt.Frame()
		anchorName, _, hasAnchor := firstVisibleHistoryAnchor(tt, listRect)
		if !hasAnchor {
			t.Fatalf("向上拖拽后应显示历史消息锚点，texts=%q", tt.Texts())
		}
		anchorRect, ok := tt.Find(anchorName)
		if !ok {
			t.Fatalf("未定位到松手锚点 %q", anchorName)
		}
		for step := 7; step <= 31; step++ {
			appendStreamChunk(a, reply, step)
			tt.Advance(32 * time.Millisecond)
			curRect, ok := tt.Find(anchorName)
			if !ok || math.Abs(float64(curRect.Y-anchorRect.Y)) > 1.5 {
				t.Fatalf("松手后流式第 %d 帧阅读锚点漂移或被反拉：anchor=%q baseY=%.1f curY=%.1f ok=%v Y=%.1f MaxY=%.1f AtEnd=%v", step, anchorName, anchorRect.Y, curRect.Y, ok, st.Y(), st.MaxY(), vp.ListEl.AtEnd())
			}
		}
		if vp.ListEl.AtEnd() {
			t.Fatalf("离底阅读期间绝不应被吸回底部：Y=%.1f MaxY=%.1f", st.Y(), st.MaxY())
		}

		// 主动滚回底部后应自动恢复贴底跟随。
		vp.ListEl.ScrollToEnd()
		tt.Frame()
		for step := 32; step <= 38; step++ {
			appendStreamChunk(a, reply, step)
			tt.Advance(32 * time.Millisecond)
		}
		if !vp.ListEl.AtEnd() && st.MaxY()-st.Y() > 8 {
			t.Fatalf("滚回底部后应自动恢复贴底跟随：AtEnd=%v Y=%.1f MaxY=%.1f", vp.ListEl.AtEnd(), st.Y(), st.MaxY())
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("track_click_page_up_stays_away_during_streaming", func(t *testing.T) {
		a, _, reply, vp, tt := setupStreamingScrollTranscript(t, "sess-012-track")
		st := vp.ScrollState
		listRect := vp.ListEl.Bounds()
		startFirst, _ := vp.ListEl.Visible()

		edgeX := listRect.X + listRect.W - 4
		trackUpY := listRect.Y + 40
		tt.MoveTo(ui.Point{X: edgeX, Y: trackUpY})
		tt.ClickAt(ui.Point{X: edgeX, Y: trackUpY})
		for step := 1; step <= 20; step++ {
			appendStreamChunk(a, reply, step)
			tt.Advance(24 * time.Millisecond)
		}
		endFirst, _ := vp.ListEl.Visible()
		if endFirst >= startFirst || st.MaxY()-st.Y() < 150 {
			t.Fatalf("流式期间点击上方轨道应明显上翻且不被吸回：startFirst=%d endFirst=%d dist=%.1f", startFirst, endFirst, st.MaxY()-st.Y())
		}
		if vp.ListEl.AtEnd() {
			t.Fatalf("轨道上翻后不应被 FollowEnd 吸回底部")
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("trackpad_precise_scroll_up_releases_immediately_and_resumes", func(t *testing.T) {
		a, _, reply, vp, tt := setupStreamingScrollTranscript(t, "sess-012-trackpad")
		st := vp.ScrollState
		listRect := vp.ListEl.Bounds()
		midPt := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}

		// 先触发流式长高让 GrowingReply 处于活跃追高期，紧接着发触控板精准向上滚。
		appendStreamChunk(a, reply, 1)
		tt.Frame()
		beforeDist := st.MaxY() - st.Y()
		for i := 0; i < 4; i++ {
			tt.Wheel(midPt, 0, -48, true, 0)
			appendStreamChunk(a, reply, 2+i)
		}
		tt.Frame()
		awayDist := st.MaxY() - st.Y()
		anchorName, anchorRect, hasAnchor := firstVisibleHistoryAnchor(tt, listRect)
		if !hasAnchor || awayDist-beforeDist < 100 {
			t.Fatalf("触控板向上滚应立即挣脱 FollowEnd 离底并显露历史锚点：beforeDist=%.1f awayDist=%.1f hasAnchor=%v", beforeDist, awayDist, hasAnchor)
		}
		for step := 10; step <= 30; step++ {
			appendStreamChunk(a, reply, step)
			tt.Advance(32 * time.Millisecond)
			curRect, ok := tt.Find(anchorName)
			if !ok || math.Abs(float64(curRect.Y-anchorRect.Y)) > 1.5 {
				t.Fatalf("触控板停手后流式第 %d 帧历史锚点漂移或反拉：baseY=%.1f curY=%.1f ok=%v", step, anchorRect.Y, curRect.Y, ok)
			}
			if vp.ListEl.AtEnd() {
				t.Fatalf("触控板停手后第 %d 帧不应被吸回底部", step)
			}
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("mouse_wheel_150ms_glide_completes_during_streaming", func(t *testing.T) {
		a, _, reply, vp, tt := setupStreamingScrollTranscript(t, "sess-012-wheel")
		st := vp.ScrollState
		listRect := vp.ListEl.Bounds()
		midPt := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}

		// 定位当前视口顶部附近的已知用户提问锚点，直接以屏幕纵坐标推进量衡量 150ms 滑行完整性。
		anchorBefore, ok := tt.Find("请持续流式输出长篇分析报告。")
		if !ok {
			t.Fatalf("未找到提问锚点，texts=%q", tt.Texts())
		}

		// 外接鼠标向上滚一格（Precise=false），并在 150ms 滑行全过程持续流式追加内容。
		tt.Wheel(midPt, 0, -140, false, 0)
		anchorF1, ok := tt.Find("请持续流式输出长篇分析报告。")
		if !ok {
			t.Fatal("首帧后提问锚点丢失")
		}
		movedF1 := anchorF1.Y - anchorBefore.Y
		for step := 1; step <= 12; step++ {
			appendStreamChunk(a, reply, step)
			tt.Frame()
		}
		anchorAfter, ok := tt.Find("请持续流式输出长篇分析报告。")
		if !ok {
			t.Fatal("滑行后提问锚点丢失")
		}
		movedTotal := anchorAfter.Y - anchorBefore.Y
		if movedTotal < 110 || movedTotal-movedF1 < 55 {
			t.Fatalf("流式期间外接鼠标滚轮 150ms 滑行被腰斩：movedF1=%.1f movedTotal=%.1f AtEnd=%v", movedF1, movedTotal, vp.ListEl.AtEnd())
		}
		// 滑行结束后继续流式输出 15 帧，锚点纹丝不动且绝不被拉回底。
		settledY := anchorAfter.Y
		for step := 13; step <= 27; step++ {
			appendStreamChunk(a, reply, step)
			tt.Advance(32 * time.Millisecond)
			cur, ok := tt.Find("请持续流式输出长篇分析报告。")
			if !ok || math.Abs(float64(cur.Y-settledY)) > 1.5 {
				t.Fatalf("外接滚轮滑行结束后流式第 %d 帧发生反拉漂移：settledY=%.1f curY=%.1f ok=%v", step, settledY, cur.Y, ok)
			}
		}
		if vp.ListEl.AtEnd() || st.MaxY()-st.Y() < 100 {
			t.Fatalf("外接滚轮滑行结束后不应被吸回底部：AtEnd=%v dist=%.1f", vp.ListEl.AtEnd(), st.MaxY()-st.Y())
		}
		assertTranscriptCleanReactive(t, tt)
	})
}

// TestStreamingGrowingReplyPausesPinnedHeightWhenAway 验证离底回看或按住滑块期间
// buildGrowingReply 立即释放 pinnedHSig(-1) 并停止 60fps 高度改写重排，滚回底部后无缝恢复平滑跟读。
func TestStreamingGrowingReplyPausesPinnedHeightWhenAway(t *testing.T) {
	posWrites, negWrites := 0, 0
	prevHook := viewport.OnGrowingReplyPinWrite
	viewport.OnGrowingReplyPinWrite = func(_ string, h float32) {
		if h >= 0 {
			posWrites++
		} else {
			negWrites++
		}
	}
	t.Cleanup(func() { viewport.OnGrowingReplyPinWrite = prevHook })

	a, _, reply, vp, tt := setupStreamingScrollTranscript(t, "sess-012-pin-pause")
	if posWrites == 0 {
		t.Fatal("贴底流式阶段 buildGrowingReply 应正常执行两级弹簧高度平滑写入")
	}

	// 1. 滚离底部后，应立刻释放 pinnedHSig(-1)，且后续 25 帧持续流式追加期间零正值 pinnedHSig 写入。
	listRect := vp.ListEl.Bounds()
	midPt := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
	tt.Wheel(midPt, 0, -240, true, 0)
	tt.Frame()
	if vp.ListEl.AtEnd() {
		t.Fatal("向上滚动后应处于离底态")
	}
	posBeforeAway := posWrites
	negBeforeAway := negWrites
	for step := 1; step <= 25; step++ {
		appendStreamChunk(a, reply, step)
		tt.Advance(32 * time.Millisecond)
	}
	if posWrites != posBeforeAway {
		t.Fatalf("离底回看期严禁 60fps 改写 pinnedHSig 引发整列重排：before=%d after=%d（新增 %d 次）", posBeforeAway, posWrites, posWrites-posBeforeAway)
	}
	if negBeforeAway == 0 && negWrites == 0 {
		t.Fatal("离底后应将 pinnedHSig 释放为 -1（自然高度）")
	}

	// 2. 主动滚回底部恢复跟读后，继续流式追加应自动恢复平滑追高写入。
	vp.ListEl.ScrollToEnd()
	tt.Frame()
	posBeforeResume := posWrites
	for step := 26; step <= 32; step++ {
		appendStreamChunk(a, reply, step)
		tt.Advance(32 * time.Millisecond)
	}
	if posWrites <= posBeforeResume {
		t.Fatalf("滚回底部恢复跟读后 buildGrowingReply 应自动恢复平滑追高：before=%d after=%d", posBeforeResume, posWrites)
	}
	assertTranscriptCleanReactive(t, tt)
}

// TestStreamingReplySingleMotionAboveFloatingComposer 验证主对话在悬浮输入框场景下的单一运动源流式跟底契约：
// 1. 流式输出多段正文与表格期间，列表零滚动下压滞后（MaxY-Y <= 1px），GrowingReply 持续平滑追高且单帧无硬跳；
// 2. 新行在 GrowingReply 追高途中完整渲染不被纵向切半（底缘墨迹完整），且不侵入悬浮输入框上沿；
// 3. 流式结算后操作栏底边维持标准 34px 净距，不在输入框上方额外制造多余空白区。
func TestStreamingReplySingleMotionAboveFloatingComposer(t *testing.T) {
	posWrites := 0
	prevHook := viewport.OnGrowingReplyPinWrite
	viewport.OnGrowingReplyPinWrite = func(_ string, h float32) {
		if h >= 0 {
			posWrites++
		}
	}
	t.Cleanup(func() { viewport.OnGrowingReplyPinWrite = prevHook })

	sv := makeMultiRoundView("sess-stream-above-composer", 8, false)
	now := time.Unix(1_700_000_000, 0)
	for i, msg := range sv.Messages {
		if msg != nil && msg.Mine {
			msg.Text = fmt.Sprintf("HISTORY-ANCHOR-%02d 请对比流式输出位置与输入框边界。", i)
		}
	}
	user := &statetranscript.ChatMessage{Id: 901, Seq: 901, Mine: true, Done: true, CreatedAt: now, Text: "流式锚点提问：请持续输出多段正文与表格。"}
	reply := &statetranscript.ChatMessage{
		Id: 902, Seq: 902, Mine: false, Done: false, CreatedAt: now, StartedAt: now, FirstWordAt: now, ModelID: "model-a",
		Text: "流式首段：验证新字在单运动源下完整清晰地平滑上移。\n",
	}
	sv.Messages = append(sv.Messages, user, reply)
	sv.Cancel = func() {}

	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("off")
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "悬浮输入区上方流式展开", CWD: "/tmp/proj"}})
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 860
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	host := &Host{Deps: Deps{Composer: &composer.Host{Tools: &chattools.Host{}}}}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, host, cp)
	}, 860, 620)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}

	vp := a.TranscriptViewportFor(cp, sv)
	if vp == nil || vp.ListEl == nil || vp.ScrollState == nil {
		t.Fatalf("未挂载对话列表视口")
	}
	dockH := cp.EnsureComposerDockH().Peek()
	if dockH < 80 {
		t.Fatalf("悬浮输入区未测得有效高度：dockH=%.1f", dockH)
	}

	chunks := []string{
		"\n\n### 第一节：单运动源展开",
		"\n\n新生成的文字应保持完整字形不被纵向切半，同时消除外层滚动滞后下压。",
		"\n\n- 列表条目一：连续折行检查跟底稳定",
		"\n- 列表条目二：确保无双弹簧滞后",
		"\n- 列表条目三：底部保持原 34px 紧凑净距",
		"\n- 列表条目四：验证流式不冲淡新行",
		"\n\n最后一段补齐正文，用于确认结束时操作栏平稳落位且不在输入框上方留出多余空白区。",
	}

	maxLag := float32(0)
	maxJump := float32(0)
	maxOverflowPastComposer := float32(0)
	moveFrames := 0
	var prevAnchorY float32
	hasPrevAnchor := false
	checkedUnclippedTail := false

	checkFrameLayoutAndInk := func(frame int) {
		lr := vp.ListEl.Bounds()
		curDock := cp.EnsureComposerDockH().Peek()
		composerTop := lr.Y + lr.H - curDock
		// 1. 校验每帧对话流正文节点底边不越过悬浮输入框顶边（不掉入输入框背后再往上钻）。
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleButton || acc.Role == ui.RoleTextField || acc.Bounds.H <= 0 || acc.Bounds.W <= 0 {
				continue
			}
			// 仅检查对话流正文列（避开底部输入框工具栏文本：其 Y 起点已在 composerTop 以下）。
			if acc.Bounds.Y < lr.Y || acc.Bounds.Y >= composerTop-2 {
				continue
			}
			if acc.Bounds.X < lr.X+40 || acc.Bounds.X > lr.X+lr.W-40 {
				continue
			}
			if over := acc.Bounds.Y + acc.Bounds.H - composerTop; over > maxOverflowPastComposer {
				maxOverflowPastComposer = over
			}
		}
		// 2. 当新行刚冒出且处于 GrowingReply 追高途中时，确认新行下半截字形仍有清晰墨迹（不被 ClipOverflow 横向切半）。
		if !checkedUnclippedTail && frame >= 40 && frame <= 180 {
			img := tt.Image()
			if img == nil {
				return
			}
			scale := float32(img.Bounds().Dx()) / 860.0
			if scale < 1 {
				scale = 1
			}
			b := img.Bounds()
			topOff := img.PixOffset(b.Min.X+12, b.Min.Y+4)
			br, bg, bb := int(img.Pix[topOff]), int(img.Pix[topOff+1]), int(img.Pix[topOff+2])
			if r, ok := tt.Find("列表条目二：确保无双弹簧滞后"); ok && r.H >= 10 && r.Y+r.H < composerTop-20 {
				ly0 := max(b.Min.Y, int(math.Round(float64((r.Y+r.H*0.55)*scale))))
				ly1 := min(b.Max.Y, int(math.Round(float64((r.Y+r.H*0.95)*scale))))
				lx0 := max(b.Min.X, int(math.Round(float64(r.X*scale))))
				lx1 := min(b.Max.X, int(math.Round(float64((r.X+r.W)*scale))))
				ink := 0
				for y := ly0; y < ly1; y++ {
					for x := lx0; x < lx1; x++ {
						off := img.PixOffset(x, y)
						dr := int(img.Pix[off]) - br
						dg := int(img.Pix[off+1]) - bg
						db := int(img.Pix[off+2]) - bb
						if dr < 0 {
							dr = -dr
						}
						if dg < 0 {
							dg = -dg
						}
						if db < 0 {
							db = -db
						}
						if dr+dg+db > 60 {
							ink++
						}
					}
				}
				if ink > 20 {
					checkedUnclippedTail = true
				}
			}
		}
	}

	chunkIdx := 0
	for frame := 0; frame < 200; frame++ {
		if frame%22 == 0 && chunkIdx < len(chunks) {
			reply.Text += chunks[chunkIdx]
			reply.SyncStream(true)
			a.ViewSignal(sv.Id, sv).BumpMessages()
			chunkIdx++
		}
		tt.Advance(16 * time.Millisecond)
		if lag := kit.ScrollMaxY(vp.ScrollState) - kit.ScrollY(vp.ScrollState); lag > maxLag {
			maxLag = lag
		}
		checkFrameLayoutAndInk(frame)
		if anchor, ok := tt.Find(user.Text); ok {
			if hasPrevAnchor {
				dy := anchor.Y - prevAnchorY
				if dy < 0 {
					dy = -dy
				}
				if dy > 0.1 {
					moveFrames++
					if dy > maxJump {
						maxJump = dy
					}
				}
			}
			prevAnchorY = anchor.Y
			hasPrevAnchor = true
		}
	}

	if maxLag > 1.0 {
		t.Fatalf("流式跟底不应产生把内容压入输入框背面的滚动滞后：maxLag=%.2fpx（期望 <= 1.0px）", maxLag)
	}
	if maxOverflowPastComposer > 2.0 {
		t.Fatalf("常规流式输出正文底边越入悬浮输入框区域：maxOverflow=%.2fpx（期望 <= 2.0px）", maxOverflowPastComposer)
	}
	if !checkedUnclippedTail {
		t.Fatalf("流式追高途中新行下半截字形未呈现清晰墨迹（疑似被纵向裁切或冲淡）")
	}
	if posWrites == 0 || moveFrames < 8 {
		t.Fatalf("GrowingReply 应持续驱动多帧平滑上移：posWrites=%d moveFrames=%d", posWrites, moveFrames)
	}
	if maxJump > 14 {
		t.Fatalf("流式单帧位移过大出现硬顶：maxJump=%.2fpx（期望 <= 14px）", maxJump)
	}

	// 流式落定后验证操作栏底边相对悬浮输入框顶边维持原 34px 紧凑净距（±8px 误差）。
	reply.Done = true
	reply.FinishedAt = now.Add(3 * time.Second)
	sv.Cancel = nil
	reply.SyncStream(false)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	a.ViewSignal(sv.Id, sv).BumpRunning()
	for range 45 {
		tt.Advance(16 * time.Millisecond)
	}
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
		t.Fatalf("流式结束后未找到末条助手回复复制按钮")
	}
	lr := vp.ListEl.Bounds()
	curDock := cp.EnsureComposerDockH().Peek()
	expectedBot := lr.Y + lr.H - (curDock + viewport.FloatingComposerGap)
	actualBot := actionBtn.Y + actionBtn.H
	if math.Abs(float64(expectedBot-actualBot)) > 8 {
		t.Fatalf("流式结算后底端净距不符：expectedBot=%.1f actualBot=%.1f diff=%.1f (dockH=%.1f)", expectedBot, actualBot, expectedBot-actualBot, curDock)
	}
	assertTranscriptCleanReactive(t, tt)
}
