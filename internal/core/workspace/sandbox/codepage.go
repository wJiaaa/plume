// codepage.go 提供跨平台命令输出解码器：UTF-8 快速直通，在非 UTF-8 控制台代码页的 Windows 上按系统 OEM/ACP 代码页转码并处理多字节跨块边界。
package sandbox

import (
	"io"
	"sync"
	"unicode/utf8"
)

type codepageCodec struct {
	codePage   uint32
	isLeadByte func(cp uint32, b byte) bool
	decode     func(cp uint32, b []byte) (string, bool)
}

// OutputDecoder 将命令管道字节流解码为 UTF-8 后写入目标 Writer。
// 在非 Windows 或系统代码页已为 UTF-8（65001）时零拷贝直通；在非 UTF-8 代码页（如中文 Windows CP936）下，
// 合法 UTF-8 分片直接透传，非 UTF-8 字节按系统 OEM/ACP 代码页转码并缓存跨分片拆断的多字节边界。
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
	if d.codec.codePage == 0 {
		return d.dst.Write(p)
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(d.pending) == 0 && utf8.Valid(p) {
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

	cut := cutCodepageBytes(buf, d.codec)
	if cut > 0 {
		if err := d.writeDecoded(buf[:cut]); err != nil {
			return 0, err
		}
	}
	if cut < len(buf) {
		d.pending = append([]byte(nil), buf[cut:]...)
	}
	return len(p), nil
}

// Flush 在命令输出结束（EOF）时冲刷尾部缓存字节，避免残余不完整字节丢失。
func (d *OutputDecoder) Flush() error {
	if d.codec.codePage == 0 {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.pending) == 0 {
		return nil
	}
	rem := d.pending
	d.pending = nil
	if utf8.Valid(rem) {
		_, err := d.dst.Write(rem)
		return err
	}
	return d.writeDecoded(rem)
}

func (d *OutputDecoder) writeDecoded(raw []byte) error {
	if d.codec.decode != nil {
		if text, ok := d.codec.decode(d.codec.codePage, raw); ok {
			_, err := d.dst.Write([]byte(text))
			return err
		}
	}
	_, err := d.dst.Write(raw)
	return err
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
