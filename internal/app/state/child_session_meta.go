// child_session_meta.go 提供子智能体会话实时投影与审批查询的纯值规则（零窗口、零 *App 依赖）。
package state

import (
	"cmp"
	"slices"
	"strings"
)

// ChildSessionLiveMeta 描述单个子智能体本地子会话的审批、重连、活跃工具与写入状态投影。
type ChildSessionLiveMeta struct {
	WaitingApproval bool
	Reconnecting    bool
	CurrentActivity string
	Writing         bool
}

// DeriveChildSessionLiveMeta 从审批列表与会话消息切片纯函数推导子智能体会话实时状态（零窗口、零 *App 依赖）。
func DeriveChildSessionLiveMeta(sessionID string, approvals []*PendingApproval, messages []*ChatMessage) ChildSessionLiveMeta {
	var meta ChildSessionLiveMeta
	cid := strings.TrimSpace(sessionID)
	if cid == "" {
		return meta
	}
	meta.WaitingApproval = HasPendingApproval(approvals, cid)
	if len(messages) == 0 {
		return meta
	}
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m == nil {
			continue
		}
		meta.Reconnecting = meta.Reconnecting || m.Retry != nil
		for j := len(m.ToolCalls) - 1; meta.CurrentActivity == "" && j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc != nil && !tc.Done {
				// 值拷贝后再解析参数，避免纯函数投影改写调用方持有的 ToolCallEntry.ParsedArgs 缓存。
				tcCopy := *tc
				meta.CurrentActivity = cmp.Or(strings.TrimSpace(tcCopy.EnsureParsedArgs().Description), strings.TrimSpace(tc.Summary), tc.Name)
			}
		}
	}
	last := messages[len(messages)-1]
	meta.Writing = meta.CurrentActivity != "" || (last != nil && !last.Mine && (strings.TrimSpace(last.Text) != "" || len(last.ToolCalls) > 0))
	return meta
}

// HasPendingApproval 报告审批队列中是否存在目标会话的工具审批或人工问答请求。
func HasPendingApproval(approvals []*PendingApproval, sid string) bool {
	if sid == "" {
		return false
	}
	return slices.ContainsFunc(approvals, func(pa *PendingApproval) bool {
		return pa != nil && (pa.Req.SessionID == sid || (pa.HumanReq != nil && pa.HumanReq.SessionID == sid))
	})
}
