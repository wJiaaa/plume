// stdio.go 实现基于本地子进程标准输入输出的 MCP 传输层：
// 融合登录 Shell 环境、Windows 大小写不敏感环境变量合并、stderr 实时密钥脱敏与跨平台进程树回收（防 setsid 孙进程管道挂起）。
package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"plume/internal/core/workspace/sandbox"
)

const stdioKillWaitCap = 3 * time.Second

// StdioOptions 定义启动本地 stdio MCP 子进程的全部配置。
type StdioOptions struct {
	Command      string
	Args         []string
	Env          map[string]string
	Dir          string
	BaseEnv      []string // 可选：测试或调用方覆写基础环境；为空时使用 sandbox.CommandEnv(nil)
	Secrets      []string // 可选：额外待脱敏的显式秘密字面值（按长度降序替换）
	OnStderrLine func(line string)
}

// StdioTransport 实现基于行分隔 JSON-RPC 2.0 的本地子进程传输。
type StdioTransport struct {
	opts    StdioOptions
	secrets []string

	mu             sync.Mutex
	cmd            *exec.Cmd
	stdin          io.WriteCloser
	stdoutR        *os.File
	stderrR        *os.File
	closePipesOnce sync.Once
	closedOnce     sync.Once
	started        bool
	closed         bool
	doneCh         chan struct{}
	closedCh       chan struct{}
	stderrMu       sync.Mutex
	stderr         []string
	writeSem       chan struct{}
}

// NewStdioTransport 创建一条未启动的 stdio MCP 传输实例。
func NewStdioTransport(opts StdioOptions) *StdioTransport {
	sec := make([]string, 0, len(opts.Secrets))
	for _, s := range opts.Secrets {
		if len(s) >= 6 {
			sec = append(sec, s)
		}
	}
	sort.Slice(sec, func(i, j int) bool { return len(sec[i]) > len(sec[j]) })
	return &StdioTransport{
		opts:     opts,
		secrets:  sec,
		doneCh:   make(chan struct{}),
		closedCh: make(chan struct{}),
		writeSem: make(chan struct{}, 1),
	}
}

// Start 启动子进程并开启 stdout 协议读取与 stderr 脱敏采集协程。
// 启动完成后子进程生命周期由 Close() 显式控制，不随一次性握手 ctx 结束而误杀。
func (t *StdioTransport) Start(ctx context.Context, onMessage func(Message), onClose func(error)) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	t.mu.Lock()
	if t.started {
		t.mu.Unlock()
		return errors.New("mcp stdio: already started")
	}
	if t.closed {
		t.mu.Unlock()
		return ErrClosed
	}
	cmdName := strings.TrimSpace(t.opts.Command)
	if cmdName == "" {
		t.mu.Unlock()
		return errors.New("mcp stdio: empty command")
	}

	cmd := exec.Command(cmdName, t.opts.Args...)
	cmd.Dir = t.opts.Dir
	cmd.Env = MergeStdioEnv(t.baseEnv(), t.opts.Env, runtime.GOOS == "windows")
	configureStdioProc(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.mu.Unlock()
		return fmt.Errorf("mcp stdio: stdin pipe: %w", err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close() // 启动失败回滚释放 stdin 管道
		t.mu.Unlock()
		return fmt.Errorf("mcp stdio: stdout pipe: %w", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()   // 启动失败回滚释放 stdin 管道
		_ = stdoutR.Close() // 启动失败回滚释放 stdout 读端
		_ = stdoutW.Close() // 启动失败回滚释放 stdout 写端
		t.mu.Unlock()
		return fmt.Errorf("mcp stdio: stderr pipe: %w", err)
	}
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()   // 启动失败回滚释放 stdin 管道
		_ = stdoutR.Close() // 启动失败回滚释放 stdout 读端
		_ = stdoutW.Close() // 启动失败回滚释放 stdout 写端
		_ = stderrR.Close() // 启动失败回滚释放 stderr 读端
		_ = stderrW.Close() // 启动失败回滚释放 stderr 写端
		t.mu.Unlock()
		return fmt.Errorf("mcp stdio: start %q: %w", cmdName, err)
	}
	// 子进程已继承写端，父进程立即关闭写端副本以确保子进程退出时读端能收到 EOF。
	_ = stdoutW.Close() // 父进程不写 stdout，释放写端 FD
	_ = stderrW.Close() // 父进程不写 stderr，释放写端 FD

	t.cmd = cmd
	t.stdin = stdin
	t.stdoutR = stdoutR
	t.stderrR = stderrR
	t.started = true
	t.mu.Unlock()

	var ioWG sync.WaitGroup
	ioWG.Add(2)
	go func() {
		defer ioWG.Done()
		t.readStderr(stderrR)
	}()
	go func() {
		defer ioWG.Done()
		t.readStdout(stdoutR, onMessage)
	}()

	go func() {
		ioWG.Wait()
		t.closeReadPipes()
		waitErr := cmd.Wait()
		t.mu.Lock()
		wasClosed := t.closed
		t.closed = true
		t.markClosedCh()
		t.mu.Unlock()
		close(t.doneCh)
		if onClose != nil {
			if wasClosed {
				onClose(nil)
			} else {
				onClose(waitErr)
			}
		}
	}()
	return nil
}

// Send 将 JSON-RPC 消息编码为单行 JSON 并原子写入子进程标准输入。
// 等待写令牌期间同时响应关闭事件与调用方 ctx 取消，避免阻塞写入拖死并发发送者。
func (t *StdioTransport) Send(ctx context.Context, msg Message) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("mcp stdio: marshal message: %w", err)
	}
	payload = append(payload, '\n')

	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}

	// 因为子进程 stdin 管道满载时 Write 可能长期阻塞，所以用容量为 1 的令牌通道配合 select 实现可取消/可关闭串行写。
	select {
	case <-t.closedCh:
		return ErrClosed
	case <-ctxDone:
		return ctx.Err()
	case t.writeSem <- struct{}{}:
	}
	defer func() { <-t.writeSem }()

	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	t.mu.Lock()
	stdin := t.stdin
	closed := t.closed
	t.mu.Unlock()
	if closed || stdin == nil {
		return ErrClosed
	}
	if _, err := stdin.Write(payload); err != nil {
		return fmt.Errorf("mcp stdio: write stdin: %w", err)
	}
	return nil
}

// Close 优雅关闭子进程输入管道并在超时后强杀整棵进程树；
// 若 setsid 孙进程仍继承 stdout/stderr 写端，强杀后主动关闭读端并受有限时间上限保护，确保永不永久挂起。
func (t *StdioTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		started := t.started
		doneCh := t.doneCh
		t.mu.Unlock()
		t.markClosedCh()
		if started {
			waitDoneBounded(doneCh, stdioKillWaitCap)
		}
		return nil
	}
	t.closed = true
	t.markClosedCh()
	started := t.started
	cmd := t.cmd
	stdin := t.stdin
	t.stdin = nil
	doneCh := t.doneCh
	t.mu.Unlock()

	if !started {
		return nil
	}

	// Windows 上经 cmd.exe/npx 垫片拉起的子进程需先按树根 PID 回收，避免 stdin 关闭后孤儿滞留。
	if runtime.GOOS == "windows" {
		_ = terminateStdioProc(cmd, true) // 最佳努力回收进程树，进程可能已自行退出
	}
	if stdin != nil {
		_ = stdin.Close() // 关闭子进程 stdin 触发优雅退出，忽略已关闭错误
	}

	timer := time.NewTimer(600 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-doneCh:
		return nil
	case <-timer.C:
	}

	_ = terminateStdioProc(cmd, false) // 发送 SIGTERM 尝试优雅退出
	forceTimer := time.NewTimer(1200 * time.Millisecond)
	defer forceTimer.Stop()
	select {
	case <-doneCh:
		return nil
	case <-forceTimer.C:
		_ = terminateStdioProc(cmd, true) // 超时未退出，发送 SIGKILL 强杀进程组
		// 主动关闭读端管道，解除因 setsid 孙进程继承写端 FD 导致的 readStdout/readStderr 永久阻塞。
		t.closeReadPipes()
		waitDoneBounded(doneCh, stdioKillWaitCap)
	}
	return nil
}

func (t *StdioTransport) markClosedCh() {
	t.closedOnce.Do(func() {
		if t.closedCh != nil {
			close(t.closedCh)
		}
	})
}

func (t *StdioTransport) closeReadPipes() {
	t.closePipesOnce.Do(func() {
		t.mu.Lock()
		outR := t.stdoutR
		errR := t.stderrR
		t.mu.Unlock()
		if outR != nil {
			_ = outR.Close() // 释放或打断 stdout 读端阻塞，忽略重复关闭错误
		}
		if errR != nil {
			_ = errR.Close() // 释放或打断 stderr 读端阻塞，忽略重复关闭错误
		}
	})
}

func waitDoneBounded(doneCh <-chan struct{}, limit time.Duration) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-doneCh:
	case <-timer.C:
	}
}

// StderrLines 返回按时间顺序保留的最近已脱敏 stderr 行副本。
func (t *StdioTransport) StderrLines() []string {
	t.stderrMu.Lock()
	defer t.stderrMu.Unlock()
	if len(t.stderr) == 0 {
		return nil
	}
	out := make([]string, len(t.stderr))
	copy(out, t.stderr)
	return out
}

func (t *StdioTransport) baseEnv() []string {
	if len(t.opts.BaseEnv) > 0 {
		return t.opts.BaseEnv
	}
	return sandbox.CommandEnv(nil)
}

func (t *StdioTransport) readStdout(r io.Reader, onMessage func(Message)) {
	reader := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := readLineCapped(reader, MaxRPCFrameBytes)
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(bytes.TrimPrefix(line, []byte{0xEF, 0xBB, 0xBF}))
			if len(trimmed) > 0 {
				var msg Message
				if jerr := json.Unmarshal(trimmed, &msg); jerr == nil && onMessage != nil {
					onMessage(msg)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (t *StdioTransport) readStderr(r io.Reader) {
	reader := bufio.NewReaderSize(r, 16*1024)
	for {
		rawLine, err := readLineCapped(reader, 64*1024)
		if len(rawLine) > 0 {
			cleaned := sanitizeStderrLine(string(rawLine), t.secrets)
			if cleaned != "" {
				t.stderrMu.Lock()
				t.stderr = append(t.stderr, cleaned)
				if len(t.stderr) > MaxStderrLines {
					t.stderr = append([]string(nil), t.stderr[len(t.stderr)-MaxStderrLines:]...)
				}
				t.stderrMu.Unlock()
				if t.opts.OnStderrLine != nil {
					t.opts.OnStderrLine(cleaned)
				}
			}
		}
		if err != nil {
			return
		}
	}
}
