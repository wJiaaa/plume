// cli_pack_install.go 实现 plume-plugin 的 pack、install、dev 与 link 子命令。
package plugincli

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type packSummary struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Archive string `json:"archive"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

func cmdPack(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	outRoot := fs.String("out", "", "output release directory (default <dir>/release)")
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
	rawManifest, err := os.ReadFile(filepath.Join(absDir, "manifest.json"))
	if err != nil {
		return fmt.Errorf("读取 manifest.json 失败：%w", err)
	}
	m, err := pluginapi.ParseManifest(rawManifest)
	if err != nil {
		return fmt.Errorf("manifest.json 校验失败：%w", err)
	}

	if _, err := os.Stat(filepath.Join(absDir, "README.md")); err != nil {
		fmt.Fprintln(stderr, "提示：插件目录缺少 README.md，建议补充使用说明后再发布至市场。")
	}

	relDir := strings.TrimSpace(*outRoot)
	if relDir == "" {
		relDir = filepath.Join(absDir, "release", m.ID)
	}
	if err := os.MkdirAll(relDir, 0o700); err != nil {
		return err
	}
	archiveName := fmt.Sprintf("%s-%s.tgz", m.ID, m.Version)
	archivePath := filepath.Join(relDir, archiveName)

	size, sha, err := packPluginTarGz(absDir, archivePath)
	if err != nil {
		return err
	}
	sum := packSummary{
		ID:      m.ID,
		Version: m.Version,
		Archive: archiveName,
		SHA256:  sha,
		Size:    size,
	}
	sumRaw, err := json.MarshalIndent(sum, "", "  ")
	if err != nil {
		return err
	}
	sumRaw = append(sumRaw, '\n')
	if err := os.WriteFile(filepath.Join(relDir, "release.json"), sumRaw, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "已打包 %s (size=%d, sha256=%s)\n", archivePath, size, sha[:16])
	return nil
}

func cmdInstall(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", defaultPlumeDataDir(), "Plume data directory")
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
	rawManifest, err := os.ReadFile(filepath.Join(absDir, "manifest.json"))
	if err != nil {
		return fmt.Errorf("读取 manifest.json 失败：%w", err)
	}
	m, err := pluginapi.ParseManifest(rawManifest)
	if err != nil {
		return fmt.Errorf("manifest.json 校验失败：%w", err)
	}
	localRoot := filepath.Join(filepath.Clean(*dataDir), "local-plugins")
	if err := os.MkdirAll(localRoot, 0o700); err != nil {
		return err
	}
	dest := filepath.Join(localRoot, m.ID)
	staging, err := os.MkdirTemp(localRoot, ".install-"+m.ID+"-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)

	if err := copyPluginPayload(absDir, staging); err != nil {
		return err
	}
	if err := atomicReplaceDir(staging, dest); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "已安装到本地插件目录：%s\n", dest)
	return nil
}

func cmdDev(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", defaultPlumeDataDir(), "Plume data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	if err := cmdBuild([]string{dir}, stdout, stderr); err != nil {
		return err
	}
	return cmdInstall([]string{"--data-dir", *dataDir, dir}, stdout)
}

func cmdLink(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", defaultPlumeDataDir(), "Plume data directory")
	binPath := fs.String("bin", "", "explicit path to plume-plugin executable")
	if err := fs.Parse(args); err != nil {
		return err
	}
	exe := strings.TrimSpace(*binPath)
	if exe == "" {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		exe = self
	}
	absExe, err := filepath.Abs(exe)
	if err != nil {
		return err
	}
	exeInfo, err := os.Stat(absExe)
	if err != nil || !exeInfo.Mode().IsRegular() {
		return fmt.Errorf("可执行文件路径无效或不是普通文件：%q", absExe)
	}
	if strings.ContainsAny(absExe, "\r\n\x00") {
		return errors.New("可执行文件路径包含非法控制字符")
	}

	binDir := filepath.Join(filepath.Clean(*dataDir), "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return err
	}

	var shimPath, shimContent string
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(absExe, "\"&|<>%!^") {
			return errors.New("Windows 可执行文件路径包含不安全的批处理元字符")
		}
		shimPath = filepath.Join(binDir, "plume-plugin.cmd")
		shimContent = fmt.Sprintf("@echo off\r\n\"%s\" %%*\r\n", absExe)
	} else {
		shimPath = filepath.Join(binDir, "plume-plugin")
		shimContent = fmt.Sprintf("#!/usr/bin/env sh\nexec %s \"$@\"\n", posixShellSingleQuote(absExe))
	}
	if err := os.WriteFile(shimPath, []byte(shimContent), 0o755); err != nil {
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

func packPluginTarGz(srcRoot, outPath string) (int64, string, error) {
	absOut, _ := filepath.Abs(outPath)
	files, err := collectPackFiles(srcRoot, absOut)
	if err != nil {
		return 0, "", err
	}
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, "", err
	}
	hasher := sha256.New()
	cw := &countingWriter{w: io.MultiWriter(f, hasher)}
	gz := gzip.NewWriter(cw)
	tw := tar.NewWriter(gz)
	fail := func(err error) (int64, string, error) {
		_ = tw.Close()
		_ = gz.Close()
		_ = f.Close()
		return 0, "", err
	}

	for _, rel := range files {
		full := filepath.Join(srcRoot, filepath.FromSlash(rel))
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return fail(fmt.Errorf("拒绝打包非法或软链文件：%s", rel))
		}
		hdr := &tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: int64(info.Mode().Perm()), Size: info.Size()}
		if err := tw.WriteHeader(hdr); err != nil {
			return fail(err)
		}
		in, err := os.Open(full)
		if err != nil {
			return fail(err)
		}
		_, copyErr := io.Copy(tw, in)
		_ = in.Close()
		if copyErr != nil {
			return fail(copyErr)
		}
	}
	if err := tw.Close(); err != nil {
		return fail(err)
	}
	if err := gz.Close(); err != nil {
		_ = f.Close()
		return 0, "", err
	}
	if err := f.Close(); err != nil {
		return 0, "", err
	}
	return cw.n, hex.EncodeToString(hasher.Sum(nil)), nil
}

func collectPackFiles(srcRoot, excludeAbs string) ([]string, error) {
	var rels []string
	err := filepath.WalkDir(srcRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if excludeAbs != "" {
			if absP, aerr := filepath.Abs(path); aerr == nil && absP == excludeAbs {
				return nil
			}
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		slash := filepath.ToSlash(rel)
		top := strings.SplitN(slash, "/", 2)[0]
		if d.IsDir() {
			if top == ".git" || top == "release" || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("插件包禁止包含符号链接：%s", slash)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if top == "bin" || top == "dist" || top == "skills" || top == "assets" ||
			slash == "manifest.json" || slash == "manifest.sig" || slash == "README.md" || slash == "icon.png" || slash == ".mcp.json" {
			rels = append(rels, slash)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(rels) == 0 {
		return nil, errors.New("没有可打包的插件产物")
	}
	sort.Strings(rels)
	return rels, nil
}

func copyPluginPayload(srcRoot, dstRoot string) error {
	files, err := collectPackFiles(srcRoot, "")
	if err != nil {
		return err
	}
	for _, rel := range files {
		src := filepath.Join(srcRoot, filepath.FromSlash(rel))
		dst := filepath.Join(dstRoot, filepath.FromSlash(rel))
		info, err := os.Lstat(src)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("拒绝复制非法或软链文件：%s", rel)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o600)
		if info.Mode()&0o111 != 0 {
			mode = 0o700
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			_ = in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		_ = in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func posixShellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func atomicReplaceDir(staging, dest string) error {
	backup := filepath.Join(filepath.Dir(dest), "."+filepath.Base(dest)+".bak-cli")
	_ = os.RemoveAll(backup)
	hasOld := false
	if _, err := os.Stat(dest); err == nil {
		if err := os.Rename(dest, backup); err != nil {
			return err
		}
		hasOld = true
	}
	if err := os.Rename(staging, dest); err != nil {
		if hasOld {
			_ = os.Rename(backup, dest)
		}
		return err
	}
	if hasOld {
		_ = os.RemoveAll(backup)
	}
	return nil
}
