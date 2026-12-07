package tools

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
)

func TestAskUserCardActionURLValidRendersAndOpensExternalURL(t *testing.T) {
	const targetURL = "https://accounts.google.com/signin/continue?plt=tok123&continue=https%3A%2F%2Fdevelopers.google.com%2Fgemini-code-assist%2Fauth%2Fauth_success_gemini"
	var opened []string

	a := &state.App{
		CurrentID: "s-ask-1",
		OpenExternalURL: func(raw string) error {
			opened = append(opened, raw)
			return nil
		},
		Overlays: state.OverlayUIState{
			Approvals: []*state.PendingApproval{
				{
					Kind: statewf.RequestKindQuestion,
					Req: agent.ApprovalRequest{
						ID:        "ask-url-1",
						SessionID: "s-ask-1",
						Title:     "需要完成账号验证",
					},
					AskPayload: &statewf.AskUserPayload{
						Question:      "请先在浏览器完成账号验证，再点击继续。",
						ActionURL:     targetURL,
						ActionLabel:   "前往验证",
						SelectionMode: "single",
						Options: []statewf.AskUserOption{
							{Label: "已完成验证", Recommended: true},
						},
					},
					ExpiresAt: time.Now().Add(10 * time.Minute),
				},
			},
		},
	}
	v := &view{App: a, host: &Host{}}
	p := kit.PlumePalette(false, ui.Hex("#3b82f6"), 0)
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-ask-1"

	tt := ui.NewTester(func(c *ui.Context) {
		v.buildApprovalBannerFor(c, p, cp)
	}, 760, 480)
	tt.Frame()

	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "accounts.google.com") {
		t.Fatalf("合法 https:// ActionURL 应展示可信域名 accounts.google.com，画面=%q", tt.Texts())
	}
	if !strings.Contains(joined, "前往验证") {
		t.Fatalf("应展示自定义 ActionLabel「前往验证」，画面=%q", tt.Texts())
	}

	if err := tt.Click("前往验证"); err != nil {
		t.Fatalf("点击操作链接按钮失败：%v", err)
	}
	if len(opened) != 1 || opened[0] != targetURL {
		t.Fatalf("OpenExternalURL 调用不匹配，got=%v want=[%q]", opened, targetURL)
	}
	if len(a.PendingToasts) != 0 {
		t.Fatalf("成功打开链接不应触发错误 Toast，got=%+v", a.PendingToasts)
	}

	// 验证 OpenExternalURL 返回错误时通过 PushToast 反馈，不静默吞错。
	a.OpenExternalURL = func(string) error {
		return errors.New("browser unavailable")
	}
	tt.Frame()
	if err := tt.Click("前往验证"); err != nil {
		t.Fatalf("二次点击操作链接按钮失败：%v", err)
	}
	if len(a.PendingToasts) != 1 || !strings.Contains(a.PendingToasts[0].Title, "browser unavailable") {
		t.Fatalf("OpenExternalURL 失败时应推送包含错误信息的 Toast，got=%+v", a.PendingToasts)
	}
}

func TestAskUserCardActionURLFallbackLabel(t *testing.T) {
	const targetURL = "https://example.com/verify"
	var opened string

	a := &state.App{
		CurrentID: "s-ask-fallback",
		OpenExternalURL: func(raw string) error {
			opened = raw
			return nil
		},
		Overlays: state.OverlayUIState{
			Approvals: []*state.PendingApproval{
				{
					Kind: statewf.RequestKindQuestion,
					Req: agent.ApprovalRequest{
						ID:        "ask-url-fallback",
						SessionID: "s-ask-fallback",
						Title:     "打开验证链接",
					},
					AskPayload: &statewf.AskUserPayload{
						Question:  "请打开下方链接。",
						ActionURL: targetURL,
					},
					ExpiresAt: time.Now().Add(10 * time.Minute),
				},
			},
		},
	}
	v := &view{App: a, host: &Host{}}
	p := kit.PlumePalette(true, ui.Hex("#3b82f6"), 0)
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-ask-fallback"

	tt := ui.NewTester(func(c *ui.Context) {
		v.buildApprovalBannerFor(c, p, cp)
	}, 760, 480)
	tt.SetDark(true)
	tt.Frame()

	if err := tt.Click("打开链接"); err != nil {
		t.Fatalf("ActionLabel 为空时应使用兜底文案「打开链接」，点击失败：%v", err)
	}
	if opened != targetURL {
		t.Fatalf("OpenExternalURL = %q, want %q", opened, targetURL)
	}
}

func TestAskUserCardActionURLRejectsUnsafeSchemesAndPayloads(t *testing.T) {
	cases := []struct {
		name      string
		actionURL string
	}{
		{name: "javascript scheme", actionURL: "javascript:alert(1)"},
		{name: "http scheme", actionURL: "http://accounts.google.com/signin/continue"},
		{name: "file scheme", actionURL: "file:///etc/passwd"},
		{name: "embedded userinfo", actionURL: "https://user:pass@accounts.google.com/signin"},
		{name: "empty userinfo at", actionURL: "https://@accounts.google.com/signin"},
		{name: "control char", actionURL: "https://accounts.google.com/a\r\nb"},
		{name: "whitespace", actionURL: "https://accounts.google.com/a b"},
		{name: "missing host", actionURL: "https:///no-host"},
		{name: "overlength", actionURL: "https://accounts.google.com/" + strings.Repeat("a", 2048)},
	}

	p := kit.PlumePalette(false, ui.Hex("#3b82f6"), 0)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			a := &state.App{
				CurrentID: "s-unsafe",
				OpenExternalURL: func(string) error {
					called = true
					return nil
				},
				Overlays: state.OverlayUIState{
					Approvals: []*state.PendingApproval{
						{
							Kind: statewf.RequestKindQuestion,
							Req: agent.ApprovalRequest{
								ID:        "ask-unsafe-" + tc.name,
								SessionID: "s-unsafe",
								Title:     "提问",
							},
							AskPayload: &statewf.AskUserPayload{
								Question:    "请确认下一步",
								ActionURL:   tc.actionURL,
								ActionLabel: "危险按钮",
							},
							ExpiresAt: time.Now().Add(10 * time.Minute),
						},
					},
				},
			}
			v := &view{App: a, host: &Host{}}
			cp := a.EnsurePanes().Primary
			cp.SessionID = "s-unsafe"

			tt := ui.NewTester(func(c *ui.Context) {
				v.buildApprovalBannerFor(c, p, cp)
			}, 760, 480)
			tt.Frame()

			joined := strings.Join(tt.Texts(), "\n")
			if strings.Contains(joined, "危险按钮") || strings.Contains(joined, "打开链接") || strings.Contains(joined, "accounts.google.com") {
				t.Fatalf("非法 ActionURL %q 绝不应渲染按钮或域名，画面=%q", tc.actionURL, tt.Texts())
			}
			if err := tt.Click("危险按钮"); err == nil {
				t.Fatalf("非法 ActionURL %q 不应存在可点击按钮", tc.actionURL)
			}
			if called {
				t.Fatalf("非法 ActionURL %q 不应触发 OpenExternalURL", tc.actionURL)
			}
		})
	}
}
