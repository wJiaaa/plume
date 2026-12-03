// loader.go 负责按四层优先级扫描磁盘 Markdown 命令目录、解析 frontmatter 并输出诊断信息。
package commands

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	// maxDescription 限制自动提取或声明的命令说明最大 rune 长度，超出时截断并追加省略号。
	maxDescription = 200
	// maxDepth 限制递归扫描深度：命令根目录本身（第 1 层）加往下两层子目录。
	maxDepth = 3
)

var (
	fmLineRe        = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*:\s*(.*)$`)
	blockLineRe     = regexp.MustCompile(`^(\s+\S|\s*$)`)
	multiSpaceRe    = regexp.MustCompile(`\s+`)
	inlineCommentRe = regexp.MustCompile(`\s+#.*$`)
	headingPrefixRe = regexp.MustCompile(`^#+\s*`)
)

// PersonalDir 返回 Plume 个人命令目录（`<appDataDir>/commands`），入参为空时返回空串。
func PersonalDir(appDataDir string) string {
	if appDataDir == "" {
		return ""
	}
	return filepath.Join(appDataDir, "commands")
}

// ProjectDir 返回项目工作区命令目录（`<cwd>/.plume/commands`），入参为空时返回空串。
func ProjectDir(cwd string) string {
	if cwd == "" {
		return ""
	}
	return filepath.Join(cwd, ".plume", "commands")
}

// ClaudeHome 返回 Claude 命令兼容根目录，优先读取环境变量 CLAUDE_CONFIG_DIR，否则回退 `~/.claude`。
func ClaudeHome() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".claude")
}

// Sources 按四层优先级构造命令扫描源：项目 Plume > 个人 Plume > 项目 Claude > 个人 Claude。
func Sources(appDataDir, cwd string) []Source {
	sources := make([]Source, 0, 4)
	if cwd != "" {
		sources = append(sources, Source{Dir: ProjectDir(cwd), Scope: ScopeWorkspace, Origin: OriginPlume})
	}
	if appDataDir != "" {
		sources = append(sources, Source{Dir: PersonalDir(appDataDir), Scope: ScopeUser, Origin: OriginPlume})
	}
	if cwd != "" {
		sources = append(sources, Source{Dir: filepath.Join(cwd, ".claude", "commands"), Scope: ScopeWorkspace, Origin: OriginClaude})
	}
	if home := ClaudeHome(); home != "" {
		sources = append(sources, Source{Dir: filepath.Join(home, "commands"), Scope: ScopeUser, Origin: OriginClaude})
	}
	return sources
}

// LoadForWorkspace 按当前数据目录与工作区目录加载全部命令及诊断信息。
func LoadForWorkspace(appDataDir, cwd string) LoadResult {
	return Load(Sources(appDataDir, cwd))
}

// Load 按传入源列表顺序扫描并解析命令文件；同名命令由先出现者胜出，其余记录遮蔽诊断。
func Load(sources []Source) LoadResult {
	var res LoadResult
	seen := make(map[string]string)

	for _, src := range sources {
		for _, file := range walkMarkdown(src.Dir, maxDepth) {
			cmd, diags, ok := loadCommandFile(src, file, seen)
			res.Diagnostics = append(res.Diagnostics, diags...)
			if ok {
				res.Commands = append(res.Commands, cmd)
			}
		}
	}

	sort.Slice(res.Commands, func(i, j int) bool {
		return res.Commands[i].Name < res.Commands[j].Name
	})
	return res
}

func loadCommandFile(src Source, file string, seen map[string]string) (DiskCommand, []Diagnostic, bool) {
	rawBytes, err := os.ReadFile(file)
	if err != nil {
		return DiskCommand{}, []Diagnostic{{Path: file, Problem: ProblemUnreadable}}, false
	}

	var diags []Diagnostic
	parsed := ParseFrontmatter(string(rawBytes))
	if parsed.Unclosed {
		diags = append(diags, Diagnostic{Path: file, Problem: ProblemUnclosed})
	}

	fm := parsed.Frontmatter
	name := strings.TrimSpace(fm["name"])
	if name == "" {
		name = nameFromPath(src.Dir, file)
	}
	if !ValidCommandName(name) {
		diags = append(diags, Diagnostic{Path: file, Problem: ProblemBadName, Detail: name})
		return DiskCommand{}, diags, false
	}
	if winner, exists := seen[name]; exists {
		diags = append(diags, Diagnostic{Path: file, Problem: ProblemShadowed, Detail: winner})
		return DiskCommand{}, diags, false
	}
	seen[name] = file

	desc := strings.TrimSpace(fm["description"])
	if desc == "" {
		desc = firstBodyLine(parsed.Body)
	}
	desc = truncateRunes(desc, maxDescription)

	hint := strings.TrimSpace(lookupFirst(fm, "argument-hint", "argumentHint"))
	rawDeliver := strings.TrimSpace(lookupFirst(fm, "deliver", "delivery"))
	deliver, badDeliver := parseDelivery(rawDeliver)
	if badDeliver {
		diags = append(diags, Diagnostic{Path: file, Problem: ProblemBadDeliver, Detail: rawDeliver})
	}

	return DiskCommand{
		Name:         name,
		Description:  desc,
		Content:      strings.TrimSpace(parsed.Body),
		Path:         file,
		Scope:        src.Scope,
		Origin:       src.Origin,
		ArgumentHint: hint,
		Deliver:      deliver,
	}, diags, true
}

// ParseFrontmatter 解析 Markdown 开头的精简 YAML frontmatter（单行键值、引号值与 `|`/`>` 块标量）。
// 若开头为 `---` 但缺少闭合分隔线，返回 Unclosed=true 并将规范化后的全文作为 Body。
func ParseFrontmatter(raw string) FrontmatterResult {
	text := strings.ReplaceAll(strings.TrimPrefix(raw, "\uFEFF"), "\r\n", "\n")
	fm := make(map[string]string)
	if !strings.HasPrefix(text, "---\n") {
		return FrontmatterResult{Frontmatter: fm, Body: text}
	}

	endRel := strings.Index(text[3:], "\n---")
	if endRel < 0 {
		return FrontmatterResult{Frontmatter: fm, Body: text, Unclosed: true}
	}
	end := 3 + endRel

	if end > 4 {
		lines := strings.Split(text[4:end], "\n")
		for idx := 0; idx < len(lines); idx++ {
			match := fmLineRe.FindStringSubmatch(lines[idx])
			if match == nil {
				continue
			}
			key, val := match[1], strings.TrimSpace(match[2])
			if val == "|" || val == ">" || val == "|-" || val == ">-" {
				var block []string
				for idx+1 < len(lines) && blockLineRe.MatchString(lines[idx+1]) {
					idx++
					block = append(block, strings.TrimSpace(lines[idx]))
				}
				if strings.HasPrefix(val, "|") {
					fm[key] = strings.TrimSpace(strings.Join(block, "\n"))
				} else {
					fm[key] = strings.TrimSpace(multiSpaceRe.ReplaceAllString(strings.Join(block, " "), " "))
				}
				continue
			}
			fm[key] = unquoteValue(val)
		}
	}

	body := text[end+4:]
	if nl := strings.IndexByte(body, '\n'); nl >= 0 {
		body = body[nl+1:]
	} else {
		body = ""
	}
	return FrontmatterResult{Frontmatter: fm, Body: strings.TrimLeft(body, "\n")}
}

// lookupFirst 按键存在性优先返回 primary，仅当 primary 键缺失时回退 secondary。
func lookupFirst(fm map[string]string, primary, secondary string) string {
	if val, ok := fm[primary]; ok {
		return val
	}
	return fm[secondary]
}

func parseDelivery(raw string) (Delivery, bool) {
	switch raw {
	case "", "prompt":
		return DeliveryDefault, false
	case "steer":
		return DeliverySteer, false
	case "followUp":
		return DeliveryFollowUp, false
	default:
		return DeliveryDefault, true
	}
}

func unquoteValue(value string) string {
	if len(value) >= 2 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
		inner := strings.ReplaceAll(value[1:len(value)-1], `\"`, `"`)
		return strings.ReplaceAll(inner, `\n`, "\n")
	}
	if len(value) >= 2 && strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'") {
		return strings.ReplaceAll(value[1:len(value)-1], "''", "'")
	}
	return inlineCommentRe.ReplaceAllString(value, "")
}

func nameFromPath(dir, file string) string {
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		rel = filepath.Base(file)
	}
	if len(rel) >= 3 && strings.EqualFold(rel[len(rel)-3:], ".md") {
		rel = rel[:len(rel)-3]
	}
	return strings.ToLower(strings.Join(strings.Split(rel, string(filepath.Separator)), ":"))
}

func firstBodyLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		if text := strings.TrimSpace(headingPrefixRe.ReplaceAllString(line, "")); text != "" {
			return text
		}
	}
	return ""
}

func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit-1]) + "…"
}

// walkMarkdown 递归收集目录下的 .md 普通文件并按路径字典序返回。
// 点开头条目直接跳过；符号链接经 os.Stat 解析目标，断链跳过且受 depth 限制防止环状遍历。
func walkMarkdown(dir string, depth int) []string {
	if depth <= 0 || dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(dir, name)
		isDir, isRegular := entry.IsDir(), entry.Type().IsRegular()
		if entry.Type()&os.ModeSymlink != 0 {
			info, statErr := os.Stat(full)
			if statErr != nil {
				continue
			}
			isDir, isRegular = info.IsDir(), info.Mode().IsRegular()
		}
		if isDir {
			files = append(files, walkMarkdown(full, depth-1)...)
		} else if isRegular && strings.HasSuffix(strings.ToLower(name), ".md") {
			files = append(files, full)
		}
	}
	sort.Strings(files)
	return files
}
