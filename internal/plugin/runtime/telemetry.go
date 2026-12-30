// telemetry.go 实现插件运行时遥测观察器（NewTelemetryObserver，默认落盘轻量运行元数据至 sessions.db 并向已就绪订阅者实时推送）与会话截断事件发布（PublishSessionTruncated）。
package pluginruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
)

// SetSessionStore 绑定或解绑宿主会话库，供遥测观察器默认落盘轻量旁路运行元数据。
func (rt *Runtime) SetSessionStore(store *session.Store) {
	if rt == nil {
		return
	}
	rt.sessions.sessionStore.Store(store)
}

// NewTelemetryObserver 返回绑定当前插件运行时的统一遥测观察器。
// 绑定会话库后默认始终持久化轻量运行元数据至 sessions.db（不依赖是否安装或启用遥测插件）；
// 实时事件流仅向当前已就绪的 telemetry.observe 订阅者按会话单调 seq 异步推送，绝不冷启动休眠插件。
func (rt *Runtime) NewTelemetryObserver() telemetry.Observer {
	return &runtimeTelemetryObserver{rt: rt}
}

// PublishSessionTruncated 向当前已就绪订阅者发布 session.truncated 事件，绝不冷启动休眠插件。
func (rt *Runtime) PublishSessionTruncated(ctx context.Context, sessionID string, cutoffMs int64) {
	if rt == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" || cutoffMs < 0 || cutoffMs > pluginapi.MaxSafeInt {
		return
	}
	raw, err := json.Marshal(pluginapi.SessionTruncatedPayload{CutoffMs: cutoffMs})
	if err != nil {
		return
	}
	rt.PublishLifecycle(ctx, pluginapi.HookEvent{
		Name:      pluginapi.EventSessionTruncated,
		SessionID: sid,
		Payload:   raw,
	})
}

type runtimeTelemetryObserver struct {
	rt *Runtime
}

func (o *runtimeTelemetryObserver) Enabled() bool {
	if o == nil || o.rt == nil || o.rt.host == nil || o.rt.IsClosed() {
		return false
	}
	return o.rt.sessions.sessionStore.Load() != nil || o.rt.host.HasEventSubscribers(pluginapi.EventTelemetry)
}

func (o *runtimeTelemetryObserver) Record(ev telemetry.Event) {
	if o == nil || o.rt == nil || o.rt.host == nil || o.rt.IsClosed() {
		return
	}
	sid := sanitizeOpaqueRef(ev.SessionID)
	if sid == "" {
		return
	}
	src := pluginapi.TelemetrySource(ev.Source)
	if !pluginapi.ValidTelemetrySource(src) {
		return
	}
	hasLive := o.rt.host.HasEventSubscribers(pluginapi.EventTelemetry)
	store := o.rt.sessions.sessionStore.Load()
	shouldPersist := store != nil && session.IsPersistedTraceSource(string(src))
	if !hasLive && !shouldPersist {
		return
	}
	// 先在锁外完成脱敏与超限裁剪（以最大合法 seq 占位预算），避免校验失败空耗序号或把重计算拖进会话临界区。
	apiEv := mapToPluginTelemetryEvent(ev, sid, src, pluginapi.MaxSafeInt)
	if !trimTelemetryWithinLimit(&apiEv) {
		return
	}
	// 因为并发只读工具批可能同时上报同一会话的遥测事件，所以按会话串行化先落盘与实时推送，
	// 保证 trace_events 行序与推送顺序一致，且大 seq 绝不抢在小 seq 之前进入转发队列。
	st := o.rt.telemetrySeqState(sid)
	st.mu.Lock()
	defer st.mu.Unlock()
	if shouldPersist {
		// 旁路轨迹持久化失败记录日志但不阻断对话主链路与实时观察推送。
		if _, _, err := store.AppendTraceEvent(context.Background(), toSessionTraceEvent(apiEv, ev.RecordSeq)); err != nil {
			log.Printf("plume: telemetry persist trace event (session=%q, source=%q) failed: %v", sid, src, err)
		}
	}
	if !hasLive {
		return
	}
	next := st.seq + 1
	liveEv := projectLiveTelemetryEvent(apiEv, clampSafeInt64(next))
	if !trimTelemetryWithinLimit(&liveEv) {
		return
	}
	raw, err := json.Marshal(&liveEv)
	if err != nil || len(raw) > pluginapi.MaxPayloadBytes {
		return
	}
	st.seq = next
	o.rt.PublishLifecycle(context.Background(), pluginapi.HookEvent{
		Name:      pluginapi.EventTelemetry,
		SessionID: sid,
		Payload:   raw,
	})
}

const maxLiveTelemetryDetailBytes = 4 * 1024

// projectLiveTelemetryEvent 仅对实时遥测事件副本做瘦身：剥离大段 Input/Output 并将 Detail 脱敏限幅至 4 KiB，
// 绝不影响此前已落盘至 sessions.db trace_events 的完整去重记录。
func projectLiveTelemetryEvent(ev pluginapi.TelemetryEvent, seq int64) pluginapi.TelemetryEvent {
	ev.Seq = seq
	ev.RecordSeq = cloneTelemetryRecordSeq(ev.RecordSeq)
	ev.Input = ""
	ev.Output = ""
	if ev.Detail != "" {
		ev.Detail = sanitizeUTF8MaxBytes(redact.Text(ev.Detail), maxLiveTelemetryDetailBytes)
	}
	return ev
}

func cloneTelemetryRecordSeq(src *int) *int {
	if src == nil || *src < 0 || int64(*src) > pluginapi.MaxSafeInt {
		return nil
	}
	v := *src
	return &v
}

func toSessionTraceEvent(ev pluginapi.TelemetryEvent, recordSeq *int) session.TraceEvent {
	var recCopy *int
	if recordSeq != nil {
		v := *recordSeq
		recCopy = &v
	}
	var usage *session.TraceUsage
	if ev.Usage != nil {
		usage = &session.TraceUsage{
			Input:      ev.Usage.Input,
			Output:     ev.Usage.Output,
			CacheRead:  ev.Usage.CacheRead,
			CacheWrite: ev.Usage.CacheWrite,
			CostUSD:    ev.Usage.CostUSD,
		}
	}
	var ht *session.TraceHookTrace
	if ev.HookTrace != nil {
		layers := make([]session.TraceHookPass, len(ev.HookTrace.Layers))
		for i, l := range ev.HookTrace.Layers {
			layers[i] = session.TraceHookPass{
				Plugin:        l.Plugin,
				Order:         l.Order,
				Outcome:       l.Outcome,
				ChangedInput:  l.ChangedInput,
				ChangedOutput: l.ChangedOutput,
			}
		}
		ht = &session.TraceHookTrace{
			Hook:   ev.HookTrace.Hook,
			Layers: layers,
			Inner:  ev.HookTrace.Inner,
		}
	}
	var reqMeta *session.TraceRequestMeta
	if ev.Request != nil {
		reqMeta = &session.TraceRequestMeta{
			MessageCount: ev.Request.MessageCount,
			ToolCount:    ev.Request.ToolCount,
			ToolNames:    append([]string(nil), ev.Request.ToolNames...),
			StopReason:   ev.Request.StopReason,
		}
	}
	return session.TraceEvent{
		SessionID:  ev.SessionID,
		EngineID:   ev.EngineID,
		At:         ev.At,
		Turn:       ev.Turn,
		RecordSeq:  recCopy,
		Source:     string(ev.Source),
		Status:     string(ev.Status),
		Summary:    ev.Summary,
		Detail:     ev.Detail,
		Input:      ev.Input,
		ToolName:   ev.ToolName,
		CallID:     ev.CallID,
		RequestID:  ev.RequestID,
		Provider:   ev.Provider,
		Model:      ev.Model,
		StartedAt:  ev.StartedAt,
		FinishedAt: ev.FinishedAt,
		DurationMs: ev.DurationMs,
		Usage:      usage,
		HookTrace:  ht,
		Request:    reqMeta,
	}
}

func (o *runtimeTelemetryObserver) RecordHookTrace(sessionID, callID, requestID string, trace telemetry.HookTrace) {
	if !o.Enabled() {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" || len(trace.Layers) == 0 {
		return
	}
	// step.end、context.compact 与无 requestId 的 model.context 不作为独立顶层 hook 轨迹条目录入。
	if trace.Hook == "step.end" || trace.Hook == "context.compact" || (trace.Hook == "model.context" && strings.TrimSpace(requestID) == "") {
		return
	}
	tCopy := trace
	tCopy.Layers = append([]telemetry.HookPass(nil), trace.Layers...)
	o.Record(telemetry.Event{
		SessionID: sid,
		At:        time.Now().UnixMilli(),
		Source:    telemetry.SourceHook,
		Status:    telemetry.StatusDone,
		Summary:   fmt.Sprintf("hook %s (%d layer(s))", trace.Hook, len(trace.Layers)),
		CallID:    callID,
		RequestID: requestID,
		HookTrace: &tCopy,
	})
}

type sessionTelemetrySeq struct {
	mu  sync.Mutex
	seq int64
}

func (rt *Runtime) telemetrySeqState(sessionID string) *sessionTelemetrySeq {
	if v, ok := rt.sessions.telemetrySeq.Load(sessionID); ok {
		return v.(*sessionTelemetrySeq)
	}
	st := &sessionTelemetrySeq{}
	actual, _ := rt.sessions.telemetrySeq.LoadOrStore(sessionID, st)
	return actual.(*sessionTelemetrySeq)
}

func mapToPluginTelemetryEvent(ev telemetry.Event, sid string, src pluginapi.TelemetrySource, seq int64) pluginapi.TelemetryEvent {
	at := ev.At
	if at <= 0 || at > pluginapi.MaxSafeInt {
		at = time.Now().UnixMilli()
	}
	status := pluginapi.TelemetryStatus(ev.Status)
	if status != "" && !pluginapi.ValidTelemetryStatus(status) {
		status = ""
	}
	summary := sanitizeUTF8MaxBytes(redact.Text(strings.TrimSpace(ev.Summary)), pluginapi.MaxTelemetrySummaryBytes)
	if strings.TrimSpace(summary) == "" {
		summary = string(src)
	}
	startedAt := clampSafeInt64(ev.StartedAt)
	finishedAt := clampSafeInt64(ev.FinishedAt)
	if startedAt > 0 && finishedAt > 0 && finishedAt < startedAt {
		finishedAt = startedAt
	}
	return pluginapi.TelemetryEvent{
		Seq:        clampSafeInt64(seq),
		RecordSeq:  cloneTelemetryRecordSeq(ev.RecordSeq),
		SessionID:  sid,
		EngineID:   sanitizeOpaqueRef(ev.EngineID),
		At:         at,
		Turn:       max(0, ev.Turn),
		Source:     src,
		Status:     status,
		Summary:    summary,
		Detail:     sanitizeBodyField(ev.Detail),
		Input:      sanitizeBodyField(ev.Input),
		Output:     sanitizeBodyField(ev.Output),
		ToolName:   sanitizeDisplayText(ev.ToolName, 256),
		CallID:     sanitizeOpaqueRef(ev.CallID),
		RequestID:  sanitizeOpaqueRef(ev.RequestID),
		Provider:   sanitizeDisplayText(ev.Provider, 256),
		Model:      sanitizeDisplayText(ev.Model, 256),
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		DurationMs: clampSafeInt64(ev.DurationMs),
		Usage:      mapTelemetryUsage(ev.Usage),
		HookTrace:  mapTelemetryHookTrace(ev.HookTrace),
		Request:    mapTelemetryRequestMeta(ev.Request),
	}
}

func trimTelemetryWithinLimit(ev *pluginapi.TelemetryEvent) bool {
	if ev.Validate() != nil {
		return false
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return false
	}
	if len(raw) <= pluginapi.MaxPayloadBytes {
		return true
	}
	// 超出 256 KiB 线协议上限时分档兜底二次裁剪大文本字段与工具名表，保证单条事件永不因体积超限被静默丢弃。
	for _, capBytes := range []int{16 * 1024, 4 * 1024, 512, 0} {
		ev.Output = sanitizeUTF8MaxBytes(ev.Output, capBytes)
		ev.Input = sanitizeUTF8MaxBytes(ev.Input, capBytes)
		ev.Detail = sanitizeUTF8MaxBytes(ev.Detail, capBytes)
		if capBytes == 0 {
			ev.Summary = sanitizeUTF8MaxBytes(ev.Summary, 512)
			if strings.TrimSpace(ev.Summary) == "" {
				ev.Summary = string(ev.Source)
			}
			if ev.Request != nil && len(ev.Request.ToolNames) > 32 {
				ev.Request.ToolNames = ev.Request.ToolNames[:32]
			}
		}
		if ev.Validate() != nil {
			continue
		}
		raw, err = json.Marshal(ev)
		if err == nil && len(raw) <= pluginapi.MaxPayloadBytes {
			return true
		}
	}
	return false
}

func mapTelemetryUsage(u *telemetry.UsageSnapshot) *pluginapi.TelemetryUsage {
	if u == nil {
		return nil
	}
	cost := u.CostUSD
	if math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		cost = 0
	}
	return &pluginapi.TelemetryUsage{
		Input:      max(0, u.Input),
		Output:     max(0, u.Output),
		CacheRead:  max(0, u.CacheRead),
		CacheWrite: max(0, u.CacheWrite),
		CostUSD:    cost,
	}
}

func mapTelemetryHookTrace(ht *telemetry.HookTrace) *pluginapi.TelemetryHookTrace {
	if ht == nil {
		return nil
	}
	hookName := sanitizeDisplayText(ht.Hook, 64)
	if hookName == "" {
		return nil
	}
	limit := min(len(ht.Layers), pluginapi.MaxTelemetryHookLayers)
	layers := make([]pluginapi.TelemetryHookPass, 0, limit)
	for _, l := range ht.Layers[:limit] {
		plug := sanitizeDisplayText(l.Plugin, 128)
		outcome := sanitizeDisplayText(l.Outcome, 32)
		if plug == "" || outcome == "" {
			continue
		}
		layers = append(layers, pluginapi.TelemetryHookPass{
			Plugin:        plug,
			Order:         l.Order,
			Outcome:       outcome,
			ChangedInput:  l.ChangedInput,
			ChangedOutput: l.ChangedOutput,
		})
	}
	return &pluginapi.TelemetryHookTrace{
		Hook:   hookName,
		Layers: layers,
		Inner:  sanitizeDisplayText(ht.Inner, 32),
	}
}

func mapTelemetryRequestMeta(req *telemetry.RequestMeta) *pluginapi.TelemetryRequestMeta {
	if req == nil {
		return nil
	}
	limit := min(len(req.ToolNames), pluginapi.MaxTelemetryToolNames)
	var names []string
	if limit > 0 {
		names = make([]string, 0, limit)
		for _, rawName := range req.ToolNames[:limit] {
			if clean := sanitizeDisplayText(rawName, 128); clean != "" {
				names = append(names, clean)
			}
		}
	}
	return &pluginapi.TelemetryRequestMeta{
		MessageCount: max(0, req.MessageCount),
		ToolCount:    max(0, req.ToolCount),
		ToolNames:    names,
		StopReason:   sanitizeDisplayText(req.StopReason, 64),
	}
}

func sanitizeBodyField(s string) string {
	if s == "" {
		return ""
	}
	clean := s
	if !utf8.ValidString(clean) {
		clean = strings.ToValidUTF8(clean, "")
	}
	// 先按有界字节上限截断，再统一脱敏，防止调用方绕过 telemetry.Record* 传入超大原始正文。
	const preRedactCap = pluginapi.MaxPayloadBytes / 2
	if len(clean) > preRedactCap {
		clean = sanitizeUTF8MaxBytes(clean, preRedactCap)
	}
	clean = redact.Text(clean)
	return sanitizeUTF8MaxBytes(clean, pluginapi.MaxPayloadBytes)
}

func sanitizeDisplayText(s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	var b strings.Builder
	b.Grow(min(len(s), maxRunes))
	count := 0
	for _, r := range strings.TrimSpace(s) {
		if r < 0x20 || r == 0x7f {
			r = ' '
		}
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func sanitizeOpaqueRef(s string) string {
	clean := sanitizeDisplayText(s, 128)
	if len(clean) <= 128 {
		return clean
	}
	return strings.TrimSpace(sanitizeUTF8MaxBytes(clean, 128))
}

func sanitizeUTF8MaxBytes(s string, maxBytes int) string {
	if maxBytes <= 0 || s == "" {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if len(s) <= maxBytes {
		return s
	}
	const ellipsis = "…"
	if maxBytes <= len(ellipsis) {
		return ""
	}
	budget := maxBytes - len(ellipsis)
	end := 0
	for i := range s {
		if i > budget {
			break
		}
		end = i
	}
	return s[:end] + ellipsis
}

func clampSafeInt64(v int64) int64 {
	if v < 0 {
		return 0
	}
	if v > pluginapi.MaxSafeInt {
		return pluginapi.MaxSafeInt
	}
	return v
}
