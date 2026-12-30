package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
)

// TestElicitationCallCtxCancelPerSessionParallelOverlapAndTOCTOU 验证：
// 1. 单次调用 ctx 取消时，阻塞中的 ElicitHandler ctx 立即取消并返回 cancel；
// 2. PerSession 模式下，会话 A 阻塞在 Elicitation 时绝不阻塞会话 B 并发弹出 Elicitation；
// 3. 共享槽曾发生多会话并发重叠，即使其中一个会话先退出仅剩另一会话，迟到的 Elicitation 必须自动 decline 绝不串弹；
// 4. 锁前 TOCTOU：等锁期间原调用已结束并替换为新调用，拿到锁后二次校验发现原调用不在 activeCalls 立即 decline。
func TestElicitationCallCtxCancelPerSessionParallelOverlapAndTOCTOU(t *testing.T) {
	elicitSchema := map[string]any{
		"message":         "Need confirm",
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}},
	}
	elicitRaw, _ := json.Marshal(elicitSchema)

	// --- 子测试 1：单次调用 ctx 取消立即取消 ElicitHandler ---
	t.Run("call_ctx_cancels_elicitation", func(t *testing.T) {
		elicitEntered := make(chan struct{}, 1)
		elicitCtxDone := make(chan struct{}, 1)
		elicitReply := make(chan transport.Message, 2)

		tools := []map[string]any{{"name": "ask", "description": "ask"}}
		mgr := mcp.NewManager(mcp.ManagerOptions{
			DataDir:     t.TempDir(),
			EnvProvider: func() []string { return nil },
			TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
				mt := &memTransport{}
				mt.onSend = func(m *memTransport, msg transport.Message) error {
					if msg.IsResponse() {
						elicitReply <- msg
						return nil
					}
					if msg.Method == "tools/call" {
						go func() {
							m.Emit(transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`"el-cancel"`), Method: "elicitation/create", Params: elicitRaw})
						}()
						return nil
					}
					return standardMemResponder(tools, nil)(m, msg)
				}
				return mt, nil
			},
			ElicitHandler: func(ctx context.Context, _ mcp.ElicitContext) (mcp.ElicitAnswer, error) {
				select {
				case elicitEntered <- struct{}{}:
				default:
				}
				<-ctx.Done()
				select {
				case elicitCtxDone <- struct{}{}:
				default:
				}
				return mcp.ElicitAnswer{Action: mcp.ElicitCancel}, ctx.Err()
			},
		})
		defer func() { _ = mgr.CloseAll(context.Background()) }()

		srv := mcp.ServerConfig{ID: "s-cancel", Name: "cancelable", Transport: mcp.TransportStdio, Command: "m", Enabled: true}
		mgr.Sync([]mcp.ServerConfig{srv}, false)
		waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) > 0 }, "connected")

		callCtx, cancelCall := context.WithCancel(context.Background())
		callDone := make(chan mcp.ToolCallResult, 1)
		go func() {
			callDone <- mgr.CallTool(callCtx, "mcp__cancelable__ask", nil, mcp.ToolRunContext{SessionID: "sess-1", CallID: "c1"})
		}()

		select {
		case <-elicitEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for ElicitHandler")
		}
		cancelCall()

		select {
		case <-elicitCtxDone:
		case <-time.After(1 * time.Second):
			t.Fatal("ElicitHandler ctx was NOT cancelled when single tool call ctx was cancelled")
		}
		select {
		case reply := <-elicitReply:
			if !strings.Contains(string(reply.Result), `"action":"cancel"`) {
				t.Fatalf("expected cancel reply, got %s", string(reply.Result))
			}
		case <-time.After(1 * time.Second):
			t.Fatal("timed out waiting for elicitation cancel reply")
		}
		<-callDone
	})

	// --- 子测试 2：PerSession 不同会话 Elicitation 互不阻塞 ---
	t.Run("per_session_does_not_block_across_sessions", func(t *testing.T) {
		sessAEntered := make(chan struct{}, 1)
		releaseSessA := make(chan struct{})
		sessBDone := make(chan struct{}, 1)

		tools := []map[string]any{{"name": "ask", "description": "ask"}}
		mgr := mcp.NewManager(mcp.ManagerOptions{
			DataDir:     t.TempDir(),
			EnvProvider: func() []string { return nil },
			TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
				elicitCh := make(chan transport.Message, 2)
				mt := &memTransport{}
				mt.onSend = func(m *memTransport, msg transport.Message) error {
					if msg.IsResponse() {
						elicitCh <- msg
						return nil
					}
					if msg.Method == "tools/call" {
						id := msg.ID
						go func() {
							m.Emit(transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`"el-ps"`), Method: "elicitation/create", Params: elicitRaw})
							reply := <-elicitCh
							res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": string(reply.Result)}}})
							m.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
						}()
						return nil
					}
					return standardMemResponder(tools, nil)(m, msg)
				}
				return mt, nil
			},
			ElicitHandler: func(ctx context.Context, req mcp.ElicitContext) (mcp.ElicitAnswer, error) {
				if req.SessionID == "sess-A" {
					select {
					case sessAEntered <- struct{}{}:
					default:
					}
					select {
					case <-releaseSessA:
						return mcp.ElicitAnswer{Action: mcp.ElicitAccept, Content: map[string]any{"ok": true}}, nil
					case <-ctx.Done():
						return mcp.ElicitAnswer{Action: mcp.ElicitCancel}, ctx.Err()
					}
				}
				return mcp.ElicitAnswer{Action: mcp.ElicitAccept, Content: map[string]any{"ok": true}}, nil
			},
		})
		defer func() { _ = mgr.CloseAll(context.Background()) }()

		srv := mcp.ServerConfig{ID: "s-ps", Name: "persess", Transport: mcp.TransportStdio, Command: "m", Enabled: true, PerSession: true}
		mgr.Sync([]mcp.ServerConfig{srv}, false)
		waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) > 0 }, "connected")

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = mgr.CallTool(context.Background(), "mcp__persess__ask", nil, mcp.ToolRunContext{SessionID: "sess-A", CallID: "cA"})
		}()
		select {
		case <-sessAEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("sess-A did not enter ElicitHandler")
		}

		go func() {
			resB := mgr.CallTool(context.Background(), "mcp__persess__ask", nil, mcp.ToolRunContext{SessionID: "sess-B", CallID: "cB"})
			if !resB.IsError && strings.Contains(resB.Output, `"action":"accept"`) {
				close(sessBDone)
			}
		}()

		select {
		case <-sessBDone:
		case <-time.After(1500 * time.Millisecond):
			close(releaseSessA)
			t.Fatal("PerSession sess-B elicitation was blocked by sess-A")
		}
		close(releaseSessA)
		wg.Wait()
	})

	// --- 子测试 3：共享槽多会话并发重叠后，A 先退出、仅剩 B 存活时迟到的 Elicitation 必须自动 decline ---
	t.Run("overlapped_sessions_late_elicit_auto_declines", func(t *testing.T) {
		var elicitHits atomic.Int32
		elicitResp := make(chan transport.Message, 4)
		startedA := make(chan struct{}, 1)
		startedB := make(chan struct{}, 1)
		releaseA := make(chan struct{})
		releaseB := make(chan struct{})
		doneA := make(chan struct{})

		var activeTr *memTransport
		tools := []map[string]any{{"name": "hold", "description": "hold"}}
		mgr := mcp.NewManager(mcp.ManagerOptions{
			DataDir:     t.TempDir(),
			EnvProvider: func() []string { return nil },
			TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
				mt := &memTransport{}
				mt.onSend = func(m *memTransport, msg transport.Message) error {
					if msg.IsResponse() {
						elicitResp <- msg
						return nil
					}
					if msg.Method == "tools/call" {
						var p struct {
							Arguments map[string]any `json:"arguments"`
						}
						_ = json.Unmarshal(msg.Params, &p)
						id := msg.ID
						tag, _ := p.Arguments["tag"].(string)
						go func() {
							if tag == "A" {
								startedA <- struct{}{}
								<-releaseA
							} else {
								startedB <- struct{}{}
								<-releaseB
							}
							res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": tag}}})
							m.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
						}()
						return nil
					}
					return standardMemResponder(tools, nil)(m, msg)
				}
				activeTr = mt
				return mt, nil
			},
			ElicitHandler: func(context.Context, mcp.ElicitContext) (mcp.ElicitAnswer, error) {
				elicitHits.Add(1)
				return mcp.ElicitAnswer{Action: mcp.ElicitAccept, Content: map[string]any{"ok": true}}, nil
			},
		})
		defer func() { _ = mgr.CloseAll(context.Background()) }()

		srv := mcp.ServerConfig{ID: "s-ov", Name: "overlap", Transport: mcp.TransportStdio, Command: "m", Enabled: true}
		mgr.Sync([]mcp.ServerConfig{srv}, false)
		waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) > 0 }, "connected")

		go func() {
			defer close(doneA)
			_ = mgr.CallTool(context.Background(), "mcp__overlap__hold", map[string]any{"tag": "A"}, mcp.ToolRunContext{SessionID: "sess-A", CallID: "cA"})
		}()
		<-startedA

		var wgB sync.WaitGroup
		wgB.Add(1)
		go func() {
			defer wgB.Done()
			_ = mgr.CallTool(context.Background(), "mcp__overlap__hold", map[string]any{"tag": "B"}, mcp.ToolRunContext{SessionID: "sess-B", CallID: "cB"})
		}()
		<-startedB

		close(releaseA)
		<-doneA

		activeTr.Emit(transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`"el-late"`), Method: "elicitation/create", Params: elicitRaw})
		select {
		case reply := <-elicitResp:
			if !strings.Contains(string(reply.Result), `"action":"decline"`) {
				t.Fatalf("late elicitation after overlap must auto-decline, got %s", string(reply.Result))
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for auto-decline reply")
		}
		if elicitHits.Load() != 0 {
			t.Fatalf("ElicitHandler must NOT be called for overlapped session, got %d hits", elicitHits.Load())
		}

		close(releaseB)
		wgB.Wait()
	})

	// --- 子测试 4：锁前 TOCTOU，第二张表单等锁期间调用切换为另一个调用，拿锁后二次校验必须 decline ---
	t.Run("toctou_owner_changed_while_waiting_elicit_lock", func(t *testing.T) {
		elicit1Entered := make(chan struct{}, 1)
		releaseCall1 := make(chan struct{})
		call1Done := make(chan struct{})
		call2Started := make(chan struct{}, 1)
		releaseCall2 := make(chan struct{})

		replies := make(chan transport.Message, 4)
		var handlerSessions sync.Mutex
		var seenSessions []string

		var activeTr *memTransport
		tools := []map[string]any{{"name": "hold", "description": "hold"}}
		mgr := mcp.NewManager(mcp.ManagerOptions{
			DataDir:     t.TempDir(),
			EnvProvider: func() []string { return nil },
			TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
				mt := &memTransport{}
				mt.onSend = func(m *memTransport, msg transport.Message) error {
					if msg.IsResponse() {
						replies <- msg
						return nil
					}
					if msg.Method == "tools/call" {
						var p struct {
							Arguments map[string]any `json:"arguments"`
						}
						_ = json.Unmarshal(msg.Params, &p)
						id := msg.ID
						tag, _ := p.Arguments["tag"].(string)
						go func() {
							if tag == "first" {
								<-releaseCall1
							} else {
								call2Started <- struct{}{}
								<-releaseCall2
							}
							res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": tag}}})
							m.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
						}()
						return nil
					}
					return standardMemResponder(tools, nil)(m, msg)
				}
				activeTr = mt
				return mt, nil
			},
			ElicitHandler: func(ctx context.Context, req mcp.ElicitContext) (mcp.ElicitAnswer, error) {
				handlerSessions.Lock()
				seenSessions = append(seenSessions, req.SessionID)
				handlerSessions.Unlock()
				if req.SessionID != "sess-first" {
					return mcp.ElicitAnswer{Action: mcp.ElicitCancel}, nil
				}
				select {
				case elicit1Entered <- struct{}{}:
				default:
				}
				<-ctx.Done()
				return mcp.ElicitAnswer{Action: mcp.ElicitCancel}, ctx.Err()
			},
		})
		defer func() { _ = mgr.CloseAll(context.Background()) }()

		srv := mcp.ServerConfig{ID: "s-toctou", Name: "toctou", Transport: mcp.TransportStdio, Command: "m", Enabled: true}
		mgr.Sync([]mcp.ServerConfig{srv}, false)
		waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) > 0 }, "connected")

		// 启动调用 1，并发出 E1（占用 sl.elicitMu）与 E2（过预检后排队等 sl.elicitMu）。
		go func() {
			defer close(call1Done)
			_ = mgr.CallTool(context.Background(), "mcp__toctou__hold", map[string]any{"tag": "first"}, mcp.ToolRunContext{SessionID: "sess-first", CallID: "c1"})
		}()
		waitUntil(t, 2*time.Second, func() bool { return activeTr != nil }, "transport ready")

		// 等 E1 成功进入 ElicitHandler（此时调用 1 必然已在 activeCalls 中）。
		el1Sent := false
		waitUntil(t, 2*time.Second, func() bool {
			if !el1Sent {
				activeTr.Emit(transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`"el-1"`), Method: "elicitation/create", Params: elicitRaw})
				el1Sent = true
			}
			select {
			case <-elicit1Entered:
				return true
			case r := <-replies:
				// 若调用 1 尚未登记完成就早到，重试发送一次即可。
				_ = r
				el1Sent = false
				return false
			default:
				return false
			}
		}, "E1 entered handler")

		// 发 E2：此时调用 1 仍是唯一活跃调用，E2 过预检并排队等 sl.elicitMu。
		activeTr.Emit(transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`"el-2"`), Method: "elicitation/create", Params: elicitRaw})

		// 结束调用 1（自动取消 E1 并从 activeCalls 移除调用 1），随后立即启动调用 2（sess-second）。
		close(releaseCall1)
		<-call1Done

		var wg2 sync.WaitGroup
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			_ = mgr.CallTool(context.Background(), "mcp__toctou__hold", map[string]any{"tag": "second"}, mcp.ToolRunContext{SessionID: "sess-second", CallID: "c2"})
		}()
		<-call2Started

		// 收集 E1 与 E2 的回复：E2 拿到锁后二次校验必须发现原 sole 已变更，自动 decline 且绝不弹给 sess-second！
		gotDeclineForE2 := false
		for i := 0; i < 2; i++ {
			select {
			case rep := <-replies:
				if string(rep.ID) == `"el-2"` && strings.Contains(string(rep.Result), `"action":"decline"`) {
					gotDeclineForE2 = true
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for E1/E2 replies")
			}
		}
		if !gotDeclineForE2 {
			t.Fatalf("expected E2 to auto-decline after TOCTOU call swap")
		}
		handlerSessions.Lock()
		for _, sid := range seenSessions {
			if sid == "sess-second" {
				handlerSessions.Unlock()
				t.Fatalf("TOCTOU bug: queued elicitation from sess-first leaked to sess-second")
			}
		}
		handlerSessions.Unlock()

		close(releaseCall2)
		wg2.Wait()
	})
}
