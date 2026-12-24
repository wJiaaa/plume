// scroll_overlay_test.go 验证全幅详情叠层覆盖保活底层视图时 PlumeScrollView 的宽窄屏滚轮/触控板滚动与底层输入焦点隔离。
package basic

import (
	"testing"
	"time"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestPlumeScrollViewStackedOverlayScrollAndBackgroundIsolation(t *testing.T) {
	src := `
import { Box, Column, For, Row, Show, Text, TextInput, createMemo, createSignal } from "mygo/ui"
import { PlumeIconButton, PlumeScrollView, useSignal } from "mygo/go"

export default function StackedOverlayDemo() {
  const [surfW] = useSignal<number>("surfaceWidth")
  const [surfH] = useSignal<number>("surfaceHeight")
  const [open, setOpen] = createSignal(true)
  const [query, setQuery] = createSignal("")
  const [albumScrollEv, setAlbumScrollEv] = createSignal(0)

  const availW = () => (surfW() && surfW() > 0 ? surfW() : 960)
  const availH = () => (surfH() && surfH() > 0 ? surfH() : 320)
  const narrow = createMemo(() => availW() < 760)

  const detailRows = () => {
    const out: number[] = []
    for (let i = 1; i <= 18; i++) out.push(i)
    return out
  }

  const renderMainPane = (isNarrow: boolean) => (
    <Column
      key="detail-main"
      label="Detail Stage"
      style={
        isNarrow
          ? { grow: 1, minWidth: 0, minHeight: 0, width: "fill" }
          : { grow: 1, minWidth: 0, minHeight: 0, height: "fill" }
      }
    >
      <Row style={{ width: "fill", height: 40, noShrink: true, align: "center", paddingLeft: 12 }}>
        <PlumeIconButton key="detail-close" icon="arrow-left" label="Close Detail" onClick={() => setOpen(false)} />
      </Row>
      <Box style={{ grow: 1, width: "fill", minHeight: 0, align: "center", justify: "center" }}>
        <Text>Stage Image</Text>
      </Box>
    </Column>
  )

  const renderInfoPanel = (isNarrow: boolean) => (
    <Column
      key="detail-panel"
      style={
        isNarrow
          ? {
              position: "relative",
              noShrink: true,
              width: "fill",
              maxHeight: () => Math.max(160, Math.round(availH() * 0.46)),
              background: "#1c1c1e",
            }
          : {
              position: "relative",
              noShrink: true,
              width: 280,
              height: "fill",
              background: "#1c1c1e",
            }
      }
    >
      <PlumeScrollView
        key="detail-scroll"
        label="Detail Info Scroll"
        topInset={4}
        bottomInset={4}
        style={{ width: "fill", grow: 1, minHeight: 0 }}
      >
        <Column style={{ width: "fill", padding: 16, gap: 12 }}>
          <For each={detailRows}>
            {(n: number) => (
              <Box label={"Fact Row " + String(n)} style={{ width: "fill", height: 32 }}>
                <Text>{"Fact Row " + String(n)}</Text>
              </Box>
            )}
          </For>
        </Column>
      </PlumeScrollView>
    </Column>
  )

  return (
    <Box key="page-root" style={{ position: "relative", width: "fill", height: "fill" }}>
      <Column
        key="album-layer"
        disabled={() => open()}
        style={{
          position: "absolute",
          top: 0,
          left: 0,
          right: 0,
          bottom: 0,
          disabled: { opacity: 1 },
        }}
      >
        <TextInput
          key="album-search"
          label="Album Search"
          value={() => query()}
          onChange={(v: string) => setQuery(v)}
        />
        <Text>{() => "albumQ=" + query() + "|albumScroll=" + String(albumScrollEv())}</Text>
        <PlumeScrollView
          key="album-scroll"
          label="Album Scroll"
          style={{ width: "fill", grow: 1, minHeight: 0 }}
          onScroll={() => setAlbumScrollEv((n) => n + 1)}
        >
          <Column style={{ width: "fill", gap: 8 }}>
            <Box focusable label="Album Tile 1" onClick={() => setOpen(true)} style={{ width: 160, height: 600 }}>
              <Text>Album Tile 1</Text>
            </Box>
          </Column>
        </PlumeScrollView>
      </Column>

      <Show when={() => open()}>
        <Box
          key="detail-layer"
          style={{
            position: "absolute",
            top: 0,
            left: 0,
            right: 0,
            bottom: 0,
            zIndex: 30,
            background: "#1c1c1e",
          }}
        >
          <Box autoFocus focusable style={{ width: "fill", height: "fill" }}>
            <Show
              when={narrow()}
              fallback={
                <Row style={{ width: "fill", height: "fill", align: "stretch" }}>
                  {renderMainPane(false)}
                  {renderInfoPanel(false)}
                </Row>
              }
            >
              <Column style={{ width: "fill", height: "fill", align: "stretch" }}>
                {renderMainPane(true)}
                {renderInfoPanel(true)}
              </Column>
            </Show>
          </Box>
        </Box>
      </Show>
    </Box>
  )
}
`
	widthSig := ui.NewSignal(960.0)
	heightSig := ui.NewSignal(320.0)
	app := tsx.New(tsx.Options{
		Source: src,
		OnError: func(err error) {
			t.Errorf("unexpected tsx runtime error: %v", err)
		},
	})
	defer app.Close()
	tsx.BindSignal(app, "surfaceWidth", widthSig)
	tsx.BindSignal(app, "surfaceHeight", heightSig)
	Register(app, Hooks{})
	viewFn := app.ViewFunc("")

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.BindPointerCursor(ui.NewSignal(true))
		theme.ApplyContext(pal.Peek())
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
			ui.Untrack(func() int {
				viewFn()
				return 0
			})
		})
	}, 960, 320)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	scrollRect, ok := tt.Find("Detail Info Scroll")
	if !ok || scrollRect.H <= 0 {
		t.Fatalf("expected Detail Info Scroll bounds, ok=%v rect=%+v", ok, scrollRect)
	}
	row1Before, ok1 := tt.Find("Fact Row 1")
	if !ok1 {
		t.Fatal("expected Fact Row 1 mounted")
	}

	// 1. 宽屏右侧栏触控板与鼠标滚轮向下滚动均必须推进详情滚动区。
	panelCenter := ui.Point{X: scrollRect.X + scrollRect.W/2, Y: scrollRect.Y + scrollRect.H/2}
	tt.Wheel(panelCenter, 0, 140, true, 0)
	tt.Frame()
	row1AfterTrackpad, _ := tt.Find("Fact Row 1")
	if row1AfterTrackpad.Y >= row1Before.Y-20 {
		t.Fatalf("expected wide right panel trackpad scroll to move Fact Row 1 up: before=%.1f after=%.1f", row1Before.Y, row1AfterTrackpad.Y)
	}

	tt.Wheel(panelCenter, 0, 140, false, 0)
	for range 12 {
		tt.Advance(20 * time.Millisecond)
	}
	row1AfterWheel, _ := tt.Find("Fact Row 1")
	if row1AfterWheel.Y >= row1AfterTrackpad.Y-20 {
		t.Fatalf("expected wide right panel mouse wheel to glide Fact Row 1 further up: before=%.1f after=%.1f", row1AfterTrackpad.Y, row1AfterWheel.Y)
	}

	// 2. 在左侧不可滚大图舞台上滚动滚轮，不得穿透驱动底层相册滚动容器。
	stageRect, okStage := tt.Find("Detail Stage")
	if !okStage {
		t.Fatal("expected Detail Stage bounds")
	}
	tt.Wheel(ui.Point{X: stageRect.X + stageRect.W/2, Y: stageRect.Y + stageRect.H/2}, 0, 160, true, 0)
	tt.Frame()
	if !tt.HasText("albumQ=|albumScroll=0") {
		t.Fatalf("expected background album scroll untouched while detail is open, texts=%v", tt.Texts())
	}

	// 3. 详情叠层打开期间连续按 Tab，键盘焦点绝不得逃逸至底层被遮挡的相册搜索框。
	for range 6 {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		tt.Type("x")
		tt.Frame()
	}
	if !tt.HasText("albumQ=|albumScroll=0") {
		t.Fatalf("expected Tab focus isolated from occluded background album search input, texts=%v", tt.Texts())
	}

	// 4. 切至窄屏（<760px，maxHeight 底栏模式）后，底部详情滚动区同样必须可正常滚动。
	widthSig.Set(560)
	heightSig.Set(360)
	tt.Resize(560, 360)
	tt.Frame()
	tt.Frame()
	narrowScroll, okNarrow := tt.Find("Detail Info Scroll")
	if !okNarrow || narrowScroll.H <= 0 {
		t.Fatalf("expected narrow Detail Info Scroll bounds, ok=%v rect=%+v", okNarrow, narrowScroll)
	}
	row18Before, _ := tt.Find("Fact Row 18")
	tt.Wheel(ui.Point{X: narrowScroll.X + narrowScroll.W/2, Y: narrowScroll.Y + narrowScroll.H/2}, 0, 260, true, 0)
	tt.Frame()
	row18After, _ := tt.Find("Fact Row 18")
	if row18After.Y >= row18Before.Y-20 {
		t.Fatalf("expected narrow bottom panel scroll to move Fact Row 18 up: before=%.1f after=%.1f", row18Before.Y, row18After.Y)
	}

	// 5. 关闭详情叠层后，底层相册立即恢复点击与滚轮响应。
	if err := tt.Click("Close Detail"); err != nil {
		t.Fatalf("Click Close Detail failed: %v", err)
	}
	tt.Frame()
	albumRect, okAlbum := tt.Find("Album Scroll")
	if !okAlbum {
		t.Fatal("expected Album Scroll bounds after closing detail")
	}
	tt.Wheel(ui.Point{X: albumRect.X + 40, Y: albumRect.Y + 40}, 0, 80, true, 0)
	tt.Frame()
	if tt.HasText("albumQ=|albumScroll=0") {
		t.Fatalf("expected background album scroll restored after detail closes, texts=%v", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}
