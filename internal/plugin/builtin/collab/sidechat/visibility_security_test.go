// visibility_security_test.go 回归验证 ResolveVisiblePeer 先过滤可见集消除跨项目存在性 Oracle 与同名遮蔽。
package sidechat

import (
	"context"
	"strings"
	"testing"

	"plume/internal/core/session"
)

func TestResolveVisiblePeerFiltersFirstNoOracleNoShadowing(t *testing.T) {
	ctx := context.Background()
	parent := session.Summary{ID: "top-a", ProjectID: "proj-a", Title: "Main"}
	otherProjSameTitle := session.Summary{ID: "top-secret", ProjectID: "proj-b", Title: "Shared Name"}
	sameProjSameTitle := session.Summary{ID: "top-a-peer", ProjectID: "proj-a", Title: "Shared Name"}
	all := []session.Summary{parent, otherProjSameTitle, sameProjSameTitle}

	// 1. 不可见跨项目会话的 ID 必须返回通用 not found（不泄露存在性）。
	_, err := ResolveVisiblePeer(ctx, all, parent, "top-secret")
	if err == nil || !strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("expected uniform not found error without oracle leak, got %v", err)
	}

	// 2. 跨项目同名会话排在前面时，不得遮蔽本项目的合法同名会话。
	got, err := ResolveVisiblePeer(ctx, all, parent, "Shared Name")
	if err != nil || got.ID != "top-a-peer" {
		t.Fatalf("expected visible same-project peer top-a-peer, got %+v err=%v", got, err)
	}
}
