// peer_dispatch.go 实现四通道入站请求的统一安全派发（工具、命令、拦截器、提及与供应商源）。
package pluginsdk

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	maxPendingOrderedHooksPerSession = 256
	maxPendingOrderedHooksTotal      = 2048
	// 为高频 telemetry.event 设立 75% 独立子预算，确保遥测洪峰绝不挤掉剩余 25% 预留给关键生命周期终态事件的容量。
	maxPendingTelemetryHooksPerSession = maxPendingOrderedHooksPerSession * 3 / 4
	maxPendingTelemetryHooksTotal      = maxPendingOrderedHooksTotal * 3 / 4
)

type orderedHookBucket struct {
	pending          []pluginapi.HookEvent
	telemetryPending int
	draining         bool
}

// orderedHookQueue 为存在因果顺序关系的会话与回合异步事件提供按 sessionId 隔离的有界 FIFO 串行派发，
// 避免与 ui.rpc 争抢 channelUIEvent 并发槽位、避免乱序到达，并通过遥测子预算防止遥测洪峰挤掉关键终态。
type orderedHookQueue struct {
	mu               sync.Mutex
	closed           bool
	totalPending     int
	telemetryPending int
	buckets          map[string]*orderedHookBucket
	peer             *peer
}

func newOrderedHookQueue(p *peer) *orderedHookQueue {
	return &orderedHookQueue{
		buckets: make(map[string]*orderedHookBucket),
		peer:    p,
	}
}

func isOrderedSessionHook(ev pluginapi.HookEvent) bool {
	if ev.SessionID == "" {
		return false
	}
	switch ev.Name {
	case pluginapi.EventSessionOpened,
		pluginapi.EventSessionClosed,
		pluginapi.EventSessionArchived,
		pluginapi.EventSessionDeleted,
		pluginapi.EventSessionTruncated,
		pluginapi.EventTurnStarted,
		pluginapi.EventTurnFinished,
		pluginapi.EventTelemetry:
		return true
	default:
		return false
	}
}

func (q *orderedHookQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.totalPending = 0
	q.telemetryPending = 0
	clear(q.buckets)
	q.mu.Unlock()
}

func (q *orderedHookQueue) enqueue(ev pluginapi.HookEvent) {
	sid := ev.SessionID
	isTelemetry := ev.Name == pluginapi.EventTelemetry
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	// 先在创建 bucket 前校验总容量与遥测子预算，避免高压拒收时按新 sessionId 残留空 bucket。
	b := q.buckets[sid]
	bucketPending := 0
	bucketTelemetry := 0
	if b != nil {
		bucketPending = len(b.pending)
		bucketTelemetry = b.telemetryPending
	}
	if bucketPending >= maxPendingOrderedHooksPerSession || q.totalPending >= maxPendingOrderedHooksTotal {
		q.mu.Unlock()
		q.peer.server.droppedEvents.Add(1)
		return
	}
	if isTelemetry && (bucketTelemetry >= maxPendingTelemetryHooksPerSession || q.telemetryPending >= maxPendingTelemetryHooksTotal) {
		q.mu.Unlock()
		q.peer.server.droppedEvents.Add(1)
		return
	}

	startWorker := false
	if b == nil || !b.draining {
		if !q.peer.tryAddBusiness() {
			q.mu.Unlock()
			return
		}
		if b == nil {
			b = &orderedHookBucket{}
			q.buckets[sid] = b
		}
		b.draining = true
		startWorker = true
	}
	b.pending = append(b.pending, ev)
	q.totalPending++
	if isTelemetry {
		b.telemetryPending++
		q.telemetryPending++
	}
	q.mu.Unlock()
	if startWorker {
		go q.drain(sid, b)
	}
}

func (q *orderedHookQueue) drain(sid string, b *orderedHookBucket) {
	defer q.peer.businessWG.Done()
	for {
		q.mu.Lock()
		if q.closed || q.peer.sessionCtx.Err() != nil || len(b.pending) == 0 {
			if !q.closed && len(b.pending) > 0 {
				q.totalPending -= len(b.pending)
				q.telemetryPending -= b.telemetryPending
				clear(b.pending)
				b.pending = nil
				b.telemetryPending = 0
			}
			b.draining = false
			if len(b.pending) == 0 {
				delete(q.buckets, sid)
			}
			q.mu.Unlock()
			return
		}
		ev := b.pending[0]
		b.pending[0] = pluginapi.HookEvent{}
		b.pending = b.pending[1:]
		q.totalPending--
		if ev.Name == pluginapi.EventTelemetry {
			b.telemetryPending--
			q.telemetryPending--
		}
		if len(b.pending) == 0 && cap(b.pending) > 64 {
			b.pending = nil
		}
		q.mu.Unlock()

		q.runHookSafely(ev)
	}
}

func (q *orderedHookQueue) runHookSafely(ev pluginapi.HookEvent) {
	defer func() {
		if r := recover(); r != nil {
			q.peer.logPanic("hook.event", r)
		}
	}()
	q.peer.dispatchHookEvent(q.peer.sessionCtx, ev)
}

func (p *peer) dispatchRequest(reqCtx context.Context, env pluginapi.Envelope, ch channelKind, reqCancel context.CancelFunc) {
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		reqCancel()
		p.mu.Lock()
		delete(p.activeInbound, env.ID)
		if p.inFlight[ch] > 0 {
			p.inFlight[ch]--
		}
		p.mu.Unlock()
	}
	defer release()

	var (
		respBody json.RawMessage
		callErr  *pluginapi.Error
	)

	func() {
		defer func() {
			if r := recover(); r != nil {
				callErr = pluginapi.NewError(pluginapi.CodeHandlerError, "handler panicked")
			}
		}()
		respBody, callErr = p.executeRequestOp(reqCtx, env)
	}()

	// 在 p.mu 临界区内先将终态响应入单 FIFO 写队列再释放通道并发槽位，
	// 防止宿主收到响应后紧邻发出的下一次请求在并发上限为 1 时误撞 CodeBusy。
	reqCancel()
	p.mu.Lock()
	if callErr != nil {
		p.sendResponseError(env.ID, callErr)
	} else if err := p.sendOK(env.ID, respBody, false, nil); err != nil {
		p.sendResponseError(env.ID, toPluginError(err, pluginapi.CodeBusy))
	}
	delete(p.activeInbound, env.ID)
	if p.inFlight[ch] > 0 {
		p.inFlight[ch]--
	}
	released = true
	p.mu.Unlock()
}

func (p *peer) executeRequestOp(reqCtx context.Context, env pluginapi.Envelope) (json.RawMessage, *pluginapi.Error) {
	switch env.Op {
	case pluginapi.OpToolCall:
		return p.execToolCall(reqCtx, env)
	case pluginapi.OpCommandList:
		return p.execCommandList(reqCtx, env)
	case pluginapi.OpCommandExec:
		return p.execCommandExec(reqCtx, env)
	case pluginapi.OpHookIntercept:
		return p.execHookIntercept(reqCtx, env)
	case pluginapi.OpMentionQuery:
		return p.execMentionQuery(reqCtx, env)
	case pluginapi.OpProviderList, pluginapi.OpProviderSave, pluginapi.OpProviderRemove, pluginapi.OpProviderFailed, pluginapi.OpProviderToken:
		return p.execProviderOp(reqCtx, env)
	case pluginapi.OpResourceList, pluginapi.OpResourceRead:
		return p.execResourceOp(reqCtx, env)
	case pluginapi.OpServiceCall:
		return p.execServiceCall(reqCtx, env)
	case pluginapi.OpUIMount:
		return p.execUIMount(reqCtx, env)
	case pluginapi.OpUIUnmount:
		return p.execUIUnmount(reqCtx, env)
	case pluginapi.OpUIRPC:
		return p.execUIRPC(reqCtx, env)
	case pluginapi.OpUIAction:
		return p.execUIAction(reqCtx, env)
	case pluginapi.OpHostCallback:
		return p.execHostCallbackRequest(reqCtx, env)
	case pluginapi.OpEngineModels, pluginapi.OpEngineTurnStart, pluginapi.OpEngineTurnSteer, pluginapi.OpEngineTurnPermission:
		return p.execEngineOp(reqCtx, env)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported operation")
	}
}

func (p *peer) execToolCall(reqCtx context.Context, env pluginapi.Envelope) (json.RawMessage, *pluginapi.Error) {
	call, err := pluginapi.DecodeToolCall(env.Body)
	if err != nil {
		return nil, toPluginError(err, pluginapi.CodeInvalidArgument)
	}
	fn, schema, ok := p.server.lookupTool(call.Tool)
	if !ok {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "tool not registered")
	}
	if len(schema) == 0 || pluginapi.ValidateJSONSchema(schema) != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidManifest, "tool input schema is not bound")
	}
	if err := pluginapi.ValidateJSONValue(schema, call.Input); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "tool input failed schema validation")
	}

	scope := &callScope{
		requestID: env.ID,
		callID:    call.CallID,
		sessionID: call.SessionID,
	}
	scope.active.Store(true)
	defer scope.active.Store(false)

	run := ToolRun{Call: call, Host: p.host}
	res, err := fn(withCallScope(reqCtx, scope), run)
	if err != nil {
		return nil, mapHandlerError(reqCtx, err)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode tool result")
	}
	if _, err := pluginapi.DecodeToolResult(encoded); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "tool result violates v2 schema")
	}
	return encoded, nil
}

func (p *peer) execCommandList(reqCtx context.Context, env pluginapi.Envelope) (json.RawMessage, *pluginapi.Error) {
	if err := pluginapi.DecodeEmptyObject(env.Body); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "command.list body must be {}")
	}
	p.server.mu.RLock()
	fn := p.server.onCommandList
	manifestCmds := append([]pluginapi.CommandDecl(nil), p.server.manifestCommands...)
	p.server.mu.RUnlock()

	if fn == nil {
		if len(manifestCmds) > 0 {
			encoded, err := json.Marshal(pluginapi.CommandListResponse{Commands: manifestCmds})
			if err != nil {
				return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode command list")
			}
			return encoded, nil
		}
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "command list handler not registered")
	}

	scope := &callScope{requestID: env.ID}
	scope.active.Store(true)
	defer scope.active.Store(false)

	cmds, err := fn(withCallScope(reqCtx, scope), p.host)
	if err != nil {
		return nil, mapHandlerError(reqCtx, err)
	}
	if cmds == nil {
		cmds = []pluginapi.CommandDecl{}
	}
	encoded, err := json.Marshal(pluginapi.CommandListResponse{Commands: cmds})
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode command list")
	}
	return encoded, nil
}

func (p *peer) execCommandExec(reqCtx context.Context, env pluginapi.Envelope) (json.RawMessage, *pluginapi.Error) {
	var req pluginapi.CommandExecRequest
	if err := decodeStrictStruct(env.Body, &req); err != nil || req.Command == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid command.exec request")
	}
	fn := p.server.lookupCommand(req.Prefix, req.Command)
	if fn == nil {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "command handler not registered")
	}

	scope := &callScope{requestID: env.ID, sessionID: req.SessionID}
	scope.active.Store(true)
	defer scope.active.Store(false)

	res, err := fn(withCallScope(reqCtx, scope), req, p.host)
	if err != nil {
		return nil, mapHandlerError(reqCtx, err)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode command.exec response")
	}
	return encoded, nil
}

func (p *peer) execHookIntercept(reqCtx context.Context, env pluginapi.Envelope) (json.RawMessage, *pluginapi.Error) {
	req, err := pluginapi.DecodeHookInterceptRequest(env.Body)
	if err != nil {
		return nil, toPluginError(err, pluginapi.CodeInvalidArgument)
	}
	fn := p.server.lookupIntercept(req.Hook, req.Phase)
	if fn == nil {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "interceptor handler not registered")
	}

	scope := &callScope{requestID: env.ID, sessionID: req.SessionID}
	scope.active.Store(true)
	defer scope.active.Store(false)

	res, err := fn(withCallScope(reqCtx, scope), req, p.host)
	if err != nil {
		return nil, mapHandlerError(reqCtx, err)
	}
	if trimmed := bytes.TrimSpace(res.Patch); len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		res.Patch = nil
	} else {
		res.Patch = trimmed
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode hook.intercept response")
	}
	if _, err := pluginapi.DecodeHookInterceptResponse(encoded); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "hook.intercept response violates v2 schema")
	}
	if req.Hook == pluginapi.InterceptModelContext && len(res.Patch) > 0 {
		if _, err := pluginapi.DecodeModelContextPatch(res.Patch); err != nil {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "model.context patch violates v2.13 schema: "+err.Error())
		}
	}
	return encoded, nil
}

func (p *peer) execMentionQuery(reqCtx context.Context, env pluginapi.Envelope) (json.RawMessage, *pluginapi.Error) {
	var req pluginapi.MentionQueryRequest
	if err := decodeStrictStruct(env.Body, &req); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid mention.query request")
	}
	p.server.mu.RLock()
	fn := p.server.onMention
	p.server.mu.RUnlock()
	if fn == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "mention handler not registered")
	}

	scope := &callScope{requestID: env.ID, sessionID: req.SessionID}
	scope.active.Store(true)
	defer scope.active.Store(false)

	res, err := fn(withCallScope(reqCtx, scope), req, p.host)
	if err != nil {
		return nil, mapHandlerError(reqCtx, err)
	}
	if res.Items == nil {
		res.Items = []pluginapi.MentionCandidate{}
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode mention.query response")
	}
	return encoded, nil
}

func (p *peer) execProviderOp(reqCtx context.Context, env pluginapi.Envelope) (json.RawMessage, *pluginapi.Error) {
	p.server.mu.RLock()
	h := p.server.providers
	p.server.mu.RUnlock()
	if h == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "provider handlers not registered")
	}

	scope := &callScope{requestID: env.ID}
	scope.active.Store(true)
	defer scope.active.Store(false)
	ctx := withCallScope(reqCtx, scope)

	switch env.Op {
	case pluginapi.OpProviderList:
		if err := pluginapi.DecodeEmptyObject(env.Body); err != nil {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "provider.list body must be {}")
		}
		if h.List == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "provider.list handler not registered")
		}
		list, err := h.List(ctx, p.host)
		if err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		if list == nil {
			list = []pluginapi.ProviderInfo{}
		}
		encoded, err := json.Marshal(pluginapi.ProviderListResponse{Providers: list})
		if err != nil {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode provider list")
		}
		return encoded, nil

	case pluginapi.OpProviderSave:
		if h.Save == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "provider.save handler not registered")
		}
		var req pluginapi.ProviderSaveRequest
		if err := decodeStrictStruct(env.Body, &req); err != nil || req.Provider.ID == "" || req.Provider.Name == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid provider.save request")
		}
		if err := h.Save(ctx, req, p.host); err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		return json.RawMessage(`{}`), nil

	case pluginapi.OpProviderRemove:
		if h.Remove == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "provider.remove handler not registered")
		}
		var req pluginapi.ProviderRemoveRequest
		if err := decodeStrictStruct(env.Body, &req); err != nil || req.ProviderID == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid provider.remove request")
		}
		if err := h.Remove(ctx, req, p.host); err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		return json.RawMessage(`{}`), nil

	case pluginapi.OpProviderFailed:
		if h.Failed == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "provider.failed handler not registered")
		}
		var req pluginapi.ProviderFailedRequest
		if err := decodeStrictStruct(env.Body, &req); err != nil || req.ProviderID == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid provider.failed request")
		}
		if err := h.Failed(ctx, req, p.host); err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		return json.RawMessage(`{}`), nil

	case pluginapi.OpProviderToken:
		if h.Token == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "provider.token handler not registered")
		}
		var req pluginapi.ProviderTokenRequest
		if err := decodeStrictStruct(env.Body, &req); err != nil || req.ProviderID == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid provider.token request")
		}
		resp, err := h.Token(ctx, req, p.host)
		if err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		if resp.Token == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "provider.token returned empty token")
		}
		encoded, err := json.Marshal(resp)
		if err != nil {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode provider token response")
		}
		return encoded, nil

	default:
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported provider operation")
	}
}

func (p *peer) execHostCallbackRequest(reqCtx context.Context, env pluginapi.Envelope) (json.RawMessage, *pluginapi.Error) {
	req, err := pluginapi.DecodeHostCallbackRequest(env.Body)
	if err != nil {
		return nil, toPluginError(err, pluginapi.CodeInvalidArgument)
	}
	scope := &callScope{requestID: env.ID, sessionID: req.SessionID}
	scope.active.Store(true)
	defer scope.active.Store(false)
	ctx := withCallScope(reqCtx, scope)

	switch req.Name {
	case pluginapi.CallbackAlarmFired:
		p.server.mu.RLock()
		fn := p.server.onAlarm
		p.server.mu.RUnlock()
		if fn == nil {
			return nil, pluginapi.NewError(pluginapi.CodeNotFound, "alarm callback handler not registered")
		}
		var payload pluginapi.AlarmFiredPayload
		if len(req.Payload) > 0 {
			if err := json.Unmarshal(req.Payload, &payload); err != nil {
				return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid alarm.fired payload")
			}
		}
		if err := fn(ctx, payload, p.host); err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		return json.RawMessage(`{}`), nil

	case pluginapi.CallbackNotificationClicked:
		p.server.mu.RLock()
		fn := p.server.onNotificationClick
		p.server.mu.RUnlock()
		if fn == nil {
			return nil, pluginapi.NewError(pluginapi.CodeNotFound, "notification click callback handler not registered")
		}
		var payload pluginapi.NotificationClickedPayload
		if len(req.Payload) > 0 {
			if err := json.Unmarshal(req.Payload, &payload); err != nil {
				return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid notification.clicked payload")
			}
		}
		if err := fn(ctx, payload, p.host); err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		return json.RawMessage(`{}`), nil

	case pluginapi.CallbackShortcutTriggered:
		p.server.mu.RLock()
		fn := p.server.onShortcut
		p.server.mu.RUnlock()
		if fn == nil {
			return nil, pluginapi.NewError(pluginapi.CodeNotFound, "shortcut callback handler not registered")
		}
		var payload pluginapi.ShortcutTriggeredEvent
		if len(req.Payload) == 0 || json.Unmarshal(req.Payload, &payload) != nil || payload.ID == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid shortcut.triggered payload")
		}
		if err := fn(ctx, payload, p.host); err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		return json.RawMessage(`{}`), nil

	case pluginapi.CallbackTurnRecovered:
		p.server.mu.RLock()
		fn := p.server.onTurnRecovered
		p.server.mu.RUnlock()
		if fn == nil {
			return nil, pluginapi.NewError(pluginapi.CodeNotFound, "turn recovered callback handler not registered")
		}
		payload, err := pluginapi.DecodeTurnRecoveredPayload(req)
		if err != nil {
			return nil, toPluginError(err, pluginapi.CodeInvalidArgument)
		}
		if err := fn(ctx, req, payload, p.host); err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		return json.RawMessage(`{}`), nil

	case pluginapi.CallbackAppQuitting:
		p.server.mu.RLock()
		fn := p.server.onAppQuitting
		p.server.mu.RUnlock()
		if fn == nil {
			return nil, pluginapi.NewError(pluginapi.CodeNotFound, "app quitting callback handler not registered")
		}
		if err := fn(ctx, p.host); err != nil {
			return nil, mapHandlerError(reqCtx, err)
		}
		return json.RawMessage(`{}`), nil

	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported host callback")
	}
}
