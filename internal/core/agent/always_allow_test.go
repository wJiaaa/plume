package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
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
		alwaysStore: s,
		approver: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			asked++
			return DecisionDeny, nil
		},
	}

	// AllowAlways=false（如 MustAskHuman 敏感路径）即使名单里有同 subject 也绝不能自动放行。
	ok, err := tc.Approve(context.Background(), ApprovalRequest{
		Subject:     "read:/secret",
		AllowAlways: false,
	})
	if err != nil || ok || asked != 1 {
		t.Fatalf("AllowAlways=false 不应命中永久授权：ok=%v err=%v asked=%d", ok, err, asked)
	}

	// AllowAlways=true 命中永久授权应直接放行，不触发 approver。
	ok, err = tc.Approve(context.Background(), ApprovalRequest{
		Subject:     "read:/secret",
		AllowAlways: true,
	})
	if err != nil || !ok || asked != 1 {
		t.Fatalf("AllowAlways=true 应命中永久授权直接放行：ok=%v err=%v asked=%d", ok, err, asked)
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
