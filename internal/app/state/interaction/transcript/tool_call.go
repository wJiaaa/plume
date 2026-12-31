// tool_call.go 定义工具调用条目 ToolCallEntry、聚合组成员与流式 JSON 参数增量解析缓存。
package transcript

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

// ParsedToolArgs 缓存工具调用解析后的精简入参、分类与任务元信息，避免渲染每帧重复反序列化大载荷。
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

// ToolCallEntry 表示单次工具调用的前端展示状态、流式参数缓冲、实时输出滑动窗口与细粒度修订信号（主线程独占）。
type ToolCallEntry struct {
	Id, Name, Status, Summary, Result, LiveOutput string
	Input                                         json.RawMessage
	PartialInput                                  string
	partialBuf                                    *strings.Builder
	partialRunes                                  int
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

// ToolGroupMember 是聚合工具组内的单个成员：一次工具调用或穿插在其中的思考块。
type ToolGroupMember struct {
	Call         *ToolCallEntry
	ThinkingMsg  *ChatMessage
	ThinkingLive bool
}

// IsRealFailure 报告本次工具调用是否以真实执行错误结束（排除用户停止、拒绝审批或未应答）。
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
	tc.partialBuf = nil
	tc.partialRunes = 0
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
// 保证长命令后期输出仍可见。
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
// 避免每 token 对大参数做 O(N^2) 字符串拼接与全量重扫。返回 pathJustFound 供回调决定是否立即刷新 UI。
func (tc *ToolCallEntry) AppendPartialInput(chunk string) (pathJustFound bool) {
	if tc == nil || chunk == "" {
		return false
	}
	if tc.partialBuf == nil {
		tc.partialBuf = &strings.Builder{}
		tc.partialRunes = 0
		if tc.PartialInput != "" {
			tc.partialBuf.WriteString(tc.PartialInput)
			tc.partialRunes = utf8.RuneCountInString(tc.PartialInput)
		}
	}
	prevLen := tc.partialBuf.Len()
	tc.partialBuf.WriteString(chunk)
	tc.partialRunes += utf8.RuneCountInString(chunk)
	if tc.Name == "write" {
		return tc.observeWriteStreamChunk(prevLen, chunk)
	}
	return false
}

func (tc *ToolCallEntry) observeWriteStreamChunk(prevLen int, chunk string) bool {
	pathJustFound := false
	if tc.StreamedPath == "" && tc.partialBuf.Len() <= 4096 {
		if p := kit.ExtractStreamedJSONString(tc.partialBuf.String(), "path"); p != "" {
			tc.StreamedPath = p
			pathJustFound = true
		}
	}
	if tc.streamedContentOpen {
		tc.countDeltaEscapedNewlines(chunk)
		return pathJustFound
	}
	full := tc.partialBuf.String()
	start := max(0, prevLen-16)
	rel := strings.Index(full[start:], `"content"`)
	if rel < 0 {
		return pathJustFound
	}
	rest := full[start+rel+len(`"content"`):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return pathJustFound
	}
	after := strings.TrimLeft(rest[colon+1:], " \t\r\n")
	if len(after) > 0 && after[0] == '"' {
		tc.streamedContentOpen = true
		tc.StreamedLines = 1
		tc.countDeltaEscapedNewlines(after[1:])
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

// PartialInputText 返回当前流式工具参数的完整文本（优先零拷贝读取 partialBuf，兼容直接写入的 PartialInput）。
func (tc *ToolCallEntry) PartialInputText() string {
	if tc == nil {
		return ""
	}
	if tc.partialBuf != nil {
		return tc.partialBuf.String()
	}
	return tc.PartialInput
}

// PartialInputMetrics 以 O(1) 返回当前流式工具参数的字节数与字符数（同时覆盖 partialBuf 与兼容直接写入的 PartialInput）。
func (tc *ToolCallEntry) PartialInputMetrics() (bytesLen, runesLen int) {
	if tc == nil {
		return 0, 0
	}
	if tc.partialBuf != nil {
		return tc.partialBuf.Len(), tc.partialRunes
	}
	if tc.PartialInput != "" {
		return len(tc.PartialInput), utf8.RuneCountInString(tc.PartialInput)
	}
	return 0, 0
}

// SetFinalInput 在完整工具参数到达时落定 Input，并释放流式拼接缓冲。
func (tc *ToolCallEntry) SetFinalInput(raw json.RawMessage) {
	if tc == nil {
		return
	}
	tc.Input = raw
	tc.partialBuf = nil
	tc.partialRunes = 0
	tc.PartialInput = ""
}

func (tc *ToolCallEntry) parsedArgsCacheFresh(ptr, detPtr *byte, partialLen int) bool {
	p := &tc.ParsedArgs
	if !p.Valid || p.Name != tc.Name || p.Pending != tc.Pending || p.Done != tc.Done {
		return false
	}
	if p.InputPtr != ptr || p.InputLen != len(tc.Input) || p.DetailsPtr != detPtr || p.DetailsLen != len(tc.Details) {
		return false
	}
	if len(tc.Input) > 0 || p.PartialLen == partialLen {
		return true
	}
	// 流式 write 已拿到路径且尚未落定完整 Input 时，无需每多 1 字节就失效重建 ParsedArgs。
	return tc.Pending && !tc.Done && (tc.Name != "write" || p.Path != "" || tc.StreamedPath == p.Path)
}

func (tc *ToolCallEntry) effectiveRawInput() json.RawMessage {
	if len(tc.Input) > 0 {
		return tc.Input
	}
	if tc.Pending {
		return nil
	}
	rawPartial := tc.PartialInputText()
	if strings.TrimSpace(rawPartial) != "" && json.Valid([]byte(rawPartial)) {
		return json.RawMessage(rawPartial)
	}
	return nil
}

func applyLightToolArgs(dst *ParsedToolArgs, eff json.RawMessage) string {
	if len(eff) == 0 {
		return ""
	}
	// 使用精简结构反序列化，encoding/json 自动跳过 25KB+ 的 content/old_string/new_string 避免大对象分配。
	var light toolCallLightArgs
	if json.Unmarshal(eff, &light) != nil {
		return ""
	}
	dst.Path = light.Path
	dst.Command = light.Command
	dst.Pattern = light.Pattern
	dst.Description = light.Description
	dst.URL = light.URL
	dst.Query = light.Query
	if light.Offset != nil {
		dst.Offset = int(*light.Offset)
		dst.HasOffset = true
	}
	if light.Limit != nil {
		dst.Limit = int(*light.Limit)
		dst.HasLimit = true
	}
	return light.Command
}

// EnsureParsedArgs 返回并按需刷新缓存的工具解析参数、语义分类与后台任务摘要。
func (tc *ToolCallEntry) EnsureParsedArgs() *ParsedToolArgs {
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
	if tc.parsedArgsCacheFresh(ptr, detPtr, partialLen) {
		return &tc.ParsedArgs
	}
	eff := tc.effectiveRawInput()
	next := ParsedToolArgs{
		Valid:      true,
		Name:       tc.Name,
		Pending:    tc.Pending,
		Done:       tc.Done,
		InputPtr:   ptr,
		InputLen:   len(tc.Input),
		PartialLen: partialLen,
		DetailsPtr: detPtr,
		DetailsLen: len(tc.Details),
		Effective:  eff,
	}
	effCmd := applyLightToolArgs(&next, eff)
	if tc.Name == "write" && tc.Pending && !tc.Done && next.Path == "" {
		if tc.StreamedPath != "" {
			next.Path = tc.StreamedPath
		} else if rawPartial := tc.PartialInputText(); rawPartial != "" {
			next.Path = kit.ExtractStreamedJSONString(rawPartial, "path")
		}
	}
	canon := statewf.NormalizePlumeToolName(tc.Name)
	next.Category = classifyToolCategory(tc.Name, canon, effCmd)
	if canon == "bash" {
		next.BashSummary = summarizeBashCommand(next.Command)
	}
	if canon == "bash" || canon == "monitor" || canon == "bash_output" {
		populateToolJobMeta(&next, tc.Details, eff)
	}
	tc.ParsedArgs = next
	return &tc.ParsedArgs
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

// EffectiveInput 返回本工具调用当前生效的 JSON 原始入参（已落定 Input 或完整合法的流式片段）。
func (tc *ToolCallEntry) EffectiveInput() json.RawMessage {
	if tc == nil {
		return nil
	}
	return tc.EnsureParsedArgs().Effective
}

// Category 返回本工具调用归类后的语义类别（explore/files/terminal/web/browser/mcp 或原工具名）。
func (tc *ToolCallEntry) Category() string {
	if tc == nil {
		return ""
	}
	return tc.EnsureParsedArgs().Category
}

// EnsureDeltaRev 惰性初始化并返回单条工具调用的参数流/实时输出增量修订号信号。
func (tc *ToolCallEntry) EnsureDeltaRev() *ui.Signal[uint64] {
	if tc == nil {
		return nil
	}
	if tc.deltaRev == nil {
		tc.deltaRev = ui.NewSignal(uint64(0))
	}
	return tc.deltaRev
}

// WatchDeltaRev 响应式订阅单条工具调用的参数流与实时输出增量修订号。
func (tc *ToolCallEntry) WatchDeltaRev() uint64 {
	if tc == nil {
		return 0
	}
	return tc.EnsureDeltaRev().Get()
}

// BumpDelta 递增单条工具调用的参数流/实时输出增量修订号（仅唤醒挂载了该工具行的细粒度消费者）。
func (tc *ToolCallEntry) BumpDelta() {
	if tc != nil && tc.deltaRev != nil {
		tc.deltaRev.Set(tc.deltaRev.Peek() + 1)
	}
}
