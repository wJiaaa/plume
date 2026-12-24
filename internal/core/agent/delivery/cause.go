// cause.go 追踪每个会话当前活跃轮次的触发来源（TurnCause）与已读跨会话来信集合（TurnSnapshot），
// 按 (sessionID, turnID) 精确绑定起止生命周期，严防非人类轮次提权自动派生。
// 核心入口：CauseTracker（Begin、NoteRead、PromoteHuman、Current、CurrentSnapshot、Finish、Clear、CanAutoSpawn）。
package delivery

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"sync"

	"plume/internal/core/session"
)

// TurnCauseKind 标识触发一次会话推演轮次的根来源类型。
type TurnCauseKind string

const (
	// CauseHuman 表示由人类用户直接发送消息或步间插话触发的轮次，唯一具备自动派生权限。
	CauseHuman TurnCauseKind = "human"
	// CauseLaunch 表示派生顶层会话或子智能体启动时的首轮执行。
	CauseLaunch TurnCauseKind = "launch"
	// CausePeer 表示由同级会话互通来信唤醒的轮次。
	CausePeer TurnCauseKind = "peer"
	// CauseReport 表示由后台子任务或关联会话汇报唤醒的轮次。
	CauseReport TurnCauseKind = "report"
	// CauseRuntime 表示由宿主运行时内部机制触发的轮次（绝不视为 human）。
	CauseRuntime TurnCauseKind = "runtime"
)

// TurnCause 描述单轮执行的触发来源、关联来源会话/插件标识与因果链令牌。
type TurnCause struct {
	By       TurnCauseKind `json:"by"`
	SourceID string        `json:"sourceId,omitempty"`
	PluginID string        `json:"pluginId,omitempty"`
	Chain    string        `json:"chain,omitempty"`
}

// IsZero 报告来源是否尚未赋值。
func (c TurnCause) IsZero() bool {
	return c.By == ""
}

// IsHuman 报告该轮是否由人类用户直接触发。
func (c TurnCause) IsHuman() bool {
	return c.By == CauseHuman
}

// CauseRuntimeTurn 返回默认的运行时触发来源。
func CauseRuntimeTurn() TurnCause {
	return TurnCause{By: CauseRuntime}
}

// NewChainID 签发一个全局唯一的因果链令牌（人类发消息或插话时生成，供跨会话 10 次唤醒配额传播）。
func NewChainID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "ch-" + hex.EncodeToString(b[:])
}

// TurnSnapshot 描述单轮执行期间的不可变因果快照与本轮经 Ack 实际送入上下文的跨会话来信明细。
type TurnSnapshot struct {
	SessionID   string
	TurnID      string
	Cause       TurnCause
	ReadLetters []session.RecordPeerLetter
}

// HasReadFrom 报告本轮是否实际读过来自指定发送方会话的跨会话来信。
func (s TurnSnapshot) HasReadFrom(senderSessionID string) bool {
	want := strings.TrimSpace(senderSessionID)
	if want == "" {
		return false
	}
	for _, l := range s.ReadLetters {
		if strings.TrimSpace(l.FromSessionID) == want {
			return true
		}
	}
	return false
}

// ReadLetterIDsFrom 提取本轮已读来信中由指定发送方发出的信件 ID 列表（去重且保序）。
func (s TurnSnapshot) ReadLetterIDsFrom(senderSessionID string) []string {
	want := strings.TrimSpace(senderSessionID)
	if want == "" || len(s.ReadLetters) == 0 {
		return nil
	}
	var ids []string
	seen := make(map[string]bool, len(s.ReadLetters))
	for _, l := range s.ReadLetters {
		lid := strings.TrimSpace(l.LetterID)
		if lid == "" || strings.TrimSpace(l.FromSessionID) != want || seen[lid] {
			continue
		}
		seen[lid] = true
		ids = append(ids, lid)
	}
	return ids
}

type activeTurnCause struct {
	sessionID   string
	turnID      string
	cause       TurnCause
	readLetters []session.RecordPeerLetter
}

func (e *activeTurnCause) snapshot() TurnSnapshot {
	return TurnSnapshot{
		SessionID:   e.sessionID,
		TurnID:      e.turnID,
		Cause:       e.cause,
		ReadLetters: slices.Clone(e.readLetters),
	}
}

// CauseTracker 线程安全地维护每个会话当前活跃轮次的 (sessionID, turnID) 因果绑定与已读来信集合。
// 缺失记录或 Finish/Clear 之后绝不视为 CauseHuman，杜绝缺省提权自动派生。
type CauseTracker struct {
	mu     sync.RWMutex
	active map[string]*activeTurnCause
}

// NewCauseTracker 创建新的轮次来源追踪器。
func NewCauseTracker() *CauseTracker {
	return &CauseTracker{
		active: map[string]*activeTurnCause{},
	}
}

// Begin 在单轮通过启动守卫后绑定唯一 (sessionID, turnID) 与触发来源；
// 传入零值 By 时强制归一化为 CauseRuntime，绝不默认放行 CauseHuman；
// 当来源为 CauseHuman 且未显式指定 Chain 时，自动签发全新因果链令牌以重置跨会话唤醒配额。
func (t *CauseTracker) Begin(sessionID, turnID string, cause TurnCause) TurnCause {
	if cause.By == "" {
		cause.By = CauseRuntime
	}
	if cause.By == CauseHuman && strings.TrimSpace(cause.Chain) == "" {
		cause.Chain = NewChainID()
	}
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return cause
	}
	t.mu.Lock()
	t.active[sid] = &activeTurnCause{
		sessionID: sid,
		turnID:    strings.TrimSpace(turnID),
		cause:     cause,
	}
	t.mu.Unlock()
	return cause
}

// NoteRead 记录本轮经 sessions.db 落盘并 Ack 确认后实际送入上下文的跨会话来信溯源（按 LetterID 去重）。
func (t *CauseTracker) NoteRead(sessionID string, letters ...session.RecordPeerLetter) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" || len(letters) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	entry := t.active[sid]
	if entry == nil {
		return
	}
	for _, l := range letters {
		lid := strings.TrimSpace(l.LetterID)
		fromID := strings.TrimSpace(l.FromSessionID)
		if lid == "" && fromID == "" {
			continue
		}
		dup := false
		if lid != "" {
			for _, existing := range entry.readLetters {
				if existing.LetterID == lid {
					dup = true
					break
				}
			}
		}
		if dup {
			continue
		}
		entry.readLetters = append(entry.readLetters, session.RecordPeerLetter{
			LetterID:      lid,
			FromSessionID: fromID,
			FromLabel:     strings.TrimSpace(l.FromLabel),
		})
	}
}

// PromoteHuman 在步骤边界收到人类直接插话时，将当前活跃轮次升格为 CauseHuman 并签发全新因果链令牌（保留 turnID 与已读来信集合）。
func (t *CauseTracker) PromoteHuman(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return
	}
	t.mu.Lock()
	if entry := t.active[sid]; entry != nil {
		entry.cause = TurnCause{By: CauseHuman, Chain: NewChainID()}
	}
	t.mu.Unlock()
}

// Current 返回指定会话当前活跃轮次的触发来源。
func (t *CauseTracker) Current(sessionID string) (TurnCause, bool) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return TurnCause{}, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	entry := t.active[sid]
	if entry == nil || entry.cause.IsZero() {
		return TurnCause{}, false
	}
	return entry.cause, true
}

// CurrentSnapshot 返回指定会话当前活跃轮次的不可变因果与已读来信快照。
func (t *CauseTracker) CurrentSnapshot(sessionID string) (TurnSnapshot, bool) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return TurnSnapshot{}, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	entry := t.active[sid]
	if entry == nil || entry.cause.IsZero() {
		return TurnSnapshot{}, false
	}
	return entry.snapshot(), true
}

// Finish 在宿主轮末原子摘除与 (sessionID, turnID) 匹配的活跃轮次并返回不可变快照。
// 当传入非空 turnID 与当前活跃 turnID 不一致时拒绝摘除并返回 false，防止滞后收尾误清后续新轮。
func (t *CauseTracker) Finish(sessionID, turnID string) (TurnSnapshot, bool) {
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(turnID)
	if t == nil || sid == "" {
		return TurnSnapshot{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	entry := t.active[sid]
	if entry == nil {
		return TurnSnapshot{}, false
	}
	if tid != "" && entry.turnID != "" && entry.turnID != tid {
		return TurnSnapshot{}, false
	}
	snap := entry.snapshot()
	delete(t.active, sid)
	return snap, true
}

// Clear 清除指定会话的活跃轮次来源记录（用于会话关闭、删除或模拟重启）；清除后绝不视为 CauseHuman。
func (t *CauseTracker) Clear(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return
	}
	t.mu.Lock()
	delete(t.active, sid)
	t.mu.Unlock()
}

// CanAutoSpawn 报告指定会话当前是否允许触发自动派生；仅当活跃轮次明确为 CauseHuman 时返回 true。
func (t *CauseTracker) CanAutoSpawn(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	entry := t.active[sid]
	return entry != nil && entry.cause.By == CauseHuman
}
