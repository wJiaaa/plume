package media

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/doctext"
)

func TestSmartAttachmentPipelineLargeTextTruncateAndRestore(t *testing.T) {
	dir := t.TempDir()
	// 1. 超过 30,000 字且在 512 KiB 内的可读大文本（~100 KB / 100,000 字符）应完整抽取并标记 Truncated。
	bigPath := filepath.Join(dir, "big.log")
	line := strings.Repeat("a", 99) + "\n"
	bigContent := strings.Repeat(line, 1000) // ~100 KB, 100,000 字符
	if err := os.WriteFile(bigPath, []byte(bigContent), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &state.App{DataDir: t.TempDir()}
	att, err := LoadFileAttachment(app, bigPath)
	if err != nil {
		t.Fatalf("100KB 文本文件不应被拒收：%v", err)
	}
	if !att.Truncated || att.TotalChars != 100000 || len([]rune(att.TextBody)) != 100000 {
		t.Fatalf("大文本抽取元数据异常：truncated=%v total=%d bodyLen=%d", att.Truncated, att.TotalChars, len([]rune(att.TextBody)))
	}

	// 1b. 超过 512 KiB 的超大文本文件应零全量读取降级为 Bodiless 保留路径（不报错、不 OOM）。
	hugePath := filepath.Join(dir, "huge.log")
	if err := os.WriteFile(hugePath, []byte(strings.Repeat(line, 6200)), 0o644); err != nil {
		t.Fatal(err)
	}
	hugeAtt, err := LoadFileAttachment(app, hugePath)
	if err != nil || !hugeAtt.Bodiless || hugeAtt.SourcePath != filepath.Clean(hugePath) || hugeAtt.TextBody != "" {
		t.Fatalf("超大文本应零正文降级 Bodiless：att=%+v err=%v", hugeAtt, err)
	}

	// 2. 首次发送 >30,000 字有路径附件：带开头 4000 字预览 + 磁盘路径指引。
	outText, _ := ComposeOutgoingPayloadWithQuotes("请分析日志", nil, []pane.PendingAttachment{att})
	if !strings.Contains(outText, "only the first ") || !strings.Contains(outText, bigPath) || !strings.Contains(outText, "请分析日志") {
		t.Fatalf("超长有路径附件应智能截断并附带路径指引：%q", outText[:min(len(outText), 300)])
	}

	// 3. 撤回还原：剥离附件块还原纯正文「请分析日志」，附件区完整保留 big.log 且不把 4k 预览回填为 TextBody。
	refs := state.ExtractFileAttachmentRefs([]pane.PendingAttachment{att})
	msg := &statetranscript.ChatMessage{Mine: true, Text: outText, FileRefs: refs}
	draft, restored := RestoreAttachmentsFromMessage(app, msg)
	if draft != "请分析日志" {
		t.Fatalf("撤回还原正文应剥离附件块，got=%q", draft)
	}
	if len(restored) != 1 || restored[0].SourcePath != bigPath || !restored[0].Truncated || restored[0].TextBody != "" {
		t.Fatalf("超长附件撤回还原后应留路径并清空 TextBody，got=%+v", restored)
	}

	// 4. 撤回后再次发送：只带路径指引，不把旧预览当全文发送。
	resent, _ := ComposeOutgoingPayloadWithQuotes(draft, nil, restored)
	if !strings.Contains(resent, "[Attached file: big.log") || strings.Contains(resent, "```text") {
		t.Fatalf("撤回再发超长附件应只带路径提示，got=%q", resent)
	}
}

func TestAttachmentFolderBinaryScanPDFAndPathlessMax(t *testing.T) {
	dir := t.TempDir()
	app := &state.App{DataDir: t.TempDir()}

	// 文件夹附件不再拒收。
	subDir := filepath.Join(dir, "docs")
	_ = os.MkdirAll(subDir, 0o755)
	dirAtt, err := LoadFileAttachment(app, subDir)
	if err != nil || !dirAtt.IsFolder || dirAtt.Kind != kit.AttachmentKindFolder {
		t.Fatalf("文件夹附件应正常加载：att=%+v err=%v", dirAtt, err)
	}
	outFolder, _ := ComposeOutgoingPayloadWithQuotes("看下目录", nil, []pane.PendingAttachment{dirAtt})
	if !strings.Contains(outFolder, "[Attached folder: docs") {
		t.Fatalf("文件夹拼装输出异常：%q", outFolder)
	}

	// 不可抽字二进制文件保留为 Bodiless stub 不拒收。
	binPath := filepath.Join(dir, "data.bin")
	_ = os.WriteFile(binPath, []byte{0x00, 0x01, 0x02, 0xFF, 0xFE, 0x00}, 0o644)
	binAtt, err := LoadFileAttachment(app, binPath)
	if err != nil || !binAtt.Bodiless || binAtt.Kind != kit.AttachmentKindBinary {
		t.Fatalf("二进制文件应降级为 Bodiless 附件不拒收：att=%+v err=%v", binAtt, err)
	}

	// 无路径文本最多内联 12 万字。
	pathless := pane.PendingAttachment{
		Id:       "att-p",
		Name:     "pasted.txt",
		Kind:     kit.AttachmentKindText,
		TextBody: strings.Repeat("x", doctext.MaxChars+500),
	}
	outPathless, _ := ComposeOutgoingPayloadWithQuotes("", nil, []pane.PendingAttachment{pathless})
	if !strings.Contains(outPathless, "remaining 500 characters omitted") {
		t.Fatalf("无路径超 12 万字应截断至 12 万并附注省略字符数")
	}

	// 小文本附件撤回后完整还原 TextBody。
	smallPath := filepath.Join(dir, "note.md")
	_ = os.WriteFile(smallPath, []byte("hello world"), 0o644)
	smallAtt, err := LoadFileAttachment(app, smallPath)
	if err != nil || smallAtt.Truncated {
		t.Fatalf("小文本不应被标记截断：%+v err=%v", smallAtt, err)
	}
	smallOut, _ := ComposeOutgoingPayloadWithQuotes("帮我改一下", nil, []pane.PendingAttachment{smallAtt})
	smallRefs := []llm.FileAttachment{{Name: smallAtt.Name, Path: smallAtt.SourcePath, Kind: string(smallAtt.Kind)}}
	gotDraft, gotAtts := RestoreAttachmentsFromMessage(app, &statetranscript.ChatMessage{Mine: true, Text: smallOut, FileRefs: smallRefs})
	if gotDraft != "帮我改一下" || len(gotAtts) != 1 || gotAtts[0].TextBody != "hello world" {
		t.Fatalf("小文本撤回还原应恢复完整正文：draft=%q atts=%+v", gotDraft, gotAtts)
	}

	// 动态围栏（正文含 ```）+ 同名不同路径防串内容 + 前置 > 引文块兼容剥离。
	a1 := pane.PendingAttachment{Id: "a1", Name: "doc.md", Kind: kit.AttachmentKindText, SourcePath: "/dir1/doc.md", TextBody: "part1\n```go\nfmt.Println(1)\n```\nend1"}
	a2 := pane.PendingAttachment{Id: "a2", Name: "doc.md", Kind: kit.AttachmentKindText, SourcePath: "/dir2/doc.md", TextBody: "part2"}
	composed, _ := ComposeOutgoingPayloadWithQuotes("请对比两份", []pane.DraftQuote{{Text: "引文第一行\n引文第二行"}}, []pane.PendingAttachment{a1, a2})
	if !strings.Contains(composed, "````text\n") {
		t.Fatalf("含三反引号正文必须升级四反引号动态围栏：%s", composed)
	}
	refs := []llm.FileAttachment{
		{Name: "doc.md", Path: "/dir1/doc.md", Kind: "text"},
		{Name: "doc.md", Path: "/dir2/doc.md", Kind: "text"},
	}
	rDraft, rAtts := RestoreAttachmentsFromMessage(app, &statetranscript.ChatMessage{Mine: true, Text: composed, FileRefs: refs})
	if !strings.Contains(rDraft, "请对比两份") || strings.Contains(rDraft, "// 附件：") || !strings.Contains(rDraft, "> 引文第一行") {
		t.Fatalf("前置引文+附件块剥离还原异常：draft=%q", rDraft)
	}
	if len(rAtts) != 2 || rAtts[0].TextBody != a1.TextBody || rAtts[1].TextBody != a2.TextBody {
		t.Fatalf("同名不同路径附件还原串内容或截断：got=%+v", rAtts)
	}
}

func TestAttachmentPromptFormat(t *testing.T) {
	payload, _ := ComposeOutgoingPayloadWithQuotes("", nil, []pane.PendingAttachment{
		{Name: "docs", IsFolder: true, SourcePath: "/tmp/work/docs"},
		{Name: "pack.zip", Bodiless: true, MediaType: "application/zip", SourcePath: "/tmp/pack.zip"},
		{Name: "data.bin", Bodiless: true},
	})
	want := `[Attached folder: docs — folder at "/tmp/work/docs"; contents not included, read it with your tools if needed]

[Attached file: pack.zip (application/zip) (at "/tmp/pack.zip") — contents not included]

[Attached file: data.bin (application/octet-stream) — contents not included]`
	if payload != want {
		t.Fatalf("附件提示块格式异常：%q", payload)
	}
}

func TestComposeOutgoingPayloadWithInlineQuotes(t *testing.T) {
	q1 := pane.DraftQuote{Id: "q-1", Text: "临时副本中还原这两处后，阶段 1 静态门禁已全部通过。\n第二行说明", From: "assistant"}
	q2 := pane.DraftQuote{Id: "q-2", Text: "在干净的临时 worktree 中跑 make check", From: "assistant"}

	// 1. 双引文与正文混排：按原位依次展开为 Markdown 引文块，不泄露【quote:...】占位符。
	out, _ := ComposeOutgoingPayloadWithQuotes("测试 【quote:q-1】 测试完全 【quote:q-2】", []pane.DraftQuote{q1, q2}, nil)
	want := "测试\n\n> 临时副本中还原这两处后，阶段 1 静态门禁已全部通过。\n> 第二行说明\n\n测试完全\n\n> 在干净的临时 worktree 中跑 make check"
	if out != want {
		t.Fatalf("双引文原位展开不符:\ngot:\n%s\nwant:\n%s", out, want)
	}

	// 2. 仅单条引文无其余文字：展开为纯引文块。
	onlyOut, _ := ComposeOutgoingPayloadWithQuotes("【quote:q-1】", []pane.DraftQuote{q1}, nil)
	wantOnly := "> 临时副本中还原这两处后，阶段 1 静态门禁已全部通过。\n> 第二行说明"
	if onlyOut != wantOnly {
		t.Fatalf("纯引文发送展开不符:\ngot:\n%s\nwant:\n%s", onlyOut, wantOnly)
	}

	// 3. 行内引文 + 文本附件：附件围栏位于头部，剥离附件块后完整保留原位引文与附件占位符。
	att := pane.PendingAttachment{Id: "a1", Name: "main.go", Kind: kit.AttachmentKindText, TextBody: "package main"}
	mixed, _ := ComposeOutgoingPayloadWithQuotes("【quote:q-1】 请看 【main.go】", []pane.DraftQuote{q1}, []pane.PendingAttachment{att})
	stripped := kit.StripInlineAttachmentBlocks(mixed)
	if strings.Contains(stripped, "// 附件：") || strings.Contains(stripped, "quote:q-1") || !strings.Contains(stripped, "> 临时副本中还原") || !strings.Contains(stripped, "请看 【main.go】") {
		t.Fatalf("行内引文+附件剥离结果异常:\nmixed:\n%s\nstripped:\n%s", mixed, stripped)
	}
	partial, _ := ComposeOutgoingPayloadWithQuotes("【普通】 【quote:q-1】", []pane.DraftQuote{{Text: "无编号"}, q1, q2}, nil)
	if partial != "> 无编号\n\n> "+q2.Text+"\n\n【普通】\n\n"+wantOnly {
		t.Fatalf("未落位引文应按原顺序前置且保留普通方括号：%q", partial)
	}
}

func TestComposeOutgoingPayloadWithFileQuotes(t *testing.T) {
	mdQuote := pane.DraftQuote{
		Id:          "q-md",
		Text:        "第一段结论\n第二段补充",
		From:        "file",
		SourcePath:  "/ws/docs/report.md",
		SourceLabel: "docs/report.md",
	}
	codeQuote := pane.DraftQuote{
		Id:          "q-code",
		Text:        "func entropy(labels []int) float64 {\n\treturn 0\n}",
		From:        "file",
		SourcePath:  "/ws/tree.go",
		SourceLabel: "tree.go",
		StartLine:   12,
		EndLine:     14,
	}
	singleLine := pane.DraftQuote{
		Id:          "q-line",
		Text:        "const maxDepth = 8",
		From:        "file",
		SourceLabel: "config.go",
		StartLine:   7,
		EndLine:     7,
	}

	out, _ := ComposeOutgoingPayloadWithQuotes("请解释 【quote:q-md】 并优化 【quote:q-code】", []pane.DraftQuote{mdQuote, codeQuote}, nil)
	want := "请解释\n\n> `docs/report.md`\n> 第一段结论\n> 第二段补充\n\n并优化\n\n> `tree.go:12-14`\n> func entropy(labels []int) float64 {\n> \treturn 0\n> }"
	if out != want {
		t.Fatalf("文件引文原位展开不符:\ngot:\n%s\nwant:\n%s", out, want)
	}

	singleOut, _ := ComposeOutgoingPayloadWithQuotes("调整默认值", []pane.DraftQuote{singleLine}, nil)
	wantSingle := "> `config.go:7`\n> const maxDepth = 8\n\n调整默认值"
	if singleOut != wantSingle {
		t.Fatalf("单行代码引文展开不符:\ngot:\n%s\nwant:\n%s", singleOut, wantSingle)
	}
}

func TestPastedTextComposeDisplayAndRestoreRoundTrip(t *testing.T) {
	app := &state.App{DataDir: t.TempDir()}
	body1 := strings.Repeat("panic: nil pointer\n", 10) + "```go\npanic()\n```"
	body2 := strings.Repeat("字", 450)
	atts := []pane.PendingAttachment{
		{Id: "att-1", Name: "pasted-1.txt", Label: "粘贴文本 · 13 行", Kind: kit.AttachmentKindText, MediaType: "text/plain", TextBody: body1, TotalChars: len([]rune(body1))},
		{Id: "att-2", Name: "pasted-2.txt", Label: "粘贴文本 2 · 450 字", Kind: kit.AttachmentKindText, MediaType: "text/plain", TextBody: body2, TotalChars: len([]rune(body2))},
	}
	spoken := "请对比 【粘贴文本 · 13 行】 和 【粘贴文本 2 · 450 字】"
	payload, _ := ComposeOutgoingPayloadWithQuotes(spoken, nil, atts)
	display := kit.DeriveDisplayText(payload, true)
	if display != spoken {
		t.Fatalf("DisplayText 应保留行内芯片占位：got=%q want=%q", display, spoken)
	}
	refs := state.ExtractFileAttachmentRefs(atts)
	msg := &statetranscript.ChatMessage{Mine: true, Text: payload, DisplayText: display, FileRefs: refs}

	restoredDraft, restoredAtts := RestoreAttachmentsFromMessage(app, msg)
	if restoredDraft != spoken {
		t.Fatalf("撤回还原正文不符：got=%q want=%q", restoredDraft, spoken)
	}
	if len(restoredAtts) != 2 || restoredAtts[0].TextBody != body1 || restoredAtts[1].TextBody != body2 {
		t.Fatalf("撤回还原多枚粘贴块正文异常：got=%+v", restoredAtts)
	}
	if restoredAtts[0].Label != atts[0].Label || restoredAtts[1].Label != atts[1].Label {
		t.Fatalf("撤回还原粘贴块标签异常：got=%+v", restoredAtts)
	}
}
