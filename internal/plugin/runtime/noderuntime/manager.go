// manager.go 实现托管单一版本 Node 运行时的进程内单飞按需下载、本地完整性复核、
// 原子安装落位、启动期残留暂存目录清理与 pluginhost.Config.NodeBinaryResolver 适配器。
package noderuntime

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const defaultResolveTimeout = 5 * time.Minute

// Config 配置托管 Node 运行时管理器的存储根目录、校验清单覆盖、HTTP 客户端、回环开关、取消上下文与进度回调。
type Config struct {
	DataDir          string
	Target           string
	Manifest         map[string]PlatformArtifact
	ManifestOverride map[string]PlatformArtifact
	HTTPClient       *http.Client
	AllowLoopback    bool
	BaseContext      context.Context
	OnProgress       func(downloaded, total int64)
}

type inflightResolve struct {
	done chan struct{}
	path string
	err  error
}

// Manager 并发安全地按需解析、下载、核验并只读托管单一锁定版本的 Node 可执行文件。
// 绝不调用 exec.LookPath("node") 或读取用户 $PATH 中的任意 Node。
type Manager struct {
	dataDir       string
	target        string
	manifest      map[string]PlatformArtifact
	httpClient    *http.Client
	allowLoopback bool
	baseCtx       context.Context
	onProgress    func(downloaded, total int64)

	mu              sync.Mutex
	inflight        *inflightResolve
	inflightWaiters atomic.Int32
}

// New 构造托管 Node 运行时管理器，并在初始化时自动清扫 <DataDir>/runtimes/ 下残留的 .stage-node-* 目录或文件。
func New(cfg Config) *Manager {
	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir != "" {
		if abs, err := filepath.Abs(dataDir); err == nil {
			dataDir = abs
		} else {
			dataDir = filepath.Clean(dataDir)
		}
	}
	target := strings.TrimSpace(cfg.Target)
	if target == "" {
		target = CurrentTarget()
	}
	m := &Manager{
		dataDir:       dataDir,
		target:        target,
		manifest:      buildManifestMap(cfg.Manifest, cfg.ManifestOverride),
		httpClient:    cfg.HTTPClient,
		allowLoopback: cfg.AllowLoopback,
		baseCtx:       cfg.BaseContext,
		onProgress:    cfg.OnProgress,
	}
	if m.dataDir != "" {
		cleanupStaleStaging(m.runtimesDir())
	}
	return m
}

func buildManifestMap(base, override map[string]PlatformArtifact) map[string]PlatformArtifact {
	if len(base) == 0 && len(override) == 0 {
		return DefaultManifest()
	}
	out := make(map[string]PlatformArtifact, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		out[k] = v
	}
	return out
}

// Version 返回当前管理器锁定的单一 Node.js 版本号。
func (m *Manager) Version() string { return LockedNodeVersion }

// Target 返回当前管理器绑定的目标平台键（"<os>-<arch>"）。
func (m *Manager) Target() string {
	if m == nil {
		return CurrentTarget()
	}
	return m.target
}

// BinaryPathFor 返回指定目标平台托管 Node 二进制的规范绝对路径（<DataDir>/runtimes/node-<ver>/<target>/bin/node(.exe)）。
func (m *Manager) BinaryPathFor(target string) string {
	if m == nil || m.dataDir == "" {
		return ""
	}
	t := strings.TrimSpace(target)
	if t == "" {
		t = m.target
	}
	if !isValidTarget(t) {
		return ""
	}
	return filepath.Join(m.targetRootDir(t), "bin", installedBinaryName(t))
}

// InstalledPath 纯本地核验当前平台的托管 Node 二进制是否已完整安装（不触发网络请求），供设置与诊断面板展示。
func (m *Manager) InstalledPath() (string, bool) {
	if m == nil || m.dataDir == "" {
		return "", false
	}
	artifact, err := m.resolveTargetArtifact()
	if err != nil {
		return "", false
	}
	binPath, err := m.verifyInstalled(artifact)
	if err != nil {
		return "", false
	}
	return binPath, true
}

// EnsureInstalled 确保当前平台的托管 Node 运行时已按需安装并通过完整性核验，透传调用方上下文以支持立即取消。
func (m *Manager) EnsureInstalled(ctx context.Context) (string, error) {
	return m.Resolve(ctx)
}

// Resolver 返回透传调用方上下文的托管 Node 解析闭包；调用方取消 ctx 时立即中断在途下载，不再阻塞关停。
func (m *Manager) Resolver() func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if ctx == nil {
			ctx = context.Background()
		}
		resolveCtx, cancel := context.WithTimeout(ctx, defaultResolveTimeout)
		defer cancel()
		return m.Resolve(resolveCtx)
	}
}

// Resolve 解析当前平台的托管 Node 二进制绝对路径：
// 本地存在且通过非软链与 SHA-256 完整性复核时零网络直接返回；否则进程内单飞按需下载校验并原子落位。
func (m *Manager) Resolve(ctx context.Context) (string, error) {
	if m == nil || m.dataDir == "" {
		return "", errors.New("noderuntime: manager or data directory is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	artifact, err := m.resolveTargetArtifact()
	if err != nil {
		return "", err
	}

	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		m.mu.Lock()
		if call := m.inflight; call != nil {
			m.inflightWaiters.Add(1)
			m.mu.Unlock()
			select {
			case <-call.done:
				m.inflightWaiters.Add(-1)
				// 若领跑协程因自身上下文取消或超时退出而本调用方仍有效，顺延重入竞争。
				if (errors.Is(call.err, context.Canceled) || errors.Is(call.err, context.DeadlineExceeded)) && ctx.Err() == nil {
					continue
				}
				return call.path, call.err
			case <-ctx.Done():
				m.inflightWaiters.Add(-1)
				return "", ctx.Err()
			}
		}
		call := &inflightResolve{done: make(chan struct{})}
		m.inflight = call
		m.mu.Unlock()

		completed := false
		defer func() {
			if !completed {
				m.mu.Lock()
				call.err = errors.New("noderuntime: resolve aborted")
				m.inflight = nil
				close(call.done)
				m.mu.Unlock()
			}
		}()

		path, rerr := m.verifyInstalled(artifact)
		if rerr != nil {
			path, rerr = m.installArtifact(ctx, artifact)
		}
		m.mu.Lock()
		call.path, call.err = path, rerr
		m.inflight = nil
		completed = true
		close(call.done)
		m.mu.Unlock()
		return path, rerr
	}
}

func (m *Manager) resolveTargetArtifact() (PlatformArtifact, error) {
	if !isValidTarget(m.target) {
		return PlatformArtifact{}, fmt.Errorf("noderuntime: invalid target platform %q", m.target)
	}
	art, ok := m.manifest[m.target]
	if !ok {
		return PlatformArtifact{}, fmt.Errorf("noderuntime: unsupported platform target %q", m.target)
	}
	if art.Target == "" {
		art.Target = m.target
	}
	if art.Target != m.target {
		return PlatformArtifact{}, fmt.Errorf("noderuntime: manifest target %q does not match %q", art.Target, m.target)
	}
	if err := ValidateArtifact(art); err != nil {
		return PlatformArtifact{}, err
	}
	return art, nil
}

func (m *Manager) installArtifact(ctx context.Context, artifact PlatformArtifact) (string, error) {
	if err := m.verifyDirChainNoSymlinks(artifact.Target, false); err != nil {
		return "", err
	}
	staged, err := downloadAndExtract(ctx, m.httpClient, m.allowLoopback, m.runtimesDir(), artifact, m.onProgress)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(staged.stageDir) }()

	binPath := m.BinaryPathFor(artifact.Target)
	if err := os.MkdirAll(filepath.Dir(binPath), 0o700); err != nil {
		return "", fmt.Errorf("noderuntime: create runtime bin dir: %w", err)
	}
	if err := m.verifyDirChainNoSymlinks(artifact.Target, true); err != nil {
		return "", err
	}
	if err := atomicReplaceFile(staged.binPath, binPath); err != nil {
		return "", err
	}
	meta := InstalledMetadata{
		Version:       LockedNodeVersion,
		Target:        artifact.Target,
		ArchiveURL:    artifact.ArchiveURL,
		ArchiveSHA256: artifact.ArchiveSHA256,
		BinaryRelPath: artifact.BinaryRelPath,
		BinarySHA256:  staged.binSHA,
		BinarySize:    staged.binSize,
		InstalledAt:   time.Now().UTC().Format(time.RFC3339),
	}
	tmpMeta, err := stageInstalledMetadata(staged.stageDir, meta)
	if err != nil {
		return "", err
	}
	if err := atomicReplaceFile(tmpMeta, m.metadataPathFor(artifact.Target)); err != nil {
		return "", err
	}
	return m.verifyInstalled(artifact)
}

func (m *Manager) verifyInstalled(artifact PlatformArtifact) (string, error) {
	if err := m.verifyDirChainNoSymlinks(artifact.Target, true); err != nil {
		return "", err
	}
	binPath := m.BinaryPathFor(artifact.Target)
	info, err := os.Lstat(binPath)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > MaxBinaryBytes {
		return "", errors.New("noderuntime: installed node binary is invalid or symlink")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
		return "", errors.New("noderuntime: installed node binary is not executable")
	}

	meta, metaErr := readInstalledMetadata(m.metadataPathFor(artifact.Target))
	wantBinSHA := artifact.BinarySHA256
	var wantBinSize int64
	if metaErr == nil {
		if err := validateInstalledMetadata(meta, artifact); err != nil {
			return "", err
		}
		if wantBinSHA == "" {
			wantBinSHA = meta.BinarySHA256
		}
		wantBinSize = meta.BinarySize
	} else if wantBinSHA == "" || !errors.Is(metaErr, os.ErrNotExist) {
		return "", fmt.Errorf("noderuntime: installed metadata verification failed: %w", metaErr)
	}

	gotSHA, gotSize, err := hashRegularFile(binPath, MaxBinaryBytes)
	if err != nil {
		return "", err
	}
	if subtle.ConstantTimeCompare([]byte(gotSHA), []byte(wantBinSHA)) != 1 || (wantBinSize > 0 && gotSize != wantBinSize) {
		return "", errors.New("noderuntime: installed node binary integrity mismatch")
	}
	return binPath, nil
}

func (m *Manager) verifyDirChainNoSymlinks(target string, requireExist bool) error {
	cur := m.dataDir
	for _, part := range []string{"runtimes", "node-" + LockedNodeVersion, target, "bin"} {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && !requireExist {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("noderuntime: unsafe directory entry at %s", cur)
		}
	}
	return nil
}

func (m *Manager) runtimesDir() string { return filepath.Join(m.dataDir, "runtimes") }

func (m *Manager) targetRootDir(target string) string {
	return filepath.Join(m.runtimesDir(), "node-"+LockedNodeVersion, target)
}

func (m *Manager) metadataPathFor(target string) string {
	return filepath.Join(m.targetRootDir(target), "installed.json")
}

func cleanupStaleStaging(runtimesDir string) {
	info, err := os.Lstat(runtimesDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	entries, err := os.ReadDir(runtimesDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), stageDirPrefix) {
			// 启动期清扫残留暂存目录属最佳努力操作，不阻断管理器构造。
			_ = os.RemoveAll(filepath.Join(runtimesDir, entry.Name()))
		}
	}
}
