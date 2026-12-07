// noderuntime_security_test.go 覆盖托管 Node 运行时 SHA-256 篡改拦截、路径穿越与软链防御、抗 SSRF、禁退回 PATH 与陈旧暂存清扫测试。
package noderuntime

import (
	"archive/tar"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/infra/netguard"
)

func TestResolveRejectsArchiveSHA256Mismatch(t *testing.T) {
	target := CurrentTarget()
	archiveBytes, wantSHA := buildTestTarGz(t, []testTarEntry{
		{name: "node-v24/bin/node", typeflag: tar.TypeReg, body: []byte("real-node")},
	})
	tampered := append([]byte(nil), archiveBytes...)
	tampered[len(tampered)-1] ^= 0xff

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(tampered)
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	art := PlatformArtifact{
		Target: target, ArchiveURL: srv.URL + "/node.tar.gz", ArchiveSHA256: wantSHA,
		BinaryRelPath: "node-v24/bin/node", ArchiveFormat: ArchiveFormatTarGz,
	}
	mgr := newSingleTargetManager(dataDir, target, art, srv.Client(), nil)
	if _, err := mgr.Resolve(context.Background()); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected archive sha256 mismatch error, got %v", err)
	}
	if _, ok := mgr.InstalledPath(); ok {
		t.Fatal("tampered archive must not result in installed binary")
	}
	assertNoStageLeftovers(t, dataDir)
}

func TestResolveTamperedBinaryOnDiskRejectedAndReverified(t *testing.T) {
	for _, pinBinarySHA := range []bool{true, false} {
		name := "installed_json_digest"
		if pinBinarySHA {
			name = "manifest_binary_sha256"
		}
		t.Run(name, func(t *testing.T) {
			target := CurrentTarget()
			binBytes := []byte("#!/bin/sh\necho authentic-node\n")
			relPath := "node-v24/bin/node"
			archiveBytes, archiveSHA := buildTestTarGz(t, []testTarEntry{
				{name: relPath, typeflag: tar.TypeReg, body: binBytes},
			})

			var hits atomic.Int32
			var failServer atomic.Bool
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if failServer.Load() {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				_, _ = w.Write(archiveBytes)
			}))
			defer srv.Close()

			art := PlatformArtifact{
				Target: target, ArchiveURL: srv.URL + "/node.tar.gz", ArchiveSHA256: archiveSHA,
				BinaryRelPath: relPath, ArchiveFormat: ArchiveFormatTarGz,
			}
			if pinBinarySHA {
				art.BinarySHA256 = sha256Hex(binBytes)
			}
			mgr := newSingleTargetManager(t.TempDir(), target, art, srv.Client(), nil)

			binPath, err := mgr.Resolve(context.Background())
			if err != nil {
				t.Fatalf("initial Resolve failed: %v", err)
			}
			if err := os.Chmod(binPath, 0o600); err != nil {
				t.Fatalf("chmod tamper: %v", err)
			}
			if err := os.WriteFile(binPath, []byte("tampered-binary"), 0o600); err != nil {
				t.Fatalf("write tamper: %v", err)
			}
			if err := os.Chmod(binPath, 0o500); err != nil {
				t.Fatalf("re-chmod tamper: %v", err)
			}

			if _, ok := mgr.InstalledPath(); ok {
				t.Fatal("InstalledPath() must reject tampered binary")
			}
			failServer.Store(true)
			if _, err := mgr.Resolve(context.Background()); err == nil {
				t.Fatal("Resolve must refuse tampered binary when redownload fails")
			}
			failServer.Store(false)
			restored, err := mgr.Resolve(context.Background())
			if err != nil || restored != binPath {
				t.Fatalf("Resolve restore failed: path=%q err=%v", restored, err)
			}
			if got, err := os.ReadFile(restored); err != nil || !bytes.Equal(got, binBytes) {
				t.Fatalf("restored binary mismatch: err=%v got=%q", err, string(got))
			}
			if hits.Load() != 3 {
				t.Fatalf("expected 3 server hits, got %d", hits.Load())
			}
			if _, ok := mgr.InstalledPath(); !ok {
				t.Fatal("InstalledPath() should pass after verified restore")
			}
		})
	}
}

func TestResolveRejectsArchiveTraversalAndSymlinks(t *testing.T) {
	target := CurrentTarget()
	validBin := []byte("#!/bin/sh\necho node\n")
	cases := []struct {
		name, format, relPath string
		build                 func(*testing.T) ([]byte, string)
	}{
		{"tar_parent_traversal", ArchiveFormatTarGz, "node-v24/bin/node", func(t *testing.T) ([]byte, string) {
			return buildTestTarGz(t, []testTarEntry{
				{name: "../evil", typeflag: tar.TypeReg, body: []byte("pwn")},
				{name: "node-v24/bin/node", typeflag: tar.TypeReg, body: validBin},
			})
		}},
		{"tar_absolute_path", ArchiveFormatTarGz, "node-v24/bin/node", func(t *testing.T) ([]byte, string) {
			return buildTestTarGz(t, []testTarEntry{
				{name: "/tmp/evil", typeflag: tar.TypeReg, body: []byte("pwn")},
				{name: "node-v24/bin/node", typeflag: tar.TypeReg, body: validBin},
			})
		}},
		{"tar_target_symlink", ArchiveFormatTarGz, "node-v24/bin/node", func(t *testing.T) ([]byte, string) {
			return buildTestTarGz(t, []testTarEntry{
				{name: "node-v24/bin/node", typeflag: tar.TypeSymlink, linkname: "/bin/sh"},
			})
		}},
		{"tar_ancestor_symlink", ArchiveFormatTarGz, "node-v24/bin/node", func(t *testing.T) ([]byte, string) {
			return buildTestTarGz(t, []testTarEntry{
				{name: "node-v24/bin", typeflag: tar.TypeSymlink, linkname: "other"},
				{name: "node-v24/bin/node", typeflag: tar.TypeReg, body: validBin},
			})
		}},
		{"tar_escaping_symlink", ArchiveFormatTarGz, "node-v24/bin/node", func(t *testing.T) ([]byte, string) {
			return buildTestTarGz(t, []testTarEntry{
				{name: "node-v24/escape", typeflag: tar.TypeSymlink, linkname: "../../etc/passwd"},
				{name: "node-v24/bin/node", typeflag: tar.TypeReg, body: validBin},
			})
		}},
		{"zip_parent_traversal", ArchiveFormatZip, "node-v24/node.exe", func(t *testing.T) ([]byte, string) {
			return buildTestZip(t, []testZipEntry{
				{name: "../evil", body: []byte("pwn")},
				{name: "node-v24/node.exe", body: validBin},
			})
		}},
		{"zip_target_symlink", ArchiveFormatZip, "node-v24/node.exe", func(t *testing.T) ([]byte, string) {
			return buildTestZip(t, []testZipEntry{
				{name: "node-v24/node.exe", body: []byte("/bin/sh"), mode: os.ModeSymlink | 0o777},
			})
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			archiveBytes, archiveSHA := tc.build(t)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(archiveBytes)
			}))
			defer srv.Close()

			dataDir := t.TempDir()
			art := PlatformArtifact{
				Target: target, ArchiveURL: srv.URL + "/malicious", ArchiveSHA256: archiveSHA,
				BinaryRelPath: tc.relPath, ArchiveFormat: tc.format,
			}
			mgr := newSingleTargetManager(dataDir, target, art, srv.Client(), nil)
			if _, err := mgr.Resolve(context.Background()); err == nil {
				t.Fatalf("expected malicious archive %s to be rejected", tc.name)
			}
			if _, ok := mgr.InstalledPath(); ok {
				t.Fatalf("malicious archive %s must not install binary", tc.name)
			}
			assertNoStageLeftovers(t, dataDir)
		})
	}
}

func TestDefaultClientBlocksSSRFAndSchemeDowngrade(t *testing.T) {
	target := CurrentTarget()
	archiveBytes, archiveSHA := buildTestTarGz(t, []testTarEntry{
		{name: "node-v24/bin/node", typeflag: tar.TypeReg, body: []byte("node")},
	})

	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/downgrade" {
			http.Redirect(w, r, "http://127.0.0.1/node.tar.gz", http.StatusFound)
			return
		}
		_, _ = w.Write(archiveBytes)
	}))
	defer srv.Close()

	baseArt := PlatformArtifact{
		Target: target, ArchiveURL: srv.URL + "/node.tar.gz", ArchiveSHA256: archiveSHA,
		BinaryRelPath: "node-v24/bin/node", ArchiveFormat: ArchiveFormatTarGz,
	}
	defaultMgr := newSingleTargetManager(t.TempDir(), target, baseArt, nil, nil)
	if _, err := defaultMgr.Resolve(context.Background()); err == nil || !strings.Contains(err.Error(), "SSRF") {
		t.Fatalf("expected SSRF block for 127.0.0.1, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("default client reached loopback server: hits=%d", hits.Load())
	}
	if tr, ok := DefaultHTTPClient().Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Fatal("DefaultHTTPClient must explicitly disable environment proxies")
	}

	for _, ip := range []string{
		"127.0.0.1", "::1", "::ffff:127.0.0.1", "10.0.0.1", "172.16.0.1",
		"192.168.1.1", "169.254.169.254", "100.100.100.200", "fd00:ec2::254", "0.0.0.0",
	} {
		if err := netguard.ValidateIP(netip.MustParseAddr(ip), false); err == nil {
			t.Fatalf("expected IP %s to be blocked", ip)
		}
	}
	for _, host := range []string{"localhost", "a.localhost", "metadata.google.internal", "printer.local"} {
		if _, err := netguard.ValidateURL("https://"+host+"/node.tar.gz", false, false); err == nil {
			t.Fatalf("expected host %q to be blocked", host)
		}
	}
	if err := netguard.ValidateIP(netip.MustParseAddr("104.20.23.46"), false); err != nil {
		t.Fatalf("public nodejs.org IP should be allowed: %v", err)
	}
	if _, err := netguard.ValidateURL("https://nodejs.org/dist/index.json", false, false); err != nil {
		t.Fatalf("public nodejs.org host should be allowed: %v", err)
	}

	httpArt := baseArt
	httpArt.ArchiveURL = "http://127.0.0.1:8080/node.tar.gz"
	if _, err := newSingleTargetManager(t.TempDir(), target, httpArt, srv.Client(), nil).Resolve(context.Background()); err == nil {
		t.Fatal("expected http:// URL to be rejected")
	}

	downgradeArt := baseArt
	downgradeArt.ArchiveURL = srv.URL + "/downgrade"
	if _, err := newSingleTargetManager(t.TempDir(), target, downgradeArt, srv.Client(), nil).Resolve(context.Background()); err == nil {
		t.Fatal("expected HTTPS->HTTP redirect downgrade to be rejected")
	}

	noHashArt := baseArt
	noHashArt.ArchiveSHA256 = ""
	if _, err := newSingleTargetManager(t.TempDir(), target, noHashArt, srv.Client(), nil).Resolve(context.Background()); err == nil {
		t.Fatal("expected empty ArchiveSHA256 to be rejected")
	}

	literalFakeIPArt := baseArt
	literalFakeIPArt.ArchiveURL = "https://198.18.1.104/node.tar.gz"
	if _, err := newSingleTargetManager(t.TempDir(), target, literalFakeIPArt, nil, nil).Resolve(context.Background()); err == nil || !strings.Contains(err.Error(), "SSRF") {
		t.Fatalf("expected literal 198.18.1.104 ArchiveURL to remain blocked by SSRF check, got %v", err)
	}
}

func TestResolveNeverFallsBackToPATH(t *testing.T) {
	fakeBinDir := t.TempDir()
	fakeNode := filepath.Join(fakeBinDir, installedBinaryName(CurrentTarget()))
	if err := os.WriteFile(fakeNode, []byte("#!/bin/sh\necho system-node\n"), 0o755); err != nil {
		t.Fatalf("write fake PATH node: %v", err)
	}
	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	target := CurrentTarget()
	art := PlatformArtifact{
		Target: target, ArchiveURL: "https://127.0.0.1:1/unreachable.tar.gz",
		ArchiveSHA256: strings.Repeat("a", 64), BinaryRelPath: "node-v24/bin/node",
		ArchiveFormat: ArchiveFormatTarGz,
	}
	mgr := newSingleTargetManager(t.TempDir(), target, art, nil, nil)
	if p, ok := mgr.InstalledPath(); ok || p != "" {
		t.Fatalf("InstalledPath() must not fall back to PATH, got (%q, %v)", p, ok)
	}
	if p, err := mgr.Resolve(context.Background()); err == nil || p != "" {
		t.Fatalf("Resolve must fail instead of falling back to PATH, got (%q, %v)", p, err)
	}
	if p, err := mgr.Resolver()(context.Background()); err == nil || p != "" {
		t.Fatalf("Resolver must fail instead of falling back to PATH, got (%q, %v)", p, err)
	}
}

func TestNewCleansStaleStageEntries(t *testing.T) {
	dataDir := t.TempDir()
	runtimesDir := filepath.Join(dataDir, "runtimes")
	staleDir := filepath.Join(runtimesDir, ".stage-node-stale1")
	staleFile := filepath.Join(runtimesDir, ".stage-node-stale2")
	keepFile := filepath.Join(runtimesDir, "keep.txt")
	if err := os.MkdirAll(staleDir, 0o700); err != nil {
		t.Fatalf("mkdir stale dir: %v", err)
	}
	for p, body := range map[string]string{filepath.Join(staleDir, "partial"): "x", staleFile: "x", keepFile: "keep"} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	_ = New(Config{DataDir: dataDir})
	assertNoStageLeftovers(t, dataDir)
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("unrelated file should remain untouched: %v", err)
	}
}
