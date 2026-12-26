// settings_models_test_feedback_test.go 无头端到端验证模型设置页「测试连接」的交互闭环：
// 1) 测试中展示实时目标状态条、真实旋转 Spinner（像素变化）与可点击取消且不回写脏结果；
// 2) 测试成功弹出 Toast、渲染内联连通反馈，并在修改连接配置后清除过期结果；
// 3) 测试失败弹出错误 Toast 并在连接卡片底部展示 Banner，支持再次点击重测；
// 4) 单模型测速同样支持点击取消。
package models

import (
	"bytes"
	"image"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeSSE(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func assertCleanModelsSignals(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现绑定/视图内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func waitUntil(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if cond() {
			return
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("等待超时：%s", desc)
		}
	}
}

func TestProviderConnectionTestSpinnerCancelFeedbackToastAndInvalidate(t *testing.T) {
	dataDir := t.TempDir()
	const provID = "acme"

	var mu sync.Mutex
	var pending []func()
	drainUpdates := func() {
		for {
			mu.Lock()
			if len(pending) == 0 {
				mu.Unlock()
				return
			}
			batch := pending
			pending = nil
			mu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}

	a := &state.App{
		RT:      &state.Runtime{},
		DataDir: dataDir,
		Prefs:   state.NewPrefsStore(state.DefaultPreferences()),
		Providers: []llm.ProviderConfig{{
			ID:      provID,
			Name:    "Acme",
			API:     llm.APIOpenAIChat,
			BaseURL: "http://127.0.0.1:4100",
			APIKey:  "init-key",
			HasKey:  true,
			Enabled: true,
			Models:  []llm.ProviderModel{{ModelID: "org/m1", Name: "Model 1", ContextWindow: 128000}},
		}},
	}
	a.Settings.SettingsOpen = true
	a.Settings.SettingsSection = state.SecModels
	a.Settings.SettingsModels.SelectedID = provID
	a.RT.BindDispatch(func(fn func()) {
		mu.Lock()
		pending = append(pending, fn)
		mu.Unlock()
	})

	// 1. 阻塞请求：验证旋转 Spinner 像素变化、状态条文案以及点击取消后彻底中止且不弹错误 Toast。
	reqStarted := make(chan struct{}, 1)
	reqCanceled := make(chan struct{}, 1)
	a.ProviderHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		select {
		case reqStarted <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		select {
		case reqCanceled <- struct{}{}:
		default:
		}
		return nil, r.Context().Err()
	})}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = false
	m := locales.In("zh-Hans")

	host := &Host{Providers: &setproviders.Host{NotifyPopoutWindows: func() {}}}
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildModelsPage(a, host, m)
		BuildSettingsModelsOverlays(a, host)
	}, 1024, 860)
	tester.Frame()

	if err := tester.Click(m.ProviderTest()); err != nil {
		t.Fatalf("点击测试连接失败：%v", err)
	}
	tester.Frame()

	select {
	case <-reqStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("点击测试连接后未发出探测请求")
	}

	if !a.Settings.SettingsModels.TestingProviders[provID] {
		t.Fatal("点击后应处于 TestingProviders 状态")
	}
	if _, ok := tester.Find(m.ProviderTesting()); !ok {
		t.Fatalf("测试中按钮应显示 %q，实际 texts=%v", m.ProviderTesting(), tester.Texts())
	}
	if _, ok := tester.Find(m.CommonCancel()); ok {
		t.Fatalf("测试中不应在卡片底部重复渲染带取消按钮的横幅，实际 texts=%v", tester.Texts())
	}

	// 验证旋转 Spinner 在推进帧后像素真实变化（非静止图标）。
	img0 := tester.Image()
	tester.Advance(180 * time.Millisecond)
	img1 := tester.Image()
	if imagesEqual(img0, img1) {
		t.Fatal("测试中推进 180ms 后画面像素完全未变化，旋转 Spinner 未生效")
	}

	// 直接点击测试中按钮即可立即退出测试态并中止 HTTP 请求，不写错误结果也不弹 Toast。
	if err := tester.Click(m.ProviderTesting()); err != nil {
		t.Fatalf("点击测试中按钮取消失败：%v", err)
	}
	tester.Frame()
	select {
	case <-reqCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("取消测试后底层 HTTP 请求未被中止")
	}
	drainUpdates()
	if a.Settings.SettingsModels.TestingProviders[provID] {
		t.Fatal("取消测试后 TestingProviders 应已清空")
	}
	if _, exists := a.Settings.SettingsModels.ProviderTestResults[provID]; exists {
		t.Fatalf("取消测试不应写入错误结果：%+v", a.Settings.SettingsModels.ProviderTestResults[provID])
	}
	if len(a.PendingToasts) != 0 {
		t.Fatalf("用户主动取消不应弹 Toast，实际=%+v", a.PendingToasts)
	}

	// 2. 正常响应：验证弹出成功 Toast、按钮显示耗时，且切换 API 格式后清除旧结果。
	a.ProviderHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return fakeSSE(http.StatusOK, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
	})}
	if err := tester.Click(m.ProviderTest()); err != nil {
		t.Fatalf("重测连接失败：%v", err)
	}
	waitUntil(t, "供应商连接测试成功回调", func() bool {
		drainUpdates()
		res, ok := a.Settings.SettingsModels.ProviderTestResults[provID]
		return ok && res.OK
	})
	tester.Frame()

	if len(a.PendingToasts) == 0 || a.PendingToasts[len(a.PendingToasts)-1].Type != "success" {
		t.Fatalf("测试成功应弹出 success Toast，实际=%+v", a.PendingToasts)
	}
	okTexts := strings.Join(tester.Texts(), " | ")
	if !strings.Contains(okTexts, "ms") && !strings.Contains(okTexts, m.ProviderTestPassed()) {
		t.Fatalf("测试成功后按钮应显示延迟或连通状态，实际 texts=%s", okTexts)
	}

	// 切换 API 格式后旧测试结果应自动失效。
	if err := tester.Click("Responses"); err != nil {
		t.Fatalf("切换 API 格式失败：%v", err)
	}
	tester.Frame()
	if _, exists := a.Settings.SettingsModels.ProviderTestResults[provID]; exists {
		t.Fatalf("修改连接 API 格式后应清理旧测试结果，实际仍保留：%+v", a.Settings.SettingsModels.ProviderTestResults[provID])
	}
	assertCleanModelsSignals(t, tester)
}

func TestRegularProviderFailureFeedbackBannerToastAndModelTestCancel(t *testing.T) {
	dataDir := t.TempDir()
	var mu sync.Mutex
	var pending []func()
	drainUpdates := func() {
		for {
			mu.Lock()
			if len(pending) == 0 {
				mu.Unlock()
				return
			}
			batch := pending
			pending = nil
			mu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}

	a := &state.App{
		DataDir: dataDir,
		Prefs:   state.NewPrefsStore(state.DefaultPreferences()),
		Providers: []llm.ProviderConfig{{
			ID:      "custom",
			Name:    "Custom",
			API:     llm.APIOpenAIChat,
			BaseURL: "https://api.example.com/v1",
			APIKey:  "sk-bad",
			HasKey:  true,
			Enabled: true,
			Models:  []llm.ProviderModel{{ModelID: "m-one", Name: "M One", ContextWindow: 128000}},
		}},
		RT: &state.Runtime{},
	}
	a.Settings.SettingsOpen = true
	a.Settings.SettingsSection = state.SecModels
	a.Settings.SettingsModels.SelectedID = "custom"
	a.RT.BindDispatch(func(fn func()) {
		mu.Lock()
		pending = append(pending, fn)
		mu.Unlock()
	})

	// 1. 失败响应：验证弹出 error Toast 且卡片底部渲染错误详情。
	a.ProviderHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return fakeSSE(http.StatusUnauthorized, `{"error":{"message":"invalid api key"}}`), nil
	})}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	host := &Host{Providers: &setproviders.Host{NotifyPopoutWindows: func() {}}}
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildModelsPage(a, host, m)
		BuildSettingsModelsOverlays(a, host)
	}, 1024, 860)
	tester.Frame()

	if err := tester.Click(m.ProviderTest()); err != nil {
		t.Fatalf("点击测试连接失败：%v", err)
	}
	waitUntil(t, "普通供应商连接测试失败回调", func() bool {
		drainUpdates()
		res, ok := a.Settings.SettingsModels.ProviderTestResults["custom"]
		return ok && !res.OK
	})
	tester.Frame()

	if len(a.PendingToasts) == 0 || a.PendingToasts[len(a.PendingToasts)-1].Type != "error" {
		t.Fatalf("测试失败应弹出 error Toast，实际=%+v", a.PendingToasts)
	}
	failTexts := strings.Join(tester.Texts(), " | ")
	if !strings.Contains(failTexts, m.ProviderTestFailed()) {
		t.Fatalf("测试失败后按钮应切为失败态，实际 texts=%s", failTexts)
	}
	if !strings.Contains(strings.ToLower(failTexts), "invalid api key") && !strings.Contains(failTexts, "401") {
		t.Fatalf("测试失败后卡片应展示失败原因，实际 texts=%s", failTexts)
	}

	// 2. 单模型测试点击后可再次点击取消。
	modelStarted := make(chan struct{}, 1)
	modelCanceled := make(chan struct{}, 1)
	a.ProviderHTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		select {
		case modelStarted <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		select {
		case modelCanceled <- struct{}{}:
		default:
		}
		return nil, r.Context().Err()
	})}
	if err := tester.Click(m.ProviderModelsTestOne() + " m-one"); err != nil {
		t.Fatalf("点击单模型测试失败：%v", err)
	}
	tester.Frame()
	select {
	case <-modelStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("单模型测试请求未发出")
	}
	if err := tester.Click(m.CommonCancel() + " m-one"); err != nil {
		t.Fatalf("点击取消单模型测试失败：%v", err)
	}
	tester.Frame()
	select {
	case <-modelCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("单模型测试取消后底层请求未中止")
	}
	drainUpdates()
	if a.Settings.SettingsModels.TestingModels["custom/m-one"] {
		t.Fatal("取消单模型测试后 TestingModels 应清空")
	}
	assertCleanModelsSignals(t, tester)
}

func TestManagedProviderBrandDoesNotVoteByModels(t *testing.T) {
	magpieProv := llm.ProviderConfig{
		ID:                 "magpie",
		Name:               "Magpie",
		API:                llm.APIOpenAIResponses,
		BaseURL:            "http://127.0.0.1:3425",
		ManagedBy:          "com.plumeai.magpie",
		ReadOnlyConnection: true,
		Enabled:            true,
		Models: []llm.ProviderModel{
			{ModelID: "company/gpt-6.2-sol", Name: "GPT-6.2 Sol"},
			{ModelID: "company/gpt-6.3-astra", Name: "GPT-6.3 Astra"},
			{ModelID: "china-magpie/group/deepseek", Name: "DeepSeek"},
		},
	}
	if got := providerBrand(magpieProv); got != kit.BrandOther {
		t.Fatalf("托管聚合网关不应按模型多数票误判为 OpenAI，实际=%q", got)
	}

	chatgptProv := llm.ProviderConfig{
		ID:                 "chatgpt",
		Name:               "ChatGPT",
		API:                llm.APIOpenAIResponses,
		BaseURL:            "https://chatgpt.com/backend-api/codex",
		ManagedBy:          "com.plumeai.chatgpt",
		ReadOnlyConnection: true,
		Enabled:            true,
	}
	if got := providerBrand(chatgptProv); got != kit.BrandOpenAI {
		t.Fatalf("ChatGPT 托管通道应保持 OpenAI 品牌标，实际=%q", got)
	}

	a := &state.App{
		DataDir:         t.TempDir(),
		Prefs:           state.NewPrefsStore(state.DefaultPreferences()),
		PluginProviders: []llm.ProviderConfig{magpieProv},
		RT:              &state.Runtime{},
	}
	a.Settings.SettingsOpen = true
	a.Settings.SettingsSection = state.SecModels
	a.Settings.SettingsModels.SelectedID = "magpie"
	a.Prefs.SetModel("magpie/china-magpie/group/deepseek")
	setproviders.RebuildModels(a, &setproviders.Host{})

	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")
	host := &Host{Providers: &setproviders.Host{NotifyPopoutWindows: func() {}}}
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12), s.Background(p.Shell)).Children(func() {
			BuildModelsPage(a, host, m)
		})
	}, 1024, 680)
	tester.Frame()
	for _, want := range []string{"Base URL", "http://127.0.0.1:3425", "API Key", "••••••••••••", "Responses", "Chat Completions", "Messages", m.ProviderTest()} {
		if !tester.HasText(want) {
			t.Fatalf("Magpie 只读模型设置页应包含 %q，texts=%v", want, tester.Texts())
		}
	}
	assertCleanModelsSignals(t, tester)
}

func imagesEqual(a, b *image.RGBA) bool {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return false
	}
	return bytes.Equal(a.Pix, b.Pix)
}
