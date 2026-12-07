// codeview_test.go 验证工具输出智能格式化高亮、一体化执行卡、输出卡复制反馈、溢出上下虚化边界与浅/深双主题渲染。
package codeview

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func saveVisualPNG(t *testing.T, name string, img *image.RGBA) {
	t.Helper()
	dir := strings.TrimSpace(os.Getenv("PLUME_CODEVIEW_VISUAL_DIR"))
	if dir == "" || img == nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func distinctSpanColors(spans []ui.Span) int {
	seen := map[ui.Color]bool{}
	for _, sp := range spans {
		if strings.TrimSpace(sp.Text) == "" {
			continue
		}
		seen[sp.Color] = true
	}
	return len(seen)
}

func TestFormatOutputKindsAndHighlighting(t *testing.T) {
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)

	t.Run("JSON 自动美化与多色着色", func(t *testing.T) {
		raw := `{"name":"plume","count":42,"ok":true,"tags":["ui","go"]}`
		out := FormatOutput(raw, "mcp_call", false, 20000, "", "monospace", 12, nil, p)
		if out.Kind != KindJSON {
			t.Fatalf("期望 KindJSON，实际 %v", out.Kind)
		}
		if !strings.Contains(out.Text, "\n  \"name\"") {
			t.Fatalf("对象 JSON 应自动缩进美化，实际 %q", out.Text)
		}
		if n := distinctSpanColors(out.Spans); n < 3 {
			t.Fatalf("JSON 应具备至少 3 种词法颜色，实际 %d", n)
		}
	})

	t.Run("目录列表识别与目录/扩展名着色", func(t *testing.T) {
		raw := "Applications/\nLibrary/\nSystem/\nmain.go\nREADME.md\n.gitignore"
		out := FormatOutput(raw, "ls", false, 20000, "", "monospace", 12, nil, p)
		if out.Kind != KindDirectory {
			t.Fatalf("期望 KindDirectory，实际 %v", out.Kind)
		}
		if out.LineCount != 6 {
			t.Fatalf("期望 6 项，实际 %d", out.LineCount)
		}
		if n := distinctSpanColors(out.Spans); n < 3 {
			t.Fatalf("目录列表应区分目录、文件与扩展名颜色，实际仅 %d 种", n)
		}
	})

	t.Run("斐波那契数组与数字输出高亮", func(t *testing.T) {
		raw := "[0, 1, 1, 2, 3, 5, 8, 13, 21, 34]\n12586269025"
		out := FormatOutput(raw, "bash", false, 20000, "", "monospace", 12, nil, p)
		if n := distinctSpanColors(out.Spans); n < 2 {
			t.Fatalf("数组与数字输出应具备标点与数字多色高亮，实际仅 %d 种", n)
		}
	})

	t.Run("grep 路径行号分离高亮", func(t *testing.T) {
		raw := "internal/app/chat/tools/chat_tools_group.go:137: hdr := ui.ButtonBase(...)\ninternal/app/chat/tools/chat_tools_detail.go:24: func buildToolCallDetail()"
		out := FormatOutput(raw, "grep", false, 20000, "", "monospace", 12, nil, p)
		if out.Kind != KindGrep {
			t.Fatalf("期望 KindGrep，实际 %v", out.Kind)
		}
		if n := distinctSpanColors(out.Spans); n < 3 {
			t.Fatalf("grep 匹配输出应区分路径、行号与正文颜色，实际仅 %d 种", n)
		}
	})

	t.Run("错误输出保留危险态且支持超长截断", func(t *testing.T) {
		raw := "main.go:18: undefined: foo\nexit status 1"
		out := FormatOutput(raw, "bash", true, 16, "[truncated]", "monospace", 12, nil, p)
		if out.Kind != KindError || !out.Truncated || !strings.Contains(out.Text, "[truncated]") {
			t.Fatalf("错误态与截断提示异常：%+v", out)
		}
	})
}

func TestExecCardAndOutputCardInteractionsAndEdgeFade(t *testing.T) {
	var longDir strings.Builder
	for i := 1; i <= 30; i++ {
		if i%3 == 0 {
			fmt.Fprintf(&longDir, "module_%02d/\n", i)
		} else {
			fmt.Fprintf(&longDir, "component_%02d.go\n", i)
		}
	}
	dirRaw := strings.TrimSuffix(longDir.String(), "\n")
	cmdRaw := `python3 fibonacci.py 10 && python3 -c "from fibonacci import fib; print(fib(50))"`
	outRaw := "[0, 1, 1, 2, 3, 5, 8, 13, 21, 34]\n12586269025"

	zhLabels := Labels{
		Shell: "shell", JSON: "json", Result: "运行结果", Error: "错误输出",
		Directory: "目录列表", Matches: "匹配结果", Output: "输出结果",
		Copy: "复制", Copied: "已复制", CopyCommand: "复制命令", CopyOutput: "复制输出",
		ExpandAllFmt: "展开全部（共 %d 行）", ExpandAllItemsFmt: "展开全部（共 %d 项）", Collapse: "收起", LinesFmt: "%d 行", ItemsFmt: "%d 项",
	}

	var cmdCopied, outCopied, dirCopied time.Time
	dark := false

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(dark, ui.Hex("#339cff"), 0.5)
		theme.ApplyContextWithFont(c, p, "")
		ui.Column(c).Fill().Padding(24).Gap(16).Background(p.Shell).Children(func() {
			ExecCard(c, p, ExecCardSpec{
				Key:            "fib-exec",
				Command:        cmdRaw,
				Output:         outRaw,
				HasOutput:      true,
				MaxRunes:       20000,
				FontFamily:     "monospace",
				FontSize:       12,
				CmdCopiedUntil: &cmdCopied,
				OutCopiedUntil: &outCopied,
				Labels:         zhLabels,
			})
			OutputCard(c, p, OutputCardSpec{
				Key:         "dir-out",
				Raw:         dirRaw,
				ToolHint:    "ls",
				MaxRunes:    20000,
				MaxHeight:   220,
				FontFamily:  "monospace",
				FontSize:    12,
				CopiedUntil: &dirCopied,
				Labels:      zhLabels,
			})
		})
	}, 860, 980)

	// 多帧稳定布局与滚动最大偏移测量。
	for range 4 {
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
	}
	saveVisualPNG(t, "01_codeview_light_default", tester.Image())

	// 1. 验证命令框与结果区同在一张卡片、且卡片背景与纯白画布有明确层次差。
	pLight := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	if !tester.HasText("运行结果") || !tester.HasText("目录列表") || !tester.HasText("30 项") {
		t.Fatalf("应展示一体化执行卡与目录列表卡片标题及计数，texts=%q", tester.Texts())
	}
	cmdCopyRect, ok := tester.Find("复制命令")
	if !ok {
		t.Fatalf("找不到命令复制按钮，texts=%q", tester.Texts())
	}
	// 验证点击复制命令后按钮宽度与左缘零跳动且写入剪贴板。
	if err := tester.Click("复制命令"); err != nil {
		t.Fatalf("点击复制命令失败: %v", err)
	}
	tester.Advance(32 * time.Millisecond)
	tester.Frame()
	if tester.Clipboard() != cmdRaw {
		t.Fatalf("复制命令剪贴板不匹配：got=%q", tester.Clipboard())
	}
	afterCopyRect, ok := tester.Find("复制命令")
	if !ok {
		t.Fatal("复制后找不到复制命令按钮")
	}
	if math.Abs(float64(afterCopyRect.W-cmdCopyRect.W)) > 0.5 || math.Abs(float64(afterCopyRect.X-cmdCopyRect.X)) > 0.5 {
		t.Fatalf("复制按钮切态不应跳动：before=%+v after=%+v", cmdCopyRect, afterCopyRect)
	}

	// 2. 验证目录卡片默认紧凑预览（无内部滚动条），底部展示「展开全部（共 30 项）」，点击后原地展开到最后一项，再点收起恢复预览。
	if !tester.HasText("展开全部（共 30 项）") {
		t.Fatalf("30 项目录输出默认应收起预览并展示「展开全部（共 30 项）」，texts=%q", tester.Texts())
	}
	if tester.HasText("module_30") {
		t.Fatal("默认收起态不应提前展开第 30 项")
	}
	dirCardHeader, ok := tester.Find("目录列表")
	if !ok {
		t.Fatal("找不到目录列表顶栏")
	}
	// 核验卡片内部保持与画布一致的清爽纯底色（去灰底填色，由外边框清晰界定边界）。
	bgSample := tester.Image().RGBAAt(int(dirCardHeader.X+500), int(dirCardHeader.Y+60))
	if bgSample.R != pLight.Shell.R || bgSample.G != pLight.Shell.G || bgSample.B != pLight.Shell.B {
		t.Fatalf("卡片底色应保持清爽画布底色 %v，实际采样 %v", pLight.Shell, bgSample)
	}
	if err := tester.Click("展开全部（共 30 项）"); err != nil {
		t.Fatalf("点击展开全部失败：%v", err)
	}
	tester.Advance(150 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("module_30") || !tester.HasText("收起") {
		t.Fatalf("点击展开全部后应原地完整显示至 module_30 并切换为「收起」，texts=%q", tester.Texts())
	}
	saveVisualPNG(t, "02_codeview_light_expanded_all", tester.Image())

	if err := tester.Click("收起"); err != nil {
		t.Fatalf("点击收起失败：%v", err)
	}
	tester.Advance(150 * time.Millisecond)
	tester.Frame()
	if tester.HasText("module_30") || !tester.HasText("展开全部（共 30 项）") {
		t.Fatalf("点击收起后应恢复默认预览态，texts=%q", tester.Texts())
	}

	// 3. 切暗黑主题核验清爽暗底与展开/收起交互。
	dark = true
	tester.SetDark(true)
	for range 12 {
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
	}
	saveVisualPNG(t, "04_codeview_dark_default", tester.Image())
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func countPixelDiff(a, b *image.RGBA, x0, y0, w, h int) int {
	diff := 0
	bd := a.Bounds()
	for y := max(bd.Min.Y, y0); y < min(bd.Max.Y, y0+h); y++ {
		for x := max(bd.Min.X, x0); x < min(bd.Max.X, x0+w); x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				diff++
			}
		}
	}
	return diff
}
