// host_events.go 实现外部 TSX 表面的通用宿主事件推送（host.tool_card.updated / host.session.deleted / host.window_focused 等），
// 在冷挂载在途期间无锁合批暂存最新工具卡状态并在挂载提交后自动投递，确保原位更新且绝不丢失终态。
package tsxhost

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func initialWidthForSpec(w float32) float64 {
	if w > 0 {
		return math.Round(float64(w))
	}
	return 0
}

func (rec *surfaceRecord) initToolCardSnapshot(raw json.RawMessage) {
	if rec == nil || rec.spec.SlotKind != pluginapi.UISlotToolCard {
		return
	}
	cp := bytes.Clone(bytes.TrimSpace(raw))
	rec.lastToolCardRaw.Store(&cp)
}

func (rec *surfaceRecord) isHostEventReady() bool {
	return rec != nil && !rec.closed.Load() && rec.app != nil && rec.viewMounted.Load()
}

func (rec *surfaceRecord) markViewMounted() {
	if rec == nil || rec.closed.Load() {
		return
	}
	rec.viewMounted.Store(true)
	if rec.isHostEventReady() {
		rec.scheduleFlushPendingHostEvents()
	}
}

func (rec *surfaceRecord) scheduleFlushPendingHostEvents() {
	if rec == nil || rec.closed.Load() || rec.app == nil {
		return
	}
	if rec.pendingMounted.Load() == nil && rec.pendingToolCardRaw.Load() == nil && rec.pendingSessionDelRaw.Load() == nil {
		return
	}
	// 通过主线程 uiCtx.Post 串行排空待投递宿主事件，在零互斥锁前提下保证投递严格按最新帧单调保序。
	if rec.uiCtx != nil {
		rec.uiCtx.Post(rec.flushPendingHostEvents)
		return
	}
	rec.flushPendingHostEvents()
}

func (rec *surfaceRecord) flushPendingHostEvents() {
	if !rec.isHostEventReady() {
		return
	}
	if ptr := rec.pendingMounted.Swap(nil); ptr != nil {
		rec.app.Emit("mounted", *ptr)
	}
	if ptr := rec.pendingToolCardRaw.Swap(nil); ptr != nil {
		rec.app.Emit(EventHostToolCardUpdated, decodeJSONAny(*ptr))
	}
	if ptr := rec.pendingSessionDelRaw.Swap(nil); ptr != nil {
		rec.app.Emit(EventHostSessionDeleted, decodeJSONAny(*ptr))
	}
}

func (rec *surfaceRecord) pushToolCardUpdate(raw json.RawMessage) bool {
	if rec == nil || rec.closed.Load() || rec.spec.SlotKind != pluginapi.UISlotToolCard {
		return false
	}
	cp := bytes.Clone(bytes.TrimSpace(raw))
	for {
		prev := rec.lastToolCardRaw.Load()
		if prev != nil && bytes.Equal(*prev, cp) {
			return false
		}
		if rec.lastToolCardRaw.CompareAndSwap(prev, &cp) {
			break
		}
	}
	rec.storeContextRaw(cp)
	// 视图脚本未挂载完成期间合批覆盖为最新一帧，统一经 scheduleFlushPendingHostEvents（uiCtx.Post）串行单发，
	// 杜绝同步/异步双发乱序覆写与重复重算，且不依赖慢速 MountUI 提交即可原位更新。
	rec.pendingToolCardRaw.Store(&cp)
	if rec.isHostEventReady() {
		rec.scheduleFlushPendingHostEvents()
	}
	return true
}

func (rec *surfaceRecord) pushSessionDeleted(raw json.RawMessage) bool {
	if rec == nil || rec.closed.Load() {
		return false
	}
	cp := bytes.Clone(bytes.TrimSpace(raw))
	if len(cp) == 0 {
		cp = []byte(`{}`)
	}
	rec.pendingSessionDelRaw.Store(&cp)
	if rec.isHostEventReady() {
		rec.scheduleFlushPendingHostEvents()
	}
	return true
}

func (c *Controller) syncReusedSurfaceContext(cur *surfaceRecord, spec MountSpec) {
	cur.storeWindowOwnership(spec.WindowID, spec.Popout)
	nextSID := strings.TrimSpace(spec.SessionID)
	if cur.currentSessionID() != nextSID {
		cur.storeSessionID(nextSID)
		updateSID := func() {
			if !cur.closed.Load() && cur.sessionID != nil && cur.sessionID.Peek() != nextSID {
				cur.sessionID.Set(nextSID)
			}
		}
		// 因为 ensureSurface 运行在视图构建体内，严禁同步写信号，有 UI 上下文时经 Post 切出构建期更新。
		if uiCtx := ui.Current(); uiCtx != nil {
			uiCtx.Post(updateSID)
		} else {
			updateSID()
		}
	}
	if spec.Width > 0 && cur.surfaceWidth != nil && cur.surfaceWidth.Peek() <= 0 {
		w := initialWidthForSpec(spec.Width)
		updateW := func() {
			if !cur.closed.Load() && cur.surfaceWidth != nil && cur.surfaceWidth.Peek() <= 0 {
				cur.surfaceWidth.Set(w)
			}
		}
		if uiCtx := ui.Current(); uiCtx != nil {
			uiCtx.Post(updateW)
		} else {
			updateW()
		}
	}
	if cur.spec.SlotKind == pluginapi.UISlotToolCard {
		// 仅当调用方传入的新 InitialContext 与创建期快照不同时才视为新帧，
		// 避免首帧 Render 或父级重绘复用时用过期的 spec.InitialContext 覆写已推送的更新。
		nextInit := bytes.TrimSpace(spec.InitialContext)
		if !bytes.Equal(bytes.TrimSpace(cur.spec.InitialContext), nextInit) {
			cur.spec.InitialContext = bytes.Clone(nextInit)
			cur.pushToolCardUpdate(nextInit)
		}
		return
	}
	nextCtx := bytes.TrimSpace(spec.InitialContext)
	if !bytes.Equal(cur.currentContextRaw(), nextCtx) {
		cur.storeContextRaw(nextCtx)
		if cur.app != nil {
			cur.app.Emit("context", decodeJSONAny(nextCtx))
		}
	}
}

// UpdateToolCardContext 向已挂载（或正处于冷挂载在途）的外部 TSX UISlotToolCard 表面原位推送最新上下文。
// 返回 handled 表示目标表面存在且处于活跃态，pushed 表示上下文相对上次推送字节发生变化。
// 本方法可安全在任意协程调用（只读 liveSurfaces 快照，零互斥锁）。
func (c *Controller) UpdateToolCardContext(surfaceID string, raw json.RawMessage) (handled, pushed bool) {
	if c == nil {
		return false, false
	}
	sid := strings.TrimSpace(surfaceID)
	if sid == "" {
		return false, false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return false, false
	}
	rec, ok := (*snap)[sid]
	if !ok || rec == nil || rec.closed.Load() || rec.spec.SlotKind != pluginapi.UISlotToolCard {
		return false, false
	}
	return true, rec.pushToolCardUpdate(raw)
}

// DispatchHostEvent 按槽位类型、可选插件 ID 与可选会话 ID 向匹配的活跃外部 TSX 表面推送通用宿主事件
// （如 host.tool_card.updated、host.session.deleted、host.window_focused）。本方法零互斥锁，可跨协程安全调用。
func (c *Controller) DispatchHostEvent(
	slot pluginapi.UISlotKind,
	pluginID string,
	sessionID string,
	event string,
	payload json.RawMessage,
) int {
	event = strings.TrimSpace(event)
	if c == nil || event == "" {
		return 0
	}
	snap := c.liveSurfaces.Load()
	if snap == nil || len(*snap) == 0 {
		return 0
	}
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(sessionID)
	decoded := decodeHostEventPayload(payload)
	sent := 0
	for _, rec := range *snap {
		if rec == nil || rec.closed.Load() || rec.app == nil {
			continue
		}
		if slot != "" && rec.spec.SlotKind != slot {
			continue
		}
		if pid != "" && rec.spec.PluginID != pid {
			continue
		}
		if sid != "" && rec.currentSessionID() != sid {
			continue
		}
		switch event {
		case EventHostToolCardUpdated:
			if rec.spec.SlotKind == pluginapi.UISlotToolCard {
				if rec.pushToolCardUpdate(payload) {
					sent++
				}
				continue
			}
		case EventHostSessionDeleted:
			if rec.pushSessionDeleted(payload) {
				sent++
			}
			continue
		}
		rec.app.Emit(event, decoded)
		sent++
	}
	return sent
}

// EmitHostEventToSurface 向指定插件的单个已上屏 TSX 表面投递宿主事件，返回是否已投递。
// 因为宿主事件只需页面脚本在线、不依赖插件子进程，所以不要求 MountUI 已提交；表面尚未上屏时返回 false，由调用方改走初始上下文。
func (c *Controller) EmitHostEventToSurface(pluginID, surfaceID, event string, payload json.RawMessage) bool {
	event = strings.TrimSpace(event)
	if c == nil || event == "" {
		return false
	}
	snap := c.liveSurfaces.Load()
	if snap == nil {
		return false
	}
	rec, ok := (*snap)[strings.TrimSpace(surfaceID)]
	if !ok || rec == nil || rec.closed.Load() || rec.app == nil || !rec.viewMounted.Load() {
		return false
	}
	if rec.spec.PluginID != strings.TrimSpace(pluginID) {
		return false
	}
	rec.app.Emit(event, decodeHostEventPayload(payload))
	return true
}

func decodeHostEventPayload(raw json.RawMessage) any {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return map[string]any{}
	}
	if decoded := decodeJSONAny(trimmed); decoded != nil {
		return decoded
	}
	return map[string]any{}
}
