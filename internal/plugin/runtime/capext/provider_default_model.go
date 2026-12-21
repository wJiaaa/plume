// provider_default_model.go 注册并实现 v2.7 全局默认模型读写能力（provider.default_model）处理器。
package capext

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

// DefaultModelOps 抽象宿主侧读写全局默认模型的受控接口。
type DefaultModelOps interface {
	GetDefaultModel(ctx context.Context) (string, error)
	SetDefaultModel(ctx context.Context, modelID string) error
}

func registerProviderDefaultModelHandler(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	registerAudited(r, deps, pluginapi.CapProviderDefaultModel, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		if deps.DefaultModelOps == nil {
			return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "provider.default_model capability is not configured")
		}
		switch strings.ToLower(strings.TrimSpace(req.Action)) {
		case pluginapi.ProviderDefaultModelActionGet:
			cur, err := deps.DefaultModelOps.GetDefaultModel(ctx)
			return capimpl.MarshalResult(ctx, pluginapi.ProviderDefaultModelPayload{ModelID: strings.TrimSpace(cur)}, `{"modelId":""}`, err)
		case pluginapi.ProviderDefaultModelActionSet:
			var body pluginapi.ProviderDefaultModelPayload
			if err := capimpl.DecodePayload(req.Payload, &body); err != nil {
				return nil, err
			}
			target := strings.TrimSpace(body.ModelID)
			if target == "" {
				return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "modelId is required")
			}
			if err := deps.DefaultModelOps.SetDefaultModel(ctx, target); err != nil {
				return nil, capimpl.MapErr(ctx, err)
			}
			return capimpl.MarshalResult(ctx, pluginapi.ProviderDefaultModelPayload{ModelID: target}, "{}", nil)
		default:
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown provider.default_model action %q", req.Action))
		}
	})
}
