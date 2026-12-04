// stdio.go 实现基于本地子进程标准输入输出的 MCP 传输层：
// 融合登录 Shell 环境、Windows 大小写不敏感环境变量合并、stderr 实时密钥脱敏与跨平台进程树回收。
package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"plume/internal/core/workspace/sandbox"
	"plume/internal/infra/redact"
)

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

	mu       sync.Mutex
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	started  bool
	closed   bool
	doneCh   chan struct{}
	stderrMu sync.Mutex
	stderr   []string
	writeMu  sync.Mutex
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
		opts:    opts,
		secrets: sec,
		doneCh:  make(chan struct{}),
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
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		t.mu.Unlock()
		return fmt.Errorf("mcp stdio: stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		t.mu.Unlock()
		return fmt.Errorf("mcp stdio: stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		t.mu.Unlock()
		return fmt.Errorf("mcp stdio: start %q: %w", cmdName, err)
	}
	t.cmd = cmd
	t.stdin = stdin
	t.started = true
	t.mu.Unlock()

	var ioWG sync.WaitGroup
	ioWG.Add(2)
	go func() {
		defer ioWG.Done()
		t.readStderr(stderr)
	}()
	go func() {
		defer ioWG.Done()
		t.readStdout(stdout, onMessage)
	}()

	go func() {
		ioWG.Wait()
		waitErr := cmd.Wait()
		t.mu.Lock()
		wasClosed := t.closed
		t.closed = true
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
func (t *StdioTransport) Send(ctx context.Context, msg Message) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("mcp stdio: marshal message: %w", err)
	}
	payload = append(payload, '\n')

	t.writeMu.Lock()
	defer t.writeMu.Unlock()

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

// Close 优雅关闭子进程输入管道并在超时后强杀整棵进程树，等待读写协程完全退出。
func (t *StdioTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		started := t.started
		doneCh := t.doneCh
		t.mu.Unlock()
		if started {
			<-doneCh
		}
		return nil
	}
	t.closed = true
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
		_ = terminateStdioProc(cmd, true)
	}
	if stdin != nil {
		_ = stdin.Close()
	}

	timer := time.NewTimer(600 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-doneCh:
		return nil
	case <-timer.C:
	}

	_ = terminateStdioProc(cmd, false)
	forceTimer := time.NewTimer(1200 * time.Millisecond)
	defer forceTimer.Stop()
	select {
	case <-doneCh:
		return nil
	case <-forceTimer.C:
		_ = terminateStdioProc(cmd, true)
		<-doneCh
	}
	return nil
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

// sanitizeStderrLine 对单行 stderr 执行显式秘密替换 + redact.Text 规则脱敏并截断超长行。
func sanitizeStderrLine(raw string, explicitSecrets []string) string {
	line := strings.TrimSpace(strings.TrimRight(raw, "\r\n"))
	if line == "" {
		return ""
	}
	for _, sec := range explicitSecrets {
		if sec != "" {
			line = strings.ReplaceAll(line, sec, redact.Placeholder)
		}
	}
	line = redact.Text(line)
	return truncateRunes(line, MaxStderrLineChars)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func readLineCapped(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var out []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(out) < maxBytes {
			remain := maxBytes - len(out)
			if len(frag) > remain {
				out = append(out, frag[:remain]...)
			} else {
				out = append(out, frag...)
			}
		}
		if err == nil {
			return out, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return out, err
	}
}

// MergeStdioEnv 合并基础环境与服务器覆盖环境变量；Windows 下按键名大小写不敏感去重并统一保留后写者。
func MergeStdioEnv(base []string, overrides map[string]string, caseInsensitive bool) []string {
	envMap := make(map[string]string, len(base)+len(overrides))
	spelled := make(map[string]string, len(base)+len(overrides))
	put := func(k, v string) {
		if !caseInsensitive {
			envMap[k] = v
			return
		}
		folded := strings.ToUpper(k)
		if prev, ok := spelled[folded]; ok && prev != k {
			delete(envMap, prev)
		}
		name := k
		if folded == "PATH" || folded == "SYSTEMROOT" || folded == "COMSPEC" || folded == "PATHEXT" {
			name = folded
		}
		spelled[folded] = name
		envMap[name] = v
	}
	for _, entry := range base {
		if idx := strings.IndexByte(entry, '='); idx > 0 {
			put(entry[:idx], entry[idx+1:])
		}
	}
	for k, v := range overrides {
		put(k, v)
	}
	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}
