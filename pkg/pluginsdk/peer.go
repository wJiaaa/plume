// 插件端 stdio 协议会话状态机、读循环、入站路由与 hello 握手协商。
package pluginsdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// peer 表示一次 Serve 会话的协议传输、握手状态、请求关联和并发控制。
type peer struct {
	server *Server
	writer *boundedWriter

	sessionCtx    context.Context
	cancelSession context.CancelFunc

	// sendReqMu 串行化插件侧出站请求 ID 分配与单 FIFO 入队，确保线上 p:<seq> 严格递增不逆序。
	sendReqMu  sync.Mutex
	businessWG sync.WaitGroup

	mu              sync.Mutex
	handshaked      bool
	draining        bool
	busy            bool
	lastHostSeq     uint64
	nextPluginSeq   uint64
	activeInbound   map[string]context.CancelFunc
	pendingOutbound map[string]chan outboundResponse
	tombstones      *tombstoneRing
	termErr         error
	shutdownDone    chan struct{}
	shutdownOnce    sync.Once
}

func newPeer(parent context.Context, server *Server, out io.Writer) *peer {
	sctx, cancel := context.WithCancel(parent)
	p := &peer{
		server:          server,
		sessionCtx:      sctx,
		cancelSession:   cancel,
		activeInbound:   make(map[string]context.CancelFunc),
		pendingOutbound: make(map[string]chan outboundResponse),
		tombstones:      newTombstoneRing(),
		shutdownDone:    make(chan struct{}),
	}
	p.writer = newBoundedWriter(out, func(err error) {
		p.failSession(err)
	})
	return p
}

func (p *peer) failSession(err error) {
	p.mu.Lock()
	if p.termErr == nil {
		p.termErr = err
	}
	for id, ch := range p.pendingOutbound {
		delete(p.pendingOutbound, id)
		p.tombstones.add(id)
		ch <- outboundResponse{err: pluginapi.NewError(pluginapi.CodeProcessExited, "connection closed")}
	}
	for id, cancel := range p.activeInbound {
		delete(p.activeInbound, id)
		cancel()
	}
	p.mu.Unlock()
	p.cancelSession()
}

func (p *peer) finishGracefully() {
	p.mu.Lock()
	p.draining = true
	for id, cancel := range p.activeInbound {
		delete(p.activeInbound, id)
		cancel()
	}
	for id, ch := range p.pendingOutbound {
		delete(p.pendingOutbound, id)
		p.tombstones.add(id)
		ch <- outboundResponse{err: pluginapi.NewError(pluginapi.CodeCancelled, "plugin shutting down")}
	}
	p.mu.Unlock()
	p.shutdownOnce.Do(func() { close(p.shutdownDone) })
	p.cancelSession()
}

func (p *peer) runReadLoop(in io.Reader) {
	br := bufio.NewReaderSize(in, 64*1024)
	for {
		env, err := pluginapi.ReadFrame(br)
		if err != nil {
			if errors.Is(err, io.EOF) {
				p.finishGracefully()
				return
			}
			p.failSession(err)
			return
		}
		if err := p.handleFrame(env); err != nil {
			p.failSession(err)
			return
		}
		select {
		case <-p.sessionCtx.Done():
			return
		default:
		}
	}
}

func (p *peer) handleFrame(env pluginapi.Envelope) error {
	switch env.Kind {
	case pluginapi.KindRequest:
		return p.handleInboundRequest(env)
	case pluginapi.KindResponse:
		return p.handleInboundResponse(env)
	case pluginapi.KindNotify:
		return p.handleInboundNotify(env)
	default:
		return pluginapi.NewError(pluginapi.CodeProtocolError, "unexpected frame kind")
	}
}

func (p *peer) handleInboundRequest(env pluginapi.Envelope) error {
	prefix, seq, ok := pluginapi.ParseRequestID(env.ID)
	if !ok || prefix != 'h' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "host request id must have h: prefix")
	}

	p.mu.Lock()
	if seq <= p.lastHostSeq {
		p.mu.Unlock()
		return pluginapi.NewError(pluginapi.CodeProtocolError, "host request id must strictly increase")
	}
	p.lastHostSeq = seq
	handshaked := p.handshaked
	draining := p.draining
	p.mu.Unlock()

	if !handshaked {
		if env.Op != pluginapi.OpHello {
			_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProtocolError, "hello must be the first request"), true)
			return pluginapi.NewError(pluginapi.CodeProtocolError, "received non-hello request before handshake")
		}
		return p.handleHello(env)
	}

	if env.Op == pluginapi.OpHello {
		_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProtocolError, "duplicate hello request"), true)
		return pluginapi.NewError(pluginapi.CodeProtocolError, "duplicate hello request")
	}

	if env.Op == pluginapi.OpPing {
		if err := pluginapi.DecodeEmptyObject(env.Body); err != nil {
			_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProtocolError, "ping body must be {}"), true)
			return pluginapi.NewError(pluginapi.CodeProtocolError, "invalid ping body")
		}
		_ = p.sendOK(env.ID, json.RawMessage(`{}`), true, nil)
		return nil
	}

	if env.Op == pluginapi.OpShutdown {
		if err := pluginapi.DecodeEmptyObject(env.Body); err != nil {
			_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProtocolError, "shutdown body must be {}"), true)
			return pluginapi.NewError(pluginapi.CodeProtocolError, "invalid shutdown body")
		}
		p.mu.Lock()
		p.draining = true
		p.mu.Unlock()
		flushed := make(chan struct{})
		if err := p.sendOK(env.ID, json.RawMessage(`{}`), true, flushed); err == nil {
			select {
			case <-flushed:
			case <-time.After(250 * time.Millisecond):
			}
		}
		p.finishGracefully()
		return nil
	}

	if draining {
		_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin is shutting down"), true)
		return nil
	}

	switch env.Op {
	case pluginapi.OpToolCall, pluginapi.OpHookEvent, pluginapi.OpUIAction:
		p.mu.Lock()
		if p.busy {
			p.mu.Unlock()
			_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeBusy, "plugin is busy with an active request"), true)
			return nil
		}
		p.busy = true
		reqCtx, reqCancel := context.WithTimeout(p.sessionCtx, time.Duration(env.TimeoutMs)*time.Millisecond)
		p.activeInbound[env.ID] = reqCancel
		p.mu.Unlock()

		p.businessWG.Add(1)
		go func() {
			defer p.businessWG.Done()
			p.dispatchBusiness(env, reqCtx, reqCancel)
		}()
		return nil
	default:
		_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported operation"), true)
		return nil
	}
}

func (p *peer) handleHello(env pluginapi.Envelope) error {
	req, err := pluginapi.DecodeHelloRequest(env.Body)
	if err != nil {
		_ = p.sendError(env.ID, toPluginError(err, pluginapi.CodeProtocolError), true)
		return err
	}
	id := p.server.identity
	if req.PluginID != id.ID || req.PluginVersion != id.Version {
		perr := pluginapi.NewError(pluginapi.CodeIncompatible, "plugin identity mismatch")
		flushed := make(chan struct{})
		_ = p.sendErrorWithFlush(env.ID, perr, true, flushed)
		select {
		case <-flushed:
		case <-time.After(100 * time.Millisecond):
		}
		return perr
	}
	selected, err := pluginapi.Negotiate(req.API, id.API)
	if err != nil {
		perr := toPluginError(err, pluginapi.CodeIncompatible)
		flushed := make(chan struct{})
		_ = p.sendErrorWithFlush(env.ID, perr, true, flushed)
		select {
		case <-flushed:
		case <-time.After(100 * time.Millisecond):
		}
		return perr
	}
	respBody, err := json.Marshal(pluginapi.HelloResponse{
		PluginID:       id.ID,
		PluginVersion:  id.Version,
		ManifestSHA256: req.ManifestSHA256,
		Selected:       selected,
		Nonce:          req.Nonce,
	})
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.handshaked = true
	p.mu.Unlock()
	return p.sendOK(env.ID, respBody, true, nil)
}
