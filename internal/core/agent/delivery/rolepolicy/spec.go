// spec.go 定义 RoleSpec、RoleBinding 与 SessionContext 纯值模型，以及单向收紧（Tighten）、
// 三态允许名单交集、工具归属隔离（plugin_owned / denyBuiltinTools）与有效工具集合计算。
package rolepolicy

import (
	"cmp"
	"slices"
	"strings"
)

// 角色人格策略、长期记忆访问级别与权限档位上限的纯值规范常量（零 pluginapi 依赖）。
const (
	PersonaPolicyInherit = "inherit"
	PersonaPolicyReplace = "replace"
	PersonaPolicyNone    = "none"

	MemoryAccessNone      = "none"
	MemoryAccessRead      = "read"
	MemoryAccessReadWrite = "readwrite"

	PermissionAsk    = "ask"
	PermissionAuto   = "auto"
	PermissionBypass = "bypass"
)

// RoleSpec 描述协作角色或会话绑定的完整策略契约。
// AllowTools 使用单轨三态 *[]string：nil 表示未限制，&[]string{} 表示禁止全部工具，&[...] 表示严格白名单。
type RoleSpec struct {
	ID                string    `json:"role,omitempty"`
	Owner             string    `json:"owner,omitempty"`
	Origin            string    `json:"origin,omitempty"`
	Duty              string    `json:"duty,omitempty"`
	PersonaPolicy     string    `json:"personaPolicy,omitempty"`
	ReadOnly          bool      `json:"readOnly,omitempty"`
	PermissionCeiling string    `json:"permissionCeiling,omitempty"`
	MemoryAccess      string    `json:"memoryAccess,omitempty"`
	Interactions      []string  `json:"interactions,omitempty"`
	AllowTools        *[]string `json:"allowTools,omitempty"`
	DenyTools         []string  `json:"denyTools,omitempty"`
	DeliveryTools     []string  `json:"deliveryTools,omitempty"`
	ExtraRules        string    `json:"extraRules,omitempty"`
}

// RoleBinding 是投影给 Agent 内核上下文解析器（S1 <plume:role>）的角色绑定快照，
// 与 RoleSpec 共用单一纯值结构以消除跨字段手抄。
type RoleBinding = RoleSpec

// SessionContext 描述单次工具过滤与只读判定所需的纯值会话归属与受限状态快照（零 *session.Store 依赖）。
type SessionContext struct {
	SessionID        string
	Owner            string
	OwnerKnown       bool
	Restricted       bool
	DenyBuiltinTools []string
}

// CloneStringSlicePtr 深拷贝三态字符串切片指针；非 nil 源指针即使长度为 0 也保证返回非 nil 空切片指针。
func CloneStringSlicePtr(src *[]string) *[]string {
	if src == nil {
		return nil
	}
	cp := make([]string, len(*src))
	copy(cp, *src)
	return &cp
}

// Clone 返回 RoleSpec 的完整深拷贝。
func (s RoleSpec) Clone() RoleSpec {
	s.Interactions = slices.Clone(s.Interactions)
	s.AllowTools = CloneStringSlicePtr(s.AllowTools)
	s.DenyTools = slices.Clone(s.DenyTools)
	s.DeliveryTools = slices.Clone(s.DeliveryTools)
	return s
}

// Normalized 返回规整后的 RoleSpec 副本：清洗字段空白、规范枚举、去重工具列表，
// 并在 ReadOnly 为真时从 AllowTools 与 DeliveryTools 剔除真写/执行工具（保留 todo_write 与非写交付工具，且保持三态空集语义）。
func (s RoleSpec) Normalized() RoleSpec {
	out := RoleSpec{
		ID:                strings.TrimSpace(s.ID),
		Owner:             strings.TrimSpace(s.Owner),
		Origin:            strings.TrimSpace(s.Origin),
		Duty:              strings.TrimSpace(s.Duty),
		PersonaPolicy:     normalizePersonaPolicy(s.PersonaPolicy),
		ReadOnly:          s.ReadOnly,
		PermissionCeiling: NormalizePermissionCeiling(s.PermissionCeiling),
		MemoryAccess:      normalizeMemoryAccess(s.MemoryAccess),
		Interactions:      dedupeStrings(s.Interactions),
		DenyTools:         dedupeStrings(s.DenyTools),
		DeliveryTools:     dedupeStrings(s.DeliveryTools),
		ExtraRules:        strings.TrimSpace(s.ExtraRules),
	}
	if out.ReadOnly && len(out.DeliveryTools) > 0 {
		out.DeliveryTools = filterNonWriteDeliveryTools(out.DeliveryTools, out.DenyTools)
	}
	if s.AllowTools != nil {
		allow := dedupeStrings(*s.AllowTools)
		if out.ReadOnly {
			allow = stripReadOnlyDisallowedTools(allow)
		}
		if allow == nil {
			allow = []string{}
		}
		out.AllowTools = &allow
	}
	return out
}

// ToBinding 将角色策略规整并补全默认 Origin 与 Duty/ExtraRules 归位后，返回供上层 Agent ContextResolver 消费的不可变副本。
func (s RoleSpec) ToBinding() *RoleBinding {
	norm := s.Normalized()
	if norm.Duty == "" {
		norm.Duty = norm.ExtraRules
		norm.ExtraRules = ""
	} else if norm.ExtraRules == norm.Duty {
		norm.ExtraRules = ""
	}
	if norm.Origin == "" && norm.Owner != "" {
		if strings.HasPrefix(strings.ToLower(norm.Owner), "plume.") {
			norm.Origin = "builtin"
		} else {
			norm.Origin = "plugin"
		}
	}
	return &norm
}

// Tighten 将请求侧基础策略 base 与声明侧权威约束 constraint 做单向收紧合并：
//   - ReadOnly 只能 false -> true；
//   - DenyTools 取并集；
//   - AllowTools 按三态 *[]string 取交集（任一为 &[]string{} 或交集为空时保持非 nil 空切片，禁止全部工具）；
//   - DeliveryTools 单向收紧：constraint.ReadOnly 为真时仅允许来自 constraint 的显式授权（双侧非空取交集），
//     base.ReadOnly 为真时绝不扩大交付工具授权，其余双侧非空同样取交集，绝不取并集；
//   - PermissionCeiling 与 MemoryAccess 取更严格档位；
//   - Interactions 在双侧均声明时取交集；
//   - 最终当 ReadOnly 为真时从 AllowTools 与 DeliveryTools 硬剔除真写/执行工具，同时保留 todo_write 与非写交付工具。
func Tighten(base, constraint RoleSpec) RoleSpec {
	out := RoleSpec{
		ID:                cmp.Or(strings.TrimSpace(base.ID), strings.TrimSpace(constraint.ID)),
		Owner:             cmp.Or(strings.TrimSpace(base.Owner), strings.TrimSpace(constraint.Owner)),
		Origin:            cmp.Or(strings.TrimSpace(base.Origin), strings.TrimSpace(constraint.Origin)),
		Duty:              cmp.Or(strings.TrimSpace(constraint.Duty), strings.TrimSpace(base.Duty)),
		PersonaPolicy:     cmp.Or(normalizePersonaPolicy(constraint.PersonaPolicy), normalizePersonaPolicy(base.PersonaPolicy)),
		ReadOnly:          base.ReadOnly || constraint.ReadOnly,
		PermissionCeiling: tightenPermissionCeiling(base.PermissionCeiling, constraint.PermissionCeiling),
		MemoryAccess:      tightenMemoryAccess(base.MemoryAccess, constraint.MemoryAccess),
		Interactions:      tightenInteractions(base.Interactions, constraint.Interactions),
		DenyTools:         unionStrings(base.DenyTools, constraint.DenyTools),
		DeliveryTools:     tightenDeliveryTools(base, constraint),
		ExtraRules:        cmp.Or(strings.TrimSpace(base.ExtraRules), strings.TrimSpace(constraint.ExtraRules)),
	}
	out.AllowTools = intersectTriStateAllow(base.AllowTools, constraint.AllowTools)
	return out.Normalized()
}

func tightenDeliveryTools(base, constraint RoleSpec) []string {
	baseTools := dedupeStrings(base.DeliveryTools)
	constraintTools := dedupeStrings(constraint.DeliveryTools)
	switch {
	case constraint.ReadOnly:
		// 因为 constraint 是只读权威声明，所以 DeliveryTools 只能取其显式授权或其与 base 的交集，禁止请求侧注入工具。
		if len(constraintTools) == 0 {
			return nil
		}
		if len(baseTools) == 0 {
			return constraintTools
		}
		return IntersectAllowlists(baseTools, constraintTools)
	case base.ReadOnly:
		// 因为 base 已处于只读收紧态，所以即使 constraint 非只读也绝不能借 Tighten 扩大交付工具授权。
		if len(baseTools) == 0 {
			return nil
		}
		if len(constraintTools) == 0 {
			return baseTools
		}
		return IntersectAllowlists(baseTools, constraintTools)
	case len(baseTools) == 0:
		return constraintTools
	case len(constraintTools) == 0:
		return baseTools
	default:
		return IntersectAllowlists(baseTools, constraintTools)
	}
}

func intersectTriStateAllow(a, b *[]string) *[]string {
	switch {
	case a == nil && b == nil:
		return nil
	case a == nil:
		return CloneStringSlicePtr(b)
	case b == nil:
		return CloneStringSlicePtr(a)
	default:
		inter := IntersectAllowlists(*a, *b)
		return &inter
	}
}

// IntersectAllowlists 计算两组允许工具列表的收紧交集：
// 当一侧为短名、另一侧为同名带命名空间完整名时，保留更精确的完整名；始终返回非 nil 切片以维持三态语义。
func IntersectAllowlists(a, b []string) []string {
	out := make([]string, 0, min(len(a), len(b)))
	seen := make(map[string]struct{}, min(len(a), len(b)))
	addUnique := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		key := strings.ToLower(trimmed)
		if key == "" {
			return
		}
		if _, dup := seen[key]; !dup {
			seen[key] = struct{}{}
			out = append(out, trimmed)
		}
	}
	for _, rawA := range a {
		normA := strings.ToLower(strings.TrimSpace(rawA))
		if normA == "" {
			continue
		}
		if MatchesToolList(b, normA) {
			addUnique(rawA)
			continue
		}
		if isQualifiedToolName(normA) {
			continue
		}
		for _, rawB := range b {
			normB := strings.ToLower(strings.TrimSpace(rawB))
			if normB != "" && LocalToolName(normB) == normA {
				addUnique(rawB)
			}
		}
	}
	return out
}

// AllowsOwnedTool 对工具归属作用域（plugin_owned）与归属模块内置禁用清单执行通用 fail-closed 过滤，
// 不包含任何特定插件 ID 的硬编码特判。
func AllowsOwnedTool(tool ToolDescriptor, sess SessionContext) bool {
	if strings.EqualFold(strings.TrimSpace(tool.SessionScope), ToolScopePluginOwned) {
		wantOwner := toolOwner(tool)
		if wantOwner == "" || !sess.OwnerKnown || strings.TrimSpace(sess.SessionID) == "" {
			return false
		}
		return strings.EqualFold(strings.TrimSpace(sess.Owner), wantOwner)
	}
	if isBuiltinTool(tool) && sess.OwnerKnown && strings.TrimSpace(sess.Owner) != "" && len(sess.DenyBuiltinTools) > 0 {
		if MatchesToolList(sess.DenyBuiltinTools, tool.Name) {
			return false
		}
	}
	return true
}

func toolOwner(tool ToolDescriptor) string {
	if owner := strings.ToLower(strings.TrimSpace(tool.PluginID)); owner != "" {
		return owner
	}
	name := strings.ToLower(strings.TrimSpace(tool.Name))
	if prefix, _, ok := strings.Cut(name, "/"); ok {
		return strings.TrimSpace(prefix)
	}
	return ""
}

func isBuiltinTool(tool ToolDescriptor) bool {
	if tool.Builtin {
		return true
	}
	pid := strings.ToLower(strings.TrimSpace(tool.PluginID))
	return pid == "" || pid == "plume.tools"
}

// AllowsTool 依据工具归属隔离、拒绝优先、三态允许白名单与只读安全分类判定工具是否放行。
// 当 spec 为 nil 时，受限会话（sess.Restricted）遵循 fail-closed 拒绝全部工具。
func AllowsTool(spec *RoleSpec, tool ToolDescriptor, sess SessionContext) bool {
	if !AllowsOwnedTool(tool, sess) {
		return false
	}
	if spec == nil {
		return !sess.Restricted
	}
	if MatchesToolList(spec.DenyTools, tool.Name) {
		return false
	}
	if spec.AllowTools != nil && !MatchesToolList(*spec.AllowTools, tool.Name) {
		return false
	}
	if spec.ReadOnly {
		// 因为只读角色下的内置 bash/bash_output 由执行期 EffectiveReadOnly 强制只读命令校验与沙箱约束，
		// 所以仅在 AllowTools 显式授权且确属内置工具时放行，AllowTools==nil 或第三方同名工具一律拒绝。
		if spec.AllowTools != nil && !tool.Mutating && isBuiltinTool(tool) && IsBuiltinSandboxShellTool(tool.Name) {
			return true
		}
		if !IsReadOnlyAllowedTool(tool, spec.DeliveryTools) {
			return false
		}
	}
	return true
}

// EffectiveTools 按指定角色策略与会话上下文过滤候选工具目录，保序返回最终有效工具集合。
func EffectiveTools(spec *RoleSpec, catalog []ToolDescriptor, sess SessionContext) []ToolDescriptor {
	out := make([]ToolDescriptor, 0, len(catalog))
	for _, tool := range catalog {
		if AllowsTool(spec, tool, sess) {
			out = append(out, tool)
		}
	}
	return out
}

// IsSessionReadOnly 判定会话在当前角色策略下是否应强制处于只读模式；
// 受限会话缺失策略时遵循 fail-closed 返回 true。
func IsSessionReadOnly(spec *RoleSpec, sess SessionContext) bool {
	if spec == nil {
		return sess.Restricted
	}
	return spec.ReadOnly
}

// NormalizePermissionCeiling 规范化角色权限档位上限，未知取值归空。
func NormalizePermissionCeiling(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case PermissionAsk:
		return PermissionAsk
	case PermissionAuto:
		return PermissionAuto
	case PermissionBypass:
		return PermissionBypass
	default:
		return ""
	}
}

func normalizePersonaPolicy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case PersonaPolicyInherit:
		return PersonaPolicyInherit
	case PersonaPolicyReplace:
		return PersonaPolicyReplace
	case PersonaPolicyNone:
		return PersonaPolicyNone
	default:
		return ""
	}
}

func normalizeMemoryAccess(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case MemoryAccessNone:
		return MemoryAccessNone
	case MemoryAccessRead:
		return MemoryAccessRead
	case MemoryAccessReadWrite:
		return MemoryAccessReadWrite
	default:
		return ""
	}
}

func permissionRank(mode string) int {
	switch mode {
	case PermissionAsk:
		return 1
	case PermissionAuto:
		return 2
	case PermissionBypass:
		return 3
	default:
		return 0
	}
}

func tightenPermissionCeiling(a, b string) string {
	na := NormalizePermissionCeiling(a)
	nb := NormalizePermissionCeiling(b)
	if na == "" {
		return nb
	}
	if nb == "" {
		return na
	}
	if permissionRank(na) <= permissionRank(nb) {
		return na
	}
	return nb
}

func memoryAccessRank(level string) int {
	switch level {
	case MemoryAccessNone:
		return 1
	case MemoryAccessRead:
		return 2
	case MemoryAccessReadWrite:
		return 3
	default:
		return 0
	}
}

func tightenMemoryAccess(a, b string) string {
	na := normalizeMemoryAccess(a)
	nb := normalizeMemoryAccess(b)
	if na == "" {
		return nb
	}
	if nb == "" {
		return na
	}
	if memoryAccessRank(na) <= memoryAccessRank(nb) {
		return na
	}
	return nb
}

func tightenInteractions(base, constraint []string) []string {
	nb := dedupeStrings(base)
	nc := dedupeStrings(constraint)
	if len(nc) == 0 {
		return nb
	}
	if len(nb) == 0 {
		return nc
	}
	setC := make(map[string]struct{}, len(nc))
	for _, item := range nc {
		setC[strings.ToLower(item)] = struct{}{}
	}
	out := make([]string, 0, min(len(nb), len(nc)))
	for _, item := range nb {
		if _, ok := setC[strings.ToLower(item)]; ok {
			out = append(out, item)
		}
	}
	return out
}

func filterNonWriteDeliveryTools(deliveryTools, denyTools []string) []string {
	out := make([]string, 0, len(deliveryTools))
	for _, item := range deliveryTools {
		if IsWriteOrExecTool(item, "") || MatchesToolList(denyTools, item) {
			continue
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func dedupeStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, raw := range items {
		trimmed := strings.TrimSpace(raw)
		key := strings.ToLower(trimmed)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func unionStrings(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	combined := make([]string, 0, len(a)+len(b))
	combined = append(combined, a...)
	combined = append(combined, b...)
	return dedupeStrings(combined)
}
