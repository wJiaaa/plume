// external.go 实现外部托管连接器登记（经授权插件接管）与插件 .mcp.json 扫描合并，
// 提供托管只读锁策略、重名冲突保留顺序与外部源暂时不可读降级保护。
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ExternalRegistry 管理外部托管源经接管接口登记的 MCP 服务器配置。
type ExternalRegistry struct {
	mu     sync.RWMutex
	offers map[string]ServerOffer
}

// NewExternalRegistry 创建并发安全的外部托管服务注册表。
func NewExternalRegistry() *ExternalRegistry {
	return &ExternalRegistry{offers: make(map[string]ServerOffer)}
}

// Sync 整组替换某个外部登记方（如经授权插件 ID）同步的强类型 MCP 服务器配置列表。
func (r *ExternalRegistry) Sync(owner, label string, servers []ServerConfig) error {
	owner = strings.TrimSpace(owner)
	label = strings.TrimSpace(label)
	if owner == "" || label == "" {
		return errors.New("mcp store: external sync requires non-empty owner and label")
	}
	cp := make([]ServerConfig, len(servers))
	for i, srv := range servers {
		cp[i] = srv.Clone()
	}
	r.mu.Lock()
	r.offers[owner] = ServerOffer{
		Owner:   owner,
		Label:   label,
		Servers: cp,
	}
	r.mu.Unlock()
	return nil
}

// Revoke 撤回某个外部登记方的全部托管服务（如登记插件停用、撤销授权或卸载时调用）。
func (r *ExternalRegistry) Revoke(owner string) {
	r.mu.Lock()
	delete(r.offers, strings.TrimSpace(owner))
	r.mu.Unlock()
}

// Offers 按 owner 字典序返回所有外部登记快照（深拷贝避免跨协程共享切片）。
func (r *ExternalRegistry) Offers() []ServerOffer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]string, 0, len(r.offers))
	for k := range r.offers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]ServerOffer, 0, len(keys))
	for _, k := range keys {
		offer := r.offers[k]
		cp := make([]ServerConfig, len(offer.Servers))
		for i, srv := range offer.Servers {
			cp[i] = srv.Clone()
		}
		offer.Servers = cp
		out = append(out, offer)
	}
	return out
}

// OfferedServers 规范化全部外部托管源同步的强类型服务，并过滤无效项或与 taken 重名（大小写不敏感）的条目。
func OfferedServers(offers []ServerOffer, taken []ServerConfig, warn func(string)) []ServerConfig {
	var out []ServerConfig
	for _, offer := range offers {
		srvs := make([]ServerConfig, 0, len(offer.Servers))
		for _, srv := range offer.Servers {
			srvs = append(srvs, srv.Clone())
		}
		sort.Slice(srvs, func(i, j int) bool { return srvs[i].Name < srvs[j].Name })
		for _, srv := range srvs {
			name := strings.TrimSpace(srv.Name)
			if name == "" || !isValidExternalServer(srv) {
				if warn != nil {
					warn(fmt.Sprintf("%s 的 MCP 条目 %s 格式无效，已跳过", offer.Label, name))
				}
				continue
			}
			srv.Name = name
			srv.ID = fmt.Sprintf("external__%s__%s", offer.Owner, name)
			srv.Scope = ScopeUser
			srv.ManagedBy = ManagedByExternal
			srv.Plugin = offer.Label
			if hasNameOrIDConflict(srv, taken, out) {
				if warn != nil {
					warn(fmt.Sprintf("%s 的 MCP 条目 %s 和已有的服务重名，保留已有的", offer.Label, name))
				}
				continue
			}
			out = append(out, srv)
		}
	}
	return out
}

func isValidExternalServer(srv ServerConfig) bool {
	switch srv.Transport {
	case TransportStdio:
		return strings.TrimSpace(srv.Command) != ""
	case TransportHTTP, TransportSSE:
		return strings.TrimSpace(srv.URL) != ""
	default:
		return false
	}
}

// ReadPluginServers 扫描各启用插件目录下的 .mcp.json，叠加用户保存在 plugins 段的开关与占位符取值。
func ReadPluginServers(plugins []PluginDir, taken []ServerConfig, states map[string]PluginServerState, warn func(string)) []ServerConfig {
	var out []ServerConfig
	for _, pl := range plugins {
		configPath := filepath.Join(pl.Dir, ".mcp.json")
		info, err := os.Lstat(configPath)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) && warn != nil {
				warn(fmt.Sprintf("插件 %s 的 MCP 配置不可读", pl.Name))
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Size() > 256*1024 {
			if warn != nil {
				warn(fmt.Sprintf("插件 %s 的 MCP 配置不是大小受限的普通文件", pl.Name))
			}
			continue
		}
		raw, err := os.ReadFile(configPath)
		if err != nil {
			if warn != nil {
				warn(fmt.Sprintf("插件 %s 的 MCP 配置读取失败", pl.Name))
			}
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\uFEFF")), &doc); err != nil {
			if warn != nil {
				warn(fmt.Sprintf("插件 %s 的 .mcp.json 不是有效的 MCP 配置，已跳过", pl.Name))
			}
			continue
		}
		mcpServers, ok := doc["mcpServers"].(map[string]any)
		if !ok {
			if warn != nil {
				warn(fmt.Sprintf("插件 %s 的 .mcp.json 缺少 mcpServers 对象，已跳过", pl.Name))
			}
			continue
		}
		label := pl.Name
		names := make([]string, 0, len(mcpServers))
		for name := range mcpServers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			rawCfg, ok := mcpServers[name].(map[string]any)
			if !ok || strings.TrimSpace(name) == "" {
				if warn != nil {
					warn(fmt.Sprintf("插件 %s 的 MCP 条目 %s 格式无效，已跳过", pl.Name, name))
				}
				continue
			}
			id := fmt.Sprintf("plugin__%s__%s", pl.Name, name)
			srv, ok := parseDeclaredServer(name, rawCfg, id, ManagedByPlugin, label)
			if !ok {
				if warn != nil {
					warn(fmt.Sprintf("插件 %s 的 MCP 条目 %s 格式无效，已跳过", pl.Name, name))
				}
				continue
			}
			if hasNameOrIDConflict(srv, taken, out) {
				if warn != nil {
					warn(fmt.Sprintf("插件 %s 的 MCP 条目 %s 和已有的服务重名，保留已有的", pl.Name, name))
				}
				continue
			}
			srv.Plugin = pl.Name
			srv.Variables = PlaceholdersOf(srv)
			if st, exists := states[id]; exists {
				if st.Enabled != nil {
					srv.Enabled = *st.Enabled
				}
				if len(st.Env) > 0 {
					merged := maps.Clone(srv.Env)
					if merged == nil {
						merged = make(map[string]string, len(st.Env))
					}
					for k, v := range st.Env {
						merged[k] = v
					}
					srv.Env = merged
				}
			}
			out = append(out, srv)
		}
	}
	return out
}

// CanEditConfig 判断当前配置是否允许修改启动方式、名称与删除（外部托管与插件连接器均锁定）。
func CanEditConfig(s ServerConfig) bool {
	return s.ManagedBy == ManagedByNone
}

// CanToggleEnabled 判断当前配置是否允许在 Plume 中开关（外部托管由源应用控制，插件与自有可开关）。
func CanToggleEnabled(s ServerConfig) bool {
	return s.ManagedBy != ManagedByExternal
}

// CanFillVars 判断当前配置是否允许在 Plume 中填写占位符取值（外部托管锁定）。
func CanFillVars(s ServerConfig) bool {
	return s.ManagedBy != ManagedByExternal
}

func hasNameOrIDConflict(srv ServerConfig, groups ...[]ServerConfig) bool {
	low := strings.ToLower(strings.TrimSpace(srv.Name))
	for _, list := range groups {
		for _, other := range list {
			if other.ID == srv.ID || strings.ToLower(strings.TrimSpace(other.Name)) == low {
				return true
			}
		}
	}
	return false
}

// MergePluginServers 将动态插件连接器按用户优先的冲突规则合并，并叠加独立开关和变量。
func MergePluginServers(servers, taken []ServerConfig, states map[string]PluginServerState) []ServerConfig {
	var out []ServerConfig
	for _, config := range servers {
		if hasNameOrIDConflict(config, taken, out) {
			continue
		}
		config.Variables = PlaceholdersOf(config)
		if state, ok := states[config.ID]; ok {
			if state.Enabled != nil {
				config.Enabled = *state.Enabled
			}
			if config.Env == nil {
				config.Env = make(map[string]string)
			}
			maps.Copy(config.Env, state.Env)
		}
		out = append(out, config)
	}
	return out
}
