// stream.go 封装受控子进程实例、零行拆分原始分块 stdout 流、stderr 凭据脱敏、串行 stdin 写入与退出收割。
package procstdio

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/infra/redact"
)

const maxStderrChunkBytes = 32 * 1024

// WriteResult 描述单次向受控子进程 stdin 写入后的结果载荷。
type WriteResult struct {
	BytesWritten int `json:"bytesWritten"`
}

type managedProc struct {
	id          string
	pluginID    string
	pid         int
	cmd         *exec.Cmd
	handle      *osProcHandle
	cleanupDirs []string
	onEvent     func(pluginID string, ev pluginapi.ProcessStdioEvent)

	stdinMu     sync.Mutex
	stdin       *os.File
	stdinClosed bool

	emitMu sync.Mutex

	exitMu     sync.Mutex
	exitCode   int
	exitSignal string

	waitDone chan struct{}
	ioDone   chan struct{}
	finished chan struct{}

	forceOnce sync.Once
	forceCh   chan struct{}
	termOnce  sync.Once
}

var (
	// 兜底脱敏规则：补齐 redact.Text 对较短令牌与跨块截断 PEM 私钥头的清洗覆盖。
	fallbackBearerRe = regexp.MustCompile(`(?i)\b(bearer\s+)([A-Za-z0-9._~+/=-]{4,})`)
	fallbackSKRe     = regexp.MustCompile(`\bsk-(?:ant-|proj-|svcacct-|admin-)?[A-Za-z0-9_-]{8,}\b`)
	fallbackAIzaRe   = regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{12,}\b`)
	fallbackJWTRe    = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\b`)
	fallbackPEMHead  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*`)
)

// redactTextTail 复用全仓 redact.Text 并叠加兜底密钥模式清洗 stderr 诊断文本。
func redactTextTail(text string) string {
	if text == "" {
		return ""
	}
	out := redact.Text(text)
	out = fallbackPEMHead.ReplaceAllString(out, redact.Placeholder)
	out = fallbackBearerRe.ReplaceAllString(out, "${1}"+redact.Placeholder)
	out = fallbackSKRe.ReplaceAllString(out, redact.Placeholder)
	out = fallbackAIzaRe.ReplaceAllString(out, redact.Placeholder)
	out = fallbackJWTRe.ReplaceAllString(out, redact.Placeholder)
	return out
}

func startManagedProc(prep *preparedSpawn, procID, pluginID string, onEvent func(string, pluginapi.ProcessStdioEvent)) (*managedProc, *os.File, *os.File, error) {
	pipes, err := createStdioPipes()
	if err != nil {
		prep.cleanup()
		return nil, nil, nil, pluginapi.NewError(pluginapi.CodeHandlerError, "create stdio pipes failed: "+err.Error())
	}
	inR, inW := pipes[0], pipes[1]
	outR, outW := pipes[2], pipes[3]
	errR, errW := pipes[4], pipes[5]
	prep.cmd.Stdin = inR
	prep.cmd.Stdout = outW
	prep.cmd.Stderr = errW

	if err := prep.cmd.Start(); err != nil {
		closeFiles(inR, inW, outR, outW, errR, errW)
		prep.cleanup()
		return nil, nil, nil, pluginapi.NewError(pluginapi.CodeHandlerError, "start subprocess failed: "+err.Error())
	}
	// 子进程已继承其端点，父进程立刻关闭子端防止管道 EOF 永久阻塞。
	closeFiles(inR, outW, errW)

	handle := attachProcTree(prep.cmd)
	proc := &managedProc{
		id:          procID,
		pluginID:    pluginID,
		pid:         prep.cmd.Process.Pid,
		cmd:         prep.cmd,
		handle:      handle,
		cleanupDirs: prep.cleanupDirs,
		onEvent:     onEvent,
		stdin:       inW,
		waitDone:    make(chan struct{}),
		ioDone:      make(chan struct{}),
		finished:    make(chan struct{}),
		forceCh:     make(chan struct{}),
	}
	return proc, outR, errR, nil
}

func (p *managedProc) startStreamPumps(outR, errR *os.File) {
	var ioWG sync.WaitGroup
	ioWG.Add(2)
	go func() {
		defer ioWG.Done()
		p.pumpStdout(outR)
	}()
	go func() {
		defer ioWG.Done()
		p.pumpStderr(errR)
	}()
	go func() {
		ioWG.Wait()
		close(p.ioDone)
	}()
}

// pumpStdout 以固定上限 MaxStdioChunkBytes 原始分块读取 stdout 并同步保序推送 base64，
// 严禁在宿主侧按行拆分或对单行长度设限，以兼容超长单行 JSON-RPC 载荷。
func (p *managedProc) pumpStdout(r *os.File) {
	defer func() {
		// 读协程收尾关闭 stdout 读端；重复关闭无害。
		_ = r.Close()
	}()
	buf := make([]byte, pluginapi.MaxStdioChunkBytes)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			p.emit(pluginapi.ProcessStdioEvent{
				ProcID:     p.id,
				Kind:       "stdout",
				DataBase64: base64.StdEncoding.EncodeToString(buf[:n]),
			})
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
				p.emit(pluginapi.ProcessStdioEvent{
					ProcID:  p.id,
					Kind:    "error",
					Message: pluginapi.SanitizeMessage(redactTextTail("stdout read failed: " + err.Error())),
				})
			}
			return
		}
	}
}

func (p *managedProc) pumpStderr(r *os.File) {
	defer func() {
		// 读协程收尾关闭 stderr 读端；重复关闭无害。
		_ = r.Close()
	}()
	buf := make([]byte, maxStderrChunkBytes)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			valid := strings.ToValidUTF8(string(buf[:n]), "\uFFFD")
			sanitized := truncateUTF8Bytes(redactTextTail(valid), pluginapi.MaxPayloadBytes)
			p.emit(pluginapi.ProcessStdioEvent{ProcID: p.id, Kind: "stderr", Text: sanitized})
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
				p.emit(pluginapi.ProcessStdioEvent{
					ProcID:  p.id,
					Kind:    "error",
					Message: pluginapi.SanitizeMessage(redactTextTail("stderr read failed: " + err.Error())),
				})
			}
			return
		}
	}
}

func (p *managedProc) emit(ev pluginapi.ProcessStdioEvent) {
	if p.onEvent == nil {
		return
	}
	p.emitMu.Lock()
	defer p.emitMu.Unlock()
	p.onEvent(p.pluginID, ev)
}

func (p *managedProc) writeStdin(ctx context.Context, dataBase64 string) (WriteResult, error) {
	if err := contextError(ctx); err != nil {
		return WriteResult{}, err
	}
	if len(dataBase64) > base64.StdEncoding.EncodedLen(pluginapi.MaxStdioChunkBytes) {
		return WriteResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio write chunk exceeds 180 KiB limit")
	}
	raw, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return WriteResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid base64 data for process.stdio write")
	}
	if len(raw) > pluginapi.MaxStdioChunkBytes {
		return WriteResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio write chunk exceeds 180 KiB limit")
	}

	p.stdinMu.Lock()
	defer p.stdinMu.Unlock()
	if err := contextError(ctx); err != nil {
		return WriteResult{}, err
	}
	if p.stdinClosed || p.stdin == nil {
		return WriteResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "process stdin is closed")
	}

	written := 0
	for written < len(raw) {
		n, werr := p.stdin.Write(raw[written:])
		written += n
		if werr != nil {
			return WriteResult{BytesWritten: written}, pluginapi.NewError(pluginapi.CodeProcessExited, "write to process stdin failed: "+werr.Error())
		}
		if n == 0 {
			return WriteResult{BytesWritten: written}, pluginapi.NewError(pluginapi.CodeProcessExited, "short write to process stdin")
		}
	}
	return WriteResult{BytesWritten: written}, nil
}

func (p *managedProc) closeStdin() {
	p.stdinMu.Lock()
	if p.stdinClosed || p.stdin == nil {
		p.stdinClosed = true
		p.stdinMu.Unlock()
		return
	}
	p.stdinClosed = true
	w := p.stdin
	p.stdin = nil
	p.stdinMu.Unlock()
	// 幂等关闭 stdin 写端；管道已由对端关闭时忽略错误。
	_ = w.Close()
}

// reap 等待 OS Wait() 退出与 stdout/stderr 彻底排空，回收私有目录并注销句柄后再推送最终 exit 事件。
func (p *managedProc) reap(onUnregister func(string), emitExit bool) {
	waitErr := p.cmd.Wait()
	code, sig := extractExitStatus(waitErr)
	p.exitMu.Lock()
	p.exitCode = code
	p.exitSignal = sig
	p.exitMu.Unlock()
	close(p.waitDone)

	// 严禁在 stdout/stderr 排空前投递 exit 事件，确保插件完整接收尾块输出。
	<-p.ioDone
	p.closeStdin()
	if p.handle != nil {
		p.handle.Close()
	}
	removeDirs(p.cleanupDirs)
	if onUnregister != nil {
		onUnregister(p.id)
	}
	if emitExit {
		p.emit(pluginapi.ProcessStdioEvent{ProcID: p.id, Kind: "exit", ExitCode: code, Signal: sig})
	}
	close(p.finished)
}

func (p *managedProc) terminate(force bool) {
	if force {
		p.forceOnce.Do(func() { close(p.forceCh) })
	}
	p.termOnce.Do(func() {
		terminateProcessTree(p.cmd, p.pid, p.closeStdin, p.handle, p.waitDone, p.ioDone, p.forceCh, force)
	})
	<-p.finished
}

func (p *managedProc) finalExitCode() int {
	p.exitMu.Lock()
	defer p.exitMu.Unlock()
	return p.exitCode
}

func terminateBatch(targets []*managedProc) {
	if len(targets) == 0 {
		return
	}
	var wg sync.WaitGroup
	wg.Add(len(targets))
	for _, p := range targets {
		proc := p
		go func() {
			defer wg.Done()
			proc.terminate(true)
		}()
	}
	wg.Wait()
}

func createStdioPipes() (pipes [6]*os.File, err error) {
	for i := 0; i < 6; i += 2 {
		r, w, perr := os.Pipe()
		if perr != nil {
			closeFiles(pipes[:i]...)
			return pipes, perr
		}
		pipes[i], pipes[i+1] = r, w
	}
	return pipes, nil
}

func closeFiles(files ...*os.File) {
	for _, f := range files {
		if f != nil {
			// 关闭冗余或回滚阶段管道文件描述符；重复关闭无害。
			_ = f.Close()
		}
	}
}

func removeDirs(dirs []string) {
	for _, dir := range dirs {
		if strings.TrimSpace(dir) != "" {
			// 退出清理阶段尽力删除宿主创建的私有临时目录；已被移除时无害。
			_ = os.RemoveAll(dir)
		}
	}
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability call deadline exceeded")
	}
	return pluginapi.NewError(pluginapi.CodeCancelled, "capability call cancelled")
}
