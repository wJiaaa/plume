// store.go 实现线程安全的协作角色策略原子落盘存储 Store，经 atomicfile.WritePrivate 持久化；
// 遇到损坏或不兼容旧版 JSON 时经 atomicfile.RenameWithRetry 隔离备份为 .corrupt-<ts>.bak 并允许后续新写入恢复，
// 遇到目录或不可读路径等 I/O 错时退化为仅内存模式绝不覆写原路径；历史策略缺失时仅对受限/归属/未知归属会话 fail-closed，
// 绝不连坐封杀普通顶层用户会话。
package rolepolicy

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/storage/atomicfile"
)

const (
	storeSchemaVersion = 3
	corruptSuffixBytes = 4
)

// 角色策略持久化存储的哨兵错误。
var (
	// ErrCorruptStore 表示磁盘策略文件 JSON 损坏、为空或版本号不受支持（严格 fail-closed）。
	ErrCorruptStore = errors.New("rolepolicy: store file is corrupt")
	// ErrStoreUnavailable 表示 Store 为 nil 不可用。
	ErrStoreUnavailable = errors.New("rolepolicy: store is unavailable")
	// ErrEmptyStorePath 表示 OpenStore 传入了空文件路径。
	ErrEmptyStorePath = errors.New("rolepolicy: store path is empty")
	// ErrEmptySessionID 表示写入策略时会话 ID 为空。
	ErrEmptySessionID = errors.New("rolepolicy: session id is empty")
)

type storeFile struct {
	Version  int                 `json:"version"`
	Policies map[string]RoleSpec `json:"policies"`
}

type decodedStoreFile struct {
	Version  int                  `json:"version"`
	Policies map[string]*RoleSpec `json:"policies"`
}

// Store 维护会话角色策略表、声明式角色目录与按归属模块索引的内置工具禁用表。
// 所有持久化写入均在互斥锁保护下经 atomicfile.WritePrivate 原子落盘，失败时不污染内存状态；
// 当历史策略文件损坏或不兼容时先隔离备份为 .corrupt-<ts>.bak 并标记历史失忆（corrupt=true），
// 未重新 Apply 的受限/归属/未知归属会话一律 fail-closed，普通顶层用户会话正常放行，且后续新写入可正常恢复落盘；
// 当路径不可读或是目录等 I/O 错误时停用写盘（diskDisabled=true），退化为纯内存且绝不覆写原路径。
type Store struct {
	path                string
	mu                  sync.RWMutex
	corrupt             bool
	diskDisabled        bool
	policies            map[string]RoleSpec
	nativeDeclaredRoles map[string]map[string]RoleSpec
	declaredRoles       map[string]map[string]RoleSpec
	nativeDenyBuiltins  map[string][]string
	denyBuiltins        map[string][]string
}

// NewMemoryStore 构造纯内存线程安全角色策略存储（不绑定磁盘路径）。
func NewMemoryStore() *Store {
	return &Store{
		policies: map[string]RoleSpec{},
	}
}

// OpenStore 从 path 打开或初始化持久化角色策略存储。
// 文件不存在时返回空存储；若普通文件内容损坏或版本不兼容，先经 atomicfile.RenameWithRetry
// 备份为 <path>.corrupt-<unixms>.bak，返回可继续写盘恢复的降级 Store 与包装 ErrCorruptStore 的错误；
// 若路径不可读或是目录等 I/O 错误，则绝不覆写原路径，返回退化为纯内存的 Store 与读盘错误。
func OpenStore(path string) (*Store, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, ErrEmptyStorePath
	}
	s := &Store{
		path:     trimmed,
		policies: map[string]RoleSpec{},
	}
	if err := s.Reload(); err != nil {
		return s, err
	}
	return s, nil
}

// Path 返回绑定的磁盘文件路径；纯内存存储或 nil 接收者返回空串。
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// IsCorrupt 报告存储当前是否处于历史策略失忆状态（nil 接收者视为不可用/失忆态）。
func (s *Store) IsCorrupt() bool {
	if s == nil {
		return true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.corrupt
}

// IsDiskDisabled 报告当前存储是否因不可读路径、目录占位或坏文件备份失败而退化为纯内存模式（绝不覆写原路径）。
func (s *Store) IsDiskDisabled() bool {
	if s == nil {
		return true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.diskDisabled
}

// Reload 从绑定磁盘文件重新加载策略表。
// 普通文件内容损坏或版本不兼容时，清空内存、标记历史失忆并先将原文件隔离备份为 .corrupt-<ts>.bak；
// 备份成功后允许后续新写入恢复落盘，备份失败或发生目录/权限等 I/O 读错时则停用写盘且绝不覆写原路径。
func (s *Store) Reload() error {
	if s == nil {
		return ErrStoreUnavailable
	}
	if s.path == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.policies = map[string]RoleSpec{}
			s.corrupt = false
			s.diskDisabled = false
			return nil
		}
		// 因为路径不可读或为目录等 I/O 读错，所以清空内存、标记历史失忆并停用写盘，绝不覆写原路径。
		s.policies = map[string]RoleSpec{}
		s.corrupt = true
		s.diskDisabled = true
		return fmt.Errorf("rolepolicy: read %q: %w", s.path, err)
	}
	loaded, err := decodeStoreFile(raw)
	if err != nil {
		// 因为损坏或旧版文件无法确认历史收紧策略，所以先清空内存并标记历史失忆，
		// 再把普通损坏文件备份为 .corrupt-<ts>.bak 保留现场；仅在备份成功时允许后续新写入恢复落盘。
		s.policies = map[string]RoleSpec{}
		s.corrupt = true
		if berr := backupCorruptRegularFile(s.path); berr != nil {
			s.diskDisabled = true
			return errors.Join(err, fmt.Errorf("rolepolicy: backup corrupt file: %w", berr))
		}
		s.diskDisabled = false
		return err
	}
	s.policies = loaded
	s.corrupt = false
	s.diskDisabled = false
	return nil
}

func decodeStoreFile(raw []byte) (map[string]RoleSpec, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("%w: empty file", ErrCorruptStore)
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("%w: root JSON value must be an object", ErrCorruptStore)
	}
	var file decodedStoreFile
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	// 启用严格字段校验，防止旧 v2 字段（pluginId/toolAllowlist/toolDenylist/systemPromptAppend）被静默丢弃导致约束失效。
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptStore, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing content after JSON object", ErrCorruptStore)
	}
	if file.Version != storeSchemaVersion {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrCorruptStore, file.Version)
	}
	if file.Policies == nil {
		return nil, fmt.Errorf("%w: missing policies object", ErrCorruptStore)
	}
	out := make(map[string]RoleSpec, len(file.Policies))
	for rawSID, spec := range file.Policies {
		sid := strings.TrimSpace(rawSID)
		if sid == "" {
			continue
		}
		if spec == nil {
			return nil, fmt.Errorf("%w: null policy entry for session %q", ErrCorruptStore, sid)
		}
		out[sid] = spec.Normalized()
	}
	return out, nil
}

func backupCorruptRegularFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("path %q is not a regular file", path)
	}
	ts := time.Now().UnixMilli()
	dst := fmt.Sprintf("%s.corrupt-%d.bak", path, ts)
	if _, err := os.Stat(dst); err == nil {
		var suffix [corruptSuffixBytes]byte
		if _, rerr := rand.Read(suffix[:]); rerr != nil {
			return rerr
		}
		dst = fmt.Sprintf("%s.corrupt-%d-%s.bak", path, ts, hex.EncodeToString(suffix[:]))
	}
	return atomicfile.RenameWithRetry(path, dst)
}

func normalizeOwnerRoleMap(owner string, list []RoleSpec) (string, map[string]RoleSpec) {
	oKey := strings.ToLower(strings.TrimSpace(owner))
	if oKey == "" || len(list) == 0 {
		return oKey, nil
	}
	byRole := make(map[string]RoleSpec, len(list))
	for _, spec := range list {
		norm := spec.Normalized()
		rKey := strings.ToLower(norm.ID)
		if rKey == "" {
			continue
		}
		if norm.Owner == "" {
			norm.Owner = strings.TrimSpace(owner)
		}
		byRole[rKey] = norm
	}
	if len(byRole) == 0 {
		return oKey, nil
	}
	return oKey, byRole
}

// SetNativeDeclaredRoles 原子更新单个原生协作模块的声明式角色目录；与外部插件目录隔离，
// 避免外部插件目录刷新（SetDeclaredRoles）误清空原生模块的单向收紧角色契约。
func (s *Store) SetNativeDeclaredRoles(owner string, specs []RoleSpec) {
	if s == nil {
		return
	}
	oKey, byRole := normalizeOwnerRoleMap(owner, specs)
	if oKey == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nativeDeclaredRoles == nil {
		s.nativeDeclaredRoles = make(map[string]map[string]RoleSpec)
	}
	if len(byRole) == 0 {
		delete(s.nativeDeclaredRoles, oKey)
		return
	}
	s.nativeDeclaredRoles[oKey] = byRole
}

// SetDeclaredRoles 原子替换外部插件目录按归属插件与角色 ID 索引的声明式角色目录（不影响原生模块目录）。
func (s *Store) SetDeclaredRoles(rolesByOwner map[string][]RoleSpec) {
	if s == nil {
		return
	}
	next := make(map[string]map[string]RoleSpec, len(rolesByOwner))
	for owner, list := range rolesByOwner {
		if oKey, byRole := normalizeOwnerRoleMap(owner, list); oKey != "" && len(byRole) > 0 {
			next[oKey] = byRole
		}
	}
	s.mu.Lock()
	s.declaredRoles = next
	s.mu.Unlock()
}

// LookupDeclaredRole 查询指定归属模块/插件声明的角色契约副本（原生模块目录优先于外部插件目录）。
func (s *Store) LookupDeclaredRole(owner, roleID string) (RoleSpec, bool) {
	if s == nil {
		return RoleSpec{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lookupDeclaredLocked(owner, roleID)
}

// SetNativeOwnerDenyBuiltins 原子更新单个原生协作模块的禁用内置工具表（与外部插件目录隔离）。
func (s *Store) SetNativeOwnerDenyBuiltins(owner string, list []string) {
	if s == nil {
		return
	}
	oKey := strings.ToLower(strings.TrimSpace(owner))
	if oKey == "" {
		return
	}
	norm := dedupeStrings(list)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nativeDenyBuiltins == nil {
		s.nativeDenyBuiltins = make(map[string][]string)
	}
	if len(norm) == 0 {
		delete(s.nativeDenyBuiltins, oKey)
		return
	}
	s.nativeDenyBuiltins[oKey] = norm
}

// SetOwnerDenyBuiltins 原子替换外部插件按归属插件索引的专属会话禁用内置工具表（不影响原生模块表）。
func (s *Store) SetOwnerDenyBuiltins(denyByOwner map[string][]string) {
	if s == nil {
		return
	}
	next := make(map[string][]string, len(denyByOwner))
	for owner, list := range denyByOwner {
		oKey := strings.ToLower(strings.TrimSpace(owner))
		if oKey == "" {
			continue
		}
		norm := dedupeStrings(list)
		if len(norm) > 0 {
			next[oKey] = norm
		}
	}
	s.mu.Lock()
	s.denyBuiltins = next
	s.mu.Unlock()
}

// OwnerDenyBuiltins 返回指定归属模块/插件声明禁用的内置工具列表副本（原生与外部目录单调并集）。
func (s *Store) OwnerDenyBuiltins(owner string) []string {
	if s == nil {
		return nil
	}
	oKey := strings.ToLower(strings.TrimSpace(owner))
	if oKey == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ownerDenyBuiltinsLocked(oKey)
}

func (s *Store) ownerDenyBuiltinsLocked(oKey string) []string {
	native := s.nativeDenyBuiltins[oKey]
	ext := s.denyBuiltins[oKey]
	if len(native) == 0 {
		return slices.Clone(ext)
	}
	if len(ext) == 0 {
		return slices.Clone(native)
	}
	combined := make([]string, 0, len(native)+len(ext))
	combined = append(combined, native...)
	combined = append(combined, ext...)
	return dedupeStrings(combined)
}

// Apply 规整并持久化指定会话的角色策略；写盘失败时保持原内存状态不变。
// 处于纯内存退化态（diskDisabled=true）时仅更新内存而不触碰不可读原路径。
func (s *Store) Apply(sessionID string, spec RoleSpec) error {
	if s == nil {
		return ErrStoreUnavailable
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return ErrEmptySessionID
	}
	norm := spec.Normalized()
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clonePolicyMap(s.policies)
	next[sid] = norm
	if err := s.writeLocked(next); err != nil {
		return err
	}
	s.policies = next
	return nil
}

// ApplyTightened 按归属模块与角色 ID 查询已登记的声明式角色，对 spec 执行单向收紧后原子落盘并返回最终生效策略。
func (s *Store) ApplyTightened(sessionID, owner string, spec RoleSpec) (RoleSpec, error) {
	if s == nil {
		return RoleSpec{}, ErrStoreUnavailable
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return RoleSpec{}, ErrEmptySessionID
	}
	trimmedOwner := strings.TrimSpace(owner)
	if spec.Owner == "" {
		spec.Owner = trimmedOwner
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	roleID := cmp.Or(strings.TrimSpace(spec.ID), trimmedOwner)
	effective := spec.Normalized()
	if decl, ok := s.lookupDeclaredLocked(trimmedOwner, roleID); ok {
		effective = Tighten(spec, decl)
	}
	next := clonePolicyMap(s.policies)
	next[sid] = effective
	if err := s.writeLocked(next); err != nil {
		return RoleSpec{}, err
	}
	s.policies = next
	return effective.Clone(), nil
}

func (s *Store) lookupDeclaredLocked(owner, roleID string) (RoleSpec, bool) {
	oKey := strings.ToLower(strings.TrimSpace(owner))
	rKey := strings.ToLower(strings.TrimSpace(roleID))
	if oKey == "" || rKey == "" {
		return RoleSpec{}, false
	}
	if spec, ok := s.nativeDeclaredRoles[oKey][rKey]; ok {
		return spec.Clone(), true
	}
	spec, ok := s.declaredRoles[oKey][rKey]
	if !ok {
		return RoleSpec{}, false
	}
	return spec.Clone(), true
}

// Lookup 查询指定会话当前生效的角色策略副本；未登记时返回 false。
func (s *Store) Lookup(sessionID string) (RoleSpec, bool) {
	if s == nil {
		return RoleSpec{}, false
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return RoleSpec{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	spec, ok := s.policies[sid]
	if !ok {
		return RoleSpec{}, false
	}
	return spec.Clone(), true
}

// Has 报告指定会话当前是否已登记角色策略。
func (s *Store) Has(sessionID string) bool {
	_, ok := s.Lookup(sessionID)
	return ok
}

// Binding 返回指定会话投影给 Agent ContextResolver 的 RoleBinding；未登记时返回 nil。
func (s *Store) Binding(sessionID string) *RoleBinding {
	spec, ok := s.Lookup(sessionID)
	if !ok {
		return nil
	}
	return spec.ToBinding()
}

// Delete 删除指定会话的角色策略并同步原子写盘；会话不存在时直接返回 nil。
func (s *Store) Delete(sessionID string) error {
	if s == nil {
		return ErrStoreUnavailable
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, existed := s.policies[sid]; !existed {
		return nil
	}
	next := clonePolicyMap(s.policies)
	delete(next, sid)
	if err := s.writeLocked(next); err != nil {
		return err
	}
	s.policies = next
	return nil
}

// ClearMemory 仅清空内存中的策略表，不修改磁盘文件（供运行时解绑复用，后续 Reload 可恢复）。
func (s *Store) ClearMemory() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.policies = map[string]RoleSpec{}
	s.mu.Unlock()
}

// Prune 剔除 exists 返回 false 的已失效会话策略并同步原子写盘，返回已清理的有序会话 ID 列表。
func (s *Store) Prune(exists func(sessionID string) bool) ([]string, error) {
	if s == nil {
		return nil, ErrStoreUnavailable
	}
	if exists == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var removed []string
	for sid := range s.policies {
		if !exists(sid) {
			removed = append(removed, sid)
		}
	}
	if len(removed) == 0 {
		return nil, nil
	}
	slices.Sort(removed)
	next := clonePolicyMap(s.policies)
	for _, sid := range removed {
		delete(next, sid)
	}
	if err := s.writeLocked(next); err != nil {
		return nil, err
	}
	s.policies = next
	return removed, nil
}

func sessionRequiresFailClosed(sess SessionContext) bool {
	return sess.Restricted || !sess.OwnerKnown || strings.TrimSpace(sess.Owner) != ""
}

// AllowsTool 结合持久化策略与归属模块内置禁用表判定工具是否放行。
// 当 Store 为 nil 或处于历史失忆态且目标会话无新写入策略时，先经 AllowsOwnedTool 守住 plugin_owned 隔离，
// 随后仅对受限、归属模块或未知归属会话 fail-closed 返回 false，普通用户顶层会话正常放行。
func (s *Store) AllowsTool(sessionID string, tool ToolDescriptor, sess SessionContext) bool {
	sid := strings.TrimSpace(sessionID)
	if sess.SessionID == "" {
		sess.SessionID = sid
	}
	if s == nil {
		if !AllowsOwnedTool(tool, sess) {
			return false
		}
		return !sessionRequiresFailClosed(sess)
	}

	s.mu.RLock()
	corrupt := s.corrupt
	var specPtr *RoleSpec
	if sid != "" {
		if spec, ok := s.policies[sid]; ok {
			cp := spec.Clone()
			specPtr = &cp
		}
	}
	if len(sess.DenyBuiltinTools) == 0 && sess.OwnerKnown {
		if ownerKey := strings.ToLower(strings.TrimSpace(sess.Owner)); ownerKey != "" {
			sess.DenyBuiltinTools = s.ownerDenyBuiltinsLocked(ownerKey)
		}
	}
	s.mu.RUnlock()

	if specPtr == nil && corrupt {
		if !AllowsOwnedTool(tool, sess) {
			return false
		}
		return !sessionRequiresFailClosed(sess)
	}
	return AllowsTool(specPtr, tool, sess)
}

// IsSessionReadOnly 判定会话是否处于只读模式。
// 当 Store 为 nil 或处于历史失忆态且目标会话无新写入策略时，仅对受限、归属模块或未知归属会话返回 true，
// 普通用户顶层会话返回 false。
func (s *Store) IsSessionReadOnly(sessionID string, sess SessionContext) bool {
	if s == nil {
		return sessionRequiresFailClosed(sess)
	}
	sid := strings.TrimSpace(sessionID)
	s.mu.RLock()
	corrupt := s.corrupt
	var specPtr *RoleSpec
	if sid != "" {
		if spec, ok := s.policies[sid]; ok {
			cp := spec.Clone()
			specPtr = &cp
		}
	}
	s.mu.RUnlock()
	if specPtr == nil && corrupt {
		return sessionRequiresFailClosed(sess)
	}
	return IsSessionReadOnly(specPtr, sess)
}

func (s *Store) writeLocked(policies map[string]RoleSpec) error {
	if s.path == "" || s.diskDisabled {
		return nil
	}
	if policies == nil {
		policies = map[string]RoleSpec{}
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("rolepolicy: create store dir: %w", err)
	}
	payload, err := json.MarshalIndent(storeFile{
		Version:  storeSchemaVersion,
		Policies: policies,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("rolepolicy: marshal store: %w", err)
	}
	payload = append(payload, '\n')
	if err := atomicfile.WritePrivate(s.path, payload); err != nil {
		return fmt.Errorf("rolepolicy: atomic write %q: %w", s.path, err)
	}
	return nil
}

func clonePolicyMap(src map[string]RoleSpec) map[string]RoleSpec {
	out := make(map[string]RoleSpec, len(src))
	for k, v := range src {
		out[k] = v.Clone()
	}
	return out
}
