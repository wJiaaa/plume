// engine_proc_delivery_test.go 验证审批超时预算、process.stdio 异步保序投递防自锁、早到事件注销与高频出站背压。
package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestApprovalRequestDefaultBudgetAndShorterDeadline(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.appbudget", Version: "2.0.0"})
	mustNoErr(t, srv.Engine("eng", EngineHandler{
		ListModels: noopEngineHandler().ListModels,
		RunTurn: func(_ context.Context, run EngineTurnRun) (pluginapi.EngineTurnResult, error) {
			// 1. 无 deadline 的 ctx 必须给 approval.request 分配长预算（MaxTimeoutMs）。
			res1, err := run.Approve(context.Background(), ApproveRequest{Op: ApproveOpConfirm, Title: "Deploy"})
			if err != nil || !res1.IsApproved() {
				return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "approve1 failed")
			}
			// 2. 带更短 deadline 的 ctx 必须尊重调用方更短截止时间。
			shortCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			res2, err := run.Approve(shortCtx, ApproveRequest{Op: ApproveOpConfirm, Title: "Quick"})
			if err != nil || !res2.IsApproved() {
				return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "approve2 failed")
			}
			return pluginapi.EngineTurnResult{StopReason: "done"}, nil
		},
	}))

	h := startServer(t, srv)
	h.handshakeAPI("fixture.appbudget", "2.0.0", pluginapi.HostAPIRange, 2)
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpEngineTurnStart, TimeoutMs: 10000,
		Body: json.RawMessage(`{"turnId":"t-app","sessionId":"s-app","engineId":"eng"}`),
	})

	env1 := h.read()
	if env1.Op != pluginapi.OpCapabilityRequest || env1.TimeoutMs != pluginapi.MaxTimeoutMs {
		t.Fatalf("expected approval.request default timeoutMs=%d, got %d (env=%+v)", pluginapi.MaxTimeoutMs, env1.TimeoutMs, env1)
	}
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindResponse, ID: env1.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{"data":{"decision":"allow_once"}}`)})

	env2 := h.read()
	if env2.Op != pluginapi.OpCapabilityRequest || env2.TimeoutMs > 2000 || env2.TimeoutMs < pluginapi.MinTimeoutMs {
		t.Fatalf("expected approval.request shorter deadline <=2000ms, got %d", env2.TimeoutMs)
	}
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindResponse, ID: env2.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{"data":{"decision":"auto_allowed"}}`)})

	done := h.read()
	if done.ID != "h:2" || done.OK == nil || !*done.OK {
		t.Fatalf("turn failed: %+v err=%+v", done, done.Error)
	}
}

func TestProcessStdioOnEventCanCallCapabilityWithoutDeadlock(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.oncap", Version: "1.0.0"})
	callbackDone := make(chan error, 1)

	mustNoErr(t, srv.Engine("eng", EngineHandler{
		ListModels: noopEngineHandler().ListModels,
		RunTurn: func(ctx context.Context, run EngineTurnRun) (pluginapi.EngineTurnResult, error) {
			ps := run.ProcessStdio()
			unsub := ps.OnEvent("proc-cb", func(ev pluginapi.ProcessStdioEvent) {
				if ev.Kind != "stdout" {
					return
				}
				// 在 OnEvent 回调内发起反向 Host.Capability（依赖 runReadLoop 读取 KindResponse）。
				cbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				_, err := ps.Write(cbCtx, "proc-cb", []byte("ack:"+ev.Text))
				if err == nil {
					err = run.Store().Set(cbCtx, "seen", ev.Text)
				}
				callbackDone <- err
			})
			defer unsub()

			if err := run.Emit(ctx, pluginapi.EngineTurnEvent{Kind: "step_start", Text: "subscribed"}); err != nil {
				return pluginapi.EngineTurnResult{}, err
			}
			select {
			case err := <-callbackDone:
				if err != nil {
					return pluginapi.EngineTurnResult{}, err
				}
				return pluginapi.EngineTurnResult{StopReason: "done", Text: "no-deadlock"}, nil
			case <-ctx.Done():
				return pluginapi.EngineTurnResult{}, ctx.Err()
			}
		},
	}))

	h := startServer(t, srv)
	h.handshakeAPI("fixture.oncap", "1.0.0", pluginapi.HostAPIRange, 2)
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpEngineTurnStart, TimeoutMs: 5000,
		Body: json.RawMessage(`{"turnId":"t-cb","sessionId":"s-cb","engineId":"eng"}`),
	})

	// 等插件完成订阅。
	evSub := h.read()
	if evSub.Kind != pluginapi.KindNotify || evSub.Op != pluginapi.OpEngineTurnEvent {
		t.Fatalf("expected subscribed notify, got %+v", evSub)
	}

	// 推送一条 stdout 事件，触发回调内的 ps.Write + store.Set。
	rawEv, _ := json.Marshal(pluginapi.ProcessStdioEvent{ProcID: "proc-cb", Kind: "stdout", Text: "ping"})
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpProcessStdioEvent, Body: rawEv})

	// 读取回调发出的 write 能力请求并回包（若 runReadLoop 自锁，回包永远不会被读到，3 秒内必然超时失败）。
	writeReq := h.read()
	cap1, err := pluginapi.DecodeCapabilityRequest(writeReq.Body)
	if err != nil || cap1.Capability != pluginapi.CapProcessStdio || cap1.Action != "write" {
		t.Fatalf("expected process.stdio write from OnEvent callback, got %+v err=%v", cap1, err)
	}
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindResponse, ID: writeReq.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{"data":{"bytesWritten":8}}`)})

	// 再读取回调发出的 store.write 并回包。
	storeReq := h.read()
	cap2, err := pluginapi.DecodeCapabilityRequest(storeReq.Body)
	if err != nil || cap2.Capability != pluginapi.CapStoreWrite {
		t.Fatalf("expected store.write from OnEvent callback, got %+v err=%v", cap2, err)
	}
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindResponse, ID: storeReq.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{"data":{"ok":true}}`)})

	done := h.read()
	if done.ID != "h:2" || done.OK == nil || !*done.OK {
		t.Fatalf("expected turn success without deadlock, got %+v err=%+v", done, done.Error)
	}
}

func TestProcessStdioEarlyExitReturnsUnsubBeforeReplayAndCleansEarlyOrder(t *testing.T) {
	st := newEngineProcState()
	st.dispatchProcEvent(pluginapi.ProcessStdioEvent{ProcID: "p-early-exit", Kind: "stdout", Text: "hi"})
	st.dispatchProcEvent(pluginapi.ProcessStdioEvent{ProcID: "p-early-exit", Kind: "exit", ExitCode: 0})

	// 模拟真实插件模式：持锁调用 OnEvent 并把返回的 unsub 存入结构体字段，
	// 回调收到 exit 时再获取同一把锁读取并调用 unsub。若 OnEvent 同步重放则必然自锁。
	var mu sync.Mutex
	var unsub func()
	var got []string
	closedCh := make(chan struct{})

	mu.Lock()
	unsub = st.subscribeProc("p-early-exit", func(ev pluginapi.ProcessStdioEvent) {
		mu.Lock()
		got = append(got, ev.Kind)
		u := unsub
		mu.Unlock()
		if ev.Kind == "exit" {
			if u == nil {
				t.Errorf("unsub was nil when early exit replayed")
			} else {
				u()
			}
			close(closedCh)
		}
	})
	mu.Unlock()

	select {
	case <-closedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for early exit replay (likely deadlocked inside subscribeProc)")
	}

	mu.Lock()
	if len(got) != 2 || got[0] != "stdout" || got[1] != "exit" {
		t.Fatalf("expected [stdout exit], got %v", got)
	}
	mu.Unlock()

	// 验证 earlyOrder 清理：被订阅认领的桶应从 earlyOrder 移除，不挤占未订阅早到桶配额。
	st2 := newEngineProcState()
	st2.dispatchProcEvent(pluginapi.ProcessStdioEvent{ProcID: "p-keep", Kind: "stdout", Text: "kept"})
	for i := 0; i < maxEarlyProcBuckets+8; i++ {
		pid := fmt.Sprintf("p-sub-%d", i)
		st2.dispatchProcEvent(pluginapi.ProcessStdioEvent{ProcID: pid, Kind: "stdout", Text: "x"})
		done := make(chan struct{})
		u := st2.subscribeProc(pid, func(pluginapi.ProcessStdioEvent) {
			select {
			case <-done:
			default:
				close(done)
			}
		})
		<-done
		u()
	}
	keepDone := make(chan string, 1)
	uKeep := st2.subscribeProc("p-keep", func(ev pluginapi.ProcessStdioEvent) {
		keepDone <- ev.Text
	})
	defer uKeep()
	select {
	case txt := <-keepDone:
		if txt != "kept" {
			t.Fatalf("expected kept, got %q", txt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("p-keep early bucket was prematurely evicted by already-subscribed procs")
	}
}

func TestEngineTurnEventBurstAboveOldLimitDoesNotDropWithBusy(t *testing.T) {
	const burstCount = 240 // 远超旧上限 maxNormalWriterFrames=96
	bw := &blockingWriter{
		entered: make(chan struct{}),
		unblock: make(chan struct{}),
		writes:  make(chan []byte, burstCount+4),
	}
	w := newBoundedWriter(bw, nil)
	defer func() {
		select {
		case <-bw.unblock:
		default:
			close(bw.unblock)
		}
		w.close()
		<-w.done
	}()

	evBody := json.RawMessage(`{"turnId":"t1","sessionId":"s1","kind":"text","text":"a"}`)
	env := pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpEngineTurnEvent, Body: evBody}

	// 首帧卡在 bw.Write，后续连续塞入 burstCount-1 帧应无需 CodeBusy 丢帧。
	mustNoErr(t, w.enqueue(env, false, nil))
	<-bw.entered
	for i := 1; i < burstCount; i++ {
		if err := w.enqueue(env, false, nil); err != nil {
			t.Fatalf("burst frame %d failed with %v (queue cap too small for chunk burst)", i, err)
		}
	}
	close(bw.unblock)
	for i := 0; i < burstCount; i++ {
		select {
		case <-bw.writes:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out draining burst frame %d", i)
		}
	}
}

func TestPeerShutdownUnblocksPendingDeliveryCallbackWithoutLeak(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.stopcb", Version: "1.0.0"})
	entered := make(chan struct{})
	var cbExited atomic.Bool

	mustNoErr(t, srv.Engine("eng", EngineHandler{
		ListModels: noopEngineHandler().ListModels,
		RunTurn: func(ctx context.Context, run EngineTurnRun) (pluginapi.EngineTurnResult, error) {
			ps := run.ProcessStdio()
			unsub := ps.OnEvent("proc-stop", func(ev pluginapi.ProcessStdioEvent) {
				defer cbExited.Store(true)
				close(entered)
				// 发起永远不会收到回包的请求，验证 peer 关闭时立即解除阻塞并优雅退出。
				_ = run.Store().Set(context.Background(), "k", "v")
			})
			defer unsub()
			if err := run.Emit(ctx, pluginapi.EngineTurnEvent{Kind: "step_start", Text: "ready"}); err != nil {
				return pluginapi.EngineTurnResult{}, err
			}
			<-ctx.Done()
			return pluginapi.EngineTurnResult{}, ctx.Err()
		},
	}))

	h := startServer(t, srv)
	h.handshakeAPI("fixture.stopcb", "1.0.0", pluginapi.HostAPIRange, 2)
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpEngineTurnStart, TimeoutMs: 10000,
		Body: json.RawMessage(`{"turnId":"t-stop","sessionId":"s-stop","engineId":"eng"}`),
	})
	_ = h.read() // step_start

	rawEv, _ := json.Marshal(pluginapi.ProcessStdioEvent{ProcID: "proc-stop", Kind: "stdout", Text: "go"})
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpProcessStdioEvent, Body: rawEv})

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("callback did not start")
	}
	// 读出它发出的 store.write 但故意不回包，直接触发关闭，同时持续排空插件出站管道避免无缓冲 io.Pipe 阻塞收尾帧。
	_ = h.read()
	go func() {
		for {
			if _, err := pluginapi.ReadFrame(h.hostR); err != nil {
				return
			}
		}
	}()
	h.cancel()
	_ = h.hostW.Close()

	select {
	case <-h.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not exit cleanly when delivery callback was pending")
	}
	if !cbExited.Load() {
		t.Fatal("delivery callback did not finish before Serve returned")
	}
	if err := h.serveErr(); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected serve error on shutdown: %v", err)
	}
}

func TestApproveAndAskHumanExtendedSDKFieldsRoundtrip(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.fields", Version: "2.0.0"})
	mustNoErr(t, srv.Engine("eng", EngineHandler{
		ListModels: noopEngineHandler().ListModels,
		RunTurn: func(ctx context.Context, run EngineTurnRun) (pluginapi.EngineTurnResult, error) {
			// 校验缺失 Op 或非法 Enforcement 在发送前即返回 CodeInvalidArgument。
			var perr *pluginapi.Error
			if _, badErr := run.Approve(ctx, ApproveRequest{Title: "Missing op"}); !errors.As(badErr, &perr) || perr.Code != pluginapi.CodeInvalidArgument {
				return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "expected CodeInvalidArgument for missing op")
			}
			app, err := run.Approve(ctx, ApproveRequest{
				Op:            ApproveOpWrite,
				Enforcement:   EnforcementSandboxed,
				RequestID:     "req-edit-1",
				Paths:         []string{"config.yaml"},
				PathsComplete: pluginapi.BoolPtr(true),
				CWD:           "/workspace",
				ForceHuman:    true,
				Title:         "Edit config",
				Description:   "Update port",
				Reason:        "Required for local test",
				Action:        "edit_file",
				ToolName:      "edit_file",
				AllowAlways:   true,
				Subject:       "edit:config.yaml",
				DiffPath:      "config.yaml",
				DiffOld:       "port: 80\n",
				DiffNew:       "port: 8080\n",
			})
			if err != nil || !app.IsApproved() || app.Decision != ApproveDecisionAlwaysAllow {
				return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "approve mismatch")
			}
			minV, maxV, stepV := 1.0, 10.0, 1.0
			ask, err := run.AskHuman(ctx, AskHumanRequest{
				Questions: []AskHumanQuestion{
					{
						ID:               "targets",
						Header:           "Targets",
						Question:         "Pick targets",
						Kind:             AskHumanKindChoice,
						Options:          []AskHumanOption{{Label: "api", Recommended: true, Preview: "`api`"}, {Label: "ui"}},
						SelectionMode:    "multi",
						AllowCustomInput: true,
						AllowSkip:        true,
					},
					{
						ID:        "notes",
						Header:    "Notes",
						Question:  "Release notes?",
						Kind:      AskHumanKindText,
						AllowSkip: true,
					},
					{
						ID:       "retries",
						Header:   "Retries",
						Question: "Retry count?",
						Kind:     AskHumanKindNumber,
						Min:      &minV,
						Max:      &maxV,
						Step:     &stepV,
						Unit:     "times",
					},
				},
			})
			if err != nil || ask.Outcome != AskHumanOutcomeAnswered || len(ask.Answers) != 3 ||
				len(ask.Answers[0].Selected) != 2 || ask.Answers[0].Selected[0] != 0 || ask.Answers[0].Selected[1] != 1 ||
				!ask.Answers[1].Skipped || ask.Answers[2].Number == nil || *ask.Answers[2].Number != 3 {
				return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "askHuman mismatch")
			}
			return pluginapi.EngineTurnResult{StopReason: "done"}, nil
		},
	}))

	h := startServer(t, srv)
	h.handshakeAPI("fixture.fields", "2.0.0", pluginapi.HostAPIRange, 2)
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpEngineTurnStart, TimeoutMs: 10000,
		Body: json.RawMessage(`{"turnId":"t-f","sessionId":"s-f","engineId":"eng"}`),
	})

	appEnv := h.read()
	appCap, err := pluginapi.DecodeCapabilityRequest(appEnv.Body)
	if err != nil || appCap.Capability != pluginapi.CapApprovalRequest {
		t.Fatalf("unexpected approval cap: %+v err=%v", appCap, err)
	}
	var gotApp ApproveRequest
	if err := json.Unmarshal(appCap.Payload, &gotApp); err != nil {
		t.Fatalf("unmarshal ApproveRequest failed: %v", err)
	}
	if gotApp.Op != ApproveOpWrite || gotApp.Enforcement != EnforcementSandboxed || gotApp.RequestID != "req-edit-1" ||
		len(gotApp.Paths) != 1 || gotApp.Paths[0] != "config.yaml" || gotApp.PathsComplete == nil || !*gotApp.PathsComplete ||
		gotApp.CWD != "/workspace" || !gotApp.ForceHuman || gotApp.ToolName != "edit_file" ||
		gotApp.Reason != "Required for local test" || !gotApp.AllowAlways || gotApp.Subject != "edit:config.yaml" ||
		gotApp.DiffPath != "config.yaml" || gotApp.DiffOld != "port: 80\n" || gotApp.DiffNew != "port: 8080\n" {
		t.Fatalf("ApproveRequest extended fields lost: %+v", gotApp)
	}
	h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindResponse, ID: appEnv.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{"data":{"decision":"always_allow"}}`)})

	askEnv := h.read()
	askCap, err := pluginapi.DecodeCapabilityRequest(askEnv.Body)
	if err != nil || askCap.Capability != pluginapi.CapHumanRequest {
		t.Fatalf("unexpected human cap: %+v err=%v", askCap, err)
	}
	if _, err := pluginapi.DecodeAskHumanRequest(askCap.Payload); err != nil {
		t.Fatalf("DecodeAskHumanRequest rejected extended SDK payload: %v", err)
	}
	var gotAsk AskHumanRequest
	if err := json.Unmarshal(askCap.Payload, &gotAsk); err != nil {
		t.Fatalf("unmarshal AskHumanRequest failed: %v", err)
	}
	if len(gotAsk.Questions) != 3 || gotAsk.Questions[0].SelectionMode != "multi" || !gotAsk.Questions[0].AllowCustomInput || !gotAsk.Questions[0].AllowSkip || !gotAsk.Questions[0].Options[0].Recommended || gotAsk.Questions[2].Unit != "times" {
		t.Fatalf("AskHumanRequest extended fields lost: %+v", gotAsk)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: askEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"outcome":"answered","answers":[{"questionId":"targets","selected":[0,1]},{"questionId":"notes","skipped":true},{"questionId":"retries","number":3}]}}`),
	})

	done := h.read()
	if done.ID != "h:2" || done.OK == nil || !*done.OK {
		t.Fatalf("turn failed: %+v err=%+v", done, done.Error)
	}

	// 验证零值字段遵循 omitempty，且 ToolRun.Approve 同样拦截缺失 Op。
	minApp, _ := json.Marshal(ApproveRequest{Op: ApproveOpConfirm, Title: "Simple"})
	if string(minApp) != `{"op":"confirm","title":"Simple"}` {
		t.Fatalf("ApproveRequest omitempty broken: %s", string(minApp))
	}
	var perr *pluginapi.Error
	if _, err := (ToolRun{Host: &Host{}}).Approve(context.Background(), ApproveRequest{Title: "No op"}); !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidArgument {
		t.Fatalf("ToolRun.Approve missing op got %v, want CodeInvalidArgument", err)
	}
	minAsk, _ := json.Marshal(AskHumanRequest{Questions: []AskHumanQuestion{{Kind: AskHumanKindText, Question: "Why?"}}})
	if string(minAsk) != `{"questions":[{"question":"Why?","kind":"text"}]}` {
		t.Fatalf("AskHumanRequest omitempty broken: %s", string(minAsk))
	}
}

func TestInteractiveCapabilityCallWaitsBeyondFrameTimeout(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.wait", Version: "2.0.0"})
	cancelCtx, cancelWait := context.WithCancel(context.Background())
	defer cancelWait()
	waitingCancelCh := make(chan struct{})

	mustNoErr(t, srv.Engine("eng", EngineHandler{
		ListModels: noopEngineHandler().ListModels,
		RunTurn: func(ctx context.Context, run EngineTurnRun) (pluginapi.EngineTurnResult, error) {
			// 1. 三类人机交互能力（approval.request / approval.ask_layer / human.request）均须免除 30ms 帧墙钟超时，等待宿主 90ms 后应答仍成功。
			for _, capName := range []pluginapi.Capability{
				pluginapi.CapApprovalRequest,
				pluginapi.CapApprovalAskLayer,
				pluginapi.CapHumanRequest,
			} {
				body, _ := json.Marshal(pluginapi.CapabilityRequest{
					Capability: capName,
					Action:     "request",
					CallID:     run.Request.TurnID,
					SessionID:  run.Request.SessionID,
					Payload:    json.RawMessage(`{}`),
				})
				if _, err := run.Host.peer.sendRequest(context.Background(), pluginapi.OpCapabilityRequest, body, 30); err != nil {
					return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "interactive cap timed out: "+string(capName))
				}
			}

			// 2. 非交互能力（workspace.read）仍受帧墙钟超时（30ms）约束，超时返回 CodeDeadlineExceeded。
			nonInteractiveBody, _ := json.Marshal(pluginapi.CapabilityRequest{
				Capability: pluginapi.CapWorkspaceRead,
				Action:     "read",
				CallID:     run.Request.TurnID,
				SessionID:  run.Request.SessionID,
				Payload:    json.RawMessage(`{"path":"a.txt"}`),
			})
			var perr *pluginapi.Error
			if _, err := run.Host.peer.sendRequest(context.Background(), pluginapi.OpCapabilityRequest, nonInteractiveBody, 30); !errors.As(err, &perr) || perr.Code != pluginapi.CodeDeadlineExceeded {
				return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "non-interactive cap did not time out")
			}

			// 3. 交互式能力等待期间取消调用方 ctx，必须立刻解阻返回 CodeCancelled。
			humanBody, _ := json.Marshal(pluginapi.CapabilityRequest{
				Capability: pluginapi.CapHumanRequest,
				Action:     "ask",
				CallID:     run.Request.TurnID,
				SessionID:  run.Request.SessionID,
				Payload:    json.RawMessage(`{}`),
			})
			close(waitingCancelCh)
			if _, err := run.Host.peer.sendRequest(cancelCtx, pluginapi.OpCapabilityRequest, humanBody, 30); !errors.As(err, &perr) || perr.Code != pluginapi.CodeCancelled {
				return pluginapi.EngineTurnResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "cancelled interactive cap did not return CodeCancelled")
			}
			return pluginapi.EngineTurnResult{StopReason: "done", Text: "interactive-ok"}, nil
		},
	}))

	h := startServer(t, srv)
	h.handshakeAPI("fixture.wait", "2.0.0", pluginapi.HostAPIRange, 2)
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpEngineTurnStart, TimeoutMs: 10000,
		Body: json.RawMessage(`{"turnId":"t-wait","sessionId":"s-wait","engineId":"eng"}`),
	})

	// 对 3 次交互能力各延迟 90ms（3 倍于 30ms 帧预算）后回包，确认零超时且无提前 cancel 帧。
	for i := 0; i < 3; i++ {
		env := h.read()
		if env.Kind != pluginapi.KindRequest || env.Op != pluginapi.OpCapabilityRequest || env.TimeoutMs != 30 {
			t.Fatalf("interactive call #%d unexpected env: %+v", i, env)
		}
		waitTimer := time.NewTimer(90 * time.Millisecond)
		<-waitTimer.C
		h.send(pluginapi.Envelope{
			V: 2, Kind: pluginapi.KindResponse, ID: env.ID, OK: pluginapi.BoolPtr(true),
			Body: json.RawMessage(`{"data":{"ok":true}}`),
		})
	}

	// 非交互能力不回包，等待插件侧 30ms 超时并收到 OpCancel 通知。
	nonIntEnv := h.read()
	if nonIntEnv.Op != pluginapi.OpCapabilityRequest {
		t.Fatalf("expected non-interactive capability request, got %+v", nonIntEnv)
	}
	cancelEnv := h.read()
	if cancelEnv.Kind != pluginapi.KindNotify || cancelEnv.Op != pluginapi.OpCancel {
		t.Fatalf("expected OpCancel after non-interactive frame timeout, got %+v", cancelEnv)
	}

	// 第 4 次交互请求到达后取消 ctx，确认立即收到 OpCancel 并干净完成回合。
	<-waitingCancelCh
	cancelReqEnv := h.read()
	if cancelReqEnv.Op != pluginapi.OpCapabilityRequest {
		t.Fatalf("expected cancellable interactive request, got %+v", cancelReqEnv)
	}
	cancelWait()
	cancelNotify := h.read()
	if cancelNotify.Kind != pluginapi.KindNotify || cancelNotify.Op != pluginapi.OpCancel {
		t.Fatalf("expected OpCancel after ctx cancel, got %+v", cancelNotify)
	}

	done := h.read()
	if done.ID != "h:2" || done.OK == nil || !*done.OK {
		t.Fatalf("turn failed: %+v err=%+v", done, done.Error)
	}
}

func TestBoundedWriterEnqueueWaitDrainsAndRespectsCancelWithoutBlockingControl(t *testing.T) {
	bw := &blockingWriter{
		entered: make(chan struct{}),
		unblock: make(chan struct{}),
		writes:  make(chan []byte, maxWriterFrames+16),
	}
	w := newBoundedWriter(bw, nil)
	defer func() {
		select {
		case <-bw.unblock:
		default:
			close(bw.unblock)
		}
		w.close()
		<-w.done
	}()

	normalEnv := pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpEngineTurnEvent,
		Body: json.RawMessage(`{"turnId":"t1","sessionId":"s1","kind":"text","text":"x"}`),
	}
	mustNoErr(t, w.enqueue(normalEnv, false, nil))
	<-bw.entered
	for i := 0; i < maxNormalWriterFrames; i++ {
		mustNoErr(t, w.enqueue(normalEnv, false, nil))
	}

	// 1. 满载时，ctx 取消立即唤醒并返回 CodeCancelled。
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	var perr *pluginapi.Error
	if err := w.enqueueWait(cancelCtx, nil, normalEnv, time.Second); !errors.As(err, &perr) || perr.Code != pluginapi.CodeCancelled {
		t.Fatalf("expected CodeCancelled on cancelled ctx, got %v", err)
	}

	// 2. 满载时，普通帧在后台等待排空期间，控制帧依然立即入队不阻塞。
	waitErrCh := make(chan error, 1)
	go func() {
		waitErrCh <- w.enqueueWait(context.Background(), nil, normalEnv, 2*time.Second)
	}()
	ctrlEnv := pluginapi.Envelope{V: 2, Kind: pluginapi.KindResponse, ID: "h:77", OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{}`)}
	mustNoErr(t, w.enqueue(ctrlEnv, true, nil))

	// 3. 放行 writer 排空后，等待中的普通帧成功入队，零丢帧。
	close(bw.unblock)
	if err := waitChan(t, waitErrCh, "enqueueWait after drain"); err != nil {
		t.Fatalf("enqueueWait should succeed after drain, got %v", err)
	}
	for i := 0; i < maxNormalWriterFrames+3; i++ {
		select {
		case <-bw.writes:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out draining frame %d", i)
		}
	}
}
