// bridge_partial_json_test.go 验证交互预览插件流式字段提取正确解码 \uXXXX（含代理对）并安全截断尾部残缺转义。
package preview

import "testing"

func TestExtractPartialStringFieldUnicodeAndIncompleteEscape(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		field string
		want  string
	}{
		{
			name:  "完整 unicode 中文标题",
			raw:   `{"title":"2026\u5e7412\u6708\u9884\u89c8","html":"<div>\u4f60\u597d`,
			field: "title",
			want:  "2026年12月预览",
		},
		{
			name:  "未闭合 HTML 片段含 unicode 与残缺 \\u5e",
			raw:   `{"title":"t","html":"<h1>\u4f60\u597d\u5e`,
			field: "html",
			want:  "<h1>你好",
		},
		{
			name:  "未闭合代理对安全截断",
			raw:   `{"title":"\u6d4b\u8bd5\uD83D\uDE`,
			field: "title",
			want:  "测试",
		},
		{
			name:  "完整代理对正确解码",
			raw:   `{"title":"\u6d4b\u8bd5\uD83D\uDE80"}`,
			field: "title",
			want:  "测试🚀",
		},
		{
			name:  "尾部悬空反斜杠安全截断",
			raw:   `{"title":"2026\u5e74\`,
			field: "title",
			want:  "2026年",
		},
	}
	for _, tc := range cases {
		if got := extractPartialStringField(tc.raw, tc.field); got != tc.want {
			t.Errorf("%s: extractPartialStringField(%q, %q) = %q, want %q", tc.name, tc.raw, tc.field, got, tc.want)
		}
	}
}
