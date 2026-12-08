// collect.go 聚合全部 11 类会话动态分区快照（协作/运行类：PR、子代理、侧边聊天、后台任务、计划与定时）。
package startpane

import (
	"fmt"
	"path/filepath"
	"strings"

	"plume/internal/app/state"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// CollectCallbacks 定义由 panel/frame 注入的全部只读定位与打开回调（零跨垂直域反向依赖）。
type CollectCallbacks struct {
	LaunchKind          func(kind state.PanelTabKind)
	OpenTasksPanel      func(locateJobID string)
	OpenGitPanel        func()
	OpenFilePreview     func(path string)
	OpenPlanPanel       func(sid, reqID, title, filePath, md string)
	OpenImagesLightbox  func(imgs []llm.Content, index int)
	OpenURL             func(rawURL, sid string, forceExternal bool) error
	OpenBrowserOmnibox  func(sid, cwd, raw string)
	OpenPullRequest     func(prKey string)
	OpenSubagentTask    func(sid, taskID string)
	OpenSideChatSession func(parentID, sideID string)
	OpenPreviewArtifact func(sid, snapID string)
	CanOpenGitPanel     bool
}

// CollectAllSections 汇总当前会话全部 11 类动态分区快照，严格按 SectionCatalog 确定性顺序产出。
func CollectAllSections(
	a *state.App,
	p theme.Palette,
	sid, cwd string,
	plug state.StartPanePluginSnapshot,
	cb CollectCallbacks,
) []SectionSnapshot {
	scratchRoot := sessionScratchRoot(a, sid)
	h := harvestSessionCached(a, sid, cwd, scratchRoot)
	return []SectionSnapshot{
		BuildPRSection(p, plug.PullRequests, cb.OpenPullRequest, func() {
			if cb.OpenPullRequest != nil {
				cb.OpenPullRequest("")
			}
		}),
		collectSubagentsSection(a, sid, plug.Subagents, cb),
		collectSideQuestionsSection(a, sid, cb),
		collectBgTasksSection(a, sid, cb),
		collectGoalsSection(a, sid, h.plans, cb),
		collectDocumentsSection(h.docPaths, cwd, scratchRoot, cb),
		collectArtifactsSection(cwd, scratchRoot, plug, h.artifactPaths, cb),
		collectLinksSection(a, sid, cwd, plug.BrowserLinks, h.links, cb),
		collectModifiedFilesSection(a, sid, cwd, scratchRoot, h.modifiedPaths, cb),
		collectUploadsSection(cwd, scratchRoot, h.uploadImages, h.uploadFiles, cb),
		collectSkillsUsedSection(a, h.skillNames, cb),
	}
}

func collectSubagentsSection(a *state.App, sid string, tasks []state.StartPaneSubagentItem, cb CollectCallbacks) SectionSnapshot {
	seen := map[string]struct{}{}
	var items []SectionItem
	running := false
	for _, raw := range tasks {
		t := raw
		seen[t.SessionID] = struct{}{}
		if t.Running {
			running = true
		}
		tone := ToneNeutral
		if t.Running {
			tone = ToneAccent
		} else if t.Status == "failed" || t.Status == "error" {
			tone = ToneDanger
		}
		sub := ""
		if t.Agent != "" && !strings.Contains(t.Title, t.Agent) {
			sub = "@" + t.Agent
		}
		tid := t.TaskID
		items = append(items, SectionItem{
			Key:        "sub-" + tid,
			Title:      t.Title,
			Subtitle:   sub,
			Trailing:   t.Elapsed,
			Tooltip:    t.Title,
			SearchText: t.Title + " " + t.Agent,
			Icon:       icons.Bot,
			Tone:       tone,
			Running:    t.Running,
			OnClick: func() {
				if cb.OpenSubagentTask != nil && tid != "" {
					cb.OpenSubagentTask(sid, tid)
					return
				}
				if cb.LaunchKind != nil {
					cb.LaunchKind(state.PanelTabKind("subagents"))
				}
			},
		})
	}
	if a != nil && sid != "" {
		for _, s := range a.Sessions {
			if s.Archived || s.ParentID() != sid || !strings.EqualFold(strings.TrimSpace(s.Kind), "subagent") {
				continue
			}
			if _, dup := seen[s.ID]; dup {
				continue
			}
			seen[s.ID] = struct{}{}
			title := strings.TrimSpace(s.Title)
			if title == "" {
				title = s.ID
			}
			isRun := a.Views != nil && a.Views[s.ID] != nil && a.Views[s.ID].Loading
			if isRun {
				running = true
			}
			items = append(items, SectionItem{
				Key:        "sub-sess-" + s.ID,
				Title:      title,
				SearchText: title,
				Icon:       icons.Bot,
				Running:    isRun,
				OnClick: func() {
					if cb.LaunchKind != nil {
						cb.LaunchKind(state.PanelTabKind("subagents"))
					}
				},
			})
		}
	}
	return SectionSnapshot{
		ID:         SectionSubagents,
		Items:      items,
		TotalCount: len(items),
		Running:    running,
		OnViewAll: func() {
			if cb.LaunchKind != nil {
				cb.LaunchKind(state.PanelTabKind("subagents"))
			}
		},
	}
}

func collectSideQuestionsSection(a *state.App, sid string, cb CollectCallbacks) SectionSnapshot {
	if a == nil || sid == "" {
		return SectionSnapshot{ID: SectionSideQuestions}
	}
	var items []SectionItem
	running := false
	for _, raw := range a.Sessions {
		s := raw
		if s.Archived || s.ParentID() != sid || !strings.EqualFold(strings.TrimSpace(s.Kind), "sidechat") {
			continue
		}
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = s.ID
		}
		isRun := a.Views != nil && a.Views[s.ID] != nil && a.Views[s.ID].Loading
		if isRun {
			running = true
		}
		childID := s.ID
		items = append(items, SectionItem{
			Key:        "side-" + childID,
			Title:      title,
			SearchText: title,
			Icon:       icons.MessagesSquare,
			Running:    isRun,
			OnClick: func() {
				if cb.OpenSideChatSession != nil {
					cb.OpenSideChatSession(sid, childID)
					return
				}
				if cb.LaunchKind != nil {
					cb.LaunchKind(state.PanelTabKind("side-chat"))
				}
			},
		})
	}
	return SectionSnapshot{
		ID:         SectionSideQuestions,
		Items:      items,
		TotalCount: len(items),
		Running:    running,
		OnViewAll: func() {
			if cb.LaunchKind != nil {
				cb.LaunchKind(state.PanelTabKind("side-chat"))
			}
		},
	}
}

func collectBgTasksSection(a *state.App, sid string, cb CollectCallbacks) SectionSnapshot {
	if a == nil || sid == "" || a.RT == nil || a.RT.BgJobs == nil {
		return SectionSnapshot{ID: SectionBackgroundTasks}
	}
	jobs := a.RT.BgJobs.List(sid)
	if len(jobs) == 0 {
		return SectionSnapshot{ID: SectionBackgroundTasks}
	}
	ordered := make([]bgjobs.JobSnapshot, 0, len(jobs))
	var finished []bgjobs.JobSnapshot
	anyRunning := false
	for _, j := range jobs {
		if j.FinishedAt == nil {
			anyRunning = true
			ordered = append(ordered, j)
		} else {
			finished = append(finished, j)
		}
	}
	for i := len(finished) - 1; i >= 0; i-- {
		ordered = append(ordered, finished[i])
	}
	items := make([]SectionItem, 0, len(ordered))
	for _, raw := range ordered {
		job := raw
		title := strings.TrimSpace(job.Description)
		if title == "" {
			title = strings.TrimSpace(job.Command)
		}
		ic := icons.SquareTerminal
		if job.Kind == bgjobs.KindMonitor {
			ic = icons.Activity
		}
		isRun := job.FinishedAt == nil
		trailing := ""
		tone := ToneNeutral
		if isRun {
			tone = ToneAccent
			if eps := a.AgentRuntime.JobsPanel.Endpoints[job.ID]; len(eps) > 0 && eps[0].Port > 0 {
				trailing = fmt.Sprintf(":%d", eps[0].Port)
			} else if len(job.Advertised) > 0 && job.Advertised[0].Port > 0 {
				trailing = fmt.Sprintf(":%d", job.Advertised[0].Port)
			}
		} else if job.ExitCode != nil && *job.ExitCode != 0 {
			tone = ToneDanger
			trailing = fmt.Sprintf("exit %d", *job.ExitCode)
		}
		jobID := job.ID
		items = append(items, SectionItem{
			Key:        "job-" + jobID,
			Title:      title,
			Trailing:   trailing,
			Tooltip:    job.Command,
			SearchText: title + " " + job.Command,
			Icon:       ic,
			Tone:       tone,
			Running:    isRun,
			OnClick: func() {
				if cb.OpenTasksPanel != nil {
					cb.OpenTasksPanel(jobID)
				}
			},
		})
	}
	return SectionSnapshot{
		ID:         SectionBackgroundTasks,
		Items:      items,
		TotalCount: len(items),
		Running:    anyRunning,
		OnViewAll: func() {
			if cb.OpenTasksPanel != nil {
				cb.OpenTasksPanel("")
			}
		},
	}
}

func collectGoalsSection(a *state.App, sid string, plans []harvestPlan, cb CollectCallbacks) SectionSnapshot {
	var items []SectionItem
	running := false
	for i, raw := range plans {
		pl := raw
		items = append(items, SectionItem{
			Key:        fmt.Sprintf("plan-%d-%s", i, pl.filePath),
			Title:      pl.title,
			Subtitle:   filepath.Base(pl.filePath),
			Tooltip:    pl.filePath,
			SearchText: pl.title + " " + pl.filePath,
			Icon:       icons.ListChecks,
			OnClick: func() {
				if cb.OpenPlanPanel != nil {
					cb.OpenPlanPanel(sid, "", pl.title, pl.filePath, pl.markdown)
				}
			},
		})
	}
	if a != nil && sid != "" && a.RT != nil && a.RT.Wakeups != nil {
		for _, raw := range a.RT.Wakeups.List(sid) {
			w := raw
			if w.Running {
				running = true
			}
			title := strings.TrimSpace(w.Reason)
			if title == "" {
				title = strings.TrimSpace(w.Prompt)
			}
			if title == "" {
				title = w.ID
			}
			trailing := strings.TrimSpace(w.CronExpr)
			if trailing == "" && !w.NextAt.IsZero() {
				trailing = w.NextAt.Format("15:04")
			}
			items = append(items, SectionItem{
				Key:        "wake-" + w.ID,
				Title:      title,
				Trailing:   trailing,
				Tooltip:    w.Prompt,
				SearchText: title + " " + w.Prompt + " " + w.CronExpr,
				Icon:       icons.AlarmClock,
				Running:    w.Running,
				OnClick: func() {
					if cb.OpenTasksPanel != nil {
						cb.OpenTasksPanel("")
					}
				},
			})
		}
	}
	return SectionSnapshot{
		ID:         SectionGoals,
		Items:      items,
		TotalCount: len(items),
		Running:    running,
	}
}
