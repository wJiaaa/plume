// preview_host_test.go 验证预览宿主包内白盒不变量：临时预检/截图完成后 boundPages 清零、
// NewPreviewPage 失败时 OnBeforeLoad 页面绑定回滚，以及 EnsureProtocols 先于驱动调用。
package preview

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"

	webpage "plume/internal/app/desktop/bridge/web/page"
)

type stubSurfaceRegistry struct {
	nextSeq  atomic.Uint64
	active   map[webpage.Lease]bool
	seqs     map[string]uint64
	released atomic.Int32
}

func newStubSurfaceRegistry(leases ...webpage.Lease) *stubSurfaceRegistry {
	r := &stubSurfaceRegistry{
		active: map[webpage.Lease]bool{},
		seqs:   map[string]uint64{},
	}
	for _, l := range leases {
		r.active[l.Normalize()] = true
	}
	return r
}

func (r *stubSurfaceRegistry) IsLeaseActive(lease webpage.Lease) bool {
	return r.active[lease.Normalize()]
}

func (r *stubSurfaceRegistry) EnsureSurfaceMountSeq(lease webpage.Lease, surfaceID string, _ bool) uint64 {
	if !r.IsLeaseActive(lease) {
		return 0
	}
	if seq := r.seqs[surfaceID]; seq > 0 {
		return seq
	}
	seq := r.nextSeq.Add(1)
	r.seqs[surfaceID] = seq
	return seq
}

func (r *stubSurfaceRegistry) CurrentSurfaceMountSeq(lease webpage.Lease, surfaceID string) uint64 {
	if !r.IsLeaseActive(lease) {
		return 0
	}
	return r.seqs[surfaceID]
}

func (r *stubSurfaceRegistry) ResolveSurfaceFactory(webpage.Lease, string) (webpage.WebViewFactory, uint64) {
	return nil, 0
}

func (r *stubSurfaceRegistry) ReleaseTemporarySurface(binding webpage.PageBinding) {
	if r.seqs[binding.SurfaceID] == binding.MountSeq {
		delete(r.seqs, binding.SurfaceID)
		r.released.Add(1)
	}
}

func (r *stubSurfaceRegistry) IsPanelSurface(webpage.Lease, string) bool { return false }

type stubPreviewPage struct {
	pg        *mygo.Page
	destroyed atomic.Bool
	gate      webpage.CaptureGate
}

func (p *stubPreviewPage) WebView() *mygo.WebView                  { return nil }
func (p *stubPreviewPage) Page() *mygo.Page                        { return p.pg }
func (p *stubPreviewPage) SessionKind() webpage.WebViewSessionKind { return webpage.SessionEphemeral }
func (p *stubPreviewPage) Untrusted() bool                         { return true }
func (p *stubPreviewPage) DevToolsMode() mygo.DevTools             { return mygo.DevToolsDisabled }
func (p *stubPreviewPage) PreloadAllFrames() bool                  { return false }
func (p *stubPreviewPage) LoadURL(string) error                    { return nil }
func (p *stubPreviewPage) EvalContext(context.Context, string) (any, error) {
	return `{"width":10,"height":10,"viewportHeight":10}`, nil
}
func (p *stubPreviewPage) CapturePage() ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	img.SetRGBA(0, 0, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes(), nil
}
func (p *stubPreviewPage) CaptureGate() *webpage.CaptureGate { return &p.gate }
func (p *stubPreviewPage) IsDestroyed() bool                 { return p.destroyed.Load() }
func (p *stubPreviewPage) Destroy()                          { p.destroyed.Store(true) }

func TestPreviewTemporarySurfacesUnbindPagesAndEnsureProtocols(t *testing.T) {
	lease := webpage.Lease{PluginID: PreviewPluginID, InstanceGen: 1}
	reg := newStubSurfaceRegistry(lease)
	store := NewPreviewStore(t.TempDir())
	var protoReady atomic.Bool
	var protoBeforeCreate atomic.Bool
	var handles []*stubPreviewPage

	host := NewPreviewHost(HostOptions{
		Registry:        reg,
		Store:           store,
		EnsureProtocols: func() { protoReady.Store(true) },
		NewPreviewPage: func(ctx context.Context, req PageCreateRequest) (PageHandle, error) {
			protoBeforeCreate.Store(protoReady.Load())
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			h := &stubPreviewPage{pg: &mygo.Page{}}
			if req.OnBeforeLoad != nil {
				if err := req.OnBeforeLoad(h.pg); err != nil {
					return nil, err
				}
			}
			if req.OnFinishLoad != nil {
				select {
				case req.OnFinishLoad <- struct{}{}:
				default:
				}
			}
			handles = append(handles, h)
			return h, nil
		},
	})

	snap, _, err := host.CreateOrUpdate(t.Context(), lease, PreviewCreateRequest{SessionID: "demo", HTML: "<p>demo</p>"})
	if err != nil {
		t.Fatal(err)
	}
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		if canceled {
			cancel()
		}
		_, checkErr := host.Check(ctx, lease, snap)
		if got := len(host.loadState().boundPages); got != 0 {
			t.Fatalf("canceled=%v Check 后临时页面残留 %d 个", canceled, got)
		}
		_, captureErr := host.CaptureFullPagePNG(ctx, lease, snap.ID)
		cancel()
		if got := len(host.loadState().boundPages); got != 0 {
			t.Fatalf("canceled=%v Capture 后临时页面残留 %d 个", canceled, got)
		}
		if (checkErr != nil) != canceled || (captureErr != nil) != canceled {
			t.Fatalf("canceled=%v check=%v capture=%v", canceled, checkErr, captureErr)
		}
	}
	if !protoBeforeCreate.Load() {
		t.Fatal("EnsureProtocols 必须在 NewPreviewPage 之前调用")
	}
	if len(reg.seqs) != 0 {
		t.Fatalf("临时表面未完全释放: %v", reg.seqs)
	}
	for _, h := range handles {
		if !h.IsDestroyed() {
			t.Fatal("临时句柄未销毁")
		}
	}
}

func TestPreviewBindRollbackOnCreateFailure(t *testing.T) {
	lease := webpage.Lease{PluginID: PreviewPluginID, InstanceGen: 1}
	reg := newStubSurfaceRegistry(lease)
	store := NewPreviewStore(t.TempDir())
	failPg := &mygo.Page{}

	host := NewPreviewHost(HostOptions{
		Registry: reg,
		Store:    store,
		NewPreviewPage: func(_ context.Context, req PageCreateRequest) (PageHandle, error) {
			if !req.Inline {
				h := &stubPreviewPage{pg: &mygo.Page{}}
				if req.OnBeforeLoad != nil {
					_ = req.OnBeforeLoad(h.pg)
				}
				if req.OnFinishLoad != nil {
					select {
					case req.OnFinishLoad <- struct{}{}:
					default:
					}
				}
				return h, nil
			}
			if req.OnBeforeLoad != nil {
				_ = req.OnBeforeLoad(failPg)
			}
			return nil, errors.New("simulated LoadURL failure")
		},
	})

	reg.EnsureSurfaceMountSeq(lease, "ext:plume.preview:card", true)
	snap, _, err := host.CreateOrUpdate(context.Background(), lease, PreviewCreateRequest{
		ID: "snap-fail-load", SessionID: "s1", Title: "Fail Load", HTML: "<div>fail</div>",
	})
	if err != nil {
		t.Fatalf("CreateOrUpdate: %v", err)
	}
	if _, err := host.ActivateInChat(context.Background(), lease, "s1", "ext:plume.preview:card", snap.ID); err == nil {
		t.Fatal("expected simulated LoadURL failure")
	}
	if _, leaked := host.loadState().boundPages[failPg]; leaked {
		t.Fatal("failed NewPreviewPage must roll back OnBeforeLoad BindPage")
	}
}
