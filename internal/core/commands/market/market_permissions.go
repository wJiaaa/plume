// market_permissions.go 定义插件包里需要用户知情的权限清单，供安装确认框展示、和市场索引核对，以及更新时判断权限有没有变多。
package market

import (
	"slices"
	"strings"
)

// PluginCapability 是清单申请的一项宿主能力；Scope 为空表示清单没写范围。
type PluginCapability struct {
	Name  string `json:"name"`
	Scope string `json:"scope,omitempty"`
}

// PluginPermissions 汇总插件包清单里要让用户看到的权限。
type PluginPermissions struct {
	Capabilities   []PluginCapability `json:"capabilities,omitempty"`
	Domains        []string           `json:"domains,omitempty"`
	Binaries       []string           `json:"binaries,omitempty"`
	Engines        []string           `json:"engines,omitempty"`
	Env            []string           `json:"env,omitempty"` // 启动时要拿到的密钥类环境变量名
	ObserveAll     bool               `json:"observeAll,omitempty"`
	ManageSessions bool               `json:"manageSessions,omitempty"`
}

// AddedSince 返回相对 old 新增的权限；能力的范围变了也算新增，因为同名能力换成更大范围同样要重新同意。
func (p PluginPermissions) AddedSince(old PluginPermissions) PluginPermissions {
	return PluginPermissions{
		Capabilities:   newItems(p.Capabilities, old.Capabilities),
		Domains:        newItems(p.Domains, old.Domains),
		Binaries:       newItems(p.Binaries, old.Binaries),
		Engines:        newItems(p.Engines, old.Engines),
		Env:            newItems(p.Env, old.Env),
		ObserveAll:     p.ObserveAll && !old.ObserveAll,
		ManageSessions: p.ManageSessions && !old.ManageSessions,
	}
}

// Labels 把全部权限摊平成一行一项的短标签；没有任何权限时返回空切片。
func (p PluginPermissions) Labels() []string {
	var out []string
	for _, c := range p.Capabilities {
		label := c.Name
		if c.Scope != "" {
			label += " (" + c.Scope + ")"
		}
		out = append(out, label)
	}
	if p.ObserveAll {
		out = append(out, "observe:all")
	}
	if p.ManageSessions {
		out = append(out, "manage:sessions")
	}
	return slices.Concat(out, p.Domains, p.Binaries, p.Engines, p.Env)
}

// MissingFromIndex 返回包里申请了、市场索引却没写的权限。索引只有能力名和 observe / manage 两项的位置，
// 域名、程序名、环境变量这些它本来就写不下，不算漏写。
func (p PluginPermissions) MissingFromIndex(index []string) []string {
	listed := make(map[string]bool, len(index))
	for _, raw := range index {
		listed[normalizePermission(raw)] = true
	}
	declared := PluginPermissions{ObserveAll: p.ObserveAll, ManageSessions: p.ManageSessions}
	for _, c := range p.Capabilities {
		declared.Capabilities = append(declared.Capabilities, PluginCapability{Name: c.Name})
	}
	var missing []string
	for _, label := range declared.Labels() {
		if !listed[normalizePermission(label)] && !slices.Contains(missing, label) {
			missing = append(missing, label)
		}
	}
	return missing
}

func normalizePermission(raw string) string {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
	return strings.ReplaceAll(norm, "=", ":")
}

func newItems[T comparable](cur, old []T) []T {
	var out []T
	for _, item := range cur {
		if !slices.Contains(old, item) {
			out = append(out, item)
		}
	}
	return out
}
