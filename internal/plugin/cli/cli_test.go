package plugincli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/trust"
)

func runCLI(args ...string) (string, string, int) {
	var out, errBuf bytes.Buffer
	code := Run(args, &out, &errBuf)
	return out.String(), errBuf.String(), code
}

func TestCLIGoFullLifecyclePackInstallDevAndRejectsNode(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Clean(filepath.Join(wd, "..", "..", "..", "pkg"))

	// 1. 已移除的 --runtime 标志必须被拒绝，init 默认直接生成 Go 原生二进制 v2 脚手架。
	if _, errOut, code := runCLI("init", "--runtime=node", filepath.Join(t.TempDir(), "bad-node")); code == 0 || !strings.Contains(errOut, "runtime") {
		t.Fatalf("init --runtime=node 必须作为未知参数被拒绝：code=%d err=%s", code, errOut)
	}

	plugDir := filepath.Join(t.TempDir(), "go-sample")
	dataDir := t.TempDir()
	keyPrefix := filepath.Join(t.TempDir(), "gokey-full")
	if out, errOut, code := runCLI("init", "--id", "com.example.gohello", "--name", "Go Hello", "--sdk-replace", pkgDir, plugDir); code != 0 {
		t.Fatalf("默认 init 失败 code=%d out=%s err=%s", code, out, errOut)
	}

	// 2. 增加隔离 HTML WebView 静态资源 ui/index.html 与 ui/app.css，验证 build 同步扫描并回写 uiAssets。
	if err := os.MkdirAll(filepath.Join(plugDir, "ui"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugDir, "ui", "index.html"), []byte("<!doctype html><html><body>ok</body></html>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugDir, "ui", "app.css"), []byte("body { color: var(--plume-ink); }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := runCLI("build", plugDir); code != 0 {
		t.Fatalf("go build 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	updatedManifest := mustParseManifestFile(t, filepath.Join(plugDir, "manifest.json"))
	target := runtime.GOOS + "-" + runtime.GOARCH
	artRel := "bin/" + target + "/plugin"
	if runtime.GOOS == "windows" {
		artRel += ".exe"
	}
	artEntry, ok := updatedManifest.Artifacts[target]
	if !ok || artEntry.Path != artRel || artEntry.SHA256 == "" || artEntry.Size <= 0 {
		t.Fatalf("build 未正确回写 artifacts[%s]：got=%+v", target, artEntry)
	}
	if len(updatedManifest.UIAssets) != 2 || updatedManifest.UIAssets[0].Path != "ui/app.css" || updatedManifest.UIAssets[1].Path != "ui/index.html" {
		t.Fatalf("build 未正确回写 uiAssets：%+v", updatedManifest.UIAssets)
	}
	assertBuildMeta(t, filepath.Join(plugDir, "dist", "build.json"), DefaultSDKVersion, "native-bin")

	// 3. sign --gen-key 与 sign 使用 v2 签名域签发 manifest.sig，并经 check --require-sig 通过。
	if out, errOut, code := runCLI("sign", "--gen-key", keyPrefix); code != 0 {
		t.Fatalf("gen-key 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := runCLI("sign", "--key", keyPrefix+".priv", "--key-id", "dev-go-v2", plugDir); code != 0 {
		t.Fatalf("sign 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	verifyManifestSigV2(t, filepath.Join(plugDir, "manifest.json"), filepath.Join(plugDir, "manifest.sig"), keyPrefix+".pub", "dev-go-v2")
	if out, errOut, code := runCLI("check", "--require-sig", plugDir); code != 0 {
		t.Fatalf("check --require-sig 失败 code=%d out=%s err=%s", code, out, errOut)
	}

	// 4. pack 确定性归档校验（纳入 .mcp.json、skills/、ui/、bin/<target>/plugin、dist/build.json 等）。
	if err := os.WriteFile(filepath.Join(plugDir, ".mcp.json"), []byte(`{"mcpServers":{}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(plugDir, "skills", "demo"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugDir, "skills", "demo", "SKILL.md"), []byte("# Demo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := runCLI("pack", plugDir); code != 0 || !strings.Contains(out, "sha256=") {
		t.Fatalf("首次 pack 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	relJSONPath := filepath.Join(plugDir, "release", "com.example.gohello", "release.json")
	sum1 := mustReadPackSummary(t, relJSONPath)
	if out, errOut, code := runCLI("pack", plugDir); code != 0 {
		t.Fatalf("二次 pack 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	sum2 := mustReadPackSummary(t, relJSONPath)
	if sum1.SHA256 == "" || sum1.SHA256 != sum2.SHA256 {
		t.Fatalf("pack 必须产出确定性 tar.gz：first=%s second=%s", sum1.SHA256, sum2.SHA256)
	}
	archivePath := filepath.Join(plugDir, "release", "com.example.gohello", sum1.Archive)
	entries := mustListTarGzEntries(t, archivePath)
	for _, want := range []string{"manifest.json", "manifest.sig", artRel, "dist/build.json", "ui/index.html", "ui/app.css", "README.md", ".mcp.json", "skills/demo/SKILL.md"} {
		if !entries[want] {
			t.Fatalf("tar.gz 缺少应纳入文件 %q，实际条目：%v", want, entries)
		}
	}

	// 5. install 原子落盘至 <DataDir>/local-plugins/<id>。
	if out, errOut, code := runCLI("install", "--data-dir", dataDir, plugDir); code != 0 {
		t.Fatalf("install 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	installedDir := filepath.Join(dataDir, "local-plugins", "com.example.gohello")
	for _, rel := range []string{"manifest.json", artRel, "ui/index.html", "ui/app.css"} {
		if _, err := os.Stat(filepath.Join(installedDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("install 缺少文件 %s：%v", rel, err)
		}
	}

	// 6. dev --once 完成 build+check+install 至默认信任的 local-plugins，不再生成 trusted-local.json。
	if out, errOut, code := runCLI("dev", "--once", "--data-dir", dataDir, plugDir); code != 0 {
		t.Fatalf("dev --once 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "trusted-local.json")); !os.IsNotExist(err) {
		t.Fatalf("dev --once 不应再写入 trusted-local.json，got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(installedDir, "manifest.json")); err != nil {
		t.Fatalf("dev --once 未更新 installedDir/manifest.json：%v", err)
	}

	// 7. 负例安全拦截：禁止目录树符号链接。
	if runtime.GOOS != "windows" {
		symPath := filepath.Join(plugDir, "ui", "escape.html")
		if err := os.Symlink(filepath.Join(plugDir, "manifest.json"), symPath); err != nil {
			t.Fatal(err)
		}
		if _, _, code := runCLI("check", plugDir); code == 0 {
			t.Fatal("check 必须拦截目录树中的符号链接")
		}
		_ = os.Remove(symPath)
	}
}

func TestCLIGoTrackInitTestBuildSignAndCheck(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Clean(filepath.Join(wd, "..", "..", "..", "pkg"))

	plugDir := filepath.Join(t.TempDir(), "hello-go")
	keyPrefix := filepath.Join(t.TempDir(), "gokey")

	// 1. init 生成 Go 原生 v2 清单、pluginsdk.NewV2 main.go 与 plugintest main_test.go。
	if out, errOut, code := runCLI("init", "--id", "com.example.hello", "--name", "Hello Go", "--sdk-replace", pkgDir, plugDir); code != 0 {
		t.Fatalf("init 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	parsedManifest := mustParseManifestFile(t, filepath.Join(plugDir, "manifest.json"))
	if parsedManifest.ManifestVersion != pluginapi.ManifestVersion ||
		parsedManifest.API != pluginapi.V2_0Range ||
		parsedManifest.Runtime != pluginapi.RuntimeNativeBin ||
		parsedManifest.Activation.Mode != pluginapi.ActivationOnDemand {
		t.Fatalf("Go init manifest 字段不符合预期：%+v", parsedManifest)
	}
	mainSrc, err := os.ReadFile(filepath.Join(plugDir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"pluginsdk.NewV2", "pluginapi.V2_0Range", `srv.Tool("ping"`, "pluginsdk.ToolRun"} {
		if !strings.Contains(string(mainSrc), want) {
			t.Fatalf("init 生成的 main.go 缺少符号 %q", want)
		}
	}
	testSrc, err := os.ReadFile(filepath.Join(plugDir, "main_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest", "plugintest.New", `CallTool("ping"`} {
		if !strings.Contains(string(testSrc), want) {
			t.Fatalf("init 生成的 main_test.go 缺少 plugintest 符号 %q", want)
		}
	}

	// 2. test 自动执行 GOWORK=off go test ./... 验证 plugintest 假宿主单测通过。
	if out, errOut, code := runCLI("test", plugDir); code != 0 {
		t.Fatalf("Go 轨道 test 失败 code=%d out=%s err=%s", code, out, errOut)
	}

	// 3. build 零 cgo 编译并自动回写 SHA-256 与 dist/build.json。
	if out, errOut, code := runCLI("build", "--sdk-version", DefaultSDKVersion, plugDir); code != 0 {
		t.Fatalf("Go build 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	assertBuildMeta(t, filepath.Join(plugDir, "dist", "build.json"), DefaultSDKVersion, "native-bin")

	// 4. sign 使用 v2 签名域签发 manifest.sig 并由 check --require-sig 通过。
	if out, errOut, code := runCLI("sign", "--gen-key", keyPrefix); code != 0 {
		t.Fatalf("gen-key 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	if out, errOut, code := runCLI("sign", "--key", keyPrefix+".priv", "--key-id", "dev-go-v2", plugDir); code != 0 {
		t.Fatalf("sign 失败 code=%d out=%s err=%s", code, out, errOut)
	}
	verifyManifestSigV2(t, filepath.Join(plugDir, "manifest.json"), filepath.Join(plugDir, "manifest.sig"), keyPrefix+".pub", "dev-go-v2")
	if out, errOut, code := runCLI("check", "--require-sig", plugDir); code != 0 || !strings.Contains(out, "com.example.hello") {
		t.Fatalf("Go check --require-sig 失败 code=%d out=%s err=%s", code, out, errOut)
	}

	// 5. 篡改二进制后 check 必须拦截，非法跨平台目标与覆写私钥均须拦截。
	target := runtime.GOOS + "-" + runtime.GOARCH
	binPath := filepath.Join(plugDir, "bin", target, "plugin")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	if err := os.WriteFile(binPath, []byte("tampered"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := runCLI("check", plugDir); code == 0 || !strings.Contains(errOut, "SHA-256") {
		t.Fatalf("篡改二进制后 check 必须拦截：code=%d err=%s", code, errOut)
	}
	if _, _, code := runCLI("build", "--os", "../../evil", "--arch", "amd64", plugDir); code == 0 {
		t.Fatal("build 必须拦截路径穿越目标平台")
	}
	if _, _, code := runCLI("sign", "--gen-key", keyPrefix); code == 0 {
		t.Fatal("gen-key 必须拒绝覆写已存在的私钥文件")
	}
}

func TestCLILinkCommand(t *testing.T) {
	dataDir := t.TempDir()
	binDir := t.TempDir()
	binA := filepath.Join(binDir, "plume-bin-a")
	if err := os.WriteFile(binA, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	wantPath := filepath.Join(dataDir, "bin", "plume-plugin")
	if runtime.GOOS == "windows" {
		wantPath += ".cmd"
	}

	// 1. link --data-dir --bin 生成命令入口，并支持附带插件目录输出 PLUME_PLUGIN_PATHS 提示。
	plugDir := filepath.Join(t.TempDir(), "sample-plugin")
	out, errOut, code := runCLI("link", "--data-dir", dataDir, "--bin", binA, plugDir)
	if code != 0 {
		t.Fatalf("link 子命令执行失败 code=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(out, wantPath) || !strings.Contains(out, "PLUME_PLUGIN_PATHS=") {
		t.Fatalf("link 输出缺少预期路径或开发提示：%s", out)
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("link 未生成目标入口 %q：%v", wantPath, err)
	}

	// 2. 不存在的可执行文件路径必须返回非零退出码。
	if _, _, code := runCLI("link", "--data-dir", dataDir, "--bin", filepath.Join(binDir, "missing-bin")); code == 0 {
		t.Fatal("link 面对不存在的目标必须失败")
	}

	// 3. POSIX 特殊字符路径经 link 子命令生成防注入单引号脚本。
	if runtime.GOOS != "windows" {
		trickyBin := filepath.Join(t.TempDir(), "bin$(id)'test")
		if err := os.WriteFile(trickyBin, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		linkData := t.TempDir()
		if _, errOut, code := runCLI("link", "--data-dir", linkData, "--bin", trickyBin); code != 0 {
			t.Fatalf("link 合法特殊字符路径失败：%s", errOut)
		}
		shimRaw, err := os.ReadFile(filepath.Join(linkData, "bin", "plume-plugin"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(shimRaw), `'\''`) || strings.Contains(string(shimRaw), `exec "`) {
			t.Fatalf("link 生成的 sh 脚本必须使用单引号防命令注入：%s", string(shimRaw))
		}
	}
}

func mustParseManifestFile(t *testing.T, path string) pluginapi.Manifest {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", path, err)
	}
	m, err := pluginapi.ParseManifest(raw)
	if err != nil {
		t.Fatalf("解析 %s 失败：%v", path, err)
	}
	return m
}

func assertBuildMeta(t *testing.T, path, wantSDK, wantRuntime string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", path, err)
	}
	var bm buildMetaFile
	if err := json.Unmarshal(raw, &bm); err != nil {
		t.Fatalf("解析 %s 失败：%v", path, err)
	}
	if bm.SDKVersion != wantSDK || bm.Runtime != wantRuntime || strings.TrimSpace(bm.BuiltAt) == "" {
		t.Fatalf("dist/build.json 字段不符合预期：%+v", bm)
	}
}

func mustReadPackSummary(t *testing.T, path string) packSummary {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 release.json 失败：%v", err)
	}
	var sum packSummary
	if err := json.Unmarshal(raw, &sum); err != nil {
		t.Fatalf("解析 release.json 失败：%v", err)
	}
	return sum
}

func mustListTarGzEntries(t *testing.T, archivePath string) map[string]bool {
	t.Helper()
	f, err := os.Open(archivePath)
	if err != nil {
		t.Fatalf("打开归档失败：%v", err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("解压 gzip 失败：%v", err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	out := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("读取 tar 失败：%v", err)
		}
		if !pluginapi.IsSafeRelativePath(hdr.Name) {
			t.Fatalf("归档包含非法穿越路径：%q", hdr.Name)
		}
		out[hdr.Name] = true
	}
	return out
}

func verifyManifestSigV2(t *testing.T, manifestPath, sigPath, pubPath, wantKeyID string) {
	t.Helper()
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("读取 manifest.json 失败：%v", err)
	}
	rawSig, err := os.ReadFile(sigPath)
	if err != nil {
		t.Fatalf("读取 manifest.sig 失败：%v", err)
	}
	rawPub, err := os.ReadFile(pubPath)
	if err != nil {
		t.Fatalf("读取公钥失败：%v", err)
	}
	pubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(rawPub)))
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		t.Fatalf("解码公钥失败：%v", err)
	}
	var sf trust.SignatureFile
	if err := json.Unmarshal(rawSig, &sf); err != nil {
		t.Fatalf("解析 manifest.sig 失败：%v", err)
	}
	if sf.Alg != "Ed25519" || sf.KeyID != wantKeyID {
		t.Fatalf("签名元数据不匹配：%+v", sf)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(sf.Sig)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		t.Fatalf("解码 Ed25519 签名失败：%v", err)
	}
	msgV2 := append([]byte(pluginapi.ManifestSignatureDomainV2), rawManifest...)
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), msgV2, sigBytes) {
		t.Fatal("manifest.sig 未通过 v2 签名域 Ed25519 验签")
	}
	wrongDomain := strings.Replace(pluginapi.ManifestSignatureDomainV2, "2", "1", 1)
	if ed25519.Verify(ed25519.PublicKey(pubBytes), append([]byte(wrongDomain), rawManifest...), sigBytes) {
		t.Fatal("manifest.sig 不应通过旧签名域验签")
	}
}
