// transport_engine_cancel_test.go 验证外部引擎回合取消或结束时，宿主侧在途能力请求上下文会立即联动取消。
package transport

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

func TestStartEngineTurnCancelPropagatesToInFlightCapability(t *testing.T) {
	gate := capgate.NewGate(nil, capgate.QuotaConfig{MaxRequests: 60, Window: time.Second})
	capStarted := make(chan struct{}, 2)
	capErrCh := make(chan error, 2)

	gate.Register(pluginapi.CapApprovalRequest, func(ctx context.Context, _ capgate.Request) (json.RawMessage, error) {
		capStarted <- struct{}{}
		<-ctx.Done()
		capErrCh <- ctx.Err()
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
					{Name: pluginapi.CapApprovalRequest},
				},
			}
		},
	})

	capRespCh := make(chan pluginapi.Envelope, 2)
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
			pReqID := pluginapi.FormatRequestID('p', seq)
			rawCap, _ := json.Marshal(pluginapi.CapabilityRequest{
				Capability: pluginapi.CapApprovalRequest,
				Action:     "request",
				CallID:     req.TurnID,
				SessionID:  req.SessionID,
				Payload:    json.RawMessage(`{"title":"confirm"}`),
			})
			_ = h.writePluginFrame(pluginapi.Envelope{
				V:         pluginapi.ProtocolVersion,
				Kind:      pluginapi.KindRequest,
				ID:        pReqID,
				Op:        pluginapi.OpCapabilityRequest,
				TimeoutMs: 60000,
				Body:      rawCap,
			})
		}
	}()

	turnCtx, cancelTurn := context.WithCancel(context.Background())
	turnDone := make(chan error, 1)
	go func() {
		_, err := h.tr.StartEngineTurn(turnCtx, pluginapi.EngineTurnRequest{
			TurnID:    "turn-cancel-cap-1",
			SessionID: "sess-cancel-1",
			EngineID:  "demo-eng",
			Text:      "trigger approval",
		}, nil)
		turnDone <- err
	}()

	select {
	case <-capStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound capability.request to enter handler")
	}

	cancelTurn()

	select {
	case err := <-capErrCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("capability handler ctx.Err() = %v, want context.Canceled", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("in-flight capability handler ctx was NOT cancelled when engine turn cancelled")
	}

	select {
	case err := <-turnDone:
		assertCode(t, err, pluginapi.CodeCancelled)
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for StartEngineTurn to return")
	}

	select {
	case resp := <-capRespCh:
		if resp.OK == nil || *resp.OK || resp.Error == nil || resp.Error.Code != pluginapi.CodeCancelled {
			t.Fatalf("expected cancelled capability response, got %+v", resp)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for cancelled capability response frame")
	}
}

func TestStartEngineTurnCompletionCancelsLingeringCapability(t *testing.T) {
	gate := capgate.NewGate(nil, capgate.QuotaConfig{MaxRequests: 60, Window: time.Second})
	capStarted := make(chan struct{}, 1)
	capErrCh := make(chan error, 1)

	gate.Register(pluginapi.CapHumanRequest, func(ctx context.Context, _ capgate.Request) (json.RawMessage, error) {
		capStarted <- struct{}{}
		<-ctx.Done()
		capErrCh <- ctx.Err()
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
				},
			}
		},
	})

	finishTurnCh := make(chan struct{}, 1)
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
			rawCap, _ := json.Marshal(pluginapi.CapabilityRequest{
				Capability: pluginapi.CapHumanRequest,
				Action:     "ask",
				CallID:     req.TurnID,
				SessionID:  req.SessionID,
				Payload:    json.RawMessage(`{"question":"still waiting?"}`),
			})
			_ = h.writePluginFrame(pluginapi.Envelope{
				V:         pluginapi.ProtocolVersion,
				Kind:      pluginapi.KindRequest,
				ID:        "p:1",
				Op:        pluginapi.OpCapabilityRequest,
				TimeoutMs: 60000,
				Body:      rawCap,
			})
			go func(reqID string) {
				<-finishTurnCh
				resBody, _ := json.Marshal(pluginapi.EngineTurnResult{StopReason: "done", Text: "done"})
				_ = h.writePluginFrame(pluginapi.Envelope{
					V:    pluginapi.ProtocolVersion,
					Kind: pluginapi.KindResponse,
					ID:   reqID,
					OK:   pluginapi.BoolPtr(true),
					Body: resBody,
				})
			}(env.ID)
		}
	}()

	turnDone := make(chan error, 1)
	go func() {
		_, err := h.tr.StartEngineTurn(context.Background(), pluginapi.EngineTurnRequest{
			TurnID:    "turn-finish-cap-1",
			SessionID: "sess-finish-1",
			EngineID:  "demo-eng",
			Text:      "linger cap",
		}, nil)
		turnDone <- err
	}()

	select {
	case <-capStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inbound human.request to enter handler")
	}

	close(finishTurnCh)

	select {
	case err := <-turnDone:
		if err != nil {
			t.Fatalf("StartEngineTurn failed: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for StartEngineTurn completion")
	}

	select {
	case err := <-capErrCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("lingering capability ctx.Err() = %v, want context.Canceled", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("lingering capability ctx was NOT cancelled when engine turn ended")
	}
}
