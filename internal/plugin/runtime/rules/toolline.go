// toolline.go 实现面向对话工具行的零 IPC ToolLineRule 注册、移除、索引维护与纯内存摘要求值器。
package rules

import (
	"maps"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/uischema"
)

// EvaluatedToolField 表示工具行展开区中单个已求值的零 IPC 展示字段。
type EvaluatedToolField struct {
	Label string
	Value string
	Kind  uischema.ToolLineFieldKind
}

// EvaluatedToolLine 表示单条工具调用经 ToolLineRule 零 IPC 求值后的摘要与展开字段结果。
type EvaluatedToolLine struct {
	Verb         string
	Target       string
	Path         string
	Detail       string
	ExpandFields []EvaluatedToolField
}

// SetToolLineRules 注册或替换指定插件的零 IPC 工具行摘要规则集合。
// 后注册的插件覆盖同名工具或别名；传入空切片或无合法规则时等价于清除该插件规则。
func (st *Store) SetToolLineRules(owner string, rules []uischema.ToolLineRule) {
	if st == nil || owner == "" {
		return
	}
	if len(rules) == 0 {
		st.RemoveToolLineRules(owner)
		return
	}
	valid := make([]uischema.ToolLineRule, 0, len(rules))
	for _, r := range rules {
		if r.Validate() != nil {
			continue
		}
		valid = append(valid, cloneToolLineRule(r))
	}
	if len(valid) == 0 {
		st.RemoveToolLineRules(owner)
		return
	}
	if st.toolRulesByOwner == nil {
		st.toolRulesByOwner = make(map[string][]uischema.ToolLineRule)
	}
	st.toolRulesByOwner[owner] = valid
	st.toolRuleOwners = moveOwnerToTail(st.toolRuleOwners, owner)
	st.rebuildToolRuleIndex()
}

// RemoveToolLineRules 移除指定插件注册的全部工具行摘要规则，并自动恢复被其遮蔽的前序插件规则。
func (st *Store) RemoveToolLineRules(owner string) {
	if st == nil || owner == "" || st.toolRulesByOwner == nil {
		return
	}
	if _, exists := st.toolRulesByOwner[owner]; !exists {
		return
	}
	delete(st.toolRulesByOwner, owner)
	st.toolRuleOwners = removeOwner(st.toolRuleOwners, owner)
	st.rebuildToolRuleIndex()
}

func (st *Store) lookupToolLineRule(toolName string) (uischema.ToolLineRule, bool) {
	if st == nil || toolName == "" || len(st.toolRuleIndex) == 0 {
		return uischema.ToolLineRule{}, false
	}
	rule, ok := st.toolRuleIndex[toolName]
	if !ok {
		return uischema.ToolLineRule{}, false
	}
	return cloneToolLineRule(rule), true
}

// EvalToolLine 基于 ToolLineRule、当前界面语言与工具入参/结果详情执行纯内存零 IPC 求值。
// 缺失、空值或非法的路径表达式会被安全忽略，避免热路径分配压力。
func EvalToolLine(rule uischema.ToolLineRule, lang string, args, details map[string]any) EvaluatedToolLine {
	out := EvaluatedToolLine{
		Verb: rule.ResolveVerb(lang),
	}
	if rule.TargetExpr != "" {
		if v, ok := uischema.ResolveExpr(rule.TargetExpr, args, details); ok {
			out.Target = v
		}
	}
	if rule.PathExpr != "" {
		if v, ok := uischema.ResolveExpr(rule.PathExpr, args, details); ok {
			out.Path = v
		}
	}
	if rule.DetailExpr != "" {
		if v, ok := uischema.ResolveExpr(rule.DetailExpr, args, details); ok {
			out.Detail = v
		}
	}
	if len(rule.ExpandFields) == 0 {
		return out
	}
	for _, f := range rule.ExpandFields {
		v, ok := uischema.ResolveExpr(f.Expr, args, details)
		if !ok {
			continue
		}
		if out.ExpandFields == nil {
			out.ExpandFields = make([]EvaluatedToolField, 0, len(rule.ExpandFields))
		}
		out.ExpandFields = append(out.ExpandFields, EvaluatedToolField{
			Label: f.Label,
			Value: v,
			Kind:  f.EffectiveKind(),
		})
	}
	return out
}

// EvalToolLineFor 按工具名（支持主工具名与已声明别名）查找已注册规则并执行纯内存零 IPC 求值。
// 未命中任何规则时返回零值与 false。
func (st *Store) EvalToolLineFor(toolName, lang string, args, details map[string]any) (EvaluatedToolLine, bool) {
	if st == nil || toolName == "" || len(st.toolRuleIndex) == 0 {
		return EvaluatedToolLine{}, false
	}
	rule, ok := st.toolRuleIndex[toolName]
	if !ok {
		return EvaluatedToolLine{}, false
	}
	return EvalToolLine(rule, lang, args, details), true
}

func cloneToolLineRule(r uischema.ToolLineRule) uischema.ToolLineRule {
	out := r
	if len(r.Aliases) > 0 {
		out.Aliases = slices.Clone(r.Aliases)
	}
	if len(r.VerbByLang) > 0 {
		out.VerbByLang = maps.Clone(r.VerbByLang)
	}
	if len(r.ExpandFields) > 0 {
		out.ExpandFields = slices.Clone(r.ExpandFields)
	}
	return out
}

func (st *Store) rebuildToolRuleIndex() {
	if len(st.toolRuleOwners) == 0 {
		st.toolRuleIndex = nil
		return
	}
	idx := make(map[string]uischema.ToolLineRule)
	for _, owner := range st.toolRuleOwners {
		for _, rule := range st.toolRulesByOwner[owner] {
			idx[rule.Tool] = rule
			if owner != "" && !strings.Contains(rule.Tool, "/") {
				idx[owner+"/"+rule.Tool] = rule
			}
			for _, alias := range rule.Aliases {
				idx[alias] = rule
				if owner != "" && !strings.Contains(alias, "/") {
					idx[owner+"/"+alias] = rule
				}
			}
		}
	}
	if len(idx) == 0 {
		st.toolRuleIndex = nil
		return
	}
	st.toolRuleIndex = idx
}
