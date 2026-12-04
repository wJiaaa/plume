// config_codec.go 负责 ServerConfig 与 PluginServerState 的 JSON 无损编解码，确保 managedBy/plugin 与任意未知字段读写不丢失。
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

var (
	knownServerFields = map[string]bool{
		"id": true, "name": true, "transport": true, "enabled": true,
		"command": true, "args": true, "url": true, "headers": true, "env": true,
		"trustReadOnly": true, "pinned": true, "perSession": true,
		"managedBy": true, "plugin": true,
	}

	knownDeclaredServerFields = map[string]bool{
		"type": true, "disabled": true, "command": true, "args": true,
		"url": true, "headers": true, "env": true,
		"trustReadOnly": true, "pinned": true, "perSession": true,
	}
)

func parseServerRecord(raw json.RawMessage) (ServerConfig, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return ServerConfig{}, false
	}
	var base struct {
		ID            string            `json:"id"`
		Name          string            `json:"name"`
		Transport     TransportKind     `json:"transport"`
		Enabled       *bool             `json:"enabled"`
		Command       string            `json:"command"`
		Args          []string          `json:"args"`
		URL           string            `json:"url"`
		Headers       map[string]string `json:"headers"`
		Env           map[string]string `json:"env"`
		TrustReadOnly bool              `json:"trustReadOnly"`
		Pinned        bool              `json:"pinned"`
		PerSession    bool              `json:"perSession"`
		ManagedBy     ManagedByKind     `json:"managedBy"`
		Plugin        string            `json:"plugin"`
	}
	if err := json.Unmarshal(raw, &base); err != nil {
		return ServerConfig{}, false
	}
	if base.ID == "" || strings.TrimSpace(base.Name) == "" {
		return ServerConfig{}, false
	}
	enabled := true
	if base.Enabled != nil {
		enabled = *base.Enabled
	}
	switch base.Transport {
	case TransportStdio:
		if strings.TrimSpace(base.Command) == "" {
			return ServerConfig{}, false
		}
	case TransportHTTP, TransportSSE:
		if strings.TrimSpace(base.URL) == "" {
			return ServerConfig{}, false
		}
	default:
		return ServerConfig{}, false
	}

	extra := make(map[string]json.RawMessage)
	for k, v := range fields {
		if !knownServerFields[k] {
			extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	if len(extra) == 0 {
		extra = nil
	}

	return ServerConfig{
		ID:            base.ID,
		Name:          base.Name,
		Transport:     base.Transport,
		Enabled:       enabled,
		Command:       base.Command,
		Args:          base.Args,
		URL:           base.URL,
		Headers:       nonEmptyStringMap(base.Headers),
		Env:           nonEmptyStringMap(base.Env),
		TrustReadOnly: base.TrustReadOnly,
		Pinned:        base.Pinned,
		PerSession:    base.PerSession,
		ManagedBy:     base.ManagedBy,
		Plugin:        base.Plugin,
		Extra:         extra,
	}, true
}

func marshalServerRecord(s ServerConfig) (json.RawMessage, error) {
	obj := make(map[string]any, len(s.Extra)+12)
	for k, v := range s.Extra {
		if !knownServerFields[k] {
			obj[k] = v
		}
	}
	obj["id"] = s.ID
	obj["name"] = s.Name
	obj["transport"] = s.Transport
	obj["enabled"] = s.Enabled
	if s.TrustReadOnly {
		obj["trustReadOnly"] = true
	}
	if s.Pinned {
		obj["pinned"] = true
	}
	if s.PerSession {
		obj["perSession"] = true
	}
	if s.ManagedBy != "" {
		obj["managedBy"] = s.ManagedBy
	}
	if s.Plugin != "" {
		obj["plugin"] = s.Plugin
	}
	if s.Transport == TransportStdio {
		obj["command"] = s.Command
		if len(s.Args) > 0 {
			obj["args"] = s.Args
		}
		if len(s.Env) > 0 {
			obj["env"] = s.Env
		}
	} else {
		obj["url"] = s.URL
		if len(s.Headers) > 0 {
			obj["headers"] = s.Headers
		}
		if len(s.Env) > 0 {
			obj["env"] = s.Env
		}
	}
	return json.Marshal(obj)
}

func parsePluginState(raw json.RawMessage) (PluginServerState, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return PluginServerState{}, false
	}
	var st PluginServerState
	if err := json.Unmarshal(raw, &st); err != nil {
		return PluginServerState{}, false
	}
	st.Env = nonEmptyStringMap(st.Env)
	extra := make(map[string]json.RawMessage)
	for k, v := range fields {
		if k != "enabled" && k != "env" {
			extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	if len(extra) > 0 {
		st.Extra = extra
	}
	return st, true
}

func marshalPluginState(st PluginServerState) (json.RawMessage, error) {
	obj := make(map[string]any, len(st.Extra)+2)
	for k, v := range st.Extra {
		if k != "enabled" && k != "env" {
			obj[k] = v
		}
	}
	if st.Enabled != nil {
		obj["enabled"] = *st.Enabled
	}
	if len(st.Env) > 0 {
		obj["env"] = st.Env
	}
	return json.Marshal(obj)
}

func nonEmptyStringMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func parseDeclaredServer(name string, cfg map[string]any, id string, managedBy ManagedByKind, plugin string) (ServerConfig, bool) {
	if strings.TrimSpace(name) == "" {
		return ServerConfig{}, false
	}
	typeStr := ""
	if rawType, exists := cfg["type"]; exists {
		s, ok := rawType.(string)
		if !ok || (s != "stdio" && s != "http" && s != "sse") {
			return ServerConfig{}, false
		}
		typeStr = s
	}
	enabled := true
	if rawDis, exists := cfg["disabled"]; exists {
		b, ok := rawDis.(bool)
		if !ok {
			return ServerConfig{}, false
		}
		enabled = !b
	}
	envMap, ok := parseStringMapField(cfg["env"])
	if !ok {
		return ServerConfig{}, false
	}
	headersMap, ok := parseStringMapField(cfg["headers"])
	if !ok {
		return ServerConfig{}, false
	}
	argsList, ok := parseStringSliceField(cfg["args"])
	if !ok {
		return ServerConfig{}, false
	}

	extra := extractDeclaredExtra(cfg)
	out := ServerConfig{
		ID:            id,
		Name:          name,
		Enabled:       enabled,
		ManagedBy:     managedBy,
		Plugin:        plugin,
		TrustReadOnly: cfg["trustReadOnly"] == true,
		Pinned:        cfg["pinned"] == true,
		PerSession:    cfg["perSession"] == true,
		Extra:         extra,
	}

	_, hasCmd := cfg["command"]
	if typeStr == "stdio" || (typeStr == "" && hasCmd) {
		cmd, ok := cfg["command"].(string)
		if !ok || strings.TrimSpace(cmd) == "" {
			return ServerConfig{}, false
		}
		out.Transport = TransportStdio
		out.Command = cmd
		out.Args = argsList
		out.Env = envMap
		return out, true
	}
	if hasCmd {
		return ServerConfig{}, false
	}
	u, ok := cfg["url"].(string)
	if !ok || strings.TrimSpace(u) == "" {
		return ServerConfig{}, false
	}
	if typeStr == "sse" {
		out.Transport = TransportSSE
	} else {
		out.Transport = TransportHTTP
	}
	out.URL = u
	out.Headers = headersMap
	out.Env = envMap
	return out, true
}

func extractDeclaredExtra(cfg map[string]any) map[string]json.RawMessage {
	var extra map[string]json.RawMessage
	for k, v := range cfg {
		if knownDeclaredServerFields[k] {
			continue
		}
		raw, err := json.Marshal(v)
		if err != nil {
			continue
		}
		if extra == nil {
			extra = make(map[string]json.RawMessage)
		}
		extra[k] = raw
	}
	return extra
}

func rawServerID(raw json.RawMessage) string {
	var probe struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &probe) == nil {
		return probe.ID
	}
	return ""
}

func parseStringMapField(raw any) (map[string]string, bool) {
	if raw == nil {
		return nil, true
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	if len(m) == 0 {
		return nil, true
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		s, ok := v.(string)
		if !ok {
			return nil, false
		}
		out[k] = s
	}
	return out, true
}

func parseStringSliceField(raw any) ([]string, bool) {
	if raw == nil {
		return nil, true
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	if len(arr) == 0 {
		return nil, true
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func writeFilePrivateAtomic(path string, data []byte) error {
	var randBuf [6]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%s.tmp", path, hex.EncodeToString(randBuf[:]))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close() // 异常提前退出时关闭临时文件描述符
		}
		_ = os.Remove(tmp) // 清理残留临时文件，成功 rename 后忽略 ErrNotExist
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	closed = true
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := os.Rename(tmp, path); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i+1 < attempts {
			time.Sleep(time.Duration(i+1) * 15 * time.Millisecond)
		}
	}
	return lastErr
}
