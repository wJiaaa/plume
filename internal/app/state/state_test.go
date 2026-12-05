package state

import (
	"testing"

	"plume/internal/app/state/kit/pane"
)

func TestDefaultPreferencesAndCaches(t *testing.T) {
	def := DefaultPreferences()
	if def.ResolvedThinkingEffort() != "" {
		t.Fatalf("未设置 ThinkingEffort 时应返回空串，实际 %q", def.ResolvedThinkingEffort())
	}
	if def.ResolvedProjectSortMode() != "created" {
		t.Fatalf("默认项目排序应为 created，实际 %q", def.ResolvedProjectSortMode())
	}
	var a App
	ws := a.WorkspaceCacheEntryFor("/tmp/demo")
	if ws == nil || a.WorkspaceCacheEntryFor("/tmp/demo") != ws {
		t.Fatal("WorkspaceCacheEntryFor 应稳定复用目录条目")
	}
	su := a.SessionUIEntryFor("s1")
	if su == nil || a.SessionUIEntryFor("s1") != su {
		t.Fatal("SessionUIEntryFor 应稳定复用会话条目")
	}

	// 单屏模式下 EnsurePanes / ActivePane 应与 CurrentID 保持同步。
	a.CurrentID = "s1"
	if p := a.ActivePane(); p == nil || p.ID != pane.PrimaryID || p.SessionID != "s1" {
		t.Fatalf("单屏模式下 ActivePane 应同步 CurrentID：got=%+v", p)
	}
	a.CurrentID = "s2"
	if a.ActiveSessionID() != "s2" || a.Pane(pane.PrimaryID).SessionID != "s2" {
		t.Fatalf("单屏切换 CurrentID 后 Primary 应实时同步：got=%q", a.ActiveSessionID())
	}

	// 双分屏开启后各窗格独立持有各自 SessionID，不被 CurrentID 覆盖。
	if sec, ok := a.EnsurePanes().OpenSecondary("s3"); !ok || sec.SessionID != "s3" {
		t.Fatalf("开启副窗格失败：ok=%v sec=%+v", ok, sec)
	}
	if a.ActiveSessionID() != "s3" || a.Pane(pane.PrimaryID).SessionID != "s2" || a.Pane(pane.SecondaryID).SessionID != "s3" {
		t.Fatalf("双分屏会话归属异常：active=%q primary=%q secondary=%q", a.ActiveSessionID(), a.Pane(pane.PrimaryID).SessionID, a.Pane(pane.SecondaryID).SessionID)
	}
}
