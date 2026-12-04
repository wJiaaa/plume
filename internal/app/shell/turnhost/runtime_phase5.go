// runtime_phase5.go 集中初始化与管理 Phase 5 运行时引擎（后台任务、唤醒调度、诊断库、项目脚本与托管终端执行器）。
package turnhost

import (
	"context"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	panelterminal "plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	envreg "plume/internal/app/state/environment/registry"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/wakeups"
	toolsruntime "plume/internal/core/agent/tools/runtime"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
)

// InitPhase5Runtime 初始化并注入 Phase 5 全部核心运行时，并挂接会话删除/截断自动清理钩子。
func InitPhase5Runtime(s *state.App, reg *agent.Registry, deliver func(sessionID, payload string)) {
	if s == nil {
		return
	}
	notifyUI := func(sessionID string) {
		if s.Update != nil {
			s.Update(func() {})
		}
	}
	bgMgr := bgjobs.NewManager(s.AgentRuntime.ScratchMgr, func(sessionID, jobID, payload string) {
		if s.Agent != nil {
			s.Agent.RecordBackgroundDelivery(sessionID, jobID, "background job delivery", payload)
		}
		if deliver != nil {
			deliver(sessionID, payload)
		}
		notifyUI(sessionID)
	}, notifyUI)

	wakeMgr := wakeups.NewManager(func(ev wakeups.FireEvent) {
		if s.Agent != nil {
			summary := strings.TrimSpace(ev.Entry.Reason)
			if summary == "" {
				summary = "scheduled wakeup"
			}
			s.Agent.RecordBackgroundDelivery(ev.Entry.SessionID, ev.Entry.ID, summary, ev.Payload)
		}
		if deliver != nil {
			deliver(ev.Entry.SessionID, ev.Payload)
		}
		notifyUI(ev.Entry.SessionID)
	}, notifyUI)

	var diagStore *corediag.Store
	if strings.TrimSpace(s.DataDir) != "" {
		ds, err := corediag.Open(filepath.Join(s.DataDir, "diagnostics.db"))
		if err != nil {
			log.Printf("plume: open diagnostics.db failed: %v", err)
		} else {
			diagStore = ds
		}
	}

	var scriptStore *corescripts.Store
	if strings.TrimSpace(s.DataDir) != "" {
		scriptStore = corescripts.NewStore(s.DataDir)
	}
	termExec := panelterminal.NewTerminalExecutor(s)

	s.AgentRuntime.BgJobs = bgMgr
	s.AgentRuntime.Wakeups = wakeMgr
	s.AgentRuntime.Diagnostics = diagStore
	s.AgentRuntime.Scripts = scriptStore
	s.AgentRuntime.TermExec = termExec
	s.AgentRuntime.WorktreeInit = &corescripts.DefaultWorktreeInitRunner{
		Store:    scriptStore,
		Executor: termExec,
	}
	s.AgentRuntime.EnvRegistry = envreg.NewDefaultRegistry()
	if s.AgentRuntime.RunningScripts == nil {
		s.AgentRuntime.RunningScripts = map[string]*envreg.RunningScriptInfo{}
	}

	if reg != nil {
		toolsruntime.Register(reg, toolsruntime.Deps{
			BgJobs:  bgMgr,
			Wakeups: wakeMgr,
		})
	}
	if s.Agent != nil {
		s.Agent.SetBgJobs(bgMgr)
		s.Agent.SetWakeups(wakeMgr)
		if diagStore != nil {
			s.Agent.SetDiagnostics(diagStore)
		}
	}

	if s.Store != nil {
		s.Store.OnDeleted(func(sessionID string) {
			bgMgr.TerminateSession(sessionID)
			wakeMgr.CancelSession(sessionID)
			if diagStore != nil {
				if err := diagStore.DeleteSession(sessionID); err != nil {
					log.Printf("plume: delete diagnostics for session %q failed: %v", sessionID, err)
				}
			}
			termExec.CloseByTag(sessionID, corescripts.StopOnArchiveTag)
		})
		s.Store.OnTruncated(func(sessionID string, removedToolCallIDs []string) {
			if len(removedToolCallIDs) > 0 {
				idSet := make(map[string]bool, len(removedToolCallIDs))
				for _, id := range removedToolCallIDs {
					if id != "" {
						idSet[id] = true
					}
				}
				bgMgr.CancelCalls(sessionID, idSet)
				wakeMgr.CancelCalls(sessionID, idSet)
			}
			if diagStore != nil {
				var cutoffMs int64
				if msgs, err := s.Store.Messages(context.Background(), sessionID); err == nil && len(msgs) > 0 {
					last := msgs[len(msgs)-1]
					if last.FinishedAt > 0 {
						cutoffMs = last.FinishedAt + 1
					} else if last.Timestamp > 0 {
						cutoffMs = last.Timestamp + 1
					}
				}
				if err := diagStore.TruncateAfter(sessionID, cutoffMs); err != nil {
					log.Printf("plume: truncate diagnostics for session %q failed: %v", sessionID, err)
				}
			}
		})
	}
}

// PruneOrphanDiagnostics 在应用启动期异步清理 diagnostics.db 中孤儿会话的残留记录。
func PruneOrphanDiagnostics(s *state.App, alive []string) {
	if s == nil || s.AgentRuntime.Diagnostics == nil {
		return
	}
	keep := make(map[string]bool, len(alive))
	for _, id := range alive {
		if id != "" {
			keep[id] = true
		}
	}
	if err := s.AgentRuntime.Diagnostics.KeepOnly(keep); err != nil {
		log.Printf("plume: prune orphan diagnostics failed: %v", err)
	}
}

// ClosePhase5Runtime 在应用退出时幂等释放后台任务进程、唤醒协程与诊断库句柄。
func ClosePhase5Runtime(s *state.App) {
	if s == nil {
		return
	}
	if s.AgentRuntime.BgJobs != nil {
		s.AgentRuntime.BgJobs.CloseAll()
	}
	if s.AgentRuntime.Wakeups != nil {
		s.AgentRuntime.Wakeups.Close()
	}
	if s.AgentRuntime.Diagnostics != nil {
		if err := s.AgentRuntime.Diagnostics.Close(); err != nil {
			log.Printf("plume: close diagnostics.db failed: %v", err)
		}
	}
}

// StopSessionRuntime 在用户点击停止或归档会话时取消未触发唤醒与监视任务，返回被取消唤醒数。
func StopSessionRuntime(s *state.App, sessionID string) int {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return 0
	}
	if s.AgentRuntime.BgJobs != nil {
		s.AgentRuntime.BgJobs.StopSession(sessionID)
	}
	if s.AgentRuntime.Wakeups != nil {
		return s.AgentRuntime.Wakeups.CancelSession(sessionID)
	}
	return 0
}

// OnSessionArchivedRuntime 在会话归档时无确认关闭带 StopOnArchive 标记的脚本终端并取消唤醒。
func OnSessionArchivedRuntime(s *state.App, sessionID string) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if s.AgentRuntime.TermExec != nil {
		s.AgentRuntime.TermExec.CloseByTag(sessionID, corescripts.StopOnArchiveTag)
	}
	if s.AgentRuntime.Wakeups != nil {
		s.AgentRuntime.Wakeups.CancelSession(sessionID)
	}
}

// RunProjectScript 在当前会话托管终端中运行指定项目脚本，记录上次运行并按配置自动打开预览地址。
func RunProjectScript(s *state.App, _ *ui.Context, sessionID, projectID, cwd, scriptID string) {
	if s == nil || s.AgentRuntime.Scripts == nil || s.AgentRuntime.TermExec == nil {
		return
	}
	list, _ := s.AgentRuntime.Scripts.EffectiveForProject(projectID)
	var target *corescripts.ProjectScript
	for i := range list {
		if list[i].ID == scriptID {
			cp := list[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return
	}
	projectRoot := cwd
	if proj := s.ProjectForSession(sessionID); proj != nil && strings.TrimSpace(proj.Path) != "" {
		projectRoot = proj.Path
	}
	ctx := s.LifeCtx
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := corescripts.RunScript(ctx, s.AgentRuntime.TermExec, sessionID, projectRoot, cwd, *target, true)
	if err != nil {
		s.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	if err := s.AgentRuntime.Scripts.RecordLastRun(projectID, target.ID); err != nil {
		log.Printf("plume: record last run script failed: %v", err)
	}
	if s.AgentRuntime.RunningScripts == nil {
		s.AgentRuntime.RunningScripts = map[string]*envreg.RunningScriptInfo{}
	}
	s.AgentRuntime.RunningScripts[sessionID] = &envreg.RunningScriptInfo{
		ScriptID: target.ID,
		Name:     target.Name,
		JobID:    res.TabID,
		URL:      target.PreviewURL,
	}
	if target.AutoOpenPreview && strings.TrimSpace(target.PreviewURL) != "" {
		if err := mygo.Shell.OpenExternal(target.PreviewURL); err != nil {
			s.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
	}
}

// StopProjectScript 停止指定会话当前登记的项目脚本运行态。
func StopProjectScript(s *state.App, sessionID, jobID string) {
	if s == nil || sessionID == "" {
		return
	}
	if s.AgentRuntime.RunningScripts != nil {
		delete(s.AgentRuntime.RunningScripts, sessionID)
	}
	if jobID != "" && s.AgentRuntime.BgJobs != nil {
		_ = s.AgentRuntime.BgJobs.Kill(jobID, false)
	}
	if s.Update != nil {
		s.Update(func() {})
	}
}

// NotifyStoppedWithWakeups 若停止生成时连带取消了定时唤醒，弹出提示 Toast。
func NotifyStoppedWithWakeups(s *state.App, canceled int) {
	if s == nil || canceled <= 0 {
		return
	}
	s.PushToast(ui.Toast{
		Title: locales.StopCanceledWakeupsToast(canceled),
		Type:  "info",
	})
}

// TruncateDiagnosticsAfter 同步截断指定时间点之后的诊断轨迹。
func TruncateDiagnosticsAfter(s *state.App, sessionID string, cutoff time.Time) {
	if s == nil || s.AgentRuntime.Diagnostics == nil || sessionID == "" || cutoff.IsZero() {
		return
	}
	if err := s.AgentRuntime.Diagnostics.TruncateAfter(sessionID, cutoff.UnixMilli()); err != nil {
		log.Printf("plume: truncate diagnostics failed: %v", err)
	}
}
