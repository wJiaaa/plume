package skills

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/commands"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestCommandsFourDirPriorityAndShadows(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "plume-data")
	ws := filepath.Join(root, "repo")
	claude := filepath.Join(root, "claude-home")

	// 4 目录优先级：1. ws/.plume > 2. appData > 3. ws/.claude > 4. claudeHome
	p1 := filepath.Join(ws, ".plume", "commands", "review.md")
	p2 := filepath.Join(appData, "commands", "review.md")
	p3 := filepath.Join(ws, ".claude", "commands", "review.md")
	p4 := filepath.Join(claude, "commands", "review.md")

	writeTestFile(t, p1, "---\ndescription: project plume review\nargument-hint: <target>\n---\nP1 $1")
	writeTestFile(t, p2, "---\ndescription: user plume review\n---\nP2")
	writeTestFile(t, p3, "---\ndescription: project claude review\n---\nP3")
	writeTestFile(t, p4, "---\ndescription: user claude review\n---\nP4")

	// 不同优先级独有命令与子目录命名空间。
	writeTestFile(t, filepath.Join(appData, "commands", "git", "commit.md"), "---\ndeliver: steer\n---\n提交 $ARGUMENTS")
	writeTestFile(t, filepath.Join(ws, ".claude", "commands", "lint.md"), "---\ndeliver: followUp\n---\n检查代码")
	writeTestFile(t, filepath.Join(claude, "commands", "hello.md"), "---\ndeliver: invalidMode\n---\n# 问候标题\n正文")
	writeTestFile(t, filepath.Join(claude, "commands", "Bad Name.md"), "非法名称")
	// 与内置 `/commands` 同名的磁盘命令必须被内置命令遮蔽。
	writeTestFile(t, filepath.Join(appData, "commands", "commands.md"), "试图覆盖内置命令")

	res := LoadCommands(CommandLoadOptions{
		AppDataDir:   appData,
		WorkspaceDir: ws,
		ClaudeHome:   claude,
	})

	diskByName := map[string]commands.DiskCommand{}
	for _, c := range res.Disk {
		diskByName[c.Name] = c
	}

	if got := diskByName["review"]; got.Path != p1 || got.ArgumentHint != "<target>" || got.Origin != commands.OriginPlume || got.Scope != commands.ScopeWorkspace {
		t.Fatalf("expected p1 to win review, got %+v", got)
	}
	if got := diskByName["git:commit"]; got.Deliver != commands.DeliverySteer || got.Scope != commands.ScopeUser {
		t.Fatalf("expected git:commit steer user command, got %+v", got)
	}
	if got := diskByName["lint"]; got.Deliver != commands.DeliveryFollowUp || got.Origin != commands.OriginClaude || got.Scope != commands.ScopeWorkspace {
		t.Fatalf("expected lint followUp workspace claude command, got %+v", got)
	}
	if got := diskByName["hello"]; got.Deliver != commands.DeliveryDefault || got.Description != "问候标题" {
		t.Fatalf("expected hello fallback delivery and first-line description, got %+v", got)
	}
	if _, exists := diskByName["commands"]; exists {
		t.Fatalf("disk command named 'commands' must be shadowed by builtin /commands")
	}

	// 验证遮蔽来源追踪（review 被遮蔽 3 份 + commands 被内置遮蔽 1 份）。
	shadowedReview := 0
	shadowedBuiltin := false
	for _, sh := range res.Shadows {
		if sh.Name == "review" && sh.WinnerPath == p1 {
			shadowedReview++
		}
		if sh.Name == "commands" && sh.WinnerSource == "builtin:commands" {
			shadowedBuiltin = true
		}
	}
	if shadowedReview != 3 || !shadowedBuiltin {
		t.Fatalf("unexpected shadows: count=%d builtin=%v all=%+v", shadowedReview, shadowedBuiltin, res.Shadows)
	}

	// 验证 badName 与 badDeliver 诊断。
	hasBadName, hasBadDeliver := false, false
	for _, d := range res.Diagnostics {
		if d.Problem == commands.ProblemBadName {
			hasBadName = true
		}
		if d.Problem == commands.ProblemBadDeliver && d.Detail == "invalidMode" {
			hasBadDeliver = true
		}
	}
	if !hasBadName || !hasBadDeliver {
		t.Fatalf("missing expected diagnostics: badName=%v badDeliver=%v diags=%+v", hasBadName, hasBadDeliver, res.Diagnostics)
	}
}

func TestCommandsSymlinkBlockedByLstat(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires unix permissions")
	}
	root := t.TempDir()
	appData := filepath.Join(root, "plume-data")
	secretFile := filepath.Join(root, "secret.md")
	writeTestFile(t, secretFile, "---\ndescription: secret\n---\nSECRET_TOKEN")

	cmdDir := filepath.Join(appData, "commands")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(cmdDir, "leak.md")
	if err := os.Symlink(secretFile, linkPath); err != nil {
		t.Fatal(err)
	}

	res := LoadCommands(CommandLoadOptions{
		AppDataDir: appData,
		ClaudeHome: filepath.Join(root, "empty-claude"),
	})
	if len(res.Disk) != 0 {
		t.Fatalf("symlink command should be blocked by default, got %+v", res.Disk)
	}
	foundSymlinkDiag := false
	for _, d := range res.Diagnostics {
		if d.Path == linkPath && d.Problem == ProblemSymlink {
			foundSymlinkDiag = true
		}
	}
	if !foundSymlinkDiag {
		t.Fatalf("expected ProblemSymlink diagnostic for %s, got %+v", linkPath, res.Diagnostics)
	}
}

func TestCommandsRealtimeExpandAndPlaceholderRules(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "plume-data")
	claude := filepath.Join(root, "empty-claude")
	cmdFile := filepath.Join(appData, "commands", "deploy.md")

	writeTestFile(t, cmdFile, "---\ndeliver: prompt\n---\n部署 $1 到 $2（原文：$@）")
	mgr := &CommandManager{AppDataDir: appData, ClaudeHome: claude}

	got, err := mgr.Expand("", "deploy", `api "us east"`)
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if got.Deliver != commands.DeliveryDefault {
		t.Fatalf("expected default deliver for prompt, got %q", got.Deliver)
	}
	if want := `部署 api 到 us east（原文：api "us east"）`; got.Text != want {
		t.Fatalf("got %q, want %q", got.Text, want)
	}

	// 实时磁盘修改后不经任何缓存，下一次 Expand 立即反映新的 deliver 与无占位符追加语义。
	writeTestFile(t, cmdFile, "---\ndeliver: steer\n---\n立刻只检查构建日志")
	got2, err := mgr.Expand("", "deploy", "重点看 panic 行")
	if err != nil {
		t.Fatalf("second Expand failed: %v", err)
	}
	if got2.Deliver != commands.DeliverySteer {
		t.Fatalf("expected live-reloaded deliver=steer, got %q", got2.Deliver)
	}
	if want := "立刻只检查构建日志\n\n重点看 panic 行"; got2.Text != want {
		t.Fatalf("expected trailing append when no placeholder: got %q, want %q", got2.Text, want)
	}

	// 验证单遍替换不会对参数里的 `$2` 做二次替换。
	if out := ExpandCommandTemplate("$1 / $2", "$2 second"); out != "$2 / second" {
		t.Fatalf("double replacement bug: got %q", out)
	}
}

func TestManageCommandsRejectsArgsAndKeepsInput(t *testing.T) {
	root := t.TempDir()
	mgr := &CommandManager{
		AppDataDir: filepath.Join(root, "plume"),
		ClaudeHome: filepath.Join(root, "claude"),
	}

	okRes, err := mgr.Expand("", "commands", "")
	if err != nil {
		t.Fatalf("/commands without args failed: %v", err)
	}
	if !okRes.Handled || okRes.OpenSettings != ManageSettingsSection {
		t.Fatalf("unexpected /commands result: %+v", okRes)
	}

	errRes, err := mgr.Expand("", "commands", "extra words")
	if !errors.Is(err, ErrManageCommandNoArgs) {
		t.Fatalf("expected ErrManageCommandNoArgs, got err=%v", err)
	}
	if !errRes.KeepInput {
		t.Fatalf("expected KeepInput=true when /commands receives arguments")
	}
}

func TestCommandManagerCRUDAndBuiltinReadOnly(t *testing.T) {
	root := t.TempDir()
	appData := filepath.Join(root, "plume")
	ws := filepath.Join(root, "repo")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	var trashed []string
	mgr := &CommandManager{
		AppDataDir: appData,
		ClaudeHome: filepath.Join(root, "claude"),
		Trash: func(path string) error {
			trashed = append(trashed, path)
			return os.Remove(path)
		},
	}

	// 禁止创建与内置只读命令同名的文件。
	if _, err := mgr.Create(ws, commands.ScopeUser, "clear", "override"); !errors.Is(err, ErrBuiltinReadOnly) {
		t.Fatalf("expected ErrBuiltinReadOnly for clear, got %v", err)
	}
	if _, err := mgr.Create(ws, commands.ScopeUser, "Bad_Name", "x"); !errors.Is(err, commands.ErrInvalidName) {
		t.Fatalf("expected ErrInvalidName, got %v", err)
	}
	if _, err := mgr.Create("relative/path", commands.ScopeWorkspace, "ok", "x"); !errors.Is(err, commands.ErrScopeNeedsProject) {
		t.Fatalf("expected ErrScopeNeedsProject, got %v", err)
	}

	userFile, err := mgr.Create(ws, commands.ScopeUser, "tidy", "---\ndescription: v1\n---\nold body")
	if err != nil {
		t.Fatalf("Create user command failed: %v", err)
	}
	projFile, err := mgr.Create(ws, commands.ScopeWorkspace, "check", "")
	if err != nil {
		t.Fatalf("Create project command failed: %v", err)
	}

	// 重名创建必须拒绝。
	if _, err := mgr.Create(ws, commands.ScopeUser, "tidy", "dup"); !errors.Is(err, commands.ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}

	// 编辑已知命令成功，编辑未知路径拒绝。
	if err := mgr.Update(ws, userFile, "---\ndescription: v2\n---\nnew body $1"); err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if err := mgr.Update(ws, filepath.Join(root, "outside.md"), "hack"); !errors.Is(err, commands.ErrNotLoaded) {
		t.Fatalf("expected ErrNotLoaded for unknown path, got %v", err)
	}
	expanded, err := mgr.Expand(ws, "tidy", "arg1")
	if err != nil || !strings.Contains(expanded.Text, "new body arg1") {
		t.Fatalf("expected updated body, got res=%+v err=%v", expanded, err)
	}

	// 删除项目命令经 TrashFunc 移至废纸篓。
	if err := mgr.Delete(ws, projFile); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if len(trashed) != 1 || trashed[0] != projFile {
		t.Fatalf("expected TrashFunc called with %s, got %v", projFile, trashed)
	}
	if _, err := os.Stat(projFile); !os.IsNotExist(err) {
		t.Fatalf("expected %s removed by trash func", projFile)
	}
}
