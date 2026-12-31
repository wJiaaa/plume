// codepage.go 提供跨平台命令输出解码器：合法 UTF-8 零拷贝直通，
// 支持 UTF-16LE（如 Windows wsl.exe）与系统 OEM/ACP 代码页按行转码，并保证输出始终为合法 UTF-8。
package sandbox

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const maxOutputDecoderPendingBytes = 4096

type codepageCodec struct {
	codePage   uint32
	isLeadByte func(cp uint32, b byte) bool
	decode     func(cp uint32, b []byte) (string, bool)
}

// OutputDecoder 将命令管道字节流解码为合法 UTF-8 后写入目标 Writer。
// 合法无 NUL 的 UTF-8 分片零拷贝直通；跨分片拆断的多字节字符自动缓存对齐；
// 对 UTF-16LE、Windows 非 UTF-8 代码页（如 CP936）及被外部命令截断的残片按行解码，无法解码字节替换为 U+FFFD。
type OutputDecoder struct {
	mu      sync.Mutex
	dst     io.Writer
	codec   codepageCodec
	pending []byte
}

// NewOutputDecoder 创建绑定到 dst 的命令输出解码器。
func NewOutputDecoder(dst io.Writer) *OutputDecoder {
	return newOutputDecoderWithCodec(dst, defaultCodepageCodec())
}

func newOutputDecoderWithCodec(dst io.Writer, codec codepageCodec) *OutputDecoder {
	return &OutputDecoder{
		dst:   dst,
		codec: codec,
	}
}

// Write 线程安全地解码并写入一段命令输出字节流；返回的写入字节数始终对应入参长度（除非底层写入失败）。
func (d *OutputDecoder) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(d.pending) == 0 && bytes.IndexByte(p, 0) < 0 && utf8.Valid(p) {
		if _, err := d.dst.Write(p); err != nil {
			return 0, err
		}
		return len(p), nil
	}

	buf := p
	if len(d.pending) > 0 {
		buf = make([]byte, 0, len(d.pending)+len(p))
		buf = append(buf, d.pending...)
		buf = append(buf, p...)
		d.pending = nil
	}

	if bytes.IndexByte(buf, 0) < 0 {
		if split, ok := splitValidUTF8Prefix(buf); ok {
			if split > 0 {
				if _, err := d.dst.Write(buf[:split]); err != nil {
					return 0, err
				}
			}
			if split < len(buf) {
				d.pending = append([]byte(nil), buf[split:]...)
			}
			return len(p), nil
		}
	}

	if err := d.writeDecodedStreamLocked(buf); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Flush 在命令输出结束（EOF）时冲刷尾部缓存字节，确保残余不完整字节按合法 UTF-8 落盘而不丢失。
func (d *OutputDecoder) Flush() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.pending) == 0 {
		return nil
	}
	rem := d.pending
	d.pending = nil
	return d.writeDecodedLineLocked(rem)
}

func (d *OutputDecoder) writeDecodedStreamLocked(buf []byte) error {
	rem := buf
	for len(rem) > 0 {
		lineEnd, ok := findCompleteLineEnd(rem)
		if !ok {
			break
		}
		if err := d.writeDecodedLineLocked(rem[:lineEnd]); err != nil {
			return err
		}
		rem = rem[lineEnd:]
	}
	if len(rem) == 0 {
		return nil
	}
	if len(rem) < maxOutputDecoderPendingBytes {
		d.pending = append([]byte(nil), rem...)
		return nil
	}
	cut := d.cutOversizedPending(rem)
	if cut > 0 {
		if err := d.writeDecodedLineLocked(rem[:cut]); err != nil {
			return err
		}
	}
	if cut < len(rem) {
		d.pending = append([]byte(nil), rem[cut:]...)
	}
	return nil
}

func (d *OutputDecoder) cutOversizedPending(rem []byte) int {
	if hasUTF16LEBOM(rem) || bytes.IndexByte(rem, 0) >= 0 {
		return len(rem) &^ 1
	}
	if d.codec.codePage != 0 {
		return cutCodepageBytes(rem, d.codec)
	}
	if split, ok := splitValidUTF8Prefix(rem); ok && split > 0 {
		return split
	}
	return len(rem)
}

func (d *OutputDecoder) writeDecodedLineLocked(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	if bytes.IndexByte(raw, 0) < 0 && utf8.Valid(raw) {
		_, err := d.dst.Write(raw)
		return err
	}
	if text, ok := decodeUTF16LE(raw); ok {
		_, err := d.dst.Write([]byte(text))
		return err
	}
	// 先识别「含多字节 UTF-8 正文 + 行尾被外部命令按字节截断的残片」，避免送入 CP936 误译为乱码。
	if text, ok := decodeTruncatedUTF8Line(raw); ok {
		_, err := d.dst.Write([]byte(text))
		return err
	}
	if d.codec.codePage != 0 && d.codec.decode != nil {
		if text, ok := d.codec.decode(d.codec.codePage, raw); ok {
			_, err := d.dst.Write([]byte(text))
			return err
		}
	}
	// 兜底：无法按 UTF-8 / UTF-16LE / 系统代码页解码的字节统一替换为 U+FFFD，守住下游严格 UTF-8 契约。
	sanitized := strings.ToValidUTF8(string(raw), "\uFFFD")
	_, err := d.dst.Write([]byte(sanitized))
	return err
}

func findCompleteLineEnd(buf []byte) (int, bool) {
	nl := bytes.IndexByte(buf, '\n')
	if nl < 0 {
		return 0, false
	}
	hasUTF16Hint := hasUTF16LEBOM(buf) || bytes.IndexByte(buf[:nl], 0) >= 0
	if hasUTF16Hint {
		if nl+1 < len(buf) && buf[nl+1] == 0 {
			return nl + 2, true
		}
		// UTF-16LE 的 \n 由 0x0A 0x00 组成；若 \n 恰好落在块尾，等待下一分片补齐高字节 0x00。
		if nl == len(buf)-1 {
			return 0, false
		}
	}
	return nl + 1, true
}

func hasUTF16LEBOM(b []byte) bool {
	return len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE
}

func decodeUTF16LE(raw []byte) (string, bool) {
	if hasUTF16LEBOM(raw) {
		return decodeUTF16LEBody(raw[2:], true), true
	}
	if len(raw) < 4 || len(raw)%2 != 0 || bytes.IndexByte(raw, 0) < 0 {
		return "", false
	}
	u16, ok := parseBOMlessUTF16LE(raw)
	if !ok {
		return "", false
	}
	runes := utf16.Decode(u16)
	for _, r := range runes {
		if r == utf8.RuneError || (r != '\t' && r != '\r' && r != '\n' && !unicode.IsPrint(r)) {
			return "", false
		}
	}
	return string(runes), true
}

func parseBOMlessUTF16LE(raw []byte) ([]uint16, bool) {
	u16 := make([]uint16, len(raw)/2)
	oddNul, evenNul := 0, 0
	for i := range u16 {
		lo, hi := raw[2*i], raw[2*i+1]
		if lo == 0 && hi == 0 {
			return nil, false
		}
		if hi == 0 {
			oddNul++
		} else if lo == 0 {
			evenNul++
		}
		u16[i] = binary.LittleEndian.Uint16(raw[2*i : 2*i+2])
	}
	if oddNul == 0 || oddNul < evenNul {
		return nil, false
	}
	return u16, true
}

func decodeUTF16LEBody(body []byte, replaceOddTail bool) string {
	pairLen := len(body) &^ 1
	u16 := make([]uint16, pairLen/2)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(body[2*i : 2*i+2])
	}
	var b strings.Builder
	b.Grow(len(u16))
	for _, r := range utf16.Decode(u16) {
		if utf8.ValidRune(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(utf8.RuneError)
		}
	}
	if replaceOddTail && len(body)%2 != 0 {
		b.WriteRune(utf8.RuneError)
	}
	return b.String()
}

func decodeTruncatedUTF8Line(raw []byte) (string, bool) {
	body := raw
	eol := ""
	switch {
	case bytes.HasSuffix(body, []byte("\r\n")):
		body = body[:len(body)-2]
		eol = "\r\n"
	case bytes.HasSuffix(body, []byte("\n")):
		body = body[:len(body)-1]
		eol = "\n"
	}
	split, ok := splitValidUTF8Prefix(body)
	if !ok || split >= len(body) || !hasMultiByteUTF8(body[:split]) {
		return "", false
	}
	return string(body[:split]) + "\uFFFD" + eol, true
}

func hasMultiByteUTF8(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

// splitValidUTF8Prefix 判断 buf 是否整体为合法 UTF-8，或由「合法 UTF-8 前缀 + 尾部 1–3 字节不完整 UTF-8 序列」组成。
func splitValidUTF8Prefix(buf []byte) (int, bool) {
	if utf8.Valid(buf) {
		return len(buf), true
	}
	maxTail := min(3, len(buf))
	for i := len(buf) - 1; i >= len(buf)-maxTail; i-- {
		b := buf[i]
		if b < 0x80 {
			return 0, false
		}
		if b&0xC0 == 0x80 {
			continue
		}
		if utf8.Valid(buf[:i]) && isIncompleteUTF8Tail(buf[i:]) {
			return i, true
		}
		return 0, false
	}
	return 0, false
}

func isIncompleteUTF8Tail(tail []byte) bool {
	if len(tail) == 0 || utf8.FullRune(tail) {
		return false
	}
	b0 := tail[0]
	switch {
	case b0 >= 0xC2 && b0 <= 0xDF:
		return len(tail) == 1
	case b0 >= 0xE0 && b0 <= 0xEF:
		return len(tail) < 3 && validUTF8SecondByte(b0, tail)
	case b0 >= 0xF0 && b0 <= 0xF4:
		if len(tail) >= 4 || !validUTF8SecondByte(b0, tail) {
			return false
		}
		return len(tail) < 3 || (tail[2]&0xC0 == 0x80)
	default:
		return false
	}
}

func validUTF8SecondByte(b0 byte, tail []byte) bool {
	if len(tail) < 2 {
		return true
	}
	b1 := tail[1]
	switch b0 {
	case 0xE0:
		return b1 >= 0xA0 && b1 <= 0xBF
	case 0xED:
		return b1 >= 0x80 && b1 <= 0x9F
	case 0xF0:
		return b1 >= 0x90 && b1 <= 0xBF
	case 0xF4:
		return b1 >= 0x80 && b1 <= 0x8F
	default:
		return b1 >= 0x80 && b1 <= 0xBF
	}
}

func cutCodepageBytes(buf []byte, codec codepageCodec) int {
	if codec.isLeadByte == nil {
		return len(buf)
	}
	i := 0
	for i < len(buf) {
		if buf[i] >= 0x80 && codec.isLeadByte(codec.codePage, buf[i]) {
			if i+1 >= len(buf) {
				return i
			}
			i += 2
			continue
		}
		i++
	}
	return len(buf)
}
