// context.go 管理 sessions.context 列的持久化读写（Prompt 冻结快照、上下文压缩记录与估算分段）及撤回/分叉裁剪。
package session

import (
	"context"
	"encoding/json"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

// TurnStopReason 标识一轮对话结束的精确原因，供停机恢复条（ResumeRow）与诊断使用。
type TurnStopReason string

// 单轮对话停机原因常量。
const (
	StopReasonDone        TurnStopReason = "done"        // 正常完成
	StopReasonAborted     TurnStopReason = "aborted"     // 用户手动停止
	StopReasonError       TurnStopReason = "error"       // 上游或执行出错
	StopReasonMaxTurns    TurnStopReason = "max_turns"   // 达到单轮最大步数上限
	StopReasonStalled     TurnStopReason = "stalled"     // 重复操作或空回复停滞
	StopReasonInterrupted TurnStopReason = "interrupted" // 进程意外中断后恢复
)

// TurnStop 持久化最近一轮对话的停下原因与可选错误说明；PreStart 标记错误发生在引擎尚未受理产出之前。
type TurnStop struct {
	Reason   TurnStopReason `json:"reason"`
	Error    string         `json:"error,omitempty"`
	PreStart bool           `json:"preStart,omitempty"`
}

// RecoveredStopFailure 保存进程重启后需要派发一次的中断回合元数据。
type RecoveredStopFailure struct {
	SessionID  string `json:"sessionId"`
	TurnID     string `json:"turnId"`
	CWD        string `json:"cwd,omitempty"`
	Permission string `json:"permission,omitempty"`
}

// MemoryFileToken 记录单份项目指令或记忆文件在上下文中的字符与 token 估算。
type MemoryFileToken struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"` // "conventions" | "memory"
	Chars  int    `json:"chars"`
	Tokens int    `json:"tokens"`
}

// ContextEstimate 持久化最近一次主请求各组成段落的 token 估算，供重开应用后立即展示多色用量条。
type ContextEstimate struct {
	SystemPrompt int               `json:"systemPrompt,omitempty"`
	Conventions  int               `json:"conventions,omitempty"`
	Memory       int               `json:"memory,omitempty"`
	Tools        int               `json:"tools,omitempty"`
	MCPTools     int               `json:"mcpTools,omitempty"`
	Subagents    int               `json:"subagents,omitempty"`
	Plugins      int               `json:"plugins,omitempty"`
	Skills       int               `json:"skills,omitempty"`
	Messages     int               `json:"messages,omitempty"`
	Overhead     int               `json:"overhead,omitempty"`
	WindowTokens int               `json:"windowTokens,omitempty"`
	MemoryFiles  []MemoryFileToken `json:"memoryFiles,omitempty"`
	At           int64             `json:"at,omitempty"`
	Compacted    bool              `json:"compacted,omitempty"`
}

// CompactionEntry 记录一次已生效的上下文压缩边界与替换头部消息。
type CompactionEntry struct {
	At              int64           `json:"at"`
	KeptFrom        int             `json:"keptFrom"`
	KeptStamp       int64           `json:"keptStamp"`
	RetiredCount    int             `json:"retiredCount"`
	Head            []llm.Message   `json:"head"`
	Via             string          `json:"via,omitempty"` // "fork" | "independent" | "fallback" | "dropped"
	Summary         string          `json:"summary,omitempty"`
	ReadFiles       []string        `json:"readFiles,omitempty"`
	WrittenFiles    []string        `json:"writtenFiles,omitempty"`
	PreviousHeadLen int             `json:"previousHeadLen,omitempty"`
	ApprovedPlan    json.RawMessage `json:"approvedPlan,omitempty"`
}

// CompactionRun 记录展示在转录流中的压缩执行状态行。
type CompactionRun struct {
	ID         string `json:"id"`
	At         int64  `json:"at"`
	AfterSeq   int    `json:"afterSeq"`
	AfterStamp int64  `json:"afterStamp,omitempty"`
	Manual     bool   `json:"manual,omitempty"`
	Note       string `json:"note,omitempty"`
	Status     string `json:"status"` // "running" | "done" | "failed" | "cancelled"
	Via        string `json:"via,omitempty"`
	Code       string `json:"code,omitempty"`
	Error      string `json:"error,omitempty"`
	BeforeMsgs int    `json:"beforeMsgs,omitempty"`
	AfterMsgs  int    `json:"afterMsgs,omitempty"`
	Retries    int    `json:"retries,omitempty"`
}

// ContextState 持久化会话上下文的四维世代版本与人格/角色绑定标识，供编译重建与发包防竞态核验。
type ContextState struct {
	Epoch           uint64 `json:"epoch,omitempty"`
	HistoryRevision uint64 `json:"historyRevision,omitempty"`
	PolicyRevision  uint64 `json:"policyRevision,omitempty"`
	RevocationGen   uint64 `json:"revocationGen,omitempty"`
	PersonaPresetID string `json:"personaPresetId,omitempty"`
	RoleID          string `json:"roleId,omitempty"`
}

// IsZero 报告上下文状态是否不含任何世代版本或绑定信息。
func (s ContextState) IsZero() bool {
	return s.Epoch == 0 && s.HistoryRevision == 0 && s.PolicyRevision == 0 &&
		s.RevocationGen == 0 && s.PersonaPresetID == "" && s.RoleID == ""
}

// EngineBinding 持久化外部执行引擎与会话的连续性绑定及待重置标记（PendingReset 仅在远端受理干净会话后清除）。
type EngineBinding struct {
	EngineID           string `json:"engineId,omitempty"`
	InstanceGeneration string `json:"instanceGeneration,omitempty"`
	ContextEpoch       uint64 `json:"contextEpoch,omitempty"`
	PendingReset       bool   `json:"pendingReset,omitempty"`
}

// IsZero 报告外部引擎绑定是否为空。
func (b *EngineBinding) IsZero() bool {
	return b == nil || (b.EngineID == "" && b.InstanceGeneration == "" && b.ContextEpoch == 0 && !b.PendingReset)
}

// ContextRecord 对应 sessions.context 列内的统一 JSON 结构，承载版本化上下文状态、引擎绑定、停机原因与上下文压缩状态。
type ContextRecord struct {
	State               ContextState          `json:"state,omitempty"`
	EngineBinding       *EngineBinding        `json:"engineBinding,omitempty"`
	PendingStopFailure  *RecoveredStopFailure `json:"pendingStopFailure,omitempty"`
	Stop                *TurnStop             `json:"stop,omitempty"`
	Compactions         []CompactionEntry     `json:"compactions,omitempty"`
	Withheld            []string              `json:"withheld,omitempty"`
	Views               map[string][]string   `json:"views,omitempty"`
	ViewsAt             int64                 `json:"viewsAt,omitempty"`
	Runs                []CompactionRun       `json:"runs,omitempty"`
	Estimate            *ContextEstimate      `json:"estimate,omitempty"`
	PlanMode            bool                  `json:"planMode,omitempty"`
	PermissionMode      string                `json:"permissionMode,omitempty"`
	DismissedChoiceCard string                `json:"dismissedChoiceCard,omitempty"`
	PendingPlanHandoff  *RecordDeliveryMeta   `json:"pendingPlanHandoff,omitempty"`
}

// IsEmpty 报告上下文记录是否不含任何需要落盘的数据。
func (r ContextRecord) IsEmpty() bool {
	return r.State.IsZero() &&
		r.EngineBinding.IsZero() &&
		r.Stop == nil &&
		r.PendingStopFailure == nil &&
		len(r.Compactions) == 0 &&
		len(r.Withheld) == 0 &&
		len(r.Views) == 0 &&
		len(r.Runs) == 0 &&
		r.Estimate == nil &&
		!r.PlanMode &&
		r.PermissionMode == "" &&
		r.DismissedChoiceCard == "" &&
		r.PendingPlanHandoff == nil
}

// Context 经无锁只读 WAL 句柄读取会话的 sessions.context 记录并在锁外解码；为空或损坏时安全回退空记录。
func (s *Store) Context(ctx context.Context, sessionID string) (ContextRecord, error) {
	row, ok, err := s.eng.QueryRowRO(ctx, "SELECT COALESCE(context, '') FROM sessions WHERE id = ?", sessionID)
	if err != nil {
		return ContextRecord{}, locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	if !ok {
		return ContextRecord{}, nil
	}
	return parseContextRecord(row.String(0)), nil
}

// ContextStrict 经无锁只读 WAL 句柄读取并严格解码 sessions.context；非空 JSON 损坏时返回错误，
// 供协作子会话分叉等严禁静默丢失压缩摘要与隐私撤回清单的路径使用。
func (s *Store) ContextStrict(ctx context.Context, sessionID string) (ContextRecord, error) {
	row, ok, err := s.eng.QueryRowRO(ctx, "SELECT COALESCE(context, '') FROM sessions WHERE id = ?", sessionID)
	if err != nil {
		return ContextRecord{}, locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	if !ok {
		return ContextRecord{}, nil
	}
	rec, err := parseContextRecordStrict(row.String(0))
	if err != nil {
		return ContextRecord{}, locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	return rec, nil
}

// SaveContext 将更新后的上下文记录原子写回 sessions.context 列。
func (s *Store) SaveContext(ctx context.Context, sessionID string, rec ContextRecord) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		return saveContextOn(ctx, rw, sessionID, rec)
	})
}

// UpdateContext 在持有写锁的前提下原子读取、修改并写回 sessions.context，杜绝多协程并发覆盖局部字段。
// 若库中已有非空 context JSON 损坏，直接返回错误而不是用空白结构覆写抹除原有压缩与撤销状态。
func (s *Store) UpdateContext(ctx context.Context, sessionID string, mutate func(*ContextRecord)) error {
	if mutate == nil {
		return nil
	}
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		raw, err := readContextRawOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		rec, err := parseContextRecordStrict(raw)
		if err != nil {
			return locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
		}
		mutate(&rec)
		return saveContextOn(ctx, rw, sessionID, rec)
	})
}

func saveContextOn(ctx context.Context, rw *sqlitedb.DB, sessionID string, rec ContextRecord) error {
	if rec.IsEmpty() {
		if _, err := rw.Execute(ctx, "UPDATE sessions SET context = NULL WHERE id = ?", sessionID); err != nil {
			return locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
		}
		return nil
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if _, err := rw.Execute(ctx, "UPDATE sessions SET context = ? WHERE id = ?", string(body), sessionID); err != nil {
		return locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
	}
	return nil
}

// SetTurnStop 原子更新 sessions.context 中的最近一轮停机原因（传入 nil 清空）。
func (s *Store) SetTurnStop(ctx context.Context, sessionID string, stop *TurnStop) error {
	return s.UpdateContext(ctx, sessionID, func(rec *ContextRecord) {
		if stop == nil {
			rec.Stop = nil
			return
		}
		cp := *stop
		rec.Stop = &cp
	})
}

// PeekRecoveredStopFailures 以只读方式查询尚未确认投递的重启恢复中断记录，不清除数据库状态。
func (s *Store) PeekRecoveredStopFailures(ctx context.Context) ([]RecoveredStopFailure, error) {
	if s == nil || s.eng == nil {
		return nil, nil
	}
	var pending []RecoveredStopFailure
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		rows, err := ro.Query(ctx, `SELECT id, context FROM sessions WHERE context LIKE '%"pendingStopFailure"%'`)
		if err != nil {
			return err
		}
		for _, raw := range rows.Values {
			row := sqlitedb.RowOf(raw)
			rec, err := parseContextRecordStrict(row.String(1))
			if err != nil || rec.PendingStopFailure == nil {
				continue
			}
			failure := *rec.PendingStopFailure
			failure.SessionID = row.String(0)
			pending = append(pending, failure)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return pending, nil
}

// ClearRecoveredStopFailure 仅在 sessionID 与 turnID 匹配当前待恢复记录时将其清除，
// 供启动期确认外部订阅者接收后再提交清理，避免误清更新回合或因启动竞态丢事件。
func (s *Store) ClearRecoveredStopFailure(ctx context.Context, sessionID, turnID string) error {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT context FROM sessions WHERE id = ?", sessionID)
		if err != nil || len(rows.Values) == 0 {
			return err
		}
		rec, err := parseContextRecordStrict(sqlitedb.RowOf(rows.Values[0]).String(0))
		if err != nil {
			return locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
		}
		if rec.PendingStopFailure == nil {
			return nil
		}
		if strings.TrimSpace(rec.PendingStopFailure.TurnID) != strings.TrimSpace(turnID) {
			return nil
		}
		rec.PendingStopFailure = nil
		return saveContextOn(ctx, rw, sessionID, rec)
	})
}

// TakeRecoveredStopFailures 在单写事务中认领并清除重启恢复通知，防止再次启动或重复绑定时重新派发。
func (s *Store) TakeRecoveredStopFailures(ctx context.Context) ([]RecoveredStopFailure, error) {
	if s == nil || s.eng == nil {
		return nil, nil
	}
	var claimed []RecoveredStopFailure
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, `SELECT id, context FROM sessions WHERE context LIKE '%"pendingStopFailure"%'`)
		if err != nil {
			return err
		}
		var statements []sqlitedb.Statement
		for _, raw := range rows.Values {
			row := sqlitedb.RowOf(raw)
			rec, err := parseContextRecordStrict(row.String(1))
			if err != nil || rec.PendingStopFailure == nil {
				continue
			}
			failure := *rec.PendingStopFailure
			failure.SessionID = row.String(0)
			claimed = append(claimed, failure)
			rec.PendingStopFailure = nil
			body, err := json.Marshal(rec)
			if err != nil {
				return err
			}
			statements = append(statements, sqlitedb.Statement{
				SQL:  "UPDATE sessions SET context = ? WHERE id = ?",
				Args: []any{string(body), failure.SessionID},
			})
		}
		if len(statements) == 0 {
			return nil
		}
		_, err = rw.Transaction(ctx, statements)
		return err
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// TurnStop 返回指定会话持久化保存的最近一轮停机原因。
func (s *Store) TurnStop(ctx context.Context, sessionID string) (*TurnStop, error) {
	rec, err := s.Context(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if rec.Stop == nil {
		return nil, nil
	}
	cp := *rec.Stop
	return &cp, nil
}

// SettleStaleCompactionRuns 在冷启动时将所有遗留在磁盘上 status=="running" 的压缩行收敛为 cancelled。
func (s *Store) SettleStaleCompactionRuns(ctx context.Context) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT id, context FROM sessions WHERE context IS NOT NULL AND context != ''")
		if err != nil {
			return err
		}
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			if row.Len() < 2 {
				continue
			}
			sid := row.String(0)
			raw := row.String(1)
			if sid == "" || !strings.Contains(raw, `"running"`) {
				continue
			}
			rec, err := parseContextRecordStrict(raw)
			if err != nil {
				continue
			}
			changed := false
			for i := range rec.Runs {
				if rec.Runs[i].Status == "running" {
					rec.Runs[i].Status = "cancelled"
					if rec.Runs[i].Code == "" {
						rec.Runs[i].Code = "cancelled"
					}
					changed = true
				}
			}
			if !changed {
				continue
			}
			body, err := json.Marshal(rec)
			if err != nil {
				return err
			}
			if _, err := rw.Execute(ctx, "UPDATE sessions SET context = ? WHERE id = ?", string(body), sid); err != nil {
				return err
			}
		}
		return nil
	})
}

func readContextRawOn(ctx context.Context, db *sqlitedb.DB, sessionID string) (string, error) {
	rows, err := db.Query(ctx, "SELECT COALESCE(context, '') FROM sessions WHERE id = ?", sessionID)
	if err != nil {
		return "", locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return "", nil
	}
	return sqlitedb.RowOf(rows.Values[0]).String(0), nil
}

func parseContextRecordStrict(raw string) (ContextRecord, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ContextRecord{}, nil
	}
	var rec ContextRecord
	if err := json.Unmarshal([]byte(trimmed), &rec); err != nil {
		return ContextRecord{}, err
	}
	return rec, nil
}

func parseContextRecord(raw string) ContextRecord {
	rec, err := parseContextRecordStrict(raw)
	if err != nil {
		return ContextRecord{}
	}
	return rec
}

// CompactionBaseline 记录压缩启动时拍齐的会话事务基线，用于在单写锁提交瞬间拦截并发撤回、隐私撤销与重复压缩。
type CompactionBaseline struct {
	CompactionCount int
	LastCompactedAt int64
	HistoryRevision uint64
	RevocationGen   uint64
	RecordCount     int
}

// CompactionCommit 封装单次上下文压缩原子提交的新增条目、运行记录、可选估算与剪枝视图快照。
type CompactionCommit struct {
	Entry        CompactionEntry
	Run          CompactionRun
	Estimate     *ContextEstimate
	ViewsChanged bool
	Views        map[string][]string
	ViewsAt      int64
}

// AppendCompactionAtomic 在单写锁内严格校验历史消息边界、压缩计数、HistoryRevision、RevocationGen 与记录数基线
// 未被并发撤回、隐私撤销或覆盖后，原子提交压缩条目、运行记录、可选估算及剪枝视图，并推进世代与外部引擎待重置标记。
func (s *Store) AppendCompactionAtomic(
	ctx context.Context,
	sessionID string,
	base CompactionBaseline,
	commit CompactionCommit,
) (bool, error) {
	appended := false
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		recs, err := recordsOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		if base.RecordCount > 0 && len(recs) < base.RecordCount {
			return nil
		}
		if commit.Entry.KeptFrom < 0 || commit.Entry.KeptFrom >= len(recs) {
			return nil
		}
		if commit.Entry.KeptStamp > 0 && recs[commit.Entry.KeptFrom].Message.Timestamp != commit.Entry.KeptStamp {
			return nil
		}
		raw, err := readContextRawOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		cur, err := parseContextRecordStrict(raw)
		if err != nil {
			return locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
		}
		if len(cur.Compactions) != base.CompactionCount {
			return nil
		}
		if base.CompactionCount > 0 && cur.Compactions[base.CompactionCount-1].At != base.LastCompactedAt {
			return nil
		}
		if cur.State.HistoryRevision != base.HistoryRevision {
			return nil
		}
		if cur.State.RevocationGen != base.RevocationGen {
			return nil
		}
		cur.Compactions = append(cur.Compactions, commit.Entry)
		cur.Runs = append(cur.Runs, commit.Run)
		cur.Withheld = nil
		cur.State.HistoryRevision++
		cur.State.Epoch++
		if !cur.EngineBinding.IsZero() {
			cp := *cur.EngineBinding
			cp.PendingReset = true
			cur.EngineBinding = &cp
		}
		if commit.Estimate != nil {
			cp := *commit.Estimate
			cur.Estimate = &cp
		}
		// Views 必须在同一 RevocationGen 校验写锁内提交，杜绝提交后被并发隐私撤销遮蔽交错覆写。
		if commit.ViewsChanged {
			cur.Views = commit.Views
			cur.ViewsAt = commit.ViewsAt
		}
		if err := saveContextOn(ctx, rw, sessionID, cur); err != nil {
			return err
		}
		appended = true
		return nil
	})
	return appended, err
}

// SetSessionPermissionMode 原子更新会话级权限覆盖档位（"" 表示跟随默认，"ask" / "auto" / "bypass"）。
// 当 tightened 为真（权限收紧）时，在同一写锁内递增 PolicyRevision（拦截并发旧世代在途请求），
// 且若已绑定外部引擎则同步置 PendingReset=true 供空闲外部 CLI 下一轮按干净状态重建。
func (s *Store) SetSessionPermissionMode(ctx context.Context, sessionID, mode string, tightened bool) error {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	norm := strings.ToLower(strings.TrimSpace(mode))
	switch norm {
	case "", "ask", "auto", "bypass":
	default:
		norm = ""
	}
	return s.UpdateContext(ctx, sessionID, func(cur *ContextRecord) {
		cur.PermissionMode = norm
		if tightened {
			cur.State.PolicyRevision++
			if !cur.EngineBinding.IsZero() {
				cp := *cur.EngineBinding
				cp.PendingReset = true
				cur.EngineBinding = &cp
			}
		}
	})
}

// KeptContextRecordForRecords 根据仍存活的真实 Record 列表裁剪压缩边界、剪枝视图、拒收列表与运行记录。
// 截断时递增 HistoryRevision 与 Epoch、保留会话权限覆盖并标记外部引擎待重置；
// 分叉（remapSeq=true）时生成独立子会话状态、重置权限覆盖回到跟随默认且绝不继承父会话外部引擎绑定。
// remapSeq=true（分叉重编号为 0..N-1）时将存活 CompactionRun.AfterSeq 精确重映射到新序号。
func KeptContextRecordForRecords(rec ContextRecord, remaining []Record, remapSeq bool) ContextRecord {
	var nextState ContextState
	var nextBinding *EngineBinding
	keptPermissionMode := ""
	if remapSeq {
		nextState = ContextState{
			PersonaPresetID: rec.State.PersonaPresetID,
			RoleID:          rec.State.RoleID,
		}
	} else {
		nextState = rec.State
		nextState.HistoryRevision++
		nextState.Epoch++
		keptPermissionMode = rec.PermissionMode
		if !rec.EngineBinding.IsZero() {
			cp := *rec.EngineBinding
			cp.PendingReset = true
			nextBinding = &cp
		}
	}
	if len(remaining) == 0 {
		// 即使消息被全部截断，仍保留会话级版本演进、引擎重置标记、计划模式开关、同会话权限覆盖与已关闭选择卡记录。
		return ContextRecord{
			State:               nextState,
			EngineBinding:       nextBinding,
			PlanMode:            rec.PlanMode,
			PermissionMode:      keptPermissionMode,
			DismissedChoiceCard: rec.DismissedChoiceCard,
		}
	}
	out := ContextRecord{
		State:               nextState,
		EngineBinding:       nextBinding,
		ViewsAt:             rec.ViewsAt,
		PlanMode:            rec.PlanMode,
		PermissionMode:      keptPermissionMode,
		DismissedChoiceCard: rec.DismissedChoiceCard,
	}
	aliveTools := map[string]bool{}
	seqToIdx := make(map[int]int, len(remaining))
	for i, r := range remaining {
		seqToIdx[r.Seq] = i
		for _, part := range r.Message.Content {
			if part.Type == "tool_result" && part.ToolUseID != "" {
				aliveTools[part.ToolUseID] = true
			}
		}
	}
	for _, entry := range rec.Compactions {
		if entry.KeptFrom >= 0 && entry.KeptFrom < len(remaining) && remaining[entry.KeptFrom].Message.Timestamp == entry.KeptStamp {
			out.Compactions = append(out.Compactions, entry)
		}
	}
	for _, id := range rec.Withheld {
		if aliveTools[id] {
			out.Withheld = append(out.Withheld, id)
		}
	}
	if len(rec.Views) > 0 {
		for id, texts := range rec.Views {
			if aliveTools[id] {
				if out.Views == nil {
					out.Views = map[string][]string{}
				}
				out.Views[id] = texts
			}
		}
	}
	for _, run := range rec.Runs {
		if run.AfterSeq < 0 {
			out.Runs = append(out.Runs, run)
			continue
		}
		idx, ok := seqToIdx[run.AfterSeq]
		if !ok {
			continue
		}
		if run.AfterStamp != 0 && remaining[idx].Message.Timestamp != run.AfterStamp {
			continue
		}
		if remapSeq {
			run.AfterSeq = idx
		}
		out.Runs = append(out.Runs, run)
	}
	return out
}
