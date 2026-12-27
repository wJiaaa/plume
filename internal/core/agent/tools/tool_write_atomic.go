// tool_write_atomic.go 提供 write/edit 共用的审批后软链 TOCTOU 复核、原子写盘与修改区间行号回显。
package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
)

// verifyApprovedWriteTarget 在审批通过并持写锁后实时复核目标与祖先链，堵死审批期间软链掉包 TOCTOU。
func verifyApprovedWriteTarget(scope workspace.Scope, rawArg, approvedPath, canonBefore string) bool {
	if _, escaped := workspace.CheckSymlinkWriteEscape(scope, rawArg); escaped {
		return false
	}
	canonAfter := workspace.Canonical(approvedPath)
	if canonAfter == "" || canonAfter != canonBefore {
		return false
	}
	// 复核目标文件自身不得在审批期间被替换成符号链接。
	if info, err := os.Lstat(approvedPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	return true
}

// writeFileAtomic 通过同目录唯一临时文件与重命名原子写入，避免固定临时名被软链劫持，并保留已有文件权限（新建敏感文件默认 0600）。
func writeFileAtomic(target string, data []byte) error {
	perm := os.FileMode(0o644)
	if workspace.IsSecretPath(target) {
		perm = 0o600
	}
	if info, err := os.Stat(target); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".plume-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return verifyWrittenSize(target, int64(len(data)))
}

func verifyWrittenSize(target string, expected int64) error {
	// 重命名已经生效，云同步或网络盘异常时不能再把写入报告为成功。
	st, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("写盘完整性校验失败：预期 %d 字节，无法读取磁盘大小：%w", expected, err)
	}
	if st.Size() != expected {
		return fmt.Errorf("写盘完整性校验失败：磁盘实际 %d 字节，预期 %d 字节（可能被网络盘或云同步静默截断）", st.Size(), expected)
	}
	return nil
}

// formatChangedEcho 生成 edit 后的 1 行上下文新行号回显（上限 60 行，超限仅报区间），减少模型多余重读。
func formatChangedEcho(oldText, newText string) string {
	oldLines := strings.Split(oldText, "\n")
	newLines := strings.Split(newText, "\n")
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	start := max(0, prefix-1)
	end := min(len(newLines), len(newLines)-suffix+1)
	if end <= start {
		return ""
	}
	if end-start > 60 {
		return fmt.Sprintf("Changed regions now at lines %d-%d.", start+1, end)
	}
	var b strings.Builder
	for i := start; i < end; i++ {
		fmt.Fprintf(&b, "%4d→%s\n", i+1, newLines[i])
	}
	return strings.TrimRight(b.String(), "\n")
}
