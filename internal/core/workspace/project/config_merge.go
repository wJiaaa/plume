// config_merge.go 解析项目级 .plume/config.json 的 7 类允许覆写字段、深合并嵌套对象并生成截断后的差异明细。
package project

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"plume/internal/infra/locales"
)

// RetryRuleConfig 是单轨重试规则的纯值副本，与 llm.RetryRule 字段同构且避免 workspace/project 依赖 core/llm。
type RetryRuleConfig struct {
	HasRetries    bool    `json:"-"`
	Retries       *int    `json:"retries,omitempty"` // nil 且 HasRetries==true 表示显式设为无限重试
	Strategy      *string `json:"strategy,omitempty"`
	IntervalMs    *int    `json:"intervalMs,omitempty"`
	MaxIntervalMs *int    `json:"maxIntervalMs,omitempty"`
}

// RetryPolicyConfig 描述网络轨与上游轨重试策略的项目覆写片段。
type RetryPolicyConfig struct {
	Network  *RetryRuleConfig `json:"network,omitempty"`
	Upstream *RetryRuleConfig `json:"upstream,omitempty"`
}

// PersonalizationConfig 描述项目级个性化覆写片段（支持只覆写其中单个子字段）。
type PersonalizationConfig struct {
	CustomInstructions *string `json:"customInstructions,omitempty"`
	Tone               *string `json:"tone,omitempty"`
}

// GlobalSnapshot 传递参与项目分层对比的本机全局设置快照。
type GlobalSnapshot struct {
	PermissionMode     string
	DefaultModel       string
	FavoriteModels     []string
	ImageModel         string
	Thinking           string
	CustomInstructions string
	Tone               string
	RetryPolicy        *RetryPolicyConfig
}

// EffectiveOverrides 保存经校验生效的项目级覆写值（仅含合法且允许覆盖的字段）。
type EffectiveOverrides struct {
	DefaultModel      string
	HasFavoriteModels bool
	FavoriteModels    []string
	ImageModel        string
	Thinking          string
	Personalization   *PersonalizationConfig
	RetryPolicy       *RetryPolicyConfig
}

var (
	refusedSecretKeys = []string{"providers", "apiKey", "credentials", "githubToken", "mcpServers", "sessionManager", "hooks"}
	validProjectTones = map[string]bool{"friendly": true, "professional": true, "concise": true, "candid": true, "humorous": true}
)

func applyProjectConfigMap(cfgPath string, data map[string]any, global GlobalSnapshot) ProjectConfig {
	res := ProjectConfig{Found: true, Path: cfgPath}
	applyProjectSecurityAndPerm(&res, data, global)
	applyProjectScalarOverrides(&res, data, global)
	applyProjectPersonalization(&res, data, global)
	applyProjectRetryPolicy(&res, data, global)
	return res
}

func applyProjectSecurityAndPerm(res *ProjectConfig, data map[string]any, global GlobalSnapshot) {
	// 1. 严格拦截 7 个凭据/宿主敏感键，值绝不跨层透出。
	for _, key := range refusedSecretKeys {
		if _, exists := data[key]; exists {
			res.Refused = append(res.Refused, key)
			res.Warnings = append(res.Warnings, locales.ProjectCfgSensitiveIgnored(key))
		}
	}
	// 2. alwaysAllow 一律视作放宽权限拒收（无论空数组还是非空）。
	if _, exists := data["alwaysAllow"]; exists {
		res.Loosened = append(res.Loosened, "alwaysAllow")
		res.Warnings = append(res.Warnings, locales.ProjectCfgSensitiveIgnored("alwaysAllow"))
	}
	// 3. permissionMode：项目 .plume/config.json 仅认 ask / auto 两档收紧上限（禁止 bypass 与未知值）。
	// 无论全局默认是否与项目上限同档，都保留 res.PermissionMode 的原始有效上限，
	// 确保全局 auto + 项目 auto 时单对话开启 bypass 仍被项目上限准确钳制为 auto。
	pm, ok := data["permissionMode"].(string)
	if !ok || strings.TrimSpace(pm) == "" {
		return
	}
	pm = strings.TrimSpace(pm)
	pmLow := strings.ToLower(pm)
	if pmLow == "bypass" {
		res.Loosened = append(res.Loosened, "permissionMode")
		res.Warnings = append(res.Warnings, locales.ProjectCfgLoosenPermissionIgnored(strconv.Quote(pm)))
		return
	}
	projCap, capRank, validCap := projectCapMode(pmLow)
	if !validCap {
		res.Loosened = append(res.Loosened, "permissionMode")
		res.Warnings = append(res.Warnings, locales.ProjectCfgInvalidPermissionMode(sanitizeConfigToken(pm)))
		return
	}
	effGlobal, globalRank := normalizeGlobalPermMode(global.PermissionMode)
	res.PermissionMode = projCap
	switch {
	case capRank < globalRank:
		res.Overrides = append(res.Overrides, ConfigOverride{
			Key: "permissionMode", Kind: "scalar",
			ProjectValue: briefJSON(projCap), GlobalValue: briefJSON(effGlobal),
		})
	case capRank > globalRank:
		// 相对全局默认不能放宽，仍告警并记入 Loosened；同时保留合法上限值以约束单对话 bypass。
		res.Loosened = append(res.Loosened, "permissionMode")
		res.Warnings = append(res.Warnings, locales.ProjectCfgLoosenPermissionIgnored(strconv.Quote(pm)))
	}
}

func projectCapMode(mode string) (capMode string, rank int, ok bool) {
	switch mode {
	case PermAsk:
		return PermAsk, 0, true
	case PermAuto:
		return PermAuto, 1, true
	default:
		return "", 0, false
	}
}

func normalizeGlobalPermMode(mode string) (string, int) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case PermAsk:
		return PermAsk, 0
	case "bypass":
		return "bypass", 2
	default:
		return PermAuto, 1
	}
}

func applyProjectScalarOverrides(res *ProjectConfig, data map[string]any, global GlobalSnapshot) {
	// 4. defaultModel / imageModel / thinking 标量覆写。
	if s, ok := stringField(data, "defaultModel"); ok && s != "" {
		res.Effective.DefaultModel = s
		if strings.TrimSpace(global.DefaultModel) != s {
			res.Overrides = append(res.Overrides, ConfigOverride{
				Key: "defaultModel", Kind: "scalar",
				ProjectValue: briefJSON(s), GlobalValue: briefJSON(strings.TrimSpace(global.DefaultModel)),
			})
		}
	}
	if s, ok := stringField(data, "imageModel"); ok && s != "" {
		res.Effective.ImageModel = s
		if strings.TrimSpace(global.ImageModel) != s {
			res.Overrides = append(res.Overrides, ConfigOverride{
				Key: "imageModel", Kind: "scalar",
				ProjectValue: briefJSON(s), GlobalValue: briefJSON(strings.TrimSpace(global.ImageModel)),
			})
		}
	}
	if s, ok := stringField(data, "thinking"); ok && s != "" {
		res.Effective.Thinking = s
		if strings.TrimSpace(global.Thinking) != s {
			res.Overrides = append(res.Overrides, ConfigOverride{
				Key: "thinking", Kind: "scalar",
				ProjectValue: briefJSON(s), GlobalValue: briefJSON(strings.TrimSpace(global.Thinking)),
			})
		}
	}
	// 5. favoriteModels：数组整体替换。
	if rawFavs, exists := data["favoriteModels"]; exists {
		if favs, ok := stringSliceField(rawFavs); ok {
			res.Effective.HasFavoriteModels = true
			res.Effective.FavoriteModels = favs
			if !slices.Equal(global.FavoriteModels, favs) {
				res.Overrides = append(res.Overrides, ConfigOverride{
					Key: "favoriteModels", Kind: "array",
					ProjectValue: briefJSON(favs), GlobalValue: briefJSON(global.FavoriteModels),
				})
			}
		}
	}
}

func applyProjectPersonalization(res *ProjectConfig, data map[string]any, global GlobalSnapshot) {
	// 6. personalization：嵌套对象深合并（子字段独立覆写）。
	rawPers, ok := data["personalization"].(map[string]any)
	if !ok {
		return
	}
	var pCfg PersonalizationConfig
	hasAny := false
	if inst, ok := stringField(rawPers, "customInstructions"); ok {
		pCfg.CustomInstructions = &inst
		hasAny = true
		if strings.TrimSpace(global.CustomInstructions) != inst {
			res.Overrides = append(res.Overrides, ConfigOverride{
				Key: "personalization.customInstructions", Kind: "scalar",
				ProjectValue: briefJSON(inst), GlobalValue: briefJSON(strings.TrimSpace(global.CustomInstructions)),
			})
		}
	}
	if tone, ok := stringField(rawPers, "tone"); ok {
		if low := strings.ToLower(tone); validProjectTones[low] {
			pCfg.Tone = &low
			hasAny = true
			gTone := strings.ToLower(strings.TrimSpace(global.Tone))
			if gTone == "" {
				gTone = "friendly"
			}
			if gTone != low {
				res.Overrides = append(res.Overrides, ConfigOverride{
					Key: "personalization.tone", Kind: "scalar",
					ProjectValue: briefJSON(low), GlobalValue: briefJSON(gTone),
				})
			}
		}
	}
	if hasAny {
		res.Effective.Personalization = &pCfg
	}
}

func applyProjectRetryPolicy(res *ProjectConfig, data map[string]any, global GlobalSnapshot) {
	// 7. retryPolicy：两轨嵌套对象深合并。
	rawRetry, ok := data["retryPolicy"].(map[string]any)
	if !ok {
		return
	}
	var rp RetryPolicyConfig
	var gNet, gUp *RetryRuleConfig
	if global.RetryPolicy != nil {
		gNet = global.RetryPolicy.Network
		gUp = global.RetryPolicy.Upstream
	}
	if m, ok := rawRetry["network"].(map[string]any); ok {
		if rule, ovs := parseRetryRule("retryPolicy.network", m, gNet); rule != nil {
			rp.Network = rule
			res.Overrides = append(res.Overrides, ovs...)
		}
	}
	if m, ok := rawRetry["upstream"].(map[string]any); ok {
		if rule, ovs := parseRetryRule("retryPolicy.upstream", m, gUp); rule != nil {
			rp.Upstream = rule
			res.Overrides = append(res.Overrides, ovs...)
		}
	}
	if rp.Network != nil || rp.Upstream != nil {
		res.Effective.RetryPolicy = &rp
	}
}

func parseRetryRule(prefix string, m map[string]any, global *RetryRuleConfig) (*RetryRuleConfig, []ConfigOverride) {
	var r RetryRuleConfig
	var ovs []ConfigOverride
	hasAny := false

	if rawRet, exists := m["retries"]; exists {
		if rawRet == nil {
			r.HasRetries = true
			r.Retries = nil
			hasAny = true
			if global == nil || !global.HasRetries || global.Retries != nil {
				gv := any(nil)
				if global != nil && global.Retries != nil {
					gv = *global.Retries
				}
				ovs = append(ovs, ConfigOverride{Key: prefix + ".retries", Kind: "scalar", ProjectValue: "null", GlobalValue: briefJSON(gv)})
			}
		} else if v, ok := intField(m, "retries"); ok && v >= 0 && v <= 1000 {
			r.HasRetries = true
			r.Retries = &v
			hasAny = true
			if global == nil || global.Retries == nil || *global.Retries != v {
				gv := any(nil)
				if global != nil && global.Retries != nil {
					gv = *global.Retries
				}
				ovs = append(ovs, ConfigOverride{Key: prefix + ".retries", Kind: "scalar", ProjectValue: briefJSON(v), GlobalValue: briefJSON(gv)})
			}
		}
	}
	if s, ok := stringField(m, "strategy"); ok && (s == "fixed" || s == "linear") {
		r.Strategy = &s
		hasAny = true
		if global == nil || global.Strategy == nil || *global.Strategy != s {
			gv := any(nil)
			if global != nil && global.Strategy != nil {
				gv = *global.Strategy
			}
			ovs = append(ovs, ConfigOverride{Key: prefix + ".strategy", Kind: "scalar", ProjectValue: briefJSON(s), GlobalValue: briefJSON(gv)})
		}
	}
	if v, ok := intField(m, "intervalMs"); ok && v >= 500 && v <= 600_000 {
		r.IntervalMs = &v
		hasAny = true
		if global == nil || global.IntervalMs == nil || *global.IntervalMs != v {
			gv := any(nil)
			if global != nil && global.IntervalMs != nil {
				gv = *global.IntervalMs
			}
			ovs = append(ovs, ConfigOverride{Key: prefix + ".intervalMs", Kind: "scalar", ProjectValue: briefJSON(v), GlobalValue: briefJSON(gv)})
		}
	}
	if v, ok := intField(m, "maxIntervalMs"); ok && v >= 500 && v <= 600_000 {
		r.MaxIntervalMs = &v
		hasAny = true
		if global == nil || global.MaxIntervalMs == nil || *global.MaxIntervalMs != v {
			gv := any(nil)
			if global != nil && global.MaxIntervalMs != nil {
				gv = *global.MaxIntervalMs
			}
			ovs = append(ovs, ConfigOverride{Key: prefix + ".maxIntervalMs", Kind: "scalar", ProjectValue: briefJSON(v), GlobalValue: briefJSON(gv)})
		}
	}
	if !hasAny {
		return nil, nil
	}
	return &r, ovs
}

func stringField(m map[string]any, key string) (string, bool) {
	raw, ok := m[key]
	if !ok {
		return "", false
	}
	s, ok := raw.(string)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(s), true
}

func stringSliceField(raw any) ([]string, bool) {
	arr, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		s, ok := it.(string)
		if !ok {
			continue
		}
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out, true
}

func intField(m map[string]any, key string) (int, bool) {
	v, ok := floatField(m, key)
	if !ok || math.Trunc(v) != v {
		return 0, false
	}
	return int(v), true
}

func floatField(m map[string]any, key string) (float64, bool) {
	raw, ok := m[key]
	if !ok {
		return 0, false
	}
	f, ok := raw.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// briefJSON 将覆盖值编码为紧凑 JSON 并在超出 96 字符时截断，防长指令撑爆设置页卡片。
func briefJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	r := []rune(string(b))
	if len(r) > 96 {
		return string(r[:95]) + "…"
	}
	return string(r)
}
