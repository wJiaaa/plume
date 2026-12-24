// commit_message.go 构造 Conventional Commits 提示词、清洗模型输出并经纯 core/llm 接口生成 Git 提交说明。
package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/llm"
)

const commitMessageTimeout = 20 * time.Second

// StreamClient 是仅支持基础文本流式生成的最小模型接口（与 agent.Model 兼容）。
type StreamClient interface {
	Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error)
}

// RichStreamClient 是支持系统提示词、选项与重试策略的流式模型接口（与 agent.RichModel 兼容）。
type RichStreamClient interface {
	StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error)
}

// BuildCommitPrompt 按补丁来源与界面语言构造 Conventional Commits 提交说明的系统提示词与用户提示词。
func BuildCommitPrompt(patch, source, locale string) (systemPrompt, userPrompt string) {
	scope := "Nothing is staged. This patch is the unstaged working tree; describe that work anyway."
	if strings.EqualFold(strings.TrimSpace(source), "staged") {
		scope = "This patch is what is currently staged and will go into the next commit."
	}
	systemPrompt = strings.Join([]string{
		"You write git commit messages.",
		"Use Conventional Commits: type(optional-scope): subject.",
		"Types: feat, fix, docs, style, refactor, perf, test, build, ci, chore.",
		"The first line is the subject, at most 72 characters, no trailing period.",
		"Add a blank line and a short body only when the subject cannot carry the change.",
		"Do not wrap the message in markdown fences or quotes.",
		"Do not mention being an AI, and do not invent files that are not in the patch.",
		commitLanguageInstruction(locale),
	}, " ")
	userPrompt = scope + "\n\n" + patch
	return systemPrompt, userPrompt
}

// CleanCommitMessage 剥离模型输出外层的 Markdown 代码围栏与首尾成对引号，并修剪空白字符。
func CleanCommitMessage(raw string) string {
	text := strings.TrimSpace(raw)
	if strings.HasPrefix(text, "```") {
		text = stripMarkdownFence(text)
	}
	if len(text) >= 2 {
		first, last := text[0], text[len(text)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			text = strings.TrimSpace(text[1 : len(text)-1])
		}
	}
	return text
}

// GenerateCommitMessage 调用模型按真实补丁生成简洁的 Git 提交说明，并返回完整模型回复供上层自行计费记账。
// 遇到空模型、空补丁、模型错误、截断（StopLength）、异常中止或清洗后为空串时均返回明确错误。
func GenerateCommitMessage(
	ctx context.Context,
	client StreamClient,
	sessionID, patch, source, locale string,
) (string, llm.Message, error) {
	if client == nil {
		return "", llm.Message{}, errors.New("commit message generation requires a model")
	}
	if strings.TrimSpace(patch) == "" {
		return "", llm.Message{}, errors.New("commit patch is empty")
	}

	reqCtx, cancel := context.WithTimeout(ctx, commitMessageTimeout)
	defer cancel()

	sys, user := BuildCommitPrompt(patch, source, locale)
	nowMS := time.Now().UnixMilli()

	var reply llm.Message
	var err error
	if rich, ok := client.(RichStreamClient); ok {
		noRetry := llm.NoRetryPolicy()
		history := []llm.Message{{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: user}},
			Timestamp: nowMS,
		}}
		reply, err = rich.StreamWithOptions(reqCtx, history, llm.StreamOptions{
			System:    llm.SingleSystemSegment("commit_message", sys),
			Thinking:  llm.ThinkingOff,
			MaxTokens: 256,
			Retry:     &noRetry,
			SessionID: sessionID,
		}, llm.StreamCallbacks{})
	} else {
		// 基础 StreamClient 无独立 System 参数，将系统规则前置到用户消息以保持约束一致。
		history := []llm.Message{{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: sys + "\n\n" + user}},
			Timestamp: nowMS,
		}}
		reply, err = client.Stream(reqCtx, history, func(string) {})
	}

	if err != nil {
		return "", reply, err
	}
	switch reply.StopReason {
	case llm.StopLength:
		return "", reply, errors.New("commit message generation truncated by max tokens")
	case llm.StopError:
		if msg := strings.TrimSpace(reply.ErrorMessage); msg != "" {
			return "", reply, fmt.Errorf("commit message generation failed: %s", msg)
		}
		return "", reply, errors.New("commit message generation failed")
	case llm.StopAborted:
		if ctx.Err() != nil {
			return "", reply, ctx.Err()
		}
		if reqCtx.Err() != nil {
			return "", reply, reqCtx.Err()
		}
		return "", reply, errors.New("commit message generation aborted")
	}

	cleaned := CleanCommitMessage(reply.Text())
	if cleaned == "" {
		return "", reply, errors.New("model returned empty commit message")
	}
	return cleaned, reply, nil
}

func commitLanguageInstruction(locale string) string {
	lang := strings.ToLower(strings.TrimSpace(locale))
	if idx := strings.IndexAny(lang, "-_"); idx >= 0 {
		lang = lang[:idx]
	}
	switch lang {
	case "zh":
		return "Write the commit message in Simplified Chinese."
	case "ja":
		return "Write the commit message in Japanese."
	case "ko":
		return "Write the commit message in Korean."
	case "es":
		return "Write the commit message in Spanish."
	case "fr":
		return "Write the commit message in French."
	case "de":
		return "Write the commit message in German."
	case "pt":
		return "Write the commit message in Portuguese."
	case "ru":
		return "Write the commit message in Russian."
	default:
		return "Write the commit message in English."
	}
}

func stripMarkdownFence(text string) string {
	rest := text[3:]
	i := 0
	for i < len(rest) && isFenceTagByte(rest[i]) {
		i++
	}
	rest = strings.TrimLeft(rest[i:], " \t\r\n")
	if strings.HasSuffix(rest, "```") {
		rest = strings.TrimRight(rest[:len(rest)-3], " \t\r\n")
	}
	return strings.TrimSpace(rest)
}

func isFenceTagByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}
