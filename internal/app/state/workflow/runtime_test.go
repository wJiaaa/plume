// runtime_test.go 验证 workflow.Runtime 初始化与主线程无锁单对话权限投影的草稿迁入、代际防覆写水合、回滚及清理语义。
package workflow

import (
	"testing"

	"plume/internal/core/workspace/approval"
)

func TestRuntimeEnsureInitCreatesWorkspaceDirtyTracker(t *testing.T) {
	var rt Runtime
	rt.EnsureInit()
	if rt.WorkspaceDirty == nil {
		t.Fatal("Runtime.EnsureInit 应初始化 WorkspaceDirty")
	}
	ptr := rt.WorkspaceDirty
	rt.EnsureInit()
	if rt.WorkspaceDirty != ptr {
		t.Fatal("Runtime.EnsureInit 应保持 WorkspaceDirty 幂等不覆写")
	}
}

func TestSessionPermProjectionDraftHydrateSaveAndCleanup(t *testing.T) {
	var rt Runtime

	// 1. 草稿态设置、未知值归一化、丢弃与转正迁入。
	d1 := rt.SetDraftPerm(approval.PermissionMode("full"))
	if d1.Choice != approval.PermissionAuto || d1.Rev != 1 || !d1.Hydrated || d1.Saving {
		t.Fatalf("历史 full 应归一化为 auto：%+v", d1)
	}
	rt.DiscardDraftPerm()
	if got := rt.DraftPerm(); got != (SessionPermEntry{}) {
		t.Fatalf("DiscardDraftPerm 后应彻底清零：%+v", got)
	}
	rt.SetDraftPerm(approval.PermissionBypass)
	promoted, hasExplicit := rt.PromoteDraftPerm("sess-1")
	if !hasExplicit || promoted.Choice != approval.PermissionBypass || !promoted.Hydrated || promoted.Rev == 0 {
		t.Fatalf("PromoteDraftPerm 应迁入 bypass 覆盖并标记 Hydrated：promoted=%+v hasExplicit=%v", promoted, hasExplicit)
	}
	if rt.DraftPerm() != (SessionPermEntry{}) {
		t.Fatalf("转正后草稿权限态必须清零：%+v", rt.DraftPerm())
	}
	stored, ok := rt.SessionPerm("sess-1")
	if !ok || stored != promoted {
		t.Fatalf("SessionPerm 应返回刚迁入的记录：ok=%v stored=%+v", ok, stored)
	}

	// 2. 异步水合受 Rev 保护：初始期待 Rev=0 可水合，主线程推进 Rev 后迟到水合不得覆写。
	h1, applied := rt.HydrateSessionPerm("sess-2", approval.PermissionAsk, 0)
	if !applied || h1.Choice != approval.PermissionAsk || !h1.Hydrated || h1.Rev != 0 {
		t.Fatalf("匹配代际水合应生效：applied=%v entry=%+v", applied, h1)
	}
	b1 := rt.BeginSessionPermChange("sess-2", approval.PermissionBypass, true)
	if b1.Rev != 1 || b1.Choice != approval.PermissionBypass || !b1.Saving {
		t.Fatalf("BeginSessionPermChange 应推进 Rev 并置 Saving：%+v", b1)
	}
	if cur, staleOK := rt.HydrateSessionPerm("sess-2", approval.PermissionAsk, 0); staleOK || cur.Choice != approval.PermissionBypass {
		t.Fatalf("过期异步水合绝不得覆写主线程最新选择：ok=%v cur=%+v", staleOK, cur)
	}

	// 3. 异步落盘成功/回滚均严格校验 Rev，防过期写回污染最新态。
	if _, ok := rt.CompleteSessionPermSave("sess-2", 999); ok {
		t.Fatal("不匹配代际的 CompleteSessionPermSave 不应生效")
	}
	doneEntry, ok := rt.CompleteSessionPermSave("sess-2", b1.Rev)
	if !ok || doneEntry.Saving || doneEntry.Choice != approval.PermissionBypass {
		t.Fatalf("匹配代际的 CompleteSessionPermSave 应清除 Saving：ok=%v entry=%+v", ok, doneEntry)
	}

	b2 := rt.BeginSessionPermChange("sess-2", approval.PermissionAsk, true)
	b3 := rt.BeginSessionPermChange("sess-2", "", true)
	if _, ok := rt.RollbackSessionPermSave("sess-2", b2.Rev, approval.PermissionBypass); ok {
		t.Fatal("过期写失败回滚不得覆写更新代际 b3")
	}
	rb, ok := rt.RollbackSessionPermSave("sess-2", b3.Rev, approval.PermissionBypass)
	if !ok || rb.Saving || rb.Choice != approval.PermissionBypass {
		t.Fatalf("匹配最新代际的回滚应恢复 fallback 并清除 Saving：ok=%v rb=%+v", ok, rb)
	}

	// 4. ClearSessionPerm 与 CleanupSession 均清理内存投影。
	rt.ClearSessionPerm("sess-1")
	if _, ok := rt.SessionPerm("sess-1"); ok {
		t.Fatal("ClearSessionPerm 后不应残留 sess-1")
	}
	rt.CleanupSession("sess-2", "")
	if _, ok := rt.SessionPerm("sess-2"); ok {
		t.Fatal("CleanupSession 后不应残留 sess-2")
	}
}

func TestSessionPermUpgradeDefersChoiceUntilPersisted(t *testing.T) {
	var rt Runtime
	rt.HydrateSessionPerm("sess-up", approval.PermissionAsk, 0)

	// 升权落盘期间 Choice 必须维持原已落盘档位 ask，仅在 PendingChoice 记录目标档位 bypass。
	up := rt.BeginSessionPermUpgrade("sess-up", approval.PermissionBypass)
	if up.Choice != approval.PermissionAsk || !up.HasPending || up.PendingChoice != approval.PermissionBypass || !up.Saving {
		t.Fatalf("升权写盘完成前不得提前放大 Choice：%+v", up)
	}
	if cur, ok := rt.SessionPerm("sess-up"); !ok || cur.Choice != approval.PermissionAsk {
		t.Fatalf("SessionPerm 读取应保持已确认的 ask：ok=%v cur=%+v", ok, cur)
	}

	// 落盘成功后晋升 PendingChoice -> Choice 并清除挂起标记。
	done, ok := rt.CompleteSessionPermSave("sess-up", up.Rev)
	if !ok || done.Choice != approval.PermissionBypass || done.HasPending || done.PendingChoice != "" || done.Saving {
		t.Fatalf("落盘成功后应晋升为 bypass 并清空挂起态：ok=%v done=%+v", ok, done)
	}

	// 写盘失败回滚时清理 PendingChoice 并维持 fallback。
	rt.BeginSessionPermChange("sess-up", approval.PermissionAsk, false)
	upFail := rt.BeginSessionPermUpgrade("sess-up", approval.PermissionAuto)
	rb, ok := rt.RollbackSessionPermSave("sess-up", upFail.Rev, approval.PermissionAsk)
	if !ok || rb.Choice != approval.PermissionAsk || rb.HasPending || rb.PendingChoice != "" || rb.Saving {
		t.Fatalf("升权写盘失败回滚后应保持 ask 且无挂起残留：ok=%v rb=%+v", ok, rb)
	}
}
