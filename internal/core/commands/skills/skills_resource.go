// skills_resource.go 实现符合 resources.Handler 契约的 `skill://` 只读资源处理器，
// 支持 `skill://` 列举、`skill://<名>` 正文、`skill://<名>/` 目录列举与 `skill://<名>/<文件>` 读取，
// 并对字面路径和软链解析后的真实路径施加双重目录边界防护。
package skills

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"plume/internal/core/workspace/resources"
)

const skillResourceDescription = "`skill://<名字>` 是技能正文本身；`skill://<名字>/` 列出它的目录里有什么（子目录同样以 `/` 结尾，如 `skill://<名字>/references/`）；`skill://<名字>/<文件名>` 读目录里的某个文件"

// ResourceHandler 实现 resources.Handler，向统一资源路由注册只读 `skill://` 协议。
type ResourceHandler struct {
	// SkillsFor 按工作目录实时获取已启用技能列表。
	SkillsFor func(cwd string) ([]Skill, error)
	// WorkspaceForSession 可选：按会话 ID 映射工作目录；未命中时回落 DefaultWorkspace。
	WorkspaceForSession func(sessionID string) string
	// DefaultWorkspace 默认工作目录。
	DefaultWorkspace string
}

// 确保编译期满足 resources.Handler 接口。
var _ resources.Handler = (*ResourceHandler)(nil)

// NewResourceHandler 创建一个基于 SkillManager 的只读 `skill://` 资源处理器。
func NewResourceHandler(mgr *SkillManager, defaultWorkspace string, workspaceForSession func(sessionID string) string) *ResourceHandler {
	return &ResourceHandler{
		SkillsFor: func(cwd string) ([]Skill, error) {
			return mgr.EnabledFor(cwd)
		},
		WorkspaceForSession: workspaceForSession,
		DefaultWorkspace:    defaultWorkspace,
	}
}

// Scheme 返回协议名 "skill"。
func (h *ResourceHandler) Scheme() string { return resources.SchemeSkill }

// Description 返回供系统提示词引用的协议用法说明。
func (h *ResourceHandler) Description() string { return skillResourceDescription }

// Writable 恒为 false，技能资源严格只读。
func (h *ResourceHandler) Writable() bool { return false }

// Write 恒返回 resources.ErrReadOnly。
func (h *ResourceHandler) Write(context.Context, resources.ParsedURL, string, resources.Scope) error {
	return resources.ErrReadOnly
}

// List 列举当前工作区下所有已启用且非 manualOnly 的技能条目。
func (h *ResourceHandler) List(_ context.Context, scope resources.Scope) ([]resources.Entry, error) {
	list, err := h.loadEnabled(scope)
	if err != nil {
		return nil, err
	}
	entries := make([]resources.Entry, 0, len(list))
	for _, s := range list {
		if s.ManualOnly {
			continue
		}
		entries = append(entries, resources.Entry{
			Value:       "skill://" + s.Name,
			Description: s.Description,
		})
	}
	return entries, nil
}

// Resolve 解析 `skill://<名>`、`skill://<名>/` 或 `skill://<名>/<路径>`。
func (h *ResourceHandler) Resolve(_ context.Context, parsed resources.ParsedURL, scope resources.Scope) (resources.Resource, error) {
	skill, rest, target, err := h.resolveTarget(parsed, scope)
	if err != nil {
		return resources.Resource{}, err
	}
	where := strings.Join(rest, "/")

	if strings.HasSuffix(parsed.Path, "/") {
		entries, rErr := os.ReadDir(target)
		if rErr != nil {
			return resources.Resource{}, fmt.Errorf("技能“%s”里没有 %s/ 这个目录：%w", skill.Name, where, resources.ErrNotFound)
		}
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Name() < entries[j].Name()
		})
		prefixSegs := append([]string{skill.Name}, rest...)
		prefix := "skill://" + strings.Join(prefixSegs, "/") + "/"
		var lines []string
		for _, e := range entries {
			suffix := ""
			if e.IsDir() {
				suffix = "/"
			}
			lines = append(lines, "- "+prefix+e.Name()+suffix)
		}
		content := strings.Join(lines, "\n")
		if content == "" {
			if len(rest) == 0 {
				content = fmt.Sprintf("（技能“%s”的目录里没有别的文件）", skill.Name)
			} else {
				content = fmt.Sprintf("（技能“%s”的 %s/ 是空的）", skill.Name, where)
			}
		}
		label := fmt.Sprintf("技能“%s”目录里的全部文件", skill.Name)
		if len(rest) > 0 {
			label = fmt.Sprintf("技能“%s”的 %s/ 里的全部文件", skill.Name, where)
		}
		return resources.Resource{
			URL:         parsed.Raw,
			Content:     content,
			ContentType: "text/markdown",
			Label:       label,
		}, nil
	}

	if len(rest) == 0 {
		return resources.Resource{
			URL:         parsed.Raw,
			Content:     ExpandSkillPaths(skill),
			ContentType: "text/markdown",
			Label:       fmt.Sprintf("技能“%s”的完整正文", skill.Name),
		}, nil
	}

	raw, rErr := os.ReadFile(target)
	if rErr != nil {
		return resources.Resource{}, fmt.Errorf("技能“%s”里没有 %s：%w", skill.Name, where, resources.ErrNotFound)
	}
	return resources.Resource{
		URL:         parsed.Raw,
		Content:     string(raw),
		ContentType: "text/plain",
		Label:       fmt.Sprintf("技能“%s”目录里 %s 的完整内容", skill.Name, where),
	}, nil
}

// Locate 将 `skill://<名>[/<子路径>]` 映射为经过双层边界校验的磁盘绝对路径。
func (h *ResourceHandler) Locate(_ context.Context, parsed resources.ParsedURL, scope resources.Scope) (string, error) {
	if len(parsed.Segments) == 0 {
		return "", nil
	}
	_, _, target, err := h.resolveTarget(parsed, scope)
	if err != nil {
		return "", err
	}
	return target, nil
}

func (h *ResourceHandler) loadEnabled(scope resources.Scope) ([]Skill, error) {
	if h.SkillsFor == nil {
		return nil, nil
	}
	cwd := h.DefaultWorkspace
	if h.WorkspaceForSession != nil && scope.SessionID != "" {
		if resolved := h.WorkspaceForSession(scope.SessionID); resolved != "" {
			cwd = resolved
		}
	}
	return h.SkillsFor(cwd)
}

func (h *ResourceHandler) resolveTarget(parsed resources.ParsedURL, scope resources.Scope) (Skill, []string, string, error) {
	if len(parsed.Segments) == 0 {
		return Skill{}, nil, "", resources.ErrInvalidURL
	}
	list, err := h.loadEnabled(scope)
	if err != nil {
		return Skill{}, nil, "", err
	}
	name := parsed.Segments[0]
	rest := parsed.Segments[1:]

	var matched *Skill
	var avail []string
	for i := range list {
		avail = append(avail, list[i].Name)
		if list[i].Name == name {
			matched = &list[i]
		}
	}
	if matched == nil {
		if len(avail) == 0 {
			return Skill{}, nil, "", fmt.Errorf("没有叫“%s”的技能（当前没有可用技能）：%w", name, resources.ErrNotFound)
		}
		return Skill{}, nil, "", fmt.Errorf("没有叫“%s”的技能，现有的是：%s：%w", name, strings.Join(avail, "、"), resources.ErrNotFound)
	}

	rootAbs, err := filepath.Abs(matched.Dir)
	if err != nil {
		return Skill{}, nil, "", err
	}
	childRel := filepath.Join(rest...)
	if filepath.IsAbs(childRel) {
		return Skill{}, nil, "", fmt.Errorf("`%s` 指到了技能目录外面：%w", parsed.Raw, resources.ErrInvalidURL)
	}
	target := filepath.Clean(filepath.Join(rootAbs, childRel))
	if !isPathInside(rootAbs, target) {
		return Skill{}, nil, "", fmt.Errorf("`%s` 指到了技能目录外面：%w", parsed.Raw, resources.ErrInvalidURL)
	}

	// 二次真实路径检查：防止技能目录内藏有指向目录外的符号链接。
	realRoot := rootAbs
	if rr, rErr := filepath.EvalSymlinks(rootAbs); rErr == nil {
		realRoot = filepath.Clean(rr)
	}
	if realTarget, rErr := filepath.EvalSymlinks(target); rErr == nil {
		if !isPathInside(realRoot, filepath.Clean(realTarget)) {
			return Skill{}, nil, "", fmt.Errorf("`%s` 经过软链后指到了技能目录外面：%w", parsed.Raw, resources.ErrInvalidURL)
		}
	}
	return *matched, rest, target, nil
}

func isPathInside(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == "" {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}
