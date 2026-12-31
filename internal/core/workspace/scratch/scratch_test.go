package scratch

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestManagerSubdirsAndFileNaming(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(dataDir)
	const sid = "sess-alpha"

	// 1. 惰性计算 SessionDir 不应提前创建目录。
	sdir, err := mgr.SessionDir(sid)
	if err != nil {
		t.Fatalf("SessionDir 失败：%v", err)
	}
	if _, err := os.Stat(sdir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("惰性阶段不应创建会话目录，err=%v", err)
	}

	// 2. 非白名单子目录必须拒绝。
	if _, err := mgr.EnsureSubdir(sid, "review"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("非白名单子目录应返回 ErrInvalidPath，got=%v", err)
	}
	if _, err := mgr.EnsureSubdir(sid, "mcp-results"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("不存在的 mcp-results 子目录应返回 ErrInvalidPath，got=%v", err)
	}

	// 3. tool-output/<uuid>.log 独占创建与权限校验。
	logPath, f, err := mgr.CreateToolOutputLog(sid)
	if err != nil {
		t.Fatalf("CreateToolOutputLog 失败：%v", err)
	}
	if _, err := f.WriteString("stdout line 1\n"); err != nil {
		_ = f.Close()
		t.Fatalf("写入 log 失败：%v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("关闭 log 失败：%v", err)
	}
	uuidLogRe := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.log$`)
	if !uuidLogRe.MatchString(filepath.Base(logPath)) {
		t.Fatalf("tool-output 文件名不符合 <uuid>.log：%s", filepath.Base(logPath))
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(logPath); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("tool-output 日志权限应为 0600，got=%o err=%v", info.Mode().Perm(), err)
		}
		if info, err := os.Stat(filepath.Dir(logPath)); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("tool-output 目录权限应为 0700，got=%o err=%v", info.Mode().Perm(), err)
		}
	}

	// 4. plans/plan-YYYYMMDD-HHMMSS.md 命名对齐。
	ts := time.Date(2026, 12, 3, 14, 5, 9, 0, time.UTC)
	planPath, err := mgr.PlanPath(sid, ts)
	if err != nil {
		t.Fatalf("PlanPath 失败：%v", err)
	}
	if filepath.Base(planPath) != "plan-20261203-140509.md" || filepath.Base(filepath.Dir(planPath)) != SubdirPlans {
		t.Fatalf("PlanPath 命名不符：%s", planPath)
	}

	// 5. mcp-images/<sha1>.<ext> 内容寻址与扩展名安全拦截。
	imgData := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	imgPath, err := mgr.SaveMCPImage(sid, ".PNG", imgData)
	if err != nil {
		t.Fatalf("SaveMCPImage 失败：%v", err)
	}
	wantSHA1 := sha1.Sum(imgData)
	wantImgName := hex.EncodeToString(wantSHA1[:]) + ".png"
	if filepath.Base(imgPath) != wantImgName {
		t.Fatalf("SaveMCPImage 文件名不符：want=%s got=%s", wantImgName, filepath.Base(imgPath))
	}
	if _, err := mgr.SaveMCPImage(sid, "../evil", imgData); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("非法图片扩展名必须拒绝，got=%v", err)
	}
}

func TestArtifactStoreDeterministicIDDedupAndEviction(t *testing.T) {
	mgr := NewManager(t.TempDir())
	store := mgr.Artifacts()
	const sidA = "sess-a"
	const sidB = "sess-b"

	// 1. 精确校验 ID 算法：a + sha256(tool + "\x00" + content)[:12]
	meta, err := store.Keep(sidA, "bash", "hello world\n你好")
	if err != nil {
		t.Fatalf("Keep 失败：%v", err)
	}
	sum := sha256.Sum256([]byte("bash\x00hello world\n你好"))
	wantID := "a" + hex.EncodeToString(sum[:])[:12]
	if meta.ID != wantID {
		t.Fatalf("ArtifactID 不一致：want=%s got=%s", wantID, meta.ID)
	}
	if !IsValidArtifactID(meta.ID) {
		t.Fatalf("生成的 ID 未通过正则：%s", meta.ID)
	}
	if meta.Characters != 14 {
		t.Fatalf("rune 字符数统计错误：want=14 got=%d", meta.Characters)
	}

	// 校验落盘 JSON 字段结构严格为 {tool, characters, at}（无 id 冗余字段）。
	spillDir, err := mgr.ResolveSafePath(sidA, SubdirSpill)
	if err != nil {
		t.Fatalf("ResolveSafePath 失败：%v", err)
	}
	rawJSON, err := os.ReadFile(filepath.Join(spillDir, meta.ID+".json"))
	if err != nil {
		t.Fatalf("读取元数据 JSON 失败：%v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(rawJSON, &fields); err != nil {
		t.Fatalf("反序列化 JSON 失败：%v", err)
	}
	if len(fields) != 3 || fields["tool"] != "bash" {
		t.Fatalf("落盘 JSON 字段与旧版契约不符：%s", string(rawJSON))
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(spillDir); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("spill/ 目录权限应为 0700，got=%o err=%v", info.Mode().Perm(), err)
		}
		if info, err := os.Stat(filepath.Join(spillDir, meta.ID+".txt")); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("spill/*.txt 权限应为 0600，got=%o err=%v", info.Mode().Perm(), err)
		}
	}

	// 2. 跨会话隔离与非法 ID 拦截。
	if _, err := store.Get(sidB, meta.ID); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("跨会话读取应返回 ErrArtifactNotFound，got=%v", err)
	}
	for _, bad := range []string{"", "a123", "A" + meta.ID[1:], "../" + meta.ID, "b" + meta.ID[1:]} {
		if _, err := store.Get(sidA, bad); !errors.Is(err, ErrInvalidArtifactID) {
			t.Fatalf("非法 ID %q 应返回 ErrInvalidArtifactID，got=%v", bad, err)
		}
	}

	// 3. 写入 35 份产物并显式赋予递增 mtime，确认淘汰最旧 5 份且保留 30 份。
	// 同时把最早的第 0 份重存一次，验证其因 mtime 刷新而幸存、改为淘汰第 1..5 份。
	baseTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ids := make([]string, 35)
	for i := 0; i < 35; i++ {
		m, err := store.Keep(sidB, "read", fmt.Sprintf("payload-%02d", i))
		if err != nil {
			t.Fatalf("Keep[%d] 失败：%v", i, err)
		}
		ids[i] = m.ID
		// 显式写入顺序 mtime，确保淘汰顺序确定且不依赖 sleep。
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		spillB, _ := mgr.ResolveSafePath(sidB, SubdirSpill)
		_ = os.Chtimes(filepath.Join(spillB, m.ID+".txt"), ts, ts)
		// 在写入第 10 份后重存第 0 份，使第 0 份拿到当前最新 mtime 而免于淘汰。
		if i == 10 {
			if _, err := store.Keep(sidB, "read", "payload-00"); err != nil {
				t.Fatalf("重存 payload-00 失败：%v", err)
			}
			recent := baseTime.Add(100 * time.Hour)
			_ = os.Chtimes(filepath.Join(spillB, ids[0]+".txt"), recent, recent)
		}
	}

	list, err := store.List(sidB)
	if err != nil {
		t.Fatalf("List 失败：%v", err)
	}
	if len(list) != MaxArtifacts {
		t.Fatalf("淘汰后应恰好保留 %d 份，got=%d", MaxArtifacts, len(list))
	}
	if _, err := store.Get(sidB, ids[0]); err != nil {
		t.Fatalf("刷新 mtime 后的 payload-00 应幸存，err=%v", err)
	}
	spillB, _ := mgr.ResolveSafePath(sidB, SubdirSpill)
	for i := 1; i <= 5; i++ {
		if _, err := store.Get(sidB, ids[i]); !errors.Is(err, ErrArtifactNotFound) {
			t.Fatalf("过旧产物 payload-%02d 应已淘汰，got=%v", i, err)
		}
		if _, err := os.Stat(filepath.Join(spillB, ids[i]+".json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("过旧产物的元数据 .json 也应一并删除，id=%s err=%v", ids[i], err)
		}
	}
}

func TestResolveSafePathBlocksTraversalAndSymlinks(t *testing.T) {
	dataDir := t.TempDir()
	outside := t.TempDir()
	mgr := NewManager(dataDir)
	const sid = "sess-sec"

	// 非法 sessionID 拦截。
	for _, badSID := range []string{"", ".", "..", "a/b", `a\b`, "a:b", "bad\x00id"} {
		if _, err := mgr.SessionDir(badSID); !errors.Is(err, ErrInvalidSessionID) {
			t.Fatalf("非法 sessionID %q 应返回 ErrInvalidSessionID，got=%v", badSID, err)
		}
	}

	// 相对穿越、绝对路径、Windows 盘符与指向根目录自身拦截。
	for _, badRel := range []string{"", "   ", ".", "..", "../other/x", "sub/../../x", "/etc/passwd", `C:\Windows\win.ini`, "a\x00b"} {
		if _, err := mgr.ResolveSafePath(sid, badRel); err == nil {
			t.Fatalf("危险路径 %q 必须被拒绝", badRel)
		}
	}

	// 正常子路径放行。
	okPath, err := mgr.ResolveSafePath(sid, "notes/todo.md")
	if err != nil {
		t.Fatalf("合法路径被误拒：%v", err)
	}
	if !strings.HasSuffix(filepath.ToSlash(okPath), "/scratch/sess-sec/notes/todo.md") {
		t.Fatalf("返回路径不符合预期：%s", okPath)
	}

	if runtime.GOOS == "windows" {
		return
	}

	sdir, err := mgr.EnsureSessionDir(sid)
	if err != nil {
		t.Fatalf("EnsureSessionDir 失败：%v", err)
	}

	// 1. 指向外部已存在目录的软链拦截。
	linkDir := filepath.Join(sdir, "escape-dir")
	if err := os.Symlink(outside, linkDir); err != nil {
		t.Fatalf("创建软链失败：%v", err)
	}
	if _, err := mgr.ResolveSafePath(sid, "escape-dir/secret.txt"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("外部软链目录写入应返回 ErrPathEscape，got=%v", err)
	}
	// 2. symlink/../escape 拦截。
	if _, err := mgr.ResolveSafePath(sid, "escape-dir/../secret.txt"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("symlink/../escape 应返回 ErrPathEscape，got=%v", err)
	}
	// 3. 悬空软链拦截（目标尚不存在于外部目录）。
	dangling := filepath.Join(sdir, "dangling.txt")
	if err := os.Symlink(filepath.Join(outside, "future.txt"), dangling); err != nil {
		t.Fatalf("创建悬空软链失败：%v", err)
	}
	if _, err := mgr.ResolveSafePath(sid, "dangling.txt"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("悬空软链应返回 ErrPathEscape，got=%v", err)
	}
}

func TestLineageUndirectedConnectedComponentAndDisconnect(t *testing.T) {
	sessions := []SessionLink{
		{ID: "root"},
		{ID: "child-a", ParentID: "root"},
		{ID: "fork-b", ForkedFrom: "child-a"},
		{ID: "worker-c", SpawnedFrom: "root"},
		{ID: "orphan-other"},
	}

	got := LineageIDs(sessions, "fork-b")
	want := []string{"fork-b", "child-a", "root", "worker-c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("同脉连通分量不符：want=%v got=%v", want, got)
	}

	// 删除中间节点 root 后，worker-c 与 (child-a, fork-b) 必须断连！
	withoutRoot := []SessionLink{
		{ID: "child-a", ParentID: "root"},
		{ID: "fork-b", ForkedFrom: "child-a"},
		{ID: "worker-c", SpawnedFrom: "root"},
	}
	gotFork := LineageIDs(withoutRoot, "fork-b")
	if !reflect.DeepEqual(gotFork, []string{"fork-b", "child-a"}) {
		t.Fatalf("删除中间父节点后应断连：got=%v", gotFork)
	}
	gotWorker := LineageIDs(withoutRoot, "worker-c")
	if !reflect.DeepEqual(gotWorker, []string{"worker-c"}) {
		t.Fatalf("删除父节点后子代理应独立成脉：got=%v", gotWorker)
	}
}

func TestLineageCoversParentSessionIDAndSpawnedFromMetaDirs(t *testing.T) {
	mgr := NewManager(t.TempDir())
	sessions := []SessionLink{
		{ID: "root"},
		{ID: "child-true", ParentSessionID: "root"},
		{ID: "fork-from-child", ForkedFrom: "child-true"},
		{ID: "spawn-a", SpawnedFrom: "root"},
		{ID: "spawn-meta", SpawnedFrom: "root"},
		{ID: "spawn-meta-child", ParentSessionID: "spawn-meta"},
		{ID: "isolated"},
	}

	got := LineageIDs(sessions, "spawn-meta-child")
	want := []string{"spawn-meta-child", "child-true", "fork-from-child", "root", "spawn-a", "spawn-meta"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("双向 BFS 应连通 ParentSessionID/ForkedFrom/SpawnedFrom：want=%v got=%v", want, got)
	}

	dirs, err := LineageDirs(mgr, sessions, "spawn-meta-child")
	if err != nil {
		t.Fatalf("LineageDirs 失败：%v", err)
	}
	if len(dirs) != len(want) {
		t.Fatalf("LineageDirs 数量不符：want=%d got=%d (%v)", len(want), len(dirs), dirs)
	}
	for i, id := range want {
		wantDir, err := mgr.SessionDir(id)
		if err != nil {
			t.Fatal(err)
		}
		if dirs[i] != wantDir {
			t.Fatalf("LineageDirs[%d] 不符：want=%q got=%q", i, wantDir, dirs[i])
		}
	}

	// 删除中间根会话后，spawn-meta 与其子会话保持连通，但与原树其余分支断开。
	withoutRoot := sessions[1:]
	gotDisconnected := LineageIDs(withoutRoot, "spawn-meta-child")
	if !reflect.DeepEqual(gotDisconnected, []string{"spawn-meta-child", "spawn-meta"}) {
		t.Fatalf("删根后 spawn-meta 分支应仅保留自身连通子图：got=%v", gotDisconnected)
	}
}

func TestForgetSessionAndPruneOrphansSafeAgainstSymlinks(t *testing.T) {
	dataDir := t.TempDir()
	outside := t.TempDir()
	canary := filepath.Join(outside, "do-not-delete.txt")
	if err := os.WriteFile(canary, []byte("precious"), 0o600); err != nil {
		t.Fatalf("写入哨兵文件失败：%v", err)
	}

	mgr := NewManager(dataDir)
	if _, err := mgr.Artifacts().Keep("alive-1", "bash", "keep me"); err != nil {
		t.Fatalf("Keep alive-1 失败：%v", err)
	}
	if _, err := mgr.Artifacts().Keep("dead-1", "bash", "remove me"); err != nil {
		t.Fatalf("Keep dead-1 失败：%v", err)
	}
	if _, err := mgr.EnsureSessionDir("dead-2"); err != nil {
		t.Fatalf("EnsureSessionDir dead-2 失败：%v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(mgr.Root(), "evil-link")); err != nil {
			t.Fatalf("创建伪造软链目录失败：%v", err)
		}
	}

	// PruneOrphans 清理 dead-1、dead-2、evil-link，保留 alive-1，且绝不删除外部哨兵文件！
	removed, err := mgr.PruneOrphans(func(ids []string) (map[string]struct{}, error) {
		alive := map[string]struct{}{}
		for _, id := range ids {
			if id == "alive-1" {
				alive[id] = struct{}{}
			}
		}
		return alive, nil
	})
	if err != nil {
		t.Fatalf("PruneOrphans 失败：%v", err)
	}
	if len(removed) < 2 {
		t.Fatalf("应清理至少 2 个孤儿目录，got=%v", removed)
	}
	if _, err := mgr.Artifacts().List("alive-1"); err != nil {
		t.Fatalf("存活会话不应受影响：%v", err)
	}
	if _, err := os.Stat(filepath.Join(mgr.Root(), "dead-1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("孤儿 dead-1 应已移除，err=%v", err)
	}
	if _, err := os.Stat(canary); err != nil {
		t.Fatalf("绝对禁止沿软链删除外部文件：%v", err)
	}

	// ForgetSession 清理存活会话。
	if err := mgr.ForgetSession("alive-1"); err != nil {
		t.Fatalf("ForgetSession 失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(mgr.Root(), "alive-1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ForgetSession 后目录应已移除，err=%v", err)
	}
}

func TestScratchConcurrentAccessRace(t *testing.T) {
	mgr := NewManager(t.TempDir())
	store := mgr.Artifacts()
	const sid = "sess-race"

	var wg sync.WaitGroup
	errCh := make(chan error, 40)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 6; i++ {
				meta, err := store.Keep(sid, "bash", fmt.Sprintf("g-%d-item-%d", id, i))
				if err != nil {
					errCh <- err
					return
				}
				if _, err := store.Get(sid, meta.ID); err != nil && !errors.Is(err, ErrArtifactNotFound) {
					errCh <- err
					return
				}
				if _, err := store.List(sid); err != nil {
					errCh <- err
					return
				}
				if _, err := mgr.SaveMCPImage(sid, "png", []byte(fmt.Sprintf("img-%d", i))); err != nil {
					errCh <- err
					return
				}
				_, f, err := mgr.CreateToolOutputLog(sid)
				if err != nil {
					errCh <- err
					return
				}
				_ = f.Close()
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发操作出现错误：%v", err)
	}
	list, err := store.List(sid)
	if err != nil {
		t.Fatalf("并发后 List 失败：%v", err)
	}
	if len(list) > MaxArtifacts {
		t.Fatalf("并发写入后产物数量超过上限 %d：got=%d", MaxArtifacts, len(list))
	}
}

func TestForgetSessionAndArtifactForgetNeverDeleteThroughSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink 行为回归测试")
	}
	dataDir := t.TempDir()
	outside := t.TempDir()
	outsideSpill := filepath.Join(outside, SubdirSpill)
	if err := os.MkdirAll(outsideSpill, 0o700); err != nil {
		t.Fatalf("创建外部 spill 目录失败：%v", err)
	}
	precious := filepath.Join(outsideSpill, "precious.txt")
	if err := os.WriteFile(precious, []byte("do-not-touch"), 0o600); err != nil {
		t.Fatalf("写入外部受保护文件失败：%v", err)
	}

	mgr := NewManager(dataDir)
	if err := os.MkdirAll(mgr.Root(), 0o700); err != nil {
		t.Fatalf("创建 scratch 根失败：%v", err)
	}
	evilLink := filepath.Join(mgr.Root(), "evil-sess")
	if err := os.Symlink(outside, evilLink); err != nil {
		t.Fatalf("创建会话符号链接失败：%v", err)
	}

	// 1. ArtifactStore.Forget 遇到软链会话目录必须直接拒绝，绝不删除外部 spill/precious.txt。
	if err := mgr.Artifacts().Forget("evil-sess"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("ArtifactStore.Forget 对软链会话应报 ErrPathEscape，got=%v", err)
	}
	if _, err := os.Stat(precious); err != nil {
		t.Fatalf("外部受保护文件被 ArtifactStore.Forget 误删：%v", err)
	}

	// 2. ForgetSession 仅移除符号链接自身，绝不调用 artifacts.Forget 穿透删除外部 spill/。
	if err := mgr.ForgetSession("evil-sess"); err != nil {
		t.Fatalf("ForgetSession 移除软链失败：%v", err)
	}
	if _, err := os.Lstat(evilLink); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("软链本身应被移除，err=%v", err)
	}
	if _, err := os.Stat(precious); err != nil {
		t.Fatalf("P0 回归：外部受保护文件被 ForgetSession 穿透误删：%v", err)
	}
}

func TestArtifactStoreKeepNeverEvictsFreshEntryOnSameMtime(t *testing.T) {
	mgr := NewManager(t.TempDir())
	store := &ArtifactStore{mgr: mgr, maxArtifacts: 3}
	const sid = "sess-same-mtime"

	// 写入 3 份高字典序 ID，并对齐到相同未来时间戳（模拟低精度 mtime 同毫秒写入）。
	future := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	spillDir, err := mgr.EnsureSubdir(sid, SubdirSpill)
	if err != nil {
		t.Fatalf("EnsureSubdir 失败：%v", err)
	}
	for i := 0; i < 3; i++ {
		m, err := store.Keep(sid, "bash", fmt.Sprintf("seed-item-%d", i))
		if err != nil {
			t.Fatalf("预置 Keep 失败：%v", err)
		}
		_ = os.Chtimes(filepath.Join(spillDir, m.ID+".txt"), future, future)
	}

	// 再写入一份产物，即便它的 mtime 比已有文件更早或相同且 ID 最小，也绝不可在当次 Keep 中被自己淘汰！
	fresh, err := store.Keep(sid, "bash", "brand-new-entry")
	if err != nil {
		t.Fatalf("新产物 Keep 失败：%v", err)
	}
	if _, err := store.Get(sid, fresh.ID); err != nil {
		t.Fatalf("刚写入的新产物被当场错误淘汰：%v", err)
	}
}

func TestValidateSessionIDBlocksWindowsReservedAndInvalidNames(t *testing.T) {
	mgr := NewManager(t.TempDir())
	for _, bad := range []string{"CON", "nul", "COM1", "lpt9.txt", "sess.", "sess ", "a<b", "a>b", "a|b", "a?b", "a*b", `a"b`} {
		if _, err := mgr.SessionDir(bad); !errors.Is(err, ErrInvalidSessionID) {
			t.Fatalf("非法/Windows 保留名 %q 应返回 ErrInvalidSessionID，got=%v", bad, err)
		}
	}
}

func TestPruneOrphansEmptyDirZeroQueriesAndConcurrentNewSessionPreserved(t *testing.T) {
	mgr := NewManager(t.TempDir())

	// 1. 根目录不存在或为空目录时必须零回调早退，不触发 DB 查询。
	calls := 0
	if _, err := mgr.PruneOrphans(func(_ []string) (map[string]struct{}, error) {
		calls++
		return nil, nil
	}); err != nil || calls != 0 {
		t.Fatalf("缺失根目录应零回调返回：calls=%d err=%v", calls, err)
	}
	if err := os.MkdirAll(mgr.Root(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.PruneOrphans(func(_ []string) (map[string]struct{}, error) {
		calls++
		return nil, nil
	}); err != nil || calls != 0 {
		t.Fatalf("空目录应零回调早退：calls=%d err=%v", calls, err)
	}

	// 2. TOCTOU 保护：在 filterAlive 查库期间并发新建的会话目录不在前期快照内，绝不可被误删。
	if _, err := mgr.EnsureSessionDir("alive-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.EnsureSessionDir("dead-1"); err != nil {
		t.Fatal(err)
	}
	removed, err := mgr.PruneOrphans(func(ids []string) (map[string]struct{}, error) {
		calls++
		if _, mkErr := mgr.EnsureSessionDir("concurrent-new"); mkErr != nil {
			return nil, mkErr
		}
		return map[string]struct{}{"alive-1": {}}, nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("PruneOrphans 失败：calls=%d err=%v", calls, err)
	}
	if !reflect.DeepEqual(removed, []string{"dead-1"}) {
		t.Fatalf("仅应清理快照内非存活目录 dead-1，got=%v", removed)
	}
	if _, err := os.Stat(filepath.Join(mgr.Root(), "concurrent-new")); err != nil {
		t.Fatalf("查库期间并发新建目录不得被误删：%v", err)
	}

	// 3. 查库回调失败时不得删除任何目录。
	wantErr := errors.New("db unavailable")
	if _, err := mgr.PruneOrphans(func(_ []string) (map[string]struct{}, error) {
		return nil, wantErr
	}); !errors.Is(err, wantErr) {
		t.Fatalf("应向上透传查库错误，got=%v", err)
	}
	if _, err := os.Stat(filepath.Join(mgr.Root(), "alive-1")); err != nil {
		t.Fatalf("查库失败后不得误删任何目录：%v", err)
	}
}
