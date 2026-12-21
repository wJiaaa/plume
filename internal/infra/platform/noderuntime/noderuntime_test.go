// noderuntime_test.go 覆盖托管 Node 运行时归档测试辅助、四平台清单校验、tar.gz/zip 正常安装、缓存命中、并发单飞与上下文取消测试。
package noderuntime

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testTarEntry struct {
	name, linkname string
	typeflag       byte
	body           []byte
}

type testZipEntry struct {
	name string
	body []byte
	mode os.FileMode
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func buildTestTarGz(t *testing.T, entries []testTarEntry) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Typeflag: e.typeflag, Mode: 0o755, Linkname: e.linkname}
		if e.typeflag == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %q: %v", e.name, err)
		}
		if e.typeflag == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("write tar body %q: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes(), sha256Hex(buf.Bytes())
}

func buildTestZip(t *testing.T, entries []testZipEntry) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		mode := e.mode
		if mode == 0 {
			mode = 0o755
		}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create zip header %q: %v", e.name, err)
		}
		if len(e.body) > 0 {
			if _, err := w.Write(e.body); err != nil {
				t.Fatalf("write zip body %q: %v", e.name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes(), sha256Hex(buf.Bytes())
}

func newSingleTargetManager(dataDir, target string, art PlatformArtifact, client *http.Client, onProgress func(int64, int64)) *Manager {
	return New(Config{
		DataDir: dataDir, Target: target, HTTPClient: client, OnProgress: onProgress,
		ManifestOverride: map[string]PlatformArtifact{target: art},
	})
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("condition not met within %s", timeout)
}

func assertNoStageLeftovers(t *testing.T, dataDir string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dataDir, "runtimes"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read runtimes dir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stageDirPrefix) {
			t.Fatalf("unexpected residual stage entry %q", e.Name())
		}
	}
}

func TestDefaultManifestAndLookup(t *testing.T) {
	if LockedNodeVersion == "" {
		t.Fatal("LockedNodeVersion must not be empty")
	}
	if got, want := CurrentTarget(), runtime.GOOS+"-"+runtime.GOARCH; got != want {
		t.Fatalf("CurrentTarget() = %q, want %q", got, want)
	}
	for _, target := range []string{"darwin-arm64", "darwin-amd64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"} {
		art, ok := LookupArtifact(target)
		if !ok {
			t.Fatalf("LookupArtifact(%q) missing", target)
		}
		if err := ValidateArtifact(art); err != nil {
			t.Fatalf("ValidateArtifact(%q) failed: %v", target, err)
		}
	}
	winArm, ok := LookupArtifact("windows-arm64")
	if !ok {
		t.Fatal("LookupArtifact(windows-arm64) missing")
	}
	wantWinArmURL := "https://nodejs.org/dist/v" + LockedNodeVersion + "/node-v" + LockedNodeVersion + "-win-arm64.zip"
	wantWinArmRel := "node-v" + LockedNodeVersion + "-win-arm64/node.exe"
	const wantWinArmSHA = "88d36e8109736a2fa9bdc596f2cf507a3c52c69cdf96e54f8acd473ec14be853"
	if winArm.ArchiveURL != wantWinArmURL || winArm.ArchiveSHA256 != wantWinArmSHA || winArm.BinaryRelPath != wantWinArmRel || winArm.ArchiveFormat != ArchiveFormatZip {
		t.Fatalf("windows-arm64 manifest mismatch: %+v", winArm)
	}
	cp := DefaultManifest()
	delete(cp, "darwin-arm64")
	if _, ok := LookupArtifact("darwin-arm64"); !ok {
		t.Fatal("mutating DefaultManifest copy must not affect builtin table")
	}
}

func TestResolveTarGzInstallAndCacheHit(t *testing.T) {
	target := CurrentTarget()
	binBytes := []byte("#!/bin/sh\necho managed-node-" + LockedNodeVersion + "\n")
	binSHA := sha256Hex(binBytes)
	relPath := "node-v" + LockedNodeVersion + "-" + target + "/bin/" + installedBinaryName(target)
	archiveBytes, archiveSHA := buildTestTarGz(t, []testTarEntry{
		{name: "node-v" + LockedNodeVersion + "-" + target + "/", typeflag: tar.TypeDir},
		{name: "node-v" + LockedNodeVersion + "-" + target + "/bin/", typeflag: tar.TypeDir},
		{name: relPath, typeflag: tar.TypeReg, body: binBytes},
		// 官方发行包携带的合法相对软链（不逃逸归档根且非目标文件），应忽略而非误杀。
		{name: "node-v" + LockedNodeVersion + "-" + target + "/bin/npm", typeflag: tar.TypeSymlink, linkname: "../lib/node_modules/npm/bin/npm-cli.js"},
	})

	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(archiveBytes)
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	var progressCalls atomic.Int32
	var lastDownloaded atomic.Int64
	art := PlatformArtifact{
		Target: target, ArchiveURL: srv.URL + "/node.tar.gz", ArchiveSHA256: archiveSHA,
		BinaryRelPath: relPath, BinarySHA256: binSHA, ArchiveFormat: ArchiveFormatTarGz,
	}
	mgr := newSingleTargetManager(dataDir, target, art, srv.Client(), func(downloaded, _ int64) {
		progressCalls.Add(1)
		lastDownloaded.Store(downloaded)
	})

	if _, ok := mgr.InstalledPath(); ok {
		t.Fatal("expected InstalledPath() == false before initial Resolve")
	}
	gotPath, err := mgr.Resolve(context.Background())
	if err != nil {
		t.Fatalf("first Resolve failed: %v", err)
	}
	if hits.Load() != 1 || progressCalls.Load() == 0 || lastDownloaded.Load() != int64(len(archiveBytes)) {
		t.Fatalf("unexpected download/progress state: hits=%d calls=%d bytes=%d", hits.Load(), progressCalls.Load(), lastDownloaded.Load())
	}
	if !filepath.IsAbs(gotPath) || gotPath != mgr.BinaryPathFor(target) {
		t.Fatalf("Resolve path = %q, want %q", gotPath, mgr.BinaryPathFor(target))
	}
	if onDisk, err := os.ReadFile(gotPath); err != nil || !bytes.Equal(onDisk, binBytes) {
		t.Fatalf("installed binary mismatch: err=%v", err)
	}
	info, err := os.Lstat(gotPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("installed binary lstat invalid: err=%v mode=%v", err, info.Mode())
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o500 {
		t.Fatalf("installed binary mode = %#o, want 0500", info.Mode().Perm())
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(gotPath), "npm")); !os.IsNotExist(err) {
		t.Fatalf("non-target npm symlink should not be extracted: err=%v", err)
	}

	var meta InstalledMetadata
	metaRaw, err := os.ReadFile(filepath.Join(dataDir, "runtimes", "node-"+LockedNodeVersion, target, "installed.json"))
	if err != nil || json.Unmarshal(metaRaw, &meta) != nil {
		t.Fatalf("read/parse installed.json failed: err=%v", err)
	}
	if meta.Version != LockedNodeVersion || meta.Target != target || meta.BinarySHA256 != binSHA || meta.ArchiveSHA256 != archiveSHA {
		t.Fatalf("unexpected installed.json metadata: %+v", meta)
	}
	assertNoStageLeftovers(t, dataDir)

	if installed, ok := mgr.InstalledPath(); !ok || installed != gotPath {
		t.Fatalf("InstalledPath() = (%q, %v), want (%q, true)", installed, ok, gotPath)
	}
	if p2, err := mgr.Resolve(context.Background()); err != nil || p2 != gotPath {
		t.Fatalf("second Resolve = (%q, %v), want (%q, nil)", p2, err, gotPath)
	}
	if p3, err := mgr.Resolver()(context.Background()); err != nil || p3 != gotPath || hits.Load() != 1 {
		t.Fatalf("Resolver cached hit failed: path=%q err=%v hits=%d", p3, err, hits.Load())
	}
}

func TestResolveZipInstallWindowsTarget(t *testing.T) {
	const target = "windows-amd64"
	binBytes := []byte("MZ-fake-win-node-" + LockedNodeVersion)
	relPath := "node-v" + LockedNodeVersion + "-win-x64/node.exe"
	zipBytes, zipSHA := buildTestZip(t, []testZipEntry{
		{name: relPath, body: binBytes},
		{name: "node-v" + LockedNodeVersion + "-win-x64/README.md", body: []byte("ignore")},
	})

	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	art := PlatformArtifact{
		Target: target, ArchiveURL: srv.URL + "/node-win.zip", ArchiveSHA256: zipSHA,
		BinaryRelPath: relPath, BinarySHA256: sha256Hex(binBytes), ArchiveFormat: ArchiveFormatZip,
	}
	mgr := New(Config{
		DataDir:    dataDir,
		Target:     target,
		Manifest:   map[string]PlatformArtifact{target: art},
		HTTPClient: srv.Client(),
	})

	gotPath, err := mgr.Resolve(context.Background())
	if err != nil {
		t.Fatalf("zip Resolve failed: %v", err)
	}
	wantSuffix := filepath.Join("runtimes", "node-"+LockedNodeVersion, target, "bin", "node.exe")
	if !strings.HasSuffix(gotPath, wantSuffix) {
		t.Fatalf("zip installed path = %q, want suffix %q", gotPath, wantSuffix)
	}
	if data, err := os.ReadFile(gotPath); err != nil || !bytes.Equal(data, binBytes) {
		t.Fatalf("zip binary mismatch: err=%v", err)
	}
	if installed, ok := mgr.InstalledPath(); !ok || installed != gotPath {
		t.Fatalf("zip InstalledPath() = (%q, %v)", installed, ok)
	}
	if _, err := mgr.Resolve(context.Background()); err != nil || hits.Load() != 1 {
		t.Fatalf("zip cached Resolve failed: hits=%d err=%v", hits.Load(), err)
	}
	assertNoStageLeftovers(t, dataDir)
}

func TestResolveConcurrentSingleflight(t *testing.T) {
	target := CurrentTarget()
	relPath := "node-v" + LockedNodeVersion + "/bin/node"
	archiveBytes, archiveSHA := buildTestTarGz(t, []testTarEntry{
		{name: relPath, typeflag: tar.TypeReg, body: []byte("#!/bin/sh\necho sf\n")},
	})

	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		startOnce.Do(func() { close(started) })
		<-release
		_, _ = w.Write(archiveBytes)
	}))
	defer srv.Close()

	art := PlatformArtifact{
		Target: target, ArchiveURL: srv.URL + "/node.tar.gz", ArchiveSHA256: archiveSHA,
		BinaryRelPath: relPath, ArchiveFormat: ArchiveFormatTarGz,
	}
	mgr := newSingleTargetManager(t.TempDir(), target, art, srv.Client(), nil)

	const workers = 4
	paths := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	go func() {
		defer wg.Done()
		paths[0], errs[0] = mgr.Resolve(context.Background())
	}()
	<-started
	for i := 1; i < workers; i++ {
		idx := i
		go func() {
			defer wg.Done()
			paths[idx], errs[idx] = mgr.Resolve(context.Background())
		}()
	}
	waitUntil(t, 2*time.Second, func() bool { return mgr.inflightWaiters.Load() == workers-1 })
	close(release)
	wg.Wait()

	if hits.Load() != 1 {
		t.Fatalf("concurrent Resolve triggered %d downloads, want 1", hits.Load())
	}
	wantPath := mgr.BinaryPathFor(target)
	for i := range workers {
		if errs[i] != nil || paths[i] != wantPath {
			t.Fatalf("worker %d got (%q, %v), want (%q, nil)", i, paths[i], errs[i], wantPath)
		}
	}
}

func TestContextCancelAbortsDownloadViaEnsureInstalledAndResolver(t *testing.T) {
	target := CurrentTarget()
	relPath := "node-v" + LockedNodeVersion + "/bin/node"
	_, archiveSHA := buildTestTarGz(t, []testTarEntry{
		{name: relPath, typeflag: tar.TypeReg, body: []byte("#!/bin/sh\necho node\n")},
	})

	cases := []struct {
		name string
		call func(mgr *Manager, ctx context.Context) (string, error)
	}{
		{
			name: "EnsureInstalled",
			call: func(mgr *Manager, ctx context.Context) (string, error) {
				return mgr.EnsureInstalled(ctx)
			},
		},
		{
			name: "Resolver",
			call: func(mgr *Manager, ctx context.Context) (string, error) {
				return mgr.Resolver()(ctx)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			var startOnce sync.Once
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				startOnce.Do(func() { close(started) })
				<-r.Context().Done()
			}))
			defer srv.Close()

			dataDir := t.TempDir()
			art := PlatformArtifact{
				Target: target, ArchiveURL: srv.URL + "/slow-node.tar.gz", ArchiveSHA256: archiveSHA,
				BinaryRelPath: relPath, ArchiveFormat: ArchiveFormatTarGz,
			}
			mgr := newSingleTargetManager(dataDir, target, art, srv.Client(), nil)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			errCh := make(chan error, 1)
			go func() {
				_, err := tc.call(mgr, ctx)
				errCh <- err
			}()

			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("download did not reach server in time")
			}

			cancel()

			select {
			case err := <-errCh:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("expected context.Canceled, got %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("context cancellation did not abort in-flight download promptly")
			}

			if _, ok := mgr.InstalledPath(); ok {
				t.Fatal("cancelled download must not mark node runtime installed")
			}
			assertNoStageLeftovers(t, dataDir)
		})
	}
}
