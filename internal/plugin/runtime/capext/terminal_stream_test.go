// terminal_stream_test.go 压测 terminal.stream 的 5MB 连续吞吐、并发 resize/input、配额、背压取消、跨插件隔离与代际清理。
package capext

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

func mustJSONRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestTerminalStream5MBThroughputConcurrentResizeAndIsolation(t *testing.T) {
	baseGoroutines := runtime.NumGoroutine()
	var resizeCount, inputCount, detachCount atomic.Int32
	var closedCalls atomic.Int32

	mgr := NewTerminalStreamManager(TerminalStreamConfig{
		OnInstanceEvent: func(pluginID string, gen uint64, ev pluginapi.TerminalStreamEvent) {
			if pluginID != "com.example.term" || gen != 1 {
				return
			}
			switch ev.Kind {
			case "resize":
				resizeCount.Add(1)
			case "input":
				inputCount.Add(1)
			case "detach":
				detachCount.Add(1)
			}
		},
		OnStreamClosed: func(_, _ string) {
			closedCalls.Add(1)
		},
	})
	defer mgr.CloseAll()

	callerA := capgate.CallerIdentity{PluginID: "com.example.term", InstanceGen: 1}
	callerB := capgate.CallerIdentity{PluginID: "com.other.plug", InstanceGen: 1}
	ctx := context.Background()

	if _, err := mgr.HandleCapability(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapTerminalStream, Action: "open",
		Payload: mustJSONRaw(t, pluginapi.TerminalStreamOpenRequest{StreamID: "pty-1", Title: "prod", Cols: 120, Rows: 40}),
	}); err != nil {
		t.Fatalf("open stream failed: %v", err)
	}

	// 跨插件查询、写入、关闭必须全部拒绝。
	if _, ok := mgr.LookupStream("com.other.plug", "pty-1"); ok {
		t.Fatal("cross-plugin LookupStream must return false")
	}
	if _, err := mgr.HandleCapability(ctx, capgate.Request{
		Caller: callerB, Capability: pluginapi.CapTerminalStream, Action: "write_output",
		Payload: mustJSONRaw(t, pluginapi.TerminalStreamWriteRequest{StreamID: "pty-1", DataBase64: base64.StdEncoding.EncodeToString([]byte("x"))}),
	}); err == nil {
		t.Fatal("cross-plugin write_output must fail")
	}

	conn, ok := mgr.LookupStream("com.example.term", "pty-1")
	if !ok {
		t.Fatal("expected stream visible to owner plugin")
	}

	// 构造 5 MiB 连续数据，分块 64 KiB 写入，同时并发读取、resize 和 input。
	const totalBytes = 5 * 1024 * 1024
	const chunkBytes = 64 * 1024
	payload := bytes.Repeat([]byte("0123456789abcdef"), totalBytes/16)

	var gotBuf bytes.Buffer
	gotBuf.Grow(totalBytes)
	var readErr error
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		tmp := make([]byte, 32*1024)
		for gotBuf.Len() < totalBytes {
			n, err := conn.Read(tmp)
			if n > 0 {
				gotBuf.Write(tmp[:n])
			}
			if err != nil {
				readErr = err
				return
			}
		}
	}()

	start := time.Now()
	var sideWG sync.WaitGroup
	sideWG.Add(1)
	go func() {
		defer sideWG.Done()
		for i := 0; i < 40; i++ {
			if err := conn.Resize(80+i, 24+(i%20)); err != nil {
				return
			}
			if _, err := conn.Write([]byte("ls\n")); err != nil {
				return
			}
		}
	}()

	for off := 0; off < totalBytes; off += chunkBytes {
		end := min(off+chunkBytes, totalBytes)
		if _, err := mgr.HandleCapability(ctx, capgate.Request{
			Caller: callerA, Capability: pluginapi.CapTerminalStream, Action: "write_output",
			Payload: mustJSONRaw(t, pluginapi.TerminalStreamWriteRequest{
				StreamID:   "pty-1",
				DataBase64: base64.StdEncoding.EncodeToString(payload[off:end]),
			}),
		}); err != nil {
			t.Fatalf("write_output at %d failed: %v", off, err)
		}
	}
	sideWG.Wait()
	<-readDone
	elapsed := time.Since(start)
	t.Logf("terminal.stream 5MB throughput: elapsed=%v resize=%d input=%d", elapsed, resizeCount.Load(), inputCount.Load())

	if readErr != nil && !errors.Is(readErr, io.EOF) {
		t.Fatalf("unexpected read error: %v", readErr)
	}
	if !bytes.Equal(gotBuf.Bytes(), payload) {
		t.Fatalf("5MB payload mismatch: got=%d want=%d", gotBuf.Len(), len(payload))
	}
	if resizeCount.Load() != 40 || inputCount.Load() != 40 {
		t.Fatalf("expected 40 resize & 40 input events, got resize=%d input=%d", resizeCount.Load(), inputCount.Load())
	}

	// 关闭时必须通知 detach 与 onClosed，且无泄漏 goroutine。
	if _, err := mgr.HandleCapability(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapTerminalStream, Action: "close",
		Payload: mustJSONRaw(t, pluginapi.TerminalStreamCloseRequest{StreamID: "pty-1", ExitCode: 0}),
	}); err != nil {
		t.Fatalf("close stream failed: %v", err)
	}
	if detachCount.Load() != 1 || closedCalls.Load() != 1 {
		t.Fatalf("expected detach=1 closed=1, got detach=%d closed=%d", detachCount.Load(), closedCalls.Load())
	}
	time.Sleep(15 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > baseGoroutines+2 {
		t.Fatalf("possible goroutine leak: before=%d after=%d", baseGoroutines, after)
	}
}

func TestTerminalStreamQuotasBackpressureAndGenerationCleanup(t *testing.T) {
	mgr := NewTerminalStreamManager(TerminalStreamConfig{})
	defer mgr.CloseAll()
	ctx := context.Background()

	// 1. 单插件配额上限（16 条）与跨代际清理隔离。
	gen1 := capgate.CallerIdentity{PluginID: "com.acme.term", InstanceGen: 1}
	gen2 := capgate.CallerIdentity{PluginID: "com.acme.term", InstanceGen: 2}
	for i := 0; i < pluginapi.MaxTerminalsPerPlugin; i++ {
		if _, err := mgr.HandleCapability(ctx, capgate.Request{
			Caller: gen1, Capability: pluginapi.CapTerminalStream, Action: "open",
			Payload: mustJSONRaw(t, pluginapi.TerminalStreamOpenRequest{StreamID: "s-" + string(rune('a'+i))}),
		}); err != nil {
			t.Fatalf("open %d failed: %v", i, err)
		}
	}
	if _, err := mgr.HandleCapability(ctx, capgate.Request{
		Caller: gen1, Capability: pluginapi.CapTerminalStream, Action: "open",
		Payload: mustJSONRaw(t, pluginapi.TerminalStreamOpenRequest{StreamID: "overflow"}),
	}); err == nil {
		t.Fatal("expected per-plugin quota error")
	}

	// 开启第 2 个插件 16 条以填满全局 32 条配额。
	other := capgate.CallerIdentity{PluginID: "com.acme.other", InstanceGen: 1}
	for i := 0; i < pluginapi.MaxTerminalsPerPlugin; i++ {
		if _, err := mgr.HandleCapability(ctx, capgate.Request{
			Caller: other, Capability: pluginapi.CapTerminalStream, Action: "open",
			Payload: mustJSONRaw(t, pluginapi.TerminalStreamOpenRequest{StreamID: "o-" + string(rune('a'+i))}),
		}); err != nil {
			t.Fatalf("open other %d failed: %v", i, err)
		}
	}
	third := capgate.CallerIdentity{PluginID: "com.acme.third", InstanceGen: 1}
	if _, err := mgr.HandleCapability(ctx, capgate.Request{
		Caller: third, Capability: pluginapi.CapTerminalStream, Action: "open",
		Payload: mustJSONRaw(t, pluginapi.TerminalStreamOpenRequest{StreamID: "g-overflow"}),
	}); err == nil {
		t.Fatal("expected global quota error")
	}

	// 2. CloseInstance(gen1) 只回收 gen1，不影响新打开的 gen2 和 other。
	mgr.CloseInstance("com.acme.term", 1)
	if _, ok := mgr.LookupStream("com.acme.term", "s-a"); ok {
		t.Fatal("gen1 stream should be closed")
	}
	if _, err := mgr.HandleCapability(ctx, capgate.Request{
		Caller: gen2, Capability: pluginapi.CapTerminalStream, Action: "open",
		Payload: mustJSONRaw(t, pluginapi.TerminalStreamOpenRequest{StreamID: "gen2-live"}),
	}); err != nil {
		t.Fatalf("gen2 open failed after gen1 cleanup: %v", err)
	}
	if _, ok := mgr.LookupStream("com.acme.other", "o-a"); !ok {
		t.Fatal("other plugin stream must remain untouched")
	}

	// 3. 单流 256 KiB 背压窗口：未消费时超额写入必须受 ctx 取消及时打断。
	fill180 := bytes.Repeat([]byte("A"), pluginapi.MaxTerminalChunkBytes)
	if _, err := mgr.HandleCapability(ctx, capgate.Request{
		Caller: gen2, Capability: pluginapi.CapTerminalStream, Action: "write_output",
		Payload: mustJSONRaw(t, pluginapi.TerminalStreamWriteRequest{StreamID: "gen2-live", DataBase64: base64.StdEncoding.EncodeToString(fill180)}),
	}); err != nil {
		t.Fatalf("first 180 KiB chunk failed: %v", err)
	}
	cancelCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()
	if _, err := mgr.HandleCapability(cancelCtx, capgate.Request{
		Caller: gen2, Capability: pluginapi.CapTerminalStream, Action: "write_output",
		Payload: mustJSONRaw(t, pluginapi.TerminalStreamWriteRequest{StreamID: "gen2-live", DataBase64: base64.StdEncoding.EncodeToString(fill180)}),
	}); err == nil {
		t.Fatal("expected backpressure write cancelled by context deadline")
	}
}
