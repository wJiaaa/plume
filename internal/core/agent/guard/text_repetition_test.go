package guard

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTextRepeatDetectorShuffledShortPhrases(t *testing.T) {
	phrases := []string{
		"好。",
		"执行。",
		"写。",
		"调用。",
		"现在。",
		"并行。",
		"三个。",
		"开始写三个文件改动。",
	}
	rng := rand.New(rand.NewSource(42))
	prefix := "这是一段完全正常的分析结论，说明了本次需要修改的三个核心模块与实现思路。\n"

	d := NewTextRepeatDetector()
	var buf strings.Builder
	buf.WriteString(prefix)
	if hit, ok := d.Feed(prefix); ok {
		t.Fatalf("正常前缀不应触发检测: %+v", hit)
	}

	var gotHit TextRepeatHit
	hitAtSeg := 0
	for i := 1; i <= 500; i++ {
		seg := phrases[rng.Intn(len(phrases))] + "\n"
		buf.WriteString(seg)
		if hit, ok := d.Feed(seg); ok {
			gotHit = hit
			hitAtSeg = i
			break
		}
	}

	if hitAtSeg == 0 {
		t.Fatal("随机排列的 8 句短语循环应触发复读检测")
	}
	if hitAtSeg != TextRepeatSegmentWindow {
		t.Fatalf("预期在第 %d 段命中，实际第 %d 段命中", TextRepeatSegmentWindow, hitAtSeg)
	}
	if gotHit.Rule != TextRepeatRuleSegments {
		t.Fatalf("预期命中规则甲(%s)，实际 %s", TextRepeatRuleSegments, gotHit.Rule)
	}
	if gotHit.StartByte != len(prefix) {
		t.Fatalf("复读起点应紧接在正常前缀之后(%d)，实际 %d", len(prefix), gotHit.StartByte)
	}
	truncated := d.Truncate(buf.String())
	if !strings.HasPrefix(truncated, prefix) {
		t.Fatalf("截断结果必须完整保留正常前缀，got=%q", truncated)
	}
	tail := strings.TrimSpace(strings.TrimPrefix(truncated, prefix))
	keptLines := strings.Split(tail, "\n")
	if len(keptLines) != TextRepeatRuleAKeepSegments {
		t.Fatalf("规则甲截断后应保留复读前 %d 段，实际 %d 段: %q", TextRepeatRuleAKeepSegments, len(keptLines), tail)
	}
}

func TestTextRepeatDetectorRotatingCodeBlocks(t *testing.T) {
	blocks := []string{
		"```\n**/*.java\n```\n",
		"```\n3\n```\n",
		"```\nCharPool\n```\n",
		"```\nc-file-service\n```\n",
	}
	d := NewTextRepeatDetector()
	hit := false
	for i := 0; i < 300; i++ {
		if _, ok := d.Feed(blocks[i%len(blocks)]); ok {
			hit = true
			break
		}
	}
	if !hit {
		t.Fatal("4 个无语言标记代码块轮流输出应命中复读检测")
	}
}

func TestTextRepeatDetectorCyclePatterns(t *testing.T) {
	var paraBuilder strings.Builder
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(&paraBuilder, "第%d段用于验证整段循环检测的中文长段落样本内容不会在内部提前形成更短的重复周期确保整体长度为三百字符左右", i)
	}
	longPara := paraBuilder.String()
	if n := utf8.RuneCountInString(longPara); n < 290 || n > 330 {
		t.Fatalf("样本段落长度应接近 300 字符，实际 %d", n)
	}

	cases := []struct {
		name      string
		prefix    string
		unit      string
		repeats   int
		wantUnit  int
		wantStart int
	}{
		{
			name:      "asterisks_stream",
			prefix:    "准备开始输出：\n",
			unit:      "* ",
			repeats:   2500,
			wantUnit:  2,
			wantStart: len("准备开始输出：\n"),
		},
		{
			name:      "newlines_only",
			prefix:    "正文结束。",
			unit:      "\n",
			repeats:   4200,
			wantUnit:  1,
			wantStart: len("正文结束。"),
		},
		{
			name:      "repeated_300_char_paragraph",
			prefix:    "下面给出完整说明：\n",
			unit:      longPara,
			repeats:   20,
			wantUnit:  utf8.RuneCountInString(longPara),
			wantStart: len("下面给出完整说明：\n"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := NewTextRepeatDetector()
			var full strings.Builder
			full.WriteString(tc.prefix)
			if hit, ok := d.Feed(tc.prefix); ok {
				t.Fatalf("前缀不应触发: %+v", hit)
			}
			var got TextRepeatHit
			ok := false
			for i := 0; i < tc.repeats; i++ {
				full.WriteString(tc.unit)
				if h, matched := d.Feed(tc.unit); matched {
					got = h
					ok = true
					break
				}
			}
			if !ok {
				t.Fatalf("场景 %s 应命中复读检测", tc.name)
			}
			if got.Rule != TextRepeatRuleCycle {
				t.Fatalf("场景 %s 预期命中规则乙，实际 %s", tc.name, got.Rule)
			}
			if got.StartByte != tc.wantStart {
				t.Fatalf("场景 %s 复读起点 got=%d want=%d", tc.name, got.StartByte, tc.wantStart)
			}
			if got.UnitRunes != tc.wantUnit {
				t.Fatalf("场景 %s 周期长度 got=%d want=%d", tc.name, got.UnitRunes, tc.wantUnit)
			}
			wantTruncated := tc.prefix + tc.unit
			if gotTruncated := d.Truncate(full.String()); gotTruncated != wantTruncated {
				t.Fatalf("场景 %s 规则乙应保留前缀与 1 个完整片段，len got=%d want=%d", tc.name, len(gotTruncated), len(wantTruncated))
			}
		})
	}
}

func TestTextRepeatDetectorNormalOutputsDoNotTrigger(t *testing.T) {
	// 1. 500 行数据各不相同的表格
	var table strings.Builder
	table.WriteString("| ID | 名称 | 指标 | 备注 |\n| --- | --- | --- | --- |\n")
	for i := 1; i <= 500; i++ {
		fmt.Fprintf(&table, "| %04d | 服务节点-%d | %d.%02dms | 区域-%d |\n", i, i, i%97, i%100, i%13)
	}

	// 2. 2000 行正常 Go 代码
	var goCode strings.Builder
	goCode.WriteString("package sample\n\nimport \"fmt\"\n\n")
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&goCode, "func HandleItem%d(v int) string {\n", i)
		fmt.Fprintf(&goCode, "\tif v < %d {\n", i)
		fmt.Fprintf(&goCode, "\t\treturn fmt.Sprintf(\"low-%d:%%d\", v)\n", i)
		goCode.WriteString("\t}\n")
		fmt.Fprintf(&goCode, "\treturn fmt.Sprintf(\"ok-%d:%%d\", v+%d)\n}\n", i, i+1)
	}

	// 3. 九九乘法表
	var mult strings.Builder
	for i := 1; i <= 9; i++ {
		for j := 1; j <= i; j++ {
			fmt.Fprintf(&mult, "%dx%d=%d ", j, i, i*j)
		}
		mult.WriteByte('\n')
	}

	// 4. 300 项每项不同的清单
	var list300 strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&list300, "- 待办事项 #%d\n", i)
	}

	// 5. 一行 500 个 ─ 的分隔线后接正文
	divider := strings.Repeat("─", 500) + "\n以上是章节分隔线，下面继续给出完整的架构设计与排查说明。\n"

	// 6. 200 行 } 和空行较多的代码
	var braces strings.Builder
	for i := 0; i < 100; i++ {
		braces.WriteString("\t}\n\n")
	}

	// 7. 连续 100 句「好。」后恢复正常
	var briefRepeat strings.Builder
	briefRepeat.WriteString(strings.Repeat("好。\n", 100))
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&briefRepeat, "恢复正常输出第 %d 句：这里解释第 %d 个模块的处理细节与边界条件。\n", i, i)
	}

	// 8. 片段长度 1025（超过规则乙上限 1024）即使重复 5 次也不应命中规则乙
	var unit1025 strings.Builder
	for i := 0; unit1025.Len() < 1025; i++ {
		fmt.Fprintf(&unit1025, "x%03d", i)
	}
	overLimitCycle := strings.Repeat(unit1025.String()[:1025], 5)

	cases := []struct {
		name string
		text string
	}{
		{"table_500_rows", table.String()},
		{"go_code_2000_lines", goCode.String()},
		{"multiplication_table", mult.String()},
		{"checklist_300_items", list300.String()},
		{"divider_500_dashes", divider},
		{"braces_and_blanks_200_lines", braces.String()},
		{"short_repeat_100_then_normal", briefRepeat.String()},
		{"cycle_unit_over_1024", overLimitCycle},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := NewTextRepeatDetector()
			if hit, ok := d.Feed(tc.text); ok {
				t.Fatalf("正常文本 %s 不应命中复读检测: %+v", tc.name, hit)
			}
		})
	}
}

func TestTextRepeatDetectorChunkInvarianceAndUTF8Splits(t *testing.T) {
	phrases := []string{"好。", "执行。", "写。", "调用。", "现在。", "并行。", "三个。", "开始写三个文件改动。"}
	var ruleAText strings.Builder
	ruleAText.WriteString("前置说明段落，包含超过二十四个字符的完整句子描述。\n")
	for i := 0; i < 450; i++ {
		ruleAText.WriteString(phrases[(i*5+3)%len(phrases)])
		ruleAText.WriteByte('\n')
	}

	var unitBuilder strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&unitBuilder, "第%02d段中文整段循环验证片段包含多字节字符与图标😀无标点", i)
	}
	ruleBText := "正常导语：\n" + strings.Repeat(unitBuilder.String(), 18) + "尾巴补充"

	inputs := []struct {
		name string
		text string
	}{
		{"rule_a_utf8", ruleAText.String()},
		{"rule_b_utf8", ruleBText},
	}

	for _, in := range inputs {
		t.Run(in.name, func(t *testing.T) {
			runWithChunkSize := func(size int) (TextRepeatHit, bool) {
				d := NewTextRepeatDetector()
				if size <= 0 {
					return d.Feed(in.text)
				}
				for off := 0; off < len(in.text); off += size {
					end := min(off+size, len(in.text))
					if hit, ok := d.Feed(in.text[off:end]); ok {
						return hit, true
					}
				}
				return d.Hit()
			}

			wholeHit, wholeOK := runWithChunkSize(0)
			if !wholeOK {
				t.Fatalf("%s 整块喂入应命中", in.name)
			}
			for _, sz := range []int{1, 7} {
				gotHit, gotOK := runWithChunkSize(sz)
				if !gotOK {
					t.Fatalf("%s 按 %d 字节喂入应命中", in.name, sz)
				}
				if gotHit != wholeHit {
					t.Fatalf("%s 按 %d 字节喂入结果与整块不一致: got=%+v want=%+v", in.name, sz, gotHit, wholeHit)
				}
				if !utf8.ValidString(in.text[:gotHit.StartByte]) || !utf8.ValidString(in.text[:gotHit.KeepEndByte]) {
					t.Fatalf("%s 截断字节边界切坏了多字节 UTF-8 字符: %+v", in.name, gotHit)
				}
			}
		})
	}
}

func TestTextRepeatDetectorThroughput20MB(t *testing.T) {
	// 构造 20 MB 互不重复的正常文本，验证 6 字节增量喂入不误报且总耗时 <= 2s。
	const targetBytes = 20 * 1024 * 1024
	var b strings.Builder
	b.Grow(targetBytes + 128)
	for i := 0; b.Len() < targetBytes; i++ {
		fmt.Fprintf(&b, "日志条目 #%08d：当前处理任务批次与唯一签名值 %08x-%08x 完成。\n", i, i*2654435761, i^0x5a5a5a5a)
	}
	payload := b.String()[:targetBytes]

	d := NewTextRepeatDetector()
	start := time.Now()
	for off := 0; off < len(payload); off += 6 {
		end := min(off+6, len(payload))
		if hit, ok := d.Feed(payload[off:end]); ok {
			t.Fatalf("20MB 正常日志文本不应误报复读: %+v (at byte %d)", hit, off)
		}
	}
	elapsed := time.Since(start)
	t.Logf("20MB (6B/chunk) 扫描耗时: %v (race=%v)", elapsed, raceDetectorEnabled)
	if !raceDetectorEnabled && elapsed > 2*time.Second {
		t.Fatalf("20MB 正文扫描耗时 %v 超过 2s 上限", elapsed)
	}
}

func TestTextRepeatDetectorShortPrefixesPreserved(t *testing.T) {
	phrases := []string{
		"好。",
		"执行。",
		"写。",
		"调用。",
		"现在。",
		"并行。",
		"三个。",
		"开始写三个文件改动。",
	}
	cases := []struct {
		name   string
		prefix string
	}{
		{
			name:   "six_short_sentences",
			prefix: "我先看一下代码。发现三处问题。第一处在登录页。第二处在设置页。第三处在导出。下面开始改。\n",
		},
		{
			name: "ten_short_code_lines",
			prefix: "func run() {\n" +
				"\ta := 1\n" +
				"\tb := 2\n" +
				"\tc := a + b\n" +
				"\td := c * 2\n" +
				"\te := d - 1\n" +
				"\tf := e + 3\n" +
				"\tlog(f)\n" +
				"\tsave(f)\n" +
				"}\n",
		},
		{
			name: "five_short_list_items",
			prefix: "- 检查登录入口\n" +
				"- 核对超时设置\n" +
				"- 补齐导出字段\n" +
				"- 更新单测断言\n" +
				"- 输出验证结论\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rng := rand.New(rand.NewSource(99))
			var repeatSegs []string
			var full strings.Builder
			full.WriteString(tc.prefix)
			for range 450 {
				seg := phrases[rng.Intn(len(phrases))]
				repeatSegs = append(repeatSegs, seg)
				full.WriteString(seg)
				full.WriteByte('\n')
			}
			input := full.String()
			// 复读前 3 段：第 3 段句末标点「。」被 finishSegment 作为 runeEnd（不含其后的换行）。
			wantTail := repeatSegs[0] + "\n" + repeatSegs[1] + "\n" + repeatSegs[2]
			wantTruncated := tc.prefix + wantTail

			feedWithChunk := func(chunkSize int) (TextRepeatHit, string) {
				d := NewTextRepeatDetector()
				if chunkSize <= 0 {
					hit, ok := d.Feed(input)
					if !ok {
						t.Fatalf("整块喂入未命中复读")
					}
					return hit, d.Truncate(input)
				}
				for off := 0; off < len(input); off += chunkSize {
					end := min(off+chunkSize, len(input))
					if hit, ok := d.Feed(input[off:end]); ok {
						return hit, d.Truncate(input)
					}
				}
				t.Fatalf("按 %d 字节喂入未命中复读", chunkSize)
				return TextRepeatHit{}, ""
			}

			wholeHit, wholeTrunc := feedWithChunk(0)
			if wholeHit.Rule != TextRepeatRuleSegments {
				t.Fatalf("预期命中规则甲，实际 %s", wholeHit.Rule)
			}
			if wholeHit.StartByte != len(tc.prefix) {
				t.Fatalf("复读起点应位于短前缀之后(%d)，实际 %d（起点后文本=%q）",
					len(tc.prefix), wholeHit.StartByte, input[wholeHit.StartByte:min(len(input), wholeHit.StartByte+40)])
			}
			if wholeTrunc != wantTruncated {
				t.Fatalf("截断结果应逐字节保留前缀并恰留 3 段复读：\ngot =%q\nwant=%q", wholeTrunc, wantTruncated)
			}

			for _, sz := range []int{1, 7} {
				hit, trunc := feedWithChunk(sz)
				if hit != wholeHit || trunc != wholeTrunc {
					t.Fatalf("按 %d 字节喂入结果与整块不一致：got=(%+v, %q) want=(%+v, %q)",
						sz, hit, trunc, wholeHit, wholeTrunc)
				}
			}
		})
	}
}

func TestTextRepeatDetectorRuleARareNoiseAndUnclosedCodeFence(t *testing.T) {
	t.Run("rare_noise_at_60_and_150_keeps_first_repeat_start", func(t *testing.T) {
		phrases := []string{
			"好。",
			"执行。",
			"写。",
			"调用。",
			"现在。",
			"并行。",
			"三个。",
			"开始写三个文件改动。",
		}
		rng := rand.New(rand.NewSource(42))
		var segs []string
		var full strings.Builder
		for i := 1; i <= 450; i++ {
			var seg string
			switch i {
			case 60:
				seg = "偶发插句甲。"
			case 150:
				seg = "偶发插句乙。"
			default:
				seg = phrases[rng.Intn(len(phrases))]
			}
			segs = append(segs, seg)
			full.WriteString(seg)
			full.WriteByte('\n')
		}
		input := full.String()
		wantTruncated := segs[0] + "\n" + segs[1] + "\n" + segs[2]

		run := func(chunkSize int) (TextRepeatHit, string) {
			d := NewTextRepeatDetector()
			if chunkSize <= 0 {
				hit, ok := d.Feed(input)
				if !ok {
					t.Fatal("整块喂入未命中复读")
				}
				return hit, d.Truncate(input)
			}
			for off := 0; off < len(input); off += chunkSize {
				end := min(off+chunkSize, len(input))
				if hit, ok := d.Feed(input[off:end]); ok {
					return hit, d.Truncate(input)
				}
			}
			t.Fatalf("按 %d 字节喂入未命中复读", chunkSize)
			return TextRepeatHit{}, ""
		}

		wholeHit, wholeTrunc := run(0)
		if wholeHit.Rule != TextRepeatRuleSegments {
			t.Fatalf("预期命中规则甲，实际 %s", wholeHit.Rule)
		}
		if wholeHit.StartByte != 0 {
			t.Fatalf("第 60/150 段夹少见短语时起点仍应在第 1 段复读(0)，实际 StartByte=%d", wholeHit.StartByte)
		}
		if wholeTrunc != wantTruncated {
			t.Fatalf("截短正文应只留前 3 段复读：\ngot =%q\nwant=%q", wholeTrunc, wantTruncated)
		}
		for _, sz := range []int{1, 7} {
			hit, trunc := run(sz)
			if hit != wholeHit || trunc != wholeTrunc {
				t.Fatalf("按 %d 字节喂入与整块不一致：got=(%+v,%q) want=(%+v,%q)", sz, hit, trunc, wholeHit, wholeTrunc)
			}
		}
	})

	t.Run("unclosed_code_fence_closed_and_closed_or_plain_unchanged", func(t *testing.T) {
		cmds := []string{"echo ok", "ls -la", "pwd", "whoami", "date", "id"}
		rng := rand.New(rand.NewSource(11))
		prefix := "先用命令核对环境状态：\n```bash\n"
		var b strings.Builder
		b.WriteString(prefix)
		var firstThree []string
		for i := 0; i < 450; i++ {
			cmd := cmds[rng.Intn(len(cmds))]
			if i < 3 {
				firstThree = append(firstThree, cmd)
			}
			b.WriteString(cmd)
			b.WriteByte('\n')
		}
		d := NewTextRepeatDetector()
		hit, ok := d.Feed(b.String())
		if !ok || hit.Rule != TextRepeatRuleSegments {
			t.Fatalf("代码围栏内短命令复读应命中规则甲，got=(%+v, %v)", hit, ok)
		}
		got := d.Truncate(b.String())
		if !strings.HasSuffix(got, "\n```") && !strings.HasSuffix(got, "```") {
			t.Fatalf("未闭合代码围栏截短后应补齐 ```，got=%q", got)
		}
		if strings.Count(got, "```") != 2 {
			t.Fatalf("截短后围栏应成对出现 2 次，got count=%d text=%q", strings.Count(got, "```"), got)
		}
		want := prefix + firstThree[0] + "\n" + firstThree[1] + "\n" + firstThree[2] + "\n```"
		if got != want {
			t.Fatalf("带未闭合代码围栏的截短正文不符：\ngot =%q\nwant=%q", got, want)
		}

		// 已闭合围栏之后进入复读：截短结果不应额外追加多余的 ```。
		closedPrefix := "已完成的脚本示例：\n```bash\necho done\n```\n"
		var bClosed strings.Builder
		bClosed.WriteString(closedPrefix)
		rng2 := rand.New(rand.NewSource(13))
		var closedFirstThree []string
		for i := 0; i < 450; i++ {
			cmd := cmds[rng2.Intn(len(cmds))]
			if i < 3 {
				closedFirstThree = append(closedFirstThree, cmd)
			}
			bClosed.WriteString(cmd)
			bClosed.WriteByte('\n')
		}
		dClosed := NewTextRepeatDetector()
		if _, ok := dClosed.Feed(bClosed.String()); !ok {
			t.Fatal("已闭合围栏后的复读应命中")
		}
		gotClosed := dClosed.Truncate(bClosed.String())
		wantClosed := closedPrefix + closedFirstThree[0] + "\n" + closedFirstThree[1] + "\n" + closedFirstThree[2] + "\n"
		if gotClosed != wantClosed {
			t.Fatalf("已闭合围栏截短后不应改动围栏：\ngot =%q\nwant=%q", gotClosed, wantClosed)
		}
	})
}
