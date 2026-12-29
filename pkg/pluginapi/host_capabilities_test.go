// host_capabilities_test.go 验证 CapAlarmsManage、CapUINotifications 动作常量、Manifest Schema 及相关契约。
package pluginapi

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func TestAlarmsAndNotificationsCapabilitiesAndSchema(t *testing.T) {
	// 确认只读 workspace.git 边界保持原样未受影响。
	if CapWorkspaceGit != "workspace.git" || !ValidCapability(CapWorkspaceGit) {
		t.Fatalf("unexpected CapWorkspaceGit: %q valid=%v", CapWorkspaceGit, ValidCapability(CapWorkspaceGit))
	}
	if CapAlarmsManage != "alarms.manage" || !ValidCapability(CapAlarmsManage) {
		t.Fatalf("unexpected CapAlarmsManage: %q valid=%v", CapAlarmsManage, ValidCapability(CapAlarmsManage))
	}
	if CapUINotifications != "ui.notifications" || !ValidCapability(CapUINotifications) {
		t.Fatalf("unexpected CapUINotifications: %q valid=%v", CapUINotifications, ValidCapability(CapUINotifications))
	}
	if !ValidHostCallback(CallbackAlarmFired) || !ValidHostCallback(CallbackNotificationClicked) {
		t.Fatalf("expected alarm.fired and notification.clicked callbacks valid")
	}

	wantAlarmActions := []string{AlarmActionSet, AlarmActionGet, AlarmActionList, AlarmActionClear}
	if !reflect.DeepEqual(wantAlarmActions, []string{"set", "get", "list", "clear"}) {
		t.Fatalf("alarm actions mismatch: %v", wantAlarmActions)
	}
	wantNotifActions := []string{NotificationActionUpsert, NotificationActionRemove, NotificationActionList, NotificationActionClear}
	if !reflect.DeepEqual(wantNotifActions, []string{"upsert", "remove", "list", "clear"}) {
		t.Fatalf("notification actions mismatch: %v", wantNotifActions)
	}

	m := baseManifestForSlotTest(nil)
	m.Events = []EventHook{EventTurnFinished}
	m.Callbacks = []HostCallback{CallbackAlarmFired, CallbackNotificationClicked}
	m.Capabilities = []CapabilityGrant{
		{Name: CapAlarmsManage, Reason: "schedule generic background alarms"},
		{Name: CapUINotifications, Reason: "publish top-bar notifications"},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest with v2.8 capabilities failed: %v", err)
	}
	if len(parsed.Capabilities) != 2 || parsed.Capabilities[0].Name != CapAlarmsManage || parsed.Capabilities[1].Name != CapUINotifications {
		t.Fatalf("unexpected parsed capabilities: %+v", parsed.Capabilities)
	}

	schemaBytes, err := os.ReadFile("manifest-v2.schema.json")
	if err != nil {
		t.Fatalf("read manifest-v2.schema.json: %v", err)
	}
	if _, err := strictjson.Parse(schemaBytes, 24); err != nil {
		t.Fatalf("manifest-v2.schema.json invalid strict JSON: %v", err)
	}
	schemaText := string(schemaBytes)
	for _, token := range []string{`"workspace.git"`, `"alarms.manage"`, `"ui.notifications"`, `"alarm.fired"`, `"notification.clicked"`} {
		if !strings.Contains(schemaText, token) {
			t.Fatalf("manifest-v2.schema.json missing %s", token)
		}
	}
	if strings.Contains(schemaText, `"workspace.worktree"`) {
		t.Fatalf("manifest-v2.schema.json should not contain retired capability workspace.worktree")
	}
}

func TestAlarmNotificationAndGlobalHookEventContracts(t *testing.T) {
	alarm := AlarmSpec{
		ID:            "daily_digest",
		Kind:          AlarmKindDaily,
		DailyTime:     "09:30",
		MisfirePolicy: AlarmMisfireFireOnce,
		Payload:       json.RawMessage(`{"tag":"morning"}`),
	}
	if err := ValidateAlarmSpec(&alarm); err != nil {
		t.Fatalf("ValidateAlarmSpec daily failed: %v", err)
	}
	badAlarm := AlarmSpec{ID: "bad", Kind: AlarmKindInterval, IntervalSeconds: 10}
	if err := ValidateAlarmSpec(&badAlarm); err == nil {
		t.Fatal("interval < 60s must be rejected")
	}

	notif := NotificationSpec{
		ID:             "fail-1",
		Title:          "巡检任务",
		Status:         "失败",
		Tone:           NotificationToneDanger,
		Unread:         true,
		Priority:       1,
		PageSlotID:     "scheduled",
		AutoReadOnPage: true,
		ActionID:       "open_task",
		Payload:        json.RawMessage(`{"taskId":"t1"}`),
	}
	if err := ValidateNotificationSpec(&notif); err != nil {
		t.Fatalf("ValidateNotificationSpec failed: %v", err)
	}

	cbAlarm := HostCallbackRequest{
		Name:    CallbackAlarmFired,
		EventID: "cb-alarm-1",
		Payload: json.RawMessage(`{"alarmId":"daily_digest","scheduledForUnixMs":1700000000000,"firedAtUnixMs":1700000005000,"catchUp":true}`),
	}
	rawAlarm, err := json.Marshal(cbAlarm)
	if err != nil {
		t.Fatalf("marshal alarm callback request: %v", err)
	}
	decodedAlarm, err := DecodeHostCallbackRequest(rawAlarm)
	if err != nil || decodedAlarm.Name != CallbackAlarmFired || decodedAlarm.SessionID != "" {
		t.Fatalf("DecodeHostCallbackRequest(alarm.fired) failed: got=%+v err=%v", decodedAlarm, err)
	}

	evTurn := HookEvent{
		Name:      EventTurnFinished,
		EventID:   "ev-turn-1",
		SessionID: "sess-1",
		TurnID:    "turn-1",
		Outcome:   OutcomeFailed,
		Error:     "provider timeout",
	}
	rawTurn, err := json.Marshal(evTurn)
	if err != nil {
		t.Fatalf("marshal turn hook event: %v", err)
	}
	decodedTurn, err := DecodeHookEvent(rawTurn)
	if err != nil || decodedTurn.Error != "provider timeout" {
		t.Fatalf("DecodeHookEvent(turn.finished) failed: got=%+v err=%v", decodedTurn, err)
	}
}
