package status

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/theme"
)

func statusColorDiffL1(px, bg color.RGBA) int {
	dr := int(px.R) - int(bg.R)
	if dr < 0 {
		dr = -dr
	}
	dg := int(px.G) - int(bg.G)
	if dg < 0 {
		dg = -dg
	}
	db := int(px.B) - int(bg.B)
	if db < 0 {
		db = -db
	}
	return dr + dg + db
}

func scanStatusVerticalBounds2x(img *image.RGBA, x0, y0, x1, y1 int, bg s.Color, tol int) (minY, maxY int, midY float64, count int) {
	b := img.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	bgRGBA := color.RGBA{R: bg.R, G: bg.G, B: bg.B, A: bg.A}
	minY, maxY = y1, y0-1
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if statusColorDiffL1(img.RGBAAt(x, y), bgRGBA) > tol {
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
				count++
			}
		}
	}
	if count == 0 {
		return 0, 0, 0, 0
	}
	return minY, maxY, float64(minY+maxY) * 0.5, count
}

func TestStatusIsland019HarmonicRadiiAndZeroBorderOverflow(t *testing.T) {
	for _, rCard := range []float32{12, 13, 14, 16} {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.RCard = rCard
		pillR, expandedR := islandRadii(p)
		if expandedR != rCard {
			t.Fatalf("rCard=%.0f 时 expandedR 应严格对齐 p.RCard，实际=%.1f", rCard, expandedR)
		}
		if pillR < 10 || pillR > 12 || pillR > expandedR {
			t.Fatalf("rCard=%.0f 时 pillR 应落于克制 [10, 12] 且 ≤ expandedR，实际 pillR=%.1f expandedR=%.1f", rCard, pillR, expandedR)
		}
	}

	// 验证外框高度 36px（含上下 1px border）与内部 trigger/headerRow 净高 34px 完美居中零溢出。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.RCard = 14
	p.Reduced = true
	openSig := ui.NewSignal(false)
	snap := sampleMultiAgentSnapshot(StateWorking, "3 个子智能体运行中", "正在扫描 internal/app/shell")
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(20)).Children(func() {
				StatusIsland(Options{
					Key:      "box-model",
					Open:     openSig,
					Paused:   true,
					Snapshot: func() Snapshot { return snap },
				})
			})
		})
	}, 580, 140)
	tt.SetScale(2)
	tt.Frame()
	tt.Frame()

	card, ok := tt.AccessByRole(ui.RoleRegion, "Agent status")
	if !ok {
		t.Fatalf("未找到外层 RoleRegion")
	}
	trig, ok := tt.AccessByRole(ui.RoleButton, "3 个子智能体运行中 · 正在扫描 internal/app/shell")
	if !ok {
		t.Fatalf("未找到共享 Header trigger")
	}
	topInset := trig.Bounds.Y - card.Bounds.Y
	botInset := (card.Bounds.Y + card.Bounds.H) - (trig.Bounds.Y + trig.Bounds.H)
	t.Logf("card=%+v trig=%+v topInset=%.2f botInset=%.2f", card.Bounds, trig.Bounds, topInset, botInset)
	if math.Abs(float64(topInset-1)) > 0.01 || math.Abs(float64(botInset-1)) > 0.01 {
		t.Fatalf("headerRow 未与扣除上下 1px 边框后的净高匹配：topInset=%.2f botInset=%.2f (want 1.00/1.00)", topInset, botInset)
	}
	if math.Abs(float64(trig.Bounds.H-islandHeaderHeight)) > 0.01 {
		t.Fatalf("trigger 净高=%.2f, want=%.2f", trig.Bounds.H, islandHeaderHeight)
	}
	assertCleanReactive(t, tt)
}

func TestStatusIsland019FiveElements2xRetinaOpticalCenterAudit(t *testing.T) {
	type auditCase struct {
		name     string
		dark     bool
		expanded bool
		headline string
		activity string
		elapsed  string
		items    []AgentItem
	}

	makeItem := func(id, variant, col string, st mascot.State) AgentItem {
		return AgentItem{
			ID:          id,
			Title:       "子任务 " + id,
			Role:        "explore",
			Variant:     variant,
			Avatar:      display.Avatar{Shape: display.AvatarShape(variant), Color: display.AvatarColor(col)},
			MascotState: st,
			State:       StateWorking,
			Activity:    "正在扫描源码",
			StatusBadge: "进行中",
			Elapsed:     "24s",
			CallsText:   "5 次调用",
			CanStop:     true,
		}
	}

	cases := []auditCase{
		{
			name: "light_multi_cjk_collapsed", dark: false, expanded: false,
			headline: "3 个子智能体运行中", activity: "正在扫描 internal/app/shell", elapsed: "1m 24s",
			items: []AgentItem{
				makeItem("a1", "pebble", "blue", mascot.StateWriting),
				makeItem("a2", "ghost", "violet", mascot.StateListening),
				makeItem("a3", "pixel", "teal", mascot.StateThinking),
			},
		},
		{
			name: "dark_multi_cjk_collapsed", dark: true, expanded: false,
			headline: "3 个子智能体运行中", activity: "正在扫描 internal/app/shell", elapsed: "1m 24s",
			items: []AgentItem{
				makeItem("a1", "pebble", "blue", mascot.StateWriting),
				makeItem("a2", "ghost", "violet", mascot.StateListening),
				makeItem("a3", "pixel", "teal", mascot.StateThinking),
			},
		},
		{
			name: "light_multi_cjk_expanded", dark: false, expanded: true,
			headline: "3 个子智能体运行中", activity: "正在扫描 internal/app/shell", elapsed: "1m 24s",
			items: []AgentItem{
				makeItem("a1", "pebble", "blue", mascot.StateWriting),
				makeItem("a2", "ghost", "violet", mascot.StateListening),
				makeItem("a3", "pixel", "teal", mascot.StateThinking),
			},
		},
		{
			name: "dark_multi_cjk_expanded", dark: true, expanded: true,
			headline: "3 个子智能体运行中", activity: "正在扫描 internal/app/shell", elapsed: "1m 24s",
			items: []AgentItem{
				makeItem("a1", "pebble", "blue", mascot.StateWriting),
				makeItem("a2", "ghost", "violet", mascot.StateListening),
				makeItem("a3", "pixel", "teal", mascot.StateThinking),
			},
		},
		{
			name: "light_single_pebble_en", dark: false, expanded: false,
			headline: "2 running", activity: "Reading status_island.go", elapsed: "42s",
			items: []AgentItem{makeItem("p1", "pebble", "blue", mascot.StateIdle)},
		},
		{
			name: "light_single_ghost_en", dark: false, expanded: false,
			headline: "2 running", activity: "Reading status_island.go", elapsed: "42s",
			items: []AgentItem{makeItem("g1", "ghost", "violet", mascot.StateIdle)},
		},
		{
			name: "light_single_cube_en", dark: false, expanded: false,
			headline: "2 running", activity: "Reading status_island.go", elapsed: "42s",
			items: []AgentItem{makeItem("c1", "cube", "teal", mascot.StateIdle)},
		},
		{
			name: "light_single_pixel_en", dark: false, expanded: false,
			headline: "2 running", activity: "Reading status_island.go", elapsed: "42s",
			items: []AgentItem{makeItem("x1", "pixel", "orange", mascot.StateIdle)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			p.RCard = 14
			p.Reduced = true
			openSig := ui.NewSignal(tc.expanded)
			snap := Snapshot{
				State:         StateWorking,
				Headline:      tc.headline,
				Activity:      tc.activity,
				HeaderSummary: fmt.Sprintf("%d 个子智能体运行中", len(tc.items)),
				Elapsed:       tc.elapsed,
				Progress:      0.55,
				FooterText:    "点击单只查看详情",
				Items:         tc.items,
			}

			tt := ui.NewTester(func() {
				theme.With(p, func() {
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(20)).Children(func() {
						StatusIsland(Options{
							Key:      "audit-" + tc.name,
							Open:     openSig,
							Paused:   true,
							Snapshot: func() Snapshot { return snap },
						})
					})
				})
			}, 600, 380)
			tt.SetScale(2)
			tt.Frame()
			tt.Frame()

			if outDir := strings.TrimSpace(os.Getenv("PLUME_019_VISUAL_DIR")); outDir != "" {
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					saveVisualPNGToPath(t, filepath.Join(outDir, "status_"+tc.name+"_2x.png"), tt.Image())
				}
			}

			card, ok := tt.AccessByRole(ui.RoleRegion, "Agent status")
			if !ok {
				t.Fatalf("[%s] 未找到胶囊外框 RoleRegion", tc.name)
			}
			trig, ok := tt.AccessByRole(ui.RoleButton, composePillPhrase(tc.headline, tc.activity))
			if !ok {
				t.Fatalf("[%s] 未找到共享 Header 触发器", tc.name)
			}
			elapsedRect, ok := tt.Find(tc.elapsed)
			if !ok {
				t.Fatalf("[%s] 未找到计时器文案 %q", tc.name, tc.elapsed)
			}

			img := tt.Image()
			// 2x 坐标系下胶囊 Header 外框范围 [top2x, top2x+PillHeight*2)，像素索引 [top2x..top2x+71]，几何中线 = top2x + 35.5。
			top2x := int(math.Round(float64(card.Bounds.Y * 2)))
			pillMidY := float64(top2x) + float64(PillHeight) - 0.5
			innerTopY := top2x + 3
			innerBotY := top2x + int(PillHeight*2) - 3

			tx := trig.Bounds.X
			tr := trig.Bounds.X + trig.Bounds.W
			clusterW := pillMascotClusterWidth(tc.items)

			ringX0, ringX1 := int(math.Round(float64((tx+10)*2))), int(math.Round(float64((tx+10+liveRingSize)*2)))
			mascotX0 := int(math.Round(float64((tx + 10 + liveRingSize + 7) * 2)))
			mascotX1 := int(math.Round(float64((tx + 10 + liveRingSize + 7 + clusterW) * 2)))
			phraseX0 := int(math.Round(float64((tx + 10 + liveRingSize + 7 + clusterW + 7) * 2)))
			phraseX1 := int(math.Round(float64((elapsedRect.X - 4) * 2)))
			elapX0 := int(math.Round(float64(elapsedRect.X * 2)))
			elapX1 := int(math.Round(float64((elapsedRect.X + elapsedRect.W) * 2)))
			chevX0 := int(math.Round(float64((tr - 10 - 13) * 2)))
			chevX1 := int(math.Round(float64((tr - 10) * 2)))

			type elemAudit struct {
				label      string
				x0, x1     int
				tol        int
				minY, maxY int
				midY       float64
				count      int
			}
			elems := []elemAudit{
				{label: "liveRing", x0: ringX0, x1: ringX1, tol: 10},
				{label: "mascot", x0: mascotX0, x1: mascotX1, tol: 20},
				{label: "phrase", x0: phraseX0, x1: phraseX1, tol: 22},
				{label: "elapsed", x0: elapX0, x1: elapX1, tol: 18},
				{label: "chevron", x0: chevX0, x1: chevX1, tol: 16},
			}
			for i := range elems {
				e := &elems[i]
				e.minY, e.maxY, e.midY, e.count = scanStatusVerticalBounds2x(img, e.x0, innerTopY, e.x1, innerBotY, p.Float, e.tol)
				delta := e.midY - pillMidY
				t.Logf("[%s] %-8s x=[%d..%d] y=[%d..%d] mid=%.2f pillMid=%.2f delta=%+.2fpx (n=%d)",
					tc.name, e.label, e.x0, e.x1, e.minY, e.maxY, e.midY, pillMidY, delta, e.count)
				if e.count == 0 {
					t.Errorf("[%s] %s 未扫描到有效前景像素", tc.name, e.label)
					continue
				}
				if math.Abs(delta) > 1.0 {
					t.Errorf("[%s] %s 光学垂直中轴偏差超标：|delta|=%.2fpx > 1.0px (2x Retina / 0.5 DIP)", tc.name, e.label, math.Abs(delta))
				}
			}
			assertCleanReactive(t, tt)
		})
	}
}

func saveVisualPNGToPath(t *testing.T, path string, img image.Image) {
	t.Helper()
	out, err := os.Create(path)
	if err != nil {
		t.Fatalf("create png %s: %v", path, err)
	}
	defer func() { _ = out.Close() }()
	if err := png.Encode(out, img); err != nil {
		t.Fatalf("encode png %s: %v", path, err)
	}
}
