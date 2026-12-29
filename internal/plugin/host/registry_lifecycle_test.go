// 验证绕过传输层的动态工具更新仍受实例与当前清单约束。
package pluginhost

import (
	"context"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/trust"
)

func TestToolsSyncRequiresCurrentAndInstanceGrants(t *testing.T) {
	const id = "com.example.tools"
	h := New(Config{})
	t.Cleanup(func() {
		if err := h.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	inst := &runningInstance{}
	ep := &externalPlugin{id: id, current: &trust.DiscoveredPlugin{ID: id}, activeInst: inst}
	h.externals[id] = ep
	defer delete(h.externals, id)
	grant := []pluginapi.CapabilityGrant{{Name: pluginapi.CapToolsSync}}
	denials := 0
	h.SetDiagnosticCallback(func(op, pid string, err error) {
		if op == "tools.sync" && pid == id && err != nil {
			denials++
		}
	})
	for _, current := range []bool{true, false} {
		if current {
			ep.current.Manifest.Capabilities = grant
		} else {
			ep.current.Manifest.Capabilities = nil
			inst.manifest.Capabilities = grant
		}
		h.applyToolsSync(id, inst, nil)
		if ep.hasDynamicTools || ep.toolsSyncSeq != 0 {
			t.Fatal("缺少授权的 tools.sync 修改了工具目录")
		}
	}
	if denials != 2 || h.deniedCaps.Load() != 2 {
		t.Fatal("缺少 tools.sync 拒绝审计")
	}
}
