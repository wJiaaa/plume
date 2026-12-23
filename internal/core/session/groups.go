// groups.go 定义侧栏纯逻辑会话分组模型、session_groups.json 原子持久化读写与会话归属写库原语。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/infra/locales"
	"plume/internal/infra/storage/jsonstore"
	"plume/internal/infra/storage/sqlitedb"
)

// Group 描述侧栏会话列表中的一个纯逻辑分组（不绑定本地磁盘目录，不影响会话 CWD 与项目权限）。
type Group struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	SessionOrder []string `json:"sessionOrder,omitempty"`
	// SortMode 为空表示默认按最近更新排序，为 "manual" 表示已切为手动拖拽排序。
	SortMode  string `json:"sortMode,omitempty"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type groupsFile struct {
	Groups []Group `json:"groups"`
}

func groupsFilePath(dataDir string) string {
	return filepath.Join(dataDir, "session_groups.json")
}

// NewGroup 创建一个新的逻辑会话分组并校验非空名称。
func NewGroup(name string) (Group, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return Group{}, errors.New(locales.SessionGroupErrEmptyName())
	}
	now := time.Now().UnixMilli()
	return Group{
		ID:        newID(),
		Name:      trimmed,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// LoadGroups 读取 dataDir/session_groups.json；文件不存在时返回空列表。
func LoadGroups(dataDir string) ([]Group, error) {
	raw, err := os.ReadFile(groupsFilePath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, locales.Wrap(locales.SessionGroupErrReadList(err.Error()), err)
	}
	var gf groupsFile
	if err := json.Unmarshal(raw, &gf); err != nil {
		return nil, locales.Wrap(locales.SessionGroupErrInvalidJSON(err.Error()), err)
	}
	out := make([]Group, 0, len(gf.Groups))
	seen := make(map[string]bool, len(gf.Groups))
	for _, g := range gf.Groups {
		norm := normalizeGroup(g)
		if norm.ID == "" || norm.Name == "" || seen[norm.ID] {
			continue
		}
		seen[norm.ID] = true
		out = append(out, norm)
	}
	return out, nil
}

// SaveGroups 通过统一泛型 jsonstore（0700 目录 + 0600 临时文件 fsync 原子替换）写入 dataDir/session_groups.json。
func SaveGroups(dataDir string, list []Group) error {
	clean := make([]Group, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, g := range list {
		norm := normalizeGroup(g)
		if norm.ID == "" || norm.Name == "" || seen[norm.ID] {
			continue
		}
		seen[norm.ID] = true
		clean = append(clean, norm)
	}
	store := jsonstore.New[groupsFile](jsonstore.Options[groupsFile]{
		Path:   groupsFilePath(dataDir),
		Indent: true,
	})
	return store.Save(groupsFile{Groups: clean})
}

// CloneGroups 深拷贝逻辑分组切片及其手动排序序列，供后台串行写盘隔离快照使用。
func CloneGroups(list []Group) []Group {
	if len(list) == 0 {
		return nil
	}
	out := make([]Group, len(list))
	for i, g := range list {
		cp := g
		if len(g.SessionOrder) > 0 {
			cp.SessionOrder = append([]string(nil), g.SessionOrder...)
		}
		out[i] = cp
	}
	return out
}

func normalizeGroup(g Group) Group {
	g.ID = strings.TrimSpace(g.ID)
	g.Name = strings.TrimSpace(g.Name)
	if len(g.SessionOrder) > 0 {
		seen := make(map[string]bool, len(g.SessionOrder))
		clean := make([]string, 0, len(g.SessionOrder))
		for _, id := range g.SessionOrder {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				clean = append(clean, id)
			}
		}
		g.SessionOrder = clean
	}
	if g.SortMode != "" && g.SortMode != "manual" && g.SortMode != "updated" && g.SortMode != "created" {
		g.SortMode = ""
	}
	return g
}

// SetGroup 更新会话的纯逻辑分组归属（groupID 为空表示移出分组），不修改项目、工作目录与 updatedAt。
func (s *Store) SetGroup(ctx context.Context, sessionID, groupID string) (Summary, error) {
	trimmed := strings.TrimSpace(groupID)
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.GroupID = trimmed
	})
}

// ClearGroup 在单写锁单事务内解除全部归属于 groupID 的会话分组绑定，返回实际被解除绑定的会话 ID 列表。
func (s *Store) ClearGroup(ctx context.Context, groupID string) ([]string, error) {
	gid := strings.TrimSpace(groupID)
	if gid == "" {
		return nil, nil
	}
	if s == nil || s.eng == nil {
		return nil, sqlitedb.ErrClosed
	}
	var cleared []string
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT id, summary FROM sessions WHERE json_extract(summary, '$.groupId') = ?", gid)
		if err != nil {
			return locales.Wrap(locales.SessionErrList(err.Error()), err)
		}
		if len(rows.Values) == 0 {
			return nil
		}
		stmts := make([]sqlitedb.Statement, 0, len(rows.Values))
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			id, raw := row.String(0), row.String(1)
			if id == "" || raw == "" {
				continue
			}
			sum, err := decodeSummary(id, raw)
			if err != nil {
				return err
			}
			if strings.TrimSpace(sum.GroupID) != gid {
				continue
			}
			sum.GroupID = ""
			stmt, err := updateSummaryStatement(id, sum)
			if err != nil {
				return err
			}
			stmts = append(stmts, stmt)
			cleared = append(cleared, id)
		}
		if len(stmts) == 0 {
			return nil
		}
		if _, err := rw.Transaction(ctx, stmts); err != nil {
			return locales.Wrap(locales.SessionErrUpdate(gid, err.Error()), err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return cleared, nil
}
