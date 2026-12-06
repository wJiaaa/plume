// chat_tools.go 定义工具调用条目 ToolCallEntry、待审批载荷及流式参数解析方法。
package state

import (
	"encoding/json"
	"github.com/egoist/mygo/ui/editor"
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
	Valid       bool
	Name        string
	Pending     bool
	Done        bool
	InputPtr    *byte
	InputLen    int
	Partial     string
	Effective   json.RawMessage
	Category    string
	Path        string
	Command     string
	Pattern     string
	Description string
	Offset      int
	HasOffset   bool
	Limit       int
	HasLimit    bool
	BashSummary string
}

type ToolCallEntry struct {
	Id             string
	Name           string
	Input          json.RawMessage
	PartialInput   string
	Pending        bool
	Summary        string
	Result         string
	LiveOutput     string
	IsError        bool
	Status         string // "stopped" | "denied" | ""
	Done           bool
	Expanded       bool
	DurationMs     int64
	StartedAt      time.Time
	FinishedAt     time.Time
	DiffPath       string
	DiffOld        string
	DiffNew        string
	DiffAdded      int
	DiffRemoved    int
	DiffTruncated  int
	DiffState      *editor.DiffState
	DiffFits       bool
	Changes        *llm.FileChangeRef
	Details        json.RawMessage
	ReadEdState    *editor.State
	ReadEdFits     bool
	ReadEdParsed   bool
	ReadEdTailNote string
	CopiedUntil    time.Time
	OutCopiedUntil time.Time
	ParsedArgs     ParsedToolArgs
	// AnsweredBy 记录由父会话或守护代理代答时的归属标签（为空时不展示注脚）。
	AnsweredBy string
}

// toolGroupMember 是聚合工具组内的单个成员：一次工具调用或穿插在其中的思考块。
type ToolGroupMember struct {
	Call         *ToolCallEntry
	ThinkingMsg  *ChatMessage
	ThinkingLive bool
}

// RequestKindOffer 转发另开会话询问请求类型常量，供壳层插件免直引 state/workflow。
const RequestKindOffer = statewf.RequestKindOffer

// PendingApproval 描述统一待审批/问答/计划/另开会话请求队列中的单条挂起项。
type PendingApproval struct {
	Kind        statewf.HumanRequestKind
	Req         agent.ApprovalRequest
	RespCh      chan agent.ApprovalDecision
	HumanReq    *workflow.HumanRequest
	HumanRespCh chan workflow.HumanResponse
	AskPayload  *statewf.AskUserPayload
	PlanPayload *statewf.PlanPayload
	WaitingText string
	OnDismiss   func()
	DiffState   *editor.DiffState
	DiffFits    bool
	ExpiresAt   time.Time
	Answering   bool
	SettleOnce  sync.Once
	CopiedUntil time.Time
}

func (tc *ToolCallEntry) IsRealFailure() bool {
	return tc.Done && tc.IsError && tc.Status != "stopped" && tc.Status != "denied" && tc.Status != "unanswered"
}

func (tc *ToolCallEntry) EnsureParsedArgs() *ParsedToolArgs {
	p := &tc.ParsedArgs
	var ptr *byte
	if len(tc.Input) > 0 {
		ptr = &tc.Input[0]
	}
	if p.Valid && p.Name == tc.Name && p.Pending == tc.Pending && p.Done == tc.Done &&
		p.InputPtr == ptr && p.InputLen == len(tc.Input) && p.Partial == tc.PartialInput {
		return p
	}
	var eff json.RawMessage
	if len(tc.Input) > 0 {
		eff = tc.Input
	} else if !tc.Pending && strings.TrimSpace(tc.PartialInput) != "" && json.Valid([]byte(tc.PartialInput)) {
		eff = json.RawMessage(tc.PartialInput)
	}
	next := ParsedToolArgs{
		Valid:     true,
		Name:      tc.Name,
		Pending:   tc.Pending,
		Done:      tc.Done,
		InputPtr:  ptr,
		InputLen:  len(tc.Input),
		Partial:   tc.PartialInput,
		Effective: eff,
	}
	var effCmd string
	if len(eff) > 0 {
		var m map[string]any
		if json.Unmarshal(eff, &m) == nil {
			if s, ok := m["path"].(string); ok {
				next.Path = s
			}
			if s, ok := m["command"].(string); ok {
				effCmd = s
				next.Command = s
			}
			if s, ok := m["pattern"].(string); ok {
				next.Pattern = s
			}
			if s, ok := m["description"].(string); ok {
				next.Description = s
			}
			if f, ok := m["offset"].(float64); ok {
				next.Offset, next.HasOffset = int(f), true
			}
			if f, ok := m["limit"].(float64); ok {
				next.Limit, next.HasLimit = int(f), true
			}
		}
	}
	// 对齐旧 Plume ToolCard.tsx writeDraft + streamed-arguments.ts：
	// 参数流式未收尾时仅 write 提前提取路径（配合行数统计），其余工具等参数落定（tc.input）再解析。
	if tc.Name == "write" && tc.Pending && !tc.Done && tc.PartialInput != "" && next.Path == "" {
		next.Path = ExtractStreamedJSONString(tc.PartialInput, "path")
	}
	switch tc.Name {
	case "read", "ls", "glob", "grep":
		next.Category = "explore"
	case "write", "edit":
		next.Category = "files"
	case "bash":
		if agent.IsReadOnlyShellCommand(effCmd) {
			next.Category = "explore"
		} else {
			next.Category = "terminal"
		}
		if cmd := strings.TrimSpace(next.Command); cmd != "" {
			if idx := strings.IndexByte(cmd, '\n'); idx >= 0 {
				cmd = cmd[:idx] + " …"
			}
			if r := []rune(cmd); len(r) > 60 {
				cmd = string(r[:60]) + "…"
			}
			next.BashSummary = cmd
		}
	default:
		next.Category = tc.Name
	}
	*p = next
	return p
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

// extractStreamedJSONString 在不完整流式 JSON 中轻量提取指定 key 的已闭合字符串值（对齐 streamed-arguments.ts）。
func ExtractStreamedJSONString(partial, key string) string {
	if partial == "" || key == "" {
		return ""
	}
	needle := `"` + key + `"`
	idx := strings.Index(partial, needle)
	if idx < 0 {
		return ""
	}
	rest := partial[idx+len(needle):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return ""
	}
	rest = strings.TrimLeft(rest[colon+1:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	var out strings.Builder
	escaped := false
	for i := 1; i < len(rest); i++ {
		ch := rest[i]
		if escaped {
			switch ch {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			case 'r':
				out.WriteByte('\r')
			case '"', '\\', '/':
				out.WriteByte(ch)
			default:
				out.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			return out.String()
		}
		out.WriteByte(ch)
	}
	return ""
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

// DismissApprovalsForSession 同步清除指定会话在主窗队列中的全部待审批/问答/计划请求并唤醒阻塞通道，
// 防止删除或弃置会话后底栏残留幽灵确认横幅或泄漏后台等待协程。
func (a *App) DismissApprovalsForSession(sessionID string) {
	if a == nil || sessionID == "" || len(a.Overlays.Approvals) == 0 {
		return
	}
	kept := a.Overlays.Approvals[:0]
	for _, pa := range a.Overlays.Approvals {
		if pa != nil && pa.Req.SessionID == sessionID {
			pa.SettleOnce.Do(func() {
				pa.Answering = true
				if pa.OnDismiss != nil {
					pa.OnDismiss()
				}
			})
			if pa.RespCh != nil {
				select {
				case pa.RespCh <- agent.DecisionDeny:
				default:
				}
			}
			if pa.HumanRespCh != nil {
				select {
				case pa.HumanRespCh <- workflow.HumanResponse{Declined: true}:
				default:
				}
			}
			if a.Overlays.CollapsedApprovalID == pa.Req.ID {
				a.Overlays.CollapsedApprovalID = ""
			}
			continue
		}
		kept = append(kept, pa)
	}
	a.Overlays.Approvals = kept
}
