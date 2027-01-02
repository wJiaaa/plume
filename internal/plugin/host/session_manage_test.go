package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func sessionManageProbeManifest(
	id, name string,
	caps []pluginapi.CapabilityGrant,
) pluginapi.Manifest {
	return pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id,
		Version:         "2.0.0",
		DisplayName:     name,
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Tools: []pluginapi.ToolDef{{
			Name:        "ping",
			Title:       "Ping",
			Description: "session manage probe",
			InputSchema: json.RawMessage(`{"type":"object","additionalProperties":true,"properties":{}}`),
		}},
		Events:       []pluginapi.EventHook{pluginapi.EventSessionOpened, pluginapi.EventTurnFinished},
		Capabilities: caps,
	}
}

func TestSessionManageMultiPluginGrantPersistenceAndRevocation(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	// 1. 安装 3 个探针插件：一个只读观察者（无 session.manage）、两个独立渠道插件（声明 session.manage）。
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.channel-observer"), sessionManageProbeManifest(
		"vendor.channel-observer", "只读观察者",
		[]pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionObserve, Scope: "all"}},
	), "k1", priv)
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.channel-probe-a"), sessionManageProbeManifest(
		"vendor.channel-probe-a", "Channel Probe A",
		[]pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionObserve, Scope: "all-drafts"}, {Name: pluginapi.CapSessionManage}},
	), "k1", priv)
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.channel-probe-b"), sessionManageProbeManifest(
		"vendor.channel-probe-b", "Channel Probe B",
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
		InitialSessionManageGrantsFn: func(pluginID string) bool {
			return pluginID == "vendor.channel-probe-a"
		},
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh 失败：%v", err)
	}

	// 冷启动自动回放已持久化授权（Probe A 已授权，Probe B 未授权）。
	if !host.SessionManageGranted("vendor.channel-probe-a") {
		t.Fatal("InitialSessionManageGrantsFn 应在冷启动回放 Probe A 的 session.manage 授权")
	}
	if host.SessionManageGranted("vendor.channel-probe-b") {
		t.Fatal("未持久化的 Probe B 初始不应处于授权态")
	}

	// 2. 缺失 session.manage 能力的插件必须被拒绝授权。
	if err := host.SetSessionManageGranted("vendor.channel-observer", true); err == nil {
		t.Fatal("未声明 session.manage 能力的插件绝不可授权")
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("期望 permission_denied，got=%v", err)
		}
	}

	// 3. 多插件并发共存：同时授予 Probe B，不得挤掉 Probe A。
	if err := host.SetSessionManageGranted("vendor.channel-probe-b", true); err != nil {
		t.Fatalf("SetSessionManageGranted B 失败：%v", err)
	}
	if !host.SessionManageGranted("vendor.channel-probe-a") || !host.SessionManageGranted("vendor.channel-probe-b") {
		t.Fatalf("多个渠道插件应同时持有 session.manage 授权：a=%v b=%v",
			host.SessionManageGranted("vendor.channel-probe-a"), host.SessionManageGranted("vendor.channel-probe-b"))
	}

	// 4. 独立撤回 Probe A，Probe B 仍保持授权。
	if err := host.SetSessionManageGranted("vendor.channel-probe-a", false); err != nil {
		t.Fatalf("撤回 A 失败：%v", err)
	}
	if host.SessionManageGranted("vendor.channel-probe-a") || !host.SessionManageGranted("vendor.channel-probe-b") {
		t.Fatal("撤回 A 不得影响 B 的授权")
	}

	// 5. 验证工具调用正常（确认 v2 外部插件调用链完整）。
	res, err := host.Call(context.Background(), "vendor.channel-probe-a/ping", json.RawMessage(`{}`))
	if err != nil || string(res.Output) != "{}" {
		t.Fatalf("v2 插件工具调用失败：err=%v out=%s", err, string(res.Output))
	}

	// 6. 卸载已授权的外部插件后，Refresh 必须自动撤回其 session.manage 授权。
	if err := os.RemoveAll(filepath.Join(pluginsDir, "vendor.channel-probe-b")); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh 失败：%v", err)
	}
	if host.SessionManageGranted("vendor.channel-probe-b") {
		t.Fatal("卸载插件后 Refresh 必须撤回其 session.manage 授权")
	}
}

func TestSessionManageCallbackReentrantHostCallsAndCloseGuard(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.channel-reentrant"), pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "vendor.channel-reentrant",
		Version:         "2.0.0",
		DisplayName:     "Manage Reentrant",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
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
	// 在目录变更回调中直接重入 host.List()/Stats()/SessionManageGranted()，绝不可在持 h.mu 时触发回调导致死锁。
	reentered := make(chan bool, 4)
	host.SetCatalogChangedCallback(func() {
		_ = host.List()
		_ = host.Stats()
		reentered <- host.SessionManageGranted("vendor.channel-reentrant")
	})
	if err := host.SetSessionManageGranted("vendor.channel-reentrant", true); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-reentered:
		if !got {
			t.Fatal("expected SessionManageGranted=true in reentrant callback")
		}
	default:
		t.Fatal("SetSessionManageGranted 未在锁外派发目录变更回调")
	}
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}
	// 已关闭宿主绝不可再授予 session.manage。
	if err := host.SetSessionManageGranted("vendor.channel-reentrant", true); err == nil {
		t.Fatal("已关闭宿主应拒绝 SetSessionManageGranted")
	}
}
