// 外部插件二进制私有 staging、隔离启动器契约与生命周期常量定义。
package pluginhost

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	defaultMaxRunningProcesses = 4
	defaultHookQueueCapacity   = 32
	defaultHeartbeatInterval   = 5 * time.Second
	defaultHeartbeatTimeout    = 1 * time.Second
	defaultIdleTimeout         = 60 * time.Second
	defaultShutdownGrace       = 1 * time.Second
	defaultCancelGrace         = 250 * time.Millisecond
	defaultCircuitWindow       = 30 * time.Second
	defaultCircuitOpenDuration = 30 * time.Second
	defaultCircuitThreshold    = 3
	defaultCloseBudget         = 2 * time.Second
	defaultHookTimeoutMs       = 500
	defaultUIActionTimeoutMs   = 2000
)

// RuntimeState 表示单个外部插件实例的生命周期状态机节点。
type RuntimeState string

const (
	StateDiscovered  RuntimeState = "Discovered"
	StateStarting    RuntimeState = "Starting"
	StateReady       RuntimeState = "Ready"
	StateStopping    RuntimeState = "Stopping"
	StateQuarantined RuntimeState = "Quarantined"
	StateOpenCircuit RuntimeState = "OpenCircuit"
)

// VerifiedImage 描述已完成签名与逐字节 SHA-256 校验并复制至宿主不可变私有 staging 的可执行映像。
type VerifiedImage struct {
	PluginID       string
	Version        string
	ManifestSHA256 string
	BinarySHA256   string
	Generation     string // 安装映像摘要（manifestSha256:binarySha256）
	StagedPath     string
	Size           int64
}

// LaunchPolicy 描述外部子进程必须满足的最低 OS 隔离策略。
type LaunchPolicy struct {
	PluginID       string
	Generation     string
	TempDir        string
	MaxMemoryBytes int64
	MaxOpenFiles   int
	AllowNetwork   bool
	AllowSubprocs  bool
}

// Child 抽象由隔离启动器返回的外部进程及其 stdio 管道与进程树回收接口。
// Wait 必须仅等待进程退出而不提前关闭 Stdout/Stderr 读端（基于 os/exec 时须使用 os.Pipe
// 并在 Start 后关闭子端，禁止使用会在 Wait 内关闭父端读管道的 cmd.StdoutPipe/StderrPipe），
// 以确保宿主并发读循环在子进程退出后仍可完整排空内核管道缓冲中的协议帧。
type Child interface {
	PID() int
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	Stderr() io.ReadCloser
	Kill() error
	Wait() error
}

// SandboxLauncher 是宿主启动任何外部二进制的唯一入口。
// 任何未建立满足策略的 OS 隔离边界的启动器必须在执行第一条插件指令前返回 isolation_unavailable。
type SandboxLauncher interface {
	Available() bool
	Launch(ctx context.Context, image VerifiedImage, policy LaunchPolicy) (Child, error)
}

// DenySandboxLauncher 是 Wave 1 生产默认启动器：无 OS 隔离后端时一律在启动前拒绝，零 PID。
type DenySandboxLauncher struct{}

// Available 恒返回 false。
func (DenySandboxLauncher) Available() bool { return false }

// Launch 在执行任何外部指令前返回 isolation_unavailable。
func (DenySandboxLauncher) Launch(_ context.Context, _ VerifiedImage, _ LaunchPolicy) (Child, error) {
	return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "OS isolation backend is unavailable in Wave 1 production build")
}

// verifyStagedImage 校验私有 staging 中的不可变文件是否仍存在且与预期 SHA-256 一致。
func verifyStagedImage(img VerifiedImage) bool {
	if img.StagedPath == "" || img.BinarySHA256 == "" {
		return false
	}
	info, err := os.Lstat(img.StagedPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	sum, _, err := hashRegularFile(img.StagedPath, MaxBinaryBytes)
	return err == nil && sum == img.BinarySHA256
}

// stageVerifiedBinary 将源插件二进制逐字节复制到仅宿主可写的私有 staging 目录，
// 边复制边计算 SHA-256，校验通过后设为只读可执行（0500）并原子发布到不可变代际路径。
func stageVerifiedBinary(stagingRoot string, cand *discoveredPlugin) (VerifiedImage, error) {
	if stagingRoot == "" {
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "staging root not configured")
	}
	if err := os.MkdirAll(stagingRoot, 0o700); err != nil {
		return VerifiedImage{}, fmt.Errorf("create staging root: %w", err)
	}
	genKey := sanitizePathToken(cand.generation)
	genDir := filepath.Join(stagingRoot, cand.id, genKey)
	if err := os.MkdirAll(genDir, 0o700); err != nil {
		return VerifiedImage{}, fmt.Errorf("create staging dir: %w", err)
	}

	binName := "plugin"
	if strings.HasSuffix(cand.artifact.Path, ".exe") {
		binName = "plugin.exe"
	}
	finalPath := filepath.Join(genDir, binName)

	// 如果该不可变代际文件已存在，核对其自身 SHA-256 完好后直接复用，绝不复开可写源路径。
	if info, err := os.Lstat(finalPath); err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		sum, size, herr := hashRegularFile(finalPath, MaxBinaryBytes)
		if herr == nil && sum == cand.artifact.SHA256 {
			return VerifiedImage{
				PluginID:       cand.id,
				Version:        cand.manifest.Version,
				ManifestSHA256: cand.manifestSHA256,
				BinarySHA256:   cand.artifact.SHA256,
				Generation:     cand.generation,
				StagedPath:     finalPath,
				Size:           size,
			}, nil
		}
		_ = os.Chmod(finalPath, 0o600)
		_ = os.Remove(finalPath)
	}

	// 启动前再次验证源路径无 symlink 且大小受控。
	if err := checkArtifactPathNoSymlink(cand.dirPath, cand.artifact.Path); err != nil {
		return VerifiedImage{}, err
	}
	srcPath := filepath.Join(cand.dirPath, filepath.FromSlash(cand.artifact.Path))
	src, err := os.Open(srcPath)
	if err != nil {
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeUntrusted, "failed to open plugin binary")
	}
	defer src.Close()
	srcInfo, err := src.Stat()
	if err != nil || !srcInfo.Mode().IsRegular() || srcInfo.Size() <= 0 || srcInfo.Size() > MaxBinaryBytes {
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeUntrusted, "plugin binary invalid or exceeds 256 MiB")
	}

	randBuf := make([]byte, 8)
	_, _ = rand.Read(randBuf)
	tmpPath := filepath.Join(genDir, ".staging-"+hex.EncodeToString(randBuf))
	dst, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return VerifiedImage{}, fmt.Errorf("create staging temp file: %w", err)
	}

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(dst, hasher), io.LimitReader(src, MaxBinaryBytes+1))
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, fmt.Errorf("stage plugin binary: %v %v", copyErr, closeErr)
	}
	if written <= 0 || written > MaxBinaryBytes {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeInvalidManifest, "staged plugin binary size out of bounds")
	}
	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if gotSHA != cand.artifact.SHA256 {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, pluginapi.NewError(pluginapi.CodeUntrusted, "plugin binary sha256 mismatch")
	}
	if err := os.Chmod(tmpPath, 0o500); err != nil {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, fmt.Errorf("chmod staged binary: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return VerifiedImage{}, fmt.Errorf("publish staged binary: %w", err)
	}

	return VerifiedImage{
		PluginID:       cand.id,
		Version:        cand.manifest.Version,
		ManifestSHA256: cand.manifestSHA256,
		BinarySHA256:   gotSHA,
		Generation:     cand.generation,
		StagedPath:     finalPath,
		Size:           written,
	}, nil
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
	if n > maxBytes {
		return "", 0, fmt.Errorf("file exceeds max bytes")
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func sanitizePathToken(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}
