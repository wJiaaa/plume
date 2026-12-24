// role_policy_disk.go 把协作子会话的角色策略（附加提示词与工具边界）落盘到数据目录，重启或重新挂载运行时后按会话恢复。
// 落盘副本只在单一后台串行队列里按提交先后套用增量再整份写入，所以不加锁，也不会出现旧快照覆盖新快照。
package collab

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/storage/actor"
	"plume/internal/infra/storage/jsonstore"
)

const (
	rolePolicyFileVersion = 2
	rolePolicyPruneLookup = 2 * time.Second
)

// rolePolicyFile 是 <dataDir>/collab/role-policies.json 的落盘格式，按会话 ID 索引。
type rolePolicyFile struct {
	Version  int                         `json:"version"`
	Policies map[string]rolePolicyRecord `json:"policies"`
}

// rolePolicyRecord 为单轨角色策略持久化记录，以三态 *[]string 无损编码 ToolAllowlist
// （nil 未限制、&[]string{} 禁用全部工具、&[...] 严格白名单），并完整落盘 RoleDecl 全部声明字段。
type rolePolicyRecord struct {
	Role               string    `json:"role,omitempty"`
	PluginID           string    `json:"pluginId,omitempty"`
	Origin             string    `json:"origin,omitempty"`
	Duty               string    `json:"duty,omitempty"`
	PersonaPolicy      string    `json:"personaPolicy,omitempty"`
	ReadOnly           bool      `json:"readOnly,omitempty"`
	PermissionCeiling  string    `json:"permissionCeiling,omitempty"`
	MemoryAccess       string    `json:"memoryAccess,omitempty"`
	Interactions       []string  `json:"interactions,omitempty"`
	ToolAllowlist      *[]string `json:"toolAllowlist,omitempty"`
	ToolDenylist       []string  `json:"toolDenylist,omitempty"`
	SystemPromptAppend string    `json:"systemPromptAppend,omitempty"`
}

func cloneStringSlicePtr(src *[]string) *[]string {
	if src == nil {
		return nil
	}
	cp := make([]string, len(*src))
	copy(cp, *src)
	return &cp
}

func rolePolicyRecordOf(p storedRolePolicy) rolePolicyRecord {
	return rolePolicyRecord{
		Role:               p.Role,
		PluginID:           p.PluginID,
		Origin:             p.Origin,
		Duty:               p.Duty,
		PersonaPolicy:      p.PersonaPolicy,
		ReadOnly:           p.ReadOnly,
		PermissionCeiling:  p.PermissionCeiling,
		MemoryAccess:       p.MemoryAccess,
		Interactions:       slices.Clone(p.Interactions),
		ToolAllowlist:      cloneStringSlicePtr(p.AllowTools),
		ToolDenylist:       slices.Clone(p.DenyTools),
		SystemPromptAppend: p.SystemPromptAppend,
	}
}

func (r rolePolicyRecord) stored(sessionID string) storedRolePolicy {
	return storedRolePolicy{
		SessionID:          sessionID,
		Role:               r.Role,
		PluginID:           r.PluginID,
		Origin:             r.Origin,
		Duty:               r.Duty,
		PersonaPolicy:      r.PersonaPolicy,
		ReadOnly:           r.ReadOnly,
		PermissionCeiling:  r.PermissionCeiling,
		MemoryAccess:       r.MemoryAccess,
		Interactions:       slices.Clone(r.Interactions),
		AllowTools:         cloneStringSlicePtr(r.ToolAllowlist),
		DenyTools:          slices.Clone(r.ToolDenylist),
		SystemPromptAppend: r.SystemPromptAppend,
	}
}

// collabDataDir 按「显式配置、App、Runtime」的顺序取协作域的数据目录。
func collabDataDir(explicit string, app *state.App, rt *state.Runtime) string {
	if dir := strings.TrimSpace(explicit); dir != "" {
		return dir
	}
	if app != nil {
		if dir := strings.TrimSpace(app.DataDir); dir != "" {
			return dir
		}
	}
	if rt != nil && rt.Data != nil {
		return strings.TrimSpace(rt.Data.DataDir)
	}
	return ""
}

// rolePolicyPath 返回角色策略文件路径；dataDir 为空时返回空串，策略只存内存。
func rolePolicyPath(dataDir string) string {
	if dir := strings.TrimSpace(dataDir); dir != "" {
		return filepath.Join(dir, "collab", "role-policies.json")
	}
	return ""
}

// rolePolicyDisk 持有落盘副本 saved；saved 只在 queue 的任务里读写。
type rolePolicyDisk struct {
	file  *jsonstore.Store[rolePolicyFile]
	queue *actor.SerialQueue
	saved map[string]rolePolicyRecord
}

// openRolePolicyDisk 读入已保存的策略。文件损坏时原文件已另存备份，从空表开始；
// 其他读盘错误时放弃落盘，避免用不完整的内容覆盖读不到的旧文件。
func openRolePolicyDisk(path string) *rolePolicyDisk {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	file := jsonstore.New(jsonstore.Options[rolePolicyFile]{Path: path, BackupCorrupt: true, Indent: true})
	loaded, err := file.Load()
	if err != nil {
		logCollabErr("load role policies", path, err)
		if !errors.Is(err, jsonstore.ErrCorruptData) {
			return nil
		}
	}
	saved := loaded.Policies
	if saved == nil {
		saved = map[string]rolePolicyRecord{}
	}
	delete(saved, "")
	return &rolePolicyDisk{file: file, queue: actor.NewSerialQueue(), saved: saved}
}

// update 把一次增量排进写盘队列；mutate 返回 true 时把落盘副本整份写回文件。
func (d *rolePolicyDisk) update(mutate func(saved map[string]rolePolicyRecord) bool) {
	if d == nil {
		return
	}
	d.queue.Submit(func() {
		if !mutate(d.saved) {
			return
		}
		if err := d.file.Save(rolePolicyFile{Version: rolePolicyFileVersion, Policies: d.saved}); err != nil {
			logCollabErr("save role policies", d.file.Path(), err)
		}
	})
}

// snapshot 等队列里此前的增量全部套用后，返回落盘副本的拷贝；队列已关闭时返回 nil。
func (d *rolePolicyDisk) snapshot() map[string]rolePolicyRecord {
	if d == nil {
		return nil
	}
	var out map[string]rolePolicyRecord
	if !d.queue.Submit(func() { out = maps.Clone(d.saved) }) {
		return nil
	}
	d.queue.Flush()
	return out
}

func (d *rolePolicyDisk) close() {
	if d != nil {
		d.queue.Close()
	}
}

// Restore 把已落盘的策略载入内存，内存里已有的同会话策略更新，保留不覆盖；
// 再在后台剔除会话库里已不存在的会话的策略，查库出错的保留，不误删。
func (s *RolePolicyStore) Restore(store *session.Store) {
	if s == nil || s.disk == nil {
		return
	}
	for sid, rec := range s.disk.snapshot() {
		s.policies.LoadOrStore(sid, rec.stored(sid))
	}
	if store == nil {
		return
	}
	s.disk.update(func(saved map[string]rolePolicyRecord) bool {
		changed := false
		for sid := range saved {
			if !rolePolicySessionGone(store, sid) {
				continue
			}
			delete(saved, sid)
			s.policies.Delete(sid)
			changed = true
		}
		return changed
	})
}

// Close 等在途的落盘写完并停止写盘队列，之后的变更只留在内存；可重复调用。
func (s *RolePolicyStore) Close() {
	if s != nil {
		s.disk.close()
	}
}

func rolePolicySessionGone(store *session.Store, sessionID string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), rolePolicyPruneLookup)
	defer cancel()
	_, err := store.Get(ctx, sessionID)
	return errors.Is(err, session.ErrSessionNotFound)
}
