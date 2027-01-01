package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

func TestSecretPathsOpenOnlyOnFreshHumanApproval(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	netrc := filepath.Join(home, ".netrc")
	if err := os.WriteFile(netrc, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	scope := workspace.Scope{CWD: t.TempDir()}
	for _, tc := range []struct {
		name     string
		mustAsk  bool
		verdict  ApprovalVerdict
		source   ApprovalSource
		wantOpen bool
	}{
		{"卡片说明了会读密钥，用户当场同意", true, VerdictAllowOnce, SourceHuman, true},
		{"用户同意了，但卡片没提到密钥", false, VerdictAllowOnce, SourceHuman, false},
		{"第一次选了以后不再问", false, VerdictAllowAlways, SourceHuman, false},
		{"按记住的授权放行", true, VerdictAllowAlways, SourceAlwaysGrant, false},
		{"按钩子或预先批准放行", true, VerdictAllowOnce, SourceHook, false},
		{"等批准时切到完全访问", true, VerdictAllowOnce, SourceBypass, false},
		{"用户拒绝", true, VerdictDeny, SourceHuman, false},
		{"无人值守拦下", true, VerdictDeny, SourceAutoBlocked, false},
		{"没有经过审批", false, "", "", false},
	} {
		got := ApprovedSecretPaths(approval.BashDecision{NeedAsk: true, MustAskHuman: tc.mustAsk}, ApprovalDecision{Verdict: tc.verdict, Source: tc.source}, "cat ~/.netrc", scope)
		if open := slices.Contains(got, workspace.Canonical(netrc)); open != tc.wantOpen || (!tc.wantOpen && len(got) != 0) {
			t.Errorf("%s：放行=%v，期望放行=%v", tc.name, got, tc.wantOpen)
		}
	}
}
