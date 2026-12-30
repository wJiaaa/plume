package shell

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	setdialog "plume/internal/app/settings/dialog"
	setcollab "plume/internal/app/settings/dialog/collab"
	"plume/internal/app/sidebar/rail/sessioncards"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestSidebarSessionStatusCardsVisualAndToggle(t *testing.T) {
	h := newSplitE2EHarness(t)
	h.app.Prefs.SetTheme("dark")
	h.app.SetSidebarOpen(true)

	now := time.Now()
	h.app.ReplaceSessionList([]session.Summary{
		{ID: "sc-wait-1", Title: "审批等待卡片示例任务", MessageCount: 4, UpdatedAt: now.UnixMilli()},
		{ID: "sc-run-1", Title: "Codex 插件上下文限制问题", MessageCount: 2, UpdatedAt: now.UnixMilli()},
		{ID: "sc-done-1", Title: "Codeany AGY Integration Analysis", MessageCount: 6, UpdatedAt: now.Add(-2 * time.Minute).UnixMilli()},
		{ID: "sc-idle-1", Title: "常规历史会话", MessageCount: 3, UpdatedAt: now.Add(-20 * time.Minute).UnixMilli()},
	})
	h.app.CommitActiveSession("sc-idle-1")
	h.app.SyncStageNav()
	waitStart := now.Add(-(time.Minute + 43*time.Second + 100*time.Millisecond))
	doneStart := now.Add(-3 * time.Minute)
	doneEnd := doneStart.Add(2*time.Minute + 27*time.Second)
	attachTestSessionView(&h.app.App, "sc-wait-1", &state.SessionView{
		Id:      "sc-wait-1",
		Cancel:  func() {},
		TurnRun: statetranscript.TurnRunMetrics{StartedAt: waitStart},
	})
	attachTestSessionView(&h.app.App, "sc-run-1", &state.SessionView{Id: "sc-run-1", Cancel: func() {}})
	attachTestSessionView(&h.app.App, "sc-done-1", &state.SessionView{
		Id: "sc-done-1",
		Messages: []*statetranscript.ChatMessage{{
			Done:         true,
			RunStartedAt: doneStart,
			FinishedAt:   doneEnd,
		}},
	})
	h.app.SessionList.Activity["sc-done-1"] = statenav.ActivityDone

	// 驱动原生主线程 Tracker：待审批、运行中、后台已完成三态。
	h.app.sessionCards.RecordTurnStarted("sc-wait-1", waitStart)
	h.app.sessionCards.RecordTurnStarted("sc-run-1", now.Add(-45*time.Second))
	h.app.sessionCards.RecordTurnStarted("sc-done-1", doneStart)
	h.app.sessionCards.RecordTurnFinished("sc-done-1", true, doneEnd)

	h.app.AgentRuntime.ClearApprovals()
	h.app.AgentRuntime.EnqueueApproval(&state.PendingApproval{Req: agent.ApprovalRequest{ID: "ap-1", SessionID: "sc-wait-1", ToolName: "bash"}})
	h.notifyAll()
	h.applyUntil("待审批 01:43 与已完成 02:27 胶囊渲染就绪", func() bool {
		return h.tester.HasText("01:43") && h.tester.HasText("02:27")
	})
	h.settle()
	h.tester.Frame()

	// 待审批行展示琥珀色定格胶囊 01:43，已完成行展示绿色耗时胶囊 02:27，运行中行保持原生样式不显示计时胶囊。
	if !h.tester.HasText("01:43") {
		t.Fatalf("待审批会话未渲染琥珀色定格计时胶囊 01:43，实际文本=%q", h.tester.Texts())
	}
	if !h.tester.HasText("02:27") {
		t.Fatalf("已完成会话未渲染绿色耗时胶囊 02:27，实际文本=%q", h.tester.Texts())
	}
	if h.tester.HasText("00:45") {
		t.Fatalf("运行中会话不应渲染插件计时胶囊，实际文本=%q", h.tester.Texts())
	}

	img := h.tester.Image()
	if outPath := os.Getenv("PLUME_SESSION_CARDS_PREVIEW"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err == nil {
			if f, err := os.Create(outPath); err == nil {
				_ = png.Encode(f, img)
				_ = f.Close()
			}
		}
	}
	waitRect, ok := h.tester.Find("审批等待卡片示例任务")
	if !ok {
		t.Fatal("未找到待审批会话行")
	}
	waitAmberCount := 0
	for y := int(waitRect.Y) - 6; y <= int(waitRect.Y+waitRect.H)+6; y++ {
		for x := int(waitRect.X) - 10; x <= int(waitRect.X)+220; x++ {
			if x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
				continue
			}
			r, g, b, _ := img.At(x, y).RGBA()
			if r>>8 > (b>>8)+25 && g>>8 > (b>>8)+12 && r>>8 >= g>>8 {
				waitAmberCount++
			}
		}
	}
	if waitAmberCount == 0 {
		t.Fatal("待审批会话卡片应渲染琥珀色描边/底色像素")
	}

	doneRect, ok := h.tester.Find("Codeany AGY Integration Analysis")
	if !ok {
		t.Fatal("未找到已完成会话行")
	}
	doneGreenCount := 0
	for y := int(doneRect.Y) - 6; y <= int(doneRect.Y+doneRect.H)+6; y++ {
		for x := int(doneRect.X) - 10; x <= int(doneRect.X)+220; x++ {
			if x < 0 || y < 0 || x >= img.Bounds().Dx() || y >= img.Bounds().Dy() {
				continue
			}
			r, g, b, _ := img.At(x, y).RGBA()
			if g>>8 > (r>>8)+18 && g>>8 > b>>8 {
				doneGreenCount++
			}
		}
	}
	if doneGreenCount == 0 {
		t.Fatal("已完成会话卡片应渲染绿色描边/底色像素")
	}

	// 热停用模块后，待审批琥珀胶囊与绿色完成胶囊均立即消失并恢复默认侧栏样式。
	if err := h.app.actions.SetPluginEnabled(setcollab.SessionCardsPluginID, false); err != nil {
		t.Fatalf("热停用 plume.session-status-cards 失败: %v", err)
	}
	h.applyUntil("热停用后清除所有会话状态卡片胶囊", func() bool {
		return !h.tester.HasText("01:43") && !h.tester.HasText("02:27")
	})
	h.settle()
	if h.tester.HasText("01:43") || h.tester.HasText("02:27") {
		t.Fatalf("热停用后不应残留待审批或完成胶囊，实际文本=%q", h.tester.Texts())
	}
	assertPlan13DiagnosticsClean(t, "原生会话状态卡片视觉与热停用", h.tester)
}

func TestNativeSessionCardsLifecycleAndSettings(t *testing.T) {
	h := newSplitE2EHarness(t)
	h.app.SetSidebarOpen(true)

	now := time.Now()
	sBg := seedTestSession(t, h, "后台回合会话", nil)
	sCur := seedTestSession(t, h, "当前查看会话", nil)
	sArch := seedTestSession(t, h, "即将归档会话", nil)
	sDel := seedTestSession(t, h, "即将删除会话", nil)
	h.app.CommitActiveSession(sCur.ID)
	h.app.SyncStageNav()
	h.settle()

	// 1. 回合启动 -> 进入审批定格 -> 再次审批波动保持定格 -> 解除审批恢复运行 -> 完成落绿框。
	h.app.publishTurnStarted(sBg.ID, "", "")
	if dec := h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, true); dec.Status != sessioncards.Running || dec.PillText != "" {
		t.Fatalf("回合启动应处于 Running 无胶囊，实际=%+v", dec)
	}
	h.app.AgentRuntime.ClearApprovals()
	h.app.AgentRuntime.EnqueueApproval(&state.PendingApproval{Req: agent.ApprovalRequest{ID: "nat-ap-1", SessionID: sBg.ID, ToolName: "bash"}})
	h.applyUntil("审批队列入队后进入 WaitingApproval", func() bool {
		return h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, true).Status == sessioncards.WaitingApproval
	})
	frozen := h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, true)
	h.app.BumpApprovals()
	h.tester.Frame()
	if got := h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, true); got != frozen {
		t.Fatalf("审批持续期间不应改变定格快照: got=%+v want=%+v", got, frozen)
	}

	// 审批进入 Answering 态时应立即退出 WaitingApproval，不等条目从队列移除。
	h.app.AgentRuntime.Approvals()[0].Answering = true
	h.app.BumpApprovals()
	h.applyUntil("审批标记 Answering 后立即恢复 Running", func() bool {
		return h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, true).Status == sessioncards.Running
	})

	h.app.AgentRuntime.ClearApprovals()
	h.tester.Frame()

	h.app.sessionCards.RecordTurnStarted(sBg.ID, now.Add(-72*time.Second))
	h.app.sessionCards.RecordTurnFinished(sBg.ID, true, now)
	if dec := h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, true); dec.Status != sessioncards.Done || dec.PillText != "01:12" {
		t.Fatalf("后台会话完成应进入 Done 并带耗时胶囊 01:12，实际=%+v", dec)
	}

	// 2. 查看背景完成会话后，双向实时切换 ClearDoneOnView 无需重开会话即立刻隐现已查看绿卡。
	h.app.Prefs.SetSessionCardsClearDoneOnView(true)
	h.app.CommitActiveSession(sBg.ID)
	h.settle()
	if dec := h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, true); dec != (sessioncards.Decoration{}) {
		t.Fatalf("开启查看清除时切入会话应立即隐藏绿框，实际=%+v", dec)
	}
	if h.tester.HasText("01:12") {
		t.Fatalf("开启查看清除时侧栏不应显示已查看绿卡胶囊 01:12，texts=%q", h.tester.Texts())
	}
	h.app.Prefs.SetSessionCardsClearDoneOnView(false)
	h.tester.Frame()
	if dec := h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, false); dec.Status != sessioncards.DoneViewed || dec.PillText != "01:12" {
		t.Fatalf("关闭查看清除后已查看绿卡应立即恢复 DoneViewed，实际=%+v", dec)
	}
	if !h.tester.HasText("01:12") {
		t.Fatalf("关闭查看清除后侧栏应立即恢复显示 01:12，texts=%q", h.tester.Texts())
	}
	h.app.Prefs.SetSessionCardsClearDoneOnView(true)
	h.tester.Frame()
	if dec := h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, true); dec != (sessioncards.Decoration{}) {
		t.Fatalf("再次开启查看清除应立即隐藏已查看绿卡，实际=%+v", dec)
	}
	if h.tester.HasText("01:12") {
		t.Fatalf("再次开启查看清除后侧栏应隐藏 01:12，texts=%q", h.tester.Texts())
	}

	// 3. 正在查看的当前会话完成回合时同步转为 DoneViewed：ClearDoneOnView=true 隐藏，切 false 立即显现。
	h.app.CommitActiveSession(sCur.ID)
	h.app.Prefs.SetSessionCardsClearDoneOnView(true)
	h.app.publishTurnStarted(sCur.ID, "", "")
	h.app.publishTurnFinished(sCur.ID, "completed")
	if dec := h.app.sidebar.rail.SessionCardDecoration(sCur.ID, true, true); dec != (sessioncards.Decoration{}) {
		t.Fatalf("当前查看会话在 ClearDoneOnView=true 时完成应隐藏绿框，实际=%+v", dec)
	}
	if dec := h.app.sidebar.rail.SessionCardDecoration(sCur.ID, true, false); dec.Status != sessioncards.DoneViewed {
		t.Fatalf("当前查看会话在 ClearDoneOnView=false 时应直接呈现 DoneViewed，实际=%+v", dec)
	}

	// 4. 归档隐藏且取消归档无缝恢复；永久删除不可恢复。
	h.app.sessionCards.RecordTurnStarted(sArch.ID, now.Add(-80*time.Second))
	h.app.sessionCards.RecordTurnFinished(sArch.ID, true, now)
	rawArch, _ := json.Marshal(pluginapi.SessionArchivedPayload{Archived: true})
	h.app.publishLifecycle(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		SessionID: sArch.ID,
		Payload:   rawArch,
	})
	if dec := h.app.sidebar.rail.SessionCardDecoration(sArch.ID, true, true); dec != (sessioncards.Decoration{}) {
		t.Fatalf("归档会话后应隐藏状态卡片，实际=%+v", dec)
	}
	rawUnarch, _ := json.Marshal(pluginapi.SessionArchivedPayload{Archived: false})
	h.app.publishLifecycle(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		SessionID: sArch.ID,
		Payload:   rawUnarch,
	})
	if dec := h.app.sidebar.rail.SessionCardDecoration(sArch.ID, true, true); dec != (sessioncards.Decoration{Status: sessioncards.Done, PillText: "01:20"}) {
		t.Fatalf("取消归档后应无缝恢复原完成卡片与耗时 01:20，实际=%+v", dec)
	}
	h.app.sessionCards.RecordTurnStarted(sDel.ID, now.Add(-10*time.Second))
	h.app.sessionCards.RecordTurnFinished(sDel.ID, true, now)
	h.app.publishSessionDeleted(sDel.ID, "", "")
	h.app.publishLifecycle(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		SessionID: sDel.ID,
		Payload:   rawUnarch,
	})
	if dec := h.app.sidebar.rail.SessionCardDecoration(sDel.ID, true, false); dec != (sessioncards.Decoration{}) {
		t.Fatalf("永久删除后不应被取消归档事件恢复，实际=%+v", dec)
	}

	// 5. 「设置 › 插件 › 内置」详情页渲染原生设置页，切换两个开关即时写入偏好并联动已查看绿卡。
	m := locales.In("zh-Hans")
	setdialog.OpenPluginSettings(&h.app.App, &h.app.settings.dialog, setcollab.SessionCardsPluginID)
	h.settle()
	if !h.tester.HasText(m.SessionCardsSettingsSection()) ||
		!h.tester.HasText(m.SessionCardsShowTimerTitle()) ||
		!h.tester.HasText(m.SessionCardsClearOnViewTitle()) {
		t.Fatalf("设置详情页未渲染会话状态卡片原生开关，texts=%q", h.tester.Texts())
	}
	if err := h.tester.Click(m.SessionCardsShowTimerTitle()); err != nil {
		t.Fatalf("点击耗时开关失败: %v", err)
	}
	h.settle()
	if h.app.Prefs.SessionCardsShowTimer() {
		t.Fatal("点击耗时开关后 SessionCardsShowTimer 应为 false")
	}
	if err := h.tester.Click(m.SessionCardsClearOnViewTitle()); err != nil {
		t.Fatalf("点击查看清除开关失败: %v", err)
	}
	h.settle()
	if h.app.Prefs.SessionCardsClearDoneOnView() {
		t.Fatal("点击查看清除开关后 SessionCardsClearDoneOnView 应为 false")
	}
	if dec := h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, h.app.Prefs.SessionCardsClearDoneOnView()); dec.Status != sessioncards.DoneViewed {
		t.Fatalf("设置页关闭查看清除后已查看绿卡应立即可见，实际=%+v", dec)
	}
	h.app.Settings.SetOpen(false)
	h.settle()
	h.app.Prefs.SetSessionCardsShowTimer(true)
	h.app.Prefs.SetSessionCardsClearDoneOnView(true)

	// 6. 热停用期间不记录新回合状态；中途热启用回灌活跃运行中视图与待审批队列，同时跳过 Disposed 与 Answering。
	sHotRun := seedTestSession(t, h, "热启用运行中会话", nil)
	sHotWait := seedTestSession(t, h, "热启用待审批会话", nil)
	sHotWaitNoView := seedTestSession(t, h, "热启用无视图审批会话", nil)
	sHotAnswering := seedTestSession(t, h, "热启用已应答审批会话", nil)
	sHotDisposed := seedTestSession(t, h, "热启用已销毁视图会话", nil)
	if err := h.app.actions.SetPluginEnabled(setcollab.SessionCardsPluginID, false); err != nil {
		t.Fatalf("热停用失败: %v", err)
	}
	h.app.publishTurnStarted(sBg.ID, "", "")
	h.app.publishTurnFinished(sBg.ID, "completed")
	if dec := h.app.sidebar.rail.SessionCardDecoration(sBg.ID, true, false); dec != (sessioncards.Decoration{}) {
		t.Fatalf("停用态不应记录新回合状态，实际=%+v", dec)
	}
	hotRunStart := time.Now().Add(-30 * time.Second)
	hotWaitStart := time.Now().Add(-95 * time.Second)
	attachTestSessionView(&h.app.App, sHotRun.ID, &state.SessionView{
		Id:      sHotRun.ID,
		Cancel:  func() {},
		TurnRun: statetranscript.TurnRunMetrics{StartedAt: hotRunStart},
	})
	attachTestSessionView(&h.app.App, sHotWait.ID, &state.SessionView{
		Id:      sHotWait.ID,
		Cancel:  func() {},
		TurnRun: statetranscript.TurnRunMetrics{StartedAt: hotWaitStart},
	})
	vHotDisposed := attachTestSessionView(&h.app.App, sHotDisposed.ID, &state.SessionView{
		Id:      sHotDisposed.ID,
		Cancel:  func() {},
		TurnRun: statetranscript.TurnRunMetrics{StartedAt: hotRunStart},
	})
	vHotDisposed.Disposed = true
	h.app.AgentRuntime.ClearApprovals()
	for _, pa := range []*state.PendingApproval{
		{Req: agent.ApprovalRequest{ID: "hot-ap-1", SessionID: sHotWait.ID, ToolName: "bash"}},
		{Req: agent.ApprovalRequest{ID: "hot-ap-2", SessionID: sHotWaitNoView.ID, ToolName: "bash"}},
		{Req: agent.ApprovalRequest{ID: "hot-ap-3", SessionID: sHotAnswering.ID, ToolName: "bash"}, Answering: true},
	} {
		h.app.AgentRuntime.EnqueueApproval(pa)
	}
	if err := h.app.actions.SetPluginEnabled(setcollab.SessionCardsPluginID, true); err != nil {
		t.Fatalf("热启用失败: %v", err)
	}
	if dec := h.app.sidebar.rail.SessionCardDecoration(sHotRun.ID, true, true); dec.Status != sessioncards.Running {
		t.Fatalf("热启用应回灌活跃运行中视图为 Running，实际=%+v", dec)
	}
	if dec := h.app.sidebar.rail.SessionCardDecoration(sHotWait.ID, true, true); dec.Status != sessioncards.WaitingApproval || dec.PillText == "" || dec.PillText == "00:00" {
		t.Fatalf("热启用应基于视图起点回灌待审批会话并保留已运行耗时，实际=%+v", dec)
	}
	if dec := h.app.sidebar.rail.SessionCardDecoration(sHotWaitNoView.ID, true, true); dec.Status != sessioncards.WaitingApproval || dec.PillText != "00:00" {
		t.Fatalf("热启用时无视图的待审批会话应补建 WaitingApproval，实际=%+v", dec)
	}
	if dec := h.app.sidebar.rail.SessionCardDecoration(sHotAnswering.ID, true, true); dec != (sessioncards.Decoration{}) {
		t.Fatalf("热启用回灌审批应跳过 Answering=true 条目，实际=%+v", dec)
	}
	if dec := h.app.sidebar.rail.SessionCardDecoration(sHotDisposed.ID, true, true); dec != (sessioncards.Decoration{}) {
		t.Fatalf("热启用回灌视图应跳过 Disposed=true 视图，实际=%+v", dec)
	}
	h.app.publishTurnFinished(sHotRun.ID, "completed")
	if dec := h.app.sidebar.rail.SessionCardDecoration(sHotRun.ID, true, true); dec.Status != sessioncards.Done || dec.PillText == "" || dec.PillText == "00:00" {
		t.Fatalf("热启用回灌的运行中会话结束后应保留真实起点耗时，实际=%+v", dec)
	}
	h.app.AgentRuntime.ClearApprovals()
	h.app.Views[sHotRun.ID].Cancel = nil
	h.app.Views[sHotWait.ID].Cancel = nil
	h.app.Views[sHotDisposed.ID].Cancel = nil
	h.settle()
	assertPlan13DiagnosticsClean(t, "原生会话状态卡片全链路与设置页", h.tester)
}
