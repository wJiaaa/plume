// sections.go 负责按稳定分层拼装系统提示词基础语义段（不含实时权限档位、模型名与当前日期以守住跨轮缓存）。
package prompt

import (
	"runtime"
	"strings"
)

// Tone 表示助手的回复语气风格偏好（默认 friendly，professional 为无修饰基线不占段）。
type Tone string

// 系统提示词支持的 5 档回复语气常量。
const (
	ToneFriendly     Tone = "friendly"     // 友好温和（默认）
	ToneProfessional Tone = "professional" // 专业中性（基线不占独立段）
	ToneConcise      Tone = "concise"      // 极简直截
	ToneCandid       Tone = "candid"       // 坦率务实
	ToneHumorous     Tone = "humorous"     // 机智幽默
)

// NormalizeTone 规范化语气值，未知或空值回退默认 friendly。
func NormalizeTone(raw string) Tone {
	switch Tone(strings.ToLower(strings.TrimSpace(raw))) {
	case ToneFriendly:
		return ToneFriendly
	case ToneProfessional:
		return ToneProfessional
	case ToneConcise:
		return ToneConcise
	case ToneCandid:
		return ToneCandid
	case ToneHumorous:
		return ToneHumorous
	default:
		return ToneFriendly
	}
}

// IsValidTone 报告 raw 是否为 5 档合法语气之一。
func IsValidTone(raw string) bool {
	switch Tone(strings.ToLower(strings.TrimSpace(raw))) {
	case ToneFriendly, ToneProfessional, ToneConcise, ToneCandid, ToneHumorous:
		return true
	default:
		return false
	}
}

// ToolKind 声明工具的行为类别，用于确定性工具排序、提示词动态点名与重复检测清零判断。
type ToolKind string

// 内置与扩展工具的语义类别常量。
const (
	ToolKindView    ToolKind = "view"    // 读取文件或记忆内容
	ToolKindList    ToolKind = "list"    // 列举目录条目
	ToolKindFind    ToolKind = "find"    // 通配符查找路径
	ToolKindSearch  ToolKind = "search"  // 正则检索文本
	ToolKindCreate  ToolKind = "create"  // 创建或整文件写入
	ToolKindModify  ToolKind = "modify"  // 局部修改已有文件
	ToolKindCommand ToolKind = "command" // 执行 Shell 命令
	ToolKindWatch   ToolKind = "watch"   // 观察状态或流
	ToolKindJob     ToolKind = "job"     // 管理后台任务
)

// ToolMeta 描述单个工具用于排序、暴露分池和系统提示词引用的轻量元数据。
type ToolMeta struct {
	Name     string
	Kind     ToolKind
	Plugin   string
	Builtin  bool
	Defer    bool   // 清单单向声明主动进入延迟池（仅收紧、不可抢占直曝）
	Pinned   bool   // 用户或宿主显式置顶常驻直曝（如 MCP Pinned 服务或用户置顶插件）
	Category string // "" | "mcp"
}

// ShellInfo 描述当前会话命令工具实际执行的 Shell 形态。
type ShellInfo struct {
	Kind  string // "bash" | "zsh" | "powershell" | "sh"
	Label string // 例："zsh" / "bash" / "Git Bash" / "Windows PowerShell 5.1" / "PowerShell 7"
}

// DefaultShellInfo 依据当前操作系统推导默认命令执行 Shell 描述。
func DefaultShellInfo() ShellInfo {
	if runtime.GOOS == "windows" {
		return ShellInfo{Kind: "powershell", Label: "Windows PowerShell 5.1"}
	}
	if runtime.GOOS == "darwin" {
		return ShellInfo{Kind: "zsh", Label: "zsh"}
	}
	return ShellInfo{Kind: "bash", Label: "bash"}
}

// SectionFile 记录项目指令或记忆段内单份文件的路径与字符数，供上下文用量弹层展示。
type SectionFile struct {
	Path  string `json:"path"`
	Chars int    `json:"chars"`
}

// Section 表示系统提示词中的一个独立语义段，可按 id 做跨轮增量 diff 与替换。
type Section struct {
	ID             string        `json:"id"`
	Category       string        `json:"category,omitempty"`
	Text           string        `json:"text"`
	Files          []SectionFile `json:"files,omitempty"`
	MemoryEntryIDs []string      `json:"memoryEntryIds,omitempty"`
}

// SystemPromptInput 汇总构造基础系统提示词语义段所需的稳定环境与人格上下文（不含日期、权限档位与模型名）。
type SystemPromptInput struct {
	CWD                 string
	ChatWorkspace       bool
	ProjectRoots        []string
	Platform            string
	Shell               *ShellInfo
	Tools               []ToolMeta
	IsGitRepo           bool
	IsolatedWorktree    bool
	ProjectInstructions []ProjectInstruction
	Tone                Tone
	CustomInstructions  string
	ScratchDir          string
	Persona             Persona
	ResourceSchemes     []ResourceSchemeInfo
}

var toneRules = map[Tone]string{
	ToneFriendly: "Tone and Style: Respond in a warm, helpful, conversational tone while staying precise.",
	ToneConcise:  "Tone and Style: Be extremely concise by cutting filler and repetition. Use complete sentences and keep the reasons and conditions the reader needs.",
	ToneCandid:   "Tone and Style: Be candid and practical. Point out problems directly and explain their consequences in plain language.",
	ToneHumorous: "Tone and Style: Use light humor where it fits. Keep the explanation clear and easy to follow.",
}

func buildEnvironmentSectionText(in SystemPromptInput) string {
	platform := strings.TrimSpace(in.Platform)
	if platform == "" {
		platform = canonicalPlatform(runtime.GOOS)
	}
	var shellRules []string
	if in.Shell != nil && hasCommandTool(in.Tools) {
		shellRules = ShellGuidance(*in.Shell)
	}
	var b strings.Builder
	b.WriteString("Environment:\n- Platform: ")
	b.WriteString(platform)
	if in.Shell != nil && strings.TrimSpace(in.Shell.Label) != "" {
		b.WriteString("\n- Shell: ")
		b.WriteString(strings.TrimSpace(in.Shell.Label))
	}
	for _, r := range shellRules {
		b.WriteString("\n- ")
		b.WriteString(r)
	}
	b.WriteString("\n- Git repository: ")
	if in.IsGitRepo {
		b.WriteString("yes")
	} else {
		b.WriteString("no")
	}
	return b.String()
}

// ShellGuidance 返回 Windows PowerShell / Git Bash 专属命令语法规则，POSIX 平台为空。
func ShellGuidance(shell ShellInfo) []string {
	if strings.EqualFold(shell.Kind, "powershell") {
		extra := ""
		if strings.Contains(shell.Label, "5.1") {
			extra = " `&&` and `||` do not exist in this version: separate commands with `;` and test `$?` or `$LASTEXITCODE`."
		}
		return []string{
			"Commands run in " + shell.Label + ", not bash: write PowerShell." + extra +
				" Environment variables are `$env:NAME`, `/dev/null` is `$null`, and `Select-String` / `Select-Object -First N` stand in for grep / head.",
		}
	}
	if shell.Label == "Git Bash" {
		return []string{
			"Commands run in Git Bash on Windows: write bash, and write paths with forward slashes (`C:/Users/me/app` or `/c/Users/me/app`) — a backslash is an escape character here. Windows programs run directly; reach cmd's built-ins with `cmd //c <command>`.",
		}
	}
	return nil
}

func isolationGuideline(in SystemPromptInput) string {
	where := "copy what you need somewhere outside the project and do it there"
	if in.IsolatedWorktree {
		where = "do it right here — this directory is already an isolated copy that the user's main working tree does not see"
	} else if in.IsGitRepo {
		where = "do it in an isolated copy made with `git worktree add` outside the repository"
	}
	return "When you change code to get evidence rather than to deliver the fix — adding logging to see an ordering, forcing a state to reproduce a bug, deleting things to bisect — " +
		where + `, and say so. "Do not change my code" never means "do not verify": reading alone cannot answer a timing question, and a turn that keeps reading without forming a testable hypothesis has stopped making progress.`
}

func hasCommandTool(tools []ToolMeta) bool {
	for _, t := range tools {
		if t.Kind == ToolKindCommand {
			return true
		}
	}
	return false
}

func bulletLines(lines []string) string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, "- "+l)
	}
	return strings.Join(out, "\n")
}

func escapeXMLAttr(text string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(text)
}

func canonicalPlatform(goos string) string {
	if goos == "windows" {
		return "win32"
	}
	return goos
}
