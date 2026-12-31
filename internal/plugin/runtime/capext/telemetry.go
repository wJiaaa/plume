// telemetry.go 注册并实现 telemetry.observe/list 只读能力，按 2 MiB 分页预算返回 sessions.db 合并投影并脱敏的调用轨迹。
package capext

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	telemetryListPageByteBudget = 2 * 1024 * 1024
	telemetryListHeaderReserve  = 1024
)

type telemetryHandler struct {
	deps Deps
}

func registerTelemetryHandlers(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	h := &telemetryHandler{deps: deps}
	registerAudited(r, deps, pluginapi.CapTelemetryObserve, h.handle)
}

func (h *telemetryHandler) handle(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", pluginapi.TelemetryObserveActionList:
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown telemetry.observe action %q", req.Action))
	}
	if h.deps.Store == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "session store is not configured")
	}
	var in pluginapi.TelemetryListRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	if err := in.Validate(); err != nil {
		return nil, err
	}
	var explicitSID *string
	if strings.TrimSpace(in.SessionID) != "" {
		s := strings.TrimSpace(in.SessionID)
		explicitSID = &s
	}
	sid, err := resolveSessionID(explicitSID, req.SessionID)
	if err != nil {
		return nil, err
	}
	limit, offset, err := capimpl.ClampPage(in.Limit, in.Offset, pluginapi.DefaultTelemetryListLimit, pluginapi.MaxTelemetryListLimit)
	if err != nil {
		return nil, err
	}
	if _, err := h.deps.Store.Get(ctx, sid); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	rawEntries, engineID, err := h.deps.Store.ProjectSessionTrace(ctx, sid)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	page, total, nextOffset, hasMore := paginateProjectedTraceEvents(rawEntries, sid, offset, limit)
	return capimpl.MarshalJSON(pluginapi.TelemetryListResponse{
		SessionID:  sid,
		EngineID:   SanitizeTelemetryOpaqueRef(engineID),
		Total:      total,
		Offset:     offset,
		NextOffset: nextOffset,
		HasMore:    hasMore,
		Entries:    page,
	})
}

func paginateProjectedTraceEvents(
	rawEntries []session.TraceEvent,
	sid string,
	offset, limit int,
) (page []pluginapi.TelemetryEvent, total int, nextOffset int, hasMore bool) {
	total = len(rawEntries)
	start := min(offset, total)
	page = make([]pluginapi.TelemetryEvent, 0, min(limit, max(0, total-start)))
	usedBytes := telemetryListHeaderReserve
	scanned := start
	for scanned < total && len(page) < limit {
		apiEv, ok := mapProjectedTraceEvent(rawEntries[scanned], sid)
		if !ok {
			scanned++
			continue
		}
		rawItem, mErr := json.Marshal(apiEv)
		if mErr != nil {
			scanned++
			continue
		}
		if len(page) > 0 && usedBytes+len(rawItem)+1 > telemetryListPageByteBudget {
			break
		}
		page = append(page, apiEv)
		usedBytes += len(rawItem) + 1
		scanned++
	}
	// 越过当前页末尾后的不可投影条目，保证末页有效项之后的非法项不会导致 HasMore 永真或空翻页死循环。
	for scanned < total {
		if apiEv, ok := mapProjectedTraceEvent(rawEntries[scanned], sid); ok {
			if _, mErr := json.Marshal(apiEv); mErr == nil {
				break
			}
		}
		scanned++
	}
	nextOffset = scanned
	return page, total, nextOffset, nextOffset < total
}

func mapProjectedTraceEvent(te session.TraceEvent, fallbackSID string) (pluginapi.TelemetryEvent, bool) {
	src := pluginapi.TelemetrySource(strings.TrimSpace(te.Source))
	if !pluginapi.ValidTelemetrySource(src) {
		return pluginapi.TelemetryEvent{}, false
	}
	sid := SanitizeTelemetryOpaqueRef(te.SessionID)
	if sid == "" {
		sid = fallbackSID
	}
	at := ClampTelemetrySafeInt64(te.At)
	if at <= 0 {
		at = 1
	}
	status := pluginapi.TelemetryStatus(strings.TrimSpace(te.Status))
	if status != "" && !pluginapi.ValidTelemetryStatus(status) {
		status = ""
	}
	summary := ClipTelemetryUTF8Bytes(redact.Text(strings.TrimSpace(te.Summary)), pluginapi.MaxTelemetrySummaryBytes)
	if strings.TrimSpace(summary) == "" {
		summary = string(src)
	}
	startedAt := ClampTelemetrySafeInt64(te.StartedAt)
	finishedAt := ClampTelemetrySafeInt64(te.FinishedAt)
	if startedAt > 0 && finishedAt > 0 && finishedAt < startedAt {
		finishedAt = startedAt
	}
	out := pluginapi.TelemetryEvent{
		Seq:        ClampTelemetrySafeInt64(te.Seq),
		RecordSeq:  CloneTelemetryRecordSeq(te.RecordSeq),
		SessionID:  sid,
		EngineID:   SanitizeTelemetryOpaqueRef(te.EngineID),
		At:         at,
		Turn:       max(0, te.Turn),
		Source:     src,
		Status:     status,
		Summary:    summary,
		Detail:     telemetry.SanitizeText(te.Detail, telemetry.MaxSnippetRunes),
		Input:      telemetry.SanitizeText(te.Input, telemetry.MaxSnippetRunes),
		Output:     telemetry.SanitizeText(te.Output, telemetry.MaxSnippetRunes),
		ToolName:   SanitizeTelemetryDisplay(te.ToolName, 256),
		CallID:     SanitizeTelemetryOpaqueRef(te.CallID),
		RequestID:  SanitizeTelemetryOpaqueRef(te.RequestID),
		Provider:   SanitizeTelemetryDisplay(te.Provider, 256),
		Model:      SanitizeTelemetryDisplay(te.Model, 256),
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		DurationMs: ClampTelemetrySafeInt64(te.DurationMs),
		Usage:      mapProjectedUsage(te.Usage),
		HookTrace:  mapProjectedHookTrace(te.HookTrace),
		Request:    mapProjectedRequestMeta(te.Request),
	}
	if out.Validate() != nil {
		return pluginapi.TelemetryEvent{}, false
	}
	return out, true
}

func mapProjectedUsage(u *session.TraceUsage) *pluginapi.TelemetryUsage {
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

func mapProjectedHookTrace(ht *session.TraceHookTrace) *pluginapi.TelemetryHookTrace {
	if ht == nil {
		return nil
	}
	hookName := SanitizeTelemetryDisplay(ht.Hook, 64)
	if hookName == "" {
		return nil
	}
	limit := min(len(ht.Layers), pluginapi.MaxTelemetryHookLayers)
	layers := make([]pluginapi.TelemetryHookPass, 0, limit)
	for _, l := range ht.Layers[:limit] {
		plug := SanitizeTelemetryDisplay(l.Plugin, 128)
		outcome := SanitizeTelemetryDisplay(l.Outcome, 32)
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
		Inner:  SanitizeTelemetryDisplay(ht.Inner, 32),
	}
}

func mapProjectedRequestMeta(req *session.TraceRequestMeta) *pluginapi.TelemetryRequestMeta {
	if req == nil {
		return nil
	}
	limit := min(len(req.ToolNames), pluginapi.MaxTelemetryToolNames)
	var names []string
	if limit > 0 {
		names = make([]string, 0, limit)
		for _, rawName := range req.ToolNames[:limit] {
			if clean := SanitizeTelemetryDisplay(rawName, 128); clean != "" {
				names = append(names, clean)
			}
		}
	}
	return &pluginapi.TelemetryRequestMeta{
		MessageCount: max(0, req.MessageCount),
		ToolCount:    max(0, req.ToolCount),
		ToolNames:    names,
		StopReason:   SanitizeTelemetryDisplay(req.StopReason, 64),
	}
}

// SanitizeTelemetryDisplay 清洗非法 UTF-8 与控制字符并按 maxRunes 截断展示型遥测字段。
func SanitizeTelemetryDisplay(s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	var b strings.Builder
	b.Grow(min(len(s), maxRunes))
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if r < 0x20 || r == 0x7f {
			r = ' '
		}
		if n >= maxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// SanitizeTelemetryOpaqueRef 清洗不透明遥测标识符（sessionId/callId/requestId/engineId）并限幅至 128 字节内。
func SanitizeTelemetryOpaqueRef(s string) string {
	clean := SanitizeTelemetryDisplay(s, 128)
	if len(clean) <= 128 {
		return clean
	}
	return strings.TrimSpace(ClipTelemetryUTF8Bytes(clean, 128))
}

// ClipTelemetryUTF8Bytes 按 maxBytes 字节上限在合法 UTF-8 rune 边界安全截断并附加省略号。
func ClipTelemetryUTF8Bytes(s string, maxBytes int) string {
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

// ClampTelemetrySafeInt64 将时间戳、序号或耗时钳制在 [0, pluginapi.MaxSafeInt] JS 安全整数范围内。
func ClampTelemetrySafeInt64(v int64) int64 {
	if v < 0 {
		return 0
	}
	if v > pluginapi.MaxSafeInt {
		return pluginapi.MaxSafeInt
	}
	return v
}

// CloneTelemetryRecordSeq 复制合法范围内的可选记录序号指针，越界或负值返回 nil。
func CloneTelemetryRecordSeq(src *int) *int {
	if src == nil || *src < 0 || int64(*src) > pluginapi.MaxSafeInt {
		return nil
	}
	v := *src
	return &v
}
