package dialog

import (
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
)

// 浏览器插件、MCP 实际记下的授权主题，都要翻成认得出的人话；悬停全文只在省略或拆名可能出错时给。
func TestDescribeGrantRealSubjects(t *testing.T) {
	longOther := "custom:" + strings.Repeat("x", alwaysAllowPathRunes)
	for _, tc := range []struct {
		subject             string
		kind                grantKind
		title, detail, full string
	}{
		{"browser:site:https://github.com", grantSite, "访问 github.com", "", "https://github.com"},
		{"browser:site:http://localhost:3000", grantSite, "访问 localhost:3000", "http://localhost:3000", "http://localhost:3000"},
		{"browser:eval:https://example.com", grantOther, "在 example.com 运行网页脚本", "", "https://example.com"},
		{"browser:eval:http://localhost:5173", grantOther, "在 localhost:5173 运行网页脚本", "http://localhost:5173", "http://localhost:5173"},
		{"browser:eval:current-tab", grantOther, "在当前标签页运行网页脚本", "", ""},
		{"browser:file:file:///tmp/My%20Site/index.html", grantFile, "打开 index.html", "/tmp/My Site/index.html", "/tmp/My Site/index.html"},
		{"write:/tmp/plume-demo/pkg", grantFile, "写入目录 pkg", "/tmp/plume-demo/pkg", "/tmp/plume-demo/pkg"},
		{"bash:/tmp/plume-demo:go test   ./...", grantCommand, "go test ./...", "/tmp/plume-demo", "在 /tmp/plume-demo 执行 go test ./..."},
		{"bash-full:/tmp/plume-demo:make install", grantCommand, "make install", "/tmp/plume-demo · 不受沙箱限制", "在 /tmp/plume-demo 执行 make install"},
		{`bash:C:\repo\app:npm test`, grantCommand, "npm test", `C:\repo\app`, `在 C:\repo\app 执行 npm test`},
		{"bash:git status   --short", grantCommand, "git status --short", "", "git status   --short"},
		{"mcp__github__create_issue", grantOther, "调用 github 的 create_issue", "", "mcp__github__create_issue"},
		{"custom:thing", grantOther, "custom:thing", "", ""},
		{longOther, grantOther, longOther, "", longOther},
	} {
		v := describeGrant("zh-Hans", agent.AlwaysAllowGrant{Subject: tc.subject}, "Plume")
		full := tc.full
		if tc.kind == grantFile {
			full = filepath.FromSlash(full)
		}
		if v.kind != tc.kind || v.title != tc.title || v.detail != filepath.FromSlash(tc.detail) || v.full != full {
			t.Errorf("%s → kind=%d title=%q detail=%q full=%q，想要 kind=%d title=%q detail=%q full=%q",
				tc.subject, v.kind, v.title, v.detail, v.full, tc.kind, tc.title, tc.detail, full)
		}
	}
}

// 浏览器插件原样记下用户给的地址：file:// 要解开百分号编码、去掉 Windows 盘符前的斜杠，普通路径不动。
func TestLocalFilePath(t *testing.T) {
	for raw, want := range map[string]string{
		"file:///tmp/My%20Site/a.html": "/tmp/My Site/a.html",
		"FILE:///tmp/a.html":           "/tmp/a.html",
		"file:///C:/Users/demo/a.html": "C:/Users/demo/a.html",
		"file://server/share/a.html":   "//server/share/a.html",
		"file://localhost/tmp/a.html":  "/tmp/a.html",
		"/tmp/plain.html":              "/tmp/plain.html",
		"  /tmp/spaced.html  ":         "/tmp/spaced.html",
	} {
		if got := localFilePath(raw); got != filepath.FromSlash(want) {
			t.Errorf("localFilePath(%q) = %q，想要 %q", raw, got, filepath.FromSlash(want))
		}
	}
}
