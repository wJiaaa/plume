// human_request.go 实现纯单轨多题非审批提问能力（human.request）：
// 严格解码 pluginapi.AskHumanRequest 并 1:1 映射至 workflow.AskUserInput/AskUserReply，
// 无人值守兜底拒收，且取消 30 分钟硬超时以完全跟随调用方与连接生命周期。
package capimpl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/workspace/approval"
	"plume/internal/plugin/host/capgate"
)

const (
	maxHumanRequestMetaByte = 16 * 1024
	maxHumanRequestMetaDep  = 8
)

func (r *Router) handleHumanRequest(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	binding, err := r.resolveCallBinding(req)
	if err != nil {
		return nil, err
	}
	tc := cloneToolContextForRequest(binding.ToolCtx, req.CallID, "")
	if tc.Attendance == approval.AttendanceUnattended {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "human.request is disabled in unattended mode")
	}
	if tc.HumanRequester == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "human request channel unavailable")
	}

	in, err := pluginapi.DecodeAskHumanRequest(req.Payload)
	if err != nil {
		return nil, err
	}

	var normMeta json.RawMessage
	if trimmedMeta := bytes.TrimSpace(in.Meta); len(trimmedMeta) > 0 && !bytes.Equal(trimmedMeta, []byte("null")) {
		normMeta, err = validateHumanRequestMeta(trimmedMeta)
		if err != nil {
			return nil, err
		}
	}

	kind := workflow.HumanKindQuestion
	title := strings.TrimSpace(in.Title)
	var payload json.RawMessage
	if strings.EqualFold(strings.TrimSpace(in.Kind), string(workflow.HumanKindPlan)) {
		kind = workflow.HumanKindPlan
		payload, err = buildPlanHumanPayload(in.Payload, normMeta)
		if err != nil {
			return nil, err
		}
		if title == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "human.request plan requires title")
		}
	} else {
		askIn, vErr := convertAskHumanToWorkflow(in)
		if vErr != nil {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, vErr.Error())
		}
		if title == "" && len(askIn.Questions) > 0 {
			title = askIn.Questions[0].Question
		}
		payload, err = encodeWorkflowAskPayload(askIn, normMeta)
		if err != nil {
			return nil, err
		}
	}

	// 不设 30 分钟本地墙钟超时，生命周期严格绑定调用方/活跃回合 ctx 与连接存活。
	resp, err := tc.AskHuman(ctx, workflow.HumanRequest{
		SessionID: firstNonEmpty(tc.SessionID, req.SessionID),
		CallID:    firstNonEmpty(tc.CallID, req.CallID),
		ToolName:  strings.TrimSpace(binding.ToolName),
		Kind:      kind,
		Title:     title,
		Payload:   payload,
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, capgate.ContextError(ctx)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return MarshalJSON(pluginapi.AskHumanResult{Outcome: pluginapi.AskHumanOutcomeExpired})
		}
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "human.request failed: "+err.Error())
	}

	return MarshalJSON(convertWorkflowReplyToAskHuman(resp))
}

func convertAskHumanToWorkflow(in pluginapi.AskHumanRequest) (workflow.AskUserInput, error) {
	qs := make([]workflow.AskQuestion, 0, len(in.Questions))
	for _, q := range in.Questions {
		opts := make([]workflow.AskOption, 0, len(q.Options))
		for _, opt := range q.Options {
			opts = append(opts, workflow.AskOption{
				Label:       opt.Label,
				Description: opt.Description,
				Recommended: opt.Recommended,
				Preview:     opt.Preview,
			})
		}
		qs = append(qs, workflow.AskQuestion{
			ID:                 q.ID,
			Header:             q.Header,
			Question:           q.Question,
			Kind:               workflow.AskQuestionKind(q.Kind),
			Options:            opts,
			SelectionMode:      q.SelectionMode,
			AllowCustomInput:   q.AllowCustomInput,
			AllowSkip:          q.AllowSkip,
			DefaultOptionIndex: q.DefaultOptionIndex,
			Placeholder:        q.Placeholder,
			Min:                q.Min,
			Max:                q.Max,
			Step:               q.Step,
			Unit:               q.Unit,
		})
	}
	askIn := workflow.AskUserInput{Questions: qs}
	if strings.TrimSpace(in.ActionURL) != "" {
		askIn.Action = &workflow.AskAction{
			URL:   in.ActionURL,
			Label: in.ActionLabel,
		}
	}
	return workflow.ValidateAskUserInput(askIn)
}

func encodeWorkflowAskPayload(askIn workflow.AskUserInput, normMeta json.RawMessage) (json.RawMessage, error) {
	if len(normMeta) == 0 {
		raw, err := json.Marshal(askIn)
		if err != nil {
			return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode human.request payload")
		}
		return raw, nil
	}
	wire := struct {
		workflow.AskUserInput
		Meta json.RawMessage `json:"meta,omitempty"`
	}{
		AskUserInput: askIn,
		Meta:         normMeta,
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode human.request payload")
	}
	return raw, nil
}

func buildPlanHumanPayload(rawPayload, normMeta json.RawMessage) (json.RawMessage, error) {
	base := bytes.TrimSpace(rawPayload)
	if len(base) == 0 || bytes.Equal(base, []byte("null")) {
		base = []byte("{}")
	}
	if len(normMeta) == 0 {
		return cloneRaw(base), nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(base, &obj); err != nil || obj == nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "human.request plan payload must be a JSON object")
	}
	obj["meta"] = normMeta
	raw, err := json.Marshal(obj)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode human.request plan payload")
	}
	return raw, nil
}

func convertWorkflowReplyToAskHuman(resp workflow.HumanResponse) pluginapi.AskHumanResult {
	out := pluginapi.AskHumanResult{
		Payload: cloneRaw(resp.Payload),
	}
	var reply workflow.AskUserReply
	if len(bytes.TrimSpace(resp.Payload)) > 0 && json.Unmarshal(resp.Payload, &reply) == nil {
		switch reply.Outcome {
		case workflow.AskOutcomeAnswered:
			out.Outcome = pluginapi.AskHumanOutcomeAnswered
		case workflow.AskOutcomeDismissed:
			out.Outcome = pluginapi.AskHumanOutcomeDismissed
		case workflow.AskOutcomeExpired:
			out.Outcome = pluginapi.AskHumanOutcomeExpired
		case workflow.AskOutcomeRepliedInChat:
			out.Outcome = pluginapi.AskHumanOutcomeRepliedInChat
		}
		out.ChatMessage = reply.ChatMessage
		if len(reply.Answers) > 0 {
			answers := make([]pluginapi.AskHumanAnswer, 0, len(reply.Answers))
			for _, a := range reply.Answers {
				answers = append(answers, pluginapi.AskHumanAnswer{
					QuestionID: a.QuestionID,
					Selected:   append([]int(nil), a.Selected...),
					CustomText: a.CustomText,
					Number:     a.Number,
					Notes:      a.Notes,
					Skipped:    a.Skipped,
				})
			}
			out.Answers = answers
		}
	}
	if out.Outcome == "" {
		switch {
		case resp.Declined:
			out.Outcome = pluginapi.AskHumanOutcomeDismissed
		case resp.Expired:
			out.Outcome = pluginapi.AskHumanOutcomeExpired
		default:
			out.Outcome = pluginapi.AskHumanOutcomeAnswered
		}
	}
	return out
}

// validateHumanRequestMeta 校验自定义 request_card 透传元数据：必须为 JSON 对象、<= 16 KiB 且嵌套深度 <= 8。
func validateHumanRequestMeta(raw []byte) (json.RawMessage, error) {
	if len(raw) > maxHumanRequestMetaByte {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "human.request meta exceeds 16 KiB limit")
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "human.request meta must be a JSON object")
	}
	if jsonNestDepth(obj) > maxHumanRequestMetaDep {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "human.request meta nesting depth exceeds limit")
	}
	return append(json.RawMessage(nil), raw...), nil
}

func jsonNestDepth(v any) int {
	switch cur := v.(type) {
	case map[string]any:
		best := 1
		for _, child := range cur {
			if d := 1 + jsonNestDepth(child); d > best {
				best = d
			}
		}
		return best
	case []any:
		best := 1
		for _, child := range cur {
			if d := 1 + jsonNestDepth(child); d > best {
				best = d
			}
		}
		return best
	default:
		return 0
	}
}
