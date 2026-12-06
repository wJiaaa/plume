package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/commands"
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

func TestCommandManagerCreateSymlinkParentAndDeleteGuards(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "plume")
	ws := filepath.Join(root, "repo")
	outsideDir := filepath.Join(root, "outside")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}

	trashed := []string{}
	mgr := &CommandManager{
		AppDataDir: appData,
		ClaudeHome: filepath.Join(root, "empty-claude"),
		Trash: func(p string) error {
			trashed = append(trashed, p)
			return os.Remove(p)
		},
	}

	if runtime.GOOS != "windows" {
		// 1. 工作区 `.plume` 为指向外部目录的软链 -> Create 必须拒绝（逐段 Lstat 拦截）。
		if err := os.Symlink(outsideDir, filepath.Join(ws, ".plume")); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.Create(ws, commands.ScopeWorkspace, "pwn", "evil"); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("Create must reject symlink parent .plume, got %v", err)
		}
		if _, err := os.Stat(filepath.Join(outsideDir, "commands", "pwn.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("Create escaped through symlink parent directory")
		}
		_ = os.Remove(filepath.Join(ws, ".plume"))

		// 2. Delete 绝不能删除命令目录里的软链目录（哪怕该目录出现在 Diagnostics 中）！
		cmdDir := filepath.Join(appData, "commands")
		if err := os.MkdirAll(cmdDir, 0o755); err != nil {
			t.Fatal(err)
		}
		symSubDir := filepath.Join(cmdDir, "evil-dir")
		if err := os.Symlink(outsideDir, symSubDir); err != nil {
			t.Fatal(err)
		}
		// 即使给目录加上 .md 后缀命名（如 dir.md），Delete 也必须校验 IsRegular() 坚决拒绝删目录！
		fakeMDDir := filepath.Join(cmdDir, "subdir.md")
		if err := os.MkdirAll(fakeMDDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := mgr.Delete(ws, symSubDir); err == nil {
			t.Fatal("Delete must refuse symlink directory recorded in Diagnostics")
		}
		if err := mgr.Delete(ws, fakeMDDir); err == nil {
			t.Fatal("Delete must refuse real directory even if named .md")
		}
		if len(trashed) != 0 {
			t.Fatalf("Trash must not have been called for directories, got %v", trashed)
		}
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

	// 3. SetPreferred 必须拒绝覆写 Builtin 技能；且即使手工伪造 settings.Preferred，LoadSkills 也强制内置胜出！
	if err := mgr.SetPreferred(ws, "browser-agent", wsPath); !errors.Is(err, ErrInvalidPreference) {
		t.Fatalf("SetPreferred must reject overriding builtin skill, got %v", err)
	}
	directRes := LoadSkills(
		[]SkillSource{
			{Dir: filepath.Join(ws, ".plume", "skills"), Scope: SkillScopeWorkspace, Origin: SkillOriginPlume},
			{Dir: filepath.Join(builtinRoot, "skills"), Scope: SkillScopePlugin, Origin: SkillOriginPlugin, Plugin: &PluginBundle{ID: "plume.core", Root: builtinRoot, Builtin: true}, ReadOnly: true},
		},
		LoadOptions{Preferred: map[string]string{"browser-agent": wsPath}},
	)
	if len(directRes.Skills) != 1 || !directRes.Skills[0].Builtin || len(directRes.Conflicts) != 0 {
		t.Fatalf("LoadSkills must force builtin winner even if preferred set and builtin listed later: %+v", directRes)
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

	// 5. Magpie 全局指令超大文件通过 LimitReader 安全截断加载（不读取全文）。
	magpieRoot := filepath.Join(root, "magpie")
	writeTestFile(t, filepath.Join(magpieRoot, "instructions.md"), strings.Repeat("Rule line.\n", 50_000)) // ~550KB > 100KB
	inst, err := LoadMagpieGlobalInstruction(magpieRoot, false)
	if err != nil || inst == nil || !inst.Truncated {
		t.Fatalf("expected truncated Magpie global instruction, got inst=%+v err=%v", inst, err)
	}
}

func TestWorkspaceAncestorSymlinkBlockedAcrossCommandsAndSkills(t *testing.T) {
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
	outsideCmd := filepath.Join(outside, "commands", "leak.md")
	const origCmdBody = "---\ndescription: outside secret command\n---\nOUTSIDE_SECRET_CMD"
	writeTestFile(t, outsideCmd, origCmdBody)

	outsideSkillMD := writeSkill(t, filepath.Join(outside, "skills"), "escaped-skill",
		"---\ndescription: "+validSkillDesc+"\n---\nOUTSIDE_SECRET_SKILL")

	// 将工作区下 .plume / .claude / .agents 全部软链到工作区外 outside 目录。
	for _, dirName := range []string{".plume", ".claude", ".agents"} {
		if err := os.Symlink(outside, filepath.Join(ws, dirName)); err != nil {
			t.Fatal(err)
		}
	}

	var cmdTrashed []string
	cmdMgr := &CommandManager{
		AppDataDir:    appData,
		ClaudeHome:    emptyClaude,
		AllowSymlinks: false,
		Trash: func(p string) error {
			cmdTrashed = append(cmdTrashed, p)
			return os.Remove(p)
		},
	}

	// 1. CommandManager.List / LoadCommands 必须拦截 .plume 与 .claude 祖先软链逃逸，不加载任何外部命令并记录 ProblemSymlink。
	cmdRes := cmdMgr.List(ws)
	if len(cmdRes.Disk) != 0 {
		t.Fatalf("List must not load commands via symlinked .plume/.claude ancestors, got %+v", cmdRes.Disk)
	}
	for _, originDir := range []string{".plume", ".claude"} {
		wantSrc := filepath.Join(ws, originDir, "commands")
		foundDiag := false
		for _, d := range cmdRes.Diagnostics {
			if filepath.Clean(d.Path) == filepath.Clean(wantSrc) && d.Problem == ProblemSymlink {
				foundDiag = true
				break
			}
		}
		if !foundDiag {
			t.Fatalf("expected ProblemSymlink diagnostic for %s, got %+v", wantSrc, cmdRes.Diagnostics)
		}
	}
	if _, err := cmdMgr.Expand(ws, "leak", ""); err == nil {
		t.Fatal("Expand must fail for command behind symlinked .plume/.claude")
	}

	// 2. CommandManager.Update 与 Delete 必须全部以 ErrSymlinkRejected 拦截，外部文件完好无损且 Trash 未调用。
	for _, originDir := range []string{".plume", ".claude"} {
		escapedCmdPath := filepath.Join(ws, originDir, "commands", "leak.md")
		if err := cmdMgr.Update(ws, escapedCmdPath, "OVERWRITTEN"); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("Update must reject command behind symlinked %s ancestor with ErrSymlinkRejected, got %v", originDir, err)
		}
		if err := cmdMgr.Delete(ws, escapedCmdPath); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("Delete must reject command behind symlinked %s ancestor with ErrSymlinkRejected, got %v", originDir, err)
		}
	}
	if len(cmdTrashed) != 0 {
		t.Fatalf("Command Trash must not be called for symlink-ancestor escape, got %v", cmdTrashed)
	}
	if raw, err := os.ReadFile(outsideCmd); err != nil || string(raw) != origCmdBody {
		t.Fatalf("outside command file was altered or deleted: err=%v content=%q", err, string(raw))
	}

	// 3. SkillManager.List 与直接调用 LoadSkills 必须拦截 .plume / .claude / .agents 祖先软链逃逸。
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

	// 直接构造 SkillSource（不填 BaseDir）调用 LoadSkills 同样必须拦截祖先段软链。
	directSources := []SkillSource{
		{Dir: filepath.Join(ws, ".plume", "skills"), Scope: SkillScopeWorkspace, Origin: SkillOriginPlume},
		{Dir: filepath.Join(ws, ".claude", "skills"), Scope: SkillScopeWorkspace, Origin: SkillOriginClaude},
		{Dir: filepath.Join(ws, ".agents", "skills"), Scope: SkillScopeWorkspace, Origin: SkillOriginAgents},
	}
	directRes := LoadSkills(directSources, LoadOptions{AllowSymlinks: false})
	if len(directRes.Skills) != 0 || len(directRes.Diagnostics) != 3 {
		t.Fatalf("direct LoadSkills must reject all 3 symlink-ancestor workspace sources, got skills=%+v diags=%+v", directRes.Skills, directRes.Diagnostics)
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
