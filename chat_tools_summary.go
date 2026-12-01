// 工具组标题汇总、运行中状态摘要与工具 JSON 字段提取辅助。
package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

func toolDisplayName(name string) string {
	switch name {
	case "read":
		return "查看"
	case "write":
		return "新建"
	case "edit":
		return "修改"
	case "ls":
		return "浏览"
	case "glob":
		return "查找文件"
	case "grep":
		return "搜索"
	case "bash":
		return "运行"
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
		raw := tc.effectiveInput()
		switch tc.name {
		case "read", "write", "edit":
			fp := extractToolJSONString(raw, "path")
			if fp == "" {
				fp = extractStreamedJSONString(tc.partialInput, "path")
			}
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
			phrase = fmt.Sprintf("查看 %d 个文件", b.count)
		case "ls":
			phrase = fmt.Sprintf("浏览 %d 个目录", b.count)
		case "glob":
			phrase = fmt.Sprintf("查找文件 %d 次", b.count)
		case "grep":
			phrase = fmt.Sprintf("搜索 %d 次", b.count)
		case "write":
			phrase = fmt.Sprintf("新建 %d 个文件", b.count)
		case "edit":
			phrase = fmt.Sprintf("修改 %d 个文件", b.count)
		case "bash":
			phrase = fmt.Sprintf("运行 %d 个命令", b.count)
		default:
			phrase = fmt.Sprintf("另外 %d 个调用", b.count)
		}
		if b.failed > 0 {
			phrase += fmt.Sprintf("（%d 个失败）", b.failed)
		}
		parts = append(parts, phrase)
	}
	if thoughts > 0 {
		thought := fmt.Sprintf("思考 %d 次", thoughts)
		if thoughtFirst {
			parts = append([]string{thought}, parts...)
		} else {
			parts = append(parts, thought)
		}
	}
	return strings.Join(parts, "，")
}

// describeRunningCalls 对齐旧 Plume RunningIndicator 的工具进行态短语。
func describeRunningCalls(active []*toolCallEntry, cwd string) string {
	if len(active) == 0 {
		return ""
	}
	if len(active) == 1 {
		return formatToolCallLabel(active[0], true, cwd).plainText()
	}
	return "正在" + toolGroupHeadlineWithThoughts(active, 0, false)
}

func extractToolJSONString(raw json.RawMessage, key string) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func extractToolJSONInt(raw json.RawMessage, key string) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return 0, false
	}
	if f, ok := m[key].(float64); ok {
		return int(f), true
	}
	return 0, false
}

func summarizeToolInput(name string, raw json.RawMessage) string {
	switch name {
	case "read", "write", "edit", "ls":
		return extractToolJSONString(raw, "path")
	case "glob", "grep":
		return extractToolJSONString(raw, "pattern")
	case "bash":
		cmd := strings.TrimSpace(extractToolJSONString(raw, "command"))
		if idx := strings.IndexByte(cmd, '\n'); idx >= 0 {
			cmd = cmd[:idx] + " …"
		}
		if r := []rune(cmd); len(r) > 60 {
			cmd = string(r[:60]) + "…"
		}
		return cmd
	default:
		return ""
	}
}

func formatDurationMs(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
}
