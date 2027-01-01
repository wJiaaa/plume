// installer_guard.go 封装跨平台安装前目录可写性预检（防 macOS 只读卷/App Translocation）、macOS Bundle 结构校验、
// 基于 os.Root 的防软链穿越安全 Tar 解包及升级残留清理。
package ota

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"plume/internal/infra/netguard"
)

const maxSymlinkHops = 40

// checkDarwinTargetPath 在触碰文件系统前拦截只读 App Translocation 路径，返回明确迁移提示。
func checkDarwinTargetPath(targetApp string) error {
	slashTarget := filepath.ToSlash(targetApp)
	if strings.Contains(slashTarget, "/AppTranslocation/") {
		return fmt.Errorf("ota/darwin: app is running in read-only App Translocation (%s); move Plume.app to /Applications before updating", targetApp)
	}
	return nil
}

// checkTargetDirWritable 在解包落盘前验证目标目录可写，避免装到只读目录（如 Program Files / /opt）后中途失败。
func checkTargetDirWritable(platformTag, dir string) error {
	probe, err := os.CreateTemp(dir, ".plume-ota-writecheck-*")
	if err != nil {
		return fmt.Errorf("ota/%s: target directory %q is not writable: %w", platformTag, dir, err)
	}
	probePath := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probePath)
	return nil
}

// ErrManualInstall 表示程序装在自己写不了的目录（多半是用系统安装包装的），只能由用户下载新版重新安装。
var ErrManualInstall = errors.New("ota: installed in a directory the app cannot write")

// checkInstallTarget 在下载之前确认更新装得进去，免得用户等完整个安装包才被告知没有权限。
// 目标或父目录还不存在时不判断，交给安装阶段创建。
func checkInstallTarget(platform, target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	target = filepath.Clean(target)
	if !pathExists(filepath.Dir(target)) {
		return nil
	}
	switch platform {
	case "darwin":
		return checkDarwinInstallWritable(target, filepath.Dir(target))
	case "windows":
		if info, err := os.Stat(target); err != nil || !info.IsDir() {
			target = filepath.Dir(target)
		}
		return checkTargetDirWritable("windows", target)
	default:
		if _, err := prepareLinuxWritableDir(target); err != nil {
			return fmt.Errorf("%w: %w", ErrManualInstall, err)
		}
		return nil
	}
}

// prepareLinuxWritableDir 在 Linux 解包前解析实际需校验写权限的目录：
// 目标本身已是目录（如用户可写的 /opt/plume）时校验目标目录而非只读父卷 /opt；单文件或新路径时确保并校验父目录。
func prepareLinuxWritableDir(target string) (string, error) {
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		if err := checkTargetDirWritable("linux", target); err != nil {
			return "", err
		}
		return target, nil
	}
	parentDir := filepath.Dir(target)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return "", fmt.Errorf("ota/linux: ensure parent dir: %w", err)
	}
	if err := checkTargetDirWritable("linux", parentDir); err != nil {
		return "", err
	}
	return parentDir, nil
}

// checkDarwinInstallWritable 在解包前验证 macOS 目标 .app 所在父目录可写，提前拦截只读 DMG 挂载卷。
func checkDarwinInstallWritable(targetApp, parentDir string) error {
	if err := checkDarwinTargetPath(targetApp); err != nil {
		return err
	}
	slashTarget := filepath.ToSlash(targetApp)
	probe, err := os.CreateTemp(parentDir, ".plume-ota-writecheck-*")
	if err != nil {
		if strings.HasPrefix(slashTarget, "/Volumes/") {
			return fmt.Errorf("ota/darwin: target volume is not writable (%w); drag Plume.app to /Applications before updating", err)
		}
		return fmt.Errorf("ota/darwin: target directory %q is not writable: %w", parentDir, err)
	}
	probePath := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probePath)
	return nil
}

// readMygoManifestEntries 读取应用安装目录中的 .mygo-files 条目列表（仅接受安全的单段相对文件名）。
func readMygoManifestEntries(dir string) []string {
	raw, err := os.ReadFile(filepath.Join(dir, ".mygo-files"))
	if err != nil {
		return nil
	}
	lines := strings.Split(string(raw), "\n")
	out := make([]string, 0, len(lines))
	seen := make(map[string]struct{}, len(lines))
	for _, line := range lines {
		entry := strings.TrimSpace(line)
		if entry == "" || entry == "." || entry == ".." || entry == ".mygo-files" ||
			strings.ContainsAny(entry, `/\`) {
			continue
		}
		if _, dup := seen[entry]; dup {
			continue
		}
		seen[entry] = struct{}{}
		out = append(out, entry)
	}
	return out
}

// cleanupStaleManifestFiles 在多文件目录升级提交后清理旧 .mygo-files 存在但新包已移除的废弃条目；
// 若目标文件（如 Windows 占用的旧 DLL）无法立即删除，则安全改名为 .old 留待下次启动清理。
func cleanupStaleManifestFiles(targetDir string, prevEntries []string, newFiles []stagedFile, stamp int64, renameFn func(src, dst string) error) {
	if len(prevEntries) == 0 {
		return
	}
	hasNewManifest := false
	newRoots := make(map[string]struct{}, len(newFiles))
	for _, nf := range newFiles {
		if nf.relSlash == ".mygo-files" {
			hasNewManifest = true
		}
		top := nf.relSlash
		if idx := strings.IndexByte(top, '/'); idx > 0 {
			top = top[:idx]
		}
		newRoots[strings.ToLower(top)] = struct{}{}
	}
	// 因为部分单测或单文件包不携带 .mygo-files，所以仅当新包显式包含 .mygo-files 时才按差集清理废弃文件。
	if !hasNewManifest {
		return
	}
	for idx, entry := range prevEntries {
		if _, kept := newRoots[strings.ToLower(entry)]; kept {
			continue
		}
		stalePath := filepath.Join(targetDir, entry)
		if !pathExists(stalePath) {
			continue
		}
		if err := os.RemoveAll(stalePath); err != nil && renameFn != nil {
			// Windows 下旧进程仍映射废弃 DLL/EXE 时允许重命名为 .old，交由下次启动 CleanupPendingOldFiles 回收。
			_ = renameFn(stalePath, chooseWindowsOldPath(stalePath, stamp, 1000+idx))
		}
	}
}

func locateDarwinAppRoot(extractDir string) (string, error) {
	if pathExists(filepath.Join(extractDir, "Contents", "Info.plist")) {
		return extractDir, nil
	}
	entries, err := os.ReadDir(extractDir)
	if err != nil {
		return "", fmt.Errorf("ota/darwin: read extracted dir: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".app") {
			return filepath.Join(extractDir, e.Name()), nil
		}
	}
	return "", errors.New("ota/darwin: extracted package does not contain an .app bundle")
}

func validateDarwinBundleStructure(appPath string) error {
	plistPath := filepath.Join(appPath, "Contents", "Info.plist")
	if info, err := os.Stat(plistPath); err != nil || info.IsDir() || info.Size() == 0 {
		return errors.New("ota/darwin: invalid bundle missing Contents/Info.plist")
	}
	macosDir := filepath.Join(appPath, "Contents", "MacOS")
	entries, err := os.ReadDir(macosDir)
	if err != nil {
		return fmt.Errorf("ota/darwin: missing Contents/MacOS directory: %w", err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			return nil
		}
	}
	return errors.New("ota/darwin: Contents/MacOS contains no executable binary")
}

// cleanupStaleDarwinNewBundles 在应用启动期静默清理异常中断残留的 .plume-ota-new-*.app 暂存目录。
func cleanupStaleDarwinNewBundles(parentDir string) {
	entries, err := os.ReadDir(parentDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".plume-ota-new-") && strings.HasSuffix(strings.ToLower(name), ".app") {
			// 启动期无活跃安装事务，清理上次异常退出遗留的暂存目录；无权删除时静默跳过。
			_ = os.RemoveAll(filepath.Join(parentDir, name))
		}
	}
}

// ExtractDeterministicTar 基于 os.Root 安全地将确定性 Tar 流解压到 dstDir，
// 逐级拒绝经由符号链接的父目录穿越、禁止覆写已有符号链接，并在解包结束时复核全部多跳相对符号链接不逃出解包根。
func ExtractDeterministicTar(r io.Reader, dstDir string) (singleBinaryPath string, err error) {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", fmt.Errorf("ota: create extract dir: %w", err)
	}
	absRoot, err := filepath.Abs(dstDir)
	if err != nil {
		return "", fmt.Errorf("ota: resolve extract root: %w", err)
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return "", fmt.Errorf("ota: open extract root: %w", err)
	}
	defer func() { _ = root.Close() }()

	tr := tar.NewReader(r)
	buf := make([]byte, archiveIOBufSize)
	symlinks := make(map[string]string)
	entryCount := 0
	var totalBytes int64
	var sawSingleEntry bool

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("ota: read tar header: %w", err)
		}
		entryCount++
		if entryCount > maxExtractEntries {
			return "", errors.New("ota: tar entry count exceeds safety limit")
		}

		cleanRel, err := safeExtractPath(hdr.Name)
		if err != nil {
			return "", err
		}
		if cleanRel == deterministicSingleFileEntry {
			sawSingleEntry = true
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := extractDirInRoot(root, cleanRel); err != nil {
				return "", err
			}
		case tar.TypeSymlink:
			slashLink, err := extractSymlinkInRoot(root, cleanRel, hdr.Linkname)
			if err != nil {
				return "", err
			}
			symlinks[cleanRel] = slashLink
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size < 0 || totalBytes+hdr.Size > MaxArtifactBytes {
				return "", errors.New("ota: tar extracted size exceeds safety limit")
			}
			if err := extractRegularFileInRoot(root, cleanRel, tr, hdr.Mode, hdr.Size, buf); err != nil {
				return "", err
			}
			totalBytes += hdr.Size
		}
	}

	if err := verifyExtractedSymlinks(symlinks); err != nil {
		// 乱序多跳软链在全部条目解出后才暴露逃逸，返回错误前立即移除本轮创建的软链避免调用方残留危险链接。
		for linkRel := range symlinks {
			_ = root.Remove(filepath.FromSlash(linkRel))
		}
		return "", err
	}
	if sawSingleEntry && entryCount == 1 {
		return filepath.Join(absRoot, deterministicSingleFileEntry), nil
	}
	return "", nil
}

func safeExtractPath(rawName string) (string, error) {
	if netguard.HasControlChar(rawName) {
		return "", fmt.Errorf("ota: unsafe tar path %q", rawName)
	}
	slashName := strings.TrimPrefix(strings.ReplaceAll(rawName, "\\", "/"), "./")
	cleanRel := path.Clean(slashName)
	if cleanRel == "." || cleanRel == "" || strings.HasPrefix(cleanRel, "/") ||
		cleanRel == ".." || strings.HasPrefix(cleanRel, "../") ||
		filepath.VolumeName(filepath.FromSlash(cleanRel)) != "" {
		return "", fmt.Errorf("ota: unsafe tar path %q", rawName)
	}
	return cleanRel, nil
}

func extractDirInRoot(root *os.Root, cleanRel string) error {
	if err := rejectParentSymlinks(root, cleanRel); err != nil {
		return err
	}
	local := filepath.FromSlash(cleanRel)
	if info, err := root.Lstat(local); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("ota: tar dir conflicts with symlink %q", cleanRel)
	}
	if err := root.MkdirAll(local, 0o755); err != nil {
		return fmt.Errorf("ota: mkdir %s: %w", cleanRel, err)
	}
	return nil
}

func extractSymlinkInRoot(root *os.Root, cleanRel, linkname string) (string, error) {
	if linkname == "" || netguard.HasControlChar(linkname) {
		return "", fmt.Errorf("ota: unsafe symlink target %q", linkname)
	}
	slashLink := strings.ReplaceAll(linkname, "\\", "/")
	if filepath.IsAbs(linkname) || strings.HasPrefix(slashLink, "/") ||
		filepath.VolumeName(filepath.FromSlash(slashLink)) != "" {
		return "", fmt.Errorf("ota: unsafe absolute symlink target %q", linkname)
	}
	resolved := path.Clean(path.Join(path.Dir(cleanRel), slashLink))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return "", fmt.Errorf("ota: symlink target escapes root %q", linkname)
	}
	if err := rejectParentSymlinks(root, cleanRel); err != nil {
		return "", err
	}
	parent := path.Dir(cleanRel)
	if parent != "." {
		if err := root.MkdirAll(filepath.FromSlash(parent), 0o755); err != nil {
			return "", err
		}
	}
	local := filepath.FromSlash(cleanRel)
	if err := root.Remove(local); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := root.Symlink(filepath.FromSlash(slashLink), local); err != nil {
		return "", err
	}
	return slashLink, nil
}

func extractRegularFileInRoot(root *os.Root, cleanRel string, r io.Reader, rawMode int64, size int64, buf []byte) error {
	if err := rejectParentSymlinks(root, cleanRel); err != nil {
		return err
	}
	parent := path.Dir(cleanRel)
	if parent != "." {
		if err := root.MkdirAll(filepath.FromSlash(parent), 0o755); err != nil {
			return err
		}
	}
	local := filepath.FromSlash(cleanRel)
	if info, err := root.Lstat(local); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("ota: refusing to overwrite symlink %q", cleanRel)
	}
	mode := fs.FileMode(0o644)
	if rawMode&0o111 != 0 {
		mode = 0o755
	}
	f, err := root.OpenFile(local, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	n, copyErr := io.CopyBuffer(f, io.LimitReader(r, size), buf)
	if copyErr == nil && n != size {
		copyErr = io.ErrUnexpectedEOF
	}
	// 对已打开的文件句柄执行 Chmod，避免 Unix 上 Root.Chmod 的符号链接 TOCTOU 竞态。
	chmodErr := f.Chmod(mode)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if chmodErr != nil {
		return chmodErr
	}
	return closeErr
}

// rejectParentSymlinks 逐级 Lstat 校验目标路径的全部父目录分量，防止通过已解出的软链写入 root 内任意位置或跳出 root。
func rejectParentSymlinks(root *os.Root, cleanRel string) error {
	parts := strings.Split(cleanRel, "/")
	for i := 1; i < len(parts); i++ {
		prefix := strings.Join(parts[:i], "/")
		info, err := root.Lstat(filepath.FromSlash(prefix))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("ota: lstat parent %q: %w", prefix, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("ota: tar path %q traverses symlink %q", cleanRel, prefix)
		}
		if !info.IsDir() {
			return fmt.Errorf("ota: tar parent %q is not a directory", prefix)
		}
	}
	return nil
}

// verifyExtractedSymlinks 在全部条目解包后按图追踪每条相对软链（含乱序多跳组合与循环检测），
// 防止任意一跳通过 ".." 越过解包根目录。
func verifyExtractedSymlinks(symlinks map[string]string) error {
	for linkRel := range symlinks {
		if err := resolveRelativeSymlinkChain(linkRel, symlinks); err != nil {
			return err
		}
	}
	return nil
}

func resolveRelativeSymlinkChain(startRel string, symlinks map[string]string) error {
	remaining := strings.Split(startRel, "/")
	cur := make([]string, 0, len(remaining))
	hops := 0

	for len(remaining) > 0 {
		seg := remaining[0]
		remaining = remaining[1:]
		switch seg {
		case "", ".":
			continue
		case "..":
			if len(cur) == 0 {
				return fmt.Errorf("ota: symlink chain %q escapes root", startRel)
			}
			cur = cur[:len(cur)-1]
			continue
		}
		cand := seg
		if len(cur) > 0 {
			cand = strings.Join(cur, "/") + "/" + seg
		}
		target, isLink := symlinks[cand]
		if !isLink {
			cur = append(cur, seg)
			continue
		}
		hops++
		if hops > maxSymlinkHops {
			return fmt.Errorf("ota: symlink chain %q exceeds max hops (%d)", startRel, maxSymlinkHops)
		}
		if target == "" || strings.HasPrefix(target, "/") {
			return fmt.Errorf("ota: unsafe symlink chain target %q", target)
		}
		targetParts := strings.Split(target, "/")
		next := make([]string, 0, len(targetParts)+len(remaining))
		next = append(next, targetParts...)
		next = append(next, remaining...)
		remaining = next
	}
	return nil
}
