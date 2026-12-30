package markdown

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/markdown/diagram"
	"plume/internal/ui/tokens/theme"
)

// TestLargeMermaidDiagramPaintsEveryPart 校验超出 MyGo 单张 SVG 4096 设备像素上限的图仍逐段可见，而不是整片空白。
func TestLargeMermaidDiagramPaintsEveryPart(t *testing.T) {
	chain := func(dir string, n int) string {
		var b strings.Builder
		b.WriteString("flowchart " + dir + "\n")
		for i := 1; i < n; i++ {
			fmt.Fprintf(&b, "  N%d[步骤 %d] --> N%d[步骤 %d]\n", i, i, i+1, i+1)
		}
		return b.String()
	}
	for _, tc := range []struct {
		name          string
		src           string
		width, height float32
		scale         float32
	}{
		{"tall_1x", chain("TD", 45), 700, 4600, 1},
		{"tall_fractional", chain("TD", 45), 700, 4600, 1.5},
		{"tall_only_over_limit_at_2x", chain("TD", 22), 700, 2400, 2},
		{"wide_1x", chain("LR", 32), 4700, 260, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			md := "```mermaid\n" + tc.src + "```\n"
			app := &state.App{
				CurrentID: "diagram",
				Sessions:  []session.Summary{{ID: "diagram"}},
				Views:     map[string]*state.SessionView{"diagram": {Id: "diagram"}},
			}
			pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
			tt := ui.NewTester(func() {
				opts := OptionsForSession(app, nil, pal, "", "diagram", 1, KindReply)
				ui.Column().Style(s.Width(tc.width), s.Background(s.RGB(255, 255, 255))).Children(func() {
					uimd.View(md, opts).Key("large-mermaid")
				})
			}, tc.width, tc.height)
			defer tt.Close()
			tt.SetScale(tc.scale)
			tt.Frame()
			tt.Frame()

			// 沿长边每 200 DIP 一段都应有笔画：链条节点间距不到 200，任何一段全空都说明有内容没画出来。
			img := tt.Image()
			long, vertical := tc.height-300, true
			if tc.width > tc.height {
				long, vertical = tc.width-300, false
			}
			for from := float32(100); from+200 <= long; from += 200 {
				ink := 0
				for a := int(from * tc.scale); a < int((from+200)*tc.scale); a++ {
					cross := img.Rect.Dx()
					if !vertical {
						cross = img.Rect.Dy()
					}
					for b := 0; b < cross; b++ {
						x, y := b, a
						if !vertical {
							x, y = a, b
						}
						if c := img.RGBAAt(x, y); c.R < 200 || c.G < 200 || c.B < 200 {
							ink++
						}
					}
				}
				if ink == 0 {
					t.Fatalf("沿长边 %.0f–%.0f DIP 一片空白", from, from+200)
				}
			}
		})
	}
}

// TestMermaidTilesJoinSeamlessly 校验切片拼出的图与整张直绘一致：图宽换算成像素不是整数时，接缝处的线条也不能错位。
func TestMermaidTilesJoinSeamlessly(t *testing.T) {
	var b strings.Builder
	b.WriteString("flowchart TD\n")
	for i := 1; i < 16; i++ {
		fmt.Fprintf(&b, "  N%d[validateInput 参数校验 %02d] --> N%d[validateInput 参数校验 %02d]\n", i, i, i+1, i+1)
	}
	res, err := diagram.RenderMermaid(b.String(), theme.Compute(false, s.RGB(51, 156, 255), 0.5))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tiles) == 0 {
		t.Fatalf("样本图 %.1f x %.1f 应超出单片边长", res.Width, res.Height)
	}
	const scale = 1.5
	if px := float64(res.Width) * scale; px == math.Trunc(px) {
		t.Fatalf("样本图宽应换算出小数像素，实际 %.2f", px)
	}

	paint := func(build func()) *image.RGBA {
		tt := ui.NewTester(func() {
			ui.Column().Style(s.Width(res.Width+40), s.Background(s.RGB(255, 255, 255))).Children(build)
		}, res.Width+40, res.Height+20)
		defer tt.Close()
		tt.SetScale(scale)
		tt.Frame()
		return tt.Image()
	}
	whole := paint(func() {
		ui.Image(res.SVG).Fit(ui.FillBox).Style(s.Width(res.Width), s.Height(res.Height), s.NoShrink(true))
	})
	tiled := paint(func() { buildMermaidImage(res) })

	diff := 0
	for i := 0; i < len(whole.Pix); i += 4 {
		if d := int(whole.Pix[i]) - int(tiled.Pix[i]); d > 24 || d < -24 {
			diff++
		}
	}
	if diff > 0 {
		t.Fatalf("切片拼接与整张直绘有 %d 个像素明显不同", diff)
	}
}
