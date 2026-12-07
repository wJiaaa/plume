// cli_init_check.go 实现 plume-plugin 的 init（双轨脚手架）、check（严格 v2 静态与哈希校验）与 test 子命令。
package plugincli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/trust"
)

type checkSummary struct {
	Manifest          pluginapi.Manifest
	ManifestSHA256    string
	ArtifactSHA256    string
	UIAssetsDigest    string
	VerifiedArtifacts int
	VerifiedUIAssets  int
}

func cmdInit(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	runtimeFlag := fs.String("runtime", "node", "plugin runtime track: node (default) or go")
	idFlag := fs.String("id", "", "plugin id (e.g. com.example.hello)")
	nameFlag := fs.String("name", "", "display name")
	sdkDirFlag := fs.String("sdk-replace", "", "optional local path to plume/pkg for offline Go development")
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

	track := strings.ToLower(strings.TrimSpace(*runtimeFlag))
	switch track {
	case "", "node":
		if err := initNodeProject(absDir, pluginID, displayName, baseSlug); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "已初始化 Node+HTML v2 插件项目 %s（ID: %s）\n", absDir, pluginID)
		return nil
	case "go", string(pluginapi.RuntimeNativeBin):
		if err := initGoProject(absDir, pluginID, displayName, baseSlug, *sdkDirFlag); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "已初始化 Go 原生 v2 插件项目 %s（ID: %s）\n", absDir, pluginID)
		return nil
	default:
		return fmt.Errorf("不支持的 --runtime=%q（仅支持 node 或 go）", *runtimeFlag)
	}
}

func cmdCheck(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	strictSig := fs.Bool("require-sig", false, "require valid manifest.sig syntax")
	strictI18n := fs.Bool("strict-i18n", false, "fail check when hardcoded Chinese strings are found outside messages catalogs")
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
	sum, err := checkPluginDir(absDir, *strictSig)
	if err != nil {
		return err
	}
	violations, ierr := CheckPluginI18n(absDir)
	if ierr != nil {
		return ierr
	}
	if verr := formatI18nViolations(violations); verr != nil {
		if *strictI18n {
			return verr
		}
		fmt.Fprintf(stdout, "WARN i18n: %v\n", verr)
	}
	fmt.Fprintf(stdout, "OK  %s@%s（runtime=%s，已核验 %d 个产物、%d 个 UI 资源）\n",
		sum.Manifest.ID, sum.Manifest.Version, sum.Manifest.Runtime, sum.VerifiedArtifacts, sum.VerifiedUIAssets)
	return nil
}

func checkPluginDir(absDir string, requireSig bool) (checkSummary, error) {
	if err := checkNoSymlinksInTree(absDir); err != nil {
		return checkSummary{}, err
	}
	m, rawManifest, err := readManifestFromDir(absDir)
	if err != nil {
		return checkSummary{}, err
	}

	var primaryArtSHA string
	if m.Runtime == pluginapi.RuntimeNode {
		if err := verifyNodeDistClean(absDir); err != nil {
			return checkSummary{}, err
		}
		_, sha, err := trust.VerifyArtifactFile(absDir, m)
		if err != nil {
			return checkSummary{}, fmt.Errorf("Node 产物 SHA-256 校验失败：%w", err)
		}
		primaryArtSHA = sha
	} else if _, hasCurrent := m.Artifacts[trust.CurrentPlatform()]; hasCurrent {
		_, sha, err := trust.VerifyArtifactFile(absDir, m)
		if err != nil {
			return checkSummary{}, fmt.Errorf("当前平台产物 SHA-256 校验失败：%w", err)
		}
		primaryArtSHA = sha
	}

	verifiedArtifacts, fallbackSHA, err := verifyAllDeclaredArtifacts(absDir, m)
	if err != nil {
		return checkSummary{}, err
	}
	if primaryArtSHA == "" {
		primaryArtSHA = fallbackSHA
	}

	uiDigest, err := trust.VerifyUIAssets(absDir, m.UIAssets)
	if err != nil {
		return checkSummary{}, fmt.Errorf("UI 资源 SHA-256 校验失败：%w", err)
	}

	if err := verifyBuildMetaIfPresent(absDir); err != nil {
		return checkSummary{}, err
	}
	if err := verifyManifestSigIfPresent(absDir, requireSig); err != nil {
		return checkSummary{}, err
	}

	return checkSummary{
		Manifest:          m,
		ManifestSHA256:    bytesSHA256(rawManifest),
		ArtifactSHA256:    primaryArtSHA,
		UIAssetsDigest:    uiDigest,
		VerifiedArtifacts: verifiedArtifacts,
		VerifiedUIAssets:  len(m.UIAssets),
	}, nil
}

func verifyAllDeclaredArtifacts(absDir string, m pluginapi.Manifest) (int, string, error) {
	if len(m.Artifacts) == 0 {
		return 0, "", errors.New("manifest.json 未声明任何有效运行产物")
	}
	maxBytes := trust.MaxBinaryBytes
	if m.Runtime == pluginapi.RuntimeNode {
		maxBytes = int64(pluginapi.MaxNodeBundleBytes)
	}
	targets := make([]string, 0, len(m.Artifacts))
	for target := range m.Artifacts {
		targets = append(targets, target)
	}
	sort.Strings(targets)

	var firstSHA string
	for _, target := range targets {
		art := m.Artifacts[target]
		if err := trust.CheckArtifactPathNoSymlink(absDir, art.Path); err != nil {
			return 0, "", fmt.Errorf("目标 %s 产物路径非法：%w", target, err)
		}
		fullPath := filepath.Join(absDir, filepath.FromSlash(art.Path))
		gotSHA, gotSize, err := fileSHA256AndSize(fullPath)
		if err != nil {
			return 0, "", fmt.Errorf("目标 %s 缺少构建产物 %s（请先执行 plume-plugin build）：%w", target, art.Path, err)
		}
		if gotSize < 1 || gotSize > maxBytes {
			return 0, "", fmt.Errorf("目标 %s 产物大小越界：%d 字节（上限 %d）", target, gotSize, maxBytes)
		}
		if art.Size > 0 && gotSize != art.Size {
			return 0, "", fmt.Errorf("目标 %s 产物大小不匹配：manifest=%d actual=%d", target, art.Size, gotSize)
		}
		if gotSHA != art.SHA256 {
			return 0, "", fmt.Errorf("目标 %s 产物 SHA-256 不匹配：manifest=%s actual=%s", target, art.SHA256, gotSHA)
		}
		if firstSHA == "" {
			firstSHA = gotSHA
		}
	}
	return len(targets), firstSHA, nil
}

func verifyBuildMetaIfPresent(absDir string) error {
	buildJSONPath := filepath.Join(absDir, "dist", "build.json")
	binfo, err := os.Lstat(buildJSONPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("检查 dist/build.json 失败：%w", err)
	}
	if !binfo.Mode().IsRegular() || binfo.Mode()&os.ModeSymlink != 0 || binfo.Size() > 64*1024 {
		return errors.New("dist/build.json 必须是 ≤64KiB 的普通非符号链接文件")
	}
	rawBuild, err := os.ReadFile(buildJSONPath)
	if err != nil {
		return fmt.Errorf("读取 dist/build.json 失败：%w", err)
	}
	var bm struct {
		SDKVersion string `json:"sdkVersion"`
	}
	if err := json.Unmarshal(rawBuild, &bm); err != nil || strings.TrimSpace(bm.SDKVersion) == "" {
		return errors.New("dist/build.json 格式非法或缺少 sdkVersion 字段")
	}
	return nil
}

func verifyManifestSigIfPresent(absDir string, requireSig bool) error {
	sigPath := filepath.Join(absDir, "manifest.sig")
	sinfo, err := os.Lstat(sigPath)
	if err != nil {
		if os.IsNotExist(err) {
			if requireSig {
				return errors.New("缺少 manifest.sig（--require-sig 已开启）")
			}
			return nil
		}
		return fmt.Errorf("检查 manifest.sig 失败：%w", err)
	}
	if !sinfo.Mode().IsRegular() || sinfo.Mode()&os.ModeSymlink != 0 || sinfo.Size() > trust.MaxSignatureBytes {
		return errors.New("manifest.sig 必须是 ≤1KiB 的普通非符号链接文件")
	}
	sigRaw, err := os.ReadFile(sigPath)
	if err != nil {
		return fmt.Errorf("读取 manifest.sig 失败：%w", err)
	}
	if _, err := trust.VerifySignatureSyntax(sigRaw); err != nil {
		return fmt.Errorf("manifest.sig 严格校验失败：%w", err)
	}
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
	m, _, err := readManifestFromDir(absDir)
	if err != nil {
		return err
	}
	switch m.Runtime {
	case pluginapi.RuntimeNativeBin:
		goArgs := append([]string{"test", "./..."}, extra...)
		cmd := exec.Command("go", goArgs...)
		cmd.Dir = absDir
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		return cmd.Run()
	case pluginapi.RuntimeNode:
		return runNodePluginTests(absDir, extra, stdout, stderr)
	default:
		return fmt.Errorf("不支持的插件运行轨道 %q", m.Runtime)
	}
}

func runNodePluginTests(absDir string, extra []string, stdout, stderr io.Writer) error {
	if _, err := exec.LookPath("node"); err != nil {
		return errors.New("未找到 node 可执行文件，请安装 Node.js >= 22 后重试")
	}
	for _, pattern := range []string{"*.test.mjs", "*.test.js"} {
		matches, err := filepath.Glob(filepath.Join(absDir, "test", pattern))
		if err != nil {
			return err
		}
		if len(matches) > 0 {
			sort.Strings(matches)
			nodeArgs := []string{"--test"}
			for _, full := range matches {
				if rel, rerr := filepath.Rel(absDir, full); rerr == nil {
					nodeArgs = append(nodeArgs, filepath.ToSlash(rel))
				} else {
					nodeArgs = append(nodeArgs, full)
				}
			}
			nodeArgs = append(nodeArgs, extra...)
			cmd := exec.Command("node", nodeArgs...)
			cmd.Dir = absDir
			cmd.Stdout = stdout
			cmd.Stderr = stderr
			return cmd.Run()
		}
	}
	if hasPackageTestScript(absDir) {
		if _, err := exec.LookPath("npm"); err == nil {
			npmArgs := []string{"test"}
			if len(extra) > 0 {
				npmArgs = append(npmArgs, "--")
				npmArgs = append(npmArgs, extra...)
			}
			cmd := exec.Command("npm", npmArgs...)
			cmd.Dir = absDir
			cmd.Stdout = stdout
			cmd.Stderr = stderr
			return cmd.Run()
		}
	}
	nodeArgs := append([]string{"--test"}, extra...)
	cmd := exec.Command("node", nodeArgs...)
	cmd.Dir = absDir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

func hasPackageTestScript(absDir string) bool {
	raw, err := os.ReadFile(filepath.Join(absDir, "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return false
	}
	script := strings.TrimSpace(pkg.Scripts["test"])
	return script != "" && !strings.Contains(script, "no test specified")
}
