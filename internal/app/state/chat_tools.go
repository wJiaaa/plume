// chat_tools.go 定义工具调用条目 ToolCallEntry、待审批载荷及流式参数解析方法。
package state

import (
	"encoding/json"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"plume/internal/app/state/anim"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"strings"
	"sync"
	"time"
)

type ParsedToolArgs struct {
	Valid, Pending, Done        bool
	Name, Category, BashSummary string
	InputPtr                    *byte
	InputLen, PartialLen        int
	DetailsPtr                  *byte
	DetailsLen                  int
	Effective                   json.RawMessage
	Path, Command, Pattern      string
	Description, URL, Query     string
	JobID, JobDesc              string
	BashKill                    bool
	Offset, Limit               int
	HasOffset, HasLimit         bool
}

type toolCallLightArgs struct {
	Path, Command, Pattern, Description, URL, Query string
	Offset, Limit                                   *float64
}

type toolCallJobMetaRaw struct {
	JobIDSnake  any    `json:"job_id"`
	JobIDCamel  any    `json:"jobId"`
	ID          any    `json:"id"`
	Description string `json:"description"`
	Command     string `json:"command"`
	Kill        bool   `json:"kill"`
}

type ToolCallEntry struct {
	Id, Name, Status, Summary, Result, LiveOutput string
	Input                                         json.RawMessage
	PartialInput                                  string
	partialBuf                                    *strings.Builder
	streamedContentOpen, streamedEscape           bool
	StreamedLines                                 int
	StreamedPath                                  string
	LastDeltaNotifyAt                             time.Time
	Pending, IsError, Done, Expanded              bool
	DurationMs                                    int64
	StartedAt, FinishedAt                         time.Time
	DiffPath, DiffOld, DiffNew                    string
	DiffAdded, DiffRemoved, DiffTruncated         int
	DiffDoc                                       *statewf.DiffDocument
	DiffFits                                      bool
	Changes                                       *llm.FileChangeRef
	Details                                       json.RawMessage
	ReadEdBuf, ReadPreviewBuf                     *editor.Buffer
	ReadEdFits, ReadEdParsed                      bool
	ReadEdTailNote                                string
	CopiedUntil, OutCopiedUntil                   time.Time
	ParsedArgs                                    ParsedToolArgs
	// AnsweredBy 记录由父会话或守护代理代答时的归属标签（为空时不展示注脚）。
	AnsweredBy string
	// stableID 记录首次渲染入槽时的原始调用 ID，使 OnToolCallIDReconcile 对齐业务 Id 时 UI 锚定键不变。
	stableID string
	deltaRev *ui.Signal[uint64]
}

// toolGroupMember 是聚合工具组内的单个成员：一次工具调用或穿插在其中的思考块。
type ToolGroupMember struct {
	Call         *ToolCallEntry
	ThinkingMsg  *ChatMessage
	ThinkingLive bool
}

// RequestKindOffer 与 RequestKindElicitation 转发共用请求类型常量，供壳层插件免直引 state/workflow。
const (
	RequestKindOffer       = statewf.RequestKindOffer
	RequestKindElicitation = statewf.RequestKindElicitation
)

// PendingApproval 描述统一待审批/问答/计划/另开会话/MCP 表单请求队列中的单条挂起项。
type PendingApproval struct {
	AnsweredBy    string
	Kind          statewf.HumanRequestKind
	Req           agent.ApprovalRequest
	RespCh        chan agent.ApprovalDecision
	AllowFeedback bool // true 表示工具执行审批卡（可展开「附原因」引导续跑）；false 表示来信放行等非工具受保护卡
	HumanReq      *workflow.HumanRequest
	HumanRespCh   chan workflow.HumanResponse
	AskPayload    *workflow.AskUserInput
	AskMeta       json.RawMessage // 插件自定义 request_card/steward 透传元数据，与纯单轨 AskUserInput 解耦
	PlanPayload   *statewf.PlanPayload
	Elicit        *stateext.ElicitationForm
	WaitingText   string
	OnDismiss     func()
	DiffDoc       *statewf.DiffDocument
	DiffFits      bool
	ShownAt       time.Time // 卡片首次展示的主线程时间戳，供键盘快捷键防误触冷却窗口使用
	ExpiresAt     time.Time
	Answering     bool
	SettleOnce    sync.Once
	CopiedUntil   time.Time
}

func (tc *ToolCallEntry) IsRealFailure() bool {
	return tc.Done && tc.IsError && tc.Status != "stopped" && tc.Status != "denied" && tc.Status != "unanswered"
}

// ApplyResolvedIdentity 将延迟代理工具（tool_call）在内核解析出的真实目标工具名与入参投影到前端展示条目，
// 使下游胶囊、ToolLineRule 与插件 tool_card 直接按真实工具身份渲染而无需感知外层代理协议。
func (tc *ToolCallEntry) ApplyResolvedIdentity(resolvedName string, resolvedInput json.RawMessage) {
	if tc == nil {
		return
	}
	name := strings.TrimSpace(resolvedName)
	if name == "" {
		return
	}
	tc.Name = name
	tc.Input = append(json.RawMessage(nil), resolvedInput...)
	tc.PartialInput = ""
	tc.ParsedArgs = ParsedToolArgs{}
}

// ReconcileID 在保留首次 UI 锚定键的前提下将工具调用 ID 对齐为宿主权威 ID，
// 避免外部引擎运行态对齐 ID 时触发工具组或工具行卸载重挂与二次入场抖动。
func (tc *ToolCallEntry) ReconcileID(newID string) {
	if tc == nil || newID == "" || tc.Id == newID {
		return
	}
	if tc.stableID == "" && tc.Id != "" {
		tc.stableID = tc.Id
	}
	tc.Id = newID
}

// StableKey 返回工具调用在当前会话视图生命周期内不可变的 UI 锚定标识。
func (tc *ToolCallEntry) StableKey() string {
	if tc == nil {
		return ""
	}
	if tc.stableID != "" {
		return tc.stableID
	}
	return tc.Id
}

// LiveOutput 实时输出的内存窗口上限：超过阈值即裁剪为末尾 keep 窗口，
// 保证长命令后期输出仍可见（此前实现攒满即停，用户永远只能看到最旧一段）。
const (
	liveOutputKeepBytes     = 32 * 1024
	liveOutputTrimThreshold = 48 * 1024
)

// AppendLiveOutput 追加一段实时输出碎片；窗口超限后只保留末尾内容，
// 裁剪点向后对齐到 rune 边界，避免截出半个多字节字符造成乱码。
func (tc *ToolCallEntry) AppendLiveOutput(chunk string) {
	if tc == nil || chunk == "" {
		return
	}
	tc.LiveOutput += chunk
	if n := len(tc.LiveOutput); n > liveOutputTrimThreshold {
		keep := tc.LiveOutput[n-liveOutputKeepBytes:]
		for len(keep) > 0 && keep[0]&0xC0 == 0x80 {
			keep = keep[1:]
		}
		tc.LiveOutput = keep
	}
}

// AppendPartialInput 以 O(1) 均摊成本增量追加工具参数流碎片，并同步增量统计 write 的内容行数与路径，
// 彻底消灭每 token 对 25KB 参数做 O(N^2) 字符串拼接与全量重扫。返回 pathJustFound 供回调决定是否立即刷新 UI。
func (tc *ToolCallEntry) AppendPartialInput(chunk string) (pathJustFound bool) {
	if tc == nil || chunk == "" {
		return false
	}
	if tc.partialBuf == nil {
		tc.partialBuf = &strings.Builder{}
		if tc.PartialInput != "" {
			tc.partialBuf.WriteString(tc.PartialInput)
		}
	}
	prevLen := tc.partialBuf.Len()
	tc.partialBuf.WriteString(chunk)
	if tc.Name == "write" {
		if tc.StreamedPath == "" && tc.partialBuf.Len() <= 4096 {
			if p := kit.ExtractStreamedJSONString(tc.partialBuf.String(), "path"); p != "" {
				tc.StreamedPath, pathJustFound = p, true
			}
		}
		if !tc.streamedContentOpen {
			full, start := tc.partialBuf.String(), max(0, prevLen-16)
			if rel := strings.Index(full[start:], `"content"`); rel >= 0 {
				if rest := full[start+rel+len(`"content"`):]; strings.IndexByte(rest, ':') >= 0 {
					after := strings.TrimLeft(rest[strings.IndexByte(rest, ':')+1:], " \t\r\n")
					if len(after) > 0 && after[0] == '"' {
						tc.streamedContentOpen, tc.StreamedLines = true, 1
						tc.countDeltaEscapedNewlines(after[1:])
					}
				}
			}
		} else {
			tc.countDeltaEscapedNewlines(chunk)
		}
	}
	return pathJustFound
}

func (tc *ToolCallEntry) countDeltaEscapedNewlines(chunk string) {
	for i := 0; i < len(chunk); i++ {
		ch := chunk[i]
		if tc.streamedEscape {
			if ch == 'n' {
				tc.StreamedLines++
			}
			tc.streamedEscape = false
			continue
		}
		if ch == '\\' {
			tc.streamedEscape = true
		} else if ch == '"' {
			tc.streamedContentOpen = false
			return
		}
	}
}

// SetFinalInput 在完整工具参数到达时落定 Input，并释放流式拼接缓冲。
func (tc *ToolCallEntry) SetFinalInput(raw json.RawMessage) {
	if tc != nil {
		tc.Input, tc.partialBuf, tc.PartialInput = raw, nil, ""
	}
}

func (tc *ToolCallEntry) EnsureParsedArgs() *ParsedToolArgs {
	p := &tc.ParsedArgs
	var ptr, detPtr *byte
	if len(tc.Input) > 0 {
		ptr = &tc.Input[0]
	}
	if len(tc.Details) > 0 {
		detPtr = &tc.Details[0]
	}
	partialLen := len(tc.PartialInput)
	if tc.partialBuf != nil {
		partialLen = tc.partialBuf.Len()
	}
	// 流式 write 已拿到路径且尚未落定完整 Input 时，无需每多 1 字节就失效重建 ParsedArgs。
	if p.Valid && p.Name == tc.Name && p.Pending == tc.Pending && p.Done == tc.Done &&
		p.InputPtr == ptr && p.InputLen == len(tc.Input) &&
		p.DetailsPtr == detPtr && p.DetailsLen == len(tc.Details) {
		if len(tc.Input) > 0 || (tc.Pending && !tc.Done && (tc.Name != "write" || p.Path != "" || tc.StreamedPath == p.Path)) || p.PartialLen == partialLen {
			return p
		}
	}
	var eff json.RawMessage
	if len(tc.Input) > 0 {
		eff = tc.Input
	} else if !tc.Pending {
		rawPartial := tc.PartialInput
		if tc.partialBuf != nil {
			rawPartial = tc.partialBuf.String()
		}
		if strings.TrimSpace(rawPartial) != "" && json.Valid([]byte(rawPartial)) {
			eff = json.RawMessage(rawPartial)
		}
	}
	next := ParsedToolArgs{
		Valid: true, Name: tc.Name, Pending: tc.Pending, Done: tc.Done,
		InputPtr: ptr, InputLen: len(tc.Input), PartialLen: partialLen,
		DetailsPtr: detPtr, DetailsLen: len(tc.Details), Effective: eff,
	}
	var effCmd string
	if len(eff) > 0 {
		// 使用精简结构反序列化，encoding/json 自动跳过 25KB+ 的 content/old_string/new_string 避免 AppendUnquote 打爆 GC。
		var light toolCallLightArgs
		if json.Unmarshal(eff, &light) == nil {
			next.Path, next.Command, next.Pattern = light.Path, light.Command, light.Pattern
			next.Description, next.URL, next.Query = light.Description, light.URL, light.Query
			effCmd = light.Command
			if light.Offset != nil {
				next.Offset, next.HasOffset = int(*light.Offset), true
			}
			if light.Limit != nil {
				next.Limit, next.HasLimit = int(*light.Limit), true
			}
		}
	}
	if tc.Name == "write" && tc.Pending && !tc.Done && next.Path == "" {
		if tc.StreamedPath != "" {
			next.Path = tc.StreamedPath
		} else if tc.PartialInput != "" {
			next.Path = kit.ExtractStreamedJSONString(tc.PartialInput, "path")
		}
	}
	canon := canonicalBuiltinToolName(tc.Name)
	next.Category = classifyToolCategory(tc.Name, canon, effCmd)
	if canon == "bash" {
		next.BashSummary = summarizeBashCommand(next.Command)
	}
	if canon == "bash" || canon == "monitor" || canon == "bash_output" {
		populateToolJobMeta(&next, tc.Details, eff)
	}
	*p = next
	return p
}

func canonicalBuiltinToolName(name string) string {
	trimmed := strings.TrimSpace(name)
	if strings.HasPrefix(trimmed, "plume.") {
		if _, local, ok := strings.Cut(trimmed, "/"); ok && local != "" {
			return local
		}
	}
	return trimmed
}

func classifyToolCategory(rawName, canon, cmd string) string {
	switch canon {
	case "read", "ls", "glob", "grep", "recall":
		return "explore"
	case "write", "edit":
		return "files"
	case "bash", "bash_output", "monitor", "bg_delivery":
		if canon == "bash" && agent.IsReadOnlyShellCommand(cmd) {
			return "explore"
		}
		return "terminal"
	case "web_search", "web_fetch":
		return "web"
	case "browser_open", "browser_read", "browser_act", "browser_tabs", "browser_viewport", "browser_screenshot":
		return "browser"
	default:
		if strings.HasPrefix(canon, "mcp__") {
			return "mcp"
		}
		return rawName
	}
}

func summarizeBashCommand(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	if idx := strings.IndexByte(cmd, '\n'); idx >= 0 {
		cmd = cmd[:idx] + " …"
	}
	if r := []rune(cmd); len(r) > 60 {
		cmd = string(r[:60]) + "…"
	}
	return cmd
}

func firstTrimmedString(vals ...any) string {
	for _, v := range vals {
		if s, ok := v.(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func firstLineRunes(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if nl := strings.IndexAny(s, "\r\n"); nl >= 0 {
		s = strings.TrimSpace(s[:nl])
	}
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}

func populateToolJobMeta(dst *ParsedToolArgs, details, input json.RawMessage) {
	var detMeta, inMeta toolCallJobMetaRaw
	// Details/Input 可能含不完整流式片段或非标字段，解析失败时按零值安全降级即可。
	if len(details) > 0 {
		_ = json.Unmarshal(details, &detMeta)
	}
	if len(input) > 0 {
		_ = json.Unmarshal(input, &inMeta)
	}
	dst.JobID = firstTrimmedString(
		detMeta.JobIDSnake, detMeta.JobIDCamel, detMeta.ID,
		inMeta.JobIDSnake, inMeta.JobIDCamel, inMeta.ID,
	)
	dst.BashKill = inMeta.Kill
	switch {
	case strings.TrimSpace(dst.Description) != "":
		dst.JobDesc = strings.TrimSpace(dst.Description)
	case strings.TrimSpace(dst.Command) != "":
		dst.JobDesc = firstLineRunes(dst.Command, 48)
	case strings.TrimSpace(detMeta.Description) != "":
		dst.JobDesc = firstLineRunes(detMeta.Description, 48)
	case strings.TrimSpace(detMeta.Command) != "":
		dst.JobDesc = firstLineRunes(detMeta.Command, 48)
	}
}

func (tc *ToolCallEntry) EffectiveInput() json.RawMessage {
	if tc == nil {
		return nil
	}
	return tc.EnsureParsedArgs().Effective
}
func (tc *ToolCallEntry) Category() string {
	if tc == nil {
		return ""
	}
	return tc.EnsureParsedArgs().Category
}

// ContextUsageInfo 描述当前会话最近一次回复的上下文窗口占比、各项 Token 读数与多色分段明细。
type ContextUsageInfo struct {
	UsedTokens      int
	WindowTotal     int
	Ratio           float64
	Measured        bool
	CompactionCount int
	Input           int
	Output          int
	CacheRead       int
	CacheWrite      int
	Segments        []ContextSegment
	MemoryFiles     []session.MemoryFileToken
}

// DismissApprovalsForSession 同步清除指定会话在待审批/问答/计划请求队列中的全部挂起项并唤醒阻塞通道。
func (a *App) DismissApprovalsForSession(sessionID string) {
	if a == nil || sessionID == "" || len(a.AgentRuntime.Approvals) == 0 {
		return
	}
	kept := a.AgentRuntime.Approvals[:0]
	for _, pa := range a.AgentRuntime.Approvals {
		if pa == nil || pa.Req.SessionID != sessionID {
			kept = append(kept, pa)
			continue
		}
		pa.SettleOnce.Do(func() {
			pa.Answering = true
			if pa.OnDismiss != nil {
				pa.OnDismiss()
			}
			if pa.Elicit != nil {
				pa.Elicit.Cancel()
			}
		})
		if pa.RespCh != nil {
			select {
			case pa.RespCh <- agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceUnavailable}:
			default:
			}
		}
		if pa.HumanRespCh != nil {
			select {
			case pa.HumanRespCh <- workflow.HumanResponse{Declined: true}:
			default:
			}
		}
		a.ClearCollapsedApprovalID(pa.Req.ID)
	}
	before := len(a.AgentRuntime.Approvals)
	a.AgentRuntime.Approvals = kept
	if len(kept) != before {
		a.BumpApprovals()
	}
	a.SyncHumanWaitMetrics(sessionID, time.Now())
}

// TurnRunMetrics 追踪整轮对话的运行行状态（跨多步工具调用保持连续，对齐旧 Plume RunningIndicator）。
// HumanWaitStart/HumanWaitTotal 用于在等待审批、ask_user 提问或计划确认期间暂停秒表，避免把人工等待耗时算入后续命令执行时长。
type TurnRunMetrics struct {
	TurnKey        int
	StartedAt      time.Time
	HumanWaitStart time.Time
	HumanWaitTotal time.Duration
	ProgressStep   int
	ProgressLen    int
	ProgressAt     time.Time
	SeenProgress   bool
	ProseMsgID     int
	ProseLen       int
	ProseAt        time.Time
	RateSamples    []RateSample
	LiveRate       float64
	Arrivals       []anim.TextArrival
	TraceMsgID     int
	TraceChars     int
}

// BeginHumanWait 标记本轮进入等待人工确认/回答状态（幂等，保留首次进入时刻）。
func (m *TurnRunMetrics) BeginHumanWait(now time.Time) {
	if m == nil || now.IsZero() || !m.HumanWaitStart.IsZero() {
		return
	}
	m.HumanWaitStart = now
}

// EndHumanWait 结算本段人工等待耗时并重置静默基准，防止恢复执行首帧误报静默超时。
func (m *TurnRunMetrics) EndHumanWait(now time.Time) {
	if m == nil || m.HumanWaitStart.IsZero() {
		return
	}
	if !now.IsZero() {
		if d := now.Sub(m.HumanWaitStart); d > 0 {
			m.HumanWaitTotal += d
		}
		m.ProgressAt = now
		m.ProseAt = now
	}
	m.HumanWaitStart = time.Time{}
}

// ActiveElapsed 返回扣除全部人工等待时长后的本轮净运行耗时。
func (m *TurnRunMetrics) ActiveElapsed(turnStart, now time.Time) time.Duration {
	if turnStart.IsZero() {
		return 0
	}
	total := now.Sub(turnStart)
	if m != nil {
		total -= m.HumanWaitTotal
		if !m.HumanWaitStart.IsZero() && now.After(m.HumanWaitStart) {
			total -= now.Sub(m.HumanWaitStart)
		}
	}
	return max(total, 0)
}

// activeTurnAnchor 返回当前末尾活跃回合的首条助手消息 ID 与开始时间（与运行行 turnKey 计算保持一致）。
func (v *SessionView) activeTurnAnchor() (int, time.Time) {
	if v == nil || len(v.Messages) == 0 {
		return 0, time.Time{}
	}
	var first *ChatMessage
	for i := len(v.Messages) - 1; i >= 0; i-- {
		m := v.Messages[i]
		if m == nil {
			continue
		}
		if m.Mine {
			break
		}
		first = m
	}
	if first == nil {
		return 0, time.Time{}
	}
	start := first.RunStartedAt
	if start.IsZero() {
		start = first.StartedAt
	}
	return first.Id, start
}

// SyncHumanWaitMetrics 在主线程按会话待审批/提问队列启停秒表人工等待扣除，
// 保证用户切去其他会话或主页期间也能完整扣除等待时长；同时通知派生汇报追踪器响应审批状态变更。
func (a *App) SyncHumanWaitMetrics(sessionID string, now time.Time) {
	if a == nil || sessionID == "" {
		return
	}
	if a.RT != nil && a.RT.Collab != nil {
		if sr := a.RT.Collab.SpawnedReports(); sr != nil {
			sid := sessionID
			// 因为 ApprovalProbe 可能经 CallUI 回到主线程，已绑定 UI 调度器时须切后台执行避免主线程自锁。
			if a.RT.HasDispatch() {
				a.RT.Spawn(func() { sr.OnApprovalChanged(sid) })
			} else {
				sr.OnApprovalChanged(sid)
			}
		}
	}
	if now.IsZero() {
		return
	}
	sv := a.Views[sessionID]
	if sv == nil && a.draft != nil && a.draft.Id == sessionID {
		sv = a.draft
	}
	if sv == nil {
		return
	}
	turnKey, turnStart := sv.activeTurnAnchor()
	if turnKey != 0 && sv.TurnRun.TurnKey != turnKey {
		sv.TurnRun = TurnRunMetrics{TurnKey: turnKey, StartedAt: turnStart}
	}
	if sv.TurnRun.StartedAt.IsZero() && !turnStart.IsZero() {
		sv.TurnRun.StartedAt = turnStart
	}
	// 测试虚拟时钟与真实墙钟偏差超过 12 小时时跳过写回，避免混用时钟污染单测虚拟秒表。
	if !sv.TurnRun.StartedAt.IsZero() {
		delta := now.Sub(sv.TurnRun.StartedAt)
		if delta < -12*time.Hour || delta > 12*time.Hour {
			return
		}
	}
	waiting := false
	for _, pa := range a.AgentRuntime.Approvals {
		if pa != nil && (pa.Req.SessionID == "" || pa.Req.SessionID == sessionID) {
			waiting = true
			break
		}
	}
	if waiting {
		sv.TurnRun.BeginHumanWait(now)
	} else {
		sv.TurnRun.EndHumanWait(now)
	}
}

// ClearCollapsedApprovalID 清除所有主舞台窗格与独立弹出窗中匹配指定请求 ID 的折叠审批标记。
func (a *App) ClearCollapsedApprovalID(id string) {
	if a == nil || id == "" {
		return
	}
	for _, cp := range a.VisiblePanes() {
		if cp != nil && cp.CollapsedApprovalID == id {
			cp.CollapsedApprovalID = ""
		}
	}
	for _, sw := range a.SessionWindows {
		if sw != nil && sw.Pane != nil && sw.Pane.CollapsedApprovalID == id {
			sw.Pane.CollapsedApprovalID = ""
		}
	}
}
