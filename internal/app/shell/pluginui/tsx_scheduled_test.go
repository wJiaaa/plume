// tsx_scheduled_test.go 在显式设置 PLUME_SCHEDULED_PILOT_DIR 时于临时沙箱内构建并运行真实
// com.plumeai.scheduled 外部子进程，验证新 pkg/pluginapi 清单解析、独立页（UISlotPage）原生 TSX 挂载、
// 每日/间隔表单交互、立即运行会话闭环、删除确认浮层与明/暗主题真渲染视觉输出。
package pluginui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

type testScheduledAlarmOps struct {
	mu     sync.Mutex
	alarms map[string]pluginapi.AlarmRecord
}

func (a *testScheduledAlarmOps) SetAlarm(_ string, spec pluginapi.AlarmSpec) (pluginapi.AlarmSetResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.alarms == nil {
		a.alarms = make(map[string]pluginapi.AlarmRecord)
	}
	now := time.Now()
	next := now.Add(time.Hour)
	if spec.Kind == pluginapi.AlarmKindInterval && spec.IntervalSeconds > 0 {
		next = now.Add(time.Duration(spec.IntervalSeconds) * time.Second)
	}
	rec := pluginapi.AlarmRecord{AlarmSpec: spec, NextRunAtUnixMs: next.UnixMilli()}
	a.alarms[spec.ID] = rec
	return pluginapi.AlarmSetResponse{Alarm: rec, ServerNowUnixMs: now.UnixMilli()}, nil
}

func (a *testScheduledAlarmOps) GetAlarm(_ string, alarmID string) (pluginapi.AlarmGetResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	rec, ok := a.alarms[alarmID]
	var ptr *pluginapi.AlarmRecord
	if ok {
		cp := rec
		ptr = &cp
	}
	return pluginapi.AlarmGetResponse{Found: ok, Alarm: ptr, ServerNowUnixMs: time.Now().UnixMilli()}, nil
}

func (a *testScheduledAlarmOps) ListAlarms(_ string) (pluginapi.AlarmListResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	list := make([]pluginapi.AlarmRecord, 0, len(a.alarms))
	for _, rec := range a.alarms {
		list = append(list, rec)
	}
	return pluginapi.AlarmListResponse{Alarms: list, ServerNowUnixMs: time.Now().UnixMilli()}, nil
}

func (a *testScheduledAlarmOps) ClearAlarms(_ string, alarmID string, all bool) (pluginapi.AlarmClearResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if all {
		n := len(a.alarms)
		a.alarms = make(map[string]pluginapi.AlarmRecord)
		return pluginapi.AlarmClearResponse{OK: true, Removed: n}, nil
	}
	if _, ok := a.alarms[alarmID]; ok {
		delete(a.alarms, alarmID)
		return pluginapi.AlarmClearResponse{OK: true, Removed: 1}, nil
	}
	return pluginapi.AlarmClearResponse{OK: true, Removed: 0}, nil
}

type testScheduledNotifOps struct {
	mu     sync.Mutex
	notifs map[string]pluginapi.NotificationSpec
}

func (n *testScheduledNotifOps) UpsertNotification(_ string, spec pluginapi.NotificationSpec) (pluginapi.NotificationUpsertResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.notifs == nil {
		n.notifs = make(map[string]pluginapi.NotificationSpec)
	}
	n.notifs[spec.ID] = spec
	return pluginapi.NotificationUpsertResponse{Notification: spec}, nil
}

func (n *testScheduledNotifOps) RemoveNotification(_ string, id string) (pluginapi.NotificationRemoveResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.notifs[id]; ok {
		delete(n.notifs, id)
		return pluginapi.NotificationRemoveResponse{OK: true, Removed: 1}, nil
	}
	return pluginapi.NotificationRemoveResponse{OK: true, Removed: 0}, nil
}

func (n *testScheduledNotifOps) ListNotifications(_ string) (pluginapi.NotificationListResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	list := make([]pluginapi.NotificationSpec, 0, len(n.notifs))
	for _, it := range n.notifs {
		list = append(list, it)
	}
	return pluginapi.NotificationListResponse{Notifications: list}, nil
}

func (n *testScheduledNotifOps) ClearNotifications(_ string) (pluginapi.NotificationClearResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	cnt := len(n.notifs)
	n.notifs = make(map[string]pluginapi.NotificationSpec)
	return pluginapi.NotificationClearResponse{OK: true, Removed: cnt}, nil
}

type testScheduledSessionOps struct {
	capext.SessionOps
	mu       sync.Mutex
	sentText []string
}

func (o *testScheduledSessionOps) ActiveSession(_ context.Context) (pluginapi.ActiveSessionContext, error) {
	return pluginapi.ActiveSessionContext{
		SessionID: "active-demo",
		ProjectID: "proj-demo",
		CWD:       "/work/plume-demo",
		Model:     "gpt-5",
		HarnessID: "native",
	}, nil
}

func (o *testScheduledSessionOps) SendSession(_ context.Context, _ string, text string) (string, error) {
	o.mu.Lock()
	o.sentText = append(o.sentText, text)
	o.mu.Unlock()
	return "turn-demo-1", nil
}

func (o *testScheduledSessionOps) PendingApproval(_ context.Context, _ string) (any, error) {
	return nil, nil
}

func TestScheduledInstalledTSXEndToEnd(t *testing.T) {
	pilotSrc := os.Getenv("PLUME_SCHEDULED_PILOT_DIR")
	if pilotSrc == "" {
		t.Skip("set PLUME_SCHEDULED_PILOT_DIR to run real subprocess scheduled TSX end-to-end visual check")
	}
	if curTerm := os.Getenv("TERM"); curTerm == "" || curTerm == "dumb" {
		t.Setenv("TERM", "xterm-256color")
	}
	shotDir := os.Getenv("PLUME_SCHEDULED_PILOT_SHOTS")

	dataDir := t.TempDir()
	localDst := filepath.Join(dataDir, "local-plugins", "com.plumeai.scheduled")
	if err := copyDirForTest(pilotSrc, localDst); err != nil {
		t.Fatalf("copy scheduled plugin: %v", err)
	}

	// 1. 先用新版本 pkg/pluginapi.ParseManifest 严格校验源清单，再于临时目录编译真实二进制并更新临时清单摘要。
	manifestPath := filepath.Join(localDst, "manifest.json")
	origManifestRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read scheduled manifest: %v", err)
	}
	parsedOrig, err := pluginapi.ParseManifest(origManifestRaw)
	if err != nil {
		t.Fatalf("new pkg/pluginapi.ParseManifest rejected scheduled manifest.json: %v", err)
	}
	if parsedOrig.ID != "com.plumeai.scheduled" || parsedOrig.Version != "0.2.0" {
		t.Fatalf("unexpected manifest identity: %s@%s", parsedOrig.ID, parsedOrig.Version)
	}

	targetPlatform := runtime.GOOS + "-" + runtime.GOARCH
	binRel := filepath.ToSlash(filepath.Join("bin", targetPlatform, "plugin"))
	binFull := filepath.Join(localDst, filepath.FromSlash(binRel))
	if err := os.MkdirAll(filepath.Dir(binFull), 0o755); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	buildCmd := exec.Command("go", "build", "-o", binFull, ".")
	buildCmd.Dir = pilotSrc
	buildCmd.Env = append(os.Environ(), "GOWORK=off")
	if out, berr := buildCmd.CombinedOutput(); berr != nil {
		t.Fatalf("build scheduled plugin binary failed: %v\n%s", berr, string(out))
	}
	binBytes, err := os.ReadFile(binFull)
	if err != nil {
		t.Fatalf("read built binary: %v", err)
	}
	binSum := sha256.Sum256(binBytes)

	var manifestObj map[string]any
	if err := json.Unmarshal(origManifestRaw, &manifestObj); err != nil {
		t.Fatalf("unmarshal manifest map: %v", err)
	}
	manifestObj["artifacts"] = map[string]any{
		targetPlatform: map[string]any{
			"path":   binRel,
			"sha256": hex.EncodeToString(binSum[:]),
			"size":   int64(len(binBytes)),
		},
	}
	patchedManifest, err := json.MarshalIndent(manifestObj, "", "  ")
	if err != nil {
		t.Fatalf("marshal patched manifest: %v", err)
	}
	if err := os.WriteFile(manifestPath, patchedManifest, 0o600); err != nil {
		t.Fatalf("write patched manifest: %v", err)
	}

	// 2. 启动真实插件运行时、SQLite session.Store、闹钟、通知中心与 ui.publish 推送闭环。
	sessStore, err := session.Open(context.Background(), filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	defer func() { _ = sessStore.Close() }()

	alarmOps := &testScheduledAlarmOps{}
	notifOps := &testScheduledNotifOps{}
	sessOps := &testScheduledSessionOps{}

	rt := pluginruntime.New(dataDir, nil)
	defer func() { _ = rt.Close(context.Background()) }()

	rt.BindExtendedCapabilities(capext.Deps{
		DataDir:         dataDir,
		Store:           sessStore,
		SessionOps:      sessOps,
		AlarmOps:        alarmOps,
		NotificationOps: notifOps,
	})

	mgr := NewManager(ManagerConfig{
		Runtime: rt,
		OnError: func(pid string, err error) {
			t.Errorf("pluginui error [%s]: %v", pid, err)
		},
	})
	defer mgr.Close()

	rt.SetHostActionGestureVerifier(func(pluginID, generation, surfaceID, actionID, targetID, token string) bool {
		return mgr.VerifyHostActionGesture(pluginID, generation, surfaceID, actionID, targetID, token)
	})
	rt.SetUIHTMLPublishCallback(func(pluginID, instanceGen string, body pluginapi.UIPublishBody) {
		mgr.DispatchTSXPublishEvent(pluginID, instanceGen, body)
	})

	if err := rt.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("runtime.RefreshAndSync: %v", err)
	}

	var catalog []ExternalSlotEntry
	for _, cat := range rt.CatalogSnapshot() {
		if cat.ID != "com.plumeai.scheduled" {
			continue
		}
		for _, sl := range cat.UISlots {
			catalog = append(catalog, ExternalSlotEntry{
				PluginID:    cat.ID,
				Origin:      cat.Origin,
				DisplayName: cat.Name,
				Generation:  cat.Generation,
				Slot:        sl,
			})
		}
	}
	if len(catalog) < 3 {
		t.Fatalf("expected 3 slots from scheduled plugin, got %d (%+v)", len(catalog), catalog)
	}

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})
	defer adapter.CloseTSXHost()

	pageKey := externalSlotKey("com.plumeai.scheduled", "scheduled")
	if !adapter.IsNativeRailPage(pageKey) {
		t.Fatalf("expected IsNativeRailPage(%q) == true", pageKey)
	}

	darkSig := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette {
			return theme.Compute(darkSig.Get(), theme.AccentBlue, 0.5)
		})
		theme.Bind(pal)
		markdownstyle.Bind(markdownstyle.StaticReader(markdownstyle.DefaultProfile()))
		theme.ApplyContext(pal.Peek())
		ui.Effect(func() { theme.ApplyContext(pal.Get()) })

		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(theme.Color(func(pl theme.Palette) s.Color { return pl.Shell })),
		).Children(func() {
			adapter.BuildRailPage(locales.Messages{}, pageKey, 920, 760)
		})
	}, 920, 760)
	defer tt.Close()

	waitUntil := func(cond func() bool, label string) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if cond() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; texts=%q", label, tt.Texts())
	}

	saveShot := func(name string) {
		tt.Advance(200 * time.Millisecond)
		if shotDir == "" {
			return
		}
		_ = os.MkdirAll(shotDir, 0o755)
		f, err := os.Create(filepath.Join(shotDir, name))
		if err != nil {
			t.Fatalf("create shot %s: %v", name, err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode shot %s: %v", name, err)
		}
	}

	// 3. 初始空态渲染
	waitUntil(func() bool {
		return tt.HasText("定时任务") && tt.HasText("还没有安排任务。")
	}, "initial empty scheduled TSX page")
	saveShot("sched-01-empty-light.png")

	// 4. 新建 2 条任务：第 1 条切「每隔」验证 PlumeSegmented + PlumeNumberField；第 2 条保持「每天」并点击立即运行。
	if err := tt.Click("新建"); err != nil {
		t.Fatalf("click 新建 #1: %v", err)
	}
	waitUntil(func() bool {
		return tt.HasText("/work/plume-demo") && tt.HasText("每天") && tt.HasText("09")
	}, "first scheduled task created")

	if err := tt.Click("每隔"); err != nil {
		t.Fatalf("click 每隔: %v", err)
	}
	waitUntil(func() bool {
		return tt.HasText("分钟")
	}, "switched to interval mode with PlumeNumberField")

	if err := tt.Click("新建"); err != nil {
		t.Fatalf("click 新建 #2: %v", err)
	}
	waitUntil(func() bool {
		return tt.HasText("09") && tt.HasText("分钟")
	}, "second daily task alongside interval task")

	if err := tt.Click("立即运行一次"); err != nil {
		t.Fatalf("click 立即运行一次: %v", err)
	}
	waitUntil(func() bool {
		sessOps.mu.Lock()
		sent := len(sessOps.sentText)
		sessOps.mu.Unlock()
		return sent >= 1 && tt.HasText("正在执行")
	}, "task started and showing running badge")
	saveShot("sched-02-list-light.png")

	// 5. 切深色主题并截屏
	darkSig.Set(true)
	tt.Frame()
	saveShot("sched-03-list-dark.png")

	// 6. 打开删除确认浮层并确认删除
	if err := tt.Click("删除定时任务「新任务」"); err != nil {
		t.Fatalf("click delete icon: %v", err)
	}
	waitUntil(func() bool {
		return tt.HasText("删除「新任务」？") && tt.HasText("这条定时任务不会再运行")
	}, "delete confirmation dialog opened")
	saveShot("sched-04-delete-dialog-dark.png")

	if err := tt.Click("删除"); err != nil {
		t.Fatalf("click confirm delete: %v", err)
	}
	waitUntil(func() bool {
		return !tt.HasText("删除「新任务」？")
	}, "delete confirmation dialog closed")

	// 校验至少剩余 1 条任务的文本与闹钟正常。
	if !strings.Contains(strings.Join(tt.Texts(), " "), "/work/plume-demo") {
		t.Fatalf("expected remaining task still visible; texts=%q", tt.Texts())
	}
}
