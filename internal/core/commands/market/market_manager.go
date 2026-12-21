// market_manager.go 实现多源插件市场并发拉取、ETag 增量复验、单源错误隔离、
// 源探测添加与按来源路由 README/图标/下载客户端的统一协调器 Manager。
package market

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const maxConcurrentSourceFetches = 4

// ManagerOptions 配置多源市场协调器的目标平台、时钟与可选测试 HTTP 客户端。
type ManagerOptions struct {
	Target     string
	Clock      func() time.Time
	HTTPClient *http.Client
}

// Manager 统一管理内置官方源与用户自定义多源，各自保有独立 Client 缓存与信任隔离域。
type Manager struct {
	store *Store
	opts  ManagerOptions

	mu             sync.RWMutex
	clients        map[string]*Client
	clientURLs     map[string]string
	lastSourceKeys string
}

// NewManager 构造绑定至 Store 的多源市场协调器；store 为 nil 时仍以默认官方源只读工作。
func NewManager(store *Store, opts ManagerOptions) *Manager {
	if strings.TrimSpace(opts.Target) == "" {
		opts.Target = TargetPlatform()
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	return &Manager{
		store:      store,
		opts:       opts,
		clients:    map[string]*Client{},
		clientURLs: map[string]string{},
	}
}

// ListSources 返回当前已配置的全部市场源。
func (m *Manager) ListSources() []SourceConfig {
	if m == nil || m.store == nil {
		return []SourceConfig{buildOfficialSourceConfig(sourcesIndexFile{})}
	}
	return m.store.ListSources()
}

// OfficialURLOverride 返回用户持久化的官方源自定义镜像 URL（不含环境变量）。
func (m *Manager) OfficialURLOverride() string {
	if m == nil || m.store == nil {
		return ""
	}
	return m.store.OfficialURLOverride()
}

// ClientFor 返回指定来源 ID 对应的远端拉取客户端；未指定时归一化为内置官方源。
func (m *Manager) ClientFor(sourceID string) *Client {
	if m == nil {
		return nil
	}
	sid := strings.TrimSpace(sourceID)
	if sid == "" {
		sid = OfficialSourceID
	}
	sources := m.ListSources()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncClientsLocked(sources)
	return m.clients[sid]
}

// Cached 返回全部已启用源的聚合目录快照与全部源的运行状态（零网络 I/O）。
func (m *Manager) Cached() CatalogSnapshot {
	if m == nil {
		return CatalogSnapshot{}
	}
	sources := m.ListSources()
	m.mu.Lock()
	m.syncClientsLocked(sources)
	snap := m.buildSnapshotLocked(sources)
	m.mu.Unlock()
	if m.store != nil {
		snap.Installed = m.store.ListInstalled()
	}
	return snap
}

// NeedsRefresh 报告是否存在任一已启用源尚未加载或缓存已超出 5 分钟有效期。
func (m *Manager) NeedsRefresh() bool {
	if m == nil {
		return false
	}
	sources := m.ListSources()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncClientsLocked(sources)
	for _, src := range sources {
		if !src.Enabled {
			continue
		}
		if cli := m.clients[src.ID]; cli != nil && cli.NeedsRefresh() {
			return true
		}
	}
	return false
}

// FetchAll 并发拉取所有已启用市场源，单源失败记录于各自 SourceStatus.Error 且保留旧缓存，绝不阻断其余源。
func (m *Manager) FetchAll(ctx context.Context, force bool) (CatalogSnapshot, error) {
	if m == nil {
		return CatalogSnapshot{}, errors.New("market: nil manager")
	}
	sources := m.ListSources()
	clients := m.prepareEnabledClients(sources)
	if len(clients) == 0 {
		return m.Cached(), nil
	}
	errs := m.runFetchAcross(ctx, clients, func(c *Client) (bool, error) {
		_, err := c.FetchCatalog(ctx, force)
		return err == nil, err
	})
	snap := m.Cached()
	if len(errs) == len(clients) && len(snap.Entries) == 0 {
		return snap, errors.Join(errs...)
	}
	return snap, nil
}

// RevalidateAll 并发对全部已启用市场源执行 ETag / Last-Modified / SHA-256 条件增量校验，
// 返回聚合快照与目录是否发生实质变化（源集合变化或任一源条目变化均为 true）。
func (m *Manager) RevalidateAll(ctx context.Context, force bool) (CatalogSnapshot, bool, error) {
	if m == nil {
		return CatalogSnapshot{}, false, errors.New("market: nil manager")
	}
	sources := m.ListSources()
	sourceSig := enabledSourcesSignature(sources)
	clients := m.prepareEnabledClients(sources)

	var (
		anyChanged bool
		changeMu   sync.Mutex
	)
	errs := m.runFetchAcross(ctx, clients, func(c *Client) (bool, error) {
		_, changed, err := c.RevalidateCatalog(ctx, force)
		if changed {
			changeMu.Lock()
			anyChanged = true
			changeMu.Unlock()
		}
		return err == nil, err
	})

	m.mu.Lock()
	if m.lastSourceKeys != sourceSig {
		anyChanged = true
		m.lastSourceKeys = sourceSig
	}
	m.mu.Unlock()

	snap := m.Cached()
	if len(clients) > 0 && len(errs) == len(clients) && len(snap.Entries) == 0 {
		return snap, anyChanged, errors.Join(errs...)
	}
	return snap, anyChanged, nil
}

// RefreshSource 强制刷新单个市场源；sourceID 为空时刷新全部已启用源。
func (m *Manager) RefreshSource(ctx context.Context, sourceID string) (CatalogSnapshot, error) {
	if m == nil {
		return CatalogSnapshot{}, errors.New("market: nil manager")
	}
	sid := strings.TrimSpace(sourceID)
	if sid == "" {
		return m.FetchAll(ctx, true)
	}
	cli := m.ClientFor(sid)
	if cli == nil {
		return m.Cached(), fmt.Errorf("未找到市场源：%s", sid)
	}
	_, err := cli.FetchCatalog(ctx, true)
	m.persistSourceSync(sid, cli, err)
	return m.Cached(), err
}

// ProbeAndAddSource 解析并探测用户输入（完整 HTTPS URL 或 GitHub owner/repo 简写），
// 验证返回合法 registryVersion: 2 索引后持久化到 sources.json 并预热内存缓存。
func (m *Manager) ProbeAndAddSource(ctx context.Context, rawInput, displayName string) (SourceConfig, CatalogSnapshot, error) {
	if m == nil || m.store == nil {
		return SourceConfig{}, CatalogSnapshot{}, errors.New("market: manager unavailable")
	}
	candidates, suggested, err := NormalizeSourceCandidates(rawInput)
	if err != nil {
		return SourceConfig{}, m.Cached(), err
	}
	var (
		chosenURL    string
		chosenClient *Client
		probeErrors  []string
	)
	for _, cand := range candidates {
		probeCli := m.newSourceClient(cand)
		if _, ferr := probeCli.FetchCatalog(ctx, true); ferr == nil {
			chosenURL = cand
			chosenClient = probeCli
			break
		} else {
			probeErrors = append(probeErrors, fmt.Sprintf("%s（%v）", cand, ferr))
		}
	}
	if chosenClient == nil {
		return SourceConfig{}, m.Cached(), fmt.Errorf("无法读取有效的 v2 插件索引，已尝试：%s", strings.Join(probeErrors, "；"))
	}

	name := strings.TrimSpace(displayName)
	if name == "" {
		name = suggested
	}
	saved, err := m.store.SaveCustomSource(SourceConfig{
		Name:       name,
		URL:        chosenURL,
		Enabled:    true,
		LastSyncAt: m.opts.Clock().UnixMilli(),
	})
	if err != nil {
		return SourceConfig{}, m.Cached(), err
	}

	m.mu.Lock()
	m.clients[saved.ID] = chosenClient
	m.clientURLs[saved.ID] = saved.URL
	m.lastSourceKeys = ""
	m.mu.Unlock()
	return saved, m.Cached(), nil
}

// RemoveSource 删除指定自定义市场源配置并释放其缓存客户端（绝不删除已安装的扩展，已装项进入孤立态）。
func (m *Manager) RemoveSource(sourceID string) (CatalogSnapshot, error) {
	if m == nil || m.store == nil {
		return CatalogSnapshot{}, errors.New("market: manager unavailable")
	}
	if err := m.store.RemoveSource(sourceID); err != nil {
		return m.Cached(), err
	}
	m.mu.Lock()
	delete(m.clients, sourceID)
	delete(m.clientURLs, sourceID)
	m.lastSourceKeys = ""
	m.mu.Unlock()
	return m.Cached(), nil
}

// SetSourceEnabled 切换指定市场源（含官方源）的启用态，并在重新启用时允许后续拉取。
func (m *Manager) SetSourceEnabled(sourceID string, enabled bool) (CatalogSnapshot, error) {
	if m == nil || m.store == nil {
		return CatalogSnapshot{}, errors.New("market: manager unavailable")
	}
	if err := m.store.SetSourceEnabled(sourceID, enabled); err != nil {
		return m.Cached(), err
	}
	m.mu.Lock()
	m.lastSourceKeys = ""
	m.mu.Unlock()
	return m.Cached(), nil
}

// SetOfficialURL 更新或重置内置官方源的镜像/自定义地址，并丢弃旧客户端缓存。
func (m *Manager) SetOfficialURL(rawURL string) (CatalogSnapshot, error) {
	if m == nil || m.store == nil {
		return CatalogSnapshot{}, errors.New("market: manager unavailable")
	}
	if err := m.store.SetOfficialURL(rawURL); err != nil {
		return m.Cached(), err
	}
	m.mu.Lock()
	delete(m.clients, OfficialSourceID)
	delete(m.clientURLs, OfficialSourceID)
	m.lastSourceKeys = ""
	m.mu.Unlock()
	return m.Cached(), nil
}

// FetchReadme 按条目所属来源路由拉取 README 正文。
func (m *Manager) FetchReadme(ctx context.Context, e Entry) (string, error) {
	cli := m.ClientFor(e.EffectiveSourceID())
	if cli == nil {
		return "", errors.New("market: source client unavailable")
	}
	return cli.FetchReadme(ctx, e)
}

// FetchIconsStream 按所属来源分组并发流式预取有效 PNG 图标字节。
func (m *Manager) FetchIconsStream(ctx context.Context, entries []Entry, onEach func(iconURL string, raw []byte)) {
	if m == nil || len(entries) == 0 {
		return
	}
	grouped := make(map[string][]Entry)
	var order []string
	for _, e := range entries {
		sid := e.EffectiveSourceID()
		if _, exists := grouped[sid]; !exists {
			order = append(order, sid)
		}
		grouped[sid] = append(grouped[sid], e)
	}
	var wg sync.WaitGroup
	for _, sid := range order {
		cli := m.ClientFor(sid)
		if cli == nil {
			continue
		}
		batch := grouped[sid]
		wg.Add(1)
		go func(c *Client, items []Entry) {
			defer wg.Done()
			c.FetchIconsStream(ctx, items, onEach)
		}(cli, batch)
	}
	wg.Wait()
}

type sourceClientPair struct {
	src SourceConfig
	cli *Client
}

func (m *Manager) prepareEnabledClients(sources []SourceConfig) []sourceClientPair {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncClientsLocked(sources)
	pairs := make([]sourceClientPair, 0, len(sources))
	for _, src := range sources {
		if !src.Enabled {
			continue
		}
		if cli := m.clients[src.ID]; cli != nil {
			pairs = append(pairs, sourceClientPair{src: src, cli: cli})
		}
	}
	return pairs
}

func (m *Manager) runFetchAcross(
	ctx context.Context,
	pairs []sourceClientPair,
	fn func(c *Client) (bool, error),
) []error {
	if len(pairs) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sem := make(chan struct{}, maxConcurrentSourceFetches)
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, pair := range pairs {
		p := pair
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			_, err := fn(p.cli)
			m.persistSourceSync(p.src.ID, p.cli, err)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", p.src.Name, err))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return errs
}

func (m *Manager) persistSourceSync(sourceID string, cli *Client, err error) {
	if m.store == nil || cli == nil {
		return
	}
	snap := cli.Cached()
	syncAt := int64(0)
	if !snap.FetchedAt.IsZero() {
		syncAt = snap.FetchedAt.UnixMilli()
	}
	errMsg := snap.CatalogError
	if err != nil && errMsg == "" {
		errMsg = err.Error()
	}
	_ = m.store.UpdateSourceSyncMeta(sourceID, syncAt, errMsg) // 仅同步诊断时间戳与最近错误，失败不阻断目录展示
}

func (m *Manager) syncClientsLocked(sources []SourceConfig) {
	alive := make(map[string]bool, len(sources))
	for _, src := range sources {
		alive[src.ID] = true
		if prevURL, ok := m.clientURLs[src.ID]; !ok || prevURL != src.URL || m.clients[src.ID] == nil {
			m.clients[src.ID] = m.newSourceClient(src.URL)
			m.clientURLs[src.ID] = src.URL
		}
	}
	for id := range m.clients {
		if !alive[id] {
			delete(m.clients, id)
			delete(m.clientURLs, id)
		}
	}
}

func (m *Manager) newSourceClient(catalogURL string) *Client {
	return NewClient(ClientOptions{
		CatalogURL: catalogURL,
		Target:     m.opts.Target,
		Clock:      m.opts.Clock,
		HTTPClient: m.opts.HTTPClient,
	})
}

func (m *Manager) buildSnapshotLocked(sources []SourceConfig) CatalogSnapshot {
	out := CatalogSnapshot{
		Sources: make([]SourceStatus, 0, len(sources)),
	}
	var (
		enabledCount int
		failedCount  int
		firstErr     string
	)
	for _, src := range sources {
		st := SourceStatus{
			ID:      src.ID,
			Name:    src.Name,
			URL:     src.URL,
			Enabled: src.Enabled,
			Builtin: src.Builtin,
			Error:   src.LastError,
		}
		if src.LastSyncAt > 0 {
			st.FetchedAt = time.UnixMilli(src.LastSyncAt)
		}
		cli := m.clients[src.ID]
		if src.Enabled && cli != nil {
			enabledCount++
			cs := cli.Cached()
			st.EntryCount = len(cs.Entries)
			if !cs.FetchedAt.IsZero() {
				st.FetchedAt = cs.FetchedAt
			}
			if cs.CatalogError != "" {
				st.Error = cs.CatalogError
				failedCount++
				if firstErr == "" {
					firstErr = fmt.Sprintf("%s：%s", src.Name, cs.CatalogError)
				}
			} else if cs.Loaded {
				st.Error = ""
			}
			if cs.Loaded {
				out.Loaded = true
			}
			if cs.FetchedAt.After(out.FetchedAt) {
				out.FetchedAt = cs.FetchedAt
			}
			for _, e := range cs.Entries {
				e.SourceID = src.ID
				e.SourceName = src.Name
				out.Entries = append(out.Entries, e)
			}
		}
		out.Sources = append(out.Sources, st)
	}
	if enabledCount == 0 {
		out.Loaded = true
	}
	if enabledCount > 0 && failedCount == enabledCount && firstErr != "" {
		out.CatalogError = firstErr
	}
	return out
}

func enabledSourcesSignature(sources []SourceConfig) string {
	var b strings.Builder
	for _, src := range sources {
		if !src.Enabled {
			continue
		}
		b.WriteString(src.ID)
		b.WriteByte('=')
		b.WriteString(src.URL)
		b.WriteByte('\n')
	}
	return b.String()
}
