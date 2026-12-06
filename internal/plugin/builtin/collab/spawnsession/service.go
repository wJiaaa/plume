// service.go 定义 plume.spawn-session 的宿主契约、核心 Service 结构、轮次生命周期（400 字自动汇报与延迟归档）与清理入口。
package spawnsession

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
)

// 领域哨兵错误。
var (
	ErrHostUnavailable      = errors.New("spawnsession: host unavailable")
	ErrTopLevelOnly         = errors.New("spawnsession: tool only available in top-level sessions")
	ErrAutoSpawnForbidden   = errors.New("spawnsession: automatic spawn requires human-initiated turn")
	ErrProposalLimitReached = errors.New("spawnsession: maximum own_initiative proposals per turn reached")
	ErrProposalNotStartable = errors.New("spawnsession: proposal cannot be started")
	ErrProposalStarted      = errors.New("spawnsession: proposal has already started")
	ErrOfferExpired         = errors.New("spawnsession: offer expired")
	ErrOfferDismissed       = errors.New("spawnsession: offer dismissed")
)

// Host 定义 L1 领域服务向 L3 宿主（或单测假宿主）请求的最小无 GUI 依赖能力集合。
type Host interface {
	Store() *session.Store
	TurnCauses() *delivery.CauseTracker
	SpawnedReports() *delivery.SpawnedReportTracker
	CollabHub() *delivery.CollabHub
	StartSessionTurn(ctx context.Context, sum session.Summary, prompt, model, effort string) error
	RunWorktreeInit(ctx context.Context, sessionID, projectID, projectRoot, worktreePath string) error
	WorktreeRootDir(origin session.Summary) string
	ArchiveSession(ctx context.Context, sessionID string) error
	OffersEnabled() bool
	SetOffersEnabled(enabled bool)
	OnStateChanged()
	Now() time.Time
}

// WorktreeLifecycleHost 为可选宿主扩展，使派生会话直接复用统一 Worktree 领域引擎（含 sessions.json 登记与子目录映射）。
type WorktreeLifecycleHost interface {
	CreateSessionWorktree(ctx context.Context, sessionID, projectID, sourceCWD string) (cwd, root, branch string, err error)
	RemoveSessionWorktree(ctx context.Context, sessionID string) error
}

// OfferApprovalHost 为可选宿主扩展，使 initiation="offer" 接入宿主统一审批队列（侧栏黄点、运行行等待文案、桌面通知与 +N 排队）。
type OfferApprovalHost interface {
	OnOfferPending(offer PendingOffer)
	OnOfferSettled(offerID string)
}

type offerWaiter struct {
	offer       PendingOffer
	respCh      chan OfferDecision
	done        bool
	settledHost bool
}

type acceptedOffer struct {
	SessionID      string
	Title          string
	Model          string
	ThinkingEffort string
	UseWorktree    bool
	HasWorktreeSet bool
	AcceptedAt     time.Time
}

// Service 是线程安全的 plume.spawn-session L1 核心状态机与动作编排器。
type Service struct {
	host      Host
	dismissed *DismissedStore

	mu                sync.Mutex
	offerTimeout      time.Duration
	pendingArchive    map[string]bool
	pendingOffers     map[string]*offerWaiter
	sessionOfferID    map[string]string
	acceptedOffers    map[string]acceptedOffer
	turnProposals     map[string]map[string]int
	turnCauseSnap     map[string]delivery.TurnCause
	peerReadOrigin    map[string]bool
	startedByProposal map[string]string
	withdrawnIDs      map[string]bool
}

// NewService 构造 plume.spawn-session L1 服务实例。
func NewService(host Host, initialDismissed []string, onDismissedChange func([]string)) *Service {
	return &Service{
		host:              host,
		dismissed:         NewDismissedStore(initialDismissed, onDismissedChange),
		offerTimeout:      DefaultOfferTimeout,
		pendingArchive:    map[string]bool{},
		pendingOffers:     map[string]*offerWaiter{},
		sessionOfferID:    map[string]string{},
		acceptedOffers:    map[string]acceptedOffer{},
		turnProposals:     map[string]map[string]int{},
		turnCauseSnap:     map[string]delivery.TurnCause{},
		peerReadOrigin:    map[string]bool{},
		startedByProposal: map[string]string{},
		withdrawnIDs:      map[string]bool{},
	}
}

// SetOfferTimeout 覆盖 initiation="offer" 的等待超时（测试可用；<=0 表示不自动超时）。
func (s *Service) SetOfferTimeout(d time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.offerTimeout = d
	s.mu.Unlock()
}

// Dismissed 返回上限 200 条的持久化已忽略建议卡存储。
func (s *Service) Dismissed() *DismissedStore {
	if s == nil {
		return nil
	}
	return s.dismissed
}

// MarkWithdrawn 记录被模型调用 dismiss_task 撤回的建议卡 ID，用于 UI 区分「已撤回」与用户手动「已收起」。
func (s *Service) MarkWithdrawn(id string) {
	if s == nil {
		return
	}
	pid := strings.TrimSpace(id)
	if pid == "" {
		return
	}
	s.mu.Lock()
	s.withdrawnIDs[pid] = true
	s.mu.Unlock()
}

// IsWithdrawn 查询指定建议卡 ID 是否已被模型通过 dismiss_task 撤回。
func (s *Service) IsWithdrawn(id string) bool {
	if s == nil {
		return false
	}
	pid := strings.TrimSpace(id)
	if pid == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.withdrawnIDs[pid]
}

// Now 返回宿主注入时钟或当前系统时间。
func (s *Service) Now() time.Time {
	if s != nil && s.host != nil {
		if t := s.host.Now(); !t.IsZero() {
			return t
		}
	}
	return time.Now()
}

// CanAutoSpawn 检查指定会话当前轮次是否由人类直接触发（唯一允许 offer/user_asked/hand_off）。
func (s *Service) CanAutoSpawn(sessionID string) bool {
	if s == nil || s.host == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	tc := s.host.TurnCauses()
	return tc != nil && tc.CanAutoSpawn(strings.TrimSpace(sessionID))
}

// MarkPendingArchive 登记指定会话在本轮正常收尾（done/completed）后自动归档。
func (s *Service) MarkPendingArchive(sessionID string) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	s.mu.Lock()
	s.pendingArchive[strings.TrimSpace(sessionID)] = true
	s.mu.Unlock()
}

// IsPendingArchive 查询指定会话当前是否登记了本轮结束后自动归档。
func (s *Service) IsPendingArchive(sessionID string) bool {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingArchive[strings.TrimSpace(sessionID)]
}

// CancelPendingArchive 撤销指定会话的延迟归档登记。
func (s *Service) CancelPendingArchive(sessionID string) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	s.mu.Lock()
	delete(s.pendingArchive, strings.TrimSpace(sessionID))
	s.mu.Unlock()
}

// OnTurnStarted 在会话开始新一轮时快照当前轮次 TurnCause（宿主会在发布 EventTurnFinished 前清空 TurnCauses）。
func (s *Service) OnTurnStarted(sessionID string) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	sid := strings.TrimSpace(sessionID)
	var cause delivery.TurnCause
	if s.host != nil && s.host.TurnCauses() != nil {
		if cur, ok := s.host.TurnCauses().Current(sid); ok {
			cause = cur
		}
	}
	s.mu.Lock()
	if !cause.IsZero() {
		s.turnCauseSnap[sid] = cause
	}
	delete(s.peerReadOrigin, sid)
	s.mu.Unlock()
}

// MarkPeerReadOrigin 标记派生会话本轮读过来源会话来信，用于 ShouldWakeOrigin 判定。
func (s *Service) MarkPeerReadOrigin(sessionID string) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	s.mu.Lock()
	s.peerReadOrigin[strings.TrimSpace(sessionID)] = true
	s.mu.Unlock()
}

// OnTurnFinished 在单轮结束时触发 400 字自动汇报回交来源会话/侧边聊天，以及 archive_session 延迟归档。
func (s *Service) OnTurnFinished(ctx context.Context, sessionID, outcome string) (reported bool, archived bool, err error) {
	if s == nil || s.host == nil || strings.TrimSpace(sessionID) == "" {
		return false, false, nil
	}
	sid := strings.TrimSpace(sessionID)
	stopReason := normalizeStopReason(outcome)

	s.mu.Lock()
	wantArchive := s.pendingArchive[sid]
	delete(s.pendingArchive, sid)
	cause := s.turnCauseSnap[sid]
	delete(s.turnCauseSnap, sid)
	readOrigin := s.peerReadOrigin[sid]
	delete(s.peerReadOrigin, sid)
	delete(s.turnProposals, sid)
	s.mu.Unlock()

	if cause.IsZero() && s.host.TurnCauses() != nil {
		if cur, ok := s.host.TurnCauses().Current(sid); ok {
			cause = cur
		}
	}
	reported = s.dispatchSpawnedReport(ctx, sid, stopReason, cause, readOrigin)
	if wantArchive && stopReason == "done" {
		if aErr := s.host.ArchiveSession(ctx, sid); aErr != nil {
			return reported, false, aErr
		}
		archived = true
	}
	return reported, archived, nil
}

func (s *Service) dispatchSpawnedReport(ctx context.Context, sid, stopReason string, cause delivery.TurnCause, readOrigin bool) bool {
	store := s.host.Store()
	if store == nil {
		return false
	}
	sum, err := store.Get(ctx, sid)
	if err != nil || sum.IsChild() || sum.SpawnedFromMeta == nil || !sum.SpawnedFromMeta.ReportBack {
		return false
	}
	originID := strings.TrimSpace(sum.SpawnedFromMeta.SessionID)
	if originID == "" {
		return false
	}
	destID := originID
	if callIn := strings.TrimSpace(sum.SpawnedFromMeta.CallIn); callIn != "" {
		destID = callIn
	}
	var sibStatus delivery.SiblingWaitStatus
	if tracker := s.host.SpawnedReports(); tracker != nil {
		sibStatus = tracker.MarkSiblingFinished(sid)
	}
	if stopReason == "cancelled" || stopReason == "aborted" || stopReason == "interrupted" {
		return false
	}
	destSum, dErr := store.Get(ctx, destID)
	if dErr != nil || destSum.Archived {
		return false
	}
	if cid := strings.TrimSpace(sum.SpawnedFromMeta.ToolCallID); cid != "" {
		if !sessionHasToolCall(ctx, store, destID, cid) {
			return false
		}
	}
	recs, rErr := store.Records(ctx, sid)
	if rErr != nil {
		return false
	}
	body := extractLastAssistantReply(recs)
	status := "done"
	incomplete := false
	if stopReason != "done" {
		status = "failed"
		incomplete = true
	}
	if cause.IsZero() && countAssistantMessages(recs) <= 1 {
		cause = delivery.TurnCause{By: delivery.CauseLaunch, SourceID: originID, PluginID: PluginID}
	}
	hub := s.host.CollabHub()
	if hub == nil {
		return false
	}
	waitingLabels := make([]string, 0, len(sibStatus.WaitingApproval))
	for _, sib := range sibStatus.WaitingApproval {
		lbl := strings.TrimSpace(sib.Label)
		if lbl == "" {
			lbl = sib.SessionID
		}
		if sib.SessionID != "" && !strings.Contains(lbl, sib.SessionID) {
			lbl = fmt.Sprintf("%s（%s）", lbl, sib.SessionID)
		}
		waitingLabels = append(waitingLabels, lbl)
	}
	title := firstNonEmpty(strings.TrimSpace(sum.Title), spawnedSessionLabel(sum))
	name := ""
	if sum.SpawnedFromMeta != nil {
		name = strings.TrimSpace(sum.SpawnedFromMeta.Name)
	}
	hub.EnqueueSpawnedReport(delivery.SpawnedReportItem{
		ID:            fmt.Sprintf("rep-%s-%d", sid, s.Now().UnixNano()),
		OriginID:      destID,
		SpawnedID:     sid,
		Name:          name,
		Title:         title,
		Status:        status,
		Incomplete:    incomplete,
		Body:          delivery.ExcerptRunes(body, delivery.ReportMaxChars),
		Wake:          delivery.ShouldWakeOrigin(cause, readOrigin, stopReason),
		ApprovalTail:  sibStatus.ApprovalTail,
		WaitingLabels: waitingLabels,
		QueuedAt:      s.Now(),
	})
	return true
}

// ForgetSession 在会话删除或归档时清理全部关联的内存挂起状态与未响应 Offer。
func (s *Service) ForgetSession(sessionID string) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	sid := strings.TrimSpace(sessionID)
	s.CancelOffersForSession(sid)
	s.mu.Lock()
	delete(s.pendingArchive, sid)
	delete(s.turnProposals, sid)
	delete(s.turnCauseSnap, sid)
	delete(s.peerReadOrigin, sid)
	for pid, acc := range s.acceptedOffers {
		if acc.SessionID == sid {
			delete(s.acceptedOffers, pid)
		}
	}
	s.mu.Unlock()
}
