// commands_test.go 验证内置浏览器原生斜杠命令在中英文语言下的命令描述、参数提示、执行回执与错误提示本地化。
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/i18n"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/infra/locales"
)

func setActiveTestLocale(t *testing.T, loc string) {
	t.Helper()
	i18n.SetLocaleFunc(func() string { return loc })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
}

func TestBrowserSlashCommandsLocalized(t *testing.T) {
	h := newTestHarness(t)

	for _, tc := range []struct {
		name     string
		locale   string
		expected locales.Messages
	}{
		{name: "default_source_zh", locale: "", expected: locales.In("zh-Hans")},
		{name: "zh_hans", locale: "zh-Hans", expected: locales.In("zh-Hans")},
		{name: "en", locale: "en", expected: locales.In("en")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setActiveTestLocale(t, tc.locale)
			got := h.tk.BrowserSlashCommands()
			want := []SlashCommand{
				{Name: CmdOpen, Usage: tc.expected.BrowserCmdURLOrQueryHint(), Description: tc.expected.BrowserCmdOpenDesc()},
				{Name: CmdNewTab, Usage: tc.expected.BrowserCmdURLOrQueryHint(), Description: tc.expected.BrowserCmdNewTabDesc()},
				{Name: CmdBrowserDevTools, Description: tc.expected.BrowserCmdDevToolsDesc()},
				{Name: CmdBrowserSettings, Description: tc.expected.BrowserCmdSettingsDesc()},
			}
			if len(got) != len(want) {
				t.Fatalf("commands count = %d, want %d", len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("command[%d] = %+v, want %+v", i, got[i], want[i])
				}
			}
		})
	}

	// 验证中文默认输出与英文完全区分，不退化为硬编码英文。
	setActiveTestLocale(t, "zh-Hans")
	zhCmds := h.tk.BrowserSlashCommands()
	setActiveTestLocale(t, "en")
	enCmds := h.tk.BrowserSlashCommands()
	for i := range zhCmds {
		if zhCmds[i].Description == enCmds[i].Description {
			t.Fatalf("command %q description did not localize: %q", zhCmds[i].Name, zhCmds[i].Description)
		}
		if zhCmds[i].Usage != "" && zhCmds[i].Usage == enCmds[i].Usage {
			t.Fatalf("command %q usage hint did not localize: %q", zhCmds[i].Name, zhCmds[i].Usage)
		}
	}
}

func TestExecuteBrowserCommandReceiptsLocalized(t *testing.T) {
	zhMsgs := locales.In("zh-Hans")
	enMsgs := locales.In("en")
	if zhMsgs.BrowserCmdModuleDisabled() == enMsgs.BrowserCmdModuleDisabled() ||
		zhMsgs.BrowserCmdPanelOpened() == enMsgs.BrowserCmdPanelOpened() ||
		zhMsgs.BrowserCmdNewTabOpened() == enMsgs.BrowserCmdNewTabOpened() ||
		zhMsgs.BrowserCmdDevToolsToggled() == enMsgs.BrowserCmdDevToolsToggled() ||
		zhMsgs.BrowserCmdSettingsOpened() == enMsgs.BrowserCmdSettingsOpened() {
		t.Fatalf("expected distinct zh-Hans and en browser command receipts")
	}

	for _, tc := range []struct {
		name   string
		locale string
		msgs   locales.Messages
	}{
		{name: "default_zh", locale: "", msgs: zhMsgs},
		{name: "zh_hans", locale: "zh-Hans", msgs: zhMsgs},
		{name: "en", locale: "en", msgs: enMsgs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setActiveTestLocale(t, tc.locale)
			var revealHits, blankHits, devToolsHits, settingsHits atomic.Int32
			h := newTestHarness(t, func(opts *Options) {
				opts.OnRevealBrowserPanel = func(string) { revealHits.Add(1) }
				opts.OnStartNewBlankTab = func(string) { blankHits.Add(1) }
				opts.OnToggleDevTools = func(string) { devToolsHits.Add(1) }
				opts.OnOpenBrowserSettings = func() { settingsHits.Add(1) }
			})

			ctx := context.Background()
			res, err := h.tk.ExecuteBrowserCommand(ctx, CommandRequest{Name: CmdOpen, SessionID: "s-cmd"})
			if err != nil || !res.Handled || res.Output != tc.msgs.BrowserCmdPanelOpened() {
				t.Fatalf("/open blank = (%+v, %v), want output %q", res, err, tc.msgs.BrowserCmdPanelOpened())
			}

			res, err = h.tk.ExecuteBrowserCommand(ctx, CommandRequest{Name: CmdNewTab, SessionID: "s-cmd"})
			if err != nil || !res.Handled || res.Output != tc.msgs.BrowserCmdNewTabOpened() {
				t.Fatalf("/new-tab blank = (%+v, %v), want output %q", res, err, tc.msgs.BrowserCmdNewTabOpened())
			}

			res, err = h.tk.ExecuteBrowserCommand(ctx, CommandRequest{Name: CmdBrowserDevTools, SessionID: "s-cmd"})
			if err != nil || !res.Handled || res.Output != tc.msgs.BrowserCmdDevToolsToggled() {
				t.Fatalf("/browser-devtools = (%+v, %v), want output %q", res, err, tc.msgs.BrowserCmdDevToolsToggled())
			}

			res, err = h.tk.ExecuteBrowserCommand(ctx, CommandRequest{Name: CmdBrowserSettings, SessionID: "s-cmd"})
			if err != nil || !res.Handled || res.Output != tc.msgs.BrowserCmdSettingsOpened() {
				t.Fatalf("/browser-settings = (%+v, %v), want output %q", res, err, tc.msgs.BrowserCmdSettingsOpened())
			}

			res, err = h.tk.ExecuteBrowserCommand(ctx, CommandRequest{
				Name:      CmdOpen,
				Args:      "https://docs.example.com/guide",
				SessionID: "s-cmd",
				CWD:       h.cwd,
			})
			wantOpened := tc.msgs.BrowserCmdOpenedPage("https://docs.example.com")
			if err != nil || !res.Handled || res.Output != wantOpened {
				t.Fatalf("/open url = (%+v, %v), want output %q", res, err, wantOpened)
			}
			var openedData map[string]string
			if err := json.Unmarshal(res.Data, &openedData); err != nil || openedData["tabId"] == "" ||
				!strings.HasPrefix(openedData["url"], "https://docs.example.com") {
				t.Fatalf("/open url data mismatch: raw=%s err=%v", string(res.Data), err)
			}

			unknownRes, err := h.tk.ExecuteBrowserCommand(ctx, CommandRequest{Name: "unknown-cmd", SessionID: "s-cmd"})
			if err != nil || unknownRes.Handled || unknownRes.Output != "" {
				t.Fatalf("unknown command = (%+v, %v), want unhandled", unknownRes, err)
			}

			if revealHits.Load() != 2 || blankHits.Load() != 1 || devToolsHits.Load() != 1 || settingsHits.Load() != 1 {
				t.Fatalf("callback counts mismatch: reveal=%d blank=%d devtools=%d settings=%d",
					revealHits.Load(), blankHits.Load(), devToolsHits.Load(), settingsHits.Load())
			}

			h.tk.SetBrowserEnabled(false)
			disRes, err := h.tk.ExecuteBrowserCommand(ctx, CommandRequest{Name: CmdOpen, SessionID: "s-cmd"})
			if err != nil || !disRes.Handled || disRes.Output != tc.msgs.BrowserCmdModuleDisabled() {
				t.Fatalf("disabled command = (%+v, %v), want output %q", disRes, err, tc.msgs.BrowserCmdModuleDisabled())
			}
		})
	}
}

func TestExecuteBrowserCommandErrorsLocalized(t *testing.T) {
	for _, tc := range []struct {
		name   string
		locale string
		msgs   locales.Messages
	}{
		{name: "zh_hans", locale: "zh-Hans", msgs: locales.In("zh-Hans")},
		{name: "en", locale: "en", msgs: locales.In("en")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setActiveTestLocale(t, tc.locale)
			h := newTestHarness(t)
			ctx := context.Background()

			sensitiveHTML := filepath.Join(h.dataDir, "secret.html")
			if err := os.WriteFile(sensitiveHTML, []byte("<h1>secret</h1>"), 0o600); err != nil {
				t.Fatalf("write sensitive html fixture: %v", err)
			}

			for _, errCase := range []struct {
				label string
				args  string
				want  string
			}{
				{label: "blocked_js_scheme", args: "javascript:alert(1)", want: tc.msgs.BrowserSchemeBlocked()},
				{label: "blocked_ftp_scheme", args: "ftp://files.example.com/a", want: tc.msgs.BrowserSchemeBlocked()},
				{label: "invalid_missing_host", args: "https://", want: tc.msgs.BrowserCmdInvalidAddress()},
				{label: "missing_local_html", args: "./missing.html", want: tc.msgs.BrowserCmdInvalidLocalHTML()},
				{label: "path_traversal", args: "../outside.html", want: tc.msgs.BrowserCmdPathTraversal()},
				{label: "sensitive_local_path", args: sensitiveHTML, want: tc.msgs.BrowserCmdSensitivePath()},
			} {
				res, err := h.tk.ExecuteBrowserCommand(ctx, CommandRequest{
					Name:      CmdOpen,
					Args:      errCase.args,
					SessionID: "s-err",
					CWD:       h.cwd,
				})
				if err != nil || !res.Handled || res.Output != errCase.want {
					t.Fatalf("%s: got (%+v, %v), want output %q", errCase.label, res, err, errCase.want)
				}
			}

			// 填满单会话标签上限，验证超限错误保留 sentinel 并输出本地化文案。
			for i := range deskweb.MaxTabsPerSession {
				res, err := h.tk.ExecuteBrowserCommand(ctx, CommandRequest{
					Name:      CmdNewTab,
					Args:      fmt.Sprintf("https://tab-%d.example.com", i),
					SessionID: "s-limit",
					CWD:       h.cwd,
				})
				if err != nil || !res.Handled {
					t.Fatalf("seed tab %d failed: res=%+v err=%v", i, res, err)
				}
			}
			_, limitErr := h.tk.ExecuteBrowserCommand(ctx, CommandRequest{
				Name:      CmdNewTab,
				Args:      "https://overflow.example.com",
				SessionID: "s-limit",
				CWD:       h.cwd,
			})
			wantLimitMsg := tc.msgs.BrowserCmdTabLimitReached(deskweb.MaxTabsPerSession)
			if !errors.Is(limitErr, deskweb.ErrTabLimitReached) || limitErr.Error() != wantLimitMsg {
				t.Fatalf("tab limit err = %v, want Is(ErrTabLimitReached) and msg %q", limitErr, wantLimitMsg)
			}

			// 服务未绑定时返回本地化的 ErrDriverUnavailable 包装错误。
			h.tk.BindService(nil)
			_, drvErr := h.tk.ExecuteBrowserCommand(ctx, CommandRequest{
				Name:      CmdOpen,
				Args:      "https://example.com",
				SessionID: "s-err",
				CWD:       h.cwd,
			})
			if !errors.Is(drvErr, webpage.ErrDriverUnavailable) || drvErr.Error() != tc.msgs.BrowserCmdDriverUnavailable() {
				t.Fatalf("driver unavailable err = %v, want Is(ErrDriverUnavailable) and msg %q",
					drvErr, tc.msgs.BrowserCmdDriverUnavailable())
			}
		})
	}
}
