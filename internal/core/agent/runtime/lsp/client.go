// client.go 管理单个 (workspaceRoot, language) LSP 子进程的启动、initialize 握手、stderr 脱敏与优雅/强杀停机。
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent/runtime/lsp/transport"
	"plume/internal/infra/redact"
)

type openDoc struct {
	uri        string
	languageID string
	version    int
	hash       [32]byte
}

type fileDiagState struct {
	seq        uint64
	items      []Diagnostic
	nextWaiter int
	waiters    map[int]chan uint64
}

// DiagnosticsListener 在语言服务器推送新诊断时被回调（供编辑器侧实时刷新）。
type DiagnosticsListener func(workspaceRoot string, lang Language, filePath string, diags []Diagnostic)

// Client 表示单个语言服务器子进程及其 JSON-RPC 2.0 会话状态。
type Client struct {
	spec            ServerSpec
	workspaceRoot   string
	rootURI         string
	nowFn           func() time.Time
	shutdownTimeout time.Duration
	onDiagnostics   DiagnosticsListener
	onExit          func(*Client)

	cmd        *exec.Cmd
	proc       *transport.ProcHandle
	conn       *transport.Conn
	procCancel context.CancelFunc
	initCtx    context.Context
	initCancel context.CancelFunc

	readyCh    chan struct{}
	waitDone   chan struct{}
	stderrDone chan struct{}
	doneCh     chan struct{}

	shutdownOnce sync.Once

	mu         sync.Mutex
	ready      bool
	initErr    error
	closed     bool
	lastUsed   time.Time
	docs       map[string]*openDoc
	diags      map[string]*fileDiagState
	stderrTail []string
}

func startClient(
	parentCtx context.Context,
	workspaceRoot string,
	spec ServerSpec,
	nowFn func() time.Time,
	shutdownTimeout time.Duration,
	onDiag DiagnosticsListener,
	onExit func(*Client),
) (*Client, error) {
	if nowFn == nil {
		nowFn = time.Now
	}
	if shutdownTimeout <= 0 {
		shutdownTimeout = DefaultShutdownTimeout
	}
	initCtx, initCancel := context.WithCancel(parentCtx)
	procCtx, procCancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, spec.Command, spec.Args...)
	cmd.Dir = workspaceRoot
	if len(spec.Env) > 0 {
		cmd.Env = spec.Env
	}
	transport.ConfigureProcessGroup(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		initCancel()
		return nil, fmt.Errorf("lsp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		procCancel()
		initCancel()
		return nil, fmt.Errorf("lsp stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		procCancel()
		initCancel()
		return nil, fmt.Errorf("lsp stderr pipe: %w", err)
	}
	proc, err := transport.StartWithProcessTree(cmd)
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		procCancel()
		initCancel()
		return nil, fmt.Errorf("start lsp server %s: %w", spec.Name, err)
	}

	c := &Client{
		spec:            spec,
		workspaceRoot:   workspaceRoot,
		rootURI:         FileURI(workspaceRoot),
		nowFn:           nowFn,
		shutdownTimeout: shutdownTimeout,
		onDiagnostics:   onDiag,
		onExit:          onExit,
		cmd:             cmd,
		proc:            proc,
		procCancel:      procCancel,
		initCtx:         initCtx,
		initCancel:      initCancel,
		readyCh:         make(chan struct{}),
		waitDone:        make(chan struct{}),
		stderrDone:      make(chan struct{}),
		doneCh:          make(chan struct{}),
		lastUsed:        nowFn(),
		docs:            make(map[string]*openDoc),
		diags:           make(map[string]*fileDiagState),
	}
	c.conn = transport.NewConn(stdout, stdin, c.handleNotify, c.handleServerRequest)

	go c.drainStderr(stderr)
	go c.waitProcess()
	go c.initializeLoop()
	return c, nil
}

func (c *Client) drainStderr(r interface{ Read([]byte) (int, error) }) {
	defer close(c.stderrDone)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 64*1024)
	for sc.Scan() {
		line := strings.TrimSpace(redact.Text(sc.Text()))
		if line == "" {
			continue
		}
		c.mu.Lock()
		if len(c.stderrTail) >= 16 {
			c.stderrTail = append(c.stderrTail[1:], line)
		} else {
			c.stderrTail = append(c.stderrTail, line)
		}
		c.mu.Unlock()
	}
}

func (c *Client) waitProcess() {
	// 子进程退码可能因主动强杀或异常退出而为非零，交由 readyCh/doneCh 与 stderrTail 统一呈现。
	_ = c.cmd.Wait()
	c.procCancel()
	c.proc.Close()
	close(c.waitDone)
	<-c.conn.Done()
	<-c.stderrDone
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	close(c.doneCh)
	if c.onExit != nil {
		c.onExit(c)
	}
}

func (c *Client) initializeLoop() {
	defer close(c.readyCh)
	params := map[string]any{
		"processId":        os.Getpid(),
		"clientInfo":       map[string]any{"name": "plume", "version": "1.0"},
		"rootUri":          c.rootURI,
		"rootPath":         c.workspaceRoot,
		"workspaceFolders": []map[string]any{{"uri": c.rootURI, "name": filepath.Base(c.workspaceRoot)}},
		"capabilities": map[string]any{
			"workspace": map[string]any{
				"workspaceFolders": true,
				"configuration":    true,
				"symbol":           map[string]any{"dynamicRegistration": false},
			},
			"textDocument": map[string]any{
				"synchronization":    map[string]any{"didSave": true},
				"publishDiagnostics": map[string]any{"relatedInformation": true},
				"hover":              map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
				"definition":         map[string]any{"linkSupport": true},
				"implementation":     map[string]any{"linkSupport": true},
				"references":         map[string]any{},
				"documentSymbol":     map[string]any{"hierarchicalDocumentSymbolSupport": true},
				"callHierarchy":      map[string]any{},
				"rename":             map[string]any{"prepareSupport": false},
				"completion": map[string]any{
					"completionItem": map[string]any{
						"snippetSupport":      true,
						"documentationFormat": []string{"markdown", "plaintext"},
					},
				},
			},
		},
	}

	var initRes json.RawMessage
	if err := c.conn.Call(c.initCtx, "initialize", params, &initRes); err != nil {
		c.mu.Lock()
		c.initErr = c.annotateErr("initialize", err)
		c.mu.Unlock()
		return
	}
	if err := c.conn.Notify("initialized", map[string]any{}); err != nil {
		c.mu.Lock()
		c.initErr = c.annotateErr("initialized", err)
		c.mu.Unlock()
		return
	}
	c.mu.Lock()
	c.ready = true
	c.lastUsed = c.nowFn()
	c.mu.Unlock()
}

func (c *Client) annotateErr(stage string, err error) error {
	tail := strings.Join(c.stderrTail, " | ")
	if tail == "" {
		return fmt.Errorf("lsp %s %s: %w", c.spec.Name, stage, err)
	}
	return fmt.Errorf("lsp %s %s: %w (stderr: %s)", c.spec.Name, stage, err, tail)
}

// WaitReady 在指定超时内等待语言服务器完成握手；超时不中断后台初始化并返回 ErrServerStarting。
func (c *Client) WaitReady(ctx context.Context, timeout time.Duration) error {
	select {
	case <-c.readyCh:
		return c.readyResult()
	default:
	}
	if timeout <= 0 {
		select {
		case <-c.readyCh:
			return c.readyResult()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-c.readyCh:
		return c.readyResult()
	case <-timer.C:
		return ErrServerStarting
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) readyResult() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.initErr != nil {
		return c.initErr
	}
	if c.closed || !c.ready {
		return ErrClosed
	}
	return nil
}

// IsReady 报告客户端是否已完成初始化且进程仍处于存活状态。
func (c *Client) IsReady() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ready && !c.closed && c.initErr == nil
}

// Touch 更新该客户端的最近活跃时间。
func (c *Client) Touch() {
	c.mu.Lock()
	c.lastUsed = c.nowFn()
	c.mu.Unlock()
}

// LastUsed 返回该客户端最近一次被使用的时间戳。
func (c *Client) LastUsed() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastUsed
}

// Spec 返回该客户端运行的语言服务器规格。
func (c *Client) Spec() ServerSpec { return c.spec }

// PID 返回底层子进程 PID（已退出或未启动时返回 0）。
func (c *Client) PID() int {
	if c.cmd != nil && c.cmd.Process != nil {
		return c.cmd.Process.Pid
	}
	return 0
}

// Shutdown 优雅发送 shutdown + exit 并关闭 stdin；若在宽限期内未退出，强杀整个进程组并等待全部协程退出。
func (c *Client) Shutdown(ctx context.Context) error {
	var finalErr error
	c.shutdownOnce.Do(func() {
		c.initCancel()
		c.mu.Lock()
		wasReady := c.ready
		wasClosed := c.closed
		c.closed = true
		c.mu.Unlock()

		if !wasClosed {
			grace := c.shutdownTimeout
			if grace <= 0 {
				grace = DefaultShutdownTimeout
			}
			if wasReady {
				sdCtx, cancel := context.WithTimeout(ctx, grace)
				// 对端若已提前断开连接，shutdown 错不阻断后续 exit 与强杀流程。
				_ = c.conn.Call(sdCtx, "shutdown", nil, nil)
				cancel()
				_ = c.conn.Notify("exit", nil)
			}
			_ = c.conn.CloseWriter()

			timer := time.NewTimer(grace)
			select {
			case <-c.waitDone:
				timer.Stop()
			case <-timer.C:
				if err := c.proc.Kill(c.cmd, true); err != nil && !errors.Is(err, os.ErrProcessDone) {
					finalErr = err
				}
				c.procCancel()
				<-c.waitDone
			}
		}
		<-c.doneCh
	})
	return finalErr
}

func (c *Client) handleServerRequest(method string, params json.RawMessage) (any, *transport.RPCError) {
	switch method {
	case "workspace/configuration":
		var req struct {
			Items []json.RawMessage `json:"items"`
		}
		if json.Unmarshal(params, &req) == nil {
			res := make([]any, len(req.Items))
			for i := range res {
				res[i] = map[string]any{}
			}
			return res, nil
		}
		return []any{}, nil
	case "workspace/workspaceFolders":
		return []map[string]any{{"uri": c.rootURI, "name": filepath.Base(c.workspaceRoot)}}, nil
	case "window/workDoneProgress/create", "client/registerCapability", "client/unregisterCapability":
		return nil, nil
	default:
		return nil, nil
	}
}
