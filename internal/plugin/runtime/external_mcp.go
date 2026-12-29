// external_mcp.go 实现 v2.7 强类型外部托管 MCP 批量同步（plume.mcp/sync）、租约隔离回收与显式用户授权桥接。
package pluginruntime

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	mcpstore "plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	maxExternalMCPServersPerPlugin = 64
	maxExternalMCPLabelRunes       = 64
	maxExternalMCPNameRunes        = 128
)

type externalMCPEntry struct {
	offer       mcpstore.ServerOffer
	instanceGen uint64
}

// SetInitialExternalMCPGrants 注入冷启动外部托管 MCP 授权持久化回放函数（应在 StartAsync/Refresh 前调用）。
func (rt *Runtime) SetInitialExternalMCPGrants(fn func(pluginID string) bool) {
	if rt == nil || rt.host == nil {
		return
	}
	rt.host.SetInitialExternalMCPGrants(fn)
}

// ExternalMCPGranted 返回指定插件当前是否已获得用户显式授予的外部托管 MCP 权限。
func (rt *Runtime) ExternalMCPGranted(pluginID string) bool {
	if rt == nil || rt.host == nil {
		return false
	}
	return rt.host.ExternalMCPGranted(pluginID)
}

// SetExternalMCPGranted 显式授予或撤销指定插件的外部托管 MCP 权限。
func (rt *Runtime) SetExternalMCPGranted(pluginID string, granted bool) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin runtime unavailable")
	}
	return rt.host.SetExternalMCPGranted(pluginID, granted)
}

// ExternalMCPOffers 返回按外部登记插件 ID 排序的外部只读托管 MCP 快照。
func (rt *Runtime) ExternalMCPOffers() []mcpstore.ServerOffer {
	if rt == nil {
		return nil
	}
	rt.toolSync.mu.RLock()
	defer rt.toolSync.mu.RUnlock()
	if len(rt.toolSync.externalMCP) == 0 {
		return nil
	}
	keys := make([]string, 0, len(rt.toolSync.externalMCP))
	for pid := range rt.toolSync.externalMCP {
		keys = append(keys, pid)
	}
	sort.Strings(keys)
	out := make([]mcpstore.ServerOffer, 0, len(keys))
	for _, pid := range keys {
		offer := rt.toolSync.externalMCP[pid].offer
		srvs := make([]mcpstore.ServerConfig, len(offer.Servers))
		for i, srv := range offer.Servers {
			srvs[i] = srv.Clone()
		}
		offer.Servers = srvs
		out = append(out, offer)
	}
	return out
}

func (rt *Runtime) callExternalMCPSync(
	caller capgate.CallerIdentity,
	req pluginapi.ServiceCallRequest,
) (pluginapi.ServiceCallResponse, error) {
	if err := capgate.CheckAccess(caller, pluginapi.CapMCPExternalManage, pluginapi.MCPServiceMethodSync, nil); err != nil {
		return pluginapi.ServiceCallResponse{}, err
	}
	var payload pluginapi.MCPSyncRequest
	if err := capimpl.DecodePayload(req.Payload, &payload); err != nil {
		return pluginapi.ServiceCallResponse{}, err
	}
	label := strings.TrimSpace(payload.SourceLabel)
	if label == "" || utf8.RuneCountInString(label) > maxExternalMCPLabelRunes || strings.ContainsAny(label, "\r\n\t") {
		return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "external mcp sourceLabel must be non-empty single-line text within 64 runes")
	}
	if len(payload.Servers) > maxExternalMCPServersPerPlugin {
		return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "external mcp server count exceeds 64 limit")
	}
	pid, gen := caller.PluginID, caller.InstanceGen
	servers, err := convertExternalMCPSpecs(pid, label, payload.Servers)
	if err != nil {
		return pluginapi.ServiceCallResponse{}, err
	}

	if gen > 0 {
		enabled := rt.IsPluginEnabled(pid)
		rt.toolSync.mu.RLock()
		existing, hasExisting := rt.toolSync.externalMCP[pid]
		rt.toolSync.mu.RUnlock()
		if !enabled {
			return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "connector owner is disabled")
		}
		if hasExisting && existing.instanceGen > gen {
			return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance superseded")
		}
		// 必须先绑定运行实例租约再提交 externalMCP，确保停用或崩溃后自动撤回外部托管连接器。
		if !rt.registerLeaseCleanupUnique(pid, gen, "external_mcp", func() {
			rt.clearExternalMCPForInstance(pid, gen)
		}) {
			return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance already stopped")
		}
	}

	changed, err := rt.commitExternalMCP(pid, label, gen, servers)
	if err != nil {
		return pluginapi.ServiceCallResponse{}, err
	}
	if changed != nil {
		changed()
	}
	raw, err := json.Marshal(map[string]any{"ok": true})
	return pluginapi.ServiceCallResponse{Data: raw}, err
}

func (rt *Runtime) commitExternalMCP(pid, label string, gen uint64, servers []mcpstore.ServerConfig) (func(), error) {
	// 遵循单向锁序 leases.mu -> catalog.mu -> toolSync.mu，确认租约未撤销的同时原子提交写入。
	unlockLease, active := rt.leases.lockIfActive(pid, gen)
	if !active {
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance already stopped")
	}
	defer unlockLease()

	rt.catalog.mu.RLock()
	defer rt.catalog.mu.RUnlock()
	if _, enabled := rt.catalog.activePlugins[pid]; !enabled {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "connector owner is disabled")
	}

	rt.toolSync.mu.Lock()
	defer rt.toolSync.mu.Unlock()
	if gen > 0 {
		if existing, ok := rt.toolSync.externalMCP[pid]; ok && existing.instanceGen > gen {
			return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance superseded")
		}
	}
	if rt.toolSync.externalMCP == nil {
		rt.toolSync.externalMCP = make(map[string]externalMCPEntry)
	}
	rt.toolSync.externalMCP[pid] = externalMCPEntry{
		offer: mcpstore.ServerOffer{
			Owner:   pid,
			Label:   label,
			Servers: servers,
		},
		instanceGen: gen,
	}
	return rt.toolSync.hostServices.Changed, nil
}

func convertExternalMCPSpecs(owner, label string, specs []pluginapi.MCPServerSpec) ([]mcpstore.ServerConfig, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	out := make([]mcpstore.ServerConfig, 0, len(specs))
	seen := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		name := strings.TrimSpace(spec.Name)
		if name == "" || utf8.RuneCountInString(name) > maxExternalMCPNameRunes || strings.ContainsAny(name, "\r\n\t\x00") {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "external mcp server name must be non-empty single-line text within 128 runes")
		}
		normName := strings.ToLower(name)
		if _, dup := seen[normName]; dup {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("duplicate external mcp server name %q", name))
		}
		seen[normName] = struct{}{}

		enabled := true
		if spec.Enabled != nil {
			enabled = *spec.Enabled
		}
		srv := mcpstore.ServerConfig{
			ID:            fmt.Sprintf("external__%s__%s", owner, name),
			Name:          name,
			Enabled:       enabled,
			TrustReadOnly: spec.TrustReadOnly,
			Scope:         mcpstore.ScopeUser,
			ManagedBy:     mcpstore.ManagedByExternal,
			Plugin:        label,
		}
		switch mcpstore.TransportKind(strings.ToLower(strings.TrimSpace(spec.Transport))) {
		case mcpstore.TransportStdio:
			cmd := strings.TrimSpace(spec.Command)
			if cmd == "" || strings.ContainsAny(cmd, "\r\n\x00") {
				return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("external mcp stdio server %q requires command", name))
			}
			srv.Transport = mcpstore.TransportStdio
			srv.Command = cmd
			if len(spec.Args) > 0 {
				srv.Args = append([]string(nil), spec.Args...)
			}
			if len(spec.Env) > 0 {
				srv.Env = maps.Clone(spec.Env)
			}
		case mcpstore.TransportHTTP:
			u, err := validateExternalMCPURL(name, spec.URL)
			if err != nil {
				return nil, err
			}
			srv.Transport = mcpstore.TransportHTTP
			srv.URL = u
			if len(spec.Headers) > 0 {
				srv.Headers = maps.Clone(spec.Headers)
			}
		case mcpstore.TransportSSE:
			u, err := validateExternalMCPURL(name, spec.URL)
			if err != nil {
				return nil, err
			}
			srv.Transport = mcpstore.TransportSSE
			srv.URL = u
			if len(spec.Headers) > 0 {
				srv.Headers = maps.Clone(spec.Headers)
			}
		default:
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("external mcp server %q has unsupported transport %q", name, spec.Transport))
		}
		out = append(out, srv)
	}
	return out, nil
}

func validateExternalMCPURL(name, raw string) (string, error) {
	u := strings.TrimSpace(raw)
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("external mcp server %q requires valid http/https url", name))
	}
	return u, nil
}

func (rt *Runtime) clearExternalMCPForInstance(pluginID string, instanceGen uint64) {
	if rt == nil || instanceGen == 0 {
		return
	}
	rt.toolSync.mu.Lock()
	entry, ok := rt.toolSync.externalMCP[pluginID]
	removed := false
	if ok && entry.instanceGen == instanceGen {
		delete(rt.toolSync.externalMCP, pluginID)
		removed = true
	}
	changed := rt.toolSync.hostServices.Changed
	rt.toolSync.mu.Unlock()
	if removed && changed != nil {
		changed()
	}
}

func (rt *Runtime) handleExternalMCPGrantChanged(pluginID string, granted bool) {
	if rt == nil || granted {
		return
	}
	rt.toolSync.mu.Lock()
	_, had := rt.toolSync.externalMCP[pluginID]
	delete(rt.toolSync.externalMCP, pluginID)
	changed := rt.toolSync.hostServices.Changed
	rt.toolSync.mu.Unlock()
	if had && changed != nil {
		changed()
	}
}

func (rt *Runtime) clearDynamicMCP(pluginID string) func() {
	rt.toolSync.mu.Lock()
	had := len(rt.toolSync.dynamicMCP[pluginID]) > 0
	delete(rt.toolSync.dynamicMCP, pluginID)
	if _, ok := rt.toolSync.externalMCP[pluginID]; ok {
		had = true
		delete(rt.toolSync.externalMCP, pluginID)
	}
	changed := rt.toolSync.hostServices.Changed
	rt.toolSync.mu.Unlock()
	if had {
		return changed
	}
	return nil
}

func (rt *Runtime) clearDynamicMCPForInstanceEntry(pluginID string, instanceGen uint64, name string) {
	if rt == nil || instanceGen == 0 {
		return
	}
	rt.toolSync.mu.Lock()
	entries := rt.toolSync.dynamicMCP[pluginID]
	entry, ok := entries[name]
	removed := false
	if ok && entry.instanceGen == instanceGen {
		delete(entries, name)
		if len(entries) == 0 {
			delete(rt.toolSync.dynamicMCP, pluginID)
		}
		removed = true
	}
	changed := rt.toolSync.hostServices.Changed
	rt.toolSync.mu.Unlock()
	if removed && changed != nil {
		changed()
	}
}

func (rt *Runtime) clearDynamicMCPForInstance(pluginID string, instanceGen uint64) {
	if rt == nil || instanceGen == 0 {
		return
	}
	rt.toolSync.mu.Lock()
	entries := rt.toolSync.dynamicMCP[pluginID]
	removed := false
	for name, entry := range entries {
		if entry.instanceGen == instanceGen {
			delete(entries, name)
			removed = true
		}
	}
	if removed && len(entries) == 0 {
		delete(rt.toolSync.dynamicMCP, pluginID)
	}
	if extEntry, ok := rt.toolSync.externalMCP[pluginID]; ok && extEntry.instanceGen == instanceGen {
		delete(rt.toolSync.externalMCP, pluginID)
		removed = true
	}
	changed := rt.toolSync.hostServices.Changed
	rt.toolSync.mu.Unlock()
	if removed && changed != nil {
		changed()
	}
}

// ClearPluginServiceResources 回收指定插件动态登记与外部托管的全部连接器。
func (rt *Runtime) ClearPluginServiceResources(pluginID string) {
	if rt == nil {
		return
	}
	if cb := rt.clearDynamicMCP(pluginID); cb != nil {
		cb()
	}
}
