# Go 原生二进制轨道（`runtime: "native-bin"` + `pkg/pluginsdk` v2.13）完整参考

## 1. 纯标准库契约子模块 `github.com/wJiaaa/plume/pkg`

- Go 最低版本 `1.22.0`，**零第三方依赖、零 cgo、零图形库**；
- 构建与测试时一律显式指定 `GOWORK=off` 和 `CGO_ENABLED=0`：
  - `pkg/pluginapi`：Manifest v2 严格解析（含声明式 `RoleDecl`）、JSON Schema 校验、**38** 个 `Op`、**18** 个 `Code`、**61** 个 `Capability`、**10** 个会话级 `EventHook`、**5** 个定向 `HostCallback`、**14** 个 `TelemetrySource`、强类型 `SessionLiveFrame`、最小视图/命名空间补丁 `ModelContextView`/`ModelContextPatch` 与单行 LF-JSON 帧编解码（协议版本 **`V2_13Range`** `[2.13, 2.13]`）；
  - `pkg/pluginsdk`：四通道并发 `Server`（`pluginsdk.New`，默认 `V2_13Range`）、双向取消与类型化 `ToolRun` / `Host` 客户端；
  - `pkg/pluginsdk/plugintest`：基于 `io.Pipe` 直连真实线协议的纯内存假宿主 `Harness`（含 `InvokeHostCallback`、`EmitHook`、`EmitSessionLive`）；
  - `pkg/uischema`：原生轻槽位声明式文档树（16 个轻槽位、13 种轻量节点、64 KiB 单一预算）、`ToolLineRule` 与 `HostAction` 校验。

## 2. 最小 Go 插件入口与四轨契约注册（`main.go`）

```go
package main

import (
	"context"
	"encoding/json"
	"log"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func main() {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.hello-go",
		Version: "0.1.0",
		API:     pluginapi.V2_13Range,
	})
	schema := json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"path":{"type":"string"}},"required":["path"]}`)
	if err := srv.Tool("inspect_file", schema, func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		var in struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(run.Call.Input, &in); err != nil {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid input")
		}
		_ = run.ProgressMessage(ctx, "正在读取工作区文件...")
		f, err := run.Workspace().Read(ctx, in.Path)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Content: f.Content}, nil
	}); err != nil {
		log.Fatal(err)
	}

	// 1) hook.intercept（request）：按唯一 (hook, phase) 矩阵注册，如 model.context 裁剪 allowTools。
	_ = srv.OnIntercept(pluginapi.InterceptModelContext, pluginapi.PhaseBefore, func(
		ctx context.Context,
		req pluginapi.HookInterceptRequest,
		host *pluginsdk.Host,
	) (pluginapi.HookInterceptResponse, error) {
		// 可选返回 allowTools 单向收紧本步可用工具集合（空数组 [] 表示清空工具表）。
		return pluginapi.HookInterceptResponse{}, nil
	})

	// 2) host.callback（request）：须在 manifest.callbacks 中声明对应枚举与配套能力。
	_ = srv.OnAlarm(func(ctx context.Context, ev pluginapi.AlarmFiredPayload, host *pluginsdk.Host) error {
		return nil
	})
	_ = srv.OnNotificationClicked(func(ctx context.Context, ev pluginapi.NotificationClickedPayload, host *pluginsdk.Host) error {
		return nil
	})
	_ = srv.OnShortcut(func(ctx context.Context, ev pluginapi.ShortcutTriggeredEvent, host *pluginsdk.Host) error {
		return nil
	})
	_ = srv.OnTurnRecovered(func(ctx context.Context, req pluginapi.HostCallbackRequest, ev pluginapi.TurnRecoveredPayload, host *pluginsdk.Host) error {
		return nil
	})
	_ = srv.OnAppQuitting(func(ctx context.Context, host *pluginsdk.Host) error {
		return host.Store().Set(ctx, "last_clean_exit", true)
	})

	// 3) hook.event（notify）：仅接收 10 类必带 sessionId 的会话事件；归档事件须显式校验 Archived 布尔值。
	_ = srv.OnHook(string(pluginapi.EventSessionArchived), func(ctx context.Context, ev pluginapi.HookEvent) error {
		p, err := pluginapi.DecodeSessionArchivedPayload(ev)
		if err != nil || !p.Archived {
			return err // archived=false 为取消归档，严禁误删会话状态
		}
		return nil
	})

	// 4) session.live（notify）：消费强类型状态头，按每会话单调 Seq 过滤旧快照。
	var seqMu sync.Mutex
	lastSeq := map[string]uint64{}
	_ = srv.OnSessionLive(func(ctx context.Context, frame pluginapi.SessionLiveFrame) error {
		seqMu.Lock()
		defer seqMu.Unlock()
		if frame.Seq > 0 && frame.Seq <= lastSeq[frame.SessionID] {
			return nil
		}
		lastSeq[frame.SessionID] = frame.Seq
		return nil
	})

	if err := srv.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
```

## 3. 纯内存假宿主单测（`main_test.go`）

```go
package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestInspectFileAndEvents(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.hello-go",
		Version: "0.1.0",
		API:     pluginapi.V2_13Range,
	})
	// 注册工具、回调、钩子与实时观察后使用 plugintest.New 直连真实线协议：
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(pluginapi.CapWorkspaceRead),
		plugintest.WithWorkspaceFiles(map[string]string{"hello.txt": "world"}),
	)
	_ = h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		EventID:   "ev-1",
		SessionID: "sess-1",
		Payload:   json.RawMessage(`{"archived":false}`),
	})
	_ = h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID: "sess-1",
		Seq:       1,
		Phase:     pluginapi.LivePhaseStreaming,
		Running:   true,
	})
	_ = h.InvokeHostCallback(context.Background(), pluginapi.HostCallbackRequest{
		Name:    pluginapi.CallbackAppQuitting,
		EventID: "cb-quit-1",
	})
}
```

## 4. `plume-plugin` CLI 常用命令（默认 `~/.plume-mygo/bin/plume-plugin`）

```bash
PLUME_CLI="${PLUME_MYGO_HOME:-$HOME/.plume-mygo}/bin/plume-plugin"

# 初始化 Go 插件脚手架
"$PLUME_CLI" init --id com.example.hello-go --name "Hello Go" ./com.example.hello-go

# 运行 plugintest 单元测试（自动注入 GOWORK=off CGO_ENABLED=0）
"$PLUME_CLI" test ./com.example.hello-go

# 零 cgo 构建当前平台二进制并自动回写 manifest.json SHA-256 与 dist/build.json
"$PLUME_CLI" build ./com.example.hello-go

# 严格核验清单、产物哈希与无软链约束
"$PLUME_CLI" check ./com.example.hello-go

# 原子安装到 <DataDir>/local-plugins/<id>（或用 dev 一键构建并安装）
"$PLUME_CLI" install ./com.example.hello-go
"$PLUME_CLI" dev ./com.example.hello-go
```
