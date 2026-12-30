package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"plume/internal/infra/storage/jsonstore"
)

func TestAlwaysAllowStorePersistRevokeAndPermissions(t *testing.T) {
	dir := t.TempDir()
	s := NewAlwaysAllowStore(dir)

	g1 := AlwaysAllowGrant{Subject: "read:/tmp/docs"}
	g2 := AlwaysAllowGrant{Subject: "bash:git"}
	if err := s.Grant(g1); err != nil {
		t.Fatalf("Grant g1 失败：%v", err)
	}
	if err := s.Grant(g1); err != nil {
		t.Fatalf("重复 Grant 应去重且成功：%v", err)
	}
	if err := s.Grant(g2); err != nil {
		t.Fatalf("Grant g2 失败：%v", err)
	}
	if err := s.Grant(AlwaysAllowGrant{Subject: "   "}); err != nil {
		t.Fatalf("空白 subject 应安全忽略：%v", err)
	}

	if got := s.List(); len(got) != 2 {
		t.Fatalf("去重后应有 2 条授权，实际=%+v", got)
	}
	info, err := os.Stat(filepath.Join(dir, alwaysAllowFileName))
	if err != nil {
		t.Fatalf("落盘文件缺失：%v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("权限应为 0600，实际=%04o", info.Mode().Perm())
	}

	// 模拟重启重新加载。
	reloaded := NewAlwaysAllowStore(dir)
	if !reloaded.Has(g1) || !reloaded.Has(g2) {
		t.Fatalf("重启后应保留授权：%v", reloaded.List())
	}

	if err := reloaded.Revoke(g1); err != nil {
		t.Fatalf("Revoke 失败：%v", err)
	}
	if reloaded.Has(g1) || !reloaded.Has(g2) {
		t.Fatalf("单条撤销状态异常：%v", reloaded.List())
	}
	if err := reloaded.Clear(); err != nil {
		t.Fatalf("Clear 失败：%v", err)
	}
	if len(reloaded.List()) != 0 {
		t.Fatalf("清空后列表应为空：%v", reloaded.List())
	}
}

func TestAlwaysAllowRespectsMustAskHumanAndConcurrentRace(t *testing.T) {
	dir := t.TempDir()
	s := NewAlwaysAllowStore(dir)
	if err := s.Grant(AlwaysAllowGrant{Subject: "read:/secret"}); err != nil {
		t.Fatal(err)
	}

	asked := 0
	tc := &ToolContext{
		Permission:  PermissionAsk,
		alwaysStore: s,
		approver: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			asked++
			return ApprovalDecision{Verdict: VerdictDeny}, nil
		},
	}

	// AllowAlways=false 即使名单里有同 subject 也绝不能自动放行。
	dec, err := tc.Approve(context.Background(), ApprovalRequest{
		Subject:     "read:/secret",
		AllowAlways: false,
	})
	if err != nil || dec.Approved() || asked != 1 {
		t.Fatalf("AllowAlways=false 不应命中永久授权：dec=%+v err=%v asked=%d", dec, err, asked)
	}

	// AllowAlways=true 命中永久授权应直接放行，不触发 approver。
	dec, err = tc.Approve(context.Background(), ApprovalRequest{
		Subject:     "read:/secret",
		AllowAlways: true,
	})
	if err != nil || dec.Verdict != VerdictAllowAlways || dec.Source != SourceAlwaysGrant || asked != 1 {
		t.Fatalf("AllowAlways=true 应命中永久授权直接放行：dec=%+v err=%v asked=%d", dec, err, asked)
	}

	// 并发读写竞态检验。
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			g := AlwaysAllowGrant{Subject: "bash:cmd"}
			_ = s.Grant(g)
			_ = s.Has(g)
			_ = s.List()
			if id%2 == 0 {
				_ = s.Revoke(g)
			}
		}(i)
	}
	wg.Wait()
}

func TestFormatPluginGrantNamespaceAndEngineIsolation(t *testing.T) {
	cases := []struct {
		pluginID string
		engineID string
		want     string
	}{
		{pluginID: "", engineID: "", want: ""},
		{pluginID: "   ", engineID: "antigravity", want: ""},
		{pluginID: "/", engineID: "antigravity", want: ""},
		{pluginID: "com.plumeai.codex", engineID: "", want: "com.plumeai.codex"},
		{pluginID: "com.plumeai.codex", engineID: "   ", want: "com.plumeai.codex"},
		{pluginID: "com.plumeai.acp", engineID: "/", want: "com.plumeai.acp"},
		{pluginID: "com.plumeai.acp", engineID: "antigravity", want: "com.plumeai.acp/antigravity"},
		{pluginID: "com.plumeai.acp", engineID: "gemini", want: "com.plumeai.acp/gemini"},
		{pluginID: " com.plumeai.acp/ ", engineID: " /cursor/ ", want: "com.plumeai.acp/cursor"},
	}
	for _, tc := range cases {
		if got := FormatPluginGrantNamespace(tc.pluginID, tc.engineID); got != tc.want {
			t.Errorf("FormatPluginGrantNamespace(%q, %q) = %q, want %q", tc.pluginID, tc.engineID, got, tc.want)
		}
	}

	dir := t.TempDir()
	store := NewAlwaysAllowStore(dir)
	nsAntigravity := FormatPluginGrantNamespace("com.plumeai.acp", "antigravity")
	nsGemini := FormatPluginGrantNamespace("com.plumeai.acp", "gemini")
	nsBare := FormatPluginGrantNamespace("com.plumeai.acp", "")

	asked := 0
	tc := &ToolContext{
		SessionID:   "sess-multi-engine",
		Permission:  PermissionAsk,
		alwaysStore: store,
		approver: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			asked++
			return ApprovalDecision{Verdict: VerdictAllowAlways}, nil
		},
	}

	// 1. 仅批准 com.plumeai.acp/antigravity 的永久授权，再次请求同引擎应命中缓存。
	dec, err := tc.Approve(context.Background(), ApprovalRequest{
		ToolName:    "acp.permission",
		Subject:     "bash:git status",
		Plugin:      nsAntigravity,
		AllowAlways: true,
	})
	if err != nil || dec.Verdict != VerdictAllowAlways || dec.Source != SourceHuman || asked != 1 {
		t.Fatalf("antigravity first grant got (%+v, %v) asked=%d", dec, err, asked)
	}
	dec, err = tc.Approve(context.Background(), ApprovalRequest{
		ToolName:    "acp.permission",
		Subject:     "bash:git status",
		Plugin:      nsAntigravity,
		AllowAlways: true,
	})
	if err != nil || dec.Verdict != VerdictAllowAlways || dec.Source != SourceAlwaysGrant || asked != 1 {
		t.Fatalf("antigravity cached grant should not re-prompt: (%+v, %v) asked=%d", dec, err, asked)
	}

	// 2. 同插件另一引擎（gemini）、裸插件名、核心命名空间均绝不能借用 antigravity 永久授权。
	for _, otherNS := range []string{nsGemini, nsBare, ""} {
		prevAsked := asked
		if store.Has(AlwaysAllowGrant{Subject: "bash:git status", Plugin: otherNS}) {
			t.Fatalf("namespace %q must not inherit grant from %q", otherNS, nsAntigravity)
		}
		gotDec, gotErr := tc.Approve(context.Background(), ApprovalRequest{
			ToolName:    "acp.permission",
			Subject:     "bash:git status",
			Plugin:      otherNS,
			AllowAlways: true,
		})
		if gotErr != nil || gotDec.Verdict != VerdictAllowAlways || asked != prevAsked+1 {
			t.Fatalf("namespace %q must trigger independent human prompt: (%+v, %v) asked=%d->%d", otherNS, gotDec, gotErr, prevAsked, asked)
		}
	}

	// 3. 核验 0600 落盘、重启加载以及按单引擎精准撤销不影响同插件其他引擎。
	info, err := os.Stat(filepath.Join(dir, alwaysAllowFileName))
	if err != nil {
		t.Fatalf("always_allow.json 缺失：%v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("权限应为 0600，实际=%04o", info.Mode().Perm())
	}
	if err := store.Revoke(AlwaysAllowGrant{Subject: "bash:git status", Plugin: nsAntigravity}); err != nil {
		t.Fatalf("Revoke antigravity 失败：%v", err)
	}
	reloaded := NewAlwaysAllowStore(dir)
	if reloaded.Has(AlwaysAllowGrant{Subject: "bash:git status", Plugin: nsAntigravity}) {
		t.Fatal("撤销后 antigravity 授权不应残留")
	}
	if !reloaded.Has(AlwaysAllowGrant{Subject: "bash:git status", Plugin: nsGemini}) {
		t.Fatal("撤销 antigravity 不得误删同插件 gemini 授权")
	}
}

func TestPermanentWriteFailureDowngradesWithoutCommit(t *testing.T) {
	ctx := context.Background()
	req := ApprovalRequest{ToolName: "write", Subject: "write:/tmp/proj/src", Plugin: "plume.tools", AllowAlways: true}

	// 1. alwaysStore == nil 时选择 VerdictAllowAlways 必须降级为 AllowOnce、报错回调且绝不触发 OnGrantCommitted。
	var saveErrs []error
	commitCount := 0
	nilStoreTC := &ToolContext{
		SessionID:  "sess-nil-store",
		Permission: PermissionAsk,
		approver: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			return ApprovalDecision{Verdict: VerdictAllowAlways}, nil
		},
	}
	nilStoreTC.SetOnGrantSaveError(func(err error) { saveErrs = append(saveErrs, err) })
	nilStoreTC.SetOnGrantCommitted(func(string, AlwaysAllowGrant) { commitCount++ })
	dec, err := nilStoreTC.Approve(ctx, req)
	if err != nil || dec.Verdict != VerdictAllowOnce || dec.Source != SourceHuman {
		t.Fatalf("missing alwaysStore must downgrade AllowAlways to AllowOnce: dec=%+v err=%v", dec, err)
	}
	if len(saveErrs) != 1 || !errors.Is(saveErrs[0], ErrAlwaysAllowStoreUnavailable) {
		t.Fatalf("expected ErrAlwaysAllowStoreUnavailable callback, got %v", saveErrs)
	}
	if commitCount != 0 {
		t.Fatalf("missing alwaysStore must not fire commit: commit=%d", commitCount)
	}

	// 2. 持久化写盘失败时降级为 AllowOnce、回调错误、绝不污染内存也不触发 OnGrantCommitted。
	failDir := t.TempDir()
	failStore := NewAlwaysAllowStore(failDir)
	if err := os.Mkdir(filepath.Join(failDir, alwaysAllowFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	var diskErr error
	failCommit := 0
	failTC := &ToolContext{
		SessionID:   "sess-disk-fail",
		Permission:  PermissionAsk,
		alwaysStore: failStore,
		approver: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			return ApprovalDecision{Verdict: VerdictAllowAlways}, nil
		},
	}
	failTC.SetOnGrantSaveError(func(err error) { diskErr = err })
	failTC.SetOnGrantCommitted(func(string, AlwaysAllowGrant) { failCommit++ })
	dec, err = failTC.Approve(ctx, req)
	if err != nil || dec.Verdict != VerdictAllowOnce || diskErr == nil || failCommit != 0 {
		t.Fatalf("disk write failure must downgrade AllowAlways without commit: dec=%+v err=%v diskErr=%v commit=%d", dec, err, diskErr, failCommit)
	}
	if failStore.Has(AlwaysAllowGrant{Subject: req.Subject, Plugin: req.Plugin}) {
		t.Fatal("disk write failure must not mutate alwaysStore")
	}
}

func TestAlwaysAllowStoreCorruptBackupAndWriteFailureDoesNotMutateMemory(t *testing.T) {
	// 1. 损坏 always_allow.json 应隔离备份为 .corrupt-*.bak、保留 LoadErr 且允许重新写入新授权。
	corruptDir := t.TempDir()
	target := filepath.Join(corruptDir, alwaysAllowFileName)
	if err := os.WriteFile(target, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewAlwaysAllowStore(corruptDir)
	if !errors.Is(s.LoadErr(), jsonstore.ErrCorruptData) {
		t.Fatalf("expected ErrCorruptData LoadErr for corrupt always_allow.json, got %v", s.LoadErr())
	}
	if s.loadBlocked {
		t.Fatal("corrupt file already backed up must not set loadBlocked")
	}
	matches, err := filepath.Glob(filepath.Join(corruptDir, alwaysAllowFileName+".corrupt-*.bak"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected 1 corrupt backup file, got %v err=%v", matches, err)
	}
	recoveredGrant := AlwaysAllowGrant{Subject: "read:/recovered"}
	if err := s.Grant(recoveredGrant); err != nil {
		t.Fatalf("Grant after corrupt backup must succeed: %v", err)
	}
	if !s.Has(recoveredGrant) || s.LoadErr() != nil {
		t.Fatalf("Grant after corrupt recovery should update memory and clear LoadErr: has=%v loadErr=%v", s.Has(recoveredGrant), s.LoadErr())
	}
	reloaded := NewAlwaysAllowStore(corruptDir)
	if reloaded.LoadErr() != nil || !reloaded.Has(recoveredGrant) {
		t.Fatalf("reloaded store after corrupt recovery mismatch: loadErr=%v list=%+v", reloaded.LoadErr(), reloaded.List())
	}

	// 2. 写盘失败时不得污染内存态，也不得触发 onChange。
	failDir := t.TempDir()
	failStore := NewAlwaysAllowStore(failDir)
	changed := 0
	failStore.SetOnChange(func() { changed++ })
	if err := os.Mkdir(filepath.Join(failDir, alwaysAllowFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := failStore.Grant(AlwaysAllowGrant{Subject: "bash:rm"}); err == nil {
		t.Fatal("expected Grant write failure when target path is a directory")
	}
	if failStore.Has(AlwaysAllowGrant{Subject: "bash:rm"}) || changed != 0 {
		t.Fatalf("failed Grant must not mutate memory or fire onChange: has=%v changed=%d", failStore.Has(AlwaysAllowGrant{Subject: "bash:rm"}), changed)
	}
}

func TestAlwaysAllowStoreLoadBlockedProtectsOriginalFile(t *testing.T) {
	// 1. 目录阻断（跨平台生效）：非损坏 I/O 错须置 loadBlocked=true 并拒绝 Grant/Revoke/Clear。
	dirBlocked := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirBlocked, alwaysAllowFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	dirStore := NewAlwaysAllowStore(dirBlocked)
	dirLoadErr := dirStore.LoadErr()
	if dirLoadErr == nil || errors.Is(dirLoadErr, jsonstore.ErrCorruptData) {
		t.Fatalf("expected non-corrupt IO LoadErr for directory target, got %v", dirLoadErr)
	}
	if !dirStore.loadBlocked {
		t.Fatal("expected loadBlocked=true on non-corrupt IO error")
	}
	if err := dirStore.Grant(AlwaysAllowGrant{Subject: "bash:ls"}); !errors.Is(err, dirLoadErr) {
		t.Fatalf("Grant must return original loadErr, got %v (want %v)", err, dirLoadErr)
	}
	if err := dirStore.Revoke(AlwaysAllowGrant{Subject: "bash:ls"}); !errors.Is(err, dirLoadErr) {
		t.Fatalf("Revoke must return original loadErr, got %v (want %v)", err, dirLoadErr)
	}
	if err := dirStore.Clear(); !errors.Is(err, dirLoadErr) {
		t.Fatalf("Clear must return original loadErr, got %v (want %v)", err, dirLoadErr)
	}

	// 2. 不可读权限文件（Unix 非 root）：父目录仍可写，若未阻断 atomic rename 会直接覆写原文件，
	// 必须拒绝 Grant/Revoke/Clear 并保证磁盘原文件字节完全未被覆盖。
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	permDir := t.TempDir()
	target := filepath.Join(permDir, alwaysAllowFileName)
	origBytes := []byte("[\n  {\n    \"subject\": \"bash:git\"\n  }\n]\n")
	if err := os.WriteFile(target, origBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(target, 0o600) }()

	permStore := NewAlwaysAllowStore(permDir)
	permLoadErr := permStore.LoadErr()
	if permLoadErr == nil || errors.Is(permLoadErr, jsonstore.ErrCorruptData) {
		t.Fatalf("expected permission LoadErr, got %v", permLoadErr)
	}
	if !permStore.loadBlocked {
		t.Fatal("expected loadBlocked=true on permission denied load error")
	}
	changed := 0
	permStore.SetOnChange(func() { changed++ })

	if err := permStore.Grant(AlwaysAllowGrant{Subject: "read:/new"}); !errors.Is(err, permLoadErr) {
		t.Fatalf("Grant must return original permission loadErr, got %v (want %v)", err, permLoadErr)
	}
	if err := permStore.Revoke(AlwaysAllowGrant{Subject: "bash:git"}); !errors.Is(err, permLoadErr) {
		t.Fatalf("Revoke must return original permission loadErr, got %v (want %v)", err, permLoadErr)
	}
	if err := permStore.Clear(); !errors.Is(err, permLoadErr) {
		t.Fatalf("Clear must return original permission loadErr, got %v (want %v)", err, permLoadErr)
	}
	if changed != 0 || len(permStore.List()) != 0 {
		t.Fatalf("blocked mutations must not change memory or notify: changed=%d list=%+v", changed, permStore.List())
	}

	if err := os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}
	afterBytes, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterBytes, origBytes) {
		t.Fatalf("original always_allow.json bytes were overwritten: got=%q want=%q", string(afterBytes), string(origBytes))
	}
}
