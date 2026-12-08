// definitions.go 实现子智能体 Markdown 定义的完整 CRUD（列举、读取、创建/编辑/复制、移入废纸篓）、
// 修订号并发冲突校验与原子落盘，与 Electron definitions.ts 语义对齐。
package subagents

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// AgentScope 标识子智能体定义所属作用域（builtin / user / project）。
type AgentScope string

const (
	AgentScopeBuiltin AgentScope = "builtin"
	AgentScopeUser    AgentScope = "user"
	AgentScopeProject AgentScope = "project"
)

// AgentRecord 表示目录中一条生效的子智能体定义记录及其修订号与来源元数据。
type AgentRecord struct {
	ID         string     `json:"id"`
	Scope      AgentScope `json:"scope"`
	Definition RoleSpec   `json:"definition"`
	Customized bool       `json:"customized"`
	Revision   string     `json:"revision"`
	Path       string     `json:"path,omitempty"`
}

// AgentDraft 表示设置页表单提交的子智能体编辑草稿。
type AgentDraft struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Prompt      string   `json:"prompt"`
	AllTools    bool     `json:"allTools"`
	Tools       []string `json:"tools,omitempty"`
	Avatar      string   `json:"avatar,omitempty"`
}

// AgentSave 描述一次创建、编辑或复制子智能体定义的写入请求。
type AgentSave struct {
	ID       string     `json:"id,omitempty"`
	CopyFrom string     `json:"copyFrom,omitempty"`
	Revision string     `json:"revision,omitempty"`
	Scope    AgentScope `json:"scope"`
	Draft    AgentDraft `json:"draft"`
}

// 结构化哨兵错误，供 L3 设置页精确映射到中英文提示文案。
var (
	ErrDefInvalidScope    = errors.New("subagents: invalid agent scope")
	ErrDefNeedProject     = errors.New("subagents: project directory is required for project scope")
	ErrDefOutsideDir      = errors.New("subagents: target path is outside agents directory")
	ErrDefSymlink         = errors.New("subagents: symlinks are not allowed in agents directory path")
	ErrDefChanged         = errors.New("subagents: agent definition no longer exists")
	ErrDefModified        = errors.New("subagents: agent definition was modified externally")
	ErrDefTemplateChanged = errors.New("subagents: template agent definition no longer exists")
	ErrDefNameTaken       = errors.New("subagents: an agent with this name already exists")
	ErrDefCopyToMove      = errors.New("subagents: copy the agent to move it to another scope")
	ErrDefBadFrontmatter  = errors.New("subagents: invalid or missing YAML frontmatter")
	ErrDefIncomplete      = errors.New("subagents: incomplete agent definition payload")
	ErrDefBadName         = errors.New("subagents: invalid agent name")
	ErrDefNeedFields      = errors.New("subagents: description and prompt are required")
	ErrDefTooLong         = errors.New("subagents: description or prompt exceeds maximum length")
	ErrDefBadTools        = errors.New("subagents: invalid tools specification")
	ErrDefBadAvatar       = errors.New("subagents: invalid avatar format")
	ErrDefUnknownTool     = errors.New("subagents: unknown tool name")
	ErrDefCannotRemove    = errors.New("subagents: cannot remove builtin or modified agent definition")
)

const (
	maxAgentDescriptionRunes = 2000
	maxAgentPromptRunes      = 200_000
)

var (
	agentNameRE   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	agentAvatarRE = regexp.MustCompile(`^[a-z]{2,16}-[a-z]{2,16}$`)
)

type locatedAgent struct {
	record AgentRecord
	raw    string
}

// DefinitionsManager 串行化管理 ~/.plume-mygo/agents/*.md 与 <workspace>/.plume/agents/*.md 的读写与安全校验。
type DefinitionsManager struct {
	mu      sync.Mutex
	homeDir string
	version atomic.Uint64
}

// DefinitionVersion 返回本地定义增删改递增的版本号，供 UI 头像缓存零开销失效。
func (m *DefinitionsManager) DefinitionVersion() uint64 {
	if m == nil {
		return 0
	}
	return m.version.Load()
}

// NewDefinitionsManager 构造绑定用户主目录的 Markdown 定义管理器。
func NewDefinitionsManager(homeDir string) *DefinitionsManager {
	return &DefinitionsManager{homeDir: strings.TrimSpace(homeDir)}
}

// List 返回给定工作目录下按 project > user > builtin 合并并按名称字母序排列的全部定义记录与目录摘要。
func (m *DefinitionsManager) List(cwd string, tools []ToolOption) ([]AgentRecord, RoleCatalogSummary) {
	m.mu.Lock()
	defer m.mu.Unlock()
	located, sum := m.locatedLocked(cwd, tools)
	out := make([]AgentRecord, len(located))
	for i, item := range located {
		out[i] = item.record
	}
	return out, sum
}

// Read 按记录 ID 读取单条生效定义；若记录已消失返回 ErrDefChanged。
func (m *DefinitionsManager) Read(cwd, id string, tools []ToolOption) (AgentRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	located, _ := m.locatedLocked(cwd, tools)
	if idx := slices.IndexFunc(located, func(x locatedAgent) bool { return x.record.ID == id }); idx >= 0 {
		return located[idx].record, nil
	}
	return AgentRecord{}, ErrDefChanged
}

// Save 创建、编辑或复制子智能体定义并原子写入磁盘；编辑内置角色始终落盘到 user 作用域。
func (m *DefinitionsManager) Save(cwd string, input AgentSave, tools []ToolOption) (AgentRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	located, _ := m.locatedLocked(cwd, tools)
	var current, template *locatedAgent
	if input.ID != "" {
		if idx := slices.IndexFunc(located, func(x locatedAgent) bool { return x.record.ID == input.ID }); idx >= 0 {
			current = &located[idx]
		}
		if current == nil || current.record.Revision != input.Revision {
			return AgentRecord{}, ErrDefModified
		}
	}
	template = current
	if input.CopyFrom != "" {
		idx := slices.IndexFunc(located, func(x locatedAgent) bool { return x.record.ID == input.CopyFrom })
		if idx < 0 {
			return AgentRecord{}, ErrDefTemplateChanged
		}
		template = &located[idx]
	}

	var existingDef *RoleSpec
	if current != nil {
		d := current.record.Definition
		existingDef = &d
	}
	if err := validateAgentDraft(input.Draft, collectAllowedToolSet(tools, template, current), existingDef); err != nil {
		return AgentRecord{}, err
	}
	if current == nil && slices.ContainsFunc(located, func(x locatedAgent) bool { return x.record.Definition.Name == input.Draft.Name }) {
		return AgentRecord{}, ErrDefNameTaken
	}

	isBuiltin := current != nil && current.record.Scope == AgentScopeBuiltin
	if current != nil && !isBuiltin && input.Scope != current.record.Scope {
		return AgentRecord{}, ErrDefCopyToMove
	}
	scope := input.Scope
	if isBuiltin {
		scope = AgentScopeUser
	} else if current != nil {
		scope = current.record.Scope
	}
	root, dir, err := m.scopeRootAndDir(scope, cwd)
	if err != nil {
		return AgentRecord{}, err
	}
	original, targetPath := "", filepath.Join(dir, input.Draft.Name+".md")
	if current != nil && !isBuiltin {
		original, targetPath = current.record.Path, current.record.Path
	}
	if err := guardAgentPath(root, targetPath); err != nil {
		return AgentRecord{}, err
	}

	var templateRaw string
	var templateBuiltin *RoleSpec
	if template != nil {
		templateRaw = template.raw
		if template.record.Scope == AgentScopeBuiltin {
			b := template.record.Definition
			templateBuiltin = &b
		}
	}
	rendered, err := RenderAgentMarkdown(input.Draft, templateRaw, templateBuiltin)
	if err != nil {
		return AgentRecord{}, err
	}
	expectedRev := ""
	if current != nil {
		expectedRev = current.record.Revision
	}
	if err := writeDefinitionAtomic(root, dir, targetPath, original, expectedRev, current != nil, rendered); err != nil {
		return AgentRecord{}, err
	}
	m.version.Add(1)

	refreshed, _ := m.locatedLocked(cwd, tools)
	for _, item := range refreshed {
		if item.record.Path == targetPath || item.record.Definition.Name == input.Draft.Name {
			return item.record, nil
		}
	}
	return AgentRecord{}, ErrDefChanged
}

// Remove 删除用户或项目级定义文件（优先调用 trashFn 移入系统废纸篓，缺省回退 os.Remove）；内置定义不可删除。
func (m *DefinitionsManager) Remove(cwd, id, revision string, trashFn func(string) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	located, _ := m.locatedLocked(cwd, nil)
	idx := slices.IndexFunc(located, func(x locatedAgent) bool { return x.record.ID == id })
	if idx < 0 || located[idx].record.Path == "" || located[idx].record.Scope == AgentScopeBuiltin || revision != located[idx].record.Revision {
		return ErrDefCannotRemove
	}
	rec := located[idx].record
	root, _, err := m.scopeRootAndDir(rec.Scope, cwd)
	if err != nil {
		return err
	}
	if err := guardAgentPath(root, rec.Path); err != nil {
		return err
	}
	diskRaw, err := os.ReadFile(rec.Path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrDefModified
	}
	if err != nil {
		return err
	}
	if sha256Hex(string(diskRaw)) != revision {
		return ErrDefModified
	}
	if trashFn != nil {
		if err := trashFn(rec.Path); err != nil {
			return err
		}
		m.version.Add(1)
		return nil
	}
	if err := os.Remove(rec.Path); err != nil {
		return err
	}
	m.version.Add(1)
	return nil
}

func (m *DefinitionsManager) locatedLocked(cwd string, tools []ToolOption) ([]locatedAgent, RoleCatalogSummary) {
	builtins := BuiltinRolesForTools(tools)
	winners := make(map[string]locatedAgent, len(builtins)+8)
	baseByName := make(map[string]RoleSpec, len(builtins))
	for _, agent := range builtins {
		baseByName[agent.Name] = agent
		canon, _ := json.Marshal(agent)
		winners[agent.Name] = locatedAgent{record: AgentRecord{
			ID: sha256Hex("builtin:" + agent.Name), Scope: AgentScopeBuiltin,
			Definition: agent, Revision: sha256Hex(string(canon)),
		}}
	}

	var sum RoleCatalogSummary
	applyLayer := func(scope AgentScope, src RoleSource, dir string) int {
		seen := make(map[string]bool)
		count := 0
		for _, full := range markdownFilesInDir(dir) {
			rawBytes, err := os.ReadFile(full)
			if err != nil {
				continue
			}
			raw := string(rawBytes)
			spec, err := ParseRoleMarkdown(filepath.Base(full), raw, src, full)
			if err != nil || seen[spec.Name] {
				continue
			}
			seen[spec.Name] = true
			count++
			if base, ok := baseByName[spec.Name]; ok {
				spec = mergeRoleOverride(base, spec)
			} else if strings.TrimSpace(spec.Description) == "" && strings.TrimSpace(spec.DescriptionZH) == "" {
				spec.Description = spec.Name
			}
			finalizeRoleDefaults(&spec)
			winners[spec.Name] = locatedAgent{
				record: AgentRecord{
					ID: sha256Hex(full), Scope: scope, Definition: spec,
					Customized: IsBuiltinRoleName(spec.Name), Revision: sha256Hex(raw), Path: full,
				},
				raw: raw,
			}
		}
		return count
	}
	if m.homeDir != "" {
		sum.UserDir = filepath.Join(m.homeDir, ".plume", "agents")
		sum.UserCount = applyLayer(AgentScopeUser, RoleSourceUser, sum.UserDir)
	}
	if ws := strings.TrimSpace(cwd); ws != "" {
		sum.WorkspaceDir = filepath.Join(ws, ".plume", "agents")
		sum.WorkspaceCount = applyLayer(AgentScopeProject, RoleSourceWorkspace, sum.WorkspaceDir)
	}

	out := make([]locatedAgent, 0, len(winners))
	for _, item := range winners {
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b locatedAgent) int {
		return strings.Compare(a.record.Definition.Name, b.record.Definition.Name)
	})
	return out, sum
}

func (m *DefinitionsManager) scopeRootAndDir(scope AgentScope, cwd string) (root, dir string, err error) {
	switch scope {
	case AgentScopeUser:
		if m.homeDir == "" {
			return "", "", ErrDefOutsideDir
		}
		return m.homeDir, filepath.Join(m.homeDir, ".plume", "agents"), nil
	case AgentScopeProject:
		ws := strings.TrimSpace(cwd)
		if ws == "" {
			return "", "", ErrDefNeedProject
		}
		return ws, filepath.Join(ws, ".plume", "agents"), nil
	default:
		return "", "", ErrDefInvalidScope
	}
}

func validateAgentDraft(d AgentDraft, allowed map[string]bool, existing *RoleSpec) error {
	if existing != nil {
		if d.Name != existing.Name {
			return ErrDefBadName
		}
	} else if !agentNameRE.MatchString(d.Name) {
		return ErrDefBadName
	}
	if strings.TrimSpace(d.Description) == "" || strings.TrimSpace(d.Prompt) == "" {
		return ErrDefNeedFields
	}
	if utf8.RuneCountInString(d.Description) > maxAgentDescriptionRunes || utf8.RuneCountInString(d.Prompt) > maxAgentPromptRunes {
		return ErrDefTooLong
	}
	if d.Avatar != "" && !agentAvatarRE.MatchString(d.Avatar) {
		return ErrDefBadAvatar
	}
	if !d.AllTools {
		for _, tool := range d.Tools {
			if strings.TrimSpace(tool) == "" {
				return ErrDefBadTools
			}
			if !allowed[tool] {
				return ErrDefUnknownTool
			}
		}
	}
	return nil
}

func collectAllowedToolSet(tools []ToolOption, template, current *locatedAgent) map[string]bool {
	allowed := make(map[string]bool, len(tools)+8)
	for _, t := range tools {
		if t.Name != "" {
			allowed[t.Name] = true
		}
	}
	for _, src := range []*locatedAgent{template, current} {
		if src != nil && !src.record.Definition.AllTools {
			for _, name := range src.record.Definition.Tools {
				allowed[name] = true
			}
		}
	}
	return allowed
}
