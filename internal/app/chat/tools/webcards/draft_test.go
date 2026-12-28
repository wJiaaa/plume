// draft_test.go 验证流式未闭合 JSON 字段解码、无脚本草稿清洗、流式期零视口/零宿主调用、
// 离屏预检诊断卡与错误回退摘要卡。
package webcards

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newCardTestPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func assertCardCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态效果：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在渲染期非法写信号 OwnedWrites：%v", got)
	}
}

func TestExtractPartialJSONStringUnicodeAndIncompleteEscape(t *testing.T) {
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
			name:  "未闭合 HTML 片段含残缺 \\u5e",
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
		if got := extractPartialJSONString(tc.raw, tc.field); got != tc.want {
			t.Errorf("%s: extractPartialJSONString(%q, %q) = %q, want %q", tc.name, tc.raw, tc.field, got, tc.want)
		}
	}
}

func TestBuildCardStreamingDraftZeroViewportAndZeroHostCalls(t *testing.T) {
	viewportCalls := 0
	hostCalls := 0

	spec := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID:    "main",
			SessionID: "sess-stream",
			CallID:    "call-stream",
			ToolName:  "preview",
			Partial:   `{"title":"Live Plot","html":"<script>evil()</script><style>.x{color:red}</style><h2>Draft Chart</h2><script>unclosed()`,
			Pending:   true,
			Done:      false,
		},
	}
	host := Host{
		BuildViewport: func(string) { viewportCalls++ },
		SyncMount: func(MountInfo) (bool, error) {
			hostCalls++
			return false, nil
		},
		ActivateInChat: func(string, string) error {
			hostCalls++
			return nil
		},
	}

	palSig := ui.NewSignal(newCardTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildCard(spec, host)
	}, 600, 400)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	assertCardCleanReactive(t, tt)

	if viewportCalls != 0 || hostCalls != 0 {
		t.Fatalf("流式草稿阶段严禁挂载视口或调用宿主：vp=%d host=%d", viewportCalls, hostCalls)
	}
	joined := strings.Join(tt.Texts(), " ")
	if !strings.Contains(joined, "Live Plot") || !strings.Contains(joined, "Draft Chart") {
		t.Fatalf("流式草稿缺少标题或安全正文：%q", joined)
	}
	if strings.Contains(joined, "evil()") || strings.Contains(joined, "unclosed()") || strings.Contains(joined, "color:red") {
		t.Fatalf("流式草稿必须剔除全部脚本与样式内容：%q", joined)
	}
	if !tt.HasText(locales.In("zh-Hans").PreviewWebDraftBadge()) {
		t.Fatalf("缺少中文草稿徽标：%v", tt.Texts())
	}

	tt.SetLocale("en")
	tt.Frame()
	assertCardCleanReactive(t, tt)
	if !tt.HasText(locales.In("en").PreviewWebDraftBadge()) {
		t.Fatalf("缺少英文草稿徽标：%v", tt.Texts())
	}
}

func TestBuildCardCheckDiagnosticAndFallbackSummary(t *testing.T) {
	viewportCalls := 0
	host := Host{
		BuildViewport: func(string) { viewportCalls++ },
	}

	checkPass := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-chk", CallID: "call-chk-ok", Done: true,
			Details: marshalCardDetails(t, CardDetails{SnapshotID: "snap-chk-1", Title: "Check Passed Widget", Check: true, CheckedOK: true}),
		},
	}
	checkFail := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-chk", CallID: "call-chk-fail", Done: true, IsError: true,
			Details: marshalCardDetails(t, CardDetails{
				SnapshotID:    "snap-chk-2",
				Title:         "Broken Widget",
				Check:         true,
				CheckedOK:     false,
				Exceptions:    []string{"ReferenceError: x is not defined", "TypeError: null"},
				ConsoleErrors: []string{"err-3", "err-4", "err-5-should-truncate"},
			}),
		},
	}
	fallback := CardSpec{
		ToolCardReq: stateplugins.ToolCardReq{
			PaneID: "main", SessionID: "sess-chk", CallID: "call-fb", Done: true, IsError: true,
			Summary: "Blocked publish: unchecked snapshot",
			Details: marshalCardDetails(t, CardDetails{Title: "Blocked Preview"}),
		},
	}

	palSig := ui.NewSignal(newCardTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildCard(checkPass, host)
		BuildCard(checkFail, host)
		BuildCard(fallback, host)
	}, 620, 520)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	assertCardCleanReactive(t, tt)

	if viewportCalls != 0 {
		t.Fatalf("预检卡与错误回退卡不得挂载视口：vp=%d", viewportCalls)
	}
	mZH := locales.In("zh-Hans")
	for _, want := range []string{
		"Check Passed Widget", mZH.PreviewWebCheckPassed(),
		"Broken Widget", mZH.PreviewWebCheckFailed(),
		"ReferenceError: x is not defined", "err-4",
		"Blocked Preview", "Blocked publish: unchecked snapshot",
	} {
		if !tt.HasText(want) {
			t.Fatalf("缺少期望文案 %q，实际=%v", want, tt.Texts())
		}
	}
	if tt.HasText("err-5-should-truncate") {
		t.Fatalf("诊断卡错误行应最多显示 4 条：%v", tt.Texts())
	}
}
