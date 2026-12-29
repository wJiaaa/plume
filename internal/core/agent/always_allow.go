// always_allow.go 负责本机「永久允许」持久化存储（0600 原子落盘）与工具审批命名空间授权校验。
package agent

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"

	"plume/internal/infra/storage/jsonstore"
)

const alwaysAllowFileName = "always_allow.json"

// ErrAlwaysAllowStoreUnavailable 表示未挂载持久化 AlwaysAllowStore，写入永久授权时显式报错，绝不静默降级为内存放行。
var ErrAlwaysAllowStoreUnavailable = errors.New("agent: always-allow store unavailable")

// AlwaysAllowGrant 表示一条由用户在审批卡确认保存的本机永久授权。
// Plugin 为空表示 Plume 核心工具授权，非空表示对应插件或「pluginID/engineID」多引擎命名空间授权。
type AlwaysAllowGrant struct {
	Subject string `json:"subject"`
	Plugin  string `json:"plugin,omitempty"`
}

// FormatPluginGrantNamespace 规范化插件永久授权命名空间：
// 普通或单引擎插件（engineID 为空）返回 pluginID；多引擎插件返回 "pluginID/engineID"，
// 确保同一插件下的不同引擎不互借永久授权；pluginID 为空时返回核心空命名空间。
func FormatPluginGrantNamespace(pluginID, engineID string) string {
	p := strings.TrimRight(strings.TrimSpace(pluginID), "/")
	if p == "" {
		return ""
	}
	e := strings.Trim(strings.TrimSpace(engineID), "/")
	if e == "" {
		return p
	}
	return p + "/" + e
}

func normalizeGrant(g AlwaysAllowGrant) (AlwaysAllowGrant, bool) {
	subj := strings.TrimSpace(g.Subject)
	if subj == "" {
		return AlwaysAllowGrant{}, false
	}
	return AlwaysAllowGrant{
		Subject: subj,
		Plugin:  strings.TrimSpace(g.Plugin),
	}, true
}

func sameGrant(a, b AlwaysAllowGrant) bool {
	return a.Subject == b.Subject && a.Plugin == b.Plugin
}

// AlwaysAllowStore 管理本机永久授权名单，落盘于 dataDir/always_allow.json（0600 原子替换）。
// 项目级 .plume/config.json 严禁写入或覆盖本存储。
// 写路径按 writeMu 串行化且“先原子落盘成功再提交内存并锁外回调”，避免写盘失败污染内存或阻塞并发读。
type AlwaysAllowStore struct {
	dataDir     string
	store       *jsonstore.Store[[]AlwaysAllowGrant]
	writeMu     sync.Mutex
	mu          sync.RWMutex
	grants      []AlwaysAllowGrant
	loadErr     error
	loadBlocked bool
	onChange    func()
}

// NewAlwaysAllowStore 创建并加载本机永久授权存储；文件不存在时初始化为空列表，损坏文件由 jsonstore 自动隔离留证。
func NewAlwaysAllowStore(dataDir string) *AlwaysAllowStore {
	dir := strings.TrimSpace(dataDir)
	s := &AlwaysAllowStore{dataDir: dir}
	if dir != "" {
		s.store = jsonstore.New[[]AlwaysAllowGrant](jsonstore.Options[[]AlwaysAllowGrant]{
			Path:          s.path(),
			Default:       func() []AlwaysAllowGrant { return []AlwaysAllowGrant{} },
			BackupCorrupt: true,
			Indent:        true,
		})
		if err := s.load(); err != nil {
			s.loadErr = err
		}
	}
	return s
}

// LoadErr 返回启动加载 always_allow.json 时遇到的最近错误（损坏文件已被隔离备份为 .corrupt-*.bak）。
func (s *AlwaysAllowStore) LoadErr() error {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadErr
}

// SetOnChange 注册列表变更回调（例如通知桌面 UI 刷新常规页授权列表）。
func (s *AlwaysAllowStore) SetOnChange(fn func()) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

func (s *AlwaysAllowStore) path() string {
	return filepath.Join(s.dataDir, alwaysAllowFileName)
}

func (s *AlwaysAllowStore) load() error {
	if s.store == nil {
		return nil
	}
	res, err := s.store.LoadWithStatus()
	if err != nil {
		if !errors.Is(err, jsonstore.ErrCorruptData) {
			// 因为非损坏 I/O 错误（如权限拒绝）下磁盘原文件可能仍含有效授权，
			// 所以阻断后续写盘，严禁用空内存列表覆盖原文件。
			s.mu.Lock()
			s.loadBlocked = true
			s.mu.Unlock()
		}
		return err
	}
	loaded := res.Value
	dedup := make([]AlwaysAllowGrant, 0, len(loaded))
	for _, rawItem := range loaded {
		norm, ok := normalizeGrant(rawItem)
		if !ok {
			continue
		}
		exists := false
		for _, prev := range dedup {
			if sameGrant(prev, norm) {
				exists = true
				break
			}
		}
		if !exists {
			dedup = append(dedup, norm)
		}
	}
	s.mu.Lock()
	s.grants = dedup
	s.mu.Unlock()
	return nil
}

// List 返回当前全部永久授权的副本切片，供设置页展示。
func (s *AlwaysAllowStore) List() []AlwaysAllowGrant {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.grants) == 0 {
		return nil
	}
	out := make([]AlwaysAllowGrant, len(s.grants))
	copy(out, s.grants)
	return out
}

// Has 判断指定授权是否已记录在本机名单中。
func (s *AlwaysAllowStore) Has(g AlwaysAllowGrant) bool {
	if s == nil {
		return false
	}
	norm, ok := normalizeGrant(g)
	if !ok {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.grants {
		if sameGrant(item, norm) {
			return true
		}
	}
	return false
}

// Grant 添加一条永久授权并原子落盘；写盘失败时不提交内存态也不触发变更回调。
func (s *AlwaysAllowStore) Grant(g AlwaysAllowGrant) error {
	if s == nil {
		return nil
	}
	norm, ok := normalizeGrant(g)
	if !ok {
		return nil
	}
	s.writeMu.Lock()
	s.mu.RLock()
	if s.loadBlocked {
		err := s.loadErr
		s.mu.RUnlock()
		s.writeMu.Unlock()
		return err
	}
	for _, item := range s.grants {
		if sameGrant(item, norm) {
			s.mu.RUnlock()
			s.writeMu.Unlock()
			return nil
		}
	}
	next := make([]AlwaysAllowGrant, len(s.grants)+1)
	copy(next, s.grants)
	next[len(s.grants)] = norm
	s.mu.RUnlock()

	if err := s.writeAtomic(next); err != nil {
		s.writeMu.Unlock()
		return err
	}
	s.mu.Lock()
	s.grants = next
	s.loadErr = nil
	cb := s.onChange
	s.mu.Unlock()
	s.writeMu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

// Revoke 撤销单条永久授权并原子落盘；写盘失败时不提交内存态也不触发变更回调。
func (s *AlwaysAllowStore) Revoke(g AlwaysAllowGrant) error {
	if s == nil {
		return nil
	}
	norm, ok := normalizeGrant(g)
	if !ok {
		return nil
	}
	s.writeMu.Lock()
	s.mu.RLock()
	if s.loadBlocked {
		err := s.loadErr
		s.mu.RUnlock()
		s.writeMu.Unlock()
		return err
	}
	idx := -1
	for i, item := range s.grants {
		if sameGrant(item, norm) {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.RUnlock()
		s.writeMu.Unlock()
		return nil
	}
	next := make([]AlwaysAllowGrant, 0, len(s.grants)-1)
	next = append(next, s.grants[:idx]...)
	next = append(next, s.grants[idx+1:]...)
	s.mu.RUnlock()

	if err := s.writeAtomic(next); err != nil {
		s.writeMu.Unlock()
		return err
	}
	s.mu.Lock()
	s.grants = next
	s.loadErr = nil
	cb := s.onChange
	s.mu.Unlock()
	s.writeMu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

// Clear 清空本机全部永久授权并原子落盘；写盘失败时不提交内存态也不触发变更回调。
func (s *AlwaysAllowStore) Clear() error {
	if s == nil {
		return nil
	}
	s.writeMu.Lock()
	s.mu.RLock()
	if s.loadBlocked {
		err := s.loadErr
		s.mu.RUnlock()
		s.writeMu.Unlock()
		return err
	}
	if len(s.grants) == 0 {
		s.mu.RUnlock()
		s.writeMu.Unlock()
		return nil
	}
	s.mu.RUnlock()

	if err := s.writeAtomic([]AlwaysAllowGrant{}); err != nil {
		s.writeMu.Unlock()
		return err
	}
	s.mu.Lock()
	s.grants = nil
	s.loadErr = nil
	cb := s.onChange
	s.mu.Unlock()
	s.writeMu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

func (s *AlwaysAllowStore) writeAtomic(grants []AlwaysAllowGrant) error {
	if s.store == nil {
		return nil
	}
	if grants == nil {
		grants = []AlwaysAllowGrant{}
	}
	return s.store.Save(grants)
}

// SetAlwaysAllowStore 注入本机持久化永久授权存储，供工具审批与设置页撤销实时共享。
func (k *Kernel) SetAlwaysAllowStore(s *AlwaysAllowStore) {
	k.alwaysMu.Lock()
	k.alwaysStore = s
	k.alwaysMu.Unlock()
}

// SetOnGrantCommitted 注入微内核级授权落盘后联审回调，通知宿主对同会话同类待审卡发起 Rejudge。
func (k *Kernel) SetOnGrantCommitted(fn GrantCommitFunc) {
	k.alwaysMu.Lock()
	k.onGrantCommitted = fn
	k.alwaysMu.Unlock()
}

// SetOnGrantSaveError 注入微内核级永久授权写盘失败通知回调。
func (k *Kernel) SetOnGrantSaveError(fn func(error)) {
	k.alwaysMu.Lock()
	k.onGrantSaveError = fn
	k.alwaysMu.Unlock()
}

func (tc *ToolContext) scopedApprovalGrant(req ApprovalRequest) (AlwaysAllowGrant, bool) {
	if strings.EqualFold(strings.TrimSpace(req.ToolName), ProxyToolCall) {
		// 严禁对延迟代理入口本身授予永久放行，审批必须绑定真实规范目标工具。
		return AlwaysAllowGrant{}, false
	}
	subj := strings.TrimSpace(req.Subject)
	if scope := strings.TrimSpace(tc.ScopeState.ApprovalScope); scope != "" && subj != "" && !strings.HasPrefix(subj, scope+"::") {
		subj = scope + "::" + subj
	}
	return normalizeGrant(AlwaysAllowGrant{Subject: subj, Plugin: req.Plugin})
}

func (tc *ToolContext) standingGrantEligible(req ApprovalRequest) bool {
	return tc != nil && !tc.DisableStandingGrants && !req.MustAskHuman && !req.IsEscalation && !req.BypassNonExempt
}

func (tc *ToolContext) hasAlwaysGrant(req ApprovalRequest) bool {
	if !tc.standingGrantEligible(req) || !req.AllowAlways || tc.alwaysStore == nil {
		return false
	}
	grant, ok := tc.scopedApprovalGrant(req)
	if !ok {
		return false
	}
	return tc.alwaysStore.Has(grant)
}

func (tc *ToolContext) saveAlwaysGrant(req ApprovalRequest) (AlwaysAllowGrant, error) {
	if !tc.standingGrantEligible(req) || !req.AllowAlways {
		return AlwaysAllowGrant{}, nil
	}
	grant, ok := tc.scopedApprovalGrant(req)
	if !ok {
		return AlwaysAllowGrant{}, nil
	}
	if tc.alwaysStore == nil {
		return AlwaysAllowGrant{}, ErrAlwaysAllowStoreUnavailable
	}
	if err := tc.alwaysStore.Grant(grant); err != nil {
		return AlwaysAllowGrant{}, err
	}
	return grant, nil
}
