// peer_protocol_test.go 验证 JSON Schema 校验、错误脱敏、握手拒绝、方向约束与有界写队列控制预留。
package pluginsdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestJSONSchemaValidationAndRedaction(t *testing.T) {
	t.Run("rejects_invalid_input_before_handler", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.typed", Version: "1.0.0"})
		var hits atomic.Int32
		mustNoErr(t, srv.Tool("echo", testEchoTextSchema, func(_ context.Context, run ToolRun) (pluginapi.ToolResult, error) {
			hits.Add(1)
			return pluginapi.ToolResult{Output: run.Call.Input}, nil
		}))
		h := startServer(t, srv)
		h.handshake("fixture.typed", "1.0.0", 4)

		h.send(pluginapi.Envelope{
			V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
			Body: json.RawMessage(`{"callId":"c1","tool":"echo","input":{"text":true}}`),
		})
		resp := h.read()
		if *resp.OK || resp.Error == nil || resp.Error.Code != pluginapi.CodeInvalidArgument || hits.Load() != 0 {
			t.Fatalf("expected invalid_argument with 0 hits, got resp=%+v hits=%d", resp, hits.Load())
		}
	})

	t.Run("with_manifest_binds_schema_and_aliases", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.manifest", Version: "1.0.0"})
		m := pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "fixture.manifest",
			Version:         "1.0.0",
			DisplayName:     "Manifest Fixture",
			API:             pluginapi.V2_0Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Artifacts: map[string]pluginapi.Artifact{
				"darwin-arm64": {Path: "bin/darwin-arm64/plugin", SHA256: testManifestSHA},
			},
			Tools: []pluginapi.ToolDef{{
				Name: "echo", Description: "Echo tool", Aliases: []string{"echo_alias"}, InputSchema: testEchoTextSchema,
			}},
			Limits: &pluginapi.ResourceLimits{MaxToolConcurrency: 3},
		}
		mustNoErr(t, srv.WithManifest(m))
		mustNoErr(t, srv.Tool("echo", nil, func(_ context.Context, run ToolRun) (pluginapi.ToolResult, error) {
			return pluginapi.ToolResult{Output: run.Call.Input}, nil
		}))
		h := startServer(t, srv)
		hr := h.handshake("fixture.manifest", "1.0.0", 0)
		if hr.Concurrency != 3 {
			t.Fatalf("expected manifest concurrency 3, got %d", hr.Concurrency)
		}
		h.send(pluginapi.Envelope{
			V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
			Body: json.RawMessage(`{"callId":"c1","tool":"echo_alias","input":{"text":"via-alias"}}`),
		})
		if r := h.read(); !*r.OK || !strings.Contains(string(r.Body), `"via-alias"`) {
			t.Fatalf("alias call failed: %+v err=%+v", r, r.Error)
		}
	})

	t.Run("unbound_tool_refused_at_serve", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.unbound", Version: "1.0.0"})
		mustNoErr(t, srv.Tool("echo", nil, func(_ context.Context, _ ToolRun) (pluginapi.ToolResult, error) {
			return pluginapi.ToolResult{}, nil
		}))
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		defer func() { _ = inR.Close(); _ = inW.Close(); _ = outR.Close(); _ = outW.Close() }()
		err := srv.Serve(context.Background(), inR, outW)
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidManifest {
			t.Fatalf("expected invalid_manifest, got %v", err)
		}
	})

	t.Run("ordinary_go_error_redacted", func(t *testing.T) {
		const sentinel = "SECRET_USER_INPUT_9911"
		srv := New(pluginapi.Identity{ID: "fixture.err", Version: "1.0.0"})
		mustNoErr(t, srv.Tool("fail_plain", testEmptySchema, func(_ context.Context, _ ToolRun) (pluginapi.ToolResult, error) {
			return pluginapi.ToolResult{}, fmt.Errorf("failed on %s at /private/path", sentinel)
		}))
		h := startServer(t, srv)
		h.handshake("fixture.err", "1.0.0", 4)
		h.send(pluginapi.Envelope{
			V: 2, Kind: pluginapi.KindRequest, ID: "h:2", Op: pluginapi.OpToolCall, TimeoutMs: 5000,
			Body: json.RawMessage(`{"callId":"c1","tool":"fail_plain","input":{}}`),
		})
		resp := h.read()
		if *resp.OK || resp.Error == nil || resp.Error.Code != pluginapi.CodeHandlerError || strings.Contains(resp.Error.Message, sentinel) {
			t.Fatalf("expected redacted handler_error, got %+v err=%+v", resp, resp.Error)
		}
	})
}

func TestHandshakeRejectionsAndDirectionChecks(t *testing.T) {
	t.Run("non_hello_first", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.bad", Version: "1.0.0"})
		h := startServer(t, srv)
		h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindRequest, ID: "h:1", Op: pluginapi.OpPing, TimeoutMs: 1000, Body: json.RawMessage(`{}`)})
		resp := h.read()
		if *resp.OK || resp.Error.Code != pluginapi.CodeProtocolError {
			t.Fatalf("expected protocol_error before hello, got %+v", resp)
		}
		<-h.done
		if h.serveErr() == nil {
			t.Fatal("expected Serve to fail on pre-hello request")
		}
	})

	t.Run("wrong_cancel_direction", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.dir", Version: "1.0.0"})
		h := startServer(t, srv)
		h.handshake("fixture.dir", "1.0.0", 4)
		h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpCancel, Body: json.RawMessage(`{"requestId":"p:1"}`)})
		<-h.done
		var perr *pluginapi.Error
		if !errors.As(h.serveErr(), &perr) || perr.Code != pluginapi.CodeProtocolError {
			t.Fatalf("expected protocol_error on wrong cancel direction, got %v", h.serveErr())
		}
	})

	t.Run("wrong_notify_direction", func(t *testing.T) {
		srv := New(pluginapi.Identity{ID: "fixture.dir2", Version: "1.0.0"})
		h := startServer(t, srv)
		h.handshake("fixture.dir2", "1.0.0", 4)
		h.send(pluginapi.Envelope{V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpUIPublish, Body: json.RawMessage(`{"surfaceId":"s1","event":"x"}`)})
		<-h.done
		var perr *pluginapi.Error
		if !errors.As(h.serveErr(), &perr) || perr.Code != pluginapi.CodeProtocolError {
			t.Fatalf("expected protocol_error on P->H notify arriving H->P, got %v", h.serveErr())
		}
	})
}

type blockingWriter struct {
	entered chan struct{}
	once    sync.Once
	unblock chan struct{}
	writes  chan []byte
}

func (b *blockingWriter) Write(p []byte) (int, error) {
	b.once.Do(func() { close(b.entered) })
	<-b.unblock
	cp := make([]byte, len(p))
	copy(cp, p)
	b.writes <- cp
	return len(p), nil
}

func TestBoundedWriterReservesControlCapacity(t *testing.T) {
	bw := &blockingWriter{
		entered: make(chan struct{}),
		unblock: make(chan struct{}),
		writes:  make(chan []byte, maxWriterFrames+4),
	}
	w := newBoundedWriter(bw, nil)
	defer func() {
		select {
		case <-bw.unblock:
		default:
			close(bw.unblock)
		}
		w.close()
		<-w.done
	}()

	normalEnv := pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindNotify, Op: pluginapi.OpCancel,
		Body: json.RawMessage(`{"requestId":"p:1"}`),
	}
	mustNoErr(t, w.enqueue(normalEnv, false, nil))
	<-bw.entered

	for i := 0; i < maxNormalWriterFrames; i++ {
		if err := w.enqueue(normalEnv, false, nil); err != nil {
			t.Fatalf("normal enqueue %d unexpectedly failed: %v", i, err)
		}
	}
	if err := w.enqueue(normalEnv, false, nil); err == nil {
		t.Fatal("expected normal queue full error")
	}

	ctrlEnv := pluginapi.Envelope{
		V: 2, Kind: pluginapi.KindResponse, ID: "h:99", OK: pluginapi.BoolPtr(true),
		Body: json.RawMessage(`{}`),
	}
	mustNoErr(t, w.enqueue(ctrlEnv, true, nil))
	close(bw.unblock)

	totalExpected := maxNormalWriterFrames + 2
	var lastGot pluginapi.Envelope
	for i := 0; i < totalExpected; i++ {
		raw := <-bw.writes
		env, err := pluginapi.DecodeFrame(raw[:len(raw)-1])
		if err != nil {
			t.Fatalf("frame %d decode failed: %v", i, err)
		}
		lastGot = env
		if i < totalExpected-1 && env.ID == "h:99" {
			t.Fatalf("control frame jumped FIFO order at index %d", i)
		}
	}
	if lastGot.ID != "h:99" {
		t.Fatalf("expected control frame last in FIFO order, got %+v", lastGot)
	}
}
