// chat_tools_requests_test.go 验证插件页请求卡挑请求的规则：只挑这组会话的、按到达先后，用户点过的那位排最前。
package tools

import (
	"slices"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/agent"
)

func TestSessionRequestsOfKeepsArrivalOrderAndPreferredFirst(t *testing.T) {
	req := func(id, sid string) *state.PendingApproval {
		return &state.PendingApproval{Req: agent.ApprovalRequest{ID: id, SessionID: sid}}
	}
	a1, b1, other, a2, bare := req("a1", "cat"), req("b1", "fox"), req("o1", "main"), req("a2", "cat"), req("x", "")
	all := []*state.PendingApproval{a1, b1, other, nil, a2, bare}
	ids := []string{"cat", "fox"}
	if got := sessionRequestsOf(all, ids, ""); !slices.Equal(got, []*state.PendingApproval{a1, b1, a2}) {
		t.Fatalf("应只挑这组会话的请求并保持到达先后：%v", got)
	}
	if got := sessionRequestsOf(all, ids, "fox"); !slices.Equal(got, []*state.PendingApproval{b1, a1, a2}) {
		t.Fatalf("用户点过的那位应排最前，其余保持先后：%v", got)
	}
	if got := sessionRequestsOf(all, nil, "fox"); len(got) != 0 {
		t.Fatalf("没有会话时不挑任何请求：%v", got)
	}
}
