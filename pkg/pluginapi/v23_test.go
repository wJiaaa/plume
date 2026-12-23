package pluginapi

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func TestV23HostAPIRangeAndNegotiation(t *testing.T) {
	if V2_3Range != (VersionRange{Major: 2, MinMinor: 0, MaxMinor: 3}) {
		t.Fatalf("unexpected V2_3Range: %+v", V2_3Range)
	}
	if V2_4Range != (VersionRange{Major: 2, MinMinor: 0, MaxMinor: 4}) {
		t.Fatalf("unexpected V2_4Range: %+v", V2_4Range)
	}
	if V2_5Range != (VersionRange{Major: 2, MinMinor: 0, MaxMinor: 5}) {
		t.Fatalf("unexpected V2_5Range: %+v", V2_5Range)
	}
	if V2_6Range != (VersionRange{Major: 2, MinMinor: 0, MaxMinor: 6}) {
		t.Fatalf("unexpected V2_6Range: %+v", V2_6Range)
	}
	if V2_7Range != (VersionRange{Major: 2, MinMinor: 0, MaxMinor: 7}) {
		t.Fatalf("unexpected V2_7Range: %+v", V2_7Range)
	}
	if V2_8Range != (VersionRange{Major: 2, MinMinor: 0, MaxMinor: 8}) {
		t.Fatalf("unexpected V2_8Range: %+v", V2_8Range)
	}
	if V2_9Range != (VersionRange{Major: 2, MinMinor: 0, MaxMinor: 9}) {
		t.Fatalf("unexpected V2_9Range: %+v", V2_9Range)
	}
	if V2_10Range != (VersionRange{Major: 2, MinMinor: 0, MaxMinor: 10}) {
		t.Fatalf("unexpected V2_10Range: %+v", V2_10Range)
	}
	if V2_11Range != (VersionRange{Major: 2, MinMinor: 0, MaxMinor: 11}) {
		t.Fatalf("unexpected V2_11Range: %+v", V2_11Range)
	}
	if HostAPIRange != V2_11Range {
		t.Fatalf("expected HostAPIRange == V2_11Range, got %+v", HostAPIRange)
	}

	cases := []struct {
		name       string
		host, peer VersionRange
		want       Version
	}{
		{"host_v211_peer_v20", HostAPIRange, V2_0Range, Version{Major: 2, Minor: 0}},
		{"host_v211_peer_v21", HostAPIRange, V2_1Range, Version{Major: 2, Minor: 1}},
		{"host_v211_peer_v22", HostAPIRange, V2_2Range, Version{Major: 2, Minor: 2}},
		{"host_v211_peer_v23", HostAPIRange, V2_3Range, Version{Major: 2, Minor: 3}},
		{"host_v211_peer_v24", HostAPIRange, V2_4Range, Version{Major: 2, Minor: 4}},
		{"host_v211_peer_v25", HostAPIRange, V2_5Range, Version{Major: 2, Minor: 5}},
		{"host_v211_peer_only_25", HostAPIRange, VersionRange{Major: 2, MinMinor: 5, MaxMinor: 5}, Version{Major: 2, Minor: 5}},
		{"host_v211_peer_v26", HostAPIRange, V2_6Range, Version{Major: 2, Minor: 6}},
		{"host_v211_peer_only_26", HostAPIRange, VersionRange{Major: 2, MinMinor: 6, MaxMinor: 6}, Version{Major: 2, Minor: 6}},
		{"host_v211_peer_v27", HostAPIRange, V2_7Range, Version{Major: 2, Minor: 7}},
		{"host_v211_peer_only_27", HostAPIRange, VersionRange{Major: 2, MinMinor: 7, MaxMinor: 7}, Version{Major: 2, Minor: 7}},
		{"host_v211_peer_v28", HostAPIRange, V2_8Range, Version{Major: 2, Minor: 8}},
		{"host_v211_peer_only_28", HostAPIRange, VersionRange{Major: 2, MinMinor: 8, MaxMinor: 8}, Version{Major: 2, Minor: 8}},
		{"host_v211_peer_v29", HostAPIRange, V2_9Range, Version{Major: 2, Minor: 9}},
		{"host_v211_peer_only_29", HostAPIRange, VersionRange{Major: 2, MinMinor: 9, MaxMinor: 9}, Version{Major: 2, Minor: 9}},
		{"host_v211_peer_v210", HostAPIRange, V2_10Range, Version{Major: 2, Minor: 10}},
		{"host_v211_peer_only_210", HostAPIRange, VersionRange{Major: 2, MinMinor: 10, MaxMinor: 10}, Version{Major: 2, Minor: 10}},
		{"host_v211_peer_v211", HostAPIRange, V2_11Range, Version{Major: 2, Minor: 11}},
		{"host_v211_peer_only_211", HostAPIRange, VersionRange{Major: 2, MinMinor: 11, MaxMinor: 11}, Version{Major: 2, Minor: 11}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Negotiate(tc.host, tc.peer)
			if err != nil || got != tc.want {
				t.Fatalf("Negotiate(%+v, %+v) = (%+v, %v), want %+v", tc.host, tc.peer, got, err, tc.want)
			}
		})
	}

	if _, err := Negotiate(V2_2Range, VersionRange{Major: 2, MinMinor: 3, MaxMinor: 3}); err == nil {
		t.Fatal("v2.2 host must reject peer requiring minMinor=3")
	}
	if _, err := Negotiate(V2_3Range, VersionRange{Major: 2, MinMinor: 4, MaxMinor: 4}); err == nil {
		t.Fatal("v2.3 host must reject peer requiring minMinor=4")
	}
	if _, err := Negotiate(V2_4Range, VersionRange{Major: 2, MinMinor: 5, MaxMinor: 5}); err == nil {
		t.Fatal("v2.4 host must reject peer requiring minMinor=5")
	}
	if _, err := Negotiate(V2_5Range, VersionRange{Major: 2, MinMinor: 6, MaxMinor: 6}); err == nil {
		t.Fatal("v2.5 host must reject peer requiring minMinor=6")
	}
	if _, err := Negotiate(V2_6Range, VersionRange{Major: 2, MinMinor: 7, MaxMinor: 7}); err == nil {
		t.Fatal("v2.6 host must reject peer requiring minMinor=7")
	}
	if _, err := Negotiate(V2_7Range, VersionRange{Major: 2, MinMinor: 8, MaxMinor: 8}); err == nil {
		t.Fatal("v2.7 host must reject peer requiring minMinor=8")
	}
	if _, err := Negotiate(V2_8Range, VersionRange{Major: 2, MinMinor: 9, MaxMinor: 9}); err == nil {
		t.Fatal("v2.8 host must reject peer requiring minMinor=9")
	}
	if _, err := Negotiate(V2_9Range, VersionRange{Major: 2, MinMinor: 10, MaxMinor: 10}); err == nil {
		t.Fatal("v2.9 host must reject peer requiring minMinor=10")
	}
	if _, err := Negotiate(V2_10Range, VersionRange{Major: 2, MinMinor: 11, MaxMinor: 11}); err == nil {
		t.Fatal("v2.10 host must reject peer requiring minMinor=11")
	}
	if _, err := Negotiate(HostAPIRange, VersionRange{Major: 2, MinMinor: 12, MaxMinor: 12}); err == nil {
		t.Fatal("v2.11 host must reject peer requiring minMinor=12")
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
