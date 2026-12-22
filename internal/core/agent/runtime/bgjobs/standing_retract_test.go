package bgjobs

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"sync"
	"testing"
	"time"

	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
)

func TestServingDetectorRecognizesBareListeningOutputsAndIgnoresClientErrors(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		wantHit  bool
		wantPort int
	}{
		{
			name:     "python http server without url",
			line:     "Serving HTTP on 0.0.0.0 port 8123 ...\n",
			wantHit:  true,
			wantPort: 8123,
		},
		{
			name:     "go listening colon port",
			line:     "Listening on :5173\n",
			wantHit:  true,
			wantPort: 5173,
		},
		{
			name:     "listening on port word",
			line:     "Server listening on port 9090\n",
			wantHit:  true,
			wantPort: 9090,
		},
		{
			name:     "ipv6 wildcard bare address",
			line:     "bound to [::]:8080\n",
			wantHit:  true,
			wantPort: 8080,
		},
		{
			name:     "bare loopback address",
			line:     "ready at 127.0.0.1:3000\n",
			wantHit:  true,
			wantPort: 3000,
		},
		{
			name:    "client dial error must not trigger standing",
			line:    "dial tcp 127.0.0.1:6379: connect: connection refused\n",
			wantHit: false,
		},
		{
			name:    "plain timestamp must not trigger standing",
			line:    "task started at 12:34\n",
			wantHit: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var d ServingDetector
			got := d.Feed(tc.line)
			if got != tc.wantHit {
				t.Fatalf("Feed(%q)=%v, want %v (urls=%+v)", tc.line, got, tc.wantHit, d.URLs())
			}
			if tc.wantHit {
				urls := d.URLs()
				if len(urls) == 0 || urls[0].Port != tc.wantPort {
					t.Fatalf("unexpected detected URLs for %q: %+v", tc.line, urls)
				}
			}
		})
	}
}

func TestSilentBufferedListeningProcessPromotesToStandingAndZeroesPendingCount(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "plume-test")
	wsDir := t.TempDir()
	sm := scratch.NewManager(t.TempDir())

	changedCh := make(chan string, 8)
	mgr := NewManager(sm, nil, func(sid string) {
		select {
		case changedCh <- sid:
		default:
		}
	})
	mgr.SetListenProbeSchedule(25*time.Millisecond, 50*time.Millisecond)
	mgr.SetSoftStopGrace(50 * time.Millisecond)
	defer mgr.CloseAll()

	// 1. 通过注入可确定性 OS 监听器快照，模拟零 stdout 刷出但子进程已 LISTEN 本地 TCP 端口的场景。
	var snapMu sync.Mutex
	var targetPID int
	mgr.mu.Lock()
	mgr.snapshotListeners = func(context.Context) (map[int]int, []tcpListener, error) {
		snapMu.Lock()
		pid := targetPID
		snapMu.Unlock()
		if pid <= 0 {
			return map[int]int{}, nil, nil
		}
		return map[int]int{pid: 1}, []tcpListener{{PID: pid, Host: "127.0.0.1", Port: 18123}}, nil
	}
	mgr.mu.Unlock()

	snap, err := mgr.Launch(LaunchRequest{
		SessionID:       "sess-silent-srv",
		ToolCallID:      "tc-silent-srv",
		Kind:            KindCommand,
		Command:         "sleep 30",
		Description:     "silent buffered server",
		CWD:             wsDir,
		TopLevelDeliver: true,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
	})
	if err != nil {
		t.Fatalf("Launch failed: %v", err)
	}
	if mgr.PendingCount("sess-silent-srv") != 1 {
		t.Fatalf("启动瞬间未监听前 PendingCount 应为 1，got=%d", mgr.PendingCount("sess-silent-srv"))
	}

	snapMu.Lock()
	targetPID = snap.PID
	snapMu.Unlock()

	deadline := time.After(3 * time.Second)
	for mgr.PendingCount("sess-silent-srv") != 0 {
		select {
		case <-changedCh:
		case <-deadline:
			t.Fatalf("OS 监听端口探测应在零 stdout 下将任务晋升为 standing 并令 PendingCount 归零，got=%d", mgr.PendingCount("sess-silent-srv"))
		}
	}
	gotList := mgr.List("sess-silent-srv")
	if len(gotList) != 1 || !gotList[0].Standing || len(gotList[0].Advertised) == 0 || gotList[0].Advertised[0].Port != 18123 {
		t.Fatalf("晋升后快照应带 Standing=true 与端口 18123，got=%+v", gotList)
	}

	// 2. 若本机有 python3，再跑一条真实非 TTY 管道全缓冲（零 stdout 刷出）+ 真实 OS lsof 探测端到端回归。
	if pyPath, err := exec.LookPath("python3"); err == nil && pyPath != "" {
		freeLn, lerr := net.Listen("tcp", "127.0.0.1:0")
		if lerr != nil {
			t.Fatal(lerr)
		}
		freePort := freeLn.Addr().(*net.TCPAddr).Port
		_ = freeLn.Close()

		realChanged := make(chan string, 8)
		realMgr := NewManager(sm, nil, func(sid string) {
			select {
			case realChanged <- sid:
			default:
			}
		})
		realMgr.SetListenProbeSchedule(80*time.Millisecond, 120*time.Millisecond)
		realMgr.SetSoftStopGrace(50 * time.Millisecond)
		defer realMgr.CloseAll()

		// 故意在非 TTY 下 print（不 flush），仅监听 TCP 端口，真实复现 python3 -m http.server 缓冲症状。
		cmd := fmt.Sprintf(`python3 -c 'import socket,time; s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1); s.bind(("127.0.0.1",%d)); s.listen(1); print("buffered header"); time.sleep(30)'`, freePort)
		if _, err := realMgr.Launch(LaunchRequest{
			SessionID:       "sess-py-buf",
			ToolCallID:      "tc-py-buf",
			Kind:            KindCommand,
			Command:         cmd,
			CWD:             wsDir,
			TopLevelDeliver: true,
			Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
		}); err != nil {
			t.Fatalf("Launch python silent listener failed: %v", err)
		}
		pyDeadline := time.After(6 * time.Second)
		for realMgr.PendingCount("sess-py-buf") != 0 {
			select {
			case <-realChanged:
			case <-pyDeadline:
				t.Fatalf("真实静默缓冲 python 监听进程应经 OS 端口扫描自动晋升 standing=true，PendingCount=%d list=%+v",
					realMgr.PendingCount("sess-py-buf"), realMgr.List("sess-py-buf"))
			}
		}
	}
}

func TestBgJobsRetractTriggeredOnReadOutputFinalAndKillAndStopSession(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "plume-test")
	wsDir := t.TempDir()
	sm := scratch.NewManager(t.TempDir())

	var mu sync.Mutex
	var retracted []string
	deliveredCh := make(chan string, 4)
	mgr := NewManager(sm, func(_, jobID, _ string) {
		deliveredCh <- jobID
	}, nil)
	mgr.SetPollWaitInterval(5 * time.Millisecond)
	mgr.SetSoftStopGrace(50 * time.Millisecond)
	mgr.SetOnRetract(func(sid, jobID string) {
		mu.Lock()
		retracted = append(retracted, sid+":"+jobID)
		mu.Unlock()
	})
	defer mgr.CloseAll()

	// 1. 后台任务快速结束后，调用 ReadOutput 读到终态必须触发 onRetract。
	finSnap, err := mgr.Launch(LaunchRequest{
		SessionID:       "s-retract",
		ToolCallID:      "tc-1",
		Kind:            KindCommand,
		Command:         "echo finished",
		CWD:             wsDir,
		TopLevelDeliver: true,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
	})
	if err != nil {
		t.Fatalf("Launch failed: %v", err)
	}
	select {
	case <-deliveredCh:
	case <-time.After(5 * time.Second):
		t.Fatal("等待快速任务结束超时")
	}
	if _, err := mgr.ReadOutput(context.Background(), "s-retract", finSnap.ID, false); err != nil {
		t.Fatalf("ReadOutput failed: %v", err)
	}

	// 2. 运行中任务被 Kill 与 StopSession 均须触发 onRetract。
	killSnap, err := mgr.Launch(LaunchRequest{
		SessionID:       "s-retract",
		ToolCallID:      "tc-2",
		Kind:            KindCommand,
		Command:         "sleep 30",
		CWD:             wsDir,
		TopLevelDeliver: true,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
	})
	if err != nil {
		t.Fatalf("Launch sleep failed: %v", err)
	}
	if err := mgr.Kill(killSnap.ID, true); err != nil {
		t.Fatalf("Kill failed: %v", err)
	}

	stopSnap, err := mgr.Launch(LaunchRequest{
		SessionID:       "s-stop",
		ToolCallID:      "tc-3",
		Kind:            KindCommand,
		Command:         "sleep 30",
		CWD:             wsDir,
		TopLevelDeliver: true,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: wsDir},
	})
	if err != nil {
		t.Fatalf("Launch sleep 2 failed: %v", err)
	}
	mgr.StopSession("s-stop")

	mu.Lock()
	got := append([]string(nil), retracted...)
	mu.Unlock()
	wantSet := map[string]bool{
		"s-retract:" + finSnap.ID:  false,
		"s-retract:" + killSnap.ID: false,
		"s-stop:" + stopSnap.ID:    false,
	}
	for _, r := range got {
		if _, ok := wantSet[r]; ok {
			wantSet[r] = true
		}
	}
	for k, seen := range wantSet {
		if !seen {
			t.Fatalf("缺失预期撤回回调 %q，actual=%v", k, got)
		}
	}
}
