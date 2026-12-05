// Package sessions 实现 plume.sessions 会话互通内置插件的 L1 纯领域逻辑（可见性隔离、无打扰分页只读、三工具执行与缓存安全提示词钩子）。
// 本包严禁依赖任何 GUI/动效库或 internal/app/*，属于 DOMAIN_OR_BASE 纯 Go 领域包。
// service.go 定义插件常量、运行态查询契约、依赖装配服务及汇报防双份/已回复结清辅助。
package sessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
)

const (
	// PluginID 是会话互通内置插件的保留插件标识。
	PluginID = "plume.sessions"

	// ToolListSessions 列出当前会话可见的同级顶层会话。
	ToolListSessions = "list_sessions"
	// ToolReadSession 无打扰分页只读目标可见会话的消息历史。
	ToolReadSession = "read_session"
	// ToolSendMessage 向目标可见会话投递单向互通来信。
	ToolSendMessage = "send_message"
)

// SessionStatus 标识目标会话对外呈现的精简运行状态（干活 / 等人 / 闲着）。
type SessionStatus string

const (
	// StatusWorking 表示目标会话正在执行模型轮次或后台推进。
	StatusWorking SessionStatus = "working"
	// StatusWaiting 表示目标会话正在等待人工审批或问答确认。
	StatusWaiting SessionStatus = "waiting"
	// StatusIdle 表示目标会话当前空闲。
	StatusIdle SessionStatus = "idle"
)

// LabelCN 返回会话状态的中文语义词（干活 / 等人 / 闲着）。
func (s SessionStatus) LabelCN() string {
	switch s {
	case StatusWorking:
		return "干活"
	case StatusWaiting:
		return "等人"
	default:
		return "闲着"
	}
}

// CommonDirFunc 解析指定工作目录所属 Git 仓库的共享 .git 目录（经 realpath 归一化）；非仓库目录返回 ("", nil)。
type CommonDirFunc func(ctx context.Context, cwd string) (string, error)

// SessionLiveInfo 描述宿主为单个会话提供的实时运行与待审批摘要。
type SessionLiveInfo struct {
	Running         bool
	WaitingApproval bool
	WaitingReason   string
	CurrentTodo     string
}

// Status 返回归一化后的会话三态（等人优先于干活，其余为闲着）。
func (info SessionLiveInfo) Status() SessionStatus {
	if info.WaitingApproval {
		return StatusWaiting
	}
	if info.Running {
		return StatusWorking
	}
	return StatusIdle
}

// HostDeps 汇聚 L1 会话互通服务所需的纯领域依赖与宿主桥接回调，零 GUI 耦合。
type HostDeps struct {
	Store         *session.Store
	ListSessions  func(ctx context.Context) ([]session.Summary, error)
	GetRecords    func(ctx context.Context, sessionID string) ([]session.Record, error)
	CommonDir     CommonDirFunc
	Hub           *delivery.CollabHub
	Ledger        *delivery.LetterLedger
	Causes        *delivery.CauseTracker
	Pacer         *guard.PeerPacer
	LiveStatus    func(sessionID string) SessionLiveInfo
	DeliverLetter func(ctx context.Context, letter delivery.PeerLetter) error
	OnLetterSent  func(letter delivery.PeerLetter, receipt delivery.LetterReceipt)
	Clock         func() time.Time
}

// Service 聚合会话互通的可见性解析、分页只读、发信限流投递与提示词段生成能力。
type Service struct {
	deps HostDeps
}

// NewService 使用指定纯领域依赖构造会话互通服务。
func NewService(deps HostDeps) *Service {
	return &Service{deps: deps}
}

// Tools 返回仅顶层会话可用的三个原生 Agent 工具：list_sessions、read_session、send_message。
func (s *Service) Tools() []agent.Tool {
	return []agent.Tool{
		&listSessionsTool{svc: s},
		&readSessionTool{svc: s},
		&sendMessageTool{svc: s},
	}
}

// PromptHook 返回用于注入静态 ORIGIN_SECTION 与缓存安全 ROSTER_SECTION 的会话级系统提示词钩子。
func (s *Service) PromptHook() agent.SessionPromptHook {
	return &promptHook{svc: s}
}

// IsSessionTool 报告 toolName 是否属于 plume.sessions 注册的三个工具之一。
func IsSessionTool(toolName string) bool {
	switch toolName {
	case ToolListSessions, ToolReadSession, ToolSendMessage:
		return true
	default:
		return false
	}
}

func (s *Service) now() time.Time {
	if s != nil && s.deps.Clock != nil {
		return s.deps.Clock()
	}
	return time.Now()
}

func (s *Service) commonDirFn() CommonDirFunc {
	if s != nil && s.deps.CommonDir != nil {
		return s.deps.CommonDir
	}
	return gitutil.CommonDir
}

func (s *Service) listAllSessions(ctx context.Context, tc *agent.ToolContext) ([]session.Summary, error) {
	if s != nil && s.deps.ListSessions != nil {
		return s.deps.ListSessions(ctx)
	}
	store := s.storeFor(tc)
	if store == nil {
		return nil, fmt.Errorf("session store unavailable")
	}
	return store.List(ctx)
}

func (s *Service) loadRecords(ctx context.Context, tc *agent.ToolContext, sessionID string) ([]session.Record, error) {
	if s != nil && s.deps.GetRecords != nil {
		return s.deps.GetRecords(ctx, sessionID)
	}
	store := s.storeFor(tc)
	if store == nil {
		return nil, fmt.Errorf("session store unavailable")
	}
	return store.Records(ctx, sessionID)
}

func (s *Service) storeFor(tc *agent.ToolContext) *session.Store {
	if s != nil && s.deps.Store != nil {
		return s.deps.Store
	}
	if tc != nil && tc.Store != nil {
		return tc.Store
	}
	return nil
}

func (s *Service) liveInfo(ctx context.Context, tc *agent.ToolContext, sessionID string) SessionLiveInfo {
	var info SessionLiveInfo
	if s != nil && s.deps.LiveStatus != nil {
		info = s.deps.LiveStatus(sessionID)
	}
	if strings.TrimSpace(info.CurrentTodo) == "" {
		if recs, err := s.loadRecords(ctx, tc, sessionID); err == nil && len(recs) > 0 {
			info.CurrentTodo = currentTodoFromRecords(recs)
		}
	}
	return info
}

// ReportsTo 返回当前会话的自动汇报目标来源会话 ID；
// 仅当 SpawnedFromMeta.ReportBack 为真且 CallIn 为空时生效（绑定子会话 callIn 时汇报回子会话而非顶层来源）。
func ReportsTo(self session.Summary) string {
	if self.SpawnedFromMeta == nil || !self.SpawnedFromMeta.ReportBack {
		return ""
	}
	if strings.TrimSpace(self.SpawnedFromMeta.CallIn) != "" {
		return ""
	}
	return self.SpawnOriginID()
}

// ShouldBlockReportBackReply 判断是否触发汇报防双份守卫：
// 当前会话带 ReportBack && CallIn == ""，目标为来源会话，且本轮起因是来处信 CausePeer 时禁止重复回寄。
func ShouldBlockReportBackReply(self session.Summary, targetID string, cause delivery.TurnCause) bool {
	origin := ReportsTo(self)
	if origin == "" || origin != strings.TrimSpace(targetID) {
		return false
	}
	if cause.By != delivery.CausePeer {
		return false
	}
	src := strings.TrimSpace(cause.SourceID)
	return src == "" || src == origin
}

// MarkLettersReplied 在 replierID 向 targetID 回信或交回汇报时，将 targetID 此前寄往 replierID 的未终结来信标记为已回复。
func MarkLettersReplied(ledger *delivery.LetterLedger, replierID, targetID, replyRef string) int {
	replierID = strings.TrimSpace(replierID)
	targetID = strings.TrimSpace(targetID)
	if ledger == nil || replierID == "" || targetID == "" || replierID == targetID {
		return 0
	}
	count := 0
	for _, rec := range ledger.ListForSession(replierID) {
		if rec.Letter.FromSessionID != targetID || rec.Letter.ToSessionID != replierID {
			continue
		}
		if rec.Fate.IsTerminal() {
			continue
		}
		if _, ok := ledger.MarkReplied(rec.Letter.ID, replyRef); ok {
			count++
		}
	}
	return count
}

func currentTodoFromRecords(records []session.Record) string {
	msgs := make([]llm.Message, 0, len(records))
	for _, r := range records {
		msgs = append(msgs, r.Message)
	}
	items := workflow.LatestTodoList(msgs)
	if len(items) == 0 {
		return ""
	}
	done := 0
	var active string
	for _, it := range items {
		if it.Status == workflow.TodoCompleted {
			done++
		}
		if active == "" && it.Status == workflow.TodoInProgress {
			active = strings.TrimSpace(it.Content)
		}
	}
	if active != "" {
		return fmt.Sprintf("%s (%d/%d)", active, done, len(items))
	}
	if done == len(items) {
		return fmt.Sprintf("all done (%d/%d)", done, len(items))
	}
	for _, it := range items {
		if it.Status == workflow.TodoPending {
			return fmt.Sprintf("%s (%d/%d)", strings.TrimSpace(it.Content), done, len(items))
		}
	}
	return ""
}

func newLetterID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("let-%d", time.Now().UnixNano())
	}
	return "let-" + hex.EncodeToString(b[:])
}

func (s *Service) resolveCaller(ctx context.Context, tc *agent.ToolContext) (session.Summary, []session.Summary, error) {
	if s == nil {
		return session.Summary{}, nil, errors.New("sessions service unavailable")
	}
	if tc == nil || strings.TrimSpace(tc.SessionID) == "" {
		return session.Summary{}, nil, errors.New("caller session id is required")
	}
	all, err := s.listAllSessions(ctx, tc)
	if err != nil {
		return session.Summary{}, nil, err
	}
	sid := strings.TrimSpace(tc.SessionID)
	for _, item := range all {
		if item.ID == sid {
			if item.Archived {
				return session.Summary{}, nil, fmt.Errorf("%w: %s", session.ErrArchivedSender, sid)
			}
			if !IsTopLevelVisible(item) {
				return session.Summary{}, nil, fmt.Errorf("sessions tools are restricted to top-level sessions: %s", sid)
			}
			return item, all, nil
		}
	}
	return session.Summary{}, nil, fmt.Errorf("caller session %s not found", sid)
}

func (s *Service) deliverPeerLetter(ctx context.Context, letter delivery.PeerLetter) (delivery.LetterReceipt, error) {
	if s.deps.DeliverLetter != nil {
		if err := s.deps.DeliverLetter(ctx, letter); err != nil {
			return delivery.LetterReceipt{}, err
		}
		if s.deps.Ledger != nil {
			if existing, ok := s.deps.Ledger.Get(letter.ID); ok {
				return existing, nil
			}
			return s.deps.Ledger.Record(letter, delivery.LetterQueued), nil
		}
		return delivery.LetterReceipt{Letter: letter, Fate: delivery.LetterQueued, UpdatedAt: s.now()}, nil
	}

	if s.deps.Hub == nil {
		return delivery.LetterReceipt{}, errors.New("sessions: collaboration delivery hub unavailable")
	}
	var receipt delivery.LetterReceipt
	if s.deps.Ledger != nil {
		receipt = s.deps.Ledger.Record(letter, delivery.LetterQueued)
	} else {
		receipt = delivery.LetterReceipt{Letter: letter, Fate: delivery.LetterQueued, UpdatedAt: s.now()}
	}
	s.deps.Hub.EnqueueLetter(letter)
	if s.deps.Ledger != nil {
		if latest, ok := s.deps.Ledger.Get(letter.ID); ok {
			receipt = latest
		}
	}
	return receipt, nil
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}
