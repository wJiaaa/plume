// installer_backup.go 管理 Linux 多文件安装的更新备份：提交时把备份路径写进清单，启动清理只按清单删除，
// 安装目录里用户自己的文件一律不动。
package ota

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"plume/internal/infra/storage/atomicfile"
)

// linuxBackupManifest 沿用 .plume-ota- 前缀，让差分基线哈希自动忽略它。
const linuxBackupManifest = ".plume-ota-backups.json"

var (
	linuxBackupName  = regexp.MustCompile(`\.plume-ota-\d+-\d+\.old$`)
	legacyBackupTail = regexp.MustCompile(`^(?:(?:\.\d+-\d+)?\.old|\.prev)$`)
)

type linuxBackupList struct {
	Backups []string `json:"backups"` // 相对安装目录的斜杠路径
}

// linuxBackupPath 返回本次更新专用的备份路径。因为用户自己也可能留有同名 .old 文件，所以带上专用标记与时间戳，绝不复用或覆盖。
func linuxBackupPath(dstPath string, stamp int64, idx int) string {
	return fmt.Sprintf("%s.plume-ota-%d-%d.old", dstPath, stamp, idx)
}

// commitLinuxBackups 在新文件全部落位后登记并清理本次备份。
// 清单只在提交时出现：更新中途断电就没有清单，备份会原样留下，旧版本文件不会丢。
func commitLinuxBackups(targetDir string, backups []string) error {
	if len(backups) == 0 {
		return nil
	}
	// 上次没删掉的备份继续留在清单里；旧清单读不出来时放弃它，宁可多留文件。
	list, err := readLinuxBackups(targetDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("ota/linux: previous backup list ignored: %v", err)
	}
	for _, p := range backups {
		rel, err := filepath.Rel(targetDir, p)
		if err != nil {
			return fmt.Errorf("ota/linux: record backup: %w", err)
		}
		list = append(list, filepath.ToSlash(rel))
	}
	// 清单写不下去也照常清理：这些路径刚由本次事务产生，新文件已全部落盘。
	return errors.Join(writeLinuxBackups(targetDir, list), removeLinuxBackups(targetDir, list))
}

// cleanupLinuxInstall 在启动期清理 Linux 安装遗留的备份：有清单按清单删，清单损坏什么都不删；
// 没有清单时只清旧版本更新器留下、且名字登记在 .mygo-files 里的备份。
func cleanupLinuxInstall(targetPath string) error {
	dir := filepath.Clean(strings.TrimSpace(targetPath))
	if info, err := os.Stat(dir); err != nil || !info.IsDir() || dir == "." {
		return CleanupPendingOldFilesInDir(targetPath)
	}
	list, err := readLinuxBackups(dir)
	if errors.Is(err, os.ErrNotExist) {
		return removeLegacyLinuxBackups(dir)
	}
	if err != nil {
		return err
	}
	return removeLinuxBackups(dir, list)
}

func readLinuxBackups(dir string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, linuxBackupManifest))
	if err != nil {
		return nil, err
	}
	var list linuxBackupList
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("ota/linux: parse backup list: %w", err)
	}
	return list.Backups, nil
}

func writeLinuxBackups(dir string, backups []string) error {
	raw, err := json.MarshalIndent(linuxBackupList{Backups: backups}, "", "\t")
	if err != nil {
		return err
	}
	if err := atomicfile.WritePrivate(filepath.Join(dir, linuxBackupManifest), append(raw, '\n')); err != nil {
		return fmt.Errorf("ota/linux: write backup list: %w", err)
	}
	return nil
}

// removeLinuxBackups 删除清单登记的备份，删不掉的留在清单里等下次启动再试，全部删完后移除清单。
func removeLinuxBackups(dir string, backups []string) error {
	var left []string
	var errs []error
	for _, rel := range backups {
		// 清单可能被改坏，因此只认安装目录内、带本更新器专用标记的路径。
		local := filepath.FromSlash(rel)
		if !filepath.IsLocal(local) || !linuxBackupName.MatchString(rel) {
			continue
		}
		// 用 Remove 而不是 RemoveAll：万一备份的是一个目录，里面可能有用户的文件。
		if err := os.Remove(filepath.Join(dir, local)); err != nil && !errors.Is(err, os.ErrNotExist) {
			left = append(left, rel)
			errs = append(errs, err)
		}
	}
	if len(left) > 0 {
		return errors.Join(append(errs, writeLinuxBackups(dir, left))...)
	}
	if err := os.Remove(filepath.Join(dir, linuxBackupManifest)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ota/linux: remove backup list: %w", err)
	}
	return nil
}

// removeLegacyLinuxBackups 清理旧版本更新器在安装目录顶层留下的 .old / .prev。
// 只认 .mygo-files 登记过的名字，并且对应的正式文件还在，避免删掉仅剩的一份可用文件。
func removeLegacyLinuxBackups(dir string) error {
	names := readMygoManifestEntries(dir)
	if len(names) == 0 {
		return nil
	}
	names = append(names, ".mygo-files")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		for _, name := range names {
			tail, ok := strings.CutPrefix(entry.Name(), name)
			if !ok || !legacyBackupTail.MatchString(tail) || !pathExists(filepath.Join(dir, name)) {
				continue
			}
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
			break
		}
	}
	return errors.Join(errs...)
}
