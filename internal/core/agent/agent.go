// agent.go 定义 Agent 核心接口、对话轮次请求/回调契约以及流式推演主循环。
package agent

import (
	"context"
	"strings"
	"sync"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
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
	// FileRefs 记录用户消息附带的本地文件来源路径，随用户消息落盘供环境卡片引用分节展示。
	FileRefs []llm.FileAttachment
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
	// ProviderID 与 ModelID 为费用账本与流式草稿头的兜底标识（响应缺失时使用）。
	ProviderID string
	ModelID    string
	// Pricing 为当前模型已解析定价（如 ZeroPricing 或目录/自定义单价），供 spend 账本入账。
	Pricing *llm.ModelPricing
}

// TurnCallbacks 接收一轮多步对话中的流式增量、工具起止与重试通知。
type TurnCallbacks struct {
	// OnStepStart 在第 2 步及之后的模型调用开始时触发（第 1 步由界面预先建好占位回复）。
	OnStepStart func(step int, replySeq int)
	// OnStepSaved 在某一步助手回复写入正式 records 后回调其真实 seq。
	OnStepSaved       func(step int, replySeq int)
	OnText            func(string)
	OnThinking        func(string)
	OnReset           func()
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
	// alwaysStore 为本机持久化的「以后不再问」存储；为空时退回按会话内存 map（供无盘单测）。
	alwaysStore *AlwaysAllowStore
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

// SetAlwaysAllowStore 注入本机持久化永久授权存储，供工具审批与设置页撤销实时共享。
func (a *Agent) SetAlwaysAllowStore(s *AlwaysAllowStore) {
	a.alwaysMu.Lock()
	a.alwaysStore = s
	a.alwaysMu.Unlock()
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
		if len(req.FileRefs) > 0 {
			user.Attachments = append([]llm.FileAttachment(nil), req.FileRefs...)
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

	a.alwaysMu.Lock()
	alwaysStore := a.alwaysStore
	a.alwaysMu.Unlock()

	tc := &ToolContext{
		SessionID:   req.SessionID,
		Scope:       req.Scope,
		Permission:  perm,
		approver:    req.Approver,
		alwaysStore: alwaysStore,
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
		result.ReplySeq = -1
		result.Steps = step + 1
		if step > 0 && cb.OnStepStart != nil {
			cb.OnStepStart(step, -1)
		}

		opts := req.Options
		if opts.SessionID == "" {
			opts.SessionID = req.SessionID
		}
		if len(toolDefs) > 0 {
			opts.Tools = toolDefs
		}
		if opts.System == "" && (len(toolDefs) > 0 || req.Scope.CWD != "") {
			opts.System = BuildSystemPrompt(req.Scope.CWD, req.Scope.ExtraRoots, perm, len(toolDefs) > 0, hooks)
		}

		head := session.DraftHead{
			Provider:  req.ProviderID,
			Model:     req.ModelID,
			Timestamp: startedAt,
		}
		reply, thinkingMS, modelErr := a.streamStep(ctx, model, req.SessionID, head, startedAt, history, opts, cb)
		result.Reply = reply
		if ctx.Err() != nil && modelErr == nil && !hasReplyContent(reply) {
			// 用户在首字产生前取消且无报错内容时直接清草稿，避免落盘空白占位消息。
			result.Reply.StopReason = llm.StopAborted
			_ = a.store.DropDraft(context.WithoutCancel(ctx), req.SessionID)
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0)
			return result, nil
		}
		if reply.Role == "" {
			reply.Role = llm.RoleAssistant
		}
		replySeq, err := a.store.AppendReturningSeq(context.WithoutCancel(ctx), req.SessionID, reply)
		if err != nil {
			return result, err
		}
		result.ReplySeq = replySeq
		if cb.OnStepSaved != nil {
			cb.OnStepSaved(step, replySeq)
		}
		if modelErr != nil || ctx.Err() != nil {
			if ctx.Err() != nil && modelErr == nil {
				result.Reply.StopReason = llm.StopAborted
			}
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0)
			return result, modelErr
		}

		calls := reply.ToolUses()
		if reply.StopReason != llm.StopToolUse || len(calls) == 0 || a.registry == nil {
			a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, 0, 0, 0)
			return result, nil
		}

		// 执行本步全部工具调用：相邻只读工具并发跑，写入/命令工具按序串行跑。
		toolStart := time.Now()
		results := a.executeToolBatch(ctx, tc, calls, hooks, cb)
		toolMS := time.Since(toolStart).Milliseconds()
		toolErrors := 0
		for _, r := range results {
			if r.IsError {
				toolErrors++
			}
		}
		a.recordStepSpend(ctx, req.SessionID, req.ProviderID, req.ModelID, req.Pricing, reply, thinkingMS, len(calls), toolErrors, toolMS)
		toolMsg := llm.Message{
			Role:      llm.RoleUser,
			Content:   results,
			Timestamp: time.Now().UnixMilli(),
		}
		if _, err := a.store.AppendReturningSeq(context.WithoutCancel(ctx), req.SessionID, toolMsg); err != nil {
			return result, err
		}
		if ctx.Err() != nil {
			result.Reply.StopReason = llm.StopAborted
			return result, nil
		}
	}
	return result, nil
}

func (a *Agent) streamStep(
	ctx context.Context,
	model Model,
	sessionID string,
	head session.DraftHead,
	startedAt int64,
	history []llm.Message,
	opts llm.StreamOptions,
	cb TurnCallbacks,
) (llm.Message, int64, error) {
	var (
		mu                sync.Mutex
		partialText       strings.Builder
		partialThink      strings.Builder
		firstWordAt       int64
		thinkingStartedAt time.Time
		thinkingMS        int64
	)
	updateDraft := func() {
		mu.Lock()
		blocks := draftContentSnapshot(partialThink.String(), partialText.String())
		mu.Unlock()
		if len(blocks) == 0 {
			return
		}
		// 草稿为崩溃恢复辅助，单次写入失败由下一次增量重试覆盖。
		_ = a.store.UpdateDraft(context.WithoutCancel(ctx), sessionID, head, blocks)
	}
	closeThink := func() {
		if !thinkingStartedAt.IsZero() && thinkingMS == 0 {
			thinkingMS = max(int64(1), time.Since(thinkingStartedAt).Milliseconds())
		}
	}

	onText := func(delta string) {
		mu.Lock()
		closeThink()
		if firstWordAt == 0 && delta != "" {
			firstWordAt = time.Now().UnixMilli()
		}
		partialText.WriteString(delta)
		mu.Unlock()
		if cb.OnText != nil {
			cb.OnText(delta)
		}
		updateDraft()
	}
	onThinking := func(delta string) {
		mu.Lock()
		if thinkingStartedAt.IsZero() && delta != "" {
			thinkingStartedAt = time.Now()
		}
		partialThink.WriteString(delta)
		mu.Unlock()
		if cb.OnThinking != nil {
			cb.OnThinking(delta)
		}
		updateDraft()
	}
	onReset := func() {
		mu.Lock()
		partialText.Reset()
		partialThink.Reset()
		firstWordAt = 0
		thinkingStartedAt = time.Time{}
		thinkingMS = 0
		mu.Unlock()
		_ = a.store.DropDraft(context.WithoutCancel(ctx), sessionID)
		if cb.OnReset != nil {
			cb.OnReset()
		}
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
			OnReset:        onReset,
		})
	} else {
		reply, modelErr = model.Stream(ctx, history, onText)
	}
	mu.Lock()
	closeThink()
	finalThinkingMS := thinkingMS
	finalFirstWord := firstWordAt
	mu.Unlock()
	if reply.StartedAt == 0 {
		reply.StartedAt = startedAt
	}
	if reply.FirstWordAt == 0 && finalFirstWord != 0 {
		reply.FirstWordAt = finalFirstWord
	}
	if reply.FinishedAt == 0 {
		reply.FinishedAt = time.Now().UnixMilli()
	}
	if reply.Timestamp == 0 {
		reply.Timestamp = reply.FinishedAt
	}
	return reply, finalThinkingMS, modelErr
}
