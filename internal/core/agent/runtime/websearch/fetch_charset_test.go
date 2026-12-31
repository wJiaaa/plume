package websearch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

func encodeText(t *testing.T, enc encoding.Encoding, text string) []byte {
	t.Helper()
	out, err := enc.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatalf("编码样本失败：%v", err)
	}
	return out
}

func TestFetchDecodesDeclaredEastAsianCharsets(t *testing.T) {
	type page struct {
		contentType string
		body        []byte
	}
	pages := map[string]page{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := pages[r.URL.Path]
		w.Header().Set("Content-Type", p.contentType)
		_, _ = w.Write(p.body) // 测试服务器写失败会在断言里体现
	}))
	defer srv.Close()

	for _, tc := range []struct {
		charset, text string
		enc           encoding.Encoding
	}{
		{"gbk", "今天的新闻：天气晴朗", simplifiedchinese.GBK},
		{"gb2312", "图书馆开放时间", simplifiedchinese.GBK},
		{"gb2312", "朱镕基与喆字", simplifiedchinese.GB18030},
		{"big5", "臺灣的圖書館開放時間", traditionalchinese.Big5},
		{"Shift_JIS", "図書館の開館時間です", japanese.ShiftJIS},
		{"euc-kr", "도서관 이용 시간 안내", korean.EUCKR},
	} {
		body := encodeText(t, tc.enc, tc.text)
		html := append([]byte(`<html><head><meta charset="`+tc.charset+`"></head><body><p>`), body...)
		pages["/header"] = page{"text/plain; charset=" + tc.charset, body}
		pages["/meta"] = page{"text/html", append(html, "</p></body></html>"...)}
		fetcher := NewFetcher(FetcherConfig{Client: srv.Client()})
		for _, path := range []string{"/header", "/meta"} {
			out, err := fetcher.Fetch(context.Background(), FetchRequest{URL: srv.URL + path})
			if err != nil || !strings.Contains(out.Text, tc.text) {
				t.Errorf("%s 由 %s 声明时应解出 %q，实际=%q err=%v", tc.charset, path, tc.text, out.Text, err)
			}
		}
	}
}

func TestDecodeUndeclaredText(t *testing.T) {
	const chinese = "本站提供最新资讯，欢迎访问。"
	markup := strings.Repeat(`<div class="row"><a href="/list.asp?id=1">`, 20)
	for name, tc := range map[string]struct {
		body []byte
		want string
	}{
		"UTF-8":         {[]byte(chinese), chinese},
		"带 BOM 的 UTF-8": {[]byte("\xEF\xBB\xBF" + chinese), chinese},
		"GBK 正文":        {encodeText(t, simplifiedchinese.GBK, chinese), chinese},
		"标签很多、汉字很少的 GBK 网页": {append([]byte(markup), encodeText(t, simplifiedchinese.GBK, chinese)...), markup + chinese},
		"夹着坏字节的 UTF-8":      {[]byte(chinese + "\xFF" + chinese), chinese + "\uFFFD" + chinese},
		"零星弯引号的英文":          {[]byte("It\x92s a long English sentence with one curly quote."), "It\uFFFDs a long English sentence with one curly quote."},
		"法文":                {[]byte("Le caf\xE9 est ferm\xE9 pendant les vacances d'\xE9t\xE9, revenez en septembre."), "Le caf\uFFFD est ferm\uFFFD pendant les vacances d'\uFFFDt\uFFFD, revenez en septembre."},
	} {
		got, err := DecodeBodyText(tc.body, "text/html", true, nil)
		if err != nil || got != tc.want {
			t.Errorf("%s：得到 %q err=%v，期望 %q", name, got, err, tc.want)
		}
	}
	for name, body := range map[string][]byte{
		"没声明的 Big5":      encodeText(t, traditionalchinese.Big5, "臺灣的圖書館開放時間與閱覽規則說明"),
		"没声明的 Shift_JIS": encodeText(t, japanese.ShiftJIS, "図書館の開館時間とご利用案内について"),
		"二进制":            {0x00, 0xFF, 0xFE, 0x81, 0x30, 0xC0, 0x80, 0xFF},
	} {
		if got, err := DecodeBodyText(body, "text/html", true, nil); err == nil {
			t.Errorf("%s 分不清编码时应报错，不能把乱码当正文：%q", name, got)
		}
	}
}
