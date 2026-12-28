// worktree_collab_ops_test.go 覆盖会话级 wakeups.schedule 路由，
// 以及通用 alarms.manage / ui.notifications 能力网关路由。
package capext

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

func testCollabRoutingCaller(pluginID string) capgate.CallerIdentity {
	return capgate.CallerIdentity{
		PluginID: pluginID,
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapWakeupsSchedule},
			{Name: pluginapi.CapAlarmsManage},
			{Name: pluginapi.CapUINotifications},
		},
	}
}

type stubAlarmOps struct {
	mu     sync.Mutex
	alarms map[string]pluginapi.AlarmRecord
}

func (s *stubAlarmOps) SetAlarm(pluginID string, spec pluginapi.AlarmSpec) (pluginapi.AlarmSetResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alarms == nil {
		s.alarms = map[string]pluginapi.AlarmRecord{}
	}
	rec := pluginapi.AlarmRecord{AlarmSpec: spec, NextRunAtUnixMs: 1700000000000}
	s.alarms[pluginID+":"+spec.ID] = rec
	return pluginapi.AlarmSetResponse{Alarm: rec, ServerNowUnixMs: 1700000000000}, nil
}

func (s *stubAlarmOps) GetAlarm(pluginID, id string) (pluginapi.AlarmGetResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.alarms[pluginID+":"+id]
	var ptr *pluginapi.AlarmRecord
	if ok {
		cp := rec
		ptr = &cp
	}
	return pluginapi.AlarmGetResponse{Found: ok, Alarm: ptr, ServerNowUnixMs: 1700000000000}, nil
}

func (s *stubAlarmOps) ListAlarms(pluginID string) (pluginapi.AlarmListResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []pluginapi.AlarmRecord
	prefix := pluginID + ":"
	for k, v := range s.alarms {
		if strings.HasPrefix(k, prefix) {
			list = append(list, v)
		}
	}
	return pluginapi.AlarmListResponse{Alarms: list, ServerNowUnixMs: 1700000000000}, nil
}

func (s *stubAlarmOps) ClearAlarms(pluginID, id string, all bool) (pluginapi.AlarmClearResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	if all {
		prefix := pluginID + ":"
		for k := range s.alarms {
			if strings.HasPrefix(k, prefix) {
				delete(s.alarms, k)
				removed++
			}
		}
	} else if _, ok := s.alarms[pluginID+":"+id]; ok {
		delete(s.alarms, pluginID+":"+id)
		removed = 1
	}
	return pluginapi.AlarmClearResponse{OK: true, Removed: removed}, nil
}

type stubNotifOps struct {
	mu    sync.Mutex
	items map[string]pluginapi.NotificationSpec
}

func (s *stubNotifOps) UpsertNotification(pluginID string, spec pluginapi.NotificationSpec) (pluginapi.NotificationUpsertResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = map[string]pluginapi.NotificationSpec{}
	}
	s.items[pluginID+":"+spec.ID] = spec
	return pluginapi.NotificationUpsertResponse{Notification: spec}, nil
}

func (s *stubNotifOps) RemoveNotification(pluginID, id string) (pluginapi.NotificationRemoveResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	if _, ok := s.items[pluginID+":"+id]; ok {
		delete(s.items, pluginID+":"+id)
		removed = 1
	}
	return pluginapi.NotificationRemoveResponse{OK: true, Removed: removed}, nil
}

func (s *stubNotifOps) ListNotifications(pluginID string) (pluginapi.NotificationListResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []pluginapi.NotificationSpec
	prefix := pluginID + ":"
	for k, v := range s.items {
		if strings.HasPrefix(k, prefix) {
			list = append(list, v)
		}
	}
	return pluginapi.NotificationListResponse{Notifications: list}, nil
}

func (s *stubNotifOps) ClearNotifications(pluginID string) (pluginapi.NotificationClearResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	prefix := pluginID + ":"
	for k := range s.items {
		if strings.HasPrefix(k, prefix) {
			delete(s.items, k)
			removed++
		}
	}
	return pluginapi.NotificationClearResponse{OK: true, Removed: removed}, nil
}

func TestCapAlarmsNotificationsAndSessionWakeupsRouting(t *testing.T) {
	alarmOps := &stubAlarmOps{}
	notifOps := &stubNotifOps{}
	fakeOps := &fakeSessionOps{}
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{SessionOps: fakeOps, AlarmOps: alarmOps, NotificationOps: notifOps})
	caller := testCollabRoutingCaller("com.plumeai.demo")

	// 1. alarms.manage 四动作：set / get / list / clear。
	raw, err := invokeSess(t, router, caller, pluginapi.CapAlarmsManage, pluginapi.AlarmActionSet, "", pluginapi.AlarmSetRequest{
		Alarm: pluginapi.AlarmSpec{ID: "daily-1", Kind: pluginapi.AlarmKindDaily, DailyTime: "09:30", MisfirePolicy: pluginapi.AlarmMisfireFireOnce},
	})
	if err != nil {
		t.Fatalf("alarms.manage set: %v", err)
	}
	var setResp pluginapi.AlarmSetResponse
	if err := json.Unmarshal(raw, &setResp); err != nil || setResp.Alarm.ID != "daily-1" {
		t.Fatalf("unexpected alarm set resp: %+v err=%v", setResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapAlarmsManage, pluginapi.AlarmActionGet, "", pluginapi.AlarmGetRequest{ID: "daily-1"})
	var getResp pluginapi.AlarmGetResponse
	if err != nil || json.Unmarshal(raw, &getResp) != nil || !getResp.Found || getResp.Alarm == nil {
		t.Fatalf("unexpected alarm get resp: %+v err=%v", getResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapAlarmsManage, pluginapi.AlarmActionList, "", map[string]any{})
	var listResp pluginapi.AlarmListResponse
	if err != nil || json.Unmarshal(raw, &listResp) != nil || len(listResp.Alarms) != 1 {
		t.Fatalf("unexpected alarm list resp: %+v err=%v", listResp, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapAlarmsManage, pluginapi.AlarmActionClear, "", pluginapi.AlarmClearRequest{ID: "daily-1"})
	var clrResp pluginapi.AlarmClearResponse
	if err != nil || json.Unmarshal(raw, &clrResp) != nil || !clrResp.OK || clrResp.Removed != 1 {
		t.Fatalf("unexpected alarm clear resp: %+v err=%v", clrResp, err)
	}

	// 2. ui.notifications 四动作：upsert / list / remove / clear。
	raw, err = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionUpsert, "", pluginapi.NotificationUpsertRequest{
		Notification: pluginapi.NotificationSpec{ID: "n-1", Title: "Alert", Tone: pluginapi.NotificationToneDanger, Unread: true},
	})
	if err != nil {
		t.Fatalf("ui.notifications upsert: %v", err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionList, "", map[string]any{})
	var nList pluginapi.NotificationListResponse
	if err != nil || json.Unmarshal(raw, &nList) != nil || len(nList.Notifications) != 1 {
		t.Fatalf("unexpected notif list resp: %+v err=%v", nList, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionRemove, "", pluginapi.NotificationRemoveRequest{ID: "n-1"})
	var nRm pluginapi.NotificationRemoveResponse
	if err != nil || json.Unmarshal(raw, &nRm) != nil || !nRm.OK || nRm.Removed != 1 {
		t.Fatalf("unexpected notif remove resp: %+v err=%v", nRm, err)
	}
	_, _ = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionUpsert, "", pluginapi.NotificationUpsertRequest{
		Notification: pluginapi.NotificationSpec{ID: "n-2", Title: "Alert 2", Unread: true},
	})
	raw, err = invokeSess(t, router, caller, pluginapi.CapUINotifications, pluginapi.NotificationActionClear, "", map[string]any{})
	var nClr pluginapi.NotificationClearResponse
	if err != nil || json.Unmarshal(raw, &nClr) != nil || !nClr.OK || nClr.Removed != 1 {
		t.Fatalf("unexpected notif clear resp: %+v err=%v", nClr, err)
	}

	// 3. 会话级 wakeups.schedule（list / schedule / cancel）保持原语义不回归。
	raw, err = invokeSess(t, router, caller, pluginapi.CapWakeupsSchedule, "schedule", "sess-legacy", map[string]any{
		"prompt": "check build", "delaySeconds": 60, "reason": "ci",
	})
	if err != nil {
		t.Fatalf("legacy wakeups.schedule schedule: %v", err)
	}
	var legSched struct {
		OK       bool       `json:"ok"`
		WakeupID string     `json:"wakeupId"`
		Wakeup   WakeupInfo `json:"wakeup"`
	}
	if err := json.Unmarshal(raw, &legSched); err != nil || !legSched.OK || legSched.WakeupID == "" {
		t.Fatalf("unexpected legacy schedule resp: %s err=%v", raw, err)
	}
	raw, err = invokeSess(t, router, caller, pluginapi.CapWakeupsSchedule, "list", "sess-legacy", map[string]any{})
	if err != nil {
		t.Fatalf("legacy wakeups.schedule list: %v", err)
	}
	var legList struct {
		SessionID string `json:"sessionId"`
		Wakeups   []any  `json:"wakeups"`
	}
	if err := json.Unmarshal(raw, &legList); err != nil || legList.SessionID != "sess-legacy" || len(legList.Wakeups) == 0 {
		t.Fatalf("unexpected legacy list resp: %s err=%v", raw, err)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapWakeupsSchedule, "cancel", "sess-legacy", map[string]any{"wakeupId": legSched.WakeupID}); err != nil {
		t.Fatalf("legacy wakeups.schedule cancel: %v", err)
	}
}
