// engines_turn_context_test.go 验证旧版外部引擎插件缺少 engine.turn_context.v1 时的 TurnContext 降级合并与字节边界保护。
package pluginruntime

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestFoldLegacyTurnContextMergesAndRespectsMaxBytes(t *testing.T) {
	req := pluginapi.EngineTurnRequest{
		SystemPromptAppend: "STATIC_PREFIX",
		TurnContext:        "DYNAMIC_NOTICE",
	}
	foldLegacyTurnContext(&req)
	if req.TurnContext != "" {
		t.Fatalf("expected TurnContext cleared after legacy fold, got %q", req.TurnContext)
	}
	if req.SystemPromptAppend != "STATIC_PREFIX\n\nDYNAMIC_NOTICE" {
		t.Fatalf("unexpected folded SystemPromptAppend: %q", req.SystemPromptAppend)
	}

	// 静态 + 动态超出 64 KiB 上限时，优先保留完整动态通知且截断位置不得破坏 UTF-8 字符边界。
	hugeStatic := strings.Repeat("中", pluginapi.MaxEngineSystemPromptBytes/2)
	notice := "<workspace_reverted_notice>critical.go</workspace_reverted_notice>"
	overReq := pluginapi.EngineTurnRequest{
		SystemPromptAppend: hugeStatic,
		TurnContext:        notice,
	}
	foldLegacyTurnContext(&overReq)
	if len(overReq.SystemPromptAppend) > pluginapi.MaxEngineSystemPromptBytes {
		t.Fatalf("folded SystemPromptAppend exceeded limit: %d > %d", len(overReq.SystemPromptAppend), pluginapi.MaxEngineSystemPromptBytes)
	}
	if !utf8.ValidString(overReq.SystemPromptAppend) {
		t.Fatal("folded SystemPromptAppend broke UTF-8 boundary")
	}
	if !strings.HasSuffix(overReq.SystemPromptAppend, notice) {
		t.Fatalf("expected dynamic notice preserved at tail when overflowing")
	}
}

func TestIsUnknownTurnContextErrMatchesOnlyInvalidArgumentTurnContext(t *testing.T) {
	if !isUnknownTurnContextErr(pluginapi.NewError(pluginapi.CodeInvalidArgument, `engine.turn_start: unknown field "turnContext"`)) {
		t.Fatal("expected unknown turnContext InvalidArgument error to match")
	}
	if isUnknownTurnContextErr(pluginapi.NewError(pluginapi.CodeInvalidArgument, `engine.turn_start: unknown field "extraRoots"`)) {
		t.Fatal("extraRoots error must not match turnContext")
	}
	if isUnknownTurnContextErr(errors.New("turnContext failed")) {
		t.Fatal("non-pluginapi error must not match")
	}
}
