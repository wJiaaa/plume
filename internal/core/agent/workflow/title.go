// title.go 负责基于纯 core/llm 与 core/session 的会话自动标题门槛判断、输出清洗与模型生成。
package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// TitleModel 是自动标题生成所需的最小流式模型接口（与 agent.Model 兼容）。
type TitleModel interface {
	Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error)
}

// RichTitleModel 是支持关闭思考、设置 MaxTokens 与禁止重试的流式模型接口（与 agent.RichModel 兼容）。
type RichTitleModel interface {
	StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error)
}

// TitleSpendRecorder 供调用方在标题模型返回后记录单次费用账本（可选，nil 时跳过记账）。
type TitleSpendRecorder func(ctx context.Context, sessionID, providerID, modelID string, pricing *llm.ModelPricing, reply llm.Message)

// ShouldGenerateTitle 先压缩空白再判断是否超过 12 个字符（对齐 Electron 自动起标题门槛）。
func ShouldGenerateTitle(firstUserText string) bool {
	return len([]rune(collapseSpaces(firstUserText))) > 12
}

// GenerateTitle 在后台把较长的首条消息概括成简洁会话标题；短于 12 字或已手动改名时跳过。
func GenerateTitle(ctx context.Context, store *session.Store, model TitleModel, sessionID, firstUserText string) (session.Summary, bool, error) {
	return GenerateTitleWithMeta(ctx, store, model, sessionID, firstUserText, "", "", nil, nil)
}

// GenerateTitleTextWithMeta 使用指定模型生成并清洗会话标题文本（不落盘），供内置默认代理与自动标题复用。
func GenerateTitleTextWithMeta(
	ctx context.Context,
	model TitleModel,
	sessionID, firstUserText, providerID, modelID string,
	pricing *llm.ModelPricing,
	recordSpend TitleSpendRecorder,
) (string, error) {
	collapsed := collapseSpaces(firstUserText)
	if len([]rune(collapsed)) <= 12 {
		return "", nil
	}
	if model == nil {
		return "", errors.New("auto-title generation requires a model")
	}
	trimmed := strings.TrimSpace(firstUserText)
	if tRunes := []rune(trimmed); len(tRunes) > 4000 {
		trimmed = string(tRunes[:4000])
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	promptText := "请用与下面用户消息相同的语言，将它概括为一个简短的对话标题（6 到 18 个字，若为英文 3 到 7 个词）。只输出标题本身，不要引号、句号、前缀或任何解释；如果用户是在提问，概括「问的是什么事」，不要回答问题。\n\n用户消息：\n" + trimmed
	history := []llm.Message{{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: promptText}},
		Timestamp: time.Now().UnixMilli(),
	}}

	var reply llm.Message
	var err error
	if rich, ok := model.(RichTitleModel); ok {
		noRetry := llm.NoRetryPolicy()
		reply, err = rich.StreamWithOptions(reqCtx, history, llm.StreamOptions{
			Thinking:  llm.ThinkingOff,
			MaxTokens: 2000,
			Retry:     &noRetry,
			SessionID: sessionID,
		}, llm.StreamCallbacks{})
	} else {
		reply, err = model.Stream(reqCtx, history, func(string) {})
	}
	if recordSpend != nil {
		spendProvider := strings.TrimSpace(providerID)
		if spendProvider == "" {
			spendProvider = reply.Provider
		}
		spendModel := strings.TrimSpace(modelID)
		if spendModel == "" {
			spendModel = reply.Model
		}
		recordSpend(ctx, sessionID, spendProvider, spendModel, pricing, reply)
	}
	// RequireComplete：只接受正常完成的标题回复，拒绝 length/error/aborted 并返回诊断错误供上层记日志。
	if err != nil {
		return "", err
	}
	if reply.StopReason != "" && reply.StopReason != llm.StopDone {
		return "", fmt.Errorf("auto-title stopped with reason %q", reply.StopReason)
	}
	return CleanGeneratedTitle(reply.Text()), nil
}

// GenerateTitleWithMeta 在自动生成会话标题时透传供应商/模型标识、定价与记账回调，确保无论标题是否采纳均能准确计入账本。
func GenerateTitleWithMeta(
	ctx context.Context,
	store *session.Store,
	model TitleModel,
	sessionID, firstUserText, providerID, modelID string,
	pricing *llm.ModelPricing,
	recordSpend TitleSpendRecorder,
) (session.Summary, bool, error) {
	cleaned, err := GenerateTitleTextWithMeta(ctx, model, sessionID, firstUserText, providerID, modelID, pricing, recordSpend)
	if err != nil {
		return session.Summary{}, false, err
	}
	if cleaned == "" || store == nil {
		return session.Summary{}, false, nil
	}
	return store.SetAutoTitle(ctx, sessionID, cleaned)
}

// CleanGeneratedTitle 剥离思考块、代码围栏、常见前缀、首尾标点并截断至 30 字以内。
func CleanGeneratedTitle(raw string) string {
	text := stripThinkBlocks(raw)
	text = stripCodeFence(text)
	var line string
	for _, part := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(part); t != "" {
			line = t
			break
		}
	}
	line = stripTitlePrefix(line)
	line = strings.TrimLeft(line, "#*-• ")
	line = strings.Trim(line, `"'“”‘’《》「」`+"`")
	line = strings.TrimRight(line, "。.!！?？:：;；")
	line = collapseSpaces(line)
	r := []rune(line)
	if len(r) < 2 {
		return ""
	}
	if len(r) > 30 {
		line = strings.TrimSpace(string(r[:30]))
	}
	return line
}

func collapseSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

func stripThinkBlocks(s string) string {
	out := s
	for {
		lower := strings.ToLower(out)
		start := strings.Index(lower, "<think>")
		if start < 0 {
			break
		}
		end := strings.Index(lower[start+7:], "</think>")
		if end < 0 {
			out = out[:start]
			break
		}
		out = out[:start] + out[start+7+end+8:]
	}
	return strings.TrimSpace(out)
}

func stripCodeFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	if nl := strings.IndexByte(trimmed, '\n'); nl >= 0 {
		trimmed = trimmed[nl+1:]
	} else {
		trimmed = strings.TrimPrefix(trimmed, "```")
	}
	if idx := strings.LastIndex(trimmed, "```"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	return strings.TrimSpace(trimmed)
}

func stripTitlePrefix(s string) string {
	prefixes := []string{"标题：", "标题:", "对话标题：", "对话标题:", "title:", "Title:", "TITLE:"}
	cur := strings.TrimSpace(s)
	for _, p := range prefixes {
		if strings.HasPrefix(cur, p) {
			return strings.TrimSpace(strings.TrimPrefix(cur, p))
		}
	}
	return cur
}
