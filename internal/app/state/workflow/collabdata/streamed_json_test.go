// streamed_json_test.go 验证流式残缺 JSON 的标题/目标/提示增量提取、转义解码与代理对截断保护。
package collabdata

import (
	"encoding/json"
	"testing"
)

func TestExtractStreamedTitleCompleteAndPartial(t *testing.T) {
	if got := ExtractStreamedTitle(json.RawMessage(`{"title":"  Clean API  "}`), `{"title":"ignored"}`); got != "Clean API" {
		t.Fatalf("完整 JSON 应优先于 partial，got=%q", got)
	}
	if got := ExtractStreamedTitle(nil, `{"initiation":"own_initiative","title":"Refactor \"auth\"`); got != `Refactor "auth"` {
		t.Fatalf("残缺流式 JSON 应正确解码转义引号，got=%q", got)
	}
	if got := ExtractStreamedTitle(json.RawMessage(`{"title":""}`), `{"title":"Streaming title`); got != "Streaming title" {
		t.Fatalf("input 中 title 为空时应回退 partial，got=%q", got)
	}
}

func TestExtractPartialJSONStringEscapesUnicodeAndSurrogates(t *testing.T) {
	cases := []struct {
		name    string
		partial string
		key     string
		want    string
	}{
		{
			name:    "未闭合完整中文 unicode 转义",
			partial: `{"title":"2026\u5e74\u62a5\u544a`,
			key:     "title",
			want:    "2026年报告",
		},
		{
			name:    "未闭合残缺 unicode 安全截断",
			partial: `{"title":"2026\u5e74\u5e`,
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
			name:    "孤立高代理项不吐替换符",
			partial: `{"title":"\u706b\u7bad\uD83D`,
			key:     "title",
			want:    "火箭",
		},
		{
			name:    "高代理项加半截低代理项安全截断",
			partial: `{"title":"\u706b\u7bad\uD83D\uDE`,
			key:     "title",
			want:    "火箭",
		},
		{
			name:    "完整代理对解码 emoji",
			partial: `{"title":"\u706b\u7bad\uD83D\uDE80`,
			key:     "title",
			want:    "火箭🚀",
		},
		{
			name:    "跳过前序字符串内的伪 key",
			partial: `{"note":"see \"title\": \"wrong\"","title":"Real Title`,
			key:     "title",
			want:    "Real Title",
		},
		{
			name:    "双反斜杠字面量不被误截",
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

func TestExtractStreamedPreviewAliasesAndIncrementalFill(t *testing.T) {
	preview := ExtractStreamedPreview(
		json.RawMessage(`{"role":"reviewer"}`),
		`{"title":"Audit auth","goal":"Check token refresh","instruction":"Review session rotation\nstep 1`,
	)
	if preview.Title != "Audit auth" {
		t.Fatalf("Title 提取失败：%q", preview.Title)
	}
	if preview.Description != "Check token refresh" {
		t.Fatalf("Description 别名 goal 提取失败：%q", preview.Description)
	}
	if preview.Prompt != "Review session rotation\nstep 1" {
		t.Fatalf("Prompt 别名 instruction 提取失败：%q", preview.Prompt)
	}
	if preview.Agent != "reviewer" {
		t.Fatalf("input 中的 role 别名应被保留：%q", preview.Agent)
	}
}
