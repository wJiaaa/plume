// preferences_project_retry.go 负责全局偏好与项目级配置快照及重试策略覆写的纯值合并计算。
package prefs

import (
	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
)

// GlobalProjectSnapshot 将应用全局偏好转换为供 project.LoadProjectConfigWithGlobal 对比的纯值快照。
func GlobalProjectSnapshot(p Preferences) project.GlobalSnapshot {
	inst, tone := p.ResolvedPersonalization()
	rp := p.ResolvedRetryPolicy()
	return project.GlobalSnapshot{
		PermissionMode:     string(p.ResolvedPermissionMode()),
		DefaultModel:       p.Model,
		FavoriteModels:     p.StarredModels,
		ImageModel:         p.ImageModel,
		Thinking:           p.ThinkingEffort,
		CustomInstructions: inst,
		Tone:               tone,
		RetryPolicy:        retryPolicyToProjectConfig(rp),
	}
}

// ApplyProjectRetryPolicy 将项目级重试策略覆写片段深合并至全局重试策略并做合法性归一化。
func ApplyProjectRetryPolicy(base llm.RetryPolicy, ov *project.RetryPolicyConfig) llm.RetryPolicy {
	out := llm.NormalizeRetryPolicy(base)
	if ov == nil {
		return out
	}
	if ov.Network != nil {
		out.Network = applyProjectRetryRule(out.Network, ov.Network)
	}
	if ov.Upstream != nil {
		out.Upstream = applyProjectRetryRule(out.Upstream, ov.Upstream)
	}
	return llm.NormalizeRetryPolicy(out)
}

func applyProjectRetryRule(base llm.RetryRule, ov *project.RetryRuleConfig) llm.RetryRule {
	if ov == nil {
		return base
	}
	if ov.HasRetries {
		if ov.Retries == nil {
			base.Retries = nil
		} else {
			base.Retries = llm.RetryInt(*ov.Retries)
		}
	}
	if ov.Strategy != nil {
		base.Strategy = llm.RetryStrategy(*ov.Strategy)
	}
	if ov.IntervalMs != nil {
		base.IntervalMs = *ov.IntervalMs
	}
	if ov.MaxIntervalMs != nil {
		base.MaxIntervalMs = *ov.MaxIntervalMs
	}
	return base
}

func retryPolicyToProjectConfig(rp llm.RetryPolicy) *project.RetryPolicyConfig {
	n := llm.NormalizeRetryPolicy(rp)
	return &project.RetryPolicyConfig{
		Network:  retryRuleToProjectConfig(n.Network),
		Upstream: retryRuleToProjectConfig(n.Upstream),
	}
}

func retryRuleToProjectConfig(r llm.RetryRule) *project.RetryRuleConfig {
	strat := string(r.Strategy)
	iv := r.IntervalMs
	maxIv := r.MaxIntervalMs
	out := &project.RetryRuleConfig{
		HasRetries:    true,
		Strategy:      &strat,
		IntervalMs:    &iv,
		MaxIntervalMs: &maxIv,
	}
	if r.Retries != nil {
		v := *r.Retries
		out.Retries = &v
	}
	return out
}

// RetryPolicyHash 计算已归一化重试策略的稳定 FNV-1a 摘要，供设置页细粒度信号做差量比对。
func RetryPolicyHash(p llm.RetryPolicy) uint64 {
	const prime = 1099511628211
	mixU64 := func(h, v uint64) uint64 {
		return (h ^ v) * prime
	}
	mixRule := func(h uint64, r llm.RetryRule) uint64 {
		retries := int64(-1)
		if r.Retries != nil {
			retries = int64(*r.Retries)
		}
		h = mixU64(h, uint64(retries))
		h = mixU64(h, uint64(r.IntervalMs))
		h = mixU64(h, uint64(r.MaxIntervalMs))
		for i := 0; i < len(r.Strategy); i++ {
			h = mixU64(h, uint64(r.Strategy[i]))
		}
		return h
	}
	return mixRule(mixRule(14695981039346656037, p.Network), p.Upstream)
}
