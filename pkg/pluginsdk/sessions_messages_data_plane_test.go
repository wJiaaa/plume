// sessions_messages_data_plane_test.go 验证 SessionsClient.Messages 结构化查询归一化与 24 MiB 能力数据面双向往返契约。
package pluginsdk_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestSessionsMessagesClientValidationNormalizationAndPaging(t *testing.T) {
	var seenMsgPayloads []string
	var seenMsgReqs []pluginsdk.SessionMessagesRequest

	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.sessmsgclient",
		Version: "1.0.0",
		API:     pluginapi.V2_13Range,
	})

	if err := srv.Tool("probe_messages", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		var nilSess *pluginsdk.SessionsClient
		assertSessionCapSDKCode(t, func() error {
			_, err := nilSess.Messages(ctx, pluginsdk.SessionMessagesRequest{SessionID: "sess-1", Limit: 10})
			return err
		}, pluginapi.CodeProcessExited, "nil SessionsClient")

		assertSessionCapSDKCode(t, func() error {
			_, err := run.Sessions().Messages(ctx, pluginsdk.SessionMessagesRequest{SessionID: "sess-1", Limit: -1})
			return err
		}, pluginapi.CodeInvalidArgument, "Messages negative limit")

		assertSessionCapSDKCode(t, func() error {
			_, err := run.Sessions().Messages(ctx, pluginsdk.SessionMessagesRequest{SessionID: "sess-1", Limit: 10, Offset: -2})
			return err
		}, pluginapi.CodeInvalidArgument, "Messages negative offset")

		assertSessionCapSDKCode(t, func() error {
			_, err := run.Sessions().Messages(ctx, pluginsdk.SessionMessagesRequest{SessionID: "sess-1", Start: "middle"})
			return err
		}, pluginapi.CodeInvalidArgument, "Messages invalid start")

		assertSessionCapSDKCode(t, func() error {
			_, err := run.Sessions().Messages(ctx, pluginsdk.SessionMessagesRequest{SessionID: "sess-1", View: "summary"})
			return err
		}, pluginapi.CodeInvalidArgument, "Messages invalid view")

		// 显式 sessionID、上下文回落（纯空白归一为空）与 tail+compact 大小写/空白归一化分页调用。
		pageExplicit, err := run.Sessions().Messages(ctx, pluginsdk.SessionMessagesRequest{
			SessionID: "sess-explicit",
			Limit:     50,
			Offset:    10,
			Start:     " HEAD ",
			View:      " FULL ",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		pageFallback, err := run.Sessions().Messages(ctx, pluginsdk.SessionMessagesRequest{
			Start: "   ",
			View:  "  ",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		pageTail, err := run.Sessions().Messages(ctx, pluginsdk.SessionMessagesRequest{
			SessionID: "sess-tail",
			Offset:    5,
			Limit:     20,
			Start:     "  TAIL  ",
			View:      "  CoMpAcT ",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}

		out, err := json.Marshal(map[string]any{
			"pageExplicit": pageExplicit,
			"pageFallback": pageFallback,
			"pageTail":     pageTail,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Output: out}, nil
	}); err != nil {
		t.Fatalf("Tool register: %v", err)
	}

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-bound"),
		plugintest.WithCapabilities(pluginapi.CapSessionsRead),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action != "messages" {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action: "+req.Action)
			}
			seenMsgPayloads = append(seenMsgPayloads, string(req.Payload))
			var in pluginsdk.SessionMessagesRequest
			if err := json.Unmarshal(req.Payload, &in); err != nil {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
			}
			seenMsgReqs = append(seenMsgReqs, in)
			sid := in.SessionID
			if sid == "" {
				sid = req.SessionID
			}
			lim := in.Limit
			if lim == 0 {
				lim = 200
			}
			msgs := []json.RawMessage{
				json.RawMessage(`{"role":"user","text":"hello"}`),
				json.RawMessage(`{"role":"assistant","text":"world"}`),
			}
			nextOffset := in.Offset + len(msgs)
			page := pluginsdk.SessionMessagesPage{
				SessionID:  sid,
				Messages:   msgs,
				Total:      15,
				Limit:      lim,
				Offset:     in.Offset,
				NextOffset: nextOffset,
				HasMore:    nextOffset < 15,
			}
			b, _ := json.Marshal(page)
			return pluginapi.CapabilityResult{Data: b}, nil
		}),
	)

	res, err := h.CallTool("probe_messages", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool probe_messages failed: %v", err)
	}
	if len(seenMsgPayloads) != 3 || seenMsgPayloads[1] != `{}` {
		t.Fatalf("expected second messages call to omit empty fields, got %v", seenMsgPayloads)
	}
	if len(seenMsgReqs) != 3 ||
		seenMsgReqs[0].Start != pluginapi.SessionMessagesStartHead || seenMsgReqs[0].View != pluginapi.SessionMessagesViewFull ||
		seenMsgReqs[2].Start != pluginapi.SessionMessagesStartTail || seenMsgReqs[2].View != pluginapi.SessionMessagesViewCompact {
		t.Fatalf("unexpected decoded message requests: %+v", seenMsgReqs)
	}

	var decoded struct {
		PageExplicit pluginsdk.SessionMessagesPage `json:"pageExplicit"`
		PageFallback pluginsdk.SessionMessagesPage `json:"pageFallback"`
		PageTail     pluginsdk.SessionMessagesPage `json:"pageTail"`
	}
	if err := json.Unmarshal(res.Result.Output, &decoded); err != nil {
		t.Fatalf("unmarshal tool output: %v", err)
	}
	if decoded.PageExplicit.SessionID != "sess-explicit" || len(decoded.PageExplicit.Messages) != 2 ||
		decoded.PageExplicit.Total != 15 || decoded.PageExplicit.Limit != 50 ||
		decoded.PageExplicit.Offset != 10 || decoded.PageExplicit.NextOffset != 12 || !decoded.PageExplicit.HasMore {
		t.Fatalf("unexpected explicit SessionMessagesPage: %+v", decoded.PageExplicit)
	}
	if decoded.PageFallback.SessionID != "sess-bound" || decoded.PageFallback.Limit != 200 ||
		decoded.PageFallback.NextOffset != 2 || !decoded.PageFallback.HasMore {
		t.Fatalf("unexpected fallback SessionMessagesPage: %+v", decoded.PageFallback)
	}
	if decoded.PageTail.SessionID != "sess-tail" || decoded.PageTail.Limit != 20 ||
		decoded.PageTail.Offset != 5 || decoded.PageTail.NextOffset != 7 || !decoded.PageTail.HasMore {
		t.Fatalf("unexpected tail SessionMessagesPage: %+v", decoded.PageTail)
	}
}

func TestSessionsMessagesRequiresCapabilityGrant(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.sessdeny", Version: "1.0.0", API: pluginapi.V2_13Range})
	if err := srv.Tool("try_messages", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		_, err := run.Sessions().Messages(ctx, pluginsdk.SessionMessagesRequest{SessionID: "sess-1", Limit: 10})
		return pluginapi.ToolResult{}, err
	}); err != nil {
		t.Fatalf("register try_messages: %v", err)
	}

	h := plugintest.New(t, srv)
	assertSessionCapSDKCode(t, func() error { _, err := h.CallTool("try_messages", json.RawMessage(`{}`)); return err }, pluginapi.CodePermissionDenied, "messages without grant")
}

func TestHostCapabilityDataPlaneLimit(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.caplimit",
		Version: "1.0.0",
		API:     pluginapi.V2_13Range,
	})
	// 使用 9 MiB（超过旧 8 MiB 插件写队列与 4 MiB 宿主写队列），验证完整线协议双向往返无 CodeBusy。
	const largeBlobSize = 9 * 1024 * 1024
	largeBlob := strings.Repeat("x", largeBlobSize)
	largePayload := json.RawMessage(`{"blob":"` + largeBlob + `"}`)

	if err := srv.Tool("probe_cap_limit", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		res, err := run.Host.Capability(ctx, pluginapi.CapStoreWrite, "set", "", "", largePayload)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if len(res.Data) <= largeBlobSize {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidResult, "expected capability response >9 MiB")
		}

		oversized := make(json.RawMessage, pluginapi.MaxCapabilityDataBytes+1)
		for i := range oversized {
			oversized[i] = 'a'
		}
		_, err = run.Host.Capability(ctx, pluginapi.CapStoreWrite, "set", "", "", oversized)
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidArgument || !strings.Contains(perr.Message, "24 MiB") {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "expected invalid_argument mentioning 24 MiB")
		}
		return pluginapi.ToolResult{Output: json.RawMessage(`{"ok":true}`)}, nil
	}); err != nil {
		t.Fatalf("register probe_cap_limit: %v", err)
	}

	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(pluginapi.CapStoreWrite),
		plugintest.WithCapabilityHandler(pluginapi.CapStoreWrite, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if len(req.Payload) <= largeBlobSize {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "expected >9 MiB payload")
			}
			return pluginapi.CapabilityResult{Data: req.Payload}, nil
		}),
	)
	if _, err := h.CallTool("probe_cap_limit", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("CallTool probe_cap_limit failed: %v", err)
	}
}

func assertSessionCapSDKCode(t *testing.T, fn func() error, want pluginapi.Code, label string) {
	t.Helper()
	err := fn()
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != want {
		t.Fatalf("%s: expected error code %q, got %T %v", label, want, err, err)
	}
}
