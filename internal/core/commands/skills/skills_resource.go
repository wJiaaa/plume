// skills_resource.go 实现符合 resources.Handler 契约的 `skill://` 只读资源处理器，
// 支持 `skill://` 列举、`skill://<名>` 正文、`skill://<名>/` 目录列举与 `skill://<名>/<文件>` 读取，
// 并对字面路径、反斜杠/..段、已存在祖先软链与文件大小/类型施加多层边界防护。
package skills

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"plume/internal/core/workspace/resources"
)

const (
	skillResourceDescription = "`skill://<名字>` 是技能正文本身；`skill://<名字>/` 列出它的目录里有什么（子目录同样以 `/` 结尾，如 `skill://<名字>/references/`）；`skill://<名字>/<文件名>` 读目录里的某个文件"
	maxSkillResourceBytes    = 2 * 1024 * 1024 // 2MiB
)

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
	if IsBuiltinSkillPath(skill.Path) {
		return resolveBuiltinResource(skill, parsed, rest)
	}
	where := strings.Join(rest, "/")

	if strings.HasSuffix(parsed.Path, "/") {
		dInfo, dErr := os.Lstat(target)
		if dErr != nil || dInfo.Mode()&os.ModeSymlink != 0 || !dInfo.IsDir() {
			return resources.Resource{}, fmt.Errorf("技能“%s”里没有 %s/ 这个目录：%w", skill.Name, where, resources.ErrNotFound)
		}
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
		return resources.Resource{
			URL:         parsed.Raw,
			Content:     content,
			ContentType: "text/markdown",
		}, nil
	}

	if len(rest) == 0 {
		return resources.Resource{
			URL:         parsed.Raw,
			Content:     ExpandSkillPaths(skill),
			ContentType: "text/markdown",
		}, nil
	}

	raw, rErr := readSkillResourceRegularBounded(target, maxSkillResourceBytes)
	if rErr != nil {
		if os.IsNotExist(rErr) {
			return resources.Resource{}, fmt.Errorf("技能“%s”里没有 %s：%w", skill.Name, where, resources.ErrNotFound)
		}
		return resources.Resource{}, fmt.Errorf("无法读取技能“%s”中的 %s：%w", skill.Name, where, rErr)
	}
	return resources.Resource{
		URL:         parsed.Raw,
		Content:     string(raw),
		ContentType: "text/plain",
	}, nil
}

// Locate 将 `skill://<名>[/<子路径>]` 映射为经过祖先软链解析与双层边界校验的磁盘绝对路径。
// 内置嵌入技能无真实磁盘路径，校验通过后返回空串。
func (h *ResourceHandler) Locate(_ context.Context, parsed resources.ParsedURL, scope resources.Scope) (string, error) {
	if len(parsed.Segments) == 0 {
		return "", nil
	}
	skill, _, target, err := h.resolveTarget(parsed, scope)
	if err != nil {
		return "", err
	}
	if IsBuiltinSkillPath(skill.Path) {
		return "", nil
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
	if strings.Contains(parsed.Raw, `\`) || strings.Contains(parsed.Path, `\`) {
		return Skill{}, nil, "", fmt.Errorf("`%s` 包含非法反斜杠路径段：%w", parsed.Raw, resources.ErrInvalidURL)
	}
	list, err := h.loadEnabled(scope)
	if err != nil {
		return Skill{}, nil, "", err
	}
	name := parsed.Segments[0]
	rest := parsed.Segments[1:]
	for _, seg := range rest {
		if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, `/\`+"\x00") {
			return Skill{}, nil, "", fmt.Errorf("`%s` 包含非法路径段 %q：%w", parsed.Raw, seg, resources.ErrInvalidURL)
		}
	}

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

	if IsBuiltinSkillPath(matched.Path) {
		return *matched, rest, "", nil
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

	// 暂保留 canonicalPathWithAncestors 的 ok 返回值以维持 depth>=16 与 Readlink 失败时的 fail-closed 拦截；
	// 待跨层在 workspace.go 补齐 CanonicalChecked(p) (string, bool) 后统一收口。
	realRoot, okRoot := canonicalPathWithAncestors(rootAbs, 0)
	realTarget, okTarget := canonicalPathWithAncestors(target, 0)
	if !okRoot || !okTarget || !isPathInside(realRoot, realTarget) {
		return Skill{}, nil, "", fmt.Errorf("`%s` 经过软链后指到了技能目录外面：%w", parsed.Raw, resources.ErrInvalidURL)
	}
	return *matched, rest, realTarget, nil
}

func resolveBuiltinResource(skill Skill, parsed resources.ParsedURL, rest []string) (resources.Resource, error) {
	where := strings.Join(rest, "/")
	if strings.HasSuffix(parsed.Path, "/") {
		return listBuiltinSkillDir(skill, parsed, rest, where)
	}
	if len(rest) == 0 {
		return resources.Resource{
			URL:         parsed.Raw,
			Content:     ExpandSkillPaths(skill),
			ContentType: "text/markdown",
		}, nil
	}
	raw, err := ReadBuiltinSkillFile(skill.Name, where)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrSkillNotFound) {
			return resources.Resource{}, fmt.Errorf("技能“%s”里没有 %s：%w", skill.Name, where, resources.ErrNotFound)
		}
		return resources.Resource{}, fmt.Errorf("无法读取技能“%s”中的 %s：%w", skill.Name, where, err)
	}
	return resources.Resource{
		URL:         parsed.Raw,
		Content:     string(raw),
		ContentType: "text/plain",
	}, nil
}

func listBuiltinSkillDir(skill Skill, parsed resources.ParsedURL, rest []string, where string) (resources.Resource, error) {
	files, err := ListBuiltinSkillFiles(skill.Name)
	if err != nil {
		return resources.Resource{}, fmt.Errorf("无法列出技能“%s”目录：%w", skill.Name, err)
	}
	prefixFilter := ""
	if where != "" {
		prefixFilter = where + "/"
	}
	seen := make(map[string]bool)
	var names []string
	for _, rel := range files {
		if !strings.HasPrefix(rel, prefixFilter) {
			continue
		}
		rem := strings.TrimPrefix(rel, prefixFilter)
		if rem == "" {
			continue
		}
		child, _, hasSub := strings.Cut(rem, "/")
		label := child
		if hasSub {
			label += "/"
		}
		if !seen[label] {
			seen[label] = true
			names = append(names, label)
		}
	}
	if len(names) == 0 {
		if len(rest) > 0 {
			return resources.Resource{}, fmt.Errorf("技能“%s”里没有 %s/ 这个目录：%w", skill.Name, where, resources.ErrNotFound)
		}
		return resources.Resource{
			URL:         parsed.Raw,
			Content:     fmt.Sprintf("（技能“%s”的目录里没有别的文件）", skill.Name),
			ContentType: "text/markdown",
		}, nil
	}
	sort.Strings(names)
	urlPrefixSegs := append([]string{skill.Name}, rest...)
	urlPrefix := "skill://" + strings.Join(urlPrefixSegs, "/") + "/"
	lines := make([]string, 0, len(names))
	for _, name := range names {
		lines = append(lines, "- "+urlPrefix+name)
	}
	return resources.Resource{
		URL:         parsed.Raw,
		Content:     strings.Join(lines, "\n"),
		ContentType: "text/markdown",
	}, nil
}

func readSkillResourceRegularBounded(target string, maxBytes int64) ([]byte, error) {
	info, err := os.Lstat(target)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: symlink rejected", resources.ErrInvalidURL)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: non-regular file rejected", resources.ErrInvalidURL)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("file size %d exceeds limit %d bytes", info.Size(), maxBytes)
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: non-regular file rejected", resources.ErrInvalidURL)
	}
	if st.Size() > maxBytes {
		return nil, fmt.Errorf("file size %d exceeds limit %d bytes", st.Size(), maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("file content exceeds limit %d bytes", maxBytes)
	}
	return raw, nil
}

// canonicalPathWithAncestors 递归展开路径中的已存在祖先软链与断裂软链，并在 depth>=16 或 Readlink 失败时返回 ok=false。
func canonicalPathWithAncestors(p string, depth int) (string, bool) {
	if depth >= 16 {
		return filepath.Clean(p), false
	}
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved), true
	}
	var tail []string
	cur := clean
	for {
		if info, err := os.Lstat(cur); err == nil && info.Mode()&os.ModeSymlink != 0 {
			linkTarget, rerr := os.Readlink(cur)
			if rerr != nil {
				return clean, false
			}
			if !filepath.IsAbs(linkTarget) {
				parentCanon, ok := canonicalPathWithAncestors(filepath.Dir(cur), depth+1)
				if !ok {
					return clean, false
				}
				linkTarget = filepath.Join(parentCanon, linkTarget)
			}
			for i := len(tail) - 1; i >= 0; i-- {
				linkTarget = filepath.Join(linkTarget, tail[i])
			}
			return canonicalPathWithAncestors(linkTarget, depth+1)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean, true
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), true
		}
	}
}

func isPathInside(root, target string) bool {
	r := filepath.Clean(root)
	t := filepath.Clean(target)
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		r = strings.ToLower(r)
		t = strings.ToLower(t)
	}
	rel, err := filepath.Rel(r, t)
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
