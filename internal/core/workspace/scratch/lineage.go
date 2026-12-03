// lineage.go 计算存活会话间的同脉无向连通分量，用于多会话共享临时区写边界判定。
package scratch

import "sort"

// SessionLink 描述单个存活会话及其血缘来源字段。
type SessionLink struct {
	ID          string
	ParentID    string
	ForkedFrom  string
	SpawnedFrom string
}

// LineageIDs 基于当前存活会话集合构造无向连通图，返回与 sessionID 同脉的全部会话 ID。
// 仅当边的两端均位于存活集合 sessions 中时才连边；任一中间来源被删除后谱系自动断连。
// 返回切片将 sessionID 置于首位，其余同脉 ID 按字典序排列。
func LineageIDs(sessions []SessionLink, sessionID string) []string {
	if sessionID == "" {
		return nil
	}
	alive := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		if s.ID != "" {
			alive[s.ID] = true
		}
	}
	if !alive[sessionID] {
		return []string{sessionID}
	}

	adj := make(map[string][]string, len(sessions))
	addEdge := func(u, v string) {
		if u == "" || v == "" || u == v || !alive[u] || !alive[v] {
			return
		}
		adj[u] = append(adj[u], v)
		adj[v] = append(adj[v], u)
	}
	for _, s := range sessions {
		addEdge(s.ID, s.ParentID)
		addEdge(s.ID, s.ForkedFrom)
		addEdge(s.ID, s.SpawnedFrom)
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
