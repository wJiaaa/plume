// subsession_fork.go 负责派生会话从来源会话带走的东西：历史消息与压缩上下文，以及来源此刻的权限收紧。
package collab

import (
	"context"

	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
)

// inheritPermissionLock 切回主线程算出来源会话此刻的收紧，写成即将新建的顶层会话自己的选择，来源以后被删也不会放宽。
// 真子会话一直实时跟随父会话，不在这里定死；算不出来时也不写，新会话仍沿来源链实时跟随。
func (s *Service) inheritPermissionLock(ctx context.Context, opts *session.CreateOptions) {
	source := opts.ForkedFrom
	if opts.SpawnedFrom != nil {
		source = opts.SpawnedFrom.SessionID
	}
	if source == "" || opts.ParentID != "" || s.app == nil {
		return
	}
	var (
		lock  approval.PermissionMode
		known bool
	)
	if err := s.callUISync(ctx, func() { lock, known = sessionops.InheritedPermissionLock(s.app, source) }); err != nil {
		logCollabErr("collab inherit permission lock", source, err)
		return
	}
	if known {
		opts.PermissionChoice = string(lock)
	}
}

// forkRecordsIntoSession 把来源会话的历史与压缩上下文复制进刚建好的新会话，并剥掉末尾没有结果的工具调用。
func forkRecordsIntoSession(ctx context.Context, store *session.Store, srcID, dstID string, upToSeq int, excludeToolCallID string) error {
	if _, err := store.Get(ctx, srcID); err != nil {
		return err
	}
	srcCtx, err := store.ContextStrict(ctx, srcID)
	if err != nil {
		return err
	}
	recs, err := store.Records(ctx, srcID)
	if err != nil {
		return err
	}
	copied := make([]session.Record, 0, len(recs))
	if upToSeq > 0 {
		for _, r := range recs {
			if r.Seq > upToSeq {
				break
			}
			copied = append(copied, r)
		}
	} else {
		limit := len(recs)
		if excludeToolCallID != "" {
			for i, r := range recs {
				if messageHasToolUseID(r.Message, excludeToolCallID) {
					limit = i
					break
				}
			}
		}
		// 用户刚同意另开会话的那条答复是让来源会话去开会话的，不带进新会话，免得新会话照着再开一次。
		if limit > 0 && limit < len(recs) && isOfferAnswerRecord(recs[limit-1]) {
			limit--
		}
		copied = append(copied, recs[:limit]...)
	}
	// 剥离末尾悬空的 assistant tool_use，避免新会话缺少配对 tool_result 触发模型 API 校验失败。
	for len(copied) > 0 && hasUnmatchedToolUse(copied) {
		copied = copied[:len(copied)-1]
	}
	if len(copied) > 0 {
		if _, err := store.AppendRecords(ctx, dstID, copied); err != nil {
			return err
		}
	}
	if srcCtx.IsEmpty() {
		return nil
	}
	kept := session.KeptContextRecordForRecords(srcCtx, copied, true)
	kept.Views = nil
	kept.ViewsAt = 0
	return store.UpdateContext(ctx, dstID, func(cur *session.ContextRecord) {
		// 建会话时已经写好从来源带来的权限收紧，复制历史不能把它冲掉。
		kept.PermissionMode = cur.PermissionMode
		*cur = kept
	})
}

func isOfferAnswerRecord(rec session.Record) bool {
	return rec.Delivery != nil && rec.Delivery.Kind == delivery.OfferAnswerKind
}

func messageHasToolUseID(msg llm.Message, callID string) bool {
	if msg.Role != llm.RoleAssistant || callID == "" {
		return false
	}
	for _, c := range msg.Content {
		if c.Type == "tool_use" && c.ID == callID {
			return true
		}
	}
	return false
}

func hasUnmatchedToolUse(recs []session.Record) bool {
	if len(recs) == 0 {
		return false
	}
	last := recs[len(recs)-1].Message
	if last.Role != llm.RoleAssistant {
		return false
	}
	for _, c := range last.Content {
		if c.Type == "tool_use" {
			return true
		}
	}
	return false
}
