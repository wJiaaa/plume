// test_inproc.go 仅向包内外 *_test.go 测试夹具暴露进程内内存回环插件注册入口，
// 生产代码零调用由 CI AST 门禁机械强制，且严禁引入 testing 包。
package pluginruntime

import (
	"context"
	"io"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	pluginhost "plume/internal/plugin/host"
)

// TestInProcessPluginSpec 描述仅供测试夹具使用的进程内内存回环插件规格。
type TestInProcessPluginSpec struct {
	Manifest  pluginapi.Manifest
	RunStream func(ctx context.Context, in io.Reader, out io.Writer) error
}

// RegisterTestInProcessPlugin 仅供 *_test.go 测试夹具将进程内模拟插件登记进插件微内核。
// 生产代码严禁调用（由 scripts/ci/check_builtin_views.py 静态门禁机械阻断）。
func (rt *Runtime) RegisterTestInProcessPlugin(specs ...TestInProcessPluginSpec) error {
	if rt == nil || rt.host == nil {
		return pluginapi.NewError(pluginapi.CodeNotFound, "plugin runtime unavailable")
	}
	plugins := make([]pluginhost.InProcessPluginSpec, len(specs))
	for i, spec := range specs {
		plugins[i] = pluginhost.InProcessPluginSpec(spec)
	}
	return rt.syncAfterHostUpdate(func() error {
		return rt.host.RegisterInProcessPlugin(plugins...)
	})
}
