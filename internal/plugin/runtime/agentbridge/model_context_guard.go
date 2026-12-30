// model_context_guard.go 实现 model.context 的最小只读视图投影、sessions.read 与 prompt.rewrite 能力门控、
// 补丁解码（普通插件隔离命名空间，获授 prompt.rewrite 插件允许整套改写非 S0 系统段）及单插件预算保护。
package agentbridge

import (
	"bytes"
	"cmp"
	"context"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
)

// PluginMeta 描述经宿主信任层校验后的插件来源与已授能力，供 HookAdapter 实施最小读与信任封套隔离。
type PluginMeta struct {
	Origin       string
	Capabilities []pluginapi.CapabilityGrant
}

type pluginAccessPolicy struct {
	origin           string
	canReadHistory   bool
	historyScope     string // "" 无权限 | "all" 全局读 | "owned" 仅归属会话读
	canRewritePrompt bool
}

func normalizePluginOrigin(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "builtin":
		return "builtin"
	case "market":
		return "market"
	case "local", "env":
		return "local"
	default:
		// 未知或未登记来源一律 fail-closed 落入 community，由编译器永久锁死在 untrusted_data 信任级。
		return "community"
	}
}

func accessPolicyFromMeta(meta PluginMeta) pluginAccessPolicy {
	historyScope := ""
	canRewritePrompt := false
	for _, capGrant := range meta.Capabilities {
		switch capGrant.Name {
		case pluginapi.CapPromptRewrite:
			canRewritePrompt = true
		case pluginapi.CapSessionsRead:
			switch strings.ToLower(strings.TrimSpace(capGrant.Scope)) {
			case "":
				historyScope = "all"
			case "owned":
				if historyScope == "" {
					historyScope = "owned"
				}
			}
		}
	}
	return pluginAccessPolicy{
		origin:           normalizePluginOrigin(meta.Origin),
		canReadHistory:   historyScope != "",
		historyScope:     historyScope,
		canRewritePrompt: canRewritePrompt,
	}
}

func (p pluginAccessPolicy) allowsHistoryFor(pluginID, sessionOwner string) bool {
	if !p.canReadHistory {
		return false
	}
	switch p.historyScope {
	case "all":
		return true
	case "owned":
		owner := strings.TrimSpace(sessionOwner)
		pid := strings.TrimSpace(pluginID)
		return pid != "" && owner != "" && strings.EqualFold(owner, pid)
	default:
		return false
	}
}

// SetPluginMeta 登记或更新指定插件的来源与能力授权策略；未显式登记时默认 fail-closed（origin="community" 且无历史读权限）。
// 若该插件已同步过拦截器，同步刷新其在 agent.Registry 中的 Origin 与 CanReadHistory 属性。
func (a *HookAdapter) SetPluginMeta(pluginID string, meta PluginMeta) {
	pid := strings.TrimSpace(pluginID)
	if a == nil || pid == "" {
		return
	}
	policy := accessPolicyFromMeta(meta)
	a.mu.Lock()
	a.metas[pid] = policy
	decls := slices.Clone(a.decls[pid])
	a.mu.Unlock()
	if len(decls) > 0 {
		a.SyncPluginInterceptors(pid, decls)
	}
}

func (a *HookAdapter) pluginAccess(pid string) pluginAccessPolicy {
	if a == nil {
		return pluginAccessPolicy{origin: "community"}
	}
	a.mu.Lock()
	pol, ok := a.metas[pid]
	a.mu.Unlock()
	if !ok {
		return pluginAccessPolicy{origin: "community"}
	}
	return pol
}

func buildModelContextView(
	pid string,
	access pluginAccessPolicy,
	in agent.ModelContextInput,
	includeMessages bool,
) pluginapi.ModelContextView {
	view := pluginapi.ModelContextView{
		SessionID:      strings.TrimSpace(in.SessionID),
		TurnID:         strings.TrimSpace(in.TurnID),
		Scope:          cmp.Or(strings.TrimSpace(in.Scope), strings.TrimSpace(in.CWD)),
		ReadOnly:       in.ReadOnly,
		ToolNames:      slices.Clone(in.ToolNames),
		OwnSections:    projectOwnSections(pid, in.OwnSections),
		InputTruncated: !includeMessages,
	}
	if access.canRewritePrompt && len(in.Sections) > 0 {
		secs := make([]pluginapi.PromptSection, 0, len(in.Sections))
		for _, sec := range in.Sections {
			id := strings.TrimSpace(sec.ID)
			if id == "" || prompt.IsProtectedSectionID(id) {
				continue
			}
			secs = append(secs, pluginapi.PromptSection{
				ID:       id,
				Category: strings.TrimSpace(sec.Category),
				Text:     sec.Text,
			})
		}
		if len(secs) > 0 {
			view.Sections = secs
		}
	}
	if includeMessages && !in.IsolatedContext && access.allowsHistoryFor(pid, in.SessionOwner) && len(in.Messages) > 0 {
		msgs := make([]pluginapi.ModelContextMessageView, 0, len(in.Messages))
		for _, m := range in.Messages {
			role := strings.TrimSpace(string(m.Role))
			if role == "" {
				continue
			}
			msgs = append(msgs, pluginapi.ModelContextMessageView{
				Role: role,
				Text: m.Text(),
			})
		}
		if len(msgs) > 0 {
			view.Messages = msgs
		}
	}
	return view
}

// projectOwnSections 严格仅提取当前插件自身命名空间（plugin/<pid>/<key>）下的段摘要，绝不泄露其他插件或宿主段落。
func projectOwnSections(pid string, sections []prompt.Section) []pluginapi.ContextSectionView {
	if pid == "" || len(sections) == 0 {
		return nil
	}
	prefix := "plugin/" + pid + "/"
	var out []pluginapi.ContextSectionView
	for _, sec := range sections {
		if !strings.HasPrefix(sec.ID, prefix) {
			continue
		}
		key := strings.TrimPrefix(sec.ID, prefix)
		if key == "" || strings.Contains(key, "/") {
			continue
		}
		out = append(out, pluginapi.ContextSectionView{
			Key:      key,
			Lifetime: pluginapi.ContextLifetimeEpoch,
			Bytes:    len(sec.Text),
		})
	}
	return out
}

func pluginContextTotalBudget(origin string) int {
	if normalizePluginOrigin(origin) == "builtin" {
		return agent.MaxBuiltinPluginContextTotalBytes
	}
	return agent.MaxPluginContextTotalBytes
}

func decodeModelContextPatchToResult(pid string, access pluginAccessPolicy, rawPatch []byte) (agent.ModelContextResult, bool, error) {
	trimmed := bytes.TrimSpace(rawPatch)
	if len(trimmed) == 0 || string(trimmed) == "null" || string(trimmed) == "{}" {
		return agent.ModelContextResult{}, false, nil
	}
	patch, err := pluginapi.DecodeModelContextPatch(trimmed)
	if err != nil {
		return agent.ModelContextResult{}, false, err
	}
	var out agent.ModelContextResult
	if len(patch.Remove) > 0 {
		out.Remove = slices.Clone(patch.Remove)
	}
	budget := pluginContextTotalBudget(access.origin)
	totalBytes := 0
	for _, c := range patch.Upsert {
		text := strings.TrimSpace(c.Text)
		if text == "" {
			continue
		}
		if totalBytes+len(text) > budget {
			log.Printf("plugin hook %s (model.context) contribution %q skipped: exceeds %d-byte plugin budget", pid, c.Key, budget)
			continue
		}
		totalBytes += len(text)
		out.Upsert = append(out.Upsert, agent.ContextContribution{
			Key:      c.Key,
			Lifetime: agent.NormalizeContextLifetime(agent.ContextLifetime(c.Lifetime)),
			Text:     text,
		})
	}
	if patch.Sections != nil {
		if !access.canRewritePrompt {
			return agent.ModelContextResult{}, false, pluginapi.NewError(
				pluginapi.CodePermissionDenied,
				"model.context sections rewrite requires prompt.rewrite capability",
			)
		}
		secs := make([]prompt.Section, 0, len(*patch.Sections))
		for _, sec := range *patch.Sections {
			secs = append(secs, prompt.Section{
				ID:       strings.TrimSpace(sec.ID),
				Category: strings.TrimSpace(sec.Category),
				Text:     sec.Text,
			})
		}
		out.Sections = &secs
	}
	if patch.AllowTools != nil {
		cp := slices.Clone(*patch.AllowTools)
		out.AllowTools = &cp
	}
	changed := len(out.Upsert) > 0 || len(out.Remove) > 0 || out.Sections != nil || out.AllowTools != nil
	return out, changed, nil
}

func (a *HookAdapter) onModelContext(
	ctx context.Context,
	pid string,
	decl pluginapi.InterceptorDecl,
	timeout time.Duration,
	customTimeout bool,
	active *atomic.Bool,
	in agent.ModelContextInput,
) (agent.ModelContextResult, error) {
	access := a.pluginAccess(pid)
	primary := buildModelContextView(pid, access, in, true)
	fb := func() any {
		return buildModelContextView(pid, access, in, false)
	}
	resp, _, ok, err := a.invokeRaw(ctx, pid, active, pluginapi.InterceptModelContext, pluginapi.PhaseBefore, timeout, customTimeout, in.SessionID, primary, fb)
	if !ok {
		if err != nil {
			a.recordHookPass(in.SessionID, "", decl.Hook, pid, decl.Order, "error", false, false)
		}
		// 可选上下文资料贡献采用 fail-open 降级，避免单个插件故障阻断对话；强安全约束由宿主持久化策略 fail-closed 兜底。
		return agent.ModelContextResult{}, nil
	}
	out, changed, decErr := decodeModelContextPatchToResult(pid, access, resp.Patch)
	if decErr != nil {
		log.Printf("plugin hook %s (model.context) rejected invalid v2.13 patch: %v", pid, decErr)
		a.recordHookPass(in.SessionID, "", decl.Hook, pid, decl.Order, "error", false, false)
		return agent.ModelContextResult{}, nil
	}
	if !isEmptyInterceptResponse(resp) {
		a.recordHookPass(in.SessionID, "", decl.Hook, pid, decl.Order, "next", changed, false)
	}
	return out, nil
}
