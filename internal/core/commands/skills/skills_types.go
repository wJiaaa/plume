// Package skills 实现 Plume 多级目录技能发现与冲突覆写、合集启停持久化、每轮提示词目录生成、
// `skill` 工具去重与压缩重载及 `skill://` 只读资源处理器（L1 核心包，零 GUI/cgo 依赖）。
//
// skills_types.go 定义技能系统的核心领域模型、诊断类型、合集元数据与多级目录源构造方法。
package skills

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/commands"
)

const (
	// MinSkillDescription 技能描述推荐最小字符数（rune）；短于此值照常加载并给出 warning。
	MinSkillDescription = 40
	// MaxSkillDescription 技能描述最大字符数（rune）；超出此值拒绝加载。
	MaxSkillDescription = 1024
	// CatalogueBudgetChars 系统提示词中技能目录总字符预算，超出时自动降级为仅列名称。
	CatalogueBudgetChars = 20_000
	// CatalogueDescriptionRunes 技能目录中单条描述的最大 rune 数。
	CatalogueDescriptionRunes = 250
)

// SkillScope 标识技能的来源域。
type SkillScope string

const (
	SkillScopeWorkspace SkillScope = "workspace"
	SkillScopeUser      SkillScope = "user"
	SkillScopePlugin    SkillScope = "plugin"
)

// SkillOrigin 标识技能目录所属规范。
type SkillOrigin string

const (
	SkillOriginPlume  SkillOrigin = "plume"
	SkillOriginClaude SkillOrigin = "claude"
	SkillOriginAgents SkillOrigin = "agents"
	SkillOriginPlugin SkillOrigin = "plugin"
)

// SkillProblem 标识加载技能时产生的错误或警告类型。
type SkillProblem string

const (
	SkillProblemUnclosed         SkillProblem = "unclosed"
	SkillProblemInvalidYAML      SkillProblem = "invalidYaml"
	SkillProblemNoDescription    SkillProblem = "noDescription"
	SkillProblemLongDescription  SkillProblem = "longDescription"
	SkillProblemShortDescription SkillProblem = "shortDescription"
	SkillProblemBadName          SkillProblem = "badName"
	SkillProblemShadowed         SkillProblem = "shadowed"
	SkillProblemSymlink          SkillProblem = "symlink"
	SkillProblemUnreadable       SkillProblem = "unreadable"
)

// PluginBundle 描述一个随包附带 `skills/` 子目录的插件（含市场插件与内置插件）。
type PluginBundle struct {
	// ID 为合集唯一标识（缺省时取 Root 目录基名）。
	ID string
	// Label 为界面展示名称（对应 package.json 的 plume.displayName）。
	Label string
	// Description 为合集说明。
	Description string
	// Root 为插件根目录，技能正文里的 `${CLAUDE_PLUGIN_ROOT}` 将展开为此目录。
	Root string
	// Builtin 为 true 表示内置插件技能：常驻生效、在设置页「已安装」中隐藏且不可停用或删除。
	Builtin bool
}

// CollectionID 返回规范化的合集唯一标识。
func (p PluginBundle) CollectionID() string {
	if id := strings.TrimSpace(p.ID); id != "" {
		return id
	}
	if p.Root != "" {
		return filepath.Base(filepath.Clean(p.Root))
	}
	return strings.TrimSpace(p.Label)
}

// SkillSource 描述一个待扫描的技能根目录及其来源、优先级与所属插件信息。
type SkillSource struct {
	Dir             string
	BaseDir         string // 可选：祖先软链校验起点（工作区源默认为 workspaceDir）
	Scope           SkillScope
	Origin          SkillOrigin
	Plugin          *PluginBundle
	ReadOnly        bool
	AllowDirSymlink bool // 允许数据目录级与一级技能目录符号链接（仍禁止 SKILL.md 文件符号链接与内部逃逸）
	Priority        int
}

// Skill 表示从磁盘成功加载的一条技能定义。
type Skill struct {
	Name        string
	Description string
	Content     string // 去掉 frontmatter 后的正文
	Path        string // SKILL.md 绝对路径
	Dir         string // 技能目录绝对路径
	Scope       SkillScope
	Origin      SkillOrigin
	Root        string // 所属扫描根目录
	Plugin      *PluginBundle
	Collection  string // 合集 ID（插件技能为插件合集 ID，其余为来源分组 ID）
	ManualOnly  bool   // disable-model-invocation: true，仅支持 `$` 菜单/点名，不进目录
	Builtin     bool   // 来自内置插件：常驻隐藏且不可关停/删除
	ReadOnly    bool   // 来自插件、内置或符号链接目录，禁止通过 Plume 内联编辑或删除
	Enabled     bool   // 结合偏好设置计算出的当前启用状态
}

// SkillDiagnostic 记录加载单份 SKILL.md 时产生的诊断问题。
// Warning 为 true 时表示技能仍被加载，仅向设置页提示告警（例如 description < 40 字符）。
type SkillDiagnostic struct {
	Path    string
	Problem SkillProblem
	Detail  string
	Name    string
	Warning bool
}

// ConflictGroup 描述同名技能的胜出方与全部被遮蔽候选，供设置页虚线框对比与「改用那个」覆写。
type ConflictGroup struct {
	Name     string
	Winner   Skill
	Shadowed []Skill
}

// CollectionSummary 汇总单个技能合集（插件或目录分组）的状态，供整组开关使用。
type CollectionSummary struct {
	ID          string
	Label       string
	Description string
	Scope       SkillScope
	Root        string
	Builtin     bool
	ReadOnly    bool
	SkillPaths  []string
	Total       int
	EnabledCnt  int
	AllEnabled  bool
}

// SkillLoadResult 汇总一次技能发现的全部结果。
type SkillLoadResult struct {
	Skills      []Skill
	Visible     []Skill // 过滤掉 Builtin 常驻隐藏技能后供 UI「已安装」展示的列表
	Diagnostics []SkillDiagnostic
	Conflicts   []ConflictGroup
	Collections []CollectionSummary
}

// SourceOptions 控制构建多级技能扫描源的参数。
type SourceOptions struct {
	AppDataDir   string
	WorkspaceDir string
	ClaudeHome   string
	HomeDir      string
	Plugins      []PluginBundle
}

// LoadOptions 控制技能加载时的偏好覆写与软链策略。
type LoadOptions struct {
	// Preferred 映射 技能名 -> 同名时胜出的 SKILL.md 路径（「改用那个」）。
	Preferred map[string]string
	// DisabledPaths 为按 SKILL.md 路径逐条禁用的集合。
	DisabledPaths map[string]bool
	// DisabledCollections 为按合集 ID 整组禁用的集合。
	DisabledCollections map[string]bool
	// AllowSymlinks 允许全部来源（含工作区、插件安装包与 SKILL.md 文件）使用符号链接；
	// 默认 false 时仅放行用户级与已启用插件数据目录（<appDataDir>/plugin-data/<id>/skills）的目录级符号链接，并强制标记 ReadOnly。
	AllowSymlinks bool
}

var (
	// ErrNotLoadedSkill 表示目标路径不属于当前已发现的技能清单。
	ErrNotLoadedSkill = errors.New("skills: path is not a loaded skill")
	// ErrSkillReadOnly 表示插件、内置或符号链接技能为只读，禁止删除。
	ErrSkillReadOnly = errors.New("skills: read-only skill cannot be deleted")
	// ErrInvalidPreference 表示请求的「改用那个」目标不属于该技能名的冲突候选集合。
	ErrInvalidPreference = errors.New("skills: preferred path does not match shadowed skill")
	// ErrSkillNotFound 表示按名称未找到已启用的目标技能。
	ErrSkillNotFound = errors.New("skills: skill not found")
)

// PersonalSkillsDir 返回 Plume 个人技能目录（`<appDataDir>/skills`）。
func PersonalSkillsDir(appDataDir string) string {
	if strings.TrimSpace(appDataDir) == "" {
		return ""
	}
	return filepath.Join(appDataDir, "skills")
}

// SkillSources 按优先级构造完整技能扫描源列表，自动去重相同物理路径：
// 1. 项目 `.plume/skills`
// 2. 项目 `.claude/skills`
// 3. 项目 `.agents/skills`（兼容 origin/main 多工具共用项目目录）
// 4. 用户 `<appDataDir>/skills`（`~/.plume-mygo/skills`）
// 5. 用户 `<claudeHome>/skills`（`~/.claude/skills`）
// 6. 已安装插件 / 内置插件 `skills/` 及已启用插件数据目录 `<appDataDir>/plugin-data/<id>/skills`（只读）
// 7. 共用 `~/.agents/skills`（兼容 origin/main 全局共用目录）
func SkillSources(opts SourceOptions) []SkillSource {
	seenDirs := make(map[string]bool)
	var out []SkillSource
	add := func(src SkillSource) {
		if strings.TrimSpace(src.Dir) == "" {
			return
		}
		clean := filepath.Clean(src.Dir)
		if seenDirs[clean] {
			return
		}
		seenDirs[clean] = true
		src.Dir = clean
		src.Priority = len(out)
		out = append(out, src)
	}

	// 0. 内置插件技能强制最高优先级胜出，防止被工作区或个人同名技能遮蔽/劫持。
	for i := range opts.Plugins {
		p := opts.Plugins[i]
		if !p.Builtin || strings.TrimSpace(p.Root) == "" {
			continue
		}
		pCopy := p
		add(SkillSource{
			Dir:      filepath.Join(pCopy.Root, "skills"),
			Scope:    SkillScopePlugin,
			Origin:   SkillOriginPlugin,
			Plugin:   &pCopy,
			ReadOnly: true,
		})
	}
	if cwd := strings.TrimSpace(opts.WorkspaceDir); cwd != "" {
		cleanCWD := filepath.Clean(cwd)
		add(SkillSource{Dir: filepath.Join(cleanCWD, ".plume", "skills"), BaseDir: cleanCWD, Scope: SkillScopeWorkspace, Origin: SkillOriginPlume})
		add(SkillSource{Dir: filepath.Join(cleanCWD, ".claude", "skills"), BaseDir: cleanCWD, Scope: SkillScopeWorkspace, Origin: SkillOriginClaude})
		add(SkillSource{Dir: filepath.Join(cleanCWD, ".agents", "skills"), BaseDir: cleanCWD, Scope: SkillScopeWorkspace, Origin: SkillOriginAgents})
	}
	if personal := PersonalSkillsDir(opts.AppDataDir); personal != "" {
		add(SkillSource{Dir: personal, Scope: SkillScopeUser, Origin: SkillOriginPlume})
	}
	ch := strings.TrimSpace(opts.ClaudeHome)
	if ch == "" {
		ch = commands.ClaudeHome()
	}
	if ch != "" {
		add(SkillSource{Dir: filepath.Join(ch, "skills"), Scope: SkillScopeUser, Origin: SkillOriginClaude})
	}
	cleanAppData := strings.TrimSpace(opts.AppDataDir)
	if cleanAppData != "" {
		cleanAppData = filepath.Clean(cleanAppData)
	}
	for i := range opts.Plugins {
		p := opts.Plugins[i]
		if p.Builtin {
			continue
		}
		pCopy := p
		if strings.TrimSpace(pCopy.Root) != "" {
			add(SkillSource{
				Dir:      filepath.Join(pCopy.Root, "skills"),
				Scope:    SkillScopePlugin,
				Origin:   SkillOriginPlugin,
				Plugin:   &pCopy,
				ReadOnly: true,
			})
		}
		if cleanAppData != "" && isSafePluginDataSegment(pCopy.ID) {
			add(SkillSource{
				Dir:             filepath.Join(cleanAppData, "plugin-data", strings.TrimSpace(pCopy.ID), "skills"),
				BaseDir:         cleanAppData,
				Scope:           SkillScopePlugin,
				Origin:          SkillOriginPlugin,
				Plugin:          &pCopy,
				ReadOnly:        true,
				AllowDirSymlink: true,
			})
		}
	}
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	if home != "" {
		add(SkillSource{Dir: filepath.Join(home, ".agents", "skills"), Scope: SkillScopeUser, Origin: SkillOriginAgents})
	}
	return out
}

func isSafePluginDataSegment(rawID string) bool {
	id := strings.TrimSpace(rawID)
	if id == "" || id == "." || id == ".." || strings.Contains(id, "..") {
		return false
	}
	return !strings.ContainsAny(id, `/\:`+"\x00")
}

var (
	// ErrSymlinkRejected 表示目标路径为符号链接，已拒绝读写。
	ErrSymlinkRejected = errors.New("skills: symlink target rejected")
	// ErrTrashFuncMissing 表示未注入废纸篓删除回调，拒绝执行破坏性删除。
	ErrTrashFuncMissing = errors.New("skills: trash function is not configured")
)

// TrashFunc 抽象移入系统废纸篓的操作（桌面壳层接入 mygo.Shell.TrashItem）。
type TrashFunc func(path string) error
