package ota

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func cannedResponse(req *http.Request, status int, header http.Header, body io.Reader, length int) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(body), ContentLength: int64(length), Request: req}
}

func TestDownloadSourcesOnlyMirrorOfficialReleases(t *testing.T) {
	const official = "https://github.com/wJiaaa/plume/releases/latest/download/update-darwin-arm64.json"
	want := []string{"https://plume.07230805.xyz/ota/latest/download/update-darwin-arm64.json", official}
	if got := downloadSources(official); !slices.Equal(got, want) {
		t.Fatalf("官方发布文件应先走镜像站再走 GitHub，got=%v", got)
	}
	const fork = "https://github.com/someone/plume/releases/download/v1.0.0/plume.tar.zst"
	if got := downloadSources(fork); !slices.Equal(got, []string{fork}) {
		t.Fatalf("其他仓库不应走镜像站，got=%v", got)
	}
}

func TestManifestComesFromMirrorAndFallsBackToGitHub(t *testing.T) {
	pub, priv, _, _, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "Plume"), []byte("binary-v099"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := BuildReleaseArtifacts(ReleaseBuildOptions{
		Version: "0.9.9", Channel: ChannelStable, Platform: runtime.GOOS, Arch: runtime.GOARCH,
		SourcePath: srcDir, OutputDir: t.TempDir(), PrivateKey: priv,
		BaseURL: mirroredReleases + "download/v0.9.9",
	})
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(out.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		mirror    func(*http.Request) (*http.Response, error)
		wantHosts []string
	}{
		{"镜像站可用", func(r *http.Request) (*http.Response, error) {
			return cannedResponse(r, http.StatusOK, nil, bytes.NewReader(manifest), len(manifest)), nil
		}, []string{"plume.07230805.xyz"}},
		{"镜像站返回的不是签名清单", func(r *http.Request) (*http.Response, error) {
			const page = "<html>维护中</html>"
			return cannedResponse(r, http.StatusOK, nil, strings.NewReader(page), len(page)), nil
		}, []string{"plume.07230805.xyz", "github.com"}},
		{"镜像站没有这个文件", func(r *http.Request) (*http.Response, error) {
			return cannedResponse(r, http.StatusNotFound, nil, strings.NewReader(""), 0), nil
		}, []string{"plume.07230805.xyz", "github.com"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hosts []string
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				hosts = append(hosts, r.URL.Host)
				if r.URL.Host == "github.com" {
					return cannedResponse(r, http.StatusOK, nil, bytes.NewReader(manifest), len(manifest)), nil
				}
				return tc.mirror(r)
			})}
			eng, err := NewEngine(EngineConfig{
				CurrentVersion: "0.9.8", CurrentAppPath: srcDir, PublicKey: pub, WorkDir: t.TempDir(), HTTPClient: client,
				ManifestURL: mirroredReleases + "latest/download/" + ManifestFileName("", ""),
			})
			if err != nil {
				t.Fatal(err)
			}
			res, err := eng.Check(context.Background())
			if err != nil || !res.Available || res.TargetVersion != "0.9.9" {
				t.Fatalf("应检查到 0.9.9，res=%+v err=%v", res, err)
			}
			if !slices.Equal(hosts, tc.wantHosts) {
				t.Fatalf("访问顺序 got=%v want=%v", hosts, tc.wantHosts)
			}
		})
	}
}

func TestDownloadContinuesOnGitHubWhenMirrorBreaksHalfway(t *testing.T) {
	payload := bytes.Repeat([]byte("PLUME-MIRROR-FALLBACK-"), 4096)
	sum := sha256.Sum256(payload)
	half := len(payload) / 2

	mirrorHits := 0
	var githubRange, githubIfRange string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "github.com" {
			mirrorHits++
			if mirrorHits > 1 {
				return nil, errors.New("connection reset by peer")
			}
			return cannedResponse(r, http.StatusOK, http.Header{"Etag": {`"r2"`}}, bytes.NewReader(payload[:half]), len(payload)), nil
		}
		githubRange, githubIfRange = r.Header.Get("Range"), r.Header.Get("If-Range")
		header := http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/%d", half, len(payload)-1, len(payload))}}
		return cannedResponse(r, http.StatusPartialContent, header, bytes.NewReader(payload[half:]), len(payload)-half), nil
	})}

	dest := filepath.Join(t.TempDir(), "full.tar.zst")
	res, err := downloadFromSources(context.Background(), mirroredReleases+"download/v0.9.9/full.tar.zst", dest, DownloadOptions{
		HTTPClient: client, ExpectedSize: int64(len(payload)), ExpectedSHA256: hex.EncodeToString(sum[:]), RetryBaseDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("镜像站中断后应由 GitHub 接着下完：%v", err)
	}
	if !res.Resumed || githubRange != fmt.Sprintf("bytes=%d-", half) || githubIfRange != "" {
		t.Fatalf("应从断点续传且不带镜像站的 ETag，resumed=%v range=%q if-range=%q", res.Resumed, githubRange, githubIfRange)
	}
	if got, _ := os.ReadFile(dest); !bytes.Equal(got, payload) {
		t.Fatal("两段来源拼出的文件与原文件不一致")
	}
}
