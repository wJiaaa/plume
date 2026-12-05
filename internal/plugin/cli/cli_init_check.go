// cli_init_check.go 实现 plume-plugin 的 init、check 与 test 子命令。
package plugincli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/trust"
)

func cmdInit(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	idFlag := fs.String("id", "", "plugin id (e.g. com.example.hello)")
	nameFlag := fs.String("name", "", "display name")
	sdkDirFlag := fs.String("sdk-replace", "", "optional local path to plume/pkg for offline development")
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
	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return err
	}

	baseSlug := sanitizeSlug(filepath.Base(absDir))
	pluginID := strings.TrimSpace(*idFlag)
	if pluginID == "" {
		pluginID = "com.example." + baseSlug
	}
	displayName := strings.TrimSpace(*nameFlag)
	if displayName == "" {
		displayName = filepath.Base(absDir)
	}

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
		API:             pluginapi.V1_1Range,
		Artifacts: map[string]pluginapi.Artifact{
			target: {
				Path:   artPath,
				SHA256: strings.Repeat("0", 64),
			},
		},
		Tools: []pluginapi.ToolDef{{
			Name:        "ping",
			Title:       "Ping",
			Description: "Sample ping tool",
			InputSchema: pluginapi.ObjectSpec{
				Type:       "object",
				Properties: map[string]pluginapi.FieldSpec{"message": {Type: "string"}},
				Required:   []string{},
			},
			OutputSchema: pluginapi.ObjectSpec{
				Type:       "object",
				Properties: map[string]pluginapi.FieldSpec{"reply": {Type: "string"}},
				Required:   []string{"reply"},
			},
		}},
		Hooks:        []pluginapi.Hook{},
		Capabilities: []pluginapi.Capability{pluginapi.CapUIPublish},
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
	if rep := strings.TrimSpace(*sdkDirFlag); rep != "" {
		if strings.ContainsAny(rep, "\r\n\x00") {
			return errors.New("--sdk-replace 路径不得包含换行或控制字符")
		}
		fmt.Fprintf(&goMod, "\nreplace github.com/wJiaaa/plume/pkg => %s\n", filepath.ToSlash(rep))
	}

	mainSrc := fmt.Sprintf(`package main

import (
	"context"
	"encoding/json"
	"log"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func main() {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      %q,
		Version: "0.1.0",
		API:     pluginapi.V1_1Range,
	})
	_ = srv.ToolWithSchema("ping", pluginapi.ObjectSpec{
		Type:       "object",
		Properties: map[string]pluginapi.FieldSpec{"message": {Type: "string"}},
		Required:   []string{},
	}, func(_ context.Context, call pluginapi.ToolCall, _ pluginsdk.Host) (pluginapi.ToolResult, error) {
		var in struct {
			Message string `+"`json:\"message\"`"+`
		}
		_ = json.Unmarshal(call.Input, &in)
		out, _ := json.Marshal(map[string]string{"reply": "pong:" + in.Message})
		return pluginapi.ToolResult{Output: out}, nil
	})
	if err := srv.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
`, pluginID)

	readmeSrc := fmt.Sprintf("# %s\n\nPlume 原生插件（ID：`%s`）。\n\n## 构建与校验\n\n```bash\nplume-plugin build .\nplume-plugin check .\n```\n", displayName, pluginID)
	buildMeta := fmt.Sprintf("{\n  \"sdkVersion\": %q\n}\n", DefaultSDKVersion)

	files := map[string]string{
		"go.mod":          goMod.String(),
		"main.go":         mainSrc,
		"manifest.json":   string(manifestBytes),
		"README.md":       readmeSrc,
		"dist/build.json": buildMeta,
	}
	for rel, content := range files {
		full := filepath.Join(absDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "已初始化插件项目 %s（ID: %s）\n", absDir, pluginID)
	return nil
}

func cmdCheck(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	strictSig := fs.Bool("require-sig", false, "require valid manifest.sig syntax")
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

	rawManifest, err := os.ReadFile(filepath.Join(absDir, "manifest.json"))
	if err != nil {
		return fmt.Errorf("读取 manifest.json 失败：%w", err)
	}
	m, err := pluginapi.ParseManifest(rawManifest)
	if err != nil {
		return fmt.Errorf("manifest.json 校验失败：%w", err)
	}

	verifiedArtifacts := 0
	for plat, art := range m.Artifacts {
		if err := trust.CheckArtifactPathNoSymlink(absDir, art.Path); err != nil {
			return fmt.Errorf("平台 %s 产物路径非法：%w", plat, err)
		}
		fullBin := filepath.Join(absDir, filepath.FromSlash(art.Path))
		if _, err := os.Stat(fullBin); err != nil {
			return fmt.Errorf("平台 %s 缺少构建产物 %s（请先执行 plume-plugin build）", plat, art.Path)
		}
		gotSHA, err := fileSHA256(fullBin)
		if err != nil {
			return err
		}
		if gotSHA != art.SHA256 {
			return fmt.Errorf("平台 %s 二进制 SHA-256 不匹配：manifest=%s actual=%s", plat, art.SHA256, gotSHA)
		}
		verifiedArtifacts++
	}
	if verifiedArtifacts == 0 {
		return errors.New("manifest.json 未声明任何有效平台构建产物")
	}

	// 校验 dist/build.json（若存在必须为普通非软链合法 JSON 且声明 sdkVersion）。
	buildJSONPath := filepath.Join(absDir, "dist", "build.json")
	if binfo, err := os.Lstat(buildJSONPath); err == nil {
		if !binfo.Mode().IsRegular() || binfo.Mode()&os.ModeSymlink != 0 || binfo.Size() > 64*1024 {
			return errors.New("dist/build.json 必须是 ≤64KiB 的普通非符号链接文件")
		}
		rawBuild, rerr := os.ReadFile(buildJSONPath)
		if rerr != nil {
			return fmt.Errorf("读取 dist/build.json 失败：%w", rerr)
		}
		var bm struct {
			SDKVersion string `json:"sdkVersion"`
		}
		if uerr := json.Unmarshal(rawBuild, &bm); uerr != nil || strings.TrimSpace(bm.SDKVersion) == "" {
			return errors.New("dist/build.json 格式非法或缺少 sdkVersion 字段")
		}
	}

	sigPath := filepath.Join(absDir, "manifest.sig")
	if sinfo, err := os.Lstat(sigPath); err == nil {
		if !sinfo.Mode().IsRegular() || sinfo.Mode()&os.ModeSymlink != 0 || sinfo.Size() > trust.MaxSignatureBytes {
			return errors.New("manifest.sig 必须是 ≤1KiB 的普通非符号链接文件")
		}
		sigRaw, rerr := os.ReadFile(sigPath)
		if rerr != nil {
			return fmt.Errorf("读取 manifest.sig 失败：%w", rerr)
		}
		if _, serr := trust.VerifySignatureSyntax(sigRaw); serr != nil {
			return fmt.Errorf("manifest.sig 严格校验失败：%w", serr)
		}
	} else if *strictSig {
		return errors.New("缺少 manifest.sig（--require-sig 已开启）")
	}

	fmt.Fprintf(stdout, "OK  %s@%s（已核验 %d 个平台二进制 SHA-256）\n", m.ID, m.Version, verifiedArtifacts)
	return nil
}

func cmdTest(args []string, stdout, stderr io.Writer) error {
	dir := "."
	var extra []string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		dir = args[0]
		extra = args[1:]
	} else {
		extra = args
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	goArgs := append([]string{"test", "./..."}, extra...)
	cmd := exec.Command("go", goArgs...)
	cmd.Dir = absDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sanitizeSlug(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "plugin"
	}
	return out
}
