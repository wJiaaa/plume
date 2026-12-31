package state

import (
	"fmt"
	"testing"

	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit/pane"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/core/session"
)

func TestNotifyApprovalDesktopDeduplicatesByCallKey(t *testing.T) {
	var hits []string
	a := &App{
		Sessions: []session.Summary{{ID: "s-1", Title: "测试会话"}},
		Host: HostBridgeState{
			NotifyDesktop: func(sid, title, body string) {
				hits = append(hits, sid+"|"+title+"|"+body)
			},
		},
	}
	a.NotifyApprovalDesktop("s-1", "call-abc", "需要确认", "执行命令")
	a.NotifyApprovalDesktop("s-1", "call-abc", "需要确认", "执行命令")
	a.NotifyApprovalDesktop("s-1", "call-def", "需要确认", "另一次调用")
	if len(hits) != 2 {
		t.Fatalf("同一次调用标识应严格去重，期望 2 次通知，实际=%d (%v)", len(hits), hits)
	}
}

func TestSyncKeepAwakeRespectsPolicyAndBackgroundScripts(t *testing.T) {
	type call struct {
		active  bool
		display bool
	}
	var calls []call
	a := &App{
		Prefs: stateprefs.NewStore(stateprefs.Preferences{
			KeepAwakePolicy: stateprefs.KeepAwakePolicySystem,
		}),
		AgentRuntime: AgentRuntimeState{
			RunningScripts: map[string]*envview.RunningScriptInfo{
				"s-1": {ScriptID: "dev", Name: "dev", JobID: "tab-1"},
			},
		},
		Host: HostBridgeState{
			SetKeepAwake: func(active, keepDisplay bool) {
				calls = append(calls, call{active: active, display: keepDisplay})
			},
		},
	}

	// 1. 仅存在运行中托管脚本时即应触发 system 防休眠。
	a.SyncKeepAwake()
	if len(calls) != 1 || !calls[0].active || calls[0].display {
		t.Fatalf("system 策略覆盖后台脚本应启用 display=false，实际=%+v", calls)
	}

	// 2. 切换为 display 策略时应热切换为保持亮屏。
	a.Prefs.SetKeepAwakePolicy(stateprefs.KeepAwakePolicyDisplay)
	a.SyncKeepAwake()
	if len(calls) != 2 || !calls[1].active || !calls[1].display {
		t.Fatalf("切换 display 策略应更新为 display=true，实际=%+v", calls)
	}

	// 3. 关闭策略时立即释放防休眠。
	a.Prefs.SetKeepAwakePolicy(stateprefs.KeepAwakePolicyOff)
	a.SyncKeepAwake()
	if len(calls) != 3 || calls[2].active || calls[2].display {
		t.Fatalf("off 策略应立即释放防休眠锁，实际=%+v", calls)
	}
}

func TestNotifyApprovalDesktopNamespacesSessionAndFIFOEvicts(t *testing.T) {
	var hits []string
	a := &App{
		Sessions: []session.Summary{
			{ID: "s-1", Title: "会话一"},
			{ID: "s-2", Title: "会话二"},
		},
		Host: HostBridgeState{
			NotifyDesktop: func(sid, title, body string) {
				hits = append(hits, sid+"|"+title+"|"+body)
			},
		},
	}
	// 相同 callKey 在不同会话间应各自独立通知，互不误吞。
	a.NotifyApprovalDesktop("s-1", "shared-call", "需要确认", "命令一")
	a.NotifyApprovalDesktop("s-2", "shared-call", "需要确认", "命令一")
	if len(hits) != 2 {
		t.Fatalf("跨会话同 callKey 不应互相去重，期望 2 次通知，实际=%d (%v)", len(hits), hits)
	}

	// 写入超过 256 条后应仅 FIFO 淘汰最旧批次，保留近期键的去重状态（不整表清空）。
	for i := range 260 {
		a.NotifyApprovalDesktop("s-1", fmt.Sprintf("call-%03d", i), "需要确认", "批量")
	}
	before := len(hits)
	a.NotifyApprovalDesktop("s-1", "call-259", "需要确认", "批量")
	if len(hits) != before {
		t.Fatalf("FIFO 淘汰后近期活跃 callKey 仍应去重，before=%d after=%d", before, len(hits))
	}
}

func TestPendingDoneNotifyFlushesOrClearsOnLifecycleTransitions(t *testing.T) {
	var hits []string
	a := &App{
		Sessions: []session.Summary{{ID: "s-bg", Title: "后台会话"}},
		Views:    map[string]*SessionView{"s-bg": {Id: "s-bg"}},
		Host: HostBridgeState{
			NotifyDesktop: func(sid, title, body string) {
				hits = append(hits, sid+"|"+title+"|"+body)
			},
		},
	}

	// 1. 标记待补发且后台任务全部结束、无新回合运行时，应补发一次完成通知并消费标记。
	a.MarkPendingDoneNotify("s-bg")
	if !a.TryFlushPendingDoneNotify("s-bg", "后台会话", "回复完成") {
		t.Fatal("后台任务全部收束后 TryFlushPendingDoneNotify 应返回 true")
	}
	if len(hits) != 1 || hits[0] != "s-bg|后台会话|回复完成" {
		t.Fatalf("补发完成通知内容异常：%v", hits)
	}
	if a.TryFlushPendingDoneNotify("s-bg", "后台会话", "回复完成") {
		t.Fatal("同一待补发标记消费后不应重复发送")
	}

	// 2. 新回合已启动（v.Cancel != nil）时应放弃补发并清理旧标记。
	a.MarkPendingDoneNotify("s-bg")
	a.Views["s-bg"].Cancel = func() {}
	if a.TryFlushPendingDoneNotify("s-bg", "后台会话", "回复完成") {
		t.Fatal("新回合已启动时不应补发旧回合完成通知")
	}
	a.Views["s-bg"].Cancel = nil
	if a.TryFlushPendingDoneNotify("s-bg", "后台会话", "回复完成") {
		t.Fatal("被新回合清理后的旧标记不应残留补发")
	}

	// 3. 显式 ClearPendingDoneNotify 后不触发补发。
	a.MarkPendingDoneNotify("s-bg")
	a.ClearPendingDoneNotify("s-bg")
	if a.TryFlushPendingDoneNotify("s-bg", "后台会话", "回复完成") || len(hits) != 1 {
		t.Fatalf("ClearPendingDoneNotify 后不应补发，hits=%v", hits)
	}
}

func TestResolveDesktopNotifySessionIDAndAnchorCleanup(t *testing.T) {
	a := &App{
		Sessions: []session.Summary{
			{ID: "top-1", Title: "Main"},
			{ID: "sub-1", ParentSessionID: "top-1", Owner: "plume.side-chat"},
			{ID: "top-arch", Title: "Old", Archived: true},
			{ID: "sub-arch", ParentSessionID: "top-arch", Owner: "plume.subagents"},
			{ID: "owned-top", Owner: "plume.internal"},
		},
	}

	if target, ok := a.ResolveDesktopNotifySessionID("sub-1"); !ok || target != "top-1" {
		t.Fatalf("expected hidden child to fold back to top-1, got target=%q ok=%v", target, ok)
	}
	if _, ok := a.ResolveDesktopNotifySessionID("sub-arch"); ok {
		t.Fatal("expected archived parent child notification suppressed")
	}
	if _, ok := a.ResolveDesktopNotifySessionID("owned-top"); ok {
		t.Fatal("expected plugin-owned standalone session notification suppressed")
	}

	cp := pane.NewChatPane("child-99", pane.ModeChild)
	mainWin := a.MainWindow()
	mainWin.SetAnchorPane(cp)
	if mainWin.AnchorPaneID != "child-99" || mainWin.AnchorPaneRef != cp {
		t.Fatalf("SetAnchorPane did not record pane")
	}
	mainWin.CloseTransientPopovers()
	if mainWin.AnchorPaneID != "" || mainWin.AnchorPaneRef != nil {
		t.Fatalf("CloseTransientPopovers must clear AnchorPane, got id=%q ref=%v", mainWin.AnchorPaneID, mainWin.AnchorPaneRef)
	}
}

func TestAlertSoundTriggersIndependentlyFromDesktopNotifications(t *testing.T) {
	var sounds []AlertSoundKind
	var desktopHits []string
	a := &App{
		Sessions: []session.Summary{{ID: "s-1", Title: "后台会话"}},
		Views:    map[string]*SessionView{"s-1": {Id: "s-1"}},
		Prefs: stateprefs.NewStore(stateprefs.Preferences{
			SystemNotifications: stateprefs.BoolPtr(false),
			NotificationSound:   false,
		}),
		Host: HostBridgeState{
			NotifyDesktop: func(sid, title, body string) {
				desktopHits = append(desktopHits, sid+"|"+title+"|"+body)
			},
			PlayAlertSound: func(kind AlertSoundKind) {
				sounds = append(sounds, kind)
			},
		},
	}

	// 1. 系统通知与提示音均关闭时，后台完成与审批均不发弹窗与提示音，且不污染审批去重表；设置试听仍可播放。
	a.MarkPendingDoneNotify("s-1")
	if a.TryFlushPendingDoneNotify("s-1", "后台会话", "回复完成") {
		t.Fatal("系统通知与提示音均关闭时 TryFlushPendingDoneNotify 应返回 false")
	}
	a.NotifyApprovalDesktop("s-1", "call-off", "需要确认", "执行命令")
	if len(desktopHits) != 0 {
		t.Fatalf("关闭系统通知时 NotifyApprovalDesktop 不应发送桌面弹窗，got=%v", desktopHits)
	}
	if len(sounds) != 0 {
		t.Fatalf("关闭提示音开关时不应播放后台提示音，got=%v", sounds)
	}
	if !a.PlayAlertSound(AlertSoundPreview) || len(sounds) != 1 || sounds[0] != AlertSoundPreview {
		t.Fatalf("试听提示音应不受开关门控影响，got=%v", sounds)
	}

	// 2. 开启提示音后，即使关闭系统通知，后台完成补发与审批去重仍独立触发对应提示音，且先前全关态的 call-off 未被提前吞掉。
	sounds = nil
	desktopHits = nil
	a.Prefs.SetNotificationSound(true)

	a.MarkPendingDoneNotify("s-1")
	if !a.TryFlushPendingDoneNotify("s-1", "后台会话", "回复完成") {
		t.Fatal("开启提示音时即使关闭系统通知，TryFlushPendingDoneNotify 也应返回 true")
	}
	if len(desktopHits) != 0 {
		t.Fatalf("关闭系统通知时不应发送桌面弹窗，got=%v", desktopHits)
	}
	if len(sounds) != 1 || sounds[0] != AlertSoundDone {
		t.Fatalf("后台完成补发应触发一次 AlertSoundDone，got=%v", sounds)
	}

	a.NotifyApprovalDesktop("s-1", "call-off", "需要确认", "执行命令")
	if len(desktopHits) != 0 {
		t.Fatalf("关闭系统通知时审批通知不应发送桌面弹窗，got=%v", desktopHits)
	}
	if len(sounds) != 2 || sounds[1] != AlertSoundApproval {
		t.Fatalf("全关态跳过后的 call-off 开启提示音后应正常触发一次 AlertSoundApproval，got=%v", sounds)
	}

	a.NotifyApprovalDesktop("s-1", "call-on", "需要确认", "执行命令")
	a.NotifyApprovalDesktop("s-1", "call-on", "需要确认", "执行命令")
	if len(desktopHits) != 0 {
		t.Fatalf("关闭系统通知时重复审批不应发送桌面弹窗，got=%v", desktopHits)
	}
	if len(sounds) != 3 || sounds[2] != AlertSoundApproval {
		t.Fatalf("同一审批调用键应只触发一次 AlertSoundApproval，got=%v", sounds)
	}
}
