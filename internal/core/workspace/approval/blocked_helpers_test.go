package approval

import "testing"

// requireFileAllowed 断言文件读写直接放行：不问、不拦。
func requireFileAllowed(t *testing.T, d FileDecision, what string) {
	t.Helper()
	if d.NeedAsk || d.Denied || d.Blocked {
		t.Fatalf("%s 应直接放行（不问不拦），实际=%+v", what, d)
	}
}

// requireFileBlocked 断言「帮我批准」把文件读写自动拦下：不出审批卡，原因回给模型。
func requireFileBlocked(t *testing.T, d FileDecision, what string) {
	t.Helper()
	if d.NeedAsk || !d.Denied || !d.Blocked || d.AllowAlways || d.DenyMessage != BlockedMessage(d.Reason) {
		t.Fatalf("%s 应被自动拦下（Denied+Blocked、不问、回拦截原因），实际=%+v", what, d)
	}
}

// requireBashAllowed 断言命令直接执行：不问、不拦。
func requireBashAllowed(t *testing.T, d BashDecision, what string) {
	t.Helper()
	if d.NeedAsk || d.Denied || d.Blocked {
		t.Fatalf("%s 应直接执行（不问不拦），实际=%+v", what, d)
	}
}

// requireBashBlocked 断言「帮我批准」把命令自动拦下：不出审批卡，原因回给模型。
func requireBashBlocked(t *testing.T, d BashDecision, what string) {
	t.Helper()
	if d.NeedAsk || !d.Denied || !d.Blocked || d.AllowAlways || d.DenyMessage != BlockedMessage(d.Reason) {
		t.Fatalf("%s 应被自动拦下（Denied+Blocked、不问、回拦截原因），实际=%+v", what, d)
	}
}

// requireFileRedline 断言硬红线文件读写的三档新规则：完全访问直接放行，帮我批准自动拦下，请求批准强制人工确认且不可永久授权。
func requireFileRedline(t *testing.T, d FileDecision, perm PermissionMode, what string) {
	t.Helper()
	switch NormalizeMode(perm) {
	case PermissionFull:
		requireFileAllowed(t, d, "["+string(perm)+"] "+what)
	case PermissionAuto:
		requireFileBlocked(t, d, "["+string(perm)+"] "+what)
	default:
		if d.Denied || !d.NeedAsk || !d.MustAskHuman || d.AllowAlways {
			t.Fatalf("[%s] %s 必须强制人工确认且不可永久授权，实际=%+v", perm, what, d)
		}
	}
}

// requireBashRedline 断言硬红线命令的三档新规则：完全访问直接执行，帮我批准自动拦下，请求批准强制人工确认且不可永久授权。
func requireBashRedline(t *testing.T, d BashDecision, perm PermissionMode, what string) {
	t.Helper()
	switch NormalizeMode(perm) {
	case PermissionFull:
		requireBashAllowed(t, d, "["+string(perm)+"] "+what)
	case PermissionAuto:
		requireBashBlocked(t, d, "["+string(perm)+"] "+what)
	default:
		if d.Denied || !d.NeedAsk || !d.MustAskHuman || d.AllowAlways {
			t.Fatalf("[%s] %s 必须强制人工确认且不可永久授权，实际=%+v", perm, what, d)
		}
	}
}
