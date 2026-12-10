// html_tag_scan_test.go 覆盖 FindTagEndFoldASCII 与 MatchPrefixFoldASCII 的纯 ASCII 折叠与边界契约。
package kit

import "testing"

func TestFindTagEndFoldASCIIContract(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		lowerTag  string
		wantOK    bool
		wantAfter string
	}{
		{
			name:      "大写 HEAD 标签",
			input:     "<HTML><HEAD><title>A</title></HEAD></HTML>",
			lowerTag:  "<head",
			wantOK:    true,
			wantAfter: "<title>A</title></HEAD></HTML>",
		},
		{
			name:      "带属性的 head 标签",
			input:     `<html><head lang="en"><meta charset="utf-8"></head></html>`,
			lowerTag:  "<head",
			wantOK:    true,
			wantAfter: `<meta charset="utf-8"></head></html>`,
		},
		{
			name:      "制表符与自闭合分隔符",
			input:     "<HEAD\tdir=\"ltr\"/>body",
			lowerTag:  "<head",
			wantOK:    true,
			wantAfter: "body",
		},
		{
			name:      "跳过 DOCTYPE 命中大写 HTML",
			input:     "<!DOCTYPE html><HTML><body>hi</body></HTML>",
			lowerTag:  "<html",
			wantOK:    true,
			wantAfter: "<body>hi</body></HTML>",
		},
		{
			name:     "不误匹配 header 标签",
			input:    "<header>banner</header><main>body</main>",
			lowerTag: "<head",
			wantOK:   false,
		},
		{
			name:      "跳过 header 后精准命中后续 head",
			input:     "<header>banner</header><HEAD><meta></HEAD>",
			lowerTag:  "<head",
			wantOK:    true,
			wantAfter: "<meta></HEAD>",
		},
		{
			name:      "前置 Unicode 变长折叠字符 İ 不产生字节错位",
			input:     "<!-- İstanbul İİİ -->\n<HTML><HEAD lang=\"tr\"><title>İ</title></HEAD></HTML>",
			lowerTag:  "<head",
			wantOK:    true,
			wantAfter: "<title>İ</title></HEAD></HTML>",
		},
		{
			name:     "未闭合标签带属性返回 false",
			input:    `<head lang="en"`,
			lowerTag: "<head",
			wantOK:   false,
		},
		{
			name:     "未闭合裸标签返回 false",
			input:    "<head",
			lowerTag: "<head",
			wantOK:   false,
		},
		{
			name:     "空 lowerTag 返回 false",
			input:    "<head></head>",
			lowerTag: "",
			wantOK:   false,
		},
		{
			name:     "输入短于 lowerTag 返回 false",
			input:    "<he",
			lowerTag: "<head",
			wantOK:   false,
		},
		{
			name:     "未出现目标标签返回 false",
			input:    "<div>plain</div>",
			lowerTag: "<head",
			wantOK:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pos, ok := FindTagEndFoldASCII(tc.input, tc.lowerTag)
			if ok != tc.wantOK {
				t.Fatalf("FindTagEndFoldASCII(%q, %q) ok=%v, want %v (pos=%d)", tc.input, tc.lowerTag, ok, tc.wantOK, pos)
			}
			if !tc.wantOK {
				if pos != 0 {
					t.Fatalf("失败时 pos 应为 0，实际=%d", pos)
				}
				return
			}
			if gotAfter := tc.input[pos:]; gotAfter != tc.wantAfter {
				t.Fatalf("切片位置错位：input[:pos]=%q input[pos:]=%q, wantAfter=%q", tc.input[:pos], gotAfter, tc.wantAfter)
			}
		})
	}
}

func TestMatchPrefixFoldASCIIContract(t *testing.T) {
	cases := []struct {
		name        string
		s           string
		lowerPrefix string
		want        bool
	}{
		{name: "空前缀匹配空串", s: "", lowerPrefix: "", want: true},
		{name: "空前缀匹配非空串", s: "<HEAD>", lowerPrefix: "", want: true},
		{name: "全大写匹配小写前缀", s: "<HEAD lang=\"en\">", lowerPrefix: "<head", want: true},
		{name: "混合大小写匹配", s: "<HtMl>", lowerPrefix: "<html", want: true},
		{name: "输入短于前缀返回 false", s: "<he", lowerPrefix: "<head", want: false},
		{name: "不匹配字符返回 false", s: "<body", lowerPrefix: "<head", want: false},
		{name: "非 ASCII 大写 İ 不按 Unicode 折叠为 i", s: "İstanbul", lowerPrefix: "istanbul", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchPrefixFoldASCII(tc.s, tc.lowerPrefix); got != tc.want {
				t.Fatalf("MatchPrefixFoldASCII(%q, %q) = %v, want %v", tc.s, tc.lowerPrefix, got, tc.want)
			}
		})
	}
}
