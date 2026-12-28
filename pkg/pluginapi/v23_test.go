package pluginapi

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func TestHostAPIRangeAndStrictNegotiation(t *testing.T) {
	if V2_13Range != (VersionRange{Major: 2, MinMinor: 13, MaxMinor: 13}) {
		t.Fatalf("unexpected V2_13Range: %+v", V2_13Range)
	}
	if HostAPIRange != (VersionRange{Major: 2, MinMinor: 13, MaxMinor: 14}) {
		t.Fatalf("expected HostAPIRange == [2.13, 2.14], got %+v", HostAPIRange)
	}

	got, err := Negotiate(HostAPIRange, V2_13Range)
	if err != nil || got != (Version{Major: 2, Minor: 13}) {
		t.Fatalf("Negotiate(HostAPIRange, V2_13Range) = (%+v, %v), want 2.13", got, err)
	}
	gotWide, err := Negotiate(HostAPIRange, VersionRange{Major: 2, MinMinor: 10, MaxMinor: 15})
	if err != nil || gotWide != (Version{Major: 2, Minor: 14}) {
		t.Fatalf("Negotiate(HostAPIRange, [2.10..2.15]) = (%+v, %v), want 2.14", gotWide, err)
	}
	// 用到 v2.14 控件的插件：新宿主放行，只认 v2.13 的旧宿主必须判不兼容。
	if got, err := Negotiate(HostAPIRange, V2_14Range); err != nil || got != (Version{Major: 2, Minor: 14}) {
		t.Fatalf("Negotiate(HostAPIRange, V2_14Range) = (%+v, %v), want 2.14", got, err)
	}
	if _, err := Negotiate(V2_13Range, V2_14Range); err == nil {
		t.Fatal("v2.13 host must reject a plugin requiring v2.14")
	}

	// 零兼容清旧：v2.0..v2.12 与 v2.15+ 均必须返回 CodeIncompatible。
	for minor := uint16(0); minor <= 12; minor++ {
		if _, err := Negotiate(HostAPIRange, VersionRange{Major: 2, MinMinor: 0, MaxMinor: minor}); err == nil {
			t.Fatalf("host must reject peer maxMinor=%d", minor)
		}
		if _, err := Negotiate(HostAPIRange, VersionRange{Major: 2, MinMinor: minor, MaxMinor: minor}); err == nil {
			t.Fatalf("host must reject peer exact minor=%d", minor)
		}
	}
	if _, err := Negotiate(HostAPIRange, VersionRange{Major: 2, MinMinor: 15, MaxMinor: 15}); err == nil {
		t.Fatal("v2.14 host must reject peer requiring minMinor=15")
	}
}

func TestV27CapabilitiesAndManifestValidation(t *testing.T) {
	if !ValidCapability(CapProviderDefaultModel) || !ValidCapability(CapMCPExternalManage) {
		t.Fatal("v2.7 capabilities must be valid")
	}

	// MCPSyncRequest 使用强类型 MCPServerSpec 编码，不依赖 Claude JSON 或 null 魔法值。
	enabled := true
	rawSync, err := json.Marshal(MCPSyncRequest{
		SourceLabel: "External Hub",
		Servers: []MCPServerSpec{{
			Name:          "docs",
			Transport:     "stdio",
			Command:       "npx",
			Args:          []string{"-y", "docs-mcp"},
			Env:           map[string]string{"MODE": "ro"},
			Enabled:       &enabled,
			TrustReadOnly: true,
		}},
	})
	if err != nil {
		t.Fatalf("marshal sync request: %v", err)
	}
	var decoded MCPSyncRequest
	if err := json.Unmarshal(rawSync, &decoded); err != nil {
		t.Fatalf("unmarshal sync request: %v", err)
	}
	if decoded.SourceLabel != "External Hub" || len(decoded.Servers) != 1 || decoded.Servers[0].Name != "docs" || decoded.Servers[0].Transport != "stdio" || !decoded.Servers[0].TrustReadOnly {
		t.Fatalf("unexpected decoded sync request: %+v", decoded)
	}
	rawEmpty, err := json.Marshal(MCPSyncRequest{SourceLabel: "External Hub", Servers: []MCPServerSpec{}})
	if err != nil {
		t.Fatalf("marshal empty servers: %v", err)
	}
	if string(rawEmpty) != `{"sourceLabel":"External Hub","servers":[]}` {
		t.Fatalf("expected empty array servers, got %s", rawEmpty)
	}

	// provider.default_model 必须同时声明 providers=true。
	badManifest := `{
  "manifestVersion": 2,
  "id": "com.example.defaultmodel",
  "version": "1.0.0",
  "displayName": "Bad Default Model",
  "api": {"major": 2, "minMinor": 7, "maxMinor": 7},
  "runtime": "native-bin",
  "artifacts": {"darwin-arm64": {"path": "bin/darwin-arm64/plugin", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
  "capabilities": [{"name": "provider.default_model"}]
}`
	if _, err := ParseManifest([]byte(badManifest)); err == nil {
		t.Fatal("provider.default_model without providers=true must be rejected")
	}

	badExternalMCPManifest := `{
  "manifestVersion": 2,
  "id": "com.example.magpie",
  "version": "1.0.0",
  "displayName": "Missing MCP Inject",
  "api": {"major": 2, "minMinor": 7, "maxMinor": 7},
  "runtime": "native-bin",
  "artifacts": {"darwin-arm64": {"path": "bin/darwin-arm64/plugin", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
  "capabilities": [{"name": "mcp.external_manage"}]
}`
	if _, err := ParseManifest([]byte(badExternalMCPManifest)); err == nil {
		t.Fatal("mcp.external_manage without inject=[\"plume.mcp\"] must be rejected")
	}

	goodManifest := `{
  "manifestVersion": 2,
  "id": "com.example.magpie",
  "version": "1.0.0",
  "displayName": "Good External Bridge",
  "api": {"major": 2, "minMinor": 7, "maxMinor": 7},
  "runtime": "native-bin",
  "providers": true,
  "inject": ["plume.mcp"],
  "artifacts": {"darwin-arm64": {"path": "bin/darwin-arm64/plugin", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
  "capabilities": [
    {"name": "provider.default_model"},
    {"name": "mcp.external_manage"}
  ]
}`
	if _, err := ParseManifest([]byte(goodManifest)); err != nil {
		t.Fatalf("valid v2.7 manifest rejected: %v", err)
	}
}

func TestManifestV2RejectsLegacyExecutionField(t *testing.T) {
	raw, err := os.ReadFile("manifest-v2.schema.json")
	if err != nil {
		t.Fatalf("read manifest-v2.schema.json: %v", err)
	}
	root, err := strictjson.Parse(raw, 24)
	if err != nil {
		t.Fatalf("manifest-v2.schema.json is not valid strict JSON: %v", err)
	}
	props := root.Get("properties")
	if props == nil {
		t.Fatal("missing properties in manifest-v2.schema.json")
	}
	if props.Get("execution") != nil {
		t.Fatal("legacy properties.execution must be removed from manifest-v2.schema.json")
	}
	manifestWithExec := `{
		"manifestVersion": 2,
		"id": "com.example.demo",
		"version": "1.0.0",
		"displayName": "Demo",
		"api": {"major": 2, "minMinor": 3, "maxMinor": 3},
		"runtime": "native-bin",
		"execution": "direct",
		"artifacts": {
			"darwin-arm64": {"path": "bin/darwin-arm64/plugin", "sha256": "` + validSHA + `"}
		}
	}`
	_, err = ParseManifest([]byte(manifestWithExec))
	var perr *Error
	if !errors.As(err, &perr) || perr.Code != CodeInvalidManifest {
		t.Fatalf("ParseManifest must reject legacy execution field with CodeInvalidManifest, got %v", err)
	}
}

func TestApproveContractValidationAndResultHelpers(t *testing.T) {
	for _, op := range []ApproveOpKind{ApproveOpRead, ApproveOpWrite, ApproveOpBash, ApproveOpNetwork, ApproveOpConfirm} {
		if !ValidApproveOpKind(op) {
			t.Fatalf("expected op %q to be valid", op)
		}
	}
	for _, bad := range []ApproveOpKind{"", "other", "READ", "exec", "confirm_once"} {
		if ValidApproveOpKind(bad) {
			t.Fatalf("expected op %q to be invalid", bad)
		}
	}

	for _, enf := range []ApproveEnforcement{"", EnforcementSandboxed, EnforcementUnsandboxed, EnforcementNativeAutoEscalated} {
		if !ValidApproveEnforcement(enf) {
			t.Fatalf("expected enforcement %q to be valid", enf)
		}
	}
	for _, bad := range []ApproveEnforcement{"none", "SANDBOXED", "full", "auto"} {
		if ValidApproveEnforcement(bad) {
			t.Fatalf("expected enforcement %q to be invalid", bad)
		}
	}

	decisionExpect := []struct {
		dec      ApproveDecisionKind
		valid    bool
		approved bool
		always   bool
	}{
		{ApproveDecisionAutoAllowed, true, true, false},
		{ApproveDecisionAllowOnce, true, true, false},
		{ApproveDecisionAlwaysAllow, true, true, true},
		{ApproveDecisionDenied, true, false, false},
		{ApproveDecisionPolicyDeny, true, false, false},
		{"allow_session", false, false, false},
		{"", false, false, false},
		{"allow", false, false, false},
	}
	for _, tc := range decisionExpect {
		if got := ValidApproveDecisionKind(tc.dec); got != tc.valid {
			t.Fatalf("ValidApproveDecisionKind(%q) = %v, want %v", tc.dec, got, tc.valid)
		}
		res := ApproveResult{Decision: tc.dec}
		if res.IsApproved() != tc.approved || res.IsAlways() != tc.always {
			t.Fatalf("ApproveResult(%q): IsApproved=%v IsAlways=%v, want (%v, %v)", tc.dec, res.IsApproved(), res.IsAlways(), tc.approved, tc.always)
		}
	}

	req := ApproveRequest{
		Op:             ApproveOpWrite,
		Enforcement:    EnforcementUnsandboxed,
		RequestID:      "req-42",
		Paths:          []string{"src/app.go", "go.mod"},
		PathsTruncated: 2,
		PathsComplete:  BoolPtr(false),
		Command:        "apply_patch",
		CWD:            "/workspace",
		Escalate:       true,
		ForceHuman:     true,
		MCPVerified:    true,
		MCPConnection:  "conn-1",
		Title:          "Edit files",
		Description:    "Patch two files",
		Reason:         "Need user check",
		Action:         "write",
		ToolName:       "apply_patch",
		AllowAlways:    true,
		Subject:        "write:src/app.go",
		DiffPath:       "src/app.go",
		DiffOld:        "old\n",
		DiffNew:        "new\n",
		Details:        json.RawMessage(`{"source":"acp"}`),
	}
	if err := ValidateApproveRequest(req); err != nil {
		t.Fatalf("ValidateApproveRequest valid failed: %v", err)
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal ApproveRequest failed: %v", err)
	}
	var roundtrip ApproveRequest
	if err := json.Unmarshal(raw, &roundtrip); err != nil {
		t.Fatalf("unmarshal ApproveRequest failed: %v", err)
	}
	if roundtrip.Op != req.Op || roundtrip.Enforcement != req.Enforcement || roundtrip.RequestID != req.RequestID ||
		len(roundtrip.Paths) != 2 || roundtrip.PathsTruncated != 2 || roundtrip.PathsComplete == nil || *roundtrip.PathsComplete ||
		roundtrip.Command != req.Command || roundtrip.CWD != req.CWD || !roundtrip.Escalate || !roundtrip.ForceHuman ||
		!roundtrip.MCPVerified || roundtrip.MCPConnection != req.MCPConnection || roundtrip.ToolName != req.ToolName {
		t.Fatalf("ApproveRequest roundtrip mismatch: %+v", roundtrip)
	}

	minRaw, err := json.Marshal(ApproveRequest{Op: ApproveOpConfirm, Title: "Simple"})
	if err != nil || string(minRaw) != `{"op":"confirm","title":"Simple"}` {
		t.Fatalf("minimal ApproveRequest json = %s err=%v", string(minRaw), err)
	}

	// 验证 ApproveResult 的 Feedback 与 Interrupt 字段编解码往返。
	denyWithFeedback := ApproveResult{
		Decision:  ApproveDecisionDenied,
		Reason:    "user redirected",
		Feedback:  "use rg instead of grep",
		Interrupt: false,
	}
	fbRaw, err := json.Marshal(denyWithFeedback)
	if err != nil {
		t.Fatalf("marshal ApproveResult feedback failed: %v", err)
	}
	var fbGot ApproveResult
	if err := json.Unmarshal(fbRaw, &fbGot); err != nil || fbGot.Feedback != "use rg instead of grep" || fbGot.Interrupt {
		t.Fatalf("ApproveResult feedback roundtrip mismatch: %+v err=%v", fbGot, err)
	}
	pureDenyRaw, err := json.Marshal(ApproveResult{Decision: ApproveDecisionDenied, Interrupt: true})
	if err != nil || string(pureDenyRaw) != `{"decision":"denied","interrupt":true}` {
		t.Fatalf("ApproveResult pure deny json = %s err=%v", string(pureDenyRaw), err)
	}
	var denyGot ApproveResult
	if err := json.Unmarshal(pureDenyRaw, &denyGot); err != nil || denyGot.Decision != ApproveDecisionDenied || !denyGot.Interrupt {
		t.Fatalf("ApproveResult pure deny roundtrip mismatch: %+v err=%v", denyGot, err)
	}

	for _, badReq := range []ApproveRequest{
		{Title: "missing op"},
		{Op: "other", Title: "unknown op"},
		{Op: ApproveOpBash, Enforcement: "none", Title: "bad enforcement"},
		{Op: ApproveOpWrite, PathsTruncated: -1, Title: "negative truncated"},
	} {
		var perr *Error
		if err := ValidateApproveRequest(badReq); !errors.As(err, &perr) || perr.Code != CodeInvalidArgument {
			t.Fatalf("ValidateApproveRequest(%+v) got %v, want CodeInvalidArgument", badReq, err)
		}
	}
}
