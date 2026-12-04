// skills_commands.go 实现完整自定义 `/` 命令的四目录优先级发现（先 Lstat 防软链）、
// 内置只读命令遮蔽追踪、实时现读展开（含 deliver 策略与位置参数替换）及 `/commands` 解析。
package skills

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"plume/internal/core/commands"
)

const (
	// ManageCommandName 为打开命令设置页的内置斜杠命令名。
	ManageCommandName = "commands"
	// ManageSettingsSection 为 `/commands` 对应的设置分区标识。
	ManageSettingsSection = "commands"
	// ProblemSymlink 表示扫描时经 Lstat 检测到符号链接并按安全策略跳过。
	ProblemSymlink commands.ProblemKind = "symlink"

	cmdMaxDescription = 200
	cmdMaxDepth       = 3
)

var (
	// ErrManageCommandNoArgs 表示 `/commands` 携带多余参数，调用方应保留用户输入并报错提示。
	ErrManageCommandNoArgs = errors.New("skills: /commands does not accept arguments")
	// ErrCommandNotFound 表示指定名称的自定义命令不存在或已失效。
	ErrCommandNotFound = errors.New("skills: command not found")
	// ErrBuiltinReadOnly 表示内置命令为只读，禁止编辑或删除。
	ErrBuiltinReadOnly = errors.New("skills: builtin command is read-only")
	// ErrSymlinkRejected 表示目标路径为符号链接，已拒绝读写。
	ErrSymlinkRejected = errors.New("skills: symlink target rejected")
	// ErrTrashFuncMissing 表示未注入废纸篓删除回调，拒绝执行破坏性删除。
	ErrTrashFuncMissing = errors.New("skills: trash function is not configured")
)

// TrashFunc 抽象移入系统废纸篓的操作（桌面壳层接入 mygo.Shell.TrashItem）。
type TrashFunc func(path string) error

// BuiltinCommand 描述由产品或内置插件提供的只读斜杠命令。
type BuiltinCommand struct {
	Name         string
	Description  string
	ArgumentHint string
	Source       string
	Action       commands.BuiltinAction
	SettingsPage string
}

// CommandLoadOptions 控制自定义 `/` 命令加载的目录与安全策略。
type CommandLoadOptions struct {
	AppDataDir    string
	WorkspaceDir  string
	ClaudeHome    string
	Builtins      []BuiltinCommand
	AllowSymlinks bool // 默认 false：先 Lstat 拒绝符号链接以防目录外信息泄露
}

// CommandShadow 记录被更高优先级命令或内置命令遮蔽的来源信息。
type CommandShadow struct {
	Name         string
	ShadowedPath string
	WinnerPath   string
	WinnerSource string
	Scope        commands.Scope
	Origin       commands.Origin
}

// CommandItem 统一描述菜单与设置页展示的单条命令（区分内置只读与磁盘自定义命令）。
type CommandItem struct {
	Name         string
	Description  string
	ArgumentHint string
	Deliver      commands.Delivery
	Scope        commands.Scope
	Origin       commands.Origin
	Path         string
	Content      string
	SourceLabel  string
	Builtin      bool
	ReadOnly     bool
	Action       commands.BuiltinAction
	SettingsPage string
}

// CommandLoadResult 汇总一次命令加载的有效条目、诊断错误与遮蔽记录。
type CommandLoadResult struct {
	Items       []CommandItem
	Disk        []commands.DiskCommand
	Diagnostics []commands.Diagnostic
	Shadows     []CommandShadow
	PersonalDir string
	ProjectDir  string
}

// CommandExpandResult 表示一次实时 `/` 命令展开的结果。
type CommandExpandResult struct {
	Handled      bool
	OpenSettings string
	Builtin      *BuiltinCommand
	Text         string
	Deliver      commands.Delivery
	KeepInput    bool // 报错时是否指示输入框保留用户原文（如 `/commands extra`）
	Command      *commands.DiskCommand
}

// DefaultBuiltinCommands 返回默认只读内置命令集合（`/commands` 固定首位以遮蔽同名磁盘文件）。
func DefaultBuiltinCommands() []BuiltinCommand {
	return []BuiltinCommand{
		{
			Name:         ManageCommandName,
			Description:  "管理斜杠命令，或新建一个",
			Source:       "内置",
			Action:       commands.ActionManage,
			SettingsPage: ManageSettingsSection,
		},
		{
			Name:        "clear",
			Description: "开启新对话",
			Source:      "内置",
			Action:      commands.ActionClear,
		},
		{
			Name:         "compact",
			Description:  "压缩当前会话较早的上下文",
			ArgumentHint: "[关注重点]",
			Source:       "内置",
			Action:       commands.ActionCompact,
		},
		{
			Name:         "plan",
			Description:  "切换计划模式或以计划模式发送任务",
			ArgumentHint: "[任务描述]",
			Source:       "内置",
			Action:       commands.ActionPlan,
		},
	}
}

// CommandSources 按 4 目录优先级返回命令扫描源：
// 1. `<cwd>/.plume/commands`  2. `<appDataDir>/commands`
// 3. `<cwd>/.claude/commands` 4. `<claudeHome>/commands`
func CommandSources(appDataDir, cwd, claudeHome string) []commands.Source {
	out := make([]commands.Source, 0, 4)
	if cwd != "" {
		out = append(out, commands.Source{
			Dir:    commands.ProjectDir(cwd),
			Scope:  commands.ScopeWorkspace,
			Origin: commands.OriginPlume,
		})
	}
	if appDataDir != "" {
		out = append(out, commands.Source{
			Dir:    commands.PersonalDir(appDataDir),
			Scope:  commands.ScopeUser,
			Origin: commands.OriginPlume,
		})
	}
	if cwd != "" {
		out = append(out, commands.Source{
			Dir:    filepath.Join(cwd, ".claude", "commands"),
			Scope:  commands.ScopeWorkspace,
			Origin: commands.OriginClaude,
		})
	}
	ch := strings.TrimSpace(claudeHome)
	if ch == "" {
		ch = commands.ClaudeHome()
	}
	if ch != "" {
		out = append(out, commands.Source{
			Dir:    filepath.Join(ch, "commands"),
			Scope:  commands.ScopeUser,
			Origin: commands.OriginClaude,
		})
	}
	return out
}

// LoadCommands 实时从 4 目录优先级扫描自定义命令并合并内置只读命令，记录遮蔽来源与加载错。
func LoadCommands(opts CommandLoadOptions) CommandLoadResult {
	builtins := opts.Builtins
	if builtins == nil {
		builtins = DefaultBuiltinCommands()
	}
	res := CommandLoadResult{
		PersonalDir: commands.PersonalDir(opts.AppDataDir),
	}
	if proj := commands.IsAbsoluteProject(opts.WorkspaceDir); proj != "" {
		res.ProjectDir = commands.ProjectDir(proj)
	}

	builtinMap := make(map[string]BuiltinCommand, len(builtins))
	for _, b := range builtins {
		key := strings.ToLower(strings.TrimSpace(b.Name))
		if key == "" {
			continue
		}
		if _, exists := builtinMap[key]; exists {
			continue
		}
		b.Name = key
		builtinMap[key] = b
		res.Items = append(res.Items, CommandItem{
			Name:         b.Name,
			Description:  b.Description,
			ArgumentHint: b.ArgumentHint,
			SourceLabel:  b.Source,
			Builtin:      true,
			ReadOnly:     true,
			Action:       b.Action,
			SettingsPage: b.SettingsPage,
		})
	}

	sources := CommandSources(opts.AppDataDir, opts.WorkspaceDir, opts.ClaudeHome)
	seen := make(map[string]string)

	for _, src := range sources {
		files, walkDiags := walkCommandSource(opts.WorkspaceDir, src, cmdMaxDepth, opts.AllowSymlinks)
		res.Diagnostics = append(res.Diagnostics, walkDiags...)
		for _, file := range files {
			cmd, diags, shadow, ok := parseCommandFile(src, file, seen, builtinMap, opts.AllowSymlinks)
			res.Diagnostics = append(res.Diagnostics, diags...)
			if shadow != nil {
				res.Shadows = append(res.Shadows, *shadow)
			}
			if ok {
				res.Disk = append(res.Disk, cmd)
			}
		}
	}

	sort.Slice(res.Disk, func(i, j int) bool {
		return res.Disk[i].Name < res.Disk[j].Name
	})
	for _, cmd := range res.Disk {
		res.Items = append(res.Items, CommandItem{
			Name:         cmd.Name,
			Description:  cmd.Description,
			ArgumentHint: cmd.ArgumentHint,
			Deliver:      cmd.Deliver,
			Scope:        cmd.Scope,
			Origin:       cmd.Origin,
			Path:         cmd.Path,
			Content:      cmd.Content,
			SourceLabel:  commandSourceLabel(cmd.Scope, cmd.Origin),
		})
	}
	return res
}

// ExpandCommand 每次执行均实时从磁盘现读命令并按位置参数展开模板。
// 遇到 `/commands` 且附带参数时明确报错并设置 KeepInput=true 指示调用方保留用户输入。
func ExpandCommand(opts CommandLoadOptions, name, rest string) (CommandExpandResult, error) {
	wanted := strings.ToLower(strings.TrimSpace(name))
	trimmedRest := strings.TrimSpace(rest)
	if wanted == "" {
		return CommandExpandResult{}, ErrCommandNotFound
	}
	loaded := LoadCommands(opts)

	// 先匹配内置命令（含 `/commands` 遮蔽同名磁盘命令）。
	for _, item := range loaded.Items {
		if !item.Builtin || item.Name != wanted {
			continue
		}
		if item.Name == ManageCommandName {
			if trimmedRest != "" {
				return CommandExpandResult{KeepInput: true}, fmt.Errorf("%w: %s", ErrManageCommandNoArgs, trimmedRest)
			}
			return CommandExpandResult{
				Handled:      true,
				OpenSettings: ManageSettingsSection,
				Builtin: &BuiltinCommand{
					Name:         item.Name,
					Description:  item.Description,
					Source:       item.SourceLabel,
					Action:       item.Action,
					SettingsPage: item.SettingsPage,
				},
			}, nil
		}
		b := BuiltinCommand{
			Name:         item.Name,
			Description:  item.Description,
			ArgumentHint: item.ArgumentHint,
			Source:       item.SourceLabel,
			Action:       item.Action,
			SettingsPage: item.SettingsPage,
		}
		return CommandExpandResult{
			Handled:      true,
			OpenSettings: item.SettingsPage,
			Builtin:      &b,
			Text:         trimmedRest,
		}, nil
	}

	cmd, ok := resolveDiskCommand(loaded.Disk, wanted)
	if !ok {
		return CommandExpandResult{}, fmt.Errorf("%w: /%s", ErrCommandNotFound, wanted)
	}
	expanded := commands.ExpandTemplate(cmd.Content, trimmedRest)
	cmdCopy := cmd
	return CommandExpandResult{
		Text:    expanded,
		Deliver: cmd.Deliver,
		Command: &cmdCopy,
	}, nil
}

// SplitCommandArguments 导出参数切分能力（支持双/单引号与空引号，不做反斜杠转义）。
func SplitCommandArguments(rest string) []string {
	return commands.SplitArguments(rest)
}

// ExpandCommandTemplate 导出单遍位置参数展开能力（`$@`/`$ARGUMENTS`/`$1`..`$N`，无占位符附末尾）。
func ExpandCommandTemplate(content, rest string) string {
	return commands.ExpandTemplate(content, rest)
}
