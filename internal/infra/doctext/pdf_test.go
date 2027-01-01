package doctext

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// pdfFixture 拼一份单页 PDF：1 目录、2 页树、3 页面、4 内容流、5 字体，extra 是附加对象。
func pdfFixture(contentDict, content string, extra ...string) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.4\n1 0 obj <</Type/Catalog/Pages 2 0 R>> endobj\n")
	b.WriteString("2 0 obj <</Type/Pages/Kids[3 0 R]/Count 1>> endobj\n")
	b.WriteString("3 0 obj <</Type/Page/Parent 2 0 R/Resources<</Font<</F1 5 0 R/F2 6 0 R>>/XObject<</X1 7 0 R>>>>/Contents 4 0 R>> endobj\n")
	fmt.Fprintf(&b, "4 0 obj <<%s/Length %d>>\nstream\n%s\nendstream endobj\n", contentDict, len(content), content)
	b.WriteString("5 0 obj <</Type/Font/Subtype/Type1/BaseFont/Helvetica>> endobj\n")
	b.WriteString(strings.Join(extra, "\n"))
	b.WriteString("\ntrailer <</Size 9/Root 1 0 R>>\nstartxref\n0\n%%EOF\n")
	return []byte(b.String())
}

func deflatePDF(t *testing.T, data []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := zlib.NewWriter(&out)
	return deflatePDFWith(t, zw, &out, data)
}

func deflatePDFWith(t *testing.T, zw *zlib.Writer, out *bytes.Buffer, data []byte) []byte {
	t.Helper()
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func extractPDFText(t *testing.T, raw []byte) *Result {
	t.Helper()
	res, err := ExtractBytes("a.pdf", raw)
	if err != nil || res == nil {
		t.Fatalf("抽字失败：res=%+v err=%v", res, err)
	}
	return res
}

// 三份样本由真实软件导出、内容虚构，期望文字与 pdftotext 一致。
func TestPDFExportedByRealSoftwareReadsExactly(t *testing.T) {
	const body = "段 The quick brown fox — café “quoted” 中文正文内容。"
	want := map[string]string{
		"chrome-print.pdf": "## 第 1 页\n季度报告 Quarterly\n第1" + body + "\n甲乙",
		"libreoffice-writer.pdf": "## 第 1 页\n季度报告 Quarterly\n第 1 " + body + "\n第 2 " + body + "\n第 3 " + body +
			"\n\n## 第 2 页\n第二页 second page end.",
		"macos-quartz.pdf": "## 第 1 页\nQuarterly report\nThe quick brown fox cafe",
	}
	for name, text := range want {
		raw, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if got := extractPDFText(t, raw); got.Text != text {
			t.Errorf("%s 抽出的文字不对：\n实际 %q\n期望 %q", name, got.Text, text)
		}
	}
}

// 引擎只读传进去的字节：超时、畸形文件都要在时限内如实返回，不能卡住或连累应用。
func TestPDFEngineSurvivesBrokenFiles(t *testing.T) {
	good := pdfSample(t, "object-streams.pdf")
	for name, raw := range map[string][]byte{
		"只有文件头": []byte("%PDF-1.7\n"),
		"截掉后半":  good[:len(good)/2],
		"正文乱码":  append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0xff, 0x00, '<'}, 4000)...),
	} {
		start := time.Now()
		if res, err := ExtractBytes("a.pdf", raw); err == nil && res.Text != "" {
			t.Errorf("%s：不该读出文字，got %+v", name, res)
		}
		if spent := time.Since(start); spent > pdfEngineTimeLimit {
			t.Errorf("%s：超过时限，用了 %s", name, spent)
		}
	}
	if res := extractPDFText(t, good); res.Text == "" {
		t.Fatalf("读过坏文件之后，好文件应照常能读，got %+v", res)
	}
}

// 压缩数据的最后一个字节可以是任何值，包括回车和换行，取流时一个字节都不能少。
func TestPDFStreamsKeepEveryByte(t *testing.T) {
	rng := rand.New(rand.NewSource(20261231))
	const perFile, files = 500, 40
	eolEndings := 0
	var packedBuf bytes.Buffer
	zw := zlib.NewWriter(&packedBuf) // 复用压缩器，两万次才跑得快
	for file := range files {
		var raw bytes.Buffer
		raw.WriteString("%PDF-1.4\n")
		want := map[int][]byte{}
		for i := range perFile {
			id := i*2 + 1
			data := make([]byte, 1+rng.Intn(60))
			rng.Read(data)
			packedBuf.Reset()
			zw.Reset(&packedBuf)
			packed := deflatePDFWith(t, zw, &packedBuf, data)
			if last := packed[len(packed)-1]; last == '\r' || last == '\n' {
				eolEndings++
			}
			want[id] = data
			// 三种写法轮着来：直接写长度、长度引用后面的对象、长度写错。
			length := fmt.Sprint(len(packed))
			switch file % 3 {
			case 1:
				length = fmt.Sprintf("%d 0 R", id+1)
			case 2:
				length = fmt.Sprint(len(packed) + 7)
			}
			fmt.Fprintf(&raw, "%d 0 obj <</Filter/FlateDecode/Length %s>>\nstream\n", id, length)
			raw.Write(packed)
			fmt.Fprintf(&raw, "\nendstream\nendobj\n%d 0 obj\n%d\nendobj\n", id+1, len(packed))
		}
		doc := &pdfDocument{objs: parsePDFObjects(raw.Bytes()), budget: maxArchiveUncompressedBytes}
		for id, data := range want {
			if got := doc.stream(id); !bytes.Equal(got, data) {
				t.Fatalf("第 %d 份文件的对象 %d 解出的数据不对：实际 %x，期望 %x", file, id, got, data)
			}
		}
	}
	if eolEndings == 0 {
		t.Fatal("样本里没有以换行字节结尾的流，这条测试没有起作用")
	}
}

func TestPDFTextFollowsPosition(t *testing.T) {
	cases := map[string]struct{ content, want string }{
		"用坐标排的表格":       {"BT /F1 12 Tf 1 0 0 1 72 700 Tm (Name) Tj 1 0 0 1 200 700 Tm (Amount) Tj 1 0 0 1 72 680 Tm (Alice) Tj 1 0 0 1 200 680 Tm (100) Tj ET", "Name Amount\nAlice 100"},
		"横向移动不是换行":      {"BT /F1 12 Tf 72 700 Td (Hello) Tj 40 0 Td (World) Tj ET", "Hello World"},
		"逐字定位的单词不拆开":    {"BT /F1 10 Tf 72 700 Td (H) Tj 7.2 0 Td (i) Tj 2.2 0 Td (l) Tj 2.2 0 Td (l) Tj ET", "Hill"},
		"字距调整":          {"BT /F1 12 Tf 72 700 Td [(Hel)-20(lo)-250(World)] TJ ET", "Hello World"},
		"不同文本块在同一行":     {"BT /F1 12 Tf 72 700 Td (Total) Tj ET BT /F1 12 Tf 300 700 Td (42) Tj ET", "Total 42"},
		"上标留在本行":        {"BT /F1 12 Tf 72 700 Td (x) Tj /F1 7 Tf 7 4 Td (2) Tj /F1 12 Tf 5 -4 Td (+1) Tj ET", "x2+1"},
		"行距很密也分行":       {"BT /F1 12 Tf 72 700 Td (line one) Tj ET BT /F1 12 Tf 72 699 Td (line two) Tj ET", "line one\nline two"},
		"写明的换行":         {"BT /F1 12 Tf 14 TL 72 700 Td (one) Tj T* (two) Tj (three) ' ET", "one\ntwo\nthree"},
		"缩放后的坐标系":       {"q .1 0 0 -.1 0 792 cm BT /F1 120 Tf 1 0 0 -1 720 920 Tm (top) Tj 1 0 0 -1 720 1080 Tm (next) Tj ET Q", "top\nnext"},
		"竖着排的文字":        {"BT /F1 12 Tf 0 1 -1 0 100 100 Tm (side) Tj ET BT /F1 12 Tf 0 1 -1 0 100 140 Tm (ways) Tj ET", "side ways"},
		"虚线数组不是文字":      {"[(dash) 2] 0 d BT /F1 12 Tf 72 700 Td (real) Tj ET", "real"},
		"图片数据不是文字":      {"BI /W 1 /H 1 ID BT (fake) Tj ET \nEI BT /F1 12 Tf 72 700 Td (real) Tj ET", "real"},
		"真实文字替换字形编码":    {"BT /F1 12 Tf 72 700 Td /Span<</ActualText<FEFF5EA6>>>BDC (\001) Tj (\002) Tj EMC (ok) Tj ET", "度ok"},
		"嵌套标记只替换自己那一层":  {"/P <</MCID 0>>BDC BT /F1 12 Tf 72 700 Td /Span<</ActualText(fi)>>BDC (\001) Tj EMC (ne) Tj ET EMC BT /F1 12 Tf 72 600 Td (end) Tj ET", "fine\nend"},
		"只有操作数的畸形流不会撑爆": {strings.Repeat("1 ", 5000) + "BT /F1 12 Tf 72 700 Td (ok) Tj ET", "ok"},
	}
	for name, tc := range cases {
		got := strings.TrimPrefix(extractPDFText(t, pdfFixture("", tc.content)).Text, "## 第 1 页\n")
		if got != tc.want {
			t.Errorf("%s：实际 %q，期望 %q", name, got, tc.want)
		}
	}
}

func TestPDFDamagedStreamKeepsWhatWasDecoded(t *testing.T) {
	var content strings.Builder
	for i := range 400 {
		fmt.Fprintf(&content, "BT /F1 12 Tf 72 %d Td (line %d text) Tj ET\n", 9000-i*14, i)
	}
	packed := deflatePDF(t, []byte(content.String()))
	res := extractPDFText(t, pdfFixture("/Filter/FlateDecode", string(packed[:len(packed)/2])))
	if !strings.Contains(res.Text, "line 0 text\nline 1 text\n") || res.ImageOnly || res.Unreadable != "" {
		t.Fatalf("只坏了后半段，前半段应该读得出来：%.80q ImageOnly=%v Unreadable=%q", res.Text, res.ImageOnly, res.Unreadable)
	}
}

// 自带解析器读不了的写法换引擎读，期望文字与 pdftotext 一致。
func TestPDFStructuresNeedingTheEngine(t *testing.T) {
	const showForm = "q /X1 Do Q"
	form := "7 0 obj <</Type/XObject/Subtype/Form>>\nstream\nBT /F1 12 Tf 72 700 Td (Inside) Tj ET\nendstream endobj"
	plain := extractPDFText(t, pdfSample(t, "libreoffice-writer.pdf")).Text
	cases := map[string]struct {
		raw  []byte
		want string
	}{
		"加密但不用密码、允许复制": {pdfSample(t, "libreoffice-encrypted.pdf"), plain},
		"对象流":          {pdfSample(t, "object-streams.pdf"), "## 第 1 页\nObject stream text"},
		"文字全在表单里":      {pdfFixture("", showForm, form), "## 第 1 页\nInside"},
		"正文之外还有表单文字":   {pdfFixture("", "BT /F1 12 Tf 72 720 Td (Outside) Tj ET "+showForm, form), "## 第 1 页\nOutside\nInside"},
		"ASCII85 压缩":   {pdfFixture("/Filter/ASCII85Decode", ascii85PDF("BT /F1 12 Tf 72 700 Td (Packed) Tj ET")), "## 第 1 页\nPacked"},
	}
	for name, tc := range cases {
		if res := extractPDFText(t, tc.raw); res.Text != tc.want || res.Unreadable != "" || res.ImageOnly {
			t.Errorf("%s：Text=%q Unreadable=%q ImageOnly=%v，期望 %q", name, res.Text, res.Unreadable, res.ImageOnly, tc.want)
		}
	}
}

// 大文件不另存，直接逐页取字；另存要把整份内容过一遍，几十兆的加密文件会因此用光时限、一个字也读不到。
func TestPDFLargeFileSkipsTheCopy(t *testing.T) {
	small := pdfFixture("", "q /X1 Do Q", "7 0 obj <</Type/XObject/Subtype/Form>>\nstream\nBT /F1 12 Tf 72 700 Td (Inside) Tj ET\nendstream endobj")
	header, rest, _ := bytes.Cut(small, []byte("\n"))
	large := slices.Concat(header, []byte("\n%"), bytes.Repeat([]byte("x"), pdfCopyLimit), []byte("\n"), rest)
	if res := extractPDFText(t, withPDFIndex(large)); res.Text != "## 第 1 页\nInside" {
		t.Fatalf("大文件也应读得出表单里的文字，got %+v", res)
	}
}

// withPDFIndex 给样本换上真实的对象索引表。没有它引擎要先扫完整个文件，大样本在竞态检测下会撞上时限。
func withPDFIndex(raw []byte) []byte {
	body, _, _ := bytes.Cut(raw, []byte("trailer <<"))
	var index strings.Builder
	index.WriteString("xref\n0 1\n0000000000 65535 f \n")
	for n := 1; n < 9; n++ {
		if at := bytes.Index(body, fmt.Appendf(nil, "\n%d 0 obj", n)); at >= 0 {
			fmt.Fprintf(&index, "%d 1\n%010d 00000 n \n", n, at+1)
		}
	}
	return fmt.Appendf(nil, "%s%strailer <</Size 9/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", body, index.String(), len(body))
}

func ascii85PDF(s string) string {
	var out bytes.Buffer
	enc := ascii85.NewEncoder(&out)
	_, _ = enc.Write([]byte(s)) // 写进内存不会失败
	_ = enc.Close()
	return out.String() + "~>"
}

func pdfSample(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// 抽不出文字时要说对原因：只有真的没有文字层才能说成扫描件，否则模型会白做一遍 OCR。
func TestPDFExplainsWhyNothingWasRead(t *testing.T) {
	const showForm = "q /X1 Do Q"
	image := "7 0 obj <</Type/XObject/Subtype/Image/Filter/DCTDecode>>\nstream\nxx\nendstream endobj"
	cases := map[string]struct {
		raw       []byte
		want      UnreadableReason
		imageOnly bool
	}{
		"要输密码才能打开": {pdfSample(t, "macos-password.pdf"), UnreadableEncrypted, false},
		"作者不允许复制":  {pdfSample(t, "macos-nocopy.pdf"), UnreadableEncrypted, false},
		"内容损坏":     {pdfFixture("/Filter/ASCII85Decode", "Garg^;:'MC<%p.,#Y@rK2c;~>"), UnreadableUnsupported, false},
		"真的扫描件":    {pdfFixture("", showForm, image), "", true},
	}
	for name, tc := range cases {
		res := extractPDFText(t, tc.raw)
		if res.Unreadable != tc.want || res.ImageOnly != tc.imageOnly || res.Text != "" {
			t.Errorf("%s：Unreadable=%q ImageOnly=%v Text=%q，期望 %q %v", name, res.Unreadable, res.ImageOnly, res.Text, tc.want, tc.imageOnly)
		}
	}

	// 正文里写着 /Encrypt 的普通文件不能误判成加密。
	res := extractPDFText(t, pdfFixture("", "BT /F1 12 Tf 72 700 Td (trailer /Encrypt 5 0 R) Tj ET"))
	if !strings.Contains(res.Text, "trailer /Encrypt") {
		t.Fatalf("普通文件被误判：%+v", res)
	}
}
