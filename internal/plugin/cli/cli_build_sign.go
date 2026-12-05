// cli_build_sign.go 实现 plume-plugin 的 build（零 cgo 构建、SHA-256 回写与 dist/build.json 生成）
// 与 sign（Ed25519 密钥对生成与 manifest.sig 签发）子命令。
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
	"runtime"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/trust"
)

type buildMetaFile struct {
	SDKVersion string `json:"sdkVersion"`
	Target     string `json:"target"`
	Artifact   string `json:"artifact"`
	SHA256     string `json:"sha256"`
	BuiltAt    string `json:"builtAt"`
}

func cmdBuild(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	goos := fs.String("os", runtime.GOOS, "target GOOS")
	goarch := fs.String("arch", runtime.GOARCH, "target GOARCH")
	sdkVer := fs.String("sdk-version", DefaultSDKVersion, "recorded SDK version in dist/build.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}

	target := strings.TrimSpace(*goos) + "-" + strings.TrimSpace(*goarch)
	artPath := "bin/" + target + "/plugin"
	if strings.TrimSpace(*goos) == "windows" {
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
		"GOOS="+strings.TrimSpace(*goos),
		"GOARCH="+strings.TrimSpace(*goarch),
	)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("构建二进制失败：%w", err)
	}

	sha, err := fileSHA256(outBin)
	if err != nil {
		return err
	}

	// 将最新目标平台产物路径与 SHA-256 回写至 manifest.json。
	manifestPath := filepath.Join(absDir, "manifest.json")
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("读取 manifest.json 失败：%w", err)
	}
	m, err := pluginapi.ParseManifest(rawManifest)
	if err != nil {
		return fmt.Errorf("解析 manifest.json 失败：%w", err)
	}
	if m.Artifacts == nil {
		m.Artifacts = map[string]pluginapi.Artifact{}
	}
	m.Artifacts[target] = pluginapi.Artifact{Path: artPath, SHA256: sha}
	updatedManifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	updatedManifest = append(updatedManifest, '\n')
	if err := os.WriteFile(manifestPath, updatedManifest, 0o600); err != nil {
		return err
	}

	// 写出 dist/build.json 记录 SDK 版本与构建元信息。
	metaDir := filepath.Join(absDir, "dist")
	if err := os.MkdirAll(metaDir, 0o700); err != nil {
		return err
	}
	metaRaw, err := json.MarshalIndent(buildMetaFile{
		SDKVersion: strings.TrimSpace(*sdkVer),
		Target:     target,
		Artifact:   artPath,
		SHA256:     sha,
		BuiltAt:    time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	metaRaw = append(metaRaw, '\n')
	if err := os.WriteFile(filepath.Join(metaDir, "build.json"), metaRaw, 0o600); err != nil {
		return err
	}

	fmt.Fprintf(stdout, "已构建 %s -> %s (sha256=%s)\n", target, artPath, sha[:16])
	return nil
}

func cmdSign(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	keyPath := fs.String("key", "", "path to base64-encoded 64-byte Ed25519 private key")
	keyID := fs.String("key-id", "dev-local-v1", "signing keyId recorded in manifest.sig")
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
		if err := os.WriteFile(prefix+".priv", []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
			return err
		}
		if err := os.WriteFile(prefix+".pub", []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o644); err != nil {
			return err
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
	rawManifest, err := os.ReadFile(filepath.Join(absDir, "manifest.json"))
	if err != nil {
		return fmt.Errorf("读取 manifest.json 失败：%w", err)
	}
	if _, err := pluginapi.ParseManifest(rawManifest); err != nil {
		return fmt.Errorf("manifest.json 校验失败，拒绝签名：%w", err)
	}
	sigRaw, err := trust.SignManifest(rawManifest, strings.TrimSpace(*keyID), ed25519.PrivateKey(privBytes))
	if err != nil {
		return err
	}
	sigRaw = append(sigRaw, '\n')
	if err := os.WriteFile(filepath.Join(absDir, "manifest.sig"), sigRaw, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "已签发 %s (keyId=%s)\n", filepath.Join(absDir, "manifest.sig"), strings.TrimSpace(*keyID))
	return nil
}
