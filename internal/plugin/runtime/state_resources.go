// state_resources.go 实现会话桥接状态（sessionBridgeState）、默认 capext.ResourceBridge 委托、
// 清单 resources 自动注册/注销、会话归属与删前快照缓存以及双向 state.sync 状态同步通道。
package pluginruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/session"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/agentbridge"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	stateSyncSendTimeout = 3 * time.Second
	shortcutWakeTimeout  = 15 * time.Second
)

// sessionBridgeState 封装会话归属/删前快照/遥测序号缓存、清单资源路由、媒体解析与 UI/状态同步桥接钩子。
type sessionBridgeState struct {
	// manifestResMu 串行化清单声明 scheme:// 资源向能力路由器的注册与注销，严格位于 mu 之外。
	manifestResMu sync.Mutex

	mu                        sync.RWMutex
	resourceRouterBound       bool
	manifestResources         map[string]map[string]string
	setSurfaces               func([]pluginsurface.Surface)
	htmlStateSyncCb           func(pluginID, topic string, payload any)
	hostActionGestureVerifier func(pluginID, generation, surfaceID, actionID, targetID, token string) bool
	shortcutGestureIssuer     func(pluginID, actionID string) string
	onActionResult            func(owner, generation, surfaceID, sessionID, docID string, revision uint64, success bool)
	uiBridge                  uiBridgeCallbacks
	stateSyncFn               func(ctx context.Context, pluginID string, body pluginapi.StateSyncBody) error
	sessionOwnerFn            func(ctx context.Context, sessionID string) string
	mediaRefResolver          agentbridge.MediaRefResolver

	onTermStreamClosed atomic.Pointer[func(pluginID, streamID string)]
	ownedSessCache     sync.Map // sessionID(string) -> persisted Summary.Owner (pluginID)
	creatorWakeTargets sync.Map // sessionID(string) -> non-owned creator pluginID (wake only, never grants owned read)
	deletedSnapCache   sync.Map // sessionID(string) -> deletedSessionCacheEntry
	recoveredTurnAcks  sync.Map // "sid\x00tid\x00pid" -> struct{}
	telemetrySeq       sync.Map // sessionID(string) -> *sessionTelemetrySeq
	sessionStore       atomic.Pointer[session.Store]
	stateSyncSeq       atomic.Uint64
}

type stateSyncSender interface {
	SendStateSync(ctx context.Context, pluginID string, body pluginapi.StateSyncBody) error
}

type shortcutCallbackSender interface {
	EnsureReady(ctx context.Context, pluginID string) (string, error)
	DeliverCallback(ctx context.Context, pluginID string, cb pluginapi.HostCallbackRequest) error
}

// hostResourceBridge 是 BindExtendedCapabilities 的默认 capext.ResourceBridge 实现，
// 将只读 scheme:// 资源列举与读取透明委托至 pluginhost.Host。
type hostResourceBridge struct {
	host *pluginhost.Host
}

var _ capext.ResourceBridge = hostResourceBridge{}

func (b hostResourceBridge) ListResources(ctx context.Context, pluginID, scheme, prefix string) (json.RawMessage, error) {
	if b.host == nil {
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin host unavailable")
	}
	resp, err := b.host.ListResources(ctx, pluginID, pluginapi.ResourceListRequest{
		Scheme: strings.TrimSpace(scheme),
		Prefix: strings.TrimSpace(prefix),
	})
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode resource list response")
	}
	return json.RawMessage(raw), nil
}

func (b hostResourceBridge) ReadResource(ctx context.Context, pluginID, uri string) (string, []byte, error) {
	if b.host == nil {
		return "", nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin host unavailable")
	}
	resp, err := b.host.ReadResource(ctx, pluginID, pluginapi.ResourceReadRequest{
		URI: strings.TrimSpace(uri),
	})
	if err != nil {
		return "", nil, err
	}
	content := []byte(resp.Text)
	if len(content) == 0 && strings.TrimSpace(resp.MediaURI) != "" {
		content = []byte(strings.TrimSpace(resp.MediaURI))
	}
	return strings.TrimSpace(resp.MimeType), content, nil
}

func (rt *Runtime) syncManifestResources(cat pluginhost.Catalog) []syncDeferredError {
	if rt == nil || rt.capRouter == nil {
		return nil
	}
	rt.sessions.manifestResMu.Lock()
	defer rt.sessions.manifestResMu.Unlock()

	rt.sessions.mu.Lock()
	if !rt.sessions.resourceRouterBound {
		rt.sessions.mu.Unlock()
		return nil
	}
	prev := make(map[string]map[string]string, len(rt.sessions.manifestResources))
	for pid, schemes := range rt.sessions.manifestResources {
		prev[pid] = maps.Clone(schemes)
	}
	rt.sessions.mu.Unlock()

	desired := make(map[string]map[string]string)
	for _, p := range cat.Plugins {
		if isUntrustedBuiltinNamespaceSpoof(p) || p.Status != pluginhost.StatusEnabled || p.UserDisabled || len(p.Resources) == 0 {
			continue
		}
		for _, decl := range p.Resources {
			scheme := strings.ToLower(strings.TrimSpace(decl.Scheme))
			if scheme == "" {
				continue
			}
			if desired[p.ID] == nil {
				desired[p.ID] = make(map[string]string, len(p.Resources))
			}
			desired[p.ID][scheme] = strings.TrimSpace(decl.Description)
		}
	}

	var deferredErrs []syncDeferredError
	// 先注销已停用、已移除或从清单删除的 scheme，确保接管方随后注册不会触发归属冲突。
	for _, pid := range slices.Sorted(maps.Keys(prev)) {
		for _, scheme := range slices.Sorted(maps.Keys(prev[pid])) {
			if _, stillWanted := desired[pid][scheme]; stillWanted {
				continue
			}
			err := rt.invokeResourceRegister(pid, "unregister", scheme, "")
			if err != nil {
				var perr *pluginapi.Error
				if !errors.As(err, &perr) || perr.Code != pluginapi.CodeNotFound {
					// 因为持有 manifestResMu（以及调用方可能持有 syncMu），错误推迟至锁外统一上报。
					deferredErrs = append(deferredErrs, syncDeferredError{op: "resource unregister:" + pid, err: err})
				}
			}
			delete(prev[pid], scheme)
		}
		if len(prev[pid]) == 0 {
			delete(prev, pid)
		}
	}

	for _, pid := range slices.Sorted(maps.Keys(desired)) {
		for _, scheme := range slices.Sorted(maps.Keys(desired[pid])) {
			desc := desired[pid][scheme]
			if existingDesc, exists := prev[pid][scheme]; exists && existingDesc == desc {
				continue
			}
			if err := rt.invokeResourceRegister(pid, "register", scheme, desc); err != nil {
				deferredErrs = append(deferredErrs, syncDeferredError{op: "resource register:" + pid, err: err})
				continue
			}
			if prev[pid] == nil {
				prev[pid] = make(map[string]string)
			}
			prev[pid][scheme] = desc
		}
	}

	rt.sessions.mu.Lock()
	if rt.sessions.resourceRouterBound {
		rt.sessions.manifestResources = prev
	}
	rt.sessions.mu.Unlock()
	return deferredErrs
}

func (rt *Runtime) invokeResourceRegister(pluginID, action, scheme, desc string) error {
	if rt == nil || rt.capRouter == nil {
		return nil
	}
	payload, err := json.Marshal(struct {
		Action      string `json:"action"`
		Scheme      string `json:"scheme"`
		Description string `json:"description,omitempty"`
	}{
		Action:      action,
		Scheme:      scheme,
		Description: desc,
	})
	if err != nil {
		return err
	}
	_, err = rt.capRouter.Invoke(rt.workerBaseCtx(), capgate.Request{
		Caller: capgate.CallerIdentity{
			PluginID:     pluginID,
			Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapResourcesRegister}},
		},
		Capability: pluginapi.CapResourcesRegister,
		Action:     action,
		Payload:    payload,
	})
	return err
}

func normalizeStateSyncScope(scope string) string {
	switch strings.TrimSpace(scope) {
	case "settings":
		return "settings"
	case "store":
		return "store"
	case "session_store", "sessionStore":
		return "sessionStore"
	default:
		return ""
	}
}

func (rt *Runtime) onCapStateChanged(pluginID, scope, sessionID, key string) {
	if rt == nil || rt.host == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	wireScope := normalizeStateSyncScope(scope)
	if pid == "" || wireScope == "" {
		return
	}
	parent := rt.workerBaseCtx()
	if parent.Err() != nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	k := strings.TrimSpace(key)
	rev := rt.sessions.stateSyncSeq.Add(1)

	if !rt.lifecycle.tryAddStateSyncWorker() {
		return
	}

	go func() {
		defer rt.lifecycle.stateSyncWG.Done()
		if parent.Err() != nil {
			return
		}
		sctx, cancel := context.WithTimeout(parent, stateSyncSendTimeout)
		defer cancel()

		dataRaw, eventPayload := rt.buildStateChangedPayload(sctx, pid, wireScope, sid, k, rev)
		if _, running := rt.host.InstanceGen(pid); running {
			body := pluginapi.StateSyncBody{
				Scope:     wireScope,
				SessionID: sid,
				Revision:  rev,
				Data:      dataRaw,
			}
			if err := rt.sendStateSyncToPlugin(sctx, pid, body); err != nil {
				rt.reportError("state.sync:"+pid, err)
			}
		}
		rt.dispatchHTMLStateSync(pid, wireScope, eventPayload)
	}()
}

func (rt *Runtime) buildStateChangedPayload(ctx context.Context, pluginID, wireScope, sessionID, key string, rev uint64) (json.RawMessage, map[string]any) {
	payload := map[string]any{
		"scope":    wireScope,
		"revision": rev,
		"key":      key,
	}
	if sessionID != "" {
		payload["sessionId"] = sessionID
	}
	if key != "" && rt.capRouter != nil {
		if raw, err := rt.readStateSyncKey(ctx, pluginID, wireScope, sessionID, key); err == nil {
			var box struct {
				Found bool            `json:"found"`
				Value json.RawMessage `json:"value"`
			}
			if json.Unmarshal(raw, &box) == nil {
				payload["found"] = box.Found
				if box.Found && len(box.Value) > 0 {
					var val any
					if json.Unmarshal(box.Value, &val) == nil {
						payload["value"] = val
					}
				}
			}
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil || len(raw) > pluginapi.MaxPayloadBytes {
		fallback := map[string]any{"scope": wireScope, "revision": rev, "key": key, "truncated": true}
		if sessionID != "" {
			fallback["sessionId"] = sessionID
		}
		raw, _ = json.Marshal(fallback)
		return json.RawMessage(raw), fallback
	}
	return json.RawMessage(raw), payload
}

func (rt *Runtime) readStateSyncKey(ctx context.Context, pluginID, wireScope, sessionID, key string) (json.RawMessage, error) {
	var readCap pluginapi.Capability
	body := map[string]any{"key": key}
	switch wireScope {
	case "settings":
		readCap = pluginapi.CapSettingsRead
	case "store":
		readCap = pluginapi.CapStoreRead
	case "sessionStore":
		readCap = pluginapi.CapSessionStoreRead
		body["sessionId"] = sessionID
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported state sync scope")
	}
	rawReq, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return rt.capRouter.Invoke(ctx, capgate.Request{
		Caller: capgate.CallerIdentity{
			PluginID:     pluginID,
			Capabilities: []pluginapi.CapabilityGrant{{Name: readCap}},
		},
		Capability: readCap,
		Action:     "get",
		SessionID:  sessionID,
		Payload:    rawReq,
	})
}

func (rt *Runtime) sendStateSyncToPlugin(ctx context.Context, pluginID string, body pluginapi.StateSyncBody) error {
	rt.sessions.mu.RLock()
	customFn := rt.sessions.stateSyncFn
	rt.sessions.mu.RUnlock()
	if customFn != nil {
		return customFn(ctx, pluginID, body)
	}
	if sender, ok := any(rt.host).(stateSyncSender); ok && sender != nil {
		return sender.SendStateSync(ctx, pluginID, body)
	}
	return nil
}

// SetLocale 同步更新插件启动语言，已运行实例由宿主在后台合并通知。
func (rt *Runtime) SetLocale(locale string) {
	if rt == nil || rt.host == nil || rt.lifecycle.closing.Load() {
		return
	}
	rt.host.SetLocale(rt.workerBaseCtx(), locale)
}

// SetShortcutGestureIssuer 绑定全局快捷键唤醒休眠插件后用于补签单源手势令牌的回调。
func (rt *Runtime) SetShortcutGestureIssuer(fn func(pluginID, actionID string) string) {
	if rt == nil {
		return
	}
	rt.sessions.mu.Lock()
	rt.sessions.shortcutGestureIssuer = fn
	rt.sessions.mu.Unlock()
}

// EnsurePluginReady 按需唤醒指定已启用外部插件并完成握手，供首次热键引导等宿主场景复用。
func (rt *Runtime) EnsurePluginReady(ctx context.Context, pluginID string) (string, error) {
	if rt == nil || rt.host == nil {
		return "", pluginapi.NewError(pluginapi.CodeProcessExited, "plugin runtime unavailable")
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "plugin id is required")
	}
	if ctx == nil {
		ctx = rt.workerBaseCtx()
	}
	if sender, ok := any(rt.host).(shortcutCallbackSender); ok && sender != nil {
		return sender.EnsureReady(ctx, pid)
	}
	return "", pluginapi.NewError(pluginapi.CodeUnsupported, "plugin host does not support wake")
}

// SendShortcutTriggered 在后台经 host.callback（shortcut.triggered）向指定已启用插件投递全局快捷键回调；
// 若插件处于 onDemand 休眠态，则先按需唤醒并在必要时补签绑定该实例代际的手势令牌后再投递。
func (rt *Runtime) SendShortcutTriggered(pluginID string, ev pluginapi.ShortcutTriggeredEvent) {
	if rt == nil || rt.host == nil || strings.TrimSpace(pluginID) == "" || strings.TrimSpace(ev.ID) == "" {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if !rt.lifecycle.tryAddServiceWorker() {
		return
	}

	parent := rt.workerBaseCtx()
	go func() {
		defer rt.lifecycle.serviceLifecycleWG.Done()
		ctx, cancel := context.WithTimeout(parent, shortcutWakeTimeout)
		defer cancel()

		rt.sessions.mu.RLock()
		gestureIssuer := rt.sessions.shortcutGestureIssuer
		rt.sessions.mu.RUnlock()

		if !rt.IsPluginEnabled(pid) {
			return
		}
		sender, canDeliver := any(rt.host).(shortcutCallbackSender)
		if !canDeliver || sender == nil {
			return
		}
		if _, err := sender.EnsureReady(ctx, pid); err != nil {
			rt.reportError("shortcut.wake:"+pid, err)
			return
		}
		if strings.TrimSpace(ev.GestureToken) == "" && gestureIssuer != nil {
			ev.GestureToken = strings.TrimSpace(gestureIssuer(pid, "shortcut:"+ev.ID))
		}

		raw, err := json.Marshal(ev)
		if err != nil {
			return
		}
		cb := pluginapi.HostCallbackRequest{
			Name:    pluginapi.CallbackShortcutTriggered,
			EventID: fmt.Sprintf("shortcut-%d", rt.lifecycle.hookSeq.Add(1)),
			Payload: raw,
		}
		if err := sender.DeliverCallback(ctx, pid, cb); err != nil {
			rt.reportError("shortcut.callback:"+pid, err)
		}
	}()
}

// handlePluginStateSync 接收插件主动推送的 state.sync 通知并单向同步至前端 HTML 视图事件回调，
// 绝不回写 capimpl 存储，从而避免触发 OnStateChanged 形成死循环回环。
func (rt *Runtime) handlePluginStateSync(pluginID string, body pluginapi.StateSyncBody) {
	if rt == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	topic := normalizeStateSyncScope(body.Scope)
	if pid == "" || topic == "" {
		return
	}
	payload := map[string]any{
		"scope":    topic,
		"revision": body.Revision,
	}
	if sid := strings.TrimSpace(body.SessionID); sid != "" {
		payload["sessionId"] = sid
	}
	if len(body.Data) > 0 {
		var data any
		if err := json.Unmarshal(body.Data, &data); err != nil {
			rt.reportError("state.sync decode", err)
			return
		}
		payload["data"] = data
	}
	rt.dispatchHTMLStateSync(pid, topic, payload)
}

func (rt *Runtime) dispatchHTMLStateSync(pluginID, topic string, payload any) {
	if rt == nil {
		return
	}
	rt.sessions.mu.RLock()
	fn := rt.sessions.htmlStateSyncCb
	rt.sessions.mu.RUnlock()
	if fn != nil {
		fn(pluginID, topic, payload)
	}
}

// lookupTrustedSessionOwner 仅查询持久化可信会话归属（Summary.Owner），绝不回退至创建者或通知发布者。
func (rt *Runtime) lookupTrustedSessionOwner(ctx context.Context, sessionID string) string {
	if rt == nil {
		return ""
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return ""
	}
	rt.sessions.mu.RLock()
	fn := rt.sessions.sessionOwnerFn
	rt.sessions.mu.RUnlock()
	if fn != nil {
		if owner := strings.TrimSpace(fn(ctx, sid)); owner != "" {
			return owner
		}
	}
	return rt.cachedTrustedOwner(sid)
}

func (rt *Runtime) cachedTrustedOwner(sid string) string {
	if v, ok := rt.sessions.ownedSessCache.Load(sid); ok {
		if s, okStr := v.(string); okStr {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func (rt *Runtime) cachedCreatorWakeTarget(sid string) string {
	if v, ok := rt.sessions.creatorWakeTargets.Load(sid); ok {
		if s, okStr := v.(string); okStr {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// resolveWakeTargets 构造纯业务唤醒目标列表（绝不反向授予 sessions.read(scope=owned) 数据读取权限）。
func (rt *Runtime) resolveWakeTargets(ev pluginapi.HookEvent, trustedOwner, extraCreator string) []string {
	sid := strings.TrimSpace(ev.SessionID)
	if sid == "" {
		return nil
	}
	switch ev.Name {
	case pluginapi.EventTurnFinished, pluginapi.EventSessionOpened, pluginapi.EventSessionDeleted:
	default:
		return nil
	}
	var out []string
	addTarget := func(pid string) {
		pid = strings.TrimSpace(pid)
		if pid == "" || slices.Contains(out, pid) {
			return
		}
		out = append(out, pid)
	}
	addTarget(trustedOwner)
	addTarget(extraCreator)
	addTarget(rt.cachedCreatorWakeTarget(sid))
	if rt.notifs != nil && (ev.Name == pluginapi.EventSessionOpened || ev.Name == pluginapi.EventSessionDeleted) {
		for _, pid := range rt.notifs.FindPluginsBySession(sid) {
			addTarget(pid)
		}
	}
	return out
}

func (rt *Runtime) recordDeletedSessionSnapshots(snaps []capext.DeletedSessionSnapshot, deletedIDs []string) {
	if rt == nil {
		return
	}
	recorded := make(map[string]struct{}, len(snaps)+len(deletedIDs))
	storeSnap := func(sid, owner, cwd string) {
		sid = strings.TrimSpace(sid)
		if sid == "" {
			return
		}
		recorded[sid] = struct{}{}
		owner = strings.TrimSpace(owner)
		if owner == "" {
			owner = rt.cachedTrustedOwner(sid)
		}
		wakeCreator := rt.cachedCreatorWakeTarget(sid)
		rt.storeDeletedSnapBounded(sid, deletedSessionCacheEntry{
			owner:       owner,
			cwd:         strings.TrimSpace(cwd),
			wakeCreator: wakeCreator,
		})
		rt.sessions.ownedSessCache.Delete(sid)
		rt.sessions.creatorWakeTargets.Delete(sid)
		if rt.liveHub != nil {
			rt.liveHub.DeleteSession(sid)
		}
	}
	for _, s := range snaps {
		storeSnap(s.SessionID, s.Owner, s.CWD)
	}
	for _, id := range deletedIDs {
		sid := strings.TrimSpace(id)
		if _, done := recorded[sid]; !done {
			storeSnap(sid, "", "")
		}
	}
}

func (rt *Runtime) storeDeletedSnapBounded(sid string, entry deletedSessionCacheEntry) {
	count := 0
	rt.sessions.deletedSnapCache.Range(func(_, _ any) bool {
		count++
		return count < maxDeletedSnapCacheItems
	})
	if count >= maxDeletedSnapCacheItems {
		rt.sessions.deletedSnapCache.Range(func(k, _ any) bool {
			rt.sessions.deletedSnapCache.Delete(k)
			return false
		})
	}
	rt.sessions.deletedSnapCache.Store(sid, entry)
}

func (rt *Runtime) popDeletedSessionSnapshot(sid string) deletedSessionCacheEntry {
	if v, ok := rt.sessions.deletedSnapCache.LoadAndDelete(sid); ok {
		if entry, okEntry := v.(deletedSessionCacheEntry); okEntry {
			return entry
		}
	}
	return deletedSessionCacheEntry{}
}

func (rt *Runtime) clearSessionEventCaches(sid string) {
	rt.sessions.ownedSessCache.Delete(sid)
	rt.sessions.creatorWakeTargets.Delete(sid)
	rt.sessions.telemetrySeq.Delete(sid)
}

// ReadPluginStoreKey 从指定插件的持久 KV 存储（store.json）读取单个键值，委托给能力路由器执行路径校验与文件锁保护。
func (rt *Runtime) ReadPluginStoreKey(pluginID, key string) (json.RawMessage, bool, error) {
	if rt == nil || rt.capRouter == nil {
		return nil, false, pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	return rt.capRouter.ReadStoreKey(pluginID, key)
}

// WritePluginStoreKey 向指定插件的持久 KV 存储（store.json）原子写入单个键值，并在落盘后触发 state.sync 通知。
func (rt *Runtime) WritePluginStoreKey(pluginID, key string, value json.RawMessage) error {
	if rt == nil || rt.capRouter == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	return rt.capRouter.WriteStoreKey(pluginID, key, value)
}
