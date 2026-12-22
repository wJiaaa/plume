// store_service_test.go 验证 secrets.seal/unseal 账号全生命周期、停用拒读令牌、KV 持久化、已读剪枝与工作区仓库置顶匹配。
package pullrequests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const testCustomSealPrefix = "mock-kms-v1:"

func newTrackedSecretHandlers(sealCalls, unsealCalls *atomic.Int32) []plugintest.Option {
	return []plugintest.Option{
		plugintest.WithCapabilityHandler(pluginapi.CapSecretsSeal, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			sealCalls.Add(1)
			var in struct {
				Plaintext string `json:"plaintext"`
			}
			if err := json.Unmarshal(req.Payload, &in); err != nil {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "bad seal")
			}
			b, _ := json.Marshal(map[string]string{
				"sealed": testCustomSealPrefix + base64.StdEncoding.EncodeToString([]byte(in.Plaintext)),
			})
			return pluginapi.CapabilityResult{Data: b}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapSecretsUnseal, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			unsealCalls.Add(1)
			var in struct {
				Sealed string `json:"sealed"`
			}
			if err := json.Unmarshal(req.Payload, &in); err != nil || !strings.HasPrefix(in.Sealed, testCustomSealPrefix) {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "bad unseal")
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(in.Sealed, testCustomSealPrefix))
			if err != nil {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "corrupt sealed")
			}
			b, _ := json.Marshal(map[string]string{"plaintext": string(raw)})
			return pluginapi.CapabilityResult{Data: b}, nil
		}),
	}
}

func latestDocForSlot(t *testing.T, h *plugintest.Harness, slot uischema.SlotKind) (uischema.Document, []byte) {
	t.Helper()
	pubs := h.PublishedUIs()
	for i := len(pubs) - 1; i >= 0; i-- {
		if len(pubs[i].Document) == 0 {
			continue
		}
		doc, err := uischema.DecodeDocument(pubs[i].Document)
		if err != nil {
			t.Fatalf("DecodeDocument failed for surface %q: %v", pubs[i].SurfaceID, err)
		}
		if doc.Slot == slot {
			return doc, pubs[i].Document
		}
	}
	t.Fatalf("no published document found for slot %q", slot)
	return uischema.Document{}, nil
}

func TestSecretsLifecycleVerifyBeforeSaveAndDisableBlocksUnseal(t *testing.T) {
	const rawPAT = "ghp_lifecycle_secret_1234567890abcdef"
	var sealCalls, unsealCalls atomic.Int32
	var verifyAllow atomic.Bool

	srv, _ := NewServer(pluginapi.Identity{})
	opts := []plugintest.Option{
		plugintest.WithAllCapabilities(),
		plugintest.WithFetchHandler(func(_ context.Context, req pluginsdk.FetchRequest) (pluginsdk.FetchResult, error) {
			if strings.HasSuffix(req.URL, "/user") {
				if !verifyAllow.Load() {
					return pluginsdk.FetchResult{
						Status: http.StatusUnauthorized,
						Body:   `{"message":"bad credentials ` + rawPAT + `"}`,
					}, nil
				}
				return pluginsdk.FetchResult{
					Status: http.StatusOK,
					Body:   `{"login":"octocat","name":"Octo Cat"}`,
				}, nil
			}
			if strings.Contains(req.URL, "/search/issues") {
				return pluginsdk.FetchResult{Status: http.StatusOK, Body: `{"items":[]}`}, nil
			}
			return pluginsdk.FetchResult{Status: http.StatusNotFound, Body: `{}`}, nil
		}),
	}
	opts = append(opts, newTrackedSecretHandlers(&sealCalls, &unsealCalls)...)
	h := plugintest.New(t, srv, opts...)

	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: settingsSlotID,
		SlotID:    settingsSlotID,
		Kind:      pluginapi.UISlotNativeSettings,
		MountSeq:  1,
	}); err != nil {
		t.Fatalf("MountUI settings failed: %v", err)
	}

	// 1. 先验后存：Verify 失败时，绝不调用 secrets.seal，绝不写入 KV，且报错绝不含明文 PAT。
	_, failErr := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsSave,
		Args: mustMarshalJSON(t, map[string]any{
			"platform": string(PlatformGitHub),
			"baseUrl":  "https://github.com",
			"label":    "Work",
			"token":    rawPAT,
			"enabled":  true,
		}),
	})
	if failErr == nil {
		t.Fatal("Verify 失败时 pr.accounts.save 必须返回错误")
	}
	if sealCalls.Load() != 0 {
		t.Fatalf("Verify 失败时绝不能调用 secrets.seal，实际=%d", sealCalls.Load())
	}
	if _, found := h.StoreValue(accountsKVKey); found {
		t.Fatal("Verify 失败时绝不能将账号写入 KV")
	}
	if strings.Contains(failErr.Error(), rawPAT) {
		t.Fatalf("Verify 失败后的错误泄露明文 PAT：%v", failErr)
	}

	// 2. Verify 通过后经 secrets.seal 加密落盘，accounts、sealed_token 与 RPC 响应均不含明文。
	verifyAllow.Store(true)
	saveResp, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsSave,
		Args: mustMarshalJSON(t, map[string]any{
			"platform": string(PlatformGitHub),
			"baseUrl":  "https://github.com",
			"label":    "Work",
			"token":    rawPAT,
			"enabled":  true,
		}),
	})
	if err != nil {
		t.Fatalf("pr.accounts.save failed: %v", err)
	}
	if sealCalls.Load() != 1 {
		t.Fatalf("Verify 通过后应恰好调用 1 次 secrets.seal，实际=%d", sealCalls.Load())
	}
	if strings.Contains(string(saveResp.Result), rawPAT) || strings.Contains(string(saveResp.Result), testCustomSealPrefix) {
		t.Fatalf("账号 RPC 响应严禁回显明文或密文令牌：%s", string(saveResp.Result))
	}
	rawAccts, found := h.StoreValue(accountsKVKey)
	if !found || strings.Contains(string(rawAccts), rawPAT) {
		t.Fatalf("KV accounts 必须存在且严禁含明文 PAT：%s", string(rawAccts))
	}
	var acctDoc accountsKVDoc
	if err := json.Unmarshal(rawAccts, &acctDoc); err != nil || len(acctDoc.Accounts) != 1 {
		t.Fatalf("decode KV accounts failed: %+v err=%v", acctDoc, err)
	}
	acctID := acctDoc.Accounts[0].ID
	rawSealed, hasSealed := h.StoreValue(SealedTokenKey(acctID))
	if !hasSealed || !strings.Contains(string(rawSealed), testCustomSealPrefix) || strings.Contains(string(rawSealed), rawPAT) {
		t.Fatalf("KV 令牌键必须仅存密文且不含明文：%s", string(rawSealed))
	}

	// 3. 停用账号后，刷新列表与工具查询均严禁调用 secrets.unseal。
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsSetEnabled,
		Args: mustMarshalJSON(t, map[string]any{
			"id":      acctID,
			"enabled": false,
		}),
	}); err != nil {
		t.Fatalf("disable account failed: %v", err)
	}
	beforeUnseal := unsealCalls.Load()
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCList,
		Args:      json.RawMessage(`{"refresh":true}`),
	}); err != nil {
		t.Fatalf("list while disabled failed: %v", err)
	}
	toolRes, err := h.CallTool(ToolReadPullRequest, map[string]any{
		"account_id": acctID,
		"repo":       "org/app",
		"number":     1,
	})
	if err != nil || !toolRes.Result.IsError {
		t.Fatalf("disabled account read_pull_request should return tool error, got res=%+v err=%v", toolRes.Result, err)
	}
	if unsealCalls.Load() != beforeUnseal {
		t.Fatalf("停用账号期间严禁触发 secrets.unseal，before=%d after=%d", beforeUnseal, unsealCalls.Load())
	}

	// 4. 删除账号必须同步删除 KV 密文键，且全过程不得发布任何旧 native_settings 声明式文档。
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsDelete,
		Args:      mustMarshalJSON(t, map[string]any{"id": acctID}),
	}); err != nil {
		t.Fatalf("delete account failed: %v", err)
	}
	if _, stillHasSealed := h.StoreValue(SealedTokenKey(acctID)); stillHasSealed {
		t.Fatal("删除账号后必须同步清除 KV 中的密文令牌")
	}
	for _, pub := range h.PublishedUIs() {
		if len(pub.Document) == 0 {
			continue
		}
		doc, err := uischema.DecodeDocument(pub.Document)
		if err != nil {
			t.Fatalf("DecodeDocument failed: %v", err)
		}
		if doc.Slot == uischema.SlotNativeSettings {
			t.Fatalf("native_settings 不得发布旧声明式文档: %s", string(pub.Document))
		}
	}
}

func TestWorkspaceOriginPinningAndReadStatePersistencePrune(t *testing.T) {
	const pat = "ghp_pinning_secret_1234567890abcdef"
	const acctID = "acc-pin1"
	var firstFetchDone atomic.Bool

	seededAcct := Account{
		ID:       acctID,
		Platform: PlatformGitHub,
		BaseURL:  "https://github.com",
		Label:    "Main",
		Username: "alice",
		Enabled:  true,
	}
	sealedVal := testCustomSealPrefix + base64.StdEncoding.EncodeToString([]byte(pat))

	var sealCalls, unsealCalls atomic.Int32
	srv, _ := NewServer(pluginapi.Identity{})
	opts := []plugintest.Option{
		plugintest.WithAllCapabilities(),
		plugintest.WithStore(map[string]any{
			accountsKVKey:          accountsKVDoc{Version: 1, Accounts: []Account{seededAcct}},
			SealedTokenKey(acctID): sealedVal,
		}),
		plugintest.WithGitHandler(func(_ context.Context, req pluginsdk.GitRequest) (pluginsdk.GitResult, error) {
			if req.Op == "remote" {
				return pluginsdk.GitResult{Output: "git@github.com:acme/current-repo.git\n", Branch: "feat/pin"}, nil
			}
			return pluginsdk.GitResult{Branch: "feat/pin"}, nil
		}),
		plugintest.WithFetchHandler(func(_ context.Context, req pluginsdk.FetchRequest) (pluginsdk.FetchResult, error) {
			if strings.Contains(req.URL, "/search/issues") {
				if strings.Contains(req.URL, "review-requested") {
					if firstFetchDone.Load() {
						// 二次刷新移除 #101，验证 Prune 清理历史已读键。
						return pluginsdk.FetchResult{
							Status: 200,
							Body: `{"items":[` +
								`{"number":202,"title":"Current repo PR","state":"open","updated_at":"2026-12-10T08:00:00Z","html_url":"https://github.com/acme/current-repo/pull/202","repository_url":"https://api.github.com/repos/acme/current-repo","user":{"login":"bob"}}` +
								`]}`,
						}, nil
					}
					return pluginsdk.FetchResult{
						Status: 200,
						Body: `{"items":[` +
							`{"number":101,"title":"Newer other repo PR","state":"open","updated_at":"2026-12-12T10:00:00Z","html_url":"https://github.com/acme/other/pull/101","repository_url":"https://api.github.com/repos/acme/other","user":{"login":"bob"}},` +
							`{"number":202,"title":"Older current repo PR","state":"open","updated_at":"2026-12-10T08:00:00Z","html_url":"https://github.com/acme/current-repo/pull/202","repository_url":"https://api.github.com/repos/acme/current-repo","user":{"login":"bob"}}` +
							`]}`,
					}, nil
				}
				return pluginsdk.FetchResult{Status: 200, Body: `{"items":[]}`}, nil
			}
			return pluginsdk.FetchResult{Status: 404, Body: `{}`}, nil
		}),
	}
	opts = append(opts, newTrackedSecretHandlers(&sealCalls, &unsealCalls)...)
	h := plugintest.New(t, srv, opts...)

	// 启动期仅加载元数据，绝不主动 unseal。
	if unsealCalls.Load() != 0 {
		t.Fatalf("启动期不应调用 secrets.unseal，实际=%d", unsealCalls.Load())
	}

	// 1. diff_workspace.list 应将匹配当前工作区 origin 的 #202 置顶（尽管 #101 更新时间更新）。
	listRaw, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCList,
		Args:      json.RawMessage(`{"refresh":true}`),
	})
	if err != nil {
		t.Fatalf("diff_workspace.list failed: %v", err)
	}
	var listResp pluginapi.DiffWorkspaceListResponse
	if err := json.Unmarshal(listRaw.Result, &listResp); err != nil {
		t.Fatalf("decode list failed: %v", err)
	}
	if len(listResp.Items) != 2 || listResp.Items[0].Number != 202 || listResp.Items[0].Meta["currentRepo"] != "true" {
		t.Fatalf("当前仓库 PR #202 应置顶并带 currentRepo=true，got=%+v", listResp.Items)
	}

	// 2. 标记 #101 为已读并验证写入 KV；再执行二次刷新移除 #101，验证 Prune 剪枝过期已读键。
	otherID := listResp.Items[1].ID
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCAction,
		Args:      mustMarshalJSON(t, pluginapi.DiffWorkspaceActionRequest{ItemID: otherID, ActionID: dwActionMarkRead}),
	}); err != nil {
		t.Fatalf("mark_read failed: %v", err)
	}
	rawRead1, ok := h.StoreValue(readStateKVKey)
	if !ok || !strings.Contains(string(rawRead1), "acme/other#101") {
		t.Fatalf("expected #101 persisted in read_state KV, got=%s ok=%v", string(rawRead1), ok)
	}

	firstFetchDone.Store(true)
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCList,
		Args:      json.RawMessage(`{"refresh":true}`),
	}); err != nil {
		t.Fatalf("second refresh failed: %v", err)
	}
	rawRead2, _ := h.StoreValue(readStateKVKey)
	if strings.Contains(string(rawRead2), "acme/other#101") {
		t.Fatalf("Prune 应清理已消失 PR #101 的历史已读键，got=%s", string(rawRead2))
	}
}

func TestRedactTextPreservesPlainTokenStatusWords(t *testing.T) {
	// 正常英文状态词不得被误判为认证头凭据而替换成 [secret]。
	plainCases := []string{
		"pullrequests: token unavailable: permission_denied: secret cannot be unsealed",
		"token expired while refreshing pull requests",
	}
	for _, tc := range plainCases {
		got := RedactText(tc)
		if got != tc {
			t.Fatalf("正常报错文本被误脱敏：in=%q got=%q", tc, got)
		}
	}

	// 真实凭据形态（Authorization: token ... / KV token=... / Bearer / 已知前缀 / 活跃 PAT）仍须全量脱敏。
	secretCases := []struct {
		input  string
		active string
		secret string
	}{
		{input: "Authorization: token gitea_secret_12345", secret: "gitea_secret_12345"},
		{input: "token=plain_secret_value_123", secret: "plain_secret_value_123"},
		{input: "Bearer tok_secret_abcdef12", secret: "tok_secret_abcdef12"},
		{input: "bad token ghp_1234567890abcdef1234", secret: "ghp_1234567890abcdef1234"},
		{input: "bad token custom_raw_pat_9988", active: "custom_raw_pat_9988", secret: "custom_raw_pat_9988"},
	}
	for _, tc := range secretCases {
		got := RedactText(tc.input, tc.active)
		if strings.Contains(got, tc.secret) || !strings.Contains(got, RedactedPlaceholder) {
			t.Fatalf("真实凭据未被脱敏：in=%q got=%q", tc.input, got)
		}
	}
}

func TestUnsealPermissionDeniedFriendlyGuidanceAndClearOnResave(t *testing.T) {
	const (
		acctID       = "acc-unseal"
		oldCipher    = "plume-sealed:v1:old-keychain-cipher"
		freshPAT     = "ghp_fresh_resaved_token_1234567890"
		freshEncoded = testCustomSealPrefix + "fresh"
	)

	seededAcct := Account{
		ID:       acctID,
		Platform: PlatformGitHub,
		BaseURL:  "https://github.com",
		Label:    "Work",
		Username: "alice",
		Enabled:  true,
	}

	makeHarness := func(locale string) *plugintest.Harness {
		srv, _ := NewServer(pluginapi.Identity{})
		opts := []plugintest.Option{
			plugintest.WithAllCapabilities(),
			plugintest.WithStore(map[string]any{
				accountsKVKey:          accountsKVDoc{Version: 1, Accounts: []Account{seededAcct}},
				SealedTokenKey(acctID): oldCipher,
			}),
			plugintest.WithCapabilityHandler(pluginapi.CapSecretsSeal, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
				raw, _ := json.Marshal(map[string]string{"sealed": freshEncoded})
				return pluginapi.CapabilityResult{Data: raw}, nil
			}),
			plugintest.WithCapabilityHandler(pluginapi.CapSecretsUnseal, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
				var in struct {
					Sealed string `json:"sealed"`
				}
				_ = json.Unmarshal(req.Payload, &in)
				if in.Sealed == freshEncoded {
					raw, _ := json.Marshal(map[string]string{"plaintext": freshPAT})
					return pluginapi.CapabilityResult{Data: raw}, nil
				}
				return pluginapi.CapabilityResult{}, pluginapi.NewError(
					pluginapi.CodePermissionDenied,
					"secret cannot be unsealed (master key changed, missing, or owned by another plugin)",
				)
			}),
			plugintest.WithFetchHandler(func(_ context.Context, req pluginsdk.FetchRequest) (pluginsdk.FetchResult, error) {
				if strings.HasSuffix(req.URL, "/user") {
					return pluginsdk.FetchResult{Status: 200, Body: `{"login":"alice","name":"Alice"}`}, nil
				}
				if strings.Contains(req.URL, "/search/issues") {
					return pluginsdk.FetchResult{Status: 200, Body: `{"items":[]}`}, nil
				}
				return pluginsdk.FetchResult{Status: 404, Body: `{}`}, nil
			}),
		}
		h := plugintest.New(t, srv, opts...)
		if locale != "" {
			if err := h.EmitStateSync(pluginapi.StateSyncBody{
				Scope: pluginapi.StateScopeLocale,
				Data:  mustMarshalJSON(t, map[string]string{"locale": locale}),
			}); err != nil {
				t.Fatalf("EmitStateSync locale(%q) failed: %v", locale, err)
			}
		}
		return h
	}

	// 1. 中文界面：解封失败应给出可操作中文提示，绝不透出 token [secret] 或原始 permission_denied。
	zhH := makeHarness("zh-CN")
	if _, err := zhH.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCList,
		Args:      json.RawMessage(`{"refresh":true}`),
	}); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	listRaw, err := zhH.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsList,
		Args:      json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("pr.accounts.list failed: %v", err)
	}
	var listResp accountsListResponse
	if err := json.Unmarshal(listRaw.Result, &listResp); err != nil {
		t.Fatalf("decode accounts list: %v", err)
	}
	zhErr := listResp.AccountErrors[acctID]
	if !strings.Contains(zhErr, "设置 › 代码托管") || strings.Contains(zhErr, "[secret]") || strings.Contains(zhErr, "permission_denied") {
		t.Fatalf("中文解封失败应给出重填 PAT 引导，got=%q", zhErr)
	}

	toolRes, err := zhH.CallTool(ToolReadPullRequest, map[string]any{
		"account_id": acctID,
		"repo":       "org/app",
		"number":     1,
	})
	if err != nil || !toolRes.Result.IsError || !strings.Contains(toolRes.Result.Content, "设置 › 代码托管") {
		t.Fatalf("工具读取遇解封失败也应给出清晰中文引导，got res=%+v err=%v", toolRes.Result, err)
	}

	// 2. 重填新 PAT 验证并保存（同地址、同用户名）：返回结果应立即清掉旧 AccountErrors，随后刷新零错误。
	saveRaw, err := zhH.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsSave,
		Args: mustMarshalJSON(t, map[string]any{
			"id":       acctID,
			"platform": string(PlatformGitHub),
			"baseUrl":  "https://github.com",
			"label":    "Work",
			"token":    freshPAT,
			"enabled":  true,
		}),
	})
	if err != nil {
		t.Fatalf("re-save account with fresh PAT failed: %v", err)
	}
	var saveResp accountsListResponse
	if err := json.Unmarshal(saveRaw.Result, &saveResp); err != nil {
		t.Fatalf("decode save resp: %v", err)
	}
	if saveResp.AccountErrors[acctID] != "" {
		t.Fatalf("重填有效 PAT 保存后应立即清空该账号旧错误，got=%+v", saveResp.AccountErrors)
	}

	// 3. 英文界面：给出英文可操作引导。
	enH := makeHarness("en-US")
	if _, err := enH.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: RailPageID,
		Method:    pluginapi.DiffWorkspaceRPCList,
		Args:      json.RawMessage(`{"refresh":true}`),
	}); err != nil {
		t.Fatalf("en refresh failed: %v", err)
	}
	enRaw, err := enH.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: settingsSlotID,
		Method:    rpcAccountsList,
		Args:      json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("en accounts list failed: %v", err)
	}
	var enResp accountsListResponse
	if err := json.Unmarshal(enRaw.Result, &enResp); err != nil {
		t.Fatalf("decode en accounts list: %v", err)
	}
	enErr := enResp.AccountErrors[acctID]
	if !strings.Contains(enErr, "Settings > Code Hosting") || strings.Contains(enErr, "[secret]") {
		t.Fatalf("英文解封失败应给出清晰英文引导，got=%q", enErr)
	}
}

func mustMarshalJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return b
}
