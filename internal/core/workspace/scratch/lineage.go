// lineage.go 计算存活会话间的同脉无向连通分量，用于多会话共享临时区写边界判定。
package scratch

import (
	"sort"
	"strings"
)

// SessionLink 描述单个存活会话及其血缘来源字段（同时支持 ParentSessionID、ForkedFrom、SpawnedFrom 与 SpawnedFromMeta.SessionID）。
type SessionLink struct {
	ID                string
	ParentSessionID   string
	ParentID          string
	ForkedFrom        string
	SpawnedFrom       string
	SpawnedFromMetaID string
}

// LineageIDs 基于当前存活会话集合构造无向连通图，沿 ParentSessionID/ParentID/ForkedFrom/SpawnedFrom/SpawnedFromMetaID
// 做双向 BFS 返回与 sessionID 同脉的全部会话 ID。
// 仅当边的两端均位于存活集合 sessions 中时才连边；任一中间来源被删除后谱系自动断连。
// 返回切片将 sessionID 置于首位，其余同脉 ID 按字典序排列。
func LineageIDs(sessions []SessionLink, sessionID string) []string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	alive := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		if id := strings.TrimSpace(s.ID); id != "" {
			alive[id] = true
		}
	}
	if !alive[sessionID] {
		return []string{sessionID}
	}

	adj := make(map[string][]string, len(sessions))
	addEdge := func(u, v string) {
		u = strings.TrimSpace(u)
		v = strings.TrimSpace(v)
		if u == "" || v == "" || u == v || !alive[u] || !alive[v] {
			return
		}
		adj[u] = append(adj[u], v)
		adj[v] = append(adj[v], u)
	}
	for _, s := range sessions {
		id := strings.TrimSpace(s.ID)
		if id == "" {
			continue
		}
		addEdge(id, s.ParentSessionID)
		addEdge(id, s.ParentID)
		addEdge(id, s.ForkedFrom)
		addEdge(id, s.SpawnedFrom)
		addEdge(id, s.SpawnedFromMetaID)
	}

	visited := map[string]bool{sessionID: true}
	queue := []string{sessionID}
	others := make([]string, 0, len(adj))
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range adj[cur] {
			if visited[next] {
				continue
			}
			visited[next] = true
			queue = append(queue, next)
			others = append(others, next)
		}
	}
	sort.Strings(others)
	result := make([]string, 0, 1+len(others))
	result = append(result, sessionID)
	result = append(result, others...)
	return result
}

// LineageDirs 返回与 sessionID 同脉的全部会话临时区根目录路径。
func LineageDirs(mgr *Manager, sessions []SessionLink, sessionID string) ([]string, error) {
	if mgr == nil {
		return nil, ErrInvalidPath
	}
	if _, err := mgr.SessionDir(sessionID); err != nil {
		return nil, err
	}
	ids := LineageIDs(sessions, sessionID)
	dirs := make([]string, 0, len(ids))
	for _, id := range ids {
		dir, err := mgr.SessionDir(id)
		if err != nil {
			if id == sessionID {
				return nil, err
			}
			continue
		}
		dirs = append(dirs, dir)
	}
	return dirs, nil
}
