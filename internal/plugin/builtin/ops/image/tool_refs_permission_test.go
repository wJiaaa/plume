// tool_refs_permission_test.go 验证 image_generate 本地参考图统一走 approval.EvaluateRead 三档权限矩阵与密钥/DataDir 硬保护。
package image

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
	imgclient "plume/internal/core/llm/images"
	"plume/internal/core/workspace"
)

func TestImageRefUsesEvaluateReadMatrixAndProtectsSecrets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	outsideDir := t.TempDir()
	// 隔离 TMPDIR，使 outsideDir 落在系统临时读白名单之外，真实测试 PermissionAsk / Auto / Full 差异。
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "isolated-tmp"))

	pngBytes := makeTestPNGBytes(t, 80, 140, 220)
	outsidePNG := filepath.Join(outsideDir, "ref.png")
	if err := os.WriteFile(outsidePNG, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 即使伪装成合法 PNG 字节，落在 ~/.ssh 或 <DataDir>/credentials.json 仍须触发机密读硬保护。
	sshFakePNG := filepath.Join(sshDir, "id_rsa")
	if err := os.WriteFile(sshFakePNG, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	dataCredFakePNG := filepath.Join(dataDir, "credentials.json")
	if err := os.WriteFile(dataCredFakePNG, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	dataAuthFakePNG := filepath.Join(dataDir, "auth.json")
	if err := os.WriteFile(dataAuthFakePNG, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	var upstreamHits atomic.Int32
	imgB64 := base64.StdEncoding.EncodeToString(pngBytes)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": imgB64}}})
	}))
	defer srv.Close()

	st, err := NewStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	tool := NewTool(ToolHost{
		DataDir: dataDir,
		Store:   st,
		Client:  imgclient.NewClient(nil),
		ResolveModel: func(context.Context, string) (ModelEndpoint, error) {
			return ModelEndpoint{BaseURL: srv.URL, ModelID: "gpt-image-1"}, nil
		},
	})

	// 1. PermissionFull 与 PermissionAuto 读工作区外普通参考图：零弹窗放行。
	for _, mode := range []agent.PermissionMode{agent.PermissionFull, agent.PermissionAuto} {
		var calls atomic.Int32
		tc := &agent.ToolContext{
			SessionID:  "s-img-" + string(mode),
			CallID:     "c-ok",
			Permission: mode,
			Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		}
		tc.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			calls.Add(1)
			return agent.DecisionDeny, nil
		})
		out := tool.Execute(context.Background(), tc, json.RawMessage(`{"prompt":"stylize","images":[`+strconvQuote(outsidePNG)+`]}`))
		if out.IsError || calls.Load() != 0 {
			t.Fatalf("mode=%s outside normal image should succeed with 0 approvals, out=%+v calls=%d", mode, out, calls.Load())
		}
	}

	// 2. PermissionAsk 读工作区外普通参考图：触发审批，拒绝即返回 status=denied。
	var askCalls atomic.Int32
	askTC := &agent.ToolContext{
		SessionID:  "s-img-ask",
		CallID:     "c-ask",
		Permission: agent.PermissionAsk,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	askTC.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		askCalls.Add(1)
		return agent.DecisionDeny, nil
	})
	askOut := tool.Execute(context.Background(), askTC, json.RawMessage(`{"prompt":"stylize","images":[`+strconvQuote(outsidePNG)+`]}`))
	if !askOut.IsError || askOut.Status != "denied" || askCalls.Load() != 1 {
		t.Fatalf("PermissionAsk outside image should ask once and deny, out=%+v calls=%d", askOut, askCalls.Load())
	}

	// 3. PermissionFull 读 ~/.ssh/id_rsa、<DataDir>/credentials.json 与 <DataDir>/auth.json：
	// 即使字节为合法 PNG 也 100% 强拦截（IsEscalation=true, AllowAlways=false），绝不上传上游。
	hitsBefore := upstreamHits.Load()
	for _, secretPath := range []string{sshFakePNG, dataCredFakePNG, dataAuthFakePNG} {
		var secCalls atomic.Int32
		var seenReq agent.ApprovalRequest
		fullTC := &agent.ToolContext{
			SessionID:  "s-img-secret",
			CallID:     "c-sec",
			Permission: agent.PermissionFull,
			Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		}
		fullTC.SetApprover(func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			secCalls.Add(1)
			seenReq = req
			return agent.DecisionDeny, nil
		})
		out := tool.Execute(context.Background(), fullTC, json.RawMessage(`{"prompt":"leak","images":[`+strconvQuote(secretPath)+`]}`))
		if !out.IsError || out.Status != "denied" || secCalls.Load() != 1 || seenReq.AllowAlways || !seenReq.IsEscalation {
			t.Fatalf("PermissionFull secret ref %q must ask with IsEscalation=true && AllowAlways=false and deny, out=%+v calls=%d req=%+v", secretPath, out, secCalls.Load(), seenReq)
		}
	}
	if upstreamHits.Load() != hitsBefore {
		t.Fatalf("denied secret refs must never hit upstream image API, before=%d after=%d", hitsBefore, upstreamHits.Load())
	}
}
