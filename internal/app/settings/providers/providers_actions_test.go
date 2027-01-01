// providers_actions_test.go 验证共享 providers.Host 持有 activeTests 后的连接探测取消、清理防旧结果回填及 LifeCtx 级联中止。
package providers_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
)

func newProbeTestApp(t *testing.T, lifeCtx context.Context, transport http.RoundTripper) (*state.App, *setproviders.Host, func(), <-chan struct{}) {
	t.Helper()
	var mu sync.Mutex
	var pending []func()
	dispatched := make(chan struct{}, 16)
	drain := func() {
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
	rt := &state.Runtime{LifeCtx: lifeCtx}
	rt.BindDispatch(func(fn func()) {
		mu.Lock()
		pending = append(pending, fn)
		mu.Unlock()
		select {
		case dispatched <- struct{}{}:
		default:
		}
	})
	a := &state.App{
		DataDir: t.TempDir(),
		RT:      rt,
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
		Providers: []llm.ProviderConfig{{
			ID:      "prov-1",
			Name:    "OpenAI",
			API:     llm.APIOpenAIChat,
			BaseURL: "https://api.example.com/v1",
			APIKey:  "sk-test",
			Enabled: true,
			Models:  []llm.ProviderModel{{ModelID: "gpt-5", Name: "GPT-5", ContextWindow: 128000}},
		}},
		ProviderHTTPClient: &http.Client{Transport: transport},
	}
	return a, &setproviders.Host{}, drain, dispatched
}

func TestProviderTestSharedHostCancelAndClearPreventStaleWriteback(t *testing.T) {
	started := make(chan string, 4)
	canceled := make(chan string, 4)
	a, host, drain, dispatched := newProbeTestApp(t, context.Background(), roundTripFunc(func(r *http.Request) (*http.Response, error) {
		started <- r.URL.Path
		<-r.Context().Done()
		canceled <- r.URL.Path
		return nil, r.Context().Err()
	}))

	// 1. 同一 Host 下启动并取消，底层请求立即中止，旧回调经 seq 校验丢弃、不回填结果也不弹 Toast。
	setproviders.RunProviderTest(a, host, "prov-1", "")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("供应商探测请求未启动")
	}
	setproviders.CancelProviderTest(a, host, "prov-1", "")
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("取消后底层请求未中止")
	}
	select {
	case <-dispatched:
	case <-time.After(2 * time.Second):
		t.Fatal("等待取消后旧探测回调入队超时")
	}
	drain()
	st := host.ModelsState()
	if st.TestingProviders["prov-1"] {
		t.Fatal("取消后 TestingProviders 应清空")
	}
	if _, ok := st.ProviderTestResults["prov-1"]; ok {
		t.Fatal("取消后的旧回调不得写入 ProviderTestResults")
	}
	if len(a.PendingToasts) != 0 {
		t.Fatalf("取消探测不应弹出 Toast，实际=%+v", a.PendingToasts)
	}

	// 2. 同时存在供应商探测与单模型探测时，ClearProviderTestResult 经同一 Host 一并中止并清理结果。
	st.ProviderTestResults = map[string]llm.ProviderTestResult{"prov-1": {OK: true}}
	st.ModelTestResults = map[string]llm.ProviderTestResult{"prov-1/gpt-5": {OK: true}}
	setproviders.RunProviderTest(a, host, "prov-1", "")
	setproviders.RunProviderTest(a, host, "prov-1", "gpt-5")
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("第 %d 个探测请求未启动", i+1)
		}
	}
	setproviders.ClearProviderTestResult(a, host, "prov-1")
	for i := 0; i < 2; i++ {
		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatalf("ClearProviderTestResult 未中止第 %d 个进行中探测", i+1)
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case <-dispatched:
		case <-time.After(2 * time.Second):
			t.Fatalf("等待第 %d 个清理后旧回调入队超时", i+1)
		}
	}
	drain()
	if len(st.ProviderTestResults) != 0 || len(st.ModelTestResults) != 0 {
		t.Fatalf("清理后测试结果应为空：prov=%+v model=%+v", st.ProviderTestResults, st.ModelTestResults)
	}
	if len(a.PendingToasts) != 0 {
		t.Fatalf("清理探测不应弹出 Toast，实际=%+v", a.PendingToasts)
	}
}

func TestProviderTestCancelsAutomaticallyOnLifeCtxCancel(t *testing.T) {
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	defer lifeCancel()

	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	a, host, drain, _ := newProbeTestApp(t, lifeCtx, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		started <- struct{}{}
		<-r.Context().Done()
		canceled <- struct{}{}
		return nil, r.Context().Err()
	}))

	setproviders.RunProviderTest(a, host, "prov-1", "")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("探测请求未启动")
	}

	lifeCancel()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("LifeCtx 取消后未自动中止进行中的探测请求")
	}
	drain()
	if _, ok := host.ModelsState().ProviderTestResults["prov-1"]; ok {
		t.Fatal("LifeCtx 退出取消不应回填 ProviderTestResults")
	}
	if len(a.PendingToasts) != 0 {
		t.Fatalf("LifeCtx 退出取消不应弹出 Toast，实际=%+v", a.PendingToasts)
	}
}

func TestProviderActionsGuardNilAndUnboundRuntime(t *testing.T) {
	// 1. RT == nil 时拉取模型、导出、导入、目录同步与立即更新不得 panic，且不滞留忙碌标志。
	aNil := &state.App{
		DataDir: t.TempDir(),
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
		Providers: []llm.ProviderConfig{{
			ID:      "prov-1",
			Name:    "OpenAI",
			API:     llm.APIOpenAIChat,
			BaseURL: "https://api.example.com/v1",
			Enabled: true,
		}},
		ProviderHTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			t.Fatalf("RT 为 nil 时不应发起出站请求：%s", r.URL)
			return nil, context.Canceled
		})},
	}
	aNil.Host.SaveFileDialog = func(mygo.SaveDialogOptions) (string, error) {
		t.Fatal("RT 为 nil 时不应打开保存对话框")
		return "", nil
	}
	aNil.Host.OpenFileDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		t.Fatal("RT 为 nil 时不应打开导入对话框")
		return nil, nil
	}
	host := &setproviders.Host{}
	st := host.ModelsState()
	st.FetchingProviders = map[string]bool{"prov-1": true}
	st.UpdatingCatalog = true

	setproviders.RunProviderFetchModels(aNil, host, "prov-1")
	setproviders.ExportProvidersFile(aNil)
	setproviders.OpenProviderImportPicker(aNil, host)
	setproviders.StartModelCatalogSync(aNil, host, context.Background())
	setproviders.UpdateModelCatalogNow(aNil, host)
	if st.FetchingProviders["prov-1"] {
		t.Fatal("RT 为 nil 时 FetchingProviders 应复位")
	}
	if st.UpdatingCatalog {
		t.Fatal("RT 为 nil 时 UpdatingCatalog 应复位")
	}

	// 2. RT 非空但未绑定调度器时同样不 panic、不发起网络请求且不卡死忙碌态。
	aUnbound := &state.App{
		DataDir:            t.TempDir(),
		RT:                 &state.Runtime{LifeCtx: context.Background()},
		Prefs:              prefs.NewStore(prefs.DefaultPreferences()),
		Providers:          aNil.Providers,
		ProviderHTTPClient: aNil.ProviderHTTPClient,
	}
	aUnbound.Host.SaveFileDialog = aNil.Host.SaveFileDialog
	aUnbound.Host.OpenFileDialog = aNil.Host.OpenFileDialog
	st.FetchingProviders["prov-1"] = false
	st.UpdatingCatalog = false
	setproviders.RunProviderFetchModels(aUnbound, host, "prov-1")
	setproviders.ExportProvidersFile(aUnbound)
	setproviders.OpenProviderImportPicker(aUnbound, host)
	setproviders.StartModelCatalogSync(aUnbound, host, context.Background())
	setproviders.UpdateModelCatalogNow(aUnbound, host)
	if st.FetchingProviders["prov-1"] || st.UpdatingCatalog {
		t.Fatalf("未绑定调度器时不得滞留忙碌态：fetching=%v updating=%v", st.FetchingProviders, st.UpdatingCatalog)
	}

	// 3. LifeCtx 已取消时后台拉取模型应立即中止且不触发 UI 派发。
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	lifeCancel()
	var dispatchedCalls int
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Dispatch: func(func()) { dispatchedCalls++ },
	})
	rt.LifeCtx = lifeCtx
	defer rt.Close(time.Second, nil, nil)
	aCanceled := &state.App{
		DataDir:   t.TempDir(),
		RT:        rt,
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Providers: aNil.Providers,
		ProviderHTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Context().Err() == nil {
				t.Error("RunProviderFetchModels 必须向请求传入派生自 RT.LifeCtx 的 ctx")
			}
			return nil, r.Context().Err()
		})},
	}
	host2 := &setproviders.Host{}
	setproviders.RunProviderFetchModels(aCanceled, host2, "prov-1")
	rt.WaitTurns()
	if dispatchedCalls != 0 {
		t.Fatalf("LifeCtx 已取消时不应派发 UI 回调，实际=%d", dispatchedCalls)
	}
}
