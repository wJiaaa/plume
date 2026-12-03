package transport

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type blockingHostWriteCloser struct {
	unblock chan struct{}
	writes  chan []byte
}

func (b *blockingHostWriteCloser) Write(p []byte) (int, error) {
	<-b.unblock
	cp := make([]byte, len(p))
	copy(cp, p)
	b.writes <- cp
	return len(p), nil
}

func (b *blockingHostWriteCloser) Close() error { return nil }

type pipeChild struct {
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
	done   chan struct{}
}

func (p *pipeChild) PID() int              { return 999999 }
func (p *pipeChild) Stdin() io.WriteCloser { return p.stdin }
func (p *pipeChild) Stdout() io.ReadCloser { return p.stdout }
func (p *pipeChild) Stderr() io.ReadCloser { return p.stderr }
func (p *pipeChild) Kill() error {
	select {
	case <-p.done:
	default:
		close(p.done)
	}
	return nil
}
func (p *pipeChild) Wait() error {
	<-p.done
	return nil
}

// P0-3：验证宿主侧 writer 单 FIFO 顺序（h:2 普通请求在先、h:3 控制心跳在后，绝不逆序）与并发 request 线上序号严格递增。
func TestP0_3_HostWriterAndTransportStrictlyMonotoneFIFO(t *testing.T) {
	bw := &blockingHostWriteCloser{
		unblock: make(chan struct{}),
		writes:  make(chan []byte, 16),
	}
	w := newHostBoundedWriter(bw, nil)
	defer func() {
		select {
		case <-bw.unblock:
		default:
			close(bw.unblock)
		}
		w.close()
		<-w.done
	}()

	_ = w.enqueue(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:1", Op: pluginapi.OpHello, TimeoutMs: 1000, Body: json.RawMessage(`{}`)}, true)
	time.Sleep(15 * time.Millisecond)

	if err := w.enqueue(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000, Body: json.RawMessage(`{"callId":"h:2","tool":"echo","input":{}}`)}, false); err != nil {
		t.Fatal(err)
	}
	if err := w.enqueue(pluginapi.Envelope{V: 1, Kind: pluginapi.KindRequest, ID: "h:3", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)}, true); err != nil {
		t.Fatal(err)
	}
	close(bw.unblock)

	var gotIDs []string
	for i := 0; i < 3; i++ {
		raw := <-bw.writes
		env, err := pluginapi.DecodeFrame(raw[:len(raw)-1])
		if err != nil {
			t.Fatal(err)
		}
		gotIDs = append(gotIDs, env.ID)
	}
	if gotIDs[0] != "h:1" || gotIDs[1] != "h:2" || gotIDs[2] != "h:3" {
		t.Fatalf("host writer broke FIFO monotone order: got %v, want [h:1 h:2 h:3]", gotIDs)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	ch := &pipeChild{stdin: inW, stdout: outR, stderr: errR, done: make(chan struct{})}

	tr := NewHostTransport(ch, Callbacks{PluginID: "p.mono", Generation: "inst:1"})
	defer func() {
		tr.CloseClean()
		_ = outW.Close()
		_ = errW.Close()
		_ = ch.Kill()
	}()

	const totalReqs = 24
	orderErr := make(chan error, 1)
	go func() {
		br := bufio.NewReader(inR)
		var lastSeq uint64
		for i := 0; i < totalReqs; i++ {
			env, err := pluginapi.ReadFrame(br)
			if err != nil {
				orderErr <- err
				return
			}
			prefix, seq, ok := pluginapi.ParseRequestID(env.ID)
			if !ok || prefix != 'h' || seq <= lastSeq {
				orderErr <- fmt.Errorf("wire order violated: prev=%d got=%q", lastSeq, env.ID)
				return
			}
			lastSeq = seq
			_ = pluginapi.WriteFrame(outW, pluginapi.Envelope{
				V: 1, Kind: pluginapi.KindResponse, ID: env.ID, OK: pluginapi.BoolPtr(true), Body: json.RawMessage(`{}`),
			})
		}
		orderErr <- nil
	}()

	var wg sync.WaitGroup
	for i := 0; i < totalReqs; i++ {
		wg.Add(1)
		ctrl := i%2 == 0
		go func(isCtrl bool) {
			defer wg.Done()
			op := pluginapi.OpToolCall
			body := json.RawMessage(`{"callId":"h:1","tool":"echo","input":{}}`)
			if isCtrl {
				op = pluginapi.OpPing
				body = json.RawMessage(`{}`)
			}
			_, _, err := tr.Request(context.Background(), op, body, 2000, isCtrl, nil, nil)
			if err != nil {
				t.Errorf("concurrent request failed: %v", err)
			}
		}(ctrl)
	}
	wg.Wait()
	if err := <-orderErr; err != nil {
		t.Fatalf("transport concurrent wire sequence check failed: %v", err)
	}
}
