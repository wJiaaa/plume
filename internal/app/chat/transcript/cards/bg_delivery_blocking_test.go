package cards

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/session"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
)

func TestBackgroundDeliveryMidTurnSyntheticCollapsesToSummaryWithoutRawXML(t *testing.T) {
	// 1. 单条带多行转义引号命令的 MidTurn+Synthetic 后台通知。
	single := &statetranscript.ChatMessage{
		Id:   10,
		Mine: true,
		Done: true,
		Delivery: &session.RecordDeliveryMeta{
			Kind:    "bg_job",
			Status:  "done",
			Summary: "job-7",
		},
		Text: `<background_job id="job-7" command="set -e\necho \"hello world\"" status="exited">hello world</background_job>`,
	}
	if !IsBackgroundCommandDelivery(single) {
		t.Fatal("带 bg_job 元数据的 MidTurn/Synthetic 后台通知应识别为后台命令送达而非人类气泡")
	}
	tc := BuildBackgroundDeliveryToolCall([]*statetranscript.ChatMessage{single})
	if tc == nil || tc.Name != "bg_delivery" {
		t.Fatalf("应折叠生成 bg_delivery 工具摘要行，got=%+v", tc)
	}
	if strings.Contains(tc.Summary, "<background_job") || !strings.Contains(tc.Summary, "set -e") {
		t.Fatalf("摘要应为人类可读命令首行且绝不含原始 XML，got=%q", tc.Summary)
	}

	// 2. 4 个后台任务聚合后的批量消息（带 DeliveredHeader）。
	batch := &statetranscript.ChatMessage{
		Id:   11,
		Mine: true,
		Done: true,
		Text: delivery.DeliveredHeader + "\n" +
			`<background_job id="job-1" command="make test" status="exited">ok</background_job>` + "\n" +
			`<background_job id="job-2" command="make vet" status="exited">ok</background_job>` + "\n" +
			`<background_job id="job-3" command="make build" status="exited">ok</background_job>` + "\n" +
			`<background_job id="job-4" command="make lint" status="exited">ok</background_job>`,
	}
	if !IsBackgroundCommandDelivery(batch) {
		t.Fatal("多条 <background_job> 批量消息必须归类为后台系统送达")
	}
	batchTC := BuildBackgroundDeliveryToolCall([]*statetranscript.ChatMessage{batch})
	if batchTC == nil || batchTC.Summary != "4 个后台命令结束" {
		t.Fatalf("4 个后台任务聚合应呈现「4 个后台命令结束」，got=%+v", batchTC)
	}

	// 3. 监视器与定时唤醒同样被识别并生成清爽中文摘要。
	mon := &statetranscript.ChatMessage{
		Id:       12,
		Mine:     true,
		Done:     true,
		Delivery: &session.RecordDeliveryMeta{Kind: "bg_monitor", Status: "done"},
		Text:     `<background_monitor id="mon-1" command="tail -f server.log">ready</background_monitor>`,
	}
	if !IsBackgroundCommandDelivery(mon) {
		t.Fatal("background_monitor 应识别为后台系统通知")
	}
	if got := BuildBackgroundDeliveryToolCall([]*statetranscript.ChatMessage{mon}).Summary; !strings.Contains(got, "后台监视") || strings.Contains(got, "<background_monitor") {
		t.Fatalf("监视器摘要异常：%q", got)
	}

	wake := &statetranscript.ChatMessage{
		Id:       13,
		Mine:     true,
		Done:     true,
		Delivery: &session.RecordDeliveryMeta{Kind: "scheduled_wakeup", Status: "done"},
		Text:     `<scheduled_wakeup id="wk-1" kind="timer" reason="检查构建产物">fire</scheduled_wakeup>`,
	}
	if !IsBackgroundCommandDelivery(wake) {
		t.Fatal("scheduled_wakeup 应识别为后台系统通知")
	}
	if got := BuildBackgroundDeliveryToolCall([]*statetranscript.ChatMessage{wake}).Summary; !strings.Contains(got, "定时唤醒") || !strings.Contains(got, "检查构建产物") {
		t.Fatalf("定时唤醒摘要异常：%q", got)
	}
}

func TestHasBlockingBackgroundWorkUnblocksWhenSilentServerPromotedStanding(t *testing.T) {
	pyPath, err := exec.LookPath("python3")
	if err != nil || pyPath == "" {
		t.Skip("python3 not installed")
	}
	freeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := freeLn.Addr().(*net.TCPAddr).Port
	_ = freeLn.Close()

	wsDir := t.TempDir()
	changedCh := make(chan string, 16)
	mgr := bgjobs.NewManager(scratch.NewManager(t.TempDir()), nil, func(sid string) {
		select {
		case changedCh <- sid:
		default:
		}
	})
	mgr.SetListenProbeSchedule(80*time.Millisecond, 120*time.Millisecond)
	mgr.SetSoftStopGrace(50 * time.Millisecond)
	t.Cleanup(mgr.CloseAll)

	cmd := fmt.Sprintf(`python3 -c 'import socket,time; s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1); s.bind(("127.0.0.1",%d)); s.listen(1); time.sleep(30)'`, port)
	if _, err := mgr.Launch(bgjobs.LaunchRequest{
		SessionID:       "s-preview",
		ToolCallID:      "tc-preview",
		Kind:            bgjobs.KindCommand,
		Command:         cmd,
		CWD:             wsDir,
		TopLevelDeliver: true,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
	}); err != nil {
		t.Fatalf("Launch silent server failed: %v", err)
	}

	a := &state.App{
		RT: &state.Runtime{Ext: &state.ExtensionHub{BgJobs: mgr}},
	}

	// 等待 OS 端口扫描自动将静默预览进程晋升为 standing=true；随后 HasBlockingBackgroundWork 立即解除阻塞，交付卡可正常结算。
	timeout := time.NewTimer(6 * time.Second)
	defer timeout.Stop()
	for HasBlockingBackgroundWork(a, "s-preview") {
		select {
		case <-changedCh:
		case <-timeout.C:
			t.Fatalf("静默监听端口的预览进程晋升 standing=true 后 HasBlockingBackgroundWork 应立即返回 false，jobs=%+v", mgr.List("s-preview"))
		}
	}
	_ = context.Background()
}

func TestBlockingWorkOnlyCountsManagedChildren(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{RT: rt}
	ledger := rt.Collab.Tasks()
	if err := ledger.Upsert(delivery.TaskRecord{
		ID: "native", ParentSessionID: "parent", Origin: delivery.TaskOriginProviderNative, State: delivery.TaskRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if HasBlockingBackgroundWork(a, "parent") {
		t.Fatal("原生任务不应阻塞交付")
	}
	if err := ledger.Upsert(delivery.TaskRecord{ID: "queued", ParentSessionID: "parent", State: delivery.TaskQueued}); err != nil {
		t.Fatal(err)
	}
	if !HasBlockingBackgroundWork(a, "parent") {
		t.Fatal("托管任务排队时应阻塞交付")
	}
	if _, ok := ledger.Cancel("queued", delivery.TaskStopAborted); !ok || HasBlockingBackgroundWork(a, "parent") {
		t.Fatal("托管任务停止后应解除阻塞")
	}
}
