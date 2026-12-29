// media_bridge_test.go 验证 PlumeImageRef 的 media:// 解析、2x Retina/显式 maxSide 传参、
// 渐进 fallback 回退、调用方 style 覆写无边框/底色，以及 PlumeHost.annotateMedia 手势门控、结果脱敏与 .d.ts 导出。
package tsxhost

import (
	"context"
	"encoding/json"
	"image/color"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestPlumeImageRefMediaMaxSideFallbackAndStyleOverride(t *testing.T) {
	src := `
import { Box, Column, Row, createSignal } from "mygo/ui"
import { PlumeImageRef, useSignal } from "mygo/go"

export default function MediaImageRefDemo() {
  const [th] = useSignal<any>("theme")
  const [heroRef] = createSignal("media://_imagegen/hero.png")

  return (
    <Column style={{ width: "fill", height: "fill", padding: 12, gap: 10 }}>
      <Row style={{ gap: 10, align: "center" }}>
        <Box style={{ width: 120, height: 80 }}>
          <PlumeImageRef
            key="retina-tile"
            mediaRef="media://_imagegen/tile.png"
            width={120}
            height={80}
            fit="cover"
          />
        </Box>
        <Box style={{ width: 90, height: 70 }}>
          <PlumeImageRef
            key="hero-fallback"
            mediaRef={heroRef()}
            maxSide={0}
            fallbackMaxSide={800}
            width={90}
            height={70}
            fit="contain"
          />
        </Box>
        <Box style={{ width: 64, height: 48 }}>
          <PlumeImageRef
            key="explicit-fallback-ref"
            imageRef="media://_screencap/full.png"
            maxSide={640}
            fallbackRef="media://_screencap/thumb.png"
            fallbackMaxSide={256}
            width={64}
            height={48}
          />
        </Box>
      </Row>
      <Row style={{ gap: 12, align: "center" }}>
        <PlumeImageRef
          key="borderless-static"
          mediaRef=""
          fallbackIcon="none"
          width={64}
          height={44}
          style={{ borderWidth: 0, background: "#cc2233", radius: 0 }}
        />
        <PlumeImageRef
          key="borderless-theme"
          mediaRef=""
          fallbackIcon="images"
          fallbackIconSize={28}
          width={64}
          height={44}
          style={() => ({ borderWidth: 0, background: th().card, radius: 12 })}
        />
      </Row>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"MediaImageRefDemo.tsx": src})
	tileGreen := makeTSXFlightTestBitmap(t, 40, 40, color.RGBA{R: 40, G: 195, B: 85, A: 255})
	thumbBlue := makeTSXFlightTestBitmap(t, 40, 40, color.RGBA{R: 45, G: 85, B: 225, A: 255})
	heroRed := makeTSXFlightTestBitmap(t, 40, 40, color.RGBA{R: 225, G: 55, B: 55, A: 255})

	type resolveCall struct {
		ref     string
		maxSide int
	}
	var callsMu sync.Mutex
	var calls []resolveCall
	var heroFullReady atomic.Bool
	imageRevSig := ui.NewSignal[uint64](0)
	darkSig := ui.NewSignal(false)
	var seq atomic.Uint64

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.gallery"
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			Locale:           func() string { return "zh-Hans" },
		},
		Media: MediaHost{
			ResolveImageRef: func(pluginID, ref string, maxSide int) (*ui.Bitmap, bool) {
				if pluginID != "com.plumeai.gallery" {
					return nil, false
				}
				callsMu.Lock()
				calls = append(calls, resolveCall{ref: ref, maxSide: maxSide})
				callsMu.Unlock()
				switch ref {
				case "media://_imagegen/tile.png":
					if maxSide == 240 {
						return tileGreen, true
					}
				case "media://_imagegen/hero.png":
					if maxSide == 0 && heroFullReady.Load() {
						return heroRed, true
					}
					if maxSide == 800 {
						return thumbBlue, true
					}
				case "media://_screencap/thumb.png":
					if maxSide == 256 {
						return tileGreen, true
					}
				}
				return nil, false
			},
			ImageReadyRev: imageRevSig.Get,
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.gallery",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.gallery:page",
		SlotID:     "gallery",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/MediaImageRefDemo.tsx",
		Title:      "Gallery",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette {
			return theme.Compute(darkSig.Get(), theme.AccentBlue, 0.5)
		})
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 460, 220)
	defer tt.Close()

	tt.Frame()

	hasCall := func(ref string, maxSide int) bool {
		callsMu.Lock()
		defer callsMu.Unlock()
		for _, c := range calls {
			if c.ref == ref && c.maxSide == maxSide {
				return true
			}
		}
		return false
	}
	if !hasCall("media://_imagegen/tile.png", 240) {
		t.Fatalf("未传 maxSide 时应按 2x max(120,80)=240 请求缩略图，calls=%+v", calls)
	}
	if !hasCall("media://_imagegen/hero.png", 0) || !hasCall("media://_imagegen/hero.png", 800) {
		t.Fatalf("maxSide=0 原图未就绪时应回退 fallbackMaxSide=800，calls=%+v", calls)
	}
	if !hasCall("media://_screencap/full.png", 640) || !hasCall("media://_screencap/thumb.png", 256) {
		t.Fatalf("显式 maxSide=640 未就绪时应回退 fallbackRef+fallbackMaxSide=256，calls=%+v", calls)
	}

	// 初始原图未就绪：hero-fallback 应呈现蓝色 800px 缩略图。
	if _, blueCnt := countFlightColorPixels(tt.Image(), isFlightBlue); blueCnt == 0 {
		t.Fatal("原图未就绪时 PlumeImageRef 应渲染 fallbackMaxSide=800 的蓝色缩略图")
	}

	// 验证 borderless-static（fallbackIcon="none"）边线与中心区域均严格为自定义 #cc2233，
	// 既无 1px LineSoft 边框残影，也无默认占位图标绘制；且切换深色主题后仍保持干净红底。
	checkStaticBorderless := func(stage string) {
		t.Helper()
		img := tt.Image()
		// 第二行起始 Y 约为 padding(12) + 第一行高度(80) + gap(10) = 102，X 起点为 12，宽 64 高 44。
		topEdge := img.RGBAAt(12+2, 102+0)
		leftEdge := img.RGBAAt(12+0, 102+10)
		for _, px := range []color.RGBA{topEdge, leftEdge} {
			if px.R < 185 || px.G > 60 || px.B > 75 {
				t.Fatalf("%s: style={{borderWidth:0, background:'#cc2233', radius:0}} 被默认边框或底色覆盖：got=%+v", stage, px)
			}
		}
		for y := 102 + 12; y < 102+32; y++ {
			for x := 12 + 20; x < 12+44; x++ {
				px := img.RGBAAt(x, y)
				if px.R < 185 || px.G > 60 || px.B > 75 {
					t.Fatalf("%s: fallbackIcon=\"none\" 不应绘制中心占位图标，坐标(%d,%d) got=%+v", stage, x, y, px)
				}
			}
		}
	}
	checkStaticBorderless("light")

	// 切换暗色主题并模拟原图解码完成刷新 ImageReadyRev。
	darkSig.Set(true)
	heroFullReady.Store(true)
	imageRevSig.Set(1)
	tt.Frame()
	checkStaticBorderless("dark")

	// hero-fallback 位置（第一行第二个：X≈142, Y≈12）此时应切换为原图红色。
	heroPx := tt.Image().RGBAAt(142+20, 12+20)
	if !isFlightRed(heroPx) {
		t.Fatalf("ImageReadyRev 递增后 hero-fallback 应无缝切到原图红色，got=%+v", heroPx)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestAnnotateMediaGestureGateResultsAndAdapterBridge(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import { PlumeHost, PlumeButton } from "mygo/go"

export default function AnnotateView() {
  const [out, setOut] = createSignal("idle")

  const runAnnotate = async (tag: string, ref: string) => {
    try {
      const res = await PlumeHost.annotateMedia(ref)
      if (res.status === "saved") {
        const rpc = await PlumeHost.rpcWithGesture("gallery.onAnnotated", { mediaRef: res.mediaRef })
        setOut(tag + ":saved:" + String(res.mediaRef || "") + ":" + String(rpc?.token || ""))
        return
      }
      if (res.status === "canceled") {
        try {
          await PlumeHost.rpcWithGesture("gallery.onAnnotated", {})
          setOut(tag + ":canceled:unexpected-gesture")
        } catch (e: any) {
          setOut(tag + ":canceled:blocked:" + String(res.mediaRef || "none"))
        }
        return
      }
      setOut(tag + ":errstatus:" + String(res.error || ""))
    } catch (e: any) {
      setOut(tag + ":catch:" + String(e?.message ?? e))
    }
  }

  return (
    <Column style={{ width: "fill", gap: 8, padding: 8 }}>
      <Text>{() => out()}</Text>
      <Row style={{ gap: 8 }}>
        <PlumeButton text="Annotate Save" onClick={() => { void runAnnotate("save", "media://_imagegen/a.png") }} />
        <PlumeButton text="Annotate Cancel" onClick={() => { void runAnnotate("cancel", "media://_imagegen/a.png") }} />
        <PlumeButton text="Annotate BadRef" onClick={() => { void runAnnotate("badref", "/etc/passwd") }} />
        <PlumeButton text="Annotate LeakPath" onClick={() => { void runAnnotate("leak", "media://_imagegen/a.png") }} />
      </Row>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"AnnotateView.tsx": src})

	type annotateReq struct {
		owner, gen, surfID, sessionID, mediaRef string
		deliver                                 func(MediaAnnotateResult)
	}
	pending := make(chan annotateReq, 8)
	var seq atomic.Uint64

	ctrl := NewControllerFromAdapter(AdapterDeps{
		StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			return uiDir, "gen-1", assets, pluginID == "com.plumeai.gallery"
		},
		AllocateMountSeq: func() uint64 { return seq.Add(1) },
		MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
			return nil, "inst-1", nil
		},
		InvokeUIRPC: func(_ context.Context, _ string, _ string, _ uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
			var body map[string]any
			if err := json.Unmarshal(req.Args, &body); err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			tok, _ := body["gestureToken"].(string)
			return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"token":"` + tok + `"}`)}, nil
		},
		IssueGesture: func(_, _, _, _, _ string) (string, error) {
			return "gest-annotate-1", nil
		},
		Media: func() MediaBridge {
			return MediaBridge{
				AnnotateMedia: func(owner, generation, surfaceID, sessionID, mediaRef string, deliver func(MediaAnnotateResult)) {
					pending <- annotateReq{
						owner: owner, gen: generation, surfID: surfaceID, sessionID: sessionID,
						mediaRef: mediaRef, deliver: deliver,
					}
				},
			}
		},
		Locale: func() string { return "en" },
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.gallery",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.gallery:gallery",
		SlotID:     "gallery",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/AnnotateView.tsx",
		Title:      "Gallery",
		SessionID:  "sess-42",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 640, 260)
	defer tt.Close()

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; texts=%q", want, tt.Texts())
	}
	waitReq := func() annotateReq {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case req := <-pending:
				return req
			default:
				tt.Frame()
				time.Sleep(5 * time.Millisecond)
			}
		}
		t.Fatal("timed out waiting for AnnotateMedia call")
		return annotateReq{}
	}

	rec := ctrl.surfaces[spec.SurfaceID]
	if rec == nil || rec.bridge == nil {
		t.Fatal("expected live surface record")
	}

	// 1. 无用户手势直接调用必须被拒；非法 mediaRef 亦被拒。
	if _, err := rec.bridge.AnnotateMedia(context.Background(), "media://_imagegen/a.png"); err == nil || !strings.Contains(err.Error(), "user gesture required") {
		t.Fatalf("expected user gesture rejection, got %v", err)
	}
	for _, bad := range []string{"", "   ", "/tmp/a.png", "file:///tmp/a.png", "media://_imagegen/../secret.png"} {
		rec.markTrustedInput()
		if _, err := rec.bridge.AnnotateMedia(context.Background(), bad); err == nil || !strings.Contains(err.Error(), "invalid mediaRef") {
			t.Fatalf("expected invalid mediaRef error for %q, got %v", bad, err)
		}
	}
	// 清空上面留下的瞬态手势。
	_ = rec.consumeTrustedInput()

	// 2. 点击触发批注并等待超过 2s 后保存：返回 {status:"saved", mediaRef} 且刷新手势使后续 rpcWithGesture 成功。
	if err := tt.Click("Annotate Save"); err != nil {
		t.Fatalf("click Annotate Save: %v", err)
	}
	req1 := waitReq()
	if req1.owner != "com.plumeai.gallery" || req1.gen != "gen-1" || req1.surfID != spec.SurfaceID ||
		req1.sessionID != "sess-42" || req1.mediaRef != "media://_imagegen/a.png" {
		t.Fatalf("unexpected AnnotateMedia args: %+v", req1)
	}
	rec.lastTrustedInputNano.Store(time.Now().Add(-trustedGestureWindow - time.Second).UnixNano())
	req1.deliver(MediaAnnotateResult{Status: "saved", MediaRef: "media://_imagegen/derived-1.png"})
	waitText("save:saved:media://_imagegen/derived-1.png:gest-annotate-1")

	// 3. 用户取消：返回 {status:"canceled"}，不携带路径且绝不刷新手势。
	if err := tt.Click("Annotate Cancel"); err != nil {
		t.Fatalf("click Annotate Cancel: %v", err)
	}
	req2 := waitReq()
	rec.lastTrustedInputNano.Store(time.Now().Add(-trustedGestureWindow - time.Second).UnixNano())
	req2.deliver(MediaAnnotateResult{Status: "canceled"})
	waitText("cancel:canceled:blocked:none")

	// 4. TSX 传入非 media:// 路径直接被拒绝。
	if err := tt.Click("Annotate BadRef"); err != nil {
		t.Fatalf("click Annotate BadRef: %v", err)
	}
	waitText("badref:catch:invalid mediaRef: expected safe media:// reference")

	// 5. 纵深防御：宿主误返回本地绝对路径时，绝不可透传给 TSX，强制降级为 error 且不刷新手势。
	if err := tt.Click("Annotate LeakPath"); err != nil {
		t.Fatalf("click Annotate LeakPath: %v", err)
	}
	req3 := waitReq()
	rec.lastTrustedInputNano.Store(time.Now().Add(-trustedGestureWindow - time.Second).UnixNano())
	req3.deliver(MediaAnnotateResult{Status: "saved", MediaRef: "/tmp/leaked-path.png"})
	waitText("leak:errstatus:invalid annotated mediaRef")
	if rec.hasRecentTrustedInput() {
		t.Fatal("rejected non-mediaRef annotate result must not refresh trusted gesture")
	}

	// 6. 表面已关闭时收到迟到 saved 回调不得刷新手势或崩溃。
	if err := tt.Click("Annotate Save"); err != nil {
		t.Fatalf("click Annotate Save (closed): %v", err)
	}
	req4 := waitReq()
	expired := time.Now().Add(-trustedGestureWindow - time.Second).UnixNano()
	rec.lastTrustedInputNano.Store(expired)
	ctrl.UnmountSurface(spec.SurfaceID, "page_closed")
	req4.deliver(MediaAnnotateResult{Status: "saved", MediaRef: "media://_imagegen/late.png"})
	if got := rec.lastTrustedInputNano.Load(); got != expired {
		t.Fatalf("closed surface must not refresh gesture timestamp: want=%d got=%d", expired, got)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestMediaBridgeTypeDefsExported(t *testing.T) {
	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	for _, needle := range []string{
		"export function annotateMedia(arg0: string): Promise<MediaAnnotateResult>;",
		"export interface MediaAnnotateResult",
		"export function PlumeImageRef",
		"mediaRef?: string;",
		"maxSide?: number;",
		"fallbackRef?: string;",
		"fallbackMaxSide?: number;",
		"fallbackIconSize?: number;",
	} {
		if !strings.Contains(dts, needle) {
			t.Fatalf("generated .d.ts missing %q\n%s", needle, dts)
		}
	}
}
