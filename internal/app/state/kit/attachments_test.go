package kit

import (
	"strings"
	"testing"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestDetectAttachmentKindAndReadability(t *testing.T) {
	cases := []struct {
		name     string
		mime     string
		want     AttachmentKind
		readable bool
	}{
		{"photo.png", "", AttachmentKindImage, false},
		{"clip.mov", "", AttachmentKindVideo, false},
		{"bgm.mp3", "", AttachmentKindAudio, false},
		{"spec.pdf", "", AttachmentKindPDF, false},
		{"plan.docx", "", AttachmentKindWord, false},
		{"budget.xlsx", "", AttachmentKindExcel, false},
		{"metrics.csv", "", AttachmentKindExcel, true},
		{"deck.pptx", "", AttachmentKindPowerPoint, false},
		{"bundle.zip", "", AttachmentKindArchive, false},
		{"hero.psd", "", AttachmentKindDesign, false},
		{"Inter.woff2", "", AttachmentKindFont, false},
		{"app.wasm", "", AttachmentKindBinary, false},
		{"Dockerfile", "", AttachmentKindText, true},
		{"unknown", "application/pdf", AttachmentKindPDF, false},
		{"blob", "video/mp4", AttachmentKindVideo, false},
	}
	for _, tc := range cases {
		if got := DetectAttachmentKind(tc.name, tc.mime); got != tc.want {
			t.Errorf("DetectAttachmentKind(%q, %q) = %q, want %q", tc.name, tc.mime, got, tc.want)
		}
		if got := IsReadableAsText(tc.want, tc.name); got != tc.readable {
			t.Errorf("IsReadableAsText(%q, %q) = %v, want %v", tc.want, tc.name, got, tc.readable)
		}
	}
}

func TestLooksBinaryAndPlaceholderDisplayName(t *testing.T) {
	if LooksBinary([]byte("hello\t\n世界\r\n")) {
		t.Fatal("普通 UTF-8 文本不应判定为二进制")
	}
	if !LooksBinary([]byte{'a', 'b', 0x00, 'c'}) {
		t.Fatal("含 NUL 字节应判定为二进制")
	}
	noisy := make([]byte, 100)
	for i := range noisy {
		noisy[i] = 'a'
	}
	for i := 0; i < 8; i++ {
		noisy[i] = 0x07
	}
	if !LooksBinary(noisy) {
		t.Fatal("非法 C0 控制字符超过 5% 应判定为二进制")
	}

	zh := locales.In("zh-Hans")
	en := locales.In("en")
	// 图片无论文件名是什么都按序号命名。
	if got := AttachmentDisplayName("DSC_0042.JPG", AttachmentKindImage, 2, zh); got != "图片 2" {
		t.Fatalf("中文图片展示名异常：%q", got)
	}
	if got := AttachmentDisplayName("DSC_0042.JPG", AttachmentKindImage, 2, en); got != "Image 2" {
		t.Fatalf("英文图片展示名异常：%q", got)
	}
	// 无意义占位名按门类+序号，正常文件名保留原名。
	if got := AttachmentDisplayName("screenshot (1).pdf", AttachmentKindPDF, 1, zh); got != "PDF 1" {
		t.Fatalf("占位名应让位给序号，实际 %q", got)
	}
	if got := AttachmentDisplayName("report.pdf", AttachmentKindPDF, 1, zh); got != "report.pdf" {
		t.Fatalf("具名文件应保留原名，实际 %q", got)
	}
}

func TestAttachmentIconAndPromptFormatters(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0)
	if ic, _ := AttachmentIconAndColor("main.go", AttachmentKindText, p); ic != icons.FileCode {
		t.Fatalf(".go 应返回 FileCode 图标")
	}
	if ic, _ := AttachmentIconAndColor("pack.zip", AttachmentKindArchive, p); ic != icons.FileArchive {
		t.Fatalf(".zip 应返回 FileArchive 图标")
	}
	if ic, col := AttachmentIconAndColor("docs", AttachmentKindFolder, p); ic != icons.Folder || col != theme.FolderIconColor(p.DarkMix) {
		t.Fatalf("目录应返回 Folder 图标及语义文件夹蓝，got col=%+v", col)
	}

	folderPrompt := FormatAttachmentFolderPrompt("docs", "/tmp/work/docs")
	if !strings.Contains(folderPrompt, "[Attached folder: docs") || !strings.Contains(folderPrompt, `"/tmp/work/docs"`) {
		t.Fatalf("目录提示块格式异常：%q", folderPrompt)
	}
	stub := FormatAttachmentBodilessStub("pack.zip", "application/zip", "/tmp/pack.zip")
	if !strings.Contains(stub, "[Attached file: pack.zip (application/zip)") || !strings.HasSuffix(stub, "contents not included]") {
		t.Fatalf("bodiless 提示块格式异常：%q", stub)
	}
}
