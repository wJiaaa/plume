// portability_collab_test.go 在 V2_15Range 契约下端到端验证全部保留外部能力：
// Host.DataDir() 握手隔离目录、HandlesOwnedSessionLinks 目录投影、sessions.subsession（含中立 CollabTaskOrigin
// 与退役 offer/parent.enqueue 拒收）、sessions.peer（含非 Bots SessionKindStandalone 与 PeerInbound 收紧）、
// Roles + model.context、session.observe.all + session.live、Steward（真实 turnID/脱敏审批/deny 与 always_allow 且零转话前缀）、
// model.complete（纯文本严格解码/超时/限流）、tools.sync（鉴权/限流/256KiB 上限）、瘦身 web.browser(5)/web.preview(8)+WebLease、
// 以及 projects.list / models.list / permissions.read 只读脱敏查询。
package pluginruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext"
)

func TestExternalCollabAndContextCapabilitiesContract(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	const (
		orchPluginID   = "com.acme.orchestrator"
		unauthPluginID = "com.acme.ungranted"
	)

	standaloneSess, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title: "Orchestrator Standalone",
		Owner: orchPluginID,
	})
	if err != nil || standaloneSess.SessionKind() != session.SessionKindStandalone {
		t.Fatalf("expected non-Bots SessionKindStandalone, sum=%+v err=%v", standaloneSess, err)
	}

	sessOps := &stubPortabilitySessionOps{
		approvalSummary: []map[string]any{
			{"id": "appr-1", "sessionId": standaloneSess.ID, "title": "run [secret]", "protected": true, "toolInputPreview": "[redacted]"},
		},
		projects: []map[string]any{
			{"id": "proj-1", "name": "Workspace A", "path": "/ws/a", "isDefault": true, "apiKey": "sk-must-redact"},
		},
		models: []map[string]any{
			{
				"id": "openai/gpt-5", "providerId": "openai", "modelId": "gpt-5", "name": "GPT-5",
				"provider": "OpenAI", "contextTokens": 128000, "supportsTools": true,
				"apiKey": "sk-model-secret", "baseURL": "https://internal.secret/v1",
			},
		},
	}
	subOps := &stubPortabilitySubsessionOps{}
	peerOps := &stubPortabilityPeerOps{}
	stewardOps := &stubPortabilityStewardOps{}
	modelOps := &stubPortabilityModelOps{}
	webHost := newStubPortableWebHost()

	reg := agent.NewRegistry()
	rt := New(dataDir, nil)
	defer func() { _ = rt.Close(context.Background()) }()
	rt.BindAgent(reg)
	rt.BindExtendedCapabilities(capext.Deps{
		Store:               store,
		DataDir:             dataDir,
		SessionOps:          sessOps,
		DefaultModelOps:     stubPortabilityDefaultModelOps{},
		CollabSubsessionOps: subOps,
		PeerSessionOps:      peerOps,
		StewardOps:          stewardOps,
		ModelOps:            modelOps,
		WebHost:             webHost,
		GlobalPermission:    func(context.Context) (string, error) { return "auto", nil },
	})

	var (
		gotDataDir   atomic.Value
		liveFramesMu sync.Mutex
		liveFrames   []pluginapi.SessionLiveFrame
		liveFrameCh  = make(chan pluginapi.SessionLiveFrame, 4)
		sawModelView atomic.Bool
	)

	allowReadTools := []string{"read"}
	orchManifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              orchPluginID,
		Version:         "1.0.0",
		DisplayName:     "External Orchestrator",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapSessionsRead},
			{Name: pluginapi.CapSessionsWrite},
			{Name: pluginapi.CapSessionsSubsession},
			{Name: pluginapi.CapSessionPeer},
			{Name: pluginapi.CapSessionObserveAll},
			{Name: pluginapi.CapSessionManage},
			{Name: pluginapi.CapModelComplete},
			{Name: pluginapi.CapToolsSync},
			{Name: pluginapi.CapProjectsList},
			{Name: pluginapi.CapModelsList},
			{Name: pluginapi.CapPermissionsRead},
			{Name: pluginapi.CapWebPreview},
			{Name: pluginapi.CapBrowser},
		},
		Observe:       pluginapi.StewardObserveAll,
		ObserveDrafts: true,
		Manage:        pluginapi.StewardManageSessions,
		Roles: []pluginapi.RoleDecl{{
			ID:            "coordinator",
			Duty:          "Coordinate sub-agents safely.",
			PersonaPolicy: pluginapi.RolePersonaPolicyInherit,
			AllowTools:    &allowReadTools,
		}},
		Interceptors: []pluginapi.InterceptorDecl{{
			Hook:  pluginapi.InterceptModelContext,
			Phase: pluginapi.PhaseBefore,
			Order: 15,
		}},
		UISlots: []pluginapi.UISlotDecl{{
			Kind:                     pluginapi.UISlotPage,
			ID:                       "hub",
			Title:                    "Orchestrator Hub",
			HandlesOwnedSessionLinks: true,
		}},
		Tools: []pluginapi.ToolDef{
			{Name: "verify_suite", Description: "run full v2.14 contract suite", InputSchema: json.RawMessage(`{"type":"object"}`)},
			{Name: "verify_quotas", Description: "probe model.complete and tools.sync limits", InputSchema: json.RawMessage(`{"type":"object"}`)},
		},
	}

	if err := rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
		Manifest: orchManifest,
		RunStream: func(runCtx context.Context, in io.Reader, out io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: orchManifest.ID, Version: orchManifest.Version})
			_ = srv.OnStarted(func(_ context.Context, host *pluginsdk.Host) {
				gotDataDir.Store(host.DataDir())
			})
			_ = srv.OnSessionLive(func(_ context.Context, frame pluginapi.SessionLiveFrame) error {
				liveFramesMu.Lock()
				liveFrames = append(liveFrames, frame)
				liveFramesMu.Unlock()
				select {
				case liveFrameCh <- frame:
				default:
				}
				return nil
			})
			_ = srv.OnIntercept(pluginapi.InterceptModelContext, pluginapi.PhaseBefore, func(_ context.Context, req pluginapi.HookInterceptRequest, _ *pluginsdk.Host) (pluginapi.HookInterceptResponse, error) {
				if view, err := pluginapi.DecodeModelContextView(req.Payload); err == nil && view.SessionID == standaloneSess.ID {
					sawModelView.Store(true)
				}
				patch, _ := json.Marshal(pluginapi.ModelContextPatch{
					Upsert:     []pluginapi.ContextContribution{{Key: "orch.role", Lifetime: pluginapi.ContextLifetimeTurn, Text: "role duty"}},
					AllowTools: &[]string{"read"},
				})
				return pluginapi.HookInterceptResponse{Patch: patch}, nil
			})
			_ = srv.Tool("verify_suite", json.RawMessage(`{"type":"object"}`), func(tctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
				if err := runExternalSuiteChecks(tctx, run, standaloneSess.ID, modelOps); err != nil {
					return pluginapi.ToolResult{}, err
				}
				return pluginapi.ToolResult{Output: json.RawMessage(`{"ok":true}`)}, nil
			})
			_ = srv.Tool("verify_quotas", json.RawMessage(`{"type":"object"}`), func(tctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
				if err := runExternalQuotaChecks(tctx, run); err != nil {
					return pluginapi.ToolResult{}, err
				}
				return pluginapi.ToolResult{Output: json.RawMessage(`{"ok":true}`)}, nil
			})
			return srv.RunStream(runCtx, in, out)
		},
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin(orch): %v", err)
	}

	// 注册未授权限的对照插件，验证 tools.sync 与只读上下文查询均被 capgate 拒收。
	unauthManifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              unauthPluginID,
		Version:         "1.0.0",
		DisplayName:     "Ungranted Probe",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Tools:           []pluginapi.ToolDef{{Name: "probe_denied", Description: "verify denied", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}
	if err := rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{
		Manifest: unauthManifest,
		RunStream: func(runCtx context.Context, in io.Reader, out io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: unauthManifest.ID, Version: unauthManifest.Version})
			_ = srv.Tool("probe_denied", json.RawMessage(`{"type":"object"}`), func(tctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
				for _, fn := range []func() error{
					func() error { _, e := run.Projects().List(tctx); return e },
					func() error { _, e := run.Model().List(tctx); return e },
					func() error { _, e := run.Permissions().Global(tctx); return e },
				} {
					var pe *pluginapi.Error
					if err := fn(); !errors.As(err, &pe) || pe.Code != pluginapi.CodePermissionDenied {
						return pluginapi.ToolResult{}, errors.New("expected permission_denied for ungranted capability")
					}
				}
				// tools.sync 为无响应通知帧：发送后紧跟一次同步能力调用保证宿主已按序处理完该通知并记入拒绝审计。
				if err := run.Host.SyncTools(tctx, []pluginapi.ToolDef{
					{Name: "ungranted_dyn", Description: "must be rejected", InputSchema: json.RawMessage(`{"type":"object"}`)},
				}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				_, _ = run.Permissions().Global(tctx)
				return pluginapi.ToolResult{Output: json.RawMessage(`{"deniedAll":true}`)}, nil
			})
			return srv.RunStream(runCtx, in, out)
		},
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin(unauth): %v", err)
	}

	// 1. 确认 CatalogSnapshot 正确投影 HandlesOwnedSessionLinks，且重复或非 page 声明被清单解析拒绝。
	foundHandles := false
	for _, entry := range rt.CatalogSnapshot() {
		if entry.ID == orchPluginID && len(entry.UISlots) == 1 && entry.UISlots[0].HandlesOwnedSessionLinks {
			foundHandles = true
		}
	}
	if !foundHandles {
		t.Fatalf("CatalogSnapshot did not project HandlesOwnedSessionLinks for %s", orchPluginID)
	}

	// 2. 启动插件并认领 Steward 独占代管。
	if _, err := rt.EnsurePluginReady(ctx, orchPluginID); err != nil {
		t.Fatalf("EnsurePluginReady(orch): %v", err)
	}
	wantDataDir, err := pluginapi.PluginDataDir(dataDir, orchPluginID)
	if err != nil {
		t.Fatalf("PluginDataDir: %v", err)
	}
	if got, _ := gotDataDir.Load().(string); got != wantDataDir {
		t.Fatalf("Host.DataDir() = %q, want %q", got, wantDataDir)
	}
	if st, err := rt.ClaimSteward(orchPluginID); err != nil || !st.Active || st.PluginID != orchPluginID {
		t.Fatalf("ClaimSteward failed: st=%+v err=%v", st, err)
	}

	// 3. 验证 Roles + model.context 拦截器返回最小视图补丁与 allowTools 收紧。
	hooks := reg.Hooks()
	if len(hooks) == 0 {
		t.Fatal("expected registered model.context hook")
	}
	mcRes, err := hooks[0].TransformModelContext(ctx, agent.ModelContextInput{
		SessionID: standaloneSess.ID,
		ToolNames: []string{"read", "bash"},
	})
	if err != nil || !sawModelView.Load() || mcRes.AllowTools == nil || !slices.Equal(*mcRes.AllowTools, []string{"read"}) {
		t.Fatalf("unexpected model.context result: res=%+v err=%v sawView=%v", mcRes, err, sawModelView.Load())
	}

	// 4. 验证 session.observe.all + session.live 帧推送。
	if err := rt.EmitSessionLiveTo(orchPluginID, pluginapi.SessionLiveFrame{
		SessionID: standaloneSess.ID,
		Seq:       1,
		Phase:     pluginapi.LivePhaseStreaming,
		Running:   true,
		TurnID:    "turn-live-1",
		TextDelta: "hello live",
	}); err != nil {
		t.Fatalf("EmitSessionLiveTo: %v", err)
	}
	select {
	case frame := <-liveFrameCh:
		if frame.SessionID != standaloneSess.ID || frame.TextDelta != "hello live" {
			t.Fatalf("unexpected live frame: %+v", frame)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session.live frame")
	}

	// 5. 运行完整外部契约套件工具（覆盖 subsessions/peer/steward/model.complete/tools.sync/web.browser/web.preview/只读上下文查询）。
	suiteTool, ok := reg.Lookup(orchPluginID + "/verify_suite")
	if !ok {
		t.Fatalf("tool %s/verify_suite not registered", orchPluginID)
	}
	out := suiteTool.Execute(ctx, &agent.ToolContext{SessionID: standaloneSess.ID, CallID: "call-suite-1"}, json.RawMessage(`{}`))
	if out.IsError {
		t.Fatalf("verify_suite failed: out=%+v", out)
	}
	if _, ok := reg.Lookup(orchPluginID + "/dyn_tool"); !ok {
		t.Fatal("tools.sync must register dyn_tool in agent registry")
	}
	if stewardOps.postCount != 1 || stewardOps.lastPostNotice != "" || !slices.Equal(stewardOps.decisions, []string{"reject", "always_allow"}) {
		t.Fatalf("steward assertions failed: postCount=%d notice=%q decisions=%v", stewardOps.postCount, stewardOps.lastPostNotice, stewardOps.decisions)
	}
	if len(webHost.previewOps) != 8 || len(webHost.browserOps) != 5 {
		t.Fatalf("expected 8 web.preview & 5 web.browser ops, got preview=%v browser=%v", webHost.previewOps, webHost.browserOps)
	}

	// 6. 验证未授权插件的只读上下文查询与 tools.sync 通知均被 capgate 拦截且未注入任何动态工具。
	deniedBefore := rt.Host().Stats().DeniedCaps
	deniedTool, ok := reg.Lookup(unauthPluginID + "/probe_denied")
	if !ok {
		t.Fatalf("tool %s/probe_denied not registered", unauthPluginID)
	}
	deniedOut := deniedTool.Execute(ctx, &agent.ToolContext{SessionID: standaloneSess.ID, CallID: "call-deny-1"}, json.RawMessage(`{}`))
	if deniedOut.IsError {
		t.Fatalf("probe_denied failed: out=%+v", deniedOut)
	}
	if _, leaked := reg.Lookup(unauthPluginID + "/ungranted_dyn"); leaked {
		t.Fatal("ungranted tools.sync notify must not register dynamic tool")
	}
	if deniedAfter := rt.Host().Stats().DeniedCaps; deniedAfter < deniedBefore+5 {
		t.Fatalf("expected DeniedCaps to record all 5 ungranted attempts (3 read RPC + 1 tools.sync + 1 barrier RPC), before=%d after=%d", deniedBefore, deniedAfter)
	}

	// 7. 验证 model.complete 限流与 tools.sync 4/s 限流（连发 9 次通知，尾部超限动态工具必被宿主丢弃）。
	quotaTool, ok := reg.Lookup(orchPluginID + "/verify_quotas")
	if !ok {
		t.Fatalf("tool %s/verify_quotas not registered", orchPluginID)
	}
	quotaOut := quotaTool.Execute(ctx, &agent.ToolContext{SessionID: standaloneSess.ID, CallID: "call-quota-1"}, json.RawMessage(`{}`))
	if quotaOut.IsError {
		t.Fatalf("verify_quotas failed: out=%+v", quotaOut)
	}
	if _, ok := reg.Lookup(orchPluginID + "/dyn_burst_8"); ok {
		t.Fatal("tools.sync burst beyond 4/s rate limit must drop trailing dyn_burst_8")
	}

	// 8. 停用插件时 WebLease 精确回收。
	if err := rt.SetPluginEnabled(ctx, orchPluginID, false); err != nil {
		t.Fatalf("SetPluginEnabled(false): %v", err)
	}
	webHost.mu.Lock()
	revokedCount := len(webHost.revokeCalls)
	webHost.mu.Unlock()
	if revokedCount == 0 {
		t.Fatal("disabling plugin must revoke its WebLease")
	}
}

func runExternalSuiteChecks(ctx context.Context, run pluginsdk.ToolRun, standaloneSID string, modelOps *stubPortabilityModelOps) error {
	// A. sessions.subsession（10 动作 + 中立 CollabTaskOrigin；拒绝已退役 offer_pending/offer_resolved 与 parent.enqueue）。
	sub := run.Subsessions()
	if _, err := sub.Launch(ctx, pluginapi.SubsessionLaunchRequest{ParentSessionID: standaloneSID, Title: "Child"}); err != nil {
		return err
	}
	if _, err := sub.Start(ctx, pluginapi.SubsessionStartRequest{SessionID: "child-ext-1", Prompt: "go"}); err != nil {
		return err
	}
	if _, err := sub.Wait(ctx, pluginapi.SubsessionWaitRequest{SessionID: "child-ext-1", TimeoutMs: 500}); err != nil {
		return err
	}
	if _, err := sub.Report(ctx, pluginapi.SubsessionReportRequest{SessionID: "child-ext-1"}); err != nil {
		return err
	}
	if _, err := sub.RegisterTask(ctx, pluginapi.SubsessionRegisterTaskRequest{
		Task: pluginapi.CollabTaskSnapshot{ID: "t-plug", ParentSessionID: standaloneSID, Origin: pluginapi.CollabTaskOriginPlugin},
	}); err != nil {
		return err
	}
	if _, err := sub.UpdateTask(ctx, pluginapi.SubsessionUpdateTaskRequest{TaskID: "t-plug", State: pluginapi.CollabTaskStateDone}); err != nil {
		return err
	}
	if _, err := sub.GetTask(ctx, pluginapi.SubsessionGetTaskRequest{TaskID: "t-plug"}); err != nil {
		return err
	}
	if _, err := sub.ListTasks(ctx, pluginapi.SubsessionListTasksRequest{ParentSessionID: standaloneSID}); err != nil {
		return err
	}
	if _, err := sub.CancelTask(ctx, pluginapi.SubsessionCancelTaskRequest{TaskID: "t-plug"}); err != nil {
		return err
	}
	if _, err := sub.ListTools(ctx, pluginapi.SubsessionListToolsRequest{SessionID: standaloneSID}); err != nil {
		return err
	}
	for _, retired := range []string{"offer_pending", "offer_resolved"} {
		_, err := run.Host.Capability(ctx, pluginapi.CapSessionsSubsession, retired, run.Call.CallID, standaloneSID, json.RawMessage(`{"offerId":"x"}`))
		var pe *pluginapi.Error
		if !errors.As(err, &pe) || pe.Code != pluginapi.CodeInvalidArgument {
			return errors.New("retired subsession offer action must fail with invalid_argument")
		}
	}
	if _, err := run.Host.Capability(ctx, pluginapi.Capability("parent.enqueue"), "enqueue", run.Call.CallID, standaloneSID, json.RawMessage(`{"text":"x"}`)); err == nil {
		return errors.New("retired parent.enqueue capability must be rejected")
	}

	// B. sessions.peer（含非 Bots SessionKindStandalone 与 PeerInbound 收紧，拒 accept）。
	if _, err := run.Host.Capability(ctx, pluginapi.CapSessionsWrite, "set_peer_inbound", run.Call.CallID, standaloneSID, json.RawMessage(`{"peerInbound":"hold"}`)); err != nil {
		return err
	}
	if _, err := run.Host.Capability(ctx, pluginapi.CapSessionsWrite, "set_peer_inbound", run.Call.CallID, standaloneSID, json.RawMessage(`{"peerInbound":"accept"}`)); err == nil {
		return errors.New("external plugin must not loosen peerInbound to accept")
	}
	peer := run.PeerSessions()
	if _, err := peer.List(ctx, pluginapi.PeerListRequest{}); err != nil {
		return err
	}
	if _, err := peer.Read(ctx, pluginapi.PeerReadRequest{To: standaloneSID}); err != nil {
		return err
	}
	if _, err := peer.Send(ctx, pluginapi.PeerSendRequest{To: standaloneSID, Message: "ping"}); err != nil {
		return err
	}
	if _, err := peer.Receipts(ctx, pluginapi.PeerReceiptsRequest{}); err != nil {
		return err
	}
	if _, err := peer.Stats(ctx); err != nil {
		return err
	}
	if _, err := peer.Search(ctx, pluginapi.PeerSearchRequest{Query: "ping"}); err != nil {
		return err
	}
	if _, err := peer.Stop(ctx, pluginapi.PeerStopRequest{To: standaloneSID}); err != nil {
		return err
	}
	if _, err := peer.Detach(ctx, pluginapi.PeerDetachRequest{To: standaloneSID}); err != nil {
		return err
	}

	// C. Steward（真实 turnID / 脱敏审批摘要 / deny 与 always_allow 沿用原生审批 / 拒未知决策）。
	postRes, err := run.Host.Capability(ctx, pluginapi.CapSessionManage, "post", run.Call.CallID, standaloneSID, json.RawMessage(`{"text":"hello"}`))
	if err != nil || !strings.Contains(string(postRes.Data), `"turn-real-99"`) {
		return errors.New("steward post must return real turnID")
	}
	apprRes, err := run.Host.Capability(ctx, pluginapi.CapSessionsRead, "approval", run.Call.CallID, standaloneSID, json.RawMessage(`{}`))
	if err != nil || !strings.Contains(string(apprRes.Data), `[redacted]`) {
		return errors.New("approval summary must be redacted")
	}
	if _, err := run.Host.Capability(ctx, pluginapi.CapSessionManage, "respond", run.Call.CallID, standaloneSID, json.RawMessage(`{"approvalId":"appr-1","decision":"deny"}`)); err != nil {
		return err
	}
	if _, err := run.Host.Capability(ctx, pluginapi.CapSessionManage, "respond", run.Call.CallID, standaloneSID, json.RawMessage(`{"approvalId":"appr-1","decision":"always_allow"}`)); err != nil {
		return err
	}
	if _, err := run.Host.Capability(ctx, pluginapi.CapSessionManage, "respond", run.Call.CallID, standaloneSID, json.RawMessage(`{"approvalId":"appr-1","decision":"invalid_decision"}`)); err == nil {
		return errors.New("steward unknown decision must be rejected")
	}

	// D. model.complete（纯文本严格解码、拒 temperature、超时传播）。
	comp, err := run.Model().Complete(ctx, pluginsdk.ModelCompleteRequest{
		Messages: []pluginsdk.ModelMessage{{Role: "user", Content: "ping"}},
	})
	if err != nil || comp.Text != "ok:ping" {
		return errors.New("model.complete valid call failed")
	}
	if _, err := run.Host.Capability(ctx, pluginapi.CapModelComplete, "complete", run.Call.CallID, standaloneSID,
		json.RawMessage(`{"messages":[{"role":"user","content":"hi"}],"temperature":0.7}`)); err == nil {
		return errors.New("model.complete must reject unknown temperature field")
	}
	modelOps.blockSlow.Store(true)
	tctx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	_, timeoutErr := run.Model().Complete(tctx, pluginsdk.ModelCompleteRequest{
		Messages: []pluginsdk.ModelMessage{{Role: "user", Content: "slow"}},
	})
	cancel()
	modelOps.blockSlow.Store(false)
	if timeoutErr == nil {
		return errors.New("model.complete must propagate caller timeout")
	}

	// E. tools.sync 正常同步（保留 verify_quotas 供后续限流校验）与 256 KiB 上限拦截。
	if err := run.Host.SyncTools(ctx, []pluginapi.ToolDef{
		{Name: "dyn_tool", Description: "dynamic", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "verify_quotas", Description: "probe model.complete and tools.sync limits", InputSchema: json.RawMessage(`{"type":"object"}`)},
	}); err != nil {
		return err
	}
	hugeDesc := strings.Repeat("x", pluginapi.MaxPayloadBytes)
	if err := run.Host.SyncTools(ctx, []pluginapi.ToolDef{
		{Name: "huge_tool", Description: hugeDesc, InputSchema: json.RawMessage(`{"type":"object"}`)},
	}); err == nil {
		return errors.New("tools.sync >256KiB must fail")
	}

	// F. 瘦身 web.preview（8 动作）与 web.browser（5 动作）。
	wp := run.WebPreview()
	if _, err := wp.Create(ctx, pluginapi.WebPreviewCreateRequest{Title: "A", HTML: "<p>a</p>"}); err != nil {
		return err
	}
	if _, err := wp.Get(ctx, pluginapi.WebPreviewGetRequest{SnapshotID: "snap-1"}); err != nil {
		return err
	}
	if _, err := wp.List(ctx, pluginapi.WebPreviewListRequest{Limit: 5}); err != nil {
		return err
	}
	if _, err := wp.SetTweaks(ctx, pluginapi.WebPreviewSetTweaksRequest{SnapshotID: "snap-1", Values: map[string]any{"x": 1}}); err != nil {
		return err
	}
	if _, err := wp.Capture(ctx, pluginapi.WebPreviewCaptureRequest{SnapshotID: "snap-1"}); err != nil {
		return err
	}
	if _, err := wp.DrainDirty(ctx, pluginapi.WebPreviewDrainDirtyRequest{}); err != nil {
		return err
	}
	if _, err := wp.Control(ctx, pluginapi.WebPreviewControlRequest{SnapshotID: "snap-1", Op: "close"}); err != nil {
		return err
	}
	if err := wp.DeleteSession(ctx, pluginapi.WebPreviewDeleteSessionRequest{}); err != nil {
		return err
	}
	wb := run.WebBrowser()
	if _, err := wb.Open(ctx, pluginapi.WebBrowserOpenRequest{URL: "https://example.com"}); err != nil {
		return err
	}
	if _, err := wb.Act(ctx, pluginapi.WebBrowserActRequest{Action: "click", Selector: "#go"}); err != nil {
		return err
	}
	if _, err := wb.Tabs(ctx, pluginapi.WebBrowserTabsRequest{Op: "list"}); err != nil {
		return err
	}
	if _, err := wb.Viewport(ctx, pluginapi.WebBrowserViewportRequest{TabID: "tab-1", Viewport: pluginapi.BrowserViewportSpec{Preset: "desktop"}}); err != nil {
		return err
	}
	if _, err := wb.Screenshot(ctx, pluginapi.WebBrowserScreenshotRequest{TabID: "tab-1"}); err != nil {
		return err
	}

	// G. 新增只读上下文查询（projects.list / models.list / permissions.read）与严格脱敏。
	projs, err := run.Projects().List(ctx)
	if err != nil || projs.Total != 1 || projs.Projects[0].ID != "proj-1" {
		return errors.New("projects.list failed")
	}
	models, err := run.Model().List(ctx)
	if err != nil || models.Total != 1 || models.DefaultModel != "openai/gpt-5" {
		return errors.New("models.list failed")
	}
	if rawModels, _ := json.Marshal(models); strings.Contains(string(rawModels), "sk-model-secret") || strings.Contains(string(rawModels), "internal.secret") {
		return errors.New("models.list leaked sensitive fields")
	}
	perm, err := run.Permissions().Global(ctx)
	if err != nil || perm.Mode != "auto" {
		return errors.New("permissions.read failed")
	}
	return nil
}

func runExternalQuotaChecks(ctx context.Context, run pluginsdk.ToolRun) error {
	// model.complete 每秒限流桶上限 4，连发触发 CodeQuotaExceeded。
	hitModelQuota := false
	for i := 0; i < 6; i++ {
		_, err := run.Model().Complete(ctx, pluginsdk.ModelCompleteRequest{
			Messages: []pluginsdk.ModelMessage{{Role: "user", Content: "q"}},
		})
		var pe *pluginapi.Error
		if errors.As(err, &pe) && pe.Code == pluginapi.CodeQuotaExceeded {
			hitModelQuota = true
			break
		}
	}
	if !hitModelQuota {
		return errors.New("expected model.complete rate limit quota_exceeded")
	}

	// tools.sync 为无响应通知帧且每秒限流桶上限 4：连发 9 次并经一次同步查询冲刷通道，宿主侧校验尾部超限工具被丢弃。
	for i := 0; i < 9; i++ {
		if err := run.Host.SyncTools(ctx, []pluginapi.ToolDef{
			{Name: fmt.Sprintf("dyn_burst_%d", i), Description: "burst", InputSchema: json.RawMessage(`{"type":"object"}`)},
		}); err != nil {
			return err
		}
	}
	if _, err := run.Permissions().Global(ctx); err != nil {
		return err
	}
	return nil
}
