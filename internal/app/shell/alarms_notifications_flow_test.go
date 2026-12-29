// alarms_notifications_flow_test.go 验证脱离内置定时任务后的通用 v2.8 原语闭环：
// 休眠态 onDemand 插件经宿主 alarms.manage 到期按需唤醒 -> sessions.write/create 创建用户可见顶层会话并同步入表 ->
// turn.finished 经创建者缓存透传失败摘要唤醒插件 -> ui.notifications/upsert 汇聚顶栏通知中心（与 SSH 临时待审批共存排序） ->
// 通知点击路由（AutoReadOnPage 优先跳页 / SessionID 跳主舞台会话并派发 notification.clicked）-> 卸载清零闹钟与通知。
package shell

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/uibatch"
	pluginruntime "plume/internal/plugin/runtime"
)

type shellManualClock struct {
	mu  sync.RWMutex
	now time.Time
}

func (c *shellManualClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *shellManualClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func (c *shellManualClock) AfterFunc(d time.Duration, fn func()) uibatch.Stoppable {
	return time.AfterFunc(d, fn)
}

func TestShellGenericAlarmsNotificationsAndOwnedSessionE2E(t *testing.T) {
	h := newSplitE2EHarness(t)
	base := time.Date(2026, 12, 21, 11, 0, 0, 0, time.Local)
	clk := &shellManualClock{now: base}

	pluginRT := pluginruntime.NewWithConfig(pluginhost.Config{
		DataDir: h.app.DataDir,
		Clock:   clk,
		HostAPI: pluginapi.HostAPIRange,
		InitialEnabledFn: func(id string) bool {
			return h.app.RT.Config().IsPluginEnabled(id, true)
		},
	}, h.app.RT.Dispatch)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	h.app.PluginSurfaces.SetActionCallback(pluginRT.OnAction)
	pluginRT.Attach(h.app.PluginSurfaces.SetSurfaces)

	if err := h.app.bootstrapBuiltinPlugins(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("bootstrapBuiltinPlugins 失败: %v", err)
	}

	const demoPluginID = "com.demo.cron-e2e"
	const priorityPagePluginID = "com.demo.priority-page"
	createdSessCh := make(chan string, 2)
	turnErrCh := make(chan string, 2)
	clickedCh := make(chan pluginapi.NotificationClickedPayload, 2)

	var hostMu sync.Mutex
	var demoHost *pluginsdk.Host

	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              demoPluginID,
			Version:         "1.0.0",
			DisplayName:     "Demo Cron",
			Description:     "通用 v2.8 闹钟与通知闭环验证插件",
			API:             pluginapi.V2_14Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapAlarmsManage},
				{Name: pluginapi.CapUINotifications},
				{Name: pluginapi.CapSessionsRead},
				{Name: pluginapi.CapSessionsWrite},
			},
			Callbacks: []pluginapi.HostCallback{
				pluginapi.CallbackAlarmFired,
				pluginapi.CallbackNotificationClicked,
			},
			Events: []pluginapi.EventHook{
				pluginapi.EventTurnFinished,
			},
			UISlots: []pluginapi.UISlotDecl{{
				Kind:  pluginapi.UISlotPage,
				ID:    "board",
				Title: "任务板",
				Icon:  "clock",
				Order: 25,
			}},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: demoPluginID, Version: "1.0.0", API: pluginapi.V2_14Range})
			_ = srv.OnStarted(func(_ context.Context, host *pluginsdk.Host) {
				hostMu.Lock()
				demoHost = host
				hostMu.Unlock()
			})
			_ = srv.OnAlarm(func(hctx context.Context, _ pluginapi.AlarmFiredPayload, host *pluginsdk.Host) error {
				created, err := host.Sessions().Create(hctx, pluginsdk.SessionCreateRequest{
					Title: "自动巡检会话",
				})
				if err != nil {
					return err
				}
				got, err := host.Sessions().Get(hctx, created.ID)
				if err != nil {
					return err
				}
				if got.Owner != "" {
					return pluginapi.NewError(pluginapi.CodeHandlerError, "top-level scheduled session must remain user-visible (Owner empty), got: "+got.Owner)
				}
				createdSessCh <- created.ID
				return nil
			})
			_ = srv.OnHook(string(pluginapi.EventTurnFinished), func(hctx context.Context, ev pluginapi.HookEvent) error {
				if ev.Outcome != pluginapi.OutcomeFailed {
					return nil
				}
				hostMu.Lock()
				host := demoHost
				hostMu.Unlock()
				if host == nil {
					return pluginapi.NewError(pluginapi.CodeHandlerError, "missing host")
				}
				if _, err := host.Notifications().Upsert(hctx, pluginapi.NotificationSpec{
					ID:         "fail-" + ev.SessionID,
					Title:      "自动巡检失败",
					Status:     ev.Error,
					Tone:       pluginapi.NotificationToneDanger,
					Unread:     true,
					Priority:   5,
					SessionID:  ev.SessionID,
					PageSlotID: "board",
					ActionID:   "ack_failure",
					Payload:    json.RawMessage(`{"source":"cron-e2e"}`),
				}); err != nil {
					return err
				}
				turnErrCh <- ev.Error
				return nil
			})
			_ = srv.OnNotificationClicked(func(hctx context.Context, p pluginapi.NotificationClickedPayload, host *pluginsdk.Host) error {
				if _, err := host.Notifications().Remove(hctx, p.NotificationID); err != nil {
					return err
				}
				clickedCh <- p
				return nil
			})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册 demo cron 插件失败: %v", err)
	}

	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              priorityPagePluginID,
			Version:         "1.0.0",
			DisplayName:     "高优看板",
			Description:     "验证 AutoReadOnPage 通知优先跳转独立页",
			API:             pluginapi.V2_14Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapUINotifications},
			},
			UISlots: []pluginapi.UISlotDecl{{
				Kind:  pluginapi.UISlotPage,
				ID:    "priority",
				Title: "高优看板",
				Icon:  "orbit",
				Order: 30,
			}},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: priorityPagePluginID, Version: "1.0.0", API: pluginapi.V2_14Range})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册高优独立页测试插件失败: %v", err)
	}

	unregV2, err := h.app.wirePluginRuntimeV2(pluginRT, h.app.RT.Data.Store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 失败: %v", err)
	}
	t.Cleanup(unregV2)

	h.applyUntil("内置与测试插件目录同步完成", func() bool {
		var sawFestival, sawDemo, sawPrio bool
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.Phase == "starting" {
				return false
			}
			if e.ID == "plume.festival" && e.Phase == "ready" {
				sawFestival = true
			}
			if e.ID == demoPluginID {
				sawDemo = true
			}
			if e.ID == priorityPagePluginID {
				sawPrio = true
			}
		}
		return sawFestival && sawDemo && sawPrio
	})
	drainHarnessUpdates(h)

	if gen := pluginRT.InstanceGen(demoPluginID); gen != 0 {
		t.Fatalf("onDemand 插件冷启动初始不应唤醒，gen=%d", gen)
	}

	pumpWait := func(desc string, done func() bool) {
		t.Helper()
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			drainHarnessUpdates(h)
			if done() {
				return
			}
			select {
			case fn := <-h.updates:
				if fn != nil {
					fn()
				}
			case <-tick.C:
			case <-deadline.C:
				t.Fatalf("等待 %s 超时", desc)
			}
		}
	}

	// 1. 预置持久闹钟并推进时钟到期 -> 唤醒休眠态插件创建 owned 会话并同步写入主壳会话列表。
	if _, err := pluginRT.Alarms().SetAlarm(demoPluginID, pluginapi.AlarmSpec{
		ID:              "nightly",
		Kind:            pluginapi.AlarmKindInterval,
		IntervalSeconds: 60,
		MisfirePolicy:   pluginapi.AlarmMisfireFireOnce,
	}); err != nil {
		t.Fatalf("SetAlarm 失败: %v", err)
	}
	clk.Advance(61 * time.Second)
	if n := pluginRT.Alarms().CheckDueNow(context.Background(), false); n != 1 {
		t.Fatalf("到期闹钟应触发 1 次，got=%d", n)
	}

	var createdSID string
	pumpWait("alarm.fired 创建 owned 会话", func() bool {
		select {
		case createdSID = <-createdSessCh:
			return createdSID != ""
		default:
			return false
		}
	})

	foundInSessions := false
	for _, s := range h.app.Sessions {
		if s.ID == createdSID {
			foundInSessions = true
			break
		}
	}
	if !foundInSessions {
		t.Fatalf("sessions.write/create 后新建会话 %s 应已同步进入 h.app.Sessions", createdSID)
	}

	// 2. 模拟该 owned 会话轮次失败 -> publishTurnFinished 提取错误摘要并唤醒归属插件发布顶栏失败通知。
	attachTestSessionView(&h.app.App, createdSID, &state.SessionView{
		Id: createdSID,
		Messages: []*state.ChatMessage{
			{Failed: "provider 503 unavailable"},
		},
	})
	h.app.publishTurnFinished(createdSID, "failed")

	var gotErrSummary string
	pumpWait("turn.finished 失败摘要投递并写入通知", func() bool {
		select {
		case gotErrSummary = <-turnErrCh:
			return true
		default:
			return false
		}
	})
	if gotErrSummary != "provider 503 unavailable" {
		t.Fatalf("HookEvent.Error 透传不符: got=%q", gotErrSummary)
	}

	// 3. 同步推送一条临时高优先级通知（Priority=1, AutoReadOnPage=true），验证顶栏通知中心聚合与优先级排序。
	pluginRT.Notifications().ReplacePluginNotifications(priorityPagePluginID, []pluginapi.NotificationSpec{{
		ID:             "priority-ready-1",
		Title:          "看板任务完成",
		Status:         "batch-1",
		Tone:           pluginapi.NotificationToneWarning,
		Unread:         true,
		Priority:       1,
		SessionID:      createdSID,
		PageSlotID:     "priority",
		AutoReadOnPage: true,
	}}, false)

	items := h.app.actions.NotificationItems(locales.In("zh-Hans"))
	if len(items) != 2 {
		t.Fatalf("顶栏通知中心应聚合 2 条通知（priority + demo cron），实际=%d (%+v)", len(items), items)
	}
	if items[0].ID != priorityPagePluginID+":priority-ready-1" || !items[0].Unread {
		t.Fatalf("高优先级通知应排首位且未读: %+v", items[0])
	}
	if items[1].ID != demoPluginID+":fail-"+createdSID || !items[1].Unread || items[1].Status != "provider 503 unavailable" {
		t.Fatalf("通用插件失败通知字段异常: %+v", items[1])
	}

	// 4. 点击 AutoReadOnPage=true 通知：即使携带 SessionID，仍优先跳转对应独立页并在该页自动静音红点。
	h.app.MainWindow().SetNotifyOpen(true)
	items[0].OnClick()
	drainHarnessUpdates(h)
	if h.app.MainWindow().ActivePluginRailPage != "ext:"+priorityPagePluginID+":priority" {
		t.Fatalf("AutoReadOnPage 通知应优先跳转到对应独立页，got=%q", h.app.MainWindow().ActivePluginRailPage)
	}
	if h.app.MainWindow().IsNotifyOpen() {
		t.Fatal("点击通知后应关闭通知浮层")
	}
	itemsOnPage := h.app.actions.NotificationItems(locales.In("zh-Hans"))
	if len(itemsOnPage) != 2 || itemsOnPage[0].Unread {
		t.Fatalf("位于目标独立页时 AutoReadOnPage 通知 Unread 应为 false: %+v", itemsOnPage)
	}

	// 5. 点击通用插件失败通知（AutoReadOnPage=false）：打开目标会话并派发 notification.clicked 供插件清除通知。
	h.app.MainWindow().SetNotifyOpen(true)
	items[1].OnClick()
	drainHarnessUpdates(h)
	if h.app.ActiveSessionID() != createdSID {
		t.Fatalf("点击通用插件失败通知应打开目标会话 %s，实际=%q", createdSID, h.app.ActiveSessionID())
	}
	var gotClick pluginapi.NotificationClickedPayload
	pumpWait("notification.clicked 回派与通知自清", func() bool {
		select {
		case gotClick = <-clickedCh:
			return true
		default:
			return false
		}
	})
	if gotClick.NotificationID != "fail-"+createdSID || gotClick.ActionID != "ack_failure" || gotClick.SessionID != createdSID {
		t.Fatalf("notification.clicked 载荷异常: %+v", gotClick)
	}
	if afterClick, err := pluginRT.Notifications().ListNotifications(demoPluginID); err != nil || len(afterClick.Notifications) != 0 {
		t.Fatalf("插件响应 notification.clicked 清除后通知列表应为空: got=%+v err=%v", afterClick, err)
	}

	// 6. 卸载清理：OnPluginUninstalled 必须清空该插件残留的持久化闹钟与通知。
	if _, err := pluginRT.Notifications().UpsertNotification(demoPluginID, pluginapi.NotificationSpec{
		ID: "linger-1", Title: "残留通知", Tone: pluginapi.NotificationToneInfo, Unread: true,
	}); err != nil {
		t.Fatalf("预置残留通知失败: %v", err)
	}
	h.app.actions.OnPluginUninstalled(demoPluginID)
	drainHarnessUpdates(h)
	if alarmsLeft, err := pluginRT.Alarms().ListAlarms(demoPluginID); err != nil || len(alarmsLeft.Alarms) != 0 {
		t.Fatalf("卸载后闹钟必须全部清空: got=%+v err=%v", alarmsLeft, err)
	}
	if notifsLeft, err := pluginRT.Notifications().ListNotifications(demoPluginID); err != nil || len(notifsLeft.Notifications) != 0 {
		t.Fatalf("卸载后通知必须全部清空: got=%+v err=%v", notifsLeft, err)
	}
}
