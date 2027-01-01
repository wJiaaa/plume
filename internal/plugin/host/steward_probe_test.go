package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func stewardProbeManifest(
	id, name string,
	observe pluginapi.StewardObserveScope,
	manage pluginapi.StewardManageScope,
	caps []pluginapi.CapabilityGrant,
) pluginapi.Manifest {
	return pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id,
		Version:         "2.0.0",
		DisplayName:     name,
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Observe:         observe,
		Manage:          manage,
		Tools: []pluginapi.ToolDef{{
			Name:        "ping",
			Title:       "Ping",
			Description: "steward probe",
			InputSchema: json.RawMessage(`{"type":"object","additionalProperties":true,"properties":{}}`),
		}},
		Events:       []pluginapi.EventHook{pluginapi.EventSessionOpened, pluginapi.EventTurnFinished},
		Capabilities: caps,
	}
}

func TestStewardProbeExclusiveControlStopAndCapabilityGate(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	// 1. 通过真实外部发现目录安装 3 个探针插件：一个无 manage 权、两个具备 v2 session.observe.all + session.manage。
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.steward-observer"), stewardProbeManifest(
		"vendor.steward-observer", "只读观察者",
		pluginapi.StewardObserveAll, pluginapi.StewardManageNone,
		[]pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionObserveAll}},
	), "k1", priv)
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.steward-probe-a"), stewardProbeManifest(
		"vendor.steward-probe-a", "Steward Probe A",
		pluginapi.StewardObserveAll, pluginapi.StewardManageSessions,
		[]pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionObserveAll}, {Name: pluginapi.CapSessionManage}},
	), "k1", priv)
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.steward-probe-b"), stewardProbeManifest(
		"vendor.steward-probe-b", "Steward Probe B",
		pluginapi.StewardObserveNone, pluginapi.StewardManageSessions,
		[]pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionManage}},
	), "k1", priv)

	launcher := &inProcMockLauncher{
		apiRange: pluginapi.V2_15Range,
		onTool: func(_ <-chan struct{}, _ VerifiedImage, call pluginapi.ToolCall) (json.RawMessage, *pluginapi.Error) {
			return call.Input, nil
		},
	}
	host := New(Config{
		DataDir:  dataDir,
		HostAPI:  pluginapi.V2_15Range,
		Launcher: launcher,
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh 失败：%v", err)
	}

	// 2. 缺失 session.manage 能力的插件必须被拒绝接管。
	if _, err := host.ClaimSteward("vendor.steward-observer"); err == nil {
		t.Fatal("未声明 session.manage 能力的插件绝不可接管会话")
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("期望 permission_denied，got=%v", err)
		}
	}

	var (
		cbMu   sync.Mutex
		events []pluginapi.StewardControlState
	)
	host.SetStewardCallback(func(st pluginapi.StewardControlState) {
		cbMu.Lock()
		events = append(events, st)
		cbMu.Unlock()
	})

	// 3. 授权 Probe A 接管：独占开启，权限跟随 Plume 原本配置，不再生成未核实转话声明。
	stA, err := host.ClaimSteward("vendor.steward-probe-a")
	if err != nil {
		t.Fatalf("ClaimSteward A 失败：%v", err)
	}
	if !stA.Active || stA.PluginID != "vendor.steward-probe-a" || stA.ObserveScope != pluginapi.StewardObserveAll || stA.ManageScope != pluginapi.StewardManageSessions || stA.ForbidAlwaysOK {
		t.Fatalf("Steward 状态不符合预期：%+v", stA)
	}
	if notice := stA.RelayNotice(); notice != "" || !host.IsStewardActive() {
		t.Fatalf("Steward 不应生成未核实转话声明且应处于激活态：notice=%q active=%v", notice, host.IsStewardActive())
	}

	// 4. 独占语义：切换至 Probe B 时原子替换 A。
	stB, err := host.ClaimSteward("vendor.steward-probe-b")
	if err != nil {
		t.Fatalf("ClaimSteward B 失败：%v", err)
	}
	if !stB.Active || stB.PluginID != "vendor.steward-probe-b" || host.StewardState().PluginID != "vendor.steward-probe-b" {
		t.Fatalf("独占切换失败：%+v", stB)
	}

	// 5. 停止代管立即收回全部代管权。
	stopped := host.StopSteward()
	if stopped.Active || host.IsStewardActive() {
		t.Fatalf("StopSteward 后必须立即清零：%+v", stopped)
	}

	// 6. 验证工具调用正常（确认 v2 外部插件调用链完整）。
	res, err := host.Call(context.Background(), "vendor.steward-probe-a/ping", json.RawMessage(`{}`))
	if err != nil || string(res.Output) != "{}" {
		t.Fatalf("v2 插件工具调用失败：err=%v out=%s", err, string(res.Output))
	}

	// 7. 卸载当前正在代管的外部插件后，Refresh 必须自动收回其代管权。
	if _, err := host.ClaimSteward("vendor.steward-probe-b"); err != nil {
		t.Fatalf("重新 ClaimSteward B 失败：%v", err)
	}
	if err := os.RemoveAll(filepath.Join(pluginsDir, "vendor.steward-probe-b")); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh 失败：%v", err)
	}
	if host.IsStewardActive() {
		t.Fatalf("卸载代管插件后 Refresh 必须收回代管权，got=%+v", host.StewardState())
	}

	cbMu.Lock()
	gotEvents := len(events)
	cbMu.Unlock()
	if gotEvents != 5 {
		t.Fatalf("期望 5 次状态变更回调（A -> B -> Stop -> B -> Refresh收回），got=%d", gotEvents)
	}
}

func TestStewardCloseCallbackReentrantHostCallsNeverDeadlock(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.steward-reentrant"), pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "vendor.steward-reentrant",
		Version:         "2.0.0",
		DisplayName:     "Steward Reentrant",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Manage:          pluginapi.StewardManageSessions,
		Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionManage}},
	}, "k1", priv)

	host := New(Config{
		DataDir:  dataDir,
		HostAPI:  pluginapi.V2_15Range,
		Launcher: &inProcMockLauncher{apiRange: pluginapi.V2_15Range},
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	})
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := host.ClaimSteward("vendor.steward-reentrant"); err != nil {
		t.Fatal(err)
	}
	// 在回调中直接重入 host.List()/Stats()，Close() 绝不可在持 h.mu 时触发回调导致死锁（P0-3 回归）。
	reentered := make(chan struct{}, 2)
	host.SetStewardCallback(func(st pluginapi.StewardControlState) {
		_ = host.List()
		_ = host.Stats()
		if !st.Active {
			reentered <- struct{}{}
		}
	})
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}
	select {
	case <-reentered:
	default:
		t.Fatal("Close 未在锁外派发 Steward 停止回调")
	}
	// 已关闭宿主绝不可再激活 Steward。
	if _, err := host.ClaimSteward("vendor.steward-reentrant"); err == nil {
		t.Fatal("已关闭宿主应拒绝 ClaimSteward")
	}
}
