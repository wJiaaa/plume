// codec_audit_test.go 验证 capimpl 严格载荷编解码、工作区与临时区大载荷上限、分页、脱敏、错误映射与审计包装原语。
package capimpl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/scratch"
	"plume/internal/plugin/host/capgate"
)

func TestDecodePayloadContractAndWorkspaceLargeWrite(t *testing.T) {
	var dst map[string]any
	if err := DecodePayload(nil, &dst); err != nil {
		t.Fatalf("empty payload should decode as {}: %v", err)
	}
	// 非 JSON 对象必须被 DecodePayload 拒绝。
	var arr []int
	var pe *pluginapi.Error
	if err := DecodePayload(json.RawMessage(`[1,2]`), &arr); !errors.As(err, &pe) || pe.Code != pluginapi.CodeInvalidArgument {
		t.Fatalf("DecodePayload non-object = %v, want CodeInvalidArgument", err)
	}
	// 超出 MaxPayloadBytes 必须被 DecodePayload 拒绝，而 DecodePayloadMax 在自定义上限内放行、超上限拒绝。
	bigVal := strings.Repeat("a", pluginapi.MaxPayloadBytes+128)
	bigPayload := json.RawMessage(`{"content":"` + bigVal + `"}`)
	var bigObj struct {
		Content string `json:"content"`
	}
	pe = nil
	if err := DecodePayload(bigPayload, &bigObj); !errors.As(err, &pe) || pe.Code != pluginapi.CodeInvalidArgument {
		t.Fatalf("DecodePayload oversized = %v, want CodeInvalidArgument", err)
	}
	if err := DecodePayloadMax(bigPayload, &bigObj, len(bigPayload)+16); err != nil || len(bigObj.Content) != len(bigVal) {
		t.Fatalf("DecodePayloadMax within custom limit failed: len=%d err=%v", len(bigObj.Content), err)
	}
	pe = nil
	if err := DecodePayloadMax(bigPayload, &bigObj, len(bigPayload)-1); !errors.As(err, &pe) || pe.Code != pluginapi.CodeInvalidArgument {
		t.Fatalf("DecodePayloadMax beyond custom limit = %v, want CodeInvalidArgument", err)
	}

	// 验证 workspace.file_commit 真实调用链路支持 >256 KiB 写入且落盘完整。
	ws := t.TempDir()
	dataDir := t.TempDir()
	scratchMgr := scratch.NewManager(dataDir)
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.demo.editor"}
	r.BindCall("call-big-write", caller.PluginID, "", 0, &agent.ToolContext{
		SessionID:   "sess-big",
		CallID:      "call-big-write",
		Scope:       workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission:  agent.PermissionAuto,
		Scratch:     scratchMgr,
		Artifacts:   scratchMgr.Artifacts(),
		FileChanges: filechanges.NewManager(dataDir),
	})
	defer r.UnbindCall("call-big-write")

	largeContent := strings.Repeat("b", pluginapi.MaxPayloadBytes+16*1024)
	commitReq, err := json.Marshal(FileCommitRequest{Path: "large.txt", Content: largeContent, Create: true})
	if err != nil {
		t.Fatalf("marshal FileCommitRequest: %v", err)
	}
	commitRaw, err := r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapWorkspaceFileWrite,
		Action:     "commit",
		CallID:     "call-big-write",
		Payload:    commitReq,
	})
	if err != nil {
		t.Fatalf("workspace.file_commit >256 KiB failed: %v", err)
	}
	var committed FileCommitResult
	if err := json.Unmarshal(commitRaw, &committed); err != nil || !committed.Stamp.Exists || committed.Stamp.Size != int64(len(largeContent)) {
		t.Fatalf("unexpected large commit result: %s err=%v", commitRaw, err)
	}
	diskBytes, err := os.ReadFile(filepath.Join(ws, "large.txt"))
	if err != nil || string(diskBytes) != largeContent {
		t.Fatalf("large.txt content mismatch: len=%d err=%v", len(diskBytes), err)
	}

	// 验证 scratch.write 与 artifact.spill 拒绝超过 4 MiB 的正文内容。
	tooLarge := strings.Repeat("c", maxWorkspaceWriteBytes+1)
	scratchReq, _ := json.Marshal(map[string]string{"name": "too-big.txt", "content": tooLarge})
	pe = nil
	_, scratchErr := r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: pluginapi.CapScratchWrite, Action: "write", CallID: "call-big-write", Payload: scratchReq,
	})
	if !errors.As(scratchErr, &pe) || pe.Code != pluginapi.CodeInvalidArgument {
		t.Fatalf("scratch.write >4 MiB = %v, want CodeInvalidArgument", scratchErr)
	}
	spillReq, _ := json.Marshal(map[string]string{"name": "too-big", "content": tooLarge})
	pe = nil
	_, spillErr := r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: pluginapi.CapArtifactSpill, Action: "spill", CallID: "call-big-write", Payload: spillReq,
	})
	if !errors.As(spillErr, &pe) || pe.Code != pluginapi.CodeInvalidArgument {
		t.Fatalf("artifact.spill >4 MiB = %v, want CodeInvalidArgument", spillErr)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestLargeEscapedJSONWritePayloadsRespectDecodedLimit(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	scratchMgr := scratch.NewManager(dataDir)

	var seenFetchBodyLen int
	mockClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			b, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			seenFetchBodyLen = len(b)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("ok")),
			}, nil
		}),
	}
	r := New(Config{DataDir: dataDir, HTTPClient: mockClient})
	caller := capgate.CallerIdentity{
		PluginID: "com.demo.escaped",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapNetFetch, Domains: []string{"example.com"}},
		},
	}
	r.BindCall("call-escaped", caller.PluginID, "", 0, &agent.ToolContext{
		SessionID:   "sess-escaped",
		CallID:      "call-escaped",
		Scope:       workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission:  agent.PermissionAuto,
		Scratch:     scratchMgr,
		Artifacts:   scratchMgr.Artifacts(),
		FileChanges: filechanges.NewManager(dataDir),
	})
	defer r.UnbindCall("call-escaped")

	// 构造恰好 4 MiB 且富含换行/引号/HTML 字符的正文，确保 JSON 编码后膨胀超过 4.5 MiB。
	unit := "<div class=\"row\">a&b</div>\n"
	escaped4MiB := strings.Repeat(unit, maxWorkspaceWriteBytes/len(unit)+1)[:maxWorkspaceWriteBytes]
	commitPayload, err := json.Marshal(FileCommitRequest{Path: "escaped.html", Content: escaped4MiB, Create: true})
	if err != nil {
		t.Fatalf("marshal FileCommitRequest: %v", err)
	}
	if len(commitPayload) <= maxWorkspaceWriteBytes+512*1024 {
		t.Fatalf("expected JSON-escaped payload > 4.5 MiB, got %d bytes", len(commitPayload))
	}

	if _, err := r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceFileWrite, Action: "commit", CallID: "call-escaped", Payload: commitPayload,
	}); err != nil {
		t.Fatalf("workspace.file_commit with 4 MiB escaped content failed: %v", err)
	}
	if disk, err := os.ReadFile(filepath.Join(ws, "escaped.html")); err != nil || string(disk) != escaped4MiB {
		t.Fatalf("escaped.html mismatch: len=%d err=%v", len(disk), err)
	}

	scratchPayload, _ := json.Marshal(map[string]string{"name": "escaped.html", "content": escaped4MiB})
	if _, err := r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: pluginapi.CapScratchWrite, Action: "write", CallID: "call-escaped", Payload: scratchPayload,
	}); err != nil {
		t.Fatalf("scratch.write with 4 MiB escaped content failed: %v", err)
	}

	spillPayload, _ := json.Marshal(map[string]string{"name": "escaped", "content": escaped4MiB})
	if _, err := r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: pluginapi.CapArtifactSpill, Action: "spill", CallID: "call-escaped", Payload: spillPayload,
	}); err != nil {
		t.Fatalf("artifact.spill with 4 MiB escaped content failed: %v", err)
	}

	fetchPayload, _ := json.Marshal(fetchRequest{Method: http.MethodPost, URL: "https://example.com/upload", Body: escaped4MiB})
	if _, err := r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: pluginapi.CapNetFetch, Action: "fetch", CallID: "call-escaped", Payload: fetchPayload,
	}); err != nil {
		t.Fatalf("net.fetch with 4 MiB escaped body failed: %v", err)
	}
	if seenFetchBodyLen != maxWorkspaceWriteBytes {
		t.Fatalf("net.fetch received body len = %d, want %d", seenFetchBodyLen, maxWorkspaceWriteBytes)
	}

	// 验证 storage 写入支持 4 MiB 级 JSON 转义膨胀后的字符串值（>4.5 MiB）。
	valJSON, _ := json.Marshal(escaped4MiB)
	storePayload, _ := json.Marshal(map[string]any{"key": "escaped-doc", "value": json.RawMessage(valJSON)})
	if _, err := r.Invoke(context.Background(), capgate.Request{
		Caller: caller, Capability: pluginapi.CapStoreWrite, Action: "set", Payload: storePayload,
	}); err != nil {
		t.Fatalf("store.set with 4 MiB escaped JSON string failed: %v", err)
	}

	// 验证原始正文为 4 MiB + 1B 时，4 类写入能力均被精确拒绝。
	over4MiB := escaped4MiB + "!"
	overCommit, _ := json.Marshal(FileCommitRequest{Path: "over.html", Content: over4MiB, Create: true})
	overScratch, _ := json.Marshal(map[string]string{"name": "over.html", "content": over4MiB})
	overSpill, _ := json.Marshal(map[string]string{"name": "over", "content": over4MiB})
	overFetch, _ := json.Marshal(fetchRequest{Method: http.MethodPost, URL: "https://example.com/upload", Body: over4MiB})
	for _, tc := range []struct {
		name    string
		cap     pluginapi.Capability
		action  string
		payload json.RawMessage
	}{
		{"file_commit", pluginapi.CapWorkspaceFileWrite, "commit", overCommit},
		{"scratch.write", pluginapi.CapScratchWrite, "write", overScratch},
		{"artifact.spill", pluginapi.CapArtifactSpill, "spill", overSpill},
		{"net.fetch", pluginapi.CapNetFetch, "fetch", overFetch},
	} {
		var pe *pluginapi.Error
		_, err := r.Invoke(context.Background(), capgate.Request{
			Caller: caller, Capability: tc.cap, Action: tc.action, CallID: "call-escaped", Payload: tc.payload,
		})
		if !errors.As(err, &pe) || pe.Code != pluginapi.CodeInvalidArgument || !strings.Contains(pe.Message, "4 MiB") {
			t.Fatalf("%s >4 MiB = %v, want CodeInvalidArgument mentioning 4 MiB", tc.name, err)
		}
	}
}

func TestHelpersAndRegisterAudited(t *testing.T) {
	if !IsSafeID("sess_1-ok") || IsSafeID("../bad") || IsSafeID("a/b") || IsSafeID("dot.") || IsSafeID("") {
		t.Fatal("IsSafeID boundary mismatch")
	}
	lim, off, err := ClampPage(0, 2, 50, 200)
	if err != nil || lim != 50 || off != 2 {
		t.Fatalf("ClampPage default = (%d,%d,%v)", lim, off, err)
	}
	lim, off, err = ClampPage(999, 1, 50, 200)
	if err != nil || lim != 200 || off != 1 {
		t.Fatalf("ClampPage clamped = (%d,%d,%v)", lim, off, err)
	}
	if _, _, err := ClampPage(-1, 0, 50, 200); err == nil {
		t.Fatal("ClampPage negative limit should fail")
	}
	page := SlicePage([]int{1, 2, 3, 4}, 1, 2)
	if len(page) != 2 || page[0] != 2 || page[1] != 3 {
		t.Fatalf("SlicePage = %v", page)
	}
	if empty := SlicePage([]int{1}, 5, 2); empty == nil || len(empty) != 0 {
		t.Fatalf("SlicePage out of bounds should return empty non-nil slice, got %#v", empty)
	}

	redacted := SanitizeEngineText(`failed /home/demo/secret.txt Bearer sk-proj-1234567890abcdefghij`)
	if strings.Contains(redacted, "/home/demo") || strings.Contains(redacted, "sk-proj-1234567890abcdefghij") {
		t.Fatalf("SanitizeEngineText leaked sensitive info: %q", redacted)
	}

	r := New(Config{})
	r.BindCall("call-1", "com.demo.plug", "", 0, &agent.ToolContext{SessionID: "child-1", TurnID: "turn-1"})
	var entries []AuditEntry
	RegisterAudited(r, AuditConfig{
		Log: func(e AuditEntry) { entries = append(entries, e) },
		RootSessionID: func(_ context.Context, sid string) (string, error) {
			if sid == "child-1" {
				return "root-1", nil
			}
			return sid, nil
		},
	}, pluginapi.CapWebPreview, func(_ context.Context, _ capgate.Request) (json.RawMessage, error) {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "missing /private/tmp/a.html")
	})

	_, invErr := r.Invoke(context.Background(), capgate.Request{
		Caller:     capgate.CallerIdentity{PluginID: "com.demo.plug"},
		Capability: pluginapi.CapWebPreview,
		Action:     "get",
		CallID:     "call-1",
	})
	if invErr == nil || len(entries) != 1 {
		t.Fatalf("expected 1 failed audit entry, err=%v entries=%d", invErr, len(entries))
	}
	got := entries[0]
	if got.OK || got.RootSessionID != "root-1" || got.TurnID != "turn-1" || got.ErrorCode != string(pluginapi.CodeNotFound) || strings.Contains(got.ErrorSummary, "/private/tmp") {
		t.Fatalf("unexpected audit entry: %+v", got)
	}
	line := FormatAuditEntry(got)
	if !strings.HasPrefix(line, "capext plugin=com.demo.plug ") || !strings.Contains(line, "rootSessionId=root-1") {
		t.Fatalf("unexpected FormatAuditEntry output: %q", line)
	}
}
