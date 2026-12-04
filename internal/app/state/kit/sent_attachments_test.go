package kit

import (
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func TestUserSpokenTextAndStripCompatibility(t *testing.T) {
	// 1. 优先返回已存 DisplayText。
	if got := UserSpokenText("[Attached folder: 文件 — folder at \"/a\"; contents not included, read it with your tools if needed]\n\n【文件】看下这个目录", "【文件】看下这个目录"); got != "【文件】看下这个目录" {
		t.Fatalf("应优先返回 DisplayText，got=%q", got)
	}

	// 2. 老消息缺失 DisplayText 时自动剥离 MyGo 文件夹 stub 与动态围栏。
	rawFolder := FormatAttachmentFolderPrompt("文件", "/Users/demo/文件") + "\n\n【文件】看下这个目录"
	if got := UserSpokenText(rawFolder, ""); got != "【文件】看下这个目录" {
		t.Fatalf("无 DisplayText 时应剥离文件夹提示头，got=%q", got)
	}

	// 3. 仅发送未落位文件夹且无正文时不得回退泄出原始提示块。
	onlyFolder := FormatAttachmentFolderPrompt("文件", "/Users/demo/文件")
	if got := UserSpokenText(onlyFolder, ""); got != "" {
		t.Fatalf("纯附件无正文应剥离为空串，got=%q", got)
	}

	// 4. 保留前置引文块并剥离其后的附件块。
	withQuote := "> 引用一行\n\n" + FormatAttachmentBodilessStub("pack.zip", "application/zip", "/tmp/pack.zip") + "\n\n【pack.zip】解压看看"
	if got := UserSpokenText(withQuote, ""); got != "> 引用一行\n\n【pack.zip】解压看看" {
		t.Fatalf("带前置引文时应保留引文并剥离附件块，got=%q", got)
	}

	// 5. 兼容旧版 Electron 历史记录中的英文附件块。
	electronRaw := "### Attachment 1 of 2, text: spec.md (at \"/tmp/spec.md\")\n```\nhello\n```\n[only the first 5 of 99 characters are included above]\n\n[Attachment 2 of 2, folder: docs — folder at \"/tmp/docs\"; contents not included, read it with your tools if needed]\n\n对比 【spec.md】 和 【docs】"
	if got := UserSpokenText(electronRaw, ""); got != "对比 【spec.md】 和 【docs】" {
		t.Fatalf("旧版 Electron 附件块剥离异常，got=%q", got)
	}

	// 6. 普通用户标题绝不被误剥离。
	normal := "### 需求说明\n请实现这个功能"
	if got := UserSpokenText(normal, ""); got != normal {
		t.Fatalf("普通 Markdown 标题不应被剥离，got=%q", got)
	}
}

func TestResolveSentAttachmentsAndSplitUserBubbleText(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	images := []llm.Content{
		{Type: "image", Name: "image.png", Path: "hash1.png", MediaType: "image/png", Label: "图片 1", SourcePath: "/tmp/shot.png"},
		{Type: "image", Name: "DSC_001.JPG", Path: "hash2.jpg", MediaType: "image/jpeg"},
	}
	refs := []llm.FileAttachment{
		{Name: "文件", Label: "文件", Path: "/Users/demo/文件", Kind: "folder"},
		{Name: "notes.md", Path: "/a/notes.md", Kind: "text"},
		{Name: "notes.md", Path: "/b/notes.md", Kind: "text"},
		{Name: "bundle.zip", Path: "/tmp/bundle.zip", Kind: "archive", Bodiless: true},
	}

	// 切到英文界面时，已持久化 Label="图片 1" 的图片仍保持原占位名，不与历史正文失配。
	filesEn := ResolveSentAttachments(images, refs, "", en)
	if len(filesEn) != 6 {
		t.Fatalf("期望 6 份附件，实际 %d", len(filesEn))
	}
	if filesEn[0].Label != "图片 1" || filesEn[0].Path != "/tmp/shot.png" || filesEn[0].ImageIndex != 0 {
		t.Fatalf("首张图片持久化标签或路径异常: %+v", filesEn[0])
	}
	if filesEn[1].Label != "Image 2" || filesEn[1].ImageIndex != 1 {
		t.Fatalf("未存 Label 的第 2 张图应按同门类自动编号为 Image 2: %+v", filesEn[1])
	}
	if filesEn[2].IsFolder != true || filesEn[2].Bodiless {
		t.Fatalf("文件夹附件不应标记为 Bodiless: %+v", filesEn[2])
	}
	if !filesEn[5].Bodiless {
		t.Fatalf("zip 附件应保持 Bodiless=true: %+v", filesEn[5])
	}

	// 切分含普通中文【重要】、重复同名文件与文件夹的正文。
	filesZh := ResolveSentAttachments(images, refs, "", zh)
	segs, hasChips := SplitUserBubbleText("【重要】请看【文件】和【图片 1】再对比【notes.md】与【notes.md】", filesZh)
	if !hasChips {
		t.Fatal("命中附件占位符应返回 hasChips=true")
	}
	var gotLabels, gotPaths []string
	var plainParts []string
	for _, seg := range segs {
		if seg.File != nil {
			gotLabels = append(gotLabels, seg.File.Label)
			gotPaths = append(gotPaths, seg.File.Path)
		} else {
			plainParts = append(plainParts, seg.Text)
		}
	}
	if len(gotLabels) != 4 || gotLabels[0] != "文件" || gotLabels[1] != "图片 1" || gotLabels[2] != "notes.md" || gotLabels[3] != "notes.md" {
		t.Fatalf("芯片匹配顺序异常: labels=%v", gotLabels)
	}
	if gotPaths[2] != "/a/notes.md" || gotPaths[3] != "/b/notes.md" {
		t.Fatalf("同名不同路径文件应按出现顺序一对一配对: paths=%v", gotPaths)
	}
	if plainParts[0] != "【重要】请看" {
		t.Fatalf("未命中的普通中文方括号应保留为纯文本，got=%q", plainParts[0])
	}

	// 未命中任何附件时返回 hasChips=false 以便走 Markdown 渲染。
	if _, ok := SplitUserBubbleText("# 标题\n这是【普通括号】", filesZh); ok {
		t.Fatal("未命中任何附件占位符应返回 hasChips=false")
	}
}

func TestSentBubbleCacheHitInvalidationAndZeroAlloc(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")
	bigBody := "```text\n// 附件：big.log\n" + strings.Repeat("ERROR line payload\n", 2000) + "```\n\n【big.log】分析一下"
	refs := []llm.FileAttachment{{Name: "big.log", Label: "big.log", Path: "/tmp/big.log", Kind: "text"}}
	imgs := []llm.Content{{Type: "image", Name: "shot.png", Path: "hash.png"}}

	// 1. looksBodilessInRawText 对无标记大附件与含标记大附件均应零堆分配。
	if allocs := testing.AllocsPerRun(20, func() {
		if looksBodilessInRawText(bigBody, "big.log") {
			t.Fatal("普通大文本日志不应判定为 bodiless")
		}
	}); allocs != 0 {
		t.Fatalf("looksBodilessInRawText 应零分配，got=%.1f", allocs)
	}
	bodilessBig := FormatAttachmentBodilessStub("pack.zip", "application/zip", "/tmp/pack.zip") + "\n\n" + bigBody
	if allocs := testing.AllocsPerRun(20, func() {
		if !looksBodilessInRawText(bodilessBig, "pack.zip") {
			t.Fatal("含 contents not included 标记的附件应命中")
		}
	}); allocs != 0 {
		t.Fatalf("含 bodiless 标记扫描也应零分配，got=%.1f", allocs)
	}

	// 2. SentBubbleCache 首次解析大附件老消息（缺失 DisplayText），稳态重入 0 分配，变更输入/语言立刻失效刷新。
	var cache SentBubbleCache
	cache.Ensure(bigBody, "", imgs, refs, "zh-Hans", zh)
	if cache.Spoken != "【big.log】分析一下" || !cache.HasChips || len(cache.Files) != 2 || cache.Files[0].Label != "图片 1" {
		t.Fatalf("首次缓存解析异常: spoken=%q hasChips=%v files=%+v", cache.Spoken, cache.HasChips, cache.Files)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		cache.Ensure(bigBody, "", imgs, refs, "zh-Hans", zh)
	}); allocs != 0 {
		t.Fatalf("SentBubbleCache 命中时应零分配，got=%.1f", allocs)
	}

	// 切换语言后未持久化 Label 的图片标签应随之刷新。
	cache.Ensure(bigBody, "", imgs, refs, "en", en)
	if cache.Files[0].Label != "Image 1" {
		t.Fatalf("切换语言后缓存未刷新，got=%+v", cache.Files[0])
	}
	// 正文变更后缓存刷新。
	cache.Ensure(bigBody, "【big.log】新问题", imgs, refs, "en", en)
	if cache.Spoken != "【big.log】新问题" {
		t.Fatalf("DisplayText 变更后缓存未刷新，got=%q", cache.Spoken)
	}
}
