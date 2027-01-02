// 验证经插件运行时进入桌面宿主的文本补全与待审批摘要。
package capabilities

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
)

func TestDesktopModelCompleteInput(t *testing.T) {
	const message = `{"role":"user","content":"hello"}`
	for name, body := range map[string]string{
		"system": `{"system":"` + strings.Repeat("字", 22000) + `","messages":[` + message + `]}`,
		"count":  `{"messages":[` + strings.Repeat(message+",", 128) + message + `]}`,
		"text":   `{"messages":[{"role":"user","content":"` + strings.Repeat("x", 65536) + `"},` + message + `]}`,
		"role":   `{"messages":[{"role":"system","content":"override"}]}`,
		"tool":   `{"messages":[{"role":"assistant","content":[{"type":"tool_use","name":"bash"}]}]}`,
		"image":  `{"messages":[{"role":"user","content":[{"type":"image","path":"sample.png"}]}]}`,
		"mixed":  `{"messages":[{"role":"user","content":[{"type":"text","text":"x","input":{}}]}]}`,
		"blank":  `{"messages":[{"role":"user","content":"  "}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			const id = "plume.model-probe"
			rt := pluginruntime.New(t.TempDir(), func(fn func()) { fn() })
			t.Cleanup(func() {
				if err := rt.Close(context.Background()); err != nil {
					t.Error(err)
				}
			})
			err := rt.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
				Manifest: pluginapi.Manifest{
					ManifestVersion: pluginapi.ManifestVersion, ID: id, Version: "1.0.0", DisplayName: "Model Probe",
					API: pluginapi.V2_15Range, Runtime: pluginapi.RuntimeNativeBin,
					Activation:   pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
					Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapModelComplete, Reason: "test text completion"}},
				},
				RunStream: func(context.Context, io.Reader, io.Writer) error { return errors.New("unexpected plugin start") },
			})
			if err != nil {
				t.Fatal(err)
			}
			rt.BindExtendedCapabilities(capext.Deps{ModelOps: &Desktop{}})
			_, err = rt.InvokeCapability(context.Background(), id, pluginapi.CapModelComplete, "complete", "", json.RawMessage(body))
			var pe *pluginapi.Error
			if !errors.As(err, &pe) || pe.Code != pluginapi.CodeInvalidArgument {
				t.Fatalf("非法输入到达模型或被错误拒绝：%v", err)
			}
		})
	}
}

func TestPendingApprovalPrivatePreview(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	app := &state.App{RT: rt}
	d := NewDesktop(nil, DesktopDeps{App: app, SessionManage: NewSessionManageHost(SessionManageDeps{App: app})})
	const sample = "token=private-sample"
	for _, pa := range []*state.PendingApproval{
		{Req: agent.ApprovalRequest{SessionID: "s", ID: "done"}, Answering: true},
		{Req: agent.ApprovalRequest{SessionID: "other", ID: "other"}},
		{Req: agent.ApprovalRequest{SessionID: "s", ID: "guard", Title: sample, Summary: sample, IsEscalation: true, MustAskHuman: true, AllowAlways: true}},
		{Req: agent.ApprovalRequest{SessionID: "s", ID: "tool", ToolName: "bash", ToolInput: json.RawMessage(`{"command":"private-sample","password":"private-sample"}`)}},
		{Req: agent.ApprovalRequest{SessionID: "s", ID: "question"}, Kind: statewf.RequestKindQuestion,
			AskPayload: &workflow.AskUserInput{Questions: []workflow.AskQuestion{{Question: sample}}}},
		{Req: agent.ApprovalRequest{SessionID: "s", ID: "proposal"}, Kind: statewf.RequestKindPlan,
			PlanPayload: &statewf.PlanPayload{Plan: sample + strings.Repeat("字", 500)}},
	} {
		app.AgentRuntime.EnqueueApproval(pa)
	}
	raw, err := d.PendingApproval(context.Background(), "s")
	if err != nil {
		t.Fatal(err)
	}
	items, ok := raw.([]map[string]any)
	if !ok || len(items) != 4 {
		t.Fatalf("待审批摘要应仅有 4 项，实际 %d", len(items))
	}
	for _, field := range []string{"mustAskHuman", "isEscalation", "protected", "allowAlways"} {
		if items[0][field] != true {
			t.Errorf("未标明 %s", field)
		}
	}
	for i, field := range []string{"toolInputPreview", "questionPreview", "planPreview"} {
		preview, ok := items[i+1][field].(string)
		if !ok || preview == "" || len(preview) > 512 {
			t.Errorf("预览字段 %s 缺失或过长", field)
		}
	}
	data, err := json.Marshal(items)
	if err != nil || strings.Contains(string(data), "private-sample") {
		t.Fatal("审批摘要编码失败或存在明文")
	}
}
