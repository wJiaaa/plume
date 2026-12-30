package markdown

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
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
	b.WriteString("sequenceDiagram\n  participant A as validateInput 参数校验\n  participant B as 服务\n")
	for i := range 40 {
		fmt.Fprintf(&b, "  A->>B: validateInput 参数校验 %02d\n", i)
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

// mermaidStage 模拟一条正在生成的回复；图下方固定放一行字，用来量图此刻的高度。
type mermaidStage struct {
	*ui.Tester
	text *ui.Signal[string]
	done *ui.Signal[bool]
}

func newMermaidStage(t *testing.T, text string, done bool) *mermaidStage {
	t.Helper()
	app := &state.App{
		CurrentID: "stage",
		Sessions:  []session.Summary{{ID: "stage"}},
		Views:     map[string]*state.SessionView{"stage": {Id: "stage"}},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	st := &mermaidStage{text: ui.NewSignal(text), done: ui.NewSignal(done)}
	st.Tester = ui.NewTester(func() {
		theme.Bind(ui.NewSignal(pal))
		opts := OptionsForSession(app, nil, pal, "", "stage", 1, KindReply)
		opts.Reveal = &uimd.Reveal{Direct: true, CompleteTail: true}
		ui.Column().Style(s.Width(s.Fill), s.Background(pal.Shell)).Children(func() {
			uimd.StreamFrom(st.text, st.done, len(text), opts).Key("reply")
			ui.Text("图到这里为止").Style(s.NoShrink(true))
		})
	}, 700, 1400)
	t.Cleanup(st.Close)
	st.Frame()
	st.Frame()
	return st
}

func (st *mermaidStage) floor(t *testing.T) float32 {
	t.Helper()
	r, ok := st.Find("图到这里为止")
	if !ok {
		t.Fatal("找不到图下方的文字")
	}
	return r.Y
}

// TestFlowchartGrowsWhileBeingWritten 校验流程图跟着文字一步步往下画：途中不露出源码，图不忽大忽小，写完后与历史内容逐像素一致。
func TestFlowchartGrowsWhileBeingWritten(t *testing.T) {
	var b strings.Builder
	b.WriteString("```mermaid\nflowchart TD\n")
	for i := 1; i < 12; i++ {
		fmt.Fprintf(&b, "    S%d[\"%d. 准备\"] --> S%d[\"%d. 准备\"]\n", i, i, i+1, i+1)
	}
	b.WriteString("```\n")
	full := b.String()

	st := newMermaidStage(t, "", false)
	runes, floor := []rune(full), st.floor(t)
	for n := 0; n < len(runes); n += 3 {
		st.text.Set(string(runes[:min(len(runes), n+3)]))
		st.Advance(16 * time.Millisecond)
		if st.HasText("flowchart TD") || st.HasText("-->") {
			t.Fatalf("写到第 %d 个字时露出了源码：%q", n, st.Texts())
		}
		now := st.floor(t)
		if step := now - floor; step < -0.5 || step > 60 {
			t.Fatalf("写到第 %d 个字时，图的下沿一帧内从 %.0f 跳到 %.0f", n, floor, now)
		}
		floor = now
	}
	st.done.Set(true)
	for range 120 {
		st.Advance(16 * time.Millisecond)
	}
	if st.FrameRequested() {
		t.Fatal("画完后应停止出帧")
	}
	settled := newMermaidStage(t, full, true)
	if !slices.Equal(st.Image().Pix, settled.Image().Pix) {
		t.Fatal("边写边画的结果应与历史内容一致")
	}
}

// TestMermaidOtherWaysOfArriving 校验其余几种情况途中与写完后各显示什么。
func TestMermaidOtherWaysOfArriving(t *testing.T) {
	hint := locales.In("").MermaidDrawing()
	for name, tc := range map[string]struct {
		body             string
		sourceAll, hints bool // 从头到尾显示源码；途中出现过提示
	}{
		"时序图写完才画": {body: "sequenceDiagram\n  participant A as 用户\n  A->>B: 登录请求\n  B-->>A: 返回令牌\n  A->>B: 拉取数据\n", hints: true},
		"先列节点后连线": {body: "flowchart TD\n  A[打开页面]\n  B[输入账号]\n  C[服务器校验]\n  A --> B\n  B --> C\n", hints: true},
		"不支持的图":   {body: "mindmap\n  root((计划))\n    设计\n    开发\n", sourceAll: true},
	} {
		t.Run(name, func(t *testing.T) {
			full := "```mermaid\n" + tc.body + "```\n"
			header, _, _ := strings.Cut(tc.body, "\n")
			st, runes, hinted, shown := newMermaidStage(t, "", false), []rune(full), false, 0
			for n := range runes {
				st.text.Set(string(runes[:n+1]))
				st.Advance(16 * time.Millisecond)
				hinted = hinted || st.HasText(hint)
				if st.HasText(header) {
					shown++
				}
			}
			st.done.Set(true)
			for range 120 {
				st.Advance(16 * time.Millisecond)
			}
			if tc.hints && !hinted || st.HasText(hint) {
				t.Fatalf("途中应有提示、写完后不应还有，实际 %v %v", hinted, st.HasText(hint))
			}
			if !tc.sourceAll && shown > 0 || tc.sourceAll && !st.HasText(header) {
				t.Fatalf("源码出现了 %d 次", shown)
			}
			if st.FrameRequested() {
				t.Fatal("画完后应停止出帧")
			}
			settled := newMermaidStage(t, full, true)
			if !slices.Equal(st.Image().Pix, settled.Image().Pix) {
				t.Fatal("写完后应与历史内容一致")
			}
		})
	}
}

// TestMermaidCutShortKeepsWhatWasWritten 校验回复停在半路时，已经画出的部分留在原处，重新打开也不再播放动画。
func TestMermaidCutShortKeepsWhatWasWritten(t *testing.T) {
	for name, tc := range map[string]struct{ cut, same string }{
		"流程图写到一半": {cut: "flowchart TD\n  A[甲] --> B[乙]\n  B --> C[丙", same: "flowchart TD\n  A[甲] --> B[乙]\n"},
		"只差收口":    {cut: "flowchart TD\n  A[甲] --> B[乙]\n  B --> C[丙]", same: "flowchart TD\n  A[甲] --> B[乙]\n  B --> C[丙]\n"},
		"时序图写到一半": {cut: "sequenceDiagram\n  A->>B: 请求\n  B-->>A: 返回\n", same: "sequenceDiagram\n  A->>B: 请求\n  B-->>A: 返回\n"},
	} {
		t.Run(name, func(t *testing.T) {
			st, runes := newMermaidStage(t, "", false), []rune("```mermaid\n"+tc.cut)
			for n := range runes {
				st.text.Set(string(runes[:n+1]))
				st.Advance(16 * time.Millisecond)
			}
			st.done.Set(true)
			for range 120 {
				st.Advance(16 * time.Millisecond)
			}
			want := newMermaidStage(t, "```mermaid\n"+tc.same+"```\n", true).Image().Pix
			if st.FrameRequested() || !slices.Equal(st.Image().Pix, want) {
				t.Fatalf("停下后应留住已画出的部分并停止出帧：%q", st.Texts())
			}
			reopened := newMermaidStage(t, "```mermaid\n"+tc.cut, true)
			if reopened.FrameRequested() || !slices.Equal(reopened.Image().Pix, want) {
				t.Fatalf("重新打开应直接是同一画面：%q", reopened.Texts())
			}
		})
	}
}

// TestFlowchartKeepsUpWithFastOutput 校验输出很快时图形紧跟着出现，不会先空出一大段。
func TestFlowchartKeepsUpWithFastOutput(t *testing.T) {
	var b strings.Builder
	b.WriteString("```mermaid\nflowchart TD\n")
	for i := 1; i < 14; i++ {
		fmt.Fprintf(&b, "    S%d[\"%d. 准备\"] --> S%d[\"%d. 准备\"]\n", i, i, i+1, i+1)
	}
	st, runes := newMermaidStage(t, "", false), []rune(b.String())
	for n := 0; n < len(runes); n += 10 { // 每帧 10 个字，约每秒 600 字
		st.text.Set(string(runes[:min(len(runes), n+10)]))
		st.Advance(16 * time.Millisecond)
		bottom := int(st.floor(t))
		if bottom < 500 {
			continue
		}
		// 离底边 350 到 250 的一段比一步的间距还长，里面必定有框、字或连线。
		img, ink := st.Image(), 0
		for y := bottom - 350; y < bottom-250; y++ {
			for x := range img.Rect.Dx() {
				if c := img.RGBAAt(x, y); min(c.R, c.G, c.B) < 120 {
					ink++
				}
			}
		}
		if ink < 100 {
			t.Fatalf("写到第 %d 个字、图高 %d 时，靠近底边的一段还是空的（%d 个像素）", n, bottom, ink)
		}
	}
}
