// todo_substep.go 提供零 UI/零状态循环依赖的待办子活动识别、多智能体工具摘要提取与文本规范化纯函数。
package workflow

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"plume/internal/core/agent/workflow"
)

// TodoSubstepState 表示单条子活动留痕的实时执行状态。
type TodoSubstepState uint8

const (
	TodoSubstepDone    TodoSubstepState = iota // 已完成
	TodoSubstepRunning                         // 进行中
	TodoSubstepFailed                          // 执行失败
)

// TodoSubstepMeta 记录由消息流推导或工具显式提供的单条子活动留痕。
type TodoSubstepMeta struct {
	ID          string           // 稳定标识（工具调用 ID 或位置键），供 UI 零重建更新与平滑滑入
	Kind        string           // "read" | "create" | "edit" | "search" | "run" | "test" | "agent" | "web" | "other"
	Target      string           // 工具操作目标（文件名、搜索词、命令摘要或 @agent · desc），配合 Kind 动态本地化
	FilePath    string           // 可选原始文件路径（供右侧计划详情点击直接预览文件）
	Literal     string           // 显式文本（非空时原样展示）
	State       TodoSubstepState // running / done / failed
	DurationSec int              // 可选耗时（秒）
}

// TodoStepMeta 保存单条待办项从会话消息流自动推导出的增强元数据。
type TodoStepMeta struct {
	DurationSec  int
	AddedByAgent bool
	Note         string
	Error        string
	Summary      string   // 从该步骤执行区间提取的 AI 交付摘要
	Files        []string // 从该步骤执行区间提取的新建/修改文件去重路径
	Substeps     []TodoSubstepMeta
}

// TodoTimelineSnap 汇总会话待办清单及其从消息流自动推导的时间线元数据（带签名缓存避免热路径重复扫描）。
type TodoTimelineSnap struct {
	Signature    string
	Items        []workflow.TodoItem
	StepMeta     map[string]TodoStepMeta
	PlanTitle    string
	FullGoal     string // 未截断的完整计划总目标（供右侧详情面板完整展示）
	ModelID      string
	ModelName    string
	TotalDoneSec int
	CycleReset   bool // 标记最新待办周期是否发生过跨回合重置，供卡片投影消除二次扫描
}

// TodoCacheEntry 缓存会话待办清单与时间线元数据的提取结果，避免每帧重复 json.Unmarshal 与全量扫描。
type TodoCacheEntry struct {
	Signature string
	Items     []workflow.TodoItem
	Timeline  TodoTimelineSnap
}

const (
	// TodoMaxSubstepTargetRunes 为单条子活动目标摘要的最大字符数，兼顾完整语义与单行紧凑呈现。
	TodoMaxSubstepTargetRunes = 56
)

// TodoToolInputSnapshot 描述从会话工具调用摘出的轻量只读快照，供纯函数推导子活动留痕。
type TodoToolInputSnapshot struct {
	ID           string
	Name         string
	Summary      string
	Description  string
	Path         string
	StreamedPath string
	Command      string
	BashSummary  string
	Pattern      string
	Query        string
	URL          string
	Input        json.RawMessage
	PartialInput string
	Done         bool
	Failed       bool
	DurationSec  int
}

// NormalizePlumeToolName 剥离官方内置插件命名空间前缀（plume.<id>/<tool> -> <tool>），
// 保持第三方外部插件与外部 MCP 工具名原样不变。
func NormalizePlumeToolName(name string) string {
	trimmed := strings.TrimSpace(name)
	if strings.HasPrefix(trimmed, "plume.") {
		if _, local, ok := strings.Cut(trimmed, "/"); ok && local != "" {
			return local
		}
	}
	return trimmed
}

// IsMultiAgentTool 报告规范化后的工具名是否属于多智能体派发或协作派生工具。
func IsMultiAgentTool(normName string) bool {
	switch strings.ToLower(strings.TrimSpace(normName)) {
	case "task", "subagent", "spawn_session", "hand_off_to_session", "invoke_subagent", "delegate", "agent", "run_subagent":
		return true
	default:
		return false
	}
}

// IsWebOrBrowserTool 报告规范化后的工具名是否属于浏览器操作或网页抓取工具。
func IsWebOrBrowserTool(normName string) bool {
	low := strings.ToLower(strings.TrimSpace(normName))
	switch {
	case low == "web_fetch" || low == "fetch" || low == "http_request" || low == "open_url" || low == "browser":
		return true
	case strings.HasPrefix(low, "browser_") || strings.HasPrefix(low, "playwright_") || strings.HasPrefix(low, "mcp__browser__"):
		return true
	default:
		return false
	}
}

// IsTestBashCommand 判断命令或描述是否属于单测/集成测试运行，供归类专用测试图标。
func IsTestBashCommand(cmd, desc string) bool {
	lowCmd := strings.ToLower(strings.TrimSpace(cmd))
	lowDesc := strings.ToLower(strings.TrimSpace(desc))
	for _, kw := range []string{
		"go test", "pytest", "vitest", "jest", "npm test", "pnpm test", "yarn test",
		"cargo test", "ctest", "rspec", "unittest", "mocha", "make test", "make race",
	} {
		if strings.Contains(lowCmd, kw) || strings.Contains(lowDesc, kw) {
			return true
		}
	}
	if strings.Contains(desc, "测试") || strings.Contains(desc, "单测") || strings.Contains(lowDesc, " test") || strings.HasPrefix(lowDesc, "test") {
		return true
	}
	return false
}

// BuildSubstepFromToolInput 将任意非管理类真实工具调用转为可读、带状态的 TodoSubstepMeta，
// 全面识别多智能体、文件、搜索、测试、浏览器与通用 MCP 工具，绝不因 Summary 为空而静默丢弃。
func BuildSubstepFromToolInput(in TodoToolInputSnapshot) (TodoSubstepMeta, bool) {
	rawName := strings.TrimSpace(in.Name)
	if rawName == "" {
		return TodoSubstepMeta{}, false
	}
	norm := NormalizePlumeToolName(rawName)
	st := TodoSubstepDone
	if in.Failed {
		st = TodoSubstepFailed
	} else if !in.Done {
		st = TodoSubstepRunning
	}
	meta := TodoSubstepMeta{
		ID:          in.ID,
		State:       st,
		DurationSec: max(0, in.DurationSec),
	}

	fields := parseSubstepJSONFields(in.Input, in.PartialInput)
	baseTarget := func(p string) string {
		if p = strings.TrimSpace(p); p == "" {
			return ""
		}
		return TrimTodoLine(filepath.Base(p), TodoMaxSubstepTargetRunes)
	}
	effPath := firstNonBlankSub(in.Path, in.StreamedPath, fields["path"], fields["file_path"], fields["file"])
	effDesc := firstNonBlankSub(in.Description, fields["description"], fields["title"])
	if effPath != "" {
		meta.FilePath = effPath
	}

	switch {
	case IsMultiAgentTool(norm):
		meta.Kind = "agent"
		role := firstNonBlankSub(fields["subagent_type"], fields["agent_type"], fields["agent"], fields["role"], fields["worker"], fields["name"])
		desc := firstNonBlankSub(
			effDesc,
			TodoFirstNonEmptyLine(fields["task"]),
			TodoFirstNonEmptyLine(fields["goal"]),
			TodoFirstNonEmptyLine(fields["summary"]),
			TodoFirstNonEmptyLine(fields["prompt"]),
			strings.TrimSpace(in.Summary),
		)
		meta.Target = formatAgentSubstepTarget(role, desc)
		return meta, true

	case norm == "read" || norm == "read_file" || norm == "view_file":
		meta.Kind = "read"
		if tgt := firstNonBlankSub(baseTarget(effPath), effDesc, strings.TrimSpace(in.Summary)); tgt != "" {
			meta.Target = TrimTodoLine(tgt, TodoMaxSubstepTargetRunes)
			return meta, true
		}

	case norm == "write" || norm == "write_file" || norm == "create_file":
		meta.Kind = "create"
		if tgt := firstNonBlankSub(baseTarget(effPath), effDesc, strings.TrimSpace(in.Summary)); tgt != "" {
			meta.Target = TrimTodoLine(tgt, TodoMaxSubstepTargetRunes)
			return meta, true
		}

	case norm == "edit" || norm == "edit_file" || norm == "multi_edit" || norm == "patch" || norm == "apply_patch":
		meta.Kind = "edit"
		if tgt := firstNonBlankSub(baseTarget(effPath), effDesc, strings.TrimSpace(in.Summary)); tgt != "" {
			meta.Target = TrimTodoLine(tgt, TodoMaxSubstepTargetRunes)
			return meta, true
		}

	case norm == "glob" || norm == "grep" || norm == "web_search" || norm == "recall" || norm == "symbol" || norm == "ls" || norm == "find" || norm == "list_dir":
		meta.Kind = "search"
		if tgt := firstNonBlankSub(in.Pattern, in.Query, fields["pattern"], fields["query"], baseTarget(effPath), effDesc, strings.TrimSpace(in.Summary)); tgt != "" {
			meta.Target = TrimTodoLine(tgt, TodoMaxSubstepTargetRunes)
			return meta, true
		}
		meta.Target = "."
		return meta, true

	case IsWebOrBrowserTool(norm):
		meta.Kind = "web"
		tgt := firstNonBlankSub(effDesc, in.URL, fields["url"], in.Query, fields["query"], fields["action"], fields["selector"], strings.TrimSpace(in.Summary))
		if tgt != "" {
			meta.Target = TrimTodoLine(tgt, TodoMaxSubstepTargetRunes)
		} else {
			meta.Target = humanizeToolName(rawName)
		}
		return meta, true

	case norm == "bash" || norm == "shell" || norm == "run_command" || norm == "exec":
		cmdLine := TodoFirstNonEmptyLine(firstNonBlankSub(in.Command, fields["command"]))
		tgt := firstNonBlankSub(effDesc, in.BashSummary, cmdLine, strings.TrimSpace(in.Summary))
		if IsTestBashCommand(cmdLine, tgt) {
			meta.Kind = "test"
		} else {
			meta.Kind = "run"
		}
		if tgt != "" {
			meta.Target = TrimTodoLine(tgt, TodoMaxSubstepTargetRunes)
			return meta, true
		}
	}

	// 通用工具优雅兜底：按 Description -> Summary -> 常见参数字段 -> 友好工具名逐级回退，绝不丢失真实活动。
	if effDesc != "" {
		meta.Kind = InferSubstepKindFromText(effDesc)
		meta.Literal = TrimTodoLine(TodoFirstNonEmptyLine(effDesc), TodoMaxSubstepTargetRunes)
		return meta, true
	}
	if sum := strings.TrimSpace(in.Summary); sum != "" {
		meta.Kind = InferSubstepKindFromText(sum)
		meta.Literal = TrimTodoLine(TodoFirstNonEmptyLine(sum), TodoMaxSubstepTargetRunes)
		return meta, true
	}
	if generic := firstNonBlankSub(
		baseTarget(effPath),
		in.Query, fields["query"],
		in.Pattern, fields["pattern"],
		in.URL, fields["url"],
		fields["name"], fields["skill"], fields["skill_name"], fields["label"],
		fields["action"], fields["summary"], TodoFirstNonEmptyLine(fields["command"]),
		TodoFirstNonEmptyLine(fields["prompt"]),
	); generic != "" {
		meta.Kind = InferSubstepKindFromText(rawName + " " + generic)
		meta.Literal = TrimTodoLine(humanizeToolName(rawName)+" · "+generic, TodoMaxSubstepTargetRunes)
		return meta, true
	}
	human := humanizeToolName(rawName)
	meta.Kind = InferSubstepKindFromText(human)
	meta.Literal = TrimTodoLine(human, TodoMaxSubstepTargetRunes)
	return meta, true
}

func formatAgentSubstepTarget(role, desc string) string {
	role = strings.TrimPrefix(strings.TrimSpace(role), "@")
	desc = strings.TrimSpace(desc)
	if role != "" && desc != "" {
		prefix := "@" + role
		if strings.HasPrefix(desc, prefix) {
			return TrimTodoLine(desc, TodoMaxSubstepTargetRunes)
		}
		return TrimTodoLine(prefix+" · "+desc, TodoMaxSubstepTargetRunes)
	}
	if desc != "" {
		return TrimTodoLine(desc, TodoMaxSubstepTargetRunes)
	}
	if role != "" {
		return TrimTodoLine("@"+role, TodoMaxSubstepTargetRunes)
	}
	return ""
}

// InferSubstepKindFromText 从自然语言子活动文本或工具名推断语义图标门类。
func InferSubstepKindFromText(text string) string {
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "subagent") || strings.Contains(low, "delegate") || strings.Contains(low, "spawn") || strings.Contains(text, "派发") || strings.Contains(text, "智能体"):
		return "agent"
	case strings.Contains(low, "test") || strings.Contains(low, "pytest") || strings.Contains(low, "vitest") || strings.Contains(text, "测试") || strings.Contains(text, "单测"):
		return "test"
	case strings.Contains(low, "browser") || strings.Contains(low, "http") || strings.Contains(low, "fetch") || strings.Contains(text, "浏览") || strings.Contains(text, "网页"):
		return "web"
	case strings.Contains(low, "create") || strings.Contains(text, "创建") || strings.Contains(text, "新建"):
		return "create"
	case strings.Contains(low, "edit") || strings.Contains(low, "update") || strings.Contains(text, "编辑") || strings.Contains(text, "修改"):
		return "edit"
	case strings.Contains(low, "read") || strings.Contains(text, "读取"):
		return "read"
	case strings.Contains(low, "search") || strings.Contains(low, "grep") || strings.Contains(low, "find") || strings.Contains(text, "搜索") || strings.Contains(text, "查找"):
		return "search"
	case strings.Contains(low, "ran") || strings.Contains(low, "run") || strings.Contains(text, "运行") || strings.Contains(text, "执行"):
		return "run"
	default:
		return "other"
	}
}

func humanizeToolName(raw string) string {
	name := NormalizePlumeToolName(raw)
	if strings.HasPrefix(name, "mcp__") {
		rest := strings.TrimPrefix(name, "mcp__")
		if idx := strings.Index(rest, "__"); idx > 0 {
			srv := strings.ReplaceAll(rest[:idx], "_", " ")
			tool := strings.ReplaceAll(rest[idx+2:], "_", " ")
			return strings.TrimSpace(srv + " · " + tool)
		}
	}
	return strings.TrimSpace(strings.ReplaceAll(name, "_", " "))
}

var substepJSONKeys = []string{
	"subagent_type", "agent_type", "agent", "role", "worker", "name",
	"description", "title", "task", "goal", "summary", "prompt",
	"path", "file_path", "file", "command", "pattern", "query",
	"url", "action", "selector", "skill", "skill_name", "skillName", "label",
}

func parseSubstepJSONFields(input json.RawMessage, partial string) map[string]string {
	out := make(map[string]string, 8)
	fillMap := func(data []byte) bool {
		var raw map[string]any
		if json.Unmarshal(data, &raw) != nil {
			return false
		}
		for _, k := range substepJSONKeys {
			if v, ok := raw[k].(string); ok {
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					out[k] = trimmed
				}
			}
		}
		return true
	}
	if len(input) > 0 && fillMap(input) {
		return out
	}
	if strings.TrimSpace(partial) == "" {
		return out
	}
	if fillMap([]byte(partial)) {
		return out
	}
	for _, k := range []string{"subagent_type", "agent_type", "description", "title", "path", "command", "pattern", "query", "url", "prompt"} {
		if v := extractPartialJSONString(partial, k); v != "" {
			out[k] = v
		}
	}
	return out
}

func extractPartialJSONString(raw, key string) string {
	needle := `"` + key + `"`
	idx := strings.Index(raw, needle)
	if idx < 0 {
		return ""
	}
	rest := raw[idx+len(needle):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return ""
	}
	rest = strings.TrimLeft(rest[colon+1:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	var b strings.Builder
	esc := false
	for i := 1; i < len(rest); i++ {
		ch := rest[i]
		if esc {
			switch ch {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case '"', '\\', '/':
				b.WriteByte(ch)
			default:
				b.WriteByte(ch)
			}
			esc = false
			continue
		}
		if ch == '\\' {
			esc = true
			continue
		}
		if ch == '"' {
			break
		}
		b.WriteByte(ch)
		if b.Len() >= 256 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// TodoFirstNonEmptyLine 返回多行文本中的第一条非空行。
func TodoFirstNonEmptyLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// TrimTodoLine 将单行文案按字符数安全截断并附省略号。
func TrimTodoLine(text string, maxRunes int) string {
	r := []rune(strings.TrimSpace(text))
	if maxRunes > 0 && len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return string(r)
}

func firstNonBlankSub(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
