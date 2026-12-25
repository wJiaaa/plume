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

func TestStartEngineTurnStreamingSilentWaitAndCallerDeadline(t *testing.T) {
	h := newMockPipeHarness(t, Callbacks{PluginID: "com.example.eng", Generation: "inst:1"})

	turnCancelCh := make(chan pluginapi.EngineTurnCancelBody, 4)
	genericCancelCh := make(chan string, 4)
	silentStarted := make(chan struct{}, 1)
	releaseSilent := make(chan struct{})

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
			switch req.TurnID {
			case "turn-stream-1":
				go func(reqID string, r pluginapi.EngineTurnRequest) {
					kinds := []string{"thinking", "text", "tool_start", "tool_done", "context_estimate"}
					for i, kind := range kinds {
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
			case "turn-silent-ok":
				go func(reqID string) {
					silentStarted <- struct{}{}
					<-releaseSilent
					resBody, _ := json.Marshal(pluginapi.EngineTurnResult{
						StopReason: "done",
						Text:       "survived silent wait",
					})
					_ = h.writePluginFrame(pluginapi.Envelope{
						V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: reqID,
						OK: pluginapi.BoolPtr(true), Body: resBody,
					})
				}(env.ID)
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
		t.Fatalf("StartEngineTurn streaming failed: %v", err)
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

	// 零事件静默等待期间，宿主传输层绝不得主动误杀。
	type turnOut struct {
		res pluginapi.EngineTurnResult
		err error
	}
	silentOut := make(chan turnOut, 1)
	go func() {
		r, e := h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{
			TurnID:    "turn-silent-ok",
			SessionID: "sess-1",
			EngineID:  "demo-eng",
			Text:      "long background command",
		}, nil)
		silentOut <- turnOut{res: r, err: e}
	}()
	select {
	case <-silentStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for turn-silent-ok start")
	}
	quietTimer := time.NewTimer(110 * time.Millisecond)
	select {
	case out := <-silentOut:
		quietTimer.Stop()
		t.Fatalf("silent engine turn must not be killed by host transport, got res=%+v err=%v", out.res, out.err)
	case <-quietTimer.C:
	}
	close(releaseSilent)
	select {
	case out := <-silentOut:
		if out.err != nil || out.res.Text != "survived silent wait" {
			t.Fatalf("unexpected silent turn result: res=%+v err=%v", out.res, out.err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for turn-silent-ok completion")
	}

	// 调用方显式传入 context.WithTimeout（例如辅助动作限时）：到期后必须返回 CodeDeadlineExceeded 并下发双取消通知。
	dlCtx, dlCancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer dlCancel()
	_, err = h.tr.StartEngineTurn(dlCtx, pluginapi.EngineTurnRequest{
		TurnID:    "turn-caller-deadline",
		SessionID: "sess-1",
		EngineID:  "demo-eng",
		Text:      "bounded aux op",
	}, nil)
	assertCode(t, err, pluginapi.CodeDeadlineExceeded)
	select {
	case cb := <-turnCancelCh:
		if cb.TurnID != "turn-caller-deadline" || cb.SessionID != "sess-1" || cb.Reason != "deadline_exceeded" {
			t.Fatalf("unexpected engine.turn_cancel body: %+v", cb)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for engine.turn_cancel after caller deadline")
	}
	select {
	case cid := <-genericCancelCh:
		if !strings.HasPrefix(cid, "h:") {
			t.Fatalf("unexpected generic cancel requestId: %q", cid)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for generic cancel after caller deadline")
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

func TestStartEngineTurnInboundCapabilitySurvivesLongWaitAndCancelsWithTurn(t *testing.T) {
	gate := capgate.NewGate(nil, capgate.QuotaConfig{MaxRequests: 60, Window: time.Second})
	capStarted := make(chan pluginapi.Capability, 2)
	capDone := make(chan pluginapi.Capability, 2)
	capCanceled := make(chan pluginapi.Capability, 2)
	releaseHuman := make(chan struct{})

	gate.Register(pluginapi.CapHumanRequest, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		capStarted <- req.Capability
		select {
		case <-releaseHuman:
			capDone <- req.Capability
			return json.RawMessage(`{"answered":true,"answer":"proceed"}`), nil
		case <-ctx.Done():
			capCanceled <- req.Capability
			return nil, ctx.Err()
		}
	})
	gate.Register(pluginapi.CapApprovalRequest, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		capStarted <- req.Capability
		<-ctx.Done()
		capCanceled <- req.Capability
		return nil, ctx.Err()
	})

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
			if req.TurnID == "turn-cap-cancel" {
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
				if r.TurnID == "turn-cap-cancel" {
					return
				}
				var capResp pluginapi.Envelope
				select {
				case capResp = <-capRespCh:
				case <-time.After(2 * time.Second):
					return
				}
				if capResp.ID != pReqID || capResp.OK == nil || !*capResp.OK {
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

	// 1. 长等待 human.request 期间正常返回并完成回合。
	type turnOut struct {
		res pluginapi.EngineTurnResult
		err error
	}
	humanOut := make(chan turnOut, 1)
	go func() {
		r, e := h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{
			TurnID:    "turn-human-wait",
			SessionID: "sess-1",
			EngineID:  "demo-eng",
			Text:      "need user input",
		}, nil)
		humanOut <- turnOut{res: r, err: e}
	}()
	select {
	case got := <-capStarted:
		if got != pluginapi.CapHumanRequest {
			t.Fatalf("capStarted = %q, want %q", got, pluginapi.CapHumanRequest)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for human.request start")
	}
	waitTimer := time.NewTimer(80 * time.Millisecond)
	select {
	case out := <-humanOut:
		waitTimer.Stop()
		t.Fatalf("turn terminated prematurely during human.request wait: res=%+v err=%v", out.res, out.err)
	case <-waitTimer.C:
	}
	close(releaseHuman)
	select {
	case out := <-humanOut:
		if out.err != nil || out.res.StopReason != "done" || out.res.Text != "completed after human response" {
			t.Fatalf("unexpected EngineTurnResult: res=%+v err=%v", out.res, out.err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for turn-human-wait completion")
	}
	if got := <-capDone; got != pluginapi.CapHumanRequest {
		t.Fatalf("capDone = %q, want %q", got, pluginapi.CapHumanRequest)
	}

	// 2. 调用方取消回合 ctx 时，绑定同一 turnID 的在途入站能力（approval.request）必须同步级联取消。
	cancelCtx, cancelFn := context.WithCancel(context.Background())
	cancelDone := make(chan error, 1)
	go func() {
		_, err := h.tr.StartEngineTurn(cancelCtx, pluginapi.EngineTurnRequest{
			TurnID:    "turn-cap-cancel",
			SessionID: "sess-1",
			EngineID:  "demo-eng",
			Text:      "wait for approval then stop",
		}, nil)
		cancelDone <- err
	}()
	select {
	case got := <-capStarted:
		if got != pluginapi.CapApprovalRequest {
			t.Fatalf("capStarted = %q, want %q", got, pluginapi.CapApprovalRequest)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for approval.request start")
	}
	cancelFn()
	select {
	case err := <-cancelDone:
		assertCode(t, err, pluginapi.CodeCancelled)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for StartEngineTurn cancel")
	}
	select {
	case got := <-capCanceled:
		if got != pluginapi.CapApprovalRequest {
			t.Fatalf("capCanceled = %q, want %q", got, pluginapi.CapApprovalRequest)
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight approval.request was not cascade-canceled when turn ctx canceled")
	}
}

func TestEngineUpdatePermissionRequestResponseAndValidation(t *testing.T) {
	h := newMockPipeHarness(t, Callbacks{PluginID: "com.example.eng", Generation: "inst:1"})

	go func() {
		for {
			env, err := pluginapi.ReadFrame(h.inR)
			if err != nil {
				return
			}
			if env.Kind != pluginapi.KindRequest || env.Op != pluginapi.OpEngineTurnPermission {
				continue
			}
			req, derr := pluginapi.DecodeEngineTurnPermissionRequest(env.Body)
			if derr != nil {
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID,
					OK: pluginapi.BoolPtr(false), Error: ToHostPluginErr(derr, pluginapi.CodeInvalidArgument),
				})
				continue
			}
			if req.TurnID == "turn-bad-resp" {
				_ = h.writePluginFrame(pluginapi.Envelope{
					V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID,
					OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{"unexpected":true}`),
				})
				continue
			}
			body, _ := json.Marshal(pluginapi.EngineTurnPermissionResponse{
				Accepted:   true,
				Generation: req.Generation,
				Message:    fmt.Sprintf("applied:%s:ro=%v", req.PermissionMode, req.ReadOnly),
			})
			_ = h.writePluginFrame(pluginapi.Envelope{
				V: pluginapi.ProtocolVersion, Kind: pluginapi.KindResponse, ID: env.ID,
				OK: pluginapi.BoolPtr(true), Body: body,
			})
		}
	}()

	resp, err := h.tr.UpdateEnginePermission(context.Background(), pluginapi.EngineTurnPermissionRequest{
		TurnID:         "turn-1",
		SessionID:      "sess-1",
		EngineID:       "demo-eng",
		PermissionMode: "bypass",
		ReadOnly:       false,
		Generation:     3,
	})
	if err != nil {
		t.Fatalf("UpdateEnginePermission failed: %v", err)
	}
	if !resp.Accepted || resp.Generation != 3 || resp.Message != "applied:bypass:ro=false" {
		t.Fatalf("unexpected permission response: %+v", resp)
	}

	_, err = h.tr.UpdateEnginePermission(context.Background(), pluginapi.EngineTurnPermissionRequest{
		TurnID: "turn-1", SessionID: "sess-1", EngineID: "demo-eng", PermissionMode: "full", Generation: 1,
	})
	assertCode(t, err, pluginapi.CodeInvalidArgument)

	_, err = h.tr.UpdateEnginePermission(context.Background(), pluginapi.EngineTurnPermissionRequest{
		TurnID: "turn-1", SessionID: "sess-1", EngineID: "demo-eng", PermissionMode: "auto", Generation: 0,
	})
	assertCode(t, err, pluginapi.CodeInvalidArgument)

	_, err = h.tr.UpdateEnginePermission(context.Background(), pluginapi.EngineTurnPermissionRequest{
		TurnID: "turn-bad-resp", SessionID: "sess-1", EngineID: "demo-eng", PermissionMode: "ask", Generation: 2,
	})
	assertCode(t, err, pluginapi.CodeInvalidResult)
}

func TestInboundInteractiveCapabilityWaitsBeyondFrameTimeout(t *testing.T) {
	gate := capgate.NewGate(nil, capgate.QuotaConfig{MaxRequests: 60, Window: time.Minute})
	const shortFrameTimeoutMs = 30

	started := make(chan pluginapi.Capability, 8)
	canceled := make(chan pluginapi.Capability, 8)
	releaseInteractive := make(chan struct{})
	releaseStore := make(chan struct{})
	defer close(releaseStore)

	interactiveHandler := func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		started <- req.Capability
		if req.Action == "wait_cancel" {
			<-ctx.Done()
			canceled <- req.Capability
			return nil, ctx.Err()
		}
		select {
		case <-releaseInteractive:
			return json.RawMessage(`{"ok":true}`), nil
		case <-ctx.Done():
			canceled <- req.Capability
			return nil, ctx.Err()
		}
	}
	gate.Register(pluginapi.CapApprovalRequest, interactiveHandler)
	gate.Register(pluginapi.CapApprovalAskLayer, interactiveHandler)
	gate.Register(pluginapi.CapHumanRequest, interactiveHandler)
	gate.Register(pluginapi.CapStoreRead, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		started <- req.Capability
		select {
		case <-releaseStore:
			return json.RawMessage(`{"ok":true}`), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})

	h := newMockPipeHarness(t, Callbacks{
		PluginID:         "com.example.interactive",
		Generation:       "inst:1",
		CapabilityRouter: gate,
		Caller: func() capgate.CallerIdentity {
			return capgate.CallerIdentity{
				PluginID: "com.example.interactive",
				Capabilities: []pluginapi.CapabilityGrant{
					{Name: pluginapi.CapApprovalRequest},
					{Name: pluginapi.CapApprovalAskLayer},
					{Name: pluginapi.CapHumanRequest},
					{Name: pluginapi.CapStoreRead},
				},
			}
		},
	})

	sendCap := func(id string, capName pluginapi.Capability, action string) {
		t.Helper()
		raw, err := json.Marshal(pluginapi.CapabilityRequest{
			Capability: capName,
			Action:     action,
			Payload:    json.RawMessage(`{}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.writePluginFrame(pluginapi.Envelope{
			V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: id,
			Op: pluginapi.OpCapabilityRequest, TimeoutMs: shortFrameTimeoutMs, Body: raw,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 三类人工交互能力即使帧头 timeoutMs=30ms，超过 90ms 后仍不得被帧超时强杀。
	interactiveCaps := []pluginapi.Capability{
		pluginapi.CapApprovalRequest,
		pluginapi.CapApprovalAskLayer,
		pluginapi.CapHumanRequest,
	}
	for i, capName := range interactiveCaps {
		sendCap(fmt.Sprintf("p:%d", i+1), capName, "wait_release")
	}
	for range interactiveCaps {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for interactive capability handlers to start")
		}
	}
	beyondTimeout := time.NewTimer(90 * time.Millisecond)
	select {
	case got := <-canceled:
		beyondTimeout.Stop()
		t.Fatalf("interactive capability %q was prematurely timed out by short frame timeoutMs", got)
	case <-beyondTimeout.C:
	}
	close(releaseInteractive)
	seenResp := make(map[string]bool, len(interactiveCaps))
	for range interactiveCaps {
		resp, err := pluginapi.ReadFrame(h.inR)
		if err != nil {
			t.Fatalf("failed to read interactive response: %v", err)
		}
		if resp.OK == nil || !*resp.OK {
			t.Fatalf("interactive capability %s should succeed after waiting past frame timeout, got %+v", resp.ID, resp)
		}
		seenResp[resp.ID] = true
	}
	if len(seenResp) != len(interactiveCaps) {
		t.Fatalf("expected %d distinct interactive responses, got %v", len(interactiveCaps), seenResp)
	}

	// 2. 非交互能力（store.read）在同样 30ms 帧超时下必须继续按期返回 CodeDeadlineExceeded。
	sendCap("p:4", pluginapi.CapStoreRead, "slow")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for store.read handler to start")
	}
	nonIntResp, err := pluginapi.ReadFrame(h.inR)
	if err != nil {
		t.Fatalf("failed to read store.read response: %v", err)
	}
	if nonIntResp.ID != "p:4" || nonIntResp.OK == nil || *nonIntResp.OK || nonIntResp.Error == nil || nonIntResp.Error.Code != pluginapi.CodeDeadlineExceeded {
		t.Fatalf("non-interactive capability must still respect frame timeout, got %+v", nonIntResp)
	}

	// 3. 插件侧发送 OpCancel 可立即取消豁免超时的交互请求。
	sendCap("p:5", pluginapi.CapApprovalRequest, "wait_cancel")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for p:5 handler to start")
	}
	cancelBody, _ := json.Marshal(pluginapi.CancelBody{RequestID: "p:5"})
	if err := h.writePluginFrame(pluginapi.Envelope{
		V: pluginapi.ProtocolVersion, Kind: pluginapi.KindNotify, Op: pluginapi.OpCancel, Body: cancelBody,
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-canceled:
		if got != pluginapi.CapApprovalRequest {
			t.Fatalf("canceled = %q, want %q", got, pluginapi.CapApprovalRequest)
		}
	case <-time.After(time.Second):
		t.Fatal("interactive capability was not cancelled by OpCancel")
	}
	cancelResp, err := pluginapi.ReadFrame(h.inR)
	if err != nil {
		t.Fatalf("failed to read p:5 cancel response: %v", err)
	}
	if cancelResp.ID != "p:5" || cancelResp.Error == nil || cancelResp.Error.Code != pluginapi.CodeCancelled {
		t.Fatalf("expected p:5 CodeCancelled, got %+v", cancelResp)
	}

	// 4. 插件连接关闭时，在途交互请求必须随之立即取消。
	sendCap("p:6", pluginapi.CapHumanRequest, "wait_cancel")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for p:6 handler to start")
	}
	h.tr.CloseWithErr(pluginapi.NewError(pluginapi.CodeProcessExited, "plugin disconnected"))
	select {
	case got := <-canceled:
		if got != pluginapi.CapHumanRequest {
			t.Fatalf("canceled on close = %q, want %q", got, pluginapi.CapHumanRequest)
		}
	case <-time.After(time.Second):
		t.Fatal("interactive capability was not cancelled when transport closed")
	}
}
