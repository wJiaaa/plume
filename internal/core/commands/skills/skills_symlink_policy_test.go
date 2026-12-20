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

func TestSkillSymlinkPolicyAllowsUserReadOnlyWhileBlockingWorkspaceAndPlugin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}

	root := t.TempDir()
	appData := filepath.Join(root, "plume-data")
	ws := filepath.Join(root, "repo")
	claudeHome := filepath.Join(root, "claude-home")
	userHome := filepath.Join(root, "user-home")
	pluginRoot := filepath.Join(root, "plugins", "ext-kit")
	libraryDir := filepath.Join(root, "shared-library", "skills")
	outsideSecret := filepath.Join(root, "outside-secret.txt")

	writeTestFile(t, outsideSecret, "TOP_SECRET_OUTSIDE")

	// 外部共享技能库里的实体技能目录，供符号链接指向。
	libCheckDir := filepath.Join(libraryDir, "check")
	writeTestFile(t, filepath.Join(libCheckDir, "SKILL.md"),
		"---\ndescription: "+validSkillDesc+"\n---\nCheck skill body using ${CLAUDE_SKILL_DIR}/references/rule.md")
	writeTestFile(t, filepath.Join(libCheckDir, "references", "rule.md"), "rule-line-1\nrule-line-2")
	if err := os.Symlink(outsideSecret, filepath.Join(libCheckDir, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	libPersonalDir := filepath.Join(libraryDir, "personal-linked")
	writeTestFile(t, filepath.Join(libPersonalDir, "SKILL.md"),
		"---\ndescription: "+validSkillDesc+"\n---\nPersonal linked body")

	libAgentsDir := filepath.Join(libraryDir, "agents-linked")
	writeTestFile(t, filepath.Join(libAgentsDir, "SKILL.md"),
		"---\ndescription: "+validSkillDesc+"\n---\nAgents linked body")

	libWorkspaceDir := filepath.Join(libraryDir, "ws-linked")
	writeTestFile(t, filepath.Join(libWorkspaceDir, "SKILL.md"),
		"---\ndescription: "+validSkillDesc+"\n---\nWorkspace linked body")

	libPluginDir := filepath.Join(libraryDir, "plugin-linked")
	writeTestFile(t, filepath.Join(libPluginDir, "SKILL.md"),
		"---\ndescription: "+validSkillDesc+"\n---\nPlugin linked body")

	// 1. 用户级 ~/.claude/skills：符号链接目录 + 普通实体目录 + 断链 + 指向普通文件的符号链接 + 符号链接 SKILL.md。
	claudeSkillsDir := filepath.Join(claudeHome, "skills")
	if err := os.MkdirAll(claudeSkillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(libCheckDir, filepath.Join(claudeSkillsDir, "check")); err != nil {
		t.Fatal(err)
	}
	regularClaudeSkillMD := writeSkill(t, claudeSkillsDir, "mux0-team",
		"---\ndescription: "+validSkillDesc+"\n---\nRegular local claude skill")
	if err := os.Symlink(filepath.Join(root, "does-not-exist"), filepath.Join(claudeSkillsDir, "stale-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(claudeSkillsDir, "link-to-file")); err != nil {
		t.Fatal(err)
	}
	symFileSkillDir := filepath.Join(claudeSkillsDir, "symlink-md-only")
	if err := os.MkdirAll(symFileSkillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	symSkillMDPath := filepath.Join(symFileSkillDir, "SKILL.md")
	if err := os.Symlink(outsideSecret, symSkillMDPath); err != nil {
		t.Fatal(err)
	}

	// 2. 用户级 <appData>/skills 与 ~/.agents/skills 的一级符号链接。
	personalSkillsDir := filepath.Join(appData, "skills")
	if err := os.MkdirAll(personalSkillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(libPersonalDir, filepath.Join(personalSkillsDir, "personal-linked")); err != nil {
		t.Fatal(err)
	}
	agentsSkillsDir := filepath.Join(userHome, ".agents", "skills")
	if err := os.MkdirAll(agentsSkillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(libAgentsDir, filepath.Join(agentsSkillsDir, "agents-linked")); err != nil {
		t.Fatal(err)
	}

	// 3. 工作区与插件目录的一级符号链接（必须继续拒绝）。
	wsSkillsDir := filepath.Join(ws, ".plume", "skills")
	if err := os.MkdirAll(wsSkillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wsLinkedDir := filepath.Join(wsSkillsDir, "ws-linked")
	if err := os.Symlink(libWorkspaceDir, wsLinkedDir); err != nil {
		t.Fatal(err)
	}
	pluginSkillsDir := filepath.Join(pluginRoot, "skills")
	if err := os.MkdirAll(pluginSkillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pluginLinkedDir := filepath.Join(pluginSkillsDir, "plugin-linked")
	if err := os.Symlink(libPluginDir, pluginLinkedDir); err != nil {
		t.Fatal(err)
	}

	var trashed []string
	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = claudeHome
	mgr.HomeDir = userHome
	mgr.PluginsFn = func() []PluginBundle {
		return []PluginBundle{{ID: "ext-kit", Label: "外部插件", Root: pluginRoot}}
	}
	mgr.Trash = func(p string) error {
		trashed = append(trashed, p)
		return os.RemoveAll(p)
	}

	res, err := mgr.List(ws)
	if err != nil {
		t.Fatalf("SkillManager.List failed: %v", err)
	}

	byName := make(map[string]Skill, len(res.Skills))
	for _, s := range res.Skills {
		byName[s.Name] = s
	}

	// 用户级的一级目录符号链接必须成功加载且标记为 ReadOnly。
	for _, wantName := range []string{"check", "personal-linked", "agents-linked"} {
		sk, ok := byName[wantName]
		if !ok {
			t.Fatalf("expected symlinked skill %q to load, got skills=%+v diags=%+v", wantName, res.Skills, res.Diagnostics)
		}
		if !sk.ReadOnly {
			t.Fatalf("symlinked skill %q must be marked ReadOnly", wantName)
		}
	}

	// 同目录普通实体技能保持可编辑/可删除，且混合合集不误标为只读。
	regularSkill, ok := byName["mux0-team"]
	if !ok || regularSkill.ReadOnly {
		t.Fatalf("regular sibling skill mux0-team must load as non-ReadOnly, got ok=%v skill=%+v", ok, regularSkill)
	}
	foundClaudeCol := false
	for _, col := range res.Collections {
		if col.Root == filepath.Clean(claudeSkillsDir) {
			foundClaudeCol = true
			if col.ReadOnly {
				t.Fatalf("mixed user collection containing regular skill must not be marked ReadOnly: %+v", col)
			}
		}
	}
	if !foundClaudeCol {
		t.Fatalf("expected collection summary for %s, got %+v", claudeSkillsDir, res.Collections)
	}

	// 工作区和插件目录的一级符号链接，以及符号链接 SKILL.md 文件必须继续拒绝。
	for _, blockedName := range []string{"ws-linked", "plugin-linked", "symlink-md-only"} {
		if _, exists := byName[blockedName]; exists {
			t.Fatalf("blocked symlink skill %q must not load", blockedName)
		}
	}
	diagByPath := make(map[string]SkillProblem, len(res.Diagnostics))
	for _, d := range res.Diagnostics {
		diagByPath[filepath.Clean(d.Path)] = d.Problem
	}
	for _, wantBlocked := range []string{wsLinkedDir, pluginLinkedDir, symSkillMDPath} {
		if got := diagByPath[filepath.Clean(wantBlocked)]; got != SkillProblemSymlink {
			t.Fatalf("expected SkillProblemSymlink for %s, got %q (all=%+v)", wantBlocked, got, res.Diagnostics)
		}
	}
	for _, mustNotDiag := range []string{
		filepath.Join(claudeSkillsDir, "check"),
		filepath.Join(claudeSkillsDir, "stale-link"),
		filepath.Join(claudeSkillsDir, "link-to-file"),
		filepath.Join(personalSkillsDir, "personal-linked"),
		filepath.Join(agentsSkillsDir, "agents-linked"),
	} {
		if got, exists := diagByPath[filepath.Clean(mustNotDiag)]; exists {
			t.Fatalf("unexpected diagnostic %q for %s", got, mustNotDiag)
		}
	}

	// 符号链接技能支持正常启停开关，但禁止 DeleteSkill 误删真实目标目录。
	checkSkillPath := byName["check"].Path
	if err := mgr.SetEnabled(ws, []string{checkSkillPath}, false); err != nil {
		t.Fatalf("SetEnabled(false) for symlinked skill failed: %v", err)
	}
	if err := mgr.SetEnabled(ws, []string{checkSkillPath}, true); err != nil {
		t.Fatalf("SetEnabled(true) for symlinked skill failed: %v", err)
	}
	if err := mgr.DeleteSkill(ws, checkSkillPath); !errors.Is(err, ErrSkillReadOnly) {
		t.Fatalf("DeleteSkill on symlinked user skill must return ErrSkillReadOnly, got %v", err)
	}
	if len(trashed) != 0 {
		t.Fatalf("Trash must not be called for symlinked skill, got %v", trashed)
	}
	if _, err := os.Stat(filepath.Join(libCheckDir, "SKILL.md")); err != nil {
		t.Fatalf("library target skill must remain intact: %v", err)
	}

	// 同目录普通实体技能仍允许删除。
	if err := mgr.DeleteSkill(ws, regularClaudeSkillMD); err != nil {
		t.Fatalf("DeleteSkill on regular sibling skill failed: %v", err)
	}
	if len(trashed) != 1 || filepath.Clean(trashed[0]) != filepath.Clean(filepath.Dir(regularClaudeSkillMD)) {
		t.Fatalf("expected regular skill dir trashed, got %v", trashed)
	}

	// skill:// 资源协议可读取符号链接技能正文、目录与合法子文件，但必须继续拦截技能内部的逃逸符号链接。
	router := resources.NewRouter()
	if err := router.Register(NewResourceHandler(mgr, ws, nil)); err != nil {
		t.Fatalf("register skill resource handler failed: %v", err)
	}
	ctx := context.Background()
	scope := resources.Scope{SessionID: "sym-sess"}

	bodyRes, err := router.Resolve(ctx, "skill://check", scope)
	if err != nil || !strings.Contains(bodyRes.Content, "Check skill body") {
		t.Fatalf("Resolve skill://check failed: res=%+v err=%v", bodyRes, err)
	}
	dirRes, err := router.Resolve(ctx, "skill://check/", scope)
	if err != nil || !strings.Contains(dirRes.Content, "skill://check/references/") {
		t.Fatalf("Resolve skill://check/ failed: res=%+v err=%v", dirRes, err)
	}
	subRes, err := router.Resolve(ctx, "skill://check/references/rule.md:2-2", scope)
	if err != nil || subRes.Content != "rule-line-2" {
		t.Fatalf("Resolve skill://check/references/rule.md failed: res=%+v err=%v", subRes, err)
	}
	if _, err := router.Resolve(ctx, "skill://check/escape.txt", scope); err == nil {
		t.Fatal("Resolve must still block internal symlink escape inside symlinked skill directory")
	}
}

func TestPluginDataSkillsDirSupportsDirSymlinkReadOnlyAndDisablesCleanly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}
	root := t.TempDir()
	appData := filepath.Join(root, "plume-data")
	pluginRoot := filepath.Join(root, "plugins", "com.example.sync")
	extLib := filepath.Join(root, "external-lib", "synced-skill")
	writeTestFile(t, filepath.Join(extLib, "SKILL.md"),
		"---\ndescription: "+validSkillDesc+"\n---\nSynced skill body from external library")

	// 静态安装包内 <pluginRoot>/skills 仍禁止符号链接；但数据目录 <appData>/plugin-data/<id>/skills 允许目录级符号链接且强制 ReadOnly。
	pluginDataSkills := filepath.Join(appData, "plugin-data", "com.example.sync", "skills")
	if err := os.MkdirAll(pluginDataSkills, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(extLib, filepath.Join(pluginDataSkills, "synced-skill")); err != nil {
		t.Fatal(err)
	}

	enabled := true
	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = filepath.Join(root, "empty-claude")
	mgr.HomeDir = filepath.Join(root, "empty-home")
	mgr.PluginsFn = func() []PluginBundle {
		if !enabled {
			return nil
		}
		return []PluginBundle{{ID: "com.example.sync", Label: "Sync Plugin", Root: pluginRoot}}
	}
	mgr.Trash = func(string) error { return nil }

	res, err := mgr.List("")
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	var found *Skill
	for i := range res.Visible {
		if res.Visible[i].Name == "synced-skill" {
			found = &res.Visible[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected plugin-data symlink skill loaded, got visible=%+v diags=%+v", res.Visible, res.Diagnostics)
	}
	if found.Scope != SkillScopePlugin || !found.ReadOnly || found.Collection != "plugin:com.example.sync" {
		t.Fatalf("unexpected plugin-data skill metadata: %+v", *found)
	}
	if err := mgr.DeleteSkill("", found.Path); !errors.Is(err, ErrSkillReadOnly) {
		t.Fatalf("plugin-data skill must be read-only on delete, got %v", err)
	}

	// 停用插件后，来自 <appData>/plugin-data/<id>/skills 的技能立即消失，不污染个人目录。
	enabled = false
	resAfter, err := mgr.List("")
	if err != nil {
		t.Fatalf("List after disable failed: %v", err)
	}
	for _, sk := range resAfter.Visible {
		if sk.Name == "synced-skill" {
			t.Fatalf("disabled plugin's data skills must disappear, still found %+v", sk)
		}
	}
}

func TestSkillSymlinkPolicyAllowsSymlinkedUserSkillsRootAsReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}

	root := t.TempDir()
	appData := filepath.Join(root, "plume-data")
	claudeHome := filepath.Join(root, "claude-home")
	dotfilesSkills := filepath.Join(root, "dotfiles", "claude-skills")

	writeSkill(t, dotfilesSkills, "dot-skill", "---\ndescription: "+validSkillDesc+"\n---\nFrom dotfiles")
	if err := os.MkdirAll(claudeHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dotfilesSkills, filepath.Join(claudeHome, "skills")); err != nil {
		t.Fatal(err)
	}

	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = claudeHome
	mgr.HomeDir = filepath.Join(root, "empty-home")
	mgr.Trash = func(p string) error {
		return os.RemoveAll(p)
	}

	res, err := mgr.List("")
	if err != nil {
		t.Fatalf("SkillManager.List failed: %v", err)
	}
	var found *Skill
	for i := range res.Skills {
		if res.Skills[i].Name == "dot-skill" {
			found = &res.Skills[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected dot-skill via symlinked user skills root, got skills=%+v diags=%+v", res.Skills, res.Diagnostics)
	}
	if !found.ReadOnly {
		t.Fatalf("skill loaded through symlinked user skills root must be ReadOnly: %+v", *found)
	}
	if err := mgr.DeleteSkill("", found.Path); !errors.Is(err, ErrSkillReadOnly) {
		t.Fatalf("DeleteSkill via symlinked user skills root must return ErrSkillReadOnly, got %v", err)
	}
}
