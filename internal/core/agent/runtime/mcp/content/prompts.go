// prompts.go 实现 /mcp:<srv>:<prompt> 命令段规范化、单/多参数解析（支持引号与 k=v）以及 prompts/get 消息文本展开。
package content

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	nonSegmentCharsRe = regexp.MustCompile(`[^a-z0-9]+`)
	namedArgRe        = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*)=([\s\S]*)$`)
)

// PromptArg 描述 MCP prompt 模板的单个入参声明。
type PromptArg struct {
	Name        string
	Description string
	Required    bool
}

// PromptTemplate 描述服务端提供的单个 prompt 模板元数据。
type PromptTemplate struct {
	Prompt      string
	Description string
	Arguments   []PromptArg
}

// PromptCommand 描述展开到 `/` 命令菜单的单条 /mcp:<srv>:<prompt> 命令。
type PromptCommand struct {
	CommandName  string // 不含前导 '/'，如 "mcp:github:review-pr"
	ServerID     string
	ServerName   string
	Template     PromptTemplate
	ArgumentHint string
}

// CommandSegment 将任意服务名或 prompt 名折叠为小写连字符命令段；无 ASCII 字母数字时返回空串。
func CommandSegment(text string) string {
	s := strings.ToLower(text)
	s = nonSegmentCharsRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// ArgumentHint 生成命令菜单的参数提示串：必填 <arg>，可选 [arg]。
func ArgumentHint(args []PromptArg) string {
	if len(args) == 0 {
		return ""
	}
	parts := make([]string, len(args))
	for i, a := range args {
		if a.Required {
			parts[i] = "<" + a.Name + ">"
		} else {
			parts[i] = "[" + a.Name + "]"
		}
	}
	return strings.Join(parts, " ")
}

// ServerPrompts 聚合单台服务的 prompt 列表用于生成全局去重命令名。
type ServerPrompts struct {
	ServerID   string
	ServerName string
	Prompts    []PromptTemplate
}

// BuildPromptCommands 为所有已连接服务的 prompt 生成唯一 /mcp:<srv>:<prompt> 命令表，撞名时追加 -2/-3。
func BuildPromptCommands(groups []ServerPrompts) []PromptCommand {
	taken := make(map[string]bool)
	var out []PromptCommand
	for _, g := range groups {
		srvSeg := CommandSegment(g.ServerName)
		if srvSeg == "" {
			srvSeg = "server"
		}
		prefix := "mcp:" + srvSeg
		for idx, tmpl := range g.Prompts {
			pSeg := CommandSegment(tmpl.Prompt)
			if pSeg == "" {
				pSeg = strconv.Itoa(idx + 1)
			}
			base := prefix + ":" + pSeg
			name := base
			for n := 2; taken[name]; n++ {
				name = fmt.Sprintf("%s-%d", base, n)
			}
			taken[name] = true
			out = append(out, PromptCommand{
				CommandName:  name,
				ServerID:     g.ServerID,
				ServerName:   g.ServerName,
				Template:     tmpl,
				ArgumentHint: ArgumentHint(tmpl.Arguments),
			})
		}
	}
	return out
}

// ParseSlashCommand 解析形如 "/mcp:<srv>:<prompt> <rest>" 或 "mcp:<srv>:<prompt> <rest>" 的调用串。
func ParseSlashCommand(input string) (commandName, rest string, ok bool) {
	trimmed := strings.TrimSpace(input)
	trimmed = strings.TrimPrefix(trimmed, "/")
	if !strings.HasPrefix(trimmed, "mcp:") {
		return "", "", false
	}
	fieldsIdx := strings.IndexFunc(trimmed, unicode.IsSpace)
	if fieldsIdx < 0 {
		commandName = trimmed
		rest = ""
	} else {
		commandName = trimmed[:fieldsIdx]
		rest = strings.TrimSpace(trimmed[fieldsIdx+1:])
	}
	parts := strings.Split(commandName, ":")
	if len(parts) < 3 || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return commandName, rest, true
}

// BindPromptArguments 将命令参数串绑定到模板声明的参数表：
// - 单参数且整段不匹配声明参数的 k=v 时，把剩余文本整段填入唯一参数；
// - 多参数按 k=v 命名参数与位置参数依次填充（支持单/双引号值且保留反斜杠路径），最后一个空参数吃掉余词；
// - 缺失必填参数时在 missing 中返回缺项名称列表。
func BindPromptArguments(declared []PromptArg, rest string) (args map[string]string, missing []string) {
	args = make(map[string]string)
	text := strings.TrimSpace(rest)

	if len(declared) == 1 && text != "" {
		if k, v, matched := parseNamedToken(text, declared); matched {
			args[k] = v
		} else {
			args[declared[0].Name] = text
		}
	} else if text != "" {
		var positional []string
		for _, tok := range SplitArguments(text) {
			if k, v, matched := parseNamedToken(tok, declared); matched {
				args[k] = v
			} else {
				positional = append(positional, tok)
			}
		}
		open := make([]PromptArg, 0, len(declared))
		for _, a := range declared {
			if _, exists := args[a.Name]; !exists {
				open = append(open, a)
			}
		}
		if len(open) > 0 {
			for i, val := range positional {
				target := open[min(i, len(open)-1)]
				if prev, exists := args[target.Name]; !exists {
					args[target.Name] = val
				} else {
					args[target.Name] = prev + " " + val
				}
			}
		}
	}

	for k, v := range args {
		if v == "" {
			delete(args, k)
		}
	}
	for _, a := range declared {
		if a.Required && args[a.Name] == "" {
			missing = append(missing, a.Name)
		}
	}
	return args, missing
}

func parseNamedToken(tok string, declared []PromptArg) (key, val string, ok bool) {
	m := namedArgRe.FindStringSubmatch(tok)
	if len(m) < 3 {
		return "", "", false
	}
	name := m[1]
	found := false
	for _, a := range declared {
		if a.Name == name {
			found = true
			break
		}
	}
	if !found {
		return "", "", false
	}
	return name, strings.TrimSpace(m[2]), true
}

// SplitArguments 按空白切分参数词，支持单引号与双引号包裹含空白的值（含 k="v 1"），不吞反斜杠以保护 Windows 路径。
func SplitArguments(rest string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	started := false

	for _, r := range rest {
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		if r == '"' || r == '\'' {
			quote = r
			started = true
			continue
		}
		if unicode.IsSpace(r) {
			if started || cur.Len() > 0 {
				out = append(out, cur.String())
			}
			cur.Reset()
			started = false
			continue
		}
		cur.WriteRune(r)
	}
	if started || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// FormatPromptMessages 将 prompts/get 返回的消息数组展开为最终发送文本，图片与音频转为清晰文字占位说明。
func FormatPromptMessages(messages []map[string]any) string {
	var parts []string
	for _, msg := range messages {
		block, _ := msg["content"].(map[string]any)
		if block == nil {
			continue
		}
		typ, _ := block["type"].(string)
		switch typ {
		case "text":
			if t, ok := block["text"].(string); ok {
				parts = append(parts, t)
			}
		case "resource":
			res, _ := block["resource"].(map[string]any)
			if t, ok := res["text"].(string); ok {
				parts = append(parts, t)
			} else if uri, ok := res["uri"].(string); ok && uri != "" {
				parts = append(parts, fmt.Sprintf("[resource %s]", uri))
			}
		case "resource_link":
			if uri, ok := block["uri"].(string); ok && uri != "" {
				parts = append(parts, fmt.Sprintf("[resource %s]", uri))
			}
		case "image":
			parts = append(parts, "[image omitted]")
		case "audio":
			parts = append(parts, "[audio omitted]")
		}
	}
	return strings.Join(parts, "\n\n")
}
