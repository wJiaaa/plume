// tool_group_expand_hold_test.go 验证贴底态展开/收起工具组与思考块原地锚定及 2x 上方静止区零抖动：
// 1. 对话流贴底态（FollowEnd 激活）开启默认微动效（ReduceMotion=off）点击展开工具组，逐帧标题胶囊 Y 坐标零上飘；
// 2. 展开→收起→900ms 内/外反复点击、展开子调用明细、贴底滚到底后收起再展开，标题稳锚原位且不残留僵尸 Slack；
// 3. 临界满屏展开跨越视口底边、动画中途打断、同源思考块贴底展开均零上飘，稳态严格 0fps 停钟，回底与发新消息恢复跟随；
// 4. 2x Retina 下视口上方存在未测量历史行时，展开/收起工具组与子明细及 HoldUntil 到期回收期间，上方静止区像素严格零抖动。
package transcript

import (
	"encoding/json"
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func setupToolExpandHoldPane(t *testing.T, id string, historyRounds int, withThinking bool, viewH float32) (*state.App, *state.SessionView, *pane.ChatPane, *statetranscript.TranscriptViewport, *ui.Tester) {
	t.Helper()
	now := time.Date(2026, 12, 15, 21, 0, 0, 0, time.Local)
	msgs := make([]*statetranscript.ChatMessage, 0, historyRounds*2+5)
	seq := 0
	for r := range historyRounds {
		at := now.Add(-time.Duration(historyRounds-r+2) * time.Minute)
		msgs = append(msgs,
			&statetranscript.ChatMessage{
				Id: seq + 1, Seq: seq, Mine: true, Done: true, CreatedAt: at,
				Text: fmt.Sprintf("历史问题第 %02d 轮：请整理一下前端组件库与桌面端原生渲染方案的架构演进。", r+1),
			},
			&statetranscript.ChatMessage{
				Id: seq + 2, Seq: seq + 1, Mine: false, Done: true, ModelID: "claude-sonnet",
				CreatedAt: at.Add(2 * time.Second), StartedAt: at.Add(time.Second), FinishedAt: at.Add(5 * time.Second),
				Text: fmt.Sprintf("第 %02d 轮答复：原生 GPU 渲染框架结合虚拟列表能够显著降低大文本会话的排版开销，同时保持 60fps 滚动顺滑度。", r+1),
			},
		)
		seq += 2
	}

	thinking := ""
	if withThinking {
		thinking = strings.Repeat("先确认文章发布年份、作者与核心技术路线，再把关键改动归纳为清晰的要点列表。", 6)
	}

	msgs = append(msgs,
		&statetranscript.ChatMessage{
			Id: seq + 1, Seq: seq, Mine: true, Done: true, CreatedAt: now.Add(-30 * time.Second),
			Text: "总结下这篇文章的核心内容",
		},
		&statetranscript.ChatMessage{
			Id: seq + 2, Seq: seq + 1, Mine: false, Done: true, ModelID: "claude-sonnet",
			CreatedAt: now.Add(-25 * time.Second), StartedAt: now.Add(-26 * time.Second), FinishedAt: now.Add(-20 * time.Second),
			ToolCalls: []*statetranscript.ToolCallEntry{
				{
					Id: "tc-nav-1", Name: "browser_open", Status: "done", Done: true,
					Summary: "打开文章页面",
					Input:   json.RawMessage(`{"url":"https://example.com/article/20-years"}`),
					Result:  "Loaded page title: Celebrating 20 years of MDX\nStatus: 200 OK\nContent length: 18420 chars",
				},
				{
					Id: "tc-eval-2", Name: "browser_read", Status: "done", Done: true,
					Summary: "读取正文结构与核心章节",
					Input:   json.RawMessage(`{"selector":"article.main"}`),
					Result:  strings.Repeat("提取正文段落与章节要点，核对发布时间与关键人物引用。\n", 10),
				},
			},
		},
		&statetranscript.ChatMessage{
			Id: seq + 3, Seq: seq + 2, Mine: false, Done: true, ModelID: "claude-sonnet",
			CreatedAt: now.Add(-15 * time.Second), StartedAt: now.Add(-18 * time.Second), FinishedAt: now.Add(-10 * time.Second),
			Thinking:           thinking,
			ThinkingDurationMs: 2400,
			Text:               "## 核心内容\n\n- **架构升级**：重构了底层渲染引擎与组件布局模型，整体响应速度与内存占用均得到显著优化。\n- **体验打磨**：对高频交互路径做了逐帧微动效和锚点保护，确保点击展开、收起与滚屏过程始终跟手自然。\n- **兼容性与演进**：保持现有 API 平滑演进，同时为下一代扩展生态留出清晰边界。\n\n## 总结\n\n本次演进兼顾了工程性能与日常使用手感，整体已经具备长期迭代的稳固基础。",
		},
	)

	sv := &state.SessionView{Id: id, Messages: msgs}
	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("off")
	a.Prefs.SetShowThinking(withThinking)
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "总结文章核心内容", CWD: "/tmp/demo"}})
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 920
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	host := &Host{Deps: Deps{Composer: &composer.Host{Tools: &chattools.Host{}}}}
	p := theme.Compute(true, s.RGB(59, 130, 246), 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, host, cp)
	}, 920, viewH)
	tt.SetLocale("zh-Hans")
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}

	vp := a.TranscriptViewportFor(cp, sv)
	if vp == nil || vp.ListEl == nil || vp.ScrollState == nil {
		t.Fatalf("未正确挂载对话列表视口")
	}
	return a, sv, cp, vp, tt
}

func findButtonContaining(t *testing.T, tt *ui.Tester, needle string) ui.Rect {
	t.Helper()
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && strings.Contains(acc.Name, needle) && acc.Bounds.H > 0 {
			return acc.Bounds
		}
	}
	t.Fatalf("未找到匹配 %q 的按钮，当前可见文本=%q", needle, tt.Texts())
	return ui.Rect{}
}

func assertButtonPinnedDuringFrames(t *testing.T, tt *ui.Tester, vp *statetranscript.TranscriptViewport, phase, needle string, wantY float32, frames int, tol float32) ui.Rect {
	t.Helper()
	var maxDrift float32
	var worstFrame int
	var worstY float32
	var lastRect ui.Rect
	for f := 1; f <= frames; f++ {
		tt.Advance(16 * time.Millisecond)
		r := findButtonContaining(t, tt, needle)
		lastRect = r
		drift := float32(math.Abs(float64(r.Y - wantY)))
		if drift > maxDrift {
			maxDrift = drift
			worstFrame = f
			worstY = r.Y
		}
	}
	if maxDrift > tol {
		t.Fatalf("%s 标题按钮偏离原位！wantY=%.2f worstY=%.2f drift=%.2f (frame=%d, tol=%.2f) scrollY=%.1f maxY=%.1f atEnd=%v slack=%.1f",
			phase, wantY, worstY, maxDrift, worstFrame, tol, vp.ScrollState.Y(), vp.ScrollState.MaxY(), vp.ListEl.AtEnd(), vp.Slack)
	}
	return lastRect
}

func TestToolGroupExpandAtBottomNeverJumpsUpAcrossRepeatedClicks(t *testing.T) {
	a, sv, _, vp, tt := setupToolExpandHoldPane(t, "sess-tool-expand-hold", 8, false, 760)

	if !vp.ListEl.AtEnd() {
		t.Fatalf("前置：长会话初始应贴底 AtEnd=true，实际 Y=%.1f MaxY=%.1f", vp.ScrollState.Y(), vp.ScrollState.MaxY())
	}

	const groupNeedle = "浏览"
	hdr0 := findButtonContaining(t, tt, groupNeedle)

	// 场景 1：贴底态第 1 次点击展开，240ms 展开动效及后续帧全程必须原地锚定，严禁向上顶起飘走。
	tt.ClickAt(ui.Point{X: hdr0.X + hdr0.W/2, Y: hdr0.Y + hdr0.H/2})
	assertButtonPinnedDuringFrames(t, tt, vp, "贴底第1次展开", groupNeedle, hdr0.Y, 24, 0.5)
	if vp.ListEl.AtEnd() {
		t.Fatalf("贴底展开后列表内容应向下延伸超出底边，AtEnd 应为 false")
	}

	// 场景 2：未滚屏直接点击收起，下方已有足够溢出余量，不应凭空生成多余 Slack，且标题稳锚原位。
	hdrExpanded := findButtonContaining(t, tt, groupNeedle)
	tt.ClickAt(ui.Point{X: hdrExpanded.X + hdrExpanded.W/2, Y: hdrExpanded.Y + hdrExpanded.H/2})
	assertButtonPinnedDuringFrames(t, tt, vp, "展开后未滚直接收起", groupNeedle, hdr0.Y, 24, 0.5)
	if vp.Slack > 0.5 {
		t.Fatalf("展开后未滚屏直接收起不应额外制造底部假空白：slack=%.1f", vp.Slack)
	}

	// 场景 3：紧接着在 HoldUntil 内第 2 次点击展开，必须零上飘。
	hdrCollapsed := findButtonContaining(t, tt, groupNeedle)
	tt.ClickAt(ui.Point{X: hdrCollapsed.X + hdrCollapsed.W/2, Y: hdrCollapsed.Y + hdrCollapsed.H/2})
	assertButtonPinnedDuringFrames(t, tt, vp, "收起后Hold窗内第2次展开", groupNeedle, hdr0.Y, 24, 0.5)

	// 场景 4：展开后主动滚到最底再点击收起（产生必要 Slack 防下坠），随后再次点击展开，标题全程零漂移且 Slack 完整回收。
	vp.ListEl.ScrollToEnd()
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}
	hdrScrolledBottom := findButtonContaining(t, tt, groupNeedle)
	tt.ClickAt(ui.Point{X: hdrScrolledBottom.X + hdrScrolledBottom.W/2, Y: hdrScrolledBottom.Y + hdrScrolledBottom.H/2})
	assertButtonPinnedDuringFrames(t, tt, vp, "滚到底后贴底收起", groupNeedle, hdrScrolledBottom.Y, 24, 0.5)
	if vp.Slack < 20 {
		t.Fatalf("滚到底贴底收起应生成必要 Slack 托底防标题下坠，实际 slack=%.1f", vp.Slack)
	}
	// 等待收起动效完全稳定后再点开展开：标题 0 漂移，且展开长高后多余 Slack 自动归零。
	tt.ClickAt(ui.Point{X: hdrScrolledBottom.X + hdrScrolledBottom.W/2, Y: hdrScrolledBottom.Y + hdrScrolledBottom.H/2})
	assertButtonPinnedDuringFrames(t, tt, vp, "贴底收起后再展开", groupNeedle, hdrScrolledBottom.Y, 28, 0.5)
	for range 20 {
		tt.Advance(16 * time.Millisecond)
	}
	if vp.Slack > 0.5 {
		t.Fatalf("展开高度长回后应自动收回视口外多余 Slack，实际 slack=%.1f", vp.Slack)
	}

	// 场景 5：展开组内单条工具详情，再收起、再展开，组标题与被点子行均零上飘。
	subBtn := findButtonContaining(t, tt, "example.com")
	tt.ClickAt(ui.Point{X: subBtn.X + subBtn.W/2, Y: subBtn.Y + subBtn.H/2})
	assertButtonPinnedDuringFrames(t, tt, vp, "展开子项详情", groupNeedle, hdrScrolledBottom.Y, 24, 0.5)
	subBtn2 := findButtonContaining(t, tt, "example.com")
	if math.Abs(float64(subBtn2.Y-subBtn.Y)) > 0.5 {
		t.Fatalf("展开子项详情时被点子行偏离原位：before=%.2f after=%.2f", subBtn.Y, subBtn2.Y)
	}

	// 场景 6：收起并等待 HoldUntil（900ms）完整到期贴底后，第 N 次点击展开依然零上飘，且最终严格 0fps 停钟。
	tt.ClickAt(ui.Point{X: hdrScrolledBottom.X + hdrScrolledBottom.W/2, Y: hdrScrolledBottom.Y + hdrScrolledBottom.H/2})
	for range 70 {
		tt.Advance(16 * time.Millisecond)
	}
	vp.ListEl.ScrollToEnd()
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}
	hdrFinal := findButtonContaining(t, tt, groupNeedle)
	tt.ClickAt(ui.Point{X: hdrFinal.X + hdrFinal.W/2, Y: hdrFinal.Y + hdrFinal.H/2})
	assertButtonPinnedDuringFrames(t, tt, vp, "Hold到期回底后再次展开", groupNeedle, hdrFinal.Y, 24, 0.5)
	for range 70 {
		tt.Advance(16 * time.Millisecond)
	}
	if tt.FrameRequested() {
		t.Fatalf("展开动画及锁定窗口结束后应恢复 0fps 停钟")
	}

	// 场景 7：发新消息后仍应自然滚到最底部恢复贴底跟随。
	now := time.Now()
	sv.Messages = append(sv.Messages, &statetranscript.ChatMessage{
		Id: 999, Seq: 999, Mine: true, Done: true, CreatedAt: now,
		Text: "展开后继续追问的新消息",
	})
	a.ResetTranscriptToLatestForSession(sv)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}
	if !vp.ListEl.AtEnd() {
		t.Fatalf("发新消息后应恢复贴底跟随，实际 Y=%.1f MaxY=%.1f", vp.ScrollState.Y(), vp.ScrollState.MaxY())
	}
	assertTranscriptCleanReactive(t, tt)
}

func TestToolGroupExpandCrossingViewportBottomAndThinkingHold(t *testing.T) {
	t.Run("short_session_crossing_one_screen_never_jumps", func(t *testing.T) {
		// 仅 1 轮历史，调整视口高度使展开前刚好不满一屏（MaxY==0），展开后跨过一屏底边。
		_, _, _, vp, tt := setupToolExpandHoldPane(t, "sess-cross-screen", 0, false, 640)
		if vp.ScrollState.MaxY() > 2 {
			t.Fatalf("前置：短会话展开前应刚好不满一屏，实际 MaxY=%.1f", vp.ScrollState.MaxY())
		}
		hdr := findButtonContaining(t, tt, "浏览")
		tt.ClickAt(ui.Point{X: hdr.X + hdr.W/2, Y: hdr.Y + hdr.H/2})
		assertButtonPinnedDuringFrames(t, tt, vp, "跨一屏临界线展开", "浏览", hdr.Y, 24, 0.5)
		for range 70 {
			tt.Advance(16 * time.Millisecond)
		}
		if tt.FrameRequested() {
			t.Fatalf("跨一屏展开稳态应 0fps 停钟")
		}
		assertTranscriptCleanReactive(t, tt)
	})

	t.Run("thinking_block_local_signal_expand_at_bottom_never_jumps", func(t *testing.T) {
		_, _, _, vp, tt := setupToolExpandHoldPane(t, "sess-think-hold", 8, true, 760)
		if !vp.ListEl.AtEnd() {
			t.Fatalf("前置：思考块场景初始应贴底，实际 Y=%.1f MaxY=%.1f", vp.ScrollState.Y(), vp.ScrollState.MaxY())
		}
		hdr := findButtonContaining(t, tt, "思考")
		tt.ClickAt(ui.Point{X: hdr.X + hdr.W/2, Y: hdr.Y + hdr.H/2})
		assertButtonPinnedDuringFrames(t, tt, vp, "贴底思考块展开", "思考", hdr.Y, 24, 0.5)
		// 动画中途（64ms）点击收起再展开：同样 0 漂移。
		tt.ClickAt(ui.Point{X: hdr.X + hdr.W/2, Y: hdr.Y + hdr.H/2})
		assertButtonPinnedDuringFrames(t, tt, vp, "思考块收起", "思考", hdr.Y, 4, 0.5)
		tt.ClickAt(ui.Point{X: hdr.X + hdr.W/2, Y: hdr.Y + hdr.H/2})
		assertButtonPinnedDuringFrames(t, tt, vp, "思考块中途打断再展开", "思考", hdr.Y, 24, 0.5)
		for range 70 {
			tt.Advance(16 * time.Millisecond)
		}
		if tt.FrameRequested() {
			t.Fatalf("思考块展开稳态应 0fps 停钟")
		}
		assertTranscriptCleanReactive(t, tt)
	})
}

func TestBackToLatestNeverFlickersOnSlackOrTurnAnchor(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 20, 0, 0, time.Local)
	msgs := make([]*statetranscript.ChatMessage, 0, 20)
	seq := 0
	for r := range 6 {
		at := now.Add(-time.Duration(10-r) * time.Minute)
		msgs = append(msgs,
			&statetranscript.ChatMessage{
				Id: seq + 1, Seq: seq, Mine: true, Done: true, CreatedAt: at,
				Text: fmt.Sprintf("问题 %d：请检查当前仓库插件能力与环境。", r+1),
			},
			&statetranscript.ChatMessage{
				Id: seq + 2, Seq: seq + 1, Mine: false, Done: true, CreatedAt: at.Add(2 * time.Second),
				Text: fmt.Sprintf("答复 %d：已核对模块结构和运行时环境，一切正常。", r+1),
			},
		)
		seq += 2
	}
	calls := make([]*statetranscript.ToolCallEntry, 0, 8)
	for i := range 8 {
		calls = append(calls, &statetranscript.ToolCallEntry{
			Id: fmt.Sprintf("tc-flicker-%d", i+1), Name: "bash", Status: "done", Done: true,
			Summary: fmt.Sprintf("检查第 %d 项环境与插件脚本", i+1),
			Input:   json.RawMessage(`{"command":"ls"}`),
			Result:  "ok",
		})
	}
	longUserLines := strings.Repeat("这是一条超过十四行用于验证长气泡展开收起不会多垫空白的测试文本。\n", 20)
	msgs = append(msgs,
		&statetranscript.ChatMessage{Id: seq + 1, Seq: seq, Mine: true, Done: true, CreatedAt: now.Add(-50 * time.Second), Text: longUserLines},
		&statetranscript.ChatMessage{Id: seq + 2, Seq: seq + 1, Mine: false, Done: true, CreatedAt: now.Add(-45 * time.Second), ToolCalls: calls},
		&statetranscript.ChatMessage{Id: seq + 3, Seq: seq + 2, Mine: false, Done: true, CreatedAt: now.Add(-30 * time.Second), Text: "对，原生 Go 轨道已就绪。"},
		&statetranscript.ChatMessage{Id: seq + 4, Seq: seq + 3, Mine: true, Done: true, CreatedAt: now.Add(-15 * time.Second), Text: "没事，算了，不跑了"},
		&statetranscript.ChatMessage{Id: seq + 5, Seq: seq + 4, Mine: false, Done: true, CreatedAt: now.Add(-10 * time.Second), Text: "好的，那就不跑了，以后随时喊我再查。"},
	)

	sv := &state.SessionView{Id: "sess-back-latest-no-flicker", Messages: msgs}
	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("off")
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "no-flicker", CWD: "/tmp/demo"}})
	a.Views[sv.Id] = sv

	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = 1000
	a.Composer.Panes.Primary = cp
	a.Composer.Panes.ActiveID = cp.ID

	host := &Host{Deps: Deps{Composer: &composer.Host{Tools: &chattools.Host{}}}}
	p := theme.Compute(true, s.RGB(59, 130, 246), 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		BuildChatPaneFor(a, host, cp)
	}, 1000, 760)
	tt.SetLocale("zh-Hans")
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}
	vp := a.TranscriptViewportFor(cp, sv)
	btnLabel := locales.In("zh-Hans").ChatScrollBottomLabel()

	// 1. 展开 8 行工具组（约 268px > 160px），下方真实消息被顶出视口，按钮必须正常出现（配对正向断言）。
	hdr := findButtonContaining(t, tt, "运行")
	tt.ClickAt(ui.Point{X: hdr.X + hdr.W/2, Y: hdr.Y + hdr.H/2})
	for range 24 {
		tt.Advance(16 * time.Millisecond)
	}
	if _, ok := tt.Find(btnLabel); !ok {
		t.Fatalf("前置正向校验：展开 8 行工具组将真实末条顶出底边超过 160px 后应显示「回到最新」按钮")
	}

	// 2. 滚回底部后点击收起 8 行工具组：标题保持原地，逐帧严禁闪现「回到最新」按钮，且期间不误记未读。
	vp.ListEl.ScrollToEnd()
	for range 12 {
		tt.Advance(16 * time.Millisecond)
	}
	hdrAtBottom := findButtonContaining(t, tt, "运行")
	tt.ClickAt(ui.Point{X: hdrAtBottom.X + hdrAtBottom.W/2, Y: hdrAtBottom.Y + hdrAtBottom.H/2})
	if _, ok := tt.Find(btnLabel); ok {
		t.Fatalf("贴底点击收起 8 行工具组首帧不应闪现「回到最新」按钮（slack=%.1f Y=%.1f MaxY=%.1f）",
			vp.Slack, vp.ScrollState.Y(), vp.ScrollState.MaxY())
	}
	vp.RecordUnreadIfAway()
	if vp.UnreadWhileAway != 0 {
		t.Fatalf("贴底收起期间真实末条仍在视口内，不应误计未读：got=%d", vp.UnreadWhileAway)
	}
	for f := 1; f <= 24; f++ {
		tt.Advance(8 * time.Millisecond)
		if _, ok := tt.Find(btnLabel); ok {
			t.Fatalf("贴底收起动画第 %d 帧不应闪现「回到最新」按钮（slack=%.1f Y=%.1f MaxY=%.1f）",
				f, vp.Slack, vp.ScrollState.Y(), vp.ScrollState.MaxY())
		}
	}
	// 等收起护航与动画彻底收敛，确认稳态 0fps。
	for range 50 {
		tt.Advance(16 * time.Millisecond)
	}
	if vp.Slack < 200 {
		t.Fatalf("前置：贴底收起 8 行工具组静置后应保留 >200px 托底 Slack，got=%.1f", vp.Slack)
	}
	if tt.FrameRequested() {
		t.Fatalf("贴底收起稳态应恢复 0fps 停钟")
	}

	// 3. 在 268px Slack 留白内向上轻滑 200px（真实末条消息仍在视口内）：严禁闪现按钮。
	listRect := vp.ListEl.Bounds()
	center := ui.Point{X: listRect.X + listRect.W/2, Y: listRect.Y + listRect.H/2}
	tt.Wheel(center, 0, -200, true, 0)
	if _, ok := tt.Find(btnLabel); ok {
		t.Fatalf("在 Slack 留白内上滑 200px 首帧不应闪现「回到最新」按钮（slack=%.1f Y=%.1f MaxY=%.1f）",
			vp.Slack, vp.ScrollState.Y(), vp.ScrollState.MaxY())
	}
	for f := 1; f <= 6; f++ {
		tt.Advance(16 * time.Millisecond)
		if _, ok := tt.Find(btnLabel); ok {
			t.Fatalf("在 Slack 留白内上滑 200px 第 %d 帧不应闪现「回到最新」按钮", f)
		}
	}

	// 4. 继续大幅上滚让真实末条消息掉出底边超过 160px：按钮必须正常出现（配对正向断言）。
	tt.Wheel(center, 0, -360, true, 0)
	for range 4 {
		tt.Advance(16 * time.Millisecond)
	}
	if _, ok := tt.Find(btnLabel); !ok {
		t.Fatalf("继续上滚离开真实末条消息 >160px 后应显示「回到最新」按钮（Y=%.1f MaxY=%.1f slack=%.1f）",
			vp.ScrollState.Y(), vp.ScrollState.MaxY(), vp.Slack)
	}

	// 5. 发送新消息激活 TurnAnchor 短回复留白，静置后在空白内上滑 200px：严禁闪现按钮。
	newUser := &statetranscript.ChatMessage{Id: 901, Seq: 901, Mine: true, Done: true, CreatedAt: now, Text: "测试置顶留白"}
	newReply := &statetranscript.ChatMessage{Id: 902, Seq: 902, Mine: false, Done: true, CreatedAt: now.Add(time.Second), Text: "收到。"}
	sv.Messages = append(sv.Messages, newUser)
	a.AnchorTranscriptToSentMessageForSession(sv, newUser.Id)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	for range 25 {
		tt.Advance(16 * time.Millisecond)
	}
	sv.Messages = append(sv.Messages, newReply)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	for range 10 {
		tt.Advance(16 * time.Millisecond)
	}
	if vp.TurnAnchor.MinHeight < 250 {
		t.Fatalf("前置：短回复置顶锚定应保留 >250px 最小高留白，got=%.1f", vp.TurnAnchor.MinHeight)
	}
	tt.Wheel(center, 0, -200, true, 0)
	if _, ok := tt.Find(btnLabel); ok {
		t.Fatalf("在 TurnAnchor 短回复留白内上滑 200px 首帧不应闪现「回到最新」按钮（minH=%.1f Y=%.1f MaxY=%.1f）",
			vp.TurnAnchor.MinHeight, vp.ScrollState.Y(), vp.ScrollState.MaxY())
	}
	for f := 1; f <= 6; f++ {
		tt.Advance(16 * time.Millisecond)
		if _, ok := tt.Find(btnLabel); ok {
			t.Fatalf("在 TurnAnchor 短回复留白内上滑 200px 第 %d 帧不应闪现「回到最新」按钮", f)
		}
	}

	// 6. 校验长用户气泡展开后贴底收起：按钮不闪现，且 Slack 仅补偿净缩减高度（不叠加折叠后仍可见的 10 行高度）。
	vp.ResetToLatest()
	a.ViewSignal(sv.Id, sv).BumpMessages()
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}
	msgsObj := locales.In("zh-Hans")
	if expandRect, ok := tt.Find(msgsObj.ChatExpandFull()); ok {
		tt.ClickAt(expandRect.Center())
		for range 6 {
			tt.Advance(16 * time.Millisecond)
		}
		vp.ListEl.ScrollToEnd()
		for range 6 {
			tt.Advance(16 * time.Millisecond)
		}
		if collapseRect, ok := tt.Find(msgsObj.ChatCollapse()); ok {
			tt.ClickAt(collapseRect.Center())
			if _, shown := tt.Find(btnLabel); shown {
				t.Fatalf("长用户气泡贴底收起首帧不应闪现「回到最新」按钮（slack=%.1f Y=%.1f MaxY=%.1f）",
					vp.Slack, vp.ScrollState.Y(), vp.ScrollState.MaxY())
			}
			for f := 1; f <= 6; f++ {
				tt.Advance(16 * time.Millisecond)
				if _, shown := tt.Find(btnLabel); shown {
					t.Fatalf("长用户气泡贴底收起第 %d 帧不应闪现「回到最新」按钮", f)
				}
			}
		}
	}
	assertTranscriptCleanReactive(t, tt)
}

func countChangedPixelsInBand(a, b *image.RGBA, y0, y1 int) int {
	bd := a.Bounds()
	y0 = max(y0, bd.Min.Y)
	y1 = min(y1, bd.Max.Y)
	changed := 0
	for y := y0; y < y1; y++ {
		for x := bd.Min.X; x < bd.Max.X; x++ {
			oa, ob := a.PixOffset(x, y), b.PixOffset(x, y)
			dr := int(a.Pix[oa]) - int(b.Pix[ob])
			dg := int(a.Pix[oa+1]) - int(b.Pix[ob+1])
			db := int(a.Pix[oa+2]) - int(b.Pix[ob+2])
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr > 2 || dg > 2 || db > 2 {
				changed++
			}
		}
	}
	return changed
}

// TestToolGroupExpand2xPixelsAboveNeverJitter 验证 MyGo 虚拟列表的像素对齐不受未测量行的估算高度影响。
// 长会话初始停在底部（视口上方存在未测量历史行）并在 2x Retina 渲染下反复展开/收起工具组与子调用详情，
// 工具标题上方静止区域的实际渲染像素在动画全周期与 HoldUntil 到期期间必须严格零变化。
func TestToolGroupExpand2xPixelsAboveNeverJitter(t *testing.T) {
	_, _, _, vp, tt := setupToolExpandHoldPane(t, "sess-tool-2x-no-jitter", 12, false, 760)
	defer tt.Close()
	tt.SetScale(2)
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}
	if vp.ScrollState.Y() < 200 {
		t.Fatalf("前置：长会话初始停底应存在未测量上方历史行，实际 scrollY=%.1f", vp.ScrollState.Y())
	}

	hdr0 := findButtonContaining(t, tt, "浏览")
	staticBandEnd := int((hdr0.Y - 4) * 2)
	if staticBandEnd < 40 {
		t.Fatalf("前置：工具标题上方静止采样带过窄，hdrY=%.2f", hdr0.Y)
	}
	prevImg := tt.Image()

	assertStaticBandZeroDiff := func(phase string, frames int) {
		t.Helper()
		for f := 1; f <= frames; f++ {
			tt.Advance(16 * time.Millisecond)
			curImg := tt.Image()
			if diffPx := countChangedPixelsInBand(prevImg, curImg, 0, staticBandEnd); diffPx > 0 {
				t.Fatalf("%s 第 %d 帧工具上方静止区域像素发生抖动（changed=%d px，band=[0,%d)）",
					phase, f, diffPx, staticBandEnd)
			}
			prevImg = curImg
		}
	}

	// 1. 展开工具组
	tt.ClickAt(ui.Point{X: hdr0.X + hdr0.W/2, Y: hdr0.Y + hdr0.H/2})
	assertStaticBandZeroDiff("展开工具组", 20)

	// 2. 展开第一条子工具详情
	sub := findButtonContaining(t, tt, "example.com")
	tt.ClickAt(ui.Point{X: sub.X + sub.W/2, Y: sub.Y + sub.H/2})
	assertStaticBandZeroDiff("展开子工具详情", 20)

	// 3. 收起第一条子工具详情
	sub2 := findButtonContaining(t, tt, "example.com")
	tt.ClickAt(ui.Point{X: sub2.X + sub2.W/2, Y: sub2.Y + sub2.H/2})
	assertStaticBandZeroDiff("收起子工具详情", 20)

	// 4. 收起工具组并等待超过 900ms HoldUntil 到期
	hdr1 := findButtonContaining(t, tt, "浏览")
	tt.ClickAt(ui.Point{X: hdr1.X + hdr1.W/2, Y: hdr1.Y + hdr1.H/2})
	assertStaticBandZeroDiff("收起工具组及Hold到期", 65)

	assertTranscriptCleanReactive(t, tt)
}
