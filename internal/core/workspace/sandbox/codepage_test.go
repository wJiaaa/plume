package sandbox

import (
	"bytes"
	"strings"
	"testing"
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

	// 非 UTF-8 且不在代码页词典内的原始字节必须原样透传且 Flush 吐出尾字节。
	raw := []byte{0xFF, 0xFE, 0x81}
	if _, err := dec.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := dec.Flush(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), raw) {
		t.Fatalf("无法解码的原始字节应原样回退：got=%x want=%x", out.Bytes(), raw)
	}
}
