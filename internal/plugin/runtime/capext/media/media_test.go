// media_test.go 验证 capext/media 的跨会话授权、分页与元数据探测、草稿路径解析及 PNG 转码契约。
package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm/images"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 12, G: 34, B: 56, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 90, G: 80, B: 70, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func assertErrCode(t *testing.T, err error, want pluginapi.Code) {
	t.Helper()
	var pe *pluginapi.Error
	if !errors.As(err, &pe) || pe == nil || pe.Code != want {
		t.Fatalf("err = %v, want *pluginapi.Error(%q)", err, want)
	}
}

type fakeMediaItem struct {
	mime string
	data []byte
}

type fakeMediaStore struct {
	bySession     map[string][]string
	objects       map[string]fakeMediaItem
	overrideSizes map[string]int
}

func (f *fakeMediaStore) Save(_ context.Context, sid, _ string, _ []byte) (string, error) {
	return "media://" + sid + "/saved.png", nil
}

func (f *fakeMediaStore) Read(_ context.Context, _ string, ref string) (string, []byte, error) {
	it, ok := f.objects[ref]
	if !ok {
		return "", nil, os.ErrNotExist
	}
	return it.mime, append([]byte(nil), it.data...), nil
}

func (f *fakeMediaStore) List(_ context.Context, sid string) ([]string, error) {
	return append([]string(nil), f.bySession[sid]...), nil
}

func (f *fakeMediaStore) ReadRange(_ context.Context, _ string, ref string, offset, maxBytes int) (string, []byte, int, error) {
	it, ok := f.objects[ref]
	if !ok {
		return "", nil, 0, os.ErrNotExist
	}
	total := len(it.data)
	if forced, has := f.overrideSizes[ref]; has {
		total = forced
	}
	start := min(offset, len(it.data))
	end := min(start+maxBytes, len(it.data))
	return it.mime, append([]byte(nil), it.data[start:end]...), total, nil
}

func TestMediaAuthHandlersAndResolvePaths(t *testing.T) {
	if _, err := AuthorizeMediaSession("sess-a", "sess-b"); err == nil {
		t.Fatal("cross-session must be denied")
	} else {
		assertErrCode(t, err, pluginapi.CodePermissionDenied)
	}
	if got, err := AuthorizeMediaSession("", MediaNamespaceImageGen); err != nil || got != MediaNamespaceImageGen {
		t.Fatalf("shared namespace failed: got=%q err=%v", got, err)
	}

	paths := ResolveAuthorizedAttachMediaPaths("sess-a", []string{" media://a.png ", "media://sess-a/a.png", "media://_imagegen/b.png"}, func(ref string) (string, string, error) {
		return "/virtual/" + ref, "image/png", nil
	})
	if len(paths) != 2 || paths[0] != "/virtual/media://sess-a/a.png" || paths[1] != "/virtual/media://_imagegen/b.png" {
		t.Fatalf("unexpected resolved paths: %v", paths)
	}
	if denied := ResolveAuthorizedAttachMediaPaths("sess-a", []string{"media://sess-b/secret.png"}, func(string) (string, string, error) {
		return "/should-not-run", "image/png", nil
	}); denied != nil {
		t.Fatalf("unauthorized ref must yield nil paths, got %v", denied)
	}

	raw, err := HandleValidateAttach("sess-a", json.RawMessage(`{"mediaRefs":["media://a.png","media://_imagegen/gen.png"]}`))
	if err != nil || !json.Valid(raw) {
		t.Fatalf("HandleValidateAttach failed: %s err=%v", raw, err)
	}
	_, err = HandleValidateAttach("sess-a", json.RawMessage(`{"mediaRefs":["media://_session/doc.pdf"]}`))
	assertErrCode(t, err, pluginapi.CodePermissionDenied)
	raw, err = HandleValidateClipboard("sess-a", json.RawMessage(`{"mediaRef":"media://_screencap/cap.png"}`))
	if err != nil || !json.Valid(raw) {
		t.Fatalf("HandleValidateClipboard failed: %s err=%v", raw, err)
	}
	_, err = HandleValidateClipboard("sess-a", json.RawMessage(`{"mediaRef":"media://sess-a/doc.pdf"}`))
	assertErrCode(t, err, pluginapi.CodeInvalidArgument)
}

func TestMediaListMetaRangeAndEncodePNG(t *testing.T) {
	pngBytes := makeTestPNG(t, 24, 18)
	store := &fakeMediaStore{
		bySession: map[string][]string{
			"sess-1": {"media://sess-1/a.png", "media://sess-1/huge.png", "media://sess-other/leak.png"},
		},
		objects: map[string]fakeMediaItem{
			"media://sess-1/a.png":    {mime: "image/png", data: pngBytes},
			"media://sess-1/huge.png": {mime: "image/png", data: pngBytes},
		},
		overrideSizes: map[string]int{
			"media://sess-1/huge.png": mediaMetaDecodeMaxBytes + 1,
		},
	}

	rawList, err := HandleList(context.Background(), store, "sess-1", json.RawMessage(`{"limit":10}`))
	if err != nil || !json.Valid(rawList) {
		t.Fatalf("HandleList failed: %s err=%v", rawList, err)
	}
	rawMeta, err := HandleListMeta(context.Background(), store, "sess-1", json.RawMessage(`{"limit":10}`))
	if err != nil {
		t.Fatalf("HandleListMeta failed: %v", err)
	}
	var resp ListMetaResponse
	if err := json.Unmarshal(rawMeta, &resp); err != nil || resp.Total != 2 || len(resp.Items) != 2 {
		t.Fatalf("unexpected ListMetaResponse: %+v err=%v", resp, err)
	}
	if resp.Items[0].Width != 24 || resp.Items[0].Height != 18 || resp.Items[1].Width != 0 {
		t.Fatalf("unexpected image dimensions: %+v", resp.Items)
	}

	jpgBytes := makeTestJPEG(t, 12, 10)
	outPNG, err := EncodeImageToPNG(jpgBytes)
	if err != nil || http.DetectContentType(outPNG) != "image/png" {
		t.Fatalf("EncodeImageToPNG(jpeg) failed: mime=%q err=%v", http.DetectContentType(outPNG), err)
	}
	if _, err := EncodeImageToPNG(nil); err == nil {
		t.Fatal("EncodeImageToPNG(nil) should fail")
	}
	if _, err := ExecuteImageGeneration(context.Background(), ModelImageRequest{}, nil, "", "", "", "", store); err == nil {
		t.Fatal("ExecuteImageGeneration without client should fail")
	}
	if _, err := ExecuteImageGeneration(context.Background(), ModelImageRequest{}, images.NewClient(nil), "https://example.com", "k", "m", "s1", nil); err == nil {
		t.Fatal("ExecuteImageGeneration without store should fail")
	}
}
