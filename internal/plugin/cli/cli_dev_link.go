// cli_dev_link.go 实现 plume-plugin 的 dev（构建+校验+原子安装+DevMode 信任登记+可选监听热重载）、
// link 子命令以及供主应用启动自建 CLI 入口的导出函数 EnsureCLILink。
package plugincli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"plume/internal/infra/storage/atomicfile"
	"plume/internal/plugin/host/trust"
)

// EnsureCLILink 在 <dataDir>/bin 下幂等创建或更新 plume-plugin 可执行入口
// （POSIX 为安全单引号封装脚本 0755，Windows 为 plume-plugin.cmd 批处理包装脚本）。
// 当 dataDir 为空时默认使用 defaultPlumeDataDir()，当 targetBinary 为空时默认使用 os.Executable()。
// 若目标入口已指向同一可执行文件则幂等返回路径，绝不静默吞错。
func EnsureCLILink(dataDir, targetBinary string) (string, error) {
	cleanDataDir := strings.TrimSpace(dataDir)
	if cleanDataDir == "" {
		cleanDataDir = defaultPlumeDataDir()
	}
	exe := strings.TrimSpace(targetBinary)
	if exe == "" {
		self, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("获取当前可执行文件路径失败：%w", err)
		}
		exe = self
	}
	absExe, err := filepath.Abs(exe)
	if err != nil {
		return "", fmt.Errorf("解析可执行文件路径失败：%w", err)
	}
	if strings.ContainsAny(absExe, "\r\n\x00") {
		return "", errors.New("可执行文件路径包含非法控制字符")
	}
	exeInfo, err := os.Stat(absExe)
	if err != nil {
		return "", fmt.Errorf("可执行文件不可访问 %q：%w", absExe, err)
	}
	if !exeInfo.Mode().IsRegular() {
		return "", fmt.Errorf("可执行文件路径不是普通文件：%q", absExe)
	}

	binDir := filepath.Join(filepath.Clean(cleanDataDir), "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return "", fmt.Errorf("创建 CLI 入口目录失败：%w", err)
	}

	var shimPath, shimContent string
	var perm os.FileMode
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(absExe, "\"&|<>%!^") {
			return "", errors.New("Windows 可执行文件路径包含不安全的批处理元字符")
		}
		shimPath = filepath.Join(binDir, "plume-plugin.cmd")
		shimContent = fmt.Sprintf("@echo off\r\n\"%s\" %%*\r\n", absExe)
		perm = 0o755
	} else {
		shimPath = filepath.Join(binDir, "plume-plugin")
		shimContent = fmt.Sprintf("#!/usr/bin/env sh\nexec %s \"$@\"\n", posixShellSingleQuote(absExe))
		perm = 0o755
	}

	if info, err := os.Lstat(shimPath); err == nil {
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			linkTarget, rerr := os.Readlink(shimPath)
			if rerr != nil {
				return "", fmt.Errorf("读取已有符号链接失败：%w", rerr)
			}
			if !filepath.IsAbs(linkTarget) {
				linkTarget = filepath.Join(binDir, linkTarget)
			}
			if filepath.Clean(linkTarget) == filepath.Clean(absExe) {
				return shimPath, nil
			}
		case info.Mode().IsRegular():
			existing, rerr := os.ReadFile(shimPath)
			if rerr != nil {
				return "", fmt.Errorf("读取已有 CLI 入口失败：%w", rerr)
			}
			if bytes.Equal(existing, []byte(shimContent)) {
				if runtime.GOOS != "windows" && info.Mode().Perm() != perm {
					if cerr := os.Chmod(shimPath, perm); cerr != nil {
						return "", fmt.Errorf("修复 CLI 入口权限失败：%w", cerr)
					}
				}
				return shimPath, nil
			}
		default:
			return "", fmt.Errorf("目标 CLI 入口路径已被非普通文件占用：%q", shimPath)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("检查 CLI 入口路径失败：%w", err)
	}

	if err := writeShimAtomic(shimPath, []byte(shimContent), perm); err != nil {
		return "", fmt.Errorf("写入 CLI 入口失败：%w", err)
	}
	return shimPath, nil
}

func writeShimAtomic(shimPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(shimPath)
	tmp, err := os.CreateTemp(dir, ".plume-plugin-link-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName) // 失败路径清理临时包装脚本
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	if err := atomicfile.RenameWithRetry(tmpName, shimPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func cmdLink(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", defaultPlumeDataDir(), "Plume data directory")
	binPath := fs.String("bin", "", "explicit path to plume-plugin executable")
	if err := fs.Parse(args); err != nil {
		return err
	}
	shimPath, err := EnsureCLILink(*dataDir, *binPath)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "已生成命令入口：%s\n", shimPath)
	if fs.NArg() > 0 {
		if absPlugin, err := filepath.Abs(fs.Arg(0)); err == nil {
			fmt.Fprintf(stdout, "开发加载方式：export PLUME_PLUGIN_PATHS=%q\n", absPlugin)
		}
	}
	return nil
}

func cmdDev(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", defaultPlumeDataDir(), "Plume data directory")
	once := fs.Bool("once", false, "build, check, install and register DevMode trust once then exit")
	interval := fs.Duration("interval", time.Second, "polling interval for file changes when watching")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *interval <= 0 {
		return errors.New("--interval 必须大于 0")
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}

	destDir, err := devSyncOnce(absDir, *dataDir, stdout, stderr)
	if err != nil {
		return err
	}
	if *once {
		return nil
	}

	fmt.Fprintf(stdout, "开发监听已启动（每 %s 轮询 %s 变更，热更新目标：%s，Ctrl+C 退出）\n", *interval, absDir, destDir)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	lastFP, err := computeDevWatchFingerprint(absDir)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			curFP, fpErr := computeDevWatchFingerprint(absDir)
			if fpErr != nil {
				fmt.Fprintf(stderr, "dev 监听扫描失败：%v\n", fpErr)
				continue
			}
			if curFP == lastFP {
				continue
			}
			if _, syncErr := devSyncOnce(absDir, *dataDir, stdout, stderr); syncErr != nil {
				fmt.Fprintf(stderr, "dev 热重载失败：%v\n", syncErr)
			}
			// 重建后刷新快照指纹，避免自身更新 manifest.json 触发循环重建。
			if refreshed, rerr := computeDevWatchFingerprint(absDir); rerr == nil {
				lastFP = refreshed
			} else {
				lastFP = curFP
			}
		}
	}
}

func devSyncOnce(absDir, dataDir string, stdout, stderr io.Writer) (string, error) {
	if err := cmdBuild([]string{absDir}, stdout, stderr); err != nil {
		return "", err
	}
	sum, err := checkPluginDir(absDir, false)
	if err != nil {
		return "", err
	}
	destDir, _, err := installPluginDir(absDir, dataDir)
	if err != nil {
		return "", err
	}

	cleanDataDir := strings.TrimSpace(dataDir)
	if cleanDataDir == "" {
		cleanDataDir = defaultPlumeDataDir()
	}
	trustPath := filepath.Join(filepath.Clean(cleanDataDir), "trusted-local.json")
	store, err := trust.OpenLocalTrustStore(trustPath)
	if err != nil {
		return "", fmt.Errorf("打开本机信任表 %s 失败：%w", trustPath, err)
	}
	grantedCaps := make([]string, 0, len(sum.Manifest.Capabilities))
	for _, cg := range sum.Manifest.Capabilities {
		grantedCaps = append(grantedCaps, string(cg.Name))
	}
	sort.Strings(grantedCaps)

	rec := trust.LocalTrustRecord{
		PluginID:       sum.Manifest.ID,
		OriginDir:      destDir,
		ManifestSHA256: sum.ManifestSHA256,
		ArtifactSHA256: sum.ArtifactSHA256,
		UIAssetsDigest: sum.UIAssetsDigest,
		DevMode:        true,
		GrantedCaps:    grantedCaps,
	}
	if err := store.Approve(rec); err != nil {
		return "", fmt.Errorf("写入本机开发信任记录失败：%w", err)
	}
	fmt.Fprintf(stdout, "DEV 已安装 %s@%s 至 %s 并登记 DevMode 信任（%s）\n",
		sum.Manifest.ID, sum.Manifest.Version, destDir, trustPath)
	return destDir, nil
}

func computeDevWatchFingerprint(rootDir string) (string, error) {
	var lines []string
	err := filepath.WalkDir(rootDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == rootDir {
			return nil
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		top := strings.SplitN(slash, "/", 2)[0]
		if d.IsDir() {
			if top == ".git" || top == "release" || top == "node_modules" || top == "bin" || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if slash == "dist/build.json" || d.Name() == ".DS_Store" || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		lines = append(lines, slash+"|"+strconv.FormatInt(info.Size(), 10)+"|"+strconv.FormatInt(info.ModTime().UnixNano(), 10))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(lines)
	h := sha256.New()
	for _, line := range lines {
		_, _ = h.Write([]byte(line))
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func posixShellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
