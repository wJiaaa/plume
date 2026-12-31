// memory_entries.go 定义结构化长期记忆条目（Entry）、四级所有权优先级、写入权限门控、
// 全局状态读写与按作用域（user/project/role 物理隔离）的结构化增查接口。
package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/infra/redact"
)

// Scope 标识结构化长期记忆条目的归属作用域。
type Scope string

const (
	// ScopeUser 表示随用户全局生效的个人记忆。
	ScopeUser Scope = "user"
	// ScopeProject 表示归属到主仓项目的记忆（Worktree 按授权共享主仓）。
	ScopeProject Scope = "project"
	// ScopeRole 表示绑定到单个角色或拍档的私有记忆，绝不跨工作树或跨角色穿透。
	ScopeRole Scope = "role"
)

// EntryKind 标识结构化记忆条目的语义类型。
type EntryKind string

const (
	// KindPreference 表示用户偏好与长期个人设定。
	KindPreference EntryKind = "preference"
	// KindLesson 表示项目 learned.md 中的教训或操作约定。
	KindLesson EntryKind = "lesson"
	// KindSummary 表示项目 MEMORY.md 中的整理摘要或手写说明。
	KindSummary EntryKind = "summary"
	// KindConvention 表示显式项目长期约定。
	KindConvention EntryKind = "convention"
	// KindRoleFact 表示角色或拍档私有记忆事实。
	KindRoleFact EntryKind = "role_fact"
)

// Ownership 表示四级所有权优先级：
// OwnershipUserExplicit > OwnershipUserCorrection > OwnershipProjectConvention > OwnershipModelInferred。
type Ownership int

const (
	// OwnershipModelInferred 表示模型自动整理或推断产生的候选经验（最低优先级）。
	OwnershipModelInferred Ownership = 1
	// OwnershipProjectConvention 表示项目显式长期约定（如 learn 工具记录）。
	OwnershipProjectConvention Ownership = 2
	// OwnershipUserCorrection 表示用户在对话中明确给出的纠正。
	OwnershipUserCorrection Ownership = 3
	// OwnershipUserExplicit 表示用户直接维护或手写编辑的明示条目（最高优先级，禁止低级覆盖/删除）。
	OwnershipUserExplicit Ownership = 4
)

// String 返回所有权级别的可读协议字符串。
func (o Ownership) String() string {
	switch o {
	case OwnershipUserExplicit:
		return "user_explicit"
	case OwnershipUserCorrection:
		return "user_correction"
	case OwnershipProjectConvention:
		return "project_convention"
	case OwnershipModelInferred:
		return "model_inferred"
	default:
		return "model_inferred"
	}
}

// MarshalJSON 将所有权级别序列化为稳定的小写字符串。
func (o Ownership) MarshalJSON() ([]byte, error) {
	return json.Marshal(o.String())
}

// UnmarshalJSON 解析字符串或整数形式的所有权级别。
func (o *Ownership) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*o = ParseOwnership(s)
		return nil
	}
	var n int
	if err := json.Unmarshal(data, &n); err == nil {
		switch Ownership(n) {
		case OwnershipModelInferred, OwnershipProjectConvention, OwnershipUserCorrection, OwnershipUserExplicit:
			*o = Ownership(n)
		default:
			*o = OwnershipModelInferred
		}
		return nil
	}
	return fmt.Errorf("invalid memory ownership: %s", string(data))
}

// ParseOwnership 将文本形式的所有权名称规范化为四级枚举，未知值回落为 OwnershipModelInferred。
func ParseOwnership(raw string) Ownership {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "user_explicit":
		return OwnershipUserExplicit
	case "user_correction":
		return OwnershipUserCorrection
	case "project_convention":
		return OwnershipProjectConvention
	default:
		return OwnershipModelInferred
	}
}

// CanOverwrite 判断 incoming 所有权是否允许覆写或删除 existing 条目。
// 用户明示条目仅允许同级用户明示操作修改；其余层级仅允许同级或更高级覆盖。
func CanOverwrite(incoming, existing Ownership) bool {
	if existing == OwnershipUserExplicit {
		return incoming == OwnershipUserExplicit
	}
	if existing == 0 {
		return true
	}
	if incoming == 0 {
		incoming = OwnershipModelInferred
	}
	return incoming >= existing
}

// EntryStatus 表示长期记忆条目的撤销三态生命周期。
type EntryStatus string

const (
	// StatusActive 表示条目处于生效态，可参与 S3 注入与 memory:// 读取。
	StatusActive EntryStatus = "active"
	// StatusPaused 表示条目处于暂停态，保留磁盘数据但停止注入与读取。
	StatusPaused EntryStatus = "paused"
	// StatusRevoked 表示条目已撤销，停止注入与读取并从可读 Markdown 投影移除。
	StatusRevoked EntryStatus = "revoked"
)

// Entry 为长期记忆的权威结构化条目。
type Entry struct {
	ID             string      `json:"id"`
	Scope          Scope       `json:"scope"`
	RoleKey        string      `json:"roleKey,omitempty"`
	Kind           EntryKind   `json:"kind"`
	Revision       uint64      `json:"revision"`
	Ownership      Ownership   `json:"ownership"`
	Source         string      `json:"source,omitempty"`
	Status         EntryStatus `json:"status"`
	CreatedAt      int64       `json:"createdAt"`
	UpdatedAt      int64       `json:"updatedAt"`
	LastPromptedAt int64       `json:"lastPromptedAt,omitempty"`
	Content        string      `json:"content"`
}

// WritePolicy 描述写入记忆时必须满足的会话与角色写权限约束。
type WritePolicy struct {
	IsolatedContext bool
	ReadOnly        bool
	// MemoryAccess 为角色记忆权限（"" | "none" | "read" | "readwrite"）；非空时仅 "readwrite" 允许写入。
	MemoryAccess string
}

// ValidateWrite 校验当前会话与角色是否允许写入长期记忆。
func ValidateWrite(p WritePolicy) error {
	if p.IsolatedContext || p.ReadOnly {
		return ErrWriteForbidden
	}
	if ma := strings.ToLower(strings.TrimSpace(p.MemoryAccess)); ma != "" && ma != "readwrite" {
		return ErrWriteForbidden
	}
	return nil
}

// EntryFilter 描述列举结构化记忆条目时的筛选条件。
type EntryFilter struct {
	Scope          Scope
	RoleKey        string
	IncludePaused  bool
	IncludeRevoked bool
}

const (
	stateFileName       = "state.json"
	userEntriesFileName = "user_entries.json"
	projectEntriesName  = "entries.json"
	rolesDirName        = "roles"
)

type storeState struct {
	RevocationGen uint64         `json:"revocationGen,omitempty"`
	PolicyVersion uint64         `json:"policyVersion,omitempty"`
	Paused        bool           `json:"paused,omitempty"`
	PausedScopes  map[Scope]bool `json:"pausedScopes,omitempty"`
}

type userEntriesDoc struct {
	Entries      []Entry `json:"entries"`
	MarkdownHash string  `json:"markdownHash,omitempty"`

	// 只在内存里用：USER_MEMORY.md 的原文，以及原文里已有的条目。写回时据此只改程序自己变更的行。
	markdown string
	synced   []Entry
}

type projectEntriesDoc struct {
	CanonicalPath string  `json:"canonicalPath,omitempty"`
	Entries       []Entry `json:"entries"`
	LearnedHash   string  `json:"learnedHash,omitempty"`
	SummaryHash   string  `json:"summaryHash,omitempty"`

	// 只在内存里用：learned.md 的原文与其中已有的条目，以及读取时的 MEMORY.md 渲染结果，写回时用来判断程序有没有改动。
	learned       string
	syncedLessons []Entry
	syncedSummary string
}

type roleEntriesDoc struct {
	RoleKey string  `json:"roleKey"`
	Entries []Entry `json:"entries"`
}

// RoleMemoryKey 依据会话归属插件、角色与会话 ID 生成严格隔离的角色私有记忆键，绝不跨工作树或跨角色穿透。
func RoleMemoryKey(owner, roleID, sessionID string) string {
	o := strings.ToLower(strings.TrimSpace(owner))
	r := strings.ToLower(strings.TrimSpace(roleID))
	sid := strings.TrimSpace(sessionID)
	if o == "" && r == "" && sid == "" {
		return ""
	}
	return fmt.Sprintf("owner=%s|role=%s|session=%s", o, r, sid)
}

func roleStoragePath(rootDir, roleKey string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(roleKey)))
	return filepath.Join(rootDir, rolesDirName, hex.EncodeToString(sum[:16])+".json")
}

func hashMarkdown(raw string) string {
	norm := strings.TrimSpace(normalizeMarkdownText(raw))
	if norm == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:16])
}

func (s *Store) loadStateLocked() (storeState, error) {
	if s.stateLoaded {
		return s.state, nil
	}
	path := filepath.Join(s.rootDir, stateFileName)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		s.state = storeState{}
		s.stateLoaded = true
		return s.state, nil
	}
	if err != nil {
		return storeState{}, fmt.Errorf("read memory state: %w", err)
	}
	var st storeState
	if strings.TrimSpace(string(raw)) != "" {
		if err := json.Unmarshal(raw, &st); err != nil {
			return storeState{}, fmt.Errorf("parse memory state: %w", err)
		}
	}
	s.state = st
	s.stateLoaded = true
	return s.state, nil
}

func (s *Store) saveStateLocked(st storeState) error {
	raw, err := json.MarshalIndent(st, "", "\t")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := atomicWriteFile(filepath.Join(s.rootDir, stateFileName), raw, 0o600); err != nil {
		return err
	}
	s.state = st
	s.stateLoaded = true
	return nil
}

// isScopePausedLocked 报告作用域是否暂停。状态文件读不出来时按暂停算：用户可能正是停了它，不能当成没停继续写。
func (s *Store) isScopePausedLocked(scope Scope) bool {
	st, err := s.loadStateLocked()
	if err != nil {
		log.Printf("plume: memory state unreadable, treating %s memory as paused: %v", scope, err)
		return true
	}
	if st.Paused {
		return true
	}
	return st.PausedScopes != nil && st.PausedScopes[scope]
}

// UpsertEntry 写入或更新一条结构化记忆条目，强制执行写入门控、四级所有权防覆写、脱敏与 Markdown 双向投影。
func (s *Store) UpsertEntry(_ context.Context, projectCWD string, policy WritePolicy, entry Entry) (Entry, error) {
	if err := ValidateWrite(policy); err != nil {
		return Entry{}, err
	}
	if entry.Scope == "" {
		entry.Scope = ScopeProject
	}
	if entry.Ownership == 0 {
		entry.Ownership = OwnershipModelInferred
	}
	if entry.Status == "" {
		entry.Status = StatusActive
	}
	cleaned := strings.TrimSpace(redact.Text(entry.Content))
	if cleaned == "" {
		return Entry{}, ErrEmptyEntry
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.isScopePausedLocked(entry.Scope) {
		return Entry{}, ErrMemoryPaused
	}

	now := s.clock().UnixMilli()
	switch entry.Scope {
	case ScopeUser:
		return s.upsertUserEntryLocked(entry, cleaned, now)
	case ScopeProject:
		return s.upsertProjectEntryLocked(projectCWD, entry, cleaned, now)
	case ScopeRole:
		return s.upsertRoleEntryLocked(entry, cleaned, now)
	default:
		return Entry{}, fmt.Errorf("memory: unsupported scope %q", entry.Scope)
	}
}

func (s *Store) upsertUserEntryLocked(in Entry, cleaned string, now int64) (Entry, error) {
	doc, err := s.loadAndSyncUserEntriesLocked()
	if err != nil {
		return Entry{}, err
	}
	if in.Kind == "" {
		in.Kind = KindPreference
	}
	ent, nextEntries, err := applyStructuredUpsert(doc.Entries, in, ScopeUser, "", cleaned, now)
	if err != nil {
		return Entry{}, err
	}
	doc.Entries = nextEntries
	if err := s.persistUserEntriesDocLocked(&doc); err != nil {
		return Entry{}, err
	}
	clear(s.frozen)
	return ent, nil
}

func (s *Store) upsertProjectEntryLocked(projectCWD string, in Entry, cleaned string, now int64) (Entry, error) {
	canonical, dir, err := s.ProjectDir(projectCWD)
	if err != nil {
		return Entry{}, err
	}
	cleaned = sanitizeMemoryText(cleaned, canonical, projectCWD, s.homeDir)
	if cleaned == "" {
		return Entry{}, ErrEmptyEntry
	}
	doc, err := s.loadAndSyncProjectEntriesLocked(canonical, dir)
	if err != nil {
		return Entry{}, err
	}
	if in.Kind == "" {
		in.Kind = KindConvention
	}
	ent, nextEntries, err := applyStructuredUpsert(doc.Entries, in, ScopeProject, "", cleaned, now)
	if err != nil {
		return Entry{}, err
	}
	doc.Entries = nextEntries
	if err := s.persistProjectEntriesDocLocked(canonical, dir, &doc); err != nil {
		return Entry{}, err
	}
	s.bumpProjectEpochLocked(canonical)
	s.invalidateProjectFrozenLocked(canonical)
	return ent, nil
}

func (s *Store) upsertRoleEntryLocked(in Entry, cleaned string, now int64) (Entry, error) {
	roleKey := strings.TrimSpace(in.RoleKey)
	if roleKey == "" {
		return Entry{}, fmt.Errorf("%w: role key is required for ScopeRole", ErrProjectRequired)
	}
	doc, err := s.readRoleEntriesLocked(roleKey)
	if err != nil {
		return Entry{}, err
	}
	if in.Kind == "" {
		in.Kind = KindRoleFact
	}
	ent, nextEntries, err := applyStructuredUpsert(doc.Entries, in, ScopeRole, roleKey, cleaned, now)
	if err != nil {
		return Entry{}, err
	}
	doc.Entries = nextEntries
	if err := s.writeRoleEntriesLocked(doc); err != nil {
		return Entry{}, err
	}
	return ent, nil
}

func applyStructuredUpsert(entries []Entry, in Entry, scope Scope, roleKey, cleaned string, now int64) (Entry, []Entry, error) {
	idx := findEntryIndex(entries, in.ID, cleaned, in.Kind)
	if idx >= 0 {
		existing := entries[idx]
		if existing.Status != StatusRevoked && !CanOverwrite(in.Ownership, existing.Ownership) {
			return Entry{}, entries, fmt.Errorf("%w: entry %s owned by %s", ErrOwnershipProtected, existing.ID, existing.Ownership.String())
		}
		existing.Content = cleaned
		existing.Ownership = max(existing.Ownership, in.Ownership)
		if in.Source != "" {
			existing.Source = in.Source
		}
		existing.Status = in.Status
		existing.Revision++
		existing.UpdatedAt = now
		entries[idx] = existing
		return existing, entries, nil
	}
	ent := Entry{
		ID:        strings.TrimSpace(in.ID),
		Scope:     scope,
		RoleKey:   roleKey,
		Kind:      in.Kind,
		Revision:  1,
		Ownership: in.Ownership,
		Source:    in.Source,
		Status:    in.Status,
		CreatedAt: now,
		UpdatedAt: now,
		Content:   cleaned,
	}
	if ent.ID == "" {
		ent.ID = newEntryID()
	}
	return ent, append(entries, ent), nil
}

// ListEntries 列出指定作用域的结构化记忆条目（自动先完成与可编辑 Markdown 文件的双向同步）。
func (s *Store) ListEntries(_ context.Context, projectCWD string, filter EntryFilter) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listEntriesLocked(projectCWD, filter)
}

// GetEntry 按作用域与稳定 ID 读取单条结构化记忆条目。
func (s *Store) GetEntry(_ context.Context, projectCWD string, scope Scope, roleKey, id string) (Entry, error) {
	wantID := strings.TrimSpace(id)
	if wantID == "" {
		return Entry{}, ErrEntryNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.listEntriesLocked(projectCWD, EntryFilter{
		Scope:          scope,
		RoleKey:        roleKey,
		IncludePaused:  true,
		IncludeRevoked: true,
	})
	if err != nil {
		return Entry{}, err
	}
	for _, e := range list {
		if e.ID == wantID {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("%w: %s/%s", ErrEntryNotFound, scope, wantID)
}

func (s *Store) listEntriesLocked(projectCWD string, filter EntryFilter) ([]Entry, error) {
	var all []Entry
	wantScope := func(sc Scope) bool {
		return filter.Scope == "" || filter.Scope == sc
	}
	if wantScope(ScopeUser) {
		doc, err := s.loadAndSyncUserEntriesLocked()
		if err != nil {
			return nil, err
		}
		all = append(all, doc.Entries...)
	}
	if wantScope(ScopeProject) && strings.TrimSpace(projectCWD) != "" {
		canonical, dir, err := s.ProjectDir(projectCWD)
		if err == nil {
			doc, err := s.loadAndSyncProjectEntriesLocked(canonical, dir)
			if err != nil {
				return nil, err
			}
			all = append(all, doc.Entries...)
		}
	}
	if wantScope(ScopeRole) && strings.TrimSpace(filter.RoleKey) != "" {
		doc, err := s.readRoleEntriesLocked(filter.RoleKey)
		if err != nil {
			return nil, err
		}
		all = append(all, doc.Entries...)
	}
	out := make([]Entry, 0, len(all))
	for _, e := range all {
		if e.Status == StatusPaused && !filter.IncludePaused {
			continue
		}
		if e.Status == StatusRevoked && !filter.IncludeRevoked {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func findEntryIndex(entries []Entry, id, content string, kind EntryKind) int {
	wantID := strings.TrimSpace(id)
	if wantID != "" {
		for i, e := range entries {
			if e.ID == wantID {
				return i
			}
		}
	}
	norm := normalizeMemoryKey(content)
	for i, e := range entries {
		if e.Status == StatusRevoked {
			continue
		}
		if kind != "" && e.Kind != kind {
			continue
		}
		if normalizeMemoryKey(e.Content) == norm {
			return i
		}
	}
	return -1
}
