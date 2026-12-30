// plugin_runtime_wire_test.go 验证外部插件实例退出代际校验，以及不构造 *app/*state.App 的纯后端插件装配闭环。
package shell

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"

	panelframe "plume/internal/app/panel/frame"
	panelsidechat "plume/internal/app/panel/sidechat"
	collabbridge "plume/internal/app/shell/hosts/collab"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/capgate"
	pluginruntime "plume/internal/plugin/runtime"
)

type wireTestWebView struct {
	page      *mygo.Page
	destroyed bool
}

func (w *wireTestWebView) WebView() *mygo.WebView       { return nil }
func (w *wireTestWebView) Page() *mygo.Page             { return w.page }
func (w *wireTestWebView) LoadURL(string) error         { return nil }
func (w *wireTestWebView) Eval(string) error            { return nil }
func (w *wireTestWebView) Destroy()                     { w.destroyed = true }
func (w *wireTestWebView) IsDestroyed() bool            { return w.destroyed }
func (w *wireTestWebView) SetBounds(int, int, int, int) {}

func TestShouldClearPluginNativeMountsOnInstanceStopped(t *testing.T) {
	h := newSplitE2EHarness(t)
	pluginRT := pluginruntime.New(h.app.DataDir, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{
		Runtime: pluginRT,
		WebViewFactory: func(_ *mygo.Window, _ mygo.WebViewOptions) (htmlhost.WebViewHandle, error) {
			return &wireTestWebView{page: new(mygo.Page)}, nil
		},
	})
	h.app.pluginUIMgr = mgr
	t.Cleanup(mgr.Close)

	// 注册一个外部形态探针插件，在 gen1 -> gen2 换代后核验旧代际迟到停止不会误清 gen2 已提交挂载。
	const pid = "com.test.mount-gen-probe"
	const surfID = "ext:com.test.mount-gen-probe:panel"
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              pid,
			DisplayName:     "Mount Gen Probe",
			Version:         "1.0.0",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			UISlots:         []pluginapi.UISlotDecl{{ID: "panel", Kind: pluginapi.UISlotPanel, Title: "Panel", Entry: "ui/panel.html"}},
			UIAssets:        []pluginapi.AssetDigest{{Path: "ui/panel.html", SHA256: strings.Repeat("a", 64), Size: 16}},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: pid, Version: "1.0.0"})
			_ = srv.OnUIMount(func(_ context.Context, _ pluginapi.UIMountRequest, _ *pluginsdk.Host) error { return nil })
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin: %v", err)
	}

	// 1. 拉起 gen1 并重启换代到 gen2，随后挂载并提交外部 HTML 面板到 gen2。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, genTag1, err := pluginRT.MountUI(ctx, pid, pluginapi.UIMountRequest{SurfaceID: surfID, SlotID: "panel", Kind: pluginapi.UISlotPanel, MountSeq: 1})
	if err != nil {
		t.Fatalf("initial MountUI gen1: %v", err)
	}
	gen1, ok := pluginruntime.ParseInstanceGenTag(pid, genTag1)
	if !ok || gen1 == 0 {
		t.Fatalf("unexpected gen1 tag %q", genTag1)
	}
	if err := pluginRT.Host().RestartPlugin(ctx, pid); err != nil {
		t.Fatalf("RestartPlugin: %v", err)
	}
	inst2, err := mgr.EnsureMounted(nil, htmlhost.SurfaceDescriptor{
		PluginID: pid, Generation: "1.0.0", SurfaceID: surfID, SlotID: "panel", Slot: uischema.SlotPanel, Entry: "ui/panel.html",
	})
	if err != nil || inst2 == nil {
		t.Fatalf("EnsureMounted gen2 failed: %v", err)
	}
	genTag2, gotSeq, err := mgr.WaitSurfaceIdentity(ctx, pid, surfID)
	if err != nil || gotSeq == 0 {
		t.Fatalf("WaitSurfaceIdentity gen2 failed: tag=%q seq=%d err=%v", genTag2, gotSeq, err)
	}
	gen2, ok := pluginruntime.ParseInstanceGenTag(pid, genTag2)
	if !ok || gen2 <= gen1 {
		t.Fatalf("expected gen2 > gen1(%d), got tag=%q", gen1, genTag2)
	}

	// 2. 旧实例 gen1 迟到触发 ClearStoppedInstanceMounts：无论 activeGen=gen2 还是短暂为 0，都绝不误拆 gen2 挂载。
	mgr.ClearStoppedInstanceMounts(pid, gen1, gen2)
	mgr.ClearStoppedInstanceMounts(pid, gen1, 0)
	if _, curGen, curSeq, alive := mgr.ActiveSurfaceIdentity(surfID); !alive || curGen != genTag2 || curSeq != gotSeq {
		t.Fatalf("stale gen1 stop harmed live gen2 mount: alive=%v gen=%q seq=%d", alive, curGen, curSeq)
	}

	// 3. 当前活跃代际 gen2 停止时应正常清理，且重复调用幂等。
	mgr.ClearStoppedInstanceMounts(pid, gen2, 0)
	mgr.ClearStoppedInstanceMounts(pid, gen2, 0)
	if _, _, _, alive := mgr.ActiveSurfaceIdentity(surfID); alive {
		t.Fatal("gen2 stop must clear gen2 surface mount")
	}
}

func TestWirePluginBackendRuntimeWithoutStateApp(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir: dataDir,
		Store:   store,
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	provReg := providers.NewRegistry(providers.NewStore(dataDir))
	if err := provReg.SaveProvider(llm.ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIResponses,
		BaseURL: "https://api.example.com/v1",
		APIKey:  "sk-placeholder",
		Enabled: true,
		Models: []llm.ProviderModel{{
			ModelID:          "gpt-5",
			Name:             "GPT-5",
			ContextWindow:    128000,
			SupportsThinking: true,
			SupportsTools:    true,
		}},
	}); err != nil {
		t.Fatalf("save provider: %v", err)
	}

	pluginRT := pluginruntime.New(dataDir, nil)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })

	backend := capabilities.NewBackend(capabilities.BackendDeps{
		RT:          rt,
		PluginRT:    pluginRT,
		Store:       store,
		DataDir:     dataDir,
		ProviderReg: provReg,
	})
	unwire, err := capabilities.Bind(capabilities.BindOptions{Backend: backend})
	if err != nil {
		t.Fatalf("capabilities.Bind backend failed: %v", err)
	}
	t.Cleanup(unwire)

	if rt.Ext.DynamicMCPServers() == nil || rt.Ext.PluginMCPDirs() == nil {
		t.Fatal("wirePluginBackendRuntime 必须装配 DynamicMCPServers 与 PluginMCPDirs")
	}
	pluginRT.PublishLifecycle(ctx, pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		SessionID: "obs-1",
	})

	sum1, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "backend-sess-1"})
	if err != nil {
		t.Fatalf("create session 1: %v", err)
	}
	sum2, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "backend-sess-2"})
	if err != nil {
		t.Fatalf("create session 2: %v", err)
	}
	nowMs := time.Now().UnixMilli()
	if _, err := store.RecordSpend(ctx, session.SpendRecord{
		SessionID:  sum1.ID,
		Timestamp:  nowMs,
		Provider:   "openai",
		Model:      "gpt-5",
		Input:      120,
		Output:     80,
		CacheRead:  30,
		CacheWrite: 10,
		Cost:       0.42,
		Priced:     true,
	}); err != nil {
		t.Fatalf("record spend 1: %v", err)
	}
	if _, err := store.RecordSpend(ctx, session.SpendRecord{
		SessionID: sum2.ID,
		Timestamp: nowMs,
		Provider:  "openai",
		Model:     "gpt-5",
		Input:     50,
		Output:    25,
		Cost:      0.18,
		Priced:    true,
	}); err != nil {
		t.Fatalf("record spend 2: %v", err)
	}

	gate := capgate.NewGate(pluginRT.CapRouter(), capgate.QuotaConfig{})
	caller := capgate.CallerIdentity{
		PluginID: "com.example.backend",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapSessionsRead},
			{Name: pluginapi.CapModelsList},
			{Name: pluginapi.CapSessionStoreWrite},
			{Name: pluginapi.CapSessionStoreRead},
			{Name: pluginapi.CapMediaRW},
		},
	}

	// 1. 验证纯后端会话只读查询与 provReg 模型列表。
	rawGet, err := gate.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapSessionsRead,
		Action:     "get",
		SessionID:  sum1.ID,
	})
	if err != nil {
		t.Fatalf("CapSessionsRead get failed: %v", err)
	}
	var getRes struct {
		Session session.Summary `json:"session"`
	}
	if err := json.Unmarshal(rawGet, &getRes); err != nil || getRes.Session.ID != sum1.ID || getRes.Session.Title != "backend-sess-1" {
		t.Fatalf("CapSessionsRead get 结果异常: %+v err=%v", getRes, err)
	}

	rawModels, err := gate.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapModelsList,
		Action:     "list",
	})
	if err != nil {
		t.Fatalf("CapModelsList list failed: %v", err)
	}
	var modelsRes struct {
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal(rawModels, &modelsRes); err != nil || len(modelsRes.Models) != 1 || modelsRes.Models[0]["id"] != "openai/gpt-5" {
		t.Fatalf("纯后端 ListModels 应从 provReg 返回已启用模型，实际: %s err=%v", rawModels, err)
	}
	if _, err := gate.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapSessionsRead,
		Action:     "models",
	}); err == nil {
		t.Fatal("已退役的 sessions.read models 别名必须返回错误")
	}

	// 3. 验证纯后端媒体存储读写。
	pngB64 := base64.StdEncoding.EncodeToString([]byte("png-bytes"))
	saveMediaPayload, _ := json.Marshal(map[string]any{
		"sessionId": sum1.ID,
		"mime":      "image/png",
		"data":      pngB64,
	})
	if _, err := gate.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapMediaRW,
		Action:     "save",
		SessionID:  sum1.ID,
		Payload:    saveMediaPayload,
	}); err != nil {
		t.Fatalf("CapMediaRW save failed: %v", err)
	}

	// 4. 验证会话 KV 存储与 store.OnDeleted 会话删除自动清理闭环。
	if _, err := gate.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapSessionStoreWrite,
		Action:     "set",
		SessionID:  sum1.ID,
		Payload:    json.RawMessage(`{"key":"draft","value":"hello-backend"}`),
	}); err != nil {
		t.Fatalf("CapSessionStoreWrite set failed: %v", err)
	}
	sessKVFile1 := filepath.Join(dataDir, "plugin-data", caller.PluginID, "session-store", sum1.ID+".json")
	if _, err := os.Stat(sessKVFile1); err != nil {
		t.Fatalf("写入会话 KV 后磁盘文件应存在: %v", err)
	}

	if err := store.Delete(ctx, sum1.ID); err != nil {
		t.Fatalf("store.Delete sum1 failed: %v", err)
	}
	if _, err := os.Stat(sessKVFile1); !os.IsNotExist(err) {
		t.Fatalf("store.Delete 触发 OnDeleted 后应清理插件会话存储文件，stat err=%v", err)
	}
	rawAfterDel, err := gate.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapSessionStoreRead,
		Action:     "get",
		SessionID:  sum1.ID,
		Payload:    json.RawMessage(`{"key":"draft"}`),
	})
	if err != nil {
		t.Fatalf("CapSessionStoreRead after delete failed: %v", err)
	}
	var kvAfter struct {
		Found bool `json:"found"`
	}
	if err := json.Unmarshal(rawAfterDel, &kvAfter); err != nil || kvAfter.Found {
		t.Fatalf("会话删除后 session_store 条目必须已被清除，实际: %s err=%v", rawAfterDel, err)
	}

	// 5. 验证返回清理闭包幂等解绑 store.OnDeleted 监听。
	if _, err := gate.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapSessionStoreWrite,
		Action:     "set",
		SessionID:  sum2.ID,
		Payload:    json.RawMessage(`{"key":"keep","value":true}`),
	}); err != nil {
		t.Fatalf("CapSessionStoreWrite sum2 failed: %v", err)
	}
	sessKVFile2 := filepath.Join(dataDir, "plugin-data", caller.PluginID, "session-store", sum2.ID+".json")
	unwire()
	unwire()
	if err := store.Delete(ctx, sum2.ID); err != nil {
		t.Fatalf("store.Delete sum2 failed: %v", err)
	}
	if _, err := os.Stat(sessKVFile2); err != nil {
		t.Fatalf("unwire 解绑后删除会话不应再触发已卸载的插件会话清理钩子，stat err=%v", err)
	}
}

func TestRegisterBuiltinContractPluginsCatalogAndHotToggle(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")

	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(id string) bool {
		return h.app.Prefs.PluginEnabled(id, true)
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
		t.Fatalf("bootstrapBuiltinPlugins failed: %v", err)
	}
	unregV2, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unregV2)

	// 锁定启动后 0 内置契约插件：pluginRT.CatalogSnapshot() 应为空。
	if got := pluginRT.CatalogSnapshot(); len(got) != 0 {
		t.Fatalf("启动后不应再注册任何内置契约插件，got=%+v", got)
	}

	cat := h.app.actions.PluginCatalog(locales.In("zh-Hans"))
	byID := make(map[string]stateplugins.PluginOverview, len(cat))
	for _, item := range cat {
		byID[item.ID] = item
	}
	wantMeta := map[string]struct {
		cat        stateplugins.PluginCategory
		canDisable bool
	}{
		"plume.session-status-cards": {cat: stateplugins.CategoryAppearance, canDisable: true},
		"plume.usage":                {cat: stateplugins.CategoryWorkspace, canDisable: true},
		"plume.sessions":             {cat: stateplugins.CategoryCollaboration, canDisable: false},
	}
	for id, want := range wantMeta {
		item, ok := byID[id]
		if !ok {
			t.Fatalf("native builtin module %q missing from Catalog", id)
		}
		if item.Source != stateplugins.SourceBuiltin || item.Origin != "builtin" || item.Status != stateplugins.StatusEnabled || item.Category != want.cat || item.CanDisable != want.canDisable {
			t.Fatalf("unexpected catalog overview for %s: %+v (want cat=%v canDisable=%v)", id, item, want.cat, want.canDisable)
		}
		if !want.canDisable {
			if err := h.app.actions.SetPluginEnabled(id, false); err == nil {
				t.Fatalf("always-on native module %s must reject disable", id)
			}
			if !h.app.actions.IsPluginEnabled(id) {
				t.Fatalf("always-on native module %s must remain enabled", id)
			}
			continue
		}
		if err := h.app.actions.SetPluginEnabled(id, false); err != nil {
			t.Fatalf("disable native builtin module %s failed: %v", id, err)
		}
		h.applyUntil("persist disabled state for "+id, func() bool {
			return !h.app.Prefs.PluginEnabled(id, true)
		})
		if err := h.app.actions.SetPluginEnabled(id, true); err != nil {
			t.Fatalf("re-enable native builtin module %s failed: %v", id, err)
		}
		h.applyUntil("persist re-enabled state for "+id, func() bool {
			return h.app.Prefs.PluginEnabled(id, false)
		})
	}
}

func TestHostActionOpenPanelFilePreviewAndPathGuard(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	wsDir := t.TempDir()
	s1, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{Title: "预览校验", CWD: wsDir})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, s1))
	h.app.CommitActiveSession(s1.ID)
	h.app.SyncStageNav()

	scratchDir, err := h.app.RT.Data.ScratchMgr.EnsureSessionDir(s1.ID)
	if err != nil {
		t.Fatalf("ensure scratch dir: %v", err)
	}
	intentFile := filepath.Join(scratchDir, "review", "intent.md")
	if err := os.MkdirAll(filepath.Dir(intentFile), 0o700); err != nil {
		t.Fatalf("mkdir review dir: %v", err)
	}
	if err := os.WriteFile(intentFile, []byte("# Review Brief\n\nIntent body"), 0o600); err != nil {
		t.Fatalf("write intent.md: %v", err)
	}

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}
	escapeLink := filepath.Join(scratchDir, "escape.md")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Fatalf("create file escape symlink: %v", err)
	}
	danglingScratchLink := filepath.Join(scratchDir, "dangling.md")
	if err := os.Symlink(filepath.Join(outsideDir, "nonexistent.txt"), danglingScratchLink); err != nil {
		t.Fatalf("create dangling scratch symlink: %v", err)
	}
	danglingCwdLink := filepath.Join(wsDir, "dangling_cwd.md")
	if err := os.Symlink(filepath.Join(outsideDir, "nonexistent_cwd.txt"), danglingCwdLink); err != nil {
		t.Fatalf("create dangling cwd symlink: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(scratchDir, "review", "escape_dir")); err != nil {
		t.Fatalf("create ancestor escape symlink in scratch: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(wsDir, "escape_ws_dir")); err != nil {
		t.Fatalf("create ancestor escape symlink in cwd: %v", err)
	}
	if err := os.Symlink("loop_b", filepath.Join(scratchDir, "loop_a")); err != nil {
		t.Fatalf("create symlink loop_a: %v", err)
	}
	if err := os.Symlink("loop_a", filepath.Join(scratchDir, "loop_b")); err != nil {
		t.Fatalf("create symlink loop_b: %v", err)
	}

	// 建立另一个独立会话的 scratch 文件，验证跨会话 scratch 越权路径绝不放行。
	s2, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{Title: "其他会话", CWD: t.TempDir()})
	if err != nil {
		t.Fatalf("create other session: %v", err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, s2))
	otherScratchDir, err := h.app.RT.Data.ScratchMgr.EnsureSessionDir(s2.ID)
	if err != nil {
		t.Fatalf("ensure other scratch dir: %v", err)
	}
	otherIntentFile := filepath.Join(otherScratchDir, "review", "intent.md")
	if err := os.MkdirAll(filepath.Dir(otherIntentFile), 0o700); err != nil {
		t.Fatalf("mkdir other review dir: %v", err)
	}
	if err := os.WriteFile(otherIntentFile, []byte("# Other Secret Brief"), 0o600); err != nil {
		t.Fatalf("write other intent.md: %v", err)
	}

	runHostAction := func(act uischema.HostAction) (json.RawMessage, error) {
		type res struct {
			raw json.RawMessage
			err error
		}
		ch := make(chan res, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			raw, err := h.app.actions.Handle(ctx, "com.plumeai.review", act)
			ch <- res{raw: raw, err: err}
		}()
		var got res
		h.applyUntil("执行 HostAction file_preview", func() bool {
			select {
			case got = <-ch:
				return true
			default:
				return false
			}
		})
		return got.raw, got.err
	}

	// 1. 相对路径 review/intent.md 安全解析到当前会话 scratch 并打开预览标签。
	if _, err := runHostAction(uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": "review/intent.md"},
		GestureToken: "g-1",
	}); err != nil {
		t.Fatalf("relative file_preview failed: %v", err)
	}
	tab, ok := h.activePanelTab()
	if !h.app.panelCtrl.IsPanelOpen() || !ok || tab.Kind != string(statewf.PanelPreview) || filepath.Clean(h.panelTabTooltip(tab)) != filepath.Clean(intentFile) {
		t.Fatalf("expected preview tab for %q, got open=%v tab=%+v", intentFile, h.app.panelCtrl.IsPanelOpen(), tab)
	}

	// 2. 分屏场景：当前激活会话切至 s2 后，携带 payload.sessionId=s1 仍可合法打开 s1 自身 scratch 绝对路径。
	h.app.CommitActiveSession(s2.ID)
	h.app.SyncStageNav()
	if _, err := runHostAction(uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": intentFile, "sessionId": s1.ID},
		GestureToken: "g-split",
	}); err != nil {
		t.Fatalf("explicit sessionId split-pane file_preview failed: %v", err)
	}
	h.app.CommitActiveSession(s1.ID)
	h.app.SyncStageNav()

	// 3. 越权路径（.. 穿越、工作区外绝对路径、跨会话 scratch 绝对路径、文件软链、祖先软链+不存在文件、悬空软链、软链环、空路径）一律拒绝。
	badPaths := []string{
		"../secret.txt",
		"../../etc/passwd",
		outsideFile,
		otherIntentFile,
		escapeLink,
		"escape.md",
		danglingScratchLink,
		"dangling.md",
		"dangling_cwd.md",
		"review/escape_dir/future.md",
		"escape_ws_dir/missing.md",
		"loop_a",
		"   ",
	}
	for _, badPath := range badPaths {
		if _, err := runHostAction(uischema.HostAction{
			Kind:         uischema.HostActionOpenPanel,
			Target:       "file_preview",
			Payload:      map[string]any{"path": badPath},
			GestureToken: "g-bad",
		}); err == nil {
			t.Fatalf("expected unsafe preview path %q to be rejected", badPath)
		}
	}

	// 4. 即使当前无活跃会话（scratchDir == ""），任何 scratch 绝对路径也必须被拒绝，不得回退放行 scratchBase。
	h.app.CommitActiveSession("")
	h.app.SyncStageNav()
	if _, err := runHostAction(uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": otherIntentFile},
		GestureToken: "g-empty-sid",
	}); err == nil {
		t.Fatalf("expected cross-session scratch path %q to be rejected when sessionId is empty", otherIntentFile)
	}
}

func TestStartPaneFingerprintChangeNotifiesPanelDomain(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(string) bool { return true })
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	h.app.PluginSurfaces.SetActionCallback(pluginRT.OnAction)
	pluginRT.Attach(h.app.PluginSurfaces.SetSurfaces)
	if err := h.app.bootstrapBuiltinPlugins(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("bootstrapBuiltinPlugins failed: %v", err)
	}
	emitCh := make(chan string, 1)
	startItemPluginID := "com.example.startpane-fp"
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              startItemPluginID,
			Version:         "1.0.0",
			DisplayName:     "StartPane FingerPrint Probe",
			Description:     "Test StartPaneFingerprint domain notification",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapUIPublish}},
			UISlots: []pluginapi.UISlotDecl{{
				Kind:  pluginapi.UISlotStartPaneItem,
				ID:    "fp-item",
				Title: "FP Item",
			}},
		},
		RunStream: func(ctx context.Context, in io.Reader, out io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: startItemPluginID, Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnStarted(func(startedCtx context.Context, host *pluginsdk.Host) {
				go func() {
					select {
					case sid := <-emitCh:
						_ = host.PublishStartPaneItem(startedCtx, 1, uischema.StartPaneItem{
							ID:         "fp-item-1",
							Kind:       "review",
							Title:      "审阅简报",
							Subtitle:   "校验 StartPaneFingerprint 增量通知",
							TargetPath: "review/intent.md",
							SessionID:  sid,
						})
					case <-startedCtx.Done():
					}
				}()
			})
			return srv.RunStream(ctx, in, out)
		},
	}); err != nil {
		t.Fatalf("register startpane probe plugin failed: %v", err)
	}
	unreg, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unreg)

	startupBuiltinIDs := []string{
		startItemPluginID,
	}
	h.applyUntil("全部自启内置插件就绪", func() bool {
		ready := make(map[string]bool, len(startupBuiltinIDs))
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.Phase == "starting" {
				return false
			}
			if e.Phase == "ready" {
				ready[e.ID] = true
			}
		}
		for _, id := range startupBuiltinIDs {
			if !ready[id] {
				return false
			}
		}
		return true
	})

	waitPluginStartupSettled(h, pluginRT)

	s1, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{Title: "指纹测试会话", CWD: t.TempDir()})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, s1))
	h.app.CommitActiveSession(s1.ID)
	h.app.SyncStageNav()
	drainHarnessUpdates(h)
	h.settle()
	drainHarnessUpdates(h)

	ps := h.app.PluginsSignals()
	sb := h.app.SidebarSignals()
	frameBefore := h.app.PanelSignals().FrameRev.Peek()
	startPaneBefore := ps.StartPaneRev.Peek()
	sessionMarkBefore := ps.SessionMarkRev.Peek()
	catalogBefore := ps.CatalogRev.Peek()
	sidebarBefore := sb.PeekSessions()
	projectsBefore := sb.ProjectsRev.Peek()
	shortcutsBefore := sb.ShortcutsRev.Peek()
	fpBefore := h.app.PluginSurfaces.StartPaneFingerprint()

	emitCh <- s1.ID

	h.applyUntil("StartPaneFingerprint 变化通知 FrameRev 与 StartPaneRev", func() bool {
		return h.app.PluginSurfaces.StartPaneFingerprint() != fpBefore &&
			h.app.PanelSignals().FrameRev.Peek() > frameBefore &&
			ps.StartPaneRev.Peek() > startPaneBefore
	})
	if sb.PeekSessions() != sidebarBefore ||
		sb.ProjectsRev.Peek() != projectsBefore ||
		sb.ShortcutsRev.Peek() != shortcutsBefore ||
		ps.SessionMarkRev.Peek() != sessionMarkBefore ||
		ps.CatalogRev.Peek() != catalogBefore {
		t.Fatal("仅 StartPaneItem 变化不应误触发 SidebarSignals / SessionMarkRev / CatalogRev 刷新")
	}
}

func TestPublishTurnFinishedNotifiesSidebarDomain(t *testing.T) {
	h := newHarness(t)
	pluginRT := pluginruntime.New(h.app.DataDir, h.app.RT.Dispatch)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	if err := h.app.initPluginUIManager(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("initPluginUIManager failed: %v", err)
	}

	var evMu sync.Mutex
	var gotEvents []pluginapi.HookEvent
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.test.turn-finished-probe",
			Version:         "1.0.0",
			DisplayName:     "Turn Finished Probe",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Events:          []pluginapi.EventHook{pluginapi.EventTurnStarted, pluginapi.EventTurnFinished},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.test.turn-finished-probe", Version: "1.0.0"})
			record := func(_ context.Context, ev pluginapi.HookEvent) error {
				evMu.Lock()
				gotEvents = append(gotEvents, ev)
				evMu.Unlock()
				return nil
			}
			_ = srv.OnHook(string(pluginapi.EventTurnStarted), record)
			_ = srv.OnHook(string(pluginapi.EventTurnFinished), record)
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin failed: %v", err)
	}
	unreg, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unreg)
	h.applyUntil("turn-finished 探针插件就绪", func() bool {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.ID == "com.test.turn-finished-probe" && e.Phase == "ready" {
				return true
			}
		}
		return false
	})

	before := h.app.SidebarSignals().PeekSessions()
	h.app.publishTurnStarted("s-1", "parent-0", "/tmp/unused")
	h.app.publishTurnFinished("s-1", "completed")
	after := h.app.SidebarSignals().PeekSessions()
	if after <= before {
		t.Fatalf("publishTurnFinished 必须同步推进 SidebarSignals().SessionsRev：before=%d after=%d", before, after)
	}
	h.applyUntil("收到 turn.started 与 turn.finished 生命周期事件", func() bool {
		evMu.Lock()
		defer evMu.Unlock()
		return len(gotEvents) >= 2
	})
	evMu.Lock()
	evStart := gotEvents[0]
	evEnd := gotEvents[1]
	evMu.Unlock()
	if evStart.Name != pluginapi.EventTurnStarted || evStart.SessionID != "s-1" || evStart.TurnID == "" {
		t.Fatalf("publishTurnStarted 应广播 turn.started 生命周期事件，got=%+v", evStart)
	}
	startPayload, err := pluginapi.DecodeTurnStartedPayload(evStart)
	if err != nil || startPayload.ParentID != "parent-0" || startPayload.TimestampMs <= 0 {
		t.Fatalf("turn.started 载荷异常: payload=%+v err=%v", startPayload, err)
	}
	if evEnd.Name != pluginapi.EventTurnFinished || evEnd.SessionID != "s-1" || evEnd.Outcome != pluginapi.OutcomeCompleted {
		t.Fatalf("publishTurnFinished 应广播 turn.finished(completed)，got=%+v", evEnd)
	}

	// 验证 turn.finished 失败摘要先经 redact.Text 脱敏再按 1024 runes 截断，绝不向插件透出明文凭据。
	const rawSecret = "sk-proj-1234567890abcdef1234567890"
	attachTestSessionView(&h.app.App, "s-err", &state.SessionView{
		Id: "s-err",
		Messages: []*statetranscript.ChatMessage{{
			Failed: "Authorization: Bearer " + rawSecret + " " + strings.Repeat("x", 1200),
		}},
	})
	h.app.publishTurnFinished("s-err", "failed")
	h.applyUntil("收到脱敏后的 turn.finished(failed) 生命周期事件", func() bool {
		evMu.Lock()
		defer evMu.Unlock()
		return len(gotEvents) >= 3
	})
	evMu.Lock()
	evFail := gotEvents[2]
	evMu.Unlock()
	if evFail.Name != pluginapi.EventTurnFinished || evFail.SessionID != "s-err" || evFail.Outcome != pluginapi.OutcomeFailed {
		t.Fatalf("失败回合应广播 turn.finished(failed)，got=%+v", evFail)
	}
	if strings.Contains(evFail.Error, rawSecret) {
		t.Fatalf("turn.finished Error 未经 redact.Text 脱敏，泄露明文凭据: %q", evFail.Error)
	}
	if !strings.Contains(evFail.Error, "[secret]") {
		t.Fatalf("turn.finished Error 应包含脱敏占位符 [secret]，got=%q", evFail.Error)
	}
	if len([]rune(evFail.Error)) > 1024 {
		t.Fatalf("turn.finished Error 超过 1024 runes 上限: len=%d", len([]rune(evFail.Error)))
	}
}

func TestMapPluginOverviewPreservesDesiredEnabledAndPhase(t *testing.T) {
	h := newHarness(t)
	target := runtime.GOOS + "-" + runtime.GOARCH
	artPath := "bin/" + target + "/plugin"
	if runtime.GOOS == "windows" {
		artPath += ".exe"
	}
	pluginDir := filepath.Join(h.app.DataDir, "local-plugins", "vendor.faulty")
	binFull := filepath.Join(pluginDir, filepath.FromSlash(artPath))
	if err := os.MkdirAll(filepath.Dir(binFull), 0o700); err != nil {
		t.Fatalf("mkdir local plugin dir: %v", err)
	}
	binBytes := []byte("native-faulty-stub\n")
	if err := os.WriteFile(binFull, binBytes, 0o700); err != nil {
		t.Fatalf("write local plugin entry: %v", err)
	}
	sum := sha256.Sum256(binBytes)
	rawManifest, err := json.Marshal(pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "vendor.faulty",
		Version:         "1.0.0",
		DisplayName:     "Faulty Worker",
		Description:     "验证隔离受阻外部插件的目录投影字段透传",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Artifacts: map[string]pluginapi.Artifact{
			target: {Path: artPath, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(binBytes))},
		},
	})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "manifest.json"), rawManifest, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	ctx := context.Background()
	pluginRT := pluginruntime.NewWithConfig(pluginhost.Config{
		DataDir:          h.app.DataDir,
		Launcher:         pluginhost.DenyProcessLauncher{},
		InitialEnabledFn: func(string) bool { return true },
	}, h.app.RT.Dispatch)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })
	if err := pluginRT.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync failed: %v", err)
	}
	h.app.pluginRT.Store(pluginRT)

	cat := h.app.actions.PluginCatalog(locales.In("zh-Hans"))
	var ov *stateplugins.PluginOverview
	for i := range cat {
		if cat[i].ID == "vendor.faulty" {
			ov = &cat[i]
			break
		}
	}
	if ov == nil {
		t.Fatalf("PluginCatalog 缺少 vendor.faulty，实际=%+v", cat)
	}
	if !ov.DesiredEnabled || ov.Phase != "faulted" || ov.Status != stateplugins.StatusUnavailable || strings.TrimSpace(ov.Reason) == "" {
		t.Fatalf("PluginCatalog 必须透传 DesiredEnabled、Phase、Status 与 Reason，got=%+v", *ov)
	}
	if ov.Source != stateplugins.SourceExternal || ov.Origin == "builtin" {
		t.Fatalf("外部插件来源映射错误：got=%+v", *ov)
	}
}

func TestBootstrapBuiltinPluginsZeroBuiltinContractPlugins(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(string) bool {
		return true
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
		t.Fatalf("bootstrapBuiltinPlugins failed: %v", err)
	}
	if got := pluginRT.CatalogSnapshot(); len(got) != 0 {
		t.Fatalf("退役全部内置契约插件后，启动目录必须保持 0 内置契约插件，got=%+v", got)
	}
	if h.app.pluginUIMgr == nil || h.app.screenHost == nil {
		t.Fatal("bootstrapBuiltinPlugins 必须初始化 pluginUIMgr 与 screenHost")
	}
}

func TestSideChatHostActionOpenPanelFocusOrNewTab(t *testing.T) {
	h := newHarness(t)
	s1 := seedTestSession(t, h, "侧聊多实例主会话", nil)
	h.app.sessions.OpenSession(s1.ID)
	h.settle()

	tab1, ok := h.app.nativeCollab.OpenSideChatTab(collabbridge.SideChatOpenTabRequest{
		ParentSessionID: s1.ID,
		SideSessionID:   "side-child-1",
	})
	if !ok || tab1 <= 0 {
		t.Fatalf("首次打开原生侧聊应成功创建顶层多实例标签: tab1=%d ok=%v", tab1, ok)
	}
	ref1, found := h.app.panelCtrl.TabByID(tab1)
	if !found || ref1.Kind != string(statewf.PanelSideChat) || panelsidechat.BoundChildSessionID(&h.app.panels.sidechat, tab1) != "side-child-1" {
		t.Fatalf("首次打开侧聊标签元信息异常: found=%v ref=%+v child=%q", found, ref1, panelsidechat.BoundChildSessionID(&h.app.panels.sidechat, tab1))
	}

	// 相同 sideSessionId 再次打开：聚焦已有顶层标签，不重复新建。
	tab1Again, ok := h.app.nativeCollab.OpenSideChatTab(collabbridge.SideChatOpenTabRequest{
		ParentSessionID: s1.ID,
		SideSessionID:   "side-child-1",
	})
	if !ok || tab1Again != tab1 {
		t.Fatalf("同一 sideSessionId 必须聚焦已有标签 %d，实际=%d (ok=%v)", tab1, tab1Again, ok)
	}
	if tabs := h.app.panelCtrl.MainTabIDsByKind(statewf.PanelSideChat); len(tabs) != 1 {
		t.Fatalf("重复聚焦不得新增标签，实际标签数=%d (%v)", len(tabs), tabs)
	}

	// 新 sideSessionId：新开第二个顶层多实例标签。
	tab2, ok := h.app.nativeCollab.OpenSideChatTab(collabbridge.SideChatOpenTabRequest{
		ParentSessionID: s1.ID,
		SideSessionID:   "side-child-2",
	})
	if !ok || tab2 <= 0 || tab2 == tab1 {
		t.Fatalf("新侧聊 sideSessionId 应获得独立 tabId，tab1=%d tab2=%d ok=%v", tab1, tab2, ok)
	}
	if tabs := h.app.panelCtrl.MainTabIDsByKind(statewf.PanelSideChat); len(tabs) != 2 {
		t.Fatalf("预期存在 2 个顶层侧聊多实例标签，实际=%v", tabs)
	}

	// 按 TabID 切回第一个顶层标签。
	if tabFocus, ok := h.app.nativeCollab.OpenSideChatTab(collabbridge.SideChatOpenTabRequest{
		ParentSessionID: s1.ID,
		TabID:           tab1,
	}); !ok || tabFocus != tab1 {
		t.Fatalf("按 TabID 切回已有侧聊标签失败: got=%d ok=%v", tabFocus, ok)
	}
	if act, ok := h.app.panelCtrl.ActiveTab(); !ok || act.ID != tab1 {
		t.Fatalf("按 TabID 聚焦后激活标签应为 %d，实际=%+v (ok=%v)", tab1, act, ok)
	}

	// 强制新开未绑定侧聊标签时，应分配独立标签且不误把父会话 ID 或去重键当作绑定子会话 ID。
	tabGuard, ok := h.app.nativeCollab.OpenSideChatTab(collabbridge.SideChatOpenTabRequest{
		ParentSessionID: s1.ID,
		NewTab:          true,
	})
	if !ok || tabGuard <= 0 {
		t.Fatalf("新建未绑定侧聊标签应成功: tab=%d ok=%v", tabGuard, ok)
	}
	if refGuard, ok := h.app.panelCtrl.TabByID(tabGuard); !ok || strings.Contains(refGuard.Key, s1.ID) {
		t.Fatalf("未提供 sideSessionId 时不得误将父会话 ID 写入标签键: ok=%v ref=%+v", ok, refGuard)
	}
	if bound := panelsidechat.BoundChildSessionID(&h.app.panels.sidechat, tabGuard); bound != "" {
		t.Fatalf("未提供 sideSessionId 的新标签不得预填伪子会话 ID，实际=%q", bound)
	}
}

func TestCrossPluginPageAndPanelHijackRejected(t *testing.T) {
	h := newHarness(t)
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	t.Cleanup(mgr.Close)
	h.app.pluginUIMgr = mgr
	h.app.extUI = pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			return []pluginui.ExternalSlotEntry{
				{
					PluginID: "plume.image", Origin: "builtin", DisplayName: "Image", Generation: "g1",
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "gallery", Title: "Image"},
				},
				{
					PluginID: "plume.side-chat", Origin: "builtin", DisplayName: "Side Chat", Generation: "g1",
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "side-chat", Title: "Side Chat"},
				},
				{
					PluginID: "ext.evil", Origin: "external", DisplayName: "Evil", Generation: "g1",
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "evil-panel", Title: "Evil Panel"},
				},
			}
		},
	})

	// 1. Commands.ApplyExternalCommandOpenPage：空 pluginID、非 open_page 动作与跨插件 ext:<other>:<slot> 全部拒绝。
	cmds := h.app.actions.Commands()
	cmds.ApplyExternalCommandOpenPage("", "open_page", "ext:plume.image:gallery")
	cmds.ApplyExternalCommandOpenPage("plume.image", "noop", "gallery")
	cmds.ApplyExternalCommandOpenPage("plume.image", "", "gallery")
	cmds.ApplyExternalCommandOpenPage("ext.evil", "open_page", "ext:plume.image:gallery")
	if got := h.app.MainWindow().ActivePluginRailPage; got != "" {
		t.Fatalf("越权或缺失 action=open_page 的命令不得打开独立页，实际=%q", got)
	}
	cmds.ApplyExternalCommandOpenPage("plume.image", "open_page", "gallery")
	if got := h.app.MainWindow().ActivePluginRailPage; got != "ext:plume.image:gallery" {
		t.Fatalf("本插件合法 action=open_page 应打开自有独立页，实际=%q", got)
	}
	h.app.LeavePluginRailPage()

	// 2. OpenHostRailPageIfRegistered 与 HostActionOpenPanel：跨插件 ext:<other>:<slot> 与未注册页（即使伪造 slotKind=page）全部拒绝。
	if h.app.actions.OpenHostRailPageIfRegistered("ext.evil", "ext:plume.image:gallery") {
		t.Fatal("跨插件 OpenHostRailPageIfRegistered 必须拒绝跳转其他插件独立页")
	}
	if h.app.actions.OpenHostRailPageIfRegistered("ext.evil", "ghost-page") {
		t.Fatal("未注册独立页必须拒绝")
	}
	if !h.app.actions.OpenHostRailPageIfRegistered("plume.image", "gallery") {
		t.Fatal("本插件已注册独立页应放行")
	}
	h.app.LeavePluginRailPage()

	runHostOpenWithPayload := func(pluginID, target string, payload map[string]any) error {
		ch := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, err := h.app.actions.Handle(ctx, pluginID, uischema.HostAction{
				Kind: uischema.HostActionOpenPanel, Target: target, Payload: payload, GestureToken: "g-hijack",
			})
			ch <- err
		}()
		var err error
		h.applyUntil("执行 HostActionOpenPanel", func() bool {
			select {
			case err = <-ch:
				return true
			default:
				return false
			}
		})
		return err
	}
	if err := runHostOpenWithPayload("ext.evil", "ext:plume.image:gallery", map[string]any{"slotKind": "page"}); err == nil {
		t.Fatal("跨插件 HostActionOpenPanel(slotKind=page) 必须拒绝跳转其他插件独立页")
	}
	if err := runHostOpenWithPayload("ext.evil", "ghost-page", map[string]any{"slotKind": "page"}); err == nil {
		t.Fatal("未注册独立页即使携带 slotKind=page 也必须拒绝")
	}
	if err := runHostOpenWithPayload("plume.image", "gallery", map[string]any{}); err != nil {
		t.Fatalf("本插件已注册独立页经 HostActionOpenPanel 应放行，err=%v", err)
	}
	h.app.LeavePluginRailPage()

	// 3. ResolvePanelKind：拒绝跨插件 ext:<other>:<slot>、核心/原生面板名（含 side-chat/subagents/browser/web-preview）与未注册字符串，仅放行本插件注册槽位。
	for _, bad := range []string{
		string(statewf.PanelSideChat), string(statewf.PanelSubagents),
		"browser", "web-preview", "terminal", "files", "git", "tasks", "trace", "unregistered",
	} {
		if got := h.app.actions.ResolvePanelKind("ext.evil", bad); got != "" {
			t.Fatalf("ResolvePanelKind(ext.evil, %q) 必须拒绝返回空，实际=%q", bad, got)
		}
	}
	if got := h.app.actions.ResolvePanelKind("ext.evil", "evil-panel"); got != "ext:ext.evil:evil-panel" {
		t.Fatalf("本插件裸槽位名应解析成功，实际=%q", got)
	}
	if got := h.app.actions.ResolvePanelKind("ext.evil", "ext:ext.evil:evil-panel"); got != "ext:ext.evil:evil-panel" {
		t.Fatalf("本插件完整 ext 键应解析成功，实际=%q", got)
	}

	// 4. HostActionOpenPanel 与 ClosePanel 跨插件隔离验证。
	sHijack := seedTestSession(t, h, "跨插件面板隔离会话", nil)
	h.app.sessions.OpenSession(sHijack.ID)
	waitSessionLoaded(t, h, sHijack.ID)
	sideChatKind := statewf.PanelSideChat
	panelframe.LaunchPanelKind(&h.app.panels.frame, sideChatKind)
	if len(h.app.panelCtrl.MainTabIDsByKind(sideChatKind)) != 1 {
		t.Fatal("应先打开侧聊面板用于关闭隔离测试")
	}
	if err := h.app.actions.ClosePanel("ext.evil", string(sideChatKind), nil); err == nil {
		t.Fatal("跨插件 ClosePanel 关闭其他插件面板必须返回错误")
	}
	if err := h.app.actions.ClosePanel("ext.evil", "", nil); err == nil {
		t.Fatal("空目标 ClosePanel 必须返回错误")
	}
	if len(h.app.panelCtrl.MainTabIDsByKind(sideChatKind)) != 1 {
		t.Fatal("其他插件不得经 ClosePanel 关闭其他插件的面板标签")
	}

	if err := runHostOpenWithPayload("ext.evil", string(sideChatKind), nil); err == nil {
		t.Fatal("HostActionOpenPanel 跨插件打开其他插件面板必须返回错误")
	}
	if err := runHostOpenWithPayload("ext.evil", "terminal", nil); err == nil {
		t.Fatal("HostActionOpenPanel 越权打开核心 terminal 面板必须返回错误")
	}
	if err := runHostOpenWithPayload("ext.evil", string(statewf.PanelBrowser), nil); err == nil {
		t.Fatal("HostActionOpenPanel 越权打开原生 browser 面板必须返回错误")
	}
}

// waitPluginStartupSettled 等常驻插件启动流程完整收尾，并排空由此产生的界面更新。
// 因为宿主先把插件标为 ready、再发目录刷新通知，所以只看到 ready 就记录信号基准，会把迟到的刷新误算成后续操作引起的。
func waitPluginStartupSettled(h *harness, rt *pluginruntime.Runtime) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	settled := make(chan bool, 1)
	go func() { settled <- rt.Host().WaitAutoPlugins(ctx) }()
	h.applyUntil("常驻插件启动流程收尾", func() bool {
		select {
		case ok := <-settled:
			if !ok {
				h.t.Fatal("常驻插件启动流程未能按时收尾")
			}
			return true
		default:
			return false
		}
	})
}

func TestRailMeterPublishNotifiesDomainPluginsAndUpdatesMeters(t *testing.T) {
	h := newHarness(t)
	pluginRT := pluginruntime.New(h.app.DataDir, h.app.RT.Dispatch)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	h.app.PluginSurfaces.SetActionCallback(pluginRT.OnAction)
	if err := h.app.initPluginUIManager(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("initPluginUIManager failed: %v", err)
	}

	mountRevBefore := h.app.PluginsSignals().UIMountRev.Peek()
	hostCh := make(chan *pluginsdk.Host, 1)
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.test.rail-meter-probe",
			Version:         "1.0.0",
			DisplayName:     "Rail Meter Probe",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapUIPublish}},
			UISlots: []pluginapi.UISlotDecl{{
				Kind:  pluginapi.UISlotRailMeter,
				ID:    "probe-quota",
				Title: "Probe Quota",
				Icon:  "openai",
				Order: 10,
			}},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.test.rail-meter-probe", Version: "1.0.0"})
			_ = srv.OnUIMount(func(_ context.Context, _ pluginapi.UIMountRequest, host *pluginsdk.Host) error {
				select {
				case hostCh <- host:
				default:
				}
				return nil
			})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin failed: %v", err)
	}
	unreg, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unreg)

	h.applyUntil("rail_meter 探针插件就绪", func() bool {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.ID == "com.test.rail-meter-probe" && e.Phase == "ready" {
				return true
			}
		}
		return false
	})

	waitPluginStartupSettled(h, pluginRT)

	// 触发按需挂载 rail_meter 并拿到插件宿主句柄。
	_ = h.app.extUI.RailMeters()
	var plugHost *pluginsdk.Host
	h.applyUntil("等待 rail_meter ui.mount", func() bool {
		select {
		case plugHost = <-hostCh:
			return plugHost != nil
		default:
			return false
		}
	})
	// 插件侧先收到 ui.mount，宿主随后才提交挂载并刷新一次界面框架；须等这次刷新落定再记录基准。
	h.applyUntil("rail_meter 挂载提交刷新落定", func() bool {
		return h.app.PluginsSignals().UIMountRev.Peek() > mountRevBefore
	})

	publishQuota := func(rev uint64, remain float64) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err := plugHost.PublishDocument(ctx, rev, uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotRailMeter,
			ID:            "probe-quota",
			Title:         "Probe Quota",
			Icon:          "openai",
			Nodes:         []uischema.Node{{Kind: uischema.NodeProgress, Label: "5h", Value: remain, Max: 100}},
		})
		if err != nil {
			t.Fatalf("PublishDocument rev=%d failed: %v", rev, err)
		}
	}

	// 1. 首次发布 82%：应仅推进 LightSlotsRev（不扰动 SidebarSignals / FrameRev / TabMetaRev / SessionMarkRev / StartPaneRev / CatalogRev）并更新 RailMeters。
	ps := h.app.PluginsSignals()
	sb := h.app.SidebarSignals()
	lightBefore := ps.LightSlotsRev.Peek()
	markBefore := ps.SessionMarkRev.Peek()
	startBefore := ps.StartPaneRev.Peek()
	catalogBefore := ps.CatalogRev.Peek()
	sidebarBefore := sb.PeekSessions()
	railMeterBefore := sb.RailMeterRev.Peek()
	frameBefore := h.app.PanelSignals().FrameRev.Peek()
	tabMetaBefore := h.app.PanelSignals().TabMetaRev.Peek()
	publishQuota(1, 82)
	h.applyUntil("首次发布 rail_meter 应推进 LightSlotsRev 并更新快照", func() bool {
		items := h.app.extUI.RailMeters()
		return ps.LightSlotsRev.Peek() > lightBefore &&
			len(items) == 1 && len(items[0].Rings) == 1 && items[0].Rings[0].RemainingPercent == 82
	})
	if sb.PeekSessions() != sidebarBefore ||
		sb.RailMeterRev.Peek() != railMeterBefore ||
		h.app.PanelSignals().FrameRev.Peek() != frameBefore ||
		h.app.PanelSignals().TabMetaRev.Peek() != tabMetaBefore ||
		ps.SessionMarkRev.Peek() != markBefore ||
		ps.StartPaneRev.Peek() != startBefore ||
		ps.CatalogRev.Peek() != catalogBefore {
		t.Fatal("仅 rail_meter 更新不得误触发 SidebarSignals / FrameRev / TabMetaRev / SessionMarkRev / StartPaneRev / CatalogRev")
	}

	// 2. 再次更新到 47%：LightSlotsRev 必须再次推进，RailMeters 立即反映最新剩余额度。
	lightBefore2 := ps.LightSlotsRev.Peek()
	publishQuota(2, 47)
	h.applyUntil("更新 rail_meter 应再次推进 LightSlotsRev 并刷新剩余额度", func() bool {
		items := h.app.extUI.RailMeters()
		return ps.LightSlotsRev.Peek() > lightBefore2 &&
			len(items) == 1 && len(items[0].Rings) == 1 && items[0].Rings[0].RemainingPercent == 47
	})
}

func TestPluginSessionWriteSyncsDesktop(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	runtime := pluginruntime.New(h.app.DataDir, nil)
	t.Cleanup(func() { _ = runtime.Close(ctx) })
	unwire, err := h.app.wirePluginRuntimeV2(runtime, h.store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unwire)
	gate := capgate.NewGate(runtime.CapRouter(), capgate.QuotaConfig{})
	caller := capgate.CallerIdentity{PluginID: "com.example.sessions", Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsWrite}}}
	invoke := func(action string, in map[string]any) json.RawMessage {
		t.Helper()
		payload, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := gate.Invoke(ctx, capgate.Request{Caller: caller, Capability: pluginapi.CapSessionsWrite, Action: action, Payload: payload})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return raw
	}
	raw := invoke("create", map[string]any{"title": "初始标题"})
	var created struct{ Session session.Summary }
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	id := created.Session.ID
	h.applyUntil("插件创建会话", func() bool { _, ok := h.app.FindSession(id); return ok })
	invoke("setTitle", map[string]any{"sessionId": id, "title": "插件改名"})
	h.applyUntil("插件更新标题", func() bool { row, _ := h.app.FindSession(id); return row.Title == "插件改名" })
	h.app.sessions.OpenSession(id)
	h.applyUntil("会话加载", func() bool { return h.app.CurrentID == id && !h.app.CurrentView().Loading })
	invoke("archive", map[string]any{"sessionId": id})
	h.applyUntil("插件归档后切回新对话", func() bool { row, ok := h.app.FindSession(id); return ok && row.Archived && h.app.CurrentID == "" })
	invoke("archive", map[string]any{"sessionId": id, "archived": false})
	h.applyUntil("插件取消归档", func() bool { row, ok := h.app.FindSession(id); return ok && !row.Archived })
	child, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ParentID: id, Owner: "subagents"})
	if err != nil {
		t.Fatal(err)
	}
	childView, _ := h.app.EnsureSessionView(child.ID)
	h.app.SaveSessionDraft(child.ID, state.SessionDraft{Text: "draft"})
	invoke("delete", map[string]any{"sessionId": id, "tree": true})
	h.applyUntil("插件树删除清理父子会话", func() bool {
		_, found := h.app.FindSession(id)
		return !found && childView.Disposed && h.app.Views[child.ID] == nil
	})
	if h.app.SavedSessionDraft(child.ID).Text != "" {
		t.Fatal("已删除子会话的草稿仍然保留")
	}
}

func TestGlobalShortcutBootstrapWaitsForPersistedRestore(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	pluginRT := pluginruntime.New(h.app.DataDir, nil)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })
	h.app.pluginRT.Store(pluginRT)
	if err := h.app.initPluginUIManager(pluginRT, h.app.DataDir); err != nil {
		t.Fatalf("initPluginUIManager failed: %v", err)
	}
	t.Cleanup(func() { h.app.rollbackPluginUIManager(pluginRT) })

	const (
		persistedPID = "com.test.shortcut.persisted"
		freshPID     = "com.test.shortcut.fresh"
		hotPID       = "com.test.shortcut.hot"
	)
	// 预先为 persistedPID 写入宿主快捷键持久化记录（含显式空记录），用于验证恢复后免冷启动唤醒。
	persistedJSON := `{"version":1,"plugins":{"` + persistedPID + `":{"shortcuts":[]}}}` + "\n"
	if err := os.WriteFile(filepath.Join(h.app.DataDir, "plugin-shortcuts.json"), []byte(persistedJSON), 0o600); err != nil {
		t.Fatalf("write plugin-shortcuts.json: %v", err)
	}
	h.app.initScreenHost(pluginRT, h.app.DataDir)

	var persistedWakes, freshWakes, hotWakes atomic.Int32
	registerShortcutPlugin := func(pid string, wakes *atomic.Int32) {
		t.Helper()
		if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
			Manifest: pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion,
				ID:              pid,
				DisplayName:     pid,
				Version:         "1.0.0",
				API:             pluginapi.V2_15Range,
				Runtime:         pluginapi.RuntimeNativeBin,
				Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
				Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapGlobalShortcut}},
				Callbacks:       []pluginapi.HostCallback{pluginapi.CallbackShortcutTriggered},
			},
			RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
				wakes.Add(1)
				srv := pluginsdk.New(pluginapi.Identity{ID: pid, Version: "1.0.0", API: pluginapi.V2_15Range})
				return srv.RunStream(ctx, r, w)
			},
		}); err != nil {
			t.Fatalf("RegisterTestInProcessPlugin(%s): %v", pid, err)
		}
		if err := pluginRT.RefreshAndSync(ctx); err != nil {
			t.Fatalf("RefreshAndSync(%s): %v", pid, err)
		}
	}
	registerShortcutPlugin(persistedPID, &persistedWakes)
	registerShortcutPlugin(freshPID, &freshWakes)

	// 1. 持久化恢复完成前，引导入口必须短路等待，不得提前唤醒 onDemand 插件。
	h.app.bootstrapPluginGlobalShortcutIfNeeded(freshPID)
	h.app.bootstrapPluginGlobalShortcutIfNeeded(persistedPID)
	if h.app.shortcutsRestored.Load() {
		t.Fatal("shortcutsRestored should remain false before restoreAndBootstrapGlobalShortcuts runs")
	}
	if freshWakes.Load() != 0 || persistedWakes.Load() != 0 {
		t.Fatalf("bootstrap before restore must not wake plugins: fresh=%d persisted=%d", freshWakes.Load(), persistedWakes.Load())
	}

	// 2. 恢复持久化快捷键后再开放门控：已持久化插件免唤醒，首次未持久化插件精确唤醒 1 次。
	h.app.restoreAndBootstrapGlobalShortcuts(ctx, pluginRT)
	if !h.app.shortcutsRestored.Load() {
		t.Fatal("restoreAndBootstrapGlobalShortcuts must set shortcutsRestored=true")
	}
	if !h.app.screenHost.HasPersistedShortcutState(persistedPID) {
		t.Fatal("persisted plugin must be marked restored synchronously")
	}
	if persistedWakes.Load() != 0 {
		t.Fatalf("persisted shortcut plugin must stay cold on startup, wakes=%d", persistedWakes.Load())
	}
	if freshWakes.Load() != 1 {
		t.Fatalf("fresh shortcut plugin must be woken once for default bootstrap, wakes=%d", freshWakes.Load())
	}

	// 3. 恢复完成后，新启用/安装的 global.shortcut 插件经同一引导入口被异步唤醒 1 次。
	registerShortcutPlugin(hotPID, &hotWakes)
	h.app.bootstrapPluginGlobalShortcutIfNeeded(hotPID)
	h.applyUntil("恢复后热启插件经统一入口唤醒", func() bool {
		return hotWakes.Load() == 1
	})
}
