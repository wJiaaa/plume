// commit_message.go 构造 Conventional Commits 提示词、清洗模型输出并调用模型生成 Git 提交说明。
package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const commitMessageTimeout = 20 * time.Second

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

// GenerateCommitMessage 调用模型按真实补丁生成简洁的 Git 提交说明，并在提供会话标识时记录本次调用费用。
// 遇到空补丁、模型错误、截断（StopLength）、异常中止或清洗后为空串时均返回明确错误。
func (a *Agent) GenerateCommitMessage(
	ctx context.Context,
	model Model,
	sessionID, patch, source, locale, providerID, modelID string,
	pricing *llm.ModelPricing,
) (string, error) {
	if model == nil {
		return "", errors.New("commit message generation requires a model")
	}
	if strings.TrimSpace(patch) == "" {
		return "", errors.New("commit patch is empty")
	}

	reqCtx, cancel := context.WithTimeout(ctx, commitMessageTimeout)
	defer cancel()

	sys, user := BuildCommitPrompt(patch, source, locale)
	nowMS := time.Now().UnixMilli()

	var reply llm.Message
	var err error
	if rich, ok := model.(RichModel); ok {
		noRetry := llm.NoRetryPolicy()
		history := []llm.Message{{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: user}},
			Timestamp: nowMS,
		}}
		reply, err = rich.StreamWithOptions(reqCtx, history, llm.StreamOptions{
			System:    sys,
			Thinking:  llm.ThinkingOff,
			MaxTokens: 256,
			Retry:     &noRetry,
			SessionID: sessionID,
		}, llm.StreamCallbacks{})
	} else {
		// 基础 Model.Stream 无独立 System 参数，将系统规则前置到用户消息以保持约束一致。
		history := []llm.Message{{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: sys + "\n\n" + user}},
			Timestamp: nowMS,
		}}
		reply, err = model.Stream(reqCtx, history, func(string) {})
	}

	if a != nil && strings.TrimSpace(sessionID) != "" {
		spendProvider := strings.TrimSpace(providerID)
		if spendProvider == "" {
			spendProvider = reply.Provider
		}
		spendModel := strings.TrimSpace(modelID)
		if spendModel == "" {
			spendModel = reply.Model
		}
		a.recordStepSpend(ctx, sessionID, spendProvider, spendModel, pricing, reply, 0, 0, 0, 0, nil)
	}

	if err != nil {
		return "", err
	}
	switch reply.StopReason {
	case llm.StopLength:
		return "", errors.New("commit message generation truncated by max tokens")
	case llm.StopError:
		if msg := strings.TrimSpace(reply.ErrorMessage); msg != "" {
			return "", fmt.Errorf("commit message generation failed: %s", msg)
		}
		return "", errors.New("commit message generation failed")
	case llm.StopAborted:
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if reqCtx.Err() != nil {
			return "", reqCtx.Err()
		}
		return "", errors.New("commit message generation aborted")
	}

	cleaned := CleanCommitMessage(reply.Text())
	if cleaned == "" {
		return "", errors.New("model returned empty commit message")
	}
	return cleaned, nil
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

// CompactInput 承载 context.compact before 阶段只读快照，供外部策略提供自定义压缩建议。
type CompactInput struct {
	SessionID    string                `json:"sessionId,omitempty"`
	Manual       bool                  `json:"manual,omitempty"`
	IdleOnly     bool                  `json:"idleOnly,omitempty"`
	Note         string                `json:"note,omitempty"`
	Reason       string                `json:"reason,omitempty"`
	WindowTokens int                   `json:"windowTokens,omitempty"`
	Messages     []llm.Message         `json:"messages,omitempty"`
	Effective    []llm.Message         `json:"effective,omitempty"`
	PrevKeptFrom int                   `json:"prevKeptFrom,omitempty"`
	PrevHeadLen  int                   `json:"prevHeadLen,omitempty"`
	Record       session.ContextRecord `json:"record"`
}

// CompactSuggestion 描述 context.compact before 钩子的自定义压缩建议；Handled=false 表示交由本体压缩器执行。
type CompactSuggestion struct {
	Handled bool
	Keep    int
	Summary string
	Head    []llm.Message
	Via     string
	Views   map[string][]string
}

// CompactOutcome 承载 context.compact after 阶段可观察的最终压缩结论。
type CompactOutcome struct {
	SessionID string `json:"sessionId,omitempty"`
	Manual    bool   `json:"manual,omitempty"`
	IdleOnly  bool   `json:"idleOnly,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Compacted bool   `json:"compacted"`
	Via       string `json:"via,omitempty"`
	KeptFrom  int    `json:"keptFrom,omitempty"`
	Before    int    `json:"before,omitempty"`
	After     int    `json:"after,omitempty"`
	FromHook  bool   `json:"fromHook,omitempty"`
	Error     string `json:"error,omitempty"`
}

// CloneFileChangeRef 返回 FileChangeRef 的深拷贝，防止外层 AfterTool 钩子通过切片别名篡改本体文件变更记录。
func CloneFileChangeRef(src *llm.FileChangeRef) *llm.FileChangeRef {
	if src == nil {
		return nil
	}
	return &llm.FileChangeRef{IDs: slices.Clone(src.IDs), Paths: slices.Clone(src.Paths), Warning: src.Warning}
}

func sortHooksStable(hooks []Hook) []Hook {
	if len(hooks) <= 1 {
		return hooks
	}
	sorted := true
	for i := 1; i < len(hooks); i++ {
		if hooks[i].Order < hooks[i-1].Order {
			sorted = false
			break
		}
	}
	if sorted {
		return hooks
	}
	cp := slices.Clone(hooks)
	slices.SortStableFunc(cp, func(a, b Hook) int { return cmp.Compare(a.Order, b.Order) })
	return cp
}

// ValidateCompactKeep 复核自定义压缩保留边界 keep：严格推进越过上次压缩头，且绝不拆散任何 tool_use/tool_result 配对。
func ValidateCompactKeep(history []llm.Message, prevKeptFrom, keep int) error {
	if len(history) == 0 || keep <= 0 || keep >= len(history) {
		return fmt.Errorf("compact keep %d out of bounds (len=%d)", keep, len(history))
	}
	if prevKeptFrom > 0 && keep <= prevKeptFrom {
		return fmt.Errorf("compact keep %d must be after previous compaction head %d", keep, prevKeptFrom)
	}
	if history[keep].IsToolResultOnly() || len(history[keep].ToolResults()) > 0 {
		return fmt.Errorf("compact keep %d splits tool_result from prior tool_use", keep)
	}
	if len(history[keep-1].ToolUses()) > 0 {
		return fmt.Errorf("compact keep %d splits tool_use from following tool_result", keep)
	}
	retiredUses := make(map[string]struct{})
	for _, m := range history[:keep] {
		for _, tu := range m.ToolUses() {
			if tu.ID != "" {
				retiredUses[tu.ID] = struct{}{}
			}
		}
	}
	for _, m := range history[keep:] {
		for _, tr := range m.ToolResults() {
			if _, split := retiredUses[tr.ToolUseID]; split {
				return fmt.Errorf("compact keep %d separates tool_use %q from tool_result", keep, tr.ToolUseID)
			}
		}
	}
	return nil
}

func activeCompactionBaseline(raw []llm.Message, rec session.ContextRecord) (int, int) {
	if len(rec.Compactions) == 0 {
		return 0, 0
	}
	latest := rec.Compactions[len(rec.Compactions)-1]
	if latest.KeptFrom < 0 || latest.KeptFrom > len(raw) {
		return 0, 0
	}
	if latest.KeptFrom < len(raw) && latest.KeptStamp > 0 && raw[latest.KeptFrom].Timestamp != latest.KeptStamp {
		return 0, 0
	}
	return latest.KeptFrom, len(latest.Head)
}

func (a *Agent) tryHookCompaction(ctx context.Context, opt compactSessionOptions, history []llm.Message, recordSeqs []int, rec session.ContextRecord, hooks []Hook) (compaction.CompactResult, bool) {
	if len(hooks) == 0 || len(history) == 0 {
		return compaction.CompactResult{}, false
	}
	prevKeptFrom, prevHeadLen := activeCompactionBaseline(history, rec)
	effective := compaction.EffectiveMessages(history, rec)
	in := CompactInput{
		SessionID: opt.sessionID, Manual: opt.manual, IdleOnly: opt.idleOnly, Note: opt.note,
		Reason: opt.reason, WindowTokens: opt.windowTokens, Messages: cloneLLMMessages(history),
		Effective: cloneLLMMessages(effective), PrevKeptFrom: prevKeptFrom, PrevHeadLen: prevHeadLen, Record: rec,
	}
	for _, h := range sortHooksStable(hooks) {
		if h.BeforeCompact == nil {
			continue
		}
		sug, err := h.BeforeCompact(ctx, in)
		if err != nil || !sug.Handled || ValidateCompactKeep(history, prevKeptFrom, sug.Keep) != nil {
			continue
		}
		if res, ok := buildHookCompactResult(opt, history, recordSeqs, effective, rec, prevHeadLen, sug); ok {
			return res, true
		}
	}
	return compaction.CompactResult{}, false
}

func buildHookCompactResult(opt compactSessionOptions, history []llm.Message, recordSeqs []int, effective []llm.Message, rec session.ContextRecord, prevHeadLen int, sug CompactSuggestion) (compaction.CompactResult, bool) {
	now := time.Now()
	keep := sug.Keep
	files := compaction.ExtractTouchedFiles(history[:keep])
	head := cloneLLMMessages(sug.Head)
	summary := strings.TrimSpace(sug.Summary)
	if len(head) == 0 {
		if summary == "" {
			return compaction.CompactResult{}, false
		}
		head = compaction.BuildCompactedHeadForNext(summary, opt.note, files, now, history[keep].Role)
	} else {
		for _, m := range head {
			if (m.Role != llm.RoleUser && m.Role != llm.RoleAssistant) || len(m.Content) == 0 {
				return compaction.CompactResult{}, false
			}
		}
	}
	via := strings.TrimSpace(sug.Via)
	if via == "" {
		via = "hook"
	}
	afterSeq := keep - 1
	if keep-1 < len(recordSeqs) {
		afterSeq = recordSeqs[keep-1]
	}
	entry := session.CompactionEntry{
		At: now.UnixMilli(), KeptFrom: keep, KeptStamp: history[keep].Timestamp, RetiredCount: keep,
		Head: head, Via: via, Summary: summary, ReadFiles: files.ReadFiles, WrittenFiles: files.WrittenFiles, PreviousHeadLen: prevHeadLen,
	}
	run := session.CompactionRun{
		ID: fmt.Sprintf("cmp-%d", now.UnixNano()), At: now.UnixMilli(), AfterSeq: afterSeq,
		AfterStamp: history[keep-1].Timestamp, Manual: opt.manual, Note: strings.TrimSpace(opt.note),
		Status: "done", Via: via, BeforeMsgs: len(effective), AfterMsgs: len(head) + (len(history) - keep),
	}
	nextRec := rec
	nextRec.Compactions = append(slices.Clone(rec.Compactions), entry)
	nextRec.Runs = append(slices.Clone(rec.Runs), run)
	nextRec.Withheld = nil
	viewsChanged := false
	if len(sug.Views) > 0 {
		merged := make(map[string][]string, len(rec.Views)+len(sug.Views))
		for k, v := range rec.Views {
			merged[k] = slices.Clone(v)
		}
		for k, v := range sug.Views {
			merged[k] = slices.Clone(v)
		}
		nextRec.Views, nextRec.ViewsAt, viewsChanged = merged, now.UnixMilli(), true
	}
	return compaction.CompactResult{Compacted: true, ViewsChanged: viewsChanged, Entry: entry, Run: run, Record: nextRec}, true
}

func (a *Agent) notifyAfterCompact(ctx context.Context, opt compactSessionOptions, res compaction.CompactResult, fromHook bool, err error, hooks []Hook) {
	if len(hooks) == 0 {
		return
	}
	out := CompactOutcome{
		SessionID: opt.sessionID, Manual: opt.manual, IdleOnly: opt.idleOnly, Reason: opt.reason,
		Compacted: res.Compacted && err == nil, Via: res.Entry.Via, KeptFrom: res.Entry.KeptFrom,
		Before: res.Run.BeforeMsgs, After: res.Run.AfterMsgs, FromHook: fromHook,
	}
	if err != nil {
		out.Error = err.Error()
	}
	ordered := sortHooksStable(hooks)
	for i := len(ordered) - 1; i >= 0; i-- {
		if ordered[i].AfterCompact != nil {
			_ = ordered[i].AfterCompact(ctx, out)
		}
	}
}
