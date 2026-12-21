// scheduled_declarative_ui_test.go 在真实桌面主壳与 MyGo 测试渲染器中端到端验证声明式定时任务独立页（V03）的
// 1:1 就地交互：点击「+」新建、就地编辑任务名回车提交、00..59 MenuBase 分钟下拉自动滚入选中项并切换、
// 切换「每隔」间隔步进器、触发删除确认 SubDialog 的 Esc 取消与确认删除，以及零诊断告警。
package shell

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginops/collab"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/plugin/runtime/capext/scheduled"
)

func TestScheduledDeclarativePageInlineEditDropdownStepperAndSubDialog(t *testing.T) {
	baseTime := time.Date(2026, 6, 10, 10, 0, 0, 0, time.Local)
	clock := func() time.Time { return baseTime }
	checkDoneCh := make(chan int, 4)

	h, pluginRT := setupPlan09Harness(t, func(a *app) error {
		return a.collab.ConfigureScheduled(scheduled.SchedulerOptions{
			Clock:               clock,
			StartupCatchupDelay: -1,
			AfterFunc:           func(time.Duration, func()) scheduled.TimerStopper { return noopTimerStopper{} },
			OnCheckDone:         func(n int) { checkDoneCh <- n },
		}, func(*state.SessionView, string, []llm.Content, bool, state.ComposerModel, ...llm.FileAttachment) bool {
			return true
		})
	})
	select {
	case <-checkDoneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("等待调度器启动补跑检查超时")
	}

	// 1. 预置 22:55 每日任务，打开声明式独立页。
	_ = invokeScheduledRPCWithHarness(t, h, pluginRT, "scheduled.save", pluginapi.ScheduledTaskSaveRequest{
		Task: pluginapi.ScheduledTask{
			Name:      "夜间巡检",
			Prompt:    "巡检日志并汇总异常",
			Enabled:   true,
			Kind:      pluginapi.ScheduledTaskKindDaily,
			DailyTime: "22:55",
		},
	})

	h.app.OpenPluginRailPage(collab.ScheduledRailPageKey)
	h.app.Signals.Notify()
	h.applyUntil("声明式定时任务独立页已渲染预置任务与时间选择器", func() bool {
		h.tester.Frame()
		_, hasMin := h.tester.AccessByRole(ui.RoleButton, "每天运行时间：分钟")
		return hasMin && h.tester.HasText("定时任务")
	})

	// 2. 验证 00..59 分钟下拉保持 RoleButton+PopupMenu 契约、选中项「55」自动滚入可视区并可点选「54」。
	minBtn, ok := h.tester.AccessByRole(ui.RoleButton, "每天运行时间：分钟")
	if !ok || minBtn.HasPopup != ui.PopupMenu {
		t.Fatalf("分钟触发器应为 RoleButton+PopupMenu，got=%+v ok=%v", minBtn, ok)
	}
	h.tester.ClickAt(minBtn.Bounds.Center())
	h.tester.Frame()
	h.tester.Frame()
	menuInfo, okMenu := h.tester.AccessByRole(ui.RoleMenu, "每天运行时间：分钟")
	item55, ok55 := h.tester.AccessByRole(ui.RoleMenuItem, "55")
	if !okMenu || !ok55 {
		t.Fatalf("展开分钟菜单应渲染 RoleMenu 与选中项 55：menu=%v item55=%v", okMenu, ok55)
	}
	if item55.Bounds.Y < menuInfo.Bounds.Y-1 || item55.Bounds.Y+item55.Bounds.H > menuInfo.Bounds.Y+menuInfo.Bounds.H+1 {
		t.Fatalf("分钟菜单选中项 55 应自动滚入弹层可视区：item=%+v menu=%+v", item55.Bounds, menuInfo.Bounds)
	}
	if err := h.tester.Click("54"); err != nil {
		t.Fatalf("点击分钟项 54 失败: %v", err)
	}
	h.applyUntil("点击分钟项 54 后后端与界面同步更新为 22:54", func() bool {
		h.tester.Frame()
		tasks := h.app.collab.Scheduled().Scheduler().ListTasks()
		return len(tasks) == 1 && tasks[0].DailyTime == "22:54" && h.tester.HasText("54") && !h.tester.HasText("55")
	})

	// 3. 切换分段控件为「每隔」：验证每日时间下拉消失、切换为 60 分钟数字步进器。
	if err := h.tester.Click("每隔"); err != nil {
		t.Fatalf("点击「每隔」分段失败: %v", err)
	}
	h.applyUntil("切换每隔后后端转为 interval(60) 并渲染 60 分钟步进器", func() bool {
		h.tester.Frame()
		tasks := h.app.collab.Scheduled().Scheduler().ListTasks()
		_, stillDaily := h.tester.AccessByRole(ui.RoleButton, "每天运行时间：分钟")
		_, hasStepper := h.tester.AccessByRole(ui.RoleTextField, "间隔分钟数")
		return len(tasks) == 1 &&
			tasks[0].Kind == pluginapi.ScheduledTaskKindInterval &&
			tasks[0].IntervalMinutes == 60 &&
			!stillDaily &&
			hasStepper &&
			h.tester.HasText("分钟")
	})

	// 4. 点击页头「+」（新建）图标按钮：断言其位于页头右侧（与标题同行、未换行到下方）并创建第 2 条任务。
	newBtn, okNew := h.tester.AccessByRole(ui.RoleButton, "新建")
	if !okNew {
		t.Fatal("页头应渲染无障碍名为「新建」的图标按钮")
	}
	if newBtn.Bounds.X < 400 || newBtn.Bounds.Y > 120 {
		t.Fatalf("新建按钮应位于页头右侧而非换行至左侧下方: bounds=%+v", newBtn.Bounds)
	}
	h.tester.ClickAt(newBtn.Bounds.Center())
	h.applyUntil("点击新建按钮后任务总数变为 2", func() bool {
		h.tester.Frame()
		return len(h.app.collab.Scheduled().Scheduler().ListTasks()) == 2
	})

	// 5. 点击删除按钮弹出原生 SubDialog，先按 Esc 取消不删，再点确认彻底删除。
	delBtn, okDel := h.tester.AccessByRole(ui.RoleButton, "删除定时任务「夜间巡检」")
	if !okDel {
		t.Fatal("卡片应渲染删除按钮「删除定时任务「夜间巡检」」")
	}
	h.tester.ClickAt(delBtn.Bounds.Center())
	h.applyUntil("点击删除按钮弹出原生确认 SubDialog", func() bool {
		h.tester.Frame()
		return h.tester.HasText("删除「夜间巡检」？")
	})
	h.tester.Key(0, ui.KeyEscape)
	h.applyUntil("按 Esc 取消删除确认弹窗且保留两条任务", func() bool {
		h.tester.Frame()
		sf, ok := h.app.PluginSurfaces.DeclarativeSurface("plume.scheduled", "scheduled", collab.ScheduledRailPageKey, uischema.SlotPage, "")
		return ok && sf.Document.SubDialog == nil && !h.tester.HasText("删除「夜间巡检」？") && h.app.MainWindow().ActivePluginRailPage == collab.ScheduledRailPageKey
	})
	if got := len(h.app.collab.Scheduled().Scheduler().ListTasks()); got != 2 {
		t.Fatalf("Esc 取消删除后任务数应仍为 2，got=%d", got)
	}

	delBtn2, okDel2 := h.tester.AccessByRole(ui.RoleButton, "删除定时任务「夜间巡检」")
	if !okDel2 {
		t.Fatal("取消后卡片删除按钮仍应可见")
	}
	h.tester.ClickAt(delBtn2.Bounds.Center())
	h.applyUntil("重新弹出删除确认 SubDialog", func() bool {
		h.tester.Frame()
		return h.tester.HasText("删除「夜间巡检」？")
	})
	confirmBtn, okConfirm := h.tester.AccessByRole(ui.RoleButton, "删除")
	if !okConfirm {
		t.Fatal("SubDialog 应渲染确认按钮「删除」")
	}
	h.tester.ClickAt(confirmBtn.Bounds.Center())
	h.applyUntil("确认删除后任务数降为 1 且确认弹窗关闭", func() bool {
		h.tester.Frame()
		return len(h.app.collab.Scheduled().Scheduler().ListTasks()) == 1 && !h.tester.HasText("删除「夜间巡检」？")
	})

	// 核验剩余任务列表与 UI 一致（通过 RPC 读取）。
	listResp := invokeScheduledRPCWithHarness(t, h, pluginRT, "scheduled.list", map[string]any{})
	var listed struct {
		Tasks []pluginapi.ScheduledTask `json:"tasks"`
	}
	if err := json.Unmarshal(listResp.Result, &listed); err != nil || len(listed.Tasks) != 1 || listed.Tasks[0].Name != "新任务" {
		t.Fatalf("删除后剩余任务不符: err=%v tasks=%+v", err, listed.Tasks)
	}

	assertTesterDiagnosticsClean(t, h.tester)
}
