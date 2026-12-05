// runtime_phase6_hub_cache.go 提供扩展中心 2s TTL/脏标记快照缓存、MCP 用户级 Vault 加密读写与项目级明文机密拦截。
package turnhost

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp/store"
	toolsext "plume/internal/core/agent/tools/ext"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/skills"
)

const extensionsHubCacheTTL = 2 * time.Second

type extensionsHubSnapshot struct {
	cwd           string
	gen           uint64
	fetchedAt     time.Time
	valid         bool
	skillRes      skills.SkillLoadResult
	userCfg       store.ConfigFile
	projSrvs      []store.ServerConfig
	extSrvs       []store.ServerConfig
	plugins       []stateext.PluginReserveEntry
	pluginSources []coremarket.ResolvedPluginSource
	connectors    []stateext.ConnectorItem
	magpieSum     stateext.MagpieSummary
}

func hubCacheFor(s *state.App) *extensionsHubSnapshot {
	if s == nil {
		return &extensionsHubSnapshot{}
	}
	if cur, ok := s.AgentRuntime.ExtHubCache.(*extensionsHubSnapshot); ok && cur != nil {
		return cur
	}
	snap := &extensionsHubSnapshot{}
	s.AgentRuntime.ExtHubCache = snap
	return snap
}

// InvalidateExtensionsHubCache 标脏并失效扩展中心快照缓存，下次渲染立即重新加载技能与 MCP 状态。
func InvalidateExtensionsHubCache(s *state.App) {
	if s == nil {
		return
	}
	c := hubCacheFor(s)
	c.gen++
	c.valid = false
	clearMarketIconNegativeCache(s, true)
}

func loadExtensionsHubSnapshot(s *state.App, cwd string) *extensionsHubSnapshot {
	cache := hubCacheFor(s)
	cleanCWD := strings.TrimSpace(cwd)
	now := time.Now()
	if cache.valid && cache.cwd == cleanCWD && now.Sub(cache.fetchedAt) < extensionsHubCacheTTL {
		return cache
	}

	b := s.AgentRuntime.ExtBundle
	skillRes := loadSkillsForWorkspace(b, cleanCWD)
	userCfg, projSrvs, extSrvs := loadMCPConfigs(s)
	plugins := stateext.PluginEntriesFromConfig(userCfg)
	connectors := buildConnectorItems(s, b, userCfg, projSrvs, extSrvs)

	magpieRoot := filepath.Join(s.DataDir, "magpie")
	if b != nil && strings.TrimSpace(b.MagpieRoot) != "" {
		magpieRoot = b.MagpieRoot
	}
	magpieSkillCount := 0
	for _, sk := range skillRes.Skills {
		if sk.Scope == skills.SkillScopeMagpie && !sk.Builtin {
			magpieSkillCount++
		}
	}
	magpieSum := stateext.MagpieSummary{
		Connected:      s.Gateway.Connected || len(extSrvs) > 0,
		RootDir:        magpieRoot,
		SkillCount:     magpieSkillCount,
		MCPServerCount: len(extSrvs),
	}
	if b != nil {
		if gi, err := skills.LoadMagpieGlobalInstruction(magpieRoot, false); err == nil && gi != nil && strings.TrimSpace(gi.Content) != "" {
			magpieSum.GlobalInstructionPresent = true
			magpieSum.GlobalInstructionPath = gi.Path
			magpieSum.GlobalInstructionTrunc = gi.Truncated
		}
	}

	cache.cwd = cleanCWD
	cache.fetchedAt = now
	cache.valid = true
	cache.skillRes = skillRes
	cache.userCfg = userCfg
	cache.projSrvs = projSrvs
	cache.extSrvs = extSrvs
	cache.plugins = plugins
	cache.pluginSources = coremarket.ResolvePluginSources(s.DataDir, os.Getenv("PLUME_PLUGIN_PATHS"), nil, coremarket.DefaultHostSDKVersion)
	cache.connectors = connectors
	cache.magpieSum = magpieSum
	loadLocalBundleIconsAsync(s, skillRes, cache.pluginSources)
	return cache
}

func readUserMCPConfig(s *state.App, path string) (store.ConfigFile, error) {
	cfg, err := store.ReadConfigFile(path)
	if err != nil {
		return store.ConfigFile{}, err
	}
	if s == nil || s.AgentRuntime.ExtBundle == nil || s.AgentRuntime.ExtBundle.Vault == nil {
		return cfg, nil
	}
	v := s.AgentRuntime.ExtBundle.Vault
	openedSrvs, err := store.OpenServers(cfg.Servers, v)
	if err != nil {
		return store.ConfigFile{}, err
	}
	openedPlugins, err := store.OpenPluginStates(cfg.Plugins, v)
	if err != nil {
		return store.ConfigFile{}, err
	}
	cfg.Servers = openedSrvs
	cfg.Plugins = openedPlugins
	return cfg, nil
}

func writeUserMCPConfig(s *state.App, path string, cfg store.ConfigFile) error {
	if s != nil && s.AgentRuntime.ExtBundle != nil && s.AgentRuntime.ExtBundle.Vault != nil {
		v := s.AgentRuntime.ExtBundle.Vault
		sealedSrvs, err := store.SealServers(cfg.Servers, v)
		if err != nil {
			return err
		}
		sealedPlugins, err := store.SealPluginStates(cfg.Plugins, v)
		if err != nil {
			return err
		}
		cfg.Servers = sealedSrvs
		cfg.Plugins = sealedPlugins
	}
	return store.WriteConfigFile(path, cfg)
}

// sanitizeServerConfigForUI 返回供前端展示与编辑的安全配置副本，剥离 Env/Headers 中疑似机密的非占位符明文值。
func sanitizeServerConfigForUI(srv store.ServerConfig) store.ServerConfig {
	cp := srv.Clone()
	if len(cp.Env) > 0 {
		for k, v := range cp.Env {
			if store.LooksSecret(k) && strings.TrimSpace(v) != "" && !store.IsPlaceholder(v) {
				cp.Env[k] = ""
			}
		}
	}
	if len(cp.Headers) > 0 {
		for k, v := range cp.Headers {
			if store.LooksSecret(k) && strings.TrimSpace(v) != "" && !isSafePlaceholderHeader(v) {
				cp.Headers[k] = ""
			}
		}
	}
	return cp
}

// validateProjectServerNoPlaintextSecrets 禁止将明文机密写入项目仓库级 .mcp.json，要求使用 ${VAR} 占位符或用户级加密连接器。
func validateProjectServerNoPlaintextSecrets(srv store.ServerConfig) error {
	for k, v := range srv.Env {
		if store.LooksSecret(k) && strings.TrimSpace(v) != "" && !store.IsPlaceholder(v) {
			return fmt.Errorf("项目级 .mcp.json 禁止保存明文机密字段 %q，请改用 ${VAR} 占位符或保存为用户级加密连接器", k)
		}
	}
	for k, v := range srv.Headers {
		if store.LooksSecret(k) && strings.TrimSpace(v) != "" && !isSafePlaceholderHeader(v) {
			return fmt.Errorf("项目级 .mcp.json 禁止保存明文机密请求头 %q，请改用 ${VAR} 占位符或保存为用户级加密连接器", k)
		}
	}
	for i := 0; i < len(srv.Args); i++ {
		arg := strings.TrimSpace(srv.Args[i])
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		trimmed := strings.TrimLeft(arg, "-")
		if idx := strings.IndexByte(trimmed, '='); idx > 0 {
			flagName, val := trimmed[:idx], strings.TrimSpace(trimmed[idx+1:])
			if store.LooksSecret(flagName) && val != "" && !store.IsPlaceholder(val) {
				return fmt.Errorf("项目级 .mcp.json 禁止在命令参数 %q 中保存明文机密，请改用 ${VAR} 占位符或保存为用户级加密连接器", arg[:strings.IndexByte(arg, '=')])
			}
		} else if store.LooksSecret(trimmed) && i+1 < len(srv.Args) {
			nextVal := strings.TrimSpace(srv.Args[i+1])
			if nextVal != "" && !strings.HasPrefix(nextVal, "-") && !store.IsPlaceholder(nextVal) {
				return fmt.Errorf("项目级 .mcp.json 禁止在命令参数 %q 中保存明文机密，请改用 ${VAR} 占位符或保存为用户级加密连接器", arg)
			}
		}
	}
	return nil
}

func isSafePlaceholderHeader(val string) bool {
	trimmed := strings.TrimSpace(val)
	if store.IsPlaceholder(trimmed) {
		return true
	}
	parts := strings.Fields(trimmed)
	if len(parts) == 2 {
		scheme := strings.ToLower(parts[0])
		if (scheme == "bearer" || scheme == "basic" || scheme == "token") && store.IsPlaceholder(parts[1]) {
			return true
		}
	}
	return false
}

func triggerMCPOAuthLogin(s *state.App, b *toolsext.Bundle, serverID string, notify func()) error {
	if b == nil || b.MCP == nil {
		return errors.New("MCP 运行时未初始化")
	}
	if s.AgentRuntime.ExtensionsHub.IsOAuthInFlight(serverID) {
		return nil
	}
	srv, ok := findMCPServerConfig(s, serverID)
	if !ok {
		return fmt.Errorf("未找到 MCP 服务器：%s", serverID)
	}
	s.AgentRuntime.ExtensionsHub.SetOAuthInFlight(serverID, true)
	notify()
	parentCtx := s.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parentCtx, 5*time.Minute)
		defer cancel()
		_, err := b.MCP.LoginDefault(ctx, srv, mygo.Shell.OpenExternal)
		postUI(s, func() {
			s.AgentRuntime.ExtensionsHub.SetOAuthInFlight(serverID, false)
			InvalidateExtensionsHubCache(s)
			if err != nil {
				s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
			} else {
				s.AgentRuntime.ExtensionsHub.ActionError = ""
				s.AgentRuntime.ExtensionsHub.ActionNotice = "已完成 OAuth 授权并重新连接：" + srv.Name
			}
		})
	}()
	return nil
}

func triggerMCPOAuthLogout(s *state.App, b *toolsext.Bundle, serverID string, notify func()) error {
	if b == nil || b.MCP == nil {
		return errors.New("MCP 运行时未初始化")
	}
	if s.AgentRuntime.ExtensionsHub.IsOAuthInFlight(serverID) {
		return nil
	}
	srv, ok := findMCPServerConfig(s, serverID)
	if !ok {
		return fmt.Errorf("未找到 MCP 服务器：%s", serverID)
	}
	s.AgentRuntime.ExtensionsHub.SetOAuthInFlight(serverID, true)
	notify()
	parentCtx := s.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
		defer cancel()
		err := b.MCP.Logout(ctx, srv)
		postUI(s, func() {
			s.AgentRuntime.ExtensionsHub.SetOAuthInFlight(serverID, false)
			InvalidateExtensionsHubCache(s)
			if err != nil {
				s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
			} else {
				s.AgentRuntime.ExtensionsHub.ActionError = ""
				s.AgentRuntime.ExtensionsHub.ActionNotice = "已退出 OAuth 授权：" + srv.Name
			}
		})
	}()
	return nil
}

func ensureMarketCatalogAsync(s *state.App, force bool) {
	if s == nil || s.AgentRuntime.MarketClient == nil || s.AgentRuntime.ExtensionsHub.Market.CatalogLoading {
		return
	}
	if !force && !s.AgentRuntime.MarketClient.NeedsRefresh() {
		snap := s.AgentRuntime.MarketClient.Cached()
		if s.AgentRuntime.MarketStore != nil {
			snap.Installed = s.AgentRuntime.MarketStore.ListInstalled()
		}
		s.AgentRuntime.ExtensionsHub.Market.Catalog = snap
		// 缓存命中时同样补检缺失的 PNG 图标（防止后台预热缓存导致卡片退化首字母）。
		ensureMissingMarketIconsAsync(s, snap.Entries)
		return
	}
	if force {
		clearMarketIconNegativeCache(s, true)
	}
	s.AgentRuntime.ExtensionsHub.Market.CatalogLoading = true
	client, mktStore, pctx := s.AgentRuntime.MarketClient, s.AgentRuntime.MarketStore, lifeCtxOrBg(s)
	go func() {
		snap, _ := client.FetchCatalog(pctx, force)
		if mktStore != nil {
			snap.Installed = mktStore.ListInstalled()
		}
		postUI(s, func() {
			s.AgentRuntime.ExtensionsHub.Market.CatalogLoading = false
			s.AgentRuntime.ExtensionsHub.Market.Catalog = snap
			ensureMissingMarketIconsAsync(s, snap.Entries)
		})
	}()
}

func loadMarketReadmeAsync(s *state.App, entry coremarket.Entry) {
	if s == nil || s.AgentRuntime.MarketClient == nil || strings.TrimSpace(entry.ReadmeURL) == "" {
		return
	}
	key := entry.ID + "@" + entry.Version
	if _, ok := s.AgentRuntime.ExtensionsHub.Market.Readmes[key]; ok {
		return
	}
	s.AgentRuntime.ExtensionsHub.Market.ReadmeLoading = entry.ID
	s.AgentRuntime.ExtensionsHub.Market.ReadmeError = ""
	client, pctx := s.AgentRuntime.MarketClient, lifeCtxOrBg(s)
	go func() {
		text, err := client.FetchReadme(pctx, entry)
		postUI(s, func() {
			if s.AgentRuntime.ExtensionsHub.Market.ReadmeLoading == entry.ID {
				s.AgentRuntime.ExtensionsHub.Market.ReadmeLoading = ""
			}
			if err != nil {
				s.AgentRuntime.ExtensionsHub.Market.ReadmeError = err.Error()
				return
			}
			s.AgentRuntime.ExtensionsHub.Market.EnsureInit()
			s.AgentRuntime.ExtensionsHub.Market.Readmes[key] = text
		})
	}()
}

func installMarketEntryAsync(s *state.App, entry coremarket.Entry) {
	if s == nil || s.AgentRuntime.MarketClient == nil || s.AgentRuntime.MarketStore == nil || s.AgentRuntime.ExtensionsHub.Market.BusyEntryID != "" {
		return
	}
	s.AgentRuntime.ExtensionsHub.Market.BusyEntryID = entry.ID
	s.AgentRuntime.ExtensionsHub.ActionError = ""
	client, mktStore, pctx := s.AgentRuntime.MarketClient, s.AgentRuntime.MarketStore, lifeCtxOrBg(s)
	go func() {
		res, err := mktStore.Install(pctx, client, entry)
		installed := mktStore.ListInstalled()
		postUI(s, func() {
			s.AgentRuntime.ExtensionsHub.Market.BusyEntryID = ""
			s.AgentRuntime.ExtensionsHub.Market.Catalog.Installed = installed
			if err != nil {
				s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
				return
			}
			if entry.Kind == coremarket.KindConnector && len(res.MCPServers) > 0 {
				if err := upsertMarketMCPServers(s, res.MCPServers); err != nil {
					s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
					return
				}
			}
			refreshAfterMarketMutation(s, "已安装："+entry.Name)
		})
	}()
}

func uninstallMarketEntry(s *state.App, entry coremarket.Entry) {
	if s == nil || s.AgentRuntime.MarketStore == nil {
		return
	}
	it, err := s.AgentRuntime.MarketStore.Uninstall(entry.ID)
	if err != nil {
		s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
		return
	}
	if it.Kind == coremarket.KindConnector {
		for _, sid := range it.ServerIDs {
			if delErr := deleteMCPServerByID(s, s.AgentRuntime.ExtBundle, sid); delErr != nil {
				log.Printf("plume: uninstall market connector %q failed: %v", sid, delErr)
			}
		}
	}
	s.AgentRuntime.ExtensionsHub.Market.Catalog.Installed = s.AgentRuntime.MarketStore.ListInstalled()
	refreshAfterMarketMutation(s, "已卸载："+entry.Name)
}
