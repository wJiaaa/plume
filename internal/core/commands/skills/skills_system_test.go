package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/workspace/resources"
)

const validSkillDesc = "Analyze PDF forms, extract structured tables, and fill fields reliably for user documents."

func writeSkill(t *testing.T, root, dirName, content string) string {
	t.Helper()
	p := filepath.Join(root, dirName, "SKILL.md")
	writeTestFile(t, p, content)
	return p
}

func TestSkillsSixTierDiscoveryConflictsAndPreferOverride(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "plume-data")
	ws := filepath.Join(root, "repo")
	claudeHome := filepath.Join(root, "claude-home")
	userHome := filepath.Join(root, "user-home")
	magpieDir := filepath.Join(appData, "magpie", "skills")
	extPluginRoot := filepath.Join(root, "plugins", "git-kit")
	builtinPluginRoot := filepath.Join(root, "builtin", "browser")

	// 6+ 级优先级依次布置同名技能 `deploy` 与各层独有技能。
	wsPlumePath := writeSkill(t, filepath.Join(ws, ".plume", "skills"), "deploy",
		"---\ndescription: "+validSkillDesc+"\n---\nFROM_WS_PLUME")
	wsClaudePath := writeSkill(t, filepath.Join(ws, ".claude", "skills"), "deploy",
		"---\ndescription: "+validSkillDesc+"\n---\nFROM_WS_CLAUDE")
	userPlumePath := writeSkill(t, filepath.Join(appData, "skills"), "deploy",
		"---\ndescription: "+validSkillDesc+"\n---\nFROM_USER_PLUME")
	userClaudePath := writeSkill(t, filepath.Join(claudeHome, "skills"), "deploy",
		"---\ndescription: "+validSkillDesc+"\n---\nFROM_USER_CLAUDE")
	magpiePath := writeSkill(t, magpieDir, "deploy",
		"---\ndescription: "+validSkillDesc+"\n---\nFROM_MAGPIE")
	pluginPath := writeSkill(t, filepath.Join(extPluginRoot, "skills"), "deploy",
		"---\ndescription: "+validSkillDesc+"\n---\nFROM_PLUGIN")

	// 独有技能：短描述 warning、超长拒绝、非法 YAML、manualOnly、内置常驻隐藏技能。
	writeSkill(t, filepath.Join(appData, "skills"), "short-one",
		"---\ndescription: 太短了\n---\n短描述正文")
	writeSkill(t, filepath.Join(appData, "skills"), "too-long",
		"---\ndescription: "+strings.Repeat("a", MaxSkillDescription+1)+"\n---\n超长")
	writeSkill(t, filepath.Join(appData, "skills"), "broken-yaml",
		"---\ndescription: [unclosed\n---\n坏YAML")
	writeSkill(t, filepath.Join(appData, "skills"), "manual-only",
		"---\ndescription: "+validSkillDesc+"\ndisable-model-invocation: true\n---\n仅手动")
	writeSkill(t, filepath.Join(builtinPluginRoot, "skills"), "browser-agent",
		"---\ndescription: "+validSkillDesc+"\n---\n内置浏览器技能")
	writeSkill(t, filepath.Join(extPluginRoot, "skills"), "git-helper",
		"---\ndescription: "+validSkillDesc+"\n---\n插件命令 ${CLAUDE_PLUGIN_ROOT}/bin/run 与 ${CLAUDE_SKILL_DIR}/guide.md")

	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = claudeHome
	mgr.HomeDir = userHome
	mgr.MagpieSkillDir = magpieDir
	mgr.PluginsFn = func() []PluginBundle {
		return []PluginBundle{
			{ID: "git-kit", Label: "Git 工具集", Description: "Git 技能合集", Root: extPluginRoot},
			{ID: "plume.browser", Label: "内置浏览器", Root: builtinPluginRoot, Builtin: true},
		}
	}

	res, err := mgr.List(ws)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}

	// 验证 deploy 默认由项目 .plume 胜出，且有 5 个被遮蔽候选。
	var deployConflict *ConflictGroup
	for i := range res.Conflicts {
		if res.Conflicts[i].Name == "deploy" {
			deployConflict = &res.Conflicts[i]
		}
	}
	if deployConflict == nil {
		t.Fatalf("expected conflict group for deploy")
	}
	if deployConflict.Winner.Path != wsPlumePath || len(deployConflict.Shadowed) != 5 {
		t.Fatalf("unexpected conflict winner=%s shadowed=%d", deployConflict.Winner.Path, len(deployConflict.Shadowed))
	}
	wantOrder := []string{wsClaudePath, userPlumePath, userClaudePath, magpiePath, pluginPath}
	for i, wp := range wantOrder {
		if deployConflict.Shadowed[i].Path != wp {
			t.Fatalf("shadowed[%d] = %s, want %s", i, deployConflict.Shadowed[i].Path, wp)
		}
	}

	// 对比两份同名技能 diff。
	diffLines, err := DiffSkillFiles(wsPlumePath, userPlumePath)
	if err != nil || len(diffLines) == 0 {
		t.Fatalf("DiffSkillFiles failed: err=%v lines=%d", err, len(diffLines))
	}

	// 「改用那个」覆写选择 Magpie 版本。
	if err := mgr.SetPreferred(ws, "deploy", magpiePath); err != nil {
		t.Fatalf("SetPreferred failed: %v", err)
	}
	res2, err := mgr.List(ws)
	if err != nil {
		t.Fatalf("List after SetPreferred failed: %v", err)
	}
	foundDeploy := false
	for _, s := range res2.Skills {
		if s.Name == "deploy" {
			foundDeploy = true
			if s.Path != magpiePath || s.Content != "FROM_MAGPIE" {
				t.Fatalf("expected preferred deploy from magpie, got %+v", s)
			}
		}
		if s.Name == "browser-agent" && !s.Builtin {
			t.Fatalf("browser-agent must be marked Builtin")
		}
	}
	if !foundDeploy {
		t.Fatalf("deploy skill missing after SetPreferred")
	}

	// 内置技能常驻隐藏（不在 Visible 中），但在 EnabledFor 中生效。
	for _, v := range res2.Visible {
		if v.Name == "browser-agent" {
			t.Fatalf("builtin skill browser-agent must be hidden from Visible list")
		}
	}
	enabled, err := mgr.EnabledFor(ws)
	if err != nil {
		t.Fatalf("EnabledFor failed: %v", err)
	}
	hasBuiltinEnabled := false
	for _, s := range enabled {
		if s.Name == "browser-agent" {
			hasBuiltinEnabled = true
		}
	}
	if !hasBuiltinEnabled {
		t.Fatalf("builtin skill must always be enabled")
	}

	// 核对诊断：shortDescription(warning=true), longDescription, invalidYaml。
	var gotShortWarn, gotLong, gotInvalid bool
	for _, d := range res.Diagnostics {
		switch d.Problem {
		case SkillProblemShortDescription:
			gotShortWarn = d.Warning && d.Detail == "3"
		case SkillProblemLongDescription:
			gotLong = true
		case SkillProblemInvalidYAML:
			gotInvalid = d.Detail != ""
		}
	}
	if !gotShortWarn || !gotLong || !gotInvalid {
		t.Fatalf("diagnostics mismatch: short=%v long=%v invalid=%v all=%+v", gotShortWarn, gotLong, gotInvalid, res.Diagnostics)
	}

	// 测试合集整组开关持久化。
	if err := mgr.SetCollectionEnabled(ws, "plugin:git-kit", false); err != nil {
		t.Fatalf("SetCollectionEnabled false failed: %v", err)
	}
	enabledAfterDisable, err := mgr.EnabledFor(ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range enabledAfterDisable {
		if s.Name == "git-helper" {
			t.Fatalf("git-helper should be disabled after disabling collection plugin:git-kit")
		}
	}
	if err := mgr.SetCollectionEnabled(ws, "plugin:git-kit", true); err != nil {
		t.Fatalf("SetCollectionEnabled true failed: %v", err)
	}
}

func TestSkillCatalogueToolDedupAndCompactionReload(t *testing.T) {
	// 无可用技能时必须同时隐藏目录与 `skill` 工具。
	emptyCtx := BuildTurnPromptContext(nil)
	if emptyCtx.ExposeTool || emptyCtx.Catalogue != "" {
		t.Fatalf("expected hidden catalogue and tool when no skills enabled, got %+v", emptyCtx)
	}

	pluginRoot := filepath.Join(t.TempDir(), "my-plugin")
	skillDir := filepath.Join(pluginRoot, "skills", "pdf")
	s := Skill{
		Name:        "pdf",
		Description: validSkillDesc,
		Content:     "Run ${CLAUDE_PLUGIN_ROOT}/bin/pdf and read ${CLAUDE_SKILL_DIR}/ref.md",
		Path:        filepath.Join(skillDir, "SKILL.md"),
		Dir:         skillDir,
		Scope:       SkillScopePlugin,
		Plugin:      &PluginBundle{ID: "my-plugin", Label: "PDF", Root: pluginRoot},
		Enabled:     true,
	}
	manual := Skill{
		Name:        "secret-flow",
		Description: validSkillDesc,
		Content:     "Manual steps",
		Path:        filepath.Join(t.TempDir(), "SKILL.md"),
		Dir:         t.TempDir(),
		ManualOnly:  true,
		Enabled:     true,
	}

	turnCtx := BuildTurnPromptContext([]Skill{s, manual})
	if !turnCtx.ExposeTool {
		t.Fatalf("expected ExposeTool=true")
	}
	if !strings.Contains(turnCtx.Catalogue, "<available_skills>") || !strings.Contains(turnCtx.Catalogue, "- pdf:") {
		t.Fatalf("catalogue missing pdf: %s", turnCtx.Catalogue)
	}
	if strings.Contains(turnCtx.Catalogue, "secret-flow") {
		t.Fatalf("manualOnly skill must not appear in catalogue: %s", turnCtx.Catalogue)
	}

	engine := NewSkillToolEngine()
	// 首次调用返回完整展开后的正文（含路径变量替换）。
	r1 := engine.Execute("sess-1", []Skill{s, manual}, "pdf", "page 1")
	if r1.IsError || r1.Duplicate || !r1.Instructions {
		t.Fatalf("unexpected first execute result: %+v", r1)
	}
	if !strings.Contains(r1.Output, pluginRoot+"/bin/pdf") && !strings.Contains(r1.Output, filepath.ToSlash(pluginRoot)) {
		t.Fatalf("expected CLAUDE_PLUGIN_ROOT expanded in output: %s", r1.Output)
	}
	if !strings.Contains(r1.Output, skillDir) {
		t.Fatalf("expected CLAUDE_SKILL_DIR expanded in output: %s", r1.Output)
	}

	// 同一会话第二次调用去重，仅返回精简提示并保留新 args。
	r2 := engine.Execute("sess-1", []Skill{s, manual}, "pdf", "page 2")
	if r2.IsError || !r2.Duplicate || !strings.Contains(r2.Output, "already loaded") || !strings.Contains(r2.Output, "page 2") {
		t.Fatalf("expected deduplicated response with extra args, got %+v", r2)
	}

	// 上下文压缩后通过 SyncFromHistory(空历史) 或 NotifyCompacted 允许重载完整正文。
	engine.SyncFromHistory("sess-1", []Skill{s}, nil)
	r3 := engine.Execute("sess-1", []Skill{s}, "pdf", "")
	if r3.IsError || r3.Duplicate || !strings.Contains(r3.Output, "<skill name=\"pdf\"") {
		t.Fatalf("expected full reload after compaction sync, got %+v", r3)
	}

	// NotifyCompacted 同样允许重载，并且多协程并发调用竞态安全。
	engine.NotifyCompacted("sess-1")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			_ = engine.Execute("sess-race", []Skill{s}, "pdf", "")
		}(i)
	}
	wg.Wait()
}

func TestSkillResourceHandlerAndBoundarySecurity(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "plume")
	ws := filepath.Join(root, "repo")
	outsideSecret := filepath.Join(root, "outside.txt")
	writeTestFile(t, outsideSecret, "TOP_SECRET")

	skillBase := filepath.Join(ws, ".plume", "skills", "pdf")
	writeTestFile(t, filepath.Join(skillBase, "SKILL.md"),
		"---\ndescription: "+validSkillDesc+"\n---\nUse ${CLAUDE_SKILL_DIR}/references/guide.md")
	writeTestFile(t, filepath.Join(skillBase, "references", "guide.md"), "Line1\nLine2\nLine3")
	writeSkill(t, filepath.Join(ws, ".plume", "skills"), "manual-one",
		"---\ndescription: "+validSkillDesc+"\ndisable-model-invocation: true\n---\nmanual")

	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideSecret, filepath.Join(skillBase, "escape.txt")); err != nil {
			t.Fatal(err)
		}
	}

	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = filepath.Join(root, "empty-claude")
	mgr.HomeDir = filepath.Join(root, "empty-home")

	router := resources.NewRouter()
	if err := router.Register(NewResourceHandler(mgr, ws, nil)); err != nil {
		t.Fatalf("register skill resource failed: %v", err)
	}
	ctx := context.Background()
	scope := resources.Scope{SessionID: "s1"}

	// skill:// 列举只含非 manualOnly 技能。
	listed, err := router.Resolve(ctx, "skill://", scope)
	if err != nil {
		t.Fatalf("list skill:// failed: %v", err)
	}
	if !strings.Contains(listed.Content, "skill://pdf") || strings.Contains(listed.Content, "manual-one") {
		t.Fatalf("unexpected listing: %s", listed.Content)
	}

	// skill://pdf 读展开后的正文。
	body, err := router.Resolve(ctx, "skill://pdf", scope)
	if err != nil || !strings.Contains(body.Content, filepath.Join(skillBase, "references/guide.md")) && !strings.Contains(body.Content, skillBase) {
		t.Fatalf("resolve skill://pdf failed: res=%+v err=%v", body, err)
	}

	// skill://pdf/ 列目录。
	dirList, err := router.Resolve(ctx, "skill://pdf/", scope)
	if err != nil || !strings.Contains(dirList.Content, "skill://pdf/references/") {
		t.Fatalf("resolve skill://pdf/ failed: res=%+v err=%v", dirList, err)
	}

	// skill://pdf/references/guide.md:2-3 行号切片。
	subFile, err := router.Resolve(ctx, "skill://pdf/references/guide.md:2-3", scope)
	if err != nil || subFile.Content != "Line2\nLine3" {
		t.Fatalf("resolve ranged subfile failed: res=%+v err=%v", subFile, err)
	}

	// 写操作必须拒绝。
	if err := router.Write(ctx, "skill://pdf/hack.txt", "evil", scope); !errors.Is(err, resources.ErrReadOnly) {
		t.Fatalf("expected ErrReadOnly on write, got %v", err)
	}

	// 路径穿越与软链逃逸必须拒绝。
	if _, err := router.Resolve(ctx, "skill://pdf/../../outside.txt", scope); err == nil {
		t.Fatalf("expected error on path traversal")
	}
	if runtime.GOOS != "windows" {
		if _, err := router.Resolve(ctx, "skill://pdf/escape.txt", scope); err == nil {
			t.Fatalf("expected error on symlink escape")
		}
	}
}

func TestSkillSearchMentionsDeleteAndMagpieReadOnly(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "plume")
	magpieRoot := filepath.Join(appData, "magpie")

	writeSkill(t, filepath.Join(appData, "skills"), "pdf-extract", "---\ndescription: "+validSkillDesc+"\n---\nbody")
	writeSkill(t, filepath.Join(magpieRoot, "skills"), "magpie-lint", "---\ndescription: "+validSkillDesc+"\n---\nmagpie body")
	// 超出 100KiB 的 Magpie 全局指令测试 UTF-8 截断。
	bigInst := strings.Repeat("中文规范。", 10_000) // ~150KB
	writeTestFile(t, filepath.Join(magpieRoot, "instructions.md"), bigInst)

	magpieRes, err := LoadMagpieResources(magpieRoot, false)
	if err != nil {
		t.Fatalf("LoadMagpieResources failed: %v", err)
	}
	if len(magpieRes.Skills) != 1 || !magpieRes.Skills[0].ReadOnly {
		t.Fatalf("expected 1 read-only magpie skill, got %+v", magpieRes.Skills)
	}
	if magpieRes.GlobalInstruction == nil || !magpieRes.GlobalInstruction.Truncated || !magpieRes.GlobalInstruction.ReadOnly {
		t.Fatalf("expected truncated read-only global instruction, got %+v", magpieRes.GlobalInstruction)
	}

	// 测试 `@` / `$` 搜索索引生成 `$名` 插入文本。
	idx := NewSearchIndex(append([]Skill{{Name: "code-review", Description: "review changes", Enabled: true}}, magpieRes.Skills...))
	hits := idx.Search("@ml", 10)
	if len(hits) != 1 || hits[0].InsertText != "$magpie-lint" {
		t.Fatalf("expected fuzzy subsequence hit $magpie-lint, got %+v", hits)
	}

	// 测试 `$技能名` 句中点名跳过代码块和行内代码。
	mentions := MentionedSkills("先用 $pdf-extract 和 `$ignored` 以及\n```\n$in-fence\n```\n再用 $PDF-EXTRACT。")
	if len(mentions) != 1 || mentions[0] != "pdf-extract" {
		t.Fatalf("unexpected mentions: %v", mentions)
	}
	exp, err := ExpandDollarInvocation([]Skill{{Name: "pdf-extract", Enabled: true}}, "pdf-extract", "第 2 页")
	if err != nil || exp.DisplayText != "$pdf-extract 第 2 页" || !strings.Contains(exp.Text, "Use the `pdf-extract` skill.") {
		t.Fatalf("unexpected dollar expand: %+v err=%v", exp, err)
	}

	// 测试删除技能经 TrashFunc，且 Magpie 技能禁止删除。
	var trashedDirs []string
	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = filepath.Join(root, "empty-claude")
	mgr.HomeDir = filepath.Join(root, "empty-home")
	mgr.MagpieSkillDir = filepath.Join(magpieRoot, "skills")
	mgr.Trash = func(p string) error {
		trashedDirs = append(trashedDirs, p)
		return os.RemoveAll(p)
	}

	magpieSkillMD := filepath.Join(magpieRoot, "skills", "magpie-lint", "SKILL.md")
	if err := mgr.DeleteSkill("", magpieSkillMD); !errors.Is(err, ErrSkillReadOnly) {
		t.Fatalf("expected ErrSkillReadOnly when deleting magpie skill, got %v", err)
	}
	userSkillMD := filepath.Join(appData, "skills", "pdf-extract", "SKILL.md")
	if err := mgr.DeleteSkill("", userSkillMD); err != nil {
		t.Fatalf("DeleteSkill user skill failed: %v", err)
	}
	if len(trashedDirs) != 1 || trashedDirs[0] != filepath.Dir(userSkillMD) {
		t.Fatalf("expected skill dir trashed, got %v", trashedDirs)
	}
}
