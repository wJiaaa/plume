package ota

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDownloaderResumesAfterThreeDisconnectsAndPause(t *testing.T) {
	// 构造 512 KiB 载荷，前 3 次请求每次传输 96 KiB 后服务端强行断链，验证 Range + If-Range 续传与最终 SHA-256 精确一致。
	payload := bytes.Repeat([]byte("PLUME-RANGE-RESUME-BLOCK-0123456789ABCDEF"), 12800)
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])
	const etag = `"plume-v011-etag"`

	var reqCount atomic.Int32
	var mu sync.Mutex
	var rangeHeaders []string
	var ifRangeHeaders []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := int(reqCount.Add(1))
		rng := r.Header.Get("Range")
		ifRng := r.Header.Get("If-Range")
		mu.Lock()
		rangeHeaders = append(rangeHeaders, rng)
		ifRangeHeaders = append(ifRangeHeaders, ifRng)
		mu.Unlock()

		start := 0
		if rng != "" && (ifRng == "" || ifRng == etag) {
			trimmed := strings.TrimPrefix(rng, "bytes=")
			startStr, _, _ := strings.Cut(trimmed, "-")
			parsed, err := strconv.Atoi(startStr)
			if err == nil && parsed >= 0 && parsed < len(payload) {
				start = parsed
			}
		}

		w.Header().Set("ETag", etag)
		w.Header().Set("Accept-Ranges", "bytes")
		if start > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)-start))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
		}

		chunk := payload[start:]
		if attempt <= 3 && len(chunk) > 96<<10 {
			// 模拟中途断网：仅刷出前 96 KiB 后劫持连接硬关闭。
			_, _ = w.Write(chunk[:96<<10])
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			return
		}
		_, _ = w.Write(chunk)
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "payload.bin")
	var sawProgress bool
	res, err := DownloadWithResume(context.Background(), srv.URL+"/file", dst, DownloadOptions{
		ExpectedSize:   int64(len(payload)),
		ExpectedSHA256: wantSHA,
		MaxRetries:     5,
		RetryBaseDelay: 5 * time.Millisecond,
		OnProgress: func(p DownloadProgress) {
			if p.Downloaded > 0 {
				sawProgress = true
			}
		},
	})
	if err != nil {
		t.Fatalf("断网 3 次后断点续传必须成功，got err=%v", err)
	}
	if !res.Resumed || res.SHA256 != wantSHA || res.Size != int64(len(payload)) {
		t.Fatalf("续传结果异常: %+v", res)
	}
	if !sawProgress {
		t.Fatal("期望至少收到一次下载进度回调")
	}
	if reqCount.Load() != 4 {
		t.Fatalf("期望 3 次断网 + 第 4 次续传完成，实际请求次数=%d", reqCount.Load())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(rangeHeaders) < 4 || rangeHeaders[1] == "" || rangeHeaders[2] == "" || rangeHeaders[3] == "" {
		t.Fatalf("后 3 次重试必须携带 HTTP Range 头，实际=%v", rangeHeaders)
	}
	if ifRangeHeaders[1] != etag || ifRangeHeaders[2] != etag || ifRangeHeaders[3] != etag {
		t.Fatalf("续传请求必须携带 If-Range ETag，实际=%v", ifRangeHeaders)
	}
	if pathExists(dst+".part") || pathExists(dst+".meta") {
		t.Fatal("下载原子提交后应清理 .part 与 .meta 临时状态文件")
	}
}

func TestDownloaderPausePreservesPartAndResumesOnNextCall(t *testing.T) {
	payload := bytes.Repeat([]byte("PAUSE-AND-RESUME-DATA-0123456789"), 8192)
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	ctx, cancel := context.WithCancel(context.Background())
	var pausedOnce atomic.Bool
	var sawRangeHeader atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		start := 0
		if strings.HasPrefix(rng, "bytes=") {
			sawRangeHeader.Store(true)
			s, _, _ := strings.Cut(strings.TrimPrefix(rng, "bytes="), "-")
			if n, err := strconv.Atoi(s); err == nil && n > 0 && n < len(payload) {
				start = n
			}
		}
		w.Header().Set("ETag", `"pause-etag"`)
		if start > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)-start))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
		}

		// 分片缓慢写出，给客户端在收到进度后触发确定性暂停留出窗口。
		step := 16 << 10
		for pos := start; pos < len(payload); pos += step {
			end := min(pos+step, len(payload))
			if _, werr := w.Write(payload[pos:end]); werr != nil {
				return
			}
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(8 * time.Millisecond):
			}
		}
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "paused.bin")
	_, err := DownloadWithResume(ctx, srv.URL+"/paused", dst, DownloadOptions{
		ExpectedSize:   int64(len(payload)),
		ExpectedSHA256: wantSHA,
		MaxRetries:     2,
		OnProgress: func(p DownloadProgress) {
			if p.Downloaded > 0 && p.Downloaded < int64(len(payload)) && !pausedOnce.Swap(true) {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("暂停必须返回 context.Canceled，got=%v", err)
	}
	info, statErr := os.Stat(dst + ".part")
	if statErr != nil || info.Size() == 0 {
		t.Fatalf("暂停后必须保留非空 .part 文件，statErr=%v", statErr)
	}
	if !pathExists(dst + ".meta") {
		t.Fatal("暂停后必须通过 jsonstore 持久化 .meta 断点元数据")
	}

	// 使用新的 ctx 继续下载，必须命中 Range 续传并完整通过校验。
	res, err := DownloadWithResume(context.Background(), srv.URL+"/paused", dst, DownloadOptions{
		ExpectedSize:   int64(len(payload)),
		ExpectedSHA256: wantSHA,
		MaxRetries:     2,
	})
	if err != nil {
		t.Fatalf("从断点继续下载失败: %v", err)
	}
	if !res.Resumed || !sawRangeHeader.Load() || res.SHA256 != wantSHA {
		t.Fatalf("暂停后继续必须命中 Range 续传并一致，res=%+v sawRange=%v", res, sawRangeHeader.Load())
	}
}

func TestEngineDeltaSuccessAndCorruptPatchFallbackToFull(t *testing.T) {
	pub, priv, _, _, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	// 构造 v0.1.0 与 v0.1.1 两个模拟应用目录（含较大可共享二进制，使补丁远小于全量包）。
	rootTmp := t.TempDir()
	v1Dir := filepath.Join(rootTmp, "app-v0.1.0")
	v2Dir := filepath.Join(rootTmp, "app-v0.1.1")
	sharedBlob := bytes.Repeat([]byte("PLUME-ENGINE-SHARED-BINARY-SEGMENT-"), 20000)

	writeMockApp := func(dir, ver string, extra []byte) {
		if err := os.MkdirAll(filepath.Join(dir, "Contents", "MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Contents", "Info.plist"), []byte("<plist>"+ver+"</plist>"), 0o644); err != nil {
			t.Fatal(err)
		}
		bin := append(append([]byte(nil), sharedBlob...), extra...)
		if err := os.WriteFile(filepath.Join(dir, "Contents", "MacOS", "Plume"), bin, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeMockApp(v1Dir, "0.1.0", []byte("version-0.1.0-tail"))
	writeMockApp(v2Dir, "0.1.1", []byte("version-0.1.1-tail-with-new-feature"))

	// 先在发布目录生成全量包、差分补丁与签名清单。
	pubDir := filepath.Join(rootTmp, "published")
	var corruptPatch atomic.Bool

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		fullFile := filepath.Join(pubDir, name)
		data, rerr := os.ReadFile(fullFile)
		if rerr != nil {
			http.NotFound(w, r)
			return
		}
		if corruptPatch.Load() && strings.HasSuffix(name, ".patch") {
			data = append([]byte(nil), data...)
			data[len(data)-1] ^= 0xAA
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	srvURL = srv.URL

	relOut, err := BuildReleaseArtifacts(ReleaseBuildOptions{
		Version:      "0.1.1",
		Channel:      ChannelStable,
		Platform:     "darwin",
		Arch:         "arm64",
		ReleaseNotes: "Delta OTA release",
		SourcePath:   v2Dir,
		OutputDir:    pubDir,
		BaseURL:      srvURL,
		PrivateKey:   priv,
		Previous: []PreviousBaseline{
			{Version: "0.1.0", Path: v1Dir},
		},
	})
	if err != nil {
		t.Fatalf("BuildReleaseArtifacts failed: %v", err)
	}
	if len(relOut.Manifest.Patches) != 1 {
		t.Fatalf("期望产出 1 条差分补丁，got=%d", len(relOut.Manifest.Patches))
	}

	manifestURL := srvURL + "/" + ManifestFileName("darwin", "arm64")

	// 场景 1：正常增量差分路径成功。
	eng1, err := NewEngine(EngineConfig{
		CurrentVersion: "0.1.0",
		CurrentAppPath: v1Dir,
		ManifestURL:    manifestURL,
		PublicKey:      pub,
		Channel:        ChannelStable,
		Platform:       "darwin",
		Arch:           "arm64",
		WorkDir:        filepath.Join(rootTmp, "work-delta"),
	})
	if err != nil {
		t.Fatal(err)
	}
	chk, err := eng1.Check(context.Background())
	if err != nil {
		t.Fatalf("Engine.Check failed: %v", err)
	}
	if !chk.Available || chk.MatchedPatch == nil || chk.SavedBytes <= 0 {
		t.Fatalf("期望命中增量补丁并计算节省体积，got=%+v", chk)
	}
	prep, err := eng1.Prepare(context.Background(), chk, nil)
	if err != nil {
		t.Fatalf("Engine.Prepare delta failed: %v", err)
	}
	if prep.Mode != ModeDelta || prep.FallbackUsed {
		t.Fatalf("期望走增量路径，got=%+v", prep)
	}
	// 验证合成产物解包后与 v2Dir 100% 哈希一致。
	verifyExtract := filepath.Join(rootTmp, "verify-delta-extract")
	if _, err := ExtractPackage(prep.PackagePath, prep.PackageFormat, verifyExtract); err != nil {
		t.Fatalf("ExtractPackage synthesized delta failed: %v", err)
	}
	wantV2Hash, err := ComputeBaselineHash(v2Dir)
	if err != nil {
		t.Fatal(err)
	}
	gotV2Hash, err := ComputeBaselineHash(verifyExtract)
	if err != nil {
		t.Fatal(err)
	}
	if gotV2Hash.SHA256 != wantV2Hash.SHA256 {
		t.Fatalf("增量合成解包目录与目标版本不一致: got=%s want=%s", gotV2Hash.SHA256, wantV2Hash.SHA256)
	}

	// 场景 2：补丁在传输端被损坏 1 字节 -> 自动清理残片并无缝回退全量包成功。
	corruptPatch.Store(true)
	eng2, err := NewEngine(EngineConfig{
		CurrentVersion: "0.1.0",
		CurrentAppPath: v1Dir,
		ManifestURL:    manifestURL,
		PublicKey:      pub,
		Channel:        ChannelStable,
		Platform:       "darwin",
		Arch:           "arm64",
		WorkDir:        filepath.Join(rootTmp, "work-fallback"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var sawFallbackStage bool
	prepFB, err := eng2.Prepare(context.Background(), chk, func(ev ProgressEvent) {
		if ev.Stage == StageFallbackFull {
			sawFallbackStage = true
		}
	})
	if err != nil {
		t.Fatalf("补丁损坏必须自动无缝回退全量包，got err=%v", err)
	}
	if prepFB.Mode != ModeFull || !prepFB.FallbackUsed || !sawFallbackStage {
		t.Fatalf("期望触发全量回退标记与事件，prep=%+v sawFallback=%v", prepFB, sawFallbackStage)
	}

	// 场景 3：服务端下发降级版本（当前 0.2.0，清单 0.1.1）必须拒绝。
	engDowngrade, err := NewEngine(EngineConfig{
		CurrentVersion: "0.2.0",
		CurrentAppPath: v1Dir,
		ManifestURL:    manifestURL,
		PublicKey:      pub,
		Channel:        ChannelStable,
		Platform:       "darwin",
		Arch:           "arm64",
		WorkDir:        filepath.Join(rootTmp, "work-downgrade"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engDowngrade.Check(context.Background()); !errors.Is(err, ErrDowngradeRejected) {
		t.Fatalf("降级清单必须被 Engine.Check 拒绝，got=%v", err)
	}

	// 场景 4：清单被篡改必须被拒绝。
	badManifestBytes, err := os.ReadFile(relOut.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var m UpdateManifest
	if err := json.Unmarshal(badManifestBytes, &m); err != nil {
		t.Fatal(err)
	}
	m.ReleaseNotes = "tampered"
	tamperedRaw, _ := json.Marshal(m)
	if err := os.WriteFile(relOut.ManifestPath, tamperedRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := eng1.Check(context.Background()); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("篡改清单必须被 Engine.Check 拒绝，got=%v", err)
	}
}

type spyInstaller struct {
	installCalls atomic.Int32
}

func (s *spyInstaller) Install(_ context.Context, _ InstallRequest) error {
	s.installCalls.Add(1)
	return nil
}

func (s *spyInstaller) CleanupPendingOldFiles(_ string) error { return nil }

func TestEngineInstallRejectsPostPrepareTamperingTOCTOU(t *testing.T) {
	pub, priv, _, _, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	rootTmp := t.TempDir()
	v1Dir := filepath.Join(rootTmp, "app-v0.1.0")
	v2Dir := filepath.Join(rootTmp, "app-v0.1.1")
	sharedBlob := bytes.Repeat([]byte("TOCTOU-GUARD-SHARED-BINARY-"), 8000)

	writeMock := func(dir, ver string) {
		if err := os.MkdirAll(filepath.Join(dir, "Contents", "MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Contents", "Info.plist"), []byte("<plist>"+ver+"</plist>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Contents", "MacOS", "Plume"), append(append([]byte(nil), sharedBlob...), []byte(ver)...), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeMock(v1Dir, "0.1.0")
	writeMock(v2Dir, "0.1.1")

	pubDir := filepath.Join(rootTmp, "published")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(pubDir, strings.TrimPrefix(r.URL.Path, "/")))
	}))
	defer srv.Close()

	if _, err := BuildReleaseArtifacts(ReleaseBuildOptions{
		Version:    "0.1.1",
		Channel:    ChannelStable,
		Platform:   "darwin",
		Arch:       "arm64",
		SourcePath: v2Dir,
		OutputDir:  pubDir,
		BaseURL:    srv.URL,
		PrivateKey: priv,
		Previous:   []PreviousBaseline{{Version: "0.1.0", Path: v1Dir}},
	}); err != nil {
		t.Fatal(err)
	}

	origHash, err := ComputeBaselineHash(v1Dir)
	if err != nil {
		t.Fatal(err)
	}

	spy := &spyInstaller{}
	eng, err := NewEngine(EngineConfig{
		CurrentVersion: "0.1.0",
		CurrentAppPath: v1Dir,
		ManifestURL:    srv.URL + "/" + ManifestFileName("darwin", "arm64"),
		PublicKey:      pub,
		Channel:        ChannelStable,
		Platform:       "darwin",
		Arch:           "arm64",
		WorkDir:        filepath.Join(rootTmp, "work-toctou"),
		Installer:      spy,
	})
	if err != nil {
		t.Fatal(err)
	}
	chk, err := eng.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	prep, err := eng.Prepare(context.Background(), chk, nil)
	if err != nil {
		t.Fatal(err)
	}
	if prep.PackageSHA256 == "" || prep.PackageSignature == "" {
		t.Fatalf("PreparedUpdate 必须填充落盘产物摘要与签名，got=%+v", prep)
	}

	// 模拟后台静默预下载数小时后落盘产物被篡改 1 字节。
	raw, err := os.ReadFile(prep.PackagePath)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0x01
	if err := os.WriteFile(prep.PackagePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := eng.Install(context.Background(), prep, false); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("落盘篡改 1 字节必须在 Engine.Install 阶段拦截，got=%v", err)
	}
	if spy.installCalls.Load() != 0 {
		t.Fatalf("复验失败后绝不可调用底层安装器，实际调用次数=%d", spy.installCalls.Load())
	}
	afterHash, err := ComputeBaselineHash(v1Dir)
	if err != nil || afterHash.SHA256 != origHash.SHA256 {
		t.Fatalf("复验失败后原安装目录必须原封不动: after=%+v orig=%+v err=%v", afterHash, origHash, err)
	}
}
