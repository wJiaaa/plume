// types.go 定义子智能体原生设置页的标识常量、窄 Host 契约、跨帧浮层句柄 State 及无状态目录/工具/形象辅助。
package subagents

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/ui/atoms/display"
)

const (
	// PluginID 是原生子智能体模块在统一目录与偏好开关中的稳定标识。
	PluginID = subagent.ModuleID
	// DefaultVersion 是原生子智能体模块在目录中展示的语义版本。
	DefaultVersion = "1.0.0"
)

// ProjectOption 描述宿主工作区项目目录条目。
type ProjectOption struct {
	ID   string
	Name string
	Path string
}

// ToolOption 描述宿主实时注册工具元信息。
type ToolOption struct {
	Name        string
	Kind        string
	Description string
	ReadOnly    bool
}

// Catalog 汇总子智能体设置页所需的实时宿主目录快照（直复用 modelpicker.Option，零冗余转换）。
type Catalog struct {
	ActiveCWD       string
	Projects        []ProjectOption
	Models          []kit.ModelPickerOption
	DefaultModel    string
	DefaultThinking string
	Tools           []ToolOption
}

// RolesSnapshot 汇总当前工作区下的生效角色列表、模型覆写与禁用态快照（直复用 L1 delivery/subagent 类型）。
type RolesSnapshot struct {
	Roles    []subagent.RoleSpec
	Choices  map[string]subagent.RoleChoice
	Disabled map[string]bool
}

// SaveRoleRequest 描述新建或更新用户级/工作区级子智能体角色的保存请求。
type SaveRoleRequest struct {
	Draft subagent.RoleDraft
	Scope subagent.RoleSource
	CWD   string
}

// DeleteRoleRequest 描述删除用户级/工作区级角色或恢复内置角色默认定义的请求。
type DeleteRoleRequest struct {
	Name  string
	Scope subagent.RoleSource
	CWD   string
}

// Host 定义子智能体原生设置页向设置宿主申请的最小强类型依赖契约（主线程独占、零 RPC、零互斥锁）。
type Host struct {
	BaseCtx  func() context.Context
	Shown    func() bool `wire:"optional"`
	RunAsync func(work func() error, onDone func(error))

	ReadCatalog func() Catalog
	LoadRoles   func(ctx context.Context, cwd string) (RolesSnapshot, error)
	SaveRole    func(ctx context.Context, req SaveRoleRequest) (RolesSnapshot, error)
	DeleteRole  func(ctx context.Context, req DeleteRoleRequest) (RolesSnapshot, error)
	SetChoice   func(ctx context.Context, agent, model, thinking string) (RolesSnapshot, error)
	SetDisabled func(ctx context.Context, agent string, disabled bool) (RolesSnapshot, error)
	EngineMeta  func(provider string) (displayName, icon string, ok bool)

	OnChildOverlayChange func(open bool) `wire:"optional"`
	OnMutated            func()
}

// State 持有子智能体设置页跨渲染帧的浮层句柄，供设置弹窗统一查询子弹窗与收起浮层（主线程独占、零锁、零 ui.Memo）。
type State struct {
	active     *settingsViewState
	overlaySig *ui.Signal[uint64]
}

// NewState 构造空的子智能体设置页状态句柄。
func NewState() *State {
	return &State{overlaySig: ui.NewSignal[uint64](0)}
}

func (s *State) bumpOverlay() {
	if s != nil && s.overlaySig != nil {
		s.overlaySig.Update(func(v uint64) uint64 { return v + 1 })
	}
}

// HasChildOverlay 响应式报告子智能体设置页当前是否展开了编辑弹窗、删除确认框或下拉菜单。
func (s *State) HasChildOverlay() bool {
	if s == nil {
		return false
	}
	if s.overlaySig != nil {
		_ = s.overlaySig.Get()
	}
	if s.active == nil || !s.active.alive {
		return false
	}
	return s.active.hasChildOverlay()
}

// ResetOverlays 关闭子智能体设置页中所有展开中的编辑弹窗、确认框与下拉菜单。
func (s *State) ResetOverlays() {
	if s == nil || s.active == nil {
		return
	}
	s.active.closeTransientOverlays()
}

var defaultTools = []ToolOption{
	{Name: "read", Kind: "view", ReadOnly: true},
	{Name: "ls", Kind: "list", ReadOnly: true},
	{Name: "glob", Kind: "find", ReadOnly: true},
	{Name: "grep", Kind: "search", ReadOnly: true},
	{Name: "write", Kind: "create"},
	{Name: "edit", Kind: "modify"},
	{Name: "bash", Kind: "command"},
	{Name: "bash_output", Kind: "job", ReadOnly: true},
}

func isRiskyTool(t ToolOption) bool {
	if t.ReadOnly {
		return false
	}
	return rolepolicy.IsWriteOrExecTool(t.Name, t.Kind)
}

func starterTools(tools []ToolOption) []string {
	var out []string
	for _, kind := range []string{"view", "find", "search", "list"} {
		for _, t := range tools {
			if t.Kind == kind && t.Name != "" && !isRiskyTool(t) {
				out = append(out, t.Name)
			}
		}
	}
	if len(out) == 0 {
		return []string{"read", "glob", "grep", "ls"}
	}
	return out
}

func dedupeProjects(raw []ProjectOption) []ProjectOption {
	if len(raw) == 0 {
		return nil
	}
	var order []string
	namesByPath := map[string][]string{}
	for _, pr := range raw {
		p := strings.TrimSpace(pr.Path)
		if p == "" {
			continue
		}
		if _, exists := namesByPath[p]; !exists {
			order = append(order, p)
		}
		name := strings.TrimSpace(pr.Name)
		if name == "" {
			name = pathBaseName(p)
		}
		if !slices.Contains(namesByPath[p], name) {
			namesByPath[p] = append(namesByPath[p], name)
		}
	}
	out := make([]ProjectOption, 0, len(order))
	for _, p := range order {
		out = append(out, ProjectOption{Path: p, Name: strings.Join(namesByPath[p], " / ")})
	}
	return out
}

func pathBaseName(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), `/\`)
	if trimmed == "" {
		return strings.TrimSpace(raw)
	}
	if idx := strings.LastIndexAny(trimmed, `/\`); idx >= 0 && idx+1 < len(trimmed) {
		return trimmed[idx+1:]
	}
	return trimmed
}

func avatarMapFromRoles(roles []subagent.RoleSpec) map[string]display.Avatar {
	seeds := make([]display.AvatarSeed, len(roles))
	for i, r := range roles {
		seeds[i] = display.AvatarSeed{Name: r.Name, Avatar: r.Avatar}
	}
	return display.AssignAvatars(seeds, nil)
}

func avatarFor(avatars map[string]display.Avatar, name string) display.Avatar {
	if av, ok := avatars[name]; ok {
		return av
	}
	return display.HashedAvatar(name, nil)
}

func hoverMascotMood(name string, hovered bool) display.AvatarMood {
	if !hovered {
		return display.AvatarMoodIdle
	}
	switch name {
	case "explore", "plan", "reason":
		return display.AvatarMoodThinking
	case "review", "verify":
		return display.AvatarMoodListening
	default:
		return display.AvatarMoodWriting
	}
}

func hasAdvancedDef(def subagent.RoleSpec) bool {
	return strings.TrimSpace(def.Model) != "" ||
		def.HasOutputSchema() ||
		def.YieldMode == subagent.YieldStrict ||
		len(def.DisallowedTools) > 0
}

func formatAdvancedJSON(def subagent.RoleSpec) string {
	b, err := json.MarshalIndent(struct {
		Model           string             `json:"model,omitempty"`
		Output          json.RawMessage    `json:"output,omitempty"`
		SchemaMode      subagent.YieldMode `json:"schemaMode,omitempty"`
		DisallowedTools []string           `json:"disallowedTools,omitempty"`
	}{
		Model:           def.Model,
		Output:          def.OutputSchema,
		SchemaMode:      def.YieldMode,
		DisallowedTools: def.DisallowedTools,
	}, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}
