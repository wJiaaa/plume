// pty_conn.go 实现适配 mygo/plugins/terminal.Options.Conn 的 PTYConn（ReadWriteCloser + Resize）与有界非交互 Exec。
package sshops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"plume/internal/infra/redact"
)

// PTYConn 包装交互式 SSH PTY 通道，实现 io.ReadWriteCloser 与 Resize(cols, rows int) error，
// 直接契合 mygo/plugins/terminal.Options.Conn 契约。
type PTYConn struct {
	mu      sync.Mutex
	session *ssh.Session
	stdin   io.WriteCloser
	reader  io.Reader
	pr      *io.PipeReader
	pw      *io.PipeWriter
	closed  bool
}

// Read 读取远端 PTY 合并后的标准输出与标准错误流。
func (p *PTYConn) Read(b []byte) (int, error) {
	return p.reader.Read(b)
}

// Write 将本地终端输入写入远端 PTY 标准输入。
func (p *PTYConn) Write(b []byte) (int, error) {
	p.mu.Lock()
	if p.closed || p.stdin == nil {
		p.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	stdin := p.stdin
	p.mu.Unlock()
	return stdin.Write(b)
}

// Resize 将本地终端视口尺寸变更转发给远端 PTY（WindowChange 参数顺序为 rows, cols）。
func (p *PTYConn) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	p.mu.Lock()
	sess, closed := p.session, p.closed
	p.mu.Unlock()
	if closed || sess == nil {
		return nil
	}
	return sess.WindowChange(rows, cols)
}

// Close 关闭远端 PTY 会话及本地管道，确保底层读协程立即退出。
func (p *PTYConn) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	stdin, sess, pr, pw := p.stdin, p.session, p.pr, p.pw
	p.mu.Unlock()

	var errs []error
	if stdin != nil {
		_ = stdin.Close()
	}
	if sess != nil {
		if err := sess.Close(); err != nil && !errors.Is(err, io.EOF) {
			errs = append(errs, err)
		}
	}
	if pw != nil {
		_ = pw.Close()
	}
	if pr != nil {
		_ = pr.Close()
	}
	return errors.Join(errs...)
}

func openPTYConn(client *ssh.Client, cols, rows int) (*PTYConn, error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("ssh: new pty session: %w", err)
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("ssh: request pty: %w", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	pr, pw := io.Pipe()
	sess.Stdout = pw
	sess.Stderr = pw
	if err := sess.Shell(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		_ = sess.Close()
		return nil, fmt.Errorf("ssh: start shell: %w", err)
	}
	go func() {
		_ = sess.Wait()
		_ = pw.Close()
	}()
	return &PTYConn{
		session: sess,
		stdin:   stdin,
		reader:  pr,
		pr:      pr,
		pw:      pw,
	}, nil
}

// Exec 在活跃 SSH 连接上开独立子通道执行单条命令，带超时、取消、输出上限与「未知」状态判定。
func (ls *LiveSession) Exec(ctx context.Context, command string, maxBytes int) ExecOutcome {
	start := time.Now()
	if maxBytes <= 0 {
		maxBytes = DefaultExecOutputLimit
	}
	ls.mu.RLock()
	client, connected := ls.client, ls.connected
	ls.mu.RUnlock()
	if !connected || client == nil {
		return ExecOutcome{
			Unknown:    true,
			UnknownWhy: "disconnected",
			DurationMS: time.Since(start).Milliseconds(),
			Err:        ErrSessionNotFound,
		}
	}

	sess, err := client.NewSession()
	if err != nil {
		ls.markDisconnected()
		return ExecOutcome{
			Unknown:    true,
			UnknownWhy: "disconnected",
			DurationMS: time.Since(start).Milliseconds(),
			Err:        err,
		}
	}
	defer sess.Close()

	capBuf := limitedBuffer{limit: maxBytes}
	sess.Stdout = &capBuf
	sess.Stderr = &capBuf

	if err := sess.Start(command); err != nil {
		return ExecOutcome{
			Unknown:    true,
			UnknownWhy: "disconnected",
			DurationMS: time.Since(start).Milliseconds(),
			Err:        err,
		}
	}

	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()

	var waitErr error
	aborted := false
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		_ = sess.Signal(ssh.SIGKILL)
		_ = sess.Close()
		waitErr = ctx.Err()
		aborted = true
	}

	out := ExecOutcome{
		Output:     redact.Text(capBuf.String()),
		Truncated:  capBuf.truncated,
		DurationMS: time.Since(start).Milliseconds(),
	}
	if aborted {
		out.Unknown = true
		out.UnknownWhy = "timeout"
		out.Err = waitErr
		return out
	}
	if waitErr != nil {
		var exitErr *ssh.ExitError
		if errors.As(waitErr, &exitErr) {
			out.ExitCode = exitErr.ExitStatus()
		} else {
			out.Unknown = true
			out.UnknownWhy = "disconnected"
			out.Err = waitErr
			return out
		}
	}
	if capBuf.truncated {
		out.Unknown = true
		out.UnknownWhy = "output_limit"
	}
	return out
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	rem := b.limit - b.buf.Len()
	if rem <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		_, _ = b.buf.Write(p[:rem])
		b.truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
