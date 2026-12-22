// request_card_match_test.go 验证声明 tools:["remote_run"] 的 request_card 精准命中 com.example.ops/remote_run，绝不误劫持普通 ask_user 或其他插件请求。
package pluginui

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
)

func TestRequestCardPreciseMatchDoesNotHijackAskUser(t *testing.T) {
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{
				{
					PluginID:   "com.example.ops",
					Origin:     "market",
					Generation: "gen-1",
					Slot: pluginapi.UISlotDecl{
						Kind:         pluginapi.UISlotRequestCard,
						ID:           "remote-run-card",
						Presentation: pluginapi.PresentationTSX,
						Entry:        "ui/ApprovalCard.tsx",
						Tools:        []string{"remote_run"},
					},
				},
			}
		},
	})

	if !adapter.MatchRequestCard(stateplugins.RequestCardReq{Kind: "ask_user", ToolName: "com.example.ops/remote_run"}) {
		t.Fatal("expected request_card to match com.example.ops/remote_run")
	}
	if adapter.MatchRequestCard(stateplugins.RequestCardReq{Kind: "ask_user", ToolName: "question"}) {
		t.Fatal("request_card for com.example.ops/remote_run must NOT hijack generic ask_user")
	}
	if adapter.MatchRequestCard(stateplugins.RequestCardReq{Kind: "ask_user", ToolName: "com.other.plug/ask"}) {
		t.Fatal("request_card for com.example.ops/remote_run must NOT hijack other plugin human.request")
	}
	if adapter.MatchRequestCard(stateplugins.RequestCardReq{Kind: "plan_approval", ToolName: "plan"}) {
		t.Fatal("request_card for com.example.ops/remote_run must NOT hijack plan_approval")
	}
}
