// Package atomicfile 提供同目录临时文件的原子替换写入（WritePrivate、WriteFile）、私有目录创建（EnsurePrivateDir）、
// 损坏文件留证隔离（QuarantineCorrupt、CorruptBackupPath）与跨平台重命名重试（RenameWithRetry）原语。
// 本包仅承担同目录排他创建 0600 临时文件、完整写入与文件 Sync、关闭及权限设置、
// 重命名替换（Windows 瞬时占用按递增退避重试，非 Windows 仅尝试 1 次）与失败清理；
// WritePrivate/WriteFile 仍要求父目录已存在（可按需先调用 EnsurePrivateDir），业务锁、编码加密及 SQLite checkpoint 等语义均由调用方负责。
package atomicfile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"
)

const (
	privateDirMode         os.FileMode = 0o700
	privateFileMode        os.FileMode = 0o600
	tempRandomBytes                    = 6
	corruptSuffixBytes                 = 4
	windowsRenameAttempts              = 8
	windowsRenameBaseDelay             = 15 * time.Millisecond
)

type tempFile interface {
	Write(p []byte) (int, error)
	Sync() error
	Close() error
}

type renamePolicy struct {
	attempts  int
	baseDelay time.Duration
}

type writeOps struct {
	randRead func([]byte) (int, error)
	openTemp func(path string) (tempFile, error)
	chmod    func(path string, mode os.FileMode) error
	rename   func(oldpath, newpath string) error
	remove   func(path string) error
	sleep    func(time.Duration)
	policy   renamePolicy
}

// WritePrivate 将完整内容写入同目录的私有临时文件（0600），同步并关闭后再替换目标文件。
// 调用方须预先创建父目录，并自行负责业务锁、数据编码与加密。
//
// 任一步骤失败时均返回错误并清理临时文件；在重命名替换成功之前，已有目标文件内容保持不变。
// Windows 上重命名遇到瞬时占用时会按递增退避重试。
// 本函数仅对临时文件执行 Sync，不执行父目录 fsync，因此不承诺断电级持久化恢复。
func WritePrivate(path string, data []byte) error {
	return writeFileWith(path, data, privateFileMode, defaultWriteOps())
}

// WriteFile 将完整内容写入同目录的 0600 临时文件，同步并关闭后按 perm 设置权限，再原子替换目标文件。
// 写入期间不暴露目标权限，且要求父目录已存在、perm 非零；失败时清理临时文件并保留既有目标文件。
func WriteFile(path string, data []byte, perm os.FileMode) error {
	return writeFileWith(path, data, perm, defaultWriteOps())
}

// QuarantineCorrupt 将损坏文件原子重命名隔离为 <path>.corrupt-<unixms>[-<hex>].bak，返回隔离后的文件路径。
func QuarantineCorrupt(path string) (string, error) {
	dst, err := CorruptBackupPath(path, time.Now())
	if err != nil {
		return "", err
	}
	if err := RenameWithRetry(path, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// CorruptBackupPath 基于指定时间生成同目录下不与既有文件冲突的损坏备份路径
// （<path>.corrupt-<unixms>.bak，冲突时追加随机十六进制后缀），供写前留证备份路径复用。
func CorruptBackupPath(path string, now time.Time) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("atomicfile: target path is empty")
	}
	ts := now.UnixMilli()
	dst := fmt.Sprintf("%s.corrupt-%d.bak", path, ts)
	if _, err := os.Stat(dst); err == nil {
		var suffix [corruptSuffixBytes]byte
		if _, rerr := rand.Read(suffix[:]); rerr != nil {
			return "", rerr
		}
		dst = fmt.Sprintf("%s.corrupt-%d-%s.bak", path, ts, hex.EncodeToString(suffix[:]))
	}
	return dst, nil
}

// EnsurePrivateDir 确保目标目录存在；若为本次新建则显式收紧权限至 0700，避免受进程 umask 放宽或误改既有共享目录权限。
func EnsurePrivateDir(dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	existed := true
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		existed = false
	}
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		return err
	}
	if !existed {
		if err := os.Chmod(dir, privateDirMode); err != nil {
			return err
		}
	}
	return nil
}

// RenameWithRetry 执行文件或目录原子重命名，供自控临时文件权限、目录交换或 SQLite 备份路径复用统一重试策略。
// Windows 上遇到杀毒软件或索引进程瞬时占用时按递增退避最多尝试 8 次（基准间隔 15ms），
// 非 Windows 平台仅尝试 1 次。持续失败时返回最后一次 os.Rename 错误，源临时文件或备份目录清理由调用方负责。
func RenameWithRetry(src, dst string) error {
	return renameWithRetry(src, dst, os.Rename, time.Sleep, defaultRenamePolicy(runtime.GOOS))
}

func defaultWriteOps() writeOps {
	return writeOps{
		randRead: rand.Read,
		openTemp: openPrivateTempFile,
		chmod:    os.Chmod,
		rename:   os.Rename,
		remove:   os.Remove,
		sleep:    time.Sleep,
		policy:   defaultRenamePolicy(runtime.GOOS),
	}
}

func defaultRenamePolicy(goos string) renamePolicy {
	if goos == "windows" {
		return renamePolicy{
			attempts:  windowsRenameAttempts,
			baseDelay: windowsRenameBaseDelay,
		}
	}
	return renamePolicy{attempts: 1}
}

func openPrivateTempFile(path string) (tempFile, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
}

func writeFileWith(path string, data []byte, perm os.FileMode, ops writeOps) (retErr error) {
	if strings.TrimSpace(path) == "" {
		return errors.New("atomicfile: target path is empty")
	}
	if perm == 0 {
		return errors.New("atomicfile: file mode must be non-zero")
	}
	tmp, err := nextTempPath(path, ops.randRead)
	if err != nil {
		return fmt.Errorf("atomicfile: generate temp name: %w", err)
	}
	f, err := ops.openTemp(tmp)
	if err != nil {
		return fmt.Errorf("atomicfile: create temp file: %w", err)
	}

	closed := false
	renamed := false
	defer func() {
		retErr = cleanupTemp(tmp, f, tempCleanupState{closed: closed, renamed: renamed}, ops.remove, retErr)
	}()

	if err := writeAndSyncTemp(f, data); err != nil {
		return err
	}
	closed = true
	if err := f.Close(); err != nil {
		return fmt.Errorf("atomicfile: close temp file: %w", err)
	}
	if err := ops.chmod(tmp, perm); err != nil {
		return fmt.Errorf("atomicfile: chmod temp file: %w", err)
	}
	if err := renameWithRetry(tmp, path, ops.rename, ops.sleep, ops.policy); err != nil {
		return fmt.Errorf("atomicfile: replace target: %w", err)
	}
	renamed = true
	return nil
}

func nextTempPath(path string, randRead func([]byte) (int, error)) (string, error) {
	var randBuf [tempRandomBytes]byte
	n, err := randRead(randBuf[:])
	if err != nil {
		return "", err
	}
	if n != len(randBuf) {
		return "", io.ErrUnexpectedEOF
	}
	return fmt.Sprintf("%s.%s.tmp", path, hex.EncodeToString(randBuf[:])), nil
}

func writeAndSyncTemp(f tempFile, data []byte) error {
	n, err := f.Write(data)
	if err != nil {
		return fmt.Errorf("atomicfile: write temp file: %w", err)
	}
	if n != len(data) {
		return fmt.Errorf("atomicfile: write temp file: %w", io.ErrShortWrite)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("atomicfile: sync temp file: %w", err)
	}
	return nil
}

func renameWithRetry(
	tmp string,
	target string,
	rename func(oldpath, newpath string) error,
	sleep func(time.Duration),
	policy renamePolicy,
) error {
	attempts := policy.attempts
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := rename(tmp, target); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i+1 < attempts && policy.baseDelay > 0 {
			sleep(time.Duration(i+1) * policy.baseDelay)
		}
	}
	return lastErr
}

type tempCleanupState struct {
	closed  bool
	renamed bool
}

func cleanupTemp(
	tmp string,
	f tempFile,
	state tempCleanupState,
	remove func(string) error,
	retErr error,
) error {
	if state.renamed {
		return retErr
	}
	var cleanupErrs []error
	if !state.closed {
		if cerr := f.Close(); cerr != nil {
			cleanupErrs = append(cleanupErrs, fmt.Errorf("atomicfile: close temp on failure: %w", cerr))
		}
	}
	if rerr := remove(tmp); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		cleanupErrs = append(cleanupErrs, fmt.Errorf("atomicfile: remove temp file: %w", rerr))
	}
	if len(cleanupErrs) == 0 {
		return retErr
	}
	if retErr == nil {
		return errors.Join(cleanupErrs...)
	}
	return errors.Join(append([]error{retErr}, cleanupErrs...)...)
}
