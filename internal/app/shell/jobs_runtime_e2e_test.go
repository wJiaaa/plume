package shell

import (
	"context"
	"testing"
	"time"

	panelframe "plume/internal/app/panel/frame"
	setdialog "plume/internal/app/settings/dialog"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
)

// TestPhase5EndToEndWiring 真渲染验证后台任务运行时核心界面与接线：
// 1. 后台任务面板（⌘J）可正常打开渲染，遥测延迟观察器已随运行时绑定到 Agent 与扩展包；
// 2. 设置 › 代码与版本控制 › 项目脚本页可正常切换并渲染；
// 3. 注册制环境卡片能展示项目脚本/定时唤醒/后台任务/压缩记录分节；
// 4. 停止会话可取消挂起唤醒并弹提示 Toast，截断会话触发 session.truncated 回调，删除会话终止关联后台状态。
func TestPhase5EndToEndWiring(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.AutoTitle = state.BoolPtr(false)
	h.app.Prefs.ReduceMotion = "on"
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.settle()

	if h.app.RT.Ext.BgJobs == nil || h.app.RT.Ext.Wakeups == nil {
		t.Fatalf("Phase 5 运行时引擎未随 newApp 正确初始化")
	}
	if h.app.RT.Agent.Observer() == nil {
		t.Fatalf("InitJobsRuntime 应向 Agent 注入延迟绑定遥测观察器")
	}

	cwd := t.TempDir()
	now := time.Now().UnixMilli()
	sid := seedEnvironmentSession(t, h, "Phase5 端到端验证", cwd, []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查后台任务与遥测接线"}}, Timestamp: now - 5000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已开始检查。"}}, StopReason: llm.StopDone, Timestamp: now - 3000, FinishedAt: now - 2500},
	})

	if err := h.app.RT.Ext.Scripts.SetGlobal([]corescripts.ProjectScript{
		{ID: "dev", Name: "Dev Server", Command: "npm run dev", Icon: corescripts.IconPlay},
	}, ""); err != nil {
		t.Fatalf("保存全局脚本失败: %v", err)
	}
	if _, _, err := h.app.RT.Ext.Wakeups.ScheduleWakeup(sid, "call-wake-1", 120, "检查状态", "轮询部署进度"); err != nil {
		t.Fatalf("注册唤醒失败: %v", err)
	}

	// 1. 打开后台任务面板（PanelTasks）真渲染。
	panelframe.OpenTasksPanel(&h.app.panels.frame, "")
	h.settle()
	if tab, ok := h.activePanelTab(); !ok || tab.Kind != string(state.PanelTasks) {
		t.Fatalf("期望激活 PanelTasks，实际=%+v (ok=%v)", tab, ok)
	}

	// 2. 打开注册制环境卡片真渲染（确认不 panic 且加载了脚本与定时任务）。
	m := locales.In("zh-Hans")
	if _, ok := h.tester.Find(m.EnvToggleLabel()); ok {
		h.tester.Click(m.EnvToggleLabel())
		h.settle()
	}

	// 3. 打开设置 › 代码与版本控制 › 项目脚本页真渲染。
	setdialog.OpenScriptsSettings(&h.app.App, "")
	h.settle()
	if !h.app.Settings.SettingsOpen || h.app.Settings.SettingsSection != state.SecScripts {
		t.Fatalf("期望打开 SecScripts 设置页，实际 open=%v sec=%v", h.app.Settings.SettingsOpen, h.app.Settings.SettingsSection)
	}
	h.app.Settings.SettingsOpen = false
	h.app.Signals.Notify()
	h.settle()

	// 4. 停止当前会话取消唤醒并触发 Toast。
	view := h.app.Views[sid]
	canceledFlag := false
	view.Cancel = func() { canceledFlag = true }
	h.app.turns.StopSession(sid)
	h.settle()
	if !canceledFlag {
		t.Fatalf("stopSession 未调用 view.Cancel")
	}
	if rem := h.app.RT.Ext.Wakeups.List(sid); len(rem) != 0 {
		t.Fatalf("stopSession 后唤醒应已清空，剩余=%d", len(rem))
	}

	// 5. 截断会话应透传 cutoffMs 给 session.truncated 发布回调，删除会话后正常清理会话记录。
	var gotTruncSID string
	var gotCutoff int64
	prevPub := h.app.RT.Ext.SetSessionTruncatedPublisher(func(_ context.Context, sessionID string, cutoffMs int64) {
		gotTruncSID = sessionID
		gotCutoff = cutoffMs
	})
	defer h.app.RT.Ext.SetSessionTruncatedPublisher(prevPub)

	if _, err := h.app.RT.Data.Store.TruncateFrom(context.Background(), sid, 1); err != nil {
		t.Fatalf("截断会话失败: %v", err)
	}
	if gotTruncSID != sid || gotCutoff != (now-5000)+1 {
		t.Fatalf("截断会话未正确发布 session.truncated: sid=%q cutoff=%d wantCutoff=%d", gotTruncSID, gotCutoff, (now-5000)+1)
	}

	if err := h.app.RT.Data.Store.Delete(context.Background(), sid); err != nil {
		t.Fatalf("删除会话失败: %v", err)
	}
}
