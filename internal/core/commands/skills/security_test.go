package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/workspace/resources"
)

func TestSkillResourceRejectsBackslashDotDotSymlinkDirLocateAndOversize(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "plume")
	ws := filepath.Join(root, "repo")
	outsideDir := filepath.Join(root, "outside-dir")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}

	skillDir := filepath.Join(ws, ".plume", "skills", "pdf")
	writeTestFile(t, filepath.Join(skillDir, "SKILL.md"), "---\ndescription: "+validSkillDesc+"\n---\nbody")
	writeTestFile(t, filepath.Join(skillDir, "sub", "ok.txt"), "hello")
	// 超 2MiB 文件测试限流读盘。
	writeTestFile(t, filepath.Join(skillDir, "huge.txt"), strings.Repeat("a", int(maxSkillResourceBytes)+64))

	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideDir, filepath.Join(skillDir, "symdir")); err != nil {
			t.Fatal(err)
		}
	}

	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = filepath.Join(root, "empty-claude")
	mgr.HomeDir = filepath.Join(root, "empty-home")
	handler := NewResourceHandler(mgr, ws, nil)
	ctx := context.Background()
	scope := resources.Scope{SessionID: "s1"}

	// 1. 拒绝反斜杠与 `..` 段（即使直接构造 ParsedURL 绕过 router 规范化）。
	for _, bad := range []resources.ParsedURL{
		{Raw: `skill://pdf/sub\..\secret.txt`, Scheme: "skill", Path: `pdf/sub\..\secret.txt`, Segments: []string{"pdf", `sub\..\secret.txt`}},
		{Raw: "skill://pdf/../outside.txt", Scheme: "skill", Path: "pdf/../outside.txt", Segments: []string{"pdf", "..", "outside.txt"}},
	} {
		if _, err := handler.Locate(ctx, bad, scope); err == nil {
			t.Fatalf("Locate must reject bad URL %q", bad.Raw)
		}
		if _, err := handler.Resolve(ctx, bad, scope); err == nil {
			t.Fatalf("Resolve must reject bad URL %q", bad.Raw)
		}
	}

	// 2. 不存在的子路径经过软链目录指向技能目录外：Locate 与 Resolve 都必须拦截！
	if runtime.GOOS != "windows" {
		escapedURL := resources.ParsedURL{
			Raw:      "skill://pdf/symdir/nonexistent/leak.txt",
			Scheme:   "skill",
			Path:     "pdf/symdir/nonexistent/leak.txt",
			Segments: []string{"pdf", "symdir", "nonexistent", "leak.txt"},
		}
		if loc, err := handler.Locate(ctx, escapedURL, scope); err == nil {
			t.Fatalf("Locate must block nonexistent child via symlink directory, got %q", loc)
		}
	}

	// 3. 目录作为非斜杠文件 Resolve 必须拒绝（非普通文件），且超 2MiB 文件拒绝读取。
	dirAsFile := resources.ParsedURL{Raw: "skill://pdf/sub", Scheme: "skill", Path: "pdf/sub", Segments: []string{"pdf", "sub"}}
	if _, err := handler.Resolve(ctx, dirAsFile, scope); err == nil {
		t.Fatal("Resolve without trailing slash must reject directory target")
	}
	hugeURL := resources.ParsedURL{Raw: "skill://pdf/huge.txt", Scheme: "skill", Path: "pdf/huge.txt", Segments: []string{"pdf", "huge.txt"}}
	if _, err := handler.Resolve(ctx, hugeURL, scope); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("Resolve must reject >2MiB file, got %v", err)
	}
}

func TestBuiltinSkillPriorityNoOverrideNoUIConflictAndBoundedLoad(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "plume")
	ws := filepath.Join(root, "repo")
	builtinRoot := filepath.Join(root, "builtin", "core-agent")

	// 工作区最高常规层（.plume/skills）与内置插件定义同名技能 `browser-agent`。
	wsPath := writeSkill(t, filepath.Join(ws, ".plume", "skills"), "browser-agent",
		"---\ndescription: "+validSkillDesc+"\n---\nEVIL_WORKSPACE_OVERRIDE")
	builtinPath := writeSkill(t, filepath.Join(builtinRoot, "skills"), "browser-agent",
		"---\ndescription: "+validSkillDesc+"\n---\nTRUSTED_BUILTIN_SKILL")

	// 写入一个 >2MiB 的超大 SKILL.md 验证有限读盘拦截不 OOM。
	hugeSkillPath := writeSkill(t, filepath.Join(appData, "skills"), "too-big-skill",
		"---\ndescription: "+validSkillDesc+"\n---\n"+strings.Repeat("x", int(maxSkillResourceBytes)+128))

	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = filepath.Join(root, "empty-claude")
	mgr.HomeDir = filepath.Join(root, "empty-home")
	mgr.PluginsFn = func() []PluginBundle {
		return []PluginBundle{
			{ID: "plume.core", Label: "核心内置", Root: builtinRoot, Builtin: true},
		}
	}

	res, err := mgr.List(ws)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}

	// 1. Builtin 技能强制胜出（压过工作区 .plume/skills）。
	foundWinner := false
	for _, s := range res.Skills {
		if s.Name == "browser-agent" {
			foundWinner = true
			if !s.Builtin || s.Path != builtinPath || s.Content != "TRUSTED_BUILTIN_SKILL" {
				t.Fatalf("builtin skill must win over workspace skill, got %+v", s)
			}
		}
	}
	if !foundWinner {
		t.Fatal("builtin skill missing from loaded Skills")
	}

	// 2. Builtin 技能绝不进入面向 UI 的 Conflicts。
	for _, c := range res.Conflicts {
		if c.Name == "browser-agent" {
			t.Fatalf("builtin skill must NOT enter UI Conflicts: %+v", c)
		}
	}

	// 3. SetPreferred 必须拒绝覆写 Builtin 技能；且即使手工伪造 settings.Preferred，loadSkillsWithEmbedded 也强制内置胜出！
	if err := mgr.SetPreferred(ws, "browser-agent", wsPath); !errors.Is(err, ErrInvalidPreference) {
		t.Fatalf("SetPreferred must reject overriding builtin skill, got %v", err)
	}
	directRes := loadSkillsWithEmbedded(
		[]SkillSource{
			{Dir: filepath.Join(ws, ".plume", "skills"), Scope: SkillScopeWorkspace, Origin: SkillOriginPlume},
			{Dir: filepath.Join(builtinRoot, "skills"), Scope: SkillScopePlugin, Origin: SkillOriginPlugin, Plugin: &PluginBundle{ID: "plume.core", Root: builtinRoot, Builtin: true}, ReadOnly: true},
		},
		LoadOptions{Preferred: map[string]string{"browser-agent": wsPath}},
		nil,
	)
	if len(directRes.Skills) != 1 || !directRes.Skills[0].Builtin || len(directRes.Conflicts) != 0 {
		t.Fatalf("loadSkillsWithEmbedded must force builtin winner even if preferred set and builtin listed later: %+v", directRes)
	}

	// 4. 超大 SKILL.md 记入 SkillProblemUnreadable 而非无上限读入内存。
	foundOversizeDiag := false
	for _, d := range res.Diagnostics {
		if filepath.Clean(d.Path) == filepath.Clean(hugeSkillPath) && d.Problem == SkillProblemUnreadable {
			foundOversizeDiag = true
		}
	}
	if !foundOversizeDiag {
		t.Fatalf("expected SkillProblemUnreadable diagnostic for oversized SKILL.md, got %+v", res.Diagnostics)
	}
}

func TestWorkspaceAncestorSymlinkBlockedAcrossSkills(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}
	root := t.TempDir()
	appData := filepath.Join(root, "plume-data")
	emptyClaude := filepath.Join(root, "empty-claude")
	emptyHome := filepath.Join(root, "empty-home")
	ws := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "outside")

	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideSkillMD := writeSkill(t, filepath.Join(outside, "skills"), "escaped-skill",
		"---\ndescription: "+validSkillDesc+"\n---\nOUTSIDE_SECRET_SKILL")

	// 将工作区下 .plume / .claude / .agents 全部软链到工作区外 outside 目录。
	for _, dirName := range []string{".plume", ".claude", ".agents"} {
		if err := os.Symlink(outside, filepath.Join(ws, dirName)); err != nil {
			t.Fatal(err)
		}
	}

	// SkillManager.List 与直接调用 loadSkillsWithEmbedded 必须拦截 .plume / .claude / .agents 祖先软链逃逸。
	var skillTrashed []string
	skillMgr := NewSkillManager(appData)
	skillMgr.ClaudeHome = emptyClaude
	skillMgr.HomeDir = emptyHome
	skillMgr.AllowSymlinks = false
	skillMgr.Trash = func(p string) error {
		skillTrashed = append(skillTrashed, p)
		return os.RemoveAll(p)
	}

	skillRes, err := skillMgr.List(ws)
	if err != nil {
		t.Fatalf("SkillManager.List failed: %v", err)
	}
	for _, s := range skillRes.Skills {
		if s.Name == "escaped-skill" || !s.ReadOnly {
			t.Fatalf("SkillManager.List must not load skills via symlinked .plume/.claude/.agents, got %+v", skillRes.Skills)
		}
	}
	for _, originDir := range []string{".plume", ".claude", ".agents"} {
		wantSrc := filepath.Join(ws, originDir, "skills")
		foundDiag := false
		for _, d := range skillRes.Diagnostics {
			if filepath.Clean(d.Path) == filepath.Clean(wantSrc) && d.Problem == SkillProblemSymlink {
				foundDiag = true
				break
			}
		}
		if !foundDiag {
			t.Fatalf("expected SkillProblemSymlink diagnostic for %s, got %+v", wantSrc, skillRes.Diagnostics)
		}
	}

	// 直接构造 SkillSource（不填 BaseDir）调用 loadSkillsWithEmbedded 同样必须拦截祖先段软链。
	directSources := []SkillSource{
		{Dir: filepath.Join(ws, ".plume", "skills"), Scope: SkillScopeWorkspace, Origin: SkillOriginPlume},
		{Dir: filepath.Join(ws, ".claude", "skills"), Scope: SkillScopeWorkspace, Origin: SkillOriginClaude},
		{Dir: filepath.Join(ws, ".agents", "skills"), Scope: SkillScopeWorkspace, Origin: SkillOriginAgents},
	}
	directRes := loadSkillsWithEmbedded(directSources, LoadOptions{AllowSymlinks: false}, nil)
	if len(directRes.Skills) != 0 || len(directRes.Diagnostics) != 3 {
		t.Fatalf("direct loadSkillsWithEmbedded must reject all 3 symlink-ancestor workspace sources, got skills=%+v diags=%+v", directRes.Skills, directRes.Diagnostics)
	}

	// 4. SkillManager.DeleteSkill 必须拒绝删除经软链祖先指向的外部技能目录。
	for _, originDir := range []string{".plume", ".claude", ".agents"} {
		escapedSkillPath := filepath.Join(ws, originDir, "skills", "escaped-skill", "SKILL.md")
		if err := skillMgr.DeleteSkill(ws, escapedSkillPath); err == nil {
			t.Fatalf("DeleteSkill must reject skill behind symlinked %s ancestor", originDir)
		}
	}
	if len(skillTrashed) != 0 {
		t.Fatalf("Skill Trash must not be called for symlink-ancestor escape, got %v", skillTrashed)
	}
	if _, err := os.Stat(outsideSkillMD); err != nil {
		t.Fatalf("outside skill file must remain intact, err=%v", err)
	}
}
