// extensions_hub_cache.go 提供扩展中心 2s TTL/世代号快照缓存、MCP 用户级 Vault 加密读写与项目级明文机密拦截。
package turnhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/turnhost/marketops"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	toolsext "plume/internal/core/agent/tools/ext"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/skills"
)

const extensionsHubCacheTTL = 2 * time.Second

type extensionsHubSnapshot struct {
	cwd           string
	cacheGen      uint64
	fetchedAt     time.Time
	valid         bool
	skillRes      skills.SkillLoadResult
	userCfg       store.ConfigFile
	projSrvs      []store.ServerConfig
	extSrvs       []store.ServerConfig
	plugins       []stateext.PluginReserveEntry
	pluginSources []coremarket.ResolvedPluginSource
	pluginMeta    map[string]stateext.InstalledPluginMeta
	connectors    []stateext.ConnectorItem
}

func cachedHubSnapshot(th *Host) *extensionsHubSnapshot {
	if th != nil && th.extHubCache != nil {
		return th.extHubCache
	}
	return &extensionsHubSnapshot{}
}

var extHubCacheGen atomic.Uint64

// ExtensionsHubCacheGen 返回扩展中心快照缓存当前单调递增世代号（无锁只读查询）。
func ExtensionsHubCacheGen() uint64 {
	return extHubCacheGen.Load()
}

// InvalidateExtensionsHubCache 递增扩展中心快照缓存世代号并推进 ExtHubRev，下次渲染重新加载技能、MCP 与图标缓存。
func InvalidateExtensionsHubCache(s *state.App) {
	if s == nil {
		return
	}
	// 因为失效触发点分布于壳层、插件动作与市场异步回调，所以经包级原子世代号驱动 turnhost.Host.extHubCache
	// 与图标负缓存在下次 loadExtensionsHubSnapshot 时失效（零互斥锁）。
	extHubCacheGen.Add(1)
	s.PluginsSignals().BumpExtHub()
}

func loadExtensionsHubSnapshot(s *state.App, th *Host, cwd string) *extensionsHubSnapshot {
	if s == nil {
		return &extensionsHubSnapshot{}
	}
	cleanCWD := strings.TrimSpace(cwd)
	now := time.Now()
	wantGen := ExtensionsHubCacheGen()
	if th != nil && th.extHubCache != nil {
		cache := th.extHubCache
		if cache.valid && cache.cacheGen == wantGen && cache.cwd == cleanCWD && now.Sub(cache.fetchedAt) < extensionsHubCacheTTL {
			return cache
		}
	}
	if th != nil && th.extHubIconGen != wantGen {
		th.extHubIconGen = wantGen
		// 因为 InvalidateExtensionsHubCache 不持有 Host 指针，所以在世代号推进后的首次重建无信号清理图标负缓存与 file: 图标，
		// 避免在视图构建期间再次 BumpExtHub 触发多余重绘。
		marketops.ResetIconCache(&th.extensionsHub, true)
	}

	var b *toolsext.Bundle
	if s.RT != nil && s.RT.Ext != nil {
		b = s.RT.Ext.ExtBundle
	}
	skillRes := loadSkillsForWorkspace(b, cleanCWD)
	userCfg, projSrvs, extSrvs := loadMCPConfigs(s)
	plugins := stateext.PluginEntriesFromConfig(userCfg)
	connectors := buildConnectorItems(s, b, userCfg, projSrvs, extSrvs)

	pluginSources := coremarket.ResolvePluginSources(s.DataDir, os.Getenv("PLUME_PLUGIN_PATHS"), nil, coremarket.DefaultHostSDKVersion)
	snap := &extensionsHubSnapshot{
		cwd:           cleanCWD,
		cacheGen:      wantGen,
		fetchedAt:     now,
		valid:         true,
		skillRes:      skillRes,
		userCfg:       userCfg,
		projSrvs:      projSrvs,
		extSrvs:       extSrvs,
		plugins:       plugins,
		pluginSources: pluginSources,
		pluginMeta:    collectInstalledPluginMeta(s, th, pluginSources),
		connectors:    connectors,
	}
	if th != nil {
		th.extHubCache = snap
	}
	marketops.LoadLocalBundleIconsAsync(s, th.ExtensionsHub(), skillRes, snap.pluginSources, func() { syncExtensionsHub(s, th) })
	return snap
}

func readUserMCPConfig(s *state.App, path string) (store.ConfigFile, error) {
	cfg, err := store.ReadConfigFile(path)
	if err != nil {
		return store.ConfigFile{}, err
	}
	if s == nil || s.RT.Ext.ExtBundle == nil || s.RT.Ext.ExtBundle.Vault == nil {
		return cfg, nil
	}
	v := s.RT.Ext.ExtBundle.Vault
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
	if s != nil && s.RT.Ext.ExtBundle != nil && s.RT.Ext.ExtBundle.Vault != nil {
		v := s.RT.Ext.ExtBundle.Vault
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

func cancelMCPOAuthLogin(th *Host, serverID string, notify func()) error {
	if hub := th.ExtensionsHub(); hub != nil {
		hub.CancelOAuth(serverID)
	}
	if notify != nil {
		notify()
	}
	return nil
}

func triggerMCPOAuthLogin(s *state.App, th *Host, b *toolsext.Bundle, serverID string, notify func()) error {
	hub := th.ExtensionsHub()
	if hub == nil {
		return errors.New("扩展中心状态未初始化")
	}
	if b == nil || b.MCP == nil {
		return errors.New("MCP 运行时未初始化")
	}
	if hub.IsOAuthInFlight(serverID) {
		return nil
	}
	srv, ok := findMCPServerConfig(s, serverID)
	if !ok {
		return fmt.Errorf("未找到 MCP 服务器：%s", serverID)
	}
	parentCtx := context.Background()
	if s.RT != nil && s.RT.LifeCtx != nil {
		parentCtx = s.RT.LifeCtx
	}
	ctx, cancel := context.WithTimeout(parentCtx, 5*time.Minute)
	gen := hub.BeginOAuth(serverID, cancel)
	notify()
	openAuthURL := mygo.Shell.OpenExternal
	if th != nil && th.OpenURL != nil {
		openURL := th.OpenURL
		rt := s.RT
		// 因为 LoginDefault 在后台协程执行，而宿主 OpenURL 涉及主线程窗口与外链路由，
		// 所以经 Runtime.CallUI 切回主线程以统一复用协议校验、原生打开及单测替身，并响应 ctx 取消。
		openAuthURL = func(rawURL string) error {
			var openErr error
			if !rt.CallUI(ctx, func() {
				openErr = openURL(rawURL, "", true)
			}) {
				if err := ctx.Err(); err != nil {
					return err
				}
				return context.Canceled
			}
			return openErr
		}
	}
	run := func() {
		defer cancel()
		_, err := b.MCP.LoginDefault(ctx, srv, openAuthURL)
		postUI(s, func() {
			// 仅当未启动新一代登录流时才清理在途状态与提示，避免取消后立即重连被旧协程误清状态。
			if !hub.FinishOAuth(serverID, gen) {
				return
			}
			InvalidateExtensionsHubCache(s)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					hub.ActionError = err.Error()
				}
			} else {
				hub.ActionError = ""
				s.PushToast(ui.Toast{Title: "已完成 OAuth 授权并重新连接：" + srv.Name, Type: "success"})
			}
			syncExtensionsHub(s, th)
		})
	}
	if s.RT != nil {
		s.RT.Spawn(run)
	} else {
		go run()
	}
	return nil
}

func triggerMCPOAuthLogout(s *state.App, th *Host, b *toolsext.Bundle, serverID string, notify func()) error {
	hub := th.ExtensionsHub()
	if hub == nil {
		return errors.New("扩展中心状态未初始化")
	}
	if b == nil || b.MCP == nil {
		return errors.New("MCP 运行时未初始化")
	}
	if hub.IsOAuthInFlight(serverID) {
		return nil
	}
	srv, ok := findMCPServerConfig(s, serverID)
	if !ok {
		return fmt.Errorf("未找到 MCP 服务器：%s", serverID)
	}
	hub.SetOAuthInFlight(serverID, true)
	notify()
	parentCtx := s.RT.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	runLogout := func() {
		ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
		defer cancel()
		err := b.MCP.Logout(ctx, srv)
		postUI(s, func() {
			hub.SetOAuthInFlight(serverID, false)
			InvalidateExtensionsHubCache(s)
			if err != nil {
				hub.ActionError = err.Error()
			} else {
				hub.ActionError = ""
				s.PushToast(ui.Toast{Title: "已退出 OAuth 授权：" + srv.Name, Type: "success"})
			}
			syncExtensionsHub(s, th)
		})
	}
	if s.RT != nil {
		s.RT.Spawn(runLogout)
	} else {
		go runLogout()
	}
	return nil
}

func savePluginMCPVars(s *state.App, serverID string, vars []mcp.VarDraft) error {
	userPath := userMCPConfigPath(s)
	if userPath == "" {
		return errors.New("数据目录不可用，无法保存插件连接器变量")
	}
	cfg, err := readUserMCPConfig(s, userPath)
	if err != nil {
		return err
	}
	if cfg.Plugins == nil {
		cfg.Plugins = map[string]store.PluginServerState{}
	}
	ps := cfg.Plugins[serverID]
	if ps.Env == nil {
		ps.Env = map[string]string{}
	}
	for _, vd := range vars {
		name := strings.TrimSpace(vd.Name)
		if name == "" || vd.Value == nil {
			continue
		}
		if strings.TrimSpace(*vd.Value) == "" {
			delete(ps.Env, name)
		} else {
			ps.Env[name] = *vd.Value
		}
	}
	cfg.Plugins[serverID] = ps
	if err := writeUserMCPConfig(s, userPath, cfg); err != nil {
		return err
	}
	SyncMCPServersForApp(s, true)
	return nil
}

func reconnectMCPServer(s *state.App, th *Host, b *toolsext.Bundle, serverID string, notify func()) error {
	rt := s.RT
	parentCtx := rt.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	hub := th.ExtensionsHub()
	run := func(async bool) {
		ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
		defer cancel()
		err := b.MCP.Reconnect(ctx, serverID)
		finish := func() {
			InvalidateExtensionsHubCache(s)
			if hub != nil {
				if err != nil {
					hub.ActionError = err.Error()
				} else {
					hub.ActionError = ""
				}
			}
			syncExtensionsHub(s, th)
		}
		if async {
			rt.Dispatch(finish)
			return
		}
		finish()
	}
	if !rt.HasDispatch() {
		run(false)
	} else {
		rt.Spawn(func() { run(true) })
	}
	notify()
	return nil
}
