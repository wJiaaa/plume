// fetch_charset.go 解码老网站常用的本地编码，并在网页没声明编码时判断它是不是中文编码。
package websearch

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/simplifiedchinese"
)

var errUnknownCharset = errors.New("The page does not declare its charset and is neither UTF-8 nor GB18030 — refusing rather than returning mojibake")

// decodeNamedCharset 按浏览器通用的编码名表解码，覆盖 GBK、GB2312、Big5、Shift_JIS、EUC-KR 等；认不出的名字报错。
func decodeNamedCharset(data []byte, charset string) (string, error) {
	enc, err := htmlindex.Get(charset)
	if err != nil {
		return "", unsupportedCharsetError(charset)
	}
	switch name, _ := htmlindex.Name(enc); name {
	case "replacement":
		// 标准规定这几种编码一律不解，解出来只有一个替换符。
		return "", unsupportedCharsetError(charset)
	case "gbk":
		// GB18030 是 GBK 的超集。声明成 GB2312 却用了生僻字的网页很常见，浏览器也按 GB18030 解。
		enc = simplifiedchinese.GB18030
	}
	out, err := enc.NewDecoder().Bytes(data)
	if err != nil {
		return "", fmt.Errorf("Failed to decode %q text: %w", charset, err)
	}
	return string(out), nil
}

func unsupportedCharsetError(charset string) error {
	return fmt.Errorf("Unsupported charset %q — refusing rather than returning mojibake", charset)
}

// decodeUndeclaredText 解码没声明编码的正文：先认 UTF-8，再按 GB18030 试，都不像就报错。
func decodeUndeclaredText(data []byte) (string, error) {
	text := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(text) {
		return string(text), nil
	}
	if looksLikeChineseBytes(text) {
		// 解码器遇到非法字节不报错，只换成 U+FFFD，所以要看结果里有没有。
		out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(text)
		if err == nil && !bytes.ContainsRune(out, utf8.RuneError) {
			return string(out), nil
		}
	}
	// 夹着几个坏字节的 UTF-8，或只有零星重音字母、弯引号的西文网页，换掉坏字节仍然能读，不必整页拒绝。
	if mostlyReadableAsUTF8(text) {
		return strings.ToValidUTF8(string(text), "\uFFFD"), nil
	}
	return "", errUnknownCharset
}

// looksLikeChineseBytes 判断非 ASCII 字节是否大多落在 GB2312 的常用汉字和标点区。
//
// 只看能不能解码不够：几乎任何高位字节加一个字母都是合法的 GB18030，西文和 Big5 会被解成生僻汉字。
// 韩文 EUC-KR 与这个区重叠，光看字节分不出来，好在韩文网页大多会声明编码。
func looksLikeChineseBytes(data []byte) bool {
	common, other := 0, 0
	for i := 0; i < len(data); i++ {
		lead := data[i]
		if lead < utf8.RuneSelf {
			continue
		}
		i++
		inCommonRows := (lead >= 0xA1 && lead <= 0xA9) || (lead >= 0xB0 && lead <= 0xF7)
		if inCommonRows && i < len(data) && data[i] >= 0xA1 {
			common++
		} else {
			other++
		}
	}
	return common > other*4
}

func mostlyReadableAsUTF8(data []byte) bool {
	valid, invalid := 0, 0
	for rest := data; len(rest) > 0; {
		r, size := utf8.DecodeRune(rest)
		if r == utf8.RuneError && size == 1 {
			invalid++
		} else if size > 1 {
			valid++
		}
		rest = rest[size:]
	}
	return valid > invalid || (valid+invalid)*10 < len(data)
}
