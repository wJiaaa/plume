// download.go 实现托管 Node 发行归档的 L0 netguard 抗 SSRF/DNS Rebinding HTTPS 流式下载、
// 精确 SHA-256 核验、防路径穿越/防软链单二进制安全提取与原子落位辅助。
package noderuntime

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"plume/internal/infra/netguard"
	"plume/internal/infra/storage/atomicfile"
)

const (
	maxRedirects      = 5
	maxArchiveEntries = 50000
	maxZipSymlinkSize = 4096
)

type stagedBinary struct {
	stageDir, binPath, binSHA string
	binSize                   int64
}

// DefaultHTTPClient 构造禁环境代理、强制 TLS 1.2+ 且复用 L0 netguard 抗 SSRF / DNS Rebinding 拨号器的默认 HTTPS 客户端。
func DefaultHTTPClient() *http.Client {
	return newDownloadHTTPClient(false)
}

func newDownloadHTTPClient(allowLoopback bool) *http.Client {
	return netguard.NewClient(netguard.Options{
		MaxRedirects:      maxRedirects,
		AllowHTTP:         false,
		AllowLoopback:     allowLoopback,
		AllowTunnelFakeIP: true, // 官方锁定域名经本机 TUN Fake-IP 代理下载时放行 198.18.0.0/15，仍强校验 TLS 证书与硬编码 SHA-256
	})
}

func buildRedirectPolicy(allowLoopback bool, next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errors.New("noderuntime: too many redirects")
		}
		if _, err := netguard.ValidateURL(req.URL.String(), false, allowLoopback); err != nil {
			return fmt.Errorf("noderuntime: %w", err)
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
}

func downloadAndExtract(
	ctx context.Context,
	customClient *http.Client,
	allowLoopback bool,
	runtimesDir string,
	artifact PlatformArtifact,
	onProgress func(int64, int64),
) (stagedBinary, error) {
	var client *http.Client
	effectiveLoopback := allowLoopback
	if customClient != nil {
		copied := *customClient
		effectiveLoopback = true
		copied.CheckRedirect = buildRedirectPolicy(true, copied.CheckRedirect)
		client = &copied
	} else {
		client = newDownloadHTTPClient(effectiveLoopback)
		defer client.CloseIdleConnections()
	}
	dlURL, err := netguard.ValidateURL(artifact.ArchiveURL, false, effectiveLoopback)
	if err != nil {
		return stagedBinary{}, fmt.Errorf("noderuntime: %w", err)
	}
	wantRel, err := validateArchiveEntryPath(artifact.BinaryRelPath, false)
	if err != nil {
		return stagedBinary{}, fmt.Errorf("noderuntime: invalid binary path: %w", err)
	}
	if err := os.MkdirAll(runtimesDir, 0o700); err != nil {
		return stagedBinary{}, fmt.Errorf("noderuntime: create runtimes dir: %w", err)
	}
	stageDir, err := os.MkdirTemp(runtimesDir, stageDirPrefix)
	if err != nil {
		return stagedBinary{}, fmt.Errorf("noderuntime: create stage dir: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	archivePath := filepath.Join(stageDir, "archive")
	if err := downloadArchiveToStage(ctx, client, dlURL.String(), archivePath, artifact.ArchiveSHA256, onProgress); err != nil {
		return stagedBinary{}, err
	}
	stagedBinPath := filepath.Join(stageDir, installedBinaryName(artifact.Target))
	var binSHA string
	var binSize int64
	if artifact.ArchiveFormat == ArchiveFormatTarGz {
		binSHA, binSize, err = extractTarGzBinary(archivePath, wantRel, stagedBinPath)
	} else if artifact.ArchiveFormat == ArchiveFormatZip {
		binSHA, binSize, err = extractZipBinary(archivePath, wantRel, stagedBinPath)
	} else {
		err = fmt.Errorf("noderuntime: unsupported archive format %q", artifact.ArchiveFormat)
	}
	_ = os.Remove(archivePath) // 提取完成后立即释放暂存压缩包
	if err != nil {
		return stagedBinary{}, err
	}
	if artifact.BinarySHA256 != "" && subtle.ConstantTimeCompare([]byte(binSHA), []byte(artifact.BinarySHA256)) != 1 {
		return stagedBinary{}, fmt.Errorf("noderuntime: extracted binary sha256 mismatch (got %s)", binSHA)
	}
	if err := os.Chmod(stagedBinPath, 0o500); err != nil {
		return stagedBinary{}, fmt.Errorf("noderuntime: chmod extracted binary: %w", err)
	}
	cleanup = false
	return stagedBinary{stageDir: stageDir, binPath: stagedBinPath, binSHA: binSHA, binSize: binSize}, nil
}

type progressWriter struct {
	downloaded, total int64
	onProgress        func(int64, int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	p.downloaded += int64(len(b))
	if p.onProgress != nil {
		p.onProgress(p.downloaded, p.total)
	}
	return len(b), nil
}

func downloadArchiveToStage(ctx context.Context, client *http.Client, rawURL, dstPath, wantSHA256 string, onProgress func(int64, int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("noderuntime: build request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("noderuntime: download archive: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("noderuntime: unexpected HTTP status %d", resp.StatusCode)
	}
	if resp.ContentLength > MaxArchiveBytes {
		return fmt.Errorf("noderuntime: archive size %d exceeds %d bytes limit", resp.ContentLength, MaxArchiveBytes)
	}
	var extra io.Writer
	if onProgress != nil {
		extra = &progressWriter{total: resp.ContentLength, onProgress: onProgress}
	}
	gotSHA, _, err := streamHashedFile(dstPath, resp.Body, MaxArchiveBytes, extra)
	if err != nil {
		return fmt.Errorf("noderuntime: download archive: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(gotSHA), []byte(wantSHA256)) != 1 {
		_ = os.Remove(dstPath)
		return fmt.Errorf("noderuntime: archive sha256 mismatch (got %s)", gotSHA)
	}
	return nil
}

func extractTarGzBinary(archivePath, wantRel, dstPath string) (binSHA string, binSize int64, err error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", 0, fmt.Errorf("noderuntime: open tar.gz archive: %w", err)
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return "", 0, fmt.Errorf("noderuntime: open gzip stream: %w", err)
	}
	defer gr.Close()

	tr, entries, found := tar.NewReader(gr), 0, false
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", 0, fmt.Errorf("noderuntime: read tar header: %w", err)
		}
		if entries++; entries > maxArchiveEntries {
			return "", 0, errors.New("noderuntime: tar archive exceeds max entry count")
		}
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		cleanName, err := validateArchiveEntryPath(hdr.Name, hdr.Typeflag == tar.TypeDir)
		if err != nil {
			return "", 0, fmt.Errorf("noderuntime: unsafe tar entry %q: %w", hdr.Name, err)
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			if err := checkArchiveLinkEntry(cleanName, wantRel, hdr.Linkname, hdr.Typeflag == tar.TypeLink); err != nil {
				return "", 0, err
			}
			continue
		}
		if cleanName != wantRel {
			continue
		}
		if found || hdr.Typeflag != tar.TypeReg || hdr.Size <= 0 || hdr.Size > MaxBinaryBytes {
			return "", 0, fmt.Errorf("noderuntime: invalid or duplicate tar binary entry %q", wantRel)
		}
		if binSHA, binSize, err = streamHashedFile(dstPath, tr, MaxBinaryBytes, nil); err != nil {
			return "", 0, err
		}
		found = true
	}
	if !found {
		return "", 0, fmt.Errorf("noderuntime: binary %q not found in tar.gz archive", wantRel)
	}
	return binSHA, binSize, nil
}

func extractZipBinary(archivePath, wantRel, dstPath string) (binSHA string, binSize int64, err error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", 0, fmt.Errorf("noderuntime: open zip archive: %w", err)
	}
	defer zr.Close()
	if len(zr.File) > maxArchiveEntries {
		return "", 0, errors.New("noderuntime: zip archive exceeds max entry count")
	}

	found := false
	for _, zf := range zr.File {
		isDir := zf.FileInfo().IsDir()
		cleanName, err := validateArchiveEntryPath(zf.Name, isDir)
		if err != nil {
			return "", 0, fmt.Errorf("noderuntime: unsafe zip entry %q: %w", zf.Name, err)
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			if cleanName == wantRel || isAncestorPath(cleanName, wantRel) {
				return "", 0, fmt.Errorf("noderuntime: zip symlink forbidden at %q", cleanName)
			}
			if err := validateZipSymlink(zf, cleanName, wantRel); err != nil {
				return "", 0, err
			}
			continue
		}
		if cleanName != wantRel {
			continue
		}
		if found || isDir || !zf.Mode().IsRegular() || zf.UncompressedSize64 > uint64(MaxBinaryBytes) {
			return "", 0, fmt.Errorf("noderuntime: invalid or duplicate zip binary entry %q", wantRel)
		}
		rc, err := zf.Open()
		if err != nil {
			return "", 0, fmt.Errorf("noderuntime: open zip entry %q: %w", wantRel, err)
		}
		binSHA, binSize, err = streamHashedFile(dstPath, rc, MaxBinaryBytes, nil)
		if err := errors.Join(err, rc.Close()); err != nil {
			return "", 0, err
		}
		found = true
	}
	if !found {
		return "", 0, fmt.Errorf("noderuntime: binary %q not found in zip archive", wantRel)
	}
	return binSHA, binSize, nil
}

func validateZipSymlink(zf *zip.File, cleanName, wantRel string) error {
	rc, err := zf.Open()
	if err != nil {
		return fmt.Errorf("noderuntime: open zip symlink %q: %w", cleanName, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxZipSymlinkSize+1))
	if err != nil || len(data) == 0 || len(data) > maxZipSymlinkSize {
		return fmt.Errorf("noderuntime: invalid zip symlink %q target", cleanName)
	}
	return checkArchiveLinkEntry(cleanName, wantRel, string(data), false)
}

func atomicReplaceFile(srcPath, dstPath string) error {
	if info, err := os.Lstat(dstPath); err == nil && (info.Mode()&os.ModeSymlink != 0 || info.IsDir()) {
		if remErr := os.RemoveAll(dstPath); remErr != nil {
			return fmt.Errorf("noderuntime: remove non-regular destination %s: %w", dstPath, remErr)
		}
	}
	if err := atomicfile.RenameWithRetry(srcPath, dstPath); err == nil {
		return nil
	} else if runtime.GOOS != "windows" {
		return fmt.Errorf("noderuntime: atomic rename to %s: %w", dstPath, err)
	}
	// Windows 覆写只读文件前需先清只读属性并删除旧目标；若失败由后续 atomicfile.RenameWithRetry 暴露错误。
	_ = os.Chmod(dstPath, 0o600)
	_ = os.Remove(dstPath)
	if err := atomicfile.RenameWithRetry(srcPath, dstPath); err != nil {
		return fmt.Errorf("noderuntime: replace file %s: %w", dstPath, err)
	}
	return nil
}

func hashRegularFile(path string, maxBytes int64) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", 0, err
	}
	if n <= 0 || n > maxBytes {
		return "", 0, fmt.Errorf("noderuntime: file size %d out of bounds", n)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
