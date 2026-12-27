// openai_responses_stream.go 实现 OpenAI Responses SSE 流式响应的 HTTP 校验、按事件类型累积状态机与终态收口。
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

type responsesStreamState struct {
	reply            llm.Message
	refusalBuf       strings.Builder
	messages         respMessageTracker
	reasoning        respReasoningTracker
	toolOrder        []string
	toolsByItem      map[string]*respToolAccum
	toolsBySlot      map[int]*respToolAccum
	unsupportedItems map[string]bool
	unsupportedOrder []string
	emitted          bool
	status           string
	incompleteReason string
	codec            *llm.ToolNameCodec
	cb               llm.StreamCallbacks
}

func newResponsesStreamState(
	providerName, model string,
	startedAt time.Time,
	codec *llm.ToolNameCodec,
	cb llm.StreamCallbacks,
) *responsesStreamState {
	return &responsesStreamState{
		reply: llm.Message{
			Role:      llm.RoleAssistant,
			API:       string(llm.APIOpenAIResponses),
			Provider:  providerName,
			Model:     model,
			Usage:     &llm.Usage{},
			StartedAt: startedAt.UnixMilli(),
		},
		toolsByItem:      map[string]*respToolAccum{},
		toolsBySlot:      map[int]*respToolAccum{},
		unsupportedItems: map[string]bool{},
		codec:            codec,
		cb:               cb,
	}
}

func prepareResponsesHTTPClient(baseClient *http.Client, optsRoute, cfgRoute string) *http.Client {
	client := llm.WrapProviderHTTPClient(baseClient, 0)
	route := strings.TrimSpace(optsRoute)
	if route == "" {
		route = strings.TrimSpace(cfgRoute)
	}
	if route == llm.ProviderRouteChatGPTPlan && (baseClient == nil || baseClient.CheckRedirect == nil) {
		// 因为 chatgpt-plan 携带 OAuth Bearer 令牌与对话正文，所以浅拷贝客户端并禁止自动跟随任何重定向，防止凭据外泄且不影响全局中转客户端。
		cloned := *client
		cloned.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
		return &cloned
	}
	return client
}

func validateResponsesHTTPResponse(resp *http.Response) error {
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return llm.ClassifyHTTPFailure(resp.StatusCode, resp.Status, resp.Header, string(body))
	}
	ct := strings.TrimSpace(resp.Header.Get("content-type"))
	if ct == "" {
		return nil
	}
	mediaType, _, parseErr := mime.ParseMediaType(ct)
	if parseErr != nil || !strings.EqualFold(mediaType, "text/event-stream") {
		return llm.Failure{
			Kind:       llm.FailureUpstream,
			Summary:    locales.LlmServiceError(),
			Detail:     fmt.Sprintf("unexpected responses content-type: %s", ct),
			StatusCode: resp.StatusCode,
		}
	}
	return nil
}

func (s *responsesStreamState) recordUnsupported(kind string) {
	if kind != "" && !s.unsupportedItems[kind] {
		s.unsupportedItems[kind] = true
		s.unsupportedOrder = append(s.unsupportedOrder, kind)
	}
}

func (s *responsesStreamState) lookupTool(itemID string, outIdx *int) *respToolAccum {
	if itemID != "" {
		if tc := s.toolsByItem[itemID]; tc != nil {
			return tc
		}
	}
	if outIdx != nil {
		if tc := s.toolsBySlot[*outIdx]; tc != nil {
			return tc
		}
	}
	return nil
}

func resolveResponsesToolItemID(itemID, callID string, outIdx *int) string {
	if itemID != "" {
		return itemID
	}
	if callID != "" {
		return callID
	}
	if outIdx != nil {
		return fmt.Sprintf("slot_%d", *outIdx)
	}
	return ""
}

func (s *responsesStreamState) registerToolAccum(itemID string, outIdx *int, tc *respToolAccum) {
	s.toolsByItem[itemID] = tc
	if outIdx != nil {
		s.toolsBySlot[*outIdx] = tc
	}
	s.toolOrder = append(s.toolOrder, itemID)
}

func (s *responsesStreamState) handleEvent(event string, data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, sseDoneMarker) {
		return nil
	}
	var ev openAIResponsesEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		return llm.Failure{
			Kind:    llm.FailureUpstream,
			Summary: locales.LlmStreamInterrupted(),
			Detail:  "invalid JSON in SSE event",
		}
	}
	evType := ev.Type
	if evType == "" {
		evType = event
	}
	switch evType {
	case "response.output_text.delta":
		s.handleOutputTextDelta(ev)
	case "response.refusal.delta":
		if ev.Delta != "" {
			s.emitted = true
			s.refusalBuf.WriteString(ev.Delta)
		}
	case "response.reasoning_summary_part.added":
		s.reasoning.addSeparator(ev.ItemID, ev.OutputIndex, s.cb)
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta",
		"response.reasoning_summary.delta", "response.reasoning.delta":
		s.reasoning.addDelta(ev.ItemID, ev.OutputIndex, ev.Delta, &s.emitted, s.cb)
	case "response.output_item.added":
		s.handleOutputItemAdded(ev)
	case "response.function_call_arguments.delta":
		s.handleToolArgsDelta(ev)
	case "response.function_call_arguments.done":
		s.handleToolArgsDone(ev)
	case "response.output_item.done":
		s.handleOutputItemDone(ev)
	case "response.completed", "response.incomplete":
		return s.handleTerminalEvent(evType, ev)
	case "response.failed":
		return handleResponsesFailedEvent(ev)
	case "error":
		return handleResponsesErrorEvent(ev)
	}
	return nil
}

func (s *responsesStreamState) handleOutputTextDelta(ev openAIResponsesEvent) {
	if ev.Delta == "" {
		return
	}
	if s.reply.FirstWordAt == 0 {
		s.reply.FirstWordAt = time.Now().UnixMilli()
	}
	s.emitted = true
	s.messages.appendDelta(ev.ItemID, ev.OutputIndex, ev.Delta)
	if s.cb.OnText != nil {
		s.cb.OnText(ev.Delta)
	}
}

func (s *responsesStreamState) handleOutputItemAdded(ev openAIResponsesEvent) {
	if ev.Item == nil {
		return
	}
	switch ev.Item.Type {
	case "reasoning":
		s.reasoning.applyOutputItem(ev.OutputIndex, *ev.Item)
	case "message":
		s.messages.recordItem(ev.Item.ID, ev.OutputIndex, ev.Item.Phase)
	case "function_call":
		itemID := resolveResponsesToolItemID(ev.Item.ID, ev.Item.CallID, ev.OutputIndex)
		tc := &respToolAccum{itemID: itemID, callID: ev.Item.CallID, name: s.codec.Decode(ev.Item.Name)}
		initArgs := strings.TrimSpace(ev.Item.Arguments)
		if initArgs != "" && initArgs != "null" && !llm.IsEmptyJSONObject([]byte(initArgs)) {
			tc.args.WriteString(initArgs)
		}
		s.registerToolAccum(itemID, ev.OutputIndex, tc)
		s.emitted = true
		if s.cb.OnToolUseStart != nil && tc.name != "" {
			s.cb.OnToolUseStart(tc.resolvedID(), tc.name)
		}
	default:
		s.recordUnsupported(ev.Item.Type)
	}
}

func (s *responsesStreamState) handleToolArgsDelta(ev openAIResponsesEvent) {
	tc := s.lookupTool(ev.ItemID, ev.OutputIndex)
	if tc == nil || ev.Delta == "" {
		return
	}
	s.emitted = true
	tc.args.WriteString(ev.Delta)
	if s.cb.OnToolUseDelta != nil {
		s.cb.OnToolUseDelta(tc.resolvedID(), ev.Delta)
	}
}

func (s *responsesStreamState) handleToolArgsDone(ev openAIResponsesEvent) {
	tc := s.lookupTool(ev.ItemID, ev.OutputIndex)
	if tc == nil || ev.Arguments == "" {
		return
	}
	tc.args.Reset()
	tc.args.WriteString(ev.Arguments)
}

func (s *responsesStreamState) handleOutputItemDone(ev openAIResponsesEvent) {
	if ev.Item == nil {
		return
	}
	switch ev.Item.Type {
	case "reasoning":
		s.reasoning.applyOutputItem(ev.OutputIndex, *ev.Item)
	case "message":
		s.messages.recordItem(ev.Item.ID, ev.OutputIndex, ev.Item.Phase)
	case "function_call":
		s.completeFunctionCallItem(*ev.Item, ev.OutputIndex)
	default:
		s.recordUnsupported(ev.Item.Type)
	}
}

func (s *responsesStreamState) completeFunctionCallItem(item openAIResponsesOutputItem, outIdx *int) {
	itemID := resolveResponsesToolItemID(item.ID, item.CallID, outIdx)
	tc := s.lookupTool(itemID, outIdx)
	if tc == nil {
		tc = &respToolAccum{itemID: itemID, callID: item.CallID, name: s.codec.Decode(item.Name)}
		s.registerToolAccum(itemID, outIdx, tc)
	} else {
		if tc.callID == "" && item.CallID != "" {
			tc.callID = item.CallID
		}
		if tc.name == "" && item.Name != "" {
			tc.name = s.codec.Decode(item.Name)
		}
	}
	// done 项携带的最终 arguments 为权威完整版本，覆盖可能漏帧的增量缓冲。
	if item.Arguments != "" {
		tc.args.Reset()
		tc.args.WriteString(item.Arguments)
	}
	if !tc.emitted && tc.name != "" {
		s.emitted = true
		tc.emitted = true
		if s.cb.OnToolUse != nil {
			s.cb.OnToolUse(tc.toContent())
		}
	}
}

func (s *responsesStreamState) handleTerminalEvent(evType string, ev openAIResponsesEvent) error {
	if ev.Response != nil {
		isCompleted := evType == "response.completed"
		for i, item := range ev.Response.Output {
			s.applyTerminalOutputItem(i, item, isCompleted)
		}
		s.status = ev.Response.Status
		if ev.Response.IncompleteDetails != nil {
			s.incompleteReason = ev.Response.IncompleteDetails.Reason
		}
		s.applyUsage(ev)
	}
	if s.status == "" {
		if evType == "response.incomplete" {
			s.status = "incomplete"
		} else {
			s.status = "completed"
		}
	}
	return errResponsesStreamDone
}

func (s *responsesStreamState) applyTerminalOutputItem(idx int, item openAIResponsesOutputItem, isCompleted bool) {
	switch item.Type {
	case "reasoning":
		slotIdx := idx
		s.reasoning.applyOutputItem(&slotIdx, item)
	case "message":
		if !isCompleted {
			return
		}
		// 兼容有损中转跳过 output_text.delta / refusal.delta 的情况，仅在 completed 时按项兜底回填。
		s.messages.backfillCompleted(idx, item, func(text string) {
			if s.reply.FirstWordAt == 0 {
				s.reply.FirstWordAt = time.Now().UnixMilli()
			}
			s.emitted = true
			if s.cb.OnText != nil {
				s.cb.OnText(text)
			}
		})
		s.backfillRefusal(item)
	case "function_call":
		if isCompleted {
			s.backfillCompletedToolCall(idx, item)
		}
	default:
		if item.Type != "" {
			s.unsupportedItems[item.Type] = true
		}
	}
}

func (s *responsesStreamState) backfillRefusal(item openAIResponsesOutputItem) {
	if s.refusalBuf.Len() != 0 {
		return
	}
	for _, part := range item.Content {
		if part.Type == "refusal" && part.Refusal != "" {
			s.emitted = true
			s.refusalBuf.WriteString(part.Refusal)
		}
	}
}

func (s *responsesStreamState) backfillCompletedToolCall(idx int, item openAIResponsesOutputItem) {
	slotIdx := idx
	itemID := resolveResponsesToolItemID(item.ID, item.CallID, &slotIdx)
	tc := s.lookupTool(itemID, &slotIdx)
	if tc == nil && item.CallID != "" {
		for _, existing := range s.toolsByItem {
			if existing.callID == item.CallID {
				tc = existing
				break
			}
		}
	}
	if tc == nil && item.Name != "" {
		tc = &respToolAccum{itemID: itemID, callID: item.CallID, name: s.codec.Decode(item.Name)}
		if item.Arguments != "" {
			tc.args.WriteString(item.Arguments)
		}
		s.registerToolAccum(itemID, &slotIdx, tc)
		s.emitted = true
		return
	}
	if tc != nil && item.Arguments != "" && tc.args.Len() == 0 {
		tc.args.WriteString(item.Arguments)
	}
}

func (s *responsesStreamState) applyUsage(ev openAIResponsesEvent) {
	if ev.Response == nil || ev.Response.Usage == nil {
		return
	}
	u := ev.Response.Usage
	cacheRead, cacheWrite := 0, u.CacheWriteTokens
	if u.InputTokensDetails != nil {
		cacheRead = u.InputTokensDetails.CachedTokens
		if u.InputTokensDetails.CacheWriteTokens > 0 {
			cacheWrite = u.InputTokensDetails.CacheWriteTokens
		}
	}
	*s.reply.Usage = llm.NormalizeOpenAIUsage(u.InputTokens, u.OutputTokens, cacheRead, cacheWrite, nil)
}

func handleResponsesFailedEvent(ev openAIResponsesEvent) error {
	if ev.Response != nil && ev.Response.Error != nil {
		e := ev.Response.Error
		errCode := strings.TrimSpace(e.Code)
		errType := strings.TrimSpace(e.Type)
		if errCode == "" {
			errCode = errType
		}
		msg := combineSSEErrorMessage(errCode, errType, e.Message)
		if errCode != "" || msg != "" {
			return llm.ClassifyStreamEventError(errCode, msg)
		}
	}
	return llm.Failure{Kind: llm.FailureUpstream, Summary: locales.LlmDisconnectedNoStop()}
}

func handleResponsesErrorEvent(ev openAIResponsesEvent) error {
	if ev.Error != nil && (ev.Error.Message != "" || ev.Error.Code != "" || ev.Error.Type != "") {
		errCode := strings.TrimSpace(ev.Error.Code)
		errType := strings.TrimSpace(ev.Error.Type)
		if errCode == "" {
			errCode = errType
		}
		return llm.ClassifyStreamEventError(errCode, combineSSEErrorMessage(errCode, errType, ev.Error.Message))
	}
	// 兼容 OpenAI Responses 规范的扁平 ResponseErrorEvent（顶层 code/message 无嵌套 error 对象）。
	if strings.TrimSpace(ev.Code) != "" || strings.TrimSpace(ev.Message) != "" {
		return llm.ClassifyStreamEventError(strings.TrimSpace(ev.Code), ev.Message)
	}
	return nil
}

func (s *responsesStreamState) finish(stopReason string, sentParams llm.SentParams, err error) (llm.Message, bool, llm.SentParams, error) {
	content := s.reasoning.toContents()
	content = append(content, s.messages.toContents()...)
	for _, itemID := range s.toolOrder {
		tc := s.toolsByItem[itemID]
		if tc == nil || tc.name == "" {
			continue
		}
		content = append(content, tc.toContent())
	}
	s.reply = finalizeOpenAIReply(s.reply, content, stopReason, err)
	return s.reply, s.emitted, sentParams, err
}

func (s *responsesStreamState) failed(ctx context.Context, sentParams llm.SentParams, err error) (llm.Message, bool, llm.SentParams, error) {
	if ctx.Err() != nil {
		return s.finish(llm.StopAborted, sentParams, nil)
	}
	return s.finish(llm.StopError, sentParams, err)
}

func (s *responsesStreamState) finalize(ctx context.Context, sentParams llm.SentParams, streamErr error) (llm.Message, bool, llm.SentParams, error) {
	if streamErr != nil && !errors.Is(streamErr, errResponsesStreamDone) {
		return s.failed(ctx, sentParams, streamErr)
	}
	if failErr := s.terminalFailure(); failErr != nil {
		return s.failed(ctx, sentParams, failErr)
	}
	s.flushUnemittedTools()
	if len(s.toolOrder) > 0 {
		if s.status == "incomplete" && s.incompleteReason == "max_output_tokens" {
			return s.finish(llm.StopLength, sentParams, nil)
		}
		return s.finish(llm.StopToolUse, sentParams, nil)
	}
	if s.status == "incomplete" && s.incompleteReason == "max_output_tokens" {
		return s.finish(llm.StopLength, sentParams, nil)
	}
	if !s.messages.hasNonEmptyText() && len(s.unsupportedOrder) > 0 {
		return s.failed(ctx, sentParams, llm.Failure{
			Kind:    llm.FailureFatal,
			Summary: locales.LlmServiceError(),
			Detail:  "unsupported responses output item: " + strings.Join(s.unsupportedOrder, ", "),
		})
	}
	return s.finish(llm.StopDone, sentParams, nil)
}

func (s *responsesStreamState) terminalFailure() error {
	if s.refusalBuf.Len() > 0 && !s.messages.hasAnyText() && len(s.toolOrder) == 0 {
		return llm.Failure{Kind: llm.FailureFatal, Summary: locales.LlmServiceError(), Detail: strings.TrimSpace(s.refusalBuf.String())}
	}
	if s.status == "incomplete" && s.incompleteReason == "content_filter" {
		return llm.Failure{Kind: llm.FailureFatal, Summary: locales.LlmServiceError(), Detail: "content_filter"}
	}
	if s.status == "incomplete" && s.incompleteReason != "max_output_tokens" {
		detail := strings.TrimSpace(s.incompleteReason)
		if detail == "" {
			detail = "response incomplete"
		}
		return llm.Failure{
			Kind:    llm.FailureUpstream,
			Code:    "response_incomplete",
			Summary: locales.LlmStreamInterrupted(),
			Detail:  detail,
		}
	}
	if s.status == "" {
		return llm.Failure{Kind: llm.FailureUpstream, Summary: locales.LlmDisconnectedNoStop()}
	}
	return nil
}

func (s *responsesStreamState) flushUnemittedTools() {
	if s.cb.OnToolUse == nil {
		return
	}
	for _, itemID := range s.toolOrder {
		if tc := s.toolsByItem[itemID]; tc != nil && tc.name != "" && !tc.emitted {
			tc.emitted = true
			s.cb.OnToolUse(tc.toContent())
		}
	}
}
