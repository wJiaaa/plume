// refresh_cache_test.go 验证后台单飞刷新在 UI 卸载后继续完成、取消绝不污染快照、KV 快照冷启动秒开及错误脱敏保旧。
package pullrequests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestBackgroundRefreshSurvivesSurfaceUnmountAndJoinsInFlight(t *testing.T) {
	const (
		pat    = "glpat-singleflight-test-1234567890"
		acctID = "acc-gl-bg"
	)
	seededAcct := Account{
		ID:       acctID,
		Platform: PlatformGitLab,
		BaseURL:  "https://git.internal.example",
		Label:    "Corp GitLab",
		Username: "reviewer",
		Enabled:  true,
	}
	sealedVal := testCustomSealPrefix + base64.StdEncoding.EncodeToString([]byte(pat))

	var (
		sealCalls, unsealCalls atomic.Int32
		fetchCalls             atomic.Int32
		inFlightCanceled       atomic.Bool
	)
	allThreeStarted := make(chan struct{})
	releaseFetch := make(chan struct{})
	var startedCnt atomic.Int32

	srv, _ := NewServer(pluginapi.Identity{})
	opts := []plugintest.Option{
		plugintest.WithAllCapabilities(),
		plugintest.WithStore(map[string]any{
			accountsKVKey:          accountsKVDoc{Version: 1, Accounts: []Account{seededAcct}},
			SealedTokenKey(acctID): sealedVal,
		}),
		plugintest.WithFetchHandler(func(ctx context.Context, req pluginsdk.FetchRequest) (pluginsdk.FetchResult, error) {
			if !strings.Contains(req.URL, "/api/v4/merge_requests") {
				return pluginsdk.FetchResult{Status: http.StatusNotFound, Body: `{}`}, nil
			}
			fetchCalls.Add(1)
			if startedCnt.Add(1) == 3 {
				close(allThreeStarted)
			}
			select {
			case <-releaseFetch:
			case <-ctx.Done():
				inFlightCanceled.Store(true)
				return pluginsdk.FetchResult{}, ctx.Err()
			}
			if strings.Contains(req.URL, "reviewer_username=") {
				return pluginsdk.FetchResult{
					Status: http.StatusOK,
					Body:   `[{"iid":88,"title":"Survive tab switch","state":"opened","source_branch":"feat/bg","target_branch":"main","web_url":"https://git.internal.example/team/app/-/merge_requests/88","references":{"full":"team/app!88"},"author":{"username":"bob"},"updated_at":"2026-12-22T10:00:00Z"}]`,
				}, nil
			}
			return pluginsdk.FetchResult{Status: http.StatusOK, Body: `[]`}, nil
		}),
	}
	opts = append(opts, newTrackedSecretHandlers(&sealCalls, &unsealCalls)...)
	h := plugintest.New(t, srv, opts...)

	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: PageSidebarSlotID,
		SlotID:    PageSidebarSlotID,
		Kind:      pluginapi.UISlotPageSidebar,
		MountSeq:  1,
	}); err != nil {
		t.Fatalf("MountUI seq=1 failed: %v", err)
	}

	firstErrCh := make(chan error, 1)
	go func() {
		_, err := h.CallUIRPC(pluginapi.UIRPCRequest{
			SurfaceID: PageSidebarSlotID,
			Method:    pluginapi.DiffWorkspaceRPCList,
			Args:      json.RawMessage(`{}`),
		})
		firstErrCh <- err
	}()

	// GitLab 三组查询必须并发发出，否则 3 个阻塞通道无法全部到达。
	select {
	case <-allThreeStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("GitLab 三组列表请求应并发启动，实际到达=%d", startedCnt.Load())
	}

	// 模拟用户切去其他页面导致侧栏卸载：旧 RPC 等待立刻退出，但后台单飞刷新不得被取消，且 AccountErrors 保持干净。
	if err := h.UnmountUI(pluginapi.UIUnmountBody{
		SurfaceID: PageSidebarSlotID,
		MountSeq:  1,
		Reason:    "view_unmounted",
	}); err != nil {
		t.Fatalf("UnmountUI seq=1 failed: %v", err)
	}
	select {
	case err := <-firstErrCh:
		if err == nil {
			t.Fatal("卸载后旧 diff_workspace.list 调用应退出等待")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待旧 diff_workspace.list 退出超时")
	}
	if inFlightCanceled.Load() {
		t.Fatal("切离页面卸载侧栏绝不得取消正在执行的后台单飞刷新")
	}

	acctRaw, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsList,
		Args:      json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("pr.accounts.list failed: %v", err)
	}
	var acctResp accountsListResponse
	if err := json.Unmarshal(acctRaw.Result, &acctResp); err != nil {
		t.Fatalf("decode accounts list failed: %v", err)
	}
	if len(acctResp.AccountErrors) != 0 {
		t.Fatalf("切页取消绝不得污染 AccountErrors，got=%+v", acctResp.AccountErrors)
	}

	// 用户切回 PR 页：新 diff_workspace.list 必须 join 同一个在途单飞刷新，零重复远端请求。
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: PageSidebarSlotID,
		SlotID:    PageSidebarSlotID,
		Kind:      pluginapi.UISlotPageSidebar,
		MountSeq:  2,
	}); err != nil {
		t.Fatalf("MountUI seq=2 failed: %v", err)
	}

	type listOut struct {
		resp pluginapi.UIRPCResponse
		err  error
	}
	secondOutCh := make(chan listOut, 1)
	go func() {
		resp, callErr := h.CallUIRPC(pluginapi.UIRPCRequest{
			SurfaceID: PageSidebarSlotID,
			Method:    pluginapi.DiffWorkspaceRPCList,
			Args:      json.RawMessage(`{}`),
		})
		secondOutCh <- listOut{resp: resp, err: callErr}
	}()

	close(releaseFetch)

	var out listOut
	select {
	case out = <-secondOutCh:
	case <-time.After(3 * time.Second):
		t.Fatal("切回后 join 在途单飞刷新超时")
	}
	if out.err != nil {
		t.Fatalf("切回后 diff_workspace.list 失败: %v", out.err)
	}
	var listResp pluginapi.DiffWorkspaceListResponse
	if err := json.Unmarshal(out.resp.Result, &listResp); err != nil {
		t.Fatalf("decode list failed: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].Number != 88 {
		t.Fatalf("期望返回后台单飞刷新结果 MR #88，got=%+v", listResp.Items)
	}
	if got := fetchCalls.Load(); got != 3 {
		t.Fatalf("切回重入应复用在途单飞刷新（共 3 次分组请求），实际=%d", got)
	}
}

func TestSnapshotCacheRestoresOnRestartAndPurgesOnDisable(t *testing.T) {
	const (
		pat    = "ghp_snapshot_cache_secret_1234567890"
		acctID = "acc-cache-1"
	)
	seededAcct := Account{
		ID:       acctID,
		Platform: PlatformGitHub,
		BaseURL:  "https://github.com",
		Label:    "Work",
		Username: "alice",
		Enabled:  true,
	}
	sealedVal := testCustomSealPrefix + base64.StdEncoding.EncodeToString([]byte(pat))

	// 1. 首次运行拉取一次并落盘脱敏 snapshot_cache 到 KV。
	var seal1, unseal1 atomic.Int32
	srv1, _ := NewServer(pluginapi.Identity{})
	opts1 := []plugintest.Option{
		plugintest.WithAllCapabilities(),
		plugintest.WithStore(map[string]any{
			accountsKVKey:          accountsKVDoc{Version: 1, Accounts: []Account{seededAcct}},
			SealedTokenKey(acctID): sealedVal,
		}),
		plugintest.WithFetchHandler(func(_ context.Context, req pluginsdk.FetchRequest) (pluginsdk.FetchResult, error) {
			if strings.Contains(req.URL, "review-requested") {
				return pluginsdk.FetchResult{
					Status: http.StatusOK,
					Body:   `{"items":[{"number":77,"title":"Cached PR","state":"open","updated_at":"2026-12-20T08:00:00Z","html_url":"https://github.com/acme/repo/pull/77","repository_url":"https://api.github.com/repos/acme/repo","user":{"login":"bob"}}]}`,
				}, nil
			}
			return pluginsdk.FetchResult{Status: http.StatusOK, Body: `{"items":[]}`}, nil
		}),
	}
	opts1 = append(opts1, newTrackedSecretHandlers(&seal1, &unseal1)...)
	h1 := plugintest.New(t, srv1, opts1...)

	if _, err := h1.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCList,
		Args:      json.RawMessage(`{"refresh":true}`),
	}); err != nil {
		t.Fatalf("initial refresh failed: %v", err)
	}
	rawSnap, ok := h1.StoreValue(snapshotCacheKVKey)
	if !ok || !strings.Contains(string(rawSnap), "Cached PR") || strings.Contains(string(rawSnap), pat) {
		t.Fatalf("KV snapshot_cache 应持久化脱敏摘要且绝不含明文 PAT，ok=%v raw=%s", ok, string(rawSnap))
	}

	// 2. 用同一份 KV 构造全新实例模拟冷重启：启动期零解密，首次非刷新 list 零外网请求即秒返缓存条目。
	var snapDoc snapshotCacheKVDoc
	if err := json.Unmarshal(rawSnap, &snapDoc); err != nil {
		t.Fatalf("decode snapshot_cache failed: %v", err)
	}
	var seal2, unseal2, fetch2 atomic.Int32
	srv2, _ := NewServer(pluginapi.Identity{})
	opts2 := []plugintest.Option{
		plugintest.WithAllCapabilities(),
		plugintest.WithStore(map[string]any{
			accountsKVKey:          accountsKVDoc{Version: 1, Accounts: []Account{seededAcct}},
			SealedTokenKey(acctID): sealedVal,
			snapshotCacheKVKey:     snapDoc,
		}),
		plugintest.WithFetchHandler(func(_ context.Context, _ pluginsdk.FetchRequest) (pluginsdk.FetchResult, error) {
			fetch2.Add(1)
			return pluginsdk.FetchResult{Status: http.StatusOK, Body: `{"items":[]}`}, nil
		}),
	}
	opts2 = append(opts2, newTrackedSecretHandlers(&seal2, &unseal2)...)
	h2 := plugintest.New(t, srv2, opts2...)

	if unseal2.Load() != 0 {
		t.Fatalf("冷启动恢复快照缓存绝不得触发 secrets.unseal，实际=%d", unseal2.Load())
	}
	listRaw, err := h2.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCList,
		Args:      json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("cold start cached list failed: %v", err)
	}
	var listResp pluginapi.DiffWorkspaceListResponse
	if err := json.Unmarshal(listRaw.Result, &listResp); err != nil {
		t.Fatalf("decode cold list failed: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].Number != 77 || fetch2.Load() != 0 {
		t.Fatalf("冷启动应零网络秒返缓存 PR #77，items=%+v fetches=%d", listResp.Items, fetch2.Load())
	}

	// 3. 停用账号后必须同步清理 KV 中的该账号缓存，重启不再复活。
	if _, err := h2.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsSetEnabled,
		Args:      mustMarshalJSON(t, map[string]any{"id": acctID, "enabled": false}),
	}); err != nil {
		t.Fatalf("disable account failed: %v", err)
	}
	if rawAfter, stillFound := h2.StoreValue(snapshotCacheKVKey); stillFound && strings.Contains(string(rawAfter), "Cached PR") {
		t.Fatalf("停用账号后 snapshot_cache 不得保留该账号旧条目，raw=%s", string(rawAfter))
	}
}

func TestPartialAccountErrorPreservesCachedItemsAndSanitizesTimeout(t *testing.T) {
	const (
		pat    = "glpat-timeout-preserve-1234567890"
		acctID = "acc-gl-timeout"
	)
	seededAcct := Account{
		ID:       acctID,
		Platform: PlatformGitLab,
		BaseURL:  "https://private.git.example:9990",
		Label:    "Private GL",
		Username: "reviewer",
		Enabled:  true,
	}
	sealedVal := testCustomSealPrefix + base64.StdEncoding.EncodeToString([]byte(pat))

	var (
		sealCalls, unsealCalls atomic.Int32
		failTimeout            atomic.Bool
	)
	srv, _ := NewServer(pluginapi.Identity{})
	opts := []plugintest.Option{
		plugintest.WithAllCapabilities(),
		plugintest.WithStore(map[string]any{
			accountsKVKey:          accountsKVDoc{Version: 1, Accounts: []Account{seededAcct}},
			SealedTokenKey(acctID): sealedVal,
		}),
		plugintest.WithFetchHandler(func(_ context.Context, req pluginsdk.FetchRequest) (pluginsdk.FetchResult, error) {
			if failTimeout.Load() {
				return pluginsdk.FetchResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request timed out")
			}
			if strings.Contains(req.URL, "reviewer_username=") {
				return pluginsdk.FetchResult{
					Status: http.StatusOK,
					Body:   `[{"iid":19,"title":"Keep on transient failure","state":"opened","source_branch":"feat/keep","target_branch":"main","web_url":"https://private.git.example:9990/team/srv/-/merge_requests/19","references":{"full":"team/srv!19"},"author":{"username":"bob"},"updated_at":"2026-12-22T09:00:00Z"}]`,
				}, nil
			}
			return pluginsdk.FetchResult{Status: http.StatusOK, Body: `[]`}, nil
		}),
	}
	opts = append(opts, newTrackedSecretHandlers(&sealCalls, &unsealCalls)...)
	h := plugintest.New(t, srv, opts...)
	_ = h.EmitStateSync(pluginapi.StateSyncBody{
		Scope: pluginapi.StateScopeLocale,
		Data:  mustMarshalJSON(t, map[string]string{"locale": "zh-Hans"}),
	})

	// 1. 首次成功拉取 MR #19。
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCList,
		Args:      json.RawMessage(`{"refresh":true}`),
	}); err != nil {
		t.Fatalf("first refresh failed: %v", err)
	}

	// 2. 二次刷新遇超时：保留已有 MR #19，同时 AccountErrors 给出友好中文超时文案且绝不泄露内部 URL/查询参数。
	failTimeout.Store(true)
	listRaw, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCList,
		Args:      json.RawMessage(`{"refresh":true}`),
	})
	if err != nil {
		t.Fatalf("timeout refresh should preserve snapshot, got err=%v", err)
	}
	var listResp pluginapi.DiffWorkspaceListResponse
	if err := json.Unmarshal(listRaw.Result, &listResp); err != nil {
		t.Fatalf("decode list failed: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].Number != 19 {
		t.Fatalf("临时超时刷新必须保留旧列表条目 #19，got=%+v", listResp.Items)
	}

	acctRaw, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsList,
		Args:      json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("pr.accounts.list failed: %v", err)
	}
	var acctResp accountsListResponse
	if err := json.Unmarshal(acctRaw.Result, &acctResp); err != nil {
		t.Fatalf("decode accounts list failed: %v", err)
	}
	msg := acctResp.AccountErrors[acctID]
	if !strings.Contains(msg, "请求超时") || strings.Contains(msg, "private.git.example") || strings.Contains(msg, "reviewer_username") {
		t.Fatalf("超时账号错误应展示简洁中文提示且绝不暴露内部接口 URL/查询串，got=%q", msg)
	}
}
