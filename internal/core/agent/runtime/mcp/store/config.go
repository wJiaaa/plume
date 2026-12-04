// config.go 实现用户级 servers.json 与项目级 .mcp.json/.plume/mcp.json 的无损持久化、草稿校验与启动键计算。
// 严格保留 plugins 配置段与全部顶层/条目未知 JSON 字段，0600 原子写盘。
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	// ErrConfigBroken 表示磁盘 JSON 配置文件语法损坏，写操作必须拒绝以避免覆写丢失。
	ErrConfigBroken = errors.New("mcp store: config json is corrupted")
	httpURLRe       = regexp.MustCompile(`^https?://\S+$`)
)

// ReadConfigFile 读取用户级 servers.json，无损保留 plugins 段与全部未知字段。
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
		Servers: []ServerConfig{},
		Plugins: map[string]PluginServerState{},
		Extra:   make(map[string]json.RawMessage),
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
					}
				}
			}
		case "plugins":
			var rawPlugins map[string]json.RawMessage
			if json.Unmarshal(v, &rawPlugins) == nil {
				for pid, rawState := range rawPlugins {
					if st, ok := parsePluginState(rawState); ok {
						cfg.Plugins[pid] = st
					}
				}
			}
		default:
			cfg.Extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	if len(cfg.Extra) == 0 {
		cfg.Extra = nil
	}
	return cfg, nil
}

// WriteConfigFile 将用户级 ConfigFile 原子写入磁盘（0600），完整保留 plugins 配置段及所有未知字段。
func WriteConfigFile(path string, cfg ConfigFile) error {
	top := make(map[string]any, len(cfg.Extra)+2)
	for k, v := range cfg.Extra {
		if k != "servers" && k != "plugins" {
			top[k] = v
		}
	}
	servers := make([]json.RawMessage, 0, len(cfg.Servers))
	for _, s := range cfg.Servers {
		raw, err := marshalServerRecord(s)
		if err != nil {
			return err
		}
		servers = append(servers, raw)
	}
	top["servers"] = servers

	// 始终预留 plugins 段：若有条目或原先即存在 plugins，则无损序列化每个条目及其未知字段。
	pluginsObj := make(map[string]json.RawMessage, len(cfg.Plugins))
	for pid, st := range cfg.Plugins {
		raw, err := marshalPluginState(st)
		if err != nil {
			return err
		}
		pluginsObj[pid] = raw
	}
	top["plugins"] = pluginsObj

	encoded, err := json.MarshalIndent(top, "", "\t")
	if err != nil {
		return fmt.Errorf("mcp store: marshal config: %w", err)
	}
	encoded = append(encoded, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("mcp store: mkdir %s: %w", filepath.Dir(path), err)
	}
	return writeFilePrivateAtomic(path, encoded)
}

// ReadProjectServers 读取项目级 MCP 配置（优先 <project>/.plume/mcp.json，其次 <project>/.mcp.json）。
// 兼容 Claude 格式 {"mcpServers": {...}} 与 Plume 格式 {"servers": [...]}，同名以后者不覆盖前者。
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
				for name, cfgRaw := range entries {
					low := strings.ToLower(strings.TrimSpace(name))
					if low == "" || seen[low] {
						continue
					}
					if m, ok := cfgRaw.(map[string]any); ok {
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

// WriteProjectServers 将项目级服务器列表以 Claude 兼容格式写入 <project>/.mcp.json，同时保留原有未知顶层字段与 plugins 段。
func WriteProjectServers(projectRoot string, servers []ServerConfig) error {
	if strings.TrimSpace(projectRoot) == "" {
		return errors.New("mcp store: empty project root")
	}
	path := filepath.Join(projectRoot, ".mcp.json")
	top := make(map[string]any)
	if raw, err := os.ReadFile(path); err == nil {
		var existing map[string]json.RawMessage
		if jerr := json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\uFEFF")), &existing); jerr != nil {
			return fmt.Errorf("%w: %v", ErrConfigBroken, jerr)
		}
		for k, v := range existing {
			if k != "mcpServers" {
				top[k] = v
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	mcpServers := make(map[string]any, len(servers))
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
	return writeFilePrivateAtomic(path, encoded)
}

// LaunchKey 计算影响连接生命周期的启动键：仅当传输协议、命令/参数/URL/头/变量变化时才改变。
func LaunchKey(s ServerConfig) string {
	var raw []byte
	if s.Transport == TransportStdio {
		raw, _ = json.Marshal([]any{s.Transport, s.Command, s.Args, s.Env})
	} else {
		raw, _ = json.Marshal([]any{s.Transport, s.URL, s.Headers, s.Env})
	}
	return string(raw)
}

// ValidateDraft 校验界面提交的 ServerDraft，返回错误原因码（空串表示合法）。
func ValidateDraft(d ServerDraft) string {
	if strings.TrimSpace(d.Name) == "" {
		return "badName"
	}
	if d.Transport != TransportStdio && d.Transport != TransportHTTP && d.Transport != TransportSSE {
		return "invalid"
	}
	for _, item := range d.Vars {
		if d.Transport == TransportStdio {
			if !IsValidEnvName(item.Name) {
				return "badVar"
			}
		} else if !IsValidHeaderName(item.Name) {
			return "badVar"
		}
	}
	if d.Transport == TransportStdio {
		if strings.TrimSpace(d.Command) == "" {
			return "badCommand"
		}
		return ""
	}
	if !httpURLRe.MatchString(strings.TrimSpace(d.URL)) {
		return "badUrl"
	}
	return ""
}

// ApplyDraft 根据草稿与已有配置生成新配置，未提供新值的机密项自动沿用旧值。
func ApplyDraft(draft ServerDraft, id string, previous *ServerConfig) ServerConfig {
	sameKind := previous != nil && (previous.Transport == TransportStdio) == (draft.Transport == TransportStdio)
	oldVars := map[string]string{}
	if sameKind {
		if previous.Transport == TransportStdio {
			oldVars = previous.Env
		} else {
			oldVars = previous.Headers
		}
	}
	vars := make(map[string]string, len(draft.Vars))
	for _, item := range draft.Vars {
		if item.Value != nil {
			vars[item.Name] = *item.Value
		} else {
			vars[item.Name] = oldVars[item.Name]
		}
	}
	enabled := true
	var extra map[string]json.RawMessage
	if previous != nil {
		enabled = previous.Enabled
		extra = maps.Clone(previous.Extra)
	}
	out := ServerConfig{
		ID:            id,
		Name:          strings.TrimSpace(draft.Name),
		Transport:     draft.Transport,
		Enabled:       enabled,
		TrustReadOnly: draft.TrustReadOnly,
		Pinned:        draft.Pinned,
		PerSession:    draft.PerSession,
		Scope:         ScopeUser,
		Extra:         extra,
	}
	if draft.Transport == TransportStdio {
		out.Command = strings.TrimSpace(draft.Command)
		for _, a := range draft.Args {
			if a != "" {
				out.Args = append(out.Args, a)
			}
		}
		if len(vars) > 0 {
			out.Env = vars
		}
		return out
	}
	out.URL = strings.TrimSpace(draft.URL)
	if len(vars) > 0 {
		out.Headers = vars
	}
	if sameKind && previous.Transport != TransportStdio && len(previous.Env) > 0 {
		out.Env = maps.Clone(previous.Env)
	}
	return out
}
