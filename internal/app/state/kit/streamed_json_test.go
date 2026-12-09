// streamed_json_test.go 验证流式 JSON 字符串字段提取对 \uXXXX、UTF-16 代理对与残缺转义截断的正确性。
package kit

import "testing"

func TestExtractStreamedJSONStringDecodesUnicodeAndSurrogates(t *testing.T) {
	cases := []struct {
		name    string
		partial string
		key     string
		want    string
	}{
		{
			name:    "已闭合中文转义路径",
			partial: `{"path":"2026\u5e7412\u670809\u65e5.md","content":"hello\nworld`,
			key:     "path",
			want:    "2026年12月09日.md",
		},
		{
			name:    "含 UTF-16 代理对 emoji 与汉字",
			partial: `{"path":"docs/\uD83D\uDE80\u6d4b\u8bd5.md","content":""}`,
			key:     "path",
			want:    "docs/🚀测试.md",
		},
		{
			name:    "标准转义字符",
			partial: `{"path":"dir\"sub\\a\/b.txt","content":""}`,
			key:     "path",
			want:    "dir\"sub\\a/b.txt",
		},
		{
			name:    "跳过前序字符串值里的伪 key",
			partial: `{"note":"see \"path\": \"wrong\"","path":"real_\u5e74.go","content":"x`,
			key:     "path",
			want:    "real_年.go",
		},
		{
			name:    "未闭合残缺 \\u5e 不提前返回也不露出 u5e",
			partial: `{"path":"2026\u5e`,
			key:     "path",
			want:    "",
		},
		{
			name:    "未闭合悬空反斜杠返回空",
			partial: `{"path":"2026\u5e74\`,
			key:     "path",
			want:    "",
		},
		{
			name:    "闭合但含尾部残缺 \\u5e 安全截断不吞反斜杠",
			partial: `{"path":"2026\u5e74\u5e"}`,
			key:     "path",
			want:    "2026年",
		},
		{
			name:    "字面双反斜杠后跟 u5e74 不误解为 unicode",
			partial: `{"path":"a\\u5e74.txt"}`,
			key:     "path",
			want:    `a\u5e74.txt`,
		},
	}
	for _, tc := range cases {
		if got := ExtractStreamedJSONString(tc.partial, tc.key); got != tc.want {
			t.Errorf("%s: ExtractStreamedJSONString(%q, %q) = %q, want %q", tc.name, tc.partial, tc.key, got, tc.want)
		}
	}
}

func TestExtractPartialJSONStringDecodesAndTrimsIncompleteEscapes(t *testing.T) {
	cases := []struct {
		name    string
		partial string
		key     string
		want    string
	}{
		{
			name:    "未闭合完整 unicode 转义",
			partial: `{"title":"2026\u5e74\u62a5\u544a`,
			key:     "title",
			want:    "2026年报告",
		},
		{
			name:    "未闭合残缺 \\u5e 安全截断",
			partial: `{"title":"2026\u5e74\u5e`,
			key:     "title",
			want:    "2026年",
		},
		{
			name:    "未闭合残缺 \\u 安全截断",
			partial: `{"title":"2026\u5e74\u`,
			key:     "title",
			want:    "2026年",
		},
		{
			name:    "未闭合悬空反斜杠安全截断",
			partial: `{"title":"2026\u5e74\`,
			key:     "title",
			want:    "2026年",
		},
		{
			name:    "未闭合孤立高代理项不吐替换符",
			partial: `{"title":"\u706b\u7bad\uD83D`,
			key:     "title",
			want:    "火箭",
		},
		{
			name:    "未闭合高代理项加半截低代理项安全截断",
			partial: `{"title":"\u706b\u7bad\uD83D\uDE`,
			key:     "title",
			want:    "火箭",
		},
		{
			name:    "完整代理对正确解码 emoji",
			partial: `{"title":"\u706b\u7bad\uD83D\uDE80`,
			key:     "title",
			want:    "火箭🚀",
		},
		{
			name:    "字面双反斜杠保留不被误截",
			partial: `{"title":"raw\\u5e`,
			key:     "title",
			want:    `raw\u5e`,
		},
	}
	for _, tc := range cases {
		if got := ExtractPartialJSONString(tc.partial, tc.key); got != tc.want {
			t.Errorf("%s: ExtractPartialJSONString(%q, %q) = %q, want %q", tc.name, tc.partial, tc.key, got, tc.want)
		}
	}
}
