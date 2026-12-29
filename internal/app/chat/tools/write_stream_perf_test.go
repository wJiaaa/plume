// write_stream_perf_test.go 验证超长流式 write 增量行数统计与轻量化参数缓存零全量解码性能。
package tools

import (
	"encoding/json"
	"fmt"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"strings"
	"testing"
	"time"

	"plume/internal/infra/locales"
)

func TestToolCallAppendPartialInputAndLightArgsAvoidContentUnmarshal(t *testing.T) {
	// 1. 验证 5000 次流式 chunk 追加精准统计 StreamedPath 与 StreamedLines，无 O(N^2) 字符串反复分配。
	tc := &statetranscript.ToolCallEntry{Id: "tc-stream-1", Name: "write", Pending: true, StartedAt: time.Now()}
	prefix := `{"path":"/tmp/report/five_million_words.md","content":"`
	tc.AppendPartialInput(prefix)
	if tc.StreamedPath != "/tmp/report/five_million_words.md" {
		t.Fatalf("应实时从前段 JSON 抽取 StreamedPath，got=%q", tc.StreamedPath)
	}
	const wantNewlines = 1200
	chunk := strings.Repeat("这是一段用于压测的报告正文内容，验证增量拼接不卡死主线程。", 2) + `\n`
	startStream := time.Now()
	for i := 0; i < wantNewlines; i++ {
		// 刻意把 `\n` 拆开在跨 chunk 边界，验证跨块转义状态机准确。
		tc.AppendPartialInput(chunk[:len(chunk)-1])
		tc.AppendPartialInput(chunk[len(chunk)-1:])
	}
	tc.AppendPartialInput(`"}`)
	if elapsed := time.Since(startStream); elapsed > 200*time.Millisecond {
		t.Fatalf("2400 次流式 AppendPartialInput 耗时过高 (%v)", elapsed)
	}
	if tc.StreamedLines != wantNewlines+1 {
		t.Fatalf("流式行数统计不准：got=%d want=%d", tc.StreamedLines, wantNewlines+1)
	}
	m := locales.In("zh-Hans")
	liveLbl := FormatToolCallLabelFor(m, tc, true, "/tmp/report")
	if wantNote := m.ToolWriteLinesNote(wantNewlines + 1); liveLbl.Note != wantNote {
		t.Fatalf("进行态 write 标签应复用 O(1) StreamedLines：got=%q want=%q", liveLbl.Note, wantNote)
	}

	// 2. 模拟 24 个各 25KB 正文的 write 调用在同一工具组中高频重绘（对齐实测 24*25KB CPU 诊断现场）。
	bigBody := strings.Repeat("报告章节数据行\n", 1400) // ~30 KB
	calls := make([]*statetranscript.ToolCallEntry, 24)
	for i := range calls {
		raw, err := json.Marshal(map[string]any{
			"path":    fmt.Sprintf("/tmp/report/chapter_%02d.md", i+1),
			"content": bigBody,
		})
		if err != nil {
			t.Fatal(err)
		}
		entry := &statetranscript.ToolCallEntry{Id: fmt.Sprintf("w-%d", i), Name: "write", Done: true}
		entry.SetFinalInput(raw)
		calls[i] = entry
	}

	// 验证 EnsureParsedArgs() 精准提取轻量字段且零正文拷贝，200 轮全组重绘应在毫秒级完成。
	startHot := time.Now()
	for round := 0; round < 200; round++ {
		_ = CollectGroupBrandBadges(calls, 4)
		for _, c := range calls {
			_ = ToolCallColoredBadge(c)
			lbl := FormatToolCallLabelFor(m, c, false, "/tmp/report")
			if round == 0 && !strings.Contains(lbl.plainText(), "chapter_") {
				t.Fatalf("write 标签应正确提取文件名，got=%+v", lbl)
			}
		}
	}
	if elapsed := time.Since(startHot); elapsed > 200*time.Millisecond {
		t.Fatalf("24x30KB write 工具组 200 轮热路径标签与徽章渲染过慢 (%v)，疑似反复全量解析 JSON 正文", elapsed)
	}
}
