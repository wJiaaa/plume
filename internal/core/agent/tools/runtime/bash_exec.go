// bash_exec.go 实现 bash 前台执行、scratch 日志落盘、35.4k 有界输出缓冲、POSIX 退出码语义、后台启动与 120s 自动转后台接管。
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/infra/locales"
)

const (
	// DefaultAutoBackgroundDelay 是未传 timeout 时前台命令自动转后台的默认等待阈值（120s）。
	DefaultAutoBackgroundDelay = 120 * time.Second
	// MaxBashHardTimeout 是显式传 timeout 时的硬杀上限（600s）。
	MaxBashHardTimeout = 600 * time.Second
)

// bashKillWaitTimeout 是强杀子进程后等待其退出回收的最大宽限时长（防 Windows 内核态句柄未释放永久卡死；单测可调短）。
var bashKillWaitTimeout = 5 * time.Second

// BashExecSpec 封装一次 bash 命令执行所需的参数、沙箱策略与可选随包 rg 目录。
type BashExecSpec struct {
	Command             string
	Description         string
	TimeoutMS           int
	TimeoutSec          int
	AutoBackgroundDelay time.Duration // <=0 时使用 DefaultAutoBackgroundDelay (120s)
	Policy              sandbox.Policy
	RipgrepDir          string
	LiveWriter          io.Writer
	FlushLive           func()
}

// ResolveBashTimeout 解析超时配置：显式传 timeout/timeout_sec 返回硬杀上限（≤600s），否则返回自动转后台阈值（默认 120s）。
func ResolveBashTimeout(timeoutMS, timeoutSec int, autoBgDelay time.Duration) (time.Duration, bool) {
	if timeoutMS > 0 {
		return min(time.Duration(timeoutMS)*time.Millisecond, MaxBashHardTimeout), true
	}
	if timeoutSec > 0 {
		return min(time.Duration(timeoutSec)*time.Second, MaxBashHardTimeout), true
	}
	if autoBgDelay > 0 {
		return autoBgDelay, false
	}
	return DefaultAutoBackgroundDelay, false
}

// RunBashBackground 立即通过 bgjobs.Manager.Launch 启动后台命令并返回 job_id 与后续读取指引。
func RunBashBackground(tc *agent.ToolContext, spec BashExecSpec) agent.ToolOutput {
	label := CommandLabel(spec.Description, spec.Command)
	if tc == nil || tc.BgJobs == nil {
		return agent.ToolOutput{
			Content: "后台任务管理器不可用，无法使用 run_in_background。",
			IsError: true,
			Summary: locales.ToolSummaryStartCmdFailed(),
		}
	}
	releaseBg, lockErr := acquireBackgroundMutation(tc, spec.Command)
	if lockErr != nil {
		return agent.ToolOutput{
			Content: lockErr.Error(),
			IsError: true,
			Summary: locales.ToolSummaryDeniedRun(label),
		}
	}
	releaseBg = onceRelease(releaseBg)
	snap, err := tc.BgJobs.Launch(bgjobs.LaunchRequest{
		SessionID:       tc.SessionID,
		ToolCallID:      tc.CallID,
		Kind:            bgjobs.KindCommand,
		Command:         spec.Command,
		Description:     strings.TrimSpace(spec.Description),
		CWD:             tc.Scope.CWD,
		Policy:          spec.Policy,
		TopLevelDeliver: tc.IsTopLevel,
		OnDone:          releaseBg,
	})
	if err != nil {
		if releaseBg != nil {
			releaseBg()
		}
		return StartCommandError(err, label)
	}
	follow := fmt.Sprintf("Read its output with bash_output({ job_id: %q }).", snap.ID)
	if tc.IsTopLevel {
		follow = fmt.Sprintf("Keep working: its exit status and new output will be delivered when it ends, so do not poll it. Read earlier with bash_output({ job_id: %q }) only if needed.", snap.ID)
	}
	det, _ := json.Marshal(map[string]any{
		"kind":       "bash_background",
		"id":         snap.ID,
		"jobId":      snap.ID,
		"command":    spec.Command,
		"outputPath": snap.LogPath,
		"logAddress": snap.LogAddress,
	})
	return agent.ToolOutput{
		Content: fmt.Sprintf("Started background job %s. %s", snap.ID, follow),
		Summary: fmt.Sprintf("后台启动：%s", label),
		Details: det,
	}
}

// finishCommandChanges 结束对命令改动的观测。
func finishCommandChanges(ctx context.Context, tc *agent.ToolContext, obs *filechanges.CommandObserver) *llm.FileChangeRef {
	ref := obs.Finish(context.WithoutCancel(ctx))
	// 没绑项目的对话用的是临时目录，用户不知道它的存在，不必提醒它没有 Git。
	if tc != nil && tc.Scope.ChatWorkspace && !ref.HasRecord() {
		return nil
	}
	return ref
}

// RunBashForeground 执行前台命令：写 scratch 0600 完整日志 + 35.4k 有界输出缓冲；
// 显式传 timeout 时硬杀（上限 600s），未传 timeout 且运行满 120s 时自动由 bgjobs.Manager.Adopt 接管转后台。
func RunBashForeground(ctx context.Context, tc *agent.ToolContext, spec BashExecSpec) agent.ToolOutput {
	label := CommandLabel(spec.Description, spec.Command)
	waitDur, hardLimit := ResolveBashTimeout(spec.TimeoutMS, spec.TimeoutSec, spec.AutoBackgroundDelay)
	// 统一使用单一 timer 驱动硬杀或自动转后台，避免与 CommandContext 双定时器竞态导致误报 signal: killed。
	runCtx, cancel := context.WithCancel(context.Background())

	// 提前物化当前会话 scratch 目录并创建工具输出日志。
	var logPath string
	var logFile *os.File
	if tc != nil && tc.Scratch != nil && tc.SessionID != "" {
		if p, f, lerr := tc.Scratch.CreateToolOutputLog(tc.SessionID); lerr == nil {
			logPath, logFile = p, f
		}
	}
	closeUnusedLog := func() {
		if logFile != nil {
			_ = logFile.Close()
			logFile = nil
		}
	}

	prep, err := sandbox.PrepareCommand(runCtx, spec.Policy, spec.Command, tc.Scope.CWD)
	if err != nil {
		closeUnusedLog()
		cancel()
		return StartCommandError(err, label)
	}
	if spec.RipgrepDir != "" {
		prep.Cmd.Env = AppendDirToPathEnv(prep.Cmd.Env, spec.RipgrepDir)
	}

	var cmdObs *filechanges.CommandObserver
	if tc != nil && tc.FileChanges != nil && !approval.IsReadOnlyCommand(spec.Command) {
		var obsErr error
		cmdObs, obsErr = tc.FileChanges.BeginCommandObservation(ctx, tc.SessionID, tc.Scope.CWD, tc.Scope.DataDir)
		if obsErr != nil {
			closeUnusedLog()
			prep.Cleanup()
			cancel()
			return agent.ToolOutput{Content: obsErr.Error(), IsError: true, Summary: locales.ToolSummaryDeniedRun(label)}
		}
	}

	outBuf := bgjobs.NewOutputBuffer(1)
	sw := newBashStreamWriter(logFile, outBuf, spec.LiveWriter)
	prep.Cmd.Stdout = sw
	prep.Cmd.Stderr = sw

	proc, err := prep.Start()
	if err != nil {
		sw.closeLog()
		if cmdObs != nil {
			_ = cmdObs.Finish(context.WithoutCancel(ctx))
		}
		cancel()
		return StartCommandError(err, label)
	}

	waitCh := make(chan error, 1)
	go func() { waitCh <- proc.Wait() }()

	timer := time.NewTimer(waitDur)
	defer timer.Stop()

	flushLive := func() {
		if spec.FlushLive != nil {
			spec.FlushLive()
		}
	}
	finishChanges := func() *llm.FileChangeRef { return finishCommandChanges(ctx, tc, cmdObs) }

	select {
	case runErr := <-waitCh:
		cancel()
		sw.closeLog()
		flushLive()
		return FormatBashResult(spec.Command, strings.TrimSpace(spec.Description), label, spec.Policy, outBuf, logPath, runErr, ctx.Err(), finishChanges())

	case <-ctx.Done():
		cancel()
		_ = proc.Kill(true)
		waitAfterKill(waitCh, bashKillWaitTimeout)
		sw.closeLog()
		flushLive()
		return agent.ToolOutput{
			Content: formatCanceledBashOutput(outBuf, logPath), IsError: true, Status: "stopped",
			Summary: locales.ToolSummaryStoppedCmd(label), Changes: finishChanges(),
		}

	case <-timer.C:
		flushLive()
		if !hardLimit && tc != nil && tc.BgJobs != nil {
			// 先申请按目录后台写锁，失败时必须在切管与 Adopt 之前直接强杀回收，避免孤儿后台进程绕过 ChangeLock。
			releaseBg, lockErr := acquireBackgroundMutation(tc, spec.Command)
			if lockErr != nil {
				cancel()
				// 锁冲突时强杀子进程树；子进程可能恰在临界点自行退出，忽略 Kill 错误并统一经 waitAfterKill 回收。
				_ = proc.Kill(true)
				waitAfterKill(waitCh, bashKillWaitTimeout)
				sw.closeLog()
				return agent.ToolOutput{
					Content: lockErr.Error(),
					IsError: true,
					Summary: locales.ToolSummaryDeniedRun(label),
					Changes: finishChanges(),
				}
			}
			pr, pw := io.Pipe()
			handedLog := sw.handover(pw)
			snap := tc.BgJobs.Adopt(bgjobs.LaunchRequest{
				SessionID:       tc.SessionID,
				ToolCallID:      tc.CallID,
				Kind:            bgjobs.KindCommand,
				Command:         spec.Command,
				Description:     strings.TrimSpace(spec.Description),
				CWD:             tc.Scope.CWD,
				Policy:          spec.Policy,
				TopLevelDeliver: tc.IsTopLevel,
				OnDone:          onceRelease(releaseBg),
			}, proc, cancel, logPath, handedLog, outBuf, pr, pw)
			changeRef := finishChanges()
			text := formatBufferWithHint(outBuf, logPath, "(no output yet)")
			follow := fmt.Sprintf("Read it with bash_output({ job_id: %q }); stop it with bash_output({ job_id: %q, kill: true }).", snap.ID, snap.ID)
			if tc.IsTopLevel {
				follow = fmt.Sprintf("Its exit and new output will be delivered when it ends; stop it with bash_output({ job_id: %q, kill: true }).", snap.ID)
			}
			det, _ := json.Marshal(map[string]any{
				"kind": "bash", "command": spec.Command, "backgrounded": true,
				"jobId": snap.ID, "outputPath": snap.LogPath, "logAddress": snap.LogAddress,
			})
			secs := max(1, int(waitDur.Round(time.Second)/time.Second))
			return agent.ToolOutput{
				Content: fmt.Sprintf("%s\n\n[still running after %ds — now background job %s. %s]", text, secs, snap.ID, follow),
				Summary: fmt.Sprintf("已转入后台：%s", label),
				Details: det, Changes: changeRef,
			}
		}
		cancel()
		_ = proc.Kill(true)
		waitAfterKill(waitCh, bashKillWaitTimeout)
		sw.closeLog()
		text := formatBufferWithHint(outBuf, logPath, "（没有输出）")
		det, _ := json.Marshal(map[string]any{"kind": "bash", "command": spec.Command, "timedOut": true})
		return agent.ToolOutput{
			Content: fmt.Sprintf("命令超时（%s）：\n%s", waitDur, text),
			IsError: true, Summary: locales.ToolSummaryTimeoutCmd(label), Details: det, Changes: finishChanges(),
		}
	}
}

// FormatBashResult 将前台命令的有界缓冲输出与退出码语义（含 POSIX 退码 1 非错误及 126/127/信号名）组装为 ToolOutput。
func FormatBashResult(
	command, desc, label string,
	policy sandbox.Policy,
	outBuf *bgjobs.OutputBuffer,
	logPath string,
	runErr, ctxErr error,
	changeRef *llm.FileChangeRef,
) agent.ToolOutput {
	output := formatBufferWithHint(outBuf, logPath, "（没有输出）")
	detMap := map[string]any{"kind": "bash", "command": command}
	if logPath != "" {
		detMap["outputPath"] = logPath
		detMap["logAddress"] = "scratch://tool-output/" + filepath.Base(logPath)
	}
	summary := locales.ToolSummaryRanCmd(label)
	if desc != "" {
		summary = desc
	}

	if runErr == nil {
		detMap["exitCode"] = 0
		det, _ := json.Marshal(detMap)
		return agent.ToolOutput{Content: output, Summary: summary, Details: det, Changes: changeRef}
	}
	if ctxErr != nil {
		det, _ := json.Marshal(detMap)
		return agent.ToolOutput{
			Content: formatCanceledBashOutput(outBuf, logPath), IsError: true, Status: "stopped",
			Summary: locales.ToolSummaryStoppedCmd(label), Details: det, Changes: changeRef,
		}
	}

	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		code := exitErr.ExitCode()
		detMap["exitCode"] = code
		interp := bgjobs.InterpretExitStatus(command, code, outBuf.TotalChars() > 0)
		if interp.Meaning != "" {
			detMap["exitMeaning"] = interp.Meaning
		}
		if !interp.Failed {
			det, _ := json.Marshal(detMap)
			return agent.ToolOutput{Content: fmt.Sprintf("%s\n\n[%s]", output, interp.Meaning), Summary: summary, Details: det, Changes: changeRef}
		}
		if sandbox.EnforcesOSSandbox() && policy.Mode != sandbox.ModeFullAccess && sandbox.LooksDenied(output) {
			output += "\n\n[提示] 命令可能被沙箱拦截；如确需访问工作区外或受限系统服务，可向用户说明原因后带 escalate=true 重新申请。"
		}
		reason := runErr.Error()
		if interp.Meaning != "" {
			reason = interp.Meaning
		}
		det, _ := json.Marshal(detMap)
		return agent.ToolOutput{Content: fmt.Sprintf("命令退出失败（%s）：\n%s", reason, output), IsError: true, Summary: locales.ToolSummaryFailedCmd(label), Details: det, Changes: changeRef}
	}

	if sandbox.EnforcesOSSandbox() && policy.Mode != sandbox.ModeFullAccess && sandbox.LooksDenied(output) {
		output += "\n\n[提示] 命令可能被沙箱拦截；如确需访问工作区外或受限系统服务，可向用户说明原因后带 escalate=true 重新申请。"
	}
	det, _ := json.Marshal(detMap)
	return agent.ToolOutput{Content: fmt.Sprintf("命令退出失败（%v）：\n%s", runErr, output), IsError: true, Summary: locales.ToolSummaryFailedCmd(label), Details: det, Changes: changeRef}
}

func formatBufferWithHint(outBuf *bgjobs.OutputBuffer, logPath, emptyFallback string) string {
	raw, clipped := outBuf.Format(bgjobs.ModelOutputChars)
	out := strings.TrimRight(raw, "\n")
	if out == "" {
		out = emptyFallback
	}
	if clipped && logPath != "" {
		out += bgjobs.FullLogHint(logPath)
	}
	return out
}

func waitAfterKill(waitCh <-chan error, limit time.Duration) {
	if limit <= 0 {
		<-waitCh
		return
	}
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case <-waitCh:
	case <-t.C:
	}
}

type bashStreamWriter struct {
	mu        sync.Mutex
	logFile   *os.File
	outBuf    *bgjobs.OutputBuffer
	live      io.Writer
	dec       *sandbox.OutputDecoder
	stage     bytes.Buffer
	adoptPW   *io.PipeWriter
	handedOff bool
}

func newBashStreamWriter(logFile *os.File, outBuf *bgjobs.OutputBuffer, live io.Writer) *bashStreamWriter {
	w := &bashStreamWriter{
		logFile: logFile,
		outBuf:  outBuf,
		live:    live,
	}
	w.dec = sandbox.NewOutputDecoder(&w.stage)
	return w
}

// Write 实现 io.Writer，线程安全地将命令输出按平台转码为 UTF-8 后写入日志、内存缓冲与可选实时流回调。
func (w *bashStreamWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	w.stage.Reset()
	// stage 是内存 bytes.Buffer，不会返回写入错误。
	_, _ = w.dec.Write(p)
	decoded := append([]byte(nil), w.stage.Bytes()...)
	if w.handedOff {
		pw := w.adoptPW
		w.mu.Unlock()
		if pw != nil && len(decoded) > 0 {
			// 后台任务强杀时管道已关闭，忽略 ErrClosedPipe 不干扰进程回收。
			_, _ = pw.Write(decoded)
		}
		return len(p), nil
	}
	live := w.commitDecodedLocked(decoded)
	w.mu.Unlock()
	if live != nil && len(decoded) > 0 {
		// 实时流回调异常不应中断子进程输出采集。
		_, _ = live.Write(decoded)
	}
	return len(p), nil
}

func (w *bashStreamWriter) commitDecodedLocked(decoded []byte) io.Writer {
	if len(decoded) == 0 {
		return nil
	}
	if w.logFile != nil {
		// 诊断日志文件写失败不阻断命令输出回传。
		_, _ = w.logFile.Write(decoded)
	}
	_, _ = w.outBuf.Write(decoded)
	return w.live
}

func (w *bashStreamWriter) handover(pw *io.PipeWriter) *os.File {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.handedOff = true
	w.adoptPW = pw
	lf := w.logFile
	w.logFile = nil
	return lf
}

func (w *bashStreamWriter) closeLog() {
	w.mu.Lock()
	var tail []byte
	var live io.Writer
	if !w.handedOff && w.dec != nil {
		w.stage.Reset()
		_ = w.dec.Flush()
		if w.stage.Len() > 0 {
			tail = append([]byte(nil), w.stage.Bytes()...)
			live = w.commitDecodedLocked(tail)
		}
	}
	lf := w.logFile
	w.logFile = nil
	w.mu.Unlock()
	if live != nil && len(tail) > 0 {
		_, _ = live.Write(tail)
	}
	if lf != nil {
		_ = lf.Close()
	}
}

// formatCanceledBashOutput 构造命令在完成前被取消的 tool_result 正文，确保模型收到显式取消语义。
func formatCanceledBashOutput(outBuf *bgjobs.OutputBuffer, logPath string) string {
	const canceledMsg = "命令在完成前已被取消，结果不可视为执行成功。"
	if outBuf == nil {
		return canceledMsg
	}
	text := formatBufferWithHint(outBuf, logPath, "")
	if strings.TrimSpace(text) == "" {
		return canceledMsg
	}
	return strings.TrimRight(text, "\n") + "\n\n[" + canceledMsg + "]"
}
