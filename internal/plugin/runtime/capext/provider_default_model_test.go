// provider_default_model_test.go 验证 v2.7 provider.default_model（get/set）能力路由、参数校验与错误映射。
package capext

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

type fakeDefaultModelOps struct {
	modelID string
	setErr  error
}

func (f *fakeDefaultModelOps) GetDefaultModel(_ context.Context) (string, error) {
	return f.modelID, nil
}

func (f *fakeDefaultModelOps) SetDefaultModel(_ context.Context, modelID string) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.modelID = modelID
	return nil
}

func TestProviderDefaultModelCapability(t *testing.T) {
	ops := &fakeDefaultModelOps{modelID: "openai/gpt-5"}
	r := capimpl.New(capimpl.Config{})
	RegisterAll(r, Deps{DefaultModelOps: ops})

	caller := capgate.CallerIdentity{
		PluginID: "com.example.gateway",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapProviderDefaultModel},
		},
	}
	ctx := context.Background()

	// 1. get 返回当前全局默认模型。
	raw, err := r.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapProviderDefaultModel,
		Action:     pluginapi.ProviderDefaultModelActionGet,
		Payload:    json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("get default model failed: %v", err)
	}
	var got pluginapi.ProviderDefaultModelPayload
	if err := json.Unmarshal(raw, &got); err != nil || got.ModelID != "openai/gpt-5" {
		t.Fatalf("unexpected get result: data=%s err=%v", raw, err)
	}

	// 2. set 合法模型成功更新。
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapProviderDefaultModel,
		Action:     pluginapi.ProviderDefaultModelActionSet,
		Payload:    json.RawMessage(`{"modelId":"magpie/claude-sonnet"}`),
	}); err != nil {
		t.Fatalf("set default model failed: %v", err)
	}
	if ops.modelID != "magpie/claude-sonnet" {
		t.Fatalf("expected modelID updated to magpie/claude-sonnet, got %q", ops.modelID)
	}

	// 3. set 空 modelId 被拒绝。
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapProviderDefaultModel,
		Action:     pluginapi.ProviderDefaultModelActionSet,
		Payload:    json.RawMessage(`{"modelId":"   "}`),
	}); err == nil {
		t.Fatal("empty modelId must be rejected")
	}

	// 4. 非法 action 被 capgate 拦截。
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapProviderDefaultModel,
		Action:     "delete",
		Payload:    json.RawMessage(`{}`),
	}); err == nil {
		t.Fatal("invalid action must be rejected")
	}

	// 5. 后端返回错误时透传失败。
	ops.setErr = errors.New("model not found")
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapProviderDefaultModel,
		Action:     pluginapi.ProviderDefaultModelActionSet,
		Payload:    json.RawMessage(`{"modelId":"missing/model"}`),
	}); err == nil {
		t.Fatal("backend set error must propagate")
	}

	// 6. 未注入 DefaultModelOps 时返回 CodeUnsupported。
	rNoOps := capimpl.New(capimpl.Config{})
	RegisterAll(rNoOps, Deps{})
	if _, err := rNoOps.Invoke(ctx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapProviderDefaultModel,
		Action:     pluginapi.ProviderDefaultModelActionGet,
		Payload:    json.RawMessage(`{}`),
	}); err == nil {
		t.Fatal("missing DefaultModelOps must return error")
	}
}
