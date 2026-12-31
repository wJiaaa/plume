// live_cards_reactivity_test.go 验证内联待办卡同步捕获 RenderPane 与 BuildRetryRowForLive 订阅刷新及停表。
package cards

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestTodoCardCapturesRenderPaneSynchronously(t *testing.T) {
	items := []workflow.TodoItem{
		{ID: "1", Content: "核对多窗格停靠隔离", ActiveForm: "正在核对窗格隔离", Status: workflow.TodoInProgress},
	}
	view := makeTodoSessionView("sess-pane-cap", items, true, "", "")
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)

	popoutPane := pane.NewChatPane("popout-target", pane.ModePopout)
	sw := &state.SessionPopoutWindow{SessionID: "sess-pane-cap", Pane: popoutPane}

	a := &state.App{CurrentID: "sess-pane-cap"}
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.TodoOpen["sess-pane-cap"] = true
	a.SessionWindows = map[string]*state.SessionPopoutWindow{"sess-pane-cap": sw}
	swScope := sw.EnsureScope(a)
	swScope.EnvCard.SetDockedActive(false) // 独立窗未停靠，应展示内联待办卡
	// 主窗口全局 EnvCard 处于停靠态：若异步 Memo 读空 RenderPane 回落到主窗口，卡片会被误隐藏！
	mainWin := a.MainWindow()
	mainWin.EnvCard.SetDockedActive(true)
	mainWin.RenderPane = popoutPane

	colWSig := ui.NewSignal(float32(520))
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			BuildInlineTodoCardLive(a, nil, view, colWSig.Get, nil)
		})
	}, 600, 480)
	tt.Frame()
	if !tt.HasText("核对多窗格停靠隔离") {
		t.Fatalf("首帧目标窗格未停靠时应渲染内联待办卡，画面=%q", tt.Texts())
	}

	// 模拟渲染帧结束后 RenderPane 被清零或切到主窗格，再触发异步 Memo 重算。
	mainWin.RenderPane = nil
	a.SyncStageNav()
	tt.Frame()
	if !tt.HasText("核对多窗格停靠隔离") {
		t.Fatalf("RenderPane 置空后异步 Memo 重算不应回落误读主窗口 DockedActive，画面=%q", tt.Texts())
	}

	mainWin.RenderPane = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	a.SyncStageNav()
	tt.Frame()
	if !tt.HasText("核对多窗格停靠隔离") {
		t.Fatalf("RenderPane 切换至主窗格后不应串读其停靠态，画面=%q", tt.Texts())
	}

	// 当独立窗自身切换为停靠态时，内联卡应精确收起。
	swScope.EnvCard.SetDockedActive(true)
	tt.Frame()
	if tt.HasText("核对多窗格停靠隔离") {
		t.Fatalf("独立窗切换为停靠态后内联待办卡应隐藏，画面=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestBuildRetryRowForLiveUpdatesAndStopsTimer(t *testing.T) {
	a := &state.App{CurrentID: "sess-retry"}
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	palSig := ui.NewSignal(p)

	msg := &statetranscript.ChatMessage{
		Id: 42,
		Retries: []*statetranscript.RetryEntry{{
			Outcome:  "waiting",
			Attempt:  1,
			MaxTries: 3,
			Reason:   "429 rate limit",
			Detail:   "upstream quota temporarily exceeded",
		}},
	}

	var deadline time.Time
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		if deadline.IsZero() {
			deadline = ui.Current().Now().Add(4 * time.Second)
			msg.Retries[0].Deadline = deadline
		}
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12)).Children(func() {
			BuildRetryRowForLive(a, nil, func(k string) string { return k }, true, msg, nil)
		})
	}, 640, 240)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	msgs := locales.In("zh-Hans")
	wantWait4 := msgs.ChatRetryWaiting(1, 3, "429 rate limit", 4)
	if !tt.HasText(wantWait4) {
		t.Fatalf("首帧应展示等待 4 秒文案 %q，实际=%q", wantWait4, tt.Texts())
	}

	// 推进 1.5s，倒计时应前进至 3 秒（证实 500ms 定时器正在运行）。
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	wantWait3 := msgs.ChatRetryWaiting(1, 3, "429 rate limit", 3)
	if !tt.HasText(wantWait3) {
		t.Fatalf("推进 1.5s 后倒计时应更新为 %q，实际=%q", wantWait3, tt.Texts())
	}

	// 重试成功后通知会话消息信号：UI 立刻切换为已恢复文案并停掉 500ms 定时器。
	msg.Retries[0].Outcome = "recovered"
	a.SessionSignal("sess-retry").BumpMessages()
	tt.Frame()
	wantRec := msgs.ChatRetryRecovered(1, "429 rate limit")
	if !tt.HasText(wantRec) {
		t.Fatalf("会话消息信号变更后应切换为已恢复文案 %q，实际=%q", wantRec, tt.Texts())
	}

	// 再推进多个 500ms 周期，若定时器仍在运行将触发无意义帧调度；确认画面保持稳定且零响应式告警。
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !tt.HasText(wantRec) {
		t.Fatalf("完成后推进时间文案应保持稳定 %q，实际=%q", wantRec, tt.Texts())
	}

	// 顺带验证可展开详情交互与主题切换均无 Untracked/StaticEffects/OwnedWrites。
	if err := tt.Click(wantRec); err != nil {
		t.Fatalf("点击展开重试详情失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("upstream quota temporarily exceeded") {
		t.Fatalf("展开后应显示错误详情，实际=%q", tt.Texts())
	}
	palSig.Set(theme.Compute(true, s.Hex("#3b82f6"), 0))
	tt.Frame()
	assertCleanReactive(t, tt)
}

func TestBuildCompactionRowHotSwitchesLocaleForLiveStates(t *testing.T) {
	p := theme.Compute(false, s.Hex("#3b82f6"), 0)
	p.Reduced = true
	retryRun := &session.CompactionRun{ID: "cmp-1", Status: "retrying", Retries: 2}
	fallbackRun := &session.CompactionRun{ID: "cmp-2", Status: "fallback_local"}

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			BuildCompactionRow("row-retry", retryRun, true)
			BuildCompactionRow("row-fallback", fallbackRun, true)
		})
	}, 640, 200)
	defer tt.Close()
	defer tt.SetLocale("")

	zh := locales.In("zh-Hans")
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(zh.CompactRetrying(2)) || !tt.HasText(zh.CompactFallbackLocal()) {
		t.Fatalf("中文态压缩重试/降级文案缺失，texts=%q", tt.Texts())
	}

	en := locales.In("en")
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText(en.CompactRetrying(2)) || !tt.HasText(en.CompactFallbackLocal()) {
		t.Fatalf("英文态压缩重试/降级文案未热切，texts=%q", tt.Texts())
	}
	if tt.HasText(zh.CompactRetrying(2)) || tt.HasText(zh.CompactFallbackLocal()) {
		t.Fatalf("英文态仍残留中文压缩文案，texts=%q", tt.Texts())
	}
	if rootBuilds != 1 {
		t.Fatalf("切换语言不应触发压缩状态行根重建，rootBuilds=%d", rootBuilds)
	}
	assertCleanReactive(t, tt)
}
