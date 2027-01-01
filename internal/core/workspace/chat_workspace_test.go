package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestValidateChatWorkspaceRootSecurityBoundaries(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "plume-data")
	validRoot := filepath.Join(base, "workspaces")

	got, err := ValidateChatWorkspaceRoot(validRoot, dataDir)
	if err != nil {
		t.Fatalf("合法工作区根目录应通过校验：%v", err)
	}
	if !SameFilePath(got, Canonical(validRoot)) {
		t.Fatalf("规范化路径不符：got=%q want=%q", got, Canonical(validRoot))
	}

	home, _ := os.UserHomeDir()
	rootPath := "/"
	if runtime.GOOS == "windows" {
		rootPath = `C:\`
	}
	rejected := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"relative", "relative/dir"},
		{"fs-root", rootPath},
		{"home-itself", home},
		{"data-dir-itself", dataDir},
		{"inside-data-dir", filepath.Join(dataDir, "workspaces")},
		{"parent-of-data-dir", base},
		{"ssh-secret", filepath.Join(home, ".ssh", "ws")},
	}
	for _, tc := range rejected {
		if tc.raw == "" && tc.name == "home-itself" {
			continue
		}
		if _, err := ValidateChatWorkspaceRoot(tc.raw, dataDir); err == nil {
			t.Fatalf("用例 %s (%q) 应被拒绝，却通过了校验", tc.name, tc.raw)
		}
	}
}

func TestChatWorkspaceLazyCreationAndMaterialization(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "workspaces")
	dataDir := filepath.Join(base, "data")

	// 1. 惰性路径计算绝不提前在磁盘创建目录。
	dir, err := ChatWorkspaceDir(root, dataDir, "sess-alpha-01")
	if err != nil {
		t.Fatalf("ChatWorkspaceDir 失败：%v", err)
	}
	if _, statErr := os.Stat(dir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("惰性计算路径不应提前创建磁盘目录，statErr=%v", statErr)
	}
	if !IsChatWorkspacePath(root, dataDir, dir) {
		t.Fatalf("IsChatWorkspacePath 应识别 %q", dir)
	}
	if info := InspectChatWorkspace(dir); info.Exists || info.FileCount != 0 {
		t.Fatalf("未物化目录 Inspect 应为空：%+v", info)
	}

	// 2. 长 UUID / 不同后缀会话 ID 稳定且零碰撞。
	longA, err := ChatWorkspaceDir(root, dataDir, "550e8400-e29b-41d4-a716-446655440001")
	if err != nil {
		t.Fatal(err)
	}
	longB, err := ChatWorkspaceDir(root, dataDir, "550e8400-e29b-41d4-a716-446655440002")
	if err != nil {
		t.Fatal(err)
	}
	if longA == longB {
		t.Fatalf("不同长会话 ID 不得碰撞：%q", longA)
	}

	// 3. EnsureScopeWorkspace 按需物化并放行写入，且普通项目 Scope 不误创建。
	scope := Scope{
		CWD:               dir,
		DataDir:           dataDir,
		ChatWorkspace:     true,
		ChatWorkspaceRoot: root,
	}
	if err := EnsureScopeWorkspace(scope); err != nil {
		t.Fatalf("EnsureScopeWorkspace 失败：%v", err)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Fatalf("物化后应存在目录：%v", err)
	}
	missingProj := filepath.Join(base, "missing-project")
	if err := EnsureScopeWorkspace(Scope{CWD: missingProj, DataDir: dataDir, ChatWorkspace: false}); err != nil {
		t.Fatalf("普通项目 Scope 不应报错：%v", err)
	}
	if _, err := os.Stat(missingProj); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("普通项目 Scope 不应凭空创建不存在的目录")
	}

	// 4. 写文件后 Inspect、Migrate、Remove 全链路闭环。
	scriptPath := filepath.Join(dir, "fibonacci.py")
	if err := os.WriteFile(scriptPath, []byte("print(55)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info := InspectChatWorkspace(dir)
	if !info.Exists || info.FileCount != 1 || info.TotalBytes != 10 {
		t.Fatalf("InspectChatWorkspace 异常：%+v", info)
	}

	dstProj := filepath.Join(base, "promoted-project")
	copied, err := MigrateChatWorkspaceFiles(dir, dstProj)
	if err != nil || copied != 1 {
		t.Fatalf("MigrateChatWorkspaceFiles 失败：copied=%d err=%v", copied, err)
	}
	raw, err := os.ReadFile(filepath.Join(dstProj, "fibonacci.py"))
	if err != nil || string(raw) != "print(55)\n" {
		t.Fatalf("迁移后文件内容不符：%q err=%v", string(raw), err)
	}

	if err := RemoveChatWorkspace(root, dataDir, dir); err != nil {
		t.Fatalf("RemoveChatWorkspace 失败：%v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("删除后目录应不存在：%v", err)
	}
}

func TestChatWorkspaceRejectsSymlinkEscapeAndNonWorkspaceRemoval(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "workspaces")
	dataDir := filepath.Join(base, "data")
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	victimFile := filepath.Join(victim, "keep.txt")
	if err := os.WriteFile(victimFile, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 拒绝删除非聊天工作区目录。
	if err := RemoveChatWorkspace(root, dataDir, victim); err == nil {
		t.Fatal("RemoveChatWorkspace 必须拒绝删除工作区根外的普通目录")
	}

	// 2. 会话目录被篡改为指向外部目录的符号链接：Ensure 拒绝且 Remove 只删链接不穿透删除 victim。
	linkDir := filepath.Join(root, "chat-evil")
	if err := os.Symlink(victim, linkDir); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := EnsureChatWorkspacePath(linkDir, root, dataDir); err == nil {
		t.Fatal("符号链接伪造的会话目录应被 EnsureChatWorkspacePath 拒绝")
	}
	if err := RemoveChatWorkspace(root, dataDir, linkDir); err != nil {
		t.Fatalf("移除软链自身不应失败：%v", err)
	}
	if _, err := os.Stat(victimFile); err != nil {
		t.Fatalf("RemoveChatWorkspace 绝不可穿透软链删除外部文件：%v", err)
	}
}

func TestEmptyCWDRelativePathNeverResolvesToFilesystemRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix root check")
	}
	// 显式以 "/" 作为 cwd 时，CheckWrite 应拦住（落在根目录外且只读），
	// 而当进程 wd 为 "/" 且 scope.CWD == "" 时，ExpandPathPair 绝不能返回 "/fibonacci.py"。
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if chErr := os.Chdir("/"); chErr == nil {
		defer func() { _ = os.Chdir(origWD) }()
		pair, ok := ExpandPathPair("", "fibonacci.py")
		if ok || strings.HasPrefix(pair.Canon, "/fibonacci.py") || strings.HasPrefix(pair.Lexical, "/fibonacci.py") {
			t.Fatalf("进程 wd 为 / 且 cwd 为空时绝不能解析为 /fibonacci.py：pair=%+v ok=%v", pair, ok)
		}
		dec := CheckWrite(Scope{}, "fibonacci.py")
		if dec.Verdict == VerdictAllow || !dec.MustAskHuman {
			t.Fatalf("空 CWD 在根目录写相对路径应被拦截：%+v", dec)
		}
	}
}

func TestChatWorkspaceCacheAndFastPathZeroDiskStatUnderConcurrency(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "workspaces")
	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "chat-sess-fast-01")
	nonTarget := filepath.Join(base, "other-project", "chat-sess-fast-01")
	notChatDir := filepath.Join(root, "plain-dir")

	// 1. 冷缓存下高频调用 IsChatWorkspacePathFast：必须 100% 命中纯词法路径，严格 0 次磁盘解析/Canonical 未命中。
	invalidateChatWorkspaceCache()
	resetChatWorkspaceCacheStats()
	for i := 0; i < 1000; i++ {
		if !IsChatWorkspacePathFast(root, dataDir, target) {
			t.Fatalf("IsChatWorkspacePathFast 应识别自定义根下散聊目录：%q", target)
		}
		if IsChatWorkspacePathFast(root, dataDir, nonTarget) {
			t.Fatalf("IsChatWorkspacePathFast 不应误判其他目录下的 chat-*：%q", nonTarget)
		}
		if IsChatWorkspacePathFast(root, dataDir, notChatDir) {
			t.Fatalf("IsChatWorkspacePathFast 不应误判非 chat- 前缀目录：%q", notChatDir)
		}
	}
	if runtime.GOOS == "darwin" {
		// 验证 macOS /var <-> /private/var 词法等价（0 lstat）。
		varTarget := target
		if strings.HasPrefix(varTarget, "/private/var/") {
			varTarget = "/var/" + varTarget[len("/private/var/"):]
		} else if strings.HasPrefix(varTarget, "/var/") {
			varTarget = "/private/var/" + varTarget[len("/var/"):]
		}
		if !IsChatWorkspacePathFast(root, dataDir, varTarget) {
			t.Fatalf("macOS /var <-> /private/var 词法等价应命中：%q vs root=%q", varTarget, root)
		}
	}
	rootMisses, parentMisses := chatWorkspaceCacheMissCounts()
	if rootMisses != 0 || parentMisses != 0 {
		t.Fatalf("UI 热路径 IsChatWorkspacePathFast 必须 0 磁盘 lstat/解析未命中：rootMisses=%d parentMisses=%d", rootMisses, parentMisses)
	}

	// 2. 8 协程并发 × 500 轮高频调用 ResolveChatWorkspaceRoot 与 IsChatWorkspacePath：命中 TTL 有界缓存且零竞态。
	invalidateChatWorkspaceCache()
	resetChatWorkspaceCacheStats()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				if resolved := ResolveChatWorkspaceRoot(root, dataDir); resolved == "" {
					t.Errorf("ResolveChatWorkspaceRoot 返回空")
					return
				}
				if !IsChatWorkspacePath(root, dataDir, target) {
					t.Errorf("IsChatWorkspacePath 并发判定失败：%q", target)
					return
				}
				if IsChatWorkspacePath(root, dataDir, nonTarget) {
					t.Errorf("IsChatWorkspacePath 并发误判非工作区：%q", nonTarget)
					return
				}
			}
		}()
	}
	wg.Wait()
	// 并发冷启动允许少量首批竞争填表，但绝不应随 4000 次调用线性爆炸。
	rootMisses, parentMisses = chatWorkspaceCacheMissCounts()
	if rootMisses > 16 || parentMisses > 16 {
		t.Fatalf("并发 4000 次调用应命中缓存而非反复 lstat：rootMisses=%d parentMisses=%d", rootMisses, parentMisses)
	}

	// 稳态再调用 500 次必须严格 0 新增未命中。
	resetChatWorkspaceCacheStats()
	for i := 0; i < 500; i++ {
		_ = ResolveChatWorkspaceRoot(root, dataDir)
		if !IsChatWorkspacePath(root, dataDir, target) {
			t.Fatalf("稳态缓存命中判定失败")
		}
		if IsChatWorkspacePath(root, dataDir, nonTarget) {
			t.Fatalf("稳态缓存误判非工作区")
		}
	}
	rootMisses, parentMisses = chatWorkspaceCacheMissCounts()
	if rootMisses != 0 || parentMisses != 0 {
		t.Fatalf("稳态高频调用必须 0 缓存未命中：rootMisses=%d parentMisses=%d", rootMisses, parentMisses)
	}
}
