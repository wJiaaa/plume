package pluginapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

const validSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func goldenManifestJSON() string {
	return `{
  "manifestVersion": 1,
  "id": "com.example.outline",
  "version": "1.2.3",
  "displayName": "Outline Tool",
  "api": {"major": 1, "minMinor": 0, "maxMinor": 0},
  "artifacts": {
    "darwin-arm64": {"path": "bin/darwin-arm64/plugin", "sha256": "` + validSHA + `"},
    "windows-amd64": {"path": "bin/windows-amd64/plugin.exe", "sha256": "` + validSHA + `"}
  },
  "tools": [
    {
      "name": "echo",
      "title": "Echo",
      "description": "Echo back input text.",
      "timeoutMs": 5000,
      "inputSchema": {
        "type": "object",
        "additionalProperties": false,
        "properties": {
          "text": {"type": "string"},
          "count": {"type": "integer"},
          "loud": {"type": "boolean"}
        },
        "required": ["text"]
      },
      "outputSchema": {
        "type": "object",
        "additionalProperties": false,
        "properties": {
          "text": {"type": "string"}
        },
        "required": ["text"]
      }
    }
  ],
  "hooks": ["session.opened", "turn.finished"],
  "capabilities": ["ui.publish"]
}`
}

func TestParseManifestGolden(t *testing.T) {
	m, err := ParseManifest([]byte(goldenManifestJSON()))
	if err != nil {
		t.Fatalf("ParseManifest golden failed: %v", err)
	}
	if m.ID != "com.example.outline" || m.Version != "1.2.3" || len(m.Tools) != 1 || len(m.Artifacts) != 2 {
		t.Fatalf("unexpected parsed manifest: %+v", m)
	}
	// 空数组也必须合法。
	minimal := `{
		"manifestVersion":1,
		"id":"fixture.example",
		"version":"0.0.1",
		"displayName":"Fixture",
		"api":{"major":1,"minMinor":0,"maxMinor":0},
		"artifacts":{"linux-amd64":{"path":"bin/linux-amd64/plugin","sha256":"` + validSHA + `"}},
		"tools":[],"hooks":[],"capabilities":[]
	}`
	if _, err := ParseManifest([]byte(minimal)); err != nil {
		t.Fatalf("minimal manifest failed: %v", err)
	}
}

func TestParseManifestRejectsInvalidCases(t *testing.T) {
	base := goldenManifestJSON()
	cases := []struct {
		name string
		raw  []byte
	}{
		{"empty", nil},
		{"too_large", []byte(strings.Repeat(" ", MaxManifestBytes+1))},
		{"invalid_utf8", []byte("{\"manifestVersion\":1,\"id\":\"\xff\"}")},
		{"trailing_value", []byte(base + " {}")},
		{"duplicate_key", []byte(`{"manifestVersion":1,"manifestVersion":1}`)},
		{"escaped_duplicate_key", []byte(`{"manifestVersion":1,"id":"com.a.b","\u0069d":"com.a.b"}`)},
		{"unknown_field", []byte(strings.Replace(base, `"hooks":`, `"extra":1,"hooks":`, 1))},
		{"null_field", []byte(strings.Replace(base, `"hooks": ["session.opened", "turn.finished"]`, `"hooks": null`, 1))},
		{"float_manifest_version", []byte(strings.Replace(base, `"manifestVersion": 1`, `"manifestVersion": 1.0`, 1))},
		{"reserved_plume_namespace", []byte(strings.Replace(base, `"com.example.outline"`, `"plume.builtin"`, 1))},
		{"version_leading_zero", []byte(strings.Replace(base, `"1.2.3"`, `"01.2.3"`, 1))},
		{"version_prerelease", []byte(strings.Replace(base, `"1.2.3"`, `"1.2.3-alpha.1"`, 1))},
		{"version_overflow", []byte(strings.Replace(base, `"1.2.3"`, `"2147483648.0.0"`, 1))},
		{"api_min_gt_max", []byte(strings.Replace(base, `"minMinor": 0, "maxMinor": 0`, `"minMinor": 2, "maxMinor": 1`, 1))},
		{"artifact_path_target_mismatch", []byte(strings.Replace(base, `"bin/darwin-arm64/plugin"`, `"bin/linux-amd64/plugin"`, 1))},
		{"non_windows_exe", []byte(strings.Replace(base, `"bin/darwin-arm64/plugin"`, `"bin/darwin-arm64/plugin.exe"`, 1))},
		{"windows_missing_exe", []byte(strings.Replace(base, `"bin/windows-amd64/plugin.exe"`, `"bin/windows-amd64/plugin"`, 1))},
		{"uppercase_sha256", []byte(strings.Replace(base, validSHA, strings.ToUpper(validSHA), 1))},
		{"duplicate_hook", []byte(strings.Replace(base, `"turn.finished"`, `"session.opened"`, 1))},
		{"duplicate_capability", []byte(strings.Replace(base, `["ui.publish"]`, `["ui.publish","ui.publish"]`, 1))},
		{"required_not_subset", []byte(strings.Replace(base, `"required": ["text"]`, `"required": ["missing_prop"]`, 1))},
		{"additional_properties_true", []byte(strings.Replace(base, `"additionalProperties": false`, `"additionalProperties": true`, 1))},
		{"timeout_too_small", []byte(strings.Replace(base, `"timeoutMs": 5000`, `"timeoutMs": 49`, 1))},
		{"timeout_too_large", []byte(strings.Replace(base, `"timeoutMs": 5000`, `"timeoutMs": 30001`, 1))},
		{"deep_nesting", []byte(strings.Repeat(`{"a":`, 18) + `1` + strings.Repeat(`}`, 18))},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseManifest(tc.raw)
			if err == nil {
				t.Fatalf("expected error for case %s, got nil", tc.name)
			}
			var perr *Error
			if !errors.As(err, &perr) || perr.Code != CodeInvalidManifest {
				t.Fatalf("expected invalid_manifest error, got %T %v", err, err)
			}
		})
	}
}

func TestManifestDuplicateToolsAndBuiltinNamespace(t *testing.T) {
	spec := ObjectSpec{
		Type:       "object",
		Properties: map[string]FieldSpec{"text": {Type: "string"}},
		Required:   []string{"text"},
	}
	m := Manifest{
		ManifestVersion: 1,
		ID:              "plume.echo",
		Version:         "1.0.0",
		DisplayName:     "Built-in Echo",
		API:             V1Range,
		Tools: []ToolDef{
			{Name: "echo", Title: "Echo", Description: "Echo", InputSchema: spec, OutputSchema: spec},
		},
	}
	if err := m.Validate(); err == nil {
		t.Fatal("external Validate must reject plume.* namespace and empty artifacts")
	}
	if err := m.ValidateBuiltin(); err != nil {
		t.Fatalf("ValidateBuiltin should allow plume.* with empty artifacts: %v", err)
	}
	m.Tools = append(m.Tools, ToolDef{Name: "echo", Title: "Dup", Description: "Dup", InputSchema: spec, OutputSchema: spec})
	if err := m.ValidateBuiltin(); err == nil {
		t.Fatal("ValidateBuiltin must reject duplicate tool names")
	}
}

func TestNegotiate(t *testing.T) {
	got, err := Negotiate(VersionRange{Major: 1, MinMinor: 0, MaxMinor: 3}, VersionRange{Major: 1, MinMinor: 1, MaxMinor: 5})
	if err != nil || got != (Version{Major: 1, Minor: 3}) {
		t.Fatalf("expected 1.3, got %v err=%v", got, err)
	}
	for _, tc := range []struct {
		name       string
		host, peer VersionRange
	}{
		{"major_mismatch", VersionRange{1, 0, 0}, VersionRange{2, 0, 0}},
		{"disjoint_minor", VersionRange{1, 0, 1}, VersionRange{1, 2, 3}},
		{"invalid_host_range", VersionRange{1, 3, 2}, VersionRange{1, 0, 5}},
		{"invalid_peer_range", VersionRange{1, 0, 5}, VersionRange{1, 3, 2}},
		{"zero_major", VersionRange{0, 0, 0}, VersionRange{0, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Negotiate(tc.host, tc.peer)
			var perr *Error
			if !errors.As(err, &perr) || perr.Code != CodeIncompatible {
				t.Fatalf("expected incompatible, got %v", err)
			}
		})
	}
}

func TestObjectSpecValidateValue(t *testing.T) {
	spec := ObjectSpec{
		Type: "object",
		Properties: map[string]FieldSpec{
			"text":  {Type: "string"},
			"count": {Type: "integer"},
			"flag":  {Type: "boolean"},
		},
		Required: []string{"text"},
	}

	validCases := []string{
		`{"text":"hello"}`,
		`{"text":"hello","count":9007199254740991,"flag":false}`,
		`{"text":"","count":-9007199254740991,"flag":true}`,
	}
	for _, raw := range validCases {
		if err := spec.ValidateValue(json.RawMessage(raw)); err != nil {
			t.Fatalf("expected valid for %s, got %v", raw, err)
		}
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{"missing_required", `{}`},
		{"extra_property", `{"text":"ok","unknown":1}`},
		{"nested_object", `{"text":{"a":1}}`},
		{"array_value", `{"text":["a"]}`},
		{"null_value", `{"text":null}`},
		{"float_for_integer", `{"text":"ok","count":1.0}`},
		{"exp_for_integer", `{"text":"ok","count":1e2}`},
		{"int_overflow_safe", `{"text":"ok","count":9007199254740992}`},
		{"int_underflow_safe", `{"text":"ok","count":-9007199254740992}`},
		{"string_too_many_runes", `{"text":"` + strings.Repeat("a", MaxStringFieldRunes+1) + `"}`},
		{"duplicate_key", `{"text":"a","text":"b"}`},
		{"trailing_value", `{"text":"a"}{}`},
		{"not_object", `["a"]`},
		{"too_large", `{"text":"` + strings.Repeat("a", MaxToolPayloadBytes) + `"}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := spec.ValidateValue(json.RawMessage(tc.raw)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestErrorSemanticsAndWireEncoding(t *testing.T) {
	allCodes := []Code{
		CodeInvalidManifest, CodeIncompatible, CodeUntrusted, CodeIsolationUnavailable,
		CodePermissionDenied, CodeNotFound, CodeInvalidArgument, CodeInvalidResult,
		CodeProtocolError, CodeUnsupported, CodeHandlerError, CodeCancelled,
		CodeDeadlineExceeded, CodeProcessExited, CodeBusy, CodeCircuitOpen,
	}
	if len(allCodes) != 16 {
		t.Fatalf("expected 16 codes, got %d", len(allCodes))
	}
	for _, c := range allCodes {
		if !ValidCode(c) {
			t.Fatalf("code %q should be valid", c)
		}
		e := NewError(c, "msg")
		if err := e.Validate(); err != nil {
			t.Fatalf("code %q produced invalid error: %v", c, err)
		}
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		s := string(raw)
		if !strings.Contains(s, `"retryable":`) {
			t.Fatalf("wire error must always contain retryable: %s", s)
		}
		if c == CodeBusy {
			if !e.Retryable || e.RetryAfterMs != 100 || !strings.Contains(s, `"retryAfterMs":100`) {
				t.Fatalf("unexpected busy error: %s", s)
			}
		} else if c == CodeCircuitOpen {
			if !e.Retryable || strings.Contains(s, `"retryAfterMs"`) {
				t.Fatalf("zero retryAfterMs must be omitted: %s", s)
			}
		} else {
			if e.Retryable || strings.Contains(s, `"retryAfterMs"`) {
				t.Fatalf("code %q must not be retryable: %s", c, s)
			}
		}
	}

	long := strings.Repeat("界", 300)
	sanitized := SanitizeMessage("line1\n" + long)
	if len([]rune(sanitized)) > MaxErrorMessageRunes {
		t.Fatalf("sanitized message exceeded 256 runes: %d", len([]rune(sanitized)))
	}
}

func TestWireReadWriteFrameGoldenAndNegative(t *testing.T) {
	// 规格第 8 节金样。
	reqLine := `{"v":1,"kind":"request","id":"h:2","op":"tool.call","timeoutMs":5000,"body":{"callId":"h:2","tool":"echo","input":{"text":"Plume"}}}`
	respLine := `{"v":1,"kind":"response","id":"h:2","ok":true,"body":{"output":{"text":"Plume"}}}`

	br := bufio.NewReader(strings.NewReader(reqLine + "\n" + respLine + "\n"))
	env1, err := ReadFrame(br)
	if err != nil {
		t.Fatalf("ReadFrame req failed: %v", err)
	}
	if env1.Kind != KindRequest || env1.ID != "h:2" || env1.Op != OpToolCall || env1.TimeoutMs != 5000 {
		t.Fatalf("unexpected req env: %+v", env1)
	}
	tc, err := DecodeToolCall(env1.Body)
	if err != nil || tc.CallID != "h:2" || tc.Tool != "echo" {
		t.Fatalf("unexpected tool call: %+v err=%v", tc, err)
	}

	env2, err := ReadFrame(br)
	if err != nil {
		t.Fatalf("ReadFrame resp failed: %v", err)
	}
	if env2.Kind != KindResponse || env2.OK == nil || !*env2.OK {
		t.Fatalf("unexpected resp env: %+v", env2)
	}
	tr, err := DecodeToolResult(env2.Body)
	if err != nil || string(tr.Output) != `{"text":"Plume"}` {
		t.Fatalf("unexpected tool result: %+v err=%v", tr, err)
	}
	if _, err := ReadFrame(br); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF at stream boundary, got %v", err)
	}

	// WriteFrame 往返校验。
	var buf bytes.Buffer
	if err := WriteFrame(&buf, env1); err != nil {
		t.Fatalf("WriteFrame failed: %v", err)
	}
	got, err := ReadFrame(bufio.NewReader(&buf))
	if err != nil || got.ID != env1.ID || got.Op != env1.Op {
		t.Fatalf("roundtrip failed: %+v err=%v", got, err)
	}

	// 未知 request op 在帧层面放行，便于分派层返回 unsupported。
	unknownOpReq := `{"v":1,"kind":"request","id":"h:3","op":"future.op","timeoutMs":1000,"body":{}}` + "\n"
	if env, err := ReadFrame(bufio.NewReader(strings.NewReader(unknownOpReq))); err != nil || env.Op != "future.op" {
		t.Fatalf("unknown request op should decode for unsupported dispatch, got %+v err=%v", env, err)
	}

	badFrames := []struct {
		name string
		raw  string
	}{
		{"empty_line", "\n"},
		{"crlf", `{"v":1,"kind":"notify","op":"cancel","body":{"requestId":"h:1"}}` + "\r\n"},
		{"truncated_eof", `{"v":1,"kind":"notify","op":"cancel","body":{"requestId":"h:1"}}`},
		{"batch_array", `[{"v":1,"kind":"notify","op":"cancel","body":{"requestId":"h:1"}}]` + "\n"},
		{"multiline", "{\n\"v\":1\n}\n"},
		{"oversized_frame", `{"v":1,"kind":"notify","op":"cancel","body":{"x":"` + strings.Repeat("a", MaxFrameBytes) + `"}}` + "\n"},
		{"leading_zero_id", `{"v":1,"kind":"request","id":"h:01","op":"ping","timeoutMs":100,"body":{}}` + "\n"},
		{"zero_id", `{"v":1,"kind":"request","id":"h:0","op":"ping","timeoutMs":100,"body":{}}` + "\n"},
		{"bad_prefix_id", `{"v":1,"kind":"request","id":"x:1","op":"ping","timeoutMs":100,"body":{}}` + "\n"},
		{"timeout_zero", `{"v":1,"kind":"request","id":"h:1","op":"ping","timeoutMs":0,"body":{}}` + "\n"},
		{"timeout_too_high", `{"v":1,"kind":"request","id":"h:1","op":"ping","timeoutMs":30001,"body":{}}` + "\n"},
		{"ok_true_with_error", `{"v":1,"kind":"response","id":"h:1","ok":true,"body":{},"error":{"code":"busy","message":"x","retryable":true}}` + "\n"},
		{"ok_false_with_body", `{"v":1,"kind":"response","id":"h:1","ok":false,"body":{},"error":{"code":"busy","message":"x","retryable":true}}` + "\n"},
		{"bad_retryable_flag", `{"v":1,"kind":"response","id":"h:1","ok":false,"error":{"code":"not_found","message":"x","retryable":true}}` + "\n"},
		{"unknown_notify_op", `{"v":1,"kind":"notify","op":"ping","body":{}}` + "\n"},
		{"null_system_field", `{"v":1,"kind":"request","id":"h:1","op":"ping","timeoutMs":100,"body":{},"error":null}` + "\n"},
		{"duplicate_key", `{"v":1,"v":1,"kind":"notify","op":"cancel","body":{"requestId":"h:1"}}` + "\n"},
	}
	for _, tc := range badFrames {
		t.Run(tc.name, func(t *testing.T) {
			// 用小缓冲验证 ReadSlice 分片限长保护。
			r := bufio.NewReaderSize(strings.NewReader(tc.raw), 64)
			_, err := ReadFrame(r)
			var perr *Error
			if !errors.As(err, &perr) || perr.Code != CodeProtocolError {
				t.Fatalf("expected protocol_error for %s, got %v", tc.name, err)
			}
		})
	}
}
