// manager.go 实现隔离 HTML 插件 WebView 宿主管理器（Manager）、CallerPage 双向鉴权、
// window.plume 桥接路由、HostAction 调度与无锁 TSX 钩子转发。
package htmlhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

const (
	minSurfaceHeight  float32 = 48
	maxSurfaceHeight  float32 = 2400
	defaultEntryPath          = "ui/index.html"
	mountRPCTimeout           = 5 * time.Second
	unmountRPCTimeout         = 2 * time.Second
	slotInvokeTimeout         = 5 * time.Second
)

var _ BridgeReceiver = (*Manager)(nil)

type managerState struct {
	closed, modalOccluded, mainModalOpen, settingsModalOpen, secondaryAboveSettings bool
	seq, mountSeq                                                                   uint64
	themeCSS, themeHash, bgColor, settingsBgColor                                   string
	instances                                                                       map[string]*SurfaceInstance
	boundPages                                                                      map[*mygo.Page]pageBinding
	heights                                                                         map[string]float32
	gestures                                                                        map[string]gestureRecord
	gestureRates                                                                    map[string][]time.Time
	slotMeta                                                                        map[string]SlotMeta
	nativeMounts                                                                    map[string]nativeSlotMount
	mountBackoffs                                                                   map[string]mountRetryState
	revokedInstanceGens                                                             map[string]map[string]uint64
	revokedGenSeq                                                                   uint64
	lastPanelMounts                                                                 map[string]panelMountIdentity
	termRelays                                                                      map[termRelayKey]*ptyRelay
	focusedTermSurfaces                                                             map[string]int
	surfaceOverlays                                                                 map[string]surfaceOverlayState
	surfaceModals                                                                   map[string]surfaceModalState
	flushWaiters                                                                    map[string]chan struct{}
	flushingPages                                                                   map[*mygo.Page]*SurfaceInstance
}

func newManagerState() *managerState {
	initialPal := theme.Compute(false, s.Color{}, 0.5)
	initialCSS := BuildPaletteCSS(initialPal)
	return &managerState{
		themeCSS: initialCSS, themeHash: hashThemeCSS(initialCSS),
		bgColor:         strings.ToLower(theme.ColorToHex(initialPal.Shell)),
		settingsBgColor: strings.ToLower(theme.ColorToHex(settingsCanvasColor(initialPal))),
		instances:       map[string]*SurfaceInstance{}, boundPages: map[*mygo.Page]pageBinding{}, heights: map[string]float32{},
		gestures: map[string]gestureRecord{}, gestureRates: map[string][]time.Time{}, slotMeta: map[string]SlotMeta{},
		nativeMounts: map[string]nativeSlotMount{}, revokedInstanceGens: map[string]map[string]uint64{},
		lastPanelMounts: map[string]panelMountIdentity{}, termRelays: map[termRelayKey]*ptyRelay{},
		focusedTermSurfaces: map[string]int{}, surfaceOverlays: map[string]surfaceOverlayState{},
		surfaceModals: map[string]surfaceModalState{},
	}
}

// Manager 统一管理隔离 HTML 插件 WebView 生命周期、双向页面鉴权、手势令牌、动态槽位元数据、LRU 回收与 Bridge 路由。
// 内部状态表 st 仅在构造期单次初始化，由非导出 mu sync.RWMutex 保护；严禁持锁调用 WebView 方法、RPC、外部回调或 uiNotif.Notify。
type Manager struct {
	cfg                   ManagerConfig
	lifeCtx               context.Context
	lifeCancel            context.CancelFunc
	nowFn                 func() time.Time
	nativeSlotGraceDur    time.Duration
	mu                    sync.RWMutex
	st                    *managerState
	uiNotif               UINotifier
	slotMetaVer           atomic.Uint64
	nativeMountVer        atomic.Uint64
	mountSeqAtomic        atomic.Uint64
	onPanelMetaInvalidate atomic.Pointer[func()]
	tsxHooks              atomic.Pointer[TSXHooks]
}

// NewManager 构造隔离 HTML 插件 WebView 宿主管理器。
func NewManager(cfg ManagerConfig) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{cfg: cfg, lifeCtx: ctx, lifeCancel: cancel, nowFn: time.Now, nativeSlotGraceDur: cfg.NativeSlotGraceDur, st: newManagerState()}
}

// Config 返回管理器构造期固化的配置副本，供上层适配器（pluginui）转发运行时与宿主回调而无需重复注入。
func (m *Manager) Config() ManagerConfig {
	if m == nil {
		return ManagerConfig{}
	}
	return m.cfg
}

// BindProtocol 注册 plume-plugin-ui 自定义协议并将当前管理器绑定为活跃桥接接收者。
func (m *Manager) BindProtocol() {
	RegisterProtocol()
	SetBridgeReceiver(m)
}

// HasRuntime 报告管理器是否已注入外部插件运行时门面。
func (m *Manager) HasRuntime() bool { return m != nil && m.cfg.Runtime != nil }

// AllocateMountSeq 无锁分配全仓唯一的下一个单调 MountSeq，供外部 TSX 宿主共享同一单调序列源。
func (m *Manager) AllocateMountSeq() uint64 {
	if m == nil {
		return 0
	}
	return m.mountSeqAtomic.Add(1)
}

// ActiveCounts 返回当前总活跃数、卡片池活跃数与面板池活跃数。
func (m *Manager) ActiveCounts() (total, cards, panels int) {
	if m == nil || m.st == nil {
		return 0, 0, 0
	}
	type activeEntry struct {
		handle WebViewHandle
		isCard bool
	}
	m.mu.RLock()
	entries := make([]activeEntry, 0, len(m.st.instances))
	for _, inst := range m.st.instances {
		if inst != nil && inst.handle != nil {
			entries = append(entries, activeEntry{handle: inst.handle, isCard: isCardSlot(inst.desc.Slot)})
		}
	}
	m.mu.RUnlock()
	for _, e := range entries {
		if e.handle.IsDestroyed() {
			continue
		}
		total++
		if e.isCard {
			cards++
		} else {
			panels++
		}
	}
	return total, cards, panels
}

func (m *Manager) now() time.Time {
	if m != nil && m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

// ReportError 将非取消类插件 UI 错误转发至配置的 OnError 诊断回调。
func (m *Manager) ReportError(pluginID string, err error) {
	m.reportError(pluginID, err)
}

func (m *Manager) reportError(pluginID string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) && m != nil && m.cfg.OnError != nil {
		m.cfg.OnError(pluginID, err)
	}
}

// NotifyErrorToast 将非取消类错误格式化后通过 OnErrorToast 向用户提示。
func (m *Manager) NotifyErrorToast(label string, err error) {
	m.notifyErrorToast(label, err)
}

func (m *Manager) notifyErrorToast(label string, err error) {
	if err == nil || errors.Is(err, context.Canceled) || m == nil || m.cfg.OnErrorToast == nil {
		return
	}
	if prefix := strings.TrimSpace(label); prefix != "" {
		m.cfg.OnErrorToast(fmt.Sprintf("%s: %v", prefix, err))
		return
	}
	m.cfg.OnErrorToast(err.Error())
}

// UIVersion 返回管理器视觉相关状态（遮挡、尺寸、卸载、动态元数据）的递增版本号，供 1.0 Retained 视图订阅。
func (m *Manager) UIVersion() uint64 {
	if m == nil {
		return 0
	}
	return m.uiNotif.Version()
}

func (m *Manager) watchUI(c *ui.Context, fn func()) func() {
	if m == nil {
		return func() {}
	}
	return m.uiNotif.Watch(c, fn)
}

// SetOnPanelMetaInvalidate 注册仅驱动面板域刷新的窄回调，避免 SetSlotTitle 误广播插件全局域。
func (m *Manager) SetOnPanelMetaInvalidate(fn func()) {
	if m != nil {
		m.onPanelMetaInvalidate.Store(&fn)
	}
}

// Invalidate 递增视觉版本号并通知宿主刷新相关插件视图。
func (m *Manager) Invalidate() { m.invalidateMeta(false) }

func (m *Manager) invalidate() { m.invalidateMeta(false) }

func (m *Manager) invalidateMeta(panelOnly bool) {
	if m == nil {
		return
	}
	m.uiNotif.Notify()
	if fn := m.onPanelMetaInvalidate.Load(); panelOnly && fn != nil && *fn != nil {
		(*fn)()
		return
	}
	if m.cfg.OnInvalidate != nil {
		m.cfg.OnInvalidate()
	}
}

// SetTSXHooks 原子替换或清空外部 TSX 宿主回调集合（传 nil 解绑全部回调）。
func (m *Manager) SetTSXHooks(hooks *TSXHooks) {
	if m == nil {
		return
	}
	if hooks == nil {
		m.tsxHooks.Store(nil)
		return
	}
	cp := *hooks
	m.tsxHooks.Store(&cp)
}

func (m *Manager) updateTSXHooks(mutate func(cur *TSXHooks)) {
	if m == nil {
		return
	}
	var next TSXHooks
	if cur := m.tsxHooks.Load(); cur != nil {
		next = *cur
	}
	mutate(&next)
	if next.Publish == nil && next.UnmountCard == nil && next.Identity == nil &&
		next.WaitIdentity == nil && next.WindowOwner == nil &&
		next.DispatchHostEvent == nil && next.UpdateToolCard == nil {
		m.tsxHooks.Store(nil)
		return
	}
	m.tsxHooks.Store(&next)
}

// SetTSXPublishDispatcher 绑定或解绑外部 TSX 表面事件推送分发器（供 ui.publish 后台协程零锁转发）。
func (m *Manager) SetTSXPublishDispatcher(fn func(pluginID, instanceGen string, body pluginapi.UIPublishBody) bool) {
	m.updateTSXHooks(func(cur *TSXHooks) {
		cur.Publish = fn
	})
}

// SetTSXCardUnmount 绑定或解绑对话流 TSX 卡片离屏卸载回调（供 MarkCardVisible(false) 在 UI 主线程同步回收）。
func (m *Manager) SetTSXCardUnmount(fn func(surfaceID, reason string)) {
	m.updateTSXHooks(func(cur *TSXHooks) {
		cur.UnmountCard = fn
	})
}

// DispatchTSXPublishEvent 将校验后的插件 ui.publish 事件零锁分发至匹配的活跃外部 TSX 表面。
func (m *Manager) DispatchTSXPublishEvent(pluginID, instanceGen string, body pluginapi.UIPublishBody) bool {
	if m == nil {
		return false
	}
	h := m.tsxHooks.Load()
	if h == nil || h.Publish == nil {
		return false
	}
	return h.Publish(pluginID, instanceGen, body)
}

func (m *Manager) dispatchTSXCardUnmount(surfaceID, reason string) {
	if m == nil {
		return
	}
	if h := m.tsxHooks.Load(); h != nil && h.UnmountCard != nil {
		h.UnmountCard(surfaceID, reason)
	}
}

func (m *Manager) activeTSXSurfaceIdentity(surfaceID string) (pluginID, instanceGen string, mountSeq uint64, slotKind pluginapi.UISlotKind, ok bool) {
	if m == nil {
		return "", "", 0, "", false
	}
	h := m.tsxHooks.Load()
	if h == nil || h.Identity == nil {
		return "", "", 0, "", false
	}
	return h.Identity(surfaceID)
}

func (m *Manager) waitTSXSurfaceIdentity(ctx context.Context, pluginID, surfaceID string) (instanceGen string, mountSeq uint64, ok bool, err error) {
	if m == nil {
		return "", 0, false, nil
	}
	h := m.tsxHooks.Load()
	if h == nil || h.WaitIdentity == nil {
		return "", 0, false, nil
	}
	return h.WaitIdentity(ctx, pluginID, surfaceID)
}

// DispatchTSXToolCardUpdate 向指定已挂载或冷挂载在途的外部 TSX UISlotToolCard 表面原位推送最新工具卡上下文。
func (m *Manager) DispatchTSXToolCardUpdate(surfaceID string, raw json.RawMessage) (handled, pushed bool) {
	if m == nil {
		return false, false
	}
	if h := m.tsxHooks.Load(); h != nil && h.UpdateToolCard != nil {
		return h.UpdateToolCard(surfaceID, raw)
	}
	return false, false
}

// DispatchHostEventToSessionSlot 向指定槽位类型与归属会话的活跃外部 TSX 表面推送通用宿主事件（如 host.session.deleted）。
func (m *Manager) DispatchHostEventToSessionSlot(slot pluginapi.UISlotKind, sessionID, event string, payload json.RawMessage) int {
	if m == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(event) == "" {
		return 0
	}
	return m.dispatchTSXHostEvent(slot, "", sessionID, event, payload)
}

func (m *Manager) dispatchTSXHostEvent(slot pluginapi.UISlotKind, pluginID, sessionID, event string, payload json.RawMessage) int {
	if m == nil {
		return 0
	}
	if h := m.tsxHooks.Load(); h != nil && h.DispatchHostEvent != nil {
		return h.DispatchHostEvent(slot, pluginID, sessionID, event, payload)
	}
	return 0
}

// AuthorizeCallerPage 严格双向核验请求来源 *mygo.Page 是否归属指定 (pluginID, surfaceID) 的活跃隔离实例。
func (m *Manager) AuthorizeCallerPage(pluginID, surfaceID string, caller *mygo.Page) bool {
	pluginID, surfaceID = strings.TrimSpace(pluginID), strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || caller == nil || pluginID == "" || surfaceID == "" {
		return false
	}
	m.mu.RLock()
	if m.st.closed {
		m.mu.RUnlock()
		return false
	}
	bind, ok := m.st.boundPages[caller]
	if !ok || bind.pluginID != pluginID || bind.surfaceID != surfaceID {
		m.mu.RUnlock()
		return false
	}
	inst := m.st.instances[surfaceID]
	if inst == nil || inst.desc.PluginID != pluginID || inst.page != caller || inst.handle == nil {
		m.mu.RUnlock()
		return false
	}
	handle := inst.handle
	m.mu.RUnlock()
	// 因为严禁持锁调用 WebView 句柄方法，所以在解锁后再核验 IsDestroyed。
	return !handle.IsDestroyed()
}

// HandleBridgeCall 处理隔离页面发往 /__plume_bridge 的结构化桥接请求，先强校验页面归属并锁定精确挂载实例再路由。
func (m *Manager) HandleBridgeCall(ctx context.Context, pluginID, surfaceID string, caller *mygo.Page, req BridgeRequest) (json.RawMessage, error) {
	pluginID, surfaceID = strings.TrimSpace(pluginID), strings.TrimSpace(surfaceID)
	authInst, ok := m.authorizeCallerInstance(pluginID, surfaceID, caller)
	if !ok {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "unauthorized caller page")
	}
	if ctx == nil {
		ctx = m.lifeCtx
	}
	sid := m.resolveSessionID(surfaceID, req.SessionID)
	switch strings.TrimSpace(req.Kind) {
	case "remote.call":
		return m.handleRemoteCall(ctx, pluginID, surfaceID, sid, caller, authInst, req)
	case "settings.get":
		return m.handleKVBridge(ctx, pluginID, pluginapi.CapSettingsRead, "all", sid, req.Key, nil)
	case "settings.set":
		return m.handleSettingsSetBridge(ctx, pluginID, surfaceID, sid, req)
	case "store.get":
		return m.handleKVBridge(ctx, pluginID, pluginapi.CapStoreRead, "list", sid, req.Key, nil)
	case "sessionStore.get":
		if sid == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessionStore.get requires active sessionId")
		}
		return m.handleKVBridge(ctx, pluginID, pluginapi.CapSessionStoreRead, "list", sid, req.Key, nil)
	case "session.current":
		return marshalRaw(map[string]string{"sessionId": sid})
	case "resize":
		return m.handleResize(surfaceID, req.Height)
	case "surface.ready", "surface.flush_ack":
		return m.handleSurfaceLifecycleSignal(req.Kind, surfaceID, req.Target)
	case "host_action":
		return m.handleHostAction(ctx, pluginID, surfaceID, req)
	case "send":
		return m.handleSendBridge(ctx, pluginID, surfaceID, sid, req)
	case "request.answer", "request.decline", "request.allowAuto":
		return m.handleRequestDecision(ctx, pluginID, surfaceID, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, fmt.Sprintf("unsupported bridge kind %q", req.Kind))
	}
}

func (m *Manager) handleSettingsSetBridge(ctx context.Context, pluginID, surfaceID, sid string, req BridgeRequest) (json.RawMessage, error) {
	res, err := m.handleKVBridge(ctx, pluginID, pluginapi.CapSettingsWrite, "set", sid, req.Key, req.Value)
	if err != nil {
		return nil, err
	}
	var parsedVal any
	if val := bytes.TrimSpace(req.Value); len(val) > 0 && json.Valid(val) {
		_ = json.Unmarshal(val, &parsedVal)
	}
	m.DispatchHTMLEvent(pluginID, "", "settings", map[string]any{
		"key": strings.TrimSpace(req.Key), "value": parsedVal, "surfaceId": surfaceID,
	})
	return res, nil
}

func (m *Manager) handleSendBridge(ctx context.Context, pluginID, surfaceID, sid string, req BridgeRequest) (json.RawMessage, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "send requires non-empty text")
	}
	return m.handleHostAction(ctx, pluginID, surfaceID, BridgeRequest{
		Action: string(uischema.HostActionSend), Target: sid, GestureToken: req.GestureToken,
		Payload: map[string]any{"text": text, "surfaceId": surfaceID, "sessionId": sid},
	})
}

func (m *Manager) resolveSessionID(surfaceID, reqSessionID string) string {
	if s := strings.TrimSpace(reqSessionID); s != "" {
		return s
	}
	if m != nil && m.st != nil {
		m.mu.RLock()
		var descSessionID string
		if inst := m.st.instances[surfaceID]; inst != nil {
			descSessionID = inst.desc.SessionID
		}
		m.mu.RUnlock()
		if s := strings.TrimSpace(descSessionID); s != "" {
			return s
		}
	}
	if m != nil && m.cfg.SessionIDFn != nil {
		return strings.TrimSpace(m.cfg.SessionIDFn())
	}
	return ""
}

func (m *Manager) handleRemoteCall(
	ctx context.Context, pluginID, surfaceID, sid string, caller *mygo.Page, authInst *SurfaceInstance, req BridgeRequest,
) (json.RawMessage, error) {
	if m.cfg.Runtime == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "plugin runtime unavailable")
	}
	method, args := strings.TrimSpace(req.Method), bytes.TrimSpace(req.Args)
	if method == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "remote.call requires non-empty method")
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	} else if !json.Valid(args) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "remote.call args must be valid JSON")
	}
	instGen, mountSeq, err := m.waitAuthorizedInstanceIdentity(ctx, pluginID, surfaceID, caller, authInst)
	if err != nil {
		return nil, err
	}
	resp, err := m.cfg.Runtime.InvokeUIRPC(ctx, pluginID, instGen, mountSeq, pluginapi.UIRPCRequest{
		SurfaceID: surfaceID, Method: method, SessionID: sid, Args: args,
	})
	if err != nil {
		m.reportError(pluginID, err)
		return nil, err
	}
	if len(bytes.TrimSpace(resp.Result)) == 0 {
		return json.RawMessage(`{}`), nil
	}
	return resp.Result, nil
}

func (m *Manager) handleKVBridge(ctx context.Context, pluginID string, cap pluginapi.Capability, defAction, sid, key string, value json.RawMessage) (json.RawMessage, error) {
	if m.cfg.Runtime == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "plugin runtime unavailable")
	}
	action, body, k := defAction, map[string]any{}, strings.TrimSpace(key)
	if defAction == "set" {
		val := bytes.TrimSpace(value)
		if k == "" || len(val) == 0 || !json.Valid(val) {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "settings.set requires key and valid JSON value")
		}
		body["key"], body["value"] = k, json.RawMessage(val)
	} else if k != "" {
		action, body["key"] = "get", k
	}
	if cap == pluginapi.CapSessionStoreRead {
		body["sessionId"] = sid
	}
	raw, err := marshalRaw(body)
	if err != nil {
		return nil, err
	}
	return m.cfg.Runtime.InvokeCapability(ctx, pluginID, cap, action, sid, raw)
}

func (m *Manager) handleResize(surfaceID string, rawHeight float64) (json.RawMessage, error) {
	if math.IsNaN(rawHeight) || math.IsInf(rawHeight, 0) || rawHeight <= 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "resize requires positive finite height")
	}
	clamped := clampSurfaceHeight(float32(rawHeight))
	if m != nil && m.st != nil {
		m.mu.Lock()
		if !m.st.closed {
			m.st.heights[surfaceID] = clamped
			if inst := m.st.instances[surfaceID]; inst != nil {
				inst.height = clamped
			}
		}
		m.mu.Unlock()
	}
	if m.cfg.OnResize != nil {
		m.cfg.OnResize(surfaceID, clamped)
	}
	m.invalidate()
	return marshalRaw(map[string]any{"height": clamped})
}

func (m *Manager) handleHostAction(ctx context.Context, pluginID, surfaceID string, req BridgeRequest) (json.RawMessage, error) {
	act := uischema.HostAction{
		Kind: uischema.HostActionKind(strings.TrimSpace(req.Action)), Target: req.Target,
		Payload: req.Payload, GestureToken: strings.TrimSpace(req.GestureToken),
	}
	if !act.Kind.Valid() {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported host action %q", act.Kind))
	}
	if act.RequiresGesture() && act.GestureToken == "" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("host action %q requires gestureToken", act.Kind))
	}
	if err := act.Validate(); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}
	if act.RequiresGesture() {
		if err := m.consumeGestureToken(pluginID, surfaceID, act.GestureToken); err != nil {
			return nil, err
		}
	}
	if metaRes, handled, err := m.applySlotMetaAction(pluginID, surfaceID, act); handled {
		if err != nil {
			return nil, err
		}
		if m.cfg.HostActionFn != nil {
			return m.cfg.HostActionFn(ctx, pluginID, act)
		}
		return marshalRaw(metaRes)
	}
	if act.Kind == uischema.HostActionResize && act.Payload != nil {
		if h, ok := act.Payload["height"].(float64); ok {
			if res, err := m.handleResize(surfaceID, h); err != nil || m.cfg.HostActionFn == nil {
				return res, err
			}
		}
	}
	if m.cfg.HostActionFn == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "host action handler unavailable")
	}
	return m.cfg.HostActionFn(ctx, pluginID, act)
}

func clampSurfaceHeight(h float32) float32 { return min(maxSurfaceHeight, max(minSurfaceHeight, h)) }

func marshalRaw(v any) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, err.Error())
	}
	return json.RawMessage(raw), nil
}

type instanceGenerationProvider interface {
	InstanceGeneration(pluginID string) (string, bool)
}

type instanceGenerationStringProvider interface {
	InstanceGeneration(pluginID string) string
}

// activePluginGeneration 在冷启动 MountUI 尚未回填实例代际时，先查询运行态当前活跃实例代际，
// 无运行时查询能力时再回退检索同插件已提交的活跃表面代际，避免首击瞬时误拒。
func (m *Manager) activePluginGeneration(pluginID string) string {
	pid := strings.TrimSpace(pluginID)
	if m == nil || pid == "" {
		return ""
	}
	if gen := m.runtimePluginGeneration(pid); gen != "" {
		return gen
	}
	if m.st == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.st.closed {
		return ""
	}
	var bestGen string
	var bestSeq uint64
	for _, other := range m.st.instances {
		if other != nil && other.desc.PluginID == pid && other.instanceGeneration != "" {
			if bestGen == "" || other.mountSeq > bestSeq {
				bestGen, bestSeq = other.instanceGeneration, other.mountSeq
			}
		}
	}
	return bestGen
}

func (m *Manager) runtimePluginGeneration(pid string) string {
	if m.cfg.Runtime == nil {
		return ""
	}
	if gp, ok := m.cfg.Runtime.(instanceGenerationProvider); ok {
		if gen, alive := gp.InstanceGeneration(pid); alive {
			return strings.TrimSpace(gen)
		}
		return ""
	}
	if sp, ok := m.cfg.Runtime.(instanceGenerationStringProvider); ok {
		return strings.TrimSpace(sp.InstanceGeneration(pid))
	}
	return ""
}
