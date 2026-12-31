// skills_runtime.go 实现每轮系统提示词技能目录生成、`${CLAUDE_SKILL_DIR}`/`${CLAUDE_PLUGIN_ROOT}` 路径展开、
// `skill` 工具执行与单会话去重/压缩重载追踪，以及 `$技能名` 句中点名识别与展开。
package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

const (
	// ToolName 为暴露给模型的技能加载工具名。
	ToolName = "skill"
)

var (
	fenceBlockRe  = regexp.MustCompile("(?s)```.*?```")
	inlineCodeRe  = regexp.MustCompile("`[^`\\n]*`")
	dollarTokenRe = regexp.MustCompile(`(?i)(?:^|\s)\$([a-z0-9-]+)`)
	whitespaceRun = regexp.MustCompile(`\s+`)
)

// TurnPromptContext 汇总单轮构建系统提示词与工具表所需的技能暴露决策。
type TurnPromptContext struct {
	Catalogue  string // 为空时不向系统提示词追加技能目录段
	ExposeTool bool   // 为 false 时同时从本轮工具表中隐藏 `skill` 工具
	Skills     []Skill
}

// BuildTurnPromptContext 按当前已启用技能生成本轮系统提示词目录段及工具可见性决策。
// 规则：
// - 仅纳入已启用（或内置）的技能；
// - 系统提示词目录只展示允许模型自主调用（!ManualOnly）的技能；
// - 没有任何可用技能时同时隐藏目录段与 `skill` 工具。
func BuildTurnPromptContext(enabledSkills []Skill) TurnPromptContext {
	active := make([]Skill, 0, len(enabledSkills))
	for _, s := range enabledSkills {
		if s.Builtin || s.Enabled {
			active = append(active, s)
		}
	}
	if len(active) == 0 {
		return TurnPromptContext{Catalogue: "", ExposeTool: false}
	}
	cat := FormatCatalogue(active)
	return TurnPromptContext{
		Catalogue:  cat,
		ExposeTool: true,
		Skills:     active,
	}
}

// FormatCatalogue 生成注入系统提示词的 `<available_skills>` 目录段。
// 仅包含允许模型自主调用（!ManualOnly）的已启用技能；超出 20,000 字符预算时自动退化为仅列名称。
func FormatCatalogue(skills []Skill) string {
	visible := make([]Skill, 0, len(skills))
	for _, s := range skills {
		if !s.ManualOnly && (s.Builtin || s.Enabled) {
			visible = append(visible, s)
		}
	}
	if len(visible) == 0 {
		return ""
	}
	render := func(withDesc bool) string {
		var b strings.Builder
		b.WriteString("When a task matches one of these skills, call the `skill` tool with its name before starting your own approach — its instructions replace your default plan for that task.\n\n<available_skills>\n")
		for _, s := range visible {
			b.WriteString("- ")
			b.WriteString(escapeXMLText(s.Name))
			if withDesc {
				b.WriteString(": ")
				b.WriteString(escapeXMLText(shortSkillDescription(s.Description)))
			}
			b.WriteByte('\n')
		}
		b.WriteString("</available_skills>")
		return b.String()
	}
	full := render(true)
	if len(full) <= CatalogueBudgetChars {
		return full
	}
	return render(false)
}

// ExpandSkillPaths 将技能正文中的 `${CLAUDE_SKILL_DIR}` 与 `${CLAUDE_PLUGIN_ROOT}` 替换为真实目录。
// 非插件来源的技能其 `${CLAUDE_PLUGIN_ROOT}` 回落为技能自身目录。
func ExpandSkillPaths(s Skill) string {
	pluginRoot := s.Dir
	if s.Plugin != nil && strings.TrimSpace(s.Plugin.Root) != "" {
		pluginRoot = s.Plugin.Root
	}
	out := strings.ReplaceAll(s.Content, "${CLAUDE_SKILL_DIR}", s.Dir)
	out = strings.ReplaceAll(out, "${CLAUDE_PLUGIN_ROOT}", pluginRoot)
	return out
}

// FormatInvocation 按旧版 Electron 精确契约包装交给模型的技能正文及可选附加参数。
func FormatInvocation(s Skill, args string) string {
	body := ExpandSkillPaths(s)
	var b strings.Builder
	b.WriteString(`<skill name="`)
	b.WriteString(s.Name)
	b.WriteString(`" dir="`)
	b.WriteString(s.Dir)
	b.WriteString("\">\nFile references inside this skill are relative to ")
	b.WriteString(s.Dir)
	b.WriteString(".\n\n")
	b.WriteString(body)
	b.WriteString("\n</skill>")
	if extra := strings.TrimSpace(args); extra != "" {
		b.WriteString("\n\n")
		b.WriteString(extra)
	}
	return b.String()
}

// ToolExecResult 表示一次 `skill` 工具调用的执行结果。
type ToolExecResult struct {
	Output       string
	IsError      bool
	Duplicate    bool // 同会话内正文已加载时返回精简去重提示
	Instructions bool // 标记为技能指令结果，供压缩器保护不被普通工具裁剪误伤
	SkillName    string
	SkillPath    string
	SkillScope   SkillScope
}

// SkillToolEngine 负责执行 `skill` 工具、追踪单会话已注入正文指纹，并在上下文压缩后允许重新加载。
type SkillToolEngine struct {
	mu       sync.Mutex
	injected map[string]map[string]bool // sessionID -> set(sha256(FormatInvocation(skill, "")))
}

// NewSkillToolEngine 创建一个新的技能工具执行与会话去重引擎。
func NewSkillToolEngine() *SkillToolEngine {
	return &SkillToolEngine{
		injected: make(map[string]map[string]bool),
	}
}

// Execute 根据技能名和可选参数读取并格式化技能正文；同会话内正文指纹重复时返回去重提示。
func (e *SkillToolEngine) Execute(sessionID string, enabledSkills []Skill, name, args string) ToolExecResult {
	wanted := strings.TrimSpace(name)
	var found *Skill
	for i := range enabledSkills {
		if enabledSkills[i].Name == wanted && (enabledSkills[i].Builtin || enabledSkills[i].Enabled) {
			found = &enabledSkills[i]
			break
		}
	}
	if found == nil {
		var avail []string
		for _, s := range enabledSkills {
			if !s.ManualOnly && (s.Builtin || s.Enabled) {
				avail = append(avail, s.Name)
			}
		}
		if len(avail) > 0 {
			return ToolExecResult{
				Output:  fmt.Sprintf("No skill named %q. Available: %s.", wanted, strings.Join(avail, ", ")),
				IsError: true,
			}
		}
		return ToolExecResult{
			Output:  fmt.Sprintf("No skill named %q, and no skills are installed.", wanted),
			IsError: true,
		}
	}

	extra := strings.TrimSpace(args)
	baseBody := FormatInvocation(*found, "")
	key := hashFingerprint(baseBody)

	e.mu.Lock()
	seen := e.injected[sessionID]
	if seen == nil {
		seen = make(map[string]bool)
		e.injected[sessionID] = seen
	}
	dup := seen[key]
	seen[key] = true
	e.mu.Unlock()

	if dup {
		already := fmt.Sprintf("Skill %q is already loaded in the current context. Follow its instructions above.", found.Name)
		if extra != "" {
			already += "\n\n" + extra
		}
		return ToolExecResult{
			Output:       already,
			Duplicate:    true,
			Instructions: true,
			SkillName:    found.Name,
			SkillPath:    found.Path,
			SkillScope:   found.Scope,
		}
	}

	return ToolExecResult{
		Output:       FormatInvocation(*found, extra),
		Duplicate:    false,
		Instructions: true,
		SkillName:    found.Name,
		SkillPath:    found.Path,
		SkillScope:   found.Scope,
	}
}

// SyncFromHistory 按本轮实际发送给模型的历史 `skill` 工具成功输出重建会话已加载集合。
// 上下文压缩剔除了较早的技能结果后，再次同步将自动清除对应指纹，从而允许重新加载完整正文。
func (e *SkillToolEngine) SyncFromHistory(sessionID string, enabledSkills []Skill, skillToolResultTexts []string) {
	bodies := make([]struct {
		body string
		fp   string
	}, 0, len(enabledSkills))
	for _, s := range enabledSkills {
		body := FormatInvocation(s, "")
		bodies = append(bodies, struct {
			body string
			fp   string
		}{body: body, fp: hashFingerprint(body)})
	}

	seen := make(map[string]bool)
	for _, text := range skillToolResultTexts {
		for _, item := range bodies {
			if strings.HasPrefix(text, item.body) {
				seen[item.fp] = true
			}
		}
	}

	e.mu.Lock()
	e.injected[sessionID] = seen
	e.mu.Unlock()
}

// NotifyCompacted 在上下文发生压缩后清空指定会话的已加载指纹缓存，允许模型重新加载技能正文。
func (e *SkillToolEngine) NotifyCompacted(sessionID string) {
	e.mu.Lock()
	delete(e.injected, sessionID)
	e.mu.Unlock()
}

// OnSessionDeleted 在会话删除时释放该会话的追踪状态。
func (e *SkillToolEngine) OnSessionDeleted(sessionID string) {
	e.mu.Lock()
	delete(e.injected, sessionID)
	e.mu.Unlock()
}

// MentionedSkills 从用户消息文本中提取所有形如 `$技能名` 的点名（跳过代码块和行内代码），按出现顺序去重并转小写。
func MentionedSkills(text string) []string {
	plain := fenceBlockRe.ReplaceAllString(text, " ")
	plain = inlineCodeRe.ReplaceAllString(plain, " ")

	matches := dollarTokenRe.FindAllStringSubmatchIndex(plain, -1)
	var names []string
	seen := make(map[string]bool)
	for _, loc := range matches {
		if len(loc) < 4 {
			continue
		}
		endIdx := loc[3]
		if endIdx < len(plain) && !isMentionBoundary(plain[endIdx:]) {
			continue
		}
		name := strings.ToLower(plain[loc[2]:loc[3]])
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

// DollarExpandResult 表示 `$技能名 [补充说明]` 展开结果（仅发提示句，正文延后由 `skill` 工具加载）。
type DollarExpandResult struct {
	Text        string
	DisplayText string
	Skill       Skill
}

// ExpandDollarInvocation 展开行首 `$技能名 [rest]`（手动调用技能同样允许）。
func ExpandDollarInvocation(enabledSkills []Skill, name, rest string) (DollarExpandResult, error) {
	wanted := strings.ToLower(strings.TrimSpace(name))
	for _, s := range enabledSkills {
		if strings.ToLower(s.Name) == wanted && (s.Builtin || s.Enabled) {
			trimmed := strings.TrimSpace(rest)
			ask := fmt.Sprintf("Use the `%s` skill.", s.Name)
			text := ask
			display := "$" + s.Name
			if trimmed != "" {
				text = ask + "\n\n" + trimmed
				display = "$" + s.Name + " " + trimmed
			}
			return DollarExpandResult{Text: text, DisplayText: display, Skill: s}, nil
		}
	}
	return DollarExpandResult{}, fmt.Errorf("%w: $%s", ErrSkillNotFound, wanted)
}

// BuildMentionPromptContext 为句中出现的 `$技能名` 构造附加提示上下文，自动跳过已展开的技能名。
func BuildMentionPromptContext(inputText string, enabledSkills []Skill) string {
	names := MentionedSkills(inputText)
	if len(names) == 0 {
		return ""
	}
	avail := make(map[string]string, len(enabledSkills))
	for _, s := range enabledSkills {
		if s.Builtin || s.Enabled {
			avail[strings.ToLower(s.Name)] = s.Name
		}
	}
	var asks []string
	for _, name := range names {
		canonical, ok := avail[name]
		if !ok {
			continue
		}
		ask := fmt.Sprintf("Use the `%s` skill.", canonical)
		if strings.Contains(inputText, ask) {
			continue
		}
		asks = append(asks, ask)
	}
	return strings.Join(asks, "\n")
}

func isMentionBoundary(tail string) bool {
	for _, r := range tail {
		if unicode.IsSpace(r) {
			return true
		}
		switch r {
		case ',', '.', '!', '?', ';', ':', '，', '。', '！', '？', '；', '：', '、', ')', '）', '】', '」', '』':
			return true
		default:
			return false
		}
	}
	return true
}

func shortSkillDescription(desc string) string {
	single := strings.TrimSpace(whitespaceRun.ReplaceAllString(desc, " "))
	return truncateByRunes(single, CatalogueDescriptionRunes)
}

func truncateByRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit || limit <= 1 {
		return s
	}
	return string(runes[:limit-1]) + "…"
}

func escapeXMLText(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

func hashFingerprint(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
