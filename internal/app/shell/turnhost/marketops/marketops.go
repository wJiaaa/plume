// Package marketops 承载插件市场目录/README/安装卸载/自动更新与 PNG 图标异步解码流水线，供 turnhost 复用。
package marketops

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp/store"
	coremarket "plume/internal/core/commands/market"
)

// Deps 封装市场操作对 turnhost 缓存失效与 MCP 配置同步的反向回调，避免包循环依赖。
type Deps struct {
	InvalidateCache  func(*state.App)
	UpsertMCPServers func(*state.App, []store.ServerConfig) error
	DeleteMCPServer  func(*state.App, string) error
}

func postUI(s *state.App, fn func()) {
	if s != nil && s.Update != nil {
		s.Update(fn)
		return
	}
	fn()
}

func lifeCtxOrBg(s *state.App) context.Context {
	if s != nil && s.LifeCtx != nil {
		return s.LifeCtx
	}
	return context.Background()
}

// CollectProjectOptions 汇总项目列表供插件市场页按项目作用域筛选。
func CollectProjectOptions(s *state.App) []stateext.ProjectOption {
	if s == nil || len(s.Projects) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(s.Projects))
	out := make([]stateext.ProjectOption, 0, len(s.Projects))
	for _, pr := range s.Projects {
		if len(pr.Folders) == 0 {
			continue
		}
		dir := filepath.Clean(strings.TrimSpace(pr.Folders[0]))
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		name := strings.TrimSpace(pr.Name)
		if name == "" {
			name = filepath.Base(dir)
		}
		out = append(out, stateext.ProjectOption{ID: pr.ID, Name: name, Path: dir})
	}
	return out
}

// StartPromptInNewChat 切回对话流并把提示词预填到新会话输入框。
func StartPromptInNewChat(s *state.App, promptText string) {
	if s == nil {
		return
	}
	s.AgentRuntime.LeaveExtensions()
	if s.Bus.OpenSession != nil {
		s.Bus.OpenSession("")
	}
	s.PendingDraft = promptText
	s.PendingDraftSet = true
	s.PendingFocus = true
	s.PendingFocusEnd = true
}

// ClearIconNegativeCache 清理图标加载失败负缓存，并按需清除本地 file: 图标缓存。
func ClearIconNegativeCache(s *state.App, clearLocalFiles bool) {
	if s == nil {
		return
	}
	mkt := &s.AgentRuntime.ExtensionsHub.Market
	if mkt.IconsFailed != nil {
		clear(mkt.IconsFailed)
	}
	if clearLocalFiles && mkt.Icons != nil {
		for k := range mkt.Icons {
			if strings.HasPrefix(k, "file:") {
				delete(mkt.Icons, k)
			}
		}
	}
}

func refreshAfterMutation(s *state.App, deps Deps, toast string) {
	if deps.InvalidateCache != nil {
		deps.InvalidateCache(s)
	}
	if s.Bus.InvalidateAutocompleteCaches != nil {
		s.Bus.InvalidateAutocompleteCaches()
	}
	s.PushToast(ui.Toast{Title: toast, Type: "info"})
}

// SyncAutoUpdateResult 在主线程同步后台/手动批量市场更新结果（包含连接器 MCP 配置同步与缓存失效）。
func SyncAutoUpdateResult(s *state.App, deps Deps, sum coremarket.UpdateAllSummary) {
	if s == nil {
		return
	}
	if s.AgentRuntime.MarketStore != nil {
		s.AgentRuntime.ExtensionsHub.Market.Catalog.Installed = s.AgentRuntime.MarketStore.ListInstalled()
	}
	if len(sum.MCPServers) > 0 && deps.UpsertMCPServers != nil {
		if err := deps.UpsertMCPServers(s, sum.MCPServers); err != nil {
			s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
		}
	}
	if len(sum.Updated) > 0 {
		refreshAfterMutation(s, deps, fmt.Sprintf("已更新 %d 项扩展", len(sum.Updated)))
	}
}

// RunUpdateAllAsync 异步触发市场全量扩展更新检查与安装。
func RunUpdateAllAsync(s *state.App, deps Deps) {
	if s == nil || s.AgentRuntime.MarketClient == nil || s.AgentRuntime.MarketStore == nil {
		return
	}
	if s.AgentRuntime.MarketAutoUpdater == nil {
		s.AgentRuntime.MarketAutoUpdater = coremarket.NewAutoUpdater(coremarket.AutoUpdaterConfig{
			Client: s.AgentRuntime.MarketClient,
			Store:  s.AgentRuntime.MarketStore,
		})
	}
	upd, pctx := s.AgentRuntime.MarketAutoUpdater, lifeCtxOrBg(s)
	go func() {
		sum := upd.RunOnce(pctx, true)
		postUI(s, func() { SyncAutoUpdateResult(s, deps, sum) })
	}()
}

// EnsureCatalogAsync 异步拉取或命中缓存刷新市场目录，并补全缺失条目 PNG 图标。
func EnsureCatalogAsync(s *state.App, force bool) {
	if s == nil || s.AgentRuntime.MarketClient == nil || s.AgentRuntime.ExtensionsHub.Market.CatalogLoading {
		return
	}
	if !force && !s.AgentRuntime.MarketClient.NeedsRefresh() {
		snap := s.AgentRuntime.MarketClient.Cached()
		if s.AgentRuntime.MarketStore != nil {
			snap.Installed = s.AgentRuntime.MarketStore.ListInstalled()
		}
		s.AgentRuntime.ExtensionsHub.Market.Catalog = snap
		EnsureMissingIconsAsync(s, snap.Entries)
		return
	}
	if force {
		ClearIconNegativeCache(s, true)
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
			EnsureMissingIconsAsync(s, snap.Entries)
		})
	}()
}

// LoadReadmeAsync 异步加载指定市场条目的 README 详情并写入缓存。
func LoadReadmeAsync(s *state.App, entry coremarket.Entry) {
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

// InstallEntryAsync 异步安装市场条目并在连接器类目下同步 MCP 配置。
func InstallEntryAsync(s *state.App, deps Deps, entry coremarket.Entry) {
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
			if entry.Kind == coremarket.KindConnector && len(res.MCPServers) > 0 && deps.UpsertMCPServers != nil {
				if err := deps.UpsertMCPServers(s, res.MCPServers); err != nil {
					s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
					return
				}
			}
			refreshAfterMutation(s, deps, "已安装："+entry.Name)
		})
	}()
}

// UninstallEntry 卸载市场条目并回收其注册的 MCP 服务器配置。
func UninstallEntry(s *state.App, deps Deps, entry coremarket.Entry) {
	if s == nil || s.AgentRuntime.MarketStore == nil {
		return
	}
	it, err := s.AgentRuntime.MarketStore.Uninstall(entry.ID)
	if err != nil {
		s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
		return
	}
	if it.Kind == coremarket.KindConnector && deps.DeleteMCPServer != nil {
		for _, sid := range it.ServerIDs {
			if delErr := deps.DeleteMCPServer(s, sid); delErr != nil {
				log.Printf("plume: uninstall market connector %q failed: %v", sid, delErr)
			}
		}
	}
	s.AgentRuntime.ExtensionsHub.Market.Catalog.Installed = s.AgentRuntime.MarketStore.ListInstalled()
	refreshAfterMutation(s, deps, "已卸载："+entry.Name)
}
