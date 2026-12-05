// environment_host.go 承载会话右上角环境卡片的宿主装配、本机编辑器目标读取、会话引用采集与顶栏开关/浮层挂载。
package overlays

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/media"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	envreg "plume/internal/app/state/environment/registry"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
)

func (a *view) focusMainWindowIf(fromPopout bool) {
	if !fromPopout {
		return
	}
	if a.Update != nil {
		a.Update(func() {})
	}
	if a.FocusMainWindow != nil {
		a.FocusMainWindow()
	}
}

// environmentOpenTargets 读取已预热的本机编辑器缓存组装「打开方式」目标列表，
// 渲染热路径绝不同步调 os.Stat/LookPath；仅在首次展开下拉菜单且尚未预热时补读。
func (a *view) environmentOpenTargets(m locales.Messages, envState *envview.State) ([]envview.OpenTarget, string) {
	eds, done := kit.CachedInstalledEditors()
	if !done && envState != nil && envState.OpenInMenu {
		eds = kit.DetectInstalledEditors()
	}

	targets := make([]envview.OpenTarget, 0, len(eds)+1)
	for _, ed := range eds {
		targets = append(targets, envview.OpenTarget{
			ID:    ed.ID,
			Label: ed.Name,
			Icon:  ed.Bitmap,
		})
	}
	targets = append(targets, envview.OpenTarget{
		ID:    kit.PreferredEditorReveal,
		Label: kit.PreferredEditorRevealLabel(m),
	})

	selectedID := strings.TrimSpace(a.Prefs.PreferredEditor)
	if selectedID == "" {
		if ed, ok := kit.PreferredEditorCachedFor(a.Prefs.PreferredEditor); ok {
			selectedID = ed.ID
		} else if len(eds) > 0 {
			selectedID = eds[0].ID
		} else {
			selectedID = kit.PreferredEditorReveal
		}
	}
	return targets, selectedID
}

func (a *view) openCWDWithTarget(targetID, cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	if targetID == kit.PreferredEditorReveal {
		mygo.Shell.ShowItemInFolder(cwd)
		return
	}
	for _, ed := range kit.DetectInstalledEditors() {
		if ed.ID == targetID {
			if err := kit.OpenPathInEditor(ed, cwd, 0); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	if ed, ok := kit.PreferredEditorFor(a.Prefs.PreferredEditor); ok {
		if err := kit.OpenPathInEditor(ed, cwd, 0); err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
		return
	}
	if err := mygo.Shell.OpenPath(cwd); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *view) saveEnvironmentCardPrefs(next envview.Prefs) {
	norm := next.Normalized()
	a.Prefs.EnvironmentCard = &norm
	a.SavePreferences()
}

// populateEnvironmentRefHost 从当前会话消息流按序去重采集文件引用与图片缩略图（零同步磁盘 I/O）并挂接预览/灯箱回调。
func (a *view) populateEnvironmentRefHost(c *ui.Context, host *envview.Host, view *state.SessionView) {
	if host == nil || view == nil || len(view.Messages) == 0 {
		return
	}
	seenFiles := make(map[string]struct{})
	seenImages := make(map[string]struct{})
	var refFiles []envview.ReferenceFile
	var refImages []envview.ReferenceImage
	var dedupedImages []llm.Content
	var approvedPlans []envview.ApprovedPlanRef

	addImage := func(img llm.Content) {
		path, data := strings.TrimSpace(img.Path), strings.TrimSpace(img.Data)
		key := path
		if key == "" {
			key = data
		}
		if key == "" {
			return
		}
		if _, dup := seenImages[key]; dup {
			return
		}
		seenImages[key] = struct{}{}
		var bmp *ui.Bitmap
		if path != "" {
			bmp, _ = media.MediaThumbBitmapState(a.App, path, state.MediaThumbSmallMax)
		} else {
			bmp, _ = a.inlineImageBitmapState(data)
		}
		refImages = append(refImages, envview.ReferenceImage{Key: key, Bitmap: bmp})
		dedupedImages = append(dedupedImages, img)
	}

	for _, msg := range view.Messages {
		if msg == nil {
			continue
		}
		if msg.Mine {
			for _, f := range msg.FileRefs {
				p := strings.TrimSpace(f.Path)
				if p == "" {
					continue
				}
				if _, dup := seenFiles[p]; dup {
					continue
				}
				seenFiles[p] = struct{}{}
				name := strings.TrimSpace(f.Name)
				if name == "" {
					name = filepath.Base(p)
				}
				refFiles = append(refFiles, envview.ReferenceFile{Name: name, Path: p})
			}
			for _, img := range msg.Images {
				addImage(img)
			}
		}
		for _, img := range msg.ToolImages {
			addImage(img)
		}
	}

	if cachedPlans := a.cachedApprovedPlansForEnv(view); len(cachedPlans) > 0 {
		approvedPlans = make([]envview.ApprovedPlanRef, 0, len(cachedPlans))
		for _, pl := range cachedPlans {
			approvedPlans = append(approvedPlans, envview.ApprovedPlanRef{
				Title:    pl.Title,
				FilePath: pl.File,
				Markdown: pl.Plan,
			})
		}
	}

	host.RefFiles = refFiles
	host.RefImages = refImages
	host.ApprovedPlans = approvedPlans
	popoutPaneID := ""
	if a.RenderPopout != nil {
		popoutPaneID = a.RenderPopout.EnsurePane().ID
	}
	fromPopout := popoutPaneID != ""
	if len(refFiles) > 0 {
		host.OnOpenFile = func(path string) {
			a.Bus.OpenFilePreview(c, path)
			a.focusMainWindowIf(fromPopout)
		}
	}
	if len(dedupedImages) > 0 {
		host.OnOpenImage = func(index int) { a.openContentImagesLightboxFor(c, popoutPaneID, dedupedImages, index) }
	}
	if len(approvedPlans) > 0 && a.Bus.OpenPlanPanel != nil {
		sid := view.Id
		host.OnOpenPlan = func(pl envview.ApprovedPlanRef) {
			a.Bus.OpenPlanPanel(c, sid, "", pl.Title, pl.FilePath, pl.Markdown)
			a.focusMainWindowIf(fromPopout)
		}
	}
}

func (a *view) cachedApprovedPlansForEnv(view *state.SessionView) []statewf.ApprovedPlanEntry {
	if view == nil {
		return nil
	}
	var sigBuf strings.Builder
	fmt.Fprintf(&sigBuf, "m:%d", len(view.Messages))
	for i, msg := range view.Messages {
		if msg == nil || msg.Mine {
			continue
		}
		for j, tc := range msg.ToolCalls {
			if tc != nil && tc.Name == "submit_plan" && !tc.IsError && len(tc.Details) > 0 {
				fmt.Fprintf(&sigBuf, "|%d:%d:%s:%d", i, j, tc.Id, len(tc.Details))
			}
		}
	}
	sig := sigBuf.String()
	sid := view.UiKey()
	a.AgentRuntime.Workflow.EnsureInit()
	if cached, ok := a.AgentRuntime.Workflow.ApprovedPlansCache[sid]; ok && cached.Signature == sig {
		return cached.Items
	}
	var out []statewf.ApprovedPlanEntry
	for _, msg := range view.Messages {
		if msg == nil || msg.Mine {
			continue
		}
		for _, tc := range msg.ToolCalls {
			if tc == nil || tc.Name != "submit_plan" || tc.IsError || len(tc.Details) == 0 {
				continue
			}
			var det workflow.PlanDetails
			if json.Unmarshal(tc.Details, &det) == nil && det.Status == "approved" {
				out = append(out, statewf.ApprovedPlanEntry{
					ToolCallID: tc.Id,
					Title:      det.Title,
					Plan:       det.Plan,
					File:       det.File,
					Notes:      det.Notes,
					Handoff:    det.Handoff,
					Model:      det.HandoffModel,
				})
			}
		}
	}
	a.AgentRuntime.Workflow.ApprovedPlansCache[sid] = statewf.ApprovedPlansCacheEntry{
		Signature: sig,
		Items:     out,
	}
	return out
}

func (a *view) environmentHostFor(c *ui.Context, m locales.Messages, sessionID string, sv *state.SessionView, envState *envview.State, envRt *envreg.RuntimeState, includeDetails bool) envview.Host {
	if envState == nil {
		envState = &a.EnvCard
	}
	if envRt == nil {
		envRt = &a.AgentRuntime.EnvRuntime
	}
	cwd := a.SessionCWD(sessionID)
	proj := a.ProjectForSession(sessionID)
	host := envview.Host{
		SessionID:       sessionID,
		CWD:             cwd,
		HasProject:      proj != nil,
		Running:         a.IsRunning(sessionID),
		Reduced:         a.ReduceMotion(c),
		Prefs:           a.Prefs.EnvironmentCardPrefs(),
		OnSavePrefs:     a.saveEnvironmentCardPrefs,
		Mode:            envview.ResolveCardMode(envState.LastStageWidth),
		HasOpenSubMenu:  envRt.ScriptsMenuOpen,
		OnCloseSubMenus: func() { envRt.CloseMenus() },
	}
	if !includeDetails {
		return host
	}
	targets, selectedID := a.environmentOpenTargets(m, envState)
	host.OpenTargets = targets
	host.SelectedOpenID = selectedID
	host.OnOpenProject = a.openCWDWithTarget
	host.OnSelectOpenTarget = func(targetID string) {
		a.Prefs.PreferredEditor = strings.TrimSpace(targetID)
		a.SavePreferences()
		if a.Bus.NotifyPopoutWindows != nil {
			a.Bus.NotifyPopoutWindows()
		}
	}
	if a.Bus.PopulateEnvironmentGitHost != nil {
		a.Bus.PopulateEnvironmentGitHost(&host, cwd)
	}
	a.populateEnvironmentRefHost(c, &host, sv)
	return host
}

func (a *view) environmentHost(c *ui.Context, m locales.Messages, includeDetails bool) envview.Host {
	return a.environmentHostFor(c, m, a.CurrentID, a.CurrentView(), &a.EnvCard, &a.AgentRuntime.EnvRuntime, includeDetails)
}

const repoScriptsCacheTTL = 10 * time.Second

// loadCachedImportableScripts 异步只读缓存仓库根目录 .plume/scripts.json 中的可导入脚本，
// 绝不每帧扫盘且绝不自动执行；已配置的脚本按名称去重过滤。
func (a *view) loadCachedImportableScripts(projectRoot string, configured []corescripts.ProjectScript) []corescripts.ProjectScript {
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		return nil
	}
	cache := &a.AgentRuntime.RepoScriptsCache
	fresh := cache.Root == root && !cache.At.IsZero() && time.Since(cache.At) < repoScriptsCacheTTL
	if !fresh && (!cache.Loading || cache.Root != root) {
		if cache.Root != root {
			cache.Root = root
			cache.Scripts = nil
			cache.At = time.Time{}
		}
		cache.Gen++
		gen := cache.Gen
		if a.Update == nil {
			res := corescripts.LoadRepoScripts(root)
			cache.Scripts = res.Scripts
			cache.At = time.Now()
			cache.Loading = false
		} else {
			cache.Loading = true
			update := a.Update
			go func() {
				res := corescripts.LoadRepoScripts(root)
				update(func() {
					if a.AgentRuntime.RepoScriptsCache.Gen != gen {
						return
					}
					a.AgentRuntime.RepoScriptsCache.Scripts = res.Scripts
					a.AgentRuntime.RepoScriptsCache.At = time.Now()
					a.AgentRuntime.RepoScriptsCache.Loading = false
				})
			}()
		}
	}
	if cache.Root != root || len(cache.Scripts) == 0 {
		return nil
	}
	return corescripts.FilterImportableScripts(configured, cache.Scripts)
}
