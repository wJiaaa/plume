// clients_v29_test.go 验证 v2.9 新增的 FilesExportClient.SaveAs 端到端契约与参数校验。
package pluginsdk_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestFilesExportSaveAsClient(t *testing.T) {
	var seenExportReqs []pluginsdk.FileSaveAsRequest
	var seenExportActions []string

	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.traceclient",
		Version: "1.0.0",
		API:     pluginapi.V2_13Range,
	})

	if err := srv.Tool("probe_v29", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		// 1. 客户端参数互斥与 nil 防御（不得触达宿主）。
		var nilExport *pluginsdk.FilesExportClient
		assertSDKCode(t, func() error {
			_, err := nilExport.SaveAs(ctx, pluginsdk.FileSaveAsRequest{ContentBase64: "YQ=="})
			return err
		}, pluginapi.CodeProcessExited, "nil FilesExportClient")

		assertSDKCode(t, func() error {
			_, err := run.Host.FilesExport().SaveAs(ctx, pluginsdk.FileSaveAsRequest{Filename: "empty.json"})
			return err
		}, pluginapi.CodeInvalidArgument, "SaveAs with zero sources")

		assertSDKCode(t, func() error {
			_, err := run.Host.FilesExport().SaveAs(ctx, pluginsdk.FileSaveAsRequest{
				MediaRef:      "media://s1/a.png",
				ContentBase64: base64.StdEncoding.EncodeToString([]byte("hi")),
			})
			return err
		}, pluginapi.CodeInvalidArgument, "SaveAs with two sources")

		assertSDKCode(t, func() error {
			_, err := run.Host.FilesExport().SaveAs(ctx, pluginsdk.FileSaveAsRequest{
				MediaRef:      "media://s1/a.png",
				ContentBase64: "YQ==",
				SourcePath:    "scratch/out.json",
			})
			return err
		}, pluginapi.CodeInvalidArgument, "SaveAs with all three sources")

		// 2. FilesExport.SaveAs 三种互斥数据源（ContentBase64、SourcePath、MediaRef 取消态）。
		resB64, err := run.Host.FilesExport().SaveAs(ctx, pluginsdk.FileSaveAsRequest{
			Title:         "导出调用轨迹",
			Filename:      "trace.json",
			GestureToken:  "gt-1",
			ContentBase64: base64.StdEncoding.EncodeToString([]byte(`{"events":[]}`)),
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		resSrc, err := run.Host.FilesExport().SaveAs(ctx, pluginsdk.FileSaveAsRequest{
			Filename:     "trace.md",
			GestureToken: "gt-2",
			SourcePath:   "scratch/trace.md",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		resCancel, err := run.Host.FilesExport().SaveAs(ctx, pluginsdk.FileSaveAsRequest{
			Filename:     "shot.png",
			GestureToken: "gt-3",
			MediaRef:     "media://sess-1/shot.png",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}

		out, err := json.Marshal(map[string]any{
			"b64":    resB64,
			"src":    resSrc,
			"cancel": resCancel,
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
		plugintest.WithCapabilities(pluginapi.CapFilesExport),
		plugintest.WithCapabilityHandler(pluginapi.CapFilesExport, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			seenExportActions = append(seenExportActions, req.Action)
			var in pluginsdk.FileSaveAsRequest
			if err := json.Unmarshal(req.Payload, &in); err != nil {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
			}
			seenExportReqs = append(seenExportReqs, in)
			if in.MediaRef != "" {
				b, _ := json.Marshal(pluginsdk.FileSaveAsResult{Cancelled: true})
				return pluginapi.CapabilityResult{Data: b}, nil
			}
			b, _ := json.Marshal(pluginsdk.FileSaveAsResult{Path: "/exports/" + in.Filename, Size: 128})
			return pluginapi.CapabilityResult{Data: b}, nil
		}),
	)

	res, err := h.CallTool("probe_v29", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool probe_v29 failed: %v", err)
	}
	if len(seenExportActions) != 3 || seenExportActions[0] != "save_as" || seenExportActions[1] != "save_as" || seenExportActions[2] != "save_as" {
		t.Fatalf("unexpected export actions: %v", seenExportActions)
	}
	if seenExportReqs[0].Title != "导出调用轨迹" || seenExportReqs[0].GestureToken != "gt-1" ||
		seenExportReqs[1].SourcePath != "scratch/trace.md" || seenExportReqs[2].MediaRef != "media://sess-1/shot.png" {
		t.Fatalf("unexpected export requests: %+v", seenExportReqs)
	}

	var decoded struct {
		B64    pluginsdk.FileSaveAsResult `json:"b64"`
		Src    pluginsdk.FileSaveAsResult `json:"src"`
		Cancel pluginsdk.FileSaveAsResult `json:"cancel"`
	}
	if err := json.Unmarshal(res.Result.Output, &decoded); err != nil {
		t.Fatalf("unmarshal tool output: %v", err)
	}
	if decoded.B64.Path != "/exports/trace.json" || decoded.B64.Size != 128 || decoded.B64.Cancelled {
		t.Fatalf("unexpected SaveAs(ContentBase64) result: %+v", decoded.B64)
	}
	if decoded.Src.Path != "/exports/trace.md" || decoded.Src.Size != 128 {
		t.Fatalf("unexpected SaveAs(SourcePath) result: %+v", decoded.Src)
	}
	if !decoded.Cancel.Cancelled || decoded.Cancel.Path != "" {
		t.Fatalf("unexpected SaveAs cancelled result: %+v", decoded.Cancel)
	}
}

func TestV29SaveAsRequiresCapability(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.v29deny", Version: "1.0.0", API: pluginapi.V2_13Range})
	if err := srv.Tool("try_save_as", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		_, err := run.Host.FilesExport().SaveAs(ctx, pluginsdk.FileSaveAsRequest{ContentBase64: "YQ=="})
		return pluginapi.ToolResult{}, err
	}); err != nil {
		t.Fatalf("register try_save_as: %v", err)
	}

	h := plugintest.New(t, srv)
	assertSDKCode(t, func() error { _, err := h.CallTool("try_save_as", json.RawMessage(`{}`)); return err }, pluginapi.CodePermissionDenied, "save_as without grant")
}

func TestV29SaveAsUsesHumanDialogTimeoutBudget(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.v29budget",
		Version: "1.0.0",
		API:     pluginapi.V2_13Range,
	})
	if err := srv.Tool("probe_budgets", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		// 使用无截止时间的上下文发起调用，核对 SDK 为 save_as 与 save 注入的默认线上超时预算。
		noDeadline := context.WithoutCancel(ctx)
		if _, err := run.Host.FilesExport().SaveAs(noDeadline, pluginsdk.FileSaveAsRequest{
			Filename:      "trace.json",
			GestureToken:  "gt-long",
			ContentBase64: base64.StdEncoding.EncodeToString([]byte(`{"ok":true}`)),
		}); err != nil {
			return pluginapi.ToolResult{}, err
		}
		if _, err := run.Host.FilesExport().Save(noDeadline, pluginsdk.FileExportRequest{
			Filename:      "trace.json",
			ContentBase64: base64.StdEncoding.EncodeToString([]byte(`{"ok":true}`)),
		}); err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Content: "ok"}, nil
	}); err != nil {
		t.Fatalf("register probe_budgets: %v", err)
	}

	budgets := make(map[string]time.Duration)
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(pluginapi.CapFilesExport),
		plugintest.WithCapabilityHandler(pluginapi.CapFilesExport, func(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			dl, ok := ctx.Deadline()
			if !ok {
				t.Errorf("expected deadline on %s capability request", req.Action)
			} else {
				budgets[req.Action] = time.Until(dl)
			}
			if req.Action == "save_as" {
				b, _ := json.Marshal(pluginsdk.FileSaveAsResult{Path: "/exports/trace.json", Size: 11})
				return pluginapi.CapabilityResult{Data: b}, nil
			}
			b, _ := json.Marshal(pluginsdk.FileExportResult{Path: "/exports/trace.json", Size: 11})
			return pluginapi.CapabilityResult{Data: b}, nil
		}),
	)

	if _, err := h.CallTool("probe_budgets", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("CallTool probe_budgets failed: %v", err)
	}
	if saveAsBudget := budgets["save_as"]; saveAsBudget < 20*time.Minute {
		t.Fatalf("files.export/save_as must receive long human-dialog timeout budget (~30m), got %v", saveAsBudget)
	}
	if saveBudget := budgets["save"]; saveBudget <= 0 || saveBudget > 20*time.Second {
		t.Fatalf("files.export/save must retain default 10s capability budget, got %v", saveBudget)
	}
}

func assertSDKCode(t *testing.T, fn func() error, want pluginapi.Code, label string) {
	t.Helper()
	err := fn()
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != want {
		t.Fatalf("%s: expected error code %q, got %T %v", label, want, err, err)
	}
}
