// deferred_tools.go 实现授权闭环的统一延迟工具池（覆盖大型插件工具与外部 MCP 工具）、
// 确定性 Direct/Deferred 切分、会话过滤检索、绑定引用核验与规范写审批主体构造。
package agent

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

const (
	// ProxyToolSearch 是统一延迟工具池的只读检索代理工具名。
	ProxyToolSearch = "tool_search"
	// ProxyToolCall 是统一延迟工具池的执行代理工具名。
	ProxyToolCall = "tool_call"

	// DefaultDeferToolTokens 是非常驻大型插件与 MCP 工具切入延迟池的默认估算 token 阈值。
	DefaultDeferToolTokens = 3000
	defaultDeferredLimit   = 5
	maxDeferredLimit       = 10
)

// DeferredToolRef 将单次检索到的延迟工具与当前会话、上下文世代、插件实例代际及 Schema 摘要强绑定。
type DeferredToolRef struct {
	SessionID       string `json:"sessionId"`
	ContextEpoch    uint64 `json:"contextEpoch"`
	CanonicalToolID string `json:"canonicalToolId"`
	InstanceGen     uint64 `json:"instanceGen"`
	SchemaRev       string `json:"schemaRev"`
}

// DeferredToolCandidate 描述当前会话允许但延后下发 Schema 的单条候选工具（插件工具或 MCP 工具）。
type DeferredToolCandidate struct {
	Name        string
	PluginID    string
	SourceLabel string
	Description string
	InputSchema map[string]any
	ReadOnly    bool
	InstanceGen uint64
	SchemaRev   string
	Ref         DeferredToolRef
}

// ToolPoolInput 汇总单步统一延迟工具池切分所需的权威输入。
type ToolPoolInput struct {
	SessionID           string
	ContextEpoch        uint64
	EligibleDefs        []llm.ToolDefinition
	EligibleMetas       []prompt.ToolMeta
	Registry            *Registry
	HasToolLimit        bool
	AllowedTools        map[string]struct{}
	PinnedTools         map[string]bool
	DeferTokenThreshold int
	ForceDeferred       bool
}

// ToolPoolPlan 描述单步确定性切分后的 Direct 直曝工具、Deferred 延迟池、代理可见性与 S3 目录段。
type ToolPoolPlan struct {
	Eligible        map[string]prompt.ToolRef
	DirectDefs      []llm.ToolDefinition
	DirectMetas     []prompt.ToolMeta
	Deferred        []DeferredToolCandidate
	DeferredByName  map[string]DeferredToolCandidate
	StepToolGens    map[string]uint64
	ExposeProxy     bool
	AutoDeferred    bool
	CatalogSection  string
	EstimatedTokens int
}

// PlanToolPool 严格按 Exposed ⊆ Eligible ⊆ Executable 不变量单轨切分 Direct 与 Deferred：
// 1. 用户/宿主置顶常驻工具（Pinned）、核心内置工具与未声明 Defer 的官方内置插件工具保留在 Direct；
// 2. 清单单向声明 Defer: true 的工具在代理可用时始终转入 Deferred；
// 3. 其余第三方外部插件与非常驻 MCP 工具在总定义估算超过阈值（或会话已进入延迟模式）时转入 Deferred；
// 4. 当 AllowTools == &[]{} 或 Deferred 为空时，同步隐藏 tool_search 与 tool_call 代理工具本身。
func PlanToolPool(in ToolPoolInput) ToolPoolPlan {
	plan := ToolPoolPlan{
		Eligible:       make(map[string]prompt.ToolRef),
		DeferredByName: make(map[string]DeferredToolCandidate),
		StepToolGens:   make(map[string]uint64),
	}
	if in.HasToolLimit && len(in.AllowedTools) == 0 {
		return plan
	}

	threshold := in.DeferTokenThreshold
	if threshold <= 0 {
		threshold = DefaultDeferToolTokens
	}
	metaByName := make(map[string]prompt.ToolMeta, len(in.EligibleMetas))
	for _, m := range in.EligibleMetas {
		if m.Name != "" {
			metaByName[m.Name] = m
		}
	}

	var directDefs []llm.ToolDefinition
	var explicitDeferredDefs []llm.ToolDefinition
	var movableDefs []llm.ToolDefinition
	var proxyDefs []llm.ToolDefinition
	seen := make(map[string]bool, len(in.EligibleDefs))

	for _, def := range in.EligibleDefs {
		name := strings.TrimSpace(def.Name)
		if name == "" || seen[name] {
			continue
		}
		if name == ProxyToolSearch || name == ProxyToolCall {
			seen[name] = true
			proxyDefs = append(proxyDefs, def)
			continue
		}
		if in.HasToolLimit {
			if _, ok := in.AllowedTools[name]; !ok {
				continue
			}
		}
		seen[name] = true
		meta := metaByName[name]
		if meta.Name == "" {
			meta.Name = name
			metaByName[name] = meta
		}
		regMeta, hasReg := ToolRegistration{}, false
		if in.Registry != nil {
			regMeta, hasReg = in.Registry.ToolRegistrationMeta(name)
		}
		if hasReg && regMeta.InstanceGen > 0 {
			plan.StepToolGens[name] = regMeta.InstanceGen
		}
		ro := false
		if hasReg && regMeta.Tool != nil {
			ro = regMeta.Tool.ReadOnly()
		}
		plan.Eligible[name] = prompt.ToolRef{
			Name:     name,
			Plugin:   cmp.Or(meta.Plugin, regMeta.PluginID),
			Category: meta.Category,
			ReadOnly: ro,
		}
		switch classifyToolExposure(name, meta, in.PinnedTools) {
		case exposureDirect:
			directDefs = append(directDefs, def)
		case exposureExplicitDefer:
			explicitDeferredDefs = append(explicitDeferredDefs, def)
		default:
			movableDefs = append(movableDefs, def)
		}
	}

	hasSearchProxy, hasCallProxy := false, false
	for _, pdef := range proxyDefs {
		if pdef.Name == ProxyToolSearch {
			hasSearchProxy = true
		}
		if pdef.Name == ProxyToolCall {
			hasCallProxy = true
		}
	}
	canExposeProxies := hasSearchProxy && hasCallProxy

	est := EstimateToolDefinitionsTokens(movableDefs)
	plan.EstimatedTokens = est
	deferAuto := canExposeProxies && len(movableDefs) > 0 && (in.ForceDeferred || est > threshold)
	plan.AutoDeferred = deferAuto

	var deferredDefs []llm.ToolDefinition
	if canExposeProxies {
		deferredDefs = append(deferredDefs, explicitDeferredDefs...)
		if deferAuto {
			deferredDefs = append(deferredDefs, movableDefs...)
		} else {
			directDefs = append(directDefs, movableDefs...)
		}
	} else {
		directDefs = append(directDefs, explicitDeferredDefs...)
		directDefs = append(directDefs, movableDefs...)
	}

	if len(deferredDefs) > 0 {
		plan.ExposeProxy = true
		for _, def := range deferredDefs {
			meta := metaByName[def.Name]
			regMeta := ToolRegistration{}
			if in.Registry != nil {
				regMeta, _ = in.Registry.ToolRegistrationMeta(def.Name)
			}
			pid := cmp.Or(regMeta.PluginID, meta.Plugin)
			rev := cmp.Or(regMeta.SchemaRev, ComputeToolSchemaRev(def))
			ro := false
			if regMeta.Tool != nil {
				ro = regMeta.Tool.ReadOnly()
			}
			cand := DeferredToolCandidate{
				Name:        def.Name,
				PluginID:    pid,
				SourceLabel: deferredSourceLabel(def.Name, pid),
				Description: def.Description,
				InputSchema: def.InputSchema,
				ReadOnly:    ro,
				InstanceGen: regMeta.InstanceGen,
				SchemaRev:   rev,
				Ref: DeferredToolRef{
					SessionID:       in.SessionID,
					ContextEpoch:    in.ContextEpoch,
					CanonicalToolID: def.Name,
					InstanceGen:     regMeta.InstanceGen,
					SchemaRev:       rev,
				},
			}
			plan.Deferred = append(plan.Deferred, cand)
			plan.DeferredByName[def.Name] = cand
			ref := plan.Eligible[def.Name]
			ref.Deferred = true
			plan.Eligible[def.Name] = ref
		}
		for _, pdef := range proxyDefs {
			directDefs = append(directDefs, pdef)
		}
		plan.CatalogSection = BuildDeferredCatalogSection(plan.Deferred)
	}

	plan.DirectDefs = prompt.SortTools(directDefs, metaByName)
	plan.DirectMetas = make([]prompt.ToolMeta, 0, len(plan.DirectDefs))
	for _, d := range plan.DirectDefs {
		plan.DirectMetas = append(plan.DirectMetas, metaByName[d.Name])
	}
	return plan
}

// EstimateToolDefinitionsTokens 按 1 token ≈ 3.5 字符估算一组工具定义的 token 规模。
func EstimateToolDefinitionsTokens(defs []llm.ToolDefinition) int {
	if len(defs) == 0 {
		return 0
	}
	var b strings.Builder
	for _, d := range defs {
		b.WriteString(d.Name)
		b.WriteString(d.Description)
		if raw, err := json.Marshal(d.InputSchema); err == nil {
			b.Write(raw)
		}
	}
	return int(math.Ceil(float64(b.Len()) / 3.5))
}

// VerifyDeferredRef 校验延迟调用携带的绑定引用是否与当前会话、上下文世代、实时插件代际及 Schema 摘要一致。
func VerifyDeferredRef(ref DeferredToolRef, expectedSessionID string, expectedEpoch uint64, live ToolRegistration) error {
	if ref.SessionID != "" && expectedSessionID != "" && ref.SessionID != expectedSessionID {
		return fmt.Errorf("deferred tool ref session mismatch (%q != %q)", ref.SessionID, expectedSessionID)
	}
	if ref.ContextEpoch > 0 && expectedEpoch > 0 && ref.ContextEpoch != expectedEpoch {
		return fmt.Errorf("deferred tool ref expired: context epoch %d != current %d", ref.ContextEpoch, expectedEpoch)
	}
	if ref.CanonicalToolID != "" && live.Name != "" && ref.CanonicalToolID != live.Name {
		return fmt.Errorf("deferred tool ref target mismatch (%q != %q)", ref.CanonicalToolID, live.Name)
	}
	if ref.InstanceGen > 0 && live.InstanceGen != ref.InstanceGen {
		return fmt.Errorf("deferred tool ref expired: plugin %q instanceGen %d != live %d", live.PluginID, ref.InstanceGen, live.InstanceGen)
	}
	if ref.SchemaRev != "" && live.SchemaRev != "" && ref.SchemaRev != live.SchemaRev {
		return fmt.Errorf("deferred tool ref expired: schema revision changed for %q", live.Name)
	}
	return nil
}

// SearchDeferredCandidates 仅在当前会话已过滤的 Deferred 候选池内按关键词与来源检索，
// 绝不扫描全局注册表，并单跳返回完整 InputSchema 与绑定引用。
func SearchDeferredCandidates(pool []DeferredToolCandidate, query, source string, limit int) ([]DeferredToolCandidate, int) {
	if limit < 1 {
		limit = defaultDeferredLimit
	}
	if limit > maxDeferredLimit {
		limit = maxDeferredLimit
	}
	srcFilter := strings.ToLower(strings.TrimSpace(source))
	scoped := make([]DeferredToolCandidate, 0, len(pool))
	for _, c := range pool {
		if srcFilter != "" && !strings.EqualFold(c.SourceLabel, srcFilter) && !strings.EqualFold(c.PluginID, srcFilter) {
			continue
		}
		scoped = append(scoped, c)
	}
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	type scored struct {
		cand  DeferredToolCandidate
		score int
	}
	var hits []scored
	for _, c := range scoped {
		if len(tokens) == 0 {
			hits = append(hits, scored{cand: c, score: 1})
			continue
		}
		nameLow := strings.ToLower(c.Name)
		srcLow := strings.ToLower(c.SourceLabel + " " + c.PluginID)
		descLow := strings.ToLower(c.Description)
		s := 0
		for _, tok := range tokens {
			if strings.Contains(nameLow, tok) {
				s += 6
			} else if strings.Contains(srcLow, tok) {
				s += 4
			} else if strings.Contains(descLow, tok) {
				s += 2
			}
		}
		if s > 0 {
			hits = append(hits, scored{cand: c, score: s})
		}
	}
	slices.SortStableFunc(hits, func(a, b scored) int {
		if a.score != b.score {
			return cmp.Compare(b.score, a.score)
		}
		return cmp.Compare(a.cand.Name, b.cand.Name)
	})
	total := len(hits)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]DeferredToolCandidate, len(hits))
	for i, h := range hits {
		out[i] = h.cand
	}
	return out, total
}

// BuildDeferredCatalogSection 生成注入 S3_knowledge_index 的精简延迟工具目录（统一覆盖插件与 MCP 工具）。
func BuildDeferredCatalogSection(deferred []DeferredToolCandidate) string {
	if len(deferred) == 0 {
		return ""
	}
	groups := make(map[string][]string)
	var order []string
	for _, c := range deferred {
		src := cmp.Or(strings.TrimSpace(c.SourceLabel), "extensions")
		if _, ok := groups[src]; !ok {
			order = append(order, src)
		}
		groups[src] = append(groups[src], c.Name)
	}
	sort.Strings(order)
	lines := []string{
		"## Deferred tools to search for",
		"",
		fmt.Sprintf("These plugin and MCP tools are deferred to keep the tool schema compact. Call `%s` to fetch the input schema and bound ref, then invoke it with `%s`.", ProxyToolSearch, ProxyToolCall),
		"",
	}
	for _, src := range order {
		names := append([]string(nil), groups[src]...)
		sort.Strings(names)
		summary := ""
		for _, n := range names {
			next := n
			if summary != "" {
				next = summary + ", " + n
			}
			if len(next) > 240 {
				summary += ", …"
				break
			}
			summary = next
		}
		lines = append(lines, fmt.Sprintf("- %s (%d tools): %s", src, len(names), summary))
	}
	return strings.Join(lines, "\n")
}

// FormatDeferredSearchResult 将检索命中的延迟工具格式化为包含完整 InputSchema 与绑定 ref 的单跳文本响应。
func FormatDeferredSearchResult(shown []DeferredToolCandidate, total int) string {
	parts := make([]string, 0, len(shown)+1)
	for _, c := range shown {
		schemaRaw, _ := json.Marshal(c.InputSchema)
		refRaw, _ := json.Marshal(c.Ref)
		var b strings.Builder
		fmt.Fprintf(&b, "### %s (source: %s)\n", c.Name, cmp.Or(c.SourceLabel, "plugin"))
		if desc := strings.TrimSpace(c.Description); desc != "" {
			b.WriteString(desc)
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "Input schema: %s\n", string(schemaRaw))
		fmt.Fprintf(&b, "Ref: %s", string(refRaw))
		parts = append(parts, b.String())
	}
	footer := fmt.Sprintf(`Call one with %s: {"tool": "<name above>", "ref": <Ref above>, "arguments": {…matching its input schema}}.`, ProxyToolCall)
	if more := total - len(shown); more > 0 {
		footer += fmt.Sprintf(` %d more matched; add words or pass "source" to narrow.`, more)
	}
	parts = append(parts, footer)
	return strings.Join(parts, "\n\n")
}

type toolExposureClass uint8

const (
	exposureDirect toolExposureClass = iota
	exposureAutoMovable
	exposureExplicitDefer
)

func classifyToolExposure(name string, meta prompt.ToolMeta, pinned map[string]bool) toolExposureClass {
	if meta.Pinned || (pinned != nil && pinned[name]) {
		return exposureDirect
	}
	if meta.Defer {
		return exposureExplicitDefer
	}
	if strings.HasPrefix(name, "mcp__") {
		return exposureAutoMovable
	}
	if meta.Builtin || strings.TrimSpace(meta.Plugin) == "" {
		return exposureDirect
	}
	return exposureAutoMovable
}

func deferredSourceLabel(toolName, pluginID string) string {
	if strings.HasPrefix(toolName, "mcp__") {
		rest := strings.TrimPrefix(toolName, "mcp__")
		if idx := strings.Index(rest, "__"); idx > 0 {
			return rest[:idx]
		}
		return "mcp"
	}
	if pid := strings.TrimSpace(pluginID); pid != "" {
		return pid
	}
	return "plugin"
}

func canonicalMutationApprovalSubject(toolName string, finalInput json.RawMessage, approvalScope string) string {
	sum := sha256.Sum256(finalInput)
	scope := strings.TrimSpace(approvalScope)
	base := fmt.Sprintf("tool:%s:input:%s", strings.TrimSpace(toolName), hex.EncodeToString(sum[:8]))
	if scope != "" {
		return scope + "::" + base
	}
	return base
}
