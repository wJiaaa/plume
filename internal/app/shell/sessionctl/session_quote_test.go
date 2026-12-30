// session_quote_test.go 验证右侧文件划词引用写入主会话（单窗格、双分屏、独立弹出预览窗路由与超长截断）的行为契约。
package sessionctl

import (
	"strings"
	"testing"
	"unicode/utf8"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
)

func TestAddFileQuoteRoutingAndTruncation(t *testing.T) {
	a := &state.App{CurrentID: "sess-main"}
	panes := a.EnsurePanes()
	focusCalls := 0
	a.Host.FocusMainWindow = func() { focusCalls++ }
	ctrl := &Controller{App: a}

	// 1. 单窗格主会话：写入 Primary 并保留文件来源元数据。
	ctrl.AddFileQuote(pane.DraftQuote{
		Text:        "  决策树分裂准则  ",
		SourcePath:  "/ws/docs/report.md",
		SourceLabel: "docs/report.md",
	}, "sess-main", false)
	if len(panes.Primary.EnsureComposer().Quotes) != 1 {
		t.Fatalf("期望写入主窗格 1 条引用，实际 %+v", panes.Primary.EnsureComposer().Quotes)
	}
	got := panes.Primary.EnsureComposer().Quotes[0]
	if got.Id != "q-1" || got.From != "file" || got.Text != "决策树分裂准则" || !got.PendingInsert || got.SourceLabel != "docs/report.md" {
		t.Fatalf("主窗格文件引用内容不符：%+v", got)
	}
	if focusCalls != 0 {
		t.Fatalf("停靠面板引用不应触发 FocusMainWindow，实际 %d", focusCalls)
	}

	// 2. 双分屏激活副窗格时，停靠面板划词应落入当前活跃的副窗格。
	sec, opened := panes.OpenSecondary("sess-second")
	if !opened || sec == nil {
		t.Fatal("期望成功打开双分屏副窗格")
	}
	ctrl.AddFileQuote(pane.DraftQuote{
		Text:        "func entropy() {}",
		SourcePath:  "/ws/tree.go",
		SourceLabel: "tree.go",
		StartLine:   10,
		EndLine:     12,
	}, "sess-second", false)
	secQuotes := sec.EnsureComposer().Quotes
	if len(secQuotes) != 1 || secQuotes[0].Id != "secondary-q-1" || secQuotes[0].StartLine != 10 || secQuotes[0].EndLine != 12 {
		t.Fatalf("双分屏活跃副窗格引用结果不符：%+v", secQuotes)
	}

	// 3. 独立弹出预览窗按归属会话回落到对应主窗窗格，并拉起主窗焦点。
	ctrl.AddFileQuote(pane.DraftQuote{
		Text:        "来自弹出窗的引文",
		SourcePath:  "/ws/docs/report.md",
		SourceLabel: "docs/report.md",
	}, "sess-main", true)
	if len(panes.Primary.EnsureComposer().Quotes) != 2 || panes.Primary.EnsureComposer().Quotes[1].Text != "来自弹出窗的引文" {
		t.Fatalf("弹出窗应按归属会话路由至 Primary：%+v", panes.Primary.EnsureComposer().Quotes)
	}
	if focusCalls != 1 {
		t.Fatalf("弹出预览窗引用到主窗后应聚焦主窗 1 次，实际 %d", focusCalls)
	}

	// 4. 归属会话仅在独立会话窗打开时，直接写入该会话窗且不误抢主窗焦点。
	a.SessionWindows = map[string]*state.SessionPopoutWindow{
		"sess-pop": {SessionID: "sess-pop"},
	}
	ctrl.AddFileQuote(pane.DraftQuote{
		Text:        "独立会话窗引文",
		SourceLabel: "notes.md",
	}, "sess-pop", true)
	popQuotes := a.SessionWindows["sess-pop"].EnsurePane().EnsureComposer().Quotes
	if len(popQuotes) != 1 || popQuotes[0].Text != "独立会话窗引文" {
		t.Fatalf("独立会话窗路由不符：%+v", popQuotes)
	}
	if focusCalls != 1 {
		t.Fatalf("目标在独立会话窗时不应额外聚焦主窗，实际 %d", focusCalls)
	}

	// 5. 超长文件选文按 4000 字符上限截断并追加省略号。
	longText := strings.Repeat("甲", maxFileQuoteRunes+250)
	ctrl.AddFileQuote(pane.DraftQuote{Text: longText, SourceLabel: "big.md"}, "sess-second", false)
	secQuotes = sec.EnsureComposer().Quotes
	last := secQuotes[len(secQuotes)-1].Text
	if utf8.RuneCountInString(last) != maxFileQuoteRunes+1 || !strings.HasSuffix(last, "…") {
		t.Fatalf("超长选文应截断为 %d 字加省略号，实际长度=%d", maxFileQuoteRunes, utf8.RuneCountInString(last))
	}
}
