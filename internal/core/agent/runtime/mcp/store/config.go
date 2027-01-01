// config.go 实现用户级 servers.json 与项目级 .mcp.json/.plume/mcp.json 的无损持久化。
// 严格保留 plugins 配置段、无法识别的 transport/未知结构以及全部顶层/条目未知 JSON 字段，0600 原子写盘。
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"plume/internal/infra/storage/atomicfile"
)

// ErrConfigBroken 表示磁盘 JSON 配置文件语法损坏，写操作必须拒绝以避免覆写丢失。
var ErrConfigBroken = errors.New("mcp store: config json is corrupted")

// ReadConfigFile 读取用户级 servers.json，无损保留 plugins 段、未知字段与无法识别的传输/条目结构。
// 文件不存在时返回空配置且 error 为 nil；JSON 语法损坏返回 ErrConfigBroken。
func ReadConfigFile(path string) (ConfigFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ConfigFile{
				Servers: []ServerConfig{},
				Plugins: map[string]PluginServerState{},
			}, nil
		}
		return ConfigFile{}, fmt.Errorf("mcp store: read %s: %w", path, err)
	}
	cleaned := strings.TrimPrefix(string(raw), "\uFEFF")
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(cleaned), &top); err != nil {
		return ConfigFile{}, fmt.Errorf("%w: %v", ErrConfigBroken, err)
	}

	cfg := ConfigFile{
		Servers:          []ServerConfig{},
		Plugins:          map[string]PluginServerState{},
		Extra:            make(map[string]json.RawMessage),
		PreservedPlugins: make(map[string]json.RawMessage),
	}
	for k, v := range top {
		switch k {
		case "servers":
			var rawList []json.RawMessage
			if json.Unmarshal(v, &rawList) == nil {
				for _, item := range rawList {
					if srv, ok := parseServerRecord(item); ok {
						srv.Scope = ScopeUser
						cfg.Servers = append(cfg.Servers, srv)
					} else {
						// 无法识别的 transport（如未来版本协议）或未知结构原样保留，写回时不丢弃。
						cfg.PreservedServers = append(cfg.PreservedServers, append(json.RawMessage(nil), item...))
					}
				}
			} else {
				cfg.Extra[k] = append(json.RawMessage(nil), v...)
			}
		case "plugins":
			var rawPlugins map[string]json.RawMessage
			if json.Unmarshal(v, &rawPlugins) == nil {
				for pid, rawState := range rawPlugins {
					if st, ok := parsePluginState(rawState); ok {
						cfg.Plugins[pid] = st
					} else {
						cfg.PreservedPlugins[pid] = append(json.RawMessage(nil), rawState...)
					}
				}
			} else {
				cfg.Extra[k] = append(json.RawMessage(nil), v...)
			}
		default:
			cfg.Extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	if len(cfg.Extra) == 0 {
		cfg.Extra = nil
	}
	if len(cfg.PreservedPlugins) == 0 {
		cfg.PreservedPlugins = nil
	}
	return cfg, nil
}

// WriteConfigFile 将用户级 ConfigFile 原子写入磁盘（0600），完整保留 plugins 配置段、未知字段及无法识别的原始条目。
func WriteConfigFile(path string, cfg ConfigFile) error {
	top := make(map[string]any, len(cfg.Extra)+2)
	for k, v := range cfg.Extra {
		if k != "servers" && k != "plugins" {
			top[k] = v
		}
	}

	if len(cfg.Servers) == 0 && len(cfg.PreservedServers) == 0 {
		if rawSrv, ok := cfg.Extra["servers"]; ok {
			top["servers"] = rawSrv
		} else {
			top["servers"] = []json.RawMessage{}
		}
	} else {
		servers := make([]json.RawMessage, 0, len(cfg.Servers)+len(cfg.PreservedServers))
		writtenIDs := make(map[string]bool, len(cfg.Servers))
		for _, s := range cfg.Servers {
			raw, err := marshalServerRecord(s)
			if err != nil {
				return err
			}
			servers = append(servers, raw)
			if s.ID != "" {
				writtenIDs[s.ID] = true
			}
		}
		for _, raw := range cfg.PreservedServers {
			if id := rawServerID(raw); id != "" && writtenIDs[id] {
				continue
			}
			servers = append(servers, append(json.RawMessage(nil), raw...))
		}
		top["servers"] = servers
	}

	if len(cfg.Plugins) == 0 && len(cfg.PreservedPlugins) == 0 {
		if rawPlug, ok := cfg.Extra["plugins"]; ok {
			top["plugins"] = rawPlug
		} else {
			top["plugins"] = map[string]json.RawMessage{}
		}
	} else {
		pluginsObj := make(map[string]json.RawMessage, len(cfg.Plugins)+len(cfg.PreservedPlugins))
		for pid, raw := range cfg.PreservedPlugins {
			pluginsObj[pid] = append(json.RawMessage(nil), raw...)
		}
		for pid, st := range cfg.Plugins {
			raw, err := marshalPluginState(st)
			if err != nil {
				return err
			}
			pluginsObj[pid] = raw
		}
		top["plugins"] = pluginsObj
	}

	encoded, err := json.MarshalIndent(top, "", "\t")
	if err != nil {
		return fmt.Errorf("mcp store: marshal config: %w", err)
	}
	encoded = append(encoded, '\n')
	if err := atomicfile.EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return fmt.Errorf("mcp store: mkdir %s: %w", filepath.Dir(path), err)
	}
	return atomicfile.WritePrivate(path, encoded)
}

// ReadProjectServers 读取项目级 MCP 配置（优先 <project>/.plume/mcp.json，其次 <project>/.mcp.json）。
// 兼容 Claude 格式 {"mcpServers": {...}} 与 Plume 格式 {"servers": [...]}，按键字典序读取确保结果确定性。
func ReadProjectServers(projectRoot string) ([]ServerConfig, map[string]json.RawMessage, error) {
	if strings.TrimSpace(projectRoot) == "" {
		return nil, nil, nil
	}
	candidates := []string{
		filepath.Join(projectRoot, ".plume", "mcp.json"),
		filepath.Join(projectRoot, ".mcp.json"),
	}
	var out []ServerConfig
	var primaryExtra map[string]json.RawMessage
	seen := make(map[string]bool)

	for _, p := range candidates {
		raw, err := os.ReadFile(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, nil, fmt.Errorf("mcp store: read project config %s: %w", p, err)
		}
		cleaned := strings.TrimPrefix(string(raw), "\uFEFF")
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(cleaned), &doc); err != nil {
			return nil, nil, fmt.Errorf("%w (%s): %v", ErrConfigBroken, p, err)
		}
		if primaryExtra == nil {
			primaryExtra = make(map[string]json.RawMessage)
			for k, v := range doc {
				if k != "mcpServers" && k != "servers" {
					primaryExtra[k] = v
				}
			}
		}
		if rawMap, ok := doc["mcpServers"]; ok {
			var entries map[string]any
			if json.Unmarshal(rawMap, &entries) == nil {
				names := make([]string, 0, len(entries))
				for name := range entries {
					names = append(names, name)
				}
				sort.Strings(names)
				for _, name := range names {
					low := strings.ToLower(strings.TrimSpace(name))
					if low == "" || seen[low] {
						continue
					}
					if m, ok := entries[name].(map[string]any); ok {
						if srv, ok := parseDeclaredServer(name, m, "project__"+name, ManagedByNone, ""); ok {
							srv.Scope = ScopeProject
							seen[low] = true
							out = append(out, srv)
						}
					}
				}
			}
		}
		if rawList, ok := doc["servers"]; ok {
			var list []json.RawMessage
			if json.Unmarshal(rawList, &list) == nil {
				for _, item := range list {
					if srv, ok := parseServerRecord(item); ok {
						low := strings.ToLower(strings.TrimSpace(srv.Name))
						if seen[low] {
							continue
						}
						srv.Scope = ScopeProject
						seen[low] = true
						out = append(out, srv)
					}
				}
			}
		}
	}
	if len(primaryExtra) == 0 {
		primaryExtra = nil
	}
	return out, primaryExtra, nil
}

// WriteProjectServers 将项目级服务器列表以 Claude 兼容格式写入 <project>/.mcp.json，
// 同时无损保留原有未知顶层字段、plugins 段及 mcpServers 中无法识别的传输/结构条目。
func WriteProjectServers(projectRoot string, servers []ServerConfig) error {
	if strings.TrimSpace(projectRoot) == "" {
		return errors.New("mcp store: empty project root")
	}
	path := filepath.Join(projectRoot, ".mcp.json")
	top := make(map[string]any)
	preservedEntries := make(map[string]json.RawMessage)
	if raw, err := os.ReadFile(path); err == nil {
		var existing map[string]json.RawMessage
		if jerr := json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\uFEFF")), &existing); jerr != nil {
			return fmt.Errorf("%w: %v", ErrConfigBroken, jerr)
		}
		for k, v := range existing {
			if k != "mcpServers" {
				top[k] = v
				continue
			}
			var existingServers map[string]json.RawMessage
			if json.Unmarshal(v, &existingServers) == nil {
				for name, rawEntry := range existingServers {
					var obj map[string]any
					if json.Unmarshal(rawEntry, &obj) != nil {
						preservedEntries[name] = append(json.RawMessage(nil), rawEntry...)
						continue
					}
					if _, ok := parseDeclaredServer(name, obj, "project__"+name, ManagedByNone, ""); !ok {
						preservedEntries[name] = append(json.RawMessage(nil), rawEntry...)
					}
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	mcpServers := make(map[string]any, len(servers)+len(preservedEntries))
	for name, rawEntry := range preservedEntries {
		mcpServers[name] = rawEntry
	}
	for _, s := range servers {
		entry := make(map[string]any)
		for k, v := range s.Extra {
			entry[k] = v
		}
		entry["type"] = string(s.Transport)
		if !s.Enabled {
			entry["disabled"] = true
		}
		if s.Transport == TransportStdio {
			entry["command"] = s.Command
			if len(s.Args) > 0 {
				entry["args"] = s.Args
			}
			if len(s.Env) > 0 {
				entry["env"] = s.Env
			}
		} else {
			entry["url"] = s.URL
			if len(s.Headers) > 0 {
				entry["headers"] = s.Headers
			}
			if len(s.Env) > 0 {
				entry["env"] = s.Env
			}
		}
		if s.TrustReadOnly {
			entry["trustReadOnly"] = true
		}
		if s.Pinned {
			entry["pinned"] = true
		}
		if s.PerSession {
			entry["perSession"] = true
		}
		mcpServers[s.Name] = entry
	}
	top["mcpServers"] = mcpServers

	encoded, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return atomicfile.WritePrivate(path, encoded)
}
