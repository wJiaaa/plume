// plugin_session_status_obs_test.go 验证强类型 session.live 实时帧推送（审批计数、工具与 callId 校正、
// session.observe 作用域与草稿流权限隔离、新就绪插件定向初态补发与 session_mark 侧栏信号驱动）。
package shell

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	pluginruntime "plume/internal/plugin/runtime"
)

func makeShellObserverStream(
	frames chan<- pluginapi.SessionLiveFrame,
	publishCh <-chan uischema.Document,
	starts *atomic.Int32,
) func(context.Context, io.Reader, io.Writer) error {
	return func(_ context.Context, in io.Reader, out io.Writer) error {
		if starts != nil {
			starts.Add(1)
		}
		okTrue := true
		br := bufio.NewReader(in)
		for {
			env, err := pluginapi.ReadFrame(br)
			if err != nil {
				return err
			}
			switch env.Op {
			case pluginapi.OpHello:
				req, derr := pluginapi.DecodeHelloRequest(env.Body)
				if derr != nil {
					return derr
				}
				resp, _ := json.Marshal(pluginapi.HelloResponse{
					PluginID:       req.PluginID,
					PluginVersion:  req.PluginVersion,
					ManifestSHA256: req.ManifestSHA256,
					Selected:       pluginapi.Version{Major: 2, Minor: 15},
					Nonce:          req.Nonce,
					Concurrency:    req.Concurrency,
				})
				if werr := pluginapi.WriteFrame(out, pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: resp,
				}); werr != nil {
					return werr
				}
				if publishCh != nil {
					select {
					case doc := <-publishCh:
						docRaw, _ := json.Marshal(doc)
						pubRaw, _ := json.Marshal(pluginapi.UIPublishBody{
							SurfaceID: "session:sess-mark:row",
							SlotID:    string(pluginapi.UISlotSessionMark),
							Revision:  1,
							Document:  docRaw,
						})
						_ = pluginapi.WriteFrame(out, pluginapi.Envelope{
							V: pluginapi.ProtocolVersion, Kind: pluginapi.KindNotify, Op: pluginapi.OpUIPublish, Body: pubRaw,
						})
					default:
					}
				}
			case pluginapi.OpPing:
				if werr := pluginapi.WriteFrame(out, pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: json.RawMessage(`{}`),
				}); werr != nil {
					return werr
				}
			case pluginapi.OpShutdown:
				_ = pluginapi.WriteFrame(out, pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: json.RawMessage(`{}`),
				})
				return nil
			case pluginapi.OpSessionLive:
				if frame, derr := pluginapi.DecodeSessionLiveFrame(env.Body); derr == nil && frames != nil {
					frames <- frame
				}
			}
		}
	}
}

func registerShellObserverPlugin(
	t *testing.T,
	rt *pluginruntime.Runtime,
	id string,
	mode pluginapi.ActivationMode,
	obs pluginapi.SessionObserveScope,
	observeDrafts bool,
	ch chan pluginapi.SessionLiveFrame,
	publishCh chan uischema.Document,
	starts *atomic.Int32,
) {
	t.Helper()
	var caps []pluginapi.CapabilityGrant
	switch obs {
	case pluginapi.SessionObserveAll:
		scope := "all"
		if observeDrafts {
			scope = "all-drafts"
		}
		caps = append(caps, pluginapi.CapabilityGrant{Name: pluginapi.CapSessionObserve, Scope: scope})
	case pluginapi.SessionObserveOwned:
		scope := "owned"
		if observeDrafts {
			scope = "owned-drafts"
		}
		caps = append(caps, pluginapi.CapabilityGrant{Name: pluginapi.CapSessionObserve, Scope: scope})
	}
	if observeDrafts {
		caps = append(caps, pluginapi.CapabilityGrant{Name: pluginapi.CapSessionsRead})
	}
	if publishCh != nil {
		caps = append(caps, pluginapi.CapabilityGrant{Name: pluginapi.CapUIPublish})
	}
	if err := rt.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              id,
			Version:         "1.0.0",
			DisplayName:     id,
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: mode},
			Capabilities:    caps,
		},
		RunStream: makeShellObserverStream(ch, publishCh, starts),
	}); err != nil {
		t.Fatalf("register observer plugin %s: %v", id, err)
	}
}

func drainDispatches(updates <-chan func()) {
	for {
		select {
		case fn := <-updates:
			if fn != nil {
				fn()
			}
		default:
			return
		}
	}
}

func waitForObserverFrame(
	t *testing.T,
	ch <-chan pluginapi.SessionLiveFrame,
	updates <-chan func(),
	match func(pluginapi.SessionLiveFrame) bool,
	desc string,
) pluginapi.SessionLiveFrame {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drainDispatches(updates)
		select {
		case frame := <-ch:
			if match(frame) {
				return frame
			}
		case fn := <-updates:
			if fn != nil {
				fn()
			}
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatalf("timed out waiting for %s", desc)
	return pluginapi.SessionLiveFrame{}
}

func waitPluginPhaseReady(t *testing.T, rt *pluginruntime.Runtime, updates <-chan func(), pluginID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drainDispatches(updates)
		for _, entry := range rt.CatalogSnapshot() {
			if entry.ID == pluginID && entry.Phase == "ready" {
				drainDispatches(updates)
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for plugin %s ready", pluginID)
}

func TestSessionStatusObservationWaitingLifecycleAndInitialSnapshot(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	updates := make(chan func(), 256)
	a := newApp(dataDir, store, prefs.DefaultPreferences(), func(fn func()) { updates <- fn })
	t.Cleanup(a.close)

	pluginRT := pluginruntime.New(dataDir, a.RT.Dispatch)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })
	a.pluginRT.Store(pluginRT)

	unwire, err := a.wirePluginRuntimeV2(pluginRT, store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unwire)

	// 注册常驻观察插件 alpha（无草稿权限）、草稿观察插件 draft（all-drafts）与按需未启动插件 idle（验证绝不冷启）。
	evA := make(chan pluginapi.SessionLiveFrame, 128)
	evDraft := make(chan pluginapi.SessionLiveFrame, 128)
	evIdle := make(chan pluginapi.SessionLiveFrame, 16)
	var idleStarts atomic.Int32
	registerShellObserverPlugin(t, pluginRT, "plume.obs-alpha", pluginapi.ActivationOnStartup, pluginapi.SessionObserveAll, false, evA, nil, nil)
	registerShellObserverPlugin(t, pluginRT, "plume.obs-draft", pluginapi.ActivationOnStartup, pluginapi.SessionObserveAll, true, evDraft, nil, nil)
	registerShellObserverPlugin(t, pluginRT, "plume.obs-idle", pluginapi.ActivationOnDemand, pluginapi.SessionObserveAll, false, evIdle, nil, &idleStarts)

	waitPluginPhaseReady(t, pluginRT, updates, "plume.obs-alpha")
	waitPluginPhaseReady(t, pluginRT, updates, "plume.obs-draft")
	if !pluginRT.HasReadyLiveObservers() {
		t.Fatal("HasReadyLiveObservers must be true once startup observers are ready")
	}

	// 1. 待审批 WaitingCount 0 -> 1 -> 0 变化时准确推送强类型 session.live 帧并携带主阶段与起止时间戳。
	runStart := time.UnixMilli(1700001000000)
	attachTestSessionView(&a.App, "s-wait", &state.SessionView{
		Id:      "s-wait",
		Cancel:  func() {},
		TurnRun: statetranscript.TurnRunMetrics{StartedAt: runStart},
	})
	a.AgentRuntime.ClearApprovals()
	a.AgentRuntime.EnqueueApproval(&state.PendingApproval{Req: agent.ApprovalRequest{ID: "ap-1", SessionID: "s-wait", ToolName: "bash"}})
	a.SidebarSignals().BumpSessions()

	f1 := waitForObserverFrame(t, evA, updates, func(f pluginapi.SessionLiveFrame) bool {
		return f.SessionID == "s-wait" && f.WaitingCount == 1
	}, "waitingCount 0 -> 1")
	if !f1.Running || f1.Phase != pluginapi.LivePhaseWaitingApproval || f1.StartedAtMs != runStart.UnixMilli() || f1.ObservedAtMs <= 0 || f1.Seq == 0 {
		t.Fatalf("unexpected waiting=1 live frame: %+v", f1)
	}

	// 审批解除（WaitingCount 1 -> 0）且回合完成转入 Done。
	finishAt := time.UnixMilli(1700001045000)
	a.Views["s-wait"].Cancel = nil
	a.Views["s-wait"].Messages = []*statetranscript.ChatMessage{{
		Done:         true,
		RunStartedAt: runStart,
		FinishedAt:   finishAt,
	}}
	a.SessionList.Activity["s-wait"] = statenav.ActivityDone
	a.AgentRuntime.ClearApprovals()
	a.SessionSignal("s-wait").BumpRunning()
	a.SessionSignal("s-wait").BumpMessages()
	a.SyncAnyRunning()
	a.SidebarSignals().BumpSessions()

	f0 := waitForObserverFrame(t, evA, updates, func(f pluginapi.SessionLiveFrame) bool {
		return f.SessionID == "s-wait" && f.WaitingCount == 0 && f.Done
	}, "waitingCount 1 -> 0 and done")
	if f0.Running || f0.WaitingCount != 0 || !f0.Done || f0.FinishedAtMs != finishAt.UnixMilli() || f0.Seq <= f1.Seq {
		t.Fatalf("unexpected waiting=0/done live frame: %+v (prev seq=%d)", f0, f1.Seq)
	}

	// 2. LiveHub 实时流式推送与权限隔离：仅声明 all 的 alpha 严禁收到 TextDelta，
	//    声明 all-drafts 的 draft 收到 TextDelta，且 ReconcileToolID 准确更新活跃工具槽位。
	hub := pluginRT.LiveHub()
	hub.RecordStepStart("s-turn", "turn-42", 0)
	hub.AppendTextDelta("s-turn", "turn-42", 0, "hello draft")
	hub.UpsertTool("s-turn", pluginapi.LiveToolSlot{CallID: "eng-tmp-1", Name: "bash", Status: "running", Summary: "ls"})
	hub.ReconcileToolID("s-turn", "eng-tmp-1", "mcp-call-7")
	hub.FinishSession("s-turn")

	draftFrame := waitForObserverFrame(t, evDraft, updates, func(f pluginapi.SessionLiveFrame) bool {
		return f.SessionID == "s-turn" && f.TextDelta != ""
	}, "draft observer receives TextDelta")
	if draftFrame.TurnID != "turn-42" || draftFrame.TextDelta != "hello draft" {
		t.Fatalf("unexpected draft textDelta frame: %+v", draftFrame)
	}

	reconciledFrame := waitForObserverFrame(t, evA, updates, func(f pluginapi.SessionLiveFrame) bool {
		if f.SessionID != "s-turn" {
			return false
		}
		if f.TextDelta != "" {
			t.Errorf("non-draft observer must never receive TextDelta: %+v", f)
		}
		for _, slot := range f.ActiveTools {
			if slot.CallID == "mcp-call-7" {
				return true
			}
		}
		return false
	}, "alpha receives reconciled tool callId without TextDelta")
	if reconciledFrame.TextDelta != "" {
		t.Fatalf("alpha without draft scope received TextDelta: %+v", reconciledFrame)
	}

	endFrame := waitForObserverFrame(t, evA, updates, func(f pluginapi.SessionLiveFrame) bool {
		if f.SessionID == "s-turn" && f.TextDelta != "" {
			t.Errorf("non-draft observer received TextDelta on s-turn: %+v", f)
		}
		return f.SessionID == "s-turn" && f.Phase == pluginapi.LivePhaseIdle && !f.Running && f.Seq > reconciledFrame.Seq
	}, "s-turn finished idle live frame")
	if endFrame.Seq <= reconciledFrame.Seq {
		t.Fatalf("expected strictly monotonic seq: prev=%d finish=%d", reconciledFrame.Seq, endFrame.Seq)
	}

	// 3. 预设待审批、运行中与已完成会话后，新注册的 observe="all" 插件 beta 进入 PhaseReady 时立即收到定向初始快照；
	//    同时不得向已就绪的插件 alpha 重复广播，且不得冷启 idle 插件。
	attachTestSessionView(&a.App, "s-run-init", &state.SessionView{
		Id:      "s-run-init",
		Cancel:  func() {},
		TurnRun: statetranscript.TurnRunMetrics{StartedAt: time.UnixMilli(1700003000000)},
	})
	a.AgentRuntime.ClearApprovals()
	a.AgentRuntime.EnqueueApproval(&state.PendingApproval{Req: agent.ApprovalRequest{ID: "ap-init", SessionID: "s-run-init", ToolName: "bash"}})
	a.SidebarSignals().BumpSessions()
	// 先消费掉 alpha 对 s-run-init 的正常增量通知。
	_ = waitForObserverFrame(t, evA, updates, func(f pluginapi.SessionLiveFrame) bool {
		return f.SessionID == "s-run-init" && f.WaitingCount == 1
	}, "alpha delta for s-run-init")

	evB := make(chan pluginapi.SessionLiveFrame, 64)
	registerShellObserverPlugin(t, pluginRT, "plume.obs-beta", pluginapi.ActivationOnStartup, pluginapi.SessionObserveAll, false, evB, nil, nil)

	gotInit := map[string]pluginapi.SessionLiveFrame{}
	initDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(initDeadline) && (gotInit["s-run-init"].SessionID == "" || gotInit["s-wait"].SessionID == "") {
		drainDispatches(updates)
		select {
		case f := <-evB:
			if f.SessionID == "s-run-init" || f.SessionID == "s-wait" {
				gotInit[f.SessionID] = f
			}
		case fn := <-updates:
			if fn != nil {
				fn()
			}
		case <-time.After(10 * time.Millisecond):
		}
	}
	if !gotInit["s-run-init"].Running || gotInit["s-run-init"].WaitingCount != 1 {
		t.Fatalf("beta initial snapshot missing waiting/running s-run-init: %+v", gotInit)
	}
	if !gotInit["s-wait"].Done || gotInit["s-wait"].FinishedAtMs != finishAt.UnixMilli() {
		t.Fatalf("beta initial snapshot missing done s-wait: %+v", gotInit)
	}

	// 验证 alpha 没有因为 beta 就绪收到重复补发，idle 插件零冷启。
	select {
	case dup := <-evA:
		t.Fatalf("already-ready alpha must not receive duplicate initial snapshot when beta becomes ready: %+v", dup)
	case <-time.After(60 * time.Millisecond):
	}
	if idleStarts.Load() != 0 {
		t.Fatalf("idle onDemand observe=all plugin must not be cold-started, starts=%d", idleStarts.Load())
	}

	// 4. 热停用再热启用 beta 后，重新进入 PhaseReady 必须再次收到初始快照。
	if err := pluginRT.SetPluginEnabled(ctx, "plume.obs-beta", false); err != nil {
		t.Fatalf("disable beta: %v", err)
	}
	drainDispatches(updates)
	if err := pluginRT.SetPluginEnabled(ctx, "plume.obs-beta", true); err != nil {
		t.Fatalf("re-enable beta: %v", err)
	}
	reFrame := waitForObserverFrame(t, evB, updates, func(f pluginapi.SessionLiveFrame) bool {
		return f.SessionID == "s-run-init" && f.WaitingCount == 1
	}, "beta re-enabled initial snapshot")
	if !reFrame.Running || reFrame.WaitingCount != 1 {
		t.Fatalf("unexpected re-enabled initial snapshot: %+v", reFrame)
	}
}

func TestObsSessionMarkSurfacePublishNotifiesSidebarSignal(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	updates := make(chan func(), 256)
	a := newApp(dataDir, store, prefs.DefaultPreferences(), func(fn func()) { updates <- fn })
	t.Cleanup(a.close)

	pluginRT := pluginruntime.New(dataDir, a.RT.Dispatch)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })
	a.pluginRT.Store(pluginRT)

	unwire, err := a.wirePluginRuntimeV2(pluginRT, store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unwire)

	beforeSidebarRev := a.SidebarSignals().PeekSessions()
	pubCh := make(chan uischema.Document, 1)
	pubCh <- uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotSessionMark,
		ID:            "row:sess-mark",
		SessionMark: &uischema.SessionMarkSpec{
			Tone:              uischema.ToneWarning,
			PillText:          "00:42",
			PillMono:          true,
			TrailingIcon:      "circle-help",
			HideLeadingStatus: true,
			HideUpdatedAt:     true,
		},
	}

	evCh := make(chan pluginapi.SessionLiveFrame, 8)
	registerShellObserverPlugin(t, pluginRT, "plume.mark-pub", pluginapi.ActivationOnStartup, pluginapi.SessionObserveAll, false, evCh, pubCh, nil)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drainDispatches(updates)
		if dec, ok := a.PluginSurfaces.SessionRowDecoration("sess-mark"); ok && dec.PillText == "00:42" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	dec, ok := a.PluginSurfaces.SessionRowDecoration("sess-mark")
	if !ok || dec.Tone != "warning" || dec.PillText != "00:42" || dec.TrailingIcon != "circle-help" {
		t.Fatalf("expected published session_mark decoration in PluginSurfaces, got ok=%v dec=%+v", ok, dec)
	}
	if afterSidebarRev := a.SidebarSignals().PeekSessions(); afterSidebarRev <= beforeSidebarRev {
		t.Fatalf("expected SidebarSignals().SessionsRev bumped on session_mark surface update: before=%d after=%d", beforeSidebarRev, afterSidebarRev)
	}
}
