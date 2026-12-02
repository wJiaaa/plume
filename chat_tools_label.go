// chat_tools_label.go 负责多语言工具显示名、单条调用摘要标签与工具分组标题拼装。
package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/i18n"

	"plume/internal/locales"
)

func relativeDisplayPath(cwd, rawPath string) string {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return ""
	}
	if cwd != "" && filepath.IsAbs(rawPath) {
		if rel, err := filepath.Rel(cwd, rawPath); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return shortenHomePath(rawPath)
}

func formatToolCallLabel(tc *toolCallEntry, running bool, cwd string) toolCallLabel {
	return formatToolCallLabelFor(locales.In(i18n.Locale()), tc, running, cwd)
}

func formatToolCallLabelFor(m locales.Messages, tc *toolCallEntry, running bool, cwd string) toolCallLabel {
	args := tc.ensureParsedArgs()

	switch tc.name {
	case "read":
		fp := strings.TrimSpace(args.path)
		if fp != "" {
			fp = filepath.Base(fp)
		}
		if fp == "" {
			if running {
				return toolCallLabel{verb: m.ToolReadingFile()}
			}
			return toolCallLabel{verb: m.ToolReadFile()}
		}
		verb := m.ToolVerbRead()
		if running {
			verb = m.ToolVerbReading()
		}
		var note string
		if (args.hasOffset && args.offset > 0) || (args.hasLimit && args.limit > 0) {
			from := 1
			if args.hasOffset && args.offset > 0 {
				from = args.offset
			}
			if args.hasLimit && args.limit > 0 {
				note = fmt.Sprintf("(%d–%d)", from, from+args.limit-1)
			} else {
				note = fmt.Sprintf("(%d–)", from)
			}
		}
		return toolCallLabel{verb: verb, subject: fp, note: note}
	case "write":
		fp := args.path
		if fp != "" {
			fp = filepath.Base(fp)
		}
		var note string
		if tc.pending && !tc.done {
			if lines := countStreamedContentLines(tc.partialInput); lines > 0 {
				note = m.ToolWriteLinesNote(lines)
			}
		}
		if fp == "" {
			if running {
				return toolCallLabel{verb: m.ToolCreatingFile(), note: note}
			}
			return toolCallLabel{verb: m.ToolCreatedFile(), note: note}
		}
		verb := m.ToolVerbCreate()
		if running {
			verb = m.ToolVerbCreating()
		}
		return toolCallLabel{verb: verb, subject: fp, note: note}
	case "edit":
		fp := args.path
		if fp != "" {
			fp = filepath.Base(fp)
		}
		if fp == "" {
			if running {
				return toolCallLabel{verb: m.ToolEditingFile()}
			}
			return toolCallLabel{verb: m.ToolEditedFile()}
		}
		verb := m.ToolVerbEdit()
		if running {
			verb = m.ToolVerbEditing()
		}
		return toolCallLabel{verb: verb, subject: fp}
	case "ls":
		fp := relativeDisplayPath(cwd, args.path)
		if fp == "" {
			// 参数还在写且尚未收到目录时，不先猜成 ./（对齐 call-words.ts locationOf）。
			if tc.pending && !tc.done {
				return toolCallLabel{verb: m.ToolListingDir()}
			}
			fp = "./"
		} else if !strings.HasSuffix(fp, "/") {
			fp += "/"
		}
		verb := m.ToolVerbList()
		if running {
			verb = m.ToolVerbListing()
		}
		return toolCallLabel{verb: verb, subject: fp}
	case "glob":
		// 对齐旧 Plume call-words.ts（lineNote）：模型写了 description 就直接说它，不拼动作前缀。
		if desc := strings.TrimSpace(args.description); desc != "" {
			return toolCallLabel{verb: desc}
		}
		pat := strings.TrimSpace(args.pattern)
		if pat == "" {
			if running {
				return toolCallLabel{verb: m.ToolFindingFiles()}
			}
			return toolCallLabel{verb: m.ToolFoundFiles()}
		}
		verb := m.ToolVerbFind()
		if running {
			verb = m.ToolVerbFinding()
		}
		return toolCallLabel{verb: verb, subject: pat}
	case "grep":
		if desc := strings.TrimSpace(args.description); desc != "" {
			return toolCallLabel{verb: desc}
		}
		pat := strings.TrimSpace(args.pattern)
		if pat == "" {
			if running {
				return toolCallLabel{verb: m.ToolSearchingContent()}
			}
			return toolCallLabel{verb: m.ToolSearchedContent()}
		}
		verb := m.ToolVerbSearch()
		if running {
			verb = m.ToolVerbSearching()
		}
		return toolCallLabel{verb: verb, subject: pat}
	case "bash":
		// 对齐旧 Plume call-words.ts（lineNote）：模型写了 description 就直接说它，不拼「运行 / 正在运行」前缀。
		if desc := strings.TrimSpace(args.description); desc != "" {
			return toolCallLabel{verb: desc}
		}
		sub := args.bashSummary
		if sub == "" {
			if running {
				return toolCallLabel{verb: m.ToolRunningCommand()}
			}
			return toolCallLabel{verb: m.ToolRanCommand()}
		}
		verb := m.ToolVerbRun()
		if running {
			verb = m.ToolVerbRunning()
		}
		return toolCallLabel{verb: verb, subject: sub}
	case "skin_studio_theme":
		verb := m.SkinStudioToolVerb()
		if running {
			verb = m.SkinStudioToolVerbRunning()
		}
		subj := strings.TrimSpace(extractToolJSONString(args.effective, "name"))
		if subj == "" {
			subj = strings.TrimSpace(extractToolJSONString(args.effective, "id"))
		}
		return toolCallLabel{verb: verb, subject: subj}
	default:
		verb := toolDisplayNameFor(m, tc.name)
		if running {
			verb = m.ToolVerbRunningGeneric(verb)
		}
		return toolCallLabel{verb: verb, subject: summarizeToolInput(tc.name, args.effective)}
	}
}

func (l toolCallLabel) plainText() string {
	var parts []string
	if l.verb != "" {
		parts = append(parts, l.verb)
	}
	if l.subject != "" {
		parts = append(parts, l.subject)
	}
	if l.note != "" {
		parts = append(parts, l.note)
	}
	return strings.Join(parts, " ")
}

func toolDisplayName(name string) string {
	return toolDisplayNameFor(locales.In(i18n.Locale()), name)
}

func toolDisplayNameFor(m locales.Messages, name string) string {
	switch name {
	case "read":
		return m.ToolVerbRead()
	case "write":
		return m.ToolVerbCreate()
	case "edit":
		return m.ToolVerbEdit()
	case "ls":
		return m.ToolVerbList()
	case "glob":
		return m.ToolFoundFiles()
	case "grep":
		return m.ToolVerbSearch()
	case "bash":
		return m.ToolVerbRun()
	case "skin_studio_theme":
		return m.SkinStudioToolVerb()
	default:
		return name
	}
}

func toolGroupHeadline(calls []*toolCallEntry, running bool) string {
	return toolGroupHeadlineWithThoughts(calls, 0, false)
}

// toolGroupHeadlineWithThoughts 对齐旧 Plume call-words.ts 的 summarizeCalls：
// 按种类计数，文件类按路径去重，失败附注（N 个失败），夹带思考附注「思考 N 次」；不再硬拼「正在」前缀。
// thoughtFirst：这一段从推理开头，「思考 N 次」排在最前——先有的那半句不被后来的挤开。
func toolGroupHeadlineWithThoughts(calls []*toolCallEntry, thoughts int, thoughtFirst bool) string {
	return toolGroupHeadlineWithThoughtsFor(locales.In(i18n.Locale()), calls, thoughts, thoughtFirst)
}

func toolGroupHeadlineWithThoughtsFor(m locales.Messages, calls []*toolCallEntry, thoughts int, thoughtFirst bool) string {
	type bucket struct {
		kind   string
		seen   map[string]bool
		count  int
		failed int
	}
	order := []string{}
	buckets := map[string]*bucket{}
	add := func(kind, key string, failed bool) {
		b, ok := buckets[kind]
		if !ok {
			b = &bucket{kind: kind, seen: map[string]bool{}}
			buckets[kind] = b
			order = append(order, kind)
		}
		if key != "" {
			if !b.seen[key] {
				b.seen[key] = true
				b.count++
			}
		} else {
			b.count++
		}
		if failed {
			b.failed++
		}
	}

	for _, tc := range calls {
		failed := tc.isRealFailure()
		switch tc.name {
		case "read", "write", "edit":
			fp := tc.ensureParsedArgs().path
			// 流式 pending 还未出路径时不先占虚位，防数字回跳
			if fp == "" && tc.pending && !tc.done {
				continue
			}
			if fp == "" {
				fp = tc.id
			}
			add(tc.name, fp, failed)
		case "ls", "glob", "grep", "bash":
			add(tc.name, "", failed)
		default:
			add("other", "", failed)
		}
	}

	var parts []string
	for _, kind := range order {
		b := buckets[kind]
		var phrase string
		switch kind {
		case "read":
			phrase = m.ToolGroupReadFiles(b.count)
		case "ls":
			phrase = m.ToolGroupListDirs(b.count)
		case "glob":
			phrase = m.ToolGroupFindFiles(b.count)
		case "grep":
			phrase = m.ToolGroupSearch(b.count)
		case "write":
			phrase = m.ToolGroupCreateFiles(b.count)
		case "edit":
			phrase = m.ToolGroupEditFiles(b.count)
		case "bash":
			phrase = m.ToolGroupRunCommands(b.count)
		default:
			phrase = m.ToolGroupOtherCalls(b.count)
		}
		if b.failed > 0 {
			phrase += m.ToolGroupFailedSuffix(b.failed)
		}
		parts = append(parts, phrase)
	}
	if thoughts > 0 {
		thought := m.ToolGroupThoughts(thoughts)
		if thoughtFirst {
			parts = append([]string{thought}, parts...)
		} else {
			parts = append(parts, thought)
		}
	}
	return strings.Join(parts, m.ToolGroupListSep())
}

// describeRunningCalls 对齐旧 Plume RunningIndicator 的工具进行态短语。
func describeRunningCalls(active []*toolCallEntry, cwd string) string {
	return describeRunningCallsFor(locales.In(i18n.Locale()), active, cwd)
}

// describeRunningCallsFor 对齐旧 Plume call-words.ts 的 describeRunning：
// 单个运行中调用直接说它自己；多个并行调用按固定种类顺序按次计数，避免先结束哪一个时前后半句换位。
func describeRunningCallsFor(m locales.Messages, active []*toolCallEntry, cwd string) string {
	if len(active) == 0 {
		return ""
	}
	if len(active) == 1 {
		return formatToolCallLabelFor(m, active[0], true, cwd).plainText()
	}
	counts := map[string]int{}
	for _, tc := range active {
		switch tc.name {
		case "read", "ls", "glob", "grep", "write", "edit", "bash":
			counts[tc.name]++
		default:
			counts["other"]++
		}
	}
	fixedKinds := []struct {
		kind  string
		label func(int) string
	}{
		{"read", m.ToolGroupReadFiles},
		{"ls", m.ToolGroupListDirs},
		{"glob", m.ToolGroupFindFiles},
		{"grep", m.ToolGroupSearch},
		{"write", m.ToolGroupCreateFiles},
		{"edit", m.ToolGroupEditFiles},
		{"bash", m.ToolGroupRunCommands},
		{"other", m.ToolGroupOtherCalls},
	}
	var parts []string
	for _, item := range fixedKinds {
		if n := counts[item.kind]; n > 0 {
			parts = append(parts, item.label(n))
		}
	}
	return m.ToolGroupActivePrefix(strings.Join(parts, m.ToolGroupListSep()))
}
