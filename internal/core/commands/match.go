// match.go 负责命令名校验、输入行首调用解析、候选条目 5 档排序、末段解析与去重合并。
package commands

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	commandNameRe = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*(?::[a-z0-9]+(?:-[a-z0-9]+)*)*$`)
	createNameRe  = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
)

// ValidCommandName 校验完整命令名是否由小写字母、数字和连字符构成，允许使用 `:` 分隔命名空间。
func ValidCommandName(name string) bool {
	return commandNameRe.MatchString(name)
}

// ValidCreateName 校验新建命令时的单段文件名（不含 `:`，命名空间通过子目录组织）。
func ValidCreateName(name string) bool {
	return createNameRe.MatchString(name)
}

func isInvocationNameByte(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == ':' || b == '_' || b == '-'
}

// ParseInvocation 解析输入文本行首的 `/` 或 `$` 调用；非行首触发或格式不合法时返回 false。
// 命令名后若跟参数，首分隔符接受任意 Unicode 空白字符（含全角空格与不间断空格）。
func ParseInvocation(text string) (Invocation, bool) {
	if len(text) < 2 {
		return Invocation{}, false
	}
	trigger := text[0]
	if trigger != '/' && trigger != '$' {
		return Invocation{}, false
	}
	end := 1
	for end < len(text) && isInvocationNameByte(text[end]) {
		end++
	}
	if end == 1 {
		return Invocation{}, false
	}
	rest := ""
	if end < len(text) {
		r, size := utf8.DecodeRuneInString(text[end:])
		if !unicode.IsSpace(r) {
			return Invocation{}, false
		}
		rest = strings.TrimSpace(text[end+size:])
	}
	return Invocation{
		Trigger: trigger,
		Name:    strings.ToLower(text[1:end]),
		Rest:    rest,
	}, true
}

// ParseAtCompactCommand 解析 `@compact [说明]` 快捷别名（大小写不敏感，支持任意 Unicode 空白分隔符）。
func ParseAtCompactCommand(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	const prefix = "@compact"
	if len(trimmed) < len(prefix) || !strings.EqualFold(trimmed[:len(prefix)], prefix) {
		return "", false
	}
	if len(trimmed) == len(prefix) {
		return "", true
	}
	r, size := utf8.DecodeRuneInString(trimmed[len(prefix):])
	if !unicode.IsSpace(r) {
		return "", false
	}
	return strings.TrimSpace(trimmed[len(prefix)+size:]), true
}

// RankEntries 按输入词对候选命令执行 5 档相关性排序，同档按 Name 字典序排列。
// 档位依次为：完全相等、前缀匹配、冒号分段前缀匹配、名称包含、说明包含；空检索词原样返回拷贝。
func RankEntries(entries []Entry, term string) []Entry {
	needle := strings.ToLower(strings.TrimSpace(term))
	if needle == "" {
		out := make([]Entry, len(entries))
		copy(out, entries)
		return out
	}

	type scoredEntry struct {
		entry Entry
		rank  int
	}
	scored := make([]scoredEntry, 0, len(entries))
	for _, entry := range entries {
		rank := entryMatchRank(entry, needle)
		if rank >= 0 {
			scored = append(scored, scoredEntry{entry: entry, rank: rank})
		}
	}

	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].rank != scored[j].rank {
			return scored[i].rank < scored[j].rank
		}
		return scored[i].entry.Name < scored[j].entry.Name
	})

	out := make([]Entry, len(scored))
	for i, item := range scored {
		out[i] = item.entry
	}
	return out
}

func entryMatchRank(entry Entry, needle string) int {
	name := strings.ToLower(entry.Name)
	if name == needle {
		return 0
	}
	if strings.HasPrefix(name, needle) {
		return 1
	}
	for _, seg := range strings.Split(name, ":") {
		if strings.HasPrefix(seg, needle) {
			return 2
		}
	}
	if strings.Contains(name, needle) {
		return 3
	}
	if strings.Contains(strings.ToLower(entry.Description), needle) {
		return 4
	}
	return -1
}

// ResolveEntry 按名字查找命令（大小写不敏感）：优先精确相等；未命中且查询不含 `:` 时，
// 仅当存在唯一一条命名空间命令的最后一段相等时返回它，多条冲突时不猜测。
func ResolveEntry(entries []Entry, name string) (Entry, bool) {
	wanted := strings.ToLower(name)
	for _, entry := range entries {
		if strings.ToLower(entry.Name) == wanted {
			return entry, true
		}
	}
	if strings.Contains(wanted, ":") {
		return Entry{}, false
	}

	var matched Entry
	count := 0
	for _, entry := range entries {
		segs := strings.Split(strings.ToLower(entry.Name), ":")
		if len(segs) > 1 && segs[len(segs)-1] == wanted {
			matched = entry
			count++
			if count > 1 {
				return Entry{}, false
			}
		}
	}
	if count == 1 {
		return matched, true
	}
	return Entry{}, false
}

// DedupeEntries 合并内置条目与磁盘条目：内置在前、磁盘在后，按小写 Name 去重保留先出现者。
func DedupeEntries(builtins []Entry, disk []Entry) []Entry {
	seen := make(map[string]struct{}, len(builtins)+len(disk))
	out := make([]Entry, 0, len(builtins)+len(disk))

	appendUnique := func(list []Entry) {
		for _, entry := range list {
			key := strings.ToLower(entry.Name)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, entry)
		}
	}
	appendUnique(builtins)
	appendUnique(disk)
	return out
}
