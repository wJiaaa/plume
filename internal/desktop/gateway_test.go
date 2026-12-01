package desktop

import (
	"context"
	"path/filepath"
	"testing"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/magpie"
	"plume/internal/session"
)

type stubModel struct {
	reply string
}

func (s stubModel) Stream(_ context.Context, _ []llm.Message, onText func(string)) (llm.Message, error) {
	onText(s.reply)
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: s.reply}},
		StopReason: llm.StopDone,
	}, nil
}

func TestGatewayBridgeFreezesTurnGatewayAndStripsCredentials(t *testing.T) {
	gw1 := magpie.Gateway{
		Connected:    true,
		BaseURL:      "http://127.0.0.1:1001",
		APIKey:       "secret-1",
		DefaultModel: "m1",
		Models:       []magpie.Model{{ID: "m1", Name: "Model 1", Context: 200_000}},
	}
	gw2 := magpie.Gateway{
		Connected:    true,
		BaseURL:      "http://127.0.0.1:2002",
		APIKey:       "secret-2",
		DefaultModel: "m2",
		Models:       []magpie.Model{{ID: "m2", Name: "Model 2", Context: 400_000}},
	}

	status := toShellGateway(gw1)
	if !status.Connected || status.DefaultModel != "m1" || len(status.Models) != 1 || status.Models[0].Context != 200_000 {
		t.Fatalf("toShellGateway 转换异常：%+v", status)
	}

	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var seenKeys []string
	bridge := newGatewayBridge(store, func(gw magpie.Gateway, modelID string) agent.Model {
		seenKeys = append(seenKeys, gw.APIKey+":"+modelID)
		return stubModel{reply: "ok"}
	})
	bridge.setGateway(gw1)
	turn1 := bridge.PrepareTurn("m1")
	// 切换网关后，已准备好的第 1 轮不受影响，第 2 轮使用新网关。
	bridge.setGateway(gw2)
	turn2 := bridge.PrepareTurn("m2")

	sum, err := bridge.CreateSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := turn1(context.Background(), sum.ID, "hi", func(string) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := turn2(context.Background(), sum.ID, "hi2", func(string) {}); err != nil {
		t.Fatal(err)
	}
	if len(seenKeys) != 2 || seenKeys[0] != "secret-1:m1" || seenKeys[1] != "secret-2:m2" {
		t.Fatalf("发起时网关快照未生效：%v", seenKeys)
	}
}
