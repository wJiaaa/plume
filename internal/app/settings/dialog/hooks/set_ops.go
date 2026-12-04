// set_ops.go 提供 HookSet 的深拷贝、按位增删以及进程模式参数的引号感知切分与格式化辅助。
package hooks

import (
	"fmt"
	"strconv"
	"strings"

	corehooks "plume/internal/core/agent/runtime/hooks"
)

func cloneHookSet(in corehooks.HookSet) corehooks.HookSet {
	out := corehooks.HookSet{Events: make(map[corehooks.Event][]corehooks.MatcherGroup, len(in.Events))}
	for ev, groups := range in.Events {
		gCopy := make([]corehooks.MatcherGroup, len(groups))
		for i, g := range groups {
			hCopy := make([]corehooks.HookDefinition, len(g.Hooks))
			copy(hCopy, g.Hooks)
			gCopy[i] = corehooks.MatcherGroup{Matcher: g.Matcher, Hooks: hCopy}
		}
		out.Events[ev] = gCopy
	}
	return out
}

func removeHookAt(set *corehooks.HookSet, ev corehooks.Event, gIdx, hIdx int) {
	if set == nil || set.Events == nil {
		return
	}
	groups := set.Events[ev]
	if gIdx < 0 || gIdx >= len(groups) {
		return
	}
	hooks := groups[gIdx].Hooks
	if hIdx < 0 || hIdx >= len(hooks) {
		return
	}
	groups[gIdx].Hooks = append(hooks[:hIdx], hooks[hIdx+1:]...)
	if len(groups[gIdx].Hooks) == 0 {
		groups = append(groups[:gIdx], groups[gIdx+1:]...)
	}
	if len(groups) == 0 {
		delete(set.Events, ev)
	} else {
		set.Events[ev] = groups
	}
}

func appendHook(set *corehooks.HookSet, ev corehooks.Event, matcher string, def corehooks.HookDefinition) {
	if set.Events == nil {
		set.Events = map[corehooks.Event][]corehooks.MatcherGroup{}
	}
	groups := set.Events[ev]
	for i := range groups {
		if strings.TrimSpace(groups[i].Matcher) == matcher {
			groups[i].Hooks = append(groups[i].Hooks, def)
			set.Events[ev] = groups
			return
		}
	}
	set.Events[ev] = append(groups, corehooks.MatcherGroup{
		Matcher: matcher,
		Hooks:   []corehooks.HookDefinition{def},
	})
}

// parseArgs 按空白切分进程参数，支持双引号与单引号包裹含空格参数。
func parseArgs(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	var out []string
	var cur strings.Builder
	var quote rune
	inToken := false
	for _, r := range trimmed {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inToken = true
		case r == ' ' || r == '\t' || r == '\n':
			if inToken {
				out = append(out, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed quote %q in args", quote)
	}
	if inToken {
		out = append(out, cur.String())
	}
	return out, nil
}

func formatArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	parts := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t\"") {
			parts[i] = strconv.Quote(a)
		} else {
			parts[i] = a
		}
	}
	return strings.Join(parts, " ")
}
