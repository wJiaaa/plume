// portability_helpers_test.go 提供仓库外便携性测试共用的临时 Git 仓库、原始清单签名安装与 UI RPC 调用辅助函数。
package pluginruntime

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	pluginhost "plume/internal/plugin/host"
)

func portabilityRunGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Plume Portability Test",
		"GIT_AUTHOR_EMAIL=portability@plume.local",
		"GIT_COMMITTER_NAME=Plume Portability Test",
		"GIT_COMMITTER_EMAIL=portability@plume.local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initPortabilityGitRepo(t *testing.T) string {
	t.Helper()
	dir := e2eEvalDir(t.TempDir())
	portabilityRunGit(t, dir, "init", "-b", "main")
	// 禁用宿主机可能开启的全局 GPG 签名，确保临时仓库内 commit 与 merge 稳定可复现。
	portabilityRunGit(t, dir, "config", "commit.gpgsign", "false")
	portabilityRunGit(t, dir, "config", "user.name", "Plume Portability Test")
	portabilityRunGit(t, dir, "config", "user.email", "portability@plume.local")
	e2eWriteFile(t, filepath.Join(dir, "README.md"), []byte("plume portability base\n"), 0o600)
	portabilityRunGit(t, dir, "add", "README.md")
	portabilityRunGit(t, dir, "commit", "-m", "initial base commit")
	return dir
}

func invokeUIRPCResult[T any](t *testing.T, ctx context.Context, rt *Runtime, pluginID string, req pluginapi.UIRPCRequest) T {
	t.Helper()
	gen, seq := ensureTestSurfaceMounted(t, ctx, rt, pluginID, req.SurfaceID, req.SessionID, req.Method)
	resp, err := rt.InvokeUIRPC(ctx, pluginID, gen, seq, req)
	e2eMust(t, err, fmt.Sprintf("%s InvokeUIRPC(%s)", pluginID, req.Method))
	var out T
	e2eMust(t, json.Unmarshal(resp.Result, &out), fmt.Sprintf("%s decode %s result (%s)", pluginID, req.Method, string(resp.Result)))
	return out
}

func installSignedRawManifestPlugin(
	t *testing.T,
	pluginsDir, pluginID string,
	rawManifest, binBytes []byte,
	keyID string,
	priv ed25519.PrivateKey,
) {
	t.Helper()
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin" + e2eExeExt()
	pluginDir := filepath.Join(pluginsDir, pluginID)
	e2eMust(t, os.RemoveAll(pluginDir), "clean raw plugin dir "+pluginID)
	e2eWriteFile(t, filepath.Join(pluginDir, filepath.FromSlash(artPath)), binBytes, 0o700)
	e2eWriteFile(t, filepath.Join(pluginDir, "manifest.json"), rawManifest, 0o600)
	sigRaw, err := pluginhost.SignManifest(rawManifest, keyID, priv)
	e2eMust(t, err, "sign raw manifest "+pluginID)
	e2eWriteFile(t, filepath.Join(pluginDir, "manifest.sig"), sigRaw, 0o600)
}

func assertExternalManifestRejected(t *testing.T, rt *Runtime, pluginID, wantReasonSubstr string) {
	t.Helper()
	entry, ok := e2eFindEntry(rt, pluginID)
	if !ok {
		t.Fatalf("expected invalid external %q to appear as rejected catalog entry", pluginID)
	}
	if entry.Status != pluginhost.StatusDisabled || entry.DisabledCode != pluginapi.CodeInvalidManifest {
		t.Fatalf("invalid external %q must be rejected with CodeInvalidManifest, got %+v", pluginID, entry)
	}
	if wantReasonSubstr != "" && !strings.Contains(entry.DisabledReason, wantReasonSubstr) {
		t.Fatalf("invalid external %q reason %q missing %q", pluginID, entry.DisabledReason, wantReasonSubstr)
	}
	if pid, running := rt.Host().RunningPID(pluginID); running || pid != 0 {
		t.Fatalf("invalid external %q must never start a process, running=%v pid=%d", pluginID, running, pid)
	}
}
