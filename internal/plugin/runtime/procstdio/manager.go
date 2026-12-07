// manager.go 管理受控子进程全生命周期、按插件所有权强隔离、双层并发配额与 capgate.Handler 能力路由适配。
package procstdio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
	"plume/internal/plugin/host/capgate"
)

const (
	// DefaultMaxPerPlugin 为单个插件允许同时活跃的受控子进程默认上限。
	DefaultMaxPerPlugin = 8
	// DefaultMaxGlobal 为全宿主允许同时活跃的受控子进程默认上限。
	DefaultMaxGlobal = 24
)

// Config 配置通用受控子进程管道引擎的宿主数据目录、并发配额与流式通知回调。
type Config struct {
	DataDir      string
	MaxPerPlugin int
	MaxGlobal    int
	OnEvent      func(pluginID string, ev pluginapi.ProcessStdioEvent)
}

// KillResult 描述终止受控子进程后的退出证明载荷。
type KillResult struct {
	OK       bool `json:"ok"`
	Exited   bool `json:"exited"`
	ExitCode int  `json:"exitCode,omitempty"`
}

// Manager 统一管理所有插件名下的受控长生命周期子进程，并实现 capgate.Handler 接入能力网关。
type Manager struct {
	dataDir      string
	maxPerPlugin int
	maxGlobal    int
	onEvent      func(pluginID string, ev pluginapi.ProcessStdioEvent)

	seq atomic.Uint64

	mu              sync.Mutex
	closed          bool
	procs           map[string]*managedProc
	pendingGlobal   int
	pendingByPlugin map[string]int
	pluginEpoch     map[string]uint64
}

var _ capgate.Handler = (*Manager)(nil).HandleCapability

// New 构造受控子进程管道引擎管理器。
func New(cfg Config) *Manager {
	maxPer := cfg.MaxPerPlugin
	if maxPer <= 0 {
		maxPer = DefaultMaxPerPlugin
	}
	maxGlob := cfg.MaxGlobal
	if maxGlob <= 0 {
		maxGlob = DefaultMaxGlobal
	}
	return &Manager{
		dataDir:         strings.TrimSpace(cfg.DataDir),
		maxPerPlugin:    maxPer,
		maxGlobal:       maxGlob,
		onEvent:         cfg.OnEvent,
		procs:           make(map[string]*managedProc),
		pendingByPlugin: make(map[string]int),
		pluginEpoch:     make(map[string]uint64),
	}
}

// Resolve 探测白名单内可执行文件的本机路径、指纹与环境诊断信息，并在配置了宿主数据目录时附带只读 protectedDirs。
func (m *Manager) Resolve(req ResolveRequest) (ResolveResult, error) {
	res, err := Resolve(req)
	if err != nil {
		return ResolveResult{}, err
	}
	if m != nil && m.dataDir != "" {
		res.ProtectedDirs = []string{workspace.Canonical(m.dataDir)}
	}
	return res, nil
}

// Spawn 在双层并发配额与安全沙箱护栏下为指定插件拉起受控子进程并开始保序流式转发。
func (m *Manager) Spawn(ctx context.Context, pluginID string, req SpawnRequest) (SpawnResult, error) {
	if err := contextError(ctx); err != nil {
		return SpawnResult{}, err
	}
	if strings.TrimSpace(pluginID) == "" {
		return SpawnResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "caller pluginId is required")
	}

	startEpoch, err := m.reserveQuota(pluginID)
	if err != nil {
		return SpawnResult{}, err
	}
	slotReleased := false
	defer func() {
		if !slotReleased {
			m.releasePendingQuota(pluginID)
		}
	}()

	prep, err := prepareSpawn(req, m.dataDir)
	if err != nil {
		return SpawnResult{}, err
	}
	procID := fmt.Sprintf("proc-%d", m.seq.Add(1))
	proc, outR, errR, err := startManagedProc(prep, procID, pluginID, m.onEvent)
	if err != nil {
		return SpawnResult{}, err
	}

	m.mu.Lock()
	m.decrementPendingLocked(pluginID)
	committed := !m.closed && m.pluginEpoch[pluginID] == startEpoch
	if committed {
		m.procs[proc.id] = proc
	}
	m.mu.Unlock()
	slotReleased = true
	if !committed {
		proc.startStreamPumps(outR, errR)
		go proc.reap(nil, false)
		proc.terminate(true)
		return SpawnResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "process manager closed during spawn")
	}

	proc.startStreamPumps(outR, errR)
	go proc.reap(m.unregisterProc, true)
	return SpawnResult{ProcID: procID, PID: proc.pid, ResolvedCwd: prep.resolvedCwd, TempDir: prep.tempDir}, nil
}

// Write 校验所有权后向指定受控子进程 stdin 串行写入单块 Base64 数据。
func (m *Manager) Write(ctx context.Context, pluginID, procID, dataBase64 string) (WriteResult, error) {
	proc, err := m.requireOwnedProc(ctx, pluginID, procID, "write")
	if err != nil {
		return WriteResult{}, err
	}
	return proc.writeStdin(ctx, dataBase64)
}

// CloseStdin 校验所有权后幂等关闭指定受控子进程的 stdin 管道。
func (m *Manager) CloseStdin(ctx context.Context, pluginID, procID string) error {
	proc, err := m.requireOwnedProc(ctx, pluginID, procID, "close_stdin")
	if err != nil {
		return err
	}
	proc.closeStdin()
	return nil
}

// Kill 校验所有权后终止指定受控子进程树，并等待真实退出与清理完成。
func (m *Manager) Kill(ctx context.Context, pluginID, procID string, force bool) (KillResult, error) {
	proc, err := m.requireOwnedProc(ctx, pluginID, procID, "kill")
	if err != nil {
		return KillResult{}, err
	}
	proc.terminate(force)
	return KillResult{OK: true, Exited: true, ExitCode: proc.finalExitCode()}, nil
}

// ClosePlugin 强杀并等待指定插件名下所有受控子进程树退出，回收全部临时目录。
func (m *Manager) ClosePlugin(pluginID string) {
	if m == nil || strings.TrimSpace(pluginID) == "" {
		return
	}
	m.mu.Lock()
	m.pluginEpoch[pluginID]++
	var targets []*managedProc
	for _, p := range m.procs {
		if p.pluginID == pluginID {
			targets = append(targets, p)
		}
	}
	m.mu.Unlock()
	terminateBatch(targets)
}

// CloseAll 关闭管理器并并发强杀回收全宿主所有活跃子进程树与临时目录。
func (m *Manager) CloseAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	targets := make([]*managedProc, 0, len(m.procs))
	for _, p := range m.procs {
		targets = append(targets, p)
	}
	m.mu.Unlock()
	terminateBatch(targets)
}

// ActiveCount 返回指定插件当前活跃的子进程数；pluginID 为空时返回全局活跃总数。
func (m *Manager) ActiveCount(pluginID string) int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if pluginID == "" {
		return len(m.procs)
	}
	return m.pluginCountLocked(pluginID)
}

// HandleCapability 实现 capgate.Handler，分发 process.stdio 的 5 个动作并强校验插件身份与白名单。
func (m *Manager) HandleCapability(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if m == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "process.stdio manager is nil")
	}
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	pluginID := strings.TrimSpace(req.Caller.PluginID)
	if pluginID == "" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "caller pluginId is required")
	}

	switch req.Action {
	case "resolve":
		return runJSONAction(req.Payload, func(in ResolveRequest) (ResolveResult, error) {
			if err := checkCallerBinaryGrant(req.Caller, in.Binary); err != nil {
				return ResolveResult{}, err
			}
			return m.Resolve(in)
		})
	case "spawn":
		return runJSONAction(req.Payload, func(in SpawnRequest) (SpawnResult, error) {
			if err := checkCallerBinaryGrant(req.Caller, in.Binary); err != nil {
				return SpawnResult{}, err
			}
			return m.Spawn(ctx, pluginID, in)
		})
	case "write":
		type writeReq struct {
			ProcID     string `json:"procId"`
			DataBase64 string `json:"dataBase64"`
		}
		return runJSONAction(req.Payload, func(in writeReq) (WriteResult, error) { return m.Write(ctx, pluginID, in.ProcID, in.DataBase64) })
	case "close_stdin":
		type closeReq struct {
			ProcID string `json:"procId"`
		}
		return runJSONAction(req.Payload, func(in closeReq) (map[string]bool, error) {
			return map[string]bool{"ok": true}, m.CloseStdin(ctx, pluginID, in.ProcID)
		})
	case "kill":
		type killReq struct {
			ProcID string `json:"procId"`
			Force  bool   `json:"force,omitempty"`
		}
		return runJSONAction(req.Payload, func(in killReq) (KillResult, error) { return m.Kill(ctx, pluginID, in.ProcID, in.Force) })
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown process.stdio action %q", req.Action))
	}
}

func (m *Manager) reserveQuota(pluginID string) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0, pluginapi.NewError(pluginapi.CodeProcessExited, "process.stdio manager is closed")
	}
	if len(m.procs)+m.pendingGlobal >= m.maxGlobal {
		return 0, pluginapi.NewError(pluginapi.CodeBusy, "global process.stdio subprocess quota exceeded")
	}
	if m.pluginCountLocked(pluginID)+m.pendingByPlugin[pluginID] >= m.maxPerPlugin {
		return 0, pluginapi.NewError(pluginapi.CodeBusy, "per-plugin process.stdio subprocess quota exceeded")
	}
	m.pendingGlobal++
	m.pendingByPlugin[pluginID]++
	return m.pluginEpoch[pluginID], nil
}

func (m *Manager) decrementPendingLocked(pluginID string) {
	if m.pendingGlobal > 0 {
		m.pendingGlobal--
	}
	if cur := m.pendingByPlugin[pluginID]; cur > 1 {
		m.pendingByPlugin[pluginID] = cur - 1
	} else {
		delete(m.pendingByPlugin, pluginID)
	}
}

func (m *Manager) releasePendingQuota(pluginID string) {
	m.mu.Lock()
	m.decrementPendingLocked(pluginID)
	m.mu.Unlock()
}

func (m *Manager) unregisterProc(procID string) {
	m.mu.Lock()
	delete(m.procs, procID)
	m.mu.Unlock()
}

func (m *Manager) requireOwnedProc(ctx context.Context, pluginID, procID, action string) (*managedProc, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	if procID == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio "+action+" requires procId")
	}
	if strings.TrimSpace(pluginID) == "" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "process not accessible")
	}
	m.mu.Lock()
	proc := m.procs[procID]
	m.mu.Unlock()
	// 缺失与跨插件归属返回完全一致的权限错误，绝不泄露目标 procId 是否存在或归属谁。
	if proc == nil || proc.pluginID != pluginID {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "process not accessible")
	}
	return proc, nil
}

func (m *Manager) pluginCountLocked(pluginID string) int {
	n := 0
	for _, p := range m.procs {
		if p.pluginID == pluginID {
			n++
		}
	}
	return n
}

func checkCallerBinaryGrant(caller capgate.CallerIdentity, binary string) error {
	if !pluginapi.IsValidAllowedBinaryName(binary) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid or disallowed binary name %q", binary))
	}
	for _, g := range caller.Capabilities {
		if g.Name != pluginapi.CapProcessStdio {
			continue
		}
		for _, allowed := range g.Binaries {
			if strings.EqualFold(allowed, binary) {
				return nil
			}
		}
		return pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("binary %q is not in process.stdio allowlist", binary))
	}
	return pluginapi.NewError(pluginapi.CodePermissionDenied, "capability process.stdio is not granted")
}

func runJSONAction[Req any, Res any](raw json.RawMessage, fn func(Req) (Res, error)) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	var in Req
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid capability payload: "+err.Error())
	}
	res, err := fn(in)
	if err != nil {
		return nil, err
	}
	b, merr := json.Marshal(res)
	if merr != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode capability response")
	}
	return json.RawMessage(b), nil
}
