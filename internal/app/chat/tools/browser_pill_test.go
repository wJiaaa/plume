// browser_pill_test.go 验证内置浏览器 5 个工具的彩色图标、统一分组、人话实时标签、密码脱敏及「查看浏览器」胶囊按钮。
package tools

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestBrowserToolsCategoryBadgeAndReadableLabels(t *testing.T) {
	mZH := locales.In("zh-Hans")
	mEN := locales.In("en")

	names := []string{"browser_open", "browser_act", "browser_tabs", "browser_viewport", "browser_screenshot"}
	for _, name := range names {
		tc := &state.ToolCallEntry{Name: name}
		if got := ToolCategory(tc); got != "browser" {
			t.Fatalf("ToolCategory(%s) = %q, want browser", name, got)
		}
		if ToolSemanticIcon(name) != icons.Compass {
			t.Fatalf("ToolSemanticIcon(%s) != icons.Compass", name)
		}
	}

	openCall := &state.ToolCallEntry{
		Id:    "c-open",
		Name:  "browser_open",
		Input: json.RawMessage(`{"url":"https://github.com/wJiaaa/plume"}`),
	}
	if b := ToolCallColoredBadge(openCall); b != icons.BadgeGitHub {
		t.Fatalf("expected GitHub badge for github.com browser_open, got %+v", b)
	}
	openLbl := FormatToolCallLabelFor(mZH, openCall, true, "")
	if openLbl.Verb != mZH.ToolVerbBrowserOpening() || openLbl.Subject != "github.com" {
		t.Fatalf("unexpected browser_open running label: %+v", openLbl)
	}

	clickCall := &state.ToolCallEntry{
		Id:      "c-click",
		Name:    "browser_act",
		Input:   json.RawMessage(`{"action":"click","selector":"#login","label":"登录按钮"}`),
		Details: json.RawMessage(`{"url":"https://example.com/auth","targetText":"登录"}`),
	}
	if b := ToolCallColoredBadge(clickCall); b != icons.BadgeBrowser {
		t.Fatalf("expected BadgeBrowser for browser_act, got %+v", b)
	}
	clickLbl := FormatToolCallLabelFor(mZH, clickCall, true, "")
	if clickLbl.Verb != mZH.ToolVerbBrowserClicking() || clickLbl.Subject != "登录按钮" || clickLbl.Note != "example.com" {
		t.Fatalf("unexpected click label: %+v", clickLbl)
	}

	pwdCall := &state.ToolCallEntry{
		Id:    "c-pwd",
		Name:  "browser_act",
		Input: json.RawMessage(`{"action":"type","selector":"input[type=password]","text":"SuperSecret123"}`),
	}
	pwdLbl := FormatToolCallLabelFor(mZH, pwdCall, true, "")
	if strings.Contains(pwdLbl.plainText(), "SuperSecret123") || pwdLbl.Verb != mZH.ToolVerbBrowserTypingSecret() {
		t.Fatalf("password input must be redacted, got %+v", pwdLbl)
	}

	batchCall := &state.ToolCallEntry{
		Id:      "c-steps",
		Name:    "browser_act",
		Input:   json.RawMessage(`{"steps":[{"action":"type","selector":"#q","text":"go"},{"action":"click","selector":"#go","label":"搜索"}]}`),
		Details: json.RawMessage(`{"url":"https://example.com"}`),
	}
	batchLblEN := FormatToolCallLabelFor(mEN, batchCall, false, "")
	if !strings.Contains(batchLblEN.Verb, "2") || batchLblEN.Subject != "搜索" {
		t.Fatalf("unexpected batch EN label: %+v", batchLblEN)
	}

	headline := ToolGroupHeadlineWithThoughtsFor(mZH, []*state.ToolCallEntry{openCall, clickCall, batchCall}, 0, false)
	if headline != mZH.ToolGroupBrowserOps(3) {
		t.Fatalf("unexpected browser group headline: got %q, want %q", headline, mZH.ToolGroupBrowserOps(3))
	}
}

func TestBrowserToolGroupRendersOpenBrowserActionButton(t *testing.T) {
	a := &state.App{}
	a.Prefs.ReduceMotion = "on"
	a.Composer.Panes.Primary = state.NewChatPane("primary", state.ModeFull)
	a.Composer.Panes.Primary.SessionID = "sess-chat-browser"

	sv := &state.SessionView{Id: "sess-chat-browser"}
	openedSID := ""
	host := &Host{
		OpenBrowserPanel: func(sid string) { openedSID = sid },
	}
	call := &state.ToolCallEntry{
		Id:        "call-b1",
		Name:      "browser_act",
		Input:     json.RawMessage(`{"action":"click","selector":"#submit","label":"提交"}`),
		StartedAt: time.Now(),
		Done:      false,
	}
	members := []state.ToolGroupMember{{Call: call}}

	mZH := locales.In("zh-Hans")
	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	pal.Reduced = true

	tester := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
				BuildToolGroupFor(a, host, sv, a.Composer.Panes.Primary, "grp-b1", members, true)
			})
		})
	}, 720, 240)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if !tester.HasText(mZH.BrowserOpenPanelButton()) {
		t.Fatalf("expected quick 'Open browser' button rendered beside live browser tool pill, texts=%q", tester.Texts())
	}
	if err := tester.Click(mZH.BrowserOpenPanelButton()); err != nil {
		t.Fatalf("click OpenBrowserPanel button failed: %v", err)
	}
	tester.Advance(24 * time.Millisecond)
	tester.Frame()
	if openedSID != "sess-chat-browser" {
		t.Fatalf("expected OpenBrowserPanel('sess-chat-browser'), got %q", openedSID)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}
