// chrome_sync.go 实现 macOS Chrome 登录态 Cookie 单向同步调度器与差量同步引擎：
// 默认关闭、15s 轮询、单向含删、保留仅 Plume 站点登录 Cookie、跳过分区 Cookie、关闭时清除已同步项，
// 严禁任何 Cookie 值进入日志、错误消息或模型上下文。
package browser

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// ChromeSyncInterval 是 Chrome Cookie 单向轮询同步周期（15 秒）。
	ChromeSyncInterval = 15 * time.Second
)

var (
	// ErrChromeSyncUnsupported 表示当前平台不支持 Chrome Cookie 同步（仅 macOS 支持）。
	ErrChromeSyncUnsupported = errors.New("browser: Chrome cookie sync is only supported on macOS")
	// ErrFDARequired 表示 macOS 尚未授予 Plume 完全磁盘访问权限（Full Disk Access）。
	ErrFDARequired = errors.New("browser: macOS Full Disk Access permission required to read Chrome cookies")
)

// SyncCookie 是领域层与底层 WebView Session 交换的纯值 Cookie 结构。
// 安全不变量：Value 严禁打印到日志、报错文本或工具输出。
type SyncCookie struct {
	Name        string
	Value       string
	Domain      string
	Path        string
	Expires     time.Time
	Secure      bool
	HTTPOnly    bool
	SameSite    string // "none" | "lax" | "strict" | ""
	Partitioned bool   // 来自 Chrome 分区 Cookie（top_frame_site_key 非空），同步引擎必须跳过
}

// Key 返回按 Domain + Path + Name 构成的唯一标识（绝不包含 Value）。
func (c SyncCookie) Key() string {
	path := strings.TrimSpace(c.Path)
	if path == "" {
		path = "/"
	}
	return strings.ToLower(strings.TrimSpace(c.Domain)) + "\x00" + path + "\x00" + c.Name
}

// String 实现 fmt.Stringer，严格遮蔽 Value 防止意外泄漏到日志。
func (c SyncCookie) String() string {
	return fmt.Sprintf("SyncCookie{domain=%q, path=%q, name=%q, value=<redacted>}", c.Domain, c.Path, c.Name)
}

// ChromeCookieReader 由平台实现或单测 Fake 提供，用于读取 Chrome 当前 Cookie 快照。
type ChromeCookieReader interface {
	CheckAccess(profile string) error
	ReadCookies(ctx context.Context, profile string) ([]SyncCookie, error)
}

// SessionCookieSink 由 L3 MyGo `plume-browser` Session 或单测 Fake 实现，用于写入/删除目标 Cookie。
type SessionCookieSink interface {
	SetCookie(c SyncCookie) error
	DeleteCookie(c SyncCookie) error
}

// ChromeSyncStatus 描述当前 Chrome Cookie 同步的脱敏运行状态（不含任何 Cookie 值）。
type ChromeSyncStatus struct {
	Supported      bool
	Enabled        bool
	NeedsFDA       bool
	SyncedCount    int
	SkippedPart    int
	LastSyncAt     time.Time
	LastErrMessage string
}

// ChromeSyncer 管理 15s 轮询单向同步（含删除）、保留 Plume 自建 Cookie 以及关闭清除。
type ChromeSyncer struct {
	mu       sync.Mutex
	reader   ChromeCookieReader
	sink     SessionCookieSink
	interval time.Duration
	profile  string
	enabled  bool
	synced   map[string]SyncCookie // 仅记录由 Chrome 同步写入的 Cookie，绝不删除 Plume 独有 Cookie
	status   ChromeSyncStatus
	cancel   context.CancelFunc
	doneCh   chan struct{}
	onStatus func(ChromeSyncStatus)
}

// NewChromeSyncer 构造 Chrome Cookie 单向同步调度器。
func NewChromeSyncer(reader ChromeCookieReader, sink SessionCookieSink) *ChromeSyncer {
	if reader == nil {
		reader = defaultChromeCookieReader()
	}
	return &ChromeSyncer{
		reader:   reader,
		sink:     sink,
		interval: ChromeSyncInterval,
		profile:  "Default",
		synced:   map[string]SyncCookie{},
		status: ChromeSyncStatus{
			Supported: isChromeSyncSupported(),
		},
	}
}

// SetOnStatus 注册脱敏状态变更回调。
func (s *ChromeSyncer) SetOnStatus(fn func(ChromeSyncStatus)) {
	s.mu.Lock()
	s.onStatus = fn
	s.mu.Unlock()
}

// SetInterval 允许测试注入短轮询周期。
func (s *ChromeSyncer) SetInterval(d time.Duration) {
	if d <= 0 {
		return
	}
	s.mu.Lock()
	s.interval = d
	s.mu.Unlock()
}

// Status 返回当前脱敏状态快照。
func (s *ChromeSyncer) Status() ChromeSyncStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Configure 按开关启停后台 15s 轮询；从开切到关时立即清除所有曾由 Chrome 同步写入的 Cookie。
func (s *ChromeSyncer) Configure(parent context.Context, enabled bool, profile string) error {
	if parent == nil {
		parent = context.Background()
	}
	prof := strings.TrimSpace(profile)
	if prof == "" {
		prof = "Default"
	}

	s.Stop()

	if !enabled {
		clearErr := s.ClearSynced()
		s.mu.Lock()
		s.enabled = false
		s.profile = prof
		s.status.Enabled = false
		s.status.NeedsFDA = false
		s.status.SyncedCount = 0
		if clearErr != nil {
			s.status.LastErrMessage = redactSyncError(clearErr)
		} else {
			s.status.LastErrMessage = ""
		}
		st := s.status
		cb := s.onStatus
		s.mu.Unlock()
		if cb != nil {
			cb(st)
		}
		return clearErr
	}

	if !s.status.Supported {
		return ErrChromeSyncUnsupported
	}

	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	s.mu.Lock()
	s.enabled = true
	s.profile = prof
	s.status.Enabled = true
	s.cancel = cancel
	s.doneCh = done
	interval := s.interval
	s.mu.Unlock()

	err := s.SyncOnce(ctx)
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = s.SyncOnce(ctx)
			}
		}
	}()
	return err
}

// Stop 停止后台轮询协程并等待其退出。
func (s *ChromeSyncer) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	done := s.doneCh
	s.cancel = nil
	s.doneCh = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// SyncOnce 执行单次单向差量同步（新增/更新 + 删除已从 Chrome 消失的曾同步 Cookie；跳过分区 Cookie）。
func (s *ChromeSyncer) SyncOnce(ctx context.Context) error {
	s.mu.Lock()
	reader := s.reader
	sink := s.sink
	prof := s.profile
	prev := make(map[string]SyncCookie, len(s.synced))
	for k, v := range s.synced {
		prev[k] = v
	}
	s.mu.Unlock()

	if reader == nil || sink == nil {
		return nil
	}
	if err := reader.CheckAccess(prof); err != nil {
		s.recordSyncError(err)
		return err
	}
	rawCookies, err := reader.ReadCookies(ctx, prof)
	if err != nil {
		s.recordSyncError(err)
		return err
	}

	next := make(map[string]SyncCookie, len(rawCookies))
	skippedPart := 0
	for _, c := range rawCookies {
		if c.Partitioned {
			skippedPart++
			continue
		}
		if strings.TrimSpace(c.Domain) == "" || strings.TrimSpace(c.Name) == "" {
			continue
		}
		key := c.Key()
		next[key] = c
	}

	var firstErr error
	// 1. 同步新增或变更的 Cookie。
	for key, c := range next {
		old, existed := prev[key]
		if existed && sameCookiePayload(old, c) {
			continue
		}
		if err := sink.SetCookie(c); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// 2. 删除曾经同步过、但在 Chrome 中已移除的 Cookie；仅在 Plume 自己登录产生的 Cookie 不在 prev 中故完整保留。
	for key, old := range prev {
		if _, stillPresent := next[key]; stillPresent {
			continue
		}
		if err := sink.DeleteCookie(old); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	s.mu.Lock()
	s.synced = next
	s.status.NeedsFDA = false
	s.status.SyncedCount = len(next)
	s.status.SkippedPart = skippedPart
	s.status.LastSyncAt = time.Now()
	if firstErr != nil {
		s.status.LastErrMessage = redactSyncError(firstErr)
	} else {
		s.status.LastErrMessage = ""
	}
	st := s.status
	cb := s.onStatus
	s.mu.Unlock()
	if cb != nil {
		cb(st)
	}
	return firstErr
}

// ClearSynced 删除所有曾由 Chrome 同步过来的 Cookie，同时保留仅在 Plume 中建立的站点 Cookie。
func (s *ChromeSyncer) ClearSynced() error {
	s.mu.Lock()
	sink := s.sink
	prev := s.synced
	s.synced = map[string]SyncCookie{}
	s.mu.Unlock()
	if sink == nil || len(prev) == 0 {
		return nil
	}
	var firstErr error
	for _, c := range prev {
		if err := sink.DeleteCookie(c); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *ChromeSyncer) recordSyncError(err error) {
	s.mu.Lock()
	s.status.NeedsFDA = errors.Is(err, ErrFDARequired)
	s.status.LastErrMessage = redactSyncError(err)
	st := s.status
	cb := s.onStatus
	s.mu.Unlock()
	if cb != nil {
		cb(st)
	}
}

func sameCookiePayload(a, b SyncCookie) bool {
	return a.Value == b.Value &&
		a.Secure == b.Secure &&
		a.HTTPOnly == b.HTTPOnly &&
		a.SameSite == b.SameSite &&
		a.Expires.Unix() == b.Expires.Unix()
}

func redactSyncError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrFDARequired) {
		return ErrFDARequired.Error()
	}
	if errors.Is(err, ErrChromeSyncUnsupported) {
		return ErrChromeSyncUnsupported.Error()
	}
	// 仅暴露高层错误分类，绝不拼入任何 Cookie 或密钥值。
	return "Chrome cookie sync failed"
}
