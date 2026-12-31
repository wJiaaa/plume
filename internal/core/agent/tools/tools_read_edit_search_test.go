package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
)

func TestReadOutlineImageBMPLongLineAndPersistMtime(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	outside := t.TempDir()

	buildGoFile := func(funcs int, bodyLine string) string {
		var sb strings.Builder
		sb.WriteString("package demo\n\n")
		for i := 0; i < funcs; i++ {
			sb.WriteString("func fn" + string(rune('A'+(i%26))) + "() {\n")
			for k := 0; k < 8; k++ {
				sb.WriteString(bodyLine)
			}
			sb.WriteString("}\n")
		}
		return sb.String()
	}

	tc := &agent.ToolContext{
		SessionID:  "s-read-p4",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}

	// 1a. 常规 300–650 行且未超输出预算的源码应直出全文（不强制折叠大纲），支持后续整文件写回。
	medGo := filepath.Join(ws, "medium.go")
	_ = os.WriteFile(medGo, []byte(buildGoFile(40, "        x := 1\n")), 0o644)
	medOut := (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"medium.go"}`))
	if medOut.IsError || strings.Contains(medOut.Content, "结构大纲") {
		t.Fatalf("400 行未超字符预算源码应直接返回全文：%+v", medOut)
	}
	if wMed := (writeTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"medium.go","content":"package demo\n"}`)); wMed.IsError {
		t.Fatalf("完整读取 400 行源码后应允许整文件覆写：%+v", wMed)
	}

	// 1b. ≥800 行源码自动触发大纲模式（partial=true），且禁止未完整读回时直接整文件覆写。
	bigGo := filepath.Join(ws, "big.go")
	_ = os.WriteFile(bigGo, []byte(buildGoFile(90, "        x := 1\n")), 0o644)
	out := (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"big.go"}`))
	if out.IsError || !strings.Contains(out.Content, "结构大纲") || !strings.Contains(out.Content, "⋯") {
		t.Fatalf("≥800 行源码应返回结构大纲：%+v", out)
	}
	wPartial := (writeTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"big.go","content":"package demo\n"}`))
	if !wPartial.IsError || !strings.Contains(wPartial.Content, "partial") {
		t.Fatalf("仅读大纲后整文件覆写应报 partial 错：%+v", wPartial)
	}

	// 1c. ≥300 行但正文已超单次输出字符预算（>35.4KB）的稠密源码同样触发结构大纲。
	denseGo := filepath.Join(ws, "dense.go")
	denseBody := "        value := \"" + strings.Repeat("d", 110) + "\"\n"
	_ = os.WriteFile(denseGo, []byte(buildGoFile(35, denseBody)), 0o644)
	denseOut := (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"dense.go"}`))
	if denseOut.IsError || !strings.Contains(denseOut.Content, "结构大纲") {
		t.Fatalf("≥300 行且超字符预算的稠密源码应返回结构大纲：%+v", denseOut)
	}

	// 2. BMP 返回「不支持的图片格式」友好提示；PNG 返回多模态 Images。
	_ = os.WriteFile(filepath.Join(ws, "pic.bmp"), []byte("BMxxxx"), 0o644)
	bmpOut := (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"pic.bmp"}`))
	if !bmpOut.IsError || !strings.Contains(bmpOut.Content, "不支持的图片") {
		t.Fatalf("BMP 读取应提示不支持的图片格式：%+v", bmpOut)
	}
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	_ = png.Encode(&pngBuf, img)
	_ = os.WriteFile(filepath.Join(ws, "pic.png"), pngBuf.Bytes(), 0o644)
	pngOut := (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"pic.png"}`))
	if pngOut.IsError || len(pngOut.Images) != 1 || pngOut.Images[0].MediaType != "image/png" {
		t.Fatalf("PNG 读取应返回多模态图片块：%+v", pngOut)
	}
	if pngOut.Images[0].Path == "" || pngOut.Images[0].Data != "" {
		t.Fatalf("有 DataDir 时 read 读图应落盘 <DataDir>/media/blobs/ 返回对象 ID 而非塞内联 base64：%+v", pngOut.Images[0])
	}
	if _, err := os.Stat(filepath.Join(dataDir, "media", "blobs", pngOut.Images[0].Path)); err != nil {
		t.Fatalf("read 落盘图片文件应存在于 media/blobs/：err=%v path=%q", err, pngOut.Images[0].Path)
	}

	// 3. 长行 >2000 字窗口与 char_offset/char_limit。
	longLine := strings.Repeat("A", 2500) + "TARGET_MARKER" + strings.Repeat("B", 500)
	_ = os.WriteFile(filepath.Join(ws, "min.js"), []byte(longLine), 0o644)
	llOut := (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"min.js","char_offset":2490,"char_limit":100}`))
	if llOut.IsError || !strings.Contains(llOut.Content, "TARGET_MARKER") || !strings.Contains(llOut.Content, "char_offset=") {
		t.Fatalf("长行窗口切片异常：%+v", llOut)
	}

	// 4. 外置附件 AllowedPaths 免审（即使在 PermissionAsk 档）。
	extSecretLike := filepath.Join(outside, "attached.txt")
	_ = os.WriteFile(extSecretLike, []byte("from user drag"), 0o644)
	tcAsk := &agent.ToolContext{
		SessionID:  "s-read-p4",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir, AllowedPaths: []string{extSecretLike}},
		Permission: agent.PermissionAsk,
	}
	if extOut := (readTool{}).Execute(context.Background(), tcAsk, json.RawMessage(`{"path":`+jsonQuote(extSecretLike)+`}`)); extOut.IsError || !strings.Contains(extOut.Content, "from user drag") {
		t.Fatalf("AllowedPaths 外置附件在 ask 档应免审放行：%+v", extOut)
	}

	// 5. 会话已读 mtime 跨重启持久化 + 读后被改报错。
	note := filepath.Join(ws, "note.txt")
	_ = os.WriteFile(note, []byte("v1\n"), 0o644)
	if r := (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"note.txt"}`)); r.IsError {
		t.Fatal(r.Content)
	}
	ResetReadStateForTest() // 模拟重启清空内存
	if w := (writeTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"note.txt","content":"v2\n"}`)); w.IsError {
		t.Fatalf("跨重启恢复已读记录后应允许覆写：%+v", w)
	}
	// 外部修改文件后再写应报「已被外部修改」（C 类保留：确保真实文件系统 mtime 递增）。
	time.Sleep(15 * time.Millisecond)
	_ = os.WriteFile(note, []byte("external-edit-longer\n"), 0o644)
	if w2 := (writeTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"note.txt","content":"v3\n"}`)); !w2.IsError || !strings.Contains(w2.Content, "外部修改") {
		t.Fatalf("读后外部修改再覆写应报错：%+v", w2)
	}
}

func TestFuzzyEditAndBOMCRLFPreservation(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	target := filepath.Join(ws, "sample.txt")
	orig := append([]byte{0xEF, 0xBB, 0xBF}, []byte("func Demo() {\r\n\tmsg := \u201Chello\u201D\r\n\tfmt.Println(msg)\r\n}\r\n")...)
	_ = os.WriteFile(target, orig, 0o644)

	tc := &agent.ToolContext{
		SessionID:  "s-edit-p4",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}
	// 未读直接 edit 必须报错。
	if unRead := (editTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"sample.txt","old_string":"Demo","new_string":"Demo2"}`)); !unRead.IsError || !strings.Contains(unRead.Content, "read") {
		t.Fatalf("未先 read 直接 edit 应报错：%+v", unRead)
	}
	_ = (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"sample.txt"}`))

	// 1. 弯直引号容错匹配 + BOM/CRLF 保真。
	e1 := (editTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"sample.txt","old_string":"msg := \"hello\"","new_string":"msg := \"world\""}`))
	if e1.IsError {
		t.Fatalf("引号容错编辑失败：%s", e1.Content)
	}
	afterRaw, _ := os.ReadFile(target)
	if !bytes.HasPrefix(afterRaw, []byte{0xEF, 0xBB, 0xBF}) || !bytes.Contains(afterRaw, []byte("\r\n")) {
		t.Fatalf("编辑后应保留 UTF-8 BOM 与 CRLF 行尾：%q", afterRaw)
	}

	// 2. 行号前缀剥离 + 缩进容错匹配。
	e2 := (editTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"sample.txt","old_string":"   3→    fmt.Println(msg)","new_string":"   3→    fmt.Print(msg)"}`))
	if e2.IsError || !strings.Contains(e2.Content, "fmt.Print(msg)") {
		t.Fatalf("行号剥离/缩进容错编辑失败：%+v", e2)
	}
}

func TestLSGlobGrepUpgrades(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	sub := filepath.Join(ws, "src")
	_ = os.MkdirAll(sub, 0o755)
	_ = os.WriteFile(filepath.Join(sub, "a.go"), []byte("package src\n// NEEDLE_ONE\n"), 0o644)
	_ = os.WriteFile(filepath.Join(sub, "b.ts"), []byte("export const x = 1;\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, ".hidden"), []byte("secret"), 0o644)
	if runtime.GOOS != "windows" {
		_ = os.Symlink(sub, filepath.Join(ws, "src-link"))
	}

	tc := &agent.ToolContext{
		SessionID:  "s-search-p4",
		Scope:      workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}

	// ls 默认隐藏 dotfiles，识别目录软链带 /，传 all=true 显示隐藏文件。
	ls1 := (lsTool{}).Execute(context.Background(), tc, json.RawMessage(`{}`))
	if ls1.IsError || strings.Contains(ls1.Content, ".hidden") {
		t.Fatalf("ls 默认应隐藏 .hidden：%+v", ls1)
	}
	if runtime.GOOS != "windows" && !strings.Contains(ls1.Content, "src-link/") {
		t.Fatalf("ls 应对指向目录的软链追加 /：%+v", ls1)
	}
	lsAll := (lsTool{}).Execute(context.Background(), tc, json.RawMessage(`{"all":true}`))
	if !strings.Contains(lsAll.Content, ".hidden") {
		t.Fatalf("ls all=true 应显示 .hidden：%+v", lsAll)
	}

	// glob 支持 ./ 剥离、{go,ts} 花括号、返回相对 cwd 路径（即使指定 path:"src"）、不存在目录精准报错。
	g1 := (globTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"./*.{go,ts}","path":"src"}`))
	if g1.IsError || !strings.Contains(g1.Content, "src/") || !strings.Contains(g1.Content, "a.go") || !strings.Contains(g1.Content, "b.ts") {
		t.Fatalf("glob 相对 cwd 输出与花括号匹配异常：%+v", g1)
	}
	gMissing := (globTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"*.go","path":"no-such-dir"}`))
	if !gMissing.IsError {
		t.Fatalf("glob 不存在目录应精准报错：%+v", gMissing)
	}

	// grep 坏正则自动降级原文、files_only、同行多命中窗口与统一相对 cwd。
	_ = os.WriteFile(filepath.Join(sub, "literal.txt"), []byte("find [unclosed regex here\n"), 0o644)
	grLit := (grepTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"[unclosed","path":"src"}`))
	if grLit.IsError || !strings.Contains(grLit.Content, "src/literal.txt:1:") {
		t.Fatalf("grep 坏正则应自动降级原文并返回相对 cwd 路径：%+v", grLit)
	}
	grFiles := (grepTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"NEEDLE_ONE","files_only":true}`))
	if grFiles.IsError || strings.TrimSpace(grFiles.Content) != "src/a.go" {
		t.Fatalf("grep files_only 应仅输出路径：%+v", grFiles)
	}
	longBuf := strings.Repeat("x", 1500) + "HIT_1" + strings.Repeat("y", 1000) + "HIT_2" + strings.Repeat("z", 1000)
	_ = os.WriteFile(filepath.Join(sub, "one_line.min.js"), []byte(longBuf), 0o644)
	grWin := (grepTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"HIT_","path":"src/one_line.min.js"}`))
	if grWin.IsError || !strings.Contains(grWin.Content, "HIT_1") || !strings.Contains(grWin.Content, "HIT_2") || !strings.Contains(grWin.Content, "char_offset=") {
		t.Fatalf("grep 长行多命中应输出多窗口与 char_offset：%+v", grWin)
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestFileToolsRejectVirtualMediaURI(t *testing.T) {
	ws := t.TempDir()
	tc := &agent.ToolContext{
		SessionID:  "s-media-uri",
		Scope:      workspace.Scope{CWD: ws, DataDir: t.TempDir()},
		Permission: agent.PermissionAuto,
	}
	checks := []struct {
		name string
		out  agent.ToolOutput
	}{
		{name: "ls", out: (lsTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"media://_imagegen/"}`))},
		{name: "read", out: (readTool{}).Execute(context.Background(), tc, json.RawMessage(`{"path":"media://_imagegen/sample.png"}`))},
		{name: "glob", out: (globTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"*.png","path":"media://_imagegen/"}`))},
		{name: "grep", out: (grepTool{}).Execute(context.Background(), tc, json.RawMessage(`{"pattern":"foo","path":"media://_imagegen/"}`))},
	}
	for _, chk := range checks {
		if !chk.out.IsError {
			t.Fatalf("%s 应拒绝虚拟 media:// 路径，却成功返回：%+v", chk.name, chk.out)
		}
		if !strings.Contains(chk.out.Content, "image_generate") {
			t.Fatalf("%s 拒绝 media:// 时应明确提示仅供 image_generate 使用，实际：%q", chk.name, chk.out.Content)
		}
		if strings.Contains(chk.out.Content, "media:/_") {
			t.Fatalf("%s 不得把 media:// 折叠为残缺本地路径 media:/_：%q", chk.name, chk.out.Content)
		}
	}
}

func TestBuildRipgrepCommandConfiguresProcessGroup(t *testing.T) {
	cmd := workspace.BuildRipgrepCommand(context.Background(), "rg", []string{"--version"})
	if cmd.SysProcAttr == nil {
		t.Fatal("ripgrep 子进程必须通过 platform.ConfigureProcessGroup 初始化 SysProcAttr（隐藏 Windows 控制台与进程组隔离）")
	}
	if cmd.Cancel == nil || cmd.WaitDelay <= 0 {
		t.Fatalf("ripgrep 子进程必须配置进程树 Cancel 与 WaitDelay：cancel=%v waitDelay=%v", cmd.Cancel != nil, cmd.WaitDelay)
	}
}
