package markdown

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown/syntax"
	"plume/internal/ui/engines/markdown/tail"
)

func llm(b *testing.B) string {
	data, err := os.ReadFile("testdata/llm.md")
	if err != nil {
		b.Fatal(err)
	}
	return string(data)
}

var benchScroller = style.Of(style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Scroll))

// BenchmarkViewSteady 测量 50 KB 静态完整回复在 800x1000 视口中无变更稳态帧耗时。
func BenchmarkViewSteady(b *testing.B) {
	src := llm(b)
	tt := ui.NewTester(func() {
		ui.Column().Style(benchScroller).Children(func() { View(src, nil) })
	}, 800, 1000)
	b.ReportAllocs()
	for b.Loop() {
		tt.Frame()
	}
}

// BenchmarkViewStream 测量 50 KB 回复按每帧追加 16 字节流式增长时的单帧耗时。
func BenchmarkViewStream(b *testing.B) {
	src := llm(b)
	o := &Options{Reveal: &Reveal{Unit: AtOnce}}
	text := ui.NewSignal(src[:16])
	n := 16
	tt := ui.NewTester(func() {
		ui.Column().Style(benchScroller).Children(func() { Stream(text, false, o) })
	}, 800, 1000)
	b.ReportAllocs()
	for b.Loop() {
		n += 16
		if n > len(src) {
			n = 16
		}
		text.Set(src[:n])
		tt.Frame()
	}
}

func makeStreamingTableReply(tableRows, trailingParas int) string {
	var b strings.Builder
	b.WriteString("## Performance Summary\n\n")
	b.WriteString("| Module | Metric | Baseline | Notes |\n")
	b.WriteString("| :--- | ---: | ---: | :--- |\n")
	for i := range tableRows {
		fmt.Fprintf(&b, "| module-%02d | latency_ms | %d.5 | steady path entry with **bold** and `code_token_%d` |\n", i, 10+i, i)
	}
	b.WriteString("\n")
	for i := range trailingParas {
		fmt.Fprintf(&b, "Paragraph %d explains the streaming pipeline behavior with inline `identifier_%d` and **emphasized text** across multiple clauses to emulate a realistic long assistant answer.\n\n", i, i)
	}
	return b.String()
}

// BenchmarkViewStreamWithTableHook 测量流式长回复（含表格自定义块钩子、CompleteTail 与 BlurIn 特效）单帧开销与表格重建次数。
func BenchmarkViewStreamWithTableHook(b *testing.B) {
	src := makeStreamingTableReply(24, 18)
	tableStart := strings.Index(src, "\n\nParagraph 0")
	if tableStart <= 0 {
		b.Fatal("missing table boundary")
	}
	tableRebuilds := 0
	cfg := syntax.DefaultStreamTextConfig()
	o := &Options{
		BlockKinds: BlockKindMask(parser.Table),
		Block: func(d *parser.Document, i int) bool {
			if d.Block(i).Kind != parser.Table {
				return false
			}
			tableRebuilds++
			tb := d.Block(i)
			ui.Column().Children(func() {
				for r := i + 1; r < tb.Next; r = d.Block(r).Next {
					rb := d.Block(r)
					ui.Row().Children(func() {
						for cell := r + 1; cell < rb.Next; cell = d.Block(cell).Next {
							spec := TableCellSpec{Cell: cell, Header: rb.Header, Align: style.Start, Wrap: true}
							_ = MeasureCell(spec)
							RenderCell(spec)
						}
					})
				}
			})
			return true
		},
		Reveal: &Reveal{
			Unit:         ByCharacter,
			Fade:         400 * time.Millisecond,
			Phrase:       32 * time.Millisecond,
			Rush:         120 * time.Millisecond,
			Direct:       true,
			CompleteTail: true,
			StreamEffect: func() syntax.StreamTextConfig { return cfg },
		},
	}
	n := tableStart + 64
	text := ui.NewSignal(src[:n])
	done := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		ui.Column().Style(benchScroller).Children(func() {
			StreamFrom(text, done, tableStart, o)
		})
	}, 800, 1000)
	tt.Frame()
	tableRebuilds = 0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		n += 24
		if n > len(src) {
			n = tableStart + 64
		}
		text.Set(src[:n])
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	b.ReportMetric(float64(tableRebuilds)/float64(b.N), "table-rebuilds/op")
}

// BenchmarkCompleteStreamTailLongReply 测量 20 KB 流式回复单帧尾语法修整的 CPU 与内存分配。
func BenchmarkCompleteStreamTailLongReply(b *testing.B) {
	src := makeStreamingTableReply(30, 60) + "Final paragraph currently streaming **unclosed bold phrase"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = tail.CompleteStreamTail(src)
	}
}
