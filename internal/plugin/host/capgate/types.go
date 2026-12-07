// types.go 定义插件能力网关（capgate）的跨包共享身份、请求、路由与限流契约（零 internal/core 依赖）。
package capgate

import (
	"context"
	"encoding/json"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// CallerIdentity 描述发起 capability.request 的外部插件实时身份与清单权限范围。
type CallerIdentity struct {
	PluginID      string
	Generation    string
	Origin        string
	DirPath       string
	Capabilities  []pluginapi.CapabilityGrant
	Observe       pluginapi.StewardObserveScope
	Manage        pluginapi.StewardManageScope
	StewardActive bool
}

// Request 封装单次经宿主鉴权后的插件能力调用请求。
type Request struct {
	Caller     CallerIdentity
	Capability pluginapi.Capability
	Action     string
	CallID     string
	SessionID  string
	Payload    json.RawMessage
}

// Handler 处理单个能力域（或子动作）的受控代理请求，返回 JSON 编码结果载荷。
type Handler func(ctx context.Context, req Request) (json.RawMessage, error)

// Router 是宿主传输层与能力实装层之间的解耦能力路由接口。
type Router interface {
	Invoke(ctx context.Context, req Request) (json.RawMessage, error)
}

// QuotaConfig 配置每插件滑动窗口能力调用限流阈值。
type QuotaConfig struct {
	MaxRequests int
	Window      time.Duration
}
