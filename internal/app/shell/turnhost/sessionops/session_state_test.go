// session_state_test.go 验证会话基础权限档位：插件启动会话时给的档位与全局权限或会话覆写取更严的，只收紧不放宽。
package sessionops

import (
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/session"
)

func TestResolveSessionBasePermissionTakesStricterLaunchMode(t *testing.T) {
	for _, tc := range []struct {
		name, global, launch string
		want                 agent.PermissionMode
	}{
		{"拍档比全局严时用拍档的", "auto", "ask", agent.PermissionAsk},
		{"拍档比全局松时用全局的", "ask", "auto", agent.PermissionAsk},
		{"全局完全访问时拍档的帮我批准生效", "full", "auto", agent.PermissionAuto},
		{"没给时照旧跟全局", "full", "", agent.PermissionFull},
		{"不认识的档位不起作用", "full", "root", agent.PermissionFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &state.App{
				Prefs:    state.Preferences{PermissionMode: tc.global},
				Sessions: []session.Summary{{ID: "member", PermissionMode: tc.launch}},
			}
			if got := ResolveSessionBasePermission(a, "member"); got != tc.want {
				t.Fatalf("全局 %q、启动档位 %q 时应为 %q，got=%q", tc.global, tc.launch, tc.want, got)
			}
		})
	}

	// 会话覆写（如计划批准后提到 auto）也越不过启动时给的 ask。
	a := &state.App{
		Prefs:    state.Preferences{PermissionMode: "ask"},
		Sessions: []session.Summary{{ID: "member", PermissionMode: "ask"}},
		Views:    map[string]*state.SessionView{"member": {Id: "member", PermOverride: agent.PermissionAuto}},
	}
	if got := ResolveSessionBasePermission(a, "member"); got != agent.PermissionAsk {
		t.Fatalf("会话覆写不应放宽启动时给的档位，got=%q", got)
	}
}
