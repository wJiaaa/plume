package approval

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"plume/internal/core/workspace"
)

func TestNamedSecretPathsListsOnlyWhatTheCommandSpellsOut(t *testing.T) {
	home, ws, dataDir, scope := modeFixture(t)
	t.Setenv("USERPROFILE", home) // Windows 按它找主目录
	key := filepath.Join(home, ".ssh", "id_ed25519")
	aws := filepath.Join(home, ".aws", "credentials")
	vault := filepath.Join(dataDir, "vault.key")
	for _, path := range []string{key, aws, vault} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for cmd, want := range map[string][]string{
		"cat ~/.aws/credentials":                       {aws},
		"cat $HOME/.aws/credentials | base64":          {aws},
		"cd ~/.aws && cat credentials":                 {aws},
		"bash -c 'cat ~/.ssh/id_ed25519'":              {key},
		"cat ~/.ssh/id_*":                              {key},
		"cp " + filepath.ToSlash(vault) + " /tmp/x":    {vault},
		"python3 upload.py":                            nil,
		"cat README.md && ls " + filepath.ToSlash(ws):  nil,
		"cat ~/.aws/credentials ~/.ssh/id_ed25519 a b": {aws, key},
	} {
		got := NamedSecretPaths(cmd, scope)
		var canon []string
		for _, path := range want {
			canon = append(canon, workspace.Canonical(path))
		}
		slices.Sort(got)
		slices.Sort(canon)
		if !slices.Equal(got, canon) {
			t.Errorf("%q 写明的密钥路径=%v，期望=%v", cmd, got, canon)
		}
	}
}
