// codec_audit_test.go 验证 capimpl 下沉编解码、分页、脱敏、错误映射与审计包装原语，
// 并锁定内部 decodePayload 继续放行 4 MiB 工作区大载荷的既有契约。
package capimpl

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/plugin/host/capgate"
)

func TestDecodePayloadContractAndInternalLargeWritePreserved(t *testing.T) {
	var dst map[string]any
	if err := DecodePayload(nil, &dst); err != nil {
		t.Fatalf("empty payload should decode as {}: %v", err)
	}
	// 非 JSON 对象必须被导出 DecodePayload 拒绝。
	var arr []int
	var pe *pluginapi.Error
	if err := DecodePayload(json.RawMessage(`[1,2]`), &arr); !errors.As(err, &pe) || pe.Code != pluginapi.CodeInvalidArgument {
		t.Fatalf("DecodePayload non-object = %v, want CodeInvalidArgument", err)
	}
	// 超出 MaxPayloadBytes 必须被 DecodePayload 拒绝，而 DecodePayloadMax 放行且私有 decodePayload 保持大载荷兼容。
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
		t.Fatalf("DecodePayloadMax failed: len=%d err=%v", len(bigObj.Content), err)
	}
	var internalObj struct {
		Content string `json:"content"`
	}
	if err := decodePayload(bigPayload, &internalObj); err != nil || len(internalObj.Content) != len(bigVal) {
		t.Fatalf("internal decodePayload must preserve >256KiB support: len=%d err=%v", len(internalObj.Content), err)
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
