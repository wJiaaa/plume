package atomicfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("expected temp files to be cleaned up in %s, found %q", dir, entry.Name())
		}
	}
}

func assertPrivateModeIfSupported(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("expected file mode 0600 on %s, got %04o", path, got)
	}
}

func TestWritePrivateCreateOverwriteAndEmpty(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "secret.json")

	// 1. 隔离目录首写。
	initial := []byte(`{"token":"initial-value"}` + "\n")
	if err := WritePrivate(target, initial); err != nil {
		t.Fatalf("first WritePrivate failed: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read initial target: %v", err)
	}
	if !bytes.Equal(got, initial) {
		t.Fatalf("initial bytes mismatch: want %q, got %q", initial, got)
	}
	assertPrivateModeIfSupported(t, target)
	assertNoTempFiles(t, dir)

	// 2. 即使旧文件权限更宽，原子替换后在受支持平台仍维持 0600 并完整覆盖内容。
	if runtime.GOOS != "windows" {
		if err := os.Chmod(target, 0o644); err != nil {
			t.Fatalf("chmod target before overwrite: %v", err)
		}
	}
	updated := []byte(`{"token":"updated-shorter"}`)
	if err := WritePrivate(target, updated); err != nil {
		t.Fatalf("overwrite WritePrivate failed: %v", err)
	}
	got, err = os.ReadFile(target)
	if err != nil {
		t.Fatalf("read updated target: %v", err)
	}
	if !bytes.Equal(got, updated) {
		t.Fatalf("updated bytes mismatch: want %q, got %q", updated, got)
	}
	assertPrivateModeIfSupported(t, target)
	assertNoTempFiles(t, dir)

	// 3. 写入空内容（0 字节）。
	if err := WritePrivate(target, []byte{}); err != nil {
		t.Fatalf("empty WritePrivate failed: %v", err)
	}
	got, err = os.ReadFile(target)
	if err != nil {
		t.Fatalf("read empty target: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 bytes after empty write, got %d (%q)", len(got), got)
	}
	assertPrivateModeIfSupported(t, target)
	assertNoTempFiles(t, dir)
}

func TestWritePrivateInputAndMissingParentDirErrors(t *testing.T) {
	if err := WritePrivate("   ", []byte("x")); err == nil {
		t.Fatal("expected error on empty target path")
	}

	missingParent := filepath.Join(t.TempDir(), "not-created-yet", "file.json")
	if err := WritePrivate(missingParent, []byte("x")); err == nil {
		t.Fatal("expected error when parent directory does not exist")
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected wrapped os.ErrNotExist, got %v", err)
	}
}

func TestWritePrivateRealRenameFailureCleansTempFile(t *testing.T) {
	dir := t.TempDir()
	// 目标路径是一个已存在的目录，真实 os.Rename(file, dir) 必定失败，同时已创建的同目录临时文件必须被清理。
	targetDir := filepath.Join(dir, "existing-dir")
	if err := os.Mkdir(targetDir, 0o700); err != nil {
		t.Fatalf("mkdir targetDir: %v", err)
	}
	if err := WritePrivate(targetDir, []byte("cannot-replace-dir")); err == nil {
		t.Fatal("expected error when replacing an existing directory")
	}
	info, err := os.Stat(targetDir)
	if err != nil || !info.IsDir() {
		t.Fatalf("expected existing directory intact, info=%v err=%v", info, err)
	}
	assertNoTempFiles(t, dir)
}

type stubTempFile struct {
	real     *os.File
	writeFn  func([]byte) (int, error)
	syncErr  error
	closeErr error
	closed   bool
}

func (s *stubTempFile) Write(p []byte) (int, error) {
	if s.writeFn != nil {
		return s.writeFn(p)
	}
	return s.real.Write(p)
}

func (s *stubTempFile) Sync() error {
	if s.syncErr != nil {
		return s.syncErr
	}
	return s.real.Sync()
}

func (s *stubTempFile) Close() error {
	s.closed = true
	cerr := s.real.Close()
	if s.closeErr != nil {
		return s.closeErr
	}
	return cerr
}

func TestWritePrivateFailurePreservesTargetAndCleansTemp(t *testing.T) {
	injectedErr := errors.New("injected disk failure")

	cases := []struct {
		name      string
		setupOps  func(base writeOps) writeOps
		wantErrIs error
	}{
		{
			name: "write_error",
			setupOps: func(base writeOps) writeOps {
				base.openTemp = func(path string) (tempFile, error) {
					f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
					if err != nil {
						return nil, err
					}
					return &stubTempFile{
						real: f,
						writeFn: func([]byte) (int, error) {
							return 0, injectedErr
						},
					}, nil
				}
				return base
			},
			wantErrIs: injectedErr,
		},
		{
			name: "short_write",
			setupOps: func(base writeOps) writeOps {
				base.openTemp = func(path string) (tempFile, error) {
					f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
					if err != nil {
						return nil, err
					}
					return &stubTempFile{
						real: f,
						writeFn: func(p []byte) (int, error) {
							if len(p) == 0 {
								return 0, nil
							}
							return len(p) - 1, nil
						},
					}, nil
				}
				return base
			},
			wantErrIs: io.ErrShortWrite,
		},
		{
			name: "sync_error",
			setupOps: func(base writeOps) writeOps {
				base.openTemp = func(path string) (tempFile, error) {
					f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
					if err != nil {
						return nil, err
					}
					return &stubTempFile{real: f, syncErr: injectedErr}, nil
				}
				return base
			},
			wantErrIs: injectedErr,
		},
		{
			name: "close_error",
			setupOps: func(base writeOps) writeOps {
				base.openTemp = func(path string) (tempFile, error) {
					f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
					if err != nil {
						return nil, err
					}
					return &stubTempFile{real: f, closeErr: injectedErr}, nil
				}
				return base
			},
			wantErrIs: injectedErr,
		},
		{
			name: "chmod_error",
			setupOps: func(base writeOps) writeOps {
				base.chmod = func(string, os.FileMode) error { return injectedErr }
				return base
			},
			wantErrIs: injectedErr,
		},
		{
			name: "rename_error",
			setupOps: func(base writeOps) writeOps {
				base.rename = func(string, string) error { return injectedErr }
				return base
			},
			wantErrIs: injectedErr,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "config.json")
			original := []byte(`{"version":"old-intact-payload"}`)
			if err := WritePrivate(target, original); err != nil {
				t.Fatalf("seed target: %v", err)
			}

			ops := tc.setupOps(defaultWriteOps())
			err := writeFileWith(target, []byte(`{"version":"new-payload"}`), privateFileMode, ops)
			if err == nil {
				t.Fatalf("expected error in case %s", tc.name)
			}
			if !errors.Is(err, tc.wantErrIs) {
				t.Fatalf("case %s: want errors.Is(%v), got %v", tc.name, tc.wantErrIs, err)
			}

			got, rerr := os.ReadFile(target)
			if rerr != nil {
				t.Fatalf("read original target after failure: %v", rerr)
			}
			if !bytes.Equal(got, original) {
				t.Fatalf("original target corrupted after %s: want %q, got %q", tc.name, original, got)
			}
			assertNoTempFiles(t, dir)
		})
	}
}

func TestWritePrivateWindowsRenameRetryPolicy(t *testing.T) {
	winPolicy := defaultRenamePolicy("windows")
	if winPolicy.attempts != 8 || winPolicy.baseDelay != 15*time.Millisecond {
		t.Fatalf("unexpected windows rename policy: %+v", winPolicy)
	}
	unixPolicy := defaultRenamePolicy("darwin")
	if unixPolicy.attempts != 1 {
		t.Fatalf("unexpected non-windows rename policy: %+v", unixPolicy)
	}

	// 场景 1：前 3 次重命名因瞬时占用失败，第 4 次成功替换并记录递增退避。
	t.Run("transient_failure_then_success", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "oauth.json")
		if err := WritePrivate(target, []byte("old-token")); err != nil {
			t.Fatalf("seed target: %v", err)
		}

		var attempts int
		var delays []time.Duration
		ops := defaultWriteOps()
		ops.policy = winPolicy
		ops.sleep = func(d time.Duration) { delays = append(delays, d) }
		ops.rename = func(oldpath, newpath string) error {
			attempts++
			if attempts < 4 {
				return errors.New("sharing violation")
			}
			return os.Rename(oldpath, newpath)
		}

		want := []byte("new-token-after-retry")
		if err := writeFileWith(target, want, privateFileMode, ops); err != nil {
			t.Fatalf("expected retry success, got %v", err)
		}
		if attempts != 4 {
			t.Fatalf("expected 4 rename attempts, got %d", attempts)
		}
		wantDelays := []time.Duration{15 * time.Millisecond, 30 * time.Millisecond, 45 * time.Millisecond}
		if !reflect.DeepEqual(delays, wantDelays) {
			t.Fatalf("backoff mismatch: want %v, got %v", wantDelays, delays)
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read replaced target: %v", err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("replaced content mismatch: want %q, got %q", want, got)
		}
		assertPrivateModeIfSupported(t, target)
		assertNoTempFiles(t, dir)
	})

	// 场景 2：8 次重试持续失败，返回最后一次错误、旧目标完好且临时文件被清理。
	t.Run("persistent_failure_preserves_old_and_cleans_temp", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "oauth.json")
		original := []byte("old-token-must-survive")
		if err := WritePrivate(target, original); err != nil {
			t.Fatalf("seed target: %v", err)
		}

		finalErr := errors.New("persistent access denied")
		var attempts int
		var delays []time.Duration
		ops := defaultWriteOps()
		ops.policy = winPolicy
		ops.sleep = func(d time.Duration) { delays = append(delays, d) }
		ops.rename = func(string, string) error {
			attempts++
			if attempts == winPolicy.attempts {
				return finalErr
			}
			return fmt.Errorf("transient error #%d", attempts)
		}

		err := writeFileWith(target, []byte("new-token-lost"), privateFileMode, ops)
		if !errors.Is(err, finalErr) {
			t.Fatalf("expected final attempt error, got %v", err)
		}
		if attempts != 8 {
			t.Fatalf("expected 8 rename attempts, got %d", attempts)
		}
		wantDelays := []time.Duration{
			15 * time.Millisecond,
			30 * time.Millisecond,
			45 * time.Millisecond,
			60 * time.Millisecond,
			75 * time.Millisecond,
			90 * time.Millisecond,
			105 * time.Millisecond,
		}
		if !reflect.DeepEqual(delays, wantDelays) {
			t.Fatalf("full backoff schedule mismatch: want %v, got %v", wantDelays, delays)
		}
		got, rerr := os.ReadFile(target)
		if rerr != nil {
			t.Fatalf("read original target: %v", rerr)
		}
		if !bytes.Equal(got, original) {
			t.Fatalf("original content altered: want %q, got %q", original, got)
		}
		assertNoTempFiles(t, dir)
	})
}

func TestWritePrivateConcurrentWritersProduceWholeVersion(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "concurrent.json")

	// 构造两个不同长度、全字段可识别的完整版本，检测是否存在截断或交错拼接。
	payloadA := []byte(strings.Repeat("AAAA-version-alpha-0123456789|", 256))
	payloadB := []byte(strings.Repeat("BBBB-version-beta-9876543210!", 384))

	if err := WritePrivate(target, payloadA); err != nil {
		t.Fatalf("seed target: %v", err)
	}

	const iterations = 40
	errCh := make(chan error, 8)
	var wg sync.WaitGroup
	start := make(chan struct{})

	// 4 个并发写者 + 2 个并发读者同时验证任意时刻读到的均是完整版本之一。
	for w := 0; w < 4; w++ {
		payload := payloadA
		if w%2 == 1 {
			payload = payloadB
		}
		wg.Add(1)
		go func(data []byte) {
			defer wg.Done()
			<-start
			for i := 0; i < iterations; i++ {
				if err := WritePrivate(target, data); err != nil {
					errCh <- err
					return
				}
			}
		}(payload)
	}
	for r := 0; r < 2; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < iterations*2; i++ {
				got, err := os.ReadFile(target)
				if err != nil {
					errCh <- err
					return
				}
				if !bytes.Equal(got, payloadA) && !bytes.Equal(got, payloadB) {
					errCh <- fmt.Errorf("observed torn/mixed content (len=%d)", len(got))
					return
				}
			}
		}()
	}

	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent atomic write/read error: %v", err)
	}

	finalBytes, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read final target: %v", err)
	}
	if !bytes.Equal(finalBytes, payloadA) && !bytes.Equal(finalBytes, payloadB) {
		t.Fatalf("final content is neither version A nor B (len=%d)", len(finalBytes))
	}
	assertPrivateModeIfSupported(t, target)
	assertNoTempFiles(t, dir)
}

func TestRenameWithRetry(t *testing.T) {
	t.Run("real_file_and_dir_rename_success", func(t *testing.T) {
		dir := t.TempDir()
		srcFile := filepath.Join(dir, "staged.tmp")
		dstFile := filepath.Join(dir, "target.dat")
		if err := os.WriteFile(dstFile, []byte("old-data"), 0o600); err != nil {
			t.Fatalf("seed dstFile: %v", err)
		}
		if err := os.WriteFile(srcFile, []byte("new-data"), 0o600); err != nil {
			t.Fatalf("seed srcFile: %v", err)
		}
		if err := RenameWithRetry(srcFile, dstFile); err != nil {
			t.Fatalf("RenameWithRetry file failed: %v", err)
		}
		got, err := os.ReadFile(dstFile)
		if err != nil || string(got) != "new-data" {
			t.Fatalf("renamed file mismatch: got=%q err=%v", got, err)
		}
		if _, err := os.Stat(srcFile); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected source file gone after rename, err=%v", err)
		}

		srcDir := filepath.Join(dir, "staged-plugin")
		dstDir := filepath.Join(dir, "installed-plugin")
		if err := os.Mkdir(srcDir, 0o700); err != nil {
			t.Fatalf("mkdir srcDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(srcDir, "manifest.json"), []byte(`{"id":"demo"}`), 0o600); err != nil {
			t.Fatalf("seed dir file: %v", err)
		}
		if err := RenameWithRetry(srcDir, dstDir); err != nil {
			t.Fatalf("RenameWithRetry dir failed: %v", err)
		}
		manifest, err := os.ReadFile(filepath.Join(dstDir, "manifest.json"))
		if err != nil || string(manifest) != `{"id":"demo"}` {
			t.Fatalf("renamed dir content mismatch: got=%q err=%v", manifest, err)
		}
	})

	t.Run("real_missing_source_fails", func(t *testing.T) {
		dir := t.TempDir()
		err := RenameWithRetry(filepath.Join(dir, "missing.tmp"), filepath.Join(dir, "dst.dat"))
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected os.ErrNotExist, got %v", err)
		}
	})

	t.Run("transient_failure_then_success", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "a.tmp")
		dst := filepath.Join(dir, "a.json")
		if err := os.WriteFile(src, []byte("after-retry"), 0o600); err != nil {
			t.Fatalf("seed src: %v", err)
		}
		var attempts int
		var delays []time.Duration
		err := renameWithRetry(src, dst, func(oldpath, newpath string) error {
			attempts++
			if attempts < 4 {
				return errors.New("sharing violation")
			}
			return os.Rename(oldpath, newpath)
		}, func(d time.Duration) {
			delays = append(delays, d)
		}, defaultRenamePolicy("windows"))
		if err != nil {
			t.Fatalf("expected retry success, got %v", err)
		}
		if attempts != 4 {
			t.Fatalf("expected 4 attempts, got %d", attempts)
		}
		wantDelays := []time.Duration{15 * time.Millisecond, 30 * time.Millisecond, 45 * time.Millisecond}
		if !reflect.DeepEqual(delays, wantDelays) {
			t.Fatalf("backoff mismatch: want %v, got %v", wantDelays, delays)
		}
		got, rerr := os.ReadFile(dst)
		if rerr != nil || string(got) != "after-retry" {
			t.Fatalf("renamed target mismatch: got=%q err=%v", got, rerr)
		}
	})

	t.Run("persistent_failure_returns_last_error", func(t *testing.T) {
		finalErr := errors.New("persistent lock")
		var attempts int
		var delays []time.Duration
		err := renameWithRetry("src.tmp", "dst.dat", func(string, string) error {
			attempts++
			if attempts == windowsRenameAttempts {
				return finalErr
			}
			return fmt.Errorf("transient #%d", attempts)
		}, func(d time.Duration) {
			delays = append(delays, d)
		}, defaultRenamePolicy("windows"))
		if !errors.Is(err, finalErr) {
			t.Fatalf("expected last error %v, got %v", finalErr, err)
		}
		if attempts != windowsRenameAttempts {
			t.Fatalf("expected %d attempts, got %d", windowsRenameAttempts, attempts)
		}
		wantDelays := []time.Duration{
			15 * time.Millisecond,
			30 * time.Millisecond,
			45 * time.Millisecond,
			60 * time.Millisecond,
			75 * time.Millisecond,
			90 * time.Millisecond,
			105 * time.Millisecond,
		}
		if !reflect.DeepEqual(delays, wantDelays) {
			t.Fatalf("backoff schedule mismatch: want %v, got %v", wantDelays, delays)
		}
	})

	t.Run("non_windows_single_attempt", func(t *testing.T) {
		for _, goos := range []string{"darwin", "linux"} {
			boom := errors.New("permission denied")
			var attempts int
			var delays []time.Duration
			err := renameWithRetry("src.tmp", "dst.dat", func(string, string) error {
				attempts++
				return boom
			}, func(d time.Duration) {
				delays = append(delays, d)
			}, defaultRenamePolicy(goos))
			if !errors.Is(err, boom) {
				t.Fatalf("%s: expected error %v, got %v", goos, boom, err)
			}
			if attempts != 1 {
				t.Fatalf("%s: expected 1 attempt, got %d", goos, attempts)
			}
			if len(delays) != 0 {
				t.Fatalf("%s: expected no sleep on non-windows, got %v", goos, delays)
			}
		}
	})
}

func TestEnsurePrivateDir(t *testing.T) {
	if err := EnsurePrivateDir(""); err != nil {
		t.Fatalf("EnsurePrivateDir empty failed: %v", err)
	}
	if err := EnsurePrivateDir("."); err != nil {
		t.Fatalf("EnsurePrivateDir dot failed: %v", err)
	}
	target := filepath.Join(t.TempDir(), "nested", "private")
	if err := EnsurePrivateDir(target); err != nil {
		t.Fatalf("EnsurePrivateDir create failed: %v", err)
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		t.Fatalf("EnsurePrivateDir target missing: info=%v err=%v", info, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("newly created dir perm = %o, want 0700", info.Mode().Perm())
	}
	if err := EnsurePrivateDir(target); err != nil {
		t.Fatalf("EnsurePrivateDir existing dir failed: %v", err)
	}
}

func TestWriteFilePermAndQuarantineCorrupt(t *testing.T) {
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "shim.sh")
	if err := WriteFile(scriptPath, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatalf("WriteFile 0755 failed: %v", err)
	}
	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Fatalf("WriteFile perm = %o, want 0755", info.Mode().Perm())
	}
	if err := WriteFile(scriptPath, []byte("bad"), 0); err == nil {
		t.Fatal("WriteFile with zero mode must return error")
	}

	corruptPath := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(corruptPath, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	quarantined, err := QuarantineCorrupt(corruptPath)
	if err != nil {
		t.Fatalf("QuarantineCorrupt failed: %v", err)
	}
	if _, statErr := os.Stat(corruptPath); !os.IsNotExist(statErr) {
		t.Fatalf("original corrupt file should be moved, statErr=%v", statErr)
	}
	got, err := os.ReadFile(quarantined)
	if err != nil || string(got) != "{broken" {
		t.Fatalf("quarantined payload mismatch: got=%q err=%v", got, err)
	}

	// 同毫秒冲突时 CorruptBackupPath 必须生成带随机后缀的独立路径。
	ts := time.UnixMilli(1700000000123)
	first, err := CorruptBackupPath(corruptPath, ts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := CorruptBackupPath(corruptPath, ts)
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatalf("collision backup path must differ from %q", first)
	}
}
