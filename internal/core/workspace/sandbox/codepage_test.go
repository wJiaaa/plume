package sandbox

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// mockCP936Codec 模拟中文 Windows CP936（GBK）代码页解码器，便于在非 Windows 宿主机稳定验证多字节跨块转码。
func mockCP936Codec() codepageCodec {
	dict := map[[2]byte]string{
		{0xD6, 0xD0}: "中",
		{0xCE, 0xC4}: "文",
		{0xB2, 0xE2}: "测",
		{0xCA, 0xD4}: "试",
	}
	return codepageCodec{
		codePage: 936,
		isLeadByte: func(_ uint32, b byte) bool {
			return b >= 0x81 && b <= 0xFE
		},
		decode: func(_ uint32, raw []byte) (string, bool) {
			var b strings.Builder
			for i := 0; i < len(raw); {
				if raw[i] < 0x80 {
					b.WriteByte(raw[i])
					i++
					continue
				}
				if i+1 >= len(raw) {
					return "", false
				}
				ch, ok := dict[[2]byte{raw[i], raw[i+1]}]
				if !ok {
					return "", false
				}
				b.WriteString(ch)
				i += 2
			}
			return b.String(), true
		},
	}
}

func TestOutputDecoderUTF8PassthroughAndSplitBoundary(t *testing.T) {
	var out bytes.Buffer
	dec := newOutputDecoderWithCodec(&out, mockCP936Codec())

	utf8Bytes := []byte("hello 中文测试!")
	// 故意在 UTF-8 三字节汉字「中」(E4 B8 AD) 中间切开写入。
	if _, err := dec.Write(utf8Bytes[:8]); err != nil {
		t.Fatal(err)
	}
	if _, err := dec.Write(utf8Bytes[8:]); err != nil {
		t.Fatal(err)
	}
	if err := dec.Flush(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hello 中文测试!" {
		t.Fatalf("跨块 UTF-8 解码被破坏：got=%q", out.String())
	}
}

func TestOutputDecoderDBCSCodePageAndSplitBoundary(t *testing.T) {
	var out bytes.Buffer
	dec := newOutputDecoderWithCodec(&out, mockCP936Codec())

	// 混合 ASCII 前缀 + GBK「中文测试」在双字节边界逐片拆分写入。
	chunks := [][]byte{
		{'O', 'K', ':', ' ', 0xD6},
		{0xD0, 0xCE},
		{0xC4, 0xB2, 0xE2, 0xCA},
		{0xD4, '\n'},
	}
	for _, chunk := range chunks {
		if _, err := dec.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := dec.Flush(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "OK: 中文测试\n" {
		t.Fatalf("GBK 跨块解码结果不符：got=%q", out.String())
	}
}

func TestOutputDecoderInvalidBytesFallbackAndFlush(t *testing.T) {
	var out bytes.Buffer
	dec := newOutputDecoderWithCodec(&out, mockCP936Codec())

	// 非 UTF-8 且不在代码页词典内的原始字节必须以合法 UTF-8 替换符输出，绝不透传非法字节破坏下游存储。
	raw := []byte{0xFF, 0xFE, 0x81}
	if _, err := dec.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := dec.Flush(); err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(out.Bytes()) {
		t.Fatalf("OutputDecoder 输出必须始终为合法 UTF-8：got=%x", out.Bytes())
	}
	if !strings.ContainsRune(out.String(), '\uFFFD') {
		t.Fatalf("无法解码字节应替换为 U+FFFD：got=%q (%x)", out.String(), out.Bytes())
	}
}

func TestOutputDecoderTruncatedUTF8LinesPreserveNeighbors(t *testing.T) {
	// 模拟 Windows Git Bash 下 cut -c1-320 在 3 字节中文字符中间腰斩（尾字节 e7 a6），
	// 且上下文混杂正常 UTF-8 中文行；无论直通模式还是 CP936 代码页模式，输出都必须保持合法 UTF-8 且不污染邻行。
	payload := append([]byte("spec/tech/mygo-runtime.md:27: 主线程窗外探针禁"), 0xE7, 0xA6, '\n')
	payload = append(payload, []byte("spec/tech/mygo-runtime.md:39: 正常中文整行保留\n")...)

	for _, tc := range []struct {
		name  string
		codec codepageCodec
	}{
		{name: "utf8_passthrough", codec: codepageCodec{}},
		{name: "cp936_codepage", codec: mockCP936Codec()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			dec := newOutputDecoderWithCodec(&out, tc.codec)
			if _, err := dec.Write(payload); err != nil {
				t.Fatal(err)
			}
			if err := dec.Flush(); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if !utf8.ValidString(got) {
				t.Fatalf("截断多字节行穿透后产出非法 UTF-8：%x", out.Bytes())
			}
			if !strings.Contains(got, "主线程窗外探针禁\uFFFD\n") {
				t.Fatalf("截断行应保留完整前缀并以 U+FFFD 替换残片：got=%q", got)
			}
			if !strings.Contains(got, "正常中文整行保留\n") {
				t.Fatalf("相邻正常 UTF-8 中文行不应被误转码破坏：got=%q", got)
			}
		})
	}
}

func TestOutputDecoderUTF16LEStream(t *testing.T) {
	encodeUTF16LE := func(s string, withBOM bool) []byte {
		u16 := utf16.Encode([]rune(s))
		out := make([]byte, 0, len(u16)*2+2)
		if withBOM {
			out = append(out, 0xFF, 0xFE)
		}
		for _, v := range u16 {
			out = binary.LittleEndian.AppendUint16(out, v)
		}
		return out
	}

	// 模拟前段为正常 UTF-8 输出（如 go env）、后段紧跟 wsl.exe 无 BOM UTF-16LE 中文提示的场景。
	mixed := append([]byte("D:/go/pkg/mod\n"), encodeUTF16LE("没有具有所提供名称的分发。\r\n", false)...)
	for _, tc := range []struct {
		name  string
		codec codepageCodec
		input []byte
		wants []string
	}{
		{
			name:  "utf8_then_bomless_utf16le_passthrough",
			codec: codepageCodec{},
			input: mixed,
			wants: []string{"D:/go/pkg/mod\n", "没有具有所提供名称的分发。"},
		},
		{
			name:  "utf8_then_bomless_utf16le_cp936",
			codec: mockCP936Codec(),
			input: mixed,
			wants: []string{"D:/go/pkg/mod\n", "没有具有所提供名称的分发。"},
		},
		{
			name:  "bom_utf16le",
			codec: mockCP936Codec(),
			input: encodeUTF16LE("There is no distribution.\r\n", true),
			wants: []string{"There is no distribution."},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			dec := newOutputDecoderWithCodec(&out, tc.codec)
			// 故意按奇数步长分片写入，验证 UTF-16LE 跨块边界不被拆碎。
			for off := 0; off < len(tc.input); off += 7 {
				end := min(off+7, len(tc.input))
				if _, err := dec.Write(tc.input[off:end]); err != nil {
					t.Fatal(err)
				}
			}
			if err := dec.Flush(); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if !utf8.ValidString(got) {
				t.Fatalf("UTF-16LE 解码结果非法 UTF-8：%x", out.Bytes())
			}
			for _, w := range tc.wants {
				if !strings.Contains(got, w) {
					t.Fatalf("缺少期望解码文本 %q，实际=%q", w, got)
				}
			}
		})
	}
}
