// draft.go 实现界面配置草稿校验（含大小写不敏感 HTTP(S) URL 校验与拒绝 user:pass@）、草稿合并与启动键计算。
package store

import (
	"encoding/json"
	"maps"
	"net/url"
	"regexp"
	"strings"
)

var httpURLRe = regexp.MustCompile(`(?i)^https?://\S+$`)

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
	if !isValidHTTPServerURL(d.URL) {
		return "badUrl"
	}
	return ""
}

func isValidHTTPServerURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if !httpURLRe.MatchString(s) {
		return false
	}
	// 将 ${VAR} 占位符替换为安全字面量后再用 url.Parse 校验 host 与禁止内嵌 user:pass@。
	probe := placeholderRe.ReplaceAllString(s, "placeholder")
	u, err := url.Parse(probe)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" || u.Hostname() == "" {
		return false
	}
	if u.User != nil {
		return false
	}
	return true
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
	var (
		managedBy ManagedByKind
		pluginID  string
		extra     map[string]json.RawMessage
	)
	if previous != nil {
		enabled = previous.Enabled
		managedBy = previous.ManagedBy
		pluginID = previous.Plugin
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
		ManagedBy:     managedBy,
		Plugin:        pluginID,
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
