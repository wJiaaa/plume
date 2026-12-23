// cli_build_sign.go 实现 Go 原生轨道的 init 模板（含 plugintest 单测）、零 cgo 构建与 v2 Ed25519 签发。
package plugincli

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/trust"
)

const samplePingSchemaJSON = `{"type":"object","additionalProperties":false,"properties":{"message":{"type":"string","description":"Optional message to echo back"}},"required":[]}`

func writeTemplateFiles(absDir string, files map[string][]byte) error {
	for rel, content := range files {
		full := filepath.Join(absDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		if err := writeFileAtomic(full, content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func initGoProject(absDir, pluginID, displayName, baseSlug, sdkReplace string) error {
	target := trust.CurrentPlatform()
	artPath := "bin/" + target + "/plugin"
	if strings.HasPrefix(target, "windows-") {
		artPath += ".exe"
	}

	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              pluginID,
		Version:         "0.1.0",
		DisplayName:     displayName,
		Description:     "Plume v2 native Go plugin.",
		API:             pluginapi.VersionRange{Major: 2, MinMinor: 11, MaxMinor: 11},
		Runtime:         pluginapi.RuntimeNativeBin,
		Artifacts: map[string]pluginapi.Artifact{
			target: {
				Path:   artPath,
				SHA256: strings.Repeat("0", 64),
			},
		},
		Activation: pluginapi.ActivationSpec{
			Mode: pluginapi.ActivationOnDemand,
		},
		Tools: []pluginapi.ToolDef{{
			Name:        "ping",
			Title:       "Ping",
			Description: "Sample ping tool",
			ReadOnly:    true,
			InputSchema: json.RawMessage(samplePingSchemaJSON),
		}},
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapUIPublish, Reason: "Publish native UI slot updates"},
		},
	}
	if err := manifest.Validate(); err != nil {
		return fmt.Errorf("生成的 manifest.json 校验失败：%w", err)
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	manifestBytes = append(manifestBytes, '\n')

	var goMod strings.Builder
	fmt.Fprintf(&goMod, "module example.invalid/%s\n\ngo 1.22.0\n\nrequire github.com/wJiaaa/plume/pkg v1.0.0\n", baseSlug)
	if rep := strings.TrimSpace(sdkReplace); rep != "" {
		if strings.ContainsAny(rep, "\r\n\x00") {
			return errors.New("--sdk-replace 路径不得包含换行或控制字符")
		}
		fmt.Fprintf(&goMod, "\nreplace github.com/wJiaaa/plume/pkg => %s\n", filepath.ToSlash(rep))
	}

	buildMetaBytes, err := marshalBuildMeta(buildMetaFile{
		SDKVersion: DefaultSDKVersion,
		Runtime:    string(pluginapi.RuntimeNativeBin),
		Target:     target,
		Artifact:   artPath,
		BuiltAt:    time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}

	files := map[string][]byte{
		"go.mod":          []byte(goMod.String()),
		"main.go":         []byte(renderGoMain(pluginID)),
		"main_test.go":    []byte(renderGoMainTest(pluginID)),
		"manifest.json":   manifestBytes,
		"dist/build.json": buildMetaBytes,
		"README.md":       []byte(renderGoReadme(pluginID, displayName)),
	}
	return writeTemplateFiles(absDir, files)
}

func renderGoMain(pluginID string) string {
	return fmt.Sprintf(`package main

import (
	"context"
	"encoding/json"
	"log"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func newPluginServer() (*pluginsdk.Server, error) {
	srv := pluginsdk.NewV2(pluginapi.Identity{
		ID:      %q,
		Version: "0.1.0",
		API:     pluginapi.VersionRange{Major: 2, MinMinor: 11, MaxMinor: 11},
	})
	pingSchema := json.RawMessage(`+"`"+samplePingSchemaJSON+"`"+`)
	err := srv.Tool("ping", pingSchema, func(_ context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		var in struct {
			Message string `+"`json:\"message\"`"+`
		}
		if err := json.Unmarshal(run.Call.Input, &in); err != nil {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid ping input")
		}
		reply := "pong:" + in.Message
		out, err := json.Marshal(map[string]string{"reply": reply})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Content: reply, Output: out}, nil
	})
	if err != nil {
		return nil, err
	}
	return srv, nil
}

func main() {
	srv, err := newPluginServer()
	if err != nil {
		log.Fatal(err)
	}
	if err := srv.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
`, pluginID)
}

func renderGoMainTest(pluginID string) string {
	return fmt.Sprintf(`package main

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestPingTool(t *testing.T) {
	srv, err := newPluginServer()
	if err != nil {
		t.Fatalf("newPluginServer failed: %%v", err)
	}
	h := plugintest.New(t, srv)
	if got := h.Hello().PluginID; got != %q {
		t.Fatalf("unexpected plugin id: got %%q", got)
	}
	outcome, err := h.CallTool("ping", map[string]string{"message": "plume"})
	if err != nil {
		t.Fatalf("CallTool(ping) failed: %%v", err)
	}
	if outcome.Result.Content != "pong:plume" {
		t.Fatalf("unexpected tool content: got %%q want %%q", outcome.Result.Content, "pong:plume")
	}
}
`, pluginID)
}

func renderGoReadme(pluginID, displayName string) string {
	return fmt.Sprintf("# %s\n\nPlume v2 原生 Go 插件（ID：%s）。\n\n## 构建与校验\n\n```bash\nplume-plugin test .\nplume-plugin build .\nplume-plugin check .\nplume-plugin dev --once .\n```\n", displayName, pluginID)
}

func buildNativeBinPlugin(absDir string, m pluginapi.Manifest, targetOS, targetArch, sdkVersion string, stdout, stderr io.Writer) error {
	target := targetOS + "-" + targetArch
	artPath := "bin/" + target + "/plugin"
	if targetOS == "windows" {
		artPath += ".exe"
	}
	outBin := filepath.Join(absDir, filepath.FromSlash(artPath))
	if err := os.MkdirAll(filepath.Dir(outBin), 0o700); err != nil {
		return err
	}

	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", outBin, ".")
	cmd.Dir = absDir
	cmd.Env = append(os.Environ(),
		"GOWORK=off",
		"CGO_ENABLED=0",
		"GOOS="+targetOS,
		"GOARCH="+targetArch,
	)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("构建二进制失败：%w", err)
	}

	sha, size, err := fileSHA256AndSize(outBin)
	if err != nil {
		return err
	}
	if size < 1 || size > trust.MaxBinaryBytes {
		return fmt.Errorf("构建产物 %s 大小越界：%d 字节", artPath, size)
	}
	uiAssets, err := scanUIAssets(absDir)
	if err != nil {
		return err
	}
	if m.Artifacts == nil {
		m.Artifacts = map[string]pluginapi.Artifact{}
	}
	m.Artifacts[target] = pluginapi.Artifact{Path: artPath, SHA256: sha, Size: size}
	m.UIAssets = uiAssets
	if err := writeUpdatedManifestAndBuildMeta(absDir, m, buildMetaFile{
		SDKVersion: sdkVersion,
		Runtime:    string(pluginapi.RuntimeNativeBin),
		Target:     target,
		Artifact:   artPath,
		SHA256:     sha,
		BuiltAt:    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "已构建 %s -> %s (sha256=%s, uiAssets=%d)\n", target, artPath, sha[:16], len(uiAssets))
	return nil
}

func cmdSign(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	keyPath := fs.String("key", "", "path to base64-encoded 64-byte Ed25519 private key")
	keyID := fs.String("key-id", "dev-local-v2", "signing keyId recorded in manifest.sig")
	genPrefix := fs.String("gen-key", "", "generate a new Ed25519 keypair to <prefix>.priv and <prefix>.pub")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if prefix := strings.TrimSpace(*genPrefix); prefix != "" {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(prefix), 0o700); err != nil {
			return err
		}
		if err := writeExclusiveFile(prefix+".priv", []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
			return fmt.Errorf("写入私钥失败（为防覆写/软链泄露，目标文件不得已存在）：%w", err)
		}
		if err := writeExclusiveFile(prefix+".pub", []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o644); err != nil {
			_ = os.Remove(prefix + ".priv") // 公钥写入失败时回滚私钥
			return fmt.Errorf("写入公钥失败：%w", err)
		}
		fmt.Fprintf(stdout, "已生成 Ed25519 密钥对：%s.priv / %s.pub\n", prefix, prefix)
		return nil
	}

	if strings.TrimSpace(*keyPath) == "" {
		return errors.New("必须指定 --key <privkey-file> 或使用 --gen-key <prefix> 生成密钥对")
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}

	rawKey, err := os.ReadFile(strings.TrimSpace(*keyPath))
	if err != nil {
		return fmt.Errorf("读取私钥失败：%w", err)
	}
	privBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(rawKey)))
	if err != nil || len(privBytes) != ed25519.PrivateKeySize {
		return errors.New("私钥格式非法：需要 base64 编码的 64 字节 Ed25519 私钥")
	}
	_, rawManifest, err := readManifestFromDir(absDir)
	if err != nil {
		return fmt.Errorf("manifest.json 校验失败，拒绝签名：%w", err)
	}
	sigRaw, err := trust.SignManifest(rawManifest, strings.TrimSpace(*keyID), ed25519.PrivateKey(privBytes))
	if err != nil {
		return err
	}
	sigRaw = append(sigRaw, '\n')
	sigPath := filepath.Join(absDir, "manifest.sig")
	if err := writeFileAtomic(sigPath, sigRaw, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "已签发 %s (keyId=%s)\n", sigPath, strings.TrimSpace(*keyID))
	return nil
}

func isAllowedBuildTarget(target string) bool {
	switch target {
	case "darwin-arm64", "darwin-amd64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64":
		return true
	default:
		return false
	}
}

func writeExclusiveFile(path string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil {
		_ = os.Remove(path) // 写入失败时移除残缺密钥文件
		return werr
	}
	return cerr
}
