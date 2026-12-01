// Package agent 跑对话的一轮（支持多步工具调用循环）：
// 写人的话、带历史与工具定义调模型、流式增量落盘、按只读并发/写入串行执行工具并接入审批与钩子、再续写下一轮。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/session"
	"plume/internal/workspace"
)

const defaultMaxSteps = 24

// Model 是一轮用到的基础模型调用，`llm.Anthropic` 实现它，测试里换成假的。
type Model interface {
	Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error)
}

// RichModel 是支持思考块、图片、工具定义、系统提示词和重试通知的模型接口，`llm.Anthropic` 实现它。
type RichModel interface {
	StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error)
}

// TurnRequest 描述一轮对话的输入、工作区边界、权限档与审批入口。
type TurnRequest struct {
	SessionID   string
	Text        string
	Attachments []llm.Content
	// Continue 为真时不追加新的用户消息，而是用内部续写提示接着上一条中断的回复继续生成。
	Continue   bool
	Options    llm.StreamOptions
	Scope      workspace.Scope
	Permission PermissionMode
	Approver   Approver
	// MaxSteps 控制单轮最多执行多少步模型调用（<=0 使用默认 24）。
	MaxSteps int
	// DisableTools 为真时不向模型暴露工具（如纯聊天或无工作区模式）。
	DisableTools bool
}

// TurnCallbacks 接收一轮多步对话中的流式增量、工具起止与重试通知。
type TurnCallbacks struct {
	// OnStepStart 在第 2 步及之后的模型调用开始时触发（第 1 步由界面预先建好占位回复）。
	OnStepStart       func(step int, replySeq int)
	OnText            func(string)
	OnThinking        func(string)
	OnToolUseStart    func(id, name string)
	OnToolUseDelta    func(id, partialJSON string)
	OnToolUse         func(llm.Content)
	OnToolStart       func(call llm.Content)
	OnToolOutputDelta func(id, chunk string)
	OnToolDone        func(call llm.Content, result llm.Content)
	OnRetry           func(llm.RetryNotice)
}

// TurnResult 返回本轮写入数据库的首条用户序号、最后一条助手序号与最终回复。
type TurnResult struct {
	UserSeq  int
	ReplySeq int
	Steps    int
	Reply    llm.Message
}

type Agent struct {
	store    *session.Store
	registry *Registry
	// 按会话记住用户点过「以后不再问」的审批键（只在本次进程有效）。
	alwaysMu    sync.Mutex
	alwaysAllow map[string]map[string]bool
}

func New(store *session.Store) *Agent {
	return NewWithRegistry(store, nil)
}

func NewWithRegistry(store *session.Store, registry *Registry) *Agent {
	return &Agent{
		store:       store,
		registry:    registry,
		alwaysAllow: map[string]map[string]bool{},
	}
}

func (a *Agent) Registry() *Registry {
	return a.registry
}

func (a *Agent) sessionAlwaysMap(sessionID string) map[string]bool {
	a.alwaysMu.Lock()
	defer a.alwaysMu.Unlock()
	m := a.alwaysAllow[sessionID]
	if m == nil {
		m = map[string]bool{}
		a.alwaysAllow[sessionID] = m
	}
	return m
}

// Send 用 model 跑一轮纯文本对话，保持简洁向后兼容。
func (a *Agent) Send(ctx context.Context, model Model, sessionID, text string, onText func(string)) (llm.Message, error) {
	res, err := a.SendTurn(ctx, model, TurnRequest{
		SessionID: sessionID,
		Text:      text,
	}, TurnCallbacks{OnText: onText})
	return res.Reply, err
}

// SendTurn 执行一轮完整对话（有注册工具且模型返回 tool_use 时自动多步循环）。
func (a *Agent) SendTurn(ctx context.Context, model Model, req TurnRequest, cb TurnCallbacks) (TurnResult, error) {
	result := TurnResult{UserSeq: -1, ReplySeq: -1}
	if !req.Continue {
		var content []llm.Content
		content = append(content, req.Attachments...)
		if req.Text != "" || len(content) == 0 {
			content = append(content, llm.Content{Type: "text", Text: req.Text})
		}
		user := llm.Message{
			Role:      llm.RoleUser,
			Content:   content,
			Timestamp: time.Now().UnixMilli(),
		}
		seq, err := a.store.AppendReturningSeq(ctx, req.SessionID, user)
		if err != nil {
			return result, err
		}
		result.UserSeq = seq
	}

	maxSteps := req.MaxSteps
	if maxSteps <= 0 {
		maxSteps = defaultMaxSteps
	}
	perm := NormalizePermissionMode(req.Permission)
	var toolDefs []llm.ToolDefinition
	var hooks []Hook
	if a.registry != nil && !req.DisableTools {
		toolDefs = a.registry.Definitions()
		hooks = a.registry.Hooks()
	}

	tc := &ToolContext{
		SessionID:   req.SessionID,
		Scope:       req.Scope,
		Permission:  perm,
		approver:    req.Approver,
		alwaysMu:    &a.alwaysMu,
		alwaysAllow: a.sessionAlwaysMap(req.SessionID),
	}

	for step := 0; step < maxSteps; step++ {
		history, err := a.store.Messages(ctx, req.SessionID)
		if err != nil {
			return result, err
		}
		if req.Continue && step == 0 {
			history = append(history, llm.Message{
				Role:      llm.RoleUser,
				Content:   []llm.Content{{Type: "text", Text: "请接着刚才中断的地方继续回答，不要重复已经写过的内容。"}},
				Timestamp: time.Now().UnixMilli(),
			})
		}
		for _, h := range hooks {
			if h.BeforeModel != nil {
				history = h.BeforeModel(ctx, history)
			}
		}

		startedAt := time.Now().UnixMilli()
		placeholder := llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: ""}},
			Timestamp:  startedAt,
			StartedAt:  startedAt,
			StopReason: llm.StopAborted,
		}
		replySeq, err := a.store.AppendReturningSeq(ctx, req.SessionID, placeholder)
		if err != nil {
			return result, err
		}
		result.ReplySeq = replySeq
		result.Steps = step + 1
		if step > 0 && cb.OnStepStart != nil {
			cb.OnStepStart(step, replySeq)
		}

		opts := req.Options
		if len(toolDefs) > 0 {
			opts.Tools = toolDefs
		}
		if opts.System == "" && (len(toolDefs) > 0 || req.Scope.CWD != "") {
			opts.System = BuildSystemPrompt(req.Scope.CWD, req.Scope.ExtraRoots, perm, len(toolDefs) > 0, hooks)
		}

		reply, modelErr := a.streamStep(ctx, model, req.SessionID, replySeq, startedAt, history, opts, cb)
		result.Reply = reply
		if err := a.store.UpdateRecord(context.WithoutCancel(ctx), req.SessionID, replySeq, reply); err != nil {
			return result, err
		}
		if modelErr != nil || ctx.Err() != nil {
			return result, modelErr
		}

		calls := reply.ToolUses()
		if reply.StopReason != llm.StopToolUse || len(calls) == 0 || a.registry == nil {
			return result, nil
		}

		// 执行本步全部工具调用：相邻只读工具并发跑，写入/命令工具按序串行跑。
		results := a.executeToolBatch(ctx, tc, calls, hooks, cb)
		toolMsg := llm.Message{
			Role:      llm.RoleUser,
			Content:   results,
			Timestamp: time.Now().UnixMilli(),
		}
		if _, err := a.store.AppendReturningSeq(context.WithoutCancel(ctx), req.SessionID, toolMsg); err != nil {
			return result, err
		}
		if ctx.Err() != nil {
			return result, nil
		}
	}
	return result, nil
}

func (a *Agent) streamStep(
	ctx context.Context,
	model Model,
	sessionID string,
	replySeq int,
	startedAt int64,
	history []llm.Message,
	opts llm.StreamOptions,
	cb TurnCallbacks,
) (llm.Message, error) {
	var (
		mu           sync.Mutex
		partialText  strings.Builder
		partialThink strings.Builder
		firstWordAt  int64
		lastFlush    = time.Now()
	)
	const flushInterval = 600 * time.Millisecond
	maybeFlush := func() {
		mu.Lock()
		if time.Since(lastFlush) < flushInterval {
			mu.Unlock()
			return
		}
		lastFlush = time.Now()
		snap := llm.Message{
			Role:        llm.RoleAssistant,
			Timestamp:   time.Now().UnixMilli(),
			StartedAt:   startedAt,
			FirstWordAt: firstWordAt,
			StopReason:  llm.StopAborted,
		}
		if partialThink.Len() > 0 {
			snap.Content = append(snap.Content, llm.Content{Type: "thinking", Thinking: partialThink.String()})
		}
		snap.Content = append(snap.Content, llm.Content{Type: "text", Text: partialText.String()})
		mu.Unlock()
		_ = a.store.UpdateRecord(context.WithoutCancel(ctx), sessionID, replySeq, snap)
	}

	onText := func(delta string) {
		mu.Lock()
		if firstWordAt == 0 && delta != "" {
			firstWordAt = time.Now().UnixMilli()
		}
		partialText.WriteString(delta)
		mu.Unlock()
		if cb.OnText != nil {
			cb.OnText(delta)
		}
		maybeFlush()
	}
	onThinking := func(delta string) {
		mu.Lock()
		partialThink.WriteString(delta)
		mu.Unlock()
		if cb.OnThinking != nil {
			cb.OnThinking(delta)
		}
		maybeFlush()
	}

	var reply llm.Message
	var modelErr error
	if rich, ok := model.(RichModel); ok {
		reply, modelErr = rich.StreamWithOptions(ctx, history, opts, llm.StreamCallbacks{
			OnText:         onText,
			OnThinking:     onThinking,
			OnToolUseStart: cb.OnToolUseStart,
			OnToolUseDelta: cb.OnToolUseDelta,
			OnToolUse:      cb.OnToolUse,
			OnRetry:        cb.OnRetry,
		})
	} else {
		reply, modelErr = model.Stream(ctx, history, onText)
	}
	if reply.StartedAt == 0 {
		reply.StartedAt = startedAt
	}
	if reply.FirstWordAt == 0 && firstWordAt != 0 {
		reply.FirstWordAt = firstWordAt
	}
	if reply.FinishedAt == 0 {
		reply.FinishedAt = time.Now().UnixMilli()
	}
	if reply.Timestamp == 0 {
		reply.Timestamp = reply.FinishedAt
	}
	return reply, modelErr
}

func (a *Agent) executeToolBatch(
	ctx context.Context,
	tc *ToolContext,
	calls []llm.Content,
	hooks []Hook,
	cb TurnCallbacks,
) []llm.Content {
	results := make([]llm.Content, len(calls))
	var cbMu sync.Mutex
	runOne := func(i int) {
		call := calls[i]
		if cb.OnToolStart != nil {
			cbMu.Lock()
			cb.OnToolStart(call)
			cbMu.Unlock()
		}
		start := time.Now()
		callTC := *tc
		if cb.OnToolOutputDelta != nil {
			callID := call.ID
			callTC.OnOutput = func(chunk string) {
				cbMu.Lock()
				cb.OnToolOutputDelta(callID, chunk)
				cbMu.Unlock()
			}
		}
		out := a.runSingleTool(ctx, &callTC, call, hooks)
		res := llm.Content{
			Type:       "tool_result",
			ToolUseID:  call.ID,
			Name:       call.Name,
			Result:     out.Content,
			IsError:    out.IsError,
			Status:     out.Status,
			Summary:    out.Summary,
			DiffPath:   out.DiffPath,
			DiffOld:    out.DiffOld,
			DiffNew:    out.DiffNew,
			DurationMs: time.Since(start).Milliseconds(),
		}
		results[i] = res
		if cb.OnToolDone != nil {
			cbMu.Lock()
			cb.OnToolDone(call, res)
			cbMu.Unlock()
		}
	}

	i := 0
	for i < len(calls) {
		tool, ok := a.registry.Lookup(calls[i].Name)
		if ok && tool.ReadOnly() {
			// 把相邻的只读工具打成一个并发组同时跑。
			j := i + 1
			for j < len(calls) {
				nextTool, nextOK := a.registry.Lookup(calls[j].Name)
				if !nextOK || !nextTool.ReadOnly() {
					break
				}
				j++
			}
			var wg sync.WaitGroup
			for k := i; k < j; k++ {
				wg.Add(1)
				idx := k
				go func() {
					defer wg.Done()
					runOne(idx)
				}()
			}
			wg.Wait()
			i = j
			continue
		}
		runOne(i)
		i++
	}
	return results
}

func (a *Agent) runSingleTool(ctx context.Context, tc *ToolContext, call llm.Content, hooks []Hook) ToolOutput {
	if ctx.Err() != nil {
		return ToolOutput{Content: "已停止执行。", IsError: true, Status: "stopped", Summary: locales.ToolStatusStopped()}
	}
	for _, h := range hooks {
		if h.BeforeTool != nil {
			if override := h.BeforeTool(ctx, tc, call); override != nil {
				return *override
			}
		}
	}
	tool, ok := a.registry.Lookup(call.Name)
	if !ok {
		return ToolOutput{
			Content: fmt.Sprintf("未注册的工具：%s", call.Name),
			IsError: true,
			Summary: locales.AgentUnknownToolSummary(call.Name),
		}
	}
	in := call.Input
	if len(in) == 0 || !json.Valid(in) {
		in = json.RawMessage(`{}`)
	}
	out := tool.Execute(ctx, tc, in)
	for _, h := range hooks {
		if h.AfterTool != nil {
			out = h.AfterTool(ctx, tc, call, out)
		}
	}
	return out
}

// GenerateTitle 在后台把较长的首条消息概括成 6–18 字的会话标题；短于 12 字或已手动改名时跳过。
func (a *Agent) GenerateTitle(ctx context.Context, model Model, sessionID, firstUserText string) (session.Summary, bool, error) {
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
		noRetry := llm.RetryPolicy{Enabled: false}
		reply, err = rich.StreamWithOptions(reqCtx, history, llm.StreamOptions{
			Thinking:  llm.ThinkingOff,
			MaxTokens: 256,
			Retry:     &noRetry,
		}, llm.StreamCallbacks{})
	} else {
		reply, err = model.Stream(reqCtx, history, func(string) {})
	}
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
