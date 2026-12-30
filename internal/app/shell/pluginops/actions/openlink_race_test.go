package actions

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/pluginui/htmlhost"
	pluginruntime "plume/internal/plugin/runtime"
)

func serveUIRPCPluginStream(
	pluginID, version string,
	onUIRPC func(ctx context.Context, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error),
) func(ctx context.Context, r io.Reader, w io.Writer) error {
	return func(ctx context.Context, r io.Reader, w io.Writer) error {
		br := bufio.NewReader(r)
		var wmu sync.Mutex
		sendResp := func(id string, body any, pErr *pluginapi.Error) {
			env := pluginapi.Envelope{V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: id}
			if pErr != nil {
				env.OK = pluginapi.BoolPtr(false)
				env.Error = pErr
			} else {
				env.OK = pluginapi.BoolPtr(true)
				if body != nil {
					env.Body, _ = json.Marshal(body)
				}
			}
			raw, err := json.Marshal(env)
			if err != nil {
				return
			}
			raw = append(raw, '\n')
			wmu.Lock()
			_, _ = w.Write(raw)
			wmu.Unlock()
		}
		var wg sync.WaitGroup
		defer wg.Wait()
		for {
			env, err := pluginapi.ReadFrame(br)
			if err != nil {
				return nil
			}
			if env.Kind != pluginapi.KindRequest {
				continue
			}
			switch env.Op {
			case pluginapi.OpHello:
				var req pluginapi.HelloRequest
				_ = json.Unmarshal(env.Body, &req)
				sendResp(env.ID, pluginapi.HelloResponse{
					PluginID:       pluginID,
					PluginVersion:  version,
					ManifestSHA256: req.ManifestSHA256,
					Selected:       pluginapi.Version{Major: 2, Minor: 15},
					Nonce:          req.Nonce,
					Concurrency:    8,
				}, nil)
			case pluginapi.OpPing:
				sendResp(env.ID, map[string]any{"pong": true}, nil)
			case pluginapi.OpShutdown:
				sendResp(env.ID, map[string]any{"ok": true}, nil)
				return nil
			case pluginapi.OpUIRPC:
				reqEnv := env
				wg.Add(1)
				go func() {
					defer wg.Done()
					var req pluginapi.UIRPCRequest
					_ = json.Unmarshal(reqEnv.Body, &req)
					resp, rpcErr := onUIRPC(ctx, req)
					if rpcErr != nil {
						sendResp(reqEnv.ID, nil, pluginapi.NewError(pluginapi.CodeHandlerError, rpcErr.Error()))
						return
					}
					sendResp(reqEnv.ID, resp, nil)
				}()
			default:
				sendResp(env.ID, map[string]any{}, nil)
			}
		}
	}
}

func TestOpenURLDoesNotDeadlockWhenLinkOpenerCallsMainThread(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, _ := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	var mainThreadCallbackOK atomic.Bool
	var fallbackCalled atomic.Bool

	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.browser-link-probe",
		DisplayName:     "Browser Link Probe",
		Version:         "1.0.0",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		UISlots: []pluginapi.UISlotDecl{{
			Kind:  pluginapi.UISlotLinkOpener,
			ID:    "browser-link-opener",
			Title: "Browser",
		}},
	}
	onUIRPC := func(ctx context.Context, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		if req.Method != "link.open" {
			return pluginapi.UIRPCResponse{}, nil
		}
		// 模拟内置浏览器 win.NewWebView -> MyGo.onMain 同步等待 UI 主线程。
		ok := rt.CallUI(ctx, func() {
			mainThreadCallbackOK.Store(true)
		})
		if !ok {
			return pluginapi.UIRPCResponse{}, context.DeadlineExceeded
		}
		raw, _ := json.Marshal(map[string]any{"handled": true})
		return pluginapi.UIRPCResponse{Result: raw}, nil
	}
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest:  manifest,
		RunStream: serveUIRPCPluginStream(manifest.ID, manifest.Version, onUIRPC),
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{Runtime: pluginRT})
	t.Cleanup(mgr.Close)
	adapter := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			return []pluginui.ExternalSlotEntry{{
				PluginID:    manifest.ID,
				DisplayName: manifest.DisplayName,
				Slot:        manifest.UISlots[0],
			}}
		},
		CatalogVersionFn: func() uint64 { return 1 },
	})
	h := New(Deps{
		App:         app,
		RT:          rt,
		PluginRT:    func() *pluginruntime.Runtime { return pluginRT },
		PluginUIMgr: func() *htmlhost.Manager { return mgr },
		ExtUI:       func() *pluginui.ExternalUIAdapter { return adapter },
		OpenExternal: func(string) error {
			fallbackCalled.Store(true)
			return nil
		},
	})
	defer h.Close()

	clickDone := make(chan error, 1)
	rt.PostUI(func() {
		clickDone <- h.OpenURL("https://example.com/docs", "s1", false)
	})
	select {
	case err := <-clickDone:
		if err != nil {
			t.Fatalf("OpenURL returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("UI click callback hung")
	}

	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) && !mainThreadCallbackOK.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	if !mainThreadCallbackOK.Load() {
		t.Fatalf("link.open blocked UI thread and timed out waiting for main thread callback (fallbackCalled=%v)", fallbackCalled.Load())
	}
	if fallbackCalled.Load() {
		t.Fatal("expected browser plugin to handle link without triggering external browser fallback")
	}
}

func TestPushErrorToastStartupBufferedAndOpenURLClosedNoSyncFallback(t *testing.T) {
	app, rt := newTestAppAndRuntime(t, "", nil)
	rt.ExpectAsyncDispatch()

	var externalCalled atomic.Bool
	h := New(Deps{
		App: app,
		RT:  rt,
		OpenExternal: func(string) error {
			externalCalled.Store(true)
			return nil
		},
	})
	defer h.Close()

	// 启动期待绑定阶段：PushErrorToast 应进入启动 FIFO 队列而非静默丢弃。
	h.PushErrorToast("startup error toast")
	if len(app.PendingToasts) != 0 {
		t.Fatalf("BindDispatch 前不应直接写主线程 PendingToasts，got=%d", len(app.PendingToasts))
	}
	rt.BindDispatch(func(fn func()) { fn() })
	if len(app.PendingToasts) != 1 || app.PendingToasts[0].Title != "startup error toast" {
		t.Fatalf("BindDispatch 后应回放启动期错误提示，got=%+v", app.PendingToasts)
	}

	// 异步 UI 关闭后：OpenURL 不得退回调用线程同步执行外链打开器。
	rt.Close(time.Second, nil, nil)
	if err := h.OpenURL("https://example.com/after-close", "s1", true); err != nil {
		t.Fatalf("关闭后 OpenURL 应安静丢弃并返回 nil，got=%v", err)
	}
	if externalCalled.Load() {
		t.Fatal("异步 UI 关闭后 OpenURL 不得在调用线程同步回落 OpenExternal")
	}
}
