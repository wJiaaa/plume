// search_rank.go 实现 MCP 工具名称多模式查找、加权词法检索排序、中英文分词与缺参校验辅助函数。
package mcp

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	camelSplitRe  = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	wordTokenRe   = regexp.MustCompile(`[^a-z0-9\p{Han}]+`)
	scopedNameRe  = regexp.MustCompile(`^(?:mcp__)?([^_./:]+(?:[-_][^_./:]+)*?)(?:__|[./:])(.+)$`)
	searchStopSet = map[string]bool{
		"a": true, "an": true, "the": true, "to": true, "of": true, "in": true, "on": true,
		"for": true, "and": true, "or": true, "with": true, "from": true, "by": true,
		"my": true, "me": true, "i": true, "it": true, "is": true, "be": true,
		"at": true, "as": true, "into": true, "new": true, "mcp": true, "tool": true, "tools": true,
	}
)

// FindTool 按全名、大小写不敏感全名、srv__tool / srv.tool / srv/tool / srv:tool 及唯一裸名查找工具。
func FindTool(tools []ToolEntry, name string) (ToolEntry, bool) {
	wanted := strings.ToLower(name)
	for _, t := range tools {
		if t.Name == name {
			return t, true
		}
	}
	for _, t := range tools {
		if strings.ToLower(t.Name) == wanted {
			return t, true
		}
	}
	var scoped []ToolEntry
	for _, t := range tools {
		srv := strings.ToLower(t.ServerName)
		raw := strings.ToLower(t.RawName)
		if wanted == srv+"__"+raw || wanted == srv+"."+raw || wanted == srv+"/"+raw || wanted == srv+":"+raw {
			scoped = append(scoped, t)
		}
	}
	if len(scoped) == 1 {
		return scoped[0], true
	}
	var bare []ToolEntry
	for _, t := range tools {
		if strings.ToLower(t.RawName) == wanted {
			bare = append(bare, t)
		}
	}
	if len(bare) == 1 {
		return bare[0], true
	}
	return ToolEntry{}, false
}

// RankTools 对工具列表按关键词加权排序（精确命中=1000、工具名权=4、服务名权=3、描述权=1，支持前缀半权与停用词过滤）。
func RankTools(tools []ToolEntry, query string) []ToolEntry {
	wanted := tokenizeQuery(query)
	whole := strings.ToLower(strings.TrimSpace(query))
	type scoredTool struct {
		entry ToolEntry
		score float64
	}
	var scored []scoredTool
	for _, t := range tools {
		if whole != "" && (strings.ToLower(t.Name) == whole || strings.ToLower(t.RawName) == whole) {
			scored = append(scored, scoredTool{entry: t, score: 1000})
			continue
		}
		fields := []struct {
			words  []string
			weight float64
		}{
			{tokenizeQuery(t.RawName), 4},
			{tokenizeQuery(t.ServerName), 3},
			{tokenizeQuery(t.Description), 1},
		}
		total := 0.0
		for _, w := range wanted {
			best := 0.0
			for _, f := range fields {
				for _, cand := range f.words {
					if cand == w {
						if f.weight > best {
							best = f.weight
						}
					} else if len(w) >= 3 && (strings.HasPrefix(cand, w) || strings.HasPrefix(w, cand)) {
						if f.weight/2 > best {
							best = f.weight / 2
						}
					}
				}
			}
			total += best
		}
		if total > 0 {
			scored = append(scored, scoredTool{entry: t, score: total})
		}
	}
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].entry.Name < scored[j].entry.Name
	})
	out := make([]ToolEntry, len(scored))
	for i, s := range scored {
		out[i] = s.entry
	}
	return out
}

func tokenizeQuery(text string) []string {
	spaced := camelSplitRe.ReplaceAllString(text, "$1 $2")
	parts := wordTokenRe.Split(strings.ToLower(spaced), -1)
	out := make([]string, 0, len(parts))
	for _, w := range parts {
		if w == "" || searchStopSet[w] {
			continue
		}
		if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = w[:len(w)-1]
		}
		out = append(out, w)
	}
	return out
}

func describeToolEntry(t ToolEntry) string {
	flag := ""
	if t.ReadOnly {
		flag = " [read-only]"
	}
	schemaRaw, _ := json.Marshal(t.Parameters)
	return fmt.Sprintf("%s — MCP %s: %s%s\n%s\nInput schema: %s", t.Name, t.ServerName, t.RawName, flag, t.Description, string(schemaRaw))
}

func formatServerList(tools []ToolEntry) string {
	seen := make(map[string]bool)
	var names []string
	for _, t := range tools {
		if !seen[t.ServerName] {
			seen[t.ServerName] = true
			names = append(names, t.ServerName)
		}
	}
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, ", ")
}

func formatNotFoundTool(name string, all []ToolEntry) string {
	var scoped []ToolEntry
	rest := ""
	if m := scopedNameRe.FindStringSubmatch(name); len(m) >= 3 {
		srv := strings.ToLower(m[1])
		rest = m[2]
		for _, t := range all {
			if strings.ToLower(t.ServerName) == srv {
				scoped = append(scoped, t)
			}
		}
	}
	var near []ToolEntry
	if len(scoped) > 0 {
		near = RankTools(scoped, rest)
		if len(near) == 0 {
			near = scoped
		}
		if len(near) > 5 {
			near = near[:5]
		}
	} else {
		near = RankTools(all, strings.TrimPrefix(name, "mcp__"))
		if len(near) > 3 {
			near = near[:3]
		}
	}
	hint := ""
	if len(near) > 0 {
		names := make([]string, len(near))
		for i, t := range near {
			names[i] = t.Name
		}
		hint = ". Closest: " + strings.Join(names, ", ")
	}
	return fmt.Sprintf("No tool named %q%s. Use %s to find the right tool and its input schema, then call it with the exact name.", name, hint, MCPToolSearch)
}

func missingRequiredArgs(schema map[string]any, input map[string]any) []string {
	rawReq, exists := schema["required"]
	if !exists || rawReq == nil {
		return nil
	}
	var missing []string
	switch list := rawReq.(type) {
	case []string:
		for _, k := range list {
			if _, ok := input[k]; !ok {
				missing = append(missing, k)
			}
		}
	case []any:
		for _, item := range list {
			if k, ok := item.(string); ok {
				if _, exists := input[k]; !exists {
					missing = append(missing, k)
				}
			}
		}
	}
	return missing
}
