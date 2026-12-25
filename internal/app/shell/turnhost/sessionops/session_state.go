// session_state.go 承载按会话作用域隔离的权限覆写、草稿附件判定、触达文件追踪与队列/重试纯辅助逻辑。
package sessionops

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

var nextQueueItemSeq atomic.Uint64

// ResolveParentPermissionMode 在主线程沿父会话链（最多 4 层，防环）解析派生子会话应继承的父对话生效权限档位；
// 顶层会话或无父会话返回空串（由 ResolvePermission 回退至全局默认档位）。
func ResolveParentPermissionMode(a *state.App, sessionID string) approval.PermissionMode {
	return resolveParentPermissionModeDepth(a, sessionID, 0)
}

func resolveParentPermissionModeDepth(a *state.App, sessionID string, depth int) approval.PermissionMode {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" || depth >= 4 {
		return ""
	}
	sum, ok := a.FindSession(sid)
	if !ok {
		return ""
	}
	pid := strings.TrimSpace(sum.ParentID())
	if pid == "" || pid == sid {
		return ""
	}
	parentCWD := strings.TrimSpace(a.SessionCWD(pid))
	parentIn := resolveSessionPermissionInputsDepth(a, pid, parentCWD, "", approval.AttendanceInteractive, false, false, depth+1)
	return approval.ResolvePermission(parentIn).Mode
}

// ResolveSessionPermissionInputs 在主线程收集目标会话的五层权限求值输入（供 turnctl 实时快照与 UI 胶囊同源计算）。
// projectCapOverride 非空时优先采用（供调用方传入实时项目配置上限），为空时自动从 WorkspaceCache 读取。
func ResolveSessionPermissionInputs(
	a *state.App,
	sessionID, cwd string,
	projectCapOverride approval.PermissionMode,
	attendance approval.Attendance,
	planReadOnly, turnOnly bool,
) approval.PermissionInputs {
	return resolveSessionPermissionInputsDepth(a, sessionID, cwd, projectCapOverride, attendance, planReadOnly, turnOnly, 0)
}

func resolveSessionPermissionInputsDepth(
	a *state.App,
	sessionID, cwd string,
	projectCapOverride approval.PermissionMode,
	attendance approval.Attendance,
	planReadOnly, turnOnly bool,
	depth int,
) approval.PermissionInputs {
	if a == nil {
		return approval.PermissionInputs{
			DefaultMode:  approval.PermissionAuto,
			Attendance:   attendance,
			PlanReadOnly: planReadOnly,
			TurnOnly:     turnOnly,
		}
	}
	sid := strings.TrimSpace(sessionID)
	defaultMode := a.Prefs.ResolvedPermissionMode()
	var (
		parentMode  approval.PermissionMode
		choice      approval.PermissionMode
		roleCeiling approval.PermissionMode
		spawnCap    approval.PermissionMode
		projectCap  approval.PermissionMode
	)
	if sid == "" {
		choice = a.AgentRuntime.Workflow.DraftPerm().Choice
	} else {
		if entry, ok := a.AgentRuntime.Workflow.SessionPerm(sid); ok {
			choice = entry.Choice
		}
		if sum, ok := a.FindSession(sid); ok {
			if pid := strings.TrimSpace(sum.ParentID()); pid != "" && pid != sid {
				parentMode = resolveParentPermissionModeDepth(a, sid, depth)
			}
			spawnCap = approval.NormalizeCapMode(approval.PermissionMode(sum.PermissionMode))
		}
		if a.RT != nil && a.RT.Agent != nil {
			if resolveRole := a.RT.Agent.RoleResolver(); resolveRole != nil {
				if role := resolveRole(sid); role != nil {
					roleCeiling = role.PermissionCeiling
				}
			}
		}
	}
	if capOverride := approval.NormalizeCapMode(projectCapOverride); capOverride != "" {
		projectCap = capOverride
	} else if cleanCWD := strings.TrimSpace(cwd); cleanCWD != "" {
		if cfg, ok := a.ProjectCfgFor(cleanCWD); ok {
			projectCap = approval.NormalizeCapMode(approval.PermissionMode(cfg.PermissionMode))
		}
	}
	return approval.PermissionInputs{
		DefaultMode:  defaultMode,
		ParentMode:   parentMode,
		Choice:       choice,
		Attendance:   attendance,
		Stewarded:    a.IsSessionStewardActive(sid),
		RoleCeiling:  roleCeiling,
		SpawnCap:     spawnCap,
		ProjectCap:   projectCap,
		PlanReadOnly: planReadOnly,
		TurnOnly:     turnOnly,
	}
}

// ResolveSessionPermission 在主线程基于缓存项目配置与会话投影计算目标会话当前生效权限快照。
func ResolveSessionPermission(a *state.App, sessionID string) approval.PermissionResolution {
	if a == nil {
		return approval.PermissionResolution{Mode: approval.PermissionAuto, MaxGrant: approval.GrantAlways}
	}
	sid := strings.TrimSpace(sessionID)
	cwd := strings.TrimSpace(a.SessionCWD(sid))
	att := approval.AttendanceInteractive
	if sid != "" {
		if sum, ok := a.FindSession(sid); ok && (sum.IsChild() || strings.TrimSpace(sum.Owner) != "") {
			att = approval.AttendanceDelegated
		}
	}
	return approval.ResolvePermission(ResolveSessionPermissionInputs(a, sid, cwd, "", att, false, false))
}

// SetSessionPermissionAsync 在主线程执行单对话权限切换的升降权不对称安全持久化：
//   - 草稿会话（sessionID == ""）：直接更新 permDraft 并回调 onEffective；
//   - 降权（收紧）：立即收紧主线程投影并回调 onEffective（收紧 livePerms 与外部引擎），后台异步写盘并联动 PolicyRevision++ 与 EngineBinding.PendingReset；
//   - 升权或同档切换：先置 Saving=true 经 DBWriter 持久化成功并核对 Rev 一致后再回调 onEffective 生效，写盘失败回滚原选择并弹错。
func SetSessionPermissionAsync(
	a *state.App,
	sessionID string,
	choice approval.PermissionMode,
	onEffective func(sid string, tightened bool),
) {
	if a == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	var normChoice approval.PermissionMode
	if strings.TrimSpace(string(choice)) != "" {
		normChoice = approval.NormalizeMode(choice)
	}
	if sid == "" {
		a.AgentRuntime.Workflow.SetDraftPerm(normChoice)
		a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
		if onEffective != nil {
			onEffective("", false)
		}
		return
	}

	cwd := strings.TrimSpace(a.SessionCWD(sid))
	prevEntry, _ := a.AgentRuntime.Workflow.SessionPerm(sid)
	beforeIn := ResolveSessionPermissionInputs(a, sid, cwd, "", approval.AttendanceInteractive, false, false)
	beforeRes := approval.ResolvePermission(beforeIn)
	afterIn := beforeIn
	afterIn.Choice = normChoice
	afterRes := approval.ResolvePermission(afterIn)
	tightened := approval.Rank(afterRes.Mode) < approval.Rank(beforeRes.Mode)

	var store *session.Store
	if a.RT != nil && a.RT.Data != nil {
		store = a.RT.Data.Store
	}

	// 降权或无持久化存储：立即收紧内存投影与运行态，后台异步落盘推进 PolicyRevision 与 PendingReset。
	if tightened || store == nil {
		entry := a.AgentRuntime.Workflow.BeginSessionPermChange(sid, normChoice, store != nil)
		a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
		if onEffective != nil {
			onEffective(sid, tightened)
		}
		if store == nil {
			return
		}
		rev := entry.Rev
		if !state.SubmitSessionWrite(a.RT, func() (struct{}, error) {
			err := store.SetSessionPermissionMode(context.Background(), sid, string(normChoice), tightened)
			return struct{}{}, err
		}, func(_ struct{}, err error) {
			// 降权写盘失败时绝不把权限悄悄升回旧档位，保留已收紧的内存态并向用户弹错提示。
			_, _ = a.AgentRuntime.Workflow.CompleteSessionPermSave(sid, rev)
			if err != nil {
				log.Printf("plume: persist tightened permission for session %q failed: %v", sid, err)
				a.PushToast(ui.Toast{Title: locales.PermSessionSaveFailedToast(err.Error()), Type: "error"})
			}
			a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
		}) {
			_, _ = a.AgentRuntime.Workflow.CompleteSessionPermSave(sid, rev)
			a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
		}
		return
	}

	// 升权或同档覆写：先经 BeginSessionPermUpgrade 保持已生效旧档位并标记 Saving=true，待 DBWriter 原子落盘成功后再晋升生效。
	entry := a.AgentRuntime.Workflow.BeginSessionPermUpgrade(sid, normChoice)
	rev := entry.Rev
	prevChoice := prevEntry.Choice
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
	if !state.SubmitSessionWrite(a.RT, func() (struct{}, error) {
		err := store.SetSessionPermissionMode(context.Background(), sid, string(normChoice), false)
		return struct{}{}, err
	}, func(_ struct{}, err error) {
		if err != nil {
			if _, ok := a.AgentRuntime.Workflow.RollbackSessionPermSave(sid, rev, prevChoice); ok {
				log.Printf("plume: persist permission upgrade for session %q failed: %v", sid, err)
				a.PushToast(ui.Toast{Title: locales.PermSessionSaveFailedToast(err.Error()), Type: "error"})
				a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
			}
			return
		}
		if _, ok := a.AgentRuntime.Workflow.CompleteSessionPermSave(sid, rev); ok {
			a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
			if onEffective != nil {
				onEffective(sid, false)
			}
		}
	}) {
		if _, ok := a.AgentRuntime.Workflow.RollbackSessionPermSave(sid, rev, prevChoice); ok {
			a.PushToast(ui.Toast{Title: locales.PermSessionSaveFailedToast("writer closed"), Type: "error"})
			a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
		}
	}
}

// SessionHasDraftAttachments 判断指定会话自身草稿上下文是否包含待发送附件或引用，不串读其他会话的输入框草稿。
func SessionHasDraftAttachments(a *state.App, sessionID string) bool {
	if a == nil {
		return false
	}
	draft := a.SnapshotSessionDraft(sessionID)
	return len(draft.Attachments) > 0 || len(draft.Quotes) > 0
}

// ApplyPersistedChatWorkspace 在主线程将存储已确认的散聊工作区路径补写到内存会话摘要。
// 仅当会话仍存在、未归属项目、原工作目录为空且 cwd 非空时经 PatchSessionSummary 提交，返回是否实际发生更新。
func ApplyPersistedChatWorkspace(a *state.App, sessionID, cwd string) bool {
	sid := strings.TrimSpace(sessionID)
	dir := strings.TrimSpace(cwd)
	if a == nil || sid == "" || dir == "" {
		return false
	}
	cur, ok := a.FindSession(sid)
	if !ok || strings.TrimSpace(cur.ProjectID) != "" || strings.TrimSpace(cur.CWD) != "" {
		return false
	}
	updated := false
	return a.PatchSessionSummary(sid, func(row *session.Summary) {
		if strings.TrimSpace(row.ProjectID) != "" || strings.TrimSpace(row.CWD) != "" {
			return
		}
		row.CWD = dir
		updated = true
	}) && updated
}

// RecordTouchedFile 将本轮工具读写涉及的文件规范路径记入目标会话视图，供文件签快路径识别。
func RecordTouchedFile(view *state.SessionView, cwd, toolName string, input json.RawMessage, diffPath string) {
	if view == nil {
		return
	}
	raw := diffPath
	if raw == "" && (toolName == "read" || toolName == "write" || toolName == "edit") {
		raw = chattools.ExtractToolJSONString(input, "path")
	}
	if raw == "" {
		return
	}
	abs := raw
	if !filepath.IsAbs(abs) {
		if cwd == "" {
			return
		}
		abs = filepath.Join(cwd, filepath.FromSlash(raw))
	}
	abs = filepath.Clean(abs)
	if view.TouchedFiles == nil {
		view.TouchedFiles = map[string]bool{}
	}
	view.TouchedFiles[abs] = true
}

// NewQueueItem 构造带唯一递增序号与内联附件展示文本的排队消息项。
func NewQueueItem(text string, images []llm.Content, fileRefs ...llm.FileAttachment) session.QueueItem {
	seq := nextQueueItemSeq.Add(1)
	display := ""
	if len(fileRefs) > 0 {
		if stripped := kit.StripInlineAttachmentBlocks(text); stripped != "" && stripped != text {
			display = stripped
		}
	}
	if stripped := kit.StripTrailingInterfaceValues(text); display == "" && stripped != text {
		display = stripped
	}
	return session.QueueItem{
		ID:          fmt.Sprintf("q-%d-%d", time.Now().UnixNano(), seq),
		Text:        text,
		DisplayText: display,
		Attachments: images,
		FileRefs:    append([]llm.FileAttachment(nil), fileRefs...),
		CreatedAt:   time.Now().UnixMilli(),
	}
}

// RemoveQueueItemMemory 从目标会话内存队列中按 ID 移除指定条目，并推进 QueueOpGen 防止旧写败回读复活已消费项。
func RemoveQueueItemMemory(view *state.SessionView, itemID string) {
	if view == nil || itemID == "" {
		return
	}
	for i := range view.Queue {
		if view.Queue[i].ID == itemID {
			view.Queue = append(view.Queue[:i], view.Queue[i+1:]...)
			view.QueueOpGen++
			return
		}
	}
}

// RecordRetryWaiting 记录或合并单条助手消息最近一次请求波动的等待重试状态。
func RecordRetryWaiting(m *state.ChatMessage, notice llm.RetryNotice, now time.Time) {
	if m == nil {
		return
	}
	delay := notice.Delay
	if delay < time.Second {
		delay = time.Second
	}
	if n := len(m.Retries); n > 0 && m.Retries[n-1].Outcome == "waiting" {
		prev := m.Retries[n-1]
		if strings.TrimSpace(prev.Reason) == strings.TrimSpace(notice.Reason) {
			prev.Repeated++
		} else {
			prev.Repeated = 1
		}
		prev.Attempt = notice.Attempt
		prev.MaxTries = notice.MaxAttempts
		prev.Reason = notice.Reason
		prev.Detail = notice.Detail
		prev.Hint = ClassifyFailureHint(notice.Reason + " " + notice.Detail)
		prev.Deadline = now.Add(delay)
		return
	}
	m.Retries = append(m.Retries, &state.RetryEntry{
		Outcome:  "waiting",
		Attempt:  notice.Attempt,
		MaxTries: notice.MaxAttempts,
		Reason:   notice.Reason,
		Detail:   notice.Detail,
		Hint:     ClassifyFailureHint(notice.Reason + " " + notice.Detail),
		Repeated: 1,
		Deadline: now.Add(delay),
	})
}

// MarkWaitingRetries 将所有等待中的重试记录批量收口为指定终态（recovered / stopped / gave_up）。
func MarkWaitingRetries(m *state.ChatMessage, outcome string) {
	if m == nil {
		return
	}
	for _, r := range m.Retries {
		if r.Outcome == "waiting" {
			r.Outcome = outcome
		}
	}
}

// ClassifyFailureHint 根据失败错误文本归类快捷排查提示类型（check-key / check-model）。
func ClassifyFailureHint(msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "401") || strings.Contains(lower, "403") ||
		strings.Contains(lower, "api key") || strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "authentication") || strings.Contains(lower, "disconnected") ||
		strings.Contains(lower, "密钥") || strings.Contains(lower, "鉴权") || strings.Contains(lower, "未连接"):
		return "check-key"
	case strings.Contains(lower, "model") && (strings.Contains(lower, "not found") ||
		strings.Contains(lower, "invalid") ||
		strings.Contains(lower, "不支持") ||
		strings.Contains(lower, "不存在")):
		return "check-model"
	default:
		return ""
	}
}

// StoredMessage 将持久化会话记录转换为界面可渲染的 ChatMessage 视图模型。
func StoredMessage(a *state.App, rec session.Record) *state.ChatMessage {
	msg := rec.Message
	var createdAt time.Time
	if msg.Timestamp > 0 {
		createdAt = time.UnixMilli(msg.Timestamp)
	}
	a.NextMsgID++
	m := &state.ChatMessage{
		Id:             a.NextMsgID,
		Seq:            rec.Seq,
		ClientID:       rec.ClientID,
		Mine:           msg.Role == llm.RoleUser,
		Text:           msg.Text(),
		DisplayText:    msg.DisplayText,
		CreatedAt:      createdAt,
		ThinkingPinned: true,
		Steered:        msg.Steered,
		ProviderID:     msg.Provider,
		ModelID:        msg.Model,
		Thinking:       msg.ThinkingText(),
		Images:         msg.Images(),
		Done:           true,
		Stopped:        msg.StopReason == llm.StopAborted,
		Failed:         msg.ErrorMessage,
		Origin:         rec.Origin,
		FromPlugin:     rec.FromPlugin,
		AnsweredBy:     rec.AnsweredBy,
		Delivery:       rec.Delivery,
		Peer:           rec.Peer,
	}
	if rec.InteractionCard != nil {
		cp := *rec.InteractionCard
		cp.Options = append([]session.RecordChoiceOption(nil), rec.InteractionCard.Options...)
		m.InteractionCard = &cp
	}
	if rec.OutcomeReply != nil {
		cp := *rec.OutcomeReply
		m.OutcomeReply = &cp
	}
	if len(msg.Attachments) > 0 {
		m.FileRefs = append([]llm.FileAttachment(nil), msg.Attachments...)
	}
	for _, tu := range msg.ToolUses() {
		m.ToolCalls = append(m.ToolCalls, &state.ToolCallEntry{
			Id:    tu.ID,
			Name:  tu.Name,
			Input: tu.Input,
			Done:  true,
		})
	}
	if m.Failed != "" {
		m.FailedHint = ClassifyFailureHint(m.Failed)
	}
	if msg.StartedAt > 0 {
		m.StartedAt = time.UnixMilli(msg.StartedAt)
	}
	if msg.FirstWordAt > 0 {
		m.FirstWordAt = time.UnixMilli(msg.FirstWordAt)
	}
	if msg.FinishedAt > 0 {
		m.FinishedAt = time.UnixMilli(msg.FinishedAt)
	}
	if msg.Usage != nil {
		u := *msg.Usage
		m.Usage = &u
		m.OutputTokens = msg.Usage.Output
	}
	if msg.FileChanges != nil {
		fc := *msg.FileChanges
		m.FileChanges = &fc
	}
	return m
}

// FindTurnToolCall 在当前步及本轮前置助手消息中按 callID 逆序定位已注册的工具调用条目，支持并发/跨步回填。
func FindTurnToolCall(view *state.SessionView, cur *state.ChatMessage, callID string) (*state.ChatMessage, *state.ToolCallEntry) {
	if callID == "" {
		return cur, nil
	}
	if cur != nil {
		for _, tc := range cur.ToolCalls {
			if tc != nil && tc.Id == callID {
				return cur, tc
			}
		}
	}
	if view == nil {
		return cur, nil
	}
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil || m == cur {
			continue
		}
		if m.Mine {
			if !m.Steered && m.Delivery == nil && m.Peer == nil {
				break
			}
			continue
		}
		for _, tc := range m.ToolCalls {
			if tc != nil && tc.Id == callID {
				return m, tc
			}
		}
	}
	return cur, nil
}

// LastSettledDeliveryRefsFromMessages 按对话流一致的切轮与结算规则提取最末已结算回合的全部文件变更引用。
// 若最末回合尚未结算或无任何带快照 ID 的文件变更，返回 nil。
func LastSettledDeliveryRefsFromMessages(messages []*state.ChatMessage) []*llm.FileChangeRef {
	if len(messages) == 0 {
		return nil
	}
	roundStart := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if isRegularDeliveryRoundUser(messages[i]) {
			roundStart = i
			break
		}
	}
	round := messages[roundStart:]
	if !isDeliveryRoundSettled(round) {
		return nil
	}
	var roundAssts []*state.ChatMessage
	for _, m := range round {
		if m != nil && !m.Mine {
			roundAssts = append(roundAssts, m)
		}
	}
	refs := cards.CollectTurnChangeRefs(roundAssts)
	for _, r := range refs {
		if r != nil && len(r.IDs) > 0 {
			return refs
		}
	}
	return nil
}

// LastSettledDeliveryRefsFromRecords 在后台加载协程中直接从持久化记录提取最末已结算回合的文件变更引用，
// 不访问任何 UI 状态，且与 applyLoadedSession 的消息还原和工具结果配对顺序保持一致。
func LastSettledDeliveryRefsFromRecords(records []session.Record) []*llm.FileChangeRef {
	if len(records) == 0 {
		return nil
	}
	msgs := make([]*state.ChatMessage, 0, len(records))
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if rec.Message.Synthetic && rec.Delivery == nil && rec.Peer == nil {
			continue
		}
		if rec.Message.IsToolResultOnly() {
			continue
		}
		m := &state.ChatMessage{
			Mine:     rec.Message.Role == llm.RoleUser,
			Text:     rec.Message.Text(),
			Steered:  rec.Message.Steered,
			Images:   rec.Message.Images(),
			Done:     true,
			Stopped:  rec.Message.StopReason == llm.StopAborted,
			Failed:   rec.Message.ErrorMessage,
			Delivery: rec.Delivery,
			Peer:     rec.Peer,
		}
		if len(rec.Message.Attachments) > 0 {
			m.FileRefs = append([]llm.FileAttachment(nil), rec.Message.Attachments...)
		}
		if rec.Message.FileChanges != nil {
			fc := *rec.Message.FileChanges
			m.FileChanges = &fc
		}
		for _, tu := range rec.Message.ToolUses() {
			m.ToolCalls = append(m.ToolCalls, &state.ToolCallEntry{
				Id:   tu.ID,
				Name: tu.Name,
				Done: true,
			})
		}
		if len(m.ToolCalls) > 0 && i+1 < len(records) && records[i+1].Message.IsToolResultOnly() {
			resByID := map[string]*llm.FileChangeRef{}
			for _, rb := range records[i+1].Message.ToolResults() {
				if rb.Changes != nil {
					resByID[rb.ToolUseID] = rb.Changes
				}
			}
			for _, tc := range m.ToolCalls {
				if chg, ok := resByID[tc.Id]; ok {
					tc.Changes = chg
				}
			}
			i++
		}
		msgs = append(msgs, m)
	}
	return LastSettledDeliveryRefsFromMessages(msgs)
}

func isRegularDeliveryRoundUser(m *state.ChatMessage) bool {
	return m != nil && m.Mine && !m.Steered && m.Delivery == nil &&
		!cards.IsBackgroundCommandDelivery(m) && !cards.IsSpawnedReportDelivery(m)
}

func isDeliveryRoundSettled(round []*state.ChatMessage) bool {
	if len(round) == 0 {
		return false
	}
	last := round[len(round)-1]
	if last == nil || last.Mine {
		return false
	}
	if isDeliveryReplySettled(last) {
		return true
	}
	if isDeliverySilentTodoTick(last) && len(round) >= 2 {
		prev := round[len(round)-2]
		return prev != nil && !prev.Mine && isDeliveryReplySettled(prev)
	}
	return false
}

func isDeliveryReplySettled(m *state.ChatMessage) bool {
	return m.Done && (len(m.ToolCalls) == 0 || m.Stopped || m.Failed != "")
}

func isDeliverySilentTodoTick(m *state.ChatMessage) bool {
	if m == nil || m.Mine || !m.Done || m.Stopped || m.Failed != "" || strings.TrimSpace(m.Text) != "" || len(m.ToolCalls) == 0 {
		return false
	}
	for _, tc := range m.ToolCalls {
		if tc == nil || tc.Name != "todo_write" || !tc.Done {
			return false
		}
	}
	return true
}
