// permission_rejudge_test.go 验证一轮进行中切档：工具调用跟上新档位，审批卡挂着时切档交回重判，
// 不会自己重判的发起方由审批闸门按新档位与值守态兜底。
package agent

import (
	"context"
	"errors"
	"testing"

	"plume/internal/core/workspace/approval"
)

// liveSwitch 模拟用户中途切档的实时来源：to 写入后切档次数加一。
type liveSwitch struct {
	res approval.PermissionResolution
	rev uint64
}

func (l *liveSwitch) to(mode PermissionMode, att Attendance) {
	l.res = approval.PermissionResolution{
		Mode:       mode,
		Attendance: att,
		MaxGrant:   approval.GrantAlways,
	}
	l.rev++
}

func (l *liveSwitch) source(string) (approval.PermissionResolution, uint64) {
	return l.res, l.rev
}

func TestSyncPermissionFollowsOnlyNewSwitches(t *testing.T) {
	live := &liveSwitch{}
	tc := &ToolContext{Permission: PermissionAsk}
	tc.SetLivePermission(live.source)

	if tc.SyncPermission() || tc.Permission != PermissionAsk {
		t.Fatalf("没切过档时不应改档位，got %q", tc.Permission)
	}
	live.to(PermissionBypass, approval.AttendanceInteractive)
	if !tc.SyncPermission() || tc.Permission != PermissionBypass {
		t.Fatalf("切到完全访问后应跟上，got %q", tc.Permission)
	}
	// 计划批准在轮内把档位提到帮我批准；用户没再切档，就不能被实时来源改回去。
	tc.Permission = PermissionAuto
	if tc.SyncPermission() || tc.Permission != PermissionAuto {
		t.Fatalf("没有新的切档时不应覆盖轮内提上去的档位，got %q", tc.Permission)
	}
	live.to(PermissionAsk, approval.AttendanceInteractive)
	if !tc.SyncPermission() || tc.Permission != PermissionAsk {
		t.Fatalf("切回请求批准后应跟上，got %q", tc.Permission)
	}
}

// rejudgeOnFirstCard 让第一次出卡时用户切到 to 并把卡交回重判；之后再出卡就记一张并拒绝。
func rejudgeOnFirstCard(tc *ToolContext, live *liveSwitch, to PermissionMode, att Attendance) *int {
	cards := new(int)
	tc.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		*cards++
		if *cards == 1 {
			live.to(to, att)
			return ApprovalDecision{Verdict: VerdictRejudge}, nil
		}
		return ApprovalDecision{Verdict: VerdictDeny}, nil
	})
	return cards
}

func TestApproveRejudgeHandsBackToRejudgingCaller(t *testing.T) {
	live := &liveSwitch{}
	tc := &ToolContext{SessionID: "sess-rejudge", Permission: PermissionAsk}
	tc.SetLivePermission(live.source)
	cards := rejudgeOnFirstCard(tc, live, PermissionBypass, approval.AttendanceInteractive)

	dec, err := tc.Approve(context.Background(), ApprovalRequest{ToolName: "bash", Rejudge: true})
	if dec.Approved() || !errors.Is(err, ErrPermissionChanged) {
		t.Fatalf("会自己重判的发起方应收到 ErrPermissionChanged，got dec=%+v err=%v", dec, err)
	}
	if tc.Permission != PermissionBypass || *cards != 1 {
		t.Fatalf("交回前应已换成新档位且只出过一张卡，got %q cards=%d", tc.Permission, *cards)
	}
}

func TestApproveRejudgeFallsBackToNewMode(t *testing.T) {
	cases := []struct {
		name       string
		to         PermissionMode
		att        Attendance
		wantOK     bool
		wantSource ApprovalSource
		wantCards  int
	}{
		{name: "完全访问直接放行", to: PermissionBypass, att: approval.AttendanceInteractive, wantOK: true, wantSource: SourceBypass, wantCards: 1},
		{name: "无人值守帮我批准自动拦截", to: PermissionAuto, att: approval.AttendanceUnattended, wantOK: false, wantSource: SourceAutoBlocked, wantCards: 1},
		{name: "交互式帮我批准重新出卡", to: PermissionAuto, att: approval.AttendanceInteractive, wantOK: false, wantSource: SourceHuman, wantCards: 2},
		{name: "仍是请求批准就重新出卡", to: PermissionAsk, att: approval.AttendanceInteractive, wantOK: false, wantSource: SourceHuman, wantCards: 2},
	}
	for _, c := range cases {
		live := &liveSwitch{}
		tc := &ToolContext{SessionID: "sess-fallback", Permission: PermissionAsk, Attendance: approval.AttendanceInteractive}
		tc.SetLivePermission(live.source)
		cards := rejudgeOnFirstCard(tc, live, c.to, c.att)

		dec, err := tc.Approve(context.Background(), ApprovalRequest{ToolName: "plugin.exec", Reason: "插件要跑命令"})
		if err != nil || dec.Approved() != c.wantOK || dec.Source != c.wantSource || *cards != c.wantCards {
			t.Fatalf("[%s] got dec=%+v err=%v cards=%d", c.name, dec, err, *cards)
		}
		if tc.Permission != PermissionAsk {
			t.Fatalf("[%s] 兜底只按新档位判，不改调用方共享的档位，got %q", c.name, tc.Permission)
		}
	}
}
