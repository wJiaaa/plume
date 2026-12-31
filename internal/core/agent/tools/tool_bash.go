// tool_bash.go 实现沙盒隔离的 Shell 命令执行工具：两层改道、随包 rg PATH、scratch 日志与 35.4k 缓冲、POSIX 退出码、后台启动与 120s 自动转后台。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	toolsruntime "plume/internal/core/agent/tools/runtime"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

const maxBashCaptureBytes = 256 * 1024

// bashAutoBackgroundDelay 为未传 timeout 时自动转后台的默认时长（单测可替换以瞬时触发）。
var bashAutoBackgroundDelay = toolsruntime.DefaultAutoBackgroundDelay

type bashTool struct{}

var _ agent.InputAwareReadOnlyTool = bashTool{}

// ReadOnly 返回 false，默认保守视为可能修改文件系统或外部环境；具体单次调用按 ReadOnlyForInput 细判。
func (bashTool) ReadOnly() bool { return false }

// ReadOnlyForInput 按入参判断单次 bash 调用是否纯只读且无提权/后台副作用，用于并发只读批次调度。
func (bashTool) ReadOnlyForInput(input json.RawMessage) bool {
	var args bashArgs
	if err := json.Unmarshal(input, &args); err != nil {
		return false
	}
	if args.Escalate || args.RunInBackground {
		return false
	}
	// 因为空命令在 approval.IsReadOnlyCommand 中会放行，所以经 agent.IsReadOnlyShellCommand 拒绝空串与任何写/重定向/命令替换。
	return agent.IsReadOnlyShellCommand(args.Command)
}

// Meta 返回 bash 命令工具的元数据。
func (bashTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "bash", Kind: prompt.ToolKindCommand, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 bash 工具的 JSON Schema 定义。
func (bashTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "bash",
		Description: "Execute a shell command in the current working directory (subject to host permission and sandbox policies). Prefer read/ls/grep/glob for file inspection. Moves to background after 120s when timeout is omitted (explicit timeout hard-kills up to 600s); pass run_in_background=true to start asynchronously; pass escalate=true with reason if unsandboxed execution is required. When a sandbox is active it also hides local credentials (SSH private keys, cloud and package-manager tokens), so commands that need them, such as git push over SSH, must use escalate=true.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":           map[string]any{"type": "string", "description": "Shell command to execute"},
				"description":       map[string]any{"type": "string", "description": "One-sentence summary of what this command does"},
				"timeout":           map[string]any{"type": "integer", "description": "Hard-kill timeout in milliseconds (max 600000; omits to background after 120000ms)"},
				"timeout_sec":       map[string]any{"type": "integer", "description": "Hard-kill timeout in seconds (alias, max 600)"},
				"run_in_background": map[string]any{"type": "boolean", "description": "Start immediately in the background and return a job_id"},
				"escalate":          map[string]any{"type": "boolean", "description": "Request unsandboxed execution (always requires explicit human approval)"},
				"reason":            map[string]any{"type": "string", "description": "Reason for requesting escalation"},
			},
			"required": []string{"command"},
		},
	}
}

type bashArgs struct {
	Command         string `json:"command"`
	Description     string `json:"description"`
	TimeoutMS       int    `json:"timeout"`
	TimeoutSec      int    `json:"timeout_sec"`
	RunInBackground bool   `json:"run_in_background"`
	Escalate        bool   `json:"escalate"`
	Reason          string `json:"reason"`
	Justification   string `json:"justification"`
}

// Execute 按审批矩阵与沙箱策略执行 Shell 命令并采集流式输出与文件变更。
func (bashTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args bashArgs
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Command) == "" {
		return agent.ToolOutput{Content: "缺少 command 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("bash")}
	}
	if strings.TrimSpace(args.Reason) == "" && strings.TrimSpace(args.Justification) != "" {
		args.Reason = args.Justification
	}

	if msg := checkBlockingSleepCommand(tc, args); msg != "" {
		return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummaryInvalidArgs("bash")}
	}
	// 两层改道在审批之前执行，避免对本应改用专用工具的命令弹出审批。
	if rerouted, ok := tryBashReroute(ctx, tc, args); ok {
		return rerouted
	}

	policy, denied := toolsruntime.AuthorizeCommand(ctx, tc, "bash", args.Command, args.Description, args.Escalate, args.Reason)
	if denied != nil {
		return *denied
	}

	rgDir := ""
	if rgBin := workspace.FindRipgrepBinary(tc.Scope); rgBin != "" {
		rgDir = filepath.Dir(rgBin)
	}
	spec := toolsruntime.BashExecSpec{
		Command:             args.Command,
		Description:         args.Description,
		TimeoutMS:           args.TimeoutMS,
		TimeoutSec:          args.TimeoutSec,
		AutoBackgroundDelay: bashAutoBackgroundDelay,
		Policy:              policy,
		RipgrepDir:          rgDir,
	}
	if args.RunInBackground {
		backgroundLaunchMu.Lock()
		defer backgroundLaunchMu.Unlock()
	}
	if msg := checkDuplicateBackgroundCommand(tc, args); msg != "" {
		return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummaryStartCmdFailed()}
	}
	if args.RunInBackground {
		return toolsruntime.RunBashBackground(tc, spec)
	}

	if tc != nil && tc.OnOutput != nil {
		// 生产前台执行只向界面推实时增量，不读取 liveW.String()，跳过 256 KiB 二次副本分配。
		liveW := &liveToolWriter{emit: tc.EmitOutput, skipCapture: true}
		spec.LiveWriter = liveW
		spec.FlushLive = liveW.Flush
	}
	cmdStartedAt := time.Now()
	out := toolsruntime.RunBashForeground(ctx, tc, spec)
	if out.Status != "stopped" && !bytes.Contains(out.Details, []byte(`"backgrounded":true`)) && !approval.IsReadOnlyCommand(args.Command) {
		out.Content += detectStaleReadFilesAfterBash(tc, cmdStartedAt)
	}
	return out
}

func tryBashReroute(ctx context.Context, tc *agent.ToolContext, args bashArgs) (agent.ToolOutput, bool) {
	hasTool := func(name string) bool {
		if tc != nil && tc.HasTool != nil {
			return tc.HasTool(name)
		}
		switch name {
		case "read", "ls", "grep", "glob":
			return true
		default:
			return false
		}
	}
	if sc := bgjobs.TranslateDirectShortcut(args.Command, args.Escalate, args.RunInBackground, hasTool); sc != nil {
		if rawArgs, err := json.Marshal(sc.Args); err == nil {
			var out agent.ToolOutput
			switch sc.Tool {
			case "read":
				out = (readTool{}).Execute(ctx, tc, rawArgs)
			case "ls":
				out = (lsTool{}).Execute(ctx, tc, rawArgs)
			case "grep":
				out = (grepTool{}).Execute(ctx, tc, rawArgs)
			}
			if !out.IsError {
				out.Content += bgjobs.ShortcutNoticeSuffix(sc.Tool)
				if len(out.Details) == 0 {
					out.Details, _ = json.Marshal(map[string]any{"kind": "reroute_shortcut", "tool": sc.Tool})
				}
			}
			return out, true
		}
	}
	if adv := bgjobs.CheckRerouteAdvice(args.Command, args.Escalate, args.RunInBackground, hasTool); adv != nil {
		det, _ := json.Marshal(map[string]any{"kind": "reroute", "tool": adv.Tool})
		return agent.ToolOutput{
			Content: adv.Message,
			IsError: true,
			Summary: fmt.Sprintf("建议改用 %s 工具", adv.Tool),
			Details: det,
		}, true
	}
	return agent.ToolOutput{}, false
}

type liveToolWriter struct {
	mu            sync.Mutex
	buf           bytes.Buffer
	pending       bytes.Buffer
	last          time.Time
	emit          func(string)
	skipCapture   bool
	capturedBytes int
	droppedBytes  int
}

// Write 实现 io.Writer，线程安全地累积输出并在节流窗口到达时推送实时增量回调。
func (w *liveToolWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if remain := maxBashCaptureBytes - w.capturedBytes; remain > 0 {
		if len(p) > remain {
			if !w.skipCapture {
				w.buf.Write(p[:remain])
			}
			w.capturedBytes += remain
			w.droppedBytes += len(p) - remain
		} else {
			if !w.skipCapture {
				w.buf.Write(p)
			}
			w.capturedBytes += len(p)
		}
	} else {
		w.droppedBytes += len(p)
	}
	var flush string
	if w.emit != nil && w.droppedBytes == 0 {
		w.pending.Write(p)
		if now := time.Now(); now.Sub(w.last) >= 80*time.Millisecond || w.pending.Len() >= 1024 {
			flush = w.pending.String()
			w.pending.Reset()
			w.last = now
		}
	}
	w.mu.Unlock()
	if flush != "" {
		w.emit(flush)
	}
	return len(p), nil
}

// Flush 线程安全地立即冲刷尚未推送的剩余实时输出片段。
func (w *liveToolWriter) Flush() {
	w.mu.Lock()
	var flush string
	if w.emit != nil && w.pending.Len() > 0 {
		flush = w.pending.String()
		w.pending.Reset()
	}
	w.mu.Unlock()
	if flush != "" {
		w.emit(flush)
	}
}

// String 线程安全地返回已累积的工具输出文本副本。
func (w *liveToolWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := trimUTF8Prefix(w.buf.String(), w.buf.Len())
	if w.droppedBytes > 0 {
		return s + fmt.Sprintf("\n\n…（输出超过 256 KiB 上限，已丢弃后续 %d 字节）", w.droppedBytes)
	}
	return s
}

func canAllowAlwaysCommand(cmd string) bool {
	return approval.CanAllowAlwaysCommand(cmd)
}
