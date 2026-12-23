package sessions

import (
	"fmt"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/session"
)

// BenchmarkSidebarSessionRollup200 测量 200 个会话（含隐藏子会话）下刷新 60 个可见侧栏行状态聚合的耗时。
func BenchmarkSidebarSessionRollup200(b *testing.B) {
	app := &state.App{Views: map[string]*state.SessionView{}}
	list := make([]session.Summary, 0, 200)
	roots := make([]string, 0, 60)
	for i := range 60 {
		id := fmt.Sprintf("root-%03d", i)
		roots = append(roots, id)
		list = append(list, session.Summary{ID: id, Title: id, UpdatedAt: int64(1000 + i)})
	}
	for i := range 140 {
		parent := roots[i%len(roots)]
		id := fmt.Sprintf("child-%03d", i)
		list = append(list, session.Summary{
			ID:              id,
			Title:           id,
			ParentSessionID: parent,
			Owner:           "plume.subagent",
			UpdatedAt:       int64(2000 + i),
		})
	}
	app.ReplaceSessionList(list)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, rid := range roots {
			_ = SessionStatusRollup(app, nil, rid)
		}
	}
}
