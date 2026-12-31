// installer.go 定义跨平台原子安装器公共接口、Linux 多文件安装路径识别及 macOS / Windows / Linux 三端事务替换与失败回滚核心实现。
package ota

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/infra/storage/atomicfile"
)

// InstallRequest 描述一次原子安装替换的目标路径、已验签更新包路径、重启策略与可注入测试钩子。
type InstallRequest struct {
	// TargetPath 是本地待替换路径：macOS 为 Plume.app 目录，Windows 为应用根目录，Linux 为安装目录、可执行文件或 AppImage。
	TargetPath string
	// AppImagePath 可选：Linux 环境下覆盖目标路径的 AppImage 文件绝对路径（默认由平台安装器读取 APPIMAGE）。
	AppImagePath string
	// ExecutableName 可选：Windows 目录下用于热重启的主可执行文件名（默认 Plume.exe / plume.exe）。
	ExecutableName string
	// PackagePath 是已通过 SHA-256 + Ed25519 双重验签的本地更新包路径。
	PackagePath string
	// PackageFormat 标识更新包归档格式（tar 或 tar.zst）。
	PackageFormat ArchiveFormat
	// WorkDir 是解包 staging 临时目录（为空时自动创建于目标同卷父目录）。
	WorkDir string
	// Relaunch 为 true 时在原子替换成功后拉起新版本进程。
	Relaunch bool
	// RelaunchArgs 是拉起新进程时透传的命令行参数。
	RelaunchArgs []string
	// WaitPID 非零时，macOS 安装器在旧进程运行期仅完成解包、验签与同卷暂存，
	// 待该 PID 完全退出后再执行 .app 原子替换并以不带 -n 的 open 拉起新版本，避免程序坞出现第二个图标。
	WaitPID int
	// FailureMarker 可选：macOS 退出后替换没做成时由外部脚本创建的记号文件，供下次启动提示用户。
	FailureMarker string
	// CodeSignVerifier 可选：macOS 签名核验钩子（为 nil 时使用平台默认 codesign --verify --deep --strict）。
	CodeSignVerifier func(appPath string) error
	// ProcessLauncher 可选：新进程拉起钩子（为 nil 时使用平台默认无阻塞重启实现）。
	ProcessLauncher func(launchPath string, args []string) error
	// RenameOp 可选：原子重命名实现钩子（为 nil 时默认使用 atomicfile.RenameWithRetry，单测可注入模拟故障触发回滚）。
	RenameOp func(src, dst string) error
}

// Installer 定义跨平台原子安装替换与历史残留备份清理契约。
type Installer interface {
	Install(ctx context.Context, req InstallRequest) error
	CleanupPendingOldFiles(targetPath string) error
}

type darwinDeferredSwapRequest struct {
	WaitPID       int
	TargetApp     string
	StagedNewApp  string
	FailureMarker string
	Relaunch      bool
	RelaunchArgs  []string
}

type installerHooks struct {
	verifyCodeSign func(appPath string) error
	launchProcess  func(launchPath string, args []string) error
	rename         func(src, dst string) error
	deferReplace   func(req darwinDeferredSwapRequest) error
}

func resolveHooks(req InstallRequest, defVerify func(string) error, defLaunch func(string, []string) error) installerHooks {
	verify := req.CodeSignVerifier
	if verify == nil {
		verify = defVerify
	}
	launch := req.ProcessLauncher
	if launch == nil {
		launch = defLaunch
	}
	rename := req.RenameOp
	if rename == nil {
		rename = atomicfile.RenameWithRetry
	}
	return installerHooks{
		verifyCodeSign: verify,
		launchProcess:  launch,
		rename:         rename,
	}
}

// installDarwinBundle 执行 macOS .app 事务安装：
// staging 解包 → Bundle 完整性与 codesign 校验 → 同卷暂存 → 旧 .app 备份为 .prev → 原子替换 → 失败自动回滚 → 拉起新进程。
func installDarwinBundle(ctx context.Context, req InstallRequest, hooks installerHooks) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	targetApp := filepath.Clean(strings.TrimSpace(req.TargetPath))
	if targetApp == "" || !strings.HasSuffix(strings.ToLower(targetApp), ".app") {
		return fmt.Errorf("ota/darwin: target path must be an .app bundle, got %q", req.TargetPath)
	}
	parentDir := filepath.Dir(targetApp)
	if err := checkDarwinTargetPath(targetApp); err != nil {
		return err
	}
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return fmt.Errorf("ota/darwin: ensure parent dir: %w", err)
	}
	if err := checkDarwinInstallWritable(targetApp, parentDir); err != nil {
		return err
	}

	extractDir, err := prepareExtractStaging(req.WorkDir, parentDir, ".plume-ota-darwin-*")
	if err != nil {
		return fmt.Errorf("ota/darwin: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(extractDir)
	}()

	if _, err := ExtractPackage(req.PackagePath, req.PackageFormat, extractDir); err != nil {
		return fmt.Errorf("ota/darwin: extract bundle: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	stagedApp, err := locateDarwinAppRoot(extractDir)
	if err != nil {
		return err
	}
	if err := validateDarwinBundleStructure(stagedApp); err != nil {
		return err
	}
	if hooks.verifyCodeSign != nil {
		if err := hooks.verifyCodeSign(stagedApp); err != nil {
			return fmt.Errorf("ota/darwin: verify bundle codesign: %w", err)
		}
	}

	// 将校验通过的新 .app 放到目标同卷父目录，保证后续 Rename 与目标位于同一文件系统。
	sameVolNew := filepath.Join(parentDir, fmt.Sprintf(".plume-ota-new-%d.app", time.Now().UnixNano()))
	if err := moveOrCopyDir(stagedApp, sameVolNew, hooks.rename); err != nil {
		return fmt.Errorf("ota/darwin: stage on target volume: %w", err)
	}
	cleanupNew := true
	defer func() {
		if cleanupNew {
			_ = os.RemoveAll(sameVolNew)
		}
	}()

	// 当指定 WaitPID 且具备退出后替换钩子时，先由脱离进程组的外部 helper 等待旧进程退出后再原子替换并重启，
	// 避免运行期移走 .app 与 open -n 导致 macOS 程序坞分离出第二个临时图标。
	if req.WaitPID > 0 && hooks.deferReplace != nil {
		if err := hooks.deferReplace(darwinDeferredSwapRequest{
			WaitPID:       req.WaitPID,
			TargetApp:     targetApp,
			StagedNewApp:  sameVolNew,
			FailureMarker: req.FailureMarker,
			Relaunch:      req.Relaunch,
			RelaunchArgs:  req.RelaunchArgs,
		}); err != nil {
			return fmt.Errorf("ota/darwin: schedule post-exit replace: %w", err)
		}
		cleanupNew = false
		return nil
	}

	if err := atomicReplacePathWithPrev(sameVolNew, targetApp, hooks.rename, true); err != nil {
		return fmt.Errorf("ota/darwin: %w", err)
	}
	cleanupNew = false

	if req.Relaunch && hooks.launchProcess != nil {
		if err := hooks.launchProcess(targetApp, req.RelaunchArgs); err != nil {
			return fmt.Errorf("ota/darwin: relaunch updated app: %w", err)
		}
	}
	return nil
}

// ResolveLinuxAppPath 识别 MyGo 安装清单（.mygo-files），对登记了当前可执行文件的 Linux 多文件安装返回安装目录，其余保留单文件路径。
func ResolveLinuxAppPath(executable string) string {
	root := filepath.Dir(executable)
	manifest, err := os.ReadFile(filepath.Join(root, ".mygo-files"))
	if err != nil {
		return executable
	}
	for _, entry := range strings.Split(string(manifest), "\n") {
		if strings.TrimSpace(entry) == filepath.Base(executable) {
			return root
		}
	}
	return executable
}

// installLinuxTarget 对 Linux 单文件执行同目录替换，对多文件安装执行逐文件事务并保留无关文件。
func installLinuxTarget(ctx context.Context, req InstallRequest, hooks installerHooks) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	target := strings.TrimSpace(req.AppImagePath)
	if target == "" {
		target = strings.TrimSpace(req.TargetPath)
	}
	target = filepath.Clean(target)
	if target == "" || target == "." {
		return errors.New("ota/linux: target path is required")
	}

	writableCheckDir, err := prepareLinuxWritableDir(target)
	if err != nil {
		return err
	}

	extractDir, err := prepareExtractStaging(req.WorkDir, writableCheckDir, ".plume-ota-linux-*")
	if err != nil {
		return fmt.Errorf("ota/linux: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(extractDir)
	}()

	singleBin, err := ExtractPackage(req.PackagePath, req.PackageFormat, extractDir)
	if err != nil {
		return fmt.Errorf("ota/linux: extract package: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// 支持单二进制（AppImage / 独立 ELF）与多文件目录两种替换模式。
	if singleBin != "" {
		if err := replaceLinuxSingleBinary(singleBin, target, hooks.rename); err != nil {
			return err
		}
		if req.Relaunch && hooks.launchProcess != nil {
			if err := hooks.launchProcess(target, req.RelaunchArgs); err != nil {
				return fmt.Errorf("ota/linux: relaunch updated binary: %w", err)
			}
		}
		return nil
	}

	if strings.TrimSpace(req.AppImagePath) != "" {
		candidate := findLinuxExecutableInDir(extractDir, filepath.Base(target))
		if candidate == "" {
			return errors.New("ota/linux: extracted package contains no executable matching AppImage")
		}
		if err := replaceLinuxSingleBinary(candidate, target, hooks.rename); err != nil {
			return err
		}
		if req.Relaunch && hooks.launchProcess != nil {
			return hooks.launchProcess(target, req.RelaunchArgs)
		}
		return nil
	}

	// Linux 安装目录可能与其他文件共存，因此复用逐文件事务，避免替换父目录时删除无关内容。
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		req.ExecutableName = filepath.Base(target)
		target = filepath.Dir(target)
	}
	if req.ExecutableName == "" {
		if found := findLinuxExecutableInDir(extractDir, ""); found != "" {
			req.ExecutableName = filepath.Base(found)
		}
	}
	return replaceDirectoryFiles(ctx, req, hooks, directoryPayload{targetDir: target, extractDir: extractDir, linux: true})
}

func keepWindowsOldBackup(dstPath string) bool {
	ext := strings.ToLower(filepath.Ext(dstPath))
	return ext == ".exe" || ext == ".dll"
}

func replaceLinuxSingleBinary(srcBin, target string, rename func(src, dst string) error) error {
	parentDir := filepath.Dir(target)
	stagedPath := filepath.Join(parentDir, fmt.Sprintf(".%s.plume-new-%d", filepath.Base(target), time.Now().UnixNano()))
	if err := copyRegularFile(srcBin, stagedPath, 0o755); err != nil {
		return fmt.Errorf("ota/linux: stage binary beside target: %w", err)
	}
	if err := os.Chmod(stagedPath, 0o755); err != nil {
		_ = os.Remove(stagedPath)
		return fmt.Errorf("ota/linux: chmod 0755 staged binary: %w", err)
	}
	cleanupStaged := true
	defer func() {
		if cleanupStaged {
			_ = os.Remove(stagedPath)
		}
	}()

	if err := atomicReplacePathWithPrev(stagedPath, target, rename, false); err != nil {
		return fmt.Errorf("ota/linux: %w", err)
	}
	cleanupStaged = false
	return nil
}

func prepareExtractStaging(workDir, fallbackParent, prefix string) (string, error) {
	stageBase := strings.TrimSpace(workDir)
	if stageBase == "" {
		stageBase = fallbackParent
	}
	if err := os.MkdirAll(stageBase, 0o755); err != nil {
		return "", fmt.Errorf("ensure staging dir: %w", err)
	}
	extractDir, err := os.MkdirTemp(stageBase, prefix)
	if err != nil {
		return "", fmt.Errorf("create staging dir: %w", err)
	}
	return extractDir, nil
}

func atomicReplacePathWithPrev(stagedPath, targetPath string, rename func(src, dst string) error, isDir bool) error {
	prevPath := targetPath + ".prev"
	hadExisting := pathExists(targetPath)
	if hadExisting {
		if isDir {
			_ = os.RemoveAll(prevPath)
		} else {
			_ = os.Remove(prevPath)
		}
		if err := rename(targetPath, prevPath); err != nil {
			return fmt.Errorf("backup existing target to .prev: %w", err)
		}
	}
	if err := rename(stagedPath, targetPath); err != nil {
		var rbErr error
		if hadExisting {
			rbErr = rename(prevPath, targetPath)
		}
		return joinRollbackError("replace target", err, rbErr)
	}
	if isDir {
		_ = os.RemoveAll(prevPath)
	} else {
		_ = os.Remove(prevPath)
	}
	return nil
}

// CleanupPendingOldFilesInDir 在应用启动期静默清理目标目录内残留的 .old 与 .prev 备份文件/目录。
// 目录会整个扫描，因此只用于程序独占的安装目录；Linux 多文件安装可能与用户文件共存，改走 cleanupLinuxInstall。
// 若某些文件仍被尚未退出的旧进程占用，静默跳过而不中断启动。
func CleanupPendingOldFilesInDir(targetPath string) error {
	clean := filepath.Clean(strings.TrimSpace(targetPath))
	if clean == "" || clean == "." {
		return nil
	}
	if strings.HasSuffix(strings.ToLower(clean), ".app") {
		_ = os.RemoveAll(clean + ".prev")
		cleanupStaleDarwinNewBundles(filepath.Dir(clean))
		return nil
	}
	info, err := os.Stat(clean)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		_ = os.Remove(clean + ".prev")
		_ = os.Remove(clean + ".old")
		return nil
	}
	_ = filepath.WalkDir(clean, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || p == clean {
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".old") || strings.HasSuffix(name, ".prev") {
			_ = os.RemoveAll(p)
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
	return nil
}

func chooseWindowsOldPath(dstPath string, stamp int64, idx int) string {
	baseOld := dstPath + ".old"
	if !pathExists(baseOld) {
		return baseOld
	}
	if err := os.Remove(baseOld); err == nil {
		return baseOld
	}
	return fmt.Sprintf("%s.%d-%d.old", dstPath, stamp, idx)
}

func resolveWindowsLaunchExe(targetDir, preferredName string) string {
	candidates := []string{
		strings.TrimSpace(preferredName),
		"Plume.exe",
		"plume.exe",
	}
	for _, name := range candidates {
		if name == "" {
			continue
		}
		p := filepath.Join(targetDir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func findLinuxExecutableInDir(dir, preferredName string) string {
	candidates := []string{
		strings.TrimSpace(preferredName),
		"plume",
		"Plume",
	}
	for _, name := range candidates {
		if name == "" {
			continue
		}
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, ierr := e.Info()
		if ierr == nil && info.Mode()&0o111 != 0 {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func joinRollbackError(prefix string, cause, rbErr error) error {
	if rbErr != nil {
		return fmt.Errorf("%s: %w (rollback also failed: %v)", prefix, cause, rbErr)
	}
	return fmt.Errorf("%s (rolled back cleanly): %w", prefix, cause)
}
