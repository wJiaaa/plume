package state

import (
	"fmt"
	"sync"
	"testing"

	"plume/internal/core/agent/delivery"
)

func TestApprovalClaimsRefCountIdempotentHandoffAndCleanup(t *testing.T) {
	claims := NewApprovalClaims()

	if claims.IsClaimed("s1") || claims.Owner("s1") != "" || claims.RefCount("s1") != 0 {
		t.Fatal("初始状态不应存在认领")
	}

	// 同一会话叠加认领（如切换面板标签：新标签先 Claim，旧标签再释放），引用计数防闪烁。
	rel1 := claims.Claim("s1", "panel:tab-1")
	if !claims.IsClaimed("s1") || claims.Owner("s1") != "panel:tab-1" || claims.RefCount("s1") != 1 {
		t.Fatalf("首次认领状态异常：claimed=%v owner=%q ref=%d", claims.IsClaimed("s1"), claims.Owner("s1"), claims.RefCount("s1"))
	}

	rel2 := claims.Claim("s1", "panel:tab-2")
	if !claims.IsClaimed("s1") || claims.Owner("s1") != "panel:tab-2" || claims.RefCount("s1") != 2 {
		t.Fatalf("叠加认领状态异常：claimed=%v owner=%q ref=%d", claims.IsClaimed("s1"), claims.Owner("s1"), claims.RefCount("s1"))
	}

	// 旧标签释放且重复调用多次（幂等）：绝不能把新标签的认领误减掉。
	rel1()
	rel1()
	rel1()
	if !claims.IsClaimed("s1") || claims.Owner("s1") != "panel:tab-2" || claims.RefCount("s1") != 1 {
		t.Fatalf("旧标签重复释放不得影响新标签认领：claimed=%v owner=%q ref=%d", claims.IsClaimed("s1"), claims.Owner("s1"), claims.RefCount("s1"))
	}

	// 新标签释放后引用归零。
	rel2()
	rel2()
	if claims.IsClaimed("s1") || claims.Owner("s1") != "" || claims.RefCount("s1") != 0 {
		t.Fatalf("全部释放后应解除认领：claimed=%v owner=%q ref=%d", claims.IsClaimed("s1"), claims.Owner("s1"), claims.RefCount("s1"))
	}

	// ReleaseOwner 跨会话释放，且旧 release 闭包不得误伤后续同 owner 的新认领（无 ABA 缺陷）。
	staleRel := claims.Claim("s2", "panel:side")
	_ = claims.Claim("s3", "panel:side")
	keepRel := claims.Claim("s3", "panel:other")
	claims.ReleaseOwner("panel:side")
	if claims.IsClaimed("s2") {
		t.Fatal("ReleaseOwner 应清空 s2 上 panel:side 的认领")
	}
	if !claims.IsClaimed("s3") || claims.Owner("s3") != "panel:other" {
		t.Fatalf("ReleaseOwner 不得影响 s3 上其他认领者：claimed=%v owner=%q", claims.IsClaimed("s3"), claims.Owner("s3"))
	}
	freshRel := claims.Claim("s2", "panel:side")
	staleRel() // 旧闭包再次调用不得释放 freshRel
	if !claims.IsClaimed("s2") || claims.RefCount("s2") != 1 {
		t.Fatalf("过期的 release 闭包不得释放新认领：claimed=%v ref=%d", claims.IsClaimed("s2"), claims.RefCount("s2"))
	}
	freshRel()
	keepRel()

	// ForgetSession 清空目标会话全部认领。
	_ = claims.Claim("s4", "o1")
	_ = claims.Claim("s4", "o2")
	claims.ForgetSession("s4")
	if claims.IsClaimed("s4") || claims.RefCount("s4") != 0 {
		t.Fatalf("ForgetSession 应清空 s4 全部认领：claimed=%v ref=%d", claims.IsClaimed("s4"), claims.RefCount("s4"))
	}

	// nil 安全检查。
	var nilClaims *ApprovalClaims
	if nilClaims.IsClaimed("x") || nilClaims.Owner("x") != "" || nilClaims.RefCount("x") != 0 {
		t.Fatal("nil ApprovalClaims 读取应安全返回零值")
	}
	nilClaims.Claim("x", "o")()
	nilClaims.ReleaseOwner("o")
	nilClaims.ForgetSession("x")
}

func TestApprovalClaimsConcurrentRace(t *testing.T) {
	claims := NewApprovalClaims()
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			owner := fmt.Sprintf("owner-%d", id%4)
			for i := 0; i < 40; i++ {
				sid := fmt.Sprintf("sess-%d", i%5)
				rel := claims.Claim(sid, owner)
				_ = claims.IsClaimed(sid)
				_ = claims.Owner(sid)
				_ = claims.RefCount(sid)
				rel()
				rel()
				if i%10 == 0 {
					claims.ReleaseOwner(owner)
				}
				if i%13 == 0 {
					claims.ForgetSession(sid)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestAgentRuntimeEnsureCollabRuntime(t *testing.T) {
	var rt AgentRuntimeState
	rt.EnsureCollabRuntime()
	if rt.ApprovalClaims == nil || rt.CollabHub == nil || rt.TurnCauses == nil ||
		rt.LetterLedger == nil || rt.SpawnedReports == nil || rt.ChildTasks == nil ||
		rt.PeerPacer == nil || rt.Waiters == nil {
		t.Fatal("EnsureCollabRuntime 应完整初始化全部协作运行时句柄")
	}
	defer rt.CollabHub.Close()

	// 再次调用应幂等保留既有实例。
	prevClaims := rt.ApprovalClaims
	prevHub := rt.CollabHub
	rt.EnsureCollabRuntime()
	if rt.ApprovalClaims != prevClaims || rt.CollabHub != prevHub {
		t.Fatal("EnsureCollabRuntime 重复调用不得覆盖既有实例")
	}

	// 默认 Waiters 对接 ChildTasks，可查询挂起子任务摘要。
	rt.ChildTasks.Enqueue(delivery.ChildTask{ID: "ct-1", ParentID: "p1", ChildID: "c1", Title: "代码检索"})
	if cnt, sum := rt.Waiters.PendingSummary("p1"); cnt != 1 || sum != "代码检索" {
		t.Fatalf("默认 Waiters 应透传 ChildTasks 挂起摘要：cnt=%d sum=%q", cnt, sum)
	}
}
