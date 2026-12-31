// market_autoupdate.go 实现 30 分钟空闲只检查更新调度器（永不在后台静默覆盖代码）
// 与用户显式触发的「全部更新」批量升级逻辑，严格绑定 context.Context 与单一 time.Timer。
package market

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/core/agent/runtime/mcp/store"
)

const (
	// DefaultAutoUpdateInterval 为正常空闲轮询检查周期（30 分钟）。
	DefaultAutoUpdateInterval = 30 * time.Minute
	// DefaultAutoUpdateRetryInterval 为定时触发时应用繁忙的分钟级重试间隔（1 分钟）。
	DefaultAutoUpdateRetryInterval = time.Minute
)

// UpdateAllSummary 汇总一次用户显式触发批量更新的结果（包含连接器更新后的 MCP 服务器定义）。
type UpdateAllSummary struct {
	Updated    []InstalledItem
	MCPServers []store.ServerConfig
	Failed     map[string]error
	// NeedsReview 是新版本要更多权限、等用户逐个确认的条目 ID；旧版本照常使用。
	NeedsReview []string
}

// AutoUpdaterConfig 配置空闲更新检查调度器、多源管理器与忙时重试间隔。
type AutoUpdaterConfig struct {
	Manager       *Manager
	Store         *Store
	Interval      time.Duration
	RetryInterval time.Duration
	IsIdle        func() bool
	Enabled       bool
	OnChecked     func(snap CatalogSnapshot, outdated int)
}

// AutoUpdater 管理插件市场条目的后台只检更新与用户显式批量升级。
type AutoUpdater struct {
	cfg     AutoUpdaterConfig
	enabled atomic.Bool
	started atomic.Bool
	running atomic.Bool
	mu      sync.Mutex
}

// NewAutoUpdater 构造市场空闲更新检查调度器。
func NewAutoUpdater(cfg AutoUpdaterConfig) *AutoUpdater {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultAutoUpdateInterval
	}
	if cfg.RetryInterval <= 0 {
		cfg.RetryInterval = min(DefaultAutoUpdateRetryInterval, cfg.Interval)
	}
	u := &AutoUpdater{cfg: cfg}
	u.enabled.Store(cfg.Enabled)
	return u
}

// Enabled 报告当前后台自动检查开关是否开启。
func (u *AutoUpdater) Enabled() bool {
	if u == nil {
		return false
	}
	return u.enabled.Load()
}

// SetEnabled 切换后台自动检查更新开关。
func (u *AutoUpdater) SetEnabled(on bool) {
	if u == nil {
		return
	}
	u.enabled.Store(on)
}

// Start 启动绑定到 ctx 的定时空闲检查协程（单次防重入）；仅增量拉取目录刷新角标，绝不在后台静默覆盖安装。
func (u *AutoUpdater) Start(ctx context.Context) {
	if u == nil || u.cfg.Manager == nil || u.cfg.Store == nil {
		return
	}
	if !u.started.CompareAndSwap(false, true) {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		defer u.started.Store(false)
		timer := time.NewTimer(u.cfg.Interval)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				nextDelay := u.cfg.Interval
				if u.enabled.Load() {
					if u.cfg.IsIdle != nil && !u.cfg.IsIdle() {
						nextDelay = u.cfg.RetryInterval
					} else {
						snap, outdated := u.CheckUpdatesOnce(ctx)
						if u.cfg.OnChecked != nil {
							u.cfg.OnChecked(snap, outdated)
						}
					}
				}
				if ctx.Err() != nil {
					return
				}
				timer.Reset(nextDelay)
			}
		}
	}()
}

// CheckUpdatesOnce 增量校验全部已启用市场源并统计可更新条目数（只检查，不静默下载覆盖）。
func (u *AutoUpdater) CheckUpdatesOnce(ctx context.Context) (CatalogSnapshot, int) {
	if u == nil || u.cfg.Manager == nil || u.cfg.Store == nil {
		return CatalogSnapshot{}, 0
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if !u.running.CompareAndSwap(false, true) {
		return u.cfg.Manager.Cached(), 0
	}
	defer u.running.Store(false)

	u.mu.Lock()
	defer u.mu.Unlock()

	snap, _, _ := u.cfg.Manager.RevalidateAll(ctx, false)
	snap.Installed = u.cfg.Store.ListInstalled()
	outdated := 0
	for _, entry := range snap.Entries {
		if snap.IsOutdated(entry) && entry.CanDirectInstall() && entry.BuildURL != "" {
			outdated++
		}
	}
	return snap, outdated
}

// RunOnce 由用户显式触发「全部更新」时调用：按原所属来源校验并升级全部可更新条目，返回汇总结果。
// 要更多权限的第三方插件不会装上，也不弹窗打断，只记进 NeedsReview，条目继续显示可更新。
func (u *AutoUpdater) RunOnce(ctx context.Context, forceCatalog bool) UpdateAllSummary {
	sum := UpdateAllSummary{Failed: map[string]error{}}
	if u == nil || u.cfg.Manager == nil || u.cfg.Store == nil {
		return sum
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if !u.running.CompareAndSwap(false, true) {
		return sum
	}
	defer u.running.Store(false)

	u.mu.Lock()
	defer u.mu.Unlock()

	snap, err := u.cfg.Manager.FetchAll(ctx, forceCatalog)
	if err != nil && len(snap.Entries) == 0 {
		return sum
	}
	snap.Installed = u.cfg.Store.ListInstalled()
	for _, entry := range snap.Entries {
		if ctx.Err() != nil {
			break
		}
		if !snap.IsOutdated(entry) || !entry.CanDirectInstall() || entry.BuildURL == "" {
			continue
		}
		cli := u.cfg.Manager.ClientFor(entry.EffectiveSourceID())
		if cli == nil {
			continue
		}
		res, ierr := u.cfg.Store.Install(ctx, cli, entry)
		if errors.Is(ierr, ErrReviewRequired) {
			sum.NeedsReview = append(sum.NeedsReview, entry.ID)
			continue
		}
		if ierr != nil {
			sum.Failed[entry.ID] = ierr
			continue
		}
		sum.Updated = append(sum.Updated, res.Item)
		if len(res.MCPServers) > 0 {
			sum.MCPServers = append(sum.MCPServers, res.MCPServers...)
		}
	}
	return sum
}
