// blocked_helpers_test.go 提供三档权限矩阵测试共用的放行、询问与自保护红线断言辅助函数。
package approval

import "testing"

// requireFileAllowed 断言文件读写直接放行：不问、不拒。
func requireFileAllowed(t *testing.T, d FileDecision, what string) {
	t.Helper()
	if d.NeedAsk || d.Denied {
		t.Fatalf("%s 应直接放行（不问不拒），实际=%+v", what, d)
	}
}

// requireFileNeedAsk 断言文件读写触发审批询问且不硬拒绝；当 mustAsk 为真时同步核验 MustAskHuman 与 GrantOnce。
func requireFileNeedAsk(t *testing.T, d FileDecision, mustAsk bool, what string) {
	t.Helper()
	if d.Denied || !d.NeedAsk {
		t.Fatalf("%s 应触发审批询问（NeedAsk=true, Denied=false），实际=%+v", what, d)
	}
	if mustAsk && (!d.MustAskHuman || d.MaxGrant != GrantOnce) {
		t.Fatalf("%s 必须强制人工确认且仅限本次（MustAskHuman=true, MaxGrant=GrantOnce），实际=%+v", what, d)
	}
}

// requireFileSelfConfigRedline 断言自保护写红线（DataDir / .plume/config.json）：全档位均须 BypassNonExempt+NeedAsk+GrantOnce。
func requireFileSelfConfigRedline(t *testing.T, d FileDecision, what string) {
	t.Helper()
	if d.Denied || !d.NeedAsk || !d.MustAskHuman || !d.BypassNonExempt || d.MaxGrant != GrantOnce {
		t.Fatalf("%s 必须命中自保护写红线（BypassNonExempt+MustAskHuman+NeedAsk+GrantOnce），实际=%+v", what, d)
	}
}

// requireBashAllowed 断言命令直接执行：不问、不拒。
func requireBashAllowed(t *testing.T, d BashDecision, what string) {
	t.Helper()
	if d.NeedAsk || d.Denied {
		t.Fatalf("%s 应直接执行（不问不拒），实际=%+v", what, d)
	}
}

// requireBashNeedAsk 断言命令触发审批询问且不硬拒绝；当 mustAsk 为真时同步核验 MustAskHuman 与 GrantOnce。
func requireBashNeedAsk(t *testing.T, d BashDecision, mustAsk bool, what string) {
	t.Helper()
	if d.Denied || !d.NeedAsk {
		t.Fatalf("%s 应触发审批询问（NeedAsk=true, Denied=false），实际=%+v", what, d)
	}
	if mustAsk && (!d.MustAskHuman || d.MaxGrant != GrantOnce) {
		t.Fatalf("%s 必须强制人工确认且仅限本次（MustAskHuman=true, MaxGrant=GrantOnce），实际=%+v", what, d)
	}
}

// requireBashSelfConfigRedline 断言自保护写红线命令：全档位（含 bypass）均须 BypassNonExempt+NeedAsk+GrantOnce。
func requireBashSelfConfigRedline(t *testing.T, d BashDecision, what string) {
	t.Helper()
	if d.Denied || !d.NeedAsk || !d.MustAskHuman || !d.BypassNonExempt || d.MaxGrant != GrantOnce {
		t.Fatalf("%s 必须命中自保护写红线（BypassNonExempt+MustAskHuman+NeedAsk+GrantOnce），实际=%+v", what, d)
	}
}

// requireFileSensitiveByMode 断言非自保护敏感文件（密钥/凭据/持久化后门）三档规则：bypass 直通，auto/ask 强制人工确认。
func requireFileSensitiveByMode(t *testing.T, d FileDecision, perm PermissionMode, what string) {
	t.Helper()
	switch NormalizeMode(perm) {
	case PermissionBypass:
		requireFileAllowed(t, d, "["+string(perm)+"] "+what)
	default:
		requireFileNeedAsk(t, d, true, "["+string(perm)+"] "+what)
	}
}

// requireBashSensitiveByMode 断言非自保护敏感命令三档规则：bypass 直通，auto/ask 强制人工确认。
func requireBashSensitiveByMode(t *testing.T, d BashDecision, perm PermissionMode, what string) {
	t.Helper()
	switch NormalizeMode(perm) {
	case PermissionBypass:
		requireBashAllowed(t, d, "["+string(perm)+"] "+what)
	default:
		requireBashNeedAsk(t, d, true, "["+string(perm)+"] "+what)
	}
}
