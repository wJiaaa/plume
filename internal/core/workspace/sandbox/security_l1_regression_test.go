// security_l1_regression_test.go 回归验证 [L1-15] macOS workspace-write Seatbelt 后置保护涵盖全部 Shell 启动文件与 .config/git。
package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/workspace"
)

func TestL115_SeatbeltWorkspaceWriteDeniesShellProfilesAndGitConfigDir(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no user home dir")
	}
	hc := workspace.Canonical(home)
	prof := SeatbeltProfile(Policy{
		Mode:          ModeWorkspaceWrite,
		WorkspaceRoot: home,
		DataDir:       filepath.Join(home, ".plume-mygo"),
	})
	for _, rel := range []string{
		".zshrc", ".bashrc", ".bash_profile", ".zprofile", ".zshenv", ".profile", ".gitconfig",
	} {
		want := "(literal " + sbplString(filepath.Join(hc, rel)) + ")"
		if !strings.Contains(prof, want) {
			t.Errorf("Seatbelt workspace-write 后置 deny 缺少 %s：%s", want, prof)
		}
	}
	wantGitDir := "(subpath " + sbplString(filepath.Join(hc, ".config", "git")) + ")"
	if !strings.Contains(prof, wantGitDir) {
		t.Errorf("Seatbelt workspace-write 后置 deny 缺少 %s", wantGitDir)
	}
}
