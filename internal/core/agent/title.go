// title.go 负责基于首轮问答自动生成并清洗简洁会话标题。
package agent

import (
	"context"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// GenerateTitle 在后台把较长的首条消息概括成 6–18 字的会话标题；短于 12 字或已手动改名时跳过。
func (a *Agent) GenerateTitle(ctx context.Context, model Model, sessionID, firstUserText string) (session.Summary, bool, error) {
	return a.GenerateTitleWithMeta(ctx, model, sessionID, firstUserText, "", "", nil)
}

// GenerateTitleWithMeta 在自动生成会话标题时透传供应商/模型标识与定价信息，确保标题请求的费用准确计入账本。
func (a *Agent) GenerateTitleWithMeta(ctx context.Context, model Model, sessionID, firstUserText, providerID, modelID string, pricing *llm.ModelPricing) (session.Summary, bool, error) {
	trimmed := strings.TrimSpace(firstUserText)
	runes := []rune(trimmed)
	if len(runes) <= 12 {
		return session.Summary{}, false, nil
	}
	if len(runes) > 4000 {
		trimmed = string(runes[:4000])
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	prompt := "请用与下面用户消息相同的语言，将它概括为一个简短的对话标题（6 到 18 个字，若为英文 3 到 7 个词）。只输出标题本身，不要引号、句号或任何解释；如果用户是在提问，概括「问的是什么事」，不要回答问题。\n\n用户消息：\n" + trimmed
	history := []llm.Message{{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: prompt}},
		Timestamp: time.Now().UnixMilli(),
	}}

	var reply llm.Message
	var err error
	if rich, ok := model.(RichModel); ok {
		noRetry := llm.NoRetryPolicy()
		reply, err = rich.StreamWithOptions(reqCtx, history, llm.StreamOptions{
			Thinking:  llm.ThinkingOff,
			MaxTokens: 256,
			Retry:     &noRetry,
			SessionID: sessionID,
		}, llm.StreamCallbacks{})
	} else {
		reply, err = model.Stream(reqCtx, history, func(string) {})
	}
	spendProvider := strings.TrimSpace(providerID)
	if spendProvider == "" {
		spendProvider = reply.Provider
	}
	spendModel := strings.TrimSpace(modelID)
	if spendModel == "" {
		spendModel = reply.Model
	}
	a.recordStepSpend(ctx, sessionID, spendProvider, spendModel, pricing, reply, 0, 0, 0, 0)
	if err != nil || reply.StopReason == llm.StopLength || reply.StopReason == llm.StopError || reply.StopReason == llm.StopAborted {
		return session.Summary{}, false, err
	}
	cleaned := cleanGeneratedTitle(reply.Text())
	if cleaned == "" {
		return session.Summary{}, false, nil
	}
	return a.store.SetAutoTitle(ctx, sessionID, cleaned)
}

func cleanGeneratedTitle(raw string) string {
	line := strings.TrimSpace(raw)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	line = strings.Trim(line, `"'“”‘’《》「」`+"`")
	line = strings.TrimRight(line, "。.!！?？:：")
	line = strings.TrimSpace(line)
	r := []rune(line)
	if len(r) < 2 || len(r) > 48 {
		return ""
	}
	return line
}
