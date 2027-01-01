// installer_directory.go 实现多文件安装目录的逐文件原子替换事务，Windows 与 Linux 共用；失败时逆序退回旧文件。
package ota

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// directoryPayload 是一份已解包、等待换进安装目录的更新包。
type directoryPayload struct {
	targetDir  string
	extractDir string
	singleBin  string // 包里只有一个程序文件时是它的路径
	linux      bool
}

// installWindowsDirectory 执行 Windows 应用目录原子替换：
// 将运行中的 plume.exe 及附属可执行/DLL（如 plume-plugin.exe）重命名为 .old，
// 原子移入新版本文件，任一环节失败则逆序全量回滚恢复，最后无黑框拉起新进程。
func installWindowsDirectory(ctx context.Context, req InstallRequest, hooks installerHooks) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	targetDir := filepath.Clean(strings.TrimSpace(req.TargetPath))
	if targetDir == "" {
		return errors.New("ota/windows: target directory is required")
	}
	if info, err := os.Stat(targetDir); err == nil && !info.IsDir() {
		targetDir = filepath.Dir(targetDir)
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("ota/windows: ensure target dir: %w", err)
	}
	if err := checkTargetDirWritable("windows", targetDir); err != nil {
		return err
	}

	extractDir, err := prepareExtractStaging(req.WorkDir, targetDir, ".plume-ota-win-*")
	if err != nil {
		return fmt.Errorf("ota/windows: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(extractDir)
	}()

	singleBin, err := ExtractPackage(req.PackagePath, req.PackageFormat, extractDir)
	if err != nil {
		return fmt.Errorf("ota/windows: extract package: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return replaceDirectoryFiles(ctx, req, hooks, directoryPayload{targetDir: targetDir, extractDir: extractDir, singleBin: singleBin})
}

// replaceDirectoryFiles 把解好的文件逐个换进安装目录，任一环节失败就退回原样：
// Linux 提交后把备份写进清单并立即清理，删不掉的留给下次启动按清单清；
// Windows 仅保留 .exe/.dll 的 .old 备份供重启后清理，立即清理静态资源 .old 避免干扰随包工具校验。
func replaceDirectoryFiles(ctx context.Context, req InstallRequest, hooks installerHooks, payload directoryPayload) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	platform := "windows"
	if payload.linux {
		platform = "linux"
	}
	prevManifestEntries := readMygoManifestEntries(payload.targetDir)
	newFiles, err := collectNewFiles(payload.extractDir, payload.singleBin, req.ExecutableName, payload.linux)
	if err != nil {
		return err
	}

	tx := &directoryTransaction{rename: hooks.rename, backupPath: chooseWindowsOldPath, stamp: time.Now().UnixNano()}
	if payload.linux {
		tx.backupPath = linuxBackupPath
	}
	for idx, file := range newFiles {
		if step, err := tx.replace(filepath.Join(payload.targetDir, filepath.FromSlash(file.relSlash)), file, idx); err != nil {
			return joinRollbackError("ota/"+platform+": "+step, err, tx.rollback())
		}
	}

	staleRename := hooks.rename
	if payload.linux {
		staleRename = nil // POSIX 不需要改名让路，也避免留下清单之外的 .old。
		if err := commitLinuxBackups(payload.targetDir, tx.backups()); err != nil {
			// 新版本已经装好，备份没清干净不算更新失败；清单会留给下次启动再清。
			log.Printf("ota/linux: clean up update backups: %v", err)
		}
	} else {
		tx.dropStaticBackups()
	}
	cleanupStaleManifestFiles(payload.targetDir, prevManifestEntries, newFiles, tx.stamp, staleRename)

	if req.Relaunch && hooks.launchProcess != nil {
		var exePath string
		if payload.linux {
			exePath = findLinuxExecutableInDir(payload.targetDir, req.ExecutableName)
		} else {
			exePath = resolveWindowsLaunchExe(payload.targetDir, req.ExecutableName)
		}
		if exePath == "" {
			return fmt.Errorf("ota/%s: cannot locate executable to relaunch", platform)
		}
		if err := hooks.launchProcess(exePath, req.RelaunchArgs); err != nil {
			return fmt.Errorf("ota/%s: relaunch updated process: %w", platform, err)
		}
	}
	return nil
}

// directoryTransaction 记录已经换掉的文件，出错时按相反顺序退回。
type directoryTransaction struct {
	rename     func(src, dst string) error
	backupPath func(dstPath string, stamp int64, idx int) string
	stamp      int64
	applied    []replacedFile
	temps      []string
}

type replacedFile struct {
	dstPath    string
	backupPath string // 为空表示原来没有这个文件
	installed  bool
}

// replace 换掉一个文件；出错时 step 说明停在哪一步，由调用方回滚。
func (tx *directoryTransaction) replace(dstPath string, file stagedFile, idx int) (step string, err error) {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return "create subdir", err
	}
	// 先同卷拷贝为相邻临时文件，确保后续重命名严格原子且不跨盘符。
	tmpNew := fmt.Sprintf("%s.plume-new-%d-%d", dstPath, tx.stamp, idx)
	if err := file.stageAt(tmpNew); err != nil {
		return "stage file on target drive", err
	}
	tx.temps = append(tx.temps, tmpNew)

	entry := replacedFile{dstPath: dstPath}
	if pathExists(dstPath) {
		backup := tx.backupPath(dstPath, tx.stamp, idx)
		if err := tx.rename(dstPath, backup); err != nil {
			return "rename running file to .old", err
		}
		entry.backupPath = backup
	}
	tx.applied = append(tx.applied, entry)
	if err := tx.rename(tmpNew, dstPath); err != nil {
		return "move new file into place", err
	}
	tx.applied[len(tx.applied)-1].installed = true
	return "", nil
}

func (tx *directoryTransaction) rollback() error {
	var errs []error
	for i := len(tx.applied) - 1; i >= 0; i-- {
		entry := tx.applied[i]
		if entry.installed {
			if err := os.Remove(entry.dstPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		if entry.backupPath != "" {
			if err := tx.rename(entry.backupPath, entry.dstPath); err != nil {
				errs = append(errs, err)
			}
		}
	}
	for _, tmp := range tx.temps {
		_ = os.Remove(tmp)
	}
	return errors.Join(errs...)
}

func (tx *directoryTransaction) backups() []string {
	var out []string
	for _, entry := range tx.applied {
		if entry.backupPath != "" {
			out = append(out, entry.backupPath)
		}
	}
	return out
}

// dropStaticBackups 立即删掉静态资源的备份；删除失败（如瞬时占用）留待下次启动静默清理。
func (tx *directoryTransaction) dropStaticBackups() {
	for _, entry := range tx.applied {
		if entry.backupPath != "" && !keepWindowsOldBackup(entry.dstPath) {
			_ = os.Remove(entry.backupPath)
		}
	}
}

type stagedFile struct {
	relSlash string
	srcPath  string
	mode     fs.FileMode
	link     string // 非空时是一条软链，值为它的指向；解包时已确认不出安装目录
}

func (f stagedFile) stageAt(dst string) error {
	if f.link != "" {
		return os.Symlink(f.link, dst)
	}
	return copyRegularFile(f.srcPath, dst, f.mode)
}

// collectNewFiles 列出解包目录里要安装的文件；keepLinks 为真时软链按原样安装。
func collectNewFiles(extractDir, singleBin, exeName string, keepLinks bool) ([]stagedFile, error) {
	if singleBin != "" {
		name := strings.TrimSpace(exeName)
		if name == "" {
			name = "Plume.exe"
		}
		return []stagedFile{{relSlash: name, srcPath: singleBin, mode: 0o755}}, nil
	}
	var files []stagedFile
	err := filepath.WalkDir(extractDir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || p == extractDir || d.IsDir() {
			return werr
		}
		rel, rerr := filepath.Rel(extractDir, p)
		if rerr != nil {
			return rerr
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		file := stagedFile{relSlash: filepath.ToSlash(rel), srcPath: p, mode: info.Mode().Perm()}
		if keepLinks && d.Type()&fs.ModeSymlink != 0 {
			if file.link, ierr = os.Readlink(p); ierr != nil {
				return ierr
			}
		}
		files = append(files, file)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("ota: scan extracted files: %w", err)
	}
	if len(files) == 0 {
		return nil, errors.New("ota: extracted update package is empty")
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].relSlash < files[j].relSlash
	})
	return files, nil
}
