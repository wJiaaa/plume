package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

func TestEngineModelsListAndValidation(t *testing.T) {
	h := newMockPipeHarness(t, Callbacks{PluginID: "com.example.eng", Generation: "inst:1"})

	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Kind != pluginapi.KindRequest || env.Op != pluginapi.OpEngineModels {
				continue
			}
			req, derr := pluginapi.DecodeEngineModelsRequest(env.Body)
			if derr != nil {
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID,
					OK: pluginapi.BoolPtr(false), Error: ToHostPluginErr(derr, pluginapi.CodeInvalidArgument),
				})
				continue
			}
			if req.EngineID == "bad-resp" {
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID,
					OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{"unexpected":true}`),
				})
				continue
			}
			body, _ := json.Marshal(pluginapi.EngineModelsResponse{
				Models: []pluginapi.EngineModel{
					{
						EngineID:         "demo-eng",
						ModelID:          "demo-v1",
						Name:             "Demo V1",
						ContextWindow:    200000,
						MaxOutputTokens:  8192,
						SupportsThinking: true,
						SupportsTools:    true,
						ThinkingOptions: []pluginapi.EngineThinkingOption{
							{ID: "low", Label: "Low"},
							{ID: "high", Label: "High", IsDefault: true},
						},
					},
				},
			})
			_ = h.writePluginFrame(pluginapi.Envelope{
				V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID,
				OK: pluginapi.BoolPtr(true), Body: body,
			})
		}
	}()

	resp, err := h.tr.ListEngineModels(context.Background(), pluginapi.EngineModelsRequest{EngineID: "demo-eng"})
	if err != nil {
		t.Fatalf("ListEngineModels failed: %v", err)
	}
	if len(resp.Models) != 1 || resp.Models[0].ModelID != "demo-v1" || len(resp.Models[0].ThinkingOptions) != 2 {
		t.Fatalf("unexpected models response: %+v", resp)
	}

	_, err = h.tr.ListEngineModels(context.Background(), pluginapi.EngineModelsRequest{EngineID: "bad-resp"})
	assertCode(t, err, pluginapi.CodeInvalidResult)

	_, err = h.tr.ListEngineModels(context.Background(), pluginapi.EngineModelsRequest{EngineID: "BAD ENGINE"})
	assertCode(t, err, pluginapi.CodeInvalidArgument)
}

func TestStartEngineTurnStreamingRenewalAndIdleTimeout(t *testing.T) {
	h := newMockPipeHarness(t, Callbacks{PluginID: "com.example.eng", Generation: "inst:1"})
	h.tr.engineTurnIdleTimeout = 100 * time.Millisecond

	turnCancelCh := make(chan pluginapi.EngineTurnCancelBody, 4)
	genericCancelCh := make(chan string, 4)

	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Kind == pluginapi.KindNotify {
				switch env.Op {
				case pluginapi.OpEngineTurnCancel:
					if cb, derr := pluginapi.DecodeEngineTurnCancelBody(env.Body); derr == nil {
						turnCancelCh <- cb
					}
				case pluginapi.OpCancel:
					if cb, derr := pluginapi.DecodeCancelBody(env.Body); derr == nil {
						genericCancelCh <- cb.RequestID
					}
				}
				continue
			}
			if env.Kind != pluginapi.KindRequest || env.Op != pluginapi.OpEngineTurnStart {
				continue
			}
			req, derr := pluginapi.DecodeEngineTurnRequest(env.Body)
			if derr != nil {
				continue
			}
			if req.TurnID == "turn-stream-1" {
				go func(reqID string, r pluginapi.EngineTurnRequest) {
					kinds := []string{"thinking", "text", "tool_start", "tool_done", "context_estimate"}
					ticker := time.NewTicker(35 * time.Millisecond)
					defer ticker.Stop()
					for i, kind := range kinds {
						<-ticker.C
						// 混入一条 sessionId 不匹配的事件，验证不会被错误路由到当前回合。
						if i == 1 {
							wrongRaw, _ := json.Marshal(pluginapi.EngineTurnEvent{
								TurnID: r.TurnID, SessionID: "other-sess", Kind: "text", Text: "ignore-me",
							})
							_ = h.writePluginFrame(pluginapi.Envelope{
								V: pluginapi.ProtocolVersion, Kind: pluginapi.KindNotify, Op: pluginapi.OpEngineTurnEvent, Body: wrongRaw,
							})
						}
						ev := pluginapi.EngineTurnEvent{
							TurnID:    r.TurnID,
							SessionID: r.SessionID,
							Kind:      kind,
							Text:      fmt.Sprintf("ev-%d", i+1),
						}
						if kind == "context_estimate" {
							ev.UsedTokens = 1200
							ev.WindowTokens = 100000
						}
						raw, _ := json.Marshal(ev)
						_ = h.writePluginFrame(pluginapi.Envelope{
							V: pluginapi.ProtocolVersion, Kind: pluginapi.KindNotify, Op: pluginapi.OpEngineTurnEvent, Body: raw,
						})
					}
					resBody, _ := json.Marshal(pluginapi.EngineTurnResult{
						StopReason:   "done",
						Text:         "final answer",
						InputTokens:  100,
						OutputTokens: 42,
					})
					_ = h.writePluginFrame(pluginapi.Envelope{
						V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: reqID,
						OK: pluginapi.BoolPtr(true), Body: resBody,
					})
				}(env.ID, req)
			}
		}
	}()

	var (
		evMu   sync.Mutex
		events []string
	)
	res, err := h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{
		TurnID:    "turn-stream-1",
		SessionID: "sess-1",
		EngineID:  "demo-eng",
		Text:      "hello",
	}, func(ev pluginapi.EngineTurnEvent) {
		evMu.Lock()
		events = append(events, ev.Kind+":"+ev.Text)
		evMu.Unlock()
	})
	if err != nil {
		t.Fatalf("StartEngineTurn should succeed via turn_event renewal, got %v", err)
	}
	if res.StopReason != "done" || res.Text != "final answer" || res.OutputTokens != 42 {
		t.Fatalf("unexpected EngineTurnResult: %+v", res)
	}
	evMu.Lock()
	gotEvents := strings.Join(events, ",")
	evMu.Unlock()
	wantEvents := "thinking:ev-1,text:ev-2,tool_start:ev-3,tool_done:ev-4,context_estimate:ev-5"
	if gotEvents != wantEvents {
		t.Fatalf("received events = %q, want %q", gotEvents, wantEvents)
	}

	// 静默超时：不发送任何 engine.turn_event，应在 idle 超时后返回 deadline_exceeded 并自动下发双取消通知。
	_, err = h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{
		TurnID:    "turn-hang-1",
		SessionID: "sess-1",
		EngineID:  "demo-eng",
		Text:      "hang",
	}, nil)
	perr := assertCode(t, err, pluginapi.CodeDeadlineExceeded)
	if !strings.Contains(perr.Message, "idle timeout") {
		t.Fatalf("expected idle timeout message, got %q", perr.Message)
	}
	select {
	case cb := <-turnCancelCh:
		if cb.TurnID != "turn-hang-1" || cb.SessionID != "sess-1" {
			t.Fatalf("unexpected engine.turn_cancel body: %+v", cb)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for engine.turn_cancel after idle timeout")
	}
	select {
	case cid := <-genericCancelCh:
		if !strings.HasPrefix(cid, "h:") {
			t.Fatalf("unexpected generic cancel requestId: %q", cid)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for generic cancel after idle timeout")
	}
}

func TestStartEngineTurnContextCancelAndDuplicateRejection(t *testing.T) {
	h := newMockPipeHarness(t, Callbacks{PluginID: "com.example.eng", Generation: "inst:1"})

	startedReqID := make(chan string, 1)
	turnCancelCh := make(chan pluginapi.EngineTurnCancelBody, 1)
	genericCancelCh := make(chan string, 1)

	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			switch {
			case env.Kind == pluginapi.KindRequest && env.Op == pluginapi.OpEngineTurnStart:
				startedReqID <- env.ID
			case env.Kind == pluginapi.KindNotify && env.Op == pluginapi.OpEngineTurnCancel:
				if cb, derr := pluginapi.DecodeEngineTurnCancelBody(env.Body); derr == nil {
					turnCancelCh <- cb
				}
			case env.Kind == pluginapi.KindNotify && env.Op == pluginapi.OpCancel:
				if cb, derr := pluginapi.DecodeCancelBody(env.Body); derr == nil {
					genericCancelCh <- cb.RequestID
				}
			}
		}
	}()

	// 校验缺省必填字段直接拒绝。
	_, err := h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{TurnID: "", SessionID: "s1", EngineID: "eng"}, nil)
	assertCode(t, err, pluginapi.CodeInvalidArgument)

	turnCtx, cancelTurn := context.WithCancel(context.Background())
	doneCh := make(chan error, 1)
	go func() {
		_, err := h.tr.StartEngineTurn(turnCtx, pluginapi.EngineTurnRequest{
			TurnID:    "turn-ctx-1",
			SessionID: "sess-ctx",
			EngineID:  "demo-eng",
			Text:      "wait",
		}, nil)
		doneCh <- err
	}()

	var reqID string
	select {
	case reqID = <-startedReqID:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for engine.turn_start frame")
	}

	// 同 turnId 并发重入必须拒绝。
	_, dupErr := h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{
		TurnID:    "turn-ctx-1",
		SessionID: "sess-ctx",
		EngineID:  "demo-eng",
		Text:      "dup",
	}, nil)
	assertCode(t, dupErr, pluginapi.CodeInvalidArgument)

	cancelTurn()

	select {
	case err := <-doneCh:
		assertCode(t, err, pluginapi.CodeCancelled)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for StartEngineTurn to exit after ctx cancel")
	}
	select {
	case cb := <-turnCancelCh:
		if cb.TurnID != "turn-ctx-1" || cb.SessionID != "sess-ctx" {
			t.Fatalf("unexpected engine.turn_cancel: %+v", cb)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for engine.turn_cancel after ctx cancel")
	}
	select {
	case cid := <-genericCancelCh:
		if cid != reqID {
			t.Fatalf("generic cancel requestId = %q, want %q", cid, reqID)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for generic cancel after ctx cancel")
	}
}

func TestEngineSteerCancelAndProcessStdioEvent(t *testing.T) {
	h := newMockPipeHarness(t, Callbacks{PluginID: "com.example.eng", Generation: "inst:1"})

	cancelCh := make(chan pluginapi.EngineTurnCancelBody, 1)
	stdioCh := make(chan pluginapi.ProcessStdioEvent, 4)

	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			switch {
			case env.Kind == pluginapi.KindRequest && env.Op == pluginapi.OpEngineTurnSteer:
				req, derr := pluginapi.DecodeEngineTurnSteerRequest(env.Body)
				if derr != nil {
					continue
				}
				body, _ := json.Marshal(pluginapi.EngineTurnSteerResponse{
					Accepted: true,
					Message:  "steered:" + req.Text,
				})
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID,
					OK: pluginapi.BoolPtr(true), Body: body,
				})
			case env.Kind == pluginapi.KindNotify && env.Op == pluginapi.OpEngineTurnCancel:
				if cb, derr := pluginapi.DecodeEngineTurnCancelBody(env.Body); derr == nil {
					cancelCh <- cb
				}
			case env.Kind == pluginapi.KindNotify && env.Op == pluginapi.OpProcessStdioEvent:
				if ev, derr := pluginapi.DecodeProcessStdioEvent(env.Body); derr == nil {
					stdioCh <- ev
				}
			}
		}
	}()

	steerResp, err := h.tr.SteerEngineTurn(context.Background(), pluginapi.EngineTurnSteerRequest{
		TurnID:    "turn-1",
		SessionID: "sess-1",
		EngineID:  "demo-eng",
		Text:      "focus on tests",
	})
	if err != nil {
		t.Fatalf("SteerEngineTurn failed: %v", err)
	}
	if !steerResp.Accepted || steerResp.Message != "steered:focus on tests" {
		t.Fatalf("unexpected steer response: %+v", steerResp)
	}

	_, err = h.tr.SteerEngineTurn(context.Background(), pluginapi.EngineTurnSteerRequest{
		TurnID: "turn-1", SessionID: "sess-1", EngineID: "demo-eng", Text: "",
	})
	assertCode(t, err, pluginapi.CodeInvalidArgument)

	if err := h.tr.CancelEngineTurn(pluginapi.EngineTurnCancelBody{
		TurnID: "turn-1", SessionID: "sess-1", Reason: "user_stop",
	}); err != nil {
		t.Fatalf("CancelEngineTurn failed: %v", err)
	}
	select {
	case cb := <-cancelCh:
		if cb.TurnID != "turn-1" || cb.Reason != "user_stop" {
			t.Fatalf("unexpected cancel notify: %+v", cb)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for CancelEngineTurn frame")
	}

	if err := h.tr.SendProcessStdioEvent(pluginapi.ProcessStdioEvent{
		ProcID:     "proc-1",
		Kind:       "stdout",
		DataBase64: "aGVsbG8=",
		Text:       "hello",
	}); err != nil {
		t.Fatalf("SendProcessStdioEvent stdout failed: %v", err)
	}
	if err := h.tr.SendProcessStdioEvent(pluginapi.ProcessStdioEvent{
		ProcID:   "proc-1",
		Kind:     "exit",
		ExitCode: 0,
	}); err != nil {
		t.Fatalf("SendProcessStdioEvent exit failed: %v", err)
	}
	for i, wantKind := range []string{"stdout", "exit"} {
		select {
		case ev := <-stdioCh:
			if ev.ProcID != "proc-1" || ev.Kind != wantKind {
				t.Fatalf("stdio event[%d] = %+v, want kind=%q", i, ev, wantKind)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for process.stdio_event[%d]", i)
		}
	}

	// 超大载荷与非法 kind 必须被严格拒绝并返回错误。
	oversized := strings.Repeat("A", pluginapi.MaxPayloadBytes+1)
	assertCode(t, h.tr.SendProcessStdioEvent(pluginapi.ProcessStdioEvent{
		ProcID:     "proc-1",
		Kind:       "stdout",
		DataBase64: oversized,
	}), pluginapi.CodeInvalidArgument)
	assertCode(t, h.tr.SendProcessStdioEvent(pluginapi.ProcessStdioEvent{
		ProcID: "proc-1",
		Kind:   "unknown",
	}), pluginapi.CodeInvalidArgument)
}

func TestStartEngineTurnIdleTimerPausedDuringInFlightCapability(t *testing.T) {
	gate := capgate.NewGate(nil, capgate.QuotaConfig{MaxRequests: 60, Window: time.Second})
	capStarted := make(chan pluginapi.Capability, 2)
	capDone := make(chan pluginapi.Capability, 2)
	delayedHandler := func(resp json.RawMessage) capgate.Handler {
		return func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
			capStarted <- req.Capability
			timer := time.NewTimer(180 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
				capDone <- req.Capability
				return resp, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	gate.Register(pluginapi.CapHumanRequest, delayedHandler(json.RawMessage(`{"answered":true,"answer":"proceed"}`)))
	gate.Register(pluginapi.CapApprovalRequest, delayedHandler(json.RawMessage(`{"approved":true}`)))

	h := newMockPipeHarness(t, Callbacks{
		PluginID:         "com.example.eng",
		Generation:       "inst:1",
		CapabilityRouter: gate,
		Caller: func() capgate.CallerIdentity {
			return capgate.CallerIdentity{
				PluginID: "com.example.eng",
				Capabilities: []pluginapi.CapabilityGrant{
					{Name: pluginapi.CapHumanRequest},
					{Name: pluginapi.CapApprovalRequest},
				},
			}
		},
	})
	h.tr.engineTurnIdleTimeout = 60 * time.Millisecond

	capRespCh := make(chan pluginapi.Envelope, 4)
	go func() {
		var seq uint64
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Kind == pluginapi.KindResponse {
				capRespCh <- env
				continue
			}
			if env.Kind != pluginapi.KindRequest || env.Op != pluginapi.OpEngineTurnStart {
				continue
			}
			req, derr := pluginapi.DecodeEngineTurnRequest(env.Body)
			if derr != nil {
				continue
			}
			seq++
			capReqID := pluginapi.FormatRequestID('p', seq)
			capName := pluginapi.CapHumanRequest
			capPayload := json.RawMessage(`{"question":"confirm?"}`)
			if req.TurnID == "turn-cap-then-hang" {
				capName = pluginapi.CapApprovalRequest
				capPayload = json.RawMessage(`{"title":"run command"}`)
			}
			go func(turnReqID, pReqID string, r pluginapi.EngineTurnRequest, cap pluginapi.Capability, payload json.RawMessage) {
				rawCap, _ := json.Marshal(pluginapi.CapabilityRequest{
					Capability: cap,
					Action:     "ask",
					CallID:     r.TurnID,
					SessionID:  r.SessionID,
					Payload:    payload,
				})
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: pReqID,
					Op: pluginapi.OpCapabilityRequest, TimeoutMs: 5000, Body: rawCap,
				})
				var capResp pluginapi.Envelope
				select {
				case capResp = <-capRespCh:
				case <-time.After(2 * time.Second):
					return
				}
				if capResp.ID != pReqID || capResp.OK == nil || !*capResp.OK {
					return
				}
				if r.TurnID == "turn-cap-then-hang" {
					// 能力完成后刻意静默，验证 activeCaps 归零后仍会正常触发 idle_timeout。
					return
				}
				resBody, _ := json.Marshal(pluginapi.EngineTurnResult{
					StopReason: "done",
					Text:       "completed after human response",
				})
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: turnReqID,
					OK: pluginapi.BoolPtr(true), Body: resBody,
				})
			}(env.ID, capReqID, req, capName, capPayload)
		}
	}()

	start := time.Now()
	res, err := h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{
		TurnID:    "turn-human-wait",
		SessionID: "sess-1",
		EngineID:  "demo-eng",
		Text:      "need user input",
	}, nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("StartEngineTurn should survive 180ms human.request (>3x 60ms idle timeout), got %v", err)
	}
	if res.StopReason != "done" || res.Text != "completed after human response" {
		t.Fatalf("unexpected EngineTurnResult: %+v", res)
	}
	if elapsed < 150*time.Millisecond {
		t.Fatalf("expected turn to wait for 180ms capability, elapsed=%v", elapsed)
	}
	if got := <-capStarted; got != pluginapi.CapHumanRequest {
		t.Fatalf("capStarted = %q, want %q", got, pluginapi.CapHumanRequest)
	}
	if got := <-capDone; got != pluginapi.CapHumanRequest {
		t.Fatalf("capDone = %q, want %q", got, pluginapi.CapHumanRequest)
	}

	// 审批能力返回后插件若陷入静默，应在新的空闲窗口到期后正确触发 idle_timeout。
	_, err = h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{
		TurnID:    "turn-cap-then-hang",
		SessionID: "sess-1",
		EngineID:  "demo-eng",
		Text:      "hang after approval",
	}, nil)
	perr := assertCode(t, err, pluginapi.CodeDeadlineExceeded)
	if !strings.Contains(perr.Message, "idle timeout") {
		t.Fatalf("expected idle timeout after capability finished, got %q", perr.Message)
	}
	if got := <-capStarted; got != pluginapi.CapApprovalRequest {
		t.Fatalf("capStarted = %q, want %q", got, pluginapi.CapApprovalRequest)
	}
	if got := <-capDone; got != pluginapi.CapApprovalRequest {
		t.Fatalf("capDone = %q, want %q", got, pluginapi.CapApprovalRequest)
	}
}

func TestStartEngineTurnIdleBudgetDecoupledFromToolTimeoutAndActivityHold(t *testing.T) {
	h := newMockPipeHarness(t, Callbacks{PluginID: "com.example.eng", Generation: "inst:1"})
	if got := h.tr.engineTurnIdleBudget(); got != defaultEngineTurnIdleTimeout {
		t.Fatalf("default engineTurnIdleBudget = %v, want %v", got, defaultEngineTurnIdleTimeout)
	}
	if h.tr.engineTurnIdleBudget() <= h.tr.toolIdleBudget() {
		t.Fatalf("engineTurnIdleBudget (%v) must exceed short toolIdleBudget (%v)", h.tr.engineTurnIdleBudget(), h.tr.toolIdleBudget())
	}

	// 短 toolIdleTimeout 不得误杀外部引擎回合；同时 HoldEngineTurnActivity 期间应暂停空闲超时，释放后再按新窗口计时。
	h.tr.toolIdleTimeout = 25 * time.Millisecond
	h.tr.engineTurnIdleTimeout = 70 * time.Millisecond

	started := make(chan string, 2)
	releaseTurn := make(chan struct{})
	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Kind != pluginapi.KindRequest || env.Op != pluginapi.OpEngineTurnStart {
				continue
			}
			req, derr := pluginapi.DecodeEngineTurnRequest(env.Body)
			if derr != nil {
				continue
			}
			started <- req.TurnID
			if req.TurnID == "turn-hold-ok" {
				go func(reqID string) {
					<-releaseTurn
					resBody, _ := json.Marshal(pluginapi.EngineTurnResult{StopReason: "done", Text: "held"})
					_ = h.writePluginFrame(pluginapi.Envelope{
						V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: reqID,
						OK: pluginapi.BoolPtr(true), Body: resBody,
					})
				}(env.ID)
			}
		}
	}()

	doneCh := make(chan error, 1)
	go func() {
		_, err := h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{
			TurnID:    "turn-hold-ok",
			SessionID: "sess-hold",
			EngineID:  "demo-eng",
			Text:      "wait on mcpbridge",
		}, nil)
		doneCh <- err
	}()

	select {
	case tid := <-started:
		if tid != "turn-hold-ok" {
			t.Fatalf("unexpected started turnId %q", tid)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for turn start")
	}

	// 持锁时间超过 2 倍 engineTurnIdleTimeout 且远超 toolIdleTimeout，期间回合必须存活。
	release := h.tr.HoldEngineTurnActivity("turn-hold-ok")
	timer := time.NewTimer(160 * time.Millisecond)
	select {
	case err := <-doneCh:
		timer.Stop()
		release()
		t.Fatalf("turn terminated prematurely during HoldEngineTurnActivity: %v", err)
	case <-timer.C:
	}
	release()
	close(releaseTurn)

	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("StartEngineTurn after HoldEngineTurnActivity failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for StartEngineTurn completion")
	}
}
