// agent_runtime.go 集中承载 Phase 3 Agent 认知内核共享运行态（身份预设、临时目录、项目配置告警去重与上下文分段模型）。
package state

import (
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/core/workspace/scratch"
)

// PersonalizationPrefs 转发自 state/prefs，便于垂直业务域直接引用全局个性化偏好结构。
type PersonalizationPrefs = prefs.PersonalizationPrefs

// ContextSegment 描述上下文用量多色分段条与图例中的单个来源段落。
type ContextSegment struct {
	Key    string // "systemPrompt" | "memoryFiles" | "tools" | "mcpTools" | "skills" | "messages" | "free"
	Tokens int
}

// ContextBreakdownState 保存当前会话上下文用量的多色分段与记忆/项目指令文件清单。
type ContextBreakdownState struct {
	UsedTokens  int
	LimitTokens int
	Measured    bool
	Segments    []ContextSegment
	MemoryFiles []session.MemoryFileToken
}

// AgentRuntimeState 汇聚 Prompt 预设存储、临时区管理器、项目告警签名缓存与上下文分段缓存。
type AgentRuntimeState struct {
	PromptPresets     *prompt.PresetStore
	ScratchMgr        *scratch.Manager
	ProjectNoticeSigs map[string]string
	ContextBreakdown  *ContextBreakdownState
}

// GlobalProjectSnapshot 将应用全局偏好转换为供 project.LoadProjectConfigWithGlobal 对比的纯值快照。
func (a *App) GlobalProjectSnapshot() project.GlobalSnapshot {
	inst, tone := a.Prefs.ResolvedPersonalization()
	rp := a.Prefs.ResolvedRetryPolicy()
	return project.GlobalSnapshot{
		PermissionMode:     string(a.Prefs.ResolvedPermissionMode()),
		DefaultModel:       a.Prefs.Model,
		FavoriteModels:     a.Prefs.StarredModels,
		ImageModel:         a.Prefs.ImageModel,
		Thinking:           a.Prefs.ThinkingEffort,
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
