package state

import "testing"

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
}
