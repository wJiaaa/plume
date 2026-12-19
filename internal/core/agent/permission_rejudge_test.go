// permission_rejudge_test.go 验证一轮进行中切档：工具调用跟上新档位，审批卡挂着时切档交回重判，
// 不会自己重判的发起方由审批闸门按新档位兜底。
package agent

import (
	"context"
	"errors"
	"testing"
)

// liveSwitch 模拟用户中途切档的实时来源：to 写入后切档次数加一。
type liveSwitch struct {
	mode PermissionMode
	rev  uint64
}

func (l *liveSwitch) to(mode PermissionMode) {
	l.mode, l.rev = mode, l.rev+1
}

func (l *liveSwitch) source(string) (PermissionMode, uint64) {
	return l.mode, l.rev
}

func TestSyncPermissionFollowsOnlyNewSwitches(t *testing.T) {
	live := &liveSwitch{}
	tc := &ToolContext{Permission: PermissionAsk}
	tc.SetLivePermission(live.source)

	if tc.SyncPermission() || tc.Permission != PermissionAsk {
		t.Fatalf("没切过档时不应改档位，got %q", tc.Permission)
	}
	live.to(PermissionFull)
	if !tc.SyncPermission() || tc.Permission != PermissionFull {
		t.Fatalf("切到完全访问后应跟上，got %q", tc.Permission)
	}
	// 计划批准在轮内把档位提到帮我批准；用户没再切档，就不能被实时来源改回去。
	tc.Permission = PermissionAuto
	if tc.SyncPermission() || tc.Permission != PermissionAuto {
		t.Fatalf("没有新的切档时不应覆盖轮内提上去的档位，got %q", tc.Permission)
	}
	live.to(PermissionAsk)
	if !tc.SyncPermission() || tc.Permission != PermissionAsk {
		t.Fatalf("切回请求批准后应跟上，got %q", tc.Permission)
	}
}

// rejudgeOnFirstCard 让第一次出卡时用户切到 to 并把卡交回重判；之后再出卡就记一张并拒绝。
func rejudgeOnFirstCard(tc *ToolContext, live *liveSwitch, to PermissionMode) *int {
	cards := new(int)
	tc.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		*cards++
		if *cards == 1 {
			live.to(to)
			return DecisionRejudge, nil
		}
		return DecisionDeny, nil
	})
	return cards
}

func TestApproveRejudgeHandsBackToRejudgingCaller(t *testing.T) {
	live := &liveSwitch{}
	tc := &ToolContext{SessionID: "sess-rejudge", Permission: PermissionAsk}
	tc.SetLivePermission(live.source)
	cards := rejudgeOnFirstCard(tc, live, PermissionFull)

	ok, err := tc.Approve(context.Background(), ApprovalRequest{ToolName: "bash", Rejudge: true})
	if ok || !errors.Is(err, ErrPermissionChanged) {
		t.Fatalf("会自己重判的发起方应收到 ErrPermissionChanged，got ok=%v err=%v", ok, err)
	}
	if tc.Permission != PermissionFull || *cards != 1 {
		t.Fatalf("交回前应已换成新档位且只出过一张卡，got %q cards=%d", tc.Permission, *cards)
	}
}

func TestApproveRejudgeFallsBackToNewMode(t *testing.T) {
	cases := []struct {
		name      string
		to        PermissionMode
		wantOK    bool
		wantCards int
		blocked   bool
	}{
		{name: "完全访问直接放行", to: PermissionFull, wantOK: true, wantCards: 1},
		{name: "帮我批准拦下并写明原因", to: PermissionAuto, wantCards: 1, blocked: true},
		{name: "仍是请求批准就重新出卡", to: PermissionAsk, wantCards: 2},
	}
	for _, c := range cases {
		live := &liveSwitch{}
		tc := &ToolContext{SessionID: "sess-fallback", Permission: PermissionAsk, autoBlocked: &autoBlockNote{}}
		tc.SetLivePermission(live.source)
		cards := rejudgeOnFirstCard(tc, live, c.to)

		ok, err := tc.Approve(context.Background(), ApprovalRequest{ToolName: "plugin.exec", Reason: "插件要跑命令"})
		if err != nil || ok != c.wantOK || *cards != c.wantCards {
			t.Fatalf("[%s] got ok=%v err=%v cards=%d", c.name, ok, err, *cards)
		}
		if _, blocked := tc.takeAutoBlocked(); blocked != c.blocked {
			t.Fatalf("[%s] 拦下标记 got %v", c.name, blocked)
		}
		if tc.Permission != PermissionAsk {
			t.Fatalf("[%s] 兜底只按新档位判，不改调用方共享的档位，got %q", c.name, tc.Permission)
		}
	}
}
