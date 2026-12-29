// tsx_rail_test_helper_test.go 为 shell 无头集成测试提供轻量外部 TSX 页面/侧栏资源暂存包装器，
// 使独立页、侧栏切换与 Chrome 布局测试直接覆盖真实外部 TSX 生产链路（零已退役内置原生视图）。
package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui/htmlhost"
	pluginruntime "plume/internal/plugin/runtime"
)

type stagedTSXTestBundle struct {
	dir    string
	gen    string
	assets []pluginapi.AssetDigest
}

type shellTSXTestRuntime struct {
	rt     *pluginruntime.Runtime
	mu     sync.RWMutex
	staged map[string]stagedTSXTestBundle
}

func newShellTSXTestRuntime(rt *pluginruntime.Runtime) *shellTSXTestRuntime {
	return &shellTSXTestRuntime{
		rt:     rt,
		staged: make(map[string]stagedTSXTestBundle),
	}
}

func (w *shellTSXTestRuntime) stageFiles(t *testing.T, pluginID, gen string, files map[string]string) []pluginapi.AssetDigest {
	t.Helper()
	root := t.TempDir()
	uiDir := filepath.Join(root, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir tsx test ui dir: %v", err)
	}
	assets := make([]pluginapi.AssetDigest, 0, len(files))
	for rel, src := range files {
		full := filepath.Join(uiDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir tsx test file dir: %v", err)
		}
		raw := []byte(src)
		if err := os.WriteFile(full, raw, 0o600); err != nil {
			t.Fatalf("write tsx test file %s: %v", rel, err)
		}
		sum := sha256.Sum256(raw)
		assets = append(assets, pluginapi.AssetDigest{
			Path:   "ui/" + filepath.ToSlash(rel),
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(raw)),
		})
	}
	w.mu.Lock()
	w.staged[pluginID] = stagedTSXTestBundle{dir: uiDir, gen: gen, assets: assets}
	w.mu.Unlock()
	return assets
}

func (w *shellTSXTestRuntime) StagedUIAssets(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
	w.mu.RLock()
	b, ok := w.staged[pluginID]
	w.mu.RUnlock()
	if ok {
		return b.dir, b.gen, append([]pluginapi.AssetDigest(nil), b.assets...), true
	}
	if w.rt != nil {
		return w.rt.StagedUIAssets(pluginID)
	}
	return "", "", nil, false
}

func (w *shellTSXTestRuntime) MountUI(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
	if w.rt == nil {
		return json.RawMessage(`{"ok":true}`), "inst:" + pluginID + ":1", nil
	}
	return w.rt.MountUI(ctx, pluginID, req)
}

func (w *shellTSXTestRuntime) UnmountUI(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error {
	if w.rt == nil {
		return nil
	}
	return w.rt.UnmountUI(ctx, pluginID, instanceGeneration, body)
}

func (w *shellTSXTestRuntime) InvokeUIRPC(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
	if w.rt == nil {
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}
	return w.rt.InvokeUIRPC(ctx, pluginID, instanceGeneration, mountSeq, req)
}

func (w *shellTSXTestRuntime) InvokeCapability(ctx context.Context, pluginID string, capName pluginapi.Capability, action, sessionID string, payload json.RawMessage) (json.RawMessage, error) {
	if w.rt == nil {
		return json.RawMessage(`{}`), nil
	}
	return w.rt.InvokeCapability(ctx, pluginID, capName, action, sessionID, payload)
}

// attachTSXTestRuntimeForHarness 装配带 TSX 资源暂存能力的插件运行时与完整壳层接线。
func attachTSXTestRuntimeForHarness(t *testing.T, h *harness) (*pluginruntime.Runtime, *shellTSXTestRuntime) {
	t.Helper()
	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(id string) bool {
		return h.app.RT.Config().IsPluginEnabled(id, true)
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	h.app.PluginSurfaces.SetActionCallback(pluginRT.OnAction)
	pluginRT.Attach(h.app.PluginSurfaces.SetSurfaces)
	if err := h.app.bootstrapBuiltinPlugins(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("bootstrapBuiltinPlugins 失败: %v", err)
	}
	rtWrap := newShellTSXTestRuntime(pluginRT)
	if old := h.app.pluginUIMgr; old != nil {
		old.Close()
	}
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{
		Runtime:          rtWrap,
		HostActionFn:     h.app.actions.Handle,
		OpenExternalFn:   h.app.actions.OpenExternalURL,
		ResolveRequestFn: h.app.steward.ResolvePluginUIRequest,
		SessionIDFn:      h.app.RT.CurrentSessionID,
		OnInvalidate: func() {
			h.app.RT.Dispatch(func() {
				h.app.PluginsSignals().BumpUIMount()
				h.app.PanelSignals().BumpFrame()
			})
		},
	})
	h.app.pluginUIMgr = mgr
	t.Cleanup(mgr.Close)
	pluginRT.SetHostActionGestureVerifier(mgr.VerifyHostActionGesture)
	pluginRT.SetMountSeqProvider(mgr.CurrentMountSeq)
	unregV2, err := h.app.wirePluginRuntimeV2(pluginRT, h.app.RT.Data.Store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 失败: %v", err)
	}
	t.Cleanup(unregV2)
	drainHarnessUpdates(h)
	h.app.PluginsSignals().BumpCatalog()
	return pluginRT, rtWrap
}

func (h *harness) drainUpdates() {
	for {
		select {
		case fn := <-h.updates:
			fn()
		default:
			return
		}
	}
}

func newBuiltinPluginsHarness(t *testing.T) (*harness, *pluginruntime.Runtime) {
	t.Helper()
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("on")

	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(string) bool { return true })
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
	unwire, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 失败: %v", err)
	}
	t.Cleanup(unwire)
	return h, pluginRT
}
