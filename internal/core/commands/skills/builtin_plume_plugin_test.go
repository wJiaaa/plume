package skills

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinPlumePluginColdStartDiscoveryAndExpansion(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "empty-data")
	ws := filepath.Join(root, "empty-ws")

	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = filepath.Join(root, "empty-claude")
	mgr.HomeDir = filepath.Join(root, "empty-home")
	mgr.Trash = func(string) error {
		t.Fatal("Trash must not be invoked for read-only builtin skill")
		return nil
	}

	res, err := mgr.List(ws)
	if err != nil {
		t.Fatalf("List failed on empty dirs: %v", err)
	}
	if len(res.Diagnostics) != 0 {
		t.Fatalf("builtin plume-plugin should produce zero diagnostics, got %+v", res.Diagnostics)
	}

	var found *Skill
	for i := range res.Skills {
		if res.Skills[i].Name == BuiltinPlumePluginName {
			found = &res.Skills[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected builtin %q in Skills, got %+v", BuiltinPlumePluginName, res.Skills)
	}
	if !found.Enabled || !found.ReadOnly || found.Builtin {
		t.Fatalf("unexpected builtin flags: enabled=%v readOnly=%v builtin=%v", found.Enabled, found.ReadOnly, found.Builtin)
	}
	if !IsBuiltinSkillPath(found.Path) {
		t.Fatalf("expected IsBuiltinSkillPath(%q) == true", found.Path)
	}

	inVisible := false
	for _, v := range res.Visible {
		if v.Name == BuiltinPlumePluginName {
			inVisible = true
			break
		}
	}
	if !inVisible {
		t.Fatalf("expected %q to be visible by default in empty dirs", BuiltinPlumePluginName)
	}

	enabled, err := mgr.EnabledFor(ws)
	if err != nil {
		t.Fatalf("EnabledFor failed: %v", err)
	}
	exp, err := ExpandDollarInvocation(enabled, BuiltinPlumePluginName, "创建一个待办清单插件")
	if err != nil {
		t.Fatalf("ExpandDollarInvocation($plume-plugin) failed: %v", err)
	}
	if exp.DisplayText != "$plume-plugin 创建一个待办清单插件" || !strings.Contains(exp.Text, "Use the `plume-plugin` skill.") {
		t.Fatalf("unexpected dollar expansion: %+v", exp)
	}

	hits := NewSearchIndex(enabled).Search("plume-plugin", 5)
	if len(hits) == 0 || hits[0].InsertText != "$plume-plugin" {
		t.Fatalf("expected SearchIndex to hit $plume-plugin, got %+v", hits)
	}

	engine := NewSkillToolEngine()
	execRes := engine.Execute("sess-cold", enabled, BuiltinPlumePluginName, "")
	if execRes.IsError || !execRes.Instructions || !strings.Contains(execRes.Output, `<skill name="plume-plugin"`) {
		t.Fatalf("SkillToolEngine.Execute failed: %+v", execRes)
	}

	if err := mgr.DeleteSkill(ws, found.Path); !errors.Is(err, ErrSkillReadOnly) {
		t.Fatalf("DeleteSkill on builtin plume-plugin must return ErrSkillReadOnly, got %v", err)
	}
}

func TestBuiltinPlumePluginWorkspaceOverride(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "empty-data")
	ws := filepath.Join(root, "workspace")

	customPath := filepath.Join(ws, ".plume", "skills", BuiltinPlumePluginName, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(customPath), 0o755); err != nil {
		t.Fatal(err)
	}
	customDoc := "---\nname: plume-plugin\ndescription: Custom workspace override for plume-plugin skill covering team conventions.\n---\nWORKSPACE_CUSTOM_PLUME_PLUGIN"
	if err := os.WriteFile(customPath, []byte(customDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewSkillManager(appData)
	mgr.ClaudeHome = filepath.Join(root, "empty-claude")
	mgr.HomeDir = filepath.Join(root, "empty-home")

	res, err := mgr.List(ws)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}

	var winner *Skill
	for i := range res.Skills {
		if res.Skills[i].Name == BuiltinPlumePluginName {
			winner = &res.Skills[i]
			break
		}
	}
	if winner == nil {
		t.Fatalf("expected %q in loaded skills", BuiltinPlumePluginName)
	}
	if winner.Scope != SkillScopeWorkspace || filepath.Clean(winner.Path) != filepath.Clean(customPath) {
		t.Fatalf("expected workspace skill to override builtin, got scope=%s path=%s", winner.Scope, winner.Path)
	}
	if strings.TrimSpace(winner.Content) != "WORKSPACE_CUSTOM_PLUME_PLUGIN" {
		t.Fatalf("unexpected overridden content: %q", winner.Content)
	}

	foundConflict := false
	for _, grp := range res.Conflicts {
		if grp.Name != BuiltinPlumePluginName {
			continue
		}
		foundConflict = true
		if len(grp.Shadowed) != 1 || !IsBuiltinSkillPath(grp.Shadowed[0].Path) {
			t.Fatalf("expected builtin skill in ConflictGroup.Shadowed, got %+v", grp.Shadowed)
		}
	}
	if !foundConflict {
		t.Fatalf("expected ConflictGroup recording shadowed builtin skill, got %+v", res.Conflicts)
	}
}

func TestBuiltinPlumePluginContentV2OnlyAndReferenceRead(t *testing.T) {
	files, err := ListBuiltinSkillFiles(BuiltinPlumePluginName)
	if err != nil {
		t.Fatalf("ListBuiltinSkillFiles failed: %v", err)
	}
	if len(files) < 2 {
		t.Fatalf("expected SKILL.md and reference docs embedded, got %v", files)
	}

	skillRaw, err := ReadBuiltinSkillFile(BuiltinPlumePluginName, "SKILL.md")
	if err != nil {
		t.Fatalf("ReadBuiltinSkillFile(SKILL.md) failed: %v", err)
	}
	skillText := string(skillRaw)
	for _, want := range []string{
		`"native-bin"`,
		"pkg/pluginsdk",
		"plugintest",
		"window.plume",
		"~/.plume-mygo/bin/plume-plugin",
		"manifestVersion",
	} {
		if !strings.Contains(skillText, want) {
			t.Fatalf("builtin SKILL.md missing required v2 content %q", want)
		}
	}

	// 检查全部嵌入文档均无旧 ~/.plume/bin/plume-plugin、manifestVersion: 1 或已移除的 TS/Node SDK 残留。
	banned := []string{
		"~/.plume/bin/plume-plugin",
		"manifestVersion: 1",
		`"manifestVersion": 1`,
		"plume.plugin.manifest.v1",
		"@plumeai/plugin-sdk",
		"ts-sdk.md",
	}
	for _, rel := range files {
		raw, rErr := ReadBuiltinSkillFile(BuiltinPlumePluginName, rel)
		if rErr != nil {
			t.Fatalf("ReadBuiltinSkillFile(%q) failed: %v", rel, rErr)
		}
		text := string(raw)
		for _, legacy := range banned {
			if strings.Contains(text, legacy) {
				t.Fatalf("embedded file %q contains forbidden legacy marker %q", rel, legacy)
			}
		}
	}

	// 拒绝路径穿越、绝对路径与反斜杠。
	for _, bad := range []string{"", "../SKILL.md", "/etc/passwd", `references\go-sdk.md`, "references/../SKILL.md"} {
		if _, err := ReadBuiltinSkillFile(BuiltinPlumePluginName, bad); err == nil {
			t.Fatalf("ReadBuiltinSkillFile must reject invalid path %q", bad)
		}
	}
	if _, err := ReadBuiltinSkillFile("unknown-skill", "SKILL.md"); !errors.Is(err, ErrSkillNotFound) {
		t.Fatalf("ReadBuiltinSkillFile must reject unknown skill with ErrSkillNotFound, got %v", err)
	}
}
