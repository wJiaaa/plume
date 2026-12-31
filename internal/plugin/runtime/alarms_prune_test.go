// alarms_prune_test.go 验证闹钟残留清理的冷启动防误删时序、失败刷新保护与最后插件卸载清空行为。
package pluginruntime

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"plume/internal/core/agent"
	pluginhost "plume/internal/plugin/host"
)

func seedDiskAlarm(t *testing.T, dataDir, pluginID, alarmID string) {
	t.Helper()
	mgr := NewAlarmManager(AlarmManagerOptions{DataDir: dataDir, StartupCatchupDelay: -1})
	defer mgr.Close()
	if _, err := mgr.SetAlarm(pluginID, pluginapi.AlarmSpec{
		ID:              alarmID,
		Kind:            pluginapi.AlarmKindInterval,
		IntervalSeconds: 600,
	}); err != nil {
		t.Fatalf("seed SetAlarm(%s/%s): %v", pluginID, alarmID, err)
	}
}

func makeIdleInProcPlugin(id string) TestInProcessPluginSpec {
	return TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              id,
			DisplayName:     "Alarm Demo",
			Version:         "1.0.0",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
		},
		RunStream: func(runCtx context.Context, r io.Reader, w io.Writer) error {
			return pluginsdk.New(pluginapi.Identity{ID: id, Version: "1.0.0"}).RunStream(runCtx, r, w)
		},
	}
}

func TestAlarmManagerPrunePluginsHandlesNilAndEmptyKnownMap(t *testing.T) {
	dataDir := t.TempDir()
	seedDiskAlarm(t, dataDir, "com.demo.last", "a1")

	mgr := NewAlarmManager(AlarmManagerOptions{DataDir: dataDir, StartupCatchupDelay: -1})
	defer mgr.Close()

	// nil 表示未知目录，绝不可误删已有闹钟。
	mgr.PrunePlugins(nil)
	got, err := mgr.ListAlarms("com.demo.last")
	if err != nil || len(got.Alarms) != 1 {
		t.Fatalf("PrunePlugins(nil) must preserve alarms: got=%+v err=%v", got, err)
	}

	// 非 nil 空表表示最后一个插件已卸载，必须清空并落盘。
	mgr.PrunePlugins(map[string]struct{}{})
	got, err = mgr.ListAlarms("com.demo.last")
	if err != nil || len(got.Alarms) != 0 {
		t.Fatalf("PrunePlugins(empty) must clear residual alarms: got=%+v err=%v", got, err)
	}
	reloaded := NewAlarmManager(AlarmManagerOptions{DataDir: dataDir, StartupCatchupDelay: -1})
	defer reloaded.Close()
	if after, err := reloaded.ListAlarms("com.demo.last"); err != nil || len(after.Alarms) != 0 {
		t.Fatalf("cleared alarms must persist to disk: got=%+v err=%v", after, err)
	}
}

func TestRuntimeColdStartAndFailedRefreshDoNotPrunePersistedAlarms(t *testing.T) {
	dataDir := t.TempDir()
	seedDiskAlarm(t, dataDir, "com.demo.disk", "job-1")
	badRootFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(badRootFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("write badRootFile: %v", err)
	}

	rt := NewWithConfig(pluginhost.Config{
		DataDir:     dataDir,
		PluginRoots: []pluginhost.PluginRoot{{Origin: pluginhost.OriginLocal, Dir: badRootFile}},
	}, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rt.Close(ctx)
	})

	// 1. 冷启动尚未 Refresh 时触发 BindAgent / SyncAgentTools，绝不可误清磁盘持久化闹钟。
	rt.BindAgent(agent.NewRegistry())
	rt.SyncAgentTools()
	if rt.InitialRefreshDone() {
		t.Fatal("InitialRefreshDone must remain false before first Refresh")
	}
	if list, err := rt.alarms.ListAlarms("com.demo.disk"); err != nil || len(list.Alarms) != 1 {
		t.Fatalf("cold-start sync before Refresh pruned alarm: got=%+v err=%v", list, err)
	}

	// 2. 首次 Refresh 失败（如插件根目录非法）时不得置位 initialRefreshDone，也不得清理闹钟。
	if err := rt.RefreshAndSync(context.Background()); err == nil {
		t.Fatal("expected RefreshAndSync with invalid plugin root to fail")
	}
	if rt.InitialRefreshDone() {
		t.Fatal("InitialRefreshDone must remain false after failed Refresh")
	}
	if list, err := rt.alarms.ListAlarms("com.demo.disk"); err != nil || len(list.Alarms) != 1 {
		t.Fatalf("failed Refresh must not prune persisted alarm: got=%+v err=%v", list, err)
	}
}

func TestRuntimeRefreshPrunesResidualAlarmsAndPreservesDisabledPlugin(t *testing.T) {
	dataDir := t.TempDir()
	seedDiskAlarm(t, dataDir, "com.demo.kept", "keep-1")
	seedDiskAlarm(t, dataDir, "com.demo.removed", "stale-1")

	rt := NewWithConfig(pluginhost.Config{DataDir: dataDir}, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rt.Close(ctx)
	})
	if err := rt.RegisterTestInProcessPlugin(makeIdleInProcPlugin("com.demo.kept")); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin: %v", err)
	}

	// 首次 Refresh 成功后仅清理目录中不存在的插件，保留目录中存在的插件闹钟。
	if err := rt.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync failed: %v", err)
	}
	if !rt.InitialRefreshDone() {
		t.Fatal("InitialRefreshDone must be true after successful Refresh")
	}
	if list, err := rt.alarms.ListAlarms("com.demo.removed"); err != nil || len(list.Alarms) != 0 {
		t.Fatalf("uninstalled plugin alarm must be pruned after first Refresh: got=%+v err=%v", list, err)
	}
	if list, err := rt.alarms.ListAlarms("com.demo.kept"); err != nil || len(list.Alarms) != 1 {
		t.Fatalf("installed plugin alarm must remain after first Refresh: got=%+v err=%v", list, err)
	}

	// 普通停用插件时仍留在目录中，闹钟配置必须保留。
	if err := rt.SetPluginEnabled(context.Background(), "com.demo.kept", false); err != nil {
		t.Fatalf("SetPluginEnabled(false) failed: %v", err)
	}
	if list, err := rt.alarms.ListAlarms("com.demo.kept"); err != nil || len(list.Alarms) != 1 {
		t.Fatalf("disabled plugin alarm must be preserved: got=%+v err=%v", list, err)
	}

	// 独立实例模拟最后一个插件已从目录彻底移除后启动首次 Refresh：必须清零全部残留闹钟。
	emptyDataDir := t.TempDir()
	seedDiskAlarm(t, emptyDataDir, "com.demo.only", "only-1")
	emptyRT := NewWithConfig(pluginhost.Config{DataDir: emptyDataDir}, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = emptyRT.Close(ctx)
	})
	if err := emptyRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("empty RefreshAndSync failed: %v", err)
	}
	if list, err := emptyRT.alarms.ListAlarms("com.demo.only"); err != nil || len(list.Alarms) != 0 {
		t.Fatalf("residual alarm after last plugin removal must be cleared: got=%+v err=%v", list, err)
	}

	// 首轮 Refresh 完成后，后续 commitSubsystemsState 也必须按最新目录自动清理卸载插件残留。
	if _, err := emptyRT.alarms.SetAlarm("com.demo.ghost", pluginapi.AlarmSpec{
		ID:              "ghost-1",
		Kind:            pluginapi.AlarmKindInterval,
		IntervalSeconds: 600,
	}); err != nil {
		t.Fatalf("SetAlarm ghost-1 failed: %v", err)
	}
	emptyRT.SyncAgentTools()
	if list, err := emptyRT.alarms.ListAlarms("com.demo.ghost"); err != nil || len(list.Alarms) != 0 {
		t.Fatalf("subsequent commitSubsystemsState must prune unknown plugin alarm: got=%+v err=%v", list, err)
	}
}

func TestRuntimeStartAsyncPrunesAfterFirstRefreshOnly(t *testing.T) {
	// 1. StartAsync 遇插件根目录非法导致 Refresh 失败时，绝不可清理持久化闹钟。
	failedDir := t.TempDir()
	seedDiskAlarm(t, failedDir, "com.demo.cancel", "c-1")
	badRootFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(badRootFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("write badRootFile: %v", err)
	}
	failedRT := NewWithConfig(pluginhost.Config{
		DataDir:     failedDir,
		PluginRoots: []pluginhost.PluginRoot{{Origin: pluginhost.OriginLocal, Dir: badRootFile}},
	}, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = failedRT.Close(ctx)
	})
	failedRT.StartAsync(context.Background())
	failedRT.lifecycle.serviceLifecycleWG.Wait()
	if failedRT.InitialRefreshDone() {
		t.Fatal("InitialRefreshDone must stay false when StartAsync Refresh fails")
	}
	if list, err := failedRT.alarms.ListAlarms("com.demo.cancel"); err != nil || len(list.Alarms) != 1 {
		t.Fatalf("failed StartAsync must preserve persisted alarm: got=%+v err=%v", list, err)
	}

	// 2. StartAsync 首次 Refresh 成功后应立即清理已卸载插件残留闹钟。
	okDir := t.TempDir()
	seedDiskAlarm(t, okDir, "com.demo.gone", "g-1")
	okRT := NewWithConfig(pluginhost.Config{DataDir: okDir}, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = okRT.Close(ctx)
	})
	okRT.StartAsync(context.Background())
	okRT.lifecycle.serviceLifecycleWG.Wait()
	if !okRT.InitialRefreshDone() {
		t.Fatal("InitialRefreshDone must be true after successful StartAsync")
	}
	if list, err := okRT.alarms.ListAlarms("com.demo.gone"); err != nil || len(list.Alarms) != 0 {
		t.Fatalf("successful StartAsync must prune uninstalled plugin alarm: got=%+v err=%v", list, err)
	}
}
