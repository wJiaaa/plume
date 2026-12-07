// observation.go 实现跨会话观察分发中心 ObservationHub，支持普通事件实时推送与草稿流 50ms 按 (pluginID, sessionID) 节流合批。
package capext

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	// DefaultDraftThrottleInterval 是草稿流按 (pluginID, sessionID) 节流合批的默认时间窗口（50ms）。
	DefaultDraftThrottleInterval = 50 * time.Millisecond
)

type obsTimer interface {
	Stop() bool
}

type obsClock interface {
	AfterFunc(d time.Duration, fn func()) obsTimer
}

type realObsClock struct{}

func (realObsClock) AfterFunc(d time.Duration, fn func()) obsTimer {
	return time.AfterFunc(d, fn)
}

type obsSubscriber struct {
	scope         pluginapi.StewardObserveScope
	includeDrafts bool
}

type obsDraftKey struct {
	pluginID  string
	sessionID string
}

type obsPendingDraft struct {
	latest pluginapi.SessionEventBody
	timer  obsTimer
}

// ObservationHub 管理跨会话观察订阅并分发 session.event；草稿流按每 (pluginID, sessionID) 50ms 节流合批且仅保留最新快照。
type ObservationHub struct {
	emit     func(pluginID string, body pluginapi.SessionEventBody)
	interval time.Duration
	clock    obsClock

	mu      sync.Mutex
	closed  bool
	subs    map[string]obsSubscriber
	pending map[obsDraftKey]*obsPendingDraft
}

// NewObservationHub 构造带默认 50ms 草稿节流合批能力的跨会话观察分发中心。
// emit 必须按目标 pluginID 执行单插件定向投递，严禁在回调内再次向全部插件广播（否则会导致多订阅者重复收件）。
func NewObservationHub(emit func(pluginID string, body pluginapi.SessionEventBody)) *ObservationHub {
	return newObservationHubWithClock(emit, DefaultDraftThrottleInterval, realObsClock{})
}

func newObservationHubWithClock(
	emit func(pluginID string, body pluginapi.SessionEventBody),
	interval time.Duration,
	clock obsClock,
) *ObservationHub {
	if interval <= 0 {
		interval = DefaultDraftThrottleInterval
	}
	if clock == nil {
		clock = realObsClock{}
	}
	return &ObservationHub{
		emit:     emit,
		interval: interval,
		clock:    clock,
		subs:     make(map[string]obsSubscriber),
		pending:  make(map[obsDraftKey]*obsPendingDraft),
	}
}

// Subscribe 注册或更新插件的跨会话观察订阅；非 observe="all" 作用域将自动撤销订阅并清理待发草稿定时器。
func (h *ObservationHub) Subscribe(pluginID string, scope pluginapi.StewardObserveScope, includeDrafts bool) {
	if h == nil {
		return
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if scope != pluginapi.StewardObserveAll {
		delete(h.subs, id)
		h.cancelPluginDraftsLocked(id)
		return
	}
	h.subs[id] = obsSubscriber{
		scope:         scope,
		includeDrafts: includeDrafts,
	}
	if !includeDrafts {
		h.cancelPluginDraftsLocked(id)
	}
}

// Unsubscribe 取消指定插件的观察订阅，并立即停止与清理该插件名下全部待发草稿节流定时器。
func (h *ObservationHub) Unsubscribe(pluginID string) {
	if h == nil {
		return
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, id)
	h.cancelPluginDraftsLocked(id)
}

// Publish 向所有符合条件的观察订阅者投递会话事件。
// 普通事件立即同步投递；草稿流（Event 为 "draft" 或 "draft.*"）仅投递给 includeDrafts=true 的订阅者，
// 并按 (pluginID, sessionID) 在 50ms 窗口内仅保留最新快照合批投递。
func (h *ObservationHub) Publish(ev pluginapi.SessionEventBody) {
	if h == nil || h.emit == nil {
		return
	}
	ev.Event = strings.TrimSpace(ev.Event)
	ev.SessionID = strings.TrimSpace(ev.SessionID)
	if ev.Event == "" || ev.SessionID == "" {
		return
	}
	cloned := obsCloneEvent(ev)
	if obsIsDraftEvent(cloned) {
		h.publishDraft(cloned)
		return
	}

	h.mu.Lock()
	if h.closed || len(h.subs) == 0 {
		h.mu.Unlock()
		return
	}
	targets := make([]string, 0, len(h.subs))
	for id, sub := range h.subs {
		if sub.scope == pluginapi.StewardObserveAll {
			targets = append(targets, id)
		}
	}
	emit := h.emit
	h.mu.Unlock()

	sort.Strings(targets)
	for _, id := range targets {
		emit(id, obsCloneEvent(cloned))
	}
}

// Close 关闭分发中心，停止并回收全部节流定时器与订阅状态，之后所有操作均为安全 no-op。
func (h *ObservationHub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.closed = true
	for k, slot := range h.pending {
		if slot.timer != nil {
			slot.timer.Stop()
			slot.timer = nil
		}
		delete(h.pending, k)
	}
	clear(h.subs)
	h.mu.Unlock()
}

func (h *ObservationHub) publishDraft(ev pluginapi.SessionEventBody) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.subs) == 0 {
		return
	}
	for id, sub := range h.subs {
		if sub.scope != pluginapi.StewardObserveAll || !sub.includeDrafts {
			continue
		}
		key := obsDraftKey{pluginID: id, sessionID: ev.SessionID}
		if slot, exists := h.pending[key]; exists {
			// 在当前 50ms 窗口内仅覆盖最新快照，不重建定时器也不积压额外协程。
			slot.latest = obsCloneEvent(ev)
			continue
		}
		slot := &obsPendingDraft{latest: obsCloneEvent(ev)}
		h.pending[key] = slot
		slot.timer = h.clock.AfterFunc(h.interval, func() {
			h.flushDraft(key, slot)
		})
	}
}

func (h *ObservationHub) flushDraft(key obsDraftKey, slot *obsPendingDraft) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	cur, ok := h.pending[key]
	if !ok || cur != slot {
		h.mu.Unlock()
		return
	}
	sub, subOK := h.subs[key.pluginID]
	delete(h.pending, key)
	emit := h.emit
	ev := cur.latest
	h.mu.Unlock()

	if !subOK || sub.scope != pluginapi.StewardObserveAll || !sub.includeDrafts || emit == nil {
		return
	}
	emit(key.pluginID, ev)
}

func (h *ObservationHub) cancelPluginDraftsLocked(pluginID string) {
	for k, slot := range h.pending {
		if k.pluginID != pluginID {
			continue
		}
		if slot.timer != nil {
			slot.timer.Stop()
			slot.timer = nil
		}
		delete(h.pending, k)
	}
}

func obsIsDraftEvent(ev pluginapi.SessionEventBody) bool {
	kind := strings.ToLower(strings.TrimSpace(ev.Event))
	return kind == "draft" || strings.HasPrefix(kind, "draft.") || ev.Draft != ""
}

func obsCloneEvent(ev pluginapi.SessionEventBody) pluginapi.SessionEventBody {
	if len(ev.Payload) > 0 {
		cp := make(json.RawMessage, len(ev.Payload))
		copy(cp, ev.Payload)
		ev.Payload = cp
	}
	return ev
}
