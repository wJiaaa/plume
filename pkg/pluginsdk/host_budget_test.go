// 验证插件反向能力调用的默认超时和客户端截止时间。
package pluginsdk

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestAskHuman30mTimeoutAndUnifiedCapabilityContracts(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.wire", Version: "2.0.0"})
	mustNoErr(t, srv.Tool("check_wire", testEmptySchema, func(ctx context.Context, run ToolRun) (pluginapi.ToolResult, error) {
		// 使用无 deadline 的 Background context 验证默认预算：human.request 30m，其余能力保持 10s。
		ans, err := run.AskHuman(context.Background(), AskHumanRequest{
			Questions: []AskHumanQuestion{{ID: "q1", Kind: AskHumanKindText, Question: "confirm?"}},
		})
		if err != nil || ans.Outcome != AskHumanOutcomeAnswered || len(ans.Answers) != 1 || ans.Answers[0].CustomText != "yes" {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "askHuman mismatch")
		}
		if _, err := run.Workspace().Read(context.Background(), "a.txt"); err != nil {
			return pluginapi.ToolResult{}, err
		}
		imgRes, err := run.Model().GenerateImage(ctx, ImageGenRequest{
			Prompt: "a cat", Size: "1024x1024", Quality: "high", Count: 1, SessionID: "s1",
		})
		if err != nil || len(imgRes.Images) != 1 || imgRes.Images[0].Ref != "media://s1/out.png" || imgRes.Images[0].Mime != "image/png" || imgRes.Images[0].Width != 1024 {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "model.image mismatch")
		}
		gitRes, err := run.Workspace().Git(ctx, GitRequest{
			Op: "log", CWD: "/repo", Path: "main.go", Staged: false, Limit: 5, Args: []string{"--oneline"},
		})
		if err != nil || gitRes.Branch != "main" || !gitRes.Dirty || len(gitRes.Entries) != 1 {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "workspace.git mismatch")
		}
		sendRes, err := run.Sessions().Send(ctx, SessionSendRequest{SessionID: "s1", Text: "draft text", Draft: true})
		if err != nil || !sendRes.OK || !sendRes.Drafted {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "sessions.write mismatch")
		}
		return pluginapi.ToolResult{Content: "all-wire-ok"}, nil
	}))

	h := startServer(t, srv)
	h.handshake("fixture.wire", "2.0.0", 4)
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: pluginapi.MaxTimeoutMs,
		Body: json.RawMessage(`{"callId":"c1","tool":"check_wire","sessionId":"s1","input":{}}`),
	})

	// 1. human.request 默认 30m 超时。
	askEnv := h.read()
	if askEnv.Op != pluginapi.OpCapabilityRequest || askEnv.TimeoutMs != pluginapi.MaxTimeoutMs {
		t.Fatalf("expected human.request timeoutMs=%d, got %+v", pluginapi.MaxTimeoutMs, askEnv)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: askEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"outcome":"answered","answers":[{"questionId":"q1","customText":"yes"}]}}`),
	})

	// 2. 其他能力默认超时仍保持 10s。
	readEnv := h.read()
	if readEnv.Op != pluginapi.OpCapabilityRequest || readEnv.TimeoutMs != defaultCapabilityBudget {
		t.Fatalf("expected workspace.read default timeoutMs=%d, got %+v", defaultCapabilityBudget, readEnv)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: readEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"path":"a.txt","content":"ok","stamp":{"mtimeUnixNano":1,"size":2,"sha256":"` + testManifestSHA + `"}}}`),
	})

	assertModelAndWorkspaceRequests(t, h)
}

func assertModelAndWorkspaceRequests(t *testing.T, h *pipeHarness) {
	t.Helper()
	// 3. model.image 线协议与长超时预算核对（tool.call 无默认 deadline 时不得退回 10s）。
	imgEnv := h.read()
	imgCap, err := pluginapi.DecodeCapabilityRequest(imgEnv.Body)
	if err != nil || imgCap.Capability != pluginapi.CapModelImage || imgEnv.TimeoutMs != pluginapi.MaxTimeoutMs ||
		!strings.Contains(string(imgCap.Payload), `"quality":"high"`) || !strings.Contains(string(imgCap.Payload), `"count":1`) {
		t.Fatalf("unexpected model.image request: env=%+v cap=%+v err=%v", imgEnv, imgCap, err)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: imgEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"images":[{"ref":"media://s1/out.png","mime":"image/png","width":1024,"height":1024,"caption":"a cat"}]}}`),
	})

	// 4. workspace.git 线协议核对。
	gitEnv := h.read()
	gitCap, err := pluginapi.DecodeCapabilityRequest(gitEnv.Body)
	if err != nil || gitCap.Capability != pluginapi.CapWorkspaceGit ||
		!strings.Contains(string(gitCap.Payload), `"cwd":"/repo"`) || !strings.Contains(string(gitCap.Payload), `"limit":5`) {
		t.Fatalf("unexpected workspace.git request: %+v err=%v", gitCap, err)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: gitEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"output":"abc init","branch":"main","dirty":true,"entries":[{"hash":"abc"}]}}`),
	})

	// 6. sessions.write 线协议核对。
	sendEnv := h.read()
	sendCap, err := pluginapi.DecodeCapabilityRequest(sendEnv.Body)
	if err != nil || sendCap.Capability != pluginapi.CapSessionsWrite || !strings.Contains(string(sendCap.Payload), `"draft":true`) {
		t.Fatalf("unexpected sessions.write request: %+v err=%v", sendCap, err)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: sendEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"ok":true,"drafted":true}}`),
	})

	done := h.read()
	if done.ID != "h:2" || done.OK == nil || !*done.OK || !strings.Contains(string(done.Body), `"all-wire-ok"`) {
		t.Fatalf("expected all-wire-ok, got %+v err=%+v", done, done.Error)
	}
}

func TestToolCallNoSelfCancelAndLongCapabilityBudgets(t *testing.T) {
	srv := New(pluginapi.Identity{ID: "fixture.toolbudget", Version: "2.0.0"})
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	mustNoErr(t, srv.Tool("long_wait", testEmptySchema, func(ctx context.Context, run ToolRun) (pluginapi.ToolResult, error) {
		if _, hasDeadline := ctx.Deadline(); hasDeadline {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "tool.call ctx must not carry wire wall-clock deadline")
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return pluginapi.ToolResult{}, ctx.Err()
		}
		if _, err := run.Model().GenerateImage(ctx, ImageGenRequest{Prompt: "snow map", Count: 1}); err != nil {
			return pluginapi.ToolResult{}, err
		}
		if _, err := run.Model().Complete(ctx, ModelCompleteRequest{System: "sys", Messages: []ModelMessage{{Role: "user", Content: "hi"}}}); err != nil {
			return pluginapi.ToolResult{}, err
		}
		longCtx, cancel := context.WithTimeout(ctx, time.Hour)
		defer cancel()
		if _, err := run.Model().Complete(longCtx, ModelCompleteRequest{Messages: []ModelMessage{{Role: "user", Content: "hi"}}}); err != nil {
			return pluginapi.ToolResult{}, err
		}
		if _, err := run.Workspace().Read(ctx, "a.txt"); err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Content: "tool-budget-ok"}, nil
	}))

	h := startServer(t, srv)
	h.handshake("fixture.toolbudget", "2.0.0", 4)

	// 发送极短帧头 TimeoutMs=30；工具处理器不得在 30ms 到达时自杀，且无 deadline 上下文下长能力仍须拿到长预算。
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 30,
		Body: json.RawMessage(`{"callId":"c-long","tool":"long_wait","sessionId":"s1","input":{}}`),
	})
	waitChan(t, entered, "long_wait enter")
	guard := time.NewTimer(60 * time.Millisecond)
	<-guard.C
	close(release)

	imgEnv := h.read()
	if imgEnv.Op != pluginapi.OpCapabilityRequest || imgEnv.TimeoutMs != pluginapi.MaxTimeoutMs {
		t.Fatalf("expected model.image timeoutMs=%d, got %+v", pluginapi.MaxTimeoutMs, imgEnv)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: imgEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"images":[{"ref":"media://s1/out.png","mime":"image/png"}]}}`),
	})

	compEnv := h.read()
	if compEnv.Op != pluginapi.OpCapabilityRequest || compEnv.TimeoutMs != 120000 {
		t.Fatalf("expected model.complete timeoutMs=%d, got %+v", 120000, compEnv)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: compEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"text":"hello","model":"demo"}}`),
	})

	longEnv := h.read()
	if longEnv.Op != pluginapi.OpCapabilityRequest || longEnv.TimeoutMs > 120000 || longEnv.TimeoutMs < 119000 {
		t.Fatalf("长上下文不能突破补全预算，实际 %d ms", longEnv.TimeoutMs)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: longEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"text":"ok"}}`),
	})
	readEnv := h.read()
	if readEnv.Op != pluginapi.OpCapabilityRequest || readEnv.TimeoutMs != defaultCapabilityBudget {
		t.Fatalf("expected workspace.read default timeoutMs=%d, got %+v", defaultCapabilityBudget, readEnv)
	}
	h.send(pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: readEnv.ID, OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{"data":{"path":"a.txt","content":"ok","stamp":{"mtimeUnixNano":1,"size":2,"sha256":"` + testManifestSHA + `"}}}`),
	})

	final := h.read()
	if final.ID != "h:2" || final.OK == nil || !*final.OK {
		t.Fatalf("expected tool ok response, got %+v", final)
	}
}
