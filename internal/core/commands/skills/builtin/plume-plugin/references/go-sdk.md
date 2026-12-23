# Go 原生二进制轨道（`runtime: "native-bin"` + `pkg/pluginsdk`）完整参考

## 1. 纯标准库契约子模块 `github.com/wJiaaa/plume/pkg`

- Go 最低版本 `1.22.0`，**零第三方依赖、零 cgo、零图形库**；
- 构建与测试时一律显式指定 `GOWORK=off` 和 `CGO_ENABLED=0`：
  - `pkg/pluginapi`：Manifest v2 严格解析、JSON Schema 校验、29 个 `Op`、18 个 `Code`、42 个 `Capability` 与单行 LF-JSON 帧编解码；
  - `pkg/pluginsdk`：四通道并发 `Server`（`pluginsdk.NewV2`）、双向取消与类型化 `ToolRun` / `Host` 客户端；
  - `pkg/pluginsdk/plugintest`：基于 `io.Pipe` 直连真实线协议的纯内存假宿主 `Harness`；
  - `pkg/uischema`：原生轻槽位声明式文档树（16 个轻槽位、13 种轻量节点、64 KiB 单一预算）、`ToolLineRule` 与 `HostAction` 校验。

## 2. 最小 Go 插件入口（`main.go`）

```go
package main

import (
	"context"
	"encoding/json"
	"log"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func main() {
	srv := pluginsdk.NewV2(pluginapi.Identity{
		ID:      "com.example.hello-go",
		Version: "0.1.0",
		API:     pluginapi.VersionRange{Major: 2, MinMinor: 11, MaxMinor: 11},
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
	if err := srv.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
```

## 3. 纯内存假宿主单测（`main_test.go`）

```go
package main

import (
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestInspectFile(t *testing.T) {
	srv := pluginsdk.NewV2(pluginapi.Identity{
		ID:      "com.example.hello-go",
		Version: "0.1.0",
		API:     pluginapi.VersionRange{Major: 2, MinMinor: 11, MaxMinor: 11},
	})
	// 注册工具后使用 plugintest.New 直连真实线协议：
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(pluginapi.CapWorkspaceRead),
		plugintest.WithWorkspaceFiles(map[string]string{"hello.txt": "world"}),
	)
	_ = json.RawMessage(`{}`)
	_ = h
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
