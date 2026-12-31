// Package llm 调模型：把中立的消息发给服务商、把流式回复变回中立的消息。
//
// 消息的 JSON 字段名沿用旧实现 `packages/core/llm/src/types/message.ts`，以后读写旧会话库时不用再转一层。
package llm

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// 消息的角色。
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// 一条回复为什么结束，取值和旧实现的 `stopReason` 一致。
const (
	StopDone    = "stop"
	StopToolUse = "tool_use"
	StopLength  = "length"
	StopAborted = "aborted"
	StopError   = "error"
)

// ThinkingEffort 控制模型的思考档位。
type ThinkingEffort string

// ThinkingOff 至 ThinkingPersistent 定义统一的模型深度思考档位枚举。
const (
	ThinkingOff        ThinkingEffort = "off"
	ThinkingMinimal    ThinkingEffort = "minimal"
	ThinkingLow        ThinkingEffort = "low"
	ThinkingMedium     ThinkingEffort = "medium"
	ThinkingHigh       ThinkingEffort = "high"
	ThinkingXHigh      ThinkingEffort = "xhigh"
	ThinkingMax        ThinkingEffort = "max"
	ThinkingUltra      ThinkingEffort = "ultra"
	ThinkingPersistent ThinkingEffort = "persistent"
)

// NormalizeThinkingEffort 保留标准及非空自定义档位；空值仍兼容为关闭。
func NormalizeThinkingEffort(v ThinkingEffort) ThinkingEffort {
	return ThinkingEffort(strings.TrimSpace(string(v)))
}

// BudgetTokens 返回 Anthropic extended thinking 对应的兼容预算 token；关闭时返回 0。
func (e ThinkingEffort) BudgetTokens() int {
	return ThinkingBudget(e)
}

// ToolDefinition 是发给模型的单个工具声明（JSON Schema 格式）。
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

// CanonicalizeSchema 递归规范化工具 JSON Schema（展开内嵌 json.RawMessage 并规整嵌套对象键），
// 保证语义等价的工具定义在任意构造路径下经 json.Marshal 输出逐字节一致的字典序线协议载荷。
func CanonicalizeSchema(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	out := make(map[string]any, len(schema))
	for k, v := range schema {
		out[k] = canonicalizeJSONValue(v)
	}
	return out
}

func canonicalizeJSONValue(v any) any {
	switch x := v.(type) {
	case nil, string, bool, float64, float32, int, int32, int64, uint, uint32, uint64:
		return x
	case []string:
		cp := make([]string, len(x))
		copy(cp, x)
		return cp
	case json.RawMessage:
		if len(x) == 0 {
			return x
		}
		var decoded any
		if err := json.Unmarshal(x, &decoded); err != nil {
			return x
		}
		return canonicalizeJSONValue(decoded)
	case map[string]any:
		return CanonicalizeSchema(x)
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = canonicalizeJSONValue(elem)
		}
		return out
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return v
		}
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return v
		}
		return decoded
	}
}

// Content 是消息里的一段内容：text、thinking、image、tool_use 或 tool_result。
type Content struct {
	AnsweredBy string `json:"answeredBy,omitempty"`
	Type       string `json:"type"`
	// Type == "text"
	Text string `json:"text,omitempty"`
	// Phase 记录 OpenAI Responses 消息项阶段（仅保留白名单值 commentary / final_answer）。
	Phase string `json:"phase,omitempty"`
	// Type == "thinking"
	Thinking         string `json:"thinking,omitempty"`
	Signature        string `json:"signature,omitempty"`
	Redacted         bool   `json:"redacted,omitempty"`
	EncryptedContent string `json:"encryptedContent,omitempty"`
	ReasoningField   string `json:"reasoningField,omitempty"`
	// Type == "image"
	MediaType string `json:"mediaType,omitempty"`
	Data      string `json:"data,omitempty"`
	Path      string `json:"path,omitempty"`
	// Name 在 image 中表示原文件名，在 tool_use/tool_result 中表示工具名。
	Name string `json:"name,omitempty"`
	// Label 与 SourcePath 仅用于本地图片附件芯片展示、打开与撤回还原，不发送给上游模型 API。
	Label      string `json:"label,omitempty"`
	SourcePath string `json:"sourcePath,omitempty"`
	// Type == "tool_use"
	ID    string          `json:"id,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// RawInput 保留流式收到的原始工具参数 JSON 文本（含截断或非法 JSON，用于自愈拆小重跑与前缀缓存回放）。
	RawInput string `json:"rawInput,omitempty"`
	// InputMalformed 显式标记 tool_use 参数 JSON 截断或解析失败，避免被静默当作合法空对象执行。
	InputMalformed bool `json:"inputMalformed,omitempty"`
	// Type == "tool_result"
	ToolUseID string `json:"toolUseId,omitempty"`
	Result    string `json:"content,omitempty"`
	// Images 存放工具结果附带的多模态图片块（Type == "image"），按三协议各自规范编码发送。
	Images  []Content `json:"images,omitempty"`
	IsError bool      `json:"isError,omitempty"`
	// Status 细化工具结果终态："stopped"（用户中止）、"denied"（用户拒批），空串表示正常成功或常规失败。
	Status string `json:"status,omitempty"`
	// 工具结果的展示元数据（仅持久化用于前端 Diff 卡片与延迟目标展示，不发给模型 API）。
	Summary       string          `json:"summary,omitempty"`
	DiffPath      string          `json:"diffPath,omitempty"`
	DiffOld       string          `json:"diffOld,omitempty"`
	DiffNew       string          `json:"diffNew,omitempty"`
	StartedAt     int64           `json:"startedAt,omitempty"`
	DurationMs    int64           `json:"durationMs,omitempty"`
	Details       json.RawMessage `json:"details,omitempty"`
	Changes       *FileChangeRef  `json:"changes,omitempty"`
	ResolvedName  string          `json:"resolvedName,omitempty"`
	ResolvedInput json.RawMessage `json:"resolvedInput,omitempty"`
}

// FileChangeRef 记录单个工具结果关联的文件变更快照索引与降级警告（仅本地持久化，不发给上游模型）。
type FileChangeRef struct {
	IDs     []string `json:"ids,omitempty"`
	Paths   []string `json:"paths,omitempty"`
	Warning string   `json:"warning,omitempty"`
	NoGit   bool     `json:"noGit,omitempty"` // 命令在没有 Git 的目录里运行，改过哪些文件无从得知
}

// HasRecord 返回是否真的记到了文件变更或降级原因；只带 NoGit 标记时没有可展示、可撤回的内容。
func (r *FileChangeRef) HasRecord() bool {
	return r != nil && (len(r.IDs) > 0 || r.Warning != "")
}

// Usage 是一次回复用掉的 token。
type Usage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cacheRead"`
	CacheWrite int `json:"cacheWrite"`
	Total      int `json:"total"`
}

// FileAttachment 记录用户消息附带的本地文件来源元数据（仅用于本地会话持久化、撤回还原与 UI 引用展示，不发送给上游模型 API）。
type FileAttachment struct {
	Name       string `json:"name,omitempty"`
	Label      string `json:"label,omitempty"`
	Path       string `json:"path,omitempty"`
	Kind       string `json:"kind,omitempty"`
	MediaType  string `json:"mediaType,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	TotalChars int    `json:"totalChars,omitempty"`
	Bodiless   bool   `json:"bodiless,omitempty"`
	ImageOnly  bool   `json:"imageOnly,omitempty"`
}

// Message 是会话里的一条消息。助手消息才有 API 到 FinishedAt 这些字段。
type Message struct {
	Role    string    `json:"role"`
	Content []Content `json:"content"`
	// DisplayText 单独保留用户手打正文（不含展开后的附件内容块），用于撤回/分叉与界面纯正文展示。
	DisplayText string `json:"displayText,omitempty"`
	// Attachments 记录用户消息附带的本地文件来源路径（仅用于本地会话持久化与 UI 引用展示，不发送给上游模型 API）。
	Attachments []FileAttachment `json:"attachments,omitempty"`
	// Synthetic 标记系统自动注入的续写、环境日期或增量更新消息，转录气泡与 Markdown 导出默认隐藏。
	Synthetic bool `json:"synthetic,omitempty"`
	// MidTurn 标记轮次中途（如自愈续写或催促）自动插入的合成消息，不触发新轮首冻或重复检测清零。
	MidTurn bool `json:"midTurn,omitempty"`
	// Steered 标记运行中由步骤边界插话注入的用户消息，不切分新回合。
	Steered bool `json:"steered,omitempty"`
	// Timestamp 是 Unix 毫秒。
	Timestamp int64 `json:"timestamp"`

	API          string `json:"api,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	Usage        *Usage `json:"usage,omitempty"`
	StopReason   string `json:"stopReason,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`

	// 计时元数据（Unix 毫秒），重启后保留耗时与生成速度显示。
	StartedAt   int64 `json:"startedAt,omitempty"`
	FirstWordAt int64 `json:"firstWordAt,omitempty"`
	FinishedAt  int64 `json:"finishedAt,omitempty"`
	// FileChanges 记录回合级观测到的文件变更快照索引（仅本地持久化，不发给上游模型 API）。
	FileChanges *FileChangeRef `json:"fileChanges,omitempty"`
}

// Text 把消息里的文本段连起来。
func (m Message) Text() string {
	text := ""
	for _, part := range m.Content {
		if part.Type == "text" {
			text += part.Text
		}
	}
	return text
}

// SpokenText 返回用户实际键入的正文（优先 DisplayText，兼容老消息回落 Text()）。
func (m Message) SpokenText() string {
	if m.DisplayText != "" {
		return m.DisplayText
	}
	return m.Text()
}

// ThinkingText 把消息里的思考段连起来。
func (m Message) ThinkingText() string {
	out := ""
	for _, part := range m.Content {
		if part.Type == "thinking" {
			out += part.Thinking
		}
	}
	return out
}

// Images 返回消息里的全部图片内容块。
func (m Message) Images() []Content {
	var imgs []Content
	for _, part := range m.Content {
		if part.Type == "image" {
			imgs = append(imgs, part)
		}
	}
	return imgs
}

// ToolUses 返回助手消息里的全部工具调用请求。
func (m Message) ToolUses() []Content {
	var out []Content
	for _, part := range m.Content {
		if part.Type == "tool_use" {
			out = append(out, part)
		}
	}
	return out
}

// ToolResults 返回用户消息里的全部工具执行结果。
func (m Message) ToolResults() []Content {
	var out []Content
	for _, part := range m.Content {
		if part.Type == "tool_result" {
			out = append(out, part)
		}
	}
	return out
}

// IsToolResultOnly 判断该消息是否只由 tool_result 构成（非用户手打气泡）。
func (m Message) IsToolResultOnly() bool {
	if m.Role != RoleUser || len(m.Content) == 0 {
		return false
	}
	for _, part := range m.Content {
		if part.Type != "tool_result" {
			return false
		}
	}
	return true
}

// CloneFileChangeRef 返回 FileChangeRef 的深拷贝，隔离底层切片别名修改。
func CloneFileChangeRef(ref *FileChangeRef) *FileChangeRef {
	if ref == nil {
		return nil
	}
	return &FileChangeRef{
		IDs:     slices.Clone(ref.IDs),
		Paths:   slices.Clone(ref.Paths),
		Warning: ref.Warning,
		NoGit:   ref.NoGit,
	}
}

// CloneContent 返回单段 Content 的完整深拷贝（含 Input/Details/ResolvedInput、Changes 与递归 Images）。
func CloneContent(c Content) Content {
	cp := c
	if c.Input != nil {
		cp.Input = bytes.Clone(c.Input)
	}
	if c.Details != nil {
		cp.Details = bytes.Clone(c.Details)
	}
	if c.ResolvedInput != nil {
		cp.ResolvedInput = bytes.Clone(c.ResolvedInput)
	}
	cp.Changes = CloneFileChangeRef(c.Changes)
	if len(c.Images) > 0 {
		cp.Images = make([]Content, len(c.Images))
		for i, img := range c.Images {
			cp.Images[i] = CloneContent(img)
		}
	} else if c.Images != nil {
		cp.Images = []Content{}
	}
	return cp
}

// CloneMessage 返回单条 Message 的完整深拷贝（含 Usage、FileChanges、Attachments 与递归 Content）。
func CloneMessage(m Message) Message {
	cp := m
	if m.Usage != nil {
		u := *m.Usage
		cp.Usage = &u
	}
	cp.FileChanges = CloneFileChangeRef(m.FileChanges)
	cp.Attachments = slices.Clone(m.Attachments)
	if len(m.Content) > 0 {
		cp.Content = make([]Content, len(m.Content))
		for i, c := range m.Content {
			cp.Content[i] = CloneContent(c)
		}
	} else if m.Content != nil {
		cp.Content = []Content{}
	}
	return cp
}

// CloneMessages 返回消息切片的完整深拷贝，供钩子拦截、压缩与缓存快照隔离原始历史修改。
func CloneMessages(src []Message) []Message {
	if len(src) == 0 {
		return nil
	}
	out := make([]Message, len(src))
	for i, m := range src {
		out[i] = CloneMessage(m)
	}
	return out
}

// RetryStrategy 定义两次重试之间的等待方式：固定间隔（含抖动）或线性递增。
type RetryStrategy string

// RetryStrategyFixed 等常量定义请求失败重试的退避策略与合法间隔上下界。
const (
	RetryStrategyFixed  RetryStrategy = "fixed"
	RetryStrategyLinear RetryStrategy = "linear"

	// RetryMinIntervalMs / RetryMaxIntervalMs 定义重试间隔合法边界（1 秒至 1 小时）。
	RetryMinIntervalMs = 1_000
	RetryMaxIntervalMs = 3_600_000
	// RetryMaxCount 定义有限重试次数上限。
	RetryMaxCount = 1_000_000
	// MaxServerRetryWait 定义尊重服务端 Retry-After 的单次最长等待上限（5 分钟）。
	MaxServerRetryWait = 5 * time.Minute
	// DefaultStreamIdleTimeout 为 SSE 字节流无数据时的默认空闲超时（10 分钟）。
	DefaultStreamIdleTimeout = 10 * time.Minute
)

// RetryInt 返回指向整数重试次数的指针（nil 表示无限重试直到人工中止）。
func RetryInt(n int) *int {
	v := n
	return &v
}

// RetryRule 描述单一故障类别（网络中断或上游临时故障）的重试次数与退避节奏。
type RetryRule struct {
	// Retries 为 nil 表示无限重试，0 表示不重试，正整数表示最大重试次数。
	Retries       *int          `json:"retries"`
	Strategy      RetryStrategy `json:"strategy"`
	IntervalMs    int           `json:"intervalMs"`
	MaxIntervalMs int           `json:"maxIntervalMs"`
}

// RetryPolicy 分别控制网络故障与上游临时故障的独立重试策略。
type RetryPolicy struct {
	Network  RetryRule `json:"network"`
	Upstream RetryRule `json:"upstream"`
}

// DefaultRetryRule 返回指定故障类别的默认规则。
func DefaultRetryRule(kind FailureKind) RetryRule {
	strategy := RetryStrategyFixed
	if kind == FailureNetwork {
		strategy = RetryStrategyLinear
	}
	return RetryRule{
		Retries:       RetryInt(10),
		Strategy:      strategy,
		IntervalMs:    5_000,
		MaxIntervalMs: 30_000,
	}
}

// DefaultRetryPolicy 返回默认双规则重试策略（网络 10 次 5s 起线性递增至 30s；上游 10 次固定每 5s）。
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		Network:  DefaultRetryRule(FailureNetwork),
		Upstream: DefaultRetryRule(FailureUpstream),
	}
}

// NoRetryPolicy 返回立即失败、不进行任何重试的策略（供连接探测与后台标题等非阻塞调用使用）。
func NoRetryPolicy() RetryPolicy {
	zero := func() *int { return RetryInt(0) }
	return RetryPolicy{
		Network:  RetryRule{Retries: zero(), Strategy: RetryStrategyLinear, IntervalMs: 5_000, MaxIntervalMs: 30_000},
		Upstream: RetryRule{Retries: zero(), Strategy: RetryStrategyFixed, IntervalMs: 5_000, MaxIntervalMs: 30_000},
	}
}

// NormalizeRetryRule 按合法边界钳制单条重试规则。
func NormalizeRetryRule(r RetryRule, fallbackKind FailureKind) RetryRule {
	def := DefaultRetryRule(fallbackKind)
	out := RetryRule{
		Strategy:      r.Strategy,
		IntervalMs:    r.IntervalMs,
		MaxIntervalMs: r.MaxIntervalMs,
	}
	if r.Retries != nil {
		clamped := min(RetryMaxCount, max(0, *r.Retries))
		out.Retries = &clamped
	}
	if out.Strategy != RetryStrategyFixed && out.Strategy != RetryStrategyLinear {
		out.Strategy = def.Strategy
	}
	if out.IntervalMs <= 0 {
		out.IntervalMs = def.IntervalMs
	}
	out.IntervalMs = min(RetryMaxIntervalMs, max(RetryMinIntervalMs, out.IntervalMs))
	if out.MaxIntervalMs <= 0 {
		out.MaxIntervalMs = max(def.MaxIntervalMs, out.IntervalMs)
	}
	out.MaxIntervalMs = min(RetryMaxIntervalMs, max(out.IntervalMs, out.MaxIntervalMs))
	return out
}

// NormalizeRetryPolicy 规范化网络与上游两条重试规则。
func NormalizeRetryPolicy(p RetryPolicy) RetryPolicy {
	return RetryPolicy{
		Network:  NormalizeRetryRule(p.Network, FailureNetwork),
		Upstream: NormalizeRetryRule(p.Upstream, FailureUpstream),
	}
}

// RetryNotice 在下一次重试等待前发给界面，展示故障轨道、原因、计数（MaxAttempts<=0 表示无限）与等待时长。
type RetryNotice struct {
	Track       FailureKind
	Attempt     int
	MaxAttempts int
	Infinite    bool
	Delay       time.Duration
	Reason      string
	Detail      string
}

// StreamCallbacks 接收流式回复过程中的增量、流重置与重试通知；未设置的回调会安全忽略。
type StreamCallbacks struct {
	OnText         func(string)
	OnThinking     func(string)
	OnToolUseStart func(id, name string)
	OnToolUseDelta func(id, partialJSON string)
	OnToolUse      func(Content)
	OnRetry        func(RetryNotice)
	// OnReset 在流中途中断并准备整轮重试前触发，供调用方清空前一次半截流式输出。
	OnReset func()
}

// SystemSegment 表示发往模型端点的单段结构化系统提示词；
// CacheBreak 为 true 时提示支持分段缓存的协议适配器（如 Anthropic Messages）在该段末尾放置缓存断点。
type SystemSegment struct {
	ID         string
	Text       string
	CacheBreak bool
}

// SingleSystemSegment 将非空系统提示词文本包装为单元素 SystemSegment 切片；空串或纯空白返回 nil。
func SingleSystemSegment(id, text string) []SystemSegment {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	return []SystemSegment{{
		ID:   strings.TrimSpace(id),
		Text: trimmed,
	}}
}

// JoinSystemSegments 按顺序以双换行确定性拼接全部非空系统提示词段，供单一 system/instructions 协议适配器使用。
func JoinSystemSegments(segs []SystemSegment) string {
	parts := make([]string, 0, len(segs))
	for _, seg := range segs {
		if t := strings.TrimSpace(seg.Text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n")
}

// ResponseFormat 描述发往模型的结构化 JSON 输出格式约束（"json_object" 或 "json_schema"）。
type ResponseFormat struct {
	Type   string
	Name   string
	Schema json.RawMessage
	Strict bool
}

// PrefixWireOptions 封装单次模型请求中影响 Prompt Cache 前缀字节形态的线编码选项，
// 供主对话已受理前缀快照与 L1 热缓存分叉压缩按字节同构复用。
type PrefixWireOptions struct {
	System             []SystemSegment
	Tools              []ToolDefinition
	Thinking           ThinkingEffort
	ServiceTier        ServiceTier
	SupportsThinking   *bool
	SupportsImages     *bool
	ThinkingOptions    []ThinkingOption
	ResponsesImageMode string
	Route              string
	MediaDir           string
}

// StreamOptions 控制单次模型请求的附加参数。
type StreamOptions struct {
	System   []SystemSegment
	Tools    []ToolDefinition
	Thinking ThinkingEffort
	// ResponseFormat 可选指定本次请求的结构化 JSON 输出约束；不支持原生字段的端点可按 ParamResponseFormat 降级。
	ResponseFormat *ResponseFormat
	// ServiceTier 指定本次请求的服务优先级档位（如 OpenAI 的 "priority"）；空串表示标准默认，不发送该字段。
	ServiceTier ServiceTier
	// SupportsThinking 为 nil 表示旧调用方未提供模型能力；非 nil 时严格按模型能力发思考开关。
	SupportsThinking *bool
	// SupportsImages 为 nil 时默认允许发图；为 false 时将用户与工具结果中的图片降级为文字占位。
	SupportsImages  *bool
	ThinkingOptions []ThinkingOption
	MaxTokens       int
	Retry           *RetryPolicy
	// RetrySource 若非 nil，每次重试等待前同步读取最新策略，使设置页修改对进行中请求立即生效。
	RetrySource func() RetryPolicy
	// SessionID 可选透传给支持缓存路由键/元数据的协议端点。
	SessionID string
	// ResponsesImageMode 控制 Responses 协议工具结果图片的编码模式：""/"inline" 为内联数组，"lifted" 为紧跟 user 消息。
	ResponsesImageMode string
	// IdleTimeout 为 SSE 空闲断流超时；<= 0 时默认 DefaultStreamIdleTimeout（10 分钟）。
	IdleTimeout time.Duration
	// Route 指定特殊通道标识（如 ProviderRouteChatGPTPlan），透传协议级专属约束。
	Route string
	// MediaDir 用于按 Content.Path 读取本地图片文件。
	MediaDir string
}

// PrefixWire 提取当前请求中影响 Prompt Cache 前缀字节形态的线编码选项子集。
func (o StreamOptions) PrefixWire() PrefixWireOptions {
	return PrefixWireOptions{
		System:             o.System,
		Tools:              o.Tools,
		Thinking:           o.Thinking,
		ServiceTier:        o.ServiceTier,
		SupportsThinking:   o.SupportsThinking,
		SupportsImages:     o.SupportsImages,
		ThinkingOptions:    o.ThinkingOptions,
		ResponsesImageMode: o.ResponsesImageMode,
		Route:              o.Route,
		MediaDir:           o.MediaDir,
	}
}

// ApplyPrefixWire 将前缀线编码选项写回当前 StreamOptions，不触碰其余非前缀字段。
func (o *StreamOptions) ApplyPrefixWire(pw PrefixWireOptions) {
	if o == nil {
		return
	}
	o.System = pw.System
	o.Tools = pw.Tools
	o.Thinking = pw.Thinking
	o.ServiceTier = pw.ServiceTier
	o.SupportsThinking = pw.SupportsThinking
	o.SupportsImages = pw.SupportsImages
	o.ThinkingOptions = pw.ThinkingOptions
	o.ResponsesImageMode = pw.ResponsesImageMode
	o.Route = pw.Route
	o.MediaDir = pw.MediaDir
}
