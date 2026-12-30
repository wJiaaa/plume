// role_store.go 实现用户级角色原子落盘存储（<DataDir>/subagent-roles.json，
// atomic.Pointer 写时复制 + actor.SerialQueue 串行写，经 atomicfile.WritePrivate 持久化，零旧 KV 迁移）。
package subagent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"plume/internal/infra/storage/actor"
	"plume/internal/infra/storage/atomicfile"
)

type rolesFileV1 struct {
	Version     int                   `json:"version"`
	CustomRoles map[string]RoleSpec   `json:"customRoles,omitempty"`
	Choices     map[string]RoleChoice `json:"choices,omitempty"`
	Disabled    map[string]bool       `json:"disabled,omitempty"`
}

type rolesSnapshot struct {
	customRoles map[string]RoleSpec
	choices     map[string]RoleChoice
	disabled    map[string]bool
	wsCache     map[string]wsCacheEntry
}

type wsCacheEntry struct {
	loadedAt time.Time
	roles    []RoleSpec
}

// RoleStore 管理用户级自定义角色、模型覆写与禁用态的原子落盘（<DataDir>/subagent-roles.json）
// 与工作区 .plume/agents/*.md 读写。内部采用 atomic.Pointer 写时复制 + actor.SerialQueue 串行写。
type RoleStore struct {
	path  string
	nowFn func() time.Time
	queue *actor.SerialQueue
	snap  atomic.Pointer[rolesSnapshot]
}

// NewRoleStore 构造并加载 <dataDir>/subagent-roles.json（dataDir 为空时为纯内存存储，零旧 KV 迁移）。
func NewRoleStore(dataDir string, nowFn func() time.Time) *RoleStore {
	if nowFn == nil {
		nowFn = time.Now
	}
	path := ""
	if dir := strings.TrimSpace(dataDir); dir != "" {
		path = filepath.Join(dir, RolesFileName)
	}
	st := &RoleStore{
		path:  path,
		nowFn: nowFn,
		queue: actor.NewSerialQueue(),
	}
	initial := &rolesSnapshot{
		customRoles: map[string]RoleSpec{},
		choices:     map[string]RoleChoice{},
		disabled:    map[string]bool{},
		wsCache:     map[string]wsCacheEntry{},
	}
	if path != "" {
		if loaded, err := loadRolesFile(path); err == nil {
			initial.customRoles = loaded.customRoles
			initial.choices = loaded.choices
			initial.disabled = loaded.disabled
		} else if !errors.Is(err, os.ErrNotExist) {
			log.Printf("subagent load roles %s warning: %v", path, err)
		}
	}
	st.snap.Store(initial)
	return st
}

// Path 返回持久化 JSON 文件的绝对路径；纯内存模式返回空串。
func (s *RoleStore) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Close 排空并停止内部串行写队列。
func (s *RoleStore) Close() {
	if s != nil && s.queue != nil {
		s.queue.Close()
	}
}

func (s *RoleStore) current() *rolesSnapshot {
	if s == nil {
		return &rolesSnapshot{}
	}
	if cur := s.snap.Load(); cur != nil {
		return cur
	}
	return &rolesSnapshot{}
}

func (s *RoleStore) mutate(fn func(next *rolesSnapshot) error, persist bool) error {
	if s == nil || s.queue == nil {
		return ErrStoreClosed
	}
	done := make(chan error, 1)
	ok := s.queue.Submit(func() {
		next := cloneRolesSnapshot(s.current())
		if err := fn(next); err != nil {
			done <- err
			return
		}
		if persist && s.path != "" {
			if err := saveRolesFile(s.path, next); err != nil {
				done <- err
				return
			}
		}
		s.snap.Store(next)
		done <- nil
	})
	if !ok {
		return ErrStoreClosed
	}
	return <-done
}

// Choices 返回全部角色模型/思考深度覆写的副本。
func (s *RoleStore) Choices() map[string]RoleChoice {
	cur := s.current()
	out := make(map[string]RoleChoice, len(cur.choices))
	for k, v := range cur.choices {
		out[k] = v
	}
	return out
}

// Disabled 返回全部已禁用角色名的副本。
func (s *RoleStore) Disabled() map[string]bool {
	cur := s.current()
	out := make(map[string]bool, len(cur.disabled))
	for k, v := range cur.disabled {
		if v {
			out[k] = true
		}
	}
	return out
}

// IsDisabled 报告指定角色名当前是否处于禁用态。
func (s *RoleStore) IsDisabled(name string) bool {
	return s.current().disabled[NormalizeRoleName(name)]
}

// EffectiveModelAndThinking 按显式入参 > 用户角色覆写 > 角色默认定义优先级解析生效模型与思考深度。
func (s *RoleStore) EffectiveModelAndThinking(role RoleSpec, explicitModel, explicitThinking string) (string, string) {
	ch := s.current().choices[role.Name]
	model := cmp.Or(strings.TrimSpace(explicitModel), strings.TrimSpace(ch.Model), strings.TrimSpace(role.Model))
	thinking := NormalizeThinking(cmp.Or(strings.TrimSpace(explicitThinking), strings.TrimSpace(ch.Thinking), strings.TrimSpace(role.Thinking)))
	return model, thinking
}

// AllRoles 按 workspace > user > builtin 优先级合并返回当前可用角色完整列表。
func (s *RoleStore) AllRoles(workspaceCWD string) []RoleSpec {
	wsRoles := s.loadWorkspaceRolesCached(workspaceCWD)
	return MergeRoles(s.current().customRoles, wsRoles)
}

// EnabledRoles 返回当前工作区下所有未禁用的生效角色列表。
func (s *RoleStore) EnabledRoles(workspaceCWD string) []RoleSpec {
	all := s.AllRoles(workspaceCWD)
	dis := s.current().disabled
	out := make([]RoleSpec, 0, len(all))
	for _, r := range all {
		if !dis[r.Name] {
			out = append(out, r)
		}
	}
	return out
}

// ResolveRole 按规范化名称查找当前生效角色（空名回落为 general）。
func (s *RoleStore) ResolveRole(workspaceCWD, rawName string) (RoleSpec, bool) {
	name := cmp.Or(NormalizeRoleName(rawName), "general")
	for _, r := range s.AllRoles(workspaceCWD) {
		if r.Name == name {
			return r, true
		}
	}
	return RoleSpec{}, false
}

// SaveUserRole 新增或更新用户级自定义角色并经 atomicfile.WritePrivate 原子落盘。
func (s *RoleStore) SaveUserRole(draft RoleDraft) (RoleSpec, error) {
	spec, err := buildUserRoleFromDraft(draft)
	if err != nil {
		return RoleSpec{}, err
	}
	var merged RoleSpec
	if err := s.mutate(func(next *rolesSnapshot) error {
		next.customRoles[spec.Name] = spec
		for _, r := range MergeRoles(next.customRoles, nil) {
			if r.Name == spec.Name {
				merged = r
				break
			}
		}
		return nil
	}, true); err != nil {
		return RoleSpec{}, err
	}
	return merged, nil
}

// DeleteUserRole 删除用户级自定义角色（或内置角色的用户自定义覆写）并原子落盘。
func (s *RoleStore) DeleteUserRole(name string) error {
	norm := NormalizeRoleName(name)
	if norm == "" {
		return fmt.Errorf("%w: role name is required", ErrInvalidArgument)
	}
	return s.mutate(func(next *rolesSnapshot) error {
		if _, ok := next.customRoles[norm]; !ok {
			return fmt.Errorf("%w: user role %q not found", ErrNotFound, norm)
		}
		delete(next.customRoles, norm)
		return nil
	}, true)
}

// SetChoice 保存或清除指定角色的模型与思考深度覆写并原子落盘。
func (s *RoleStore) SetChoice(agent, model, thinking string) error {
	norm := NormalizeRoleName(agent)
	if norm == "" {
		return fmt.Errorf("%w: agent name is required", ErrInvalidArgument)
	}
	m, th := strings.TrimSpace(model), NormalizeThinking(thinking)
	return s.mutate(func(next *rolesSnapshot) error {
		if m == "" && th == "" {
			delete(next.choices, norm)
		} else {
			next.choices[norm] = RoleChoice{Agent: norm, Model: m, Thinking: th}
		}
		return nil
	}, true)
}

// SetDisabled 切换指定角色的启用/禁用态并原子落盘。
func (s *RoleStore) SetDisabled(agent string, disabled bool) error {
	norm := NormalizeRoleName(agent)
	if norm == "" {
		return fmt.Errorf("%w: agent name is required", ErrInvalidArgument)
	}
	return s.mutate(func(next *rolesSnapshot) error {
		if disabled {
			next.disabled[norm] = true
		} else {
			delete(next.disabled, norm)
		}
		return nil
	}, true)
}

// InvalidateWorkspaceCache 清空工作区角色文件读取缓存。
func (s *RoleStore) InvalidateWorkspaceCache() {
	if s == nil {
		return
	}
	// 清缓存仅更新内存快照；队列关闭时忽略。
	_ = s.mutate(func(next *rolesSnapshot) error {
		next.wsCache = map[string]wsCacheEntry{}
		return nil
	}, false)
}

func buildUserRoleFromDraft(d RoleDraft) (RoleSpec, error) {
	name := NormalizeRoleName(d.Name)
	if name == "" {
		return RoleSpec{}, fmt.Errorf("%w: role name is required", ErrInvalidArgument)
	}
	prompt := strings.TrimSpace(d.Prompt)
	if prompt == "" {
		return RoleSpec{}, fmt.Errorf("%w: role prompt is required", ErrInvalidArgument)
	}
	clean := d.Clone()
	clean.Name = name
	clean.Label = strings.TrimSpace(clean.Label)
	clean.Description = strings.TrimSpace(clean.Description)
	clean.Color = strings.TrimSpace(clean.Color)
	clean.Avatar = strings.TrimSpace(clean.Avatar)
	clean.Tag = strings.TrimSpace(clean.Tag)
	clean.Model = strings.TrimSpace(clean.Model)
	clean.Thinking = NormalizeThinking(clean.Thinking)
	clean.YieldMode = cmp.Or(clean.YieldMode, YieldPermissive)
	clean.Prompt = prompt
	clean.ReadOnly = IsBuiltinReadOnlyRole(name) || clean.ReadOnly
	clean.AllTools = clean.AllTools && !clean.ReadOnly
	if clean.ReadOnly {
		clean.Tools = SanitizeReadOnlyTools(name, clean.Tools)
	}
	spec := RoleSpec{
		RoleDraft:          clean,
		Source:             RoleUser,
		hasToolsField:      clean.AllTools || len(clean.Tools) > 0,
		hasReadOnlyField:   true,
		hasDisallowedField: len(clean.DisallowedTools) > 0,
		hasOutputField:     len(bytes.TrimSpace(clean.OutputSchema)) > 0,
	}
	finalizeRole(&spec)
	return spec, nil
}

func loadRolesFile(path string) (*rolesSnapshot, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var disk rolesFileV1
	if err := json.Unmarshal(raw, &disk); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	out := &rolesSnapshot{
		customRoles: make(map[string]RoleSpec, len(disk.CustomRoles)),
		choices:     make(map[string]RoleChoice, len(disk.Choices)),
		disabled:    make(map[string]bool, len(disk.Disabled)),
		wsCache:     map[string]wsCacheEntry{},
	}
	for k, r := range disk.CustomRoles {
		if norm := NormalizeRoleName(cmp.Or(r.Name, k)); norm != "" {
			r.Name, r.Source = norm, RoleUser
			r.hasToolsField = r.AllTools || len(r.Tools) > 0
			r.hasReadOnlyField = true
			r.hasDisallowedField = len(r.DisallowedTools) > 0
			r.hasOutputField = r.HasOutputSchema()
			finalizeRole(&r)
			out.customRoles[norm] = r
		}
	}
	for k, ch := range disk.Choices {
		if norm := NormalizeRoleName(cmp.Or(ch.Agent, k)); norm != "" {
			ch.Agent, ch.Model, ch.Thinking = norm, strings.TrimSpace(ch.Model), NormalizeThinking(ch.Thinking)
			if ch.Model != "" || ch.Thinking != "" {
				out.choices[norm] = ch
			}
		}
	}
	for k, dis := range disk.Disabled {
		if norm := NormalizeRoleName(k); norm != "" && dis {
			out.disabled[norm] = true
		}
	}
	return out, nil
}

func saveRolesFile(path string, snap *rolesSnapshot) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rolesFileV1{
		Version:     1,
		CustomRoles: snap.customRoles,
		Choices:     snap.choices,
		Disabled:    snap.disabled,
	}, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WritePrivate(path, append(raw, '\n'))
}

func cloneRolesSnapshot(cur *rolesSnapshot) *rolesSnapshot {
	next := &rolesSnapshot{
		customRoles: make(map[string]RoleSpec, len(cur.customRoles)),
		choices:     make(map[string]RoleChoice, len(cur.choices)),
		disabled:    make(map[string]bool, len(cur.disabled)),
		wsCache:     make(map[string]wsCacheEntry, len(cur.wsCache)),
	}
	for k, v := range cur.customRoles {
		next.customRoles[k] = v.Clone()
	}
	for k, v := range cur.choices {
		next.choices[k] = v
	}
	for k, v := range cur.disabled {
		next.disabled[k] = v
	}
	for k, v := range cur.wsCache {
		next.wsCache[k] = wsCacheEntry{loadedAt: v.loadedAt, roles: cloneRoleSpecs(v.roles)}
	}
	return next
}

func cloneRoleSpecs(src []RoleSpec) []RoleSpec {
	out := make([]RoleSpec, len(src))
	for i, r := range src {
		out[i] = r.Clone()
	}
	return out
}
